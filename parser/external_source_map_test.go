package parser

import (
	"path/filepath"
	"testing"

	"github.com/erraggy/oastools/internal/maputil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Resolving references leaves the source map of a parse as it is without them
// (#832): an external document's locations are stored under no path of the
// document parsed, where they would name its lines in the wrong file.
func TestSourceMapOfAParseHoldsItsOwnDocumentAlone(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"openapi.yaml": `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /pets:
    get:
      responses:
        "200": {$ref: './common.yaml#/components/responses/Pets'}
components:
  schemas:
    Ext: {$ref: './common.yaml#/components/schemas/Pet'}
    Own: {type: array, items: {$ref: '#/components/schemas/Ext'}}
`,
		"common.yaml": `# common.yaml: shared definitions
# line 2
# line 3
# line 4
# line 5
# line 6
# line 7
# line 8
# line 9
# line 10
# line 11
openapi: 3.0.3
info: {title: common, version: "1"}
paths:
  /pets: {}
components:
  responses:
    Pets:
      description: ok
      content:
        application/json:
          schema: {$ref: './owner.yaml'}
  schemas:
    Pet: {type: object, properties: {owner: {$ref: './owner.yaml'}}}
    Own: {type: string}
`,
		"owner.yaml": `
openapi: not a field here
type: string
`,
	})
	path := filepath.Join(dir, "openapi.yaml")

	written, err := ParseWithOptions(WithFilePath(path), WithSourceMap(true))
	require.NoError(t, err)
	resolved, err := ParseWithOptions(WithFilePath(path), WithSourceMap(true), WithResolveRefs(true))
	require.NoError(t, err)
	require.Empty(t, resolved.Warnings)

	assert.Equal(t, SourceLocation{Line: 1, Column: 10, File: path}, resolved.SourceMap.Get("$.openapi"))
	assert.False(t, resolved.SourceMap.Has("$.components.schemas.Pet"), "openapi.yaml holds no Pet")
	assert.Equal(t, written.SourceMap.locations, resolved.SourceMap.locations)
	assert.Equal(t, written.SourceMap.keyLocations, resolved.SourceMap.keyLocations)

	// Each $ref written in the document keeps where it is, and a local one is
	// given where its target is in the same document.
	assert.ElementsMatch(t, maputil.SortedKeys(written.SourceMap.refs), maputil.SortedKeys(resolved.SourceMap.refs))
	own := resolved.SourceMap.GetRef("$.components.schemas.Own.items")
	assert.Equal(t, 10, own.Target.Line)
	assert.Equal(t, path, own.Target.File)
	assert.Zero(t, resolved.SourceMap.GetRef("$.components.schemas.Ext").Target, "its target is in common.yaml")
}
