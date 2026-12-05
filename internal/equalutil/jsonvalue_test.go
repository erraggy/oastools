package equalutil

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestJSONEqual(t *testing.T) {
	negativeZero := math.Copysign(0, -1)
	type name string
	for _, tc := range []struct {
		a, b any
		want bool
	}{
		{7, 7.0, true},
		{negativeZero, 0, true},
		{[]any{negativeZero}, []int{0}, true},
		{map[string]any{"a": 1}, map[name]any{"a": 1.0}, true},
		{name("x"), "x", true},
		{7, 8, false},
		{7, "7", false},
		{[]any{1, 2}, []any{2, 1}, false},
		{math.NaN(), math.NaN(), false},
		{nil, nil, true},
		{nil, 0, false},
	} {
		assert.Equal(t, tc.want, JSONEqual(tc.a, tc.b), "%#v and %#v", tc.a, tc.b)
	}
}
