package fixer

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/internal/pathcosttest"
	"github.com/erraggy/oastools/parser"
)

// needsFixes returns a schema that gives each pass that follows schemas
// something to do: a CSV enum, a nullable, a reference to a missing schema and
// one to a schema that is renamed, which is all that keeps that one from the
// prune.
func needsFixes() *parser.Schema {
	return &parser.Schema{Type: "object", Properties: map[string]*parser.Schema{
		"sizes": {Type: "integer", Enum: []any{"1,2"}},
		"gone":  {Ref: "#/components/schemas/Gone"},
		"page":  {Ref: "#/components/schemas/Page[Pet]"},
		"name":  {Type: "string", Nullable: true},
	}}
}

// loopBase returns an OAS 3.2 document with a schema to rename and one to prune,
// and the operation a case puts its loop into.
func loopBase() (*parser.OAS3Document, *parser.Operation) {
	op := &parser.Operation{Responses: &parser.Responses{Codes: map[string]*parser.Response{"200": {Description: "ok"}}}}
	return &parser.OAS3Document{
		OpenAPI:    "3.2.0",
		OASVersion: parser.OASVersion320,
		Info:       &parser.Info{Title: "loop", Version: "1"},
		Paths:      parser.Paths{"/a": &parser.PathItem{Post: op}},
		Components: &parser.Components{Schemas: map[string]*parser.Schema{
			"Page[Pet]": {Type: "object"},
			"Unused":    {Type: "object"},
		}},
	}, op
}

// knotSize is how many objects a knot has, each holding every one of them. A walk
// that remembers only the objects it is inside of takes more steps than there
// are orders to put them in, which never ends either.
const knotSize = 16

// loops are documents only Go code can build, each with a loop through the kind
// of object its name says, and the path of the one CSV enum below the loop.
var loops = map[string]func() (doc *parser.OAS3Document, enumPath string){
	"a schema": func() (*parser.OAS3Document, string) {
		doc, op := loopBase()
		s := needsFixes()
		s.Items = s
		s.AllOf = []*parser.Schema{s}
		op.RequestBody = &parser.RequestBody{Content: map[string]*parser.MediaType{"text/plain": {Schema: s}}}
		return doc, "paths./a.post.requestBody.content.text/plain.schema.properties.sizes"
	},
	"a reusable schema": func() (*parser.OAS3Document, string) {
		doc, op := loopBase()
		s := needsFixes()
		s.Not = s
		doc.Components.Schemas["Node"] = s
		op.RequestBody = &parser.RequestBody{Content: map[string]*parser.MediaType{"text/plain": {
			Schema: &parser.Schema{Ref: "#/components/schemas/Node"},
		}}}
		return doc, "components.schemas.Node.properties.sizes"
	},
	"schemas that all hold each other": func() (*parser.OAS3Document, string) {
		doc, op := loopBase()
		knot := make([]*parser.Schema, knotSize)
		for i := range knot {
			knot[i] = &parser.Schema{AnyOf: knot}
		}
		knot[knotSize-1].Not = needsFixes()
		op.Parameters = []*parser.Parameter{{Name: "p", In: "query", Schema: knot[knotSize-1]}}
		// The knot is walked before the keyword beside it, each schema at the
		// first place it has, and the first one leads to the last.
		return doc, "paths./a.post.parameters[0].schema.not.properties.sizes"
	},
	"a path item, through its own callback": func() (*parser.OAS3Document, string) {
		doc, op := loopBase()
		op.Parameters = []*parser.Parameter{{Name: "p", In: "query", Schema: needsFixes()}}
		op.Callbacks = map[string]*parser.Callback{"again": {"{$request.body#/url}": doc.Paths["/a"]}}
		return doc, "paths./a.post.parameters[0].schema.properties.sizes"
	},
	"path items that all hold each other": func() (*parser.OAS3Document, string) {
		doc, _ := loopBase()
		callback := parser.Callback{}
		for i := range knotSize {
			item := &parser.PathItem{Post: &parser.Operation{Callbacks: map[string]*parser.Callback{"all": &callback}}}
			callback[fmt.Sprintf("http://h/%02d", i)] = item
		}
		callback["http://h/00"].Parameters = []*parser.Parameter{{Name: "p", In: "query", Schema: needsFixes()}}
		doc.Components.Callbacks = map[string]*parser.Callback{"all": &callback}
		return doc, "components.callbacks.all.http://h/00.parameters[0].schema.properties.sizes"
	},
	"a header, through an encoding of its content": func() (*parser.OAS3Document, string) {
		doc, op := loopBase()
		header := &parser.Header{}
		header.Content = map[string]*parser.MediaType{"multipart/mixed": {
			Schema:   needsFixes(),
			Encoding: map[string]*parser.Encoding{"part": {Headers: map[string]*parser.Header{"X-H": header}}},
		}}
		op.Responses.Codes["200"].Headers = map[string]*parser.Header{"X-H": header}
		return doc, "paths./a.post.responses.200.headers.X-H.content.multipart/mixed.schema.properties.sizes"
	},
	"headers that all hold each other": func() (*parser.OAS3Document, string) {
		doc, _ := loopBase()
		headers := map[string]*parser.Header{}
		for i := range knotSize {
			headers[fmt.Sprintf("X-%02d", i)] = &parser.Header{Content: map[string]*parser.MediaType{"multipart/mixed": {
				ItemEncoding: &parser.Encoding{Headers: headers},
			}}}
		}
		headers["X-00"].Content["multipart/mixed"].Schema = needsFixes()
		doc.Components.Headers = headers
		return doc, "components.headers.X-00.content.multipart/mixed.schema.properties.sizes"
	},
	"an encoding that holds itself": func() (*parser.OAS3Document, string) {
		doc, op := loopBase()
		enc := &parser.Encoding{Headers: map[string]*parser.Header{"X-H": {Schema: needsFixes()}}}
		enc.ItemEncoding = enc
		enc.PrefixEncoding = []*parser.Encoding{enc, enc}
		op.RequestBody = &parser.RequestBody{Content: map[string]*parser.MediaType{"multipart/mixed": {ItemEncoding: enc}}}
		return doc, "paths./a.post.requestBody.content.multipart/mixed.itemEncoding.headers.X-H.schema.properties.sizes"
	},
	"a schema written as a map": func() (*parser.OAS3Document, string) {
		doc, op := loopBase()
		s := needsFixes()
		s.Items = selfHoldingMap()
		// The rename does not write into a map, so the schema is referenced
		// beside it as well.
		op.RequestBody = &parser.RequestBody{Content: map[string]*parser.MediaType{"text/plain": {Schema: s}}}
		return doc, "paths./a.post.requestBody.content.text/plain.schema.properties.sizes"
	},
	"a reusable schema written as a map": func() (*parser.OAS3Document, string) {
		doc, op := loopBase()
		s := needsFixes()
		s.Items = selfHoldingMap()
		doc.Components.Schemas["Node"] = s
		op.RequestBody = &parser.RequestBody{Content: map[string]*parser.MediaType{"text/plain": {
			Schema: &parser.Schema{Ref: "#/components/schemas/Node"},
		}}}
		return doc, "components.schemas.Node.properties.sizes"
	},
}

