package validator

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// The result a validation hands on has to stay refusable: its document is still
// the one missing the value.
func TestToParseResultKeepsTypeErrors(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    A: {type: object, required: name}
`)))
	require.NoError(t, err)
	result, err := ValidateWithOptions(WithParsed(*parsed))
	require.NoError(t, err)

	handedOn := result.ToParseResult()

	require.ErrorIs(t, handedOn.InvalidTypeError(), parser.ErrInvalidType)
	assert.Len(t, handedOn.Errors, 1)
}
