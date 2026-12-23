package joiner

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/parser"
)

// A rename follows a schema's name into the extensions that carry OAS 3.2
// fields, in both spellings a discriminator uses, and leaves the documents
// joined as they were.
func TestRenameFollowsCarriedFields(t *testing.T) {
	const spec = `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /PATH:
    get:
      responses:
        "200":
          description: ok
          content:
            multipart/mixed:
              schema:
                type: object
                properties:
                  bare: {type: object, discriminator: {propertyName: kind, x-default-mapping: Pet}}
                  ref: {type: object, discriminator: {propertyName: kind, x-default-mapping: '#/components/schemas/Pet'}}
              x-item-schema:
                $ref: '#/components/schemas/Pet'
                discriminator: {propertyName: kind, mapping: {a: Pet, b: '#/components/schemas/Pet'}}
                not: {$ref: Pet}
              x-prefix-encoding:
                - x-item-encoding:
                    headers:
                      X-H: {schema: {$ref: '#/components/schemas/Pet'}}
            text/plain:
              x-item-schema: {type: string}
  /PATH/items:
    get:
      responses:
        "200":
          description: ok
          content:
            application/jsonl:
              x-item-schema: {allOf: [{$ref: '#/components/schemas/Pet'}], default: 1.0}
components:
  schemas:
    Pet: {type: object, required: [PATH], properties: {PATH: {type: string}}}
`
	parse := func(path string) parser.ParseResult {
		parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(strings.ReplaceAll(spec, "PATH", path))),
			parser.WithSourceName(path))
		require.NoError(t, err)
		return *parsed
	}
	left, right := parse("a"), parse("b")
	before := []*parser.OAS3Document{left.Document.(*parser.OAS3Document).DeepCopy(), right.Document.(*parser.OAS3Document).DeepCopy()}
	joined, err := JoinWithOptions(WithParsed(left, right), WithSchemaStrategy(StrategyRenameRight))
	require.NoError(t, err)
	assert.Equal(t, before, []*parser.OAS3Document{left.Document.(*parser.OAS3Document), right.Document.(*parser.OAS3Document)})

	doc := joined.Document.(*parser.OAS3Document)
	renamed := ""
	for name := range doc.Components.Schemas {
		if name != "Pet" {
			renamed = name
		}
	}
	require.NotEmpty(t, renamed)
	named := func(path string) []any {
		mt := doc.Paths[path].Get.Responses.Codes["200"].Content["multipart/mixed"]
		prefix := mt.Extra["x-prefix-encoding"].([]any)[0].(map[string]any)
		return []any{
			mt.Schema.Properties["bare"].Discriminator.Extra["x-default-mapping"],
			mt.Schema.Properties["ref"].Discriminator.Extra["x-default-mapping"],
			mt.Extra["x-item-schema"],
			prefix["x-item-encoding"],
		}
	}
	want := func(name string) []any {
		ref := map[string]any{"$ref": "#/components/schemas/" + name}
		item := map[string]any{
			"$ref":          ref["$ref"],
			"discriminator": map[string]any{"propertyName": "kind", "mapping": map[string]any{"a": name, "b": ref["$ref"]}},
			"not":           map[string]any{"$ref": "Pet"}, // names a file
		}
		return []any{name, ref["$ref"], item, map[string]any{"headers": map[string]any{"X-H": map[string]any{"schema": ref}}}}
	}
	assert.Equal(t, want("Pet"), named("/a"))
	assert.Equal(t, want(renamed), named("/b"))

	// Nothing but the extension names a schema here.
	items := doc.Paths["/b/items"].Get.Responses.Codes["200"].Content["application/jsonl"]
	assert.Equal(t, []any{map[string]any{"$ref": "#/components/schemas/" + renamed}},
		items.Extra["x-item-schema"].(map[string]any)["allOf"])
}

// parseSpecs parses each document under a name of its own.
func parseSpecs(t *testing.T, specs ...string) []parser.ParseResult {
	t.Helper()
	parsed := make([]parser.ParseResult, len(specs))
	for i, spec := range specs {
		result, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)), parser.WithSourceName(fmt.Sprint("doc", i)))
		require.NoError(t, err)
		require.Empty(t, result.Errors)
		parsed[i] = *result
	}
	return parsed
}

