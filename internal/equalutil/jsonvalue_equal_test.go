package equalutil

import (
	"encoding/json"
	"math"
	"math/rand/v2"
	"os"
	"os/exec"
	"runtime/debug"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const two53 = 1 << 53

func TestJSONEqualReadsNumbersByValue(t *testing.T) {
	for _, tc := range []struct {
		name string
		a, b any
		want bool
	}{
		{"2^53+1 and the float64 it rounds to", int64(two53 + 1), float64(two53), false},
		{"largest uint64 and the float64 it rounds to", uint64(math.MaxUint64), float64(1 << 64), false},
		{"2^63 as uint64 and float64", uint64(1 << 63), float64(1 << 63), true},
		{"a number and a string", 1, "1", false},
		{"a number and a bool", 1, true, false},
		{"nested in lists and maps", map[string]any{"a": []any{1, map[string]any{"b": 2}}}, map[string]any{"a": []any{1.0, map[string]any{"b": uint64(2)}}}, true},
		{"nested and different", map[string]any{"a": []any{1, map[string]any{"b": 2}}}, map[string]any{"a": []any{1.0, map[string]any{"b": 2.5}}}, false},
		{"another key", map[string]any{"a": nil}, map[string]any{"b": nil}, false},
		{"a map JSON has no object for", map[any]any{true: 1, "a": []any{2}}, map[any]any{true: 1.0, "a": []any{2.0}}, true},
		{"such a map with another value", map[any]any{true: 1}, map[any]any{true: 1.5}, false},
		{"such a map with another key", map[any]any{true: 1}, map[any]any{false: 1}, false},
		{"such a map with more keys", map[any]any{true: 1}, map[any]any{true: 1, false: 1}, false},
		{"such a map of another type", map[any]any{true: 1}, map[bool]any{true: 1}, false},
		{"json.Number and int", json.Number("7"), 7, true},
		{"json.Number and float64", json.Number("1.5"), 1.5, true},
		{"json.Number with an exponent", json.Number("1e3"), 1000, true},
		{"json.Number past 2^53", json.Number("9007199254740993"), uint64(two53 + 1), true},
		{"json.Number past 2^53 and the float64 it rounds to", json.Number("9007199254740993"), float64(two53), false},
		{"json.Number past -2^53", json.Number("-9007199254740993"), int64(-two53 - 1), true},
		{"json.Number of the largest uint64", json.Number("18446744073709551615"), uint64(math.MaxUint64), true},
		{"json.Number and its spelling", json.Number("7"), "7", false},
		{"json.Number past the range of a float64 twice", json.Number("1e400"), json.Number("1e400"), true},
		{"json.Number past the range of a float64 and infinity", json.Number("1e400"), math.Inf(1), false},
		{"json.Number past the range of a float64 and its spelling", json.Number("1e400"), "1e400", false},
		{"text JSON has no number for", json.Number("+7"), 7, false},
		{"text that spells infinity in Go", json.Number("inf"), math.Inf(1), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, JSONEqual(tc.a, tc.b))
			assert.Equal(t, tc.want, JSONEqual(tc.b, tc.a), "the other way round")
			assert.Equal(t, tc.want, JSONEqualNilAsEmpty(tc.a, tc.b), "nil as empty")
			assert.Equal(t, tc.want, JSONEqualSlices([]any{tc.a}, []any{tc.b}), "in slices")
		})
	}
}

func TestJSONEqualNil(t *testing.T) {
	var nilSlice []any
	var nilMap map[string]any
	for _, tc := range []struct {
		name             string
		a, b             any
		equal, asIfEmpty bool
	}{
		{"nil and empty slice", nilSlice, []any{}, false, true},
		{"nil and empty map", nilMap, map[string]any{}, false, true},
		{"nested nil and empty slice", map[string]any{"a": nilSlice}, map[string]any{"a": []any{}}, false, true},
		{"nested nil and empty map", []any{nilMap}, []any{map[string]any{}}, false, true},
		{"nil slice and null", nilSlice, nil, true, false},
		{"nil map and null", nilMap, nil, true, false},
		{"nil slice and nil map", nilSlice, nilMap, true, false},
		{"empty slice and empty map", []any{}, map[string]any{}, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.equal, JSONEqual(tc.a, tc.b))
			assert.Equal(t, tc.asIfEmpty, JSONEqualNilAsEmpty(tc.a, tc.b))
		})
	}
	assert.False(t, JSONEqualSlices(nil, []any{}))
	assert.False(t, JSONEqualSlices([]any{}, nil))
	assert.True(t, JSONEqualSlices(nil, nil))
	assert.True(t, JSONEqualSlices([]any{}, []any{}))
	assert.False(t, JSONEqualSlices([]any{1}, []any{1, 2}))
}

