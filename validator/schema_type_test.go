package validator

import (
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// errorsAt validates spec and returns the message of each error by its path.
func errorsAt(t *testing.T, spec string) map[string]string {
	t.Helper()
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	require.NoError(t, err)
	result, err := ValidateWithOptions(WithParsed(*parsed), WithIncludeWarnings(false))
	require.NoError(t, err)
	found := make(map[string]string, len(result.Errors))
	for _, e := range result.Errors {
		assert.NotContains(t, found, e.Path, "one error at a path: %s", e.Message)
		found[e.Path] = e.Message
	}
	return found
}

const (
	notJSONType = `"strang" is not a type here; it must be one of: array, boolean, integer, null, number, object, string`
	notOAS30    = `"strang" is not a type here; it must be one of: array, boolean, integer, number, object, string`
	notOAS2Item = `"strang" is not a type here; it must be one of: array, boolean, integer, number, string`
)

func TestSchemaTypeNamesAndLists(t *testing.T) {
	const schemas = `
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Known: {type: integer}
    Absent: {description: any}
    OnlyNull: {type: "null"}
    Unknown: {type: strang}
    UpperCase: {type: String}
    File: {type: file}
    Empty: {type: ""}
    Number: {type: 5}
    Bool: {type: true}
    Object: {type: {a: 1}}
    List: {type: [string, "null", integer]}
    ListUnknown: {type: [string, strang]}
    ListNumber: {type: [1, string]}
    ListNull: {type: [string, null]}
    ListTwice: {type: [string, integer, string]}
    ListNested: {type: [string, [integer]]}
`
	const oneOf31 = `is not a type here; it must be one of: array, boolean, integer, null, number, object, string`
	want := map[string]string{
		"components.schemas.Unknown.type":        notJSONType,
		"components.schemas.UpperCase.type":      `"String" ` + oneOf31,
		"components.schemas.File.type":           `"file" ` + oneOf31,
		"components.schemas.Empty.type":          `"" ` + oneOf31,
		"components.schemas.Number.type":         `"type" is 5; it must be the name of a type`,
		"components.schemas.Bool.type":           `"type" is true; it must be the name of a type`,
		"components.schemas.Object.type":         `"type" is an object; it must be the name of a type`,
		"components.schemas.ListUnknown.type[1]": notJSONType,
		"components.schemas.ListNumber.type[0]":  `"type" lists 1; each entry must be the name of a type`,
		"components.schemas.ListNull.type[1]":    `"type" lists null; each entry must be the name of a type. To admit null, write it in quotes: "null"`,
		"components.schemas.ListTwice.type[2]":   `"type" lists "string" more than once; remove the repeat`,
		"components.schemas.ListNested.type[1]":  `"type" lists a list; each entry must be the name of a type`,
	}
	for _, version := range []string{"3.1.0", "3.1.2", "3.2.0"} {
		t.Run(version, func(t *testing.T) {
			assert.Equal(t, want, errorsAt(t, "openapi: "+version+schemas))
		})
	}
}

// OAS 3.0 has no "null", which gets one error of its own.
func TestSchemaTypeNamesAtOAS30(t *testing.T) {
	found := errorsAt(t, `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Known: {type: integer}
    OnlyNull: {type: "null"}
    Unknown: {type: strang}
    Number: {type: 5}
    BesideRef: {$ref: '#/components/schemas/Known', type: strang}
`)
	require.Contains(t, found, "components.schemas.OnlyNull")
	delete(found, "components.schemas.OnlyNull")
	assert.Equal(t, map[string]string{
		"components.schemas.Unknown.type": notOAS30,
		"components.schemas.Number.type":  `"type" is 5; it must be the name of a type`,
	}, found)
}

// From OAS 3.1 the keywords beside a $ref count.
func TestSchemaTypeBesideRefAtOAS31(t *testing.T) {
	assert.Equal(t, map[string]string{"components.schemas.BesideRef.type": notJSONType}, errorsAt(t, `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Known: {type: integer}
    BesideRef: {$ref: '#/components/schemas/Known', type: strang}
`))
}

func TestTypeAtEveryOAS2Position(t *testing.T) {
	assert.Equal(t, map[string]string{
		"definitions.Unknown.type":                      notJSONType,
		"definitions.Number.type":                       `"type" is 5; it must be the name of a type`,
		"definitions.Tuple.items[1].type":               notJSONType,
		"definitions.Nested.properties.p.type":          notJSONType,
		"definitions.Nested.properties.file.type":       `"file" is not a type here; it must be one of: array, boolean, integer, null, number, object, string`,
		"definitions.Nested.allOf[0].items.type":        notJSONType,
		"parameters.Body.schema.type":                   notJSONType,
		"parameters.Query.type":                         notOAS2Item,
		"responses.R.schema.type":                       notJSONType,
		"responses.R.headers.X-H.type":                  notOAS2Item,
		"responses.R.headers.X-Object.type":             `"object" is not a type here; it must be one of: array, boolean, integer, number, string`,
		"responses.R.headers.X-List.items.type":         notOAS2Item,
		"paths./p.parameters[0].type":                   notOAS2Item,
		"paths./p.put.parameters[0].schema.type":        `"type" is "file", which a body parameter may not have; send a file with a parameter that has in: formData`,
		"paths./f.post.parameters[1].type":              `"type" is "file", which only a parameter with in: formData may have`,
		"paths./f.post.parameters[2].type":              `"object" is not a type here; it must be one of: array, boolean, file, integer, number, string`,
		"paths./f.post.parameters[3].items.items.type":  `"file" is not a type here; it must be one of: array, boolean, integer, number, string`,
		"paths./f.post.responses.default.schema.type":   notJSONType,
		"paths./f.post.responses.400.schema.items.type": notJSONType,
		"paths./f.post.responses.400.headers.X-H.type":  notOAS2Item,
	}, errorsAt(t, `swagger: "2.0"
info: {title: t, version: "1"}
definitions:
  Known: {type: integer}
  Download: {type: file}
  Unknown: {type: strang}
  Number: {type: 5}
  BesideRef: {$ref: '#/definitions/Known', type: strang}
  Tuple:
    type: array
    items: [{type: string}, {type: strang}]
    additionalItems: {type: strang}
  Nested:
    type: object
    properties: {p: {type: strang}, file: {type: file}}
    additionalProperties: {type: string}
    allOf: [{type: array, items: {type: strang}}]
parameters:
  Body: {name: b, in: body, schema: {type: strang}}
  Query: {name: q, in: query, type: strang}
responses:
  R:
    description: ok
    schema: {type: strang}
    headers:
      X-H: {type: strang}
      X-Object: {type: object}
      X-List: {type: array, items: {type: strang}}
paths:
  /p:
    parameters:
      - {name: q, in: query, type: strang}
    post:
      parameters:
        - {name: b, in: body, schema: {type: string}}
      responses: {"200": {description: ok, schema: {$ref: '#/definitions/Download'}}}
    put:
      parameters:
        - {name: b, in: body, schema: {type: file}}
      responses: {"200": {description: ok, schema: {type: file}}}
    patch:
      parameters:
        - {name: b, in: body, schema: {$ref: '#/definitions/Known', type: file}}
      responses: {"200": {description: ok, schema: {$ref: '#/definitions/Known', type: strang}}}
  /f:
    post:
      consumes: [multipart/form-data]
      parameters:
        - {name: a, in: formData, type: file}
        - {name: b, in: query, type: file}
        - {name: c, in: formData, type: object}
        - {name: d, in: query, type: array, items: {type: array, items: {type: file}}}
      responses:
        default: {description: ok, schema: {type: strang}}
        "400":
          description: bad
          schema: {type: array, items: {type: strang}}
          headers: {X-H: {type: strang}}
`))
}

// Every position that holds a schema at OAS 3.x, a callback's request body among
// them.
func TestTypeAtEveryOAS3Position(t *testing.T) {
	want := map[string]string{}
	for _, path := range []string{
		"paths./p.parameters[0].schema",
		"paths./p.post.parameters[0].schema",
		"paths./p.post.parameters[1].content.text/plain.schema",
		"paths./p.post.requestBody.content.multipart/form-data.schema",
		"paths./p.post.requestBody.content.multipart/form-data.encoding.a.headers.X-E.schema",
		"paths./p.post.responses.200.content.text/plain.schema",
		"paths./p.post.responses.200.headers.X-H.schema",
		"paths./p.post.responses.default.headers.X-C.content.text/plain.schema",
		"paths./p.post.callbacks.c.https://h.parameters[0].schema",
		"paths./p.post.callbacks.c.https://h.post.parameters[0].schema",
		"paths./p.post.callbacks.c.https://h.post.requestBody.content.text/plain.schema",
		"paths./p.post.callbacks.c.https://h.post.responses.200.content.text/plain.schema",
		"components.schemas.S",
		"components.parameters.P.schema",
		"components.headers.H.schema",
		"components.requestBodies.B.content.text/plain.schema",
		"components.responses.R.content.text/plain.schema",
		"components.callbacks.C.https://h.post.requestBody.content.text/plain.schema",
	} {
		want[path+".type"] = notOAS30
	}
	const body = `
info: {title: t, version: "1"}
paths:
  /p:
    parameters:
      - {name: q, in: query, schema: {type: strang}}
    post:
      parameters:
        - {name: r, in: query, schema: {type: strang}}
        - {name: s, in: query, content: {text/plain: {schema: {type: strang}}}}
      requestBody:
        content:
          multipart/form-data:
            schema: {type: strang}
            encoding: {a: {headers: {X-E: {schema: {type: strang}}}}}
      responses:
        "200":
          description: ok
          content: {text/plain: {schema: {type: strang}}}
          headers: {X-H: {schema: {type: strang}}}
        default:
          description: ok
          headers: {X-C: {content: {text/plain: {schema: {type: strang}}}}}
      callbacks:
        c:
          https://h:
            parameters:
              - {name: q, in: query, schema: {type: strang}}
            post:
              parameters:
                - {name: r, in: query, schema: {type: strang}}
              requestBody: {content: {text/plain: {schema: {type: strang}}}}
              responses: {"200": {description: ok, content: {text/plain: {schema: {type: strang}}}}}
components:
  schemas: {S: {type: strang}}
  parameters: {P: {name: p, in: query, schema: {type: strang}}}
  headers: {H: {schema: {type: strang}}}
  requestBodies: {B: {content: {text/plain: {schema: {type: strang}}}}}
  responses: {R: {description: ok, content: {text/plain: {schema: {type: strang}}}}}
  callbacks:
    C:
      https://h:
        post:
          requestBody: {content: {text/plain: {schema: {type: strang}}}}
          responses: {"200": {description: ok}}
`
	t.Run("3.0.3", func(t *testing.T) {
		assert.Equal(t, want, errorsAt(t, "openapi: 3.0.3"+body))
	})

	for path := range want {
		want[path] = notJSONType
	}
	t.Run("3.1.0", func(t *testing.T) {
		want["components.pathItems.I.get.parameters[0].schema.type"] = notJSONType
		want["webhooks.w.post.requestBody.content.text/plain.schema.type"] = notJSONType
		const added = `  pathItems:
    I: {get: {parameters: [{name: q, in: query, schema: {type: strang}}]}}
webhooks:
  w: {post: {requestBody: {content: {text/plain: {schema: {type: strang}}}}}}
`
		assert.Equal(t, want, errorsAt(t, "openapi: 3.1.0"+body+added))
	})
}

// Each field of parser.Schema that holds schemas is reached at OAS 3.1, so a new
// one has to be added to the walk. additionalItems is a keyword of OAS 2.0's
// draft alone.
func TestTypeUnderEverySchemaKeyword(t *testing.T) {
	bad := func() *parser.Schema { return &parser.Schema{Type: "strang"} }
	schemaOrBool := map[string]bool{"Items": true, "AdditionalProperties": true, "UnevaluatedItems": true, "UnevaluatedProperties": true}

	typ := reflect.TypeFor[parser.Schema]()
	reached := 0
	for i := range typ.NumField() {
		field := typ.Field(i)
		keyword := strings.Split(field.Tag.Get("json"), ",")[0]
		var value any
		path := keyword
		switch {
		case field.Type == reflect.TypeFor[*parser.Schema]():
			value = bad()
		case field.Type == reflect.TypeFor[[]*parser.Schema]():
			value, path = []*parser.Schema{nil, bad()}, keyword+"[1]"
		case field.Type == reflect.TypeFor[map[string]*parser.Schema]():
			value, path = map[string]*parser.Schema{"a": nil, "b": bad()}, keyword+".b"
		case schemaOrBool[field.Name]:
			value = bad()
		default:
			continue
		}
		reached++
		t.Run(field.Name, func(t *testing.T) {
			schema := &parser.Schema{}
			reflect.ValueOf(schema).Elem().Field(i).Set(reflect.ValueOf(value))
			result, err := New().ValidateParsed(parser.ParseResult{
				Version: "3.1.0", OASVersion: parser.OASVersion310,
				Document: &parser.OAS3Document{
					OpenAPI: "3.1.0", OASVersion: parser.OASVersion310,
					Info:       &parser.Info{Title: "t", Version: "1"},
					Components: &parser.Components{Schemas: map[string]*parser.Schema{"S": schema}},
				},
			})
			require.NoError(t, err)
			require.Len(t, result.Errors, 1)
			assert.Equal(t, "components.schemas.S."+path+".type", result.Errors[0].Path)
		})
	}
	assert.Equal(t, 19, reached)
}

// What a keyword holds is not a schema where the version does not have the keyword.
func TestTypeUnderKeywordTheVersionLacks(t *testing.T) {
	assert.Empty(t, errorsAt(t, `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    S: {type: object, patternProperties: {a: {type: strang}}}
`))
	assert.Empty(t, errorsAt(t, `swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  Not: {not: {type: strang}}
  OneOf: {oneOf: [{properties: {a: {type: strang}}}]}
  AnyOf: {anyOf: [{type: strang}]}
  AdditionalItems: {items: [{type: string}], additionalItems: {type: strang}}
  PatternProperties: {patternProperties: {a: {type: strang}}}
`))
	assert.Equal(t, map[string]string{"definitions.S.allOf[0].type": notJSONType}, errorsAt(t, `swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  S: {oneOf: [{type: strang}], not: {type: strang}, allOf: [{type: strang}]}
`), "a schema after an ignored one")
}

// JSON Schema requires a list in `type` to hold at least one name.
func TestEmptyTypeList(t *testing.T) {
	for _, tt := range []struct{ name, spec, path, specRef string }{
		{"2.0", `swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  S: {type: []}
`, "definitions.S.type", "https://spec.openapis.org/oas/v2.0.html#schema-object"},
		{"3.1", `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    S: {type: []}
`, "components.schemas.S.type", "https://spec.openapis.org/oas/v3.1.0.html#schema-object"},
		{"3.2", `openapi: 3.2.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    S: {type: []}
`, "components.schemas.S.type", "https://spec.openapis.org/oas/v3.2.0.html#schema-object"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			result := validateSpec(t, tt.spec)
			assert.False(t, result.Valid)
			assert.Empty(t, result.Warnings)
			require.Len(t, result.Errors, 1)
			assert.Equal(t, tt.path, result.Errors[0].Path)
			assert.Equal(t, `"type" is an empty list; it must name at least one type`, result.Errors[0].Message)
			assert.Equal(t, "type", result.Errors[0].Field)
			assert.Equal(t, tt.specRef, result.Errors[0].SpecRef)
			assert.Nil(t, result.Errors[0].Value)
		})
	}
}

