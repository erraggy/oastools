package validator

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// The fault every part of a response, parameter or header beside a $ref holds in
// these tests, at a version that has the place.
const ignoredSiblings = `
info: {title: t, version: "1"}
paths:
  /a:
    parameters:
      - {$ref: '#/components/parameters/P', schema: {type: strang}}
    post:
      parameters:
        - $ref: '#/components/parameters/P'
          name: 5x
          in: nowhere
          style: comma
          schema: {type: strang}
          content: {a/b: {schema: {properties: {p: {type: strang}}}}, c/d: {}}
      requestBody:
        $ref: '#/components/requestBodies/B'
        content: {multipart/form-data: {schema: {type: strang}, encoding: {a: {headers: {X: {}}}}}}
      responses:
        "200":
          $ref: '#/components/responses/R'
          headers: {X-Old: {description: ignored}, X-Style: {style: form, schema: {type: strang}}}
          content: {a/b: {schema: {type: strang}, encoding: {a: {headers: {X: {}}}}}}
        "400":
          description: bad
          headers: {X-H: {$ref: '#/components/headers/H', schema: {type: strang}, content: {}}}
      callbacks:
        c:
          https://h:
            post:
              requestBody:
                $ref: '#/components/requestBodies/B'
                content: {a/b: {schema: {type: strang, enum: [1]}}}
              responses: {"200": {$ref: '#/components/responses/R', headers: {X: {}}}}
components:
  parameters:
    P: {name: p, in: query, schema: {type: string}}
    Alias: {$ref: '#/components/parameters/P', schema: {type: strang}}
  headers:
    H: {schema: {type: string}}
    Alias: {$ref: '#/components/headers/H', content: {a/b: {schema: {type: strang}}, c/d: {}}}
  requestBodies:
    B: {content: {a/b: {}}}
  responses:
    R: {description: ok}
    Alias: {$ref: '#/components/responses/R', headers: {X: {}}}
  schemas:
    A: {type: object}
`

// What stands beside the $ref of a Reference Object is ignored at every version,
// however deep the fault is.
func TestSiblingsOfAReferenceAreNotHeldToTheRules(t *testing.T) {
	for _, version := range oas3Versions {
		t.Run(version, func(t *testing.T) {
			assert.Empty(t, errorsAt(t, "openapi: "+version+ignoredSiblings))
		})
	}
	t.Run("2.0", func(t *testing.T) {
		// The root responses take no Reference Object, so the headers beside a
		// $ref there are read.
		assert.Equal(t, map[string]string{
			"responses.Alias":                "Response must have a description",
			"responses.Alias.headers.X.type": notOAS2Item,
		}, errorsAt(t, `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    post:
      parameters:
        - {$ref: '#/parameters/P', in: nowhere, type: strang, items: {}}
        - {name: b, in: body, schema: {$ref: '#/definitions/A', properties: {x: {type: strang}}}}
      responses:
        "200": {$ref: '#/responses/R', schema: {type: strang}, headers: {X: {}}}
        default: {description: ok, schema: {$ref: '#/definitions/A', properties: {x: {type: strang}}}}
parameters:
  P: {name: p, in: query, type: string}
  Alias: {$ref: '#/parameters/P', type: strang}
responses:
  R: {description: ok}
  Alias: {$ref: '#/responses/R', headers: {X: {type: strang}}}
definitions:
  A: {type: object}
  B: {$ref: '#/definitions/A', properties: {x: {type: strang}}, allOf: [{items: {type: strang}}]}
`))
	})
}

// A schema's $ref replaces what stands beside it until OAS 3.1, and is one more
// keyword from there on.
func TestSiblingsOfASchemaReference(t *testing.T) {
	const spec = `
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    A: {type: object}
    B:
      $ref: '#/components/schemas/A'
      type: strang
      properties: {x: {items: {type: strang}}}
    C: {properties: {after: {type: strang}, ref: {$ref: '#/components/schemas/A', not: {type: strang}}}}
`
	assert.Equal(t, map[string]string{
		"components.schemas.C.properties.after.type": notOAS30,
	}, errorsAt(t, "openapi: 3.0.3"+spec))
	for _, version := range []string{"3.1.0", "3.2.0"} {
		assert.Equal(t, map[string]string{
			"components.schemas.B.type":                    notJSONType,
			"components.schemas.B.properties.x.items.type": notJSONType,
			"components.schemas.C.properties.after.type":   notJSONType,
			"components.schemas.C.properties.ref.not.type": notJSONType,
		}, errorsAt(t, "openapi: "+version+spec))
	}
}