// A container holding NaN equals itself and no other, as under reflect.DeepEqual.
func TestJSONEqualNaNInOneContainer(t *testing.T) {
	list, object := []any{math.NaN()}, map[string]any{"a": math.NaN()}
	assert.True(t, JSONEqual(list, list))
	assert.True(t, JSONEqualSlices(list, list))
	assert.True(t, JSONEqual(object, object))
	assert.False(t, JSONEqual(list, []any{math.NaN()}))
	assert.False(t, JSONEqualSlices(list, []any{math.NaN()}))
	assert.False(t, JSONEqual(object, map[string]any{"a": math.NaN()}))
	two := []any{1, 2}
	assert.False(t, JSONEqual(two, two[:1]), "a shorter slice of the same array")
}

// nested returns leaf inside depth lists, objects and typed lists in turn.
func nested(depth int, leaf any) any {
	v := leaf
	for i := range depth {
		switch i % 3 {
		case 0:
			v = []any{v}
		case 1:
			v = map[string]any{"a": v}
		default:
			v = []map[string]any{{"b": v}}
		}
	}
	return v
}

// Below maxPlainDepth a pair is known by its length too: here the first element
// of each array is equal and the second is not.
func TestJSONEqualTellsSlicesOfOneArrayApart(t *testing.T) {
	left, right := []any{1, 2}, []any{1.0, 3.0}
	pair := func(a, b []any) any { return nested(maxPlainDepth+1, []any{a, b}) }
	assert.True(t, JSONEqual(pair(left[:1], left[:1]), pair(right[:1], right[:1])))
	assert.False(t, JSONEqual(pair(left[:1], left), pair(right[:1], right)))
}

// A json.Number is read as a float64 only when that leaves a fraction a fraction:
// one that rounding would make whole is no number these functions can hold.
func TestJSONNumberThatRoundsToAWholeNumberIsNotThatNumber(t *testing.T) {
	for _, text := range []string{
		"1.00000000000000000001",
		"0.99999999999999999999",
		"9007199254740993.5",
		"-9007199254740993.5",
		"1e-400",
		"-1e-400",
		"1e-99999999999999999999",
		"100000000000000000000.5",
		"10000000000000000000000000000000000001e-37",
	} {
		n := json.Number(text)
		assert.Nil(t, ExactNumber(n), text)
		assert.Equal(t, n, JSONShape(n), text)
		for _, other := range []any{0, 1, 1.0, 0.0, float64(two53 + 2), -float64(two53 + 2), 1e20} {
			assert.False(t, JSONEqual(n, other), "%s and %v", text, other)
		}
		assert.True(t, JSONEqual(n, json.Number(text)), text)
		_, ok := CompareNumbers(n, 1)
		assert.False(t, ok, text)
		assert.Equal(t, text, Text(n))
	}
}

// aliased is a map key that prints as something other than its own text.
type aliased string

func (aliased) String() string { return "alias" }

// sameText is a map key that every value of writes as one text.
type sameText struct{ N int }

func (sameText) MarshalText() ([]byte, error) { return []byte("same"), nil }

// panics is a map key that cannot be written.
type panics struct{}

func (panics) MarshalText() ([]byte, error) { panic("no text") }

