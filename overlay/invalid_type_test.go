package overlay

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// The typed document does not hold a value of the wrong type, so a document
// written after an overlay would have lost the value.
func TestOverlayRefusesAValueOfTheWrongType(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    A: {type: object, required: name}
`)))
	require.NoError(t, err)
	o := &Overlay{
		Version: "1.0.0",
		Info:    Info{Title: "o", Version: "1"},
		Actions: []Action{{Target: "$.info", Update: map[string]any{"description": "d"}}},
	}

	applied, err := NewApplier().ApplyParsed(parsed, o)
	require.ErrorIs(t, err, parser.ErrInvalidType)
	assert.Nil(t, applied)

	previewed, err := NewApplier().DryRun(parsed, o)
	require.ErrorIs(t, err, parser.ErrInvalidType)
	assert.Nil(t, previewed)
}
