package validator

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

func finiteMessages(t *testing.T, spec string, opts ...parser.Option) []string {
	t.Helper()
	parsed, err := parser.ParseWithOptions(append(opts, parser.WithBytes([]byte(spec)))...)
	require.NoError(t, err)
	result, err := ValidateWithOptions(WithParsed(*parsed))
	require.NoError(t, err)
	found := make([]string, 0, len(result.Errors))
	for _, e := range result.Errors {
		found = append(found, e.Path+": "+e.Message)
	}
	return found
}

// JSON has no infinity and no NaN, so a document that holds one is not valid,
// whatever value it stands in (#613).
func TestNumberWithNoJSONFormIsAnError(t *testing.T) {
	const spec = `
openapi: 3.0.3
info: {title: t, version: "1"}
x-limits: [1, [2, .inf], {low: -.inf}]
paths:
  /a:
    get:
      parameters:
        - {name: q, in: query, schema: {type: number}, example: .nan}
      responses:
        "200": {description: ok}
components:
  schemas:
    A: {type: number, maximum: .inf, default: .INF}
    B: {type: number, maximum: 1.5, default: 1e300, example: ".inf"}
    C: {type: integer, multipleOf: 2, maxLength: .inf}
`
	const noForm = " has no JSON form, so a document cannot hold it"
	for name, opts := range map[string][]parser.Option{
		"plain":    nil,
		"resolved": {parser.WithResolveRefs(true)},
	} {
		t.Run(name, func(t *testing.T) {
			found := finiteMessages(t, spec, opts...)
			require.Len(t, found, 6, "the parser reports maxLength, and it is not reported twice")
			assert.Contains(t, found[2], "maxLength")
			assert.Equal(t, []string{
				"components.schemas.A.default: The number .inf" + noForm,
				"components.schemas.A.maximum: The number .inf" + noForm,
				"paths./a.get.parameters[0].example: The number .nan" + noForm,
				"x-limits[1][1]: The number .inf" + noForm,
				"x-limits[2].low: The number -.inf" + noForm,
			}, append(found[:2:2], found[3:]...))
		})
	}
}

// A document built in Go can hold keys that read the same, and neither entry may
// hide the other.
func TestNumberUnderKeysThatReadTheSame(t *testing.T) {
	data := map[string]any{"example": map[any]any{1: math.Inf(1), "1": 0}}
	for range 32 {
		result := &ValidationResult{}
		New().validateNumbersAreFinite(data, result)
		require.Len(t, result.Errors, 1)
		assert.Equal(t, "example.1", result.Errors[0].Path)
	}
}

// A number in a file reached by $ref is reported under the key the file wrote.
func TestNumberInAnExternalFileNamesItsKey(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a.yaml"), []byte("example: {0x1: .inf, \"1\": 0}\n"), 0o600))
	file := filepath.Join(dir, "api.yaml")
	require.NoError(t, os.WriteFile(file, []byte(`
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    A: {$ref: './a.yaml'}
`), 0o600))

	parsed, err := parser.ParseWithOptions(parser.WithFilePath(file), parser.WithResolveRefs(true))
	require.NoError(t, err)
	result, err := ValidateWithOptions(WithParsed(*parsed))
	require.NoError(t, err)
	require.Len(t, result.Errors, 1)
	assert.Equal(t, "components.schemas.A.example.0x1", result.Errors[0].Path)
}

// The result of validating a document with such a number has a JSON form.
func TestNumberErrorCanBeWrittenAsJSON(t *testing.T) {
	for _, number := range []string{".inf", "-.inf", ".nan"} {
		parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(
			"openapi: 3.0.3\ninfo: {title: t, version: \"1\"}\npaths: {}\nx-limit: " + number + "\n")))
		require.NoError(t, err)
		result, err := ValidateWithOptions(WithParsed(*parsed))
		require.NoError(t, err)
		require.Len(t, result.Errors, 1)
		assert.Equal(t, number, result.Errors[0].Value)

		_, err = json.Marshal(result.Errors)
		assert.NoError(t, err, number)
	}
}

func TestFiniteNumbersAreNoError(t *testing.T) {
	assert.Empty(t, finiteMessages(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    A: {type: number, maximum: 1.7976931348623157e308, minimum: -0.0, example: .5}
`))
}

// A value that resolving references put at many places is read once. Here it is
// named twice at each of 60 levels, so reading it at each place would not end.
func TestSharedValueIsSearchedForNumbersOnce(t *testing.T) {
	shared := map[string]any{"maximum": math.Inf(1)}
	for range 60 {
		shared = map[string]any{"a": shared, "b": []any{shared}}
	}
	assert.True(t, (&heldValues{}).anyNonFinite(shared))

	v, result := New(), &ValidationResult{}
	v.errs, v.warns = v.newKeeper(), v.newKeeper()
	v.validateNumbersAreFinite(shared, result)
	require.Len(t, result.Errors, 1)
	assert.Equal(t, strings.Repeat("a.", 60)+"maximum", result.Errors[0].Path)

	for holder := shared; holder != nil; holder, _ = holder["a"].(map[string]any) {
		delete(holder, "maximum")
	}
	assert.False(t, (&heldValues{}).anyNonFinite(shared))
}

// Nearly every document has no such number, so finding that out allocates nothing.
// Empty lists and maps, and lists of lists, are in the document on purpose.
func TestSearchingADocumentForNumbersAllocatesNothing(t *testing.T) {
	data := map[string]any{}
	for i := range 500 {
		data[fmt.Sprint(i)] = map[string]any{
			"maximum": float64(i), "enum": []any{1, "a", nil, []any{}},
			"responses": map[any]any{200: []any{[]any{2.5}, map[string]any{}}},
		}
	}
	v, result := New(), &ValidationResult{}
	assert.Zero(t, testing.AllocsPerRun(10, func() { v.validateNumbersAreFinite(data, result) }))
	assert.Empty(t, result.Errors)
}
