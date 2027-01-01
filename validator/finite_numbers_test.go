package validator

import (
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/internal/docpath"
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
	assert.True(t, heldValues{}.anyNonFinite(shared))

	v, result := New(), &ValidationResult{}
	v.errs, v.warns = v.newKeeper(), v.newKeeper()
	v.reportNonFinite(shared, docpath.Route{}, heldValues{}, result)
	require.Len(t, result.Errors, 1)
	assert.Equal(t, strings.Repeat("a.", 60)+"maximum", result.Errors[0].Path)

	for holder := shared; holder != nil; holder, _ = holder["a"].(map[string]any) {
		delete(holder, "maximum")
	}
	assert.False(t, heldValues{}.anyNonFinite(shared))
}
