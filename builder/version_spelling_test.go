package builder

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/erraggy/oastools/parser"
	"github.com/erraggy/oastools/validator"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

type spellingOwner struct {
	Name string `json:"name"`
}

// spellingVersions are the versions each spelling case is built at. The OAS
// 3.1 expectation applies to 3.2 too.
var spellingVersions = []parser.OASVersion{
	parser.OASVersion20, parser.OASVersion303, parser.OASVersion310, parser.OASVersion320,
}

// spellingCase builds a document and names the object in it to compare. The
// expectations are YAML for the object at OAS 2.0, 3.0 and 3.1 and later.
type spellingCase struct {
	name  string
	build func(b *Builder)
	at    func(t *testing.T, doc map[string]any, v parser.OASVersion) any
	oas2  string
	oas30 string
	oas31 string
}

// fieldCase builds the schema of value, an anonymous struct with one field
// named f, as the component T and compares that field's schema.
func fieldCase(name string, value any, oas2, oas30, oas31 string) spellingCase {
	return spellingCase{
		name:  name,
		build: func(b *Builder) { b.RegisterTypeAs("T", value) },
		at:    fieldAt,
		oas2:  oas2,
		oas30: oas30,
		oas31: oas31,
	}
}

// paramCase builds GET /p with one query parameter and compares it.
func paramCase(name string, opt OperationOption, oas2, oas30, oas31 string) spellingCase {
	return spellingCase{
		name: name,
		build: func(b *Builder) {
			b.AddOperation(http.MethodGet, "/p", opt, WithResponse(http.StatusOK, nil))
		},
		at:    paramAt,
		oas2:  oas2,
		oas30: oas30,
		oas31: oas31,
	}
}

func fieldAt(t *testing.T, doc map[string]any, v parser.OASVersion) any {
	t.Helper()
	if v == parser.OASVersion20 {
		return dig(t, doc, "definitions", "T", "properties", "f")
	}
	return dig(t, doc, "components", "schemas", "T", "properties", "f")
}

func paramAt(t *testing.T, doc map[string]any, _ parser.OASVersion) any {
	t.Helper()
	params, ok := dig(t, doc, "paths", "/p", "get", "parameters").([]any)
	require.True(t, ok)
	require.Len(t, params, 1)
	return params[0]
}

func formFieldAt(t *testing.T, doc map[string]any, v parser.OASVersion) any {
	t.Helper()
	if v == parser.OASVersion20 {
		return paramAt(t, doc, v)
	}
	return dig(t, doc, "paths", "/p", "get", "requestBody", "content",
		"application/x-www-form-urlencoded", "schema", "properties", "f")
}

func dig(t *testing.T, node any, keys ...string) any {
	t.Helper()
	for _, key := range keys {
		m, ok := node.(map[string]any)
		require.True(t, ok, "no object at %q", key)
		node, ok = m[key]
		require.True(t, ok, "no member %q", key)
	}
	return node
}

// asJSON returns a YAML or JSON text as encoding/json reads it, so numbers,
// booleans and strings compare by the JSON type they are written as.
func asJSON(t *testing.T, text []byte) any {
	t.Helper()
	var v any
	require.NoError(t, yaml.Unmarshal(text, &v))
	data, err := json.Marshal(v)
	require.NoError(t, err)
	var out any
	require.NoError(t, json.Unmarshal(data, &out))
	return out
}

func requireValidText(t *testing.T, text []byte) {
	t.Helper()
	pr, err := parser.ParseWithOptions(parser.WithBytes(text))
	require.NoError(t, err)
	require.Empty(t, pr.Errors)
	res, err := validator.ValidateWithOptions(validator.WithParsed(*pr))
	require.NoError(t, err)
	assert.Empty(t, res.Errors)
}

