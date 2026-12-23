package parser

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/internal/yamlutil"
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
      description: "\n  a\nb"
  schemas:
    A:
      description: "\n    code\n"
      enum: ["\ta\nb", " a\nb"]
  securitySchemes:
    a: {type: apiKey, in: header, name: k, description: "\t\na"}
`

func TestWrittenYAMLKeepsTextWithAnIndentedFirstLine(t *testing.T) {
	// OAS3Document encodes itself on its own only where webhooks is empty.
	for _, text := range []string{indentedTextDocument, indentedTextDocument + "webhooks: {}\n"} {
		for _, preserveOrder := range []bool{false, true} {
			parse := func(data []byte) *ParseResult {
				result, err := ParseWithOptions(WithBytes(data), WithPreserveOrder(preserveOrder))
				require.NoError(t, err, "%s", data)
				require.Empty(t, result.Errors)
				return result
			}
			source := parse([]byte(text))
			written, err := source.MarshalOrderedYAML()
			require.NoError(t, err)
			again := parse(written)
			assert.Equal(t, source.Data, again.Data, "%s", written)
			assert.Equal(t, source.Document, again.Document)
		}
	}
}

// TestResponsesKeysAreWrittenAsMapKeysAre compares the keys Responses writes on
// its own with the ones yamlutil.Marshal writes for a map.
func TestResponsesKeysAreWrittenAsMapKeysAre(t *testing.T) {
	for _, key := range []string{"default", "200", "2XX", "x-a", "x-a: b", "yes", "007", "1:20", "\xff", "", "\n  a\nb"} {
		want, err := yamlutil.Marshal(map[string]*Response{key: {Description: "ok"}})
		require.NoError(t, err)
		written, err := yamlutil.Marshal(&Responses{Codes: map[string]*Response{key: {Description: "ok"}}})
		require.NoError(t, err)
		assert.Equal(t, string(want), string(written))
	}
}

// TestIndentedTextIsWrittenOneWay holds such a string where the library writes
// it and where Operation and Responses encode it on their own.
func TestIndentedTextIsWrittenOneWay(t *testing.T) {
	const source = `
openapi: 3.1.0
info:
  title: t
  version: "1"
  description: "\n  a\nb"
paths:
  /a:
    get:
      description: "\n  a\nb"
      security: []
      responses:
        "200":
          description: "\n  a\nb"
`
	const want = `openapi: 3.1.0
info:
    title: t
    version: "1"
    description: |4-

          a
        b
paths:
    /a:
        get:
            description: |4-

                  a
                b
            security: []
            responses:
                "200":
                    description: |4-

                          a
                        b
`
	result, err := ParseWithOptions(WithBytes([]byte(source)), WithPreserveOrder(true))
	require.NoError(t, err)
	written, err := result.MarshalOrderedYAML()
	require.NoError(t, err)
	assert.Equal(t, want, string(written))

	// Written from Document, the fields are in the order of their types.
	written, err = (&ParseResult{Document: result.Document}).MarshalOrderedYAML()
	require.NoError(t, err)
	assert.Equal(t, 3, strings.Count(string(written), "description: |4-\n\n"), "%s", written)
	again, err := ParseWithOptions(WithBytes(written))
	require.NoError(t, err)
	assert.Equal(t, result.Document, again.Document)
}

func TestAChangedDocumentIsWrittenFromTheDocument(t *testing.T) {
	for _, preserveOrder := range []bool{false, true} {
		result, err := ParseWithOptions(WithPreserveOrder(preserveOrder), WithBytes([]byte(`
openapi: 3.1.0
info: {title: old, version: "1"}
paths: {}
`)))
		require.NoError(t, err)
		document, ok := result.OAS3Document()
		require.True(t, ok)
		document.Info.Title = "changed"
		written, err := (&ParseResult{Document: document}).MarshalOrderedYAML()
		require.NoError(t, err)
		assert.Equal(t, `openapi: 3.1.0
info:
    title: changed
    version: "1"
paths: {}
`, string(written))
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
