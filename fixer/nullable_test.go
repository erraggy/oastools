package fixer

import (
	"reflect"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/converter"
	"github.com/erraggy/oastools/httpvalidator"
	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/parser"
	"github.com/erraggy/oastools/validator"
)

const unsettled = "; another keyword beside 'type' may still refuse null"

const notAccepted = "; null is still not accepted, since 'enum' or 'const' leaves it out"

func TestNullableReplaced(t *testing.T) {
	const replaced = "replaced 'nullable: true' by 'null' in 'type'"
	const removed = "removed 'nullable: true' beside a 'type' that has 'null' already"
	for _, tt := range []struct {
		name   string
		schema string
		typ    any
		said   string
	}{
		{"a type", `{type: string, nullable: true}`, []any{"string", "null"}, replaced},
		{"a list", `{type: [string, integer], nullable: true}`, []any{"string", "integer", "null"}, replaced},
		{"a list with null", `{type: [string, "null"], nullable: true}`, []any{"string", "null"}, removed},
		{"null alone", `{type: "null", nullable: true}`, "null", removed},
		{"an enum without null", `{type: string, enum: [a], nullable: true}`, []any{"string", "null"}, replaced + notAccepted},
		{"an empty enum", `{type: string, enum: [], nullable: true}`, []any{"string", "null"}, replaced + notAccepted},
		{"an enum with null", `{type: string, enum: [a, null], nullable: true}`, []any{"string", "null"}, replaced},
		{"a const", `{type: string, const: a, nullable: true}`, []any{"string", "null"}, replaced + notAccepted},
		{"a type beside a $ref", `{$ref: '#/components/schemas/Other', type: string, nullable: true}`, []any{"string", "null"}, replaced + unsettled},
	} {
		for _, version := range []string{"3.1.0", "3.2.0"} {
			t.Run(tt.name+" at "+version, func(t *testing.T) {
				doc := "openapi: " + version + `
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Other: {type: string}
    S: ` + tt.schema
				result := fixWith(t, doc)
				require.Len(t, result.Fixes, 1)
				fix := result.Fixes[0]
				assert.Equal(t, FixTypeNullableReplaced, fix.Type)
				assert.Equal(t, "components.schemas.S", fix.Path)
				assert.Equal(t, tt.said, fix.Description)
				assert.Equal(t, tt.typ, fix.After)
				fixed := result.Document.(*parser.OAS3Document).Components.Schemas["S"]
				assert.Equal(t, tt.typ, fixed.Type)
				assert.False(t, fixed.Nullable)

				before, err := parser.ParseWithOptions(parser.WithBytes([]byte(doc)))
				require.NoError(t, err)
				assert.Equal(t, before.Document.(*parser.OAS3Document).Components.Schemas["S"].Type, fix.Before)
				assert.Empty(t, nullableWarnings(t, result.ToParseResult()))
			})
		}
	}
}

func TestNullableLeftAsWritten(t *testing.T) {
	for name, doc := range map[string]string{
		"OAS 3.0, where it has a meaning": "openapi: 3.0.3\ninfo: {title: t, version: '1'}\npaths: {}\ncomponents: {schemas: {S: {type: string, nullable: true}}}",
		"no type":                         "openapi: 3.1.0\ninfo: {title: t, version: '1'}\npaths: {}\ncomponents: {schemas: {S: {allOf: [{type: string}], nullable: true}}}",
		"OAS 2.0":                         "swagger: '2.0'\ninfo: {title: t, version: '1'}\npaths: {}\ndefinitions: {S: {type: string, nullable: true}}",
		"false":                           "openapi: 3.1.0\ninfo: {title: t, version: '1'}\npaths: {}\ncomponents: {schemas: {S: {type: string, nullable: false}}}",
	} {
		t.Run(name, func(t *testing.T) {
			parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(doc)))
			require.NoError(t, err)
			result := fixWith(t, doc)
			assert.Empty(t, result.Fixes)
			assert.Equal(t, written(t, parsed.Document), written(t, result.Document))
		})
	}
}

