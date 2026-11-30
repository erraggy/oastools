package parser

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// "#" is the whole document and "#/" is the member named "", so a document with
// no such member does not resolve it.
func TestResolveLocalRootPointers(t *testing.T) {
	doc := map[string]any{"a": 1}
	r := NewRefResolver("", MaxRefDepth, MaxCachedDocuments, MaxFileSize)

	got, err := r.ResolveLocal(doc, "#")
	require.NoError(t, err)
	assert.Equal(t, doc, got)

	_, err = r.ResolveLocal(doc, "#/")
	assert.Error(t, err)

	got, err = r.ResolveLocal(doc, "")
	require.NoError(t, err)
	assert.Equal(t, doc, got, "an empty reference is the document")

	got, err = r.ResolveLocal(map[string]any{"": "empty"}, "#/")
	require.NoError(t, err)
	assert.Equal(t, "empty", got)
}

// A pointer the shared reader refuses is refused whichever spelling the old walk
// would have followed.
func TestResolveLocalReadsEncodedPointers(t *testing.T) {
	doc := map[string]any{"components": map[string]any{"schemas": map[string]any{"Pet": "p"}}}
	r := NewRefResolver("", MaxRefDepth, MaxCachedDocuments, MaxFileSize)

	for _, ref := range []string{"#/components/schemas/P%65t", "#%2Fcomponents%2Fschemas%2FPet"} {
		got, err := r.ResolveLocal(doc, ref)
		require.NoError(t, err, ref)
		assert.Equal(t, "p", got, ref)
	}
	_, err := r.ResolveLocal(doc, "#%2Fcomponents%2Fschemas%2FMissing")
	assert.Error(t, err)
}

// A reference to an entry that is itself a reference is followed to the end, in
// every traversal order. The target's own $ref used to be copied and then
// deleted, which left an empty object whenever the target had not been expanded
// yet, and the order is the map's.
func TestResolveAllRefsFollowsReferenceChains(t *testing.T) {
	for i := 0; i < 200; i++ {
		doc := map[string]any{"components": map[string]any{"schemas": map[string]any{
			"Pet":   map[string]any{"type": "string"},
			"Alias": map[string]any{"$ref": "#/components/schemas/Pet"},
			"Use":   map[string]any{"$ref": "#/components/schemas/Alias"},
			"Enc":   map[string]any{"$ref": "#/components/schemas/A%6Cias"},
		}}}
		r := NewRefResolver("", 0, 0, 0)
		require.NoError(t, r.ResolveAllRefs(doc))

		schemas := doc["components"].(map[string]any)["schemas"].(map[string]any)
		for _, name := range []string{"Alias", "Use", "Enc"} {
			require.Equal(t, map[string]any{"type": "string"}, schemas[name], name)
		}
	}
}

// A loop through references is left as written and reported as circular.
func TestResolveAllRefsReferenceLoop(t *testing.T) {
	doc := map[string]any{"components": map[string]any{"schemas": map[string]any{
		"A": map[string]any{"$ref": "#/components/schemas/B"},
		"B": map[string]any{"$ref": "#/components/schemas/A"},
	}}}
	r := NewRefResolver("", 0, 0, 0)
	_ = r.ResolveAllRefs(doc)
	assert.True(t, r.HasCircularRefs())
}

// An object that refers to itself keeps its own content: it is its own target, so
// there is nothing to copy over it, and the reference is reported as circular.
func TestResolveAllRefsSelfReferenceKeepsSiblings(t *testing.T) {
	t.Run("a named member", func(t *testing.T) {
		doc := map[string]any{"a": map[string]any{"$ref": "#/a", "type": "string", "description": "keep me"}}
		r := NewRefResolver("", 0, 0, 0)
		require.NoError(t, r.ResolveAllRefs(doc))

		assert.Equal(t, map[string]any{"$ref": "#/a", "type": "string", "description": "keep me"}, doc["a"])
		assert.True(t, r.HasCircularRefs())
	})
	t.Run("the member named empty", func(t *testing.T) {
		doc := map[string]any{"": map[string]any{"$ref": "#/", "type": "string"}}
		r := NewRefResolver("", 0, 0, 0)
		require.NoError(t, r.ResolveAllRefs(doc))

		assert.Equal(t, map[string]any{"$ref": "#/", "type": "string"}, doc[""])
		assert.True(t, r.HasCircularRefs())
	})
}