// OAS 3.2 allows a Reference Object where a Media Type Object is expected.
func TestSiblingsOfAMediaTypeReference(t *testing.T) {
	const spec = `
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          content: {a/b: {$ref: '#/components/mediaTypes/M', schema: {type: strang}, encoding: {a: {headers: {X: {}}}}}}
`
	assert.Empty(t, errorsAt(t, "openapi: 3.2.0"+spec+"components: {mediaTypes: {M: {}}}\n"))
	assert.Contains(t, errorsAt(t, "openapi: 3.1.0"+spec),
		"paths./a.get.responses.200.content.a/b.schema.type", "no Media Type Object is a reference at 3.1")
}

// In the schema of an OAS 2.0 response or body parameter every schema rule reads
// what counts.
func TestEverySchemaRuleReadsOAS2ResponsesAndBodies(t *testing.T) {
	result := validateSpec(t, `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    post:
      summary: s
      parameters: [{name: b, in: body, schema: {not: {type: strang}, properties: {p: {type: integer, enum: [a]}}}}]
      responses:
        "200": {description: ok, schema: {items: {type: integer, enum: [a]}}}
`)
	assert.Empty(t, result.Errors)
	assert.Equal(t, []string{
		"paths./a.post.parameters[0].schema.properties.p.enum[0]",
		"paths./a.post.responses.200.schema.items.enum[0]",
	}, issuePaths(result.Warnings))
}

// A header parameter named Accept, Content-Type or Authorization, and a
// Content-Type header of a response or an encoding, SHALL be ignored at OAS 3.x.
// OAS 2.0 has no such sentence.
func TestIgnoredHeadersAreNotHeldToTheRules(t *testing.T) {
	const spec = `
info: {title: t, version: "1"}
paths:
  /a:
    parameters:
      - {name: Accept, in: header}
      - {name: content-type, in: header, schema: {type: strang}, content: {}}
      - {name: AUTHORIZATION, in: header, style: form, schema: {type: string}}
      - {name: Accept, in: query}
      - {name: X-Id, in: header}
    post:
      requestBody:
        content:
          multipart/form-data:
            encoding: {a: {headers: {Content-Type: {}, Accept: {}}}}
      responses:
        "200":
          description: ok
          headers:
            content-TYPE: {description: d, content: {a/b: {schema: {type: strang}}, c/d: {}}}
            Authorization: {}
components:
  parameters:
    Auth: {name: Authorization, in: header}
  headers:
    Content-Type: {}
`
	const neither = " must have either a schema or content"
	for _, version := range oas3Versions {
		t.Run(version, func(t *testing.T) {
			assert.Equal(t, map[string]string{
				"paths./a.parameters[3]": "Parameter" + neither,
				"paths./a.parameters[4]": "Parameter" + neither,
				"paths./a.post.requestBody.content.multipart/form-data.encoding.a.headers.Accept": "Header" + neither,
				"paths./a.post.responses.200.headers.Authorization":                               "Header" + neither,
				"components.headers.Content-Type":                                                 "Header" + neither,
			}, errorsAt(t, "openapi: "+version+spec))
		})
	}
	t.Run("2.0", func(t *testing.T) {
		assert.Equal(t, map[string]string{
			"paths./a.get.parameters[0]":                      "Non-body parameter must have a type",
			"paths./a.get.responses.200.headers.Content-Type": "Header must have a type",
		}, errorsAt(t, `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters: [{name: Accept, in: header}]
      responses: {"200": {description: ok, headers: {Content-Type: {description: d}}}}
`))
	})
}

