package validator

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// The buffer a run writes paths in is as long as the longest name of the document,
// so a Validator kept for the next document does not hold it.
func TestAValidatorKeepsNoPathAfterARun(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`openapi: 3.0.3
info: {title: t, version: "1", description: [not, a, string]}
paths:
  /a:
    get:
      parameters:
        - {in: query, schema: {type: string}}
      responses:
        "200": {description: ok}
`)))
	require.NoError(t, err)
	v := New()
	result, err := v.ValidateParsed(*parsed)
	require.NoError(t, err)
	assert.False(t, result.Valid)
	assert.Nil(t, v.faultPath)
}