func TestSchemasSpelledForVersion(t *testing.T) {
	ownerRef := func(v string) string {
		return `'#/` + v + `/builder.spellingOwner'`
	}
	oas2Ref, oas3Ref := ownerRef("definitions"), ownerRef("components/schemas")

	cases := []spellingCase{
		fieldCase("pointer to string", struct {
			F *string `json:"f"`
		}{},
			`
type: string
x-nullable: true
`, `
type: string
nullable: true
`, `
type: [string, "null"]
`),
		fieldCase("pointer to time", struct {
			F *time.Time `json:"f"`
		}{},
			`
type: string
format: date-time
x-nullable: true
`, `
type: string
format: date-time
nullable: true
`, `
type: [string, "null"]
format: date-time
`),
		fieldCase("pointer to slice", struct {
			F *[]string `json:"f"`
		}{},
			`
type: array
items: {type: string}
x-nullable: true
`, `
type: array
items: {type: string}
nullable: true
`, `
type: [array, "null"]
items: {type: string}
`),
		fieldCase("pointer to map", struct {
			F *map[string]int `json:"f"`
		}{},
			`
type: object
additionalProperties: {type: integer, format: int32}
x-nullable: true
`, `
type: object
additionalProperties: {type: integer, format: int32}
nullable: true
`, `
type: [object, "null"]
additionalProperties: {type: integer, format: int32}
`),
		fieldCase("slice of pointers", struct {
			F []*string `json:"f"`
		}{},
			`
type: array
items: {type: string, x-nullable: true}
`, `
type: array
items: {type: string, nullable: true}
`, `
type: array
items: {type: [string, "null"]}
`),
		fieldCase("map of pointers", struct {
			F map[string]*int `json:"f"`
		}{},
			`
type: object
additionalProperties: {type: integer, format: int32, x-nullable: true}
`, `
type: object
additionalProperties: {type: integer, format: int32, nullable: true}
`, `
type: object
additionalProperties: {type: [integer, "null"], format: int32}
`),
		fieldCase("pointer to any", struct {
			F *any `json:"f"`
		}{}, `{}`, `{}`, `{}`),
		fieldCase("pointer with enum", struct {
			F *string `json:"f" oas:"enum=a|b"`
		}{},
			`
type: string
enum: [a, b]
x-nullable: true
`, `
type: string
enum: [a, b]
nullable: true
`, `
type: [string, "null"]
enum: [a, b]
`),
		fieldCase("pointer to integer with enum", struct {
			F *int `json:"f" oas:"enum=1|2,default=1"`
		}{},
			`
type: integer
format: int32
enum: [1, 2]
default: 1
x-nullable: true
`, `
type: integer
format: int32
enum: [1, 2]
default: 1
nullable: true
`, `
type: [integer, "null"]
format: int32
enum: [1, 2]
default: 1
`),
		fieldCase("pointer with a tag", struct {
			F *string `json:"f" oas:"description=d"`
		}{},
			`
type: string
description: d
x-nullable: true
`, `
type: string
description: d
nullable: true
`, `
type: [string, "null"]
description: d
`),
		fieldCase("pointer tagged not nullable", struct {
			F *string `json:"f" oas:"nullable=false"`
		}{}, `type: string`, `type: string`, `type: string`),
		fieldCase("nullable tag", struct {
			F string `json:"f" oas:"nullable=true"`
		}{},
			`
type: string
x-nullable: true
`, `
type: string
nullable: true
`, `
type: [string, "null"]
`),
		fieldCase("nullable tag on any", struct {
			F any `json:"f" oas:"nullable=true"`
		}{}, `{}`, `{}`, `{}`),
		fieldCase("nullable tag on a struct", struct {
			F spellingOwner `json:"f" oas:"nullable=true"`
		}{},
			`
allOf: [{$ref: `+oas2Ref+`}]
x-nullable: true
`, `
anyOf: [{$ref: `+oas3Ref+`}, {enum: [null]}]
`, `
anyOf: [{$ref: `+oas3Ref+`}, {type: "null"}]
`),
		fieldCase("nullable tag and description on a struct", struct {
			F spellingOwner `json:"f" oas:"nullable=true,description=d"`
		}{},
			`
allOf: [{$ref: `+oas2Ref+`}]
description: d
x-nullable: true
`, `
anyOf: [{$ref: `+oas3Ref+`}, {enum: [null]}]
description: d
`, `
anyOf: [{$ref: `+oas3Ref+`}, {type: "null"}]
description: d
`),
		fieldCase("description on a struct", struct {
			F spellingOwner `json:"f" oas:"description=d"`
		}{},
			`
allOf: [{$ref: `+oas2Ref+`}]
description: d
`, `
allOf: [{$ref: `+oas3Ref+`}]
description: d
`, `
$ref: `+oas3Ref+`
description: d
`),
		fieldCase("duration values", struct {
			F *time.Duration `json:"f" oas:"example=1s,default=250,enum=1ms|2,minimum=1us,maximum=1h,nullable=false"`
		}{}, `
type: integer
format: int64
example: 1000000000
default: 250
enum: [1000000, 2]
minimum: 1000
maximum: 3600000000000
`, `
type: integer
format: int64
example: 1000000000
default: 250
enum: [1000000, 2]
minimum: 1000
maximum: 3600000000000
`, `
type: integer
format: int64
example: 1000000000
default: 250
enum: [1000000, 2]
minimum: 1000
maximum: 3600000000000
`),
		fieldCase("writeOnly and deprecated", struct {
			F string `json:"f" oas:"writeOnly=true,deprecated=true"`
		}{},
			`
type: string
x-write-only: true
x-deprecated: true
`, `
type: string
writeOnly: true
deprecated: true
`, `
type: string
writeOnly: true
deprecated: true
`),
		fieldCase("enum on integer", struct {
			F int `json:"f" oas:"enum=1|2|3"`
		}{},
			`
type: integer
format: int32
enum: [1, 2, 3]
`, `
type: integer
format: int32
enum: [1, 2, 3]
`, `
type: integer
format: int32
enum: [1, 2, 3]
`),
		fieldCase("enum on number", struct {
			F float64 `json:"f" oas:"enum=0.5|1.5"`
		}{},
			`
type: number
format: double
enum: [0.5, 1.5]
`, `
type: number
format: double
enum: [0.5, 1.5]
`, `
type: number
format: double
enum: [0.5, 1.5]
`),
		fieldCase("enum on boolean", struct {
			F bool `json:"f" oas:"enum=true|false"`
		}{},
			`
type: boolean
enum: [true, false]
`, `
type: boolean
enum: [true, false]
`, `
type: boolean
enum: [true, false]
`),
		fieldCase("enum on string", struct {
			F string `json:"f" oas:"enum=1|true"`
		}{},
			`
type: string
enum: ["1", "true"]
`, `
type: string
enum: ["1", "true"]
`, `
type: string
enum: ["1", "true"]
`),
		fieldCase("example on number", struct {
			F float64 `json:"f" oas:"example=0.5"`
		}{},
			`
type: number
format: double
example: 0.5
`, `
type: number
format: double
example: 0.5
`, `
type: number
format: double
example: 0.5
`),
		fieldCase("example on integer", struct {
			F int `json:"f" oas:"example=7"`
		}{},
			`
type: integer
format: int32
example: 7
`, `
type: integer
format: int32
example: 7
`, `
type: integer
format: int32
example: 7
`),
		fieldCase("example on boolean", struct {
			F bool `json:"f" oas:"example=true"`
		}{},
			`
type: boolean
example: true
`, `
type: boolean
example: true
`, `
type: boolean
example: true
`),
		paramCase("pointer query parameter",
			WithQueryParam("p", (*string)(nil)),
			`
name: p
in: query
type: string
`, `
name: p
in: query
schema: {type: string, nullable: true}
`, `
name: p
in: query
schema: {type: [string, "null"]}
`),
		paramCase("pointer query parameter with a constraint",
			WithQueryParam("p", (*string)(nil), WithParamMinLength(1)),
			`
name: p
in: query
type: string
minLength: 1
`, `
name: p
in: query
schema: {type: string, nullable: true, minLength: 1}
`, `
name: p
in: query
schema: {type: [string, "null"], minLength: 1}
`),
		paramCase("pointer query parameter with a type",
			WithQueryParam("p", (*string)(nil), WithParamType("integer")),
			`
name: p
in: query
type: integer
`, `
name: p
in: query
schema: {type: integer, nullable: true}
`, `
name: p
in: query
schema: {type: [integer, "null"]}
`),
		paramCase("exclusive minimum",
			WithQueryParam("p", 0, WithParamMinimum(0), WithParamExclusiveMinimum(true)),
			`
name: p
in: query
type: integer
format: int32
minimum: 0
exclusiveMinimum: true
`, `
name: p
in: query
schema: {type: integer, format: int32, minimum: 0, exclusiveMinimum: true}
`, `
name: p
in: query
schema: {type: integer, format: int32, exclusiveMinimum: 0}
`),
		paramCase("exclusive maximum",
			WithQueryParam("p", 0.0, WithParamMaximum(9), WithParamExclusiveMaximum(true)),
			`
name: p
in: query
type: number
format: double
maximum: 9
exclusiveMaximum: true
`, `
name: p
in: query
schema: {type: number, format: double, maximum: 9, exclusiveMaximum: true}
`, `
name: p
in: query
schema: {type: number, format: double, exclusiveMaximum: 9}
`),
		paramCase("exclusive bound from the schema",
			WithQueryParam("p", nil,
				WithParamSchema(&parser.Schema{Type: "integer", Minimum: new(5.0), Maximum: new(9.0)}),
				WithParamExclusiveMinimum(true), WithParamExclusiveMaximum(true)),
			`
name: p
in: query
type: integer
minimum: 5
exclusiveMinimum: true
maximum: 9
exclusiveMaximum: true
`, `
name: p
in: query
schema: {type: integer, minimum: 5, exclusiveMinimum: true, maximum: 9, exclusiveMaximum: true}
`, `
name: p
in: query
schema: {type: integer, exclusiveMinimum: 5, exclusiveMaximum: 9}
`),
		paramCase("exclusive flags with no bound",
			WithQueryParam("p", 0, WithParamExclusiveMinimum(true), WithParamExclusiveMaximum(true)),
			`
name: p
in: query
type: integer
format: int32
`, `
name: p
in: query
schema: {type: integer, format: int32}
`, `
name: p
in: query
schema: {type: integer, format: int32}
`),
		{
			name: "exclusive minimum on a form field",
			build: func(b *Builder) {
				b.AddOperation(http.MethodGet, "/p",
					WithFormParam("f", 0, WithParamMinimum(1), WithParamExclusiveMinimum(true)),
					WithResponse(http.StatusOK, nil))
			},
			at: formFieldAt,
			oas2: `
name: f
in: formData
type: integer
format: int32
minimum: 1
exclusiveMinimum: true
`,
			oas30: `{type: integer, format: int32, minimum: 1, exclusiveMinimum: true}`,
			oas31: `{type: integer, format: int32, exclusiveMinimum: 1}`,
		},
		{
			name: "pointer form field with a type",
			build: func(b *Builder) {
				b.AddOperation(http.MethodGet, "/p",
					WithFormParam("f", (*string)(nil), WithParamType("integer")),
					WithResponse(http.StatusOK, nil))
			},
			at: formFieldAt,
			oas2: `
name: f
in: formData
type: integer
`,
			oas30: `{type: integer, nullable: true}`,
			oas31: `{type: [integer, "null"]}`,
		},
		{
			name: "pointer form field with a schema",
			build: func(b *Builder) {
				b.AddOperation(http.MethodGet, "/p",
					WithFormParam("f", (*string)(nil), WithParamSchema(&parser.Schema{Type: "integer"})),
					WithResponse(http.StatusOK, nil))
			},
			at: formFieldAt,
			oas2: `
name: f
in: formData
type: integer
`,
			oas30: `{type: integer, nullable: true}`,
			oas31: `{type: [integer, "null"]}`,
		},
		{
			name: "exclusive minimum on a reusable parameter",
			build: func(b *Builder) {
				b.AddParameter("P", parser.ParamInQuery, "p", 0, WithParamMinimum(0), WithParamExclusiveMinimum(true))
			},
			at: func(t *testing.T, doc map[string]any, v parser.OASVersion) any {
				t.Helper()
				if v == parser.OASVersion20 {
					return dig(t, doc, "parameters", "P")
				}
				return dig(t, doc, "components", "parameters", "P")
			},
			oas2: `
name: p
in: query
type: integer
format: int32
minimum: 0
exclusiveMinimum: true
`,
			oas30: `
name: p
in: query
schema: {type: integer, format: int32, minimum: 0, exclusiveMinimum: true}
`,
			oas31: `
name: p
in: query
schema: {type: integer, format: int32, exclusiveMinimum: 0}
`,
		},
		fieldCase("writeOnly and deprecated on a struct", struct {
			F spellingOwner `json:"f" oas:"writeOnly=true,deprecated=true"`
		}{},
			`
allOf: [{$ref: `+oas2Ref+`}]
x-write-only: true
x-deprecated: true
`, `
allOf: [{$ref: `+oas3Ref+`}]
writeOnly: true
deprecated: true
`, `
$ref: `+oas3Ref+`
writeOnly: true
deprecated: true
`),
		paramCase("deprecated parameter with an example",
			WithQueryParam("p", "", WithParamDeprecated(true), WithParamExample("hi")),
			`
name: p
in: query
type: string
x-deprecated: true
x-example: hi
`, `
name: p
in: query
deprecated: true
example: hi
schema: {type: string}
`, `
name: p
in: query
deprecated: true
example: hi
schema: {type: string}
`),
		paramCase("parameter with an example",
			WithQueryParam("p", "", WithParamExample("hi")),
			`
name: p
in: query
type: string
x-example: hi
`, `
name: p
in: query
example: hi
schema: {type: string}
`, `
name: p
in: query
example: hi
schema: {type: string}
`),
		paramCase("deprecated parameter that sets the extensions itself",
			WithQueryParam("p", "", WithParamDeprecated(true), WithParamExample("hi"),
				WithParamExtension("x-deprecated", "since v2"), WithParamExtension("x-example", "mine"),
				WithParamExtension("x-other", 1)),
			`
name: p
in: query
type: string
x-deprecated: since v2
x-example: mine
x-other: 1
`, `
name: p
in: query
deprecated: true
example: hi
schema: {type: string}
x-deprecated: since v2
x-example: mine
x-other: 1
`, `
name: p
in: query
deprecated: true
example: hi
schema: {type: string}
x-deprecated: since v2
x-example: mine
x-other: 1
`),
		{
			name: "deprecated file form field",
			build: func(b *Builder) {
				b.AddOperation(http.MethodPost, "/p",
					WithFileParam("f", WithParamDeprecated(true)),
					WithResponse(http.StatusOK, nil))
			},
			at: func(t *testing.T, doc map[string]any, v parser.OASVersion) any {
				t.Helper()
				if v == parser.OASVersion20 {
					params, ok := dig(t, doc, "paths", "/p", "post", "parameters").([]any)
					require.True(t, ok)
					require.Len(t, params, 1)
					return params[0]
				}
				return dig(t, doc, "paths", "/p", "post", "requestBody", "content",
					"multipart/form-data", "schema", "properties", "f")
			},
			oas2: `
name: f
in: formData
type: file
x-deprecated: true
`,
			oas30: `{type: string, format: binary, deprecated: true}`,
			oas31: `{type: string, format: binary, deprecated: true}`,
		},
		paramCase("exclusive option beside a stricter bound in the schema",
			WithQueryParam("p", nil,
				WithParamSchema(&parser.Schema{Type: "number", ExclusiveMinimum: 5.0, ExclusiveMaximum: 7.0}),
				WithParamMinimum(3), WithParamExclusiveMinimum(true),
				WithParamMaximum(9), WithParamExclusiveMaximum(true)),
			`
name: p
in: query
type: number
minimum: 5
exclusiveMinimum: true
maximum: 7
exclusiveMaximum: true
`, `
name: p
in: query
schema: {type: number, minimum: 5, exclusiveMinimum: true, maximum: 7, exclusiveMaximum: true}
`, `
name: p
in: query
schema: {type: number, exclusiveMinimum: 5, exclusiveMaximum: 7}
`),
		paramCase("exclusive option beside a looser bound in the schema",
			WithQueryParam("p", nil,
				WithParamSchema(&parser.Schema{Type: "number", ExclusiveMinimum: 1.0, ExclusiveMaximum: 11.0}),
				WithParamMinimum(3), WithParamExclusiveMinimum(true),
				WithParamMaximum(9), WithParamExclusiveMaximum(true)),
			`
name: p
in: query
type: number
minimum: 3
exclusiveMinimum: true
maximum: 9
exclusiveMaximum: true
`, `
name: p
in: query
schema: {type: number, minimum: 3, exclusiveMinimum: true, maximum: 9, exclusiveMaximum: true}
`, `
name: p
in: query
schema: {type: number, exclusiveMinimum: 3, exclusiveMaximum: 9}
`),
		{
			name: "pointer request body",
			build: func(b *Builder) {
				b.AddOperation(http.MethodPost, "/p",
					WithRequestBody("application/json", (*string)(nil)),
					WithResponse(http.StatusOK, nil))
			},
			at: func(t *testing.T, doc map[string]any, v parser.OASVersion) any {
				t.Helper()
				if v == parser.OASVersion20 {
					params, ok := dig(t, doc, "paths", "/p", "post", "parameters").([]any)
					require.True(t, ok)
					require.Len(t, params, 1)
					return dig(t, params[0], "schema")
				}
				return dig(t, doc, "paths", "/p", "post", "requestBody", "content", "application/json", "schema")
			},
			oas2:  `{type: string, x-nullable: true}`,
			oas30: `{type: string, nullable: true}`,
			oas31: `{type: [string, "null"]}`,
		},
		fieldCase("writeOnly and deprecated written as false", struct {
			F string `json:"f" oas:"writeOnly=false,deprecated=false"`
		}{}, `type: string`, `type: string`, `type: string`),
		fieldCase("nullable off and a description on a struct", struct {
			F spellingOwner `json:"f" oas:"nullable=false,description=d"`
		}{},
			`
allOf: [{$ref: `+oas2Ref+`}]
description: d
`, `
allOf: [{$ref: `+oas3Ref+`}]
description: d
`, `
$ref: `+oas3Ref+`
description: d
`),
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, v := range spellingVersions {
				t.Run(v.String(), func(t *testing.T) {
					want := tc.oas31
					switch {
					case v == parser.OASVersion20:
						want = tc.oas2
					case v < parser.OASVersion310:
						want = tc.oas30
					}
					expected := asJSON(t, []byte(want))

					b := New(v).SetTitle("t").SetVersion("1")
					tc.build(b)

					jsonText, err := b.MarshalJSON()
					require.NoError(t, err)
					yamlText, err := b.MarshalYAML()
					require.NoError(t, err)
					for format, text := range map[string][]byte{"json": jsonText, "yaml": yamlText} {
						doc, ok := asJSON(t, text).(map[string]any)
						require.True(t, ok)
						assert.Equal(t, expected, tc.at(t, doc, v), format)
						requireValidText(t, text)
					}
				})
			}
		})
	}
}

