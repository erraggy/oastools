package converter

import (
	"fmt"
	"math"
	"reflect"
	"runtime/debug"
	"slices"
	"strings"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Reading one entry finds what reading the whole document written out finds,
// for a pointer into an entry and for one anywhere else.
func TestDocReaderAgreesWithTheWholeDocument(t *testing.T) {
	tests := []struct {
		name     string
		spec     string
		pointers []string
	}{
		{
			name: "OAS 3.1 components, paths and webhooks",
			spec: `
openapi: 3.1.0
info: {title: t, version: "1", x-flag: true}
paths:
  /pets:
    get:
      parameters: [{name: q, in: query, schema: {type: string}}]
      responses:
        "200":
          description: ok
          content: {application/json: {schema: {type: array, items: {type: string}}}}
webhooks:
  hook: {post: {responses: {"200": {description: ok}}}}
components:
  schemas:
    Pet: {type: object, properties: {id: {type: integer}, "a/b": {type: string}, "c~d": {type: string}}, additionalProperties: false}
    Blank:
  responses:
    Gone: {description: gone}
  callbacks:
    onEvent: {"{$request.body#/url}": {post: {responses: {"200": {description: ok}}}}}
  pathItems:
    Shared: {get: {responses: {"200": {description: ok}}}}
`,
			pointers: []string{
				"/components/schemas/Pet/properties/id",
				"/components/schemas/Pet/properties/a~1b",
				"/components/schemas/Pet/properties/c~0d",
				"/components/schemas/Pet/additionalProperties",
				"/components/schemas/Pet/properties/missing",
				"/components/schemas/Missing/properties/id",
				"/components/schemas/Blank",
				"/components/schemas/Blank/type",
				"/components/responses/Gone/description",
				"/components/callbacks/onEvent/{$request.body#~1url}/post",
				"/components/pathItems/Shared/get/responses/200",
				"/components/headers/None/schema",
				"/components/schemas",
				"/paths/~1pets/get/parameters/0/schema",
				"/paths/~1pets/get/parameters/1",
				"/paths/~1pets/get/responses/200/content/application~1json/schema/items",
				"/paths/~1cats/get",
				"/webhooks/hook/post/responses/200/description",
				"/info/x-flag",
				"/info/title",
			},
		},
		{
			name: "OAS 3.0 without components",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
`,
			pointers: []string{
				"/components/schemas/Pet/properties/id",
				"/webhooks/hook/post",
				"/paths/~1pets/get",
			},
		},
		{
			name: "OAS 2.0",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /pets:
    get:
      parameters: [{name: body, in: body, schema: {type: object, properties: {id: {type: string}}}}]
      responses: {"200": {description: ok, schema: {type: string}}}
definitions:
  Pair: {type: array, items: [{type: string}, {type: integer}], additionalItems: false}
parameters:
  limit: {name: limit, in: query, type: integer}
responses:
  NotFound: {description: missing, schema: {type: string}}
securityDefinitions:
  key: {type: apiKey, name: k, in: header}
`,
			pointers: []string{
				"/definitions/Pair/items/1",
				"/definitions/Pair/items/2",
				"/definitions/Pair/additionalItems",
				"/parameters/limit/type",
				"/responses/NotFound/schema",
				"/securityDefinitions/key/name",
				"/paths/~1pets/get/parameters/0/schema/properties/id",
				"/paths/~1pets/get/responses/200/schema",
				"/info/version",
			},
		},
		{
			name: "a value JSON cannot write",
			spec: `
openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Odd: {type: number, example: .nan, properties: {flag: {type: boolean}}}
`,
			pointers: []string{
				"/components/schemas/Odd/properties/flag/type",
				"/components/schemas/Odd/type",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(tt.spec)))
			require.NoError(t, err)
			require.Empty(t, parsed.Errors)
			assertReaderAgrees(t, parsed.Document, tt.pointers)
		})
	}
}

func assertReaderAgrees(t *testing.T, doc any, pointers []string) {
	t.Helper()
	whole := decodedValue(doc)
	require.NotNil(t, whole)
	reader := newDocReader(doc)
	for _, pointer := range pointers {
		tokens := pointerTokens(pointer)
		want, wantFound := findValue(whole, tokens)
		got, found := reader.find(tokens)
		assert.Equal(t, wantFound, found, pointer)
		assert.Equal(t, want, got, pointer)
	}
}