// selfHoldingMap returns a schema written as a map that holds itself in several
// places. The passes read such a schema and write nothing into it.
func selfHoldingMap() map[string]any {
	m := map[string]any{"$ref": "#/components/schemas/Page[Pet]"}
	m["items"], m["additionalProperties"] = m, m
	m["properties"] = map[string]any{"a": m, "b": m}
	m["allOf"] = []any{m, m}
	return m
}

// Every pass returns for a document that holds itself, in every mode, and does
// what it does for one that does not: each object below the loop is fixed, at
// the first place it has.
func TestEveryFixReturnsForADocumentThatHoldsItself(t *testing.T) {
	for name, build := range loops {
		t.Run(name, func(t *testing.T) {
			for _, fix := range append([]FixType{""}, everyFix...) {
				for _, mode := range []struct{ dry, mutable bool }{{true, true}, {true, false}, {false, false}, {false, true}} {
					doc, enumPath := build()
					fixes := []FixType{fix}
					if fix == "" {
						fixes = everyFix
					}
					parsed := parser.ParseResult{Document: doc, Version: doc.OpenAPI, OASVersion: doc.OASVersion, SourceFormat: parser.SourceFormatYAML}

					result, err := FixWithOptions(WithParsed(parsed), WithEnabledFixes(fixes...),
						WithDryRun(mode.dry), WithMutableInput(mode.mutable))
					require.NoError(t, err)

					paths := map[FixType][]string{}
					for _, made := range result.Fixes {
						paths[made.Type] = append(paths[made.Type], made.Path)
					}
					if fix == "" || fix == FixTypeEnumCSVExpanded {
						assert.Equal(t, []string{enumPath}, paths[FixTypeEnumCSVExpanded])
					}
					if fix == "" || fix == FixTypeNullableReplaced {
						assert.Equal(t, []string{strings.TrimSuffix(enumPath, "sizes") + "name"}, paths[FixTypeNullableReplaced])
					}
					if fix == "" || fix == FixTypeStubMissingRef {
						assert.Equal(t, []string{"components.schemas.Gone"}, paths[FixTypeStubMissingRef])
					}
					if fix == "" || fix == FixTypeRenamedGenericSchema {
						assert.Len(t, paths[FixTypeRenamedGenericSchema], 1)
					}
					if fix == "" || fix == FixTypePrunedUnusedSchema {
						assert.Equal(t, []string{"components.schemas.Unused"}, paths[FixTypePrunedUnusedSchema],
							"%v: the schemas below the loop are in use", fixes)
					}
				}
			}
		})
	}
}

