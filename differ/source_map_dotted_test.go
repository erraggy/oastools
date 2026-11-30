package differ

import (
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The dot-joined paths this package reports name keys the source map spells in
// bracket notation: a response code, a path that holds a dot, a dotted component.
func TestPopulateChangeLocation_DottedKeys(t *testing.T) {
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

	d := New()
	d.SourceMap = parsed.SourceMap
	d.TargetMap = parsed.SourceMap

	for path, line := range map[string]int{
		"paths./v1.0/users.get.responses.200": 8,
		"components.schemas.Dotted.Name":      11,
	} {
		for _, changeType := range []ChangeType{ChangeTypeModified, ChangeTypeAdded} {
			change := Change{Path: path}
			d.populateChangeLocation(&change, changeType)
			assert.Equal(t, line, change.Line, "%s %v", path, changeType)
		}
	}
}
