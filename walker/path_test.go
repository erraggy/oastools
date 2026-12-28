package walker

import (
	"io/fs"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// joinedPaths finds every object of a document by its fields and joins its path
// one string at a time, which is how the walk itself used to make them. An
// object is known by its address; one used at several places has several paths.
func joinedPaths(doc any) map[uintptr][]string {
	paths := map[uintptr][]string{}
	var walk func(v reflect.Value, path string)
	walk = func(v reflect.Value, path string) {
		switch v.Kind() {
		case reflect.Interface:
			if !v.IsNil() {
				walk(v.Elem(), path)
			}
		case reflect.Pointer:
			if v.IsNil() {
				return
			}
			paths[v.Pointer()] = append(paths[v.Pointer()], path)
			walk(v.Elem(), path)
		case reflect.Slice:
			for i := range v.Len() {
				walk(v.Index(i), path+"["+strconv.Itoa(i)+"]")
			}
		case reflect.Map:
			if v.Type() == reflect.TypeFor[parser.Callback]() {
				paths[v.Pointer()] = append(paths[v.Pointer()], path)
			}
			for _, key := range v.MapKeys() {
				if strings.HasSuffix(path, ".additionalOperations") {
					walk(v.MapIndex(key), path+"."+key.String())
				} else {
					walk(v.MapIndex(key), path+"['"+key.String()+"']")
				}
			}
		case reflect.Struct:
			for i := range v.NumField() {
				field := v.Type().Field(i)
				name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
				switch {
				case v.Type() == reflect.TypeFor[parser.Responses]() && field.Name == "Codes":
					walk(v.Field(i), path)
				case !field.IsExported() || name == "-" || name == "":
				default:
					walk(v.Field(i), path+"."+name)
				}
			}
		}
	}
	walk(reflect.ValueOf(doc), "$")
	return paths
}

// everyHandler registers visit for every kind of node, before and after its
// children.
func everyHandler(visit func(wc *WalkContext, node any)) []Option {
	return []Option{
		WithDocumentHandler(func(wc *WalkContext, n any) Action { visit(wc, n); return Continue }),
		WithOAS2DocumentHandler(func(wc *WalkContext, n *parser.OAS2Document) Action { visit(wc, n); return Continue }),
		WithOAS3DocumentHandler(func(wc *WalkContext, n *parser.OAS3Document) Action { visit(wc, n); return Continue }),
		WithInfoHandler(func(wc *WalkContext, n *parser.Info) Action { visit(wc, n); return Continue }),
		WithServerHandler(func(wc *WalkContext, n *parser.Server) Action { visit(wc, n); return Continue }),
		WithTagHandler(func(wc *WalkContext, n *parser.Tag) Action { visit(wc, n); return Continue }),
		WithPathHandler(func(wc *WalkContext, n *parser.PathItem) Action { visit(wc, n); return Continue }),
		WithPathItemHandler(func(wc *WalkContext, n *parser.PathItem) Action { visit(wc, n); return Continue }),
		WithOperationHandler(func(wc *WalkContext, n *parser.Operation) Action { visit(wc, n); return Continue }),
		WithParameterHandler(func(wc *WalkContext, n *parser.Parameter) Action { visit(wc, n); return Continue }),
		WithRequestBodyHandler(func(wc *WalkContext, n *parser.RequestBody) Action { visit(wc, n); return Continue }),
		WithResponseHandler(func(wc *WalkContext, n *parser.Response) Action { visit(wc, n); return Continue }),
		WithSchemaHandler(func(wc *WalkContext, n *parser.Schema) Action { visit(wc, n); return Continue }),
		WithSecuritySchemeHandler(func(wc *WalkContext, n *parser.SecurityScheme) Action { visit(wc, n); return Continue }),
		WithHeaderHandler(func(wc *WalkContext, n *parser.Header) Action { visit(wc, n); return Continue }),
		WithMediaTypeHandler(func(wc *WalkContext, n *parser.MediaType) Action { visit(wc, n); return Continue }),
		WithLinkHandler(func(wc *WalkContext, n *parser.Link) Action { visit(wc, n); return Continue }),
		WithCallbackHandler(func(wc *WalkContext, n parser.Callback) Action { visit(wc, n); return Continue }),
		WithExampleHandler(func(wc *WalkContext, n *parser.Example) Action { visit(wc, n); return Continue }),
		WithExternalDocsHandler(func(wc *WalkContext, n *parser.ExternalDocs) Action { visit(wc, n); return Continue }),
		WithSchemaSkippedHandler(func(wc *WalkContext, _ string, n *parser.Schema) { visit(wc, n) }),
		WithSchemaPostHandler(func(wc *WalkContext, n *parser.Schema) { visit(wc, n) }),
		WithOperationPostHandler(func(wc *WalkContext, n *parser.Operation) { visit(wc, n) }),
		WithPathItemPostHandler(func(wc *WalkContext, n *parser.PathItem) { visit(wc, n) }),
		WithResponsePostHandler(func(wc *WalkContext, n *parser.Response) { visit(wc, n) }),
		WithRequestBodyPostHandler(func(wc *WalkContext, n *parser.RequestBody) { visit(wc, n) }),
		WithCallbackPostHandler(func(wc *WalkContext, n parser.Callback) { visit(wc, n) }),
		WithOAS2DocumentPostHandler(func(wc *WalkContext, n *parser.OAS2Document) { visit(wc, n) }),
		WithOAS3DocumentPostHandler(func(wc *WalkContext, n *parser.OAS3Document) { visit(wc, n) }),
	}
}

// eachFixture parses every document committed under testdata.
func eachFixture(t *testing.T, f func(file string, result *parser.ParseResult)) {
	t.Helper()
	documents := 0
	require.NoError(t, filepath.WalkDir("../testdata", func(file string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		if ext := filepath.Ext(file); ext != ".yaml" && ext != ".json" {
			return nil
		}
		result, err := parser.ParseWithOptions(parser.WithFilePath(file))
		if err == nil && result.Document != nil { // else not an OpenAPI document
			documents++
			f(file, result)
		}
		return nil
	}))
	require.Greater(t, documents, 100, "documents walked")
}

func TestEveryPathIsTheOneStringsJoinedStepByStepMake(t *testing.T) {
	if testing.Short() {
		t.Skip("large documents: skipped in short mode, which the race detector run uses")
	}
	kinds := map[string]int{}
	eachFixture(t, func(file string, result *parser.ParseResult) {
		joined := joinedPaths(result.Document)

		type kept struct {
			path Path
			want string
		}
		var eager []string
		var lazy []kept
		handlers := everyHandler(func(wc *WalkContext, node any) {
			require.Contains(t, joined[reflect.ValueOf(node).Pointer()], wc.JSONPath, "%s: %T", file, node)
			require.Equal(t, wc.JSONPath, wc.Path().String(), file)
			for p := wc.Parent; p != nil; p = p.Parent {
				require.Contains(t, joined[reflect.ValueOf(p.Node).Pointer()], p.JSONPath, "%s: parent %T", file, p.Node)
				require.Equal(t, p.JSONPath, p.Path().String(), file)
			}
			eager = append(eager, wc.JSONPath)
			kinds[reflect.TypeOf(node).String()]++
		})
		handlers = append(handlers, WithParentTracking(), WithRefHandler(func(wc *WalkContext, ref *RefInfo) Action {
			require.Equal(t, wc.JSONPath, ref.SourcePath, file)
			require.Equal(t, wc.JSONPath, wc.Path().String(), file)
			return Continue
		}))
		require.NoError(t, Walk(result, handlers...), file)

		handlers = everyHandler(func(wc *WalkContext, _ any) {
			require.Empty(t, wc.JSONPath, file)
			lazy = append(lazy, kept{path: wc.Path(), want: eager[len(lazy)]})
		})
		require.NoError(t, Walk(result, append(handlers, WithLazyPaths())...), file)
		require.Len(t, lazy, len(eager), file)
		// Read after the walk, so a Path that still leaned on the walk would
		// have another node's steps by now.
		for _, k := range lazy {
			require.Equal(t, k.want, k.path.String(), file)
		}
	})
	assert.Len(t, kinds, 18, "every kind of node was met: %v", kinds)
}

func TestLazyPathsLeaveEveryPathFieldEmpty(t *testing.T) {
	result := parseText(t, `openapi: 3.0.3
info: {title: t, version: '1'}
paths: {}
components:
  schemas:
    Pet: {type: object, properties: {owner: {$ref: '#/components/schemas/Pet'}}}
`)
	const owner = "$.components.schemas['Pet'].properties['owner']"
	for _, lazy := range []bool{false, true} {
		opts := []Option{WithParentTracking()}
		wantOwner, wantPet := owner, "$.components.schemas['Pet']"
		if lazy {
			opts = append(opts, WithLazyPaths())
			wantOwner, wantPet = "", ""
		}
		calls := 0
		require.NoError(t, Walk(result, append(opts, WithRefHandler(func(wc *WalkContext, ref *RefInfo) Action {
			calls++
			assert.Equal(t, wantOwner, wc.JSONPath)
			assert.Equal(t, wantOwner, ref.SourcePath)
			assert.Same(t, ref, wc.CurrentRef)
			assert.Equal(t, wantPet, wc.Parent.JSONPath)
			assert.Equal(t, owner, wc.Path().String())
			assert.Equal(t, "$.components.schemas['Pet']", wc.Parent.Path().String())
			return Continue
		}))...))
		assert.Equal(t, 1, calls)
	}
}

func TestAPathOutlivesTheWalkItCameFrom(t *testing.T) {
	var kept []Path
	keep := WithSchemaHandler(func(wc *WalkContext, _ *parser.Schema) Action {
		kept = append(kept, wc.Path())
		return Continue
	})
	for _, name := range []string{"First", "Second", "Third"} {
		require.NoError(t, Walk(parseText(t, `openapi: 3.0.3
info: {title: t, version: '1'}
paths: {}
components: {schemas: {`+name+`: {anyOf: [{type: string}, {type: object}]}}}
`), WithLazyPaths(), keep))
	}
	got := make([]string, 0, len(kept))
	for _, p := range kept {
		got = append(got, p.String())
	}
	assert.Equal(t, []string{
		"$.components.schemas['First']",
		"$.components.schemas['First'].anyOf[0]",
		"$.components.schemas['First'].anyOf[1]",
		"$.components.schemas['Second']",
		"$.components.schemas['Second'].anyOf[0]",
		"$.components.schemas['Second'].anyOf[1]",
		"$.components.schemas['Third']",
		"$.components.schemas['Third'].anyOf[0]",
		"$.components.schemas['Third'].anyOf[1]",
	}, got)
}

func TestPathOfAContextACallerBuilt(t *testing.T) {
	wc := &WalkContext{JSONPath: "$.paths['/pets'].get"}
	assert.Equal(t, "$.paths['/pets'].get", wc.Path().String())
	assert.Empty(t, Path{}.String())
}

func TestPathSteps(t *testing.T) {
	p := acquirePathStack()
	defer p.release()

	tests := []struct {
		name string
		at   func() pathID
		want string
	}{
		{"root", func() pathID { return rootPath }, "$"},
		{"field", func() pathID { return p.Field(rootPath, "info") }, "$.info"},
		{"empty field", func() pathID { return p.Field(rootPath, "") }, "$."},
		{"key", func() pathID { return p.Key(rootPath, "paths", "/a") }, "$.paths['/a']"},
		{"key alone", func() pathID { return p.Key(rootPath, "", "/a") }, "$['/a']"},
		{"empty key", func() pathID { return p.Key(rootPath, "paths", "") }, "$.paths['']"},
		{"index", func() pathID { return p.Index(rootPath, "tags", 0) }, "$.tags[0]"},
		{"long index", func() pathID { return p.Index(rootPath, "tags", 1234567890) }, "$.tags[1234567890]"},
		{"index alone", func() pathID { return p.Index(rootPath, "", 10) }, "$[10]"},
		{"no index", func() pathID { return p.Index(rootPath, "items", -1) }, "$.items"},
		{"no index alone", func() pathID { return p.Index(rootPath, "", -1) }, "$"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			id := tt.at()
			assert.Equal(t, tt.want, (Path{node: p.node(id)}).String())
			assert.Equal(t, tt.want, p.text(id))
			// The size asked for is the size written, so the text costs one
			// allocation.
			for _, place := range p.places[1:] {
				var b strings.Builder
				place.step.write(&b)
				assert.Equal(t, b.Len(), place.step.size())
			}
		})
	}
}