// Where only the walk for the new rules goes, it does not go into what is
// ignored, so no other rule speaks there either.
func TestNewlyWalkedPlacesLeaveIgnoredSiblingsAlone(t *testing.T) {
	const enum = `{type: integer, enum: [a]}`
	for name, spec := range map[string]string{
		"keywords of OAS 3.1": `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  headers:
    H: {schema: {type: string}}
    Alias: {$ref: '#/components/headers/H', schema: {contains: ` + enum + `}}
`,
		"OAS 2.0 response and body": `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    post:
      summary: s
      parameters: [{name: b, in: body, schema: {$ref: '#/definitions/A', properties: {p: ` + enum + `}}}]
      responses:
        "200": {description: ok, schema: {$ref: '#/definitions/A', properties: {p: ` + enum + `}}}
        "400": {$ref: '#/responses/R', schema: ` + enum + `}
responses: {R: {description: ok}}
definitions: {A: {type: object}}
`,
		"below the root, and under a keyword OAS 2.0 lacks": `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    post:
      summary: s
      parameters:
        - name: b
          in: body
          schema:
            not: ` + enum + `
            properties:
              p: {$ref: '#/definitions/A', properties: {q: ` + enum + `}}
              r: {$ref: '#/definitions/A', type: integer, enum: [a]}
            allOf: [{oneOf: [{discriminator: {propertyName: p}}], anyOf: [` + enum + `]}]
      responses:
        "200": {description: ok, schema: {oneOf: [` + enum + `], anyOf: [true], items: {not: ` + enum + `}}}
responses: {R: {description: ok, schema: {not: {minLength: 2, maxLength: 1, type: string}}}}
definitions: {A: {type: object}}
`,
		"requestBody of a callback's GET at OAS 3.0": callbackBody("3.0.3", "get", `{content: {
          a/b: {schema: {type: "null", minLength: 2, maxLength: 1, discriminator: p, properties: {p: true, q: `+enum+`}}},
          multipart/mixed: {encoding: {p: {headers: {Content-Type: {}, "b d": {}, X: {allowReserved: true, schema: true}, x: {}}}}}}}`),
		"beside a $ref in a callback's body at OAS 3.0": callbackBody("3.0.3", "post", `{content: {
          a/b: {schema: {$ref: '#/components/schemas/A', type: "null", properties: {p: true}, items: {$ref: '#/components/schemas/A', enum: [a], type: integer}}}}}`),
		"encoding that does not apply in a callback's body": callbackBody("3.0.3", "post", `{content: {
          application/json: {encoding: {p: {headers: {Content-Type: {}, "b d": {}, X: {allowReserved: true, schema: true}, x: {}}}}}}}`),
		"nested encoding that does not apply in a callback's body": callbackBody("3.2.0", "post", `{content: {
          multipart/mixed: {encoding: {p: {contentType: text/plain, encoding: {q: {headers: {Content-Type: {}, X: {schema: {discriminator: p}}}}}}}}}}`),
		"header beside a $ref in a callback's body": callbackBody("3.1.0", "post", `{content: {
          multipart/mixed: {encoding: {p: {headers: {X: {$ref: '#/components/headers/H', allowReserved: true, schema: {discriminator: p}, content: {a/b: {schema: {discriminator: p}}}}}}}}}}`),
		"beside a media type's $ref in a callback's body": callbackBody("3.2.0", "post", `{content: {
          multipart/mixed: {$ref: '#/components/mediaTypes/M', schema: {discriminator: p}, encoding: {p: {headers: {Content-Type: {}, X: {schema: {discriminator: p}}}}}}}}`),
	} {
		t.Run(name, func(t *testing.T) {
			result := validateSpec(t, spec)
			assert.Empty(t, result.Errors)
			assert.Empty(t, result.Warnings)
		})
	}
}

// callbackBody returns a document whose one fault can be in body, the requestBody
// of a callback's operation of method.
func callbackBody(version, method, body string) string {
	spec := "openapi: " + version + `
info: {title: t, version: "1"}
paths:
  /a:
    post:
      summary: s
      responses: {"200": {description: ok}}
      callbacks: {c: {https://h: {` + method + `: {responses: {"200": {description: ok}}, requestBody: ` + body + `}}}}
components:
  schemas: {A: {type: object}}
  headers: {H: {schema: {type: string}}}
`
	if version == "3.2.0" {
		spec += "  mediaTypes: {M: {}}\n"
	}
	return spec
}

// Every schema and header rule reads what counts in a callback's requestBody.
func TestEverySchemaRuleReadsACallbackBody(t *testing.T) {
	const content = "paths./a.post.callbacks.c.https://h.post.requestBody.content."
	result := validateSpec(t, callbackBody("3.0.3", "post", `{content: {
          a/b: {schema: {properties: {p: true, q: {type: integer, enum: [a]}}}},
          multipart/mixed: {encoding: {p: {headers: {Content-Type: {}, X: {schema: true}}}}}}}`))
	assert.Equal(t, []string{
		content + "a/b.schema.properties.p",
		content + "multipart/mixed.encoding.p.headers.X.schema",
	}, issuePaths(result.Errors))
	assert.Equal(t, []string{
		content + "a/b.schema.properties.q.enum[0]",
		content + "multipart/mixed.encoding.p.headers.Content-Type",
	}, issuePaths(result.Warnings))

	result = validateSpec(t, callbackBody("3.1.0", "post", `{content: {
          a/b: {schema: {$ref: '#/components/schemas/A', type: integer, enum: [a]}}}}`))
	assert.Empty(t, result.Errors)
	assert.Equal(t, []string{content + "a/b.schema.enum[0]"}, issuePaths(result.Warnings),
		"what is beside a schema's $ref counts from 3.1")
}

