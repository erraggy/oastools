package differ

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/internal/pathcosttest"
	"github.com/erraggy/oastools/parser"
)

// Every node of two documents is compared, and none of the comparisons may cost
// a copy of the names above it. Each document here has one long name over many
// nodes, and is compared with itself, so no path is written in the result.
func TestAComparisonCostsNoPathTextPerNode(t *testing.T) {
	for _, tt := range pathCostDocuments {
		t.Run(tt.name, func(t *testing.T) {
			for _, mode := range []DiffMode{ModeSimple, ModeBreaking} {
				pathcosttest.Check(t, tt.template, 0, func(doc []byte) func() {
					source := parsedDocument(t, doc)
					target := parsedDocument(t, doc)
					return func() {
						result, err := DiffWithOptions(WithSourceParsed(source), WithTargetParsed(target), WithMode(mode))
						require.NoError(t, err)
						assert.Empty(t, result.Changes)
					}
				})
			}
		})
	}
}

// A $ref written otherwise in every place is compared once for the pair it stands
// for, and a place whose component says the same is not reported, so neither
// writes its path.
func TestAChangedRefCostsNoPathTextPerPlace(t *testing.T) {
	const template = `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    LONG:
      properties:
        aEACH: {$ref: "#/components/schemas/Name"}
    A: {type: string}
    B: {type: string}
`
	pathcosttest.Check(t, template, 0, func(doc []byte) func() {
		source := parsedDocument(t, bytes.ReplaceAll(doc, []byte("/Name"), []byte("/A")))
		target := parsedDocument(t, bytes.ReplaceAll(doc, []byte("/Name"), []byte("/B")))
		return func() {
			result, err := DiffWithOptions(WithSourceParsed(source), WithTargetParsed(target), WithMode(ModeBreaking))
			require.NoError(t, err)
			assert.Empty(t, result.Changes)
		}
	})
}

func parsedDocument(t *testing.T, doc []byte) parser.ParseResult {
	parsed, err := parser.ParseWithOptions(parser.WithBytes(doc))
	require.NoError(t, err)
	require.Empty(t, parsed.Errors)
	return *parsed
}

var pathCostDocuments = []struct {
	name     string
	template string
}{
	{
		name: "path over parameters",
		template: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /LONG:
    get:
      parameters:
        - {name: pEACH, in: query, schema: {type: string}}
      responses:
        "200": {description: ok}
`,
	},
	{
		name: "path over responses",
		template: `openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /LONG:
    post:
      requestBody:
        content:
          application/vEACH: {schema: {type: string}, itemSchema: {type: string}}
      responses:
        "200":
          description: ok
          headers:
            hEACH: {schema: {type: string}}
          content:
            application/vEACH: {schema: {type: string}, itemSchema: {type: string}}
          links:
            lEACH: {operationId: a}
      callbacks:
        cEACH: {"https://host/hook": {post: {responses: {"200": {description: ok}}}}}
`,
	},
	{
		name: "path over operations of a path item",
		template: `openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /LONG:
    additionalOperations:
      XEACH: {responses: {"200": {description: ok}}}
`,
	},
	{
		name: "schema over subschemas",
		template: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    LONG:
      properties:
        aEACH: {type: array, items: {type: string}, additionalProperties: {type: string}}
      patternProperties:
        bEACH: {not: {type: string}, if: {type: string}, then: {type: string}, else: {type: string}}
      dependentSchemas:
        cEACH: {contains: {type: string}, propertyNames: {type: string}, contentSchema: {type: string}}
      $defs:
        dEACH: {prefixItems: [{type: string}], unevaluatedItems: {type: string}, unevaluatedProperties: {type: string}}
      allOf:
        - {title: tEACH, type: object}
      anyOf:
        - {title: tEACH, type: object}
      oneOf:
        - {title: tEACH, type: object}
`,
	},
	{
		name: "OAS 2.0 path and definition",
		template: `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /LONG:
    get:
      parameters:
        - {name: pEACH, in: query, type: string}
      responses:
        "200":
          description: ok
          headers:
            hEACH: {type: string}
definitions:
  LONG:
    properties:
      aEACH: {type: array, items: {type: string}}
`,
	},
	{
		name: "component names",
		template: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  parameters:
    LONG:
      name: p
      in: query
      content: {application/json: {schema: {properties: {a: {type: string}}}}}
  responses:
    LONG:
      description: ok
      content:
        application/vEACH: {schema: {type: string}}
`,
	},
}
