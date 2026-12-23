package stringutil

import (
	"math"
	"runtime"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
)

func TestRenderValue(t *testing.T) {
	assert.Equal(t, `"a<b"`, RenderValue("a<b"))
	assert.Equal(t, "null", RenderValue(nil))
	assert.Equal(t, `["string",5,null]`, RenderValue([]any{"string", 5, nil}))
	assert.Equal(t, `["string","null"]`, RenderValue([]string{"string", "null"}))
	assert.Equal(t, "[]", RenderValue([]any{}))
	assert.Equal(t, `{"a":[true],"b":{},"c":1.5}`, RenderValue(map[string]any{"c": 1.5, "b": map[string]any{}, "a": []any{true}}))
	assert.Equal(t, "NaN", RenderValue(math.NaN()), "a value JSON cannot write")
	assert.Equal(t, `["a",NaN]`, RenderValue([]any{"a", math.NaN()}))
}

func TestRenderValueCutsALongValue(t *testing.T) {
	long := strings.Repeat("a", 500_000)
	many := make([]any, 120_000)
	keys := make(map[string]any, 1000)
	for i := range many {
		many[i] = "b"
	}
	for i := range 1000 {
		keys[strings.Repeat("k", i)] = i
	}
	loop := []any{nil}
	loop[0] = loop

	tests := []struct {
		name  string
		value any
		want  string
	}{
		{"a string that fits", strings.Repeat("a", 198), `"` + strings.Repeat("a", 198) + `"`},
		{"a string one byte too long", strings.Repeat("a", 199), `"` + strings.Repeat("a", 199) + "... (cut from a string of 199 bytes)"},
		{"a string", long, `"` + strings.Repeat("a", 199) + "... (cut from a string of 500000 bytes)"},
		{"a character across the cut", strings.Repeat("é", 200), `"` + strings.Repeat("é", 99) + "... (cut from a string of 400 bytes)"},
		{"a list", many, `[` + strings.Repeat(`"b",`, 49) + `"b"` + "... (cut from a list of 120000)"},
		{"names", strings.Fields(strings.Repeat("b ", 300)), `[` + strings.Repeat(`"b",`, 49) + `"b"` + "... (cut from a list of 300)"},
		{"a string in a list", []any{long, "b"}, `["` + strings.Repeat("a", 198) + "... (cut from a list of 2)"},
		{"an object", map[string]any{"k": long, "l": 1}, `{"k":"` + strings.Repeat("a", 194) + "... (cut from an object of 2 keys)"},
		{"an object of many keys", keys, "{... (cut from an object of 1000 keys)"},
		{"a list holding itself", loop, strings.Repeat("[", 200) + "... (cut from a list of 1)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, RenderValue(tt.value))

			assert.Less(t, bytesAllocated(func() { RenderValue(tt.value) }), uint64(100_000), "bytes allocated")
		})
	}
}

// bytesAllocated returns the number of bytes f allocates.
func bytesAllocated(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

func TestCutText(t *testing.T) {
	assert.Equal(t, "string", CutText("string"))
	assert.Equal(t, strings.Repeat("a", 200), CutText(strings.Repeat("a", 200)))
	assert.Equal(t, strings.Repeat("a", 200)+"... (cut from 201 bytes)", CutText(strings.Repeat("a", 201)))
}

// Byte 200 of each text is the second of an é, so the whole é is left out.
func TestCutLeavesNoPartOfACharacter(t *testing.T) {
	odd := "a" + strings.Repeat("é", 200)
	tests := []struct{ name, got, start, rest string }{
		{"RenderValue", RenderValue(strings.Repeat("é", 200)), `"` + strings.Repeat("é", 99), "... (cut from a string of 400 bytes)"},
		{"CutText", CutText(odd), "a" + strings.Repeat("é", 99), "... (cut from 401 bytes)"},
		{"JoinCut, one name", JoinCut([]string{odd, "b"}), "a" + strings.Repeat("é", 99), "... (cut from a list of 2)"},
		{"JoinCut, a later name", JoinCut([]string{"b", strings.Repeat("é", 200)}), "b, " + strings.Repeat("é", 98), "... (cut from a list of 2)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.True(t, utf8.ValidString(tt.got), "valid UTF-8: %q", tt.got)
			assert.LessOrEqual(t, len(tt.got), renderLimit+len(tt.rest))
			assert.Equal(t, tt.start+tt.rest, tt.got)
		})
	}
}

func TestJoinCut(t *testing.T) {
	assert.Empty(t, JoinCut(nil))
	assert.Equal(t, "string, array", JoinCut([]string{"string", "array"}))
	assert.Equal(t, strings.Repeat("a", 200)+"... (cut from a list of 2)", JoinCut([]string{strings.Repeat("a", 500), "b"}))
	assert.Equal(t, strings.Repeat("ab, ", 50)+"... (cut from a list of 60)", JoinCut(strings.Fields(strings.Repeat("ab ", 60))))
}

// One bound holds for every length, so what is allocated does not grow with it.
func TestJoinCutAllocatesLittleForALongName(t *testing.T) {
	for _, length := range []int{1_000, 1_000_000, 10_000_000} {
		names := []string{"b", strings.Repeat("a", length)}
		assert.Less(t, bytesAllocated(func() { JoinCut(names) }), uint64(10_000), "bytes allocated for a name of %d", length)
	}
}
