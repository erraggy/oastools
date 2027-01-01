package validator

import (
	"fmt"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/parser"
)

// validateNullableRemoved warns about `nullable: true` in an OAS 3.1 or later
// document. OAS 3.1 removed the keyword. JSON Schema ignores one it does not
// know, so the schema is valid and refuses the null its author meant to admit.
//
// The fixer's nullable fix repairs every one with a type beside it.
func (v *Validator) validateNullableRemoved(schema *parser.Schema, path docpath.Route, result *ValidationResult) {
	if !schema.Nullable || v.oasVersion < parser.OASVersion310 || v.ignored {
		return
	}
	var advice string
	switch types := schemautil.GetSchemaTypes(schema); {
	case schemautil.IsNullable(schema):
		advice = `"type" already names "null", so remove "nullable"`
	case len(types) == 1:
		advice = fmt.Sprintf(`to admit null, write "type" as [%s, "null"]`, describeValue(types[0]))
	case len(types) > 1:
		advice = `to admit null, add "null" to the "type" list`
	default:
		advice = `where the schema's other keywords refuse null, move them into an "anyOf" beside {"type": "null"}`
	}
	v.addWarning(result, path,
		fmt.Sprintf(`"nullable" has no meaning from OAS 3.1 on, so it does not admit null; %s`, advice),
		withSpecRef(v.specRef("#schema-object")),
		withField("nullable"),
		withValue(true),
	)
}
