package validator

import (
	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/parser"
)

// validateNullableRemoved warns about `nullable: true` in an OAS 3.1 or later
// document. OAS 3.1 removed the keyword. JSON Schema ignores one it does not
// know, so the schema is valid, and where its other keywords refuse null it goes
// on refusing it, whatever its author meant.
//
// The fixer's nullable fix repairs those with a type beside it, but leaves one
// that could make a oneOf, a not or an if around it refuse null.
func (v *Validator) validateNullableRemoved(schema *parser.Schema, path docpath.Route, result *ValidationResult) {
	if !schema.Nullable || v.oasVersion < parser.OASVersion310 || v.ignored {
		return
	}
	var advice string
	named, widensType := false, false
	switch types := schemautil.GetSchemaTypes(schema); {
	case schemautil.IsNullable(schema):
		named = true
		advice = `"type" already names "null", so remove "nullable"`
	case len(types) == 1:
		widensType = true
		advice = `to admit null, make "type" a list and add "null" to it`
	case len(types) > 1:
		widensType = true
		advice = `to admit null, add "null" to the "type" list`
	default:
		advice = `where the schema's other keywords refuse null, move them into an "anyOf" beside {"type": "null"}`
	}
	if widensType {
		if schemautil.EnumIsEmpty(schema) || schemautil.EnumRefusesNull(schema) {
			advice += `, and add null to "enum"`
		}
		if schemautil.ConstRefusesNull(schema, v.oasVersion) {
			advice += `, and remove "const", which refuses null`
		}
		if schemautil.LeavesNullUnsettled(schema, v.oasVersion) {
			advice += `; another keyword beside "type" may refuse null too`
		}
	}
	if !named {
		// The fixer finds out whether this is so. The rule sees one schema.
		advice += `; if a oneOf, not or if around it accepts null already, remove "nullable" instead`
	}
	v.addWarning(result, path,
		`"nullable" has no meaning from OAS 3.1 on, so it does not admit null; `+advice,
		withSpecRef(v.specRef("#schema-object")),
		withField("nullable"),
		withValue(true),
	)
}
