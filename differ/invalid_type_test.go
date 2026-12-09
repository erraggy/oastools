package differ

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// A diff of a document missing a value would report no change for it.
func TestDiffParsedRefusesAValueOfTheWrongType(t *testing.T) {
	parse := func(required string) parser.ParseResult {
		result, err := parser.ParseWithOptions(parser.WithBytes([]byte(`
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    A: {type: object, required: ` + required + `}
`)))
		require.NoError(t, err)
		return *result
	}
	good, bad := parse("[name]"), parse("name")

	for name, pair := range map[string][2]parser.ParseResult{"source": {bad, good}, "target": {good, bad}} {
		t.Run(name, func(t *testing.T) {
			result, err := New().DiffParsed(pair[0], pair[1])
			require.ErrorIs(t, err, parser.ErrInvalidType)
			assert.Nil(t, result)
		})
	}
}
