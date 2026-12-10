package refpositiontest_test

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/converter"
	"github.com/erraggy/oastools/differ"
	"github.com/erraggy/oastools/fixer"
	"github.com/erraggy/oastools/generator"
	"github.com/erraggy/oastools/httpvalidator"
	"github.com/erraggy/oastools/joiner"
	"github.com/erraggy/oastools/parser"
	"github.com/erraggy/oastools/validator"
	"github.com/erraggy/oastools/walker"
)

// A null written for a list entry or a map value decodes to a nil entry. Nothing
// may fall over on one.

const nullEntries3 = `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [null, {url: "https://example.com/{v}", variables: {v: {default: a, enum: [null, a]}}}]
tags: [null, {name: a}]
security: [null]
paths:
  /a:
    servers: [null]
    parameters: [null]
    post:
      tags: [null, a]
      operationId: postA
      servers: [null]
      security: [null]
      parameters: [null, {name: q, in: query, schema: {type: string, enum: [null]}}]
      requestBody:
        content:
          application/json:
            schema:
              type: object
              required: [null]
              properties:
                tuple: {type: array, items: [null]}
                all: {allOf: [null, {type: object}]}
                one: {oneOf: [null, {type: string}]}
                any: {anyOf: [null, {type: string}]}
                prefix: {type: array, prefixItems: [null]}
      responses: {"200": {description: ok, content: {application/json: {schema: {allOf: [null]}}}}}
components:
  schemas:
    N: null
    A: {allOf: [null], properties: {p: null}, patternProperties: {x: null}}
    B: {oneOf: [null], discriminator: {propertyName: k}}
    C: {anyOf: [null]}
  responses: {n: null, h: {description: d, headers: {n: null}, content: {n: null}, links: {n: null}}}
  parameters: {n: null}
  requestBodies: {n: null, c: {content: {n: null, "a/b": {examples: {n: null}, encoding: {n: null}}}}}
  headers: {n: null}
  securitySchemes: {n: null, o: {type: oauth2, flows: {implicit: null}}}
  examples: {n: null}
  links: {n: null}
  callbacks: {n: null, c: {"{$url}": null}}
`

const nullEntries2 = `
swagger: "2.0"
info: {title: t, version: "1"}
tags: [null]
schemes: [null, https]
consumes: [null]
produces: [null]
security: [null]
paths:
  /a:
    parameters: [null]
    post:
      operationId: postA
      tags: [null]
      schemes: [null]
      consumes: [null]
      produces: [null]
      security: [null]
      parameters: [null, {name: b, in: body, schema: {allOf: [null]}}]
      responses: {"200": {description: ok, schema: {allOf: [null]}}}
definitions:
  N: null
  A: {allOf: [null], properties: {p: null}}
parameters: {n: null}
responses: {n: null, h: {description: d, headers: {n: null}}}
securityDefinitions: {n: null}
`

func TestNullEntriesDoNotPanic(t *testing.T) {
	for version, spec := range map[string]string{"3.0": nullEntries3, "2.0": nullEntries2} {
		for mode, resolve := range map[string]bool{"plain": false, "resolved": true} {
			parse := func(t *testing.T) parser.ParseResult {
				t.Helper()
				result, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)), parser.WithResolveRefs(resolve))
				require.NoError(t, err)
				require.NoError(t, result.InvalidTypeError())
				return *result
			}
			run := func(name string, call func(t *testing.T)) {
				t.Run(version+"/"+mode+"/"+name, func(t *testing.T) {
					assert.NotPanics(t, func() { call(t) })
				})
			}

			run("validate", func(t *testing.T) { _, _ = validator.ValidateWithOptions(validator.WithParsed(parse(t))) })
			run("convert", func(t *testing.T) {
				target := "2.0"
				if version == "2.0" {
					target = "3.0.3"
				}
				_, err := converter.New().ConvertParsed(parse(t), target)
				require.NoError(t, err)
			})
			run("upgrade", func(t *testing.T) {
				if version == "3.0" {
					_, err := converter.New().ConvertParsed(parse(t), "3.1.0")
					require.NoError(t, err)
				}
			})
			run("diff", func(t *testing.T) { _, _ = differ.New().DiffParsed(parse(t), parse(t)) })
			run("generate", func(t *testing.T) {
				g := generator.New()
				g.GenerateClient, g.GenerateServer, g.GenerateTypes = true, true, true
				_, err := g.GenerateParsed(parse(t))
				require.NoError(t, err)
			})
			run("fix", func(t *testing.T) {
				_, _ = fixer.FixWithOptions(fixer.WithParsed(parse(t)), fixer.WithEnabledFixes())
			})
			run("join", func(t *testing.T) {
				// Keeping the left side of each collision runs the whole merge.
				config := joiner.DefaultConfig()
				config.PathStrategy = joiner.StrategyAcceptLeft
				config.SchemaStrategy = joiner.StrategyAcceptLeft
				config.ComponentStrategy = joiner.StrategyAcceptLeft
				_, err := joiner.New(config).JoinParsed([]parser.ParseResult{parse(t), parse(t)})
				require.NoError(t, err)
			})
			run("walk", func(t *testing.T) {
				result := parse(t)
				_, _ = walker.CollectSchemas(&result)
				_, _ = walker.CollectOperations(&result)
				_, _ = walker.CollectParameters(&result)
				_, _ = walker.CollectResponses(&result)
			})
			run("http", func(t *testing.T) {
				result := parse(t)
				v, err := httpvalidator.New(&result)
				require.NoError(t, err)
				body := `{"tuple":[1],"all":{},"one":"a","any":"a","prefix":[1]}`
				request := httptest.NewRequest("POST", "/a?q=a", strings.NewReader(body))
				request.Header.Set("Content-Type", "application/json")
				_, err = v.ValidateRequest(request)
				require.NoError(t, err)
			})
		}
	}
}
