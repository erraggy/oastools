package validator

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/internal/pathcosttest"
	"github.com/erraggy/oastools/parser"
)

// The rules visit every node of a document, most of them more than once, and
// none of them may cost a copy of the names above it. Each document here has one
// long name over many nodes that nothing is wrong with, or next to nothing.
func TestAWalkCostsNoPathTextPerNode(t *testing.T) {
	modes := []struct {
		name string
		opts []Option
	}{
		{name: "defaults"},
		{name: "no warnings", opts: []Option{WithIncludeWarnings(false)}},
		{name: "strict", opts: []Option{WithStrictMode(true)}},
	}
	for _, tt := range pathCostDocuments {
		t.Run(tt.name, func(t *testing.T) {
			for _, mode := range modes {
				t.Run(mode.name, func(t *testing.T) {
					pathcosttest.Check(t, tt.template, 0, validating(t, mode.opts...))
				})
			}
		})
	}
}

// validating returns what parses a document and gives back the validation of it.
func validating(t *testing.T, opts ...Option) func(doc []byte) func() {
	return func(doc []byte) func() {
		parsed, err := parser.ParseWithOptions(parser.WithBytes(doc))
		require.NoError(t, err)
		all := append([]Option{WithParsed(*parsed)}, opts...)
		return func() {
			_, err := ValidateWithOptions(all...)
			require.NoError(t, err)
		}
	}
}

