package equalutil

import (
	"encoding/json"
	"errors"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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

// textKey is a map key JSON writes through MarshalText.
type textKey struct {
	text string
	err  error
}

func (k textKey) MarshalText() ([]byte, error) { return []byte(k.text), k.err }

// pointerKey panics if its method is reached through a nil pointer.
type pointerKey struct{ text string }

func (k *pointerKey) MarshalText() ([]byte, error) { return []byte(k.text), nil }

func TestJSONShape(t *testing.T) {
	type named string
	var nilSlice []string
	var nilMap map[string]int
	var nilPointer *int
	var nilAnySlice []any
	var nilAnyMap map[string]any
	for _, tc := range []struct {
		in   any
		want any
	}{
		{nil, nil},
		{7, 7},
		{named("x"), "x"},
		{[]string{"a"}, []any{"a"}},
		{[2]int{1, 2}, []any{1, 2}},
		{map[named]int{"a": 1}, map[string]any{"a": 1}},
		{map[int]string{3: "c"}, map[string]any{"3": "c"}},
		{map[uint]string{4: "d"}, map[string]any{"4": "d"}},
		{map[textKey]int{{text: "t"}: 1}, map[string]any{"t": 1}},
		{map[*pointerKey]int{nil: 1}, map[string]any{"": 1}},
		{nilSlice, nil},
		{nilMap, nil},
		{nilPointer, nil},
		{nilAnySlice, nil},
		{nilAnyMap, nil},
		{[]byte("ab"), []byte("ab")},
		{json.Number("7"), int64(7)},
		{json.Number("18446744073709551615"), uint64(math.MaxUint64)},
		{json.Number("1.5"), 1.5},
		{json.Number("1e400"), json.Number("1e400")},
	} {
		assert.Equal(t, tc.want, JSONShape(tc.in), "%#v", tc.in)
	}

	// A key JSON cannot write leaves the map as it was.
	failing := map[textKey]int{{text: "t", err: errors.New("no")}: 1}
	assert.Equal(t, any(failing), JSONShape(failing))
	unwritable := map[bool]int{true: 1}
	assert.Equal(t, any(unwritable), JSONShape(unwritable))
}

func TestExactNumber(t *testing.T) {
	for _, tc := range []struct {
		in   any
		want string
	}{
		{7, "7"},
		{int8(-3), "-3"},
		{uint64(9007199254740993), "9007199254740993"},
		{int64(math.MinInt64), "-9223372036854775808"},
		{1.5, "1.5"},
	} {
		n := ExactNumber(tc.in)
		require.NotNil(t, n, "%#v", tc.in)
		assert.Equal(t, tc.want, n.Text('f', -1), "%#v", tc.in)
	}
	for _, in := range []any{nil, "7", true, math.NaN(), []any{1}} {
		assert.Nil(t, ExactNumber(in), "%#v", in)
	}
	// A float64 cannot hold 2^53 + 1, so the two are different numbers.
	assert.False(t, JSONEqual(uint64(9007199254740993), float64(9007199254740992)))
	assert.True(t, JSONEqual(uint64(9007199254740992), float64(9007199254740992)))
}

// TestAppendJSONKeyAgreesWithJSONEqual pins that two values share a key exactly
// when they are equal.
func TestAppendJSONKeyAgreesWithJSONEqual(t *testing.T) {
	type named string
	values := []any{
		nil, true, false, 0, math.Copysign(0, -1), 7, 7.0, 7.5, "7", "", named("7"),
		uint64(9007199254740993), float64(9007199254740992), math.Inf(1), math.Inf(-1),
		[]any{}, []any{1, 2}, []any{2, 1}, []int{1, 2}, []any{"1,2"},
		map[string]any{}, map[string]any{"a": 1, "b": 2}, map[named]float64{"b": 2, "a": 1},
		[]byte("ab"), []byte("ba"),
	}
	keyOf := func(v any) string {
		key, ok := AppendJSONKey(nil, v)
		require.True(t, ok, "%#v", v)
		return string(key)
	}
	for _, a := range values {
		for _, b := range values {
			assert.Equal(t, JSONEqual(a, b), keyOf(a) == keyOf(b), "%#v and %#v", a, b)
		}
	}
	key, ok := AppendJSONKey([]byte("x"), 7)
	require.True(t, ok)
	assert.Equal(t, "x"+keyOf(7), string(key), "the key is appended")

	// A shape whose printed form can hide a difference, or show one that is
	// not there, has no key at any depth.
	type pair struct{ A, B string }
	one := 1
	for _, v := range []any{pair{"a b", "c"}, &one, []any{1, pair{}}, map[string]any{"a": &one}, 1i} {
		_, ok := AppendJSONKey(nil, v)
		assert.False(t, ok, "%#v", v)
	}
}

// equalNumbers gives the answer comparing ExactNumber values gives, for every
// pair of numbers of every Go type JSONEqual reads, at the edges of each range.
func TestEqualNumbersAgreesWithExactNumber(t *testing.T) {
	type named int
	values := []any{
		nil, "1", true, math.NaN(), float32(math.NaN()),
		0, 1, -1, named(1), int8(-128), int16(1), int32(-1), int64(math.MaxInt64), int64(math.MinInt64),
		uint(1), uint8(255), uint16(1), uint32(0), uint64(math.MaxUint64), uint64(1 << 63), uint64(1<<63 - 1),
		uintptr(1), 0.0, math.Copysign(0, -1), 1.0, -1.0, 0.5, -0.5, float32(0.1), 0.1, float32(1), float32(-0.5),
		255.0, -128.0, math.Inf(1), math.Inf(-1), float32(math.Inf(1)),
		float64(1 << 63), -float64(1 << 63), float64(1 << 64), math.Nextafter(float64(1<<63), 0),
		math.Nextafter(float64(1<<64), 0), float64(9007199254740992), uint64(9007199254740993), int64(9007199254740993),
		math.MaxFloat64, -math.MaxFloat64, math.SmallestNonzeroFloat64,
	}
	for _, a := range values {
		for _, b := range values {
			x, y := ExactNumber(a), ExactNumber(b)
			equal, numbers := equalNumbers(a, b)
			assert.Equal(t, x != nil && y != nil, numbers, "%#v and %#v", a, b)
			if numbers {
				assert.Equal(t, x.Cmp(y) == 0, equal, "%#v and %#v", a, b)
			}
		}
	}
}

// Comparing two numbers allocates nothing, whatever their Go types.
func TestJSONEqualNumbersDoNotAllocate(t *testing.T) {
	for _, pair := range [][2]any{
		{7, 7.0}, {uint64(7), int8(7)}, {0.5, 0.5}, {int64(-1), uint64(1)}, {1.5, 2},
	} {
		a, b := pair[0], pair[1]
		allocs := testing.AllocsPerRun(100, func() { JSONEqual(a, b) })
		assert.Zero(t, allocs, "%#v and %#v", a, b)
	}
}