// OAS 2.0 takes `type` from JSON Schema draft 4, which allows a list, and holds
// each entry to the rules a single name has.
func TestTypeListAtOAS2(t *testing.T) {
	const notHere = ` is not a type here; it must be one of: array, boolean, integer, null, number, object, string`
	assert.Equal(t, map[string]string{
		"definitions.Unknown.type[1]":                notJSONType,
		"definitions.Number.type[0]":                 `"type" lists 5; each entry must be the name of a type`,
		"definitions.ListsNull.type[1]":              `"type" lists null; each entry must be the name of a type. To admit null, write it in quotes: "null"`,
		"definitions.Twice.type[1]":                  `"type" lists "string" more than once; remove the repeat`,
		"definitions.File.type[0]":                   `"file"` + notHere,
		"definitions.Nested.properties.p.type[0]":    notJSONType,
		"paths./p.post.parameters[0].schema.type[0]": notJSONType,
		"paths./p.post.responses.200.schema.type[1]": notJSONType,
	}, errorsAt(t, `swagger: "2.0"
info: {title: t, version: "1"}
definitions:
  Nullable: {type: [string, "null"]}
  OnlyNull: {type: "null"}
  One: {type: [string]}
  Unknown: {type: [string, strang]}
  Number: {type: [5]}
  ListsNull: {type: [string, null]}
  Twice: {type: [string, string]}
  File: {type: [file]}
  Nested: {properties: {p: {type: [strang]}, q: {type: [integer, "null"]}}}
paths:
  /p:
    post:
      parameters:
        - {name: b, in: body, schema: {type: [strang]}}
      responses: {"200": {description: ok, schema: {type: [string, strang]}}}
`))
}

