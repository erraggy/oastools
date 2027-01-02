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
// value, marks its property name.
func (s *markSearch) property(schema *parser.Schema, name string) bool {
	if !s.step(schema) {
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
// on a schema its allOf applies to the same value. The versions whose rules ask
// ignore what is written beside a $ref.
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

// scope holds the schemas that apply to the value being validated where a
// keyword of it is read: schema and what its allOf leads to, and those of outer.
// A value of its own begins one, and an anyOf or oneOf member begins another
// inside the one around it, since what the member says holds only within it.
type scope struct {
	schema *parser.Schema
	outer  *scope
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
func (v *SchemaValidator) notAsked(r *schemaRun, name string, within *scope) bool {
	search, asks := v.markAgainst(r.in)
	if !asks {
		return false
	}
	for ; within != nil; within = within.outer {
		if search.property(within.schema, name) {
			return true
		}
	}
	return false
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

// checkAccess reports a property that a message holds and its schema keeps out
// of it: as an error where OAS 2.0 says it MUST NOT be sent, and as a warning
// where OAS 3.0 says it SHOULD NOT. An anyOf or oneOf member only decides
// whether it matches, so no warning comes from inside one.
func (v *SchemaValidator) checkAccess(r *schemaRun, property *parser.Schema, at *valuePath) {
	search, asks := v.markAgainst(r.in)
	if !asks || v.access == accessOAS30 && (r.warns == nil || r.report != reportAll) || !search.marked(property) {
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