// An OAS 2.0 body parameter carries a schema, and its exclusive bound is the
// boolean OAS 2.0 defines.
func TestExclusiveBoundOnOAS2BodyParameter(t *testing.T) {
	b := New(parser.OASVersion20).SetTitle("t").SetVersion("1")
	b.AddParameter("B", parser.ParamInBody, "b", 0, WithParamMinimum(0), WithParamExclusiveMinimum(true),
		WithParamMaximum(9), WithParamExclusiveMaximum(true), WithParamDeprecated(true))

	jsonText, err := b.MarshalJSON()
	require.NoError(t, err)
	yamlText, err := b.MarshalYAML()
	require.NoError(t, err)
	for format, text := range map[string][]byte{"json": jsonText, "yaml": yamlText} {
		doc, ok := asJSON(t, text).(map[string]any)
		require.True(t, ok)
		assert.Equal(t, asJSON(t, []byte(`
type: integer
format: int32
minimum: 0
exclusiveMinimum: true
maximum: 9
exclusiveMaximum: true
`)), dig(t, doc, "parameters", "B", "schema"), format)

		param, ok := dig(t, doc, "parameters", "B").(map[string]any)
		require.True(t, ok)
		assert.Equal(t, true, param["x-deprecated"], format)
		assert.NotContains(t, param, "deprecated", format)
		requireValidText(t, text)
	}
}

