// exclusions.go holds the constraints of the form "these two fields must
// not both be present", as tables rather than as code.
//
// Tables because the specification spells this shape differently per object and
// per version (a JSON Schema `not` clause, a `dependentSchemas` clause, or prose
// with no schema behind it) while the check is the same every time. The spelling
// is the specification's business; each entry cites the object that states it and
// records the version it starts at.
//
//   - OAS 3.2: https://spec.openapis.org/oas/v3.2.0.html
//   - OAS 3.1: https://spec.openapis.org/oas/v3.1.1.html
//   - OAS 3.0: https://spec.openapis.org/oas/v3.0.4.html

package fieldrules

import "github.com/erraggy/oastools/parser"

// Exclusion is one "A and B must not both be present" constraint.
type Exclusion struct {
	// Object names the object in a message, such as "Media Type".
	Object string
	// First and Second are the two fields, in the order a message names them.
	// First is also the field an error is attributed to.
	First, Second string
	// Since is the earliest version stating the rule. A document below it is
	// left alone; a version this build does not recognize counts as in scope,
	// matching the validator's other version gates.
	Since parser.OASVersion
	// Anchor is the owning object's spec fragment, resolved against the
	// document's own version. Section anchors are used rather than the numbered
	// `#fixed-fields-N` form, which points at different objects in different
	// versions.
	Anchor string
}

// Field names shared by the exclusion tables and [present].
//
// Named rather than spelled twice because a mismatch between the two is silent:
// [present] treats a name it does not know as absent, so a rule whose field is
// misspelled in either place simply never reports.
const (
	fieldExample         = "example"
	fieldExamples        = "examples"
	fieldValue           = "value"
	fieldExternalValue   = "externalValue"
	fieldDataValue       = "dataValue"
	fieldSerializedValue = "serializedValue"
	fieldEncoding        = "encoding"
	fieldItemEncoding    = "itemEncoding"
	fieldPrefixEncoding  = "prefixEncoding"
)

// exampleExclusions are the [Example Object]'s mutual exclusions.
//
// The versions state different subsets, which is why `Since` is per entry rather
// than per table: only value/externalValue reaches back to 3.0, the others naming
// fields that 3.2 introduced.
//
// No entry pairs dataValue with serializedValue. That combination is permitted,
// so its absence here is deliberate rather than an omission.
//
// [Example Object]: https://spec.openapis.org/oas/v3.2.0.html#example-object
var exampleExclusions = []Exclusion{
	{Object: "Example", First: fieldDataValue, Second: fieldValue, Since: parser.OASVersion320, Anchor: "#example-object"},
	{Object: "Example", First: fieldSerializedValue, Second: fieldValue, Since: parser.OASVersion320, Anchor: "#example-object"},
	{Object: "Example", First: fieldSerializedValue, Second: fieldExternalValue, Since: parser.OASVersion320, Anchor: "#example-object"},
	{Object: "Example", First: fieldValue, Second: fieldExternalValue, Since: parser.OASVersion300, Anchor: "#example-object"},
}

// mediaTypeExclusions are the [Media Type Object]'s mutual exclusions.
//
// No entry pairs prefixEncoding with itemEncoding. Only `encoding` triggers the
// constraint, so the two sequential forms are permitted together.
//
// [Media Type Object]: https://spec.openapis.org/oas/v3.2.0.html#media-type-object
var mediaTypeExclusions = []Exclusion{
	{Object: "Media Type", First: fieldExample, Second: fieldExamples, Since: parser.OASVersion300, Anchor: "#media-type-object"},
	{Object: "Media Type", First: fieldEncoding, Second: fieldPrefixEncoding, Since: parser.OASVersion320, Anchor: "#media-type-object"},
	{Object: "Media Type", First: fieldEncoding, Second: fieldItemEncoding, Since: parser.OASVersion320, Anchor: "#media-type-object"},
}