// The Items Object of OAS 2.0 and a schema are what can hold themselves there.
func TestEveryFixReturnsForAnOAS2DocumentThatHoldsItself(t *testing.T) {
	for _, mode := range []struct{ dry, mutable bool }{{true, true}, {true, false}, {false, false}, {false, true}} {
		items := &parser.Items{Type: "integer", Enum: []any{"1,2"}}
		items.Items = items
		knot := make([]*parser.Schema, knotSize)
		for i := range knot {
			knot[i] = &parser.Schema{Items: knot}
		}
		knot[0].Properties = map[string]*parser.Schema{
			"sizes": {Type: "integer", Enum: []any{"1,2"}},
			"gone":  {Ref: "#/definitions/Gone"},
			"used":  {Ref: "#/definitions/Used"},
		}
		doc := &parser.OAS2Document{
			Swagger:    "2.0",
			OASVersion: parser.OASVersion20,
			Info:       &parser.Info{Title: "loop", Version: "1"},
			Paths: parser.Paths{"/a": {Get: &parser.Operation{
				Parameters: []*parser.Parameter{{Name: "p", In: "query", Type: "array", Items: items}},
				Responses: &parser.Responses{Codes: map[string]*parser.Response{"200": {
					Description: "ok",
					Headers:     map[string]*parser.Header{"X-H": {Type: "array", Items: items}},
					Schema:      knot[0],
				}}},
			}}},
			Definitions: map[string]*parser.Schema{"Used": {Type: "object"}, "Unused": {Type: "object"}},
		}
		parsed := parser.ParseResult{Document: doc, Version: doc.Swagger, OASVersion: doc.OASVersion, SourceFormat: parser.SourceFormatYAML}

		result, err := FixWithOptions(WithParsed(parsed), WithEnabledFixes(everyFix...),
			WithDryRun(mode.dry), WithMutableInput(mode.mutable))
		require.NoError(t, err)
		assert.Equal(t, []string{
			"definitions.Gone",
			"paths./a.get.parameters[0].items",
			"paths./a.get.responses.200.schema.properties.sizes",
			"definitions.Unused",
		}, fixPaths(result), "dry run %t, mutable input %t", mode.dry, mode.mutable)
	}
}

// The collector a caller makes lists every place a reference has, so it goes
// into an object again at each place that holds it, and ends on a loop.
func TestACollectorThatListsPlacesEndsOnALoop(t *testing.T) {
	collected := func(doc *parser.OAS3Document) map[string][]string {
		c := NewRefCollector()
		c.CollectOAS3(doc)
		assert.Empty(t, c.Warnings)
		return c.Refs
	}
	for _, name := range []string{
		"a schema", "a path item, through its own callback",
		"a header, through an encoding of its content", "a schema written as a map",
	} {
		doc, _ := loops[name]()
		assert.Len(t, collected(doc)["#/components/schemas/Gone"], 1, name)
	}

	// One path item at two paths, one header in it under two names, one media
	// type in that under two names, and one map in its schema under two keywords.
	doc, op := loopBase()
	doc.Paths["/b"] = doc.Paths["/a"]
	m := map[string]any{"$ref": "#/components/schemas/Gone"}
	mt := &parser.MediaType{Schema: &parser.Schema{Items: m, AdditionalItems: m}}
	header := &parser.Header{Content: map[string]*parser.MediaType{"a/a": mt, "b/b": mt}}
	op.Responses.Codes["200"].Headers = map[string]*parser.Header{"X-A": header, "X-B": header}
	want := make([]string, 0, 16)
	for _, path := range []string{"/a", "/b"} {
		for _, name := range []string{"X-A", "X-B"} {
			for _, mediaType := range []string{"a/a", "b/b"} {
				for _, keyword := range []string{"items", "additionalItems"} {
					want = append(want, fmt.Sprintf("paths.%s.post.responses.200.headers.%s.content.%s.schema.%s", path, name, mediaType, keyword))
				}
			}
		}
	}
	assert.ElementsMatch(t, want, collected(doc)["#/components/schemas/Gone"])
}

