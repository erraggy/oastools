package overlay

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// != null selects an object that lacks the member too, so asking for the
// member by name is how an overlay finds the objects that have it.
func TestFilterSelectsByWhetherAMemberIsThere(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /object: {x-k: {a: 1}, get: {responses: {"200": {description: ok}}}}
  /null: {x-k: null, get: {responses: {"200": {description: ok}}}}
  /missing: {get: {responses: {"200": {description: ok}}}}
`)))
	require.NoError(t, err)

	for filter, want := range map[string][]string{
		"@.x-k":                  {"$['paths']['/null']", "$['paths']['/object']"},
		"!@.x-k":                 {"$['paths']['/missing']"},
		"@.x-k && @.x-k != null": {"$['paths']['/object']"},
	} {
		o, err := ParseOverlay([]byte(`
overlay: 1.0.0
info: {title: o, version: "1"}
actions:
  - {target: "$.paths[?` + filter + `]", remove: true}
`))
		require.NoError(t, err, filter)

		preview, err := DryRunWithOptions(WithSpecParsed(*parsed), WithOverlayParsed(o))
		require.NoError(t, err, filter)
		require.Len(t, preview.Changes, 1, filter)
		assert.Equal(t, want, preview.Changes[0].MatchedPaths, filter)

		result, err := ApplyWithOptions(WithSpecParsed(*parsed), WithOverlayParsed(o))
		require.NoError(t, err, filter)
		assert.Len(t, result.Document.(map[string]any)["paths"], 3-len(want), filter)
	}
}