// A field processor that returns no schema for a field leaves the field out.
func TestFieldProcessorReturningNil(t *testing.T) {
	type Holder struct {
		Owner spellingOwner `json:"owner"`
		Name  string        `json:"name"`
	}
	drop := func(schema *parser.Schema, field reflect.StructField) *parser.Schema {
		if field.Name == "Owner" {
			return nil
		}
		return schema
	}
	b := New(parser.OASVersion303, WithSchemaFieldProcessor(drop)).SetTitle("t").SetVersion("1")
	require.NotPanics(t, func() { b.RegisterTypeAs("Holder", Holder{}) })
	assert.Equal(t, &parser.Schema{
		Type:       "object",
		Properties: map[string]*parser.Schema{"name": {Type: "string"}},
		Required:   []string{"name"},
	}, b.schemas["Holder"])
}

// A schema the caller holds is not changed by the wrap, and an allOf it already
// has is kept after the $ref.
func TestWrapRefLeavesTheCallersSchemaAlone(t *testing.T) {
	const ref = "#/components/schemas/builder.spellingOwner"
	shared := &parser.Schema{Ref: ref, Description: "shared", AllOf: []*parser.Schema{{Title: "kept"}}}
	type Holder struct {
		A spellingOwner `json:"a"`
		B spellingOwner `json:"b"`
	}
	reuse := func(*parser.Schema, reflect.StructField) *parser.Schema { return shared }

	for _, v := range spellingVersions {
		b := New(v, WithSchemaFieldProcessor(reuse)).SetTitle("t").SetVersion("1")
		b.RegisterTypeAs("Holder", Holder{})

		want := &parser.Schema{Ref: ref, Description: "shared", AllOf: []*parser.Schema{{Title: "kept"}}}
		assert.Equal(t, want, shared, v.String())
		if v < parser.OASVersion310 {
			want = &parser.Schema{Description: "shared", AllOf: []*parser.Schema{{Ref: ref}, {Title: "kept"}}}
		}
		props := b.schemas["Holder"].Properties
		assert.Equal(t, want, props["a"], v.String())
		assert.Equal(t, want, props["b"], v.String())
	}
}

