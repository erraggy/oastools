package fixer

import (
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/internal/pathcosttest"
	"github.com/erraggy/oastools/parser"
)

// Each document puts a long name above many nodes that need no fix and hold no
// reference, one for each place a pass or the collection of references walks.
var pathCostDocuments = []struct{ name, template string }{
	{"OAS 3 parameters under a path", `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /LONG:
    get:
      parameters:
        - {name: pEACH, in: query, schema: {type: string}}
      responses: {"200": {description: ok}}
`},
	{"OAS 3.2 custom method in many path items", `openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /first: &item
    additionalOperations:
      LONG:
        parameters: [{name: p, in: query, schema: {type: string}}]
        responses: {"200": {description: ok}}
  /pEACH: *item
webhooks:
  first: *item
  hEACH: *item
`},
	{"OAS 3 path item parameters", `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /LONG:
    parameters:
      - {name: pEACH, in: query, content: {text/plain: {schema: {type: string}}}}
    get: {responses: {"200": {description: ok}}}
`},
	{"OAS 3 operations under a path", `openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /LONG:
    additionalOperations:
      MEACH: {operationId: opEACH, requestBody: {content: {text/plain: {}}}, responses: {"200": {description: ok}, default: {description: other}}}
`},
	{"OAS 3 parameters under a method", `openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /pets:
    additionalOperations:
      LONG:
        parameters:
          - {name: pEACH, in: query, schema: {type: string}}
        responses: {"200": {description: ok}}
`},
	{"OAS 3 parameters under a webhook", `openapi: 3.1.0
info: {title: t, version: "1"}
webhooks:
  LONG:
    post:
      parameters:
        - {name: pEACH, in: query, schema: {type: string}}
      responses: {"200": {description: ok}}
`},
	{"OAS 3 parameters under a callback", `openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /pets:
    post:
      callbacks:
        event:
          http://h/LONG:
            post:
              parameters:
                - {name: pEACH, in: query, schema: {type: string}}
              responses: {"200": {description: ok}}
      responses: {"200": {description: ok}}
`},
	{"OAS 3 callbacks under a path", `openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /LONG:
    post:
      callbacks:
        cEACH: {"http://h/x": {post: {operationId: opEACH, parameters: [{name: p, in: query, schema: {type: string}}], responses: {"200": {description: ok}}}}}
      responses: {"200": {description: ok}}
`},
	{"OAS 3 parameters under a reusable path item", `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  pathItems:
    LONG:
      post:
        parameters:
          - {name: pEACH, in: query, schema: {type: string}}
        responses: {"200": {description: ok}}
`},
	{"OAS 3 media types and headers under a response", `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  responses:
    LONG:
      description: ok
      headers:
        hEACH: {schema: {type: string}}
      content:
        application/vEACH: {schema: {type: string}, example: 1}
      links:
        lEACH: {operationId: x}
`},
	{"OAS 3 properties under a response header", `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /pets:
    get:
      responses:
        "200":
          description: ok
          headers:
            LONG:
              schema:
                type: object
                properties:
                  pEACH: {type: string}
`},
	{"OAS 3 properties under a media type name", `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /pets:
    post:
      requestBody:
        content:
          LONG:
            schema:
              type: object
              properties:
                pEACH: {type: string}
      responses: {"200": {description: ok}}
`},
	{"OAS 3 properties under a schema", `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    LONG:
      type: object
      properties:
        pEACH: {type: array, items: {type: string}}
`},
	{"OAS 3 members under a schema", `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    LONG:
      allOf:
        - {title: tEACH, not: {type: string}}
      anyOf:
        - {title: tEACH, if: {type: string}, then: {minLength: 1}, else: {type: number}}
      oneOf:
        - {title: tEACH, contains: {type: string}, propertyNames: {type: string}}
      prefixItems:
        - {title: tEACH, contentSchema: {type: string}, additionalProperties: {type: string}}
`},
	{"OAS 3 schemas under a keyword's key", `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    A:
      patternProperties:
        LONG:
          $defs:
            dEACH: {unevaluatedItems: {type: string}}
      $defs:
        LONG:
          dependentSchemas:
            dEACH: {unevaluatedProperties: {type: string}}
      dependentSchemas:
        LONG:
          patternProperties:
            dEACH: {type: array, items: {type: string}}
`},
	{"OAS 3 properties under a property", `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    A:
      type: object
      properties:
        LONG:
          type: object
          properties:
            pEACH: {type: string}
`},
	{"OAS 3 media types under a parameter component", `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  parameters:
    LONG:
      name: p
      in: query
      content:
        application/vEACH: {schema: {type: string}}
`},
	{"OAS 3 media types under a header component", `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  headers:
    LONG:
      content:
        application/vEACH: {schema: {type: string}}
`},
	{"OAS 3 media types under a request body component", `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  requestBodies:
    LONG:
      content:
        application/vEACH: {schema: {type: string}}
`},
	{"OAS 3 expressions under a callback component", `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  callbacks:
    LONG:
      http://h/cEACH: {post: {parameters: [{name: p, in: query, schema: {type: string}}], responses: {"200": {description: ok}}}}
`},
	{"OAS 3 parameters under a callback and its expression", `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /pets:
    post:
      callbacks:
        LONG:
          http://h/LONG:
            post:
              parameters:
                - {name: pEACH, in: query, schema: {type: string}}
              responses: {"200": {description: ok}}
      responses: {"200": {description: ok}}
`},
	{"OAS 3 parameters under a path item component", `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  pathItems:
    LONG:
      get:
        parameters:
          - {name: pEACH, in: query, schema: {type: string}}
        responses: {"200": {description: ok}}
`},
	{"OAS 3 encodings under a media type component", `openapi: 3.2.0
info: {title: t, version: "1"}
paths: {}
components:
  mediaTypes:
    LONG:
      itemSchema: {type: object, properties: {p: {type: string}}}
      encoding:
        eEACH: {headers: {h: {schema: {type: string}}}, encoding: {inner: {headers: {h: {schema: {type: string}}}}}}
      prefixEncoding:
        - {headers: {hEACH: {schema: {type: string}}}}
      examples:
        xEACH: {value: 1}
`},
	{"OAS 3 headers under an encoding", `openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /pets:
    post:
      requestBody:
        content:
          multipart/form-data:
            encoding:
              LONG:
                headers:
                  hEACH: {schema: {type: string}}
      responses: {"200": {description: ok}}
`},
	{"OAS 2 parameters under a path", `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /LONG:
    get:
      parameters:
        - {name: pEACH, in: query, type: array, items: {type: array, items: {type: string}}}
      responses: {"200": {description: ok}}
`},
	{"OAS 2 path item parameters", `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /LONG:
    parameters:
      - {name: pEACH, in: query, type: string}
    get: {responses: {"200": {description: ok}}}
`},
	{"OAS 2 responses under a path", `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /LONG:
    get:
      responses:
        "200": {description: ok}
        x-EACH: {description: ok}
      parameters:
        - {name: bEACH, in: body, schema: {type: string}}
`},
	{"OAS 2 properties under a definition", `swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  LONG:
    type: object
    properties:
      pEACH: {type: array, items: {type: string}}
`},
	{"OAS 2 properties under a property", `swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  A:
    type: object
    properties:
      LONG:
        type: object
        properties:
          pEACH: {type: string}
`},
	{"OAS 2 properties under a parameter definition", `swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
parameters:
  LONG:
    name: b
    in: body
    schema:
      type: object
      properties:
        pEACH: {type: string}
`},
	{"OAS 2 headers under a response definition", `swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
responses:
  LONG:
    description: ok
    schema: {type: string}
    headers:
      hEACH: {type: array, items: {type: string}}
`},
	{"OAS 2 tuple under a response header's path", `swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
responses:
  LONG:
    description: ok
    schema:
      type: array
      items:
        - {type: string, title: tEACH}
`},
}

