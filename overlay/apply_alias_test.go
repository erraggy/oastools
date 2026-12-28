package overlay

import (
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func applyToMap(t *testing.T, doc map[string]any, overlayJSON string) {
	t.Helper()
	o, err := ParseOverlay([]byte(overlayJSON))
	require.NoError(t, err)
	a := NewApplier()
	for i, action := range o.Actions {
		_, _, err := a.applyAction(doc, action, i)
		require.NoError(t, err)
	}
}

// A target matching both a value and that value's own replacement used to put
// the overlay's update map into the document, then merge it into itself.
func TestUpdateNeverAliasesTheOverlayValue(t *testing.T) {
	doc := map[string]any{"a": map[string]any{"b": map[string]any{"c": "v"}, "list": []any{"i"}}}
	applyToMap(t, doc, `{"overlay":"1.0.0","info":{"title":"o","version":"1"},"actions":[{"target":"$..*..*","update":{"x":1,"deep":{"y":2}}}]}`)

	var maps []map[string]any
	var walk func(v any, depth int)
	walk = func(v any, depth int) {
		require.Less(t, depth, 50, "the document is cyclic or runaway")
		switch n := v.(type) {
		case map[string]any:
			maps = append(maps, n)
			for _, c := range n {
				walk(c, depth+1)
			}
		case []any:
			for _, c := range n {
				walk(c, depth+1)
			}
		}
	}
	walk(doc, 0)

	seen := map[uintptr]bool{}
	for _, m := range maps {
		id := mapID(m)
		assert.False(t, seen[id], "a map appears twice in the document, so two nodes share state")
		seen[id] = true
	}
}

func TestUpdateReplacingScalarsGivesEachItsOwnCopy(t *testing.T) {
	doc := map[string]any{"a": "1", "b": "2"}
	applyToMap(t, doc, `{"overlay":"1.0.0","info":{"title":"o","version":"1"},"actions":[{"target":"$.*","update":{"k":"v"}}]}`)
	a, b := doc["a"].(map[string]any), doc["b"].(map[string]any)
	a["k"] = "changed"
	assert.Equal(t, "v", b["k"])
}

func mapID(m map[string]any) uintptr { return reflect.ValueOf(m).Pointer() }

// Copying an update must not turn a nil collection into an empty one: they
// encode differently (null against [] or {}).
func TestDeepCopyValuePreservesNilCollections(t *testing.T) {
	var nilSlice []any
	var nilMap map[string]any
	got := deepCopyValue(map[string]any{"s": nilSlice, "m": nilMap, "full": []any{1}}).(map[string]any)

	assert.Nil(t, got["s"].([]any))
	assert.Nil(t, got["m"].(map[string]any))
	assert.Equal(t, []any{1}, got["full"])
}