// nullableEverywhere holds a nullable schema at every place of an OAS 3.2
// document that holds a schema. No object is written at two of them.
const nullableEverywhere = `openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /a/{p}:
    parameters:
      - {name: p, in: path, required: true, schema: {type: string, nullable: true}}
    post:
      parameters:
        - {name: q, in: query, schema: {type: string, nullable: true}}
        - {name: c, in: query, content: {application/json: {schema: {type: string, nullable: true}}}}
      requestBody:
        content:
          multipart/form-data:
            schema: {type: object, properties: {f: {type: string, nullable: true}}}
            encoding:
              f: {headers: {X-E: {schema: {type: string, nullable: true}}}}
          multipart/mixed:
            itemSchema: {type: string, nullable: true}
            prefixEncoding:
              - {headers: {X-P: {schema: {type: string, nullable: true}}}}
            itemEncoding:
              contentType: multipart/mixed
              headers: {X-I: {schema: {type: string, nullable: true}}}
              prefixEncoding: [{headers: {X-IP: {schema: {type: string, nullable: true}}}}]
              itemEncoding: {headers: {X-II: {schema: {type: string, nullable: true}}}}
          multipart/related:
            schema: {type: object, properties: {f: {type: object}}}
            encoding:
              f:
                contentType: multipart/form-data
                encoding: {g: {headers: {X-N: {schema: {type: string, nullable: true}}}}}
      callbacks:
        done:
          http://h/x:
            post:
              requestBody: {content: {application/json: {schema: {type: string, nullable: true}}}}
              responses: {"200": {description: d}}
      responses:
        "200":
          description: d
          headers:
            X-H: {schema: {type: string, nullable: true}}
            X-C: {content: {application/json: {schema: {type: string, nullable: true}}}}
          content: {application/json: {schema: {type: string, nullable: true}}}
        default: {description: d, content: {application/json: {schema: {type: string, nullable: true}}}}
    query:
      responses: {"200": {description: d, content: {application/json: {schema: {type: string, nullable: true}}}}}
    additionalOperations:
      PURGE:
        responses: {"200": {description: d, content: {application/json: {schema: {type: string, nullable: true}}}}}
webhooks:
  hook:
    post:
      requestBody: {content: {application/json: {schema: {type: string, nullable: true}}}}
      responses: {"200": {description: d}}
components:
  schemas: {S: {type: string, nullable: true}}
  parameters: {P: {name: p, in: query, schema: {type: string, nullable: true}}}
  headers: {H: {schema: {type: string, nullable: true}}}
  requestBodies: {B: {content: {application/json: {schema: {type: string, nullable: true}}}}}
  responses: {R: {description: d, content: {application/json: {schema: {type: string, nullable: true}}}}}
  mediaTypes: {M: {schema: {type: string, nullable: true}}}
  pathItems:
    I: {get: {responses: {"200": {description: d, content: {application/json: {schema: {type: string, nullable: true}}}}}}}
  callbacks:
    C:
      http://h/y:
        get: {responses: {"200": {description: d, content: {application/json: {schema: {type: string, nullable: true}}}}}}
`

func nullableWarnings(t *testing.T, parsed *parser.ParseResult) []string {
	t.Helper()
	result, err := validator.New().ValidateParsed(*parsed)
	require.NoError(t, err)
	var paths []string
	for _, w := range result.Warnings {
		if w.Field == "nullable" {
			paths = append(paths, w.Path)
		}
	}
	return paths
}

// The fix has a walk of its own, so the validator, which warns wherever a schema
// stands, is what says that the walk leaves no place out.
func TestNullableFixedWhereverTheValidatorWarns(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(nullableEverywhere)))
	require.NoError(t, err)
	require.Empty(t, parsed.Errors)
	warned := nullableWarnings(t, parsed)
	require.Len(t, warned, strings.Count(nullableEverywhere, "nullable: true"))

	result := fixWith(t, nullableEverywhere)
	fixed := fixPaths(result)
	assert.ElementsMatch(t, warned, fixed)
	assert.NotContains(t, written(t, result.Document), "nullable")
	assert.Empty(t, nullableWarnings(t, result.ToParseResult()))

	for range 50 {
		require.Equal(t, fixed, fixPaths(fixWith(t, nullableEverywhere)))
	}
}

