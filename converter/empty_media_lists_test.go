package converter

import (
	"maps"
	"slices"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const clearedMediaListsSpec = `swagger: "2.0"
info: {title: t, version: "1"}
host: example.com
schemes: [https]
consumes: [application/xml, multipart/form-data]
produces: [application/xml]
parameters:
  Shared: {name: b, in: body, schema: {type: object}}
paths:
  /cleared:
    post:
      consumes: []
      produces: []
      parameters: [{name: b, in: body, schema: {type: object}}]
      responses: {"200": {description: ok, schema: {type: object}}, "404": {description: none}}
  /cleared-form:
    post:
      consumes: []
      parameters: [{name: f, in: formData, type: string}]
      responses: {"200": {description: ok}}
  /cleared-shared:
    post:
      consumes: []
      parameters: [{$ref: "#/parameters/Shared"}]
      responses: {"200": {description: ok}}
  /inherited:
    post:
      parameters: [{name: b, in: body, schema: {type: object}}]
      responses: {"200": {description: ok, schema: {type: object}}, "404": {description: none}}
`

// An empty consumes or produces on an operation clears the document's list (OAS
// 2.0, Operation Object), where an absent one takes it.
func TestAnEmptyMediaListClearsTheDocuments(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(clearedMediaListsSpec)))
	require.NoError(t, err)
	require.Empty(t, parsed.Errors)
	result, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion("3.0.3"))
	require.NoError(t, err)
	doc, ok := result.Document.(*parser.OAS3Document)
	require.True(t, ok)

	types := func(content map[string]*parser.MediaType) []string {
		return slices.Sorted(maps.Keys(content))
	}
	body := func(path string) []string {
		require.NotNil(t, doc.Paths[path].Post.RequestBody, path)
		require.Empty(t, doc.Paths[path].Post.RequestBody.Ref, path)
		return types(doc.Paths[path].Post.RequestBody.Content)
	}
	response := func(path, code string) []string {
		return types(doc.Paths[path].Post.Responses.Codes[code].Content)
	}

	assert.Equal(t, []string{"application/json"}, body("/cleared"))
	assert.Equal(t, []string{"application/json"}, response("/cleared", "200"))
	assert.Empty(t, response("/cleared", "404"))
	assert.Equal(t, []string{"application/x-www-form-urlencoded"}, body("/cleared-form"))
	assert.Equal(t, []string{"application/json"}, body("/cleared-shared"))

	assert.Equal(t, []string{"application/xml", "multipart/form-data"}, body("/inherited"))
	assert.Equal(t, []string{"application/xml"}, response("/inherited", "200"))
	assert.Equal(t, []string{"application/xml"}, response("/inherited", "404"))
}

// A root consumes that every operation clears is used by none, and is reported.
func TestARootConsumesThatIsAlwaysClearedIsReported(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`swagger: "2.0"
info: {title: t, version: "1"}
host: example.com
schemes: [https]
consumes: [application/xml]
paths:
  /a:
    post:
      consumes: []
      parameters: [{name: b, in: body, schema: {type: object}}]
      responses: {"200": {description: ok}}
`)))
	require.NoError(t, err)
	result, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion("3.0.3"))
	require.NoError(t, err)
	require.Len(t, result.Issues, 1)
	assert.Contains(t, result.Issues[0].Message, "Root consumes is dropped")
}