func issuePaths(issues []ValidationError) []string {
	paths := make([]string, 0, len(issues))
	for _, issue := range issues {
		paths = append(paths, issue.Path)
	}
	return paths
}

// At OAS 3.0 a requestBody is only supported for a method whose request body HTTP
// gives a meaning, and SHALL be ignored for the others. OAS 3.1 permits one on any.
func TestRequestBodyOfAMethodThatHasNone(t *testing.T) {
	const operation = `{summary: s, responses: {"200": {description: ok}}, requestBody: {content: {
  application/json: {schema: {properties: {p: {type: strang}}}},
  multipart/form-data: {encoding: {p: {headers: {X: {description: d}}}}}}}}`
	for method, supported := range map[string]bool{
		"post": true, "put": true, "patch": true,
		"get": false, "head": false, "delete": false, "options": false, "trace": false,
	} {
		for place, spec := range map[string]string{
			"paths./a.": "\npaths:\n  /a:\n    " + method + ": " + operation + "\n",
			"components.callbacks.c.https://h.": "\npaths: {}\ncomponents:\n  callbacks:\n    c:\n      https://h:\n        " +
				method + ": " + operation + "\n",
		} {
			for _, version := range oas3Versions {
				t.Run(version+"/"+place+method, func(t *testing.T) {
					want := map[string]string{}
					if supported || version != "3.0.3" {
						content := place + method + ".requestBody.content."
						want[content+"application/json.schema.properties.p.type"] = notJSONType
						want[content+"multipart/form-data.encoding.p.headers.X"] = "Header must have either a schema or content"
						if version == "3.0.3" {
							want[content+"application/json.schema.properties.p.type"] = notOAS30
						}
					}
					assert.Equal(t, want, errorsAt(t, "openapi: "+version+"\ninfo: {title: t, version: \"1\"}"+spec))
				})
			}
		}
	}
}

// What follows an ignored requestBody counts.
func TestOperationAfterAnIgnoredRequestBody(t *testing.T) {
	const body = `requestBody: {content: {a/b: {schema: {type: strang}}}}`
	assert.Equal(t, map[string]string{
		"paths./a.get.responses.200":                           "Response must have a description",
		"paths./a.get.callbacks.c.https://h.get.responses.200": "Response must have a description",
	}, errorsAt(t, `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      `+body+`
      responses: {"200": {}}
      callbacks:
        c: {https://h: {get: {`+body+`, responses: {"200": {}}}}}
`))
}

// OAS 3.0 has no components.pathItems, so the rules leave what is under it alone,
// but for the one TestRequiredPathParameterInComponentPathItems checks.
func TestComponentPathItemsBeforeOAS31(t *testing.T) {
	const spec = `
info: {title: t, version: "1"}
paths: {}
components:
  pathItems:
    P:
      parameters: [{name: q, in: query}]
      post:
        requestBody: {content: {a/b: {schema: {type: strang}}}}
        responses: {"200": {headers: {X: {}}}}
        callbacks: {c: {https://h: {parameters: [{name: q, in: query}]}}}
`
	for path := range errorsAt(t, "openapi: 3.0.3"+spec) {
		assert.False(t, strings.HasPrefix(path, "components.pathItems.P"), path)
	}
	found := errorsAt(t, "openapi: 3.1.0"+spec)
	assert.Len(t, found, 5, "%v", found)
}