func TestATextIsWrittenInOneAllocation(t *testing.T) {
	p := acquirePathStack()
	defer p.release()
	id := p.Index(p.Key(rootPath, "paths", strings.Repeat("a", 200)), "tags", 12)
	path := Path{node: p.node(id)}
	assert.InDelta(t, 1, testing.AllocsPerRun(100, func() { _ = path.String() }), 0)
	assert.InDelta(t, 1, testing.AllocsPerRun(100, func() {
		p.places[id].text = ""
		_ = p.text(id)
	}), 0)
}

func TestPathsShareTheStepsAboveThem(t *testing.T) {
	p := acquirePathStack()
	defer p.release()
	parent := p.Field(rootPath, "tags")
	first := Path{node: p.node(p.Index(parent, "", 0))}
	second := Path{node: p.node(p.Index(parent, "", 1))}
	assert.Equal(t, "$.tags[0]", first.String())
	assert.Equal(t, "$.tags[1]", second.String())
	assert.Same(t, first.node.parent, second.node.parent)
}

func TestPathDeeperThanTheUsualDocument(t *testing.T) {
	doc := `openapi: 3.0.3
info: {title: t, version: '1'}
paths: {}
components: {schemas: {S: ` + strings.Repeat("{not: ", 60) + "{type: string}" + strings.Repeat("}", 60) + "}}\n"
	var last Path
	require.NoError(t, Walk(parseText(t, doc), WithLazyPaths(), WithSchemaHandler(func(wc *WalkContext, _ *parser.Schema) Action {
		last = wc.Path()
		return Continue
	})))
	assert.Equal(t, "$.components.schemas['S']"+strings.Repeat(".not", 60), last.String())
}