// A run costs a name a fixed number of times however many nodes are below it.
func TestAFixRunCostsNoPathTextPerNode(t *testing.T) {
	for _, tt := range pathCostDocuments {
		t.Run(tt.name, func(t *testing.T) {
			for mode, opts := range map[string][]Option{
				"every fix":        {WithEnabledFixes()},
				"every fix, dry":   {WithEnabledFixes(), WithDryRun(true)},
				"the default ones": nil,
			} {
				t.Run(mode, func(t *testing.T) {
					pathcosttest.Check(t, tt.template, 0, func(doc []byte) func() {
						parsed := parseText(t, string(doc))
						return func() {
							_, err := FixWithOptions(append([]Option{WithParsed(parsed)}, opts...)...)
							require.NoError(t, err)
						}
					})
				})
			}
		})
	}
}

// collectAll collects the references of a parsed document.
func collectAll(t *testing.T, c *RefCollector, parsed *parser.ParseResult) {
	t.Helper()
	if doc, ok := parsed.OAS2Document(); ok {
		c.CollectOAS2(doc)
		return
	}
	doc, ok := parsed.OAS3Document()
	require.True(t, ok)
	c.CollectOAS3(doc)
}

// RefCollector gives out the text of the path to each reference, and writes none
// for a node that holds no reference.
func TestCollectingRefsCostsNoPathTextPerNode(t *testing.T) {
	for _, tt := range pathCostDocuments {
		t.Run(tt.name, func(t *testing.T) {
			pathcosttest.Check(t, tt.template, 0, func(doc []byte) func() {
				parsed := parseText(t, string(doc))
				return func() {
					c := NewRefCollector()
					collectAll(t, c, &parsed)
					require.Empty(t, c.Refs)
				}
			})
		})
	}
}

