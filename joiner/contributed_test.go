package joiner

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/parser"
)

// The part of the joined document one document contributed carries every map
// of components, so a map added to parser.Components needs no list here.
func TestContributedCarriesEveryComponentsMap(t *testing.T) {
	components := &parser.Components{}
	value := reflect.ValueOf(components).Elem()
	var maps []string
	for i := range value.NumField() {
		field := value.Type().Field(i)
		if field.Type.Kind() != reflect.Map {
			continue
		}
		maps = append(maps, field.Name)
		entries := reflect.MakeMap(field.Type)
		var entry reflect.Value
		if elem := field.Type.Elem(); elem.Kind() == reflect.Pointer {
			entry = reflect.New(elem.Elem())
		} else {
			entry = reflect.ValueOf("value")
		}
		// One name per map, since Callbacks and CallbackRefs share one.
		entries.SetMapIndex(reflect.ValueOf("x-"+strings.ToLower(field.Name)), entry)
		value.Field(i).Set(entries)
	}
	require.NotEmpty(t, maps)
	first := parser.ParseResult{
		SourcePath: "first.yaml",
		Version:    "3.2.0",
		OASVersion: parser.OASVersion320,
		Document: &parser.OAS3Document{
			OpenAPI:    "3.2.0",
			Info:       &parser.Info{Title: "A", Version: "1"},
			Paths:      parser.Paths{"/a": {}},
			Webhooks:   map[string]*parser.PathItem{"hook": {}},
			Components: components,
		},
	}
	later := parser.ParseResult{
		SourcePath: "later.yaml",
		Version:    "3.2.0",
		OASVersion: parser.OASVersion320,
		Document: &parser.OAS3Document{
			OpenAPI:    "3.2.0",
			Info:       &parser.Info{Title: "B", Version: "1"},
			Paths:      parser.Paths{"/b": {}},
			Components: &parser.Components{},
		},
	}
	result, err := JoinWithOptions(WithParsed(first, later))
	require.NoError(t, err)
	joined := result.Document.(*parser.OAS3Document)

	views := result.contributedViews(joined, []int{1, 0, 1})
	require.Len(t, views, 2)
	view := views[0]
	require.NotNil(t, view)
	assert.Equal(t, []string{"/a"}, maputil.SortedKeys(view.Paths))
	assert.Equal(t, []string{"hook"}, maputil.SortedKeys(view.Webhooks))
	require.NotNil(t, view.Components)
	carried := reflect.ValueOf(view.Components).Elem()
	for _, name := range maps {
		assert.Equal(t, 1, carried.FieldByName(name).Len(), "components field %s", name)
	}

	other := views[1]
	require.NotNil(t, other)
	assert.Equal(t, []string{"/b"}, maputil.SortedKeys(other.Paths))
	assert.Empty(t, other.Webhooks)
	if other.Components != nil {
		carried := reflect.ValueOf(other.Components).Elem()
		for _, name := range maps {
			assert.Zero(t, carried.FieldByName(name).Len(), "components field %s", name)
		}
	}

	// A document not wanted has no view, and nothing is built when none is.
	only := result.contributedViews(joined, []int{1})
	require.Len(t, only, 2)
	assert.Nil(t, only[0])
	assert.Equal(t, other, only[1])
	assert.Nil(t, result.contributedViews(joined, nil))
}

// viewFixture returns a joined document of n paths and n schemas, spread over
// documents documents, and a JoinResult recording each entry's origin.
func viewFixture(n, documents int) (*parser.OAS3Document, *JoinResult) {
	joined := &parser.OAS3Document{
		OpenAPI:    "3.1.0",
		OASVersion: parser.OASVersion310,
		Paths:      make(parser.Paths, n),
		Components: &parser.Components{Schemas: make(map[string]*parser.Schema, n)},
	}
	result := &JoinResult{origins: make(map[originKey]schemaOrigin, 2*n)}
	for i := range n {
		origin := documentContext{docIndex: i % documents}
		path, schema := fmt.Sprintf("/p%d", i), fmt.Sprintf("S%d", i)
		joined.Paths[path] = &parser.PathItem{}
		joined.Components.Schemas[schema] = &parser.Schema{}
		result.recordOrigin(sectionPaths, path, origin)
		result.recordOrigin(sectionSchemas, schema, origin)
	}
	return joined, result
}