// A document built in Go may hold the list as a []string.
func TestTypeListBuiltInGo(t *testing.T) {
	result, err := New().ValidateParsed(parser.ParseResult{
		Version: "3.1.0", OASVersion: parser.OASVersion310,
		Document: &parser.OAS3Document{
			OpenAPI: "3.1.0", OASVersion: parser.OASVersion310,
			Info: &parser.Info{Title: "t", Version: "1"},
			Components: &parser.Components{Schemas: map[string]*parser.Schema{
				"Good": {Type: []string{"string", "null"}},
				"Bad":  {Type: []string{"string", "string"}},
				"None": {Type: []string{}},
			}},
		},
	})
	require.NoError(t, err)
	require.Len(t, result.Errors, 2)
	assert.Equal(t, "components.schemas.Bad.type[1]", result.Errors[0].Path)
	assert.Equal(t, "string", result.Errors[0].Value)
	assert.Equal(t, "https://spec.openapis.org/oas/v3.1.0.html#schema-object", result.Errors[0].SpecRef)
	assert.Equal(t, "components.schemas.None.type", result.Errors[1].Path)
	assert.Nil(t, result.Errors[1].Value)
}

// A long name is cut, and a list that a document repeats by alias costs a few
// errors at each use however long it is.
func TestTypeErrorsStaySmall(t *testing.T) {
	long := strings.Repeat("é", 250_000)
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
x-list: &list [` + strings.Repeat("strang, ", 5000) + `]
components:
  schemas:
    Name: {type: ` + long + `}
    A: {type: *list}
    B: {type: *list}
`)))
	require.NoError(t, err)

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	result, err := ValidateWithOptions(WithParsed(*parsed))
	runtime.ReadMemStats(&after)
	require.NoError(t, err)
	assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(200_000), "bytes allocated")

	require.Len(t, result.Errors, 17)
	name := result.Errors[16]
	assert.Equal(t, "components.schemas.Name.type", name.Path)
	assert.Equal(t, strings.Repeat("é", 50)+"...", name.Value)
	assert.Less(t, len(name.Message), 250)
}

// An error carries the name it is about, and nothing for a value of any size.
func TestTypeErrorValue(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    A: {type: strang}
    B: {type: {a: 1}}
    C: {type: [[string]]}
    D: {type: [5]}
`)))
	require.NoError(t, err)
	result, err := ValidateWithOptions(WithParsed(*parsed))
	require.NoError(t, err)
	values := make([]any, 0, len(result.Errors))
	for _, e := range result.Errors {
		assert.Equal(t, "type", e.Field)
		values = append(values, e.Value)
	}
	assert.Equal(t, []any{"strang", nil, nil, 5}, values)
}