// A $ref inside a carried value follows a path whose key the join folds, as any
// other does. One into a path that keeps its key stays.
func TestCarriedRefsFollowAFoldedPath(t *testing.T) {
	docs := parseSpecs(t, `
openapi: 3.1.0
info: {title: one, version: "1"}
servers: [{url: https://a.example/v1}]
paths:
  /ship:
    get:
      responses:
        "200":
          description: ok
          content:
            a/c:
              schema: {type: object, properties: {inner: {type: string}}}
  /other:
    get:
      responses:
        "200":
          description: ok
          content:
            application/jsonl:
              x-item-schema:
                $ref: '#/paths/~1ship/get/responses/200/content/a~1c/schema/properties/inner'
                default: null
            multipart/mixed:
              encoding:
                p:
                  x-item-encoding:
                    headers: {H: {schema: {$ref: '#/paths/~1ship/get/responses/200/content/a~1c/schema'}}}
`, `
openapi: 3.1.0
info: {title: two, version: "1"}
servers: [{url: https://a.example/v2}]
paths:
  /z: {get: {responses: {"200": {description: ok}}}}
`)
	before := docs[0].Document.(*parser.OAS3Document).DeepCopy()
	joined, err := JoinWithOptions(WithParsed(docs...))
	require.NoError(t, err)
	assert.Equal(t, before, docs[0].Document)

	content := joined.Document.(*parser.OAS3Document).Paths["/v1/other"].Get.Responses.Codes["200"].Content
	const schema = "#/paths/~1v1~1ship/get/responses/200/content/a~1c/schema"
	assert.Equal(t, map[string]any{"$ref": schema + "/properties/inner", "default": nil}, content["application/jsonl"].Extra["x-item-schema"])
	assert.Equal(t, map[string]any{"headers": map[string]any{"H": map[string]any{"schema": map[string]any{"$ref": schema}}}},
		content["multipart/mixed"].Encoding["p"].Extra["x-item-encoding"])
}