// At 3.1 the same document holds fields that only 3.2 defines, and the fix says
// nothing of a schema there either.
func TestNullableLeftUnderAFieldTheVersionLacks(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(strings.Replace(nullableEverywhere, "3.2.0", "3.1.0", 1))))
	require.NoError(t, err)
	warned := nullableWarnings(t, parsed)
	require.NotEmpty(t, warned)
	result, err := New().FixParsed(*parsed)
	require.NoError(t, err)
	assert.ElementsMatch(t, warned, fixPaths(result))
	assert.NotContains(t, strings.Join(fixPaths(result), "\n"), "itemSchema")
}

// A reference can still lead into such a field, so a oneOf there keeps the null it
// accepts.
func TestNullableLeftForAOneOfUnderAFieldTheVersionLacks(t *testing.T) {
	const (
		held = `{schema: {oneOf: [{$ref: '#/components/schemas/Pet'}, {type: "null"}]}}`
		op   = `{responses: {"200": {description: d, content: {application/json: ` + held + `}}}}`
	)
	for field, doc := range map[string]string{
		"components.mediaTypes":  "paths: {}\ncomponents: {mediaTypes: {M: " + held + "}, ",
		"query":                  "paths: {/a: {query: " + op + "}}\ncomponents: {",
		"additionalOperations":   "paths: {/a: {additionalOperations: {COPY: " + op + "}}}\ncomponents: {",
		"a callback under query": "paths: {/a: {query: {callbacks: {c: {'http://h/x': {post: " + op + "}}}, responses: {}}}}\ncomponents: {",
	} {
		t.Run(field, func(t *testing.T) {
			assert.Empty(t, fixWith(t, "openapi: 3.1.0\ninfo: {title: t, version: '1'}\n"+doc+"schemas: {Pet: {type: string, nullable: true}}}").Fixes)
		})
	}
}

// A schema a field the version lacks holds is fixed where it stands elsewhere too.
func TestNullableFixedAtItsDefinedPlace(t *testing.T) {
	shared := &parser.Schema{Type: "string", Nullable: true}
	result, err := New().FixParsed(parser.ParseResult{Version: "3.1.0", OASVersion: parser.OASVersion310, Document: &parser.OAS3Document{
		OpenAPI: "3.1.0", OASVersion: parser.OASVersion310, Info: &parser.Info{Title: "t", Version: "1"},
		Components: &parser.Components{Schemas: map[string]*parser.Schema{
			"A": {AdditionalItems: shared}, "B": {Properties: map[string]*parser.Schema{"p": shared}},
		}},
	}})
	require.NoError(t, err)
	assert.Equal(t, []string{"components.schemas.B.properties.p"}, fixPaths(result))
}

// Every field of a schema that can hold another is walked, one the parser gains
// later included, and by the validator too.
func TestNullableFixedUnderEverySchemaKeyword(t *testing.T) {
	// With null in its type already, it is fixed under a not and an if too.
	nullable := func() *parser.Schema { return &parser.Schema{Type: []any{"string", "null"}, Nullable: true} }
	typ := reflect.TypeFor[parser.Schema]()
	tried := 0
	for i := range typ.NumField() {
		field := typ.Field(i)
		var values []any
		switch field.Type {
		case reflect.TypeFor[*parser.Schema]():
			values = []any{nullable()}
		case reflect.TypeFor[[]*parser.Schema]():
			values = []any{[]*parser.Schema{nil, nullable()}}
		case reflect.TypeFor[map[string]*parser.Schema]():
			values = []any{map[string]*parser.Schema{"a": nullable()}}
		default:
			if !slices.Contains([]string{"Items", "AdditionalItems", "AdditionalProperties", "UnevaluatedItems", "UnevaluatedProperties"}, field.Name) {
				continue
			}
			values = []any{nullable(), []*parser.Schema{{}, nullable()}}
		}
		for _, value := range values {
			tried++
			outer := &parser.Schema{}
			reflect.ValueOf(outer).Elem().Field(i).Set(reflect.ValueOf(value))
			doc := parser.ParseResult{Version: "3.1.0", OASVersion: parser.OASVersion310, Document: &parser.OAS3Document{
				OpenAPI: "3.1.0", OASVersion: parser.OASVersion310, Info: &parser.Info{Title: "t", Version: "1"},
				Components: &parser.Components{Schemas: map[string]*parser.Schema{"S": outer}},
			}}
			warned := nullableWarnings(t, &doc)
			if field.Name == "AdditionalItems" {
				// JSON Schema 2020-12 has no such keyword, so nothing is said of it.
				require.Empty(t, warned)
				result, err := New().FixParsed(doc)
				require.NoError(t, err)
				assert.Empty(t, result.Fixes)
				continue
			}
			require.Len(t, warned, 1, field.Name)
			result, err := New().FixParsed(doc)
			require.NoError(t, err)
			require.Len(t, result.Fixes, 1, field.Name)
			assert.Equal(t, warned[0], result.Fixes[0].Path)
			assert.Empty(t, nullableWarnings(t, result.ToParseResult()), field.Name)
		}
	}
	assert.Equal(t, 25, tried)
}

