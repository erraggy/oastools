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
// on a schema its allOf applies to the same value.
func (s *markSearch) marked(schema *parser.Schema) bool {
	if !s.step(schema) {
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

// notAsked reports whether a property that schema requires is not required of
// the message being validated: a readOnly property of a request, and in OAS 3.0
// a writeOnly property of a response.
//
// The property counts as marked where schema marks it, and where a schema
// applied to the same value around or beside schema does: the schema the value
// is validated against and what its allOf leads to. So a property marked in one
// allOf member and required in another is found, as is one marked around a
// oneOf whose member requires it. A mark inside an anyOf or oneOf member is
// seen only by that member's own required, since the member may not be the one
// that applies.
func (v *SchemaValidator) notAsked(r *schemaRun, schema *parser.Schema, name string) bool {
	search := markSearch{left: maxMarkSteps}
	switch {
	case r.in == inRequest && v.access != accessAnnotated:
	case r.in == inResponse && v.access == accessOAS30:
		search.writeOnly = true
	default:
		return false
	}
	return search.property(schema, name) || schema != r.whole && search.property(r.whole, name)
}

// mustNotBeSent reports whether a property that a request holds is one OAS 2.0
// says MUST NOT be sent in it.
func (v *SchemaValidator) mustNotBeSent(r *schemaRun, property *parser.Schema) bool {
	if v.access != accessOAS2 || r.in != inRequest {
		return false
	}
	search := markSearch{left: maxMarkSteps}
	return search.marked(property)
}
