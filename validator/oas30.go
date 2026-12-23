// oas30.go holds the Schema Object rules that only OAS 3.0 has.

package validator

import (
	"fmt"
	"strings"

	"github.com/erraggy/oastools/internal/schemautil"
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
		v.addError(result, path+".type",
			fmt.Sprintf(`"type" is a list (%s), which OpenAPI 3.0 does not support; it takes the name of one type. Use "nullable: true" to admit null, and "anyOf" for several types.`,
				strings.Join(schemautil.GetSchemaTypes(schema), ", ")),
			withSpecRef(v.specRef("#schema-object")),
			withField("type"),
			withValue(t),
		)
	}
}
