package walkcollect

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
	"github.com/erraggy/oastools/walker"
)

// Every list is the one the walker's collector gives, a schema with the same
// path and the rest without one.
func TestListsAreTheOnesTheWalkerCollects(t *testing.T) {
	found := map[string]int{}
	require.NoError(t, filepath.WalkDir("../../testdata", func(file string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		if ext := filepath.Ext(file); ext != ".yaml" && ext != ".json" {
			return nil
		}
		result, err := parser.ParseWithOptions(parser.WithFilePath(file))
		if err == nil && result.Document != nil { // else not an OpenAPI document
			compareLists(t, file, result, found)
		}
		return nil
	}))
	for _, kind := range []string{"schemas", "operations", "parameters", "responses", "schemes"} {
		assert.Positive(t, found[kind], kind)
	}
}

// compareLists holds every list of one document to the walker's, and counts
// what they hold in found.
func compareLists(t *testing.T, file string, result *parser.ParseResult, found map[string]int) {
	t.Helper()
	schemas, err := walker.CollectSchemas(result)
	require.NoError(t, err, file)
	gotSchemas, err := Schemas(result)
	require.NoError(t, err, file)
	require.Len(t, gotSchemas, len(schemas.All), file)
	for i, want := range schemas.All {
		got := gotSchemas[i]
		require.Same(t, want.Schema, got.Schema, file)
		require.Equal(t, *want, walker.SchemaInfo{Schema: got.Schema, Name: got.Name, JSONPath: got.Path.String(), IsComponent: got.IsComponent}, file)
	}
	found["schemas"] += len(gotSchemas)

	operations, err := walker.CollectOperations(result)
	require.NoError(t, err, file)
	gotOperations, err := Operations(result)
	require.NoError(t, err, file)
	require.Len(t, gotOperations, len(operations.All), file)
	for i, want := range operations.All {
		want.JSONPath = ""
		require.Equal(t, want, gotOperations[i], file)
	}
	found["operations"] += len(gotOperations)

	parameters, err := walker.CollectParameters(result)
	require.NoError(t, err, file)
	gotParameters, err := Parameters(result)
	require.NoError(t, err, file)
	require.Len(t, gotParameters, len(parameters.All), file)
	for i, want := range parameters.All {
		want.JSONPath = ""
		require.Equal(t, want, gotParameters[i], file)
	}
	found["parameters"] += len(gotParameters)

	responses, err := walker.CollectResponses(result)
	require.NoError(t, err, file)
	gotResponses, err := Responses(result)
	require.NoError(t, err, file)
	require.Len(t, gotResponses, len(responses.All), file)
	for i, want := range responses.All {
		want.JSONPath = ""
		require.Equal(t, want, gotResponses[i], file)
	}
	found["responses"] += len(gotResponses)

	schemes, err := walker.CollectSecuritySchemes(result)
	require.NoError(t, err, file)
	gotSchemes, err := SecuritySchemes(result)
	require.NoError(t, err, file)
	require.Len(t, gotSchemes, len(schemes.All), file)
	for i, want := range schemes.All {
		want.JSONPath = ""
		require.Equal(t, want, gotSchemes[i], file)
	}
	found["schemes"] += len(gotSchemes)
}

func TestALongPathIsNotWrittenForEveryItem(t *testing.T) {
	const length, items = 100_000, 500
	repeat := func(item string) string {
		return "[" + strings.TrimSuffix(strings.Repeat(item+",", items), ",") + "]"
	}
	var operations, responses strings.Builder
	for i := range items {
		fmt.Fprintf(&operations, "M%d: {responses: {'200': {description: d}}}, ", i)
		fmt.Fprintf(&responses, "        c%d: {description: d}\n", i)
	}
	result, err := parser.ParseWithOptions(parser.WithBytes([]byte(`openapi: 3.2.0
info: {title: t, version: '1'}
paths:
  /` + strings.Repeat("a", length) + `:
    additionalOperations: {` + operations.String() + `}
    get:
      parameters: ` + repeat("{name: q, in: query}") + `
      responses:
        '200': {description: d, content: {a: {schema: {anyOf: ` + repeat("{type: string}") + `}}}}
` + responses.String())))
	require.NoError(t, err)

	collect := map[string]func() int{
		"schemas":    func() int { all, err := Schemas(result); require.NoError(t, err); return len(all) },
		"operations": func() int { all, err := Operations(result); require.NoError(t, err); return len(all) },
		"responses":  func() int { all, err := Responses(result); require.NoError(t, err); return len(all) },
		"parameters": func() int { all, err := Parameters(result); require.NoError(t, err); return len(all) },
	}
	for name, f := range collect {
		t.Run(name, func(t *testing.T) {
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			n := f()
			runtime.ReadMemStats(&after)
			assert.GreaterOrEqual(t, n, items)
			// The text of the paths alone would be 50 MB.
			assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(1_000_000))
		})
	}
}

func TestNoDocument(t *testing.T) {
	_, err := Schemas(nil)
	assert.EqualError(t, err, "walker: nil ParseResult")
}

// Each text gets its own answer, worked out the first time it is asked for.
func TestOncePerText(t *testing.T) {
	var asked []string
	match := OncePerText(func(text string) bool {
		asked = append(asked, text)
		return strings.HasPrefix(text, "/a")
	})
	for range 3 {
		assert.True(t, match("/a"))
		assert.False(t, match(""))
		assert.False(t, match("/b"))
		assert.True(t, match("/a/b"))
	}
	assert.Equal(t, []string{"/a", "", "/b", "/a/b"}, asked)
}