// A document built in Go may hold itself at every loop the parser's types allow,
// and may hold one schema at many places.
func TestNullableFixReturnsFromADocumentThatHoldsItself(t *testing.T) {
	schema := &parser.Schema{Type: "string", Nullable: true}
	schema.Properties = map[string]*parser.Schema{"self": schema}
	encoding := &parser.Encoding{}
	media := &parser.MediaType{Schema: schema, Encoding: map[string]*parser.Encoding{"a": encoding}}
	encoding.ItemEncoding = encoding
	encoding.Headers = map[string]*parser.Header{"X-A": {Content: map[string]*parser.MediaType{"application/json": media}}}
	item := &parser.PathItem{}
	item.Post = &parser.Operation{
		RequestBody: &parser.RequestBody{Content: map[string]*parser.MediaType{"application/json": media}},
		Callbacks:   map[string]*parser.Callback{"c": {"http://h/x": item}},
	}
	doc := &parser.OAS3Document{
		OpenAPI: "3.2.0", OASVersion: parser.OASVersion320, Info: &parser.Info{Title: "t", Version: "1"},
		Paths:      parser.Paths{"/a": item},
		Components: &parser.Components{Schemas: map[string]*parser.Schema{"S": schema}},
	}
	for _, mutable := range []bool{false, true} {
		result, err := FixWithOptions(
			WithParsed(parser.ParseResult{Version: "3.2.0", OASVersion: parser.OASVersion320, Document: doc}),
			WithEnabledFixes(FixTypeNullableReplaced), WithMutableInput(mutable))
		require.NoError(t, err)
		require.Len(t, result.Fixes, 1)
		assert.Equal(t, "components.schemas.S", result.Fixes[0].Path)
		assert.Equal(t, mutable, !schema.Nullable, "only a run given the document may change it")
	}
}

// A list of types may have room behind it that another list uses.
func TestNullableFixLeavesASharedTypeListAlone(t *testing.T) {
	for _, types := range []any{[]any{"string", "integer", "boolean"}, []string{"string", "integer", "boolean"}} {
		held := reflect.ValueOf(types).Slice(0, 1).Interface()
		doc := &parser.OAS3Document{
			OpenAPI: "3.1.0", OASVersion: parser.OASVersion310, Info: &parser.Info{Title: "t", Version: "1"},
			Components: &parser.Components{Schemas: map[string]*parser.Schema{"S": {Type: held, Nullable: true}}},
		}
		result, err := FixWithOptions(
			WithParsed(parser.ParseResult{Version: "3.1.0", OASVersion: parser.OASVersion310, Document: doc}), WithMutableInput(true))
		require.NoError(t, err)
		require.Len(t, result.Fixes, 1)
		assert.Equal(t, 2, reflect.ValueOf(doc.Components.Schemas["S"].Type).Len())
		assert.Equal(t, "integer", reflect.ValueOf(types).Index(1).Interface())
	}
}

// A 3.1 document written as if it were 3.0 comes to what the same document
// labeled 3.0 converts to, and admits null where that one does.
func TestNullableFixAgreesWithTheConverter(t *testing.T) {
	const rest = `
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    A: {type: string, nullable: true}
    B: {type: string, enum: [a], nullable: true}
    C: {type: array, items: {type: integer, nullable: true}}
    D: {type: object, allOf: [{type: object}], nullable: true}
`
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte("openapi: 3.0.3" + rest)))
	require.NoError(t, err)
	converted, err := converter.New().ConvertParsed(*parsed, "3.1.0")
	require.NoError(t, err)
	fixed := fixWith(t, "openapi: 3.1.0"+rest)
	assert.Equal(t, written(t, converted.Document), written(t, fixed.Document))

	schemas := fixed.Document.(*parser.OAS3Document).Components.Schemas
	for name, accepted := range map[string]bool{"A": true, "B": false, "C": false, "D": false} {
		assert.Equal(t, accepted, len(httpvalidator.NewSchemaValidator().Validate(nil, schemas[name], "v")) == 0, name)
	}
}