// UnreadNumber finds one at any depth of the plain containers, the same one on
// every run, and ends on a value that reaches itself.
func TestUnreadNumber(t *testing.T) {
	_, _, found := UnreadNumber(map[string]any{"a": []any{json.Number("1"), json.Number("1.5"), 2.5, "1e400", nil}})
	assert.False(t, found)
	plain := func(leaf any) any {
		for range maxPlainDepth + 50 {
			leaf = []any{map[string]any{"a": leaf}}
		}
		return leaf
	}
	_, _, found = UnreadNumber(plain(json.Number("0.5")))
	assert.False(t, found)

	v := map[string]any{"z": json.Number("1e400"), "m": []any{0, map[string]any{"k": json.Number("x")}}, "y": json.Number("1e-400")}
	for range 50 {
		n, at, found := UnreadNumber(v)
		require.True(t, found)
		assert.Equal(t, json.Number("x"), n)
		assert.Equal(t, []any{"m", 1, "k"}, at)
	}
	n, at, found := UnreadNumber(json.Number("+1"))
	assert.True(t, found)
	assert.Equal(t, json.Number("+1"), n)
	assert.Empty(t, at)

	loop := []any{nil, json.Number("1e400")}
	loop[0] = loop
	n, _, found = UnreadNumber(plain(loop))
	assert.True(t, found)
	assert.Equal(t, json.Number("1e400"), n)

	decoded := map[string]any{"a": []any{1, 1.5, "x", nil, true, map[string]any{"b": 1}}, "c": make([]any, 1000), "d": make([]string, 1000)}
	assert.Zero(t, testing.AllocsPerRun(100, func() { _, _, _ = UnreadNumber(decoded) }), "a value holding no json.Number is walked in place")

	closed := []any{nil}
	closed[0] = closed
	_, _, found = UnreadNumber(closed)
	assert.False(t, found)

	// Two ways round, and one value shared 2^200 times over, are walked once.
	twice := []any{nil, nil, map[string]any{"a": nil}}
	twice[0], twice[1] = twice, twice
	twice[2].(map[string]any)["a"] = twice
	_, _, found = UnreadNumber(twice)
	assert.False(t, found)
	var shared any = json.Number("1e400")
	for range 200 {
		shared = []any{1, shared, shared}
	}
	n, at, found = UnreadNumber(shared)
	assert.True(t, found)
	assert.Equal(t, json.Number("1e400"), n)
	assert.Len(t, at, 200)

	// The path does not go round a value that reaches itself.
	round := map[string]any{"z": json.Number("1e400")}
	round["a"] = round
	n, at, found = UnreadNumber(round)
	assert.True(t, found)
	assert.Equal(t, json.Number("1e400"), n)
	assert.Equal(t, []any{"z"}, at)

	// A key that equals nothing, NaN, still leads to its value, and keys of two
	// types that print alike are taken in one order.
	_, _, found = UnreadNumber(map[any]any{math.NaN(): 1, nil: 2})
	assert.False(t, found)
	_, _, found = UnreadNumber(map[float64]any{math.NaN(): json.Number("1e400")})
	assert.True(t, found)
	for range 50 {
		n, at, found = UnreadNumber(map[any]any{1: json.Number("int"), "1": json.Number("string"), nil: 0})
		require.True(t, found)
		assert.Equal(t, json.Number("int"), n)
		assert.Equal(t, []any{"1"}, at)
	}

	// What is no slice, array or map is not looked into, and a map of another
	// type with nothing to find is passed on the way to one that has.
	_, _, found = UnreadNumber(struct{ N json.Number }{"1e400"})
	assert.False(t, found)
	n, at, found = UnreadNumber([]any{map[string]json.Number{"a": "1"}, map[string]any{"b": 1}, struct{}{}, json.Number("1e400")})
	assert.True(t, found)
	assert.Equal(t, json.Number("1e400"), n)
	assert.Equal(t, []any{3}, at)

	// A key is named as JSON writes it, which is not always as fmt prints it.
	_, at, found = UnreadNumber(map[aliased]any{"actual": json.Number("1e400")})
	assert.True(t, found)
	assert.Equal(t, []any{"actual"}, at)
	_, at, _ = UnreadNumber(map[any]any{nil: json.Number("1e400")})
	assert.Equal(t, []any{"<nil>"}, at)

	// Two keys written alike are told apart by how they print, and a key whose
	// MarshalText panics is named as it prints.
	for range 50 {
		n, _, found = UnreadNumber(map[sameText]any{{2}: json.Number("1e401"), {1}: json.Number("1e400")})
		require.True(t, found)
		assert.Equal(t, json.Number("1e400"), n)
	}
	_, at, found = UnreadNumber(map[panics]any{{}: json.Number("1e400")})
	assert.True(t, found)
	assert.Equal(t, []any{"{}"}, at)

	// Containers of other types are walked too, a map's keys in sorted order.
	typed := map[string][]json.Number{"b": {"1", "1e-400"}, "a": {"1", "2"}, "c": {"x"}}
	for range 50 {
		n, at, found = UnreadNumber([1]any{typed})
		require.True(t, found)
		assert.Equal(t, json.Number("1e-400"), n)
		assert.Equal(t, []any{0, "b", 1}, at)
	}
}

