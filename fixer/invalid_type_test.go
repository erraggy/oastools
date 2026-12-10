package fixer

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// The typed document does not hold a value of the wrong type, so a fixed
// document written from it would have lost the value.
func TestFixRefusesAValueOfTheWrongType(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    A: {type: object, required: name}
`)))
	require.NoError(t, err)

	result, err := FixWithOptions(WithParsed(*parsed))

	require.ErrorIs(t, err, parser.ErrInvalidType)
	assert.Nil(t, result)
	assert.Contains(t, err.Error(), "components.schemas.A.required")
}
