package converter

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"

	"github.com/erraggy/oastools/parser"
)

// An explicit empty prefixItems constrains no tuple positions. The keyword
// itself is unavailable before OAS 3.1, so a down-conversion must remove it
// without dropping the items schema, extensions, or producing a loss warning.
func TestConvertDropsEmptyPrefixItems(t *testing.T) {
	const spec = `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    A: {type: array, prefixItems: []}
    B: {type: array, prefixItems: [], items: {type: string}, x-note: kept}
`
	for _, target := range []string{"3.0.3", "2.0"} {
		t.Run(target, func(t *testing.T) {
			pr, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
			require.NoError(t, err)
			require.Empty(t, pr.Errors)
			result, err := ConvertWithOptions(WithParsed(*pr), WithTargetVersion(target))
			require.NoError(t, err)
			require.True(t, result.Success)
			assert.Zero(t, result.WarningCount, "%+v", result.Issues)
			for _, format := range []struct {
				name  string
				write func(any) ([]byte, error)
			}{{"json", json.Marshal}, {"yaml", yaml.Marshal}} {
				t.Run(format.name, func(t *testing.T) {
					written, err := format.write(result.Document)
					require.NoError(t, err)
					var doc map[string]any
					require.NoError(t, yaml.Unmarshal(written, &doc))
					var schemas map[string]any
					if target == "2.0" {
						schemas = doc["definitions"].(map[string]any)
					} else {
						schemas = doc["components"].(map[string]any)["schemas"].(map[string]any)
					}
					for _, name := range []string{"A", "B"} {
						schema := schemas[name].(map[string]any)
						assert.NotContains(t, schema, "prefixItems", "%s: %s", name, written)
						assert.Equal(t, "array", schema["type"])
					}
					b := schemas["B"].(map[string]any)
					assert.Equal(t, "kept", b["x-note"])
					assert.Equal(t, map[string]any{"type": "string"}, b["items"])
				})
			}
		})
	}
}