// strconv gives up counting an exponent at 10000 and misreads a long run of
// zeros beside a large one, so the digits and their place are read here: the
// zeros change nothing, and none are built to the length of an exponent.
func TestJSONNumberWithZerosAndALargeExponent(t *testing.T) {
	zeros := strings.Repeat("0", 9980)
	for _, text := range []string{
		"0." + zeros + "1e100000000",
		"1" + zeros + "e-100000",
		"1e10000",
		"1e-10000",
		"5e99999999999999999999",
		"5e-99999999999999999999",
		"1e1073741824",
	} {
		assert.Nil(t, ExactNumber(json.Number(text)), text[:7])
	}
	// A zero is held to the grammar like any other number.
	for _, text := range []string{"0e5 ", "0e5\n", "-0.0E1 ", " 0", "0 ", "", "-", "00", "0e", "0.", "null", "true", `"0"`, "[0]"} {
		assert.False(t, IsJSONNumber(text), "%q", text)
		assert.Nil(t, ExactNumber(json.Number(text)), "%q", text)
	}
	for _, text := range []string{"0e10000", "0.000e-10000", "-0e99999999999999999999", "0E-99999999999999999999", "-0.0"} {
		assert.True(t, JSONEqual(json.Number(text), 0), text)
	}
	assert.True(t, JSONEqual(json.Number("0."+zeros+"1e9985"), 10000))
	assert.True(t, JSONEqual(json.Number("1"+zeros+"e-10000"), 1e-20))
	assert.True(t, JSONEqual(json.Number("9007199254740993"+zeros+"e-9980"), uint64(two53+1)))
	assert.True(t, JSONEqual(json.Number("0."+zeros+"9007199254740993e9996"), uint64(two53+1)))
	assert.True(t, JSONEqual(json.Number("0."+strings.Repeat("0", 100000)+"9007199254740993e100016"), uint64(two53+1)))
	assert.True(t, JSONEqual(json.Number("0."+zeros+"15e9981"), 1.5))
}

// A whole number is the integer it names in any spelling, where 64 bits hold it.
func TestJSONNumberWholeSpellingsAreOneInteger(t *testing.T) {
	for _, tt := range []struct {
		text string
		want any
	}{
		{"9007199254740993.0", uint64(two53 + 1)},
		{"9007199254740993.000", int64(two53 + 1)},
		{"-9007199254740993.0", int64(-two53 - 1)},
		{"9007199254740993e0", uint64(two53 + 1)},
		{"900719925474099.3e1", uint64(two53 + 1)},
		{"90071992547409930E-1", uint64(two53 + 1)},
		{"0.9007199254740993e16", uint64(two53 + 1)},
		{"18446744073709551615.0", uint64(math.MaxUint64)},
		{"1.8446744073709551615e19", uint64(math.MaxUint64)},
		{"-9223372036854775808.0", int64(math.MinInt64)},
		{"1e18", int64(1000000000000000000)},
		{"1e19", uint64(10000000000000000000)},
	} {
		n := json.Number(tt.text)
		assert.True(t, JSONEqual(n, tt.want), "%s and %v", tt.text, tt.want)
		assert.False(t, JSONEqual(n, float64(two53)), tt.text)
		key, ok := AppendJSONKey(nil, n)
		require.True(t, ok)
		want, ok := AppendJSONKey(nil, tt.want)
		require.True(t, ok)
		assert.Equal(t, string(want), string(key), tt.text)
	}
	assert.True(t, JSONEqual(json.Number("9007199254740993.0"), json.Number("9007199254740993")))
	assert.False(t, JSONEqual(json.Number("9007199254740993.0"), json.Number("9007199254740992")))
	// Past 64 bits it is the nearest float64, as in plain digits.
	assert.True(t, JSONEqual(json.Number("18446744073709551617.0"), json.Number("18446744073709551617")))
	assert.True(t, JSONEqual(json.Number("1e30"), 1e30))
}