// What accepts null as written goes on accepting it. A schema under a oneOf, a
// not or an if can take null away from the schema that holds it by admitting it,
// so there nullable is left, and the validator still warns.
func TestNullableFixTakesNullFromNoSchema(t *testing.T) {
	const left, fixed = true, false
	for _, tt := range []struct {
		name   string
		use    string
		others string
		left   bool
	}{
		{"oneOf with null", `{oneOf: [{type: string, nullable: true}, {type: "null"}]}`, "", left},
		{"oneOf with a list naming null", `{oneOf: [{type: [string, "null"]}, {type: integer, nullable: true}]}`, "", left},
		{"oneOf with a schema for anything", `{oneOf: [{type: integer, nullable: true}, {}]}`, "", left},
		{"oneOf with true", `{oneOf: [{type: integer, nullable: true}, true]}`, "", left},
		{"oneOf with false", `{oneOf: [{type: integer, nullable: true}, false]}`, "", fixed},
		{"oneOf with a member that refuses null", `{oneOf: [{type: integer, nullable: true}, {type: string}]}`, "", fixed},
		{"oneOf of two nullable", `{oneOf: [{type: integer, nullable: true}, {type: string, nullable: true}]}`, "", fixed},
		{"oneOf that two admit null in already", `{oneOf: [{type: integer, nullable: true}, {type: "null"}, {}]}`, "", fixed},
		{"oneOf of one", `{oneOf: [{type: integer, nullable: true}]}`, "", fixed},
		{"oneOf with an enum that leaves null out", `{oneOf: [{type: string, enum: [a], nullable: true}, {type: "null"}]}`, "", fixed},
		{"oneOf with a const", `{oneOf: [{type: string, const: a, nullable: true}, {type: "null"}]}`, "", fixed},
		{"oneOf with null in both spellings", `{oneOf: [{type: [string, "null"], nullable: true}, {type: integer}]}`, "", fixed},
		{"oneOf by $ref", `{oneOf: [{$ref: '#/components/schemas/Pet'}, {type: "null"}]}`, `Pet: {type: object, nullable: true}`, left},
		{"oneOf by an encoded $ref", `{oneOf: [{$ref: '#/components/schemas/P%65t'}, {type: "null"}]}`, `Pet: {type: object, nullable: true}`, left},
		{"oneOf by a $ref past a component", `{oneOf: [{$ref: '#/components/schemas/Pet/properties/a~1b'}, {type: "null"}]}`, `Pet: {type: object, properties: {a/b: {type: string, nullable: true}}}`, left},
		{"oneOf by two $refs", `{oneOf: [{$ref: '#/components/schemas/A'}, {type: "null"}]}`, `A: {$ref: '#/components/schemas/B'}, B: {type: object, nullable: true}`, left},
		{"oneOf with null by $ref", `{oneOf: [{type: string, nullable: true}, {$ref: '#/components/schemas/N'}]}`, `N: {type: "null"}`, left},
		{"oneOf with what cannot be read", `{oneOf: [{type: string, nullable: true}, {$ref: 'other.yaml'}]}`, "", left},
		{"oneOf with a $dynamicRef", `{oneOf: [{type: string, nullable: true}, {$dynamicRef: '#x'}]}`, "", left},
		{"oneOf through allOf", `{oneOf: [{allOf: [{type: string, nullable: true}]}, {type: "null"}]}`, "", left},
		{"oneOf through anyOf", `{oneOf: [{anyOf: [{type: string, nullable: true}, {type: integer}]}, {type: "null"}]}`, "", left},
		{"oneOf through oneOf", `{oneOf: [{oneOf: [{type: string, nullable: true}, {type: integer}]}, {type: "null"}]}`, "", left},
		{"oneOf through then", `{oneOf: [{if: {}, then: {type: string, nullable: true}}, {type: "null"}]}`, "", left},
		{"oneOf through else", `{oneOf: [{if: false, else: {type: string, nullable: true}}, {type: "null"}]}`, "", left},
		{"oneOf with a not that refuses null", `{oneOf: [{type: string, nullable: true}, {not: {type: "null"}}]}`, "", fixed},
		{"oneOf with an anyOf that refuses null", `{oneOf: [{type: string, nullable: true}, {anyOf: [{type: integer}, {type: string}]}]}`, "", fixed},
		{"oneOf with an allOf that refuses null", `{oneOf: [{type: string, nullable: true}, {allOf: [{}, {type: string}]}]}`, "", fixed},
		{"oneOf with a then that refuses null", `{oneOf: [{type: string, nullable: true}, {if: {}, then: {type: integer}}]}`, "", fixed},
		{"oneOf with an else that refuses null", `{oneOf: [{type: string, nullable: true}, {if: false, else: {type: integer}}]}`, "", fixed},
		{"oneOf with an if that cannot be read", `{oneOf: [{type: string, nullable: true}, {if: {$ref: 'o.yaml'}, then: {type: integer}, else: {type: integer}}]}`, "", fixed},
		{"oneOf that holds itself", `{oneOf: [{type: string, nullable: true}, {allOf: [{$ref: '#/components/schemas/Use'}]}]}`, "", left},
		{"oneOf with null and what cannot be read", `{oneOf: [{type: string, nullable: true}, {$ref: 'o.yaml'}, {type: "null"}]}`, "", left},
		{"oneOf with null and a path that ends like a $ref", `{oneOf: [{type: string, nullable: true}, {$ref: 'x/components/schemas/Any'}, {type: "null"}]}`, `Any: {}`, left},
		{"oneOf with null and a $dynamicRef", `{oneOf: [{type: string, nullable: true}, {$dynamicRef: '#x'}, {type: "null"}]}`, "", left},
		{"oneOf with null and a oneOf that cannot be read", `{oneOf: [{type: string, nullable: true}, {oneOf: [{$ref: 'o.yaml'}, {}]}, {type: "null"}]}`, "", left},
		{"oneOf with null and an if that cannot be read", `{oneOf: [{type: string, nullable: true}, {if: {$ref: 'o.yaml'}, else: {type: integer}}, {type: "null"}]}`, "", left},
		{"oneOf with an if that has no then", `{oneOf: [{type: string, nullable: true}, {if: {}, else: {type: integer}}]}`, "", left},
		{"a list naming null in a member that is left", `{oneOf: [{allOf: [{type: [string, "null"], nullable: true}, {$ref: 'o.yaml'}]}, {type: "null"}]}`, "", fixed},
		{"oneOf by $anchor", `{oneOf: [{$ref: '#pet'}, {type: "null"}]}`, `Pet: {$anchor: pet, type: object, nullable: true}`, left},
		{"oneOf by $id", `{oneOf: [{$ref: 'https://e.com/pet'}, {type: "null"}]}`, `Pet: {$id: 'https://e.com/pet', type: object, nullable: true}`, left},
		{"oneOf by $dynamicAnchor", `{oneOf: [{$dynamicRef: '#pet'}, {type: "null"}]}`, `Pet: {$dynamicAnchor: pet, type: object, nullable: true}`, left},
		{"oneOf inside an $id", `{$id: 'urn:e:use', $defs: {P: {type: string, nullable: true}}, oneOf: [{$ref: '#/$defs/P'}, {type: "null"}]}`, "", left},
		{"oneOf inside an $id, by a pointer the document has too", `{$id: 'urn:e:use', components: 1, oneOf: [{type: string, nullable: true}, {$ref: '#/components/schemas/Any'}, {type: "null"}]}`, `Any: {}`, left},
		{"oneOf inside an $id, by a $ref the document has too", `{$id: 'urn:e:use', $defs: {P: {type: string, nullable: true}}, oneOf: [{$ref: '#/components/schemas/Any'}, {type: "null"}]}`, `Any: {type: integer}`, left},
		{"oneOf by an $id and a pointer", `{oneOf: [{$ref: 'urn:e:pet#/properties/a'}, {type: "null"}]}`, `Pet: {$id: 'urn:e:pet', properties: {a: {type: string, nullable: true}}}`, left},
		{"oneOf with null and a $ref that names two", `{oneOf: [{type: string, nullable: true}, {$ref: '#/components/schemas/Box/properties/a%20b'}, {type: "null"}]}`, `Box: {properties: {"a b": {type: integer}, "a%20b": {}}}`, left},
		{"oneOf with a $ref in a document with an $anchor", `{oneOf: [{type: string, nullable: true}, {$ref: '#/components/schemas/N'}]}`, `N: {$anchor: n, type: integer}`, fixed},
		{"oneOf with a $ref whose written spelling names no schema", `{oneOf: [{type: string, nullable: true}, {$ref: '#/components/schem%61s/N'}]}`, `N: {type: integer}}, "schem%61s": {N: {}`, left},
		{"oneOf by a $ref that names two", `{oneOf: [{$ref: '#/components/schemas/Box/properties/a%20b'}, {type: "null"}]}`, `Box: {properties: {"a b": {type: string, nullable: true}, "a%20b": {type: integer}}}`, left},
		{"oneOf by the document's own name", `{oneOf: [{$ref: 'api.yaml#/components/schemas/Pet'}, {type: "null"}]}`, `Pet: {type: object, nullable: true}`, left},
		{"oneOf with null and an empty enum", `{oneOf: [{type: string, nullable: true}, {type: "null"}, {enum: []}]}`, "", left},
		{"oneOf of a schema whose type refuses null", `{type: object, oneOf: [{type: object, nullable: true}, {required: [phone]}]}`, "", fixed},
		{"oneOf of a nullable schema", `{type: object, nullable: true, oneOf: [{type: object, nullable: true}, {required: [phone]}]}`, "", left},
		{"not of a schema whose enum refuses null", `{enum: [1], not: {type: object, nullable: true}}`, "", fixed},
		{"not of a nullable schema whose enum refuses null", `{type: string, enum: [a], nullable: true, not: {type: object, nullable: true}}`, "", fixed},
		{"not", `{not: {type: string, nullable: true}}`, "", left},
		{"not of what admits null", `{not: {anyOf: [{type: string, nullable: true}, {type: "null"}]}}`, "", fixed},
		{"not with a null whose enum is empty", `{not: {anyOf: [{type: "null", enum: []}, {type: string, nullable: true}]}}`, "", left},
		{"if", `{if: {type: string, nullable: true}, then: {type: string, minLength: 1}}`, "", left},
		{"if with an else alone", `{if: {type: string, nullable: true}, else: {type: integer}}`, "", left},
		{"if that decides nothing", `{if: {type: string, nullable: true}}`, "", fixed},
		{"if of what admits null", `{if: {anyOf: [{type: string, nullable: true}, {type: "null"}]}, then: {type: [string, "null"]}}`, "", fixed},
		{"anyOf", `{anyOf: [{type: string, nullable: true}, {type: "null"}]}`, "", fixed},
		{"a property of a member", `{oneOf: [{type: object, properties: {a: {type: string, nullable: true}}}, {type: "null"}]}`, "", fixed},
	} {
		t.Run(tt.name, func(t *testing.T) {
			others := tt.others
			if others != "" {
				others = ", " + others
			}
			doc := "openapi: 3.1.0\ninfo: {title: t, version: '1'}\npaths: {}\ncomponents: {schemas: {Use: " + tt.use + others + "}}"
			parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(doc)))
			require.NoError(t, err)
			require.Empty(t, parsed.Errors)
			result := fixWith(t, doc)
			if tt.left {
				if tt.name != "oneOf of a nullable schema" {
					assert.Empty(t, result.Fixes)
				}
				assert.NotEmpty(t, nullableWarnings(t, result.ToParseResult()))
				return
			}
			assert.NotEmpty(t, result.Fixes)
			assert.Empty(t, nullableWarnings(t, result.ToParseResult()))
		})
	}
}

