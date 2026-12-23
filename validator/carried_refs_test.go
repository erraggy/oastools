package validator

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/internal/stacktest"
	"github.com/erraggy/oastools/parser"
)

// A schema named only from an extension that carries an OAS 3.2 field is used by
// the operation holding the extension.
func TestOperationContextFollowsCarriedFields(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a:
    get:
      operationId: getA
      responses:
        "200":
          description: ok
          content:
            multipart/mixed:
              x-item-schema: {type: object, properties: {p: {$ref: '#/components/schemas/Item'}}}
              x-item-encoding:
                headers:
                  X-H: {schema: {$ref: '#/components/schemas/Head'}}
                  X-I: {$ref: '#/components/headers/Named'}
components:
  headers:
    Named: {schema: {type: string, minLength: 2, maxLength: 1}}
  schemas:
    Item: {type: string, minLength: 2, maxLength: 1}
    Head: {type: string, minLength: 2, maxLength: 1}
    Unused: {type: string, minLength: 2, maxLength: 1}
`)))
	require.NoError(t, err)
	result, err := ValidateWithOptions(WithParsed(*parsed))
	require.NoError(t, err)
	got := map[string]string{}
	for _, issue := range result.Warnings {
		if name, ok := strings.CutPrefix(issue.Path, "components."); ok {
			require.NotNil(t, issue.OperationContext)
			got[name] = issue.OperationContext.String()
		}
	}
	assert.Equal(t, map[string]string{
		"schemas.Item": "(operationId: getA)", "schemas.Head": "(operationId: getA)", "schemas.Unused": "(unused component)",
		"headers.Named.schema": "(operationId: getA)",
	}, got)
}

// A $ref inside a carried value that names nothing is a warning: the document is
// valid for its version, and its conversion to 3.2 is not.
func TestDanglingRefsInCarriedFieldsAreWarnings(t *testing.T) {
	const spec = `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          content:
            multipart/mixed:
              x-item-schema:
                type: object
                properties: {p: {$ref: '#/components/schemas/Gone'}, q: {$ref: '#/components/schemas/Here'}, r: {$ref: other.yaml}}
                discriminator: {propertyName: k, mapping: {a: Gone, b: '#/components/schemas/Gone'}}
              x-item-encoding:
                headers:
                  X-H: {$ref: '#/components/headers/Gone'}
components:
  schemas:
    Here: {type: string}
`
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	require.NoError(t, err)
	result, err := ValidateWithOptions(WithParsed(*parsed), WithIncludeWarnings(true))
	require.NoError(t, err)
	assert.True(t, result.Valid)
	assert.Empty(t, result.Errors)
	got := map[string]string{}
	for _, issue := range result.Warnings {
		if issue.Field == "$ref" {
			got[issue.Path] = issue.Message
		}
	}
	const (
		content = "paths./a.get.responses.200.content.multipart/mixed."
		where   = " does not resolve to a location in the document; "
		schema  = "x-item-schema is the name a conversion from OAS 3.2 carries itemSchema under, and in itemSchema the reference would be an error"
		enc     = "x-item-encoding is the name a conversion from OAS 3.2 carries itemEncoding under, and in itemEncoding the reference would be an error"
	)
	assert.Equal(t, map[string]string{
		content + "x-item-schema.properties.p":  "$ref '#/components/schemas/Gone'" + where + schema,
		content + "x-item-encoding.headers.X-H": "$ref '#/components/headers/Gone'" + where + enc,
	}, got)
}

// From 3.2 on nothing is carried, so an extension with such a name is its
// author's, whatever it holds.
func TestRefsInAnAuthorsExtensionAreNotCheckedAt32(t *testing.T) {
	const spec = `
openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /a:
    get:
      description: d
      responses:
        "200":
          description: ok
          content:
            multipart/mixed:
              schema: {type: string}
              x-item-schema: {$ref: '#/components/schemas/Gone'}
              x-item-encoding: {headers: {X-H: {$ref: '#/components/headers/Gone'}}}
`
	for version, warnings := range map[string]int{"3.0.3": 2, "3.1.2": 2, "3.2.0": 0, "3.2.1": 0} {
		parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(strings.Replace(spec, "3.2.0", version, 1))))
		require.NoError(t, err)
		result, err := ValidateWithOptions(WithParsed(*parsed), WithIncludeWarnings(true))
		require.NoError(t, err)
		assert.Empty(t, result.Errors, version)
		assert.Len(t, result.Warnings, warnings, version)
	}
}

// An extension of a document built in Go may hold itself.
func TestValidateEndsOnACarriedValueInsideItself(t *testing.T) {
	stacktest.Run(t, 16*stacktest.Small, func(t *testing.T) {
		loop := map[string]any{"type": "object"}
		loop["properties"] = map[string]any{"a": loop, "b": loop, "gone": map[string]any{"$ref": "#/components/schemas/Gone"}}
		doc := &parser.OAS3Document{
			OpenAPI: "3.1.0", OASVersion: parser.OASVersion310, Info: &parser.Info{Title: "t", Version: "1"},
			Components: &parser.Components{RequestBodies: map[string]*parser.RequestBody{
				"b": {Content: map[string]*parser.MediaType{"a/b": {Extra: map[string]any{"x-item-schema": loop}}}},
			}},
		}
		result, err := New().ValidateParsed(parser.ParseResult{Document: doc, Version: "3.1.0", OASVersion: parser.OASVersion310})
		require.NoError(t, err)
		assert.True(t, result.Valid)
	})
}