// Rounding that leaves a fraction a fraction, or a whole number whole, is the
// reading every JSON decoder gives, so the number is still read.
func TestJSONNumberReadAsTheNearestFloat(t *testing.T) {
	for _, tt := range []struct {
		text string
		want any
	}{
		{"0.1", 0.1},
		{"0.10000000000000001", 0.1},
		{"0.30000000000000000001", 0.3},
		{"1.10", 1.1},
		{"1.0", 1},
		{"1.000", 1.0},
		{"10e-1", 1},
		{"1.5e1", 15},
		{"0.0", 0},
		{"-0.0", 0},
		{"0e-99999999999999999999", 0},
		{"0.000e5", 0},
		{"1e2", 100},
		{"1E+2", 100},
		{"12345678901234567890123", 1.2345678901234568e22},
		{"18446744073709551616", 18446744073709551616.0},
		{"1.8446744073709551616e19", 18446744073709551616.0},
		{"1e-300", 1e-300},
	} {
		assert.True(t, JSONEqual(json.Number(tt.text), tt.want), "%s and %v", tt.text, tt.want)
	}
}

// A value of a named type is the plain value JSON writes for it.
func TestJSONEqualReadsNamedTypes(t *testing.T) {
	type (
		text    string
		flag    bool
		count   uint
		ratio   float64
		ratio32 float32
	)
	for _, pair := range [][2]any{
		{text("a"), "a"},
		{flag(true), true},
		{count(3), 3},
		{ratio(1.5), 1.5},
		{ratio32(1.5), 1.5},
	} {
		assert.True(t, JSONEqual(pair[0], pair[1]), "%#v and %#v", pair[0], pair[1])
		named, ok := AppendJSONKey(nil, pair[0])
		require.True(t, ok)
		plain, ok := AppendJSONKey(nil, pair[1])
		require.True(t, ok)
		assert.Equal(t, string(plain), string(named), "%#v", pair[0])
	}
	assert.False(t, JSONEqual(text("1"), 1))
	assert.False(t, JSONEqual(flag(false), 0))

	type level int8
	assert.Equal(t, int64(-3), JSONShape(level(-3)))
	assert.Equal(t, uint64(3), JSONShape(count(3)))
	assert.Equal(t, 1.5, JSONShape(ratio(1.5)))
	assert.Equal(t, float32(1.5), JSONShape(ratio32(1.5)))
}

// Two containers at one address with one length are one container only when
// they have one type: a slice of arrays starts where its first array does.
func TestJSONEqualTellsContainersOfTwoTypesAtOneAddressApart(t *testing.T) {
	outer := [][1]any{{1}}
	inner := outer[0][:]
	assert.False(t, JSONEqual(outer, inner), "[[1]] and [1]")
	assert.False(t, JSONEqual(inner, outer), "[1] and [[1]]")
	assert.True(t, JSONEqual(outer, [][1]any{{1.0}}))

	// Elements of no size share one address.
	assert.False(t, JSONEqual([]struct{}{{}, {}}, [][0]int{{}, {}}), "[{},{}] and [[],[]]")

	// A pair met before is known by its types too: past maxPlainDepth the equal
	// pair x and y is recorded, and x[0][:] against y, at the same addresses, is
	// [1] against [[1]].
	x, y := [][1]any{{1}}, [][1]any{{1.0}}
	left := nested(maxPlainDepth+1, []any{x, x[0][:]})
	right := nested(maxPlainDepth+1, []any{y, y})
	assert.False(t, JSONEqual(left, right))
}

// The JSON decoder reads a value up to 10,000 levels deep. Such a value has a
// key, and one that differs only at the bottom has another.
func TestDeepValuesHaveKeys(t *testing.T) {
	for _, depth := range []int{6, maxPlainDepth - 1, maxPlainDepth, maxPlainDepth + 1, 2*maxPlainDepth + 1, 10_000} {
		key := func(leaf any) string {
			out, ok := AppendJSONKey(nil, nested(depth, leaf))
			require.True(t, ok, "%d levels", depth)
			return string(out)
		}
		assert.Equal(t, key(1), key(1.0))
		assert.NotEqual(t, key(1), key(2))
		assert.True(t, JSONEqual(nested(depth, 1), nested(depth, 1.0)))
		assert.False(t, JSONEqual(nested(depth, 1), nested(depth, 2)))
	}
}

