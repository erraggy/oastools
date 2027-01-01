package parser

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

// An unquoted date is the text written, wherever it stands: OpenAPI allows the tags
// of the JSON schema ruleset, which has none for a date. It became a time.Time in a
// field that holds any value, and was written back as a date-time (#613).
func TestDateIsReadAsTheTextWritten(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "other.yaml"),
		[]byte("E: {type: string, example: 2024-07-01}\n"), 0o600))
	path := filepath.Join(dir, "openapi.yaml")
	require.NoError(t, os.WriteFile(path, []byte(`openapi: 3.0.3
info: {title: &d 2024-01-01, version: 2024-02-02}
x-base: &base {default: 2024-03-03, 2024-04-04: kept}
x-time: 2001-12-14t21:59:43.10-05:00
x-tagged: !!timestamp 2024-05-05
x-list: [2024-06-06, {at: 2024-06-07}]
paths: {}
components:
  schemas:
    A: {type: string, example: *d, enum: [2024-01-01, "2024-04-01"]}
    B: {<<: *base, type: string}
    C: {$ref: 'other.yaml#/E'}
`), 0o600))

	for name, opts := range map[string][]Option{
		"plain":      nil,
		"resolved":   {WithResolveRefs(true)},
		"ordered":    {WithPreserveOrder(true)},
		"source map": {WithSourceMap(true)},
	} {
		t.Run(name, func(t *testing.T) {
			result, err := ParseWithOptions(append(opts, WithFilePath(path))...)
			require.NoError(t, err)
			assert.Empty(t, result.Errors)
			assert.Empty(t, result.Warnings)
			doc, ok := result.OAS3Document()
			require.True(t, ok)

			assert.Equal(t, "2024-01-01", doc.Info.Title)
			assert.Equal(t, "2024-02-02", doc.Info.Version)
			assert.Equal(t, "2001-12-14t21:59:43.10-05:00", doc.Extra["x-time"])
			assert.Equal(t, "2024-05-05", doc.Extra["x-tagged"])
			assert.Equal(t, []any{"2024-06-06", map[string]any{"at": "2024-06-07"}}, doc.Extra["x-list"])
			assert.Equal(t, map[string]any{"default": "2024-03-03", "2024-04-04": "kept"}, doc.Extra["x-base"])

			schemas := doc.Components.Schemas
			assert.Equal(t, "2024-01-01", schemas["A"].Example)
			assert.Equal(t, []any{"2024-01-01", "2024-04-01"}, schemas["A"].Enum)
			assert.Equal(t, "2024-03-03", schemas["B"].Default)
			if name == "resolved" {
				assert.Equal(t, "2024-07-01", schemas["C"].Example)
			}

			written, err := result.MarshalOrderedYAML()
			require.NoError(t, err)
			assert.NotContains(t, string(written), "00:00:00")
			var back struct {
				Components struct {
					Schemas map[string]struct {
						Enum []string `yaml:"enum"`
					} `yaml:"schemas"`
				} `yaml:"components"`
			}
			require.NoError(t, yaml.Unmarshal(written, &back))
			assert.Equal(t, []string{"2024-01-01", "2024-04-01"}, back.Components.Schemas["A"].Enum)
		})
	}
}
