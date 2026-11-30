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