// An array is held by value, so one far down is not a value that reaches itself.
func TestDeepArraysHaveKeys(t *testing.T) {
	arrays := func(leaf any) any {
		v := leaf
		for range 2*maxPlainDepth + 1 {
			v = [1]any{v}
		}
		return v
	}
	key := func(leaf any) string {
		out, ok := AppendJSONKey(nil, arrays(leaf))
		require.True(t, ok)
		return string(out)
	}
	assert.Equal(t, key(1), key(1.0))
	assert.NotEqual(t, key(1), key(2))
	assert.True(t, JSONEqual(arrays(1), arrays(1.0)))
	assert.False(t, JSONEqual(arrays(1), arrays(2)))
}

// One container met twice side by side, or an equal one further down, is not a
// value that reaches itself.
func TestSharedContainerHasAKey(t *testing.T) {
	shared := map[string]any{"a": 1}
	var v any = []any{shared, shared}
	for range 3 * maxPlainDepth {
		v = []any{shared, v}
	}
	_, ok := AppendJSONKey(nil, v)
	assert.True(t, ok)

	// Nor is a shorter slice of the array that holds it.
	array := []any{1, nil}
	array[1] = array[:1]
	v = array
	for depth := range maxPlainDepth + 3 {
		_, ok := AppendJSONKey(nil, v)
		assert.True(t, ok, "%d levels", depth)
		v = []any{v}
	}
}

// A wide value, however many containers it holds, costs no record of them.
func TestJSONEqualOfAWideValueDoesNotAllocate(t *testing.T) {
	build := func(n any) any {
		list := make([]any, 5000)
		for i := range list {
			list[i] = map[string]any{"n": n}
		}
		return list
	}
	a, b := build(1), build(1.0)
	require.True(t, JSONEqual(a, b))
	assert.Zero(t, testing.AllocsPerRun(5, func() { JSONEqual(a, b) }))
}

func TestCompareNumbers(t *testing.T) {
	for _, tc := range []struct {
		name string
		a, b any
		want int
	}{
		{"int64 values a float64 rounds together", int64(two53), int64(two53 + 1), -1},
		{"int64 and uint64 past 2^53", int64(two53 + 1), uint64(two53 + 1), 0},
		{"uint64 past the largest int64", uint64(1<<63 + 1), int64(math.MaxInt64), 1},
		{"uint64 values a float64 rounds together", uint64(1 << 63), uint64(1<<63 + 1), -1},
		{"negative and uint64", int64(-1), uint64(math.MaxUint64), -1},
		{"json.Number and int", json.Number("9007199254740993"), two53, 1},
		{"an integer and the float64 it rounds to", int64(two53 + 1), float64(two53), 0},
		{"an unsigned integer and the float64 it rounds to", uint64(math.MaxUint64), float64(1 << 64), 0},
		{"an integer and a fraction", 1, 1.5, -1},
		{"two float64 values", 2.5, 1.5, 1},
		{"zero and negative zero", 0, math.Copysign(0, -1), 0},
		{"an integer and infinity", int64(math.MaxInt64), math.Inf(1), -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			order, ok := CompareNumbers(tc.a, tc.b)
			assert.True(t, ok)
			assert.Equal(t, tc.want, order)
			order, ok = CompareNumbers(tc.b, tc.a)
			assert.True(t, ok)
			assert.Equal(t, -tc.want, order, "the other way round")
		})
	}
	for _, v := range []any{nil, "1", true, math.NaN(), []any{1}} {
		_, ok := CompareNumbers(v, 1)
		assert.False(t, ok, "%#v", v)
		_, ok = CompareNumbers(1, v)
		assert.False(t, ok, "%#v", v)
	}
}

func TestCompareNumbersDoesNotAllocate(t *testing.T) {
	for _, pair := range [][2]any{
		{int64(7), 7.0}, {int64(7), uint64(8)}, {1.5, 2}, {int64(two53 + 1), float64(two53)}, {uint64(math.MaxUint64), -1},
	} {
		a, b := pair[0], pair[1]
		assert.Zero(t, testing.AllocsPerRun(100, func() { CompareNumbers(a, b) }), "%#v and %#v", a, b)
	}
}