// A $ref with a keyword beside it is wrapped whichever option put the keyword
// there, and whether or not another option adds a constraint.
func TestParameterRefIsWrappedWhateverTheOption(t *testing.T) {
	const ref = "#/components/schemas/builder.spellingOwner"
	written := &parser.Schema{Ref: ref, Description: "d"}
	b := New(parser.OASVersion303).SetTitle("t").SetVersion("1")
	b.AddOperation(http.MethodGet, "/p",
		WithQueryParam("format", spellingOwner{}, WithParamFormat("owner")),
		WithQueryParam("schema", nil, WithParamSchema(written)),
		WithQueryParam("both", nil, WithParamSchema(written), WithParamMaxLength(3)),
		WithResponse(http.StatusOK, nil))

	text, err := b.MarshalYAML()
	require.NoError(t, err)
	params, ok := dig(t, asJSON(t, text), "paths", "/p", "get", "parameters").([]any)
	require.True(t, ok)
	require.Len(t, params, 3)
	allOf := []any{map[string]any{"$ref": ref}}
	assert.Equal(t, map[string]any{"allOf": allOf, "format": "owner"}, dig(t, params[0], "schema"))
	assert.Equal(t, map[string]any{"allOf": allOf, "description": "d"}, dig(t, params[1], "schema"))
	assert.Equal(t, map[string]any{"allOf": allOf, "description": "d", "maxLength": float64(3)},
		dig(t, params[2], "schema"))
	assert.Equal(t, &parser.Schema{Ref: ref, Description: "d"}, written)
	requireValidText(t, text)
}

