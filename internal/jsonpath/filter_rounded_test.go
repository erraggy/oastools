package jsonpath

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A filter reads a RoundedInteger as its float64, and Get returns it as the
// document holds it.
func TestFilterReadsRoundedInteger(t *testing.T) {
	const two53 = 1 << 53
	held := RoundedInteger{Integer: int64(two53 + 1), Rounded: two53}
	document := map[string]any{"items": []any{map[string]any{"v": held}}}
	for _, tc := range []struct {
		condition string
		want      []any
	}{
		{"@.v == 9007199254740992", []any{held}},
		{"@.v == 9007199254740993", []any{held}},
		{"@.v != 9007199254740992", nil},
		{"@.v > 9007199254740992", nil},
		{"@.v <= 9007199254740992", []any{held}},
		{"@.v > 9007199254740991", []any{held}},
		{"@.v == '9007199254740993'", nil},
		{"@.v == null", nil},
	} {
		path, err := Parse("$.items[?(" + tc.condition + ")].v")
		require.NoError(t, err)
		assert.Equal(t, tc.want, path.Get(document), tc.condition)
	}
}
