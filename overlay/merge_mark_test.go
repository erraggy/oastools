package overlay

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"

	"github.com/erraggy/oastools/internal/yamlutil"
	"github.com/erraggy/oastools/parser"
)

// A plain `<<` written as a value is text in an overlay's update and in the
// document it is applied to, and the result written out still holds both.
func TestApplyKeepsAMergeMarkThatIsNoKey(t *testing.T) {
	const overlay = `
overlay: 1.0.0
info: {title: <<, version: "1"}
actions:
  - target: $.components.schemas.Shift
    description: <<
    update:
      default: <<
      enum: [<<, a]
      example:
        op: <<
        ops:
          - <<
          - [<<]
  - target: $.components.schemas.Old
    update:
      x-kept: {<<: {from: merged}, own: <<}
`
	const spec = `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Shift: {type: string}
    Old:
      type: string
      default: <<
      enum:
        - <<
        - ">>"
`
	o, err := ParseOverlay([]byte(overlay))
	require.NoError(t, err)
	assert.Equal(t, "<<", o.Info.Title)
	require.Len(t, o.Actions, 2)
	assert.Equal(t, "<<", o.Actions[0].Description)
	shift := map[string]any{
		"default": "<<",
		"enum":    []any{"<<", "a"},
		"example": map[string]any{"op": "<<", "ops": []any{"<<", []any{"<<"}}},
	}
	assert.Equal(t, shift, o.Actions[0].Update)
	kept := map[string]any{"from": "merged", "own": "<<"}
	assert.Equal(t, map[string]any{"x-kept": kept}, o.Actions[1].Update, "a key written << still merges")

	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	require.NoError(t, err)
	require.Empty(t, parsed.Errors)
	result, err := ApplyWithOptions(WithSpecParsed(*parsed), WithOverlayParsed(o))
	require.NoError(t, err)
	assert.Equal(t, 2, result.ActionsApplied)

	shift["type"] = "string"
	want := map[string]any{
		"Shift": shift,
		"Old":   map[string]any{"type": "string", "default": "<<", "enum": []any{"<<", ">>"}, "x-kept": kept},
	}
	schemas := func(t *testing.T, doc any) any {
		t.Helper()
		root, ok := doc.(map[string]any)
		require.True(t, ok, "%T", doc)
		components, ok := root["components"].(map[string]any)
		require.True(t, ok, "%T", root["components"])
		return components["schemas"]
	}
	assert.Equal(t, want, schemas(t, result.Document))

	written, err := yamlutil.Marshal(result.Document)
	require.NoError(t, err)
	var again map[string]any
	var root yaml.Node
	require.NoError(t, yamlutil.ReadNode(written, &root))
	require.NoError(t, yamlutil.DecodeMap(&root, &again))
	assert.Equal(t, want, schemas(t, again), "written as\n%s", written)
}
