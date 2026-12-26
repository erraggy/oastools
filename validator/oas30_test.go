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

// The type faults of TestTypeInAnIgnoredPlaceAtOAS30, each with the path its
// error has below the schema that holds it.
var oas30TypeFaults = []struct{ name, typ, at string }{
	{"null", `"null"`, ""},
	{"a list", `[string, "null"]`, ".type"},
	{"a list of one name", `[string]`, ".type"},
	{"an unknown name", `strang`, ".type"},
	{"a number", `5`, ".type"},
}

// Where OAS 3.0 says content SHALL be ignored, no rule for `type` reports,
// whatever the fault, and where the same schema counts each fault is one error.
func TestTypeInAnIgnoredPlaceAtOAS30(t *testing.T) {
	const header = `
info: {title: t, version: "1"}
`
	const components = `
components:
  schemas: {T: {type: string}}
  parameters: {P: {name: p, in: query, schema: {type: string}}}
  headers: {H: {schema: {type: string}}}
  responses: {R: {description: ok}}
  requestBodies: {B: {content: {a/b: {}}}}
`
	operation := func(method, fields string) string {
		return header + "paths: {/a: {" + method + ": {summary: s, responses: {\"200\": {description: ok}}, " + fields + "}}}" + components
	}
	places := []struct {
		name string
		spec func(schema string) string
		// live is where the error is when the place counts, and empty for an ignored place.
		live string
	}{
		{name: "a schema that counts", live: "paths./a.post.requestBody.content.a/b.schema",
			spec: func(s string) string { return operation("post", "requestBody: {content: {a/b: {schema: "+s+"}}}") }},
		{name: "below a schema that counts", live: "paths./a.post.requestBody.content.a/b.schema.properties.p.not",
			spec: func(s string) string {
				return operation("post", "requestBody: {content: {a/b: {schema: {properties: {p: {not: "+s+"}}}}}}")
			}},
		{name: "beside a schema's $ref",
			spec: func(s string) string {
				return operation("post", "requestBody: {content: {a/b: {schema: {$ref: '#/components/schemas/T', type: "+strings.TrimSuffix(strings.TrimPrefix(s, "{type: "), "}")+"}}}}")
			}},
		{name: "below what stands beside a schema's $ref",
			spec: func(s string) string {
				return operation("post", "requestBody: {content: {a/b: {schema: {$ref: '#/components/schemas/T', properties: {p: {items: "+s+"}}, not: "+s+"}}}}")
			}},
		{name: "beside a parameter's $ref",
			spec: func(s string) string {
				return operation("post", "parameters: [{$ref: '#/components/parameters/P', schema: "+s+", content: {a/b: {schema: "+s+"}}}]")
			}},
		{name: "beside a header's $ref",
			spec: func(s string) string {
				return operation("post", "requestBody: {content: {multipart/form-data: {encoding: {p: {headers: {X: {$ref: '#/components/headers/H', schema: "+s+"}}}}}}}")
			}},
		{name: "beside a response's $ref",
			spec: func(s string) string {
				return operation("post", "callbacks: {c: {https://h: {post: {responses: {\"200\": {$ref: '#/components/responses/R', content: {a/b: {schema: "+s+"}}, headers: {X: {schema: "+s+"}}}}}}}}")
			}},
		{name: "beside a request body's $ref",
			spec: func(s string) string {
				return operation("post", "requestBody: {$ref: '#/components/requestBodies/B', content: {a/b: {schema: "+s+"}}}")
			}},
		{name: "the requestBody of a GET",
			spec: func(s string) string { return operation("get", "requestBody: {content: {a/b: {schema: "+s+"}}}") }},
		{name: "the headers of an encoding that does not apply",
			spec: func(s string) string {
				return operation("post", "requestBody: {content: {application/json: {encoding: {p: {headers: {X: {schema: "+s+"}}}}}}}")
			}},
		{name: "a component beside its $ref",
			spec: func(s string) string {
				return header + "paths: {}" + strings.Replace(components, "schemas: {T: {type: string}}",
					"schemas: {T: {type: string}, A: {$ref: '#/components/schemas/T', allOf: ["+s+"], additionalProperties: "+s+"}}", 1)
			}},
	}
	for _, place := range places {
		for _, fault := range oas30TypeFaults {
			t.Run(place.name+"/"+fault.name, func(t *testing.T) {
				found := errorsAt(t, "openapi: 3.0.3"+place.spec("{type: "+fault.typ+"}"))
				if place.live == "" {
					assert.Empty(t, found)
					return
				}
				require.Len(t, found, 1)
				assert.Contains(t, found, place.live+fault.at)
			})
		}
	}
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

// A schema that a document built in Go holds beside a $ref and also where it
// counts is reported once.
func TestSharedTypeReportedOnceAtOAS30(t *testing.T) {
	for _, typ := range []any{"null", []any{"string", "null"}} {
		shared := &parser.Schema{Type: typ}
		result, err := New().ValidateParsed(parser.ParseResult{
			Version: "3.0.3", OASVersion: parser.OASVersion303,
			Document: &parser.OAS3Document{
				OpenAPI: "3.0.3", OASVersion: parser.OASVersion303,
				Info:  &parser.Info{Title: "t", Version: "1"},
				Paths: parser.Paths{},
				Components: &parser.Components{Schemas: map[string]*parser.Schema{
					"A": {Type: "object"},
					"B": {Type: "object", Properties: map[string]*parser.Schema{
						"a": {Ref: "#/components/schemas/A", Not: shared},
						"b": shared,
					}},
				}},
			},
		})
		require.NoError(t, err)
		require.Len(t, result.Errors, 1, "%v", typ)
		assert.Contains(t, result.Errors[0].Path, "components.schemas.B.properties.b", "%v", typ)
	}
}
