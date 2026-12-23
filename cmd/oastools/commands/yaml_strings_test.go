package commands

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"

	"github.com/erraggy/oastools/parser"
)

// TestWrittenYAMLCanBeReadBack writes strings whose first line of text begins
// with a tab or a space through each command that writes a document.
func TestWrittenYAMLCanBeReadBack(t *testing.T) {
	dir := t.TempDir()
	file := func(name, text string) string {
		path := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(path, []byte(text), 0o600))
		return path
	}
	source := file("source.yaml", `
openapi: 3.1.0
info:
  title: t
  version: "1"
  description: "\t\nDate and time."
tags:
  - name: a
    description: "  first\nsecond"
paths:
  /a:
    get:
      description: "\n    code\ntext"
      security: []
      responses:
        "200":
          description: "\n  indented\nback"
`)
	other := file("other.yaml", `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /b:
    get:
      responses:
        "200": {description: ok}
`)
	overlay := file("overlay.yaml", `
overlay: 1.0.0
info: {title: t, version: "1"}
actions:
  - target: $.info
    update: {x-note: "\t\nnote"}
`)
	tests := []struct {
		name string
		run  func(args []string) error
		args []string
	}{
		{"convert", HandleConvert, []string{"-q", "-t", "3.2.0", source}},
		{"fix", HandleFix, []string{"-q", source}},
		{"join", HandleJoin, []string{"-q", source, other}},
		{"overlay", HandleOverlay, []string{"apply", "-q", "--spec", source, overlay}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			output := filepath.Join(dir, tt.name+"-out.yaml")
			at := len(tt.args) - 1
			if tt.name == "join" {
				at--
			}
			args := append(append(append([]string{}, tt.args[:at]...), "-o", output), tt.args[at:]...)
			require.NoError(t, tt.run(args))

			result, err := parser.ParseWithOptions(parser.WithFilePath(output))
			require.NoError(t, err)
			require.Empty(t, result.Errors)
			document, ok := result.OAS3Document()
			require.True(t, ok)
			assert.Equal(t, "\t\nDate and time.", document.Info.Description)
			require.Len(t, document.Tags, 1)
			assert.Equal(t, "  first\nsecond", document.Tags[0].Description)
			operation := document.Paths["/a"].Get
			assert.Equal(t, "\n    code\ntext", operation.Description)
			assert.Equal(t, "\n  indented\nback", operation.Responses.Codes["200"].Description)
			if tt.name == "overlay" {
				assert.Equal(t, "\t\nnote", document.Info.Extra["x-note"])
			}
		})
	}
}

// TestStructuredOutputCanBeReadBack covers the commands that write a part of a
// document or a report on it.
func TestStructuredOutputCanBeReadBack(t *testing.T) {
	spec := func(description string) string {
		path := filepath.Join(t.TempDir(), "api.yaml")
		require.NoError(t, os.WriteFile(path, []byte(`
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a:
    get:
      description: `+description+`
      responses:
        "200": {description: ok}
x-note: `+description+`
`), 0o600))
		return path
	}
	tests := []struct {
		name string
		run  func(args []string) error
		args []string
	}{
		{"walk", HandleWalk, []string{"operations", "-q", "--detail", "--format", "yaml", spec(`"\t\nb"`)}},
		{"diff", HandleDiff, []string{"--format", "yaml", spec("a"), spec(`"\t\nb"`)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var err error
			output := captureStdout(t, func() { err = tt.run(tt.args) })
			require.NoError(t, err)
			var got any
			require.NoError(t, yaml.Unmarshal([]byte(output), &got), "%s", output)
			assert.True(t, holds(got, "\t\nb"), "%s", output)
		})
	}
}

// holds reports whether want is a value anywhere in tree.
func holds(tree any, want string) bool {
	switch tree := tree.(type) {
	case map[string]any:
		for _, value := range tree {
			if holds(value, want) {
				return true
			}
		}
	case []any:
		return slices.ContainsFunc(tree, func(item any) bool { return holds(item, want) })
	}
	return tree == want
}