var pathCostDocuments = []struct {
	name     string
	template string
}{
	{
		name: "OAS 3 path over parameters",
		template: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /LONG:
    get:
      summary: s
      parameters:
        - {name: pEACH, in: query, schema: {type: string}}
      responses:
        "200": {description: ok}
`,
	},
	{
		name: "OAS 3.2 custom method in many path items",
		template: `openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /first: &item
    additionalOperations:
      LONG:
        summary: s
        callbacks: {c: {"https://host/hook": {get: {summary: s, responses: {"200": {description: ok}}}}}}
        responses: {"200": {description: ok}}
  /pEACH: *item
webhooks:
  first: *item
  hEACH: *item
components:
  pathItems:
    first: *item
    iEACH: *item
`,
	},
	{
		name: "OAS 3 path item over its own parameters",
		template: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /LONG:
    parameters:
      - {name: pEACH, in: query, example: 1, content: {text/plain: {schema: {type: string}, example: a}}}
    get:
      summary: s
      responses:
        "200": {description: ok}
`,
	},
	{
		name: "OAS 3 path over parameters with a value of the wrong type elsewhere",
		template: `openapi: 3.0.3
info: {title: t, version: "1", description: [not, a, string]}
paths:
  /LONG:
    get:
      summary: s
      parameters:
        - {name: pEACH, in: query, schema: {type: object, properties: {a: {type: string}}}}
      responses:
        "200": {description: ok}
`,
	},
	{
		name: "OAS 3 path over parameter references",
		template: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /LONG:
    get:
      summary: s
      parameters:
        - {$ref: "#/components/parameters/pEACH"}
      responses:
        "200": {description: ok}
components:
  parameters:
    pEACH: {name: pEACH, in: query, schema: {type: string}}
`,
	},
	{
		name: "OAS 3 path over the properties of a response",
		template: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /LONG:
    get:
      summary: s
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema:
                type: object
                properties:
                  pEACH: {type: string}
`,
	},
	{
		name: "OAS 3 path over the properties of a request body",
		template: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /LONG:
    post:
      summary: s
      requestBody:
        content:
          application/json:
            schema:
              type: object
              properties:
                pEACH: {type: string}
      responses:
        "200": {description: ok}
`,
	},
	{
		name: "OAS 3 path over response headers",
		template: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /LONG:
    get:
      summary: s
      responses:
        "200":
          description: ok
          headers:
            X-EACH: {schema: {type: string}, example: a}
`,
	},
	{
		name: "OAS 3 path over links",
		template: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /LONG:
    get:
      operationId: op
      summary: s
      responses:
        "200":
          description: ok
          links:
            lEACH: {operationId: op, parameters: {a: $response.body#/a}, requestBody: b}
`,
	},
	{
		name: "OAS 3 path over security requirements",
		template: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /LONG:
    get:
      summary: s
      security:
        - {key: []}
        - {key: [], kEACH: []}
      responses:
        "200": {description: ok}
components:
  securitySchemes:
    key: {type: apiKey, name: k, in: header}
    kEACH: {type: apiKey, name: k, in: header}
`,
	},
	{
		name: "OAS 3.2 path over additional operations",
		template: `openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /LONG:
    additionalOperations:
      MEACH: {summary: s, operationId: opEACH, responses: {"200": {description: ok}}}
`,
	},
	{
		name: "OAS 3.2 webhook over additional operations",
		template: `openapi: 3.2.0
info: {title: t, version: "1"}
webhooks:
  LONG:
    additionalOperations:
      MEACH: {summary: s, operationId: opEACH, responses: {"200": {description: ok}}}
`,
	},
	{
		name: "OAS 3.1 webhook over parameters",
		template: `openapi: 3.1.0
info: {title: t, version: "1"}
webhooks:
  LONG:
    post:
      summary: s
      parameters:
        - {name: pEACH, in: query, schema: {type: string}}
      responses:
        "200": {description: ok}
`,
	},
	{
		name: "OAS 3.1 component path item over parameters",
		template: `openapi: 3.1.0
info: {title: t, version: "1"}
components:
  pathItems:
    LONG:
      parameters:
        - {name: iEACH, in: query, schema: {type: string}}
      post:
        summary: s
        operationId: op
        parameters:
          - {name: pEACH, in: query, schema: {type: string}}
        responses:
          "200": {description: ok}
`,
	},
	{
		name: "OAS 3.0 component path item over path parameters",
		template: `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  pathItems:
    LONG:
      parameters:
        - {name: iEACH, in: path, required: true, schema: {type: string}}
`,
	},
	{
		name: "component schema over properties",
		template: `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    LONG:
      type: object
      properties:
        pEACH: {type: array, items: {type: string}, additionalProperties: {type: string}, not: {type: integer}}
`,
	},
	{
		name: "component schema over properties that are references",
		template: `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    LONG:
      type: object
      properties:
        pEACH: {$ref: "#/components/schemas/other"}
    other: {type: string}
`,
	},
	{
		name: "component schema over allOf",
		template: `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    LONG:
      allOf:
        - {type: object, title: tEACH}
`,
	},
	{
		name: "component schema over oneOf",
		template: `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    LONG:
      oneOf:
        - {type: object, title: tEACH}
`,
	},
	{
		name: "component schema over anyOf",
		template: `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    LONG:
      anyOf:
        - {type: object, title: tEACH}
`,
	},
	{
		name: "component schema over enum values",
		template: `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    LONG:
      type: string
      enum:
        - vEACH
`,
	},
	{
		name: "OAS 3.1 component schema over prefixItems",
		template: `openapi: 3.1.0
info: {title: t, version: "1"}
components:
  schemas:
    LONG:
      prefixItems:
        - {type: [string, "null"], title: tEACH}
`,
	},
	{
		name: "OAS 3.1 component schema over $defs",
		template: `openapi: 3.1.0
info: {title: t, version: "1"}
components:
  schemas:
    LONG:
      $defs:
        dEACH: {type: string, contains: {type: string}, if: {type: string}, unevaluatedItems: {type: string}}
`,
	},
	{
		name: "OAS 3.1 component schema over patternProperties",
		template: `openapi: 3.1.0
info: {title: t, version: "1"}
components:
  schemas:
    LONG:
      patternProperties:
        dEACH: {type: string, then: {type: string}, else: {type: string}, contentSchema: {type: string}}
`,
	},
	{
		name: "OAS 3.1 component schema over dependentSchemas",
		template: `openapi: 3.1.0
info: {title: t, version: "1"}
components:
  schemas:
    LONG:
      dependentSchemas:
        dEACH: {type: string, propertyNames: {type: string}, unevaluatedProperties: {type: string}}
`,
	},
	{
		name: "OAS 3.2 component schema over discriminators and xml",
		template: `openapi: 3.2.0
info: {title: t, version: "1"}
components:
  schemas:
    LONG:
      type: object
      properties:
        pEACH: {type: object, xml: {nodeType: element}, discriminator: {propertyName: k, defaultMapping: other}}
    other: {type: object}
`,
	},
	{
		name: "property over properties",
		template: `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    s:
      type: object
      properties:
        LONG:
          type: object
          properties:
            pEACH: {type: string}
`,
	},
	{
		name: "component parameter over properties and examples",
		template: `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  parameters:
    LONG:
      name: p
      in: query
      schema:
        type: object
        properties:
          pEACH: {type: string}
      examples:
        eEACH: {value: a}
`,
	},
	{
		name: "component response over headers",
		template: `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  responses:
    LONG:
      description: ok
      headers:
        X-EACH: {schema: {type: string}, examples: {e: {value: a}}}
`,
	},
	{
		name: "component header over properties and examples",
		template: `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  headers:
    LONG:
      schema:
        type: object
        properties:
          pEACH: {type: string}
      examples:
        eEACH: {value: a}
`,
	},
	{
		name: "component request body over media types",
		template: `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  requestBodies:
    LONG:
      content:
        application/vEACH: {schema: {type: string}, example: a}
`,
	},
	{
		name: "component callback over parameters",
		template: `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  callbacks:
    LONG:
      https://host/hook:
        post:
          summary: s
          parameters:
            - {name: pEACH, in: query, example: a, schema: {type: string}}
          responses:
            "200": {description: ok}
`,
	},
	{
		name: "component callback over expressions",
		template: `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  callbacks:
    LONG:
      https://host/hEACH:
        post:
          summary: s
          responses:
            "200": {description: ok}
`,
	},
	{
		name: "OAS 3.2 component media type over properties",
		template: `openapi: 3.2.0
info: {title: t, version: "1"}
components:
  mediaTypes:
    LONG:
      schema:
        type: object
        properties:
          pEACH: {type: string}
      examples:
        eEACH: {dataValue: a}
`,
	},
	{
		name: "OAS 3.2 component media type over encodings",
		template: `openapi: 3.2.0
info: {title: t, version: "1"}
components:
  mediaTypes:
    LONG:
      schema: {type: object}
      encoding:
        eEACH: {contentType: multipart/mixed, headers: {X-A: {schema: {type: string}}}, prefixEncoding: [{headers: {X-B: {schema: {type: string}}}}]}
`,
	},
	{
		name: "OAS 3.2 component media type over prefix encodings",
		template: `openapi: 3.2.0
info: {title: t, version: "1"}
components:
  mediaTypes:
    LONG:
      itemSchema: {type: object}
      prefixEncoding:
        - {contentType: text/EACH, headers: {X-A: {schema: {type: string}, example: a}}}
`,
	},
	{
		name: "component link over parameters",
		template: `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  links:
    LONG:
      operationId: op
      parameters:
        pEACH: $response.body#/a
`,
	},
	{
		name: "operation callback over parameters",
		template: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      summary: s
      responses:
        "200": {description: ok}
      callbacks:
        LONG:
          https://host/hook:
            post:
              summary: s
              parameters:
                - {name: pEACH, in: query, schema: {type: string}}
              requestBody: {content: {text/plain: {schema: {type: string}}}}
              responses:
                "200": {description: ok}
`,
	},
	{
		name: "callback expression over parameters",
		template: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      summary: s
      responses:
        "200": {description: ok}
      callbacks:
        c:
          https://host/LONG:
            post:
              summary: s
              parameters:
                - {name: pEACH, in: query, schema: {type: string}}
              responses:
                "200": {description: ok}
`,
	},
	{
		name: "path over callback references",
		template: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /LONG:
    get:
      summary: s
      responses:
        "200": {description: ok}
      callbacks:
        cEACH: {$ref: "#/components/callbacks/c"}
components:
  callbacks:
    c: {"https://host/hook": {post: {summary: s, responses: {"200": {description: ok}}}}}
`,
	},
	{
		name: "response header over properties",
		template: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      summary: s
      responses:
        "200":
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
		name: "media type over properties and examples",
		template: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      summary: s
      responses:
        "200":
          description: ok
          content:
            application/LONG:
              schema:
                type: object
                properties:
                  pEACH: {type: string}
              examples:
                eEACH: {value: a}
`,
	},
	{
		name: "request media type over encodings",
		template: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    post:
      summary: s
      requestBody:
        content:
          multipart/LONG:
            schema: {type: object}
            encoding:
              eEACH: {headers: {X-A: {schema: {type: string}, example: a}}}
      responses:
        "200": {description: ok}
`,
	},
	{
		name: "OAS 2 path over parameters",
		template: `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /LONG:
    parameters:
      - {name: iEACH, in: query, type: string}
    get:
      summary: s
      parameters:
        - {name: pEACH, in: query, type: array, items: {type: array, items: {type: string}}}
      responses:
        "200": {description: ok}
`,
	},
	{
		name: "OAS 2 path over the properties of a body and a response",
		template: `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /LONG:
    post:
      summary: s
      operationId: op
      parameters:
        - name: b
          in: body
          schema:
            type: object
            properties:
              pEACH: {type: string}
      responses:
        "200":
          description: ok
          schema:
            type: object
            properties:
              pEACH: {type: string}
`,
	},
	{
		name: "OAS 2 definition over properties",
		template: `swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  LONG:
    type: object
    properties:
      pEACH: {type: string}
`,
	},
	{
		name: "OAS 2 root parameter over properties",
		template: `swagger: "2.0"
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
`,
	},
	{
		name: "OAS 2 root response over headers",
		template: `swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
responses:
  LONG:
    description: ok
    headers:
      X-EACH: {type: array, items: {type: string}}
`,
	},
}

// The author of a document chooses how many issues it has as well. Those past
// what a result keeps are counted, and cost none of the text of the path, while
// the ones kept and every count stay what a run with no limit gives. Each list
// here is walked in order, so the first issues found are the ones kept.
func TestIssuesPastTheLimitCostNoPathText(t *testing.T) {
	const limit = 5
	tests := []struct {
		name     string
		template string
		// warnings is set when it is the warnings there are many of.
		warnings bool
		// copies is the bound for a case that has one of its own.
		copies int
	}{
		{
			name: "faults of parameters",
			template: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /LONG:
    get:
      summary: s
      parameters:
        - {name: pEACH, in: nowhere, schema: {type: string}}
      responses:
        "200": {description: ok}
`,
		},
		{
			name: "faults of parameters with a value of the wrong type elsewhere",
			template: `openapi: 3.0.3
info: {title: t, version: "1", description: [not, a, string]}
paths:
  /LONG:
    get:
      summary: s
      parameters:
        - {name: pEACH, in: nowhere, schema: {type: string}}
      responses:
        "200": {description: ok}
`,
		},
		{
			// The document is written out as JSON once, whatever the number of
			// references, for them to be looked for in it. That copies the name
			// for each object around it, and the encoder grows its buffers again
			// after each garbage collection, which empties the pool they are in.
			name:   "references that lead nowhere",
			copies: 64,
			template: `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    LONG:
      allOf:
        - {$ref: "#/components/schemas/xEACH"}
`,
		},
		{
			name: "security schemes nobody declared",
			template: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /LONG:
    get:
      summary: s
      security:
        - {none: []}
        - {none: [EACH]}
      responses:
        "200": {description: ok}
`,
		},
		{
			name: "operations with one operationId",
			template: `openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /LONG:
    additionalOperations:
      MEACH: {summary: s, operationId: op, responses: {"200": {description: ok}}}
`,
		},
		{
			name: "operations with one operationId in many path items",
			template: `openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /first: &item
    additionalOperations:
      LONG: {summary: s, operationId: op, responses: {"200": {description: ok}}}
  /pEACH: *item
`,
		},
		{
			name:     "enum values of the wrong type",
			warnings: true,
			template: `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    LONG:
      type: integer
      enum:
        - vEACH
`,
		},
		{
			// Every one of them is at the operation, so their messages order them.
			name:     "path parameters the template does not have",
			warnings: true,
			template: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /LONG:
    get:
      summary: s
      parameters:
        - {name: pEACH, in: path, required: true, schema: {type: string}}
      responses:
        "200": {description: ok}
`,
		},
		{
			name: "fields the version does not have",
			template: `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  parameters:
    LONG:
      name: p
      in: query
      schema: {type: string}
      examples:
        eEACH: {serializedValue: a}
`,
		},
		{
			name: "faults of OAS 2 parameters",
			template: `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /LONG:
    get:
      summary: s
      parameters:
        - {name: pEACH, in: query}
      responses:
        "200": {description: ok}
`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pathcosttest.Check(t, tt.template, tt.copies, validating(t, WithMaxIssues(limit)))

			doc := string(pathcosttest.Document(tt.template, "s", pathcosttest.Count))
			all := validateWith(t, doc, WithMaxIssues(-1), WithMaxIssueBytes(-1))
			got := validateWith(t, doc, WithMaxIssues(limit))
			many := all.Errors
			if tt.warnings {
				many = all.Warnings
			}
			require.GreaterOrEqual(t, len(many), pathcosttest.Count-1)
			assert.Equal(t, all.Errors[:min(limit, len(all.Errors))], got.Errors)
			assert.Equal(t, all.Warnings[:min(limit, len(all.Warnings))], got.Warnings)
			assert.Equal(t, all.ErrorCount, got.ErrorCount)
			assert.Equal(t, all.WarningCount, got.WarningCount)
			assert.Equal(t, all.ErrorCount-len(got.Errors), got.OmittedErrors)
			assert.Equal(t, all.WarningCount-len(got.Warnings), got.OmittedWarnings)
			assert.Equal(t, all.Valid, got.Valid)
		})
	}
}

// The operations that use a component are found by following each $ref, which
// asks of no place where it is, so an encoding under a long name costs none of
// the name for the encodings it holds.
func TestTrackingRefsCostsNoPathTextPerEncoding(t *testing.T) {
	const template = `openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /p:
    post:
      requestBody:
        content:
          multipart/form-data:
            encoding:
              LONG:
                encoding:
                  eEACH: {headers: {X-H: {schema: {$ref: '#/components/schemas/S'}}}}
      responses:
        "200": {description: ok}
components:
  schemas:
    S: {type: object}
`
	pathcosttest.Check(t, template, 0, func(doc []byte) func() {
		parsed, err := parser.ParseWithOptions(parser.WithBytes(doc))
		require.NoError(t, err)
		oas3, ok := parsed.OAS3Document()
		require.True(t, ok)
		return func() {
			count, lowest := newRefTrackerOAS3(oas3).operationsUsing("components.schemas.S")
			require.Equal(t, 1, count)
			require.Equal(t, "/p", lowest.Path)
		}
	})
}
