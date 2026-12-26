package converter

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/internal/yamlutil"
	"github.com/erraggy/oastools/parser"
)

// TestConvertKeepsAllowReservedFalse checks that a conversion between OAS 3
// versions writes `allowReserved: false` on an Encoding Object where the source
// does, and nowhere else.
func TestConvertKeepsAllowReservedFalse(t *testing.T) {
	const paths = `
info: {title: t, version: "1"}
paths:
  /a:
    post:
      requestBody:
        content:
          multipart/form-data:
            schema: {type: object, properties: {a: {type: string}, b: {type: string}}}
            encoding:
              a: {allowReserved: false}
              b: {contentType: text/plain}
      responses:
        "200": {description: ok}
`
	for _, tt := range []struct{ source, target string }{
		{"3.0.3", "3.2.0"},
		{"3.1.0", "3.2.0"},
		{"3.2.0", "3.2.0"},
		{"3.2.0", "3.1.0"},
	} {
		t.Run(tt.source+" to "+tt.target, func(t *testing.T) {
			parsed, err := parser.New().ParseBytes([]byte("openapi: " + tt.source + paths))
			require.NoError(t, err)
			result, err := New().ConvertParsed(*parsed, tt.target)
			require.NoError(t, err)
			doc, ok := result.Document.(*parser.OAS3Document)
			require.True(t, ok)
			encoding := doc.Paths["/a"].Post.RequestBody.Content["multipart/form-data"].Encoding

			asJSON, err := json.Marshal(encoding)
			require.NoError(t, err)
			assert.JSONEq(t, `{"a": {"allowReserved": false}, "b": {"contentType": "text/plain"}}`, string(asJSON))

			asYAML, err := yamlutil.Marshal(encoding)
			require.NoError(t, err)
			assert.YAMLEq(t, `{a: {allowReserved: false}, b: {contentType: text/plain}}`, string(asYAML))
		})
	}
}