// The passes ask which references there are and never where, so a reference
// under a long name costs none of the name either.
func TestAFixRunCostsNoPathTextPerReference(t *testing.T) {
	for _, tt := range []struct{ name, template string }{
		{"OAS 3 under a path", `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /LONG:
    get:
      parameters:
        - {$ref: '#/components/parameters/P'}
        - {name: pEACH, in: query, schema: {$ref: '#/components/schemas/S'}, examples: {e: {$ref: '#/components/examples/E'}}}
      responses:
        "200":
          description: ok
          headers:
            hEACH: {$ref: '#/components/headers/H'}
components:
  parameters: {P: {name: p, in: query, schema: {type: string}}}
  headers: {H: {schema: {type: string}}}
  examples: {E: {value: 1}}
  schemas: {S: {type: string}}
`},
		{"OAS 3 in a schema", `openapi: 3.2.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    S: {type: string}
    LONG:
      anyOf:
        - {$ref: '#/components/schemas/S'}
        - {title: tEACH, $ref: '#/components/schemas/S'}
      discriminator:
        propertyName: p
        defaultMapping: S
        mapping:
          kEACH: '#/components/schemas/S'
`},
		{"OAS 3 components", `openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /LONG:
    post:
      requestBody: {$ref: '#/components/requestBodies/B'}
      callbacks:
        cEACH: {$ref: '#/components/callbacks/C'}
      responses:
        "200": {description: ok, links: {l: {$ref: '#/components/links/L'}}}
        x-EACH: {description: ok}
components:
  requestBodies: {B: {content: {text/plain: {}}}}
  callbacks: {C: {}}
  links: {L: {operationId: x}}
`},
		{"OAS 2 under a path", `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /LONG:
    get:
      parameters:
        - {name: bEACH, in: body, schema: {$ref: '#/definitions/S'}}
      responses: {"200": {$ref: '#/responses/R'}}
responses: {R: {description: ok}}
definitions: {S: {type: string}}
`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			pathcosttest.Check(t, tt.template, 0, func(doc []byte) func() {
				parsed := parseText(t, string(doc))
				return func() {
					_, err := FixWithOptions(WithParsed(parsed), WithEnabledFixes())
					require.NoError(t, err)
				}
			})
		})
	}
}

