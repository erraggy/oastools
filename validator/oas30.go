// oas30.go holds the Schema Object rules that only OAS 3.0 has.

package validator

import (
	"fmt"
	"slices"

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
func (v *Validator) validateOAS30Type(schema *parser.Schema, path string, result *ValidationResult) {
	if !isOAS30x(v.oasVersion) {
		return
	}
	switch t := schema.Type.(type) {
	case string:
		if t == "null" {
			v.addError(result, path,
				`"null" is not a valid type for OpenAPI 3.0; valid types are: array, boolean, integer, number, object, string. Use "nullable: true" instead.`,
				withSpecRef("https://spec.openapis.org/oas/v3.0.0.html#data-types"),
				withField("type"),
				withValue("null"),
			)
		}
	case []any, []string:
		v.addError(result, path+".type", typeListMessage(t),
			withSpecRef(v.specRef("#schema-object")),
			withField("type"),
			withValue(t),
		)
	}
}

// typeListMessage says what is wrong with typ, a list in `type`, and what OAS 3.0
// has for what it may be meant to say.
func typeListMessage(typ any) string {
	message := fmt.Sprintf(`"type" is the list %s, which OpenAPI 3.0 does not support; it takes the name of one type`, stringutil.RenderValue(typ))
	others := schemautil.NotTypeNames(typ)
	if len(others) > 0 {
		message += fmt.Sprintf(", and %s is not one", stringutil.RenderValue(others[0]))
	}
	message += "."
	names := schemautil.GetSchemaTypes(&parser.Schema{Type: typ})
	if slices.Contains(names, "null") || slices.Contains(others, nil) {
		message += ` Use "nullable: true" to admit null.`
	}
	if len(slices.DeleteFunc(slices.Clone(names), func(name string) bool { return name == "null" })) > 1 {
		message += ` Use "anyOf" for several types.`
	}
	return message
}
