package equalutil

import (
	"encoding/json"
	"math"
	"math/rand/v2"
	"os"
	"os/exec"
	"runtime/debug"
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

// Past the budget a pair is known by its length too: here the first element of
// each array is equal and the second is not.
func TestJSONEqualTellsSlicesOfOneArrayApart(t *testing.T) {
	left, right := []any{1, 2}, []any{1.0, 3.0}
	a, b := []any{}, []any{}
	for range visitBudget {
		a, b = append(a, []any{0}), append(b, []any{0})
	}
	assert.True(t, JSONEqual(append(a, left[:1], left[:1]), append(b, right[:1], right[:1])))
	assert.False(t, JSONEqual(append(a, left[:1], left), append(b, right[:1], right)))
}

func TestCompareNumbers(t *testing.T) {
	ascending := []any{
		math.Inf(-1), int64(math.MinInt64), -1.5, int8(-1), 0, float32(0.5), uint8(1), 1.5,
		float64(two53), int64(two53 + 1), uint64(two53 + 2), int64(math.MaxInt64), float64(1 << 63),
		uint64(math.MaxUint64), float64(1 << 64), math.Inf(1),
	}
	for i, a := range ascending {
		for j, b := range ascending {
			want := 0
			if i < j {
				want = -1
			} else if i > j {
				want = 1
			}
			order, ok := CompareNumbers(a, b)
			require.True(t, ok)
			assert.Equal(t, want, order, "%#v and %#v", a, b)
		}
	}
	for _, v := range []any{nil, "1", math.NaN(), []any{1}} {
		_, ok := CompareNumbers(v, 1)
		assert.False(t, ok, "%#v", v)
		_, ok = CompareNumbers(1, v)
		assert.False(t, ok, "%#v", v)
	}
}

// numberPool holds numbers of every Go type a document value can have, close
// enough together that a random pair is often equal.
var numberPool = []any{
	0, math.Copysign(0, -1), 0.0, 1, 1.0, int8(1), int16(1), int32(1), int64(1), uint(1), uint8(1), uint16(1),
	uint32(1), uint64(1), float32(1), 1.5, float32(1.5), 1000000, 1000000.0, json.Number("1e6"), json.Number("1"),
	int64(two53), float64(two53), int64(two53 + 1), uint64(two53 + 1), json.Number("9007199254740993"),
	uint64(math.MaxUint64), float64(1 << 64), uint64(1 << 63), float64(1 << 63), int64(math.MinInt64),
	-float64(1 << 63), 1e300, json.Number("1e300"), math.Inf(1), json.Number("1e400"),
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
	debug.SetMaxStack(1 << 20)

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
		key, ok := AppendJSONKey(nil, build(1))
		assert.False(t, ok, "%s has no finite key", name)
		other, _ := AppendJSONKey(nil, build(1.0))
		assert.Equal(t, string(key), string(other), name)
	}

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
