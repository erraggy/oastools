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

	view := result.contributed(joined, 0)
	assert.Equal(t, []string{"/a"}, maputil.SortedKeys(view.Paths))
	assert.Equal(t, []string{"hook"}, maputil.SortedKeys(view.Webhooks))
	require.NotNil(t, view.Components)
	carried := reflect.ValueOf(view.Components).Elem()
	for _, name := range maps {
		assert.Equal(t, 1, carried.FieldByName(name).Len(), "components field %s", name)
	}

	other := result.contributed(joined, 1)
	assert.Equal(t, []string{"/b"}, maputil.SortedKeys(other.Paths))
	assert.Empty(t, other.Webhooks)
	if other.Components != nil {
		carried := reflect.ValueOf(other.Components).Elem()
		for _, name := range maps {
			assert.Zero(t, carried.FieldByName(name).Len(), "components field %s", name)
		}
	}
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