// An extension written under the name of a map replaces that map in the output,
// so a document built in Go holding one is read whole.
func TestDocReaderReadsAReplacedMapWhole(t *testing.T) {
	schemas := map[string]*parser.Schema{"Pet": {Type: "string"}}
	written := map[string]any{"Pet": map[string]any{"type": "integer"}}
	pointers := []string{"/components/schemas/Pet/type", "/paths/~1a/get", "/definitions/Pet/type"}
	for name, doc := range map[string]any{
		"root extension named components": &parser.OAS3Document{
			OpenAPI: "3.1.0", Info: &parser.Info{},
			Components: &parser.Components{Schemas: schemas},
			Extra:      map[string]any{"components": map[string]any{"schemas": written}},
		},
		"components extension named schemas": &parser.OAS3Document{
			OpenAPI: "3.1.0", Info: &parser.Info{},
			Components: &parser.Components{Schemas: schemas, Extra: map[string]any{"schemas": written}},
		},
		"root extension named paths": &parser.OAS3Document{
			OpenAPI: "3.1.0", Info: &parser.Info{},
			Paths: parser.Paths{"/a": {Get: &parser.Operation{}}},
			Extra: map[string]any{"paths": map[string]any{}},
		},
		"OAS 2.0 extension named definitions": &parser.OAS2Document{
			Swagger: "2.0", Info: &parser.Info{},
			Definitions: schemas,
			Extra:       map[string]any{"definitions": written},
		},
	} {
		t.Run(name, func(t *testing.T) {
			assertReaderAgrees(t, doc, pointers)
		})
	}
}

// entryOf names an entry for every object the visit reaches, so that every
// object a mark or a placeholder is written to is inside a copied entry, and
// every entry it names is copied.
func TestEveryVisitedObjectIsInACopiedEntry(t *testing.T) {
	for _, root := range []any{&parser.OAS2Document{}, &parser.OAS3Document{}} {
		fill(reflect.ValueOf(root).Elem(), map[reflect.Type]bool{}, "", map[string]string{}, new(int))
		entries := map[docEntry]bool{}
		visited := 0
		visitRefNodes(root, func(path []string, _ refNode) {
			visited++
			entry, n, ok := entryOf(root, path)
			if assert.True(t, ok, "%T %v", root, path) {
				assert.Equal(t, path[n-1], entry.name)
				entries[entry] = true
			}
		})
		require.NotZero(t, visited)

		var copied any
		switch doc := root.(type) {
		case *parser.OAS2Document:
			copied = copyOAS2Entries(doc, entries)
		case *parser.OAS3Document:
			copied = copyOAS3Entries(doc, entries)
		}
		for entry := range entries {
			if entry.field == "callbacks" {
				continue
			}
			before, present, ok := entryValue(root, entry)
			require.True(t, ok, "%+v", entry)
			require.True(t, present, "%+v", entry)
			after, _, _ := entryValue(copied, entry)
			assert.Equal(t, before, after, "%+v", entry)
			assert.NotSame(t, before, after, "%+v is copied", entry)
		}
		if doc, ok := copied.(*parser.OAS3Document); ok {
			source := root.(*parser.OAS3Document).Components
			assert.NotSame(t, source.Callbacks["k"], doc.Components.Callbacks["k"])
			assert.NotSame(t, source.CallbackRefs["k"], doc.Components.CallbackRefs["k"])
			assert.Equal(t, source.CallbackRefs["k"], doc.Components.CallbackRefs["k"])
		}
	}
}

// Copying an entry leaves every other one, and the maps of the source, as they
// were.
func TestCopiedEntriesShareTheRest(t *testing.T) {
	kept, changed := &parser.Schema{Type: "string"}, &parser.Schema{Type: "integer"}
	item := &parser.PathItem{Get: &parser.Operation{}}
	doc := &parser.OAS3Document{
		Paths:      parser.Paths{"/a": item, "/b": nil},
		Components: &parser.Components{Schemas: map[string]*parser.Schema{"Kept": kept, "Changed": changed}},
	}
	copied := copyOAS3Entries(doc, map[docEntry]bool{
		{component: true, field: "schemas", name: "Changed"}: true,
		{field: "paths", name: "/b"}:                         true,
		{component: true, field: "links", name: "Absent"}:    true,
	})
	assert.Same(t, kept, copied.Components.Schemas["Kept"])
	assert.NotSame(t, changed, copied.Components.Schemas["Changed"])
	assert.Equal(t, changed, copied.Components.Schemas["Changed"])
	copied.Components.Schemas["Added"] = &parser.Schema{}
	assert.NotContains(t, doc.Components.Schemas, "Added")
	assert.NotSame(t, doc.Components, copied.Components)

	assert.Same(t, item, copied.Paths["/a"])
	assert.Contains(t, copied.Paths, "/b")
	assert.Nil(t, copied.Paths["/b"])
	assert.Nil(t, copied.Components.Links)

	bare := copyOAS3Entries(&parser.OAS3Document{}, map[docEntry]bool{
		{component: true, field: "schemas", name: "Pet"}: true,
	})
	assert.Nil(t, bare.Components)
}