func TestText(t *testing.T) {
	for _, tc := range []struct {
		in   any
		want string
	}{
		{1000000, "1000000"},
		{1000000.0, "1000000"},
		{float32(1000000), "1000000"},
		{json.Number("1e6"), "1000000"},
		{json.Number("12"), "12"},
		{-1000000.0, "-1000000"},
		{float64(1 << 63), "9223372036854775808"},
		{1.5, "1.5"},
		{1e300, "1e+300"},
		{math.NaN(), "NaN"},
		{json.Number("1e400"), "1e400"},
		{"x y", "x y"},
		{true, "true"},
		{nil, "<nil>"},
		{[]any{1000000.0, "a", []any{2000000.0}}, "[1000000 a [2000000]]"},
		{map[string]any{"b": 1000000.0, "a": 1}, "map[a:1 b:1000000]"},
	} {
		assert.Equal(t, tc.want, Text(tc.in), "%#v", tc.in)
	}
	value := []any{1000000.0, map[string]any{"a": 1.0}}
	Text(value)
	assert.Equal(t, []any{1000000.0, map[string]any{"a": 1.0}}, value, "the value is left as it was")
}

// Values that would run together if a key left out what separates its parts.
func TestAppendJSONKeyKeepsPartsApart(t *testing.T) {
	for _, pair := range [][2]any{
		{1.00000001, 1.00000002},
		{[]any{1, 11}, []any{11, 1}},
		{map[string]any{"a": []any{}, "b": 1}, map[string]any{"a": []any{}, "b": 11}},
		{math.NaN(), "NaN"},
		{true, "true"},
		{[]byte{}, []any{}},
		{json.Number("x"), "x"},
		{json.Number("1e400"), "1e400"},
		{map[string]any{"a": json.Number(`x,"b":1`)}, map[string]any{"a": json.Number("x"), "b": 1}},
	} {
		a, ok := AppendJSONKey(nil, pair[0])
		require.True(t, ok)
		b, ok := AppendJSONKey(nil, pair[1])
		require.True(t, ok)
		assert.NotEqual(t, string(a), string(b))
	}
}

// numberPool holds numbers of every Go type a document value can have, close
// enough together that a random pair is often equal.
var numberPool = []any{
	0, math.Copysign(0, -1), 0.0, 1, 1.0, int8(1), int16(1), int32(1), int64(1), uint(1), uint8(1), uint16(1),
	uint32(1), uint64(1), float32(1), 1.5, float32(1.5), 1000000, 1000000.0, json.Number("1e6"), json.Number("1"),
	int64(two53), float64(two53), int64(two53 + 1), uint64(two53 + 1), json.Number("9007199254740993"),
	uint64(math.MaxUint64), float64(1 << 64), uint64(1 << 63), float64(1 << 63), int64(math.MinInt64),
	-float64(1 << 63), 11, 1.00000001, 1.00000002, 1e300, json.Number("1e300"), math.Inf(1), json.Number("1e400"),
}

// randomValue nests numbers, and a few values that look like them, in the
// containers a decoded value has.
func randomValue(r *rand.Rand, depth int) any {
	switch kind := r.IntN(8); {
	case depth > 0 && kind == 0:
		list := make([]any, r.IntN(3))
		for i := range list {
			list[i] = randomValue(r, depth-1)
		}
		return list
	case depth > 0 && kind == 1:
		object := make(map[string]any)
		for _, name := range []string{"a", "b"}[:r.IntN(3)] {
			object[name] = randomValue(r, depth-1)
		}
		return object
	case kind == 2:
		return []any{nil, true, "1", "", []any(nil), map[string]any(nil)}[r.IntN(6)]
	}
	return numberPool[r.IntN(len(numberPool))]
}

// Two values share a key exactly when they are equal, over random pairs.
func TestAppendJSONKeyAgreesOverRandomValues(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 34))
	equal := 0
	for range 200_000 {
		a, b := randomValue(r, 3), randomValue(r, 3)
		x, ok := AppendJSONKey(nil, a)
		require.True(t, ok)
		y, ok := AppendJSONKey(nil, b)
		require.True(t, ok)
		same := JSONEqual(a, b)
		if same {
			equal++
		}
		require.Equal(t, same, string(x) == string(y), "%#v and %#v", a, b)
	}
	assert.Greater(t, equal, 1000, "the pool gives equal pairs too")
}

