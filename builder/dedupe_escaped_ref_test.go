package builder

import (
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The name a reference spells percent-encoded can be one deduplication folds
// away, and the reference has to follow it. #774.
func TestDeduplicateSchemasRewritesAnEncodedReference(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /u:
    get:
      responses:
        "200":
          description: ok
          content: {application/json: {schema: {$ref: '#/components/schemas/a%2EU'}}}
components:
  schemas:
    A: {type: object, properties: {x: {type: string}}}
    a.U: {type: object, properties: {x: {type: string}}}
`)))
	require.NoError(t, err)
	source, ok := parsed.OAS3Document()
	require.True(t, ok)

	b := FromDocument(source)
	b.DeduplicateSchemas()
	built, err := b.BuildOAS3()
	require.NoError(t, err)

	require.Len(t, built.Components.Schemas, 1)
	require.Contains(t, built.Components.Schemas, "A")
	assert.Equal(t, "#/components/schemas/A", built.Paths["/u"].Get.Responses.Codes["200"].Content["application/json"].Schema.Ref)
}
