package converter

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/pathcosttest"
	"github.com/erraggy/oastools/parser"
)

// pathCostCase is a document with a long name above many nodes, none of which a
// conversion to any of targets has much to report about.
type pathCostCase struct {
	name     string
	targets  []string
	template string
	// infoOnly is set where every issue is an info message, of which a strict
	// conversion that passes lists none.
	infoOnly bool
}

var (
	from2       = []string{"3.0.3", "3.1.0", "3.2.0"}
	from30      = []string{"2.0", "3.1.0", "3.2.0", "3.2.1"}
	from31      = []string{"2.0", "3.0.3", "3.2.0", "3.2.1"}
	from32      = []string{"2.0", "3.0.3", "3.1.0", "3.2.1"}
	from32Above = []string{"3.0.3", "3.1.0", "3.2.1"}
)

func pathCostCases() []pathCostCase {
	return []pathCostCase{
		{
			name: "OAS 2.0 parameters under a path", targets: from2,
			template: `swagger: "2.0"
info: {title: t, version: "1"}
host: a.example
schemes: [https]
paths:
  /LONG:
    parameters:
      - {name: sEACH, in: query, type: string}
    get:
      parameters:
        - {name: aEACH, in: query, type: array, items: {type: string, maxLength: 9}}
        - {name: hEACH, in: header, type: string}
      responses: {"200": {description: ok}}
`,
		},
		{
			name: "OAS 2.0 parameter references under a path", targets: from2,
			template: `swagger: "2.0"
info: {title: t, version: "1"}
host: a.example
schemes: [https]
parameters:
  pEACH: {name: pEACH, in: query, type: string}
paths:
  /LONG:
    get:
      parameters:
        - {$ref: '#/parameters/pEACH'}
      responses: {"200": {description: ok}}
`,
		},
		{
			name: "OAS 2.0 form fields under a path", targets: from2,
			template: `swagger: "2.0"
info: {title: t, version: "1"}
host: a.example
schemes: [https]
paths:
  /LONG:
    post:
      consumes: [multipart/form-data]
      parameters:
        - {name: fEACH, in: formData, type: array, items: {type: string}, collectionFormat: multi}
      responses: {"200": {description: ok}}
`,
		},
		{
			name: "OAS 2.0 headers of a response under a path", targets: from2,
			template: `swagger: "2.0"
info: {title: t, version: "1"}
host: a.example
schemes: [https]
paths:
  /LONG:
    get:
      responses:
        "200":
          description: ok
          headers:
            X-EACH: {type: array, items: {type: string}}
`,
		},
		{
			name: "OAS 2.0 headers under a response definition", targets: from2,
			template: `swagger: "2.0"
info: {title: t, version: "1"}
host: a.example
schemes: [https]
paths: {}
responses:
  LONG:
    description: ok
    headers:
      X-EACH: {type: string}
`,
		},
		{
			name: "OAS 2.0 properties under a definition", targets: from2,
			template: `swagger: "2.0"
info: {title: t, version: "1"}
host: a.example
schemes: [https]
paths: {}
definitions:
  LONG:
    type: object
    properties:
      pEACH: {type: object, properties: {a: {type: string}}}
`,
		},
		{
			name: "OAS 2.0 properties under a property of a body parameter", targets: from2,
			template: `swagger: "2.0"
info: {title: t, version: "1"}
host: a.example
schemes: [https]
paths: {}
parameters:
  body:
    name: body
    in: body
    schema:
      type: object
      properties:
        LONG:
          type: object
          properties:
            pEACH: {type: string}
`,
		},
		{
			name: "parameters under a path", targets: from30,
			template: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /LONG:
    parameters:
      - {name: sEACH, in: query, schema: {type: string}}
    get:
      parameters:
        - {name: aEACH, in: query, style: form, explode: false, schema: {type: array, items: {type: string}}}
        - {name: hEACH, in: header, schema: {type: string}}
      responses: {"200": {description: ok}}
`,
		},
		{
			name: "parameter references under a path", targets: from31,
			template: `openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /LONG:
    get:
      parameters:
        - {$ref: '#/components/parameters/pEACH'}
      responses: {"200": {description: ok}}
components:
  parameters:
    pEACH: {name: pEACH, in: query, schema: {type: string}}
`,
		},
		{
			name: "parameters with a schema read from a component under a path", targets: from30,
			template: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /LONG:
    get:
      parameters:
        - {name: pEACH, in: query, schema: {allOf: [{$ref: '#/components/schemas/S'}, {maxLength: 9}]}}
      responses: {"200": {description: ok}}
components:
  schemas:
    S: {type: string, properties: {a: {type: string}}}
`,
		},
		{
			name: "headers of a response under a path", targets: from31,
			template: `openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /LONG:
    get:
      responses:
        "200":
          description: ok
          headers:
            X-EACH: {schema: {type: array, items: {type: string}}}
`,
		},
		{
			name: "headers under a response", targets: from30,
			template: `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  responses:
    LONG:
      description: ok
      headers:
        X-EACH: {schema: {type: string}}
`,
		},
		{
			name: "properties under a header of a response", targets: from31,
			template: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  responses:
    R:
      description: ok
      headers:
        LONG:
          schema:
            type: object
            properties:
              pEACH: {type: string}
`,
		},
		{
			name: "properties under a schema", targets: from30,
			template: `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    LONG:
      type: object
      properties:
        pEACH: {type: object, properties: {a: {type: string}}}
`,
		},
		{
			name: "allOf members under a schema", targets: from31,
			template: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    LONG:
      allOf:
        - {type: object, properties: {pEACH: {type: string}}}
`,
		},
		{
			name: "properties under a property", targets: from31,
			template: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    S:
      type: object
      properties:
        LONG:
          type: object
          properties:
            pEACH: {type: object, properties: {a: {type: string}}}
`,
		},
		{
			name: "properties under a parameter definition", targets: from30,
			template: `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  parameters:
    LONG:
      name: p
      in: query
      schema:
        type: string
        properties:
          pEACH: {type: string}
`,
		},
		{
			name: "parameters with content under a path", targets: from32Above,
			template: `openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /LONG:
    get:
      parameters:
        - {name: pEACH, in: query, content: {application/json: {schema: {type: string}}}}
      responses: {"200": {description: ok}}
`,
		},
		{
			name: "media types under a request body", targets: from31,
			template: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  requestBodies:
    LONG:
      content:
        application/json: {schema: {type: string}}
        text/xEACH: {schema: {type: string}}
`,
		},
		{
			name: "properties under a media type of a request body", targets: from30,
			template: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /p:
    post:
      requestBody:
        content:
          text/LONG:
            schema:
              type: object
              properties:
                pEACH: {type: string}
      responses: {"200": {description: ok}}
`,
		},
		{
			name: "a header component with content", targets: from32Above,
			template: `openapi: 3.2.0
info: {title: t, version: "1"}
paths: {}
components:
  headers:
    LONG:
      content:
        text/xEACH: {schema: {type: string}}
`,
		},
		{
			name: "encodings under a media type component", targets: []string{"3.2.1"},
			template: `openapi: 3.2.0
info: {title: t, version: "1"}
paths: {}
components:
  mediaTypes:
    LONG:
      schema: {type: object, properties: {a: {type: string}}}
      encoding:
        eEACH: {headers: {X-A: {schema: {type: string}}}}
`,
		},
		{
			name: "operations under a path item component", targets: []string{"3.2.1"},
			template: `openapi: 3.2.0
info: {title: t, version: "1"}
paths: {}
components:
  pathItems:
    LONG:
      additionalOperations:
        MEACH:
          parameters: [{name: c, in: cookie, schema: {type: string}}]
          responses: {"200": {description: ok}}
`,
		},
		{
			name: "operations under a webhook", targets: []string{"3.2.1"},
			template: `openapi: 3.2.0
info: {title: t, version: "1"}
webhooks:
  LONG:
    additionalOperations:
      MEACH:
        parameters: [{name: c, in: cookie, schema: {type: string}}]
        responses: {"200": {description: ok}}
`,
		},
		{
			name: "parameters under a webhook", targets: from31,
			template: `openapi: 3.1.0
info: {title: t, version: "1"}
webhooks:
  LONG:
    post:
      parameters:
        - {name: pEACH, in: cookie, schema: {type: string}}
      responses: {"200": {description: ok}}
`,
		},
		{
			name: "expressions under a callback component", targets: from31,
			template: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  callbacks:
    LONG:
      'https://a.example/EACH': {post: {parameters: [{name: c, in: cookie, schema: {type: string}}], responses: {"200": {description: ok}}}}
`,
		},
		{
			name: "parameters under a callback expression", targets: from31,
			template: `openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /p:
    get:
      responses: {"200": {description: ok}}
      callbacks:
        onEvent:
          'https://a.example/LONG':
            post:
              parameters:
                - {name: pEACH, in: cookie, schema: {type: string}}
              responses: {"200": {description: ok}}
`,
		},
		{
			name: "OAS 3.2 parameters under a callback expression", targets: []string{"3.0.3", "3.1.0"},
			template: `openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /p:
    post:
      responses: {"200": {description: ok}}
      callbacks:
        onEvent:
          'https://a.example/LONG':
            post:
              parameters:
                - {name: pEACH, in: query, schema: {type: string}}
              responses: {"200": {description: ok}}
`,
		},
		{
			name: "callbacks under a path", targets: from30,
			template: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /LONG:
    get:
      responses: {"200": {description: ok}}
      callbacks:
        cEACH: {'https://a.example': {post: {responses: {"200": {description: ok}}}}}
`,
		},
		{
			name: "security requirements under a path", targets: from31,
			template: `openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /LONG:
    get:
      security:
        - {kEACH: []}
      responses: {"200": {description: ok}}
components:
  securitySchemes:
    kEACH: {type: apiKey, name: kEACH, in: header}
`,
		},
		{
			name: "server variables under a path", targets: from32,
			template: `openapi: 3.2.0
info: {title: t, version: "1"}
servers: [{url: 'https://a.example/v'}]
paths:
  /LONG:
    get:
      servers:
        - {url: 'https://a.example/v', variables: {vEACH: {default: d}}}
      responses: {"200": {description: ok}}
`,
		},
	}
}

func parsePathCost(t *testing.T, doc []byte) *parser.ParseResult {
	t.Helper()
	result, err := parser.ParseWithOptions(parser.WithBytes(doc), parser.WithSourceMap(true))
	require.NoError(t, err)
	require.Empty(t, result.Errors)
	return result
}

// parsedOnce returns parsePathCost remembering each document, since every target
// and mode of a case converts the same two and a conversion writes to neither.
func parsedOnce(t *testing.T) func(doc []byte) *parser.ParseResult {
	parsed := make(map[string]*parser.ParseResult)
	return func(doc []byte) *parser.ParseResult {
		if parsed[string(doc)] == nil {
			parsed[string(doc)] = parsePathCost(t, doc)
		}
		return parsed[string(doc)]
	}
}

// A conversion visits every parameter, header, response and schema, and none of
// them may cost a copy of the names above it.
func TestAConversionCostsNoPathTextPerNode(t *testing.T) {
	modes := []struct {
		name string
		set  func(*Converter)
	}{
		{"default", func(*Converter) {}},
		{"strict without info", func(c *Converter) { c.StrictMode, c.IncludeInfo = true, false }},
		{"extensions beside a ref", func(c *Converter) { c.ApplyExtensionsBesideRef = true }},
	}
	for _, tt := range pathCostCases() {
		parse := parsedOnce(t)
		for _, target := range tt.targets {
			for _, mode := range modes {
				t.Run(tt.name+"/to "+target+"/"+mode.name, func(t *testing.T) {
					pathcosttest.Check(t, tt.template, 0, func(doc []byte) func() {
						parsed := parse(doc)
						return func() {
							c := New()
							c.SourceMap = parsed.SourceMap
							mode.set(c)
							result, err := c.ConvertParsed(*parsed, target)
							if !c.StrictMode {
								require.NoError(t, err)
							}
							require.NotNil(t, result)
							for _, issue := range result.Issues[min(len(result.Issues), 12):] {
								require.Fail(t, "the document has an issue for each node", "%s", issue.Message)
							}
						}
					})
				})
			}
		}
	}
}

// issueCostCases are documents with an issue, or several, for each of many nodes
// under a long name.
func issueCostCases() []pathCostCase {
	return []pathCostCase{
		{
			name: "OAS 2.0 nested arrays in parameters under a path", targets: []string{"3.0.3", "3.1.0"},
			template: `swagger: "2.0"
info: {title: t, version: "1"}
host: a.example
schemes: [https]
paths:
  /LONG:
    get:
      parameters:
        - {name: pEACH, in: query, type: array, items: {type: array, items: {type: string}}}
      responses: {"200": {description: ok}}
`,
		},
		{
			name: "OAS 2.0 bounds with no value on Items Objects under a path", targets: []string{"3.1.0"},
			template: `swagger: "2.0"
info: {title: t, version: "1"}
host: a.example
schemes: [https]
paths:
  /LONG:
    get:
      parameters:
        - {name: pEACH, in: query, type: array, items: {type: integer, exclusiveMaximum: true}}
      responses: {"200": {description: ok}}
`,
		},
		{
			name: "OAS 2.0 extensions of the headers under a response", targets: []string{"3.0.3"}, infoOnly: true,
			template: `swagger: "2.0"
info: {title: t, version: "1"}
host: a.example
schemes: [https]
paths: {}
responses:
  LONG:
    description: ok
    headers:
      X-EACH: {type: string, x-deprecated: true}
`,
		},
		{
			name: "OAS 2.0 form fields under a path", targets: []string{"3.0.3"},
			template: `swagger: "2.0"
info: {title: t, version: "1"}
host: a.example
schemes: [https]
paths:
  /LONG:
    post:
      consumes: [multipart/form-data]
      parameters:
        - {name: fEACH, in: formData, type: string, allowEmptyValue: true}
      responses: {"200": {description: ok}}
`,
		},
		{
			name: "OAS 2.0 extensions under a definition, changed deepest last", targets: []string{"3.0.3", "3.1.0"}, infoOnly: true,
			template: `swagger: "2.0"
info: {title: t, version: "1"}
host: a.example
schemes: [https]
paths: {}
definitions:
  LONG:
    allOf:
      - {type: string, title: mEACH, x-nullable: true}
`,
		},
		{
			name: "OAS 2.0 names of the servers under a path", targets: []string{"3.0.3"},
			template: `swagger: "2.0"
info: {title: t, version: "1"}
host: a.example
schemes: [https]
paths:
  /LONG:
    x-servers:
      - {url: 'https://a.example/EACH', name: n}
    get: {responses: {"200": {description: ok}}}
`,
		},
		{
			name: "cookie parameters under a path", targets: []string{"2.0"},
			template: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /LONG:
    get:
      parameters:
        - {name: pEACH, in: cookie, schema: {type: string}}
      responses: {"200": {description: ok}}
`,
		},
		{
			name: "parameters with a flag read from a component under a path", targets: []string{"2.0"},
			template: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /LONG:
    get:
      parameters:
        - {name: pEACH, in: query, schema: {allOf: [{$ref: '#/components/schemas/S'}]}}
      responses: {"200": {description: ok}}
components:
  schemas:
    S: {type: string, nullable: true}
`,
		},
		{
			name: "parameters reading a component with a report of its own under a path", targets: []string{"2.0"},
			template: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /LONG:
    get:
      parameters:
        - {name: pEACH, in: query, schema: {$ref: '#/components/schemas/S'}}
      responses: {"200": {description: ok}}
components:
  schemas:
    S: {type: string, properties: {a: {discriminator: {propertyName: k, mapping: {b: c}}}}}
`,
		},
		{
			name: "keywords under a property of a parameter that has a flag", targets: []string{"2.0"},
			template: `openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /p:
    get:
      parameters:
        - name: q
          in: query
          schema:
            type: string
            writeOnly: true
            properties:
              LONG:
                allOf:
                  - {title: mEACH, contains: {type: string}}
      responses: {"200": {description: ok}}
`,
		},
		{
			name: "nullable under a schema, changed deepest last", targets: []string{"2.0", "3.1.0"}, infoOnly: true,
			template: `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    LONG:
      allOf:
        - {type: string, title: mEACH, nullable: true}
`,
		},
		{
			name: "type lists under a schema, changed deepest last", targets: []string{"2.0", "3.0.3"}, infoOnly: true,
			template: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    LONG:
      allOf:
        - {type: [string, 'null'], title: mEACH}
`,
		},
		{
			name: "null members under a schema, each spelled as an enum", targets: []string{"3.0.3"}, infoOnly: true,
			template: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    LONG:
      anyOf:
        - {type: 'null'}
        - {type: 'null', title: mEACH}
`,
		},
		{
			name: "keywords beside a $ref under a schema", targets: []string{"2.0", "3.0.3"}, infoOnly: true,
			template: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    LONG:
      allOf:
        - {$ref: '#/components/schemas/T', maxLength: 5, title: mEACH}
    T: {type: string}
`,
		},
		{
			name: "ignored keywords beside a $ref under a schema", targets: []string{"3.1.0"},
			template: `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    LONG:
      allOf:
        - {$ref: '#/components/schemas/T', maxLength: 5, title: mEACH}
    T: {type: string}
`,
		},
		{
			name: "readOnly with writeOnly under a schema", targets: []string{"3.0.3"},
			template: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    LONG:
      allOf:
        - {type: string, title: mEACH, readOnly: true, writeOnly: true}
`,
		},
		{
			name: "tuples and the unevaluatedItems beside them under a schema", targets: []string{"3.0.3"},
			template: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    LONG:
      allOf:
        - {type: array, title: mEACH, prefixItems: [{type: string}], unevaluatedItems: false}
`,
		},
		{
			name: "bounds with no value under a schema", targets: []string{"3.1.0"},
			template: `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    LONG:
      allOf:
        - {type: number, title: mEACH, exclusiveMaximum: true}
`,
		},
		{
			name: "schema keywords under a schema", targets: []string{"2.0"},
			template: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    LONG:
      properties:
        pEACH: {type: array, contains: {type: string}}
`,
		},
		{
			name: "boolean positions of a tuple under a schema", targets: []string{"2.0"},
			template: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    LONG:
      type: array
      prefixItems:
        - {title: mEACH}
        - false # EACH
`,
		},
		{
			name: "media types with an itemSchema under a request body", targets: []string{"2.0", "3.1.0"},
			template: `openapi: 3.2.0
info: {title: t, version: "1"}
paths: {}
components:
  requestBodies:
    LONG:
      content:
        text/xEACH: {itemSchema: {type: string}}
`,
		},
		{
			name: "info messages and warnings under a schema", targets: []string{"2.0"},
			template: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    LONG:
      allOf:
        - {type: [string, 'null'], title: mEACH}
      anyOf:
        - {type: array, title: mEACH, contains: {type: string}}
`,
		},
		{
			name: "operations under a path", targets: []string{"2.0"},
			template: `openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /LONG:
    additionalOperations:
      MEACH: {responses: {"200": {description: ok}}}
`,
		},
		{
			name: "operations with no response under a webhook", targets: []string{"3.0.3"},
			template: `openapi: 3.2.0
info: {title: t, version: "1"}
webhooks:
  LONG:
    additionalOperations:
      MEACH: {summary: sEACH}
`,
		},
		{
			name: "callbacks with a cookie parameter under a path", targets: []string{"3.2.1"},
			template: `openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /LONG:
    get:
      responses: {"200": {description: ok}}
      callbacks:
        cEACH: {'https://a.example': {post: {parameters: [{name: c, in: cookie, explode: false, schema: {type: string}}], responses: {"200": {description: ok}}}}}
`,
		},
		{
			name: "security requirements under a path", targets: []string{"2.0"},
			template: `openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /LONG:
    get:
      security:
        - {kEACH: []}
      responses: {"200": {description: ok}}
components:
  securitySchemes:
    kEACH: {type: mutualTLS}
`,
		},
		{
			name: "server variables under a path", targets: []string{"2.0"},
			template: `openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: 'https://a.example/v'}]
paths:
  /LONG:
    get:
      servers:
        - {url: 'https://a.example/{vEACH}', variables: {vEACH: {default: v}}}
      responses: {"200": {description: ok}}
`,
		},
		{
			name: "references under a path to what is not converted", targets: []string{"2.0"},
			template: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /p:
    get:
      callbacks: {c: {'https://a.example': {post: {requestBody: {content: {text/plain: {schema: {type: string}}}}, responses: {"200": {description: ok}}}}}}
      responses: {"200": {description: ok}}
  /LONG:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema:
                allOf:
                  - {title: mEACH, properties: {a: {$ref: '#/paths/~1p/get/callbacks/c/https:~1~1a.example/post/requestBody/content/text~1plain/schema'}}}
`,
		},
	}
}

// The author of a document chooses how many issues it has and how long the path
// to each is. Those past what the result keeps are counted, and cost none of the
// path's text, in whatever order a pass finds them.
func TestIssuesPastTheLimitCostNoPathText(t *testing.T) {
	const kept = 5
	modes := []struct {
		name string
		set  func(*Converter)
	}{
		{"default", func(*Converter) {}},
		{"strict without info", func(c *Converter) { c.StrictMode, c.IncludeInfo = true, false }},
	}
	for _, tt := range issueCostCases() {
		parse := parsedOnce(t)
		for _, target := range tt.targets {
			for _, mode := range modes {
				if mode.name != "default" && tt.infoOnly {
					continue
				}
				t.Run(tt.name+"/to "+target+"/"+mode.name, func(t *testing.T) {
					convert := func(parsed *parser.ParseResult, limit int) *ConversionResult {
						c := New()
						c.MaxIssues = limit
						mode.set(c)
						result, err := c.ConvertParsed(*parsed, target)
						if !c.StrictMode {
							require.NoError(t, err)
						}
						require.NotNil(t, result)
						return result
					}
					// A list that is not in order as it is found takes a few more.
					pathcosttest.Check(t, tt.template, 64, func(doc []byte) func() {
						parsed := parse(doc)
						return func() { convert(parsed, kept) }
					})

					// A long path is held and offered later than a short one.
					names := []string{"LONG", pathcosttest.LongName()}
					if testing.Short() {
						names = names[:1]
					}
					for _, name := range names {
						parsed := parse(pathcosttest.Document(tt.template, name, pathcosttest.Count))
						all, few := convert(parsed, -1), convert(parsed, kept)
						require.GreaterOrEqual(t, len(all.Issues), pathcosttest.Count, "the document has too few issues")
						want := slices.Clone(all.Issues)
						if mode.name != "default" {
							// Only the info messages the others leave room for are kept.
							slices.SortStableFunc(want, compareInfoLast)
						}
						want = want[:kept]
						slices.SortStableFunc(want, compareIssues)
						assert.True(t, slices.Equal(want, few.Issues), "the first issues are kept, whatever the limit")
						assert.Equal(t, len(all.Issues)-kept, few.OmittedIssues)
						assert.Equal(t, [3]int{all.InfoCount, all.WarningCount, all.CriticalCount},
							[3]int{few.InfoCount, few.WarningCount, few.CriticalCount})
					}
				})
			}
		}
	}
}

// limited returns a converter keeping that many issues, however long they are.
func limited(kept int) *Converter {
	c := New()
	c.MaxIssues, c.MaxIssueBytes = kept, -1
	c.issues = c.newKeeper()
	return c
}

func TestHeldIssuesAreOfferedOnceTheyHoldMuchText(t *testing.T) {
	const kept, visited = 3, 20
	c, result := limited(kept), &ConversionResult{}
	context := strings.Repeat("c", 1<<20)
	base := docpath.RouteOf(strings.Repeat("a", 2*heldPathLen))
	found := make([]placedSchema, 0, visited)
	for i := range visited {
		found = append(found, placedSchema{&parser.Schema{}, base.At("allOf", i)})
	}
	// The first cut is what gives the later issues something to come before.
	for i := range 2*kept + 1 {
		c.addInfoWithContext(result, docpath.RouteOf("z").Index(i), "m", "")
	}
	most := 0
	c.eachBackward(found, result, func(p placedSchema) {
		require.NotNil(t, c.held)
		c.addInfoWithContext(result, p.at, "m", context)
		most = max(most, c.held.bytes)
	})
	assert.Nil(t, c.held, "an issue added after the pass is not held")
	assert.Greater(t, most, 1<<20)
	assert.LessOrEqual(t, most, maxHeldBytes+2<<20)

	c.finishIssues(result)
	paths := make([]string, 0, kept)
	for _, issue := range result.Issues {
		paths = append(paths, issue.Path)
	}
	assert.Equal(t, []string{base.At("allOf", 0).String(), base.At("allOf", 1).String(), base.At("allOf", 2).String()}, paths)
	assert.Equal(t, 2*kept+1+visited, result.InfoCount)
	assert.Equal(t, result.InfoCount-kept, result.OmittedIssues)
}

// Many issues at one place share its text, both those that reach it by one Route
// and, once the list was cut, those that made a Route each.
func TestIssuesAtOnePlaceShareItsText(t *testing.T) {
	pathcosttest.SkipInRaceBuild(t)
	long := pathcosttest.LongName()
	for _, tt := range []struct {
		name string
		kept int
		each bool
	}{
		{"one Route, all kept", 1000, false},
		{"a Route each, two kept", 2, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cost := pathcosttest.Allocated(func() {
				c, result := limited(tt.kept), &ConversionResult{}
				at := docpath.RouteOf(long).Field("x")
				for i := range 300 {
					if tt.each {
						at = docpath.RouteOf(long).Field("x")
					}
					// Each sorts before the one added last.
					c.addInfoWithContext(result, at, "m["+strconv.Itoa(300-i)+"]", "")
				}
				c.finishIssues(result)
				assert.Equal(t, long+".x", result.Issues[0].Path)
				assert.Equal(t, "m[1]", result.Issues[0].Message)
			})
			assert.Less(t, cost, uint64(20*len(long)))
		})
	}
}
