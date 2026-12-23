package converter

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// TestConvertKeepsAnEmptyDescription checks that `description: ""`, which makes a
// response valid, is written by a conversion in each direction, and that one with
// no description is not given it.
func TestConvertKeepsAnEmptyDescription(t *testing.T) {
	const paths = `
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200": {description: ""}
        "400": {}
`
	for _, tt := range []struct{ header, target string }{
		{`swagger: "2.0"`, "3.0.3"},
		{"openapi: 3.0.3", "2.0"},
		{"openapi: 3.0.3", "3.1.0"},
	} {
		t.Run(tt.header+" to "+tt.target, func(t *testing.T) {
			parsed, err := parser.New().ParseBytes([]byte(tt.header + paths))
			require.NoError(t, err)
			result, err := New().ConvertParsed(*parsed, tt.target)
			require.NoError(t, err)

			var responses map[string]*parser.Response
			switch doc := result.Document.(type) {
			case *parser.OAS2Document:
				responses = doc.Paths["/a"].Get.Responses.Codes
			case *parser.OAS3Document:
				responses = doc.Paths["/a"].Get.Responses.Codes
			}
			assert.True(t, responses["200"].HasDescription())
			assert.False(t, responses["400"].HasDescription())
		})
	}
}
