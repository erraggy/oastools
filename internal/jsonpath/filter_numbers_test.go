package jsonpath

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A filter compares two integers exactly, and rounds both sides when the
// document holds a float64, which an integer may have been rounded to. A number
// equals no string and no bool, and is not ordered against one.
func TestFilterReadsNumbersByValue(t *testing.T) {
	const two53 = 1 << 53
	for _, tc := range []struct {
		op    string
		value any
		want  bool
	}{
		{"==9007199254740993", int64(two53 + 1), true},
		{"==9007199254740993", uint64(two53 + 1), true},
		{"==9007199254740993", float64(two53), true},
		{"!=9007199254740993", float64(two53), false},
		{"!=9007199254740992", int64(two53 + 1), true},
		{"==9007199254740992", int64(two53 + 1), false},
		{"<9007199254740993", float64(two53), false},
		{">9007199254740993", float64(two53), false},
		{"<9007199254740993", int64(two53), true},
		{"<9007199254740993", int64(two53 + 1), false},
		{"<=9007199254740992", int64(two53 + 1), false},
		{">9007199254740992", int64(two53 + 1), true},
		{">=9007199254740993", float64(two53), true},
		{">=9007199254740993", int64(two53), false},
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
		{"<=1", "1", false},
		{">=1", "1", false},
		{"<='1'", 1, false},
		{">='1'", 1, false},
		{"<=1", true, false},
		{"<=1", []any{1}, false},
		{"<='b'", "b", true},
		{">='b'", "b", true},
	} {
		path, err := Parse("$.items[?@.v" + tc.op + "]")
		require.NoError(t, err)
		found := path.Get(map[string]any{"items": []any{map[string]any{"v": tc.value}}})
		assert.Equal(t, tc.want, len(found) == 1, "%#v %s", tc.value, tc.op)
	}
}

// Filtering costs no allocation for each number compared.
func TestFilterOnNumbersAllocatesPerNodeOnly(t *testing.T) {
	const count = 1000
	costOf := func(op string, value any) float64 {
		items := make([]any, count)
		for i := range items {
			items[i] = map[string]any{"v": value}
		}
		path, err := Parse("$.items[?@.v" + op + "]")
		require.NoError(t, err)
		doc := map[string]any{"items": items}
		return testing.AllocsPerRun(5, func() { path.Get(doc) })
	}
	for _, op := range []string{"<5", "==5", ">=5"} {
		assert.Less(t, costOf(op, 7.0), costOf("=='x'", "y")+count/10, op)
	}
}