// A path parameter of a path item under components.pathItems must have required:
// true at OAS 3.0 too, where no error says that the version lacks the field.
func TestRequiredPathParameterInComponentPathItems(t *testing.T) {
	const spec = `
info: {title: t, version: "1"}
paths: {}
components:
  parameters: {Id: {name: id, in: path, required: true, schema: {type: string}}}
  pathItems:
    P:
      parameters:
        - {name: a, in: path, required: true, schema: {type: string}}
        - {name: b, in: path, schema: {type: string}}
        - {name: c, in: path, required: false, schema: {type: string}}
        - {$ref: '#/components/parameters/Id', in: path}
        - {name: d, in: query, schema: {type: string}}
`
	for _, version := range oas3Versions {
		assert.Equal(t, map[string]string{
			"components.pathItems.P.parameters[1]": "Path parameters must have required: true",
			"components.pathItems.P.parameters[2]": "Path parameters must have required: true",
		}, errorsAt(t, "openapi: "+version+spec), version)
	}

	// The parser reports these, and nothing is said to be missing beside that.
	for _, parameter := range []string{
		`{name: a, in: path, required: "yes", schema: {type: string}}`,
		`{$ref: 5, in: path}`,
		`5`,
	} {
		for _, version := range oas3Versions {
			result := validateSpec(t, "openapi: "+version+`
info: {title: t, version: "1"}
paths: {}
components: {pathItems: {P: {parameters: [`+parameter+`]}}}
`)
			require.Len(t, result.Errors, 1, "%s: %v", version, issueLines(result.Errors))
			assert.Contains(t, result.Errors[0].Message, "invalid type at 'components.pathItems.P.parameters[0]")
		}
	}
}

// The rules leave alone what is under a field the declared version does not have,
// which has an error of its own, and hold it to them where the version has it.
func TestFieldsTheVersionLacks(t *testing.T) {
	const (
		operation = `{summary: s, parameters: [{name: q, in: query}], requestBody: {content: {a/b: {schema: {type: strang}}}}, responses: {"200": {description: ok, headers: {X: {}}}}}`
		callback  = `
paths: {/a: {post: {summary: s, responses: {"200": {description: ok}}, callbacks: {c: {https://h: {%s}}}}}}
`
	)
	for _, tt := range []struct {
		name, spec, since string
		lacking           string   // the last version without the field
		errors            int      // where the version has the field
		others            []string // what is reported beside the field where it does not
	}{
		{"webhooks", "\nwebhooks: {w: {parameters: [{name: q, in: query}], post: " + operation + "}}\n", "3.1.0", "3.0.3", 4, nil},
		{"components.mediaTypes", "\ncomponents: {mediaTypes: {M: {schema: {type: strang}, encoding: {a: {headers: {X: {}}}}}}}\n", "3.2.0", "3.1.0", 2, nil},
		{"itemSchema", `
paths: {/a: {get: {summary: s, responses: {"200": {description: ok, content: {a/b: {itemSchema: {type: strang}}}}}}}}
`, "3.2.0", "3.1.0", 1, nil},
		{"itemSchema of a callback's body", strings.Replace(callback, "%s",
			`post: {responses: {"200": {description: ok}}, requestBody: {content: {a/b: {itemSchema: {type: strang}}}}}`, 1), "3.2.0", "3.1.0", 1, nil},
		{"itemSchema before an encoding that applies", `
paths: {/a: {post: {summary: s, responses: {"200": {description: ok}}, requestBody: {content: {multipart/mixed: {
  itemSchema: {type: strang}, encoding: {p: {headers: {X: {}}}}}}}}}}
`, "3.2.0", "3.1.0", 2, []string{"paths./a.post.requestBody.content.multipart/mixed.encoding.p.headers.X"}},
		{"query of a callback", strings.Replace(callback, "%s", "query: "+operation, 1), "3.2.0", "3.1.0", 3, nil},
		{"additionalOperations of a callback", strings.Replace(callback, "%s", "additionalOperations: {PURGE: "+operation+"}", 1), "3.2.0", "3.1.0", 3, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			document := func(version string) string {
				spec := "openapi: " + version + "\ninfo: {title: t, version: \"1\"}" + tt.spec
				if !strings.Contains(spec, "\npaths:") {
					spec += "paths: {}\n"
				}
				return spec
			}
			assert.Len(t, errorsAt(t, document(tt.since)), tt.errors)
			var lacking []string
			for path, message := range errorsAt(t, document(tt.lacking)) {
				if !strings.Contains(message, "introduced in OpenAPI 3.2.0") && !strings.Contains(message, "only supported in OAS 3.1.0") {
					lacking = append(lacking, path)
				}
			}
			assert.Equal(t, tt.others, lacking)
		})
	}
}