// A callbacks entry is written in one of two maps, and copying it copies it
// where it is written and shares the other map's entries.
func TestCopiedCallbackEntryIsCopiedWhereItIsWritten(t *testing.T) {
	inline := &parser.Callback{"{$request.body#/url}": &parser.PathItem{Post: &parser.Operation{}}}
	ref := &parser.Reference{Ref: "#/components/callbacks/Inline"}
	doc := &parser.OAS3Document{Components: &parser.Components{
		Callbacks:    map[string]*parser.Callback{"Inline": inline},
		CallbackRefs: map[string]*parser.Reference{"Ref": ref},
	}}

	copied := copyOAS3Entries(doc, map[docEntry]bool{{component: true, field: "callbacks", name: "Ref"}: true})
	assert.Same(t, inline, copied.Components.Callbacks["Inline"])
	assert.NotContains(t, copied.Components.Callbacks, "Ref")
	assert.NotSame(t, ref, copied.Components.CallbackRefs["Ref"])
	assert.Equal(t, ref, copied.Components.CallbackRefs["Ref"])

	copied = copyOAS3Entries(doc, map[docEntry]bool{{component: true, field: "callbacks", name: "Inline"}: true})
	assert.NotSame(t, inline, copied.Components.Callbacks["Inline"])
	assert.Equal(t, inline, copied.Components.Callbacks["Inline"])
	assert.Same(t, ref, copied.Components.CallbackRefs["Ref"])
	assert.NotContains(t, copied.Components.CallbackRefs, "Inline")

	assert.Same(t, inline, doc.Components.Callbacks["Inline"])
	assert.Same(t, ref, doc.Components.CallbackRefs["Ref"])
}

