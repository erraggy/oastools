package jsonpath

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A filter compares numbers by value whatever Go types hold them, without
// rounding, and a number equals no string and no bool.
func TestFilterReadsNumbersByValue(t *testing.T) {
	const two53 = 1 << 53
	for _, tc := range []struct {
		op    string
		value any
		want  bool
	}{
		{"==9007199254740993", int64(two53 + 1), true},
		{"==9007199254740993", uint64(two53 + 1), true},
		{"==9007199254740993", float64(two53), false},
		{"!=9007199254740993", float64(two53), true},
		{"==9007199254740992", int64(two53 + 1), false},
		{"<9007199254740993", float64(two53), true},
		{"<=9007199254740992", int64(two53 + 1), false},
		{">9007199254740992", int64(two53 + 1), true},
		{">=9007199254740993", float64(two53), false},
		{">=9007199254740992", float64(two53), true},
		{"==1000000", 1000000.0, true},
		{"==1000000.0", 1000000, true},
		{"==1", "1", false},
		{"=='1'", 1, false},
		{"==1", true, false},
		{"<'b'", "a", true},
		{"<'b'", "c", false},
		{"<'b'", 1, false},
		{"<2", "1", false},
		{"==1", []any{1}, false},
	} {
		path, err := Parse("$.items[?@.v" + tc.op + "]")
		require.NoError(t, err)
		found := path.Get(map[string]any{"items": []any{map[string]any{"v": tc.value}}})
		assert.Equal(t, tc.want, len(found) == 1, "%#v %s", tc.value, tc.op)
	}
}