// A path item two callbacks share is held to the rules where it counts, though the
// walk comes to it first under a field the version does not have.
func TestPathItemSharedWithAnIgnoredCallback(t *testing.T) {
	ok := func() *parser.Responses {
		return &parser.Responses{Codes: map[string]*parser.Response{"200": {Description: "ok"}}}
	}
	for range 50 {
		shared := &parser.PathItem{Parameters: []*parser.Parameter{{Name: "q", In: "query"}}}
		result, err := New().ValidateParsed(parser.ParseResult{
			Version: "3.1.0", OASVersion: parser.OASVersion310,
			Document: &parser.OAS3Document{
				OpenAPI: "3.1.0", OASVersion: parser.OASVersion310,
				Info: &parser.Info{Title: "t", Version: "1"},
				Components: &parser.Components{Callbacks: map[string]*parser.Callback{
					"a": {"https://h": {Query: &parser.Operation{
						Responses: ok(), Callbacks: map[string]*parser.Callback{"c": {"https://h": shared}},
					}}},
					"b": {"https://h": shared},
				}},
			},
		})
		require.NoError(t, err)
		require.Equal(t, []string{
			"components.callbacks.a.https://h.query", "components.callbacks.b.https://h.parameters[0]",
		}, issuePaths(result.Errors))
	}
}

// A path item that is only reached where it is ignored is walked once.
func TestPathItemSharedByIgnoredCallbacks(t *testing.T) {
	shared := &parser.PathItem{Parameters: []*parser.Parameter{{
		Name: "q", In: "query", Schema: &parser.Schema{Discriminator: &parser.Discriminator{PropertyName: "p", StringForm: true}},
	}}}
	result, err := New().ValidateParsed(parser.ParseResult{
		Version: "3.1.0", OASVersion: parser.OASVersion310,
		Document: &parser.OAS3Document{
			OpenAPI: "3.1.0", OASVersion: parser.OASVersion310,
			Info: &parser.Info{Title: "t", Version: "1"},
			Components: &parser.Components{Callbacks: map[string]*parser.Callback{
				"a": {"https://h": {Query: &parser.Operation{
					Responses: &parser.Responses{Codes: map[string]*parser.Response{"200": {Description: "ok"}}},
					Callbacks: map[string]*parser.Callback{"c": {"https://h": shared}, "d": {"https://h": shared}},
				}}},
			}},
		},
	})
	require.NoError(t, err)
	assert.Equal(t, []string{
		"components.callbacks.a.https://h.query",
		"components.callbacks.a.https://h.query.callbacks.c.https://h.parameters[0].schema",
	}, issuePaths(result.Errors))
}

// What a Validator found ignored in one document does not carry into the next.
func TestValidatorForgetsWhatWasIgnored(t *testing.T) {
	const header = "\ninfo: {title: t, version: \"1\"}\n"
	const counted = "openapi: 3.0.3" + header + `
paths: {/a: {post: {summary: s, requestBody: {content: {a/b: {schema: {$ref: '#/components/schemas/A', discriminator: p}}}}, responses: {"200": {}}}}}
components: {schemas: {A: {type: object}}}
`
	want := validateSpec(t, counted)
	require.Equal(t, []string{
		"paths./a.post.requestBody.content.a/b.schema", "paths./a.post.responses.200",
	}, issuePaths(want.Errors))

	for name, spec := range map[string]string{
		"components.pathItems at 3.0":  "openapi: 3.0.3" + header + "paths: {}\ncomponents: {pathItems: {P: {parameters: [{name: q, in: query}]}}}\n",
		"webhooks at 3.0":              "openapi: 3.0.3" + header + "paths: {}\nwebhooks: {w: {parameters: [{name: q, in: query}]}}\n",
		"components.mediaTypes at 3.1": "openapi: 3.1.0" + header + "components: {mediaTypes: {M: {itemSchema: {type: strang}}}}\n",
		"OAS 2.0 response schema":      "swagger: \"2.0\"" + header + "paths: {}\nresponses: {R: {description: ok, schema: {type: object}}}\n",
		"callback body":                callbackBody("3.0.3", "get", `{content: {a/b: {schema: {type: strang}}}}`),
		"callback body that counts":    callbackBody("3.0.3", "post", `{content: {a/b: {schema: {type: string}}}}`),
		"callback query at 3.1": "openapi: 3.1.0" + header + `components: {callbacks: {c: {https://h: {
  query: {responses: {"200": {description: ok}}}, additionalOperations: {PURGE: {responses: {"200": {description: ok}}}}}}}}
`,
	} {
		t.Run(name, func(t *testing.T) {
			v := New()
			for i, document := range []string{spec, counted} {
				parsed, err := parser.New().ParseBytes([]byte(document))
				require.NoError(t, err)
				result, err := v.ValidateParsed(*parsed)
				require.NoError(t, err)
				if i == 1 {
					assert.Equal(t, want.Errors, result.Errors)
				}
			}
		})
	}
}