// rawSchemaMap is a schema as an untyped map, which only a document built in Go
// holds: one node for each place a map can hold another, count times.
func rawSchemaMap(count int) map[string]any {
	leaf := func() map[string]any { return map[string]any{"type": "string"} }
	list := func() []any {
		members := make([]any, count)
		for i := range members {
			members[i] = leaf()
		}
		return members
	}
	keyed := func() map[string]any {
		members := make(map[string]any, count)
		for i := range count {
			members["k"+strings.Repeat("k", i)] = leaf()
		}
		return members
	}
	m := map[string]any{}
	for _, key := range []string{"allOf", "anyOf", "oneOf", "prefixItems"} {
		m[key] = list()
	}
	for _, key := range []string{"properties", "dependentSchemas", "patternProperties", "$defs"} {
		m[key] = keyed()
	}
	for _, key := range []string{
		"items", "additionalProperties", "additionalItems", "unevaluatedProperties", "unevaluatedItems",
		"contentSchema", "not", "if", "then", "else", "contains", "propertyNames",
	} {
		m[key] = leaf()
	}
	return m
}

func TestCollectingRefsFromARawMapCostsNoPathTextPerNode(t *testing.T) {
	pathcosttest.SkipInRaceBuild(t)
	collect := func(name string) uint64 {
		doc := &parser.OAS3Document{Components: &parser.Components{Schemas: map[string]*parser.Schema{
			name: {Items: rawSchemaMap(20)},
		}}}
		return pathcosttest.Allocated(func() { NewRefCollector().CollectOAS3(doc) })
	}
	collect("s") // what a first run alone pays for
	short, long := collect("s"), collect(pathcosttest.LongName())
	// There are over 160 nodes.
	assert.Less(t, long, short+10*pathcosttest.NameLen)
}

// The author of a document chooses how many fixes it needs and how long the path
// to each is. Those past the limit are applied and counted, and cost none of the
// path's text.
func TestFixesPastTheLimitCostNoPathText(t *testing.T) {
	const limit = 3
	for _, tt := range []struct {
		name     string
		fixType  FixType
		count    int
		template string
	}{
		{"OAS 3 CSV enums under a path", FixTypeEnumCSVExpanded, 2 * pathcosttest.Count, `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /LONG:
    get:
      parameters:
        - {name: pEACH, in: query, schema: {type: integer, enum: ['1,2', 'a,b,3']}}
        - {name: qEACH, in: query, content: {text/plain: {schema: {type: integer, enum: ['1,2']}}}}
      responses: {"200": {description: ok}}
`},
		{"OAS 2 CSV enums under a path", FixTypeEnumCSVExpanded, 2 * pathcosttest.Count, `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /LONG:
    get:
      parameters:
        - {name: pEACH, in: query, type: array, items: {type: integer, enum: ['1,2']}}
      responses:
        "200":
          description: ok
          headers:
            hEACH: {type: integer, enum: ['1,2']}
`},
		{"nullable schemas under a path", FixTypeNullableReplaced, pathcosttest.Count, `openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /LONG:
    get:
      parameters:
        - {name: pEACH, in: query, schema: {type: string, nullable: true}}
      responses: {"200": {description: ok}}
`},
		{"OAS 3 path parameters that are not required", FixTypePathParameterNotRequired, pathcosttest.Count, `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /LONG:
    get:
      parameters:
        - {name: pEACH, in: path, schema: {type: string}}
      responses: {"200": {description: ok}}
`},
		{"OAS 2 path parameters that are not required", FixTypePathParameterNotRequired, pathcosttest.Count, `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /LONG:
    parameters:
      - {name: pEACH, in: path, type: string}
    get: {responses: {"200": {description: ok}}}
`},
		{"operations without the path's parameter", FixTypeMissingPathParameter, 2 * pathcosttest.Count, `openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /LONG/{a}/{b}:
    additionalOperations:
      MEACH: {responses: {"200": {description: ok}}}
`},
		{"operations with one operationId under a path", FixTypeDuplicateOperationId, pathcosttest.Count - 1, `openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /LONG:
    additionalOperations:
      MEACH: {operationId: same, responses: {"200": {description: ok}}}
`},
		{"operations with one operationId in many path items", FixTypeDuplicateOperationId, pathcosttest.Count, `openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /first: &item
    additionalOperations:
      LONG: {operationId: same, responses: {"200": {description: ok}}}
  /pEACH: *item
`},
		{"operations with one operationId under a webhook", FixTypeDuplicateOperationId, pathcosttest.Count - 1, `openapi: 3.2.0
info: {title: t, version: "1"}
webhooks:
  LONG:
    additionalOperations:
      MEACH: {operationId: same, responses: {"200": {description: ok}}}
`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			pathcosttest.Check(t, tt.template, 0, func(doc []byte) func() {
				enabled := []Option{WithParsed(parseText(t, string(doc))), WithEnabledFixes(tt.fixType)}
				all, err := FixWithOptions(append(enabled, WithMaxFixes(-1), WithMaxFixBytes(-1))...)
				require.NoError(t, err)
				require.Len(t, all.Fixes, tt.count)
				var got *FixResult
				t.Cleanup(func() {
					assert.Equal(t, all.Fixes[:limit], got.Fixes)
					assert.Equal(t, tt.count, got.FixCount)
					assert.Equal(t, tt.count-limit, got.OmittedFixes)
					assert.Equal(t, all.Document, got.Document)
				})
				return func() {
					got, err = FixWithOptions(append(enabled, WithMaxFixes(limit))...)
					require.NoError(t, err)
				}
			})
		})
	}
}