// A reference below a reusable schema does not keep its target from the prune,
// and one outside does, so an object that stands in both places is read at both.
func TestPruneReadsASchemaThatIsReusableAndInlineAtBothPlaces(t *testing.T) {
	for _, form := range []string{"schema", "map"} {
		t.Run(form, func(t *testing.T) {
			doc, _ := loopBase()
			doc.Components.Schemas = map[string]*parser.Schema{"Used": {}, "Unused": {}}
			shared := &parser.Schema{Not: &parser.Schema{Ref: "#/components/schemas/Used"}}
			if form == "map" {
				shared = &parser.Schema{Items: map[string]any{"$ref": "#/components/schemas/Used"}}
			}
			doc.Components.Schemas["Shared"] = shared
			// The parameters are collected after the schemas.
			doc.Components.Parameters = map[string]*parser.Parameter{"P": {Name: "p", In: "query", Schema: shared}}
			parsed := parser.ParseResult{Document: doc, Version: doc.OpenAPI, OASVersion: doc.OASVersion}

			result, err := FixWithOptions(WithParsed(parsed), WithEnabledFixes(FixTypePrunedUnusedSchema), WithMutableInput(true))
			require.NoError(t, err)
			assert.Equal(t, []string{"components.schemas.Shared", "components.schemas.Unused"}, fixPaths(result))
		})
	}
}

// A pass reads a schema written as a map however deep it goes, so a reference at
// the bottom of one keeps its target.
func TestAPassReadsADeepSchemaWrittenAsAMap(t *testing.T) {
	m := map[string]any{"$ref": "#/components/schemas/Used"}
	for range maxRefCollectionDepth + 2 {
		m = map[string]any{"items": m}
	}
	doc, op := loopBase()
	doc.Components.Schemas = map[string]*parser.Schema{"Used": {}}
	op.Parameters = []*parser.Parameter{{Name: "p", In: "query", Schema: &parser.Schema{Items: m}}}
	parsed := parser.ParseResult{Document: doc, Version: doc.OpenAPI, OASVersion: doc.OASVersion}

	result, err := FixWithOptions(WithParsed(parsed), WithEnabledFixes(FixTypePrunedUnusedSchema))
	require.NoError(t, err)
	assert.Empty(t, result.Fixes)
}

// Path items, responses, headers, media types and encodings may all lead to each
// other. What is below a media type is walked once however many ways lead to it,
// or each of them costs a walk of every encoding.
func TestAKnotOfManyKindsOfObjectIsReadOnce(t *testing.T) {
	const size = 24
	build := func() parser.ParseResult {
		doc, op := loopBase()
		headers := map[string]*parser.Header{}
		content := map[string]*parser.MediaType{}
		responses := map[string]*parser.Response{}
		callback := parser.Callback{}
		encodings := make([]*parser.Encoding, size)
		for i := range size {
			encodings[i] = &parser.Encoding{Headers: headers, PrefixEncoding: encodings}
			headers[fmt.Sprintf("X-%d", i)] = &parser.Header{Content: content}
			content[fmt.Sprintf("text/x%d", i)] = &parser.MediaType{PrefixEncoding: encodings}
			responses[fmt.Sprint(200+i)] = &parser.Response{Description: "ok", Headers: headers, Content: content}
			callback[fmt.Sprintf("http://h/%d", i)] = &parser.PathItem{Post: &parser.Operation{
				Responses: &parser.Responses{Codes: responses},
				Callbacks: map[string]*parser.Callback{"all": &callback},
			}}
		}
		op.Callbacks = map[string]*parser.Callback{"all": &callback}
		op.Parameters = []*parser.Parameter{{Name: "p", In: "query", Schema: needsFixes()}}
		return parser.ParseResult{Document: doc, Version: doc.OpenAPI, OASVersion: doc.OASVersion}
	}
	for _, fix := range []FixType{
		FixTypeStubMissingRef, FixTypeRenamedGenericSchema, FixTypeEnumCSVExpanded, FixTypePrunedUnusedSchema,
		FixTypeNullableReplaced,
	} {
		t.Run(string(fix), func(t *testing.T) {
			parsed := build()
			allocated := pathcosttest.Allocated(func() {
				result, err := FixWithOptions(WithParsed(parsed), WithEnabledFixes(fix), WithMutableInput(true))
				require.NoError(t, err)
				assert.Equal(t, 1, result.FixCount)
			})
			t.Logf("%d KB", allocated>>10)
			assert.Less(t, allocated, uint64(6<<20))
		})
	}
}
