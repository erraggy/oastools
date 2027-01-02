package httpvalidator

import "github.com/erraggy/oastools/parser"

// accessRule is what a version of the specification says readOnly and writeOnly
// do to a value that is sent or returned.
type accessRule uint8

const (
	// accessAnnotated is OAS 3.1 and later, where both keywords are annotations:
	// required means what JSON Schema says, and the server decides what to do
	// with a readOnly property it is sent. It is also the rule of a
	// SchemaValidator used by itself, which knows no version.
	accessAnnotated accessRule = iota
	// accessOAS2 is OAS 2.0, which has readOnly alone: such a property MUST NOT be
	// sent as part of a request, so a request is not asked for it either.
	accessOAS2
	// accessOAS30 is OAS 3.0: the required of a readOnly property takes effect on
	// the response only, and that of a writeOnly property on the request only.
	accessOAS30
)

// accessRuleFor returns the rule of a document's version.
func accessRuleFor(version parser.OASVersion) accessRule {
	switch {
	case version == parser.OASVersion20:
		return accessOAS2
	case version >= parser.OASVersion300 && version < parser.OASVersion310:
		return accessOAS30
	}
	return accessAnnotated
}

// message is which message of an exchange a value belongs to.
type message uint8

const (
	// noMessage is a value validated by itself.
	noMessage message = iota
	inRequest
	inResponse
)

// maxMarkSteps is how many schemas are read to learn whether a property is
// marked. A document chooses how many schemas an allOf leads to, and a property
// that is missing has been validated against none of them, so nothing else
// bounds the search. Past it the property counts as not marked, and so as
// required.
const maxMarkSteps = 1024

// rememberedSteps is how many schemas a search reads before a run remembers its
// answer. A message chooses how many objects lack the property, so a long search
// is made once, and a short one costs less than remembering it.
const rememberedSteps = 16

// markedProperty is a property as one schema of a scope has it.
type markedProperty struct {
	schema *parser.Schema
	name   string
}

// markSearch looks for readOnly, or for writeOnly, on a property.
type markSearch struct {
	writeOnly bool
	left      int
}

// step counts one schema read, and reports whether the search may read it.
func (s *markSearch) step(schema *parser.Schema) bool {
	if schema == nil || s.left == 0 {
		return false
	}
	s.left--
	return true
}

// property reports whether schema, or a schema its allOf applies to the same
// value, marks its property name. The versions whose rules ask ignore what is
// written beside a $ref, here and in marked.
func (s *markSearch) property(schema *parser.Schema, name string) bool {
	if !s.step(schema) || schema.Ref != "" {
		return false
	}
	if s.marked(schema.Properties[name]) {
		return true
	}
	for _, member := range schema.AllOf {
		if s.property(member, name) {
			return true
		}
	}
	return false
}

// marked reports whether a property's schema carries the keyword, on itself or
// on a schema its allOf applies to the same value.
func (s *markSearch) marked(schema *parser.Schema) bool {
	if !s.step(schema) || schema.Ref != "" {
		return false
	}
	if s.writeOnly && schema.WriteOnly || !s.writeOnly && schema.ReadOnly {
		return true
	}
	for _, member := range schema.AllOf {
		if s.marked(member) {
			return true
		}
	}
	return false
}

// scope says which schemas apply to the value being validated where a keyword
// of it is read: those an appliedSchemas holds from one place up to another, and
// what the allOf of each leads to. A value of its own begins one, and an anyOf or
// oneOf member adds itself to the one around it for as long as it is read, since
// what the member says holds only within it.
type scope struct {
	from, to int
}

// appliedSchemas holds the schemas of the scopes on the way to where a run
// stands. It is the run's, and not a list linked through the scopes, because a run
// remembers some of the schemas, and a scope that led to one by pointer would go
// to the heap with it, once for each value.
type appliedSchemas struct {
	// near holds the first ones, which so cost no allocation, and far the others.
	near [8]*parser.Schema
	far  []*parser.Schema

	// marks holds the answers of the searches worth remembering.
	marks map[markedProperty]bool
}