// A conversion copies the source only where it writes, and the source is left
// as it was.
func TestDeepRefLeavesTheSourceAlone(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /pets:
    get:
      responses:
        "200":
          description: ok
          content: {application/json: {schema: {$ref: "#/components/schemas/Use"}}}
components:
  schemas:
    Pet: {type: object, nullable: true, properties: {id: {type: integer, nullable: true}}}
    Other: {type: string, nullable: true}
    Use: {type: object, properties: {p: {$ref: "#/components/schemas/Pet/properties/id"}}}
`)))
	require.NoError(t, err)
	before := documentText(t, parsed.Document)
	res, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion("3.1.0"))
	require.NoError(t, err)
	assert.Equal(t, before, documentText(t, parsed.Document))
	assert.Equal(t, "#/components/schemas/Pet/properties/id", refsOf(t, res)["p"])
	assertNoMarks(t, res.Document)
	assert.Equal(t, []any{"string", "null"}, res.Document.(*parser.OAS3Document).Components.Schemas["Other"].Type)
}

// One deep $ref written in two entries is copied in each of them, not only in
// the one the walk reaches first, so the source is left as it was in every
// direction.
func TestDeepRefWrittenTwiceLeavesTheSourceAlone(t *testing.T) {
	tests := []struct {
		name, spec, target string
	}{
		{
			name:   "OAS 3.0 to 2.0",
			target: "2.0",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /x:
    get:
      responses:
        "200":
          description: ok
          content: {application/json: {schema: {$ref: "#/components/schemas/T/properties/id"}}}
components:
  schemas:
    T: {type: object, properties: {id: {type: integer, nullable: true}}}
    A: {type: object, properties: {p: {$ref: "#/components/schemas/T/properties/id"}}}
`,
		},
		{
			name:   "OAS 3.0 to 3.1",
			target: "3.1.0",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /x:
    get:
      responses:
        "200":
          description: ok
          content: {application/json: {schema: {$ref: "#/components/schemas/T/properties/id"}}}
components:
  schemas:
    T: {type: object, properties: {id: {type: integer, nullable: true}}}
    A: {type: object, properties: {p: {$ref: "#/components/schemas/T/properties/id"}}}
`,
		},
		{
			name:   "OAS 3.0 to 3.2",
			target: "3.2.0",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /x:
    get:
      responses:
        "200":
          description: ok
          content: {application/json: {schema: {$ref: "#/components/schemas/T/properties/id"}}}
components:
  schemas:
    T: {type: object, properties: {id: {type: integer, nullable: true}}}
    A: {type: object, properties: {p: {$ref: "#/components/schemas/T/properties/id"}}}
`,
		},
		{
			name:   "OAS 2.0 to 3.0",
			target: "3.0.3",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /x:
    get:
      responses:
        "200":
          description: ok
          schema: {$ref: "#/definitions/T/properties/id"}
definitions:
  T: {type: object, properties: {id: {type: integer}}}
  A: {type: object, properties: {p: {$ref: "#/definitions/T/properties/id"}}}
`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(tt.spec)))
			require.NoError(t, err)
			before := documentText(t, parsed.Document)
			res, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion(tt.target))
			require.NoError(t, err)
			assert.Equal(t, before, documentText(t, parsed.Document))
			assertNoMarks(t, res.Document)
		})
	}
}

// Past the visit budget a shared node is visited at one place only, so the
// whole document is copied, and the source is still left as it was.
func TestDeepRefPastTheVisitBudget(t *testing.T) {
	original := refVisitBudget
	t.Cleanup(func() { refVisitBudget = original })
	refVisitBudget = 1

	shared := &parser.Schema{Type: "object", Properties: map[string]*parser.Schema{"id": {Type: "integer"}}}
	doc := &parser.OAS3Document{
		OpenAPI: "3.0.3",
		Info:    &parser.Info{Title: "t", Version: "1"},
		Paths:   parser.Paths{},
		Components: &parser.Components{Schemas: map[string]*parser.Schema{
			"A":   {Type: "object", Properties: map[string]*parser.Schema{"s": shared}},
			"B":   {Type: "object", Properties: map[string]*parser.Schema{"s": shared}},
			"Use": {Type: "object", Properties: map[string]*parser.Schema{"p": {Ref: "#/components/schemas/B/properties/s/properties/id"}}},
		}},
		OASVersion: parser.OASVersion303,
	}
	before := documentText(t, doc)
	res, err := ConvertWithOptions(WithParsed(parser.ParseResult{
		Document: doc, Version: "3.0.3", OASVersion: parser.OASVersion303,
	}), WithTargetVersion("2.0"))
	require.NoError(t, err)
	assert.Equal(t, before, documentText(t, doc))
	assert.Empty(t, shared.Extra, "no mark is written to the source")
	assert.Equal(t, "#/definitions/B/properties/s/properties/id", refsOf(t, res)["p"])
	assertNoMarks(t, res.Document)
}

// The scan reads every string a document can be written with: keys, values,
// and what an interface, a slice or a pointer holds.
func TestEachStringReadsEveryString(t *testing.T) {
	type hidden struct{ Text string }
	type sample struct {
		Name    string
		Any     any
		List    []string
		Pointer *string
		Array   [2]string
		Keys    map[string]int
		Nested  map[string]map[string]any
		ByKey   map[hidden]string
		private string
	}
	text := "pointer"
	var got []string
	eachString(&sample{
		Name:    "name",
		Any:     []any{"in any", 3, map[string]any{"any key": "any value"}},
		List:    []string{"list"},
		Pointer: &text,
		Array:   [2]string{"array", ""},
		Keys:    map[string]int{"key": 1},
		Nested:  map[string]map[string]any{"outer": {"inner": "deep"}},
		ByKey:   map[hidden]string{{Text: "struct key"}: "struct value"},
		private: "private",
	}, func(s string) { got = append(got, s) })
	assert.ElementsMatch(t, []string{
		"name", "in any", "any key", "any value", "list", "pointer", "array", "",
		"key", "outer", "inner", "deep", "struct key", "struct value",
	}, got)
}

// reachesItself reaches itself through a field no encoding writes. Before it is
// a string only the scan reads, and after it one only the written document
// shows.
type reachesItself struct {
	Unwritten string         `json:"-" yaml:"-"`
	Self      *reachesItself `json:"-" yaml:"-"`
	Name      string
}

// A value that reaches itself where no encoding looks has no end to scan, so the
// scan stops, and the prefixes are chosen from the document as it is written.
func TestUnwrittenCycleIsReadAsWritten(t *testing.T) {
	// A scan without its limit ends the process: at this size it does so at once.
	defer debug.SetMaxStack(debug.SetMaxStack(32 << 20))

	value := &reachesItself{Unwritten: "x-oastools-ref-target-x-x-x-", Name: "x-oastools-ref-target-x-"}
	value.Self = value
	doc := &parser.OAS3Document{
		OpenAPI:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Info:       &parser.Info{Title: "t", Version: "1", Extra: map[string]any{"x-value": value}},
		Paths:      parser.Paths{},
		Components: &parser.Components{Schemas: map[string]*parser.Schema{
			"Pet": {Type: "object", Description: "#/x-oastools-ref/x/", Properties: map[string]*parser.Schema{"id": {Type: "integer"}}},
			"Use": {Ref: "#/components/schemas/Pet/properties/id"},
		}},
	}

	var seen []string
	assert.False(t, eachString(doc, func(s string) { seen = append(seen, s) }))
	assert.Contains(t, seen, value.Unwritten)
	assert.NotContains(t, seen, "#/x-oastools-ref/x/", "the scan stopped before the schemas")
	assert.True(t, eachString(schemaDocument(10, ""), func(string) {}))

	want := [2]string{"x-oastools-ref-target-x-x-", "#/x-oastools-ref/x/x/"}
	got := unusedPrefixes(doc, [2]string{refMarkPrefix, refPlaceholderPrefix}, [2]string{"x-", "x/"})
	assert.Equal(t, want, got)

	// JSON cannot write a NaN, so this document is read as YAML writes it.
	unwritable := *doc
	unwritable.Components = &parser.Components{Schemas: map[string]*parser.Schema{
		"Pet": doc.Components.Schemas["Pet"],
		"NaN": {Type: "number", Example: math.NaN()},
	}}
	got = unusedPrefixes(&unwritable, [2]string{refMarkPrefix, refPlaceholderPrefix}, [2]string{"x-", "x/"})
	assert.Equal(t, want, got)

	res, err := New().ConvertParsed(parser.ParseResult{Document: doc, Version: "3.0.3", OASVersion: parser.OASVersion303}, "3.1.0")
	require.NoError(t, err)
	converted := res.Document.(*parser.OAS3Document)
	assert.Equal(t, "#/components/schemas/Pet/properties/id", converted.Components.Schemas["Use"].Ref)
	kept, ok := converted.Info.Extra["x-value"].(*reachesItself)
	require.True(t, ok)
	assert.Equal(t, "x-oastools-ref-target-x-", kept.Name)
	pet := converted.Components.Schemas["Pet"]
	assert.Empty(t, pet.Extra, "no mark is left")
	assert.Empty(t, pet.Properties["id"].Extra, "no mark is left")
}

// The scan allocates by how deeply maps nest, never by how many values the
// document holds.
func TestEachStringAllocatesByDepth(t *testing.T) {
	allocs := func(schemas int) float64 {
		doc := schemaDocument(schemas, "")
		return testing.AllocsPerRun(5, func() {
			eachString(doc, func(string) {})
		})
	}
	small, large := allocs(10), allocs(1000)
	assert.Equal(t, small, large)
	assert.Less(t, large, 100.0)
}

func TestUnusedPrefixesNamesNothingWritten(t *testing.T) {
	doc := &parser.OAS3Document{
		Info: &parser.Info{Description: "x-oastools-ref-target-x-x-"},
		Components: &parser.Components{Schemas: map[string]*parser.Schema{
			"#/x-oastools-ref/x/": {Extra: map[string]any{"x-oastools-ref-target-": []any{"x-oastools-ref-target-x-x-x-"}}},
		}},
	}
	got := unusedPrefixes(doc, [2]string{refMarkPrefix, refPlaceholderPrefix}, [2]string{"x-", "x/"})
	assert.Equal(t, [2]string{"x-oastools-ref-target-x-x-x-x-", "#/x-oastools-ref/x/x/"}, got)
	assert.Equal(t, -1, longestRun("text", "p-", "x-"))
}

// schemaDocument returns an OAS 3.0 document of n schemas, each with
// properties, and a schema holding ref when it is set.
func schemaDocument(n int, ref string) *parser.OAS3Document {
	schemas := make(map[string]*parser.Schema, n+1)
	for i := range n {
		schemas[fmt.Sprintf("S%d", i)] = &parser.Schema{
			Type:        "object",
			Description: strings.Repeat("d", i%7),
			Properties: map[string]*parser.Schema{
				"id":   {Type: "integer", Nullable: true, Extra: map[string]any{"x-n": float64(i)}},
				"tags": {Type: "array", Items: &parser.Schema{Type: "string"}},
			},
		}
	}
	if ref != "" {
		schemas["Use"] = &parser.Schema{Type: "object", Properties: map[string]*parser.Schema{"p": {Ref: ref}}}
	}
	return &parser.OAS3Document{
		OpenAPI:    "3.0.3",
		Info:       &parser.Info{Title: "t", Version: "1"},
		Paths:      parser.Paths{},
		Components: &parser.Components{Schemas: schemas},
		OASVersion: parser.OASVersion303,
	}
}

// One deep $ref costs a conversion what the entries it touches cost, under one
// fixed count at any size of document (#707).
func TestOneDeepRefCostsLittle(t *testing.T) {
	tests := []struct {
		name, target, shallow, deep string
		build                       func(schemas int, ref string) parser.ParseResult
	}{
		{
			name: "OAS 3.0 to 3.1", target: "3.1.0",
			shallow: "#/components/schemas/S1", deep: "#/components/schemas/S1/properties/id",
			build: func(schemas int, ref string) parser.ParseResult {
				return parser.ParseResult{Document: schemaDocument(schemas, ref), Version: "3.0.3", OASVersion: parser.OASVersion303}
			},
		},
		{
			name: "OAS 2.0 to 3.0", target: "3.0.3",
			shallow: "#/definitions/S1", deep: "#/definitions/S1/properties/id",
			build: func(schemas int, ref string) parser.ParseResult {
				oas3 := schemaDocument(schemas, ref)
				doc := &parser.OAS2Document{
					Swagger:     "2.0",
					Info:        oas3.Info,
					Paths:       oas3.Paths,
					Definitions: oas3.Components.Schemas,
					OASVersion:  parser.OASVersion20,
				}
				return parser.ParseResult{Document: doc, Version: "2.0", OASVersion: parser.OASVersion20}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			overhead := func(schemas int) float64 {
				convert := func(parsed parser.ParseResult) float64 {
					c := New()
					return testing.AllocsPerRun(3, func() {
						_, err := c.ConvertParsed(parsed, tt.target)
						require.NoError(t, err)
					})
				}
				// The schema holding the $ref costs its own conversion, which
				// is not what is measured here.
				without := convert(tt.build(schemas, tt.shallow))
				with := convert(tt.build(schemas, tt.deep))
				return with - without
			}
			assert.Less(t, overhead(20), 400.0)
			assert.Less(t, overhead(2000), 400.0)
		})
	}
}

// A lookup outside every entry decodes the whole document once, so a second
// such lookup costs no more than finding its value. Decoding the document
// again costs an allocation per value it holds.
func TestDocReaderDecodesTheWholeDocumentOnce(t *testing.T) {
	tests := []struct {
		name          string
		build         func() any
		first, second string
		want          any
	}{
		{
			name: "OAS 3.0 info and callbacks",
			build: func() any {
				doc := schemaDocument(500, "")
				doc.Components.Callbacks = map[string]*parser.Callback{
					"C": {"{$url}": &parser.PathItem{Post: &parser.Operation{Description: "hook"}}},
				}
				return doc
			},
			first:  "/info/title",
			second: "/components/callbacks/C/{$url}/post/description",
			want:   "hook",
		},
		{
			name: "OAS 2.0 definitions an extension replaces",
			build: func() any {
				oas3 := schemaDocument(500, "")
				return &parser.OAS2Document{
					Swagger:     "2.0",
					Info:        oas3.Info,
					Paths:       oas3.Paths,
					Definitions: oas3.Components.Schemas,
					Extra:       map[string]any{"parameters": map[string]any{"P": map[string]any{"name": "p"}}},
					OASVersion:  parser.OASVersion20,
				}
			},
			first:  "/info/title",
			second: "/parameters/P/name",
			want:   "p",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := tt.build()
			first, second := pointerTokens(tt.first), pointerTokens(tt.second)

			reader := newDocReader(doc)
			got, found := reader.find(first)
			require.True(t, found)
			assert.Equal(t, "t", got)
			got, found = reader.find(second)
			require.True(t, found)
			assert.Equal(t, tt.want, got)

			once := testing.AllocsPerRun(3, func() {
				newDocReader(doc).find(first)
			})
			twice := testing.AllocsPerRun(3, func() {
				reader := newDocReader(doc)
				reader.find(first)
				reader.find(second)
			})
			// The document holds thousands of values, and a second decode
			// would cost as many allocations again. The bound is a share of
			// that and not a small constant, since under the race detector
			// sync.Pool drops what encoding/json puts back, which adds
			// allocations that differ from run to run.
			assert.Greater(t, once, 1000.0)
			assert.Less(t, twice-once, once/4)
		})
	}
}

// A NaN is written as YAML, and an entry holding one is read like any other.
func TestDecodedValueOfWhatJSONCannotWrite(t *testing.T) {
	got := decodedValue(&parser.Schema{Type: "number", Example: math.NaN(), Description: "\t\na"})
	require.IsType(t, map[string]any{}, got)
	assert.Equal(t, "number", got.(map[string]any)["type"])
	assert.Equal(t, "\t\na", got.(map[string]any)["description"])
}

// Restoring a deep $ref reads the references to component parameters only when
// it removes one, so a document of many costs no more than one of few.
func TestOneDeepRefBesideManyParameterRefs(t *testing.T) {
	overhead := func(operations int) float64 {
		convert := func(ref string) float64 {
			doc := schemaDocument(2, ref)
			doc.Components.Parameters = map[string]*parser.Parameter{
				"Limit": {Name: "limit", In: "query", Schema: &parser.Schema{Type: "integer"}},
			}
			for i := range operations {
				doc.Paths[fmt.Sprintf("/p%d", i)] = &parser.PathItem{Get: &parser.Operation{
					Parameters: []*parser.Parameter{{Ref: "#/components/parameters/Limit"}},
					Responses:  &parser.Responses{Codes: map[string]*parser.Response{"200": {Description: "ok"}}},
				}}
			}
			parsed := parser.ParseResult{Document: doc, Version: "3.0.3", OASVersion: parser.OASVersion303}
			c := New()
			return testing.AllocsPerRun(3, func() {
				_, err := c.ConvertParsed(parsed, "3.1.0")
				require.NoError(t, err)
			})
		}
		return convert("#/components/schemas/S1/properties/id") - convert("#/components/schemas/S1")
	}
	assert.Less(t, overhead(20), 400.0)
	assert.Less(t, overhead(2000), 400.0)
}

// Past the visit budget a schema shared by two entries is visited under one of
// them only, so a deep $ref it holds is replaced in a whole copy of the
// document, and never in the source.
func TestSharedDeepRefSitePastTheVisitBudget(t *testing.T) {
	original := refVisitBudget
	t.Cleanup(func() { refVisitBudget = original })
	refVisitBudget = 1

	tests := []struct {
		name, target, want string
		build              func(site *parser.Schema) parser.ParseResult
	}{
		{
			name: "OAS 3.0 to 2.0", target: "2.0", want: "#/definitions/T/properties/id",
			build: func(site *parser.Schema) parser.ParseResult {
				return oas3WithSharedSite(site, "#/components/schemas/T/properties/id")
			},
		},
		{
			name: "OAS 3.0 to 3.1", target: "3.1.0", want: "#/components/schemas/T/properties/id",
			build: func(site *parser.Schema) parser.ParseResult {
				return oas3WithSharedSite(site, "#/components/schemas/T/properties/id")
			},
		},
		{
			name: "OAS 2.0 to 3.0", target: "3.0.3", want: "#/components/schemas/T/properties/id",
			build: func(site *parser.Schema) parser.ParseResult {
				site.Ref = "#/definitions/T/properties/id"
				doc := &parser.OAS2Document{
					Swagger: "2.0",
					Info:    &parser.Info{Title: "t", Version: "1"},
					Paths:   parser.Paths{},
					Definitions: map[string]*parser.Schema{
						"T": {Type: "object", Properties: map[string]*parser.Schema{"id": {Type: "integer"}}},
						"A": {Type: "object", Properties: map[string]*parser.Schema{"s": site}},
						"B": {Type: "object", Properties: map[string]*parser.Schema{"s": site}},
					},
					OASVersion: parser.OASVersion20,
				}
				return parser.ParseResult{Document: doc, Version: "2.0", OASVersion: parser.OASVersion20}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			site := &parser.Schema{}
			parsed := tt.build(site)
			written := site.Ref
			before := documentText(t, parsed.Document)
			res, err := ConvertWithOptions(WithParsed(parsed), WithTargetVersion(tt.target))
			require.NoError(t, err)
			assert.Equal(t, written, site.Ref, "the source's $ref is left as written")
			assert.Equal(t, before, documentText(t, parsed.Document))
			for _, name := range []string{"A", "B"} {
				var holder *parser.Schema
				switch doc := res.Document.(type) {
				case *parser.OAS2Document:
					holder = doc.Definitions[name]
				case *parser.OAS3Document:
					holder = doc.Components.Schemas[name]
				}
				require.NotNil(t, holder, name)
				assert.Equal(t, tt.want, holder.Properties["s"].Ref, name)
			}
			assertNoMarks(t, res.Document)
		})
	}
}

// oas3WithSharedSite returns an OAS 3.0 document whose schemas A and B hold
// site as one property, with site's $ref set to ref.
func oas3WithSharedSite(site *parser.Schema, ref string) parser.ParseResult {
	site.Ref = ref
	doc := &parser.OAS3Document{
		OpenAPI: "3.0.3",
		Info:    &parser.Info{Title: "t", Version: "1"},
		Paths:   parser.Paths{},
		Components: &parser.Components{Schemas: map[string]*parser.Schema{
			"T": {Type: "object", Properties: map[string]*parser.Schema{"id": {Type: "integer"}}},
			"A": {Type: "object", Properties: map[string]*parser.Schema{"s": site}},
			"B": {Type: "object", Properties: map[string]*parser.Schema{"s": site}},
		}},
		OASVersion: parser.OASVersion303,
	}
	return parser.ParseResult{Document: doc, Version: "3.0.3", OASVersion: parser.OASVersion303}
}

// The reader takes each components map for its own name. Every map entryOf
// names has a row here, each map holds an entry X unlike the others, and the
// reader has to find the one in the map the pointer names.
func TestDocReaderReadsEachComponentsMap(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`
openapi: 3.2.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    X: {type: object, additionalProperties: false}
  responses:
    X: {description: response}
  parameters:
    X: {name: parameter, in: query, schema: {type: string}}
  examples:
    X: {summary: example, value: 1}
  requestBodies:
    X: {description: body, content: {application/json: {schema: {type: object}}}}
  headers:
    X: {description: header, schema: {type: integer}}
  securitySchemes:
    X: {type: apiKey, name: key, in: header}
  links:
    X: {operationId: op, description: link}
  callbacks:
    X: {"{$request.body#/url}": {post: {description: callback, responses: {"200": {description: ok}}}}}
  pathItems:
    X: {summary: path item}
  mediaTypes:
    X: {schema: {type: boolean}}
`)))
	require.NoError(t, err)
	require.Empty(t, parsed.Errors)
	rows := map[string]string{
		"schemas":         "/components/schemas/X/additionalProperties",
		"responses":       "/components/responses/X/description",
		"parameters":      "/components/parameters/X/name",
		"examples":        "/components/examples/X/summary",
		"requestBodies":   "/components/requestBodies/X/description",
		"headers":         "/components/headers/X/description",
		"securitySchemes": "/components/securitySchemes/X/name",
		"links":           "/components/links/X/description",
		"callbacks":       "/components/callbacks/X/{$request.body#~1url}/post/description",
		"pathItems":       "/components/pathItems/X/summary",
		"mediaTypes":      "/components/mediaTypes/X/schema/type",
	}
	for _, field := range oas3ComponentMaps {
		require.Contains(t, rows, field, "a row for every components map entryOf names")
	}
	pointers := make([]string, 0, 2*len(rows))
	for _, pointer := range rows {
		pointers = append(pointers, pointer, strings.TrimSuffix(pointer, pointer[strings.LastIndex(pointer, "/"):]))
	}
	assertReaderAgrees(t, parsed.Document, pointers)
	for field, pointer := range rows {
		got, found := newDocReader(parsed.Document).find(pointerTokens(pointer))
		assert.True(t, found, field)
		assert.NotNil(t, got, field)
	}
}

// A boolean schema under any components map is found where the conversion puts
// it, or reported where it has no place; each is told to be a boolean by
// reading the map its $ref names.
func TestDeepRefsToBooleansUnderComponentsMaps(t *testing.T) {
	tests := []struct {
		name, target, spec string
		// want is the converted $ref, "" for a target the output does not hold.
		want string
	}{
		{
			name:   "request body",
			target: "2.0",
			spec: `
openapi: 3.2.0
info: {title: t, version: "1"}
paths: {}
components:
  requestBodies:
    B: {content: {application/json: {schema: {type: object, additionalProperties: false}}}}
  schemas:
    Use: {type: object, properties: {p: {$ref: "#/components/requestBodies/B/content/application~1json/schema/additionalProperties"}}}
`,
			want: "#/parameters/B/schema/additionalProperties",
		},
		{
			name:   "header",
			target: "2.0",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  headers:
    H: {schema: {type: object, additionalProperties: false}}
  schemas:
    Use: {type: object, properties: {p: {$ref: "#/components/headers/H/schema/additionalProperties"}}}
`,
		},
		{
			name:   "media type",
			target: "2.0",
			spec: `
openapi: 3.2.0
info: {title: t, version: "1"}
paths: {}
components:
  mediaTypes:
    M: {schema: {type: object, additionalProperties: false}}
  schemas:
    Use: {type: object, properties: {p: {$ref: "#/components/mediaTypes/M/schema/additionalProperties"}}}
`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := convertSpecText(t, tt.spec, tt.target)
			assert.Equal(t, tt.want, refsOf(t, res)["p"])
			if tt.want == "" {
				assert.Contains(t, issueText(res), "names something that is not in the converted document")
			}
			assertNoMarks(t, res.Document)
		})
	}
}