func TestJSONEqualOrdinaryValuesDoNotAllocate(t *testing.T) {
	fromYAML := map[string]any{"list": []any{1, 2.5, "x", nil, true}, "object": map[string]any{"n": 1000000}}
	fromJSON := map[string]any{"list": []any{1.0, 2.5, "x", nil, true}, "object": map[string]any{"n": 1000000.0}}
	require.True(t, JSONEqual(fromYAML, fromJSON))
	var a, b any = fromYAML, fromJSON
	assert.Zero(t, testing.AllocsPerRun(100, func() { JSONEqual(a, b) }))
	assert.Zero(t, testing.AllocsPerRun(100, func() { JSONEqualNilAsEmpty(a, b) }))
	left, right := []any{1, "x", 2}, []any{1.0, "x", 2.0}
	assert.Zero(t, testing.AllocsPerRun(100, func() { JSONEqualSlices(left, right) }))
}

const selfReferenceEnv = "OASTOOLS_TEST_SELF_REFERENCE"

// A value that reaches itself is compared and keyed without recursing forever.
// It runs in its own process, since passing the stack limit ends the process.
func TestSelfReferenceEnds(t *testing.T) {
	if os.Getenv(selfReferenceEnv) == "" {
		self, err := os.Executable()
		require.NoError(t, err)
		cmd := exec.Command(self, "-test.run=^TestSelfReferenceEnds$", "-test.v")
		cmd.Env = append(os.Environ(), selfReferenceEnv+"=1")
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%.2000s", out)
		assert.Contains(t, string(out), "--- PASS: TestSelfReferenceEnds")
		return
	}
	debug.SetMaxStack(4 << 20)

	object := func(leaf any) map[string]any {
		m := map[string]any{"leaf": leaf}
		m["self"] = m
		return m
	}
	list := func(leaf any) []any {
		l := []any{nil, leaf}
		l[0] = l
		return l
	}
	other := func(leaf any) map[any]any {
		m := map[any]any{"leaf": leaf}
		m["self"] = m
		return m
	}
	typed := func(leaf any) []map[string]any {
		l := []map[string]any{{"leaf": leaf}}
		l[0]["self"] = l
		return l
	}
	for name, build := range map[string]func(any) any{
		"object": func(v any) any { return object(v) },
		"list":   func(v any) any { return list(v) },
		"other":  func(v any) any { return other(v) },
		"typed":  func(v any) any { return typed(v) },
	} {
		assert.True(t, JSONEqual(build(1), build(1.0)), name)
		assert.False(t, JSONEqual(build(1), build(2)), name)
		assert.True(t, JSONEqualNilAsEmpty(build(1), build(1.0)), name)
		_, ok := AppendJSONKey(nil, build(1))
		assert.False(t, ok, "%s has no finite key", name)
	}

	// A cycle of many containers, entered from below.
	ring := func(leaf any) any {
		last := map[string]any{"leaf": leaf}
		var v any = last
		for range 3000 {
			v = []any{v}
		}
		last["next"] = v
		return []any{[]any{v}}
	}
	assert.True(t, JSONEqual(ring(1), ring(1.0)))
	assert.False(t, JSONEqual(ring(1), ring(2)))
	_, ok := AppendJSONKey(nil, ring(1))
	assert.False(t, ok)

	// A cycle through an array, which is held by value, at either parity.
	throughArray := map[string]any{}
	throughArray["a"] = [1]any{throughArray}
	_, ok = AppendJSONKey(nil, throughArray)
	assert.False(t, ok)
	_, ok = AppendJSONKey(nil, []any{throughArray})
	assert.False(t, ok)

	// A cycle far down.
	_, ok = AppendJSONKey(nil, nested(3*maxPlainDepth, throughArray))
	assert.False(t, ok)

	// Every container reaches every other, so the ways through grow without end.
	mesh := func(leaf any) any {
		nodes := make([]any, 40)
		for i := range nodes {
			nodes[i] = make([]any, len(nodes)+1)
		}
		for _, node := range nodes {
			copy(node.([]any), nodes)
			node.([]any)[len(nodes)] = leaf
		}
		return nodes[0]
	}
	assert.True(t, JSONEqual(mesh(1), mesh(1.0)))
	_, ok = AppendJSONKey(nil, mesh(1))
	assert.False(t, ok)

	// Two of each level: 2^60 paths through 61 maps.
	shared := func(leaf any) any {
		v := leaf
		for range 60 {
			v = map[string]any{"a": v, "b": v}
		}
		return v
	}
	assert.True(t, JSONEqual(shared(1), shared(1.0)))
	assert.False(t, JSONEqual(shared(1), shared(2)))
}
