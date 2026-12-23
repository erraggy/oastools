package validator

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

func typeErrors(t *testing.T, spec string) []ValidationError {
	t.Helper()
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	require.NoError(t, err)
	result, err := ValidateWithOptions(WithParsed(*parsed))
	require.NoError(t, err)
	var found []ValidationError
	for _, e := range result.Errors {
		if e.Field == "type" {
			found = append(found, e)
		}
	}
	assert.Equal(t, len(result.Errors) == 0, result.Valid)
	assert.Len(t, result.Errors, len(found), "%v", result.Errors)
	return found
}

// OAS 3.0 takes one name in type: each list is an error at the type itself.
func TestTypeListRefusedAtOAS30(t *testing.T) {
	const body = `
info: {title: t, version: "1"}
paths:
  /p:
    get:
      parameters:
        - {name: q, in: query, schema: {type: [string]}}
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {type: object, properties: {p: {type: [string, integer]}}}
components:
  schemas:
    A: {type: [string, "null"]}
    B: {type: array, items: {type: []}}
    Unquoted: {type: [string, null]}
    Number: {type: [string, 5]}
    List: {type: [[string]]}
    Three: {type: [string, "null", integer]}
    C: {type: string, nullable: true}
`
	message := func(list, rest string) string {
		return `"type" is the list ` + list + `, which OpenAPI 3.0 does not support; it takes the name of one type` + rest
	}
	const useNullable, useAnyOf = ` Use "nullable: true" to admit null.`, ` Use "anyOf" for several types.`
	want := map[string]string{
		"components.schemas.A.type":                                                    message(`["string","null"]`, "."+useNullable),
		"components.schemas.B.items.type":                                              message("[]", "."),
		"components.schemas.Unquoted.type":                                             message(`["string",null]`, ", and null is not one."+useNullable),
		"components.schemas.Number.type":                                               message(`["string",5]`, ", and 5 is not one."),
		"components.schemas.List.type":                                                 message(`[["string"]]`, `, and ["string"] is not one.`),
		"components.schemas.Three.type":                                                message(`["string","null","integer"]`, "."+useNullable+useAnyOf),
		"paths./p.get.parameters[0].schema.type":                                       message(`["string"]`, "."),
		"paths./p.get.responses.200.content.application/json.schema.properties.p.type": message(`["string","integer"]`, "."+useAnyOf),
	}
	for _, version := range []string{"3.0.0", "3.0.1", "3.0.2", "3.0.3", "3.0.4"} {
		t.Run(version, func(t *testing.T) {
			got := make(map[string]string)
			for _, e := range typeErrors(t, "openapi: "+version+body) {
				got[e.Path] = e.Message
				assert.Equal(t, "https://spec.openapis.org/oas/v"+version+".html#schema-object", e.SpecRef)
			}
			assert.Equal(t, want, got)
		})
	}
}

// A document built in Go may hold the list as a []string.
func TestTypeListBuiltInGoRefusedAtOAS30(t *testing.T) {
	result, err := New().ValidateParsed(parser.ParseResult{
		Version: "3.0.3", OASVersion: parser.OASVersion303,
		Document: &parser.OAS3Document{
			OpenAPI: "3.0.3", OASVersion: parser.OASVersion303,
			Info:       &parser.Info{Title: "t", Version: "1"},
			Paths:      parser.Paths{},
			Components: &parser.Components{Schemas: map[string]*parser.Schema{"A": {Type: []string{"string", "null"}}}},
		},
	})
	require.NoError(t, err)
	require.Len(t, result.Errors, 1)
	assert.Equal(t, "components.schemas.A.type", result.Errors[0].Path)
	assert.Equal(t, []string{"string", "null"}, result.Errors[0].Value)
}

// The other versions take type from a JSON Schema draft that has null and lists.
func TestTypeListAcceptedOutsideOAS30(t *testing.T) {
	const schemas = `{A: {type: [string, "null"]}, B: {type: [string, integer]}, C: {type: "null"}}`
	for _, tt := range []struct{ version, spec string }{
		{"2.0", `swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions: ` + schemas},
		{"3.1.0", `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas: ` + schemas},
		{"3.2.0", `openapi: 3.2.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas: ` + schemas},
	} {
		t.Run(tt.version, func(t *testing.T) {
			assert.Empty(t, typeErrors(t, tt.spec))
		})
	}
}