// Putting the deep $refs back into the issues costs nothing for an issue that
// quotes none, so ten deep $refs beside 2,000 issues cost about ten times one.
func TestDeepRefsCostLittleBesideManyIssues(t *testing.T) {
	convert := func(refs int) (float64, int) {
		doc := schemaDocument(2000, "")
		use := &parser.Schema{Type: "object", Properties: map[string]*parser.Schema{}}
		for i := range refs {
			use.Properties[fmt.Sprintf("p%d", i)] = &parser.Schema{Ref: fmt.Sprintf("#/components/schemas/S%d/properties/id", i)}
		}
		doc.Components.Schemas["Use"] = use
		parsed := parser.ParseResult{Document: doc, Version: "3.0.3", OASVersion: parser.OASVersion303}
		c := New()
		var issues int
		allocs := testing.AllocsPerRun(3, func() {
			res, err := c.ConvertParsed(parsed, "2.0")
			require.NoError(t, err)
			issues = len(res.Issues)
		})
		return allocs, issues
	}
	one, issues := convert(1)
	ten, _ := convert(10)
	require.GreaterOrEqual(t, issues, 2000)
	assert.Less(t, ten-one, 9*200.0)
}

// deepRefAllocs returns what converting a document of 20 schemas and one
// schema Big of 2,000 properties to OAS 3.1 allocates, with Use holding a $ref
// for each of refs.
func deepRefAllocs(t *testing.T, refs []string) float64 {
	t.Helper()
	doc := schemaDocument(20, "")
	big := &parser.Schema{Type: "object", Properties: make(map[string]*parser.Schema, 2000)}
	for i := range 2000 {
		big.Properties[fmt.Sprintf("p%d", i)] = &parser.Schema{Type: "string", Description: "property"}
	}
	doc.Components.Schemas["Big"] = big
	use := &parser.Schema{Type: "object", Properties: make(map[string]*parser.Schema, len(refs))}
	for i, ref := range refs {
		use.Properties[fmt.Sprintf("u%d", i)] = &parser.Schema{Ref: ref}
	}
	doc.Components.Schemas["Use"] = use
	parsed := parser.ParseResult{Document: doc, Version: "3.0.3", OASVersion: parser.OASVersion303}
	c := New()
	return testing.AllocsPerRun(3, func() {
		_, err := c.ConvertParsed(parsed, "3.1.0")
		require.NoError(t, err)
	})
}

// Many deep $refs into one large schema read it once: twenty of them cost
// about what one does beside the reading, which is thousands of allocations.
func TestDeepRefsIntoOneEntryReadItOnce(t *testing.T) {
	refs := make([]string, 20)
	for i := range refs {
		refs[i] = fmt.Sprintf("#/components/schemas/Big/properties/p%d", i)
	}
	none := deepRefAllocs(t, nil)
	one := deepRefAllocs(t, refs[:1])
	twenty := deepRefAllocs(t, refs)
	require.Greater(t, one-none, 5000.0, "reading Big is what the bound is set against")
	assert.Less(t, twenty-one, 19*400.0)
}

// A deep $ref written at many sites is spelled once: each site costs its
// placeholder and its record, about four allocations, and spelling it again
// would cost about five more.
func TestOneDeepRefAtManySitesIsSpelledOnce(t *testing.T) {
	const ref = "#/components/schemas/Big/properties/p1"
	one := deepRefAllocs(t, []string{ref})
	many := deepRefAllocs(t, slices.Repeat([]string{ref}, 200))
	assert.Less(t, many-one, 199*6.0)
}
