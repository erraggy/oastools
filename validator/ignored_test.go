package validator

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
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
		assert.Empty(t, errorsAt(t, `swagger: "2.0"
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
  Alias: {$ref: '#/responses/R', schema: {type: strang}, headers: {X: {type: strang}}}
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

// The rules that are not about `type` still read what is beside a $ref: an enum
// member, in a place where the rule for type is silent.
func TestOlderRulesStillReadIgnoredSiblings(t *testing.T) {
	result := validateSpec(t, `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    A: {type: object}
    B: {$ref: '#/components/schemas/A', properties: {x: {type: integer, enum: [a]}, y: {type: strang}}}
`)
	assert.Empty(t, result.Errors)
	assert.Len(t, result.Warnings, 1)
	assert.True(t, strings.HasPrefix(result.Warnings[0].Message, "Enum value must be an integer"))
}

// In the schema of an OAS 2.0 response or body parameter the older rules read what
// counts, and in a definition what is ignored as well.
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
definitions:
  A: {not: {type: integer, enum: [a]}}
`)
	assert.Empty(t, result.Errors)
	paths := make([]string, 0, len(result.Warnings))
	for _, w := range result.Warnings {
		paths = append(paths, w.Path)
	}
	assert.Equal(t, []string{
		"definitions.A.not.enum[0]",
		"paths./a.post.parameters[0].schema.properties.p.enum[0]",
		"paths./a.post.responses.200.schema.items.enum[0]",
	}, paths)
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
	} {
		t.Run(name, func(t *testing.T) {
			result := validateSpec(t, spec)
			assert.Empty(t, result.Errors)
			assert.Empty(t, result.Warnings)
		})
	}
}
