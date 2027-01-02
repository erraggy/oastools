package parser

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

const resolvedFromSpec = `
openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /written:
    get: {operationId: written}
  /chain: {$ref: '#/components/pathItems/A'}
  /encoded: {$ref: '#/components/pathItems/a%7E1b'}
  /loop: {$ref: '#/components/pathItems/X'}
webhooks:
  hook: {$ref: '#/paths/~1written'}
components:
  pathItems:
    A: {$ref: '#/components/pathItems/a~1b'}
    a/b:
      query: {operationId: query}
      additionalOperations:
        PURGE: {operationId: purge}
    X: {$ref: '#/components/pathItems/Y'}
    Y: {$ref: '#/components/pathItems/X'}
`

// TestResolvedFromNamesThePathItemOfACopiedOperation reads where the operations
// of a resolved document come from. One kept as written names nothing.
func TestResolvedFromNamesThePathItemOfACopiedOperation(t *testing.T) {
	result, err := ParseWithOptions(WithBytes([]byte(resolvedFromSpec)), WithResolveRefs(true))
	require.NoError(t, err)
	doc, ok := result.OAS3Document()
	require.True(t, ok)

	const shared = "#/components/pathItems/a~1b"
	items := doc.Components.PathItems
	assert.Equal(t, shared, doc.Paths["/chain"].Query.ResolvedFrom)
	assert.Equal(t, shared, doc.Paths["/chain"].AdditionalOperations["PURGE"].ResolvedFrom)
	assert.Equal(t, shared, doc.Paths["/encoded"].Query.ResolvedFrom)
	assert.Equal(t, shared, items["A"].Query.ResolvedFrom)
	assert.Equal(t, "#/paths/~1written", doc.Webhooks["hook"].Get.ResolvedFrom)

	assert.Empty(t, items["a/b"].Query.ResolvedFrom)
	assert.Empty(t, doc.Paths["/written"].Get.ResolvedFrom)
	assert.NotEmpty(t, doc.Paths["/loop"].Ref, "a cycle is left as written")

	// It is no part of what the document says.
	copied := doc.Paths["/chain"].Query
	assert.Equal(t, shared, copied.DeepCopy().ResolvedFrom)
	assert.True(t, equalOperation(copied, items["a/b"].Query))
	asJSON, err := json.Marshal(doc)
	require.NoError(t, err)
	asYAML, err := yaml.Marshal(doc)
	require.NoError(t, err)
	assert.NotContains(t, string(asJSON), "esolvedFrom")
	assert.NotContains(t, string(asYAML), "esolvedfrom")

	unresolved, err := ParseWithOptions(WithBytes([]byte(resolvedFromSpec)))
	require.NoError(t, err)
	doc, ok = unresolved.OAS3Document()
	require.True(t, ok)
	assert.Empty(t, doc.Components.PathItems["a/b"].Query.ResolvedFrom)
}