// A value is written the same whether it comes from YAML or from JSON, whose numbers
// are floats.
func TestTypeErrorWritesTheValueAsTheDocumentDoes(t *testing.T) {
	want := map[string]string{
		"components.schemas.A.type":    `"type" is 1000000; it must be the name of a type`,
		"components.schemas.B.type[0]": `"type" lists 12345678901; each entry must be the name of a type`,
		"components.schemas.C.type":    `"type" is 1.5; it must be the name of a type`,
	}
	assert.Equal(t, want, errorsAt(t, `{"openapi": "3.1.0", "info": {"title": "t", "version": "1"}, "paths": {},
"components": {"schemas": {"A": {"type": 1000000}, "B": {"type": [12345678901]}, "C": {"type": 1.5}}}}`))
	want["components.schemas.D.type"] = `"2020-01-02" is not a type here; it must be one of: array, boolean, integer, null, number, object, string`
	assert.Equal(t, want, errorsAt(t, `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    A: {type: 1000000}
    B: {type: [12345678901]}
    C: {type: 1.5}
    D: {type: 2020-01-02}
`))
}

func TestCutText(t *testing.T) {
	assert.Equal(t, strings.Repeat("a", 100), cutText(strings.Repeat("a", 100)))
	assert.Equal(t, strings.Repeat("a", 100)+"...", cutText(strings.Repeat("a", 101)))
	assert.Equal(t, "a"+strings.Repeat("é", 49)+"...", cutText("a"+strings.Repeat("é", 60)), "a character at the cut")
}
