package generator

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// Code generated from a document missing a value would not hold what it said.
func TestGenerateParsedRefusesAValueOfTheWrongType(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    A: {type: object, required: name, properties: {name: {type: string}}}
`)))
	require.NoError(t, err)

	result, err := New().GenerateParsed(*parsed)

	require.ErrorIs(t, err, parser.ErrInvalidType)
	assert.Nil(t, result)
}