// Every parameter an operation is missing is added to one list, so the fixes for
// all of them share the text of its path.
func TestTheFixesOfOneParameterListShareItsPath(t *testing.T) {
	pathcosttest.SkipInRaceBuild(t)
	const count = 200
	parse := func(name string) parser.ParseResult {
		var path strings.Builder
		path.WriteString("/" + name)
		for i := range count {
			path.WriteString("/{p" + strconv.Itoa(i) + "}")
		}
		return parseText(t, `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  `+path.String()+`:
    get: {responses: {"200": {description: ok}}}
`)
	}
	cost := func(parsed parser.ParseResult) uint64 {
		return pathcosttest.Allocated(func() {
			result, err := FixWithOptions(WithParsed(parsed), WithEnabledFixes(FixTypeMissingPathParameter))
			require.NoError(t, err)
			require.Len(t, result.Fixes, count)
		})
	}
	short, long := parse("s"), parse(pathcosttest.LongName())
	cost(short) // what a first run alone pays for
	assert.Less(t, cost(long), cost(short)+pathcosttest.Copies*pathcosttest.NameLen)
}

// The rename of a schema follows each $ref to rewrite it and asks of no place
// where it is, so an encoding under a long name costs none of the name for the
// encodings it holds.
func TestRewritingRefsCostsNoPathTextPerEncoding(t *testing.T) {
	const template = `openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /p:
    post:
      requestBody:
        content:
          multipart/form-data:
            schema: {$ref: '#/components/schemas/Page[Pet]'}
            encoding:
              LONG:
                encoding:
                  eEACH: {headers: {X-H: {schema: {$ref: '#/components/schemas/Page[Pet]'}}}}
      responses:
        "200": {description: ok}
components:
  schemas:
    Page[Pet]: {type: object}
`
	pathcosttest.Check(t, template, 0, func(doc []byte) func() {
		parsed := parseText(t, string(doc))
		return func() {
			result, err := FixWithOptions(WithParsed(parsed), WithEnabledFixes(FixTypeRenamedGenericSchema))
			require.NoError(t, err)
			require.Equal(t, 1, result.FixCount)
			fixed, ok := result.Document.(*parser.OAS3Document)
			require.True(t, ok)
			held := fixed.Paths["/p"].Post.RequestBody.Content["multipart/form-data"].Encoding
			require.Len(t, held, 1)
			for _, enc := range held {
				require.Len(t, enc.Encoding, pathcosttest.Count)
				for _, inner := range enc.Encoding {
					assert.Equal(t, "#/components/schemas/Page_Pet_", inner.Headers["X-H"].Schema.Ref)
				}
			}
		}
	})
}
