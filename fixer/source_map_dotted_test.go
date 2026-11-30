package fixer

import (
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The dot-joined paths this package reports name keys the source map spells in
// bracket notation: a response code, a path that holds a dot, a dotted component.
func TestPopulateFixLocation_DottedKeys(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /v1.0/users:
    get:
      responses:
        "200":
          description: ok
components:
  schemas:
    Dotted.Name: {type: string}
`)), parser.WithSourceMap(true))
	require.NoError(t, err)

	f := New()
	f.SourceMap = parsed.SourceMap

	for path, line := range map[string]int{
		"paths./v1.0/users.get.responses.200": 8,
		"components.schemas.Dotted.Name":      11,
	} {
		fix := Fix{Path: path}
		f.populateFixLocation(&fix)
		assert.Equal(t, line, fix.Line, path)
	}
}