func TestAReleasedStackHoldsNothingOfTheDocument(t *testing.T) {
	p := acquirePathStack()
	p.text(p.Key(p.Field(rootPath, "paths"), "", "/pets"))
	p.node(p.Field(rootPath, "info")) // the key above is now past the end
	places := p.places[:cap(p.places)]
	p.release()
	for _, place := range places {
		assert.Equal(t, pathPlace{}, place)
	}
	assert.Nil(t, p.taken)
}

func parseText(t *testing.T, doc string) *parser.ParseResult {
	t.Helper()
	result, err := parser.ParseWithOptions(parser.WithBytes([]byte(doc)))
	require.NoError(t, err)
	return result
}

// allocated is how many bytes f allocates.
func allocated(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

func TestALongNameAboveManyNodes(t *testing.T) {
	const length, nodes = 100_000, 500
	long := strings.Repeat("a", length)
	schemas := "{anyOf: [" + strings.TrimSuffix(strings.Repeat("{type: string},", nodes), ",") + "]}"
	head := `openapi: 3.0.3
info: {title: t, version: '1'}
`
	documents := map[string]string{
		"path template":  head + "paths: {/" + long + ": {get: {responses: {'200': {description: d, content: {a: {schema: " + schemas + "}}}}}}}\n",
		"component name": head + "paths: {}\ncomponents:\n  schemas:\n    ? " + long + "\n    : " + schemas + "\n",
	}
	for name, doc := range documents {
		t.Run(name, func(t *testing.T) {
			result := parseText(t, doc)
			visited := 0
			count := WithSchemaHandler(func(*WalkContext, *parser.Schema) Action { visited++; return Continue })

			lazy := allocated(func() { require.NoError(t, Walk(result, WithLazyPaths(), WithParentTracking(), count)) })
			assert.Equal(t, nodes+1, visited)
			assert.Less(t, lazy, uint64(length), "a walk that asks for no path writes none")

			var paths []Path
			keep := WithSchemaHandler(func(wc *WalkContext, _ *parser.Schema) Action {
				paths = append(paths, wc.Path())
				return Continue
			})
			kept := allocated(func() { require.NoError(t, Walk(result, WithLazyPaths(), keep)) })
			require.Len(t, paths, nodes+1)
			assert.Less(t, kept, uint64(length*3), "keeping where every node is costs a step for each")

			// The text of a path is an exported field, so it is written once
			// for every node a handler is called for, and no more than once
			// however many handlers and parents name the node.
			post := WithSchemaPostHandler(func(*WalkContext, *parser.Schema) {})
			eager := allocated(func() { require.NoError(t, Walk(result, WithParentTracking(), count, post)) })
			assert.Less(t, eager, uint64(length*nodes*3/2))

			// Nothing is written for the nodes no handler is called for.
			none := allocated(func() {
				require.NoError(t, Walk(result, WithRefTracking(), WithSchemaSkippedHandler(func(*WalkContext, string, *parser.Schema) {})))
			})
			assert.Less(t, none, uint64(length))

			collected := allocated(func() {
				all, err := CollectSchemas(result)
				require.NoError(t, err)
				require.Len(t, all.All, nodes+1)
			})
			assert.Less(t, collected, uint64(length*nodes*3/2))
		})
	}
}

// The places of the Encoding Objects of OAS 3.2 come from another package, and
// are steps like any other.
func TestALongEncodingNameAboveManyHeaders(t *testing.T) {
	const length, encodings = 100_000, 500
	nested := make([]*parser.Encoding, encodings)
	for i := range nested {
		nested[i] = &parser.Encoding{Headers: map[string]*parser.Header{"X-A": {}}}
	}
	result := &parser.ParseResult{Document: &parser.OAS3Document{
		OpenAPI: "3.2.0",
		Components: &parser.Components{MediaTypes: map[string]*parser.MediaType{"M": {
			Encoding: map[string]*parser.Encoding{strings.Repeat("a", length): {PrefixEncoding: nested}},
		}}},
	}}

	var last Path
	lazy := allocated(func() {
		require.NoError(t, Walk(result, WithLazyPaths(), WithHeaderHandler(func(wc *WalkContext, _ *parser.Header) Action {
			last = wc.Path()
			return Continue
		})))
	})
	assert.Less(t, lazy, uint64(length*3))
	want := "$.components.mediaTypes['M'].encoding['" + strings.Repeat("a", length) + "'].prefixEncoding[499].headers['X-A']"
	assert.True(t, want == last.String())
}

// Contexts are used again, and one from a walk of the other kind brings neither
// its text nor its node along.
func TestEagerAndLazyWalksShareNoPath(t *testing.T) {
	result := parseText(t, `openapi: 3.0.3
info: {title: t, version: '1'}
paths: {}
components: {schemas: {Pet: {type: object, properties: {a: {type: string}, b: {type: string}}}}}
`)
	for i := range 200 {
		lazy := i%2 == 1
		var opts []Option
		if lazy {
			opts = append(opts, WithLazyPaths())
		}
		require.NoError(t, Walk(result, append(opts, WithSchemaHandler(func(wc *WalkContext, _ *parser.Schema) Action {
			if lazy {
				assert.Empty(t, wc.JSONPath)
				assert.NotNil(t, wc.node)
			} else {
				assert.NotEmpty(t, wc.JSONPath)
				assert.Nil(t, wc.node)
			}
			return Continue
		}))...))
	}
}