// OAS 3.0 ignores a keyword beside a $ref, so a keyword an option or a field
// processor puts on a struct's schema goes beside an allOf holding the $ref.
func TestKeywordsBesideARefAreWrapped(t *testing.T) {
	type Filter struct {
		Owner spellingOwner `json:"owner"`
		Plain spellingOwner `json:"plain"`
	}
	describeOwner := func(schema *parser.Schema, field reflect.StructField) *parser.Schema {
		if field.Name == "Owner" && schema.Ref != "" {
			schema.Description = "from the processor"
		}
		return schema
	}
	ref := map[string]any{"$ref": "#/components/schemas/builder.spellingOwner"}
	wrapped := func(v parser.OASVersion, keywords map[string]any) map[string]any {
		if v >= parser.OASVersion310 {
			keywords["$ref"] = ref["$ref"]
		} else {
			keywords["allOf"] = []any{ref}
		}
		return keywords
	}

	for _, v := range []parser.OASVersion{parser.OASVersion303, parser.OASVersion310} {
		t.Run(v.String(), func(t *testing.T) {
			b := New(v, WithSchemaFieldProcessor(describeOwner)).SetTitle("t").SetVersion("1")
			b.RegisterTypeAs("Filter", Filter{})
			b.AddOperation(http.MethodPost, "/p",
				WithQueryParam("q", spellingOwner{}, WithParamDefault(map[string]any{"name": "x"})),
				WithFormParam("f", spellingOwner{}, WithParamDescription("d"), WithParamDeprecated(true)),
				WithFormParam("g", spellingOwner{}),
				WithResponse(http.StatusOK, nil))

			jsonText, err := b.MarshalJSON()
			require.NoError(t, err)
			yamlText, err := b.MarshalYAML()
			require.NoError(t, err)
			for format, text := range map[string][]byte{"json": jsonText, "yaml": yamlText} {
				doc, ok := asJSON(t, text).(map[string]any)
				require.True(t, ok)

				params, ok := dig(t, doc, "paths", "/p", "post", "parameters").([]any)
				require.True(t, ok)
				require.Len(t, params, 1)
				assert.Equal(t, wrapped(v, map[string]any{"default": map[string]any{"name": "x"}}),
					dig(t, params[0], "schema"), format)

				form := dig(t, doc, "paths", "/p", "post", "requestBody", "content",
					"application/x-www-form-urlencoded", "schema", "properties")
				assert.Equal(t, wrapped(v, map[string]any{"description": "d", "deprecated": true}),
					dig(t, form, "f"), format)
				assert.Equal(t, ref, dig(t, form, "g"), format)

				fields := dig(t, doc, "components", "schemas", "Filter", "properties")
				assert.Equal(t, wrapped(v, map[string]any{"description": "from the processor"}),
					dig(t, fields, "owner"), format)
				assert.Equal(t, ref, dig(t, fields, "plain"), format)
				requireValidText(t, text)
			}
		})
	}
}