// Schemas that share a list of types share the one with "null" in it, so that a
// long list costs its length once.
func TestNullableFixWidensASharedTypeListOnce(t *testing.T) {
	types := []any{"string", "integer"}
	schemas := map[string]*parser.Schema{}
	for _, name := range []string{"A", "B"} {
		schemas[name] = &parser.Schema{Type: types, Nullable: true}
	}
	schemas["Shorter"] = &parser.Schema{Type: types[:1], Nullable: true}
	result, err := FixWithOptions(WithParsed(parser.ParseResult{Version: "3.1.0", OASVersion: parser.OASVersion310,
		Document: &parser.OAS3Document{
			OpenAPI: "3.1.0", OASVersion: parser.OASVersion310, Info: &parser.Info{Title: "t", Version: "1"},
			Components: &parser.Components{Schemas: schemas},
		}}), WithMutableInput(true))
	require.NoError(t, err)
	require.Len(t, result.Fixes, 3)
	a, b := schemas["A"].Type.([]any), schemas["B"].Type.([]any)
	assert.Equal(t, []any{"string", "integer", "null"}, a)
	assert.Same(t, &a[0], &b[0])
	assert.Equal(t, len(a), cap(a), "an append to one must not write into the other")
	assert.Equal(t, []any{"string", "null"}, schemas["Shorter"].Type)
	assert.Equal(t, []any{"string", "integer"}, types)
}

