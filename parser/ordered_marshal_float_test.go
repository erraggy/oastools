package parser

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"

	"github.com/erraggy/oastools/internal/equalutil"
	"github.com/erraggy/oastools/internal/yamlutil"
)

// A number that is no finite one is written as YAML spells it, so that it is
// read back as that number whether or not the writer keeps the node's tag.
func TestValueToNodeWritesInfinityAndNaNAsYAMLSpellsThem(t *testing.T) {
	for want, value := range map[string]float64{
		".inf":  math.Inf(1),
		"-.inf": math.Inf(-1),
		".nan":  math.NaN(),
		"1.5":   1.5,
		"1":     1,
	} {
		node, err := valueToNode(value)
		require.NoError(t, err)
		assert.Equal(t, want, node.Value)
		assert.Equal(t, "!!float", node.Tag)

		written, err := yamlutil.Marshal(node)
		require.NoError(t, err)
		var got any
		require.NoError(t, yaml.Unmarshal(written, &got), "%s", written)
		switch {
		case math.IsNaN(value):
			require.IsType(t, float64(0), got, "%s", written)
			assert.True(t, math.IsNaN(got.(float64)))
		default:
			assert.EqualValues(t, value, got, "%s", written)
		}
	}
}

// A float is read back as the number it is from the text written for it, also
// where its shortest digits would name another integer.
func TestValueToNodeWritesAFloatThatIsReadBackAsItsNumber(t *testing.T) {
	for _, value := range []float64{
		0, 1, -1, 1.5, 1e3, 1e-7, 5e-324,
		1<<53 - 1, 1 << 53, 1<<53 + 2, -(1 << 53),
		1 << 62, 1 << 63, -(1 << 63), 1 << 64,
		1.2345678901234567e17, 1.2345678901234567e19, 1e18, 1e19, 1e21, 1e308, math.MaxFloat64,
	} {
		node, err := valueToNode(value)
		require.NoError(t, err)
		written, err := yamlutil.Marshal(map[string]any{"a": node, "l": []any{node}})
		require.NoError(t, err)
		var got map[string]any
		require.NoError(t, yaml.Unmarshal(written, &got), "%s", written)
		assert.True(t, equalutil.JSONEqual(value, got["a"]), "%v is written as\n%sand read as %T %v", value, written, got["a"], got["a"])
		assert.True(t, equalutil.JSONEqual([]any{value}, got["l"]), "%v in a list", value)
	}

	// Through a parse that keeps the order, and the text it writes.
	result, err := ParseWithOptions(WithBytes([]byte("openapi: 3.0.3\ninfo:\n  title: t\n  version: \"1\"\n  x-big: 9.223372036854775808e+18\n  x-m: 1.2345678901234567e17\n  x-one: 1.0\npaths: {}\n")), WithPreserveOrder(true))
	require.NoError(t, err)
	written, err := result.MarshalOrderedYAML()
	require.NoError(t, err)
	assert.Contains(t, string(written), "x-big: 9.223372036854776e+18\n")
	assert.Contains(t, string(written), "x-m: 1.2345678901234566e+17\n")
	assert.Contains(t, string(written), "x-one: 1\n")
	again, err := ParseWithOptions(WithBytes(written))
	require.NoError(t, err)
	before, after := result.Document.(*OAS3Document).Info.Extra, again.Document.(*OAS3Document).Info.Extra
	for _, key := range []string{"x-big", "x-m", "x-one"} {
		assert.True(t, equalutil.JSONEqual(before[key], after[key]), "%s: %v against %v", key, before[key], after[key])
	}
}