// value begins the scope of a value of its own, an item or a property of the one
// within is for, which is validated against schema.
//
// It holds that schema alone. Where two schemas of within each have one for the
// item or the property, neither sees what the other marks.
func (a *appliedSchemas) value(within scope, schema *parser.Schema) scope {
	a.put(within.to, schema)
	return scope{from: within.to, to: within.to + 1}
}

// member returns the scope of an anyOf or oneOf member.
func (a *appliedSchemas) member(within scope, schema *parser.Schema) scope {
	a.put(within.to, schema)
	return scope{from: within.from, to: within.to + 1}
}

// put sets the schema at a place, over what an earlier scope left there. Every
// place before it is taken.
func (a *appliedSchemas) put(place int, schema *parser.Schema) {
	if place < len(a.near) {
		a.near[place] = schema
		return
	}
	a.far = append(a.far[:place-len(a.near)], schema)
}

func (a *appliedSchemas) at(place int) *parser.Schema {
	if place < len(a.near) {
		return a.near[place]
	}
	return a.far[place-len(a.near)]
}

// notAsked reports whether a property some schema requires is not required of
// the message being validated: a readOnly property of a request, and in OAS 3.0
// a writeOnly property of a response.
//
// The property counts as marked where any schema of the scope marks it. So a
// property marked in one allOf member and required in another is found, as is
// one marked around a oneOf whose member requires it, while a mark inside an
// anyOf or oneOf member says nothing outside it: the member may not be the one
// that applies.
func (v *SchemaValidator) notAsked(r *schemaRun, name string, within scope) bool {
	search, asks := v.markAgainst(r.in)
	if !asks {
		return false
	}
	for place := within.from; place < within.to; place++ {
		if r.applied.marked(search, r.applied.at(place), name) {
			return true
		}
	}
	return false
}

// marked is search.property, and remembers the answer of a long search.
func (a *appliedSchemas) marked(search markSearch, schema *parser.Schema, name string) bool {
	key := markedProperty{schema, name}
	if marked, known := a.marks[key]; known {
		return marked
	}
	marked := search.property(schema, name)
	if maxMarkSteps-search.left > rememberedSteps {
		if a.marks == nil {
			a.marks = make(map[markedProperty]bool)
		}
		a.marks[key] = marked
	}
	return marked
}

// markAgainst returns a search for the keyword that keeps a property out of a
// message. asks is false where the version has no such rule.
func (v *SchemaValidator) markAgainst(in message) (search markSearch, asks bool) {
	search.left = maxMarkSteps
	switch in {
	case inRequest:
		return search, v.access != accessAnnotated
	case inResponse:
		search.writeOnly = true
		return search, v.access == accessOAS30
	}
	return search, false
}

// checkAccess reports a property that a message holds and schema, by what it
// says of property, keeps out of it: as an error where OAS 2.0 says it MUST NOT be sent, and as a warning
// where OAS 3.0 says it SHOULD NOT. An anyOf or oneOf member only decides
// whether it matches, so no warning comes from inside one.
func (v *SchemaValidator) checkAccess(r *schemaRun, schema, property *parser.Schema, at *valuePath) {
	search, asks := v.markAgainst(r.in)
	if !asks || schema.Ref != "" || v.access == accessOAS30 && (r.warns == nil || r.report != reportAll) || !search.marked(property) {
		return
	}
	switch {
	case v.access == accessOAS2:
		if r.fails(at) {
			r.add(at, SeverityError, "a readOnly property must not be sent in a request")
		}
	case r.pastLast(r.warns, at):
	case r.in == inRequest:
		r.warn(at, "a readOnly property should not be sent in a request")
	default:
		r.warn(at, "a writeOnly property should not be sent in a response")
	}
}

// warn writes a warning pastLast has not turned away.
func (r *schemaRun) warn(at *valuePath, message string) {
	r.warns.offer(r.warnings, ValidationError{Path: r.paths.text(at), Message: message, Severity: SeverityWarning})
}