// The views of every document wanted are built in one pass over the joined
// document, so the allocations for them grow with the entries and the
// documents, not with their product. A pass per document would allocate at
// least once per components entry for each document: n more for each of the
// six documents eight adds over two. A tenth of that per added document is
// allowed, many times what the views' own maps take to grow.
func TestContributedViewsAllocationsDoNotGrowWithDocumentsTimesEntries(t *testing.T) {
	const n = 4000
	allocs := func(documents int) float64 {
		joined, result := viewFixture(n, documents)
		wanted := make([]int, documents)
		for i := range wanted {
			wanted[i] = i
		}
		return testing.AllocsPerRun(10, func() {
			result.contributedViews(joined, wanted)
		})
	}
	two, eight := allocs(2), allocs(8)
	perAddedDocument := n / 10.0
	assert.Less(t, eight, two+6*perAddedDocument, "2 documents: %v allocations, 8 documents: %v", two, eight)
}

// The warnings reported from what each document contributed come in one
// order on every run, whatever order the maps are ranged in.
func TestContributedWarningsAreDeterministic(t *testing.T) {
	const documents, keys = 6, 6
	later := func(doc int) string {
		var b strings.Builder
		fmt.Fprintf(&b, `openapi: 3.1.0
info:
  title: D%d
  version: "1"
jsonSchemaDialect: https://example.com/d%d
paths:
`, doc, doc)
		for k := range keys {
			fmt.Fprintf(&b, `  /p%d:
    get:
      callbacks:
        c:
          '{$url}':
            $ref: '#/webhooks/w%d'
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema:
                type: string
`, (doc+k)%keys, (doc*k)%keys)
		}
		b.WriteString("webhooks:\n")
		for k := range keys {
			fmt.Fprintf(&b, `  w%d:
    post:
      responses:
        "200":
          description: ok
`, k)
		}
		b.WriteString("components:\n  callbacks:\n")
		for k := range keys {
			fmt.Fprintf(&b, `    cb%d:
      '{$url}':
        $ref: '#/webhooks/w%d'
`, (doc+k)%(keys+2), (doc+2*k)%keys)
		}
		b.WriteString("  schemas:\n")
		for k := range keys {
			fmt.Fprintf(&b, `    S%d:
      type: object
`, (doc+k)%(keys+2))
		}
		return b.String()
	}
	for _, tt := range []struct {
		first string
		// want is in every warning list the case gives.
		want string
	}{{want: "(the first is '#/webhooks/w0') name nothing in the joined document", first: `openapi: 3.0.3
info:
  title: First
  version: "1"
paths: {}
`}, {want: "of doc5.yaml dropped", first: `openapi: 3.1.0
info:
  title: First
  version: "1"
jsonSchemaDialect: https://example.com/first
paths: {}
`}} {
		specs := []string{tt.first}
		for doc := 1; doc < documents; doc++ {
			specs = append(specs, later(doc))
		}
		seen := make(map[string]bool)
		for range 50 {
			result, err := JoinWithOptions(WithParsed(parseDocs(t, specs...)...),
				WithPathStrategy(StrategyAcceptRight), WithComponentStrategy(StrategyAcceptRight),
				WithSchemaStrategy(StrategyRenameRight))
			require.NoError(t, err)
			seen[strings.Join(result.Warnings, "\n")] = true
		}
		require.Len(t, seen, 1)
		for warnings := range seen {
			assert.Contains(t, warnings, tt.want)
		}
	}
}
