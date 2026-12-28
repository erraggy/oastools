// oas30.go holds the Schema Object rules that only OAS 3.0 has.

package validator

import (
	"fmt"
	"slices"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/internal/stringutil"
	"github.com/erraggy/oastools/parser"
)

// validateOAS30Type reports a type that OAS 3.0 does not have: "null", and a list
// of types, for which the text says "Value MUST be a string. Multiple types via
// an array are not supported."
//
// OAS 2.0 takes `type` from JSON Schema draft 4 unchanged, and OAS 3.1 and later
// from 2020-12, where it may be "null" or a list.
//
// A type in an ignored place is not reported, as validateSchemaType reports none
// there: OAS 3.0 says of what stands beside a $ref that it "SHALL be ignored".
//
// The Value of the error is the list, or for a long one its text as the message
// cuts it: a document can repeat one list in every schema by alias.
func (v *Validator) validateOAS30Type(schema *parser.Schema, path docpath.Route, result *ValidationResult) {
	if !isOAS30x(v.oasVersion) || v.ignored {
		return
	}
	switch t := schema.Type.(type) {
	case string:
		if t == "null" {
			v.addError(result, path,
				`"null" is not a valid type for OpenAPI 3.0; valid types are: array, boolean, integer, number, object, string.`+useNullAlone,
				withSpecRef("https://spec.openapis.org/oas/v3.0.0.html#data-types"),
				withField("type"),
				withValue("null"),
			)
		}
	case []any, []string:
		list, whole := stringutil.Render(t)
		value := any(t)
		if !whole {
			value = list
		}
		v.addError(result, path.Field("type"), typeListMessage(t, list),
			withSpecRef(v.specRef("#schema-object")),
			withField("type"),
			withValue(value),
		)
	}
}

// What OAS 3.0 has for null. Its nullable takes effect only beside a type in the
// same Schema Object, so for null alone it says nothing.
const (
	useNullAlone   = ` Use "enum: [null]" to admit null alone, or "nullable: true" beside one of those types to admit null as well.`
	useOnlyNull    = ` Use "enum: [null]" to admit null alone.`
	useNullable    = ` Use "nullable: true" beside the type to admit null.`
	useAnyOf       = ` Use "anyOf" for several types.`
	useAnyOfOrNull = ` Use "anyOf" for several types, with "nullable: true" beside one of them to admit null.`
)

// typeListMessage says what is wrong with typ, a list in `type`, and what OAS 3.0
// has for what it may be meant to say. list is typ as a message shows it.
func typeListMessage(typ any, list string) string {
	message := fmt.Sprintf(`"type" is the list %s, which OpenAPI 3.0 does not support; it takes the name of one type`, list)
	others := schemautil.NotTypeNames(typ)
	if len(others) > 0 {
		message += fmt.Sprintf(", and %s is not one", stringutil.RenderValue(others[0]))
	}
	message += "."

	admitsNull := slices.Contains(others, nil)
	var first string
	named, several := false, false
	for _, name := range schemautil.GetSchemaTypes(&parser.Schema{Type: typ}) {
		switch {
		case name == "null":
			admitsNull = true
		case !named:
			first, named = name, true
		case name != first:
			several = true
		}
	}
	switch {
	case several && admitsNull:
		message += useAnyOfOrNull
	case several:
		message += useAnyOf
	case named && admitsNull:
		message += useNullable
	case admitsNull:
		message += useOnlyNull
	}
	return message
}
