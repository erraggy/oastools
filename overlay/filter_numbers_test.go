package overlay

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// An action's filter reads the integer the document writes as that integer,
// however large, so an update reaches it and a comparison with itself does not
// remove it.
func TestFilterOnLargeIntegers(t *testing.T) {
	const fromYAML = `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
x-tenants:
  - {id: 9007199254740993, name: first}
  - {id: 1234567890123456789, name: second}
  - {id: 7, name: third}
`
	const fromJSON = `{
  "openapi": "3.0.3",
  "info": {"title": "t", "version": "1"},
  "paths": {},
  "x-tenants": [
    {"id": 9007199254740993, "name": "first"},
    {"id": 1234567890123456789, "name": "second"},
    {"id": 7, "name": "third"}
  ]
}`
	for _, tc := range []struct {
		name, filter string
		removed      []string
	}{
		{"equal", "@.id == 1234567890123456789", []string{"second"}},
		{"equal just past 2^53", "@.id == 9007199254740993", []string{"first"}},
		{"not equal", "@.id != 1234567890123456789", []string{"first", "third"}},
		{"less than itself", "@.id < 1234567890123456789", []string{"first", "third"}},
		{"greater than itself", "@.id > 9007199254740993", []string{"second"}},
		{"at most itself", "@.id <= 9007199254740993", []string{"first", "third"}},
		{"at least itself", "@.id >= 1234567890123456789", []string{"second"}},
		{"greater than the largest", "@.id > 1234567890123456789", nil},
		{"a small number", "@.id == 7", []string{"third"}},
		{"a string", "@.id <= '7'", nil},
	} {
		for format, spec := range map[string]string{"YAML": fromYAML, "JSON": fromJSON} {
			t.Run(tc.name+", "+format, func(t *testing.T) {
				parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
				require.NoError(t, err)
				changes, err := ParseOverlay([]byte(`
overlay: 1.0.0
info: {title: t, version: "1"}
actions:
  - target: "$.x-tenants[?(` + tc.filter + `)]"
    remove: true
`))
				require.NoError(t, err)
				result, err := ApplyWithOptions(WithSpecParsed(*parsed), WithOverlayParsed(changes))
				require.NoError(t, err)
				doc, ok := result.Document.(map[string]any)
				require.True(t, ok, "%T", result.Document)
				tenants, ok := doc["x-tenants"].([]any)
				require.True(t, ok)
				kept := map[any]bool{}
				for _, tenant := range tenants {
					kept[tenant.(map[string]any)["name"]] = true
				}
				removed := make([]string, 0, 3)
				for _, name := range []string{"first", "second", "third"} {
					if !kept[name] {
						removed = append(removed, name)
					}
				}
				assert.ElementsMatch(t, tc.removed, removed)
			})
		}
	}
}