// encodingExclusions restate [mediaTypeExclusions]' encoding pair on the
// [Encoding Object], which 3.2 lets nest inside itself. No example/examples
// entry: the Encoding Object defines neither field.
//
// [Encoding Object]: https://spec.openapis.org/oas/v3.2.0.html#encoding-object
var encodingExclusions = []Exclusion{
	{Object: "Encoding", First: fieldEncoding, Second: fieldPrefixEncoding, Since: parser.OASVersion320, Anchor: "#encoding-object"},
	{Object: "Encoding", First: fieldEncoding, Second: fieldItemEncoding, Since: parser.OASVersion320, Anchor: "#encoding-object"},
}

// parameterExclusions and headerExclusions carry the example/examples rule for
// the [Parameter Object] and [Header Object], the two objects stating it besides
// Media Type. One table each, since a table is for one object.
//
// [Parameter Object]: https://spec.openapis.org/oas/v3.2.0.html#parameter-object
// [Header Object]: https://spec.openapis.org/oas/v3.2.0.html#header-object
var (
	parameterExclusions = []Exclusion{
		{Object: "Parameter", First: fieldExample, Second: fieldExamples, Since: parser.OASVersion300, Anchor: "#parameter-object"},
	}
	headerExclusions = []Exclusion{
		{Object: "Header", First: fieldExample, Second: fieldExamples, Since: parser.OASVersion300, Anchor: "#header-object"},
	}
)

// exclusionsOf returns the rules of the type object points to.
func exclusionsOf(object any) []Exclusion {
	switch object.(type) {
	case *parser.Example:
		return exampleExclusions
	case *parser.MediaType:
		return mediaTypeExclusions
	case *parser.Encoding:
		return encodingExclusions
	case *parser.Parameter:
		return parameterExclusions
	case *parser.Header:
		return headerExclusions
	}
	return nil
}

// Broken returns the exclusions object breaks in a document of version, and nil,
// with nothing allocated, when it breaks none. object points to one of the
// parser's types; one written as a $ref is for the caller to leave out, since the
// fields beside a $ref are not the object's.
func Broken(object any, version parser.OASVersion) []Exclusion {
	var broken []Exclusion
	for _, rule := range exclusionsOf(object) {
		if version.IsValid() && version < rule.Since {
			continue
		}
		if present(object, rule.First) && present(object, rule.Second) {
			broken = append(broken, rule)
		}
	}
	return broken
}

// present reports whether object writes the field.
//
// Presence, not value: every rule here is about whether the key appears, and which
// zero value means absent varies with the field's Go type. An empty `encoding: {}`
// or `prefixEncoding: []` still writes the key, and every decode path keeps that
// distinct from an absent one, so for those it is the nil check and not the length.
// An explicit `value: null` is indistinguishable from an absent key and counts as
// one (#452).
func present(object any, field string) bool {
	switch x := object.(type) {
	case *parser.Example:
		switch field {
		case fieldValue:
			return x.Value != nil
		case fieldExternalValue:
			return x.ExternalValue != ""
		case fieldDataValue:
			return x.DataValue != nil
		case fieldSerializedValue:
			return x.SerializedValue != ""
		}
	case *parser.MediaType:
		switch field {
		case fieldExample:
			return x.Example != nil
		case fieldExamples:
			return x.Examples != nil
		case fieldEncoding:
			return x.Encoding != nil
		case fieldPrefixEncoding:
			return x.PrefixEncoding != nil
		case fieldItemEncoding:
			return x.ItemEncoding != nil
		}
	case *parser.Encoding:
		switch field {
		case fieldEncoding:
			return x.Encoding != nil
		case fieldPrefixEncoding:
			return x.PrefixEncoding != nil
		case fieldItemEncoding:
			return x.ItemEncoding != nil
		}
	case *parser.Parameter:
		switch field {
		case fieldExample:
			return x.Example != nil
		case fieldExamples:
			return x.Examples != nil
		}
	case *parser.Header:
		switch field {
		case fieldExample:
			return x.Example != nil
		case fieldExamples:
			return x.Examples != nil
		}
	}
	return false
}