func TestHasType(t *testing.T) {
	tests := []struct {
		name string
		typ  any
		want bool
	}{
		{"no type", nil, false},
		{"empty string", "", false},
		{"string", "string", true},
		{"empty list", []any{}, false},
		{"list", []any{"string", "null"}, true},
		{"empty string list", []string{}, false},
		{"string list", []string{"string"}, true},
		{"not a type", 5, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, hasType(tt.typ))
		})
	}
}

func TestSoleType(t *testing.T) {
	tests := []struct {
		name string
		typ  any
		want string
	}{
		{"no type", nil, ""},
		{"string", "integer", "integer"},
		{"null alone", "null", ""},
		{"one type and null", []any{"integer", "null"}, "integer"},
		{"null first", []string{"null", "integer"}, "integer"},
		{"the same type twice", []any{"integer", "integer"}, "integer"},
		{"two types", []any{"integer", "string"}, ""},
		{"null alone in a list", []any{"null"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, soleType(&parser.Schema{Type: tt.typ}))
		})
	}
	assert.Empty(t, soleType(nil))
}

func TestExcludeNull(t *testing.T) {
	tests := []struct {
		name string
		in   *parser.Schema
		want *parser.Schema
	}{
		{"type list", &parser.Schema{Type: []any{"string", "null"}}, &parser.Schema{Type: "string"}},
		{"several types", &parser.Schema{Type: []any{"string", "null", "integer"}}, &parser.Schema{Type: []any{"string", "integer"}}},
		{"null alone", &parser.Schema{Type: "null"}, &parser.Schema{Type: "null"}},
		{"no null", &parser.Schema{Type: "string"}, &parser.Schema{Type: "string"}},
		{"nullable keyword", &parser.Schema{Type: "string", Nullable: true}, &parser.Schema{Type: "string"}},
		{
			"extension",
			&parser.Schema{Type: "string", Extra: map[string]any{xNullable: true, "x-other": 1}},
			&parser.Schema{Type: "string", Extra: map[string]any{"x-other": 1}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			excludeNull(tt.in)
			assert.Equal(t, tt.want, tt.in)
		})
	}

	t.Run("a shared type list is not edited", func(t *testing.T) {
		shared := []string{"string", "integer", "null"}
		s := &parser.Schema{Type: shared}
		excludeNull(s)
		assert.Equal(t, []string{"string", "integer", "null"}, shared)
		assert.Equal(t, []any{"string", "integer"}, s.Type)
	})
}

func TestCopySchemaCopiesAStringTypeList(t *testing.T) {
	original := &parser.Schema{Type: []string{"string", "null"}}
	result := copySchema(original)
	types, ok := result.Type.([]string)
	require.True(t, ok)
	types[0] = "integer"
	assert.Equal(t, []string{"string", "null"}, original.Type)
}

type tagFaults struct {
	Count int           `json:"count" oas:"enum=1|x|2.5,example=two,default=1e3"`
	Ratio float64       `json:"ratio" oas:"example=NaN,default=Inf,enum=0.5|0x1p4,minimum=low,maximum=Infinity"`
	On    *bool         `json:"on" oas:"default=yes,example=True"`
	Name  string        `json:"name" oas:"minLength=one,maxLength=-1,enum=1|true,default=5,readOnly=yes,required=1"`
	Tags  []int         `json:"tags" oas:"minItems=few,maxItems=1e2,enum=1|2,writeOnly=TRUE,deprecated=no"`
	Twice int           `json:"twice" oas:"enum=x|x,nullable=yes"`
	Big   uint64        `json:"big" oas:"default=18446744073709551615,enum=-9223372036854775808|18446744073709551615"`
	Wait  time.Duration `json:"wait" oas:"default=soon,minimum=later,example=1s"`
}

