package parser

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// indentedTextDocument holds a string whose first line of text begins with a tab
// or a space at each place a type's MarshalYAML method encodes on its own, and
// in lists and maps outside them.
const indentedTextDocument = `
openapi: 3.1.0
info:
  title: t
  version: "1"
  description: "\t\nDate and time."
  x-list: ["  a\nb", "\n  a\nb", {k: "  a\nb"}]
servers:
  - url: https://a.test/{v}
    variables:
      v: {default: a, description: "\n  a\nb"}
tags:
  - name: a
    description: "  first\nsecond"
paths:
  /a:
    get:
      description: "\ta\nb"
      security: []
      responses:
        "200":
          description: "\n  indented\nback"
          headers:
            X-A: {description: "\t\na", schema: {type: string}}
        "404":
          description: "  a\nb"
        x-more: ["\ta\nb"]
      callbacks:
        named:
          $ref: '#/components/callbacks/a'
        inline:
          https://b.test:
            post:
              responses:
                default: {description: "\t\nc"}
components:
  callbacks:
    a:
      https://c.test:
        post:
          description: "\n\ta"
          responses:
            "200": {description: "\n a"}
    b:
      $ref: '#/components/callbacks/a'
      description: "  a\nb"
  schemas:
    A:
      description: "\n    code\n"
      enum: ["\ta\nb", " a\nb"]
  securitySchemes:
    a: {type: apiKey, in: header, name: k, description: "\t\na"}
webhooks: {}
`

func TestWrittenYAMLKeepsTextWithAnIndentedFirstLine(t *testing.T) {
	for _, preserveOrder := range []bool{false, true} {
		parse := func(data []byte) *ParseResult {
			result, err := ParseWithOptions(WithBytes(data), WithPreserveOrder(preserveOrder))
			require.NoError(t, err, "%s", data)
			require.Empty(t, result.Errors)
			return result
		}
		source := parse([]byte(indentedTextDocument))
		written, err := source.MarshalOrderedYAML()
		require.NoError(t, err)
		again := parse(written)
		assert.Equal(t, source.Data, again.Data, "%s", written)
		assert.Equal(t, source.Document, again.Document)
	}
}

func TestResponsesDecodeKeepsTextWithAnIndentedFirstLine(t *testing.T) {
	var responses Responses
	require.NoError(t, yamlUnmarshalValue([]byte(`
default: {description: "\t\na"}
"200": {description: "\n  a\nb"}
`), &responses))
	assert.Equal(t, "\t\na", responses.Default.Description)
	assert.Equal(t, "\n  a\nb", responses.Codes["200"].Description)
}
