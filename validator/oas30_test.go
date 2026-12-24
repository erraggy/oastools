package validator

import (
	"strings"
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
    Twice: {type: [string, string]}
    TwiceOrNull: {type: [string, "null", string, "null"]}
    OnlyNull: {type: ["null"]}
    OnlyUnquoted: {type: [null]}
    C: {type: string, nullable: true}
`
	message := func(list, rest string) string {
		return `"type" is the list ` + list + `, which OpenAPI 3.0 does not support; it takes the name of one type` + rest
	}
	const (
		useNullable = ` Use "nullable: true" beside the type to admit null.`
		useAnyOf    = ` Use "anyOf" for several types.`
		useBoth     = ` Use "anyOf" for several types, with "nullable: true" beside one of them to admit null.`
		useEnum     = ` Use "enum: [null]" to admit null alone.`
	)
	want := map[string]string{
		"components.schemas.A.type":                                                    message(`["string","null"]`, "."+useNullable),
		"components.schemas.B.items.type":                                              message("[]", "."),
		"components.schemas.Unquoted.type":                                             message(`["string",null]`, ", and null is not one."+useNullable),
		"components.schemas.Number.type":                                               message(`["string",5]`, ", and 5 is not one."),
		"components.schemas.List.type":                                                 message(`[["string"]]`, `, and ["string"] is not one.`),
		"components.schemas.Three.type":                                                message(`["string","null","integer"]`, "."+useBoth),
		"components.schemas.Twice.type":                                                message(`["string","string"]`, "."),
		"components.schemas.TwiceOrNull.type":                                          message(`["string","null","string","null"]`, "."+useNullable),
		"components.schemas.OnlyNull.type":                                             message(`["null"]`, "."+useEnum),
		"components.schemas.OnlyUnquoted.type":                                         message(`[null]`, ", and null is not one."+useEnum),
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

// The nullable of OAS 3.0 says nothing without a type beside it, so it is not what
// stands for null alone.
func TestNullTypeAtOAS30SaysWhatAdmitsNull(t *testing.T) {
	found := typeErrors(t, `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    A: {type: "null"}
`)
	require.Len(t, found, 1)
	assert.Equal(t, "components.schemas.A", found[0].Path)
	assert.Equal(t, `"null" is not a valid type for OpenAPI 3.0; valid types are: array, boolean, integer, number, object, string. Use "enum: [null]" to admit null alone, or "nullable: true" beside one of those types to admit null as well.`, found[0].Message)
}

// OAS 3.0 ignores what stands beside a $ref. A schema held there is still
// checked, as one that another $ref may name.
func TestTypeBesideARefAtOAS30(t *testing.T) {
	const body = `
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    T: {type: string}
    A: {$ref: '#/components/schemas/T', type: [string, "null"]}
    B: {$ref: '#/components/schemas/T', type: "null"}
    C: {type: object, properties: {p: {$ref: '#/components/schemas/T', type: [string, integer]}}}
`
	for _, version := range []string{"3.0.0", "3.0.4"} {
		t.Run(version, func(t *testing.T) {
			assert.Empty(t, typeErrors(t, "openapi: "+version+body))
		})
	}
	found := typeErrors(t, "openapi: 3.0.3"+body+`    D: {$ref: '#/components/schemas/T', properties: {p: {type: [string]}}}
`)
	require.Len(t, found, 1)
	assert.Equal(t, "components.schemas.D.properties.p.type", found[0].Path)
}

// A list that a document repeats by alias is cut in the error at each use.
func TestLongTypeListCutAtOAS30(t *testing.T) {
	long := strings.Repeat("a", 50_000)
	found := typeErrors(t, `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
x-t: &t `+long+`
components:
  schemas:
    A: {type: [*t]}
    B: {type: [*t]}
`)
	require.Len(t, found, 2)
	list := `["` + long[:198] + "... (cut from a list of 1)"
	for _, e := range found {
		assert.Equal(t, `"type" is the list `+list+`, which OpenAPI 3.0 does not support; it takes the name of one type.`, e.Message)
		assert.Equal(t, list, e.Value)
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
