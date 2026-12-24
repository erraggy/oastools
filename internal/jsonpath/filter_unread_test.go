package jsonpath

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A json.Number that spells no number equalutil reads cannot be compared with
// a number, so no operator selects the entry that holds it, and != does not
// either.
func TestFilterSelectsNoEntryItCannotCompare(t *testing.T) {
	for _, held := range []string{"1.00000000000000000001", "1e400", "abc"} {
		for _, expr := range []string{
			"$.items[?@.n == 1]", "$.items[?@.n != 1]", "$.items[?@.n != 2]",
			"$.items[?@.n != 1.00000000000000000001]",
			"$.items[?@.n < 5]", "$.items[?@.n <= 5]", "$.items[?@.n > 0]", "$.items[?@.n >= 0]",
		} {
			path, err := Parse(expr)
			require.NoError(t, err)
			doc := map[string]any{"items": []any{map[string]any{"n": json.Number(held)}}}
			assert.Empty(t, path.Get(doc), "%s with %s", expr, held)
		}
	}

	// It is still not a string, a boolean or null, which needs no reading.
	for _, held := range []string{"1.00000000000000000001", "1e400"} {
		doc := map[string]any{"items": []any{map[string]any{"n": json.Number(held)}}}
		for expr, want := range map[string]int{
			"$.items[?@.n != 'x']": 1, "$.items[?@.n == 'x']": 0, "$.items[?@.n < 'x']": 0,
			"$.items[?@.n != true]": 1, "$.items[?@.n == true]": 0,
			"$.items[?@.n != null]": 1, "$.items[?@.n == null]": 0,
		} {
			path, err := Parse(expr)
			require.NoError(t, err)
			assert.Len(t, path.Get(doc), want, "%s with %s", expr, held)
		}
	}

	// One with a reading is compared as the number it spells.
	doc := map[string]any{"items": []any{map[string]any{"n": json.Number("1.50")}}}
	for expr, want := range map[string]int{
		"$.items[?@.n == 1.5]": 1, "$.items[?@.n != 1.5]": 0, "$.items[?@.n != 1]": 1, "$.items[?@.n < 5]": 1,
	} {
		path, err := Parse(expr)
		require.NoError(t, err)
		assert.Len(t, path.Get(doc), want, expr)
	}
}
