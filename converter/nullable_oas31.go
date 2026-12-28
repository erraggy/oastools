// nullable_oas31.go rewrites OAS 3.0's `nullable` for OAS 3.1 and later, whose
// Schema Object is JSON Schema 2020-12 and admits null through `type`.

package converter

import (
	"fmt"
	"slices"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/parser"
)

// rewriteNullable replaces `nullable: true` in schema and everything nested in
// it with a "null" entry in `type`.
//
// OAS 3.0 gives the keyword effect only beside a `type` in the same Schema
// Object (3.0.3 states what 3.0.0 to 3.0.2 left open), so without one it is
// dropped. Nothing else changes: the other keywords may exclude null in 3.0 and
// go on doing so.
func (c *Converter) rewriteNullable(schema *parser.Schema, result *ConversionResult, path docpath.Route) {
	var trail docpath.Path
	walkSchemasTrail(schema, &trail, func(s *parser.Schema) {
		if !s.Nullable {
			return
		}
		s.Nullable = false
		at := trail.RouteUnder(path)

		typ, ok := schemautil.WithNullType(s.Type)
		if !ok {
			c.addInfoWithContext(result, at,
				"'nullable: true' without 'type' dropped, where it had no effect",
				"OAS 3.0 applies 'nullable' only beside 'type' in the same Schema Object. If the schema is meant to accept null and its other keywords do not, add an 'anyOf' branch of type 'null'")
			return
		}
		s.Type = typ
		c.addInfoWithContext(result, at,
			"'nullable: true' replaced by 'null' in 'type'",
			fmt.Sprintf("OAS %s has no 'nullable' keyword", result.TargetVersion))

		if len(s.Enum) > 0 && !slices.ContainsFunc(s.Enum, func(v any) bool { return v == nil }) {
			c.addInfoWithContext(result, at,
				"'enum' has no null member, so null is still not accepted",
				"This matches OAS 3.0, where the other keywords still apply to null. Add null to 'enum' if it is meant to be accepted")
		}
	})
}