// A reference is followed to every place the document has, as the one reader of
// a pointer follows it in the document as parsed.
func TestSchemasAtReachesEverySchema(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(nullableEverywhere)))
	require.NoError(t, err)
	reached := 0
	var walk func(value any, pointer string)
	walk = func(value any, pointer string) {
		switch v := value.(type) {
		case map[string]any:
			if v["nullable"] == true {
				reached++
				schemas := schemasAt(reflect.ValueOf(parsed.Document), "#"+pointer)
				if assert.Len(t, schemas, 1, pointer) {
					assert.True(t, schemas[0].Nullable, pointer)
				}
			}
			for name, held := range v {
				walk(held, pointer+"/"+pathutil.EscapeRefToken(name))
			}
		case []any:
			for i, held := range v {
				walk(held, pointer+"/"+strconv.Itoa(i))
			}
		}
	}
	walk(parsed.Data, "")
	assert.Equal(t, strings.Count(nullableEverywhere, "nullable: true"), reached)
}

// A chain of references as long as its author likes must not use up the stack.
// The nullable at its end is past the depth that is read, and is left.
func TestNullableFixReturnsFromALongChain(t *testing.T) {
	defer debug.SetMaxStack(debug.SetMaxStack(32 << 20))
	const links = 200_000
	schemas := make(map[string]*parser.Schema, links+1)
	name := func(i int) string { return "S" + strconv.Itoa(i) }
	for i := range links {
		schemas[name(i)] = &parser.Schema{Not: &parser.Schema{Ref: pathutil.SchemaRef(name(i + 1))}}
	}
	last := &parser.Schema{Type: "string", Nullable: true}
	schemas[name(links)] = last
	doc := parser.ParseResult{Version: "3.1.0", OASVersion: parser.OASVersion310, Document: &parser.OAS3Document{
		OpenAPI: "3.1.0", OASVersion: parser.OASVersion310, Info: &parser.Info{Title: "t", Version: "1"},
		Components: &parser.Components{Schemas: schemas},
	}}
	result, err := FixWithOptions(WithParsed(doc), WithEnabledFixes(FixTypeNullableReplaced), WithMutableInput(true))
	require.NoError(t, err)
	assert.Empty(t, result.Fixes)
	assert.True(t, last.Nullable)
}

// The depth a schema is read to is its own, not that of all read so far.
func TestNullableFixReadsManyChoices(t *testing.T) {
	schemas := make(map[string]*parser.Schema)
	for i := range 2 * maxNullDepth {
		schemas["S"+strconv.Itoa(i)] = &parser.Schema{OneOf: []*parser.Schema{{Type: "integer", Nullable: true}, {Type: "string"}}}
	}
	result, err := New().FixParsed(parser.ParseResult{Version: "3.1.0", OASVersion: parser.OASVersion310, Document: &parser.OAS3Document{
		OpenAPI: "3.1.0", OASVersion: parser.OASVersion310, Info: &parser.Info{Title: "t", Version: "1"},
		Components: &parser.Components{Schemas: schemas},
	}})
	require.NoError(t, err)
	assert.Len(t, result.Fixes, len(schemas))
}
