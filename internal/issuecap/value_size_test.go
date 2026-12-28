package issuecap

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValueSizeIsWhatOutputWrites(t *testing.T) {
	for _, tt := range []struct {
		name  string
		value any
		want  int
	}{
		{"nothing", nil, 0},
		{"a string", "12345", 5},
		{"a number", 7, 0},
		{"a value of a declared type", &struct{ Text string }{"12345"}, 0},
		{"a list", []any{"123", 4}, 3 + 2*ValueOverhead},
		{"an object", map[string]any{"key": "1234", "k": nil}, 3 + 4 + 1 + 2*ValueOverhead},
		// Each level is indented by two more.
		{"a list in a list", []any{[]any{"1"}}, 1 + 2*ValueOverhead + 2},
		{"objects in an object", map[string]any{"k": map[string]any{"l": map[string]any{"m": "1"}}}, 4 + 3*ValueOverhead + 2 + 4},
	} {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, ValueSize(tt.value))
		})
	}
}

// TestValueSizeHasAnEnd covers a document built in Go, where a value can hold
// itself or share its parts many times over. The size is one number whatever
// order an object is read in, since it decides which issues are kept.
func TestValueSizeHasAnEnd(t *testing.T) {
	list := []any{"a", nil}
	list[1] = list
	object := map[string]any{}
	object["again"] = object
	shared := []any{"a"}
	for range 60 {
		shared = []any{shared, shared}
	}
	large := strings.Repeat("a", MaxValueSize/2)
	unequal := map[string]any{"a": large, "b": large, "c": large + large, "d": "x", "e": large[:MaxValueSize/3]}
	for _, value := range []any{list, object, shared, unequal, large + large + large} {
		for range 50 {
			require.Equal(t, MaxValueSize, ValueSize(value))
		}
	}
}