// Two schemas of one shape that a carried schema names apart stay two, and two
// that different carried schemas name do not.
func TestSemanticDeduplicationReadsCarriedSchemas(t *testing.T) {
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
            application/jsonl:
              CARRIED
components:
  schemas:
    Origin: {type: object, properties: {street: {type: string}}}
    Destination: {type: object, properties: {street: {type: string}}}
`
	const empty = `
openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
`
	for _, tt := range []struct {
		name, carried string
		want          []string
	}{
		{"one tree", `x-item-schema: {type: object, properties: {from: {$ref: '#/components/schemas/Origin'}, to: {$ref: '#/components/schemas/Destination'}}}`,
			[]string{"Destination", "Origin"}},
		{"one header's tree", `x-item-encoding: {headers: {H: {schema: {oneOf: [{$ref: '#/components/schemas/Origin'}, {$ref: '#/components/schemas/Destination'}]}}}}`,
			[]string{"Destination", "Origin"}},
		{"two trees", `x-item-encoding: {headers: {H: {schema: {$ref: '#/components/schemas/Origin'}}, I: {schema: {$ref: '#/components/schemas/Destination'}}}}`,
			[]string{"Destination"}},
		{"a discriminator's mapping", `x-item-schema: {discriminator: {propertyName: k, mapping: {a: '#/components/schemas/Origin', b: '#/components/schemas/Destination'}}}`,
			[]string{"Destination"}},
		{"a tree and an extension's", `{schema: {$ref: '#/components/schemas/Origin'}, x-item-schema: {$ref: '#/components/schemas/Destination'}}`,
			[]string{"Destination"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			joined, err := JoinWithOptions(WithParsed(parseSpecs(t, strings.Replace(spec, "CARRIED", tt.carried, 1), empty)...),
				WithSemanticDeduplication(true))
			require.NoError(t, err)
			assert.Equal(t, tt.want, maputil.SortedKeys(joined.Document.(*parser.OAS3Document).Components.Schemas))
		})
	}
}

// A rename template reads which operation uses a schema from a carried value as
// from the field, once for each schema a document names it by.
func TestRefGraphReadsCarriedSchemas(t *testing.T) {
	const spec = `
openapi: VERSION
info: {title: t, version: "1"}
paths:
  /a:
    get:
      operationId: getA
      responses:
        "200":
          description: ok
          content:
            application/jsonl:
              schema: {$ref: '#/components/schemas/Both'}
              ITEM-SCHEMA: {$ref: '#/components/schemas/Both'}
            text/plain:
              ITEM-SCHEMA: {$ref: '#/components/schemas/Item', not: {$ref: '#/components/schemas/Nested'}}
              ITEM-ENCODING:
                headers:
                  H:
                    content:
                      a/b:
                        schema: {$ref: '#/components/schemas/Head'}
                        ITEM-SCHEMA: {$ref: '#/components/schemas/Head'}
components:
  schemas: {Both: {}, Item: {}, Nested: {}, Head: {}}
`
	graph := func(version, itemSchema, itemEncoding string) *RefGraph {
		text := strings.NewReplacer("VERSION", version, "ITEM-SCHEMA", itemSchema, "ITEM-ENCODING", itemEncoding).Replace(spec)
		return buildRefGraphOAS3(parseSpecs(t, text)[0].Document.(*parser.OAS3Document), parser.OASVersion310)
	}
	carried := graph("3.1.0", "x-item-schema", "x-item-encoding")
	assert.Equal(t, graph("3.2.0", "itemSchema", "itemEncoding").operationRefs, carried.operationRefs)
	assert.Len(t, carried.operationRefs["Both"], 1)
	require.Len(t, carried.operationRefs["Head"], 1)
	assert.Equal(t, "a/b", carried.operationRefs["Head"][0].MediaType)
	require.Len(t, carried.operationRefs["Item"], 1)
	assert.Equal(t, "getA", carried.operationRefs["Item"][0].OperationID)
	assert.Equal(t, "text/plain", carried.operationRefs["Item"][0].MediaType)
}

// Two schemas that differ only in a carried field, or in another extension of
// their xml or discriminator, are two schemas.
func TestCarriedFieldsAreCompared(t *testing.T) {
	const spec = `
openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Cat: {type: object}
    Dog: {type: string}
    Pet: {type: object, PET}
`
	for _, tt := range []struct {
		name, left, right string
		differ            bool
	}{
		{"node types", "xml: {x-node-type: text}", "xml: {x-node-type: cdata}", true},
		{"one node type", "xml: {x-node-type: text}", "xml: {x-node-type: text}", false},
		{"no node type", "xml: {name: a, x-node-type: text}", "xml: {name: a}", true},
		{"defaults", "discriminator: {propertyName: k, x-default-mapping: Cat}", "discriminator: {propertyName: k, x-default-mapping: Dog}", true},
		{"one default", "discriminator: {propertyName: k, x-default-mapping: Cat}", "discriminator: {propertyName: k, x-default-mapping: Cat}", false},
		{"no default", "discriminator: {propertyName: k, x-default-mapping: Cat}", "discriminator: {propertyName: k}", true},
		{"a default that is none", "discriminator: {propertyName: k, x-default-mapping: Cat}", "discriminator: {propertyName: k, x-default-mapping: 5}", true},
		{"two defaults that are none", "discriminator: {propertyName: k, x-default-mapping: 4}", "discriminator: {propertyName: k, x-default-mapping: 5}", true},
		{"no default, then one", "discriminator: {propertyName: k}", "discriminator: {propertyName: k, x-default-mapping: Cat}", true},
		{"another extension that is null", "discriminator: {propertyName: k, x-own: null}", "discriminator: {propertyName: k, x-other: null}", true},
		{"another extension", "discriminator: {propertyName: k, x-own: 1}", "discriminator: {propertyName: k, x-own: 2}", true},
		{"two extensions", "discriminator: {propertyName: k, x-own: 1}", "discriminator: {propertyName: k, x-other: 1}", true},
		{"another extension beside a default", "discriminator: {propertyName: k, x-default-mapping: Cat, x-own: Cat}", "discriminator: {propertyName: k, x-default-mapping: Cat, x-own: Dog}", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			joined, err := JoinWithOptions(
				WithParsed(parseSpecs(t, strings.Replace(spec, "PET", tt.left, 1), strings.Replace(spec, "PET", tt.right, 1))...),
				WithSchemaStrategy(StrategyDeduplicateEquivalent), WithEquivalenceMode(string(EquivalenceModeDeep)))
			if tt.differ {
				require.ErrorContains(t, err, "not equivalent")
				return
			}
			require.NoError(t, err)
			assert.Len(t, joined.Document.(*parser.OAS3Document).Components.Schemas, 3)
		})
	}
}

// A carried default is compared by what it names once the renames of its side are
// made, as a defaultMapping is.
func TestCarriedDefaultIsComparedThroughRenames(t *testing.T) {
	naming := func(name string) *parser.Discriminator {
		return &parser.Discriminator{PropertyName: "k", Extra: map[string]any{"x-default-mapping": name}}
	}
	renamed := &compareState{right: &refView{names: map[string]string{"Dog": "Dog_v1"}}}
	assert.False(t, equalDiscriminators(naming("Dog"), naming("Dog"), renamed))
	assert.True(t, equalDiscriminators(naming("Dog_v1"), naming("Dog"), renamed))
	assert.True(t, equalDiscriminators(naming("Dog"), naming("Dog"), &compareState{}))
}

// Every reference of an entry is rewritten, those before and after a carried
// value too, when only one of them is inside it.
func TestRenameRewritesWhatIsBesideACarriedValue(t *testing.T) {
	const spec = `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /PATH:
    get:
      requestBody:
        content:
          a/b: {schema: {$ref: '#/components/schemas/Pet'}, x-item-schema: {type: string}}
      responses:
        "200":
          description: ok
          content:
            a/b: {x-item-schema: {$ref: '#/components/schemas/Other'}}
components:
  schemas:
    Pet: {type: object, required: [PATH]}
    Other: {type: object}
`
	joined, err := JoinWithOptions(WithParsed(parseSpecs(t, strings.ReplaceAll(spec, "PATH", "a"), strings.ReplaceAll(spec, "PATH", "b"))...),
		WithSchemaStrategy(StrategyRenameRight), WithSemanticDeduplication(false))
	require.NoError(t, err)
	doc := joined.Document.(*parser.OAS3Document)
	op := doc.Paths["/b"].Get
	written := op.RequestBody.Content["a/b"].Schema.Ref
	assert.NotEqual(t, "#/components/schemas/Pet", written)
	assert.Contains(t, doc.Components.Schemas, strings.TrimPrefix(written, "#/components/schemas/"))
	carried := op.Responses.Codes["200"].Content["a/b"].Extra["x-item-schema"].(map[string]any)["$ref"].(string)
	assert.NotEqual(t, "#/components/schemas/Other", carried)
	assert.Contains(t, doc.Components.Schemas, strings.TrimPrefix(carried, "#/components/schemas/"))
}

// nestedCarriers nests a media type in the header content of another, n deep.
func nestedCarriers(n int) string {
	return `{"openapi":"3.1.0","info":{"title":"t","version":"1"},"paths":{"/a":{"post":{"requestBody":{"content":{"multipart/mixed":` +
		strings.Repeat(`{"x-item-encoding":{"headers":{"X":{"content":{"a/b":`, n) + `{"x-item-schema":{"$ref":"#/components/schemas/A"}}` + strings.Repeat(`}}}}}`, n) +
		`}},"responses":{"200":{"description":"k"}}}}},"components":{"schemas":{"A":{"type":"string"}}}}`
}

func TestJoinOfNestedCarriersIsLinear(t *testing.T) {
	allocs := func(depth int) float64 {
		docs := parseSpecs(t, `{"openapi":"3.1.0","info":{"title":"o","version":"1"},"paths":{},"components":{"schemas":{"A":{"type":"integer"}}}}`, nestedCarriers(depth))
		return testing.AllocsPerRun(2, func() {
			if _, err := JoinWithOptions(WithParsed(docs...), WithSchemaStrategy(StrategyRenameRight)); err != nil {
				panic(err)
			}
		})
	}
	assert.Less(t, allocs(400), 2.5*allocs(200))
}

// The walk for a folded path visits in a carried value what it visits in the
// field, and nothing more once visit has ended it.
func TestWalkRefsReadsCarriedValues(t *testing.T) {
	const spec = `
openapi: VERSION
info: {title: t, version: "1"}
paths: {}
components:
  requestBodies:
    a:
      content:
        a/b:
          ITEM-SCHEMA:
            $ref: '#/a'
            discriminator: {propertyName: k, mapping: {x: '#/b'}}
            not: {$ref: '#/c'}
          ITEM-ENCODING: {headers: {H: {$ref: '#/d'}}}
    b: {$ref: '#/e'}
`
	visited := func(limit int, replacements ...string) []string {
		var refs []string
		walkRefs(parseSpecs(t, strings.NewReplacer(replacements...).Replace(spec))[0].Document, func(ref *string) bool {
			refs = append(refs, *ref)
			return len(refs) < limit
		})
		return refs
	}
	carried := []string{"VERSION", "3.1.0", "ITEM-SCHEMA", "x-item-schema", "ITEM-ENCODING", "x-item-encoding"}
	field := visited(100, "VERSION", "3.2.0", "ITEM-SCHEMA", "itemSchema", "ITEM-ENCODING", "itemEncoding")
	assert.Len(t, field, 4)
	assert.ElementsMatch(t, field, visited(100, carried...))
	for limit := 1; limit < 4; limit++ {
		assert.Len(t, visited(limit, carried...), limit)
	}
}