// A tag value that is not what its key takes fails the build, and names the
// field, the key and the value. Keys with a readable value are unaffected.
func TestUnreadableTagValueFailsTheBuild(t *testing.T) {
	for _, v := range spellingVersions {
		t.Run(v.String(), func(t *testing.T) {
			b := New(v).SetTitle("t").SetVersion("1")
			b.RegisterTypeAs("T", tagFaults{})
			b.AddOperation(http.MethodGet, "/p", WithResponse(http.StatusOK, tagFaults{}))

			_, err := b.MarshalJSON()
			require.Error(t, err)

			const at = "  - schema github.com/erraggy/oastools/builder.tagFaults."
			lines := strings.Split(err.Error(), "\n")
			require.NotEmpty(t, lines)
			assert.Equal(t, "builder: 23 error(s):", lines[0])
			var got []string
			for _, line := range lines[1:] {
				rest, found := strings.CutPrefix(line, at)
				require.True(t, found, line)
				got = append(got, rest)
			}
			assert.Equal(t, []string{
				`Count: oas tag: default value "1e3" is not an integer`,
				`Count: oas tag: enum value "2.5" is not an integer`,
				`Count: oas tag: enum value "x" is not an integer`,
				`Count: oas tag: example value "two" is not an integer`,
				`Ratio: oas tag: default value "Inf" is not a number`,
				`Ratio: oas tag: enum value "0x1p4" is not a number`,
				`Ratio: oas tag: example value "NaN" is not a number`,
				`Ratio: oas tag: maximum value "Infinity" is not a number`,
				`Ratio: oas tag: minimum value "low" is not a number`,
				`On: oas tag: default value "yes" is not true or false`,
				`On: oas tag: example value "True" is not true or false`,
				`Name: oas tag: maxLength value "-1" is not an integer of 0 or more`,
				`Name: oas tag: minLength value "one" is not an integer of 0 or more`,
				`Name: oas tag: readOnly value "yes" is not true or false`,
				`Name: oas tag: required value "1" is not true or false`,
				`Tags: oas tag: deprecated value "no" is not true or false`,
				`Tags: oas tag: maxItems value "1e2" is not an integer of 0 or more`,
				`Tags: oas tag: minItems value "few" is not an integer of 0 or more`,
				`Tags: oas tag: writeOnly value "TRUE" is not true or false`,
				`Twice: oas tag: enum value "x" is not an integer`,
				`Twice: oas tag: nullable value "yes" is not true or false`,
				`Wait: oas tag: default value "soon" is not an integer or a duration`,
				`Wait: oas tag: minimum value "later" is not a number or a duration`,
			}, got)
		})
	}
}

// From OAS 3.1 an exclusive bound the schema already has is kept as written
// when it is the stricter one, so an integer a float64 cannot hold is not moved.
func TestExclusiveBoundKeepsAnExactInteger(t *testing.T) {
	const big = int64(9007199254740993)
	b := New(parser.OASVersion310).SetTitle("t").SetVersion("1")
	b.AddOperation(http.MethodGet, "/p",
		WithQueryParam("low", nil,
			WithParamSchema(&parser.Schema{Type: "integer", ExclusiveMinimum: big}),
			WithParamMinimum(6), WithParamExclusiveMinimum(true)),
		WithQueryParam("high", nil,
			WithParamSchema(&parser.Schema{Type: "integer", ExclusiveMaximum: -big}),
			WithParamMaximum(-6), WithParamExclusiveMaximum(true)),
		WithResponse(http.StatusOK, nil))

	doc, err := b.BuildOAS3()
	require.NoError(t, err)
	params := doc.Paths["/p"].Get.Parameters
	require.Len(t, params, 2)
	assert.Equal(t, &parser.Schema{Type: "integer", ExclusiveMinimum: big}, params[0].Schema)
	assert.Equal(t, &parser.Schema{Type: "integer", ExclusiveMaximum: -big}, params[1].Schema)
}

// A file form field at OAS 2.0 keeps the extensions the caller set, and its own
// x-deprecated wins over the one the deprecated option writes.
func TestOAS2FileFormParameterKeepsExtensions(t *testing.T) {
	b := New(parser.OASVersion20).SetTitle("t").SetVersion("1")
	b.AddOperation(http.MethodPost, "/p",
		WithFileParam("upload", WithParamDeprecated(true),
			WithParamExtension("x-deprecated", false), WithParamExtension("x-kind", "avatar")),
		WithFileParam("plain", WithParamExtension("x-kind", "banner")),
		WithResponse(http.StatusOK, nil))

	doc, err := b.BuildOAS2()
	require.NoError(t, err)
	params := doc.Paths["/p"].Post.Parameters
	require.Len(t, params, 2)
	assert.Equal(t, map[string]any{"x-deprecated": false, "x-kind": "avatar"}, params[0].Extra)
	assert.Equal(t, map[string]any{"x-kind": "banner"}, params[1].Extra)
}

// A composed processor stops at the first processor that returns no schema.
func TestComposedProcessorsStopAtNil(t *testing.T) {
	drop := func(*parser.Schema, reflect.StructField) *parser.Schema { return nil }
	describe := func(schema *parser.Schema, _ reflect.StructField) *parser.Schema {
		schema.Description = "d"
		return schema
	}
	composed := ComposeSchemaFieldProcessors(drop, describe)
	require.NotPanics(t, func() {
		assert.Nil(t, composed(&parser.Schema{Type: "string"}, reflect.StructField{}))
	})
	assert.Equal(t, &parser.Schema{Type: "string", Description: "d"},
		ComposeSchemaFieldProcessors(describe, describe)(&parser.Schema{Type: "string"}, reflect.StructField{}))
}
