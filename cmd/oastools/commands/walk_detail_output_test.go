package commands

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

const walkDetailSpec = `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      operationId: getA
      parameters:
        - {name: limit, in: query, schema: {type: integer}}
      responses:
        "200": {description: ok}
  /b:
    post:
      operationId: postB
      parameters:
        - {name: dry-run, in: query, schema: {type: boolean}}
      responses:
        "201": {description: made}
components:
  schemas:
    One: {type: string, description: "two\nlines"}
    Two: {type: object}
  securitySchemes:
    basic: {type: http, scheme: basic}
    key: {type: apiKey, in: header, name: X-Key}
`

// walkDetailCases has, for each subcommand, the key that tells its two matches
// in walkDetailSpec apart, their values, and a filter that leaves the second.
var walkDetailCases = []struct {
	subcommand, key string
	want            []any
	filter          []string
}{
	{"operations", "path", []any{"/a", "/b"}, []string{"--method", "post"}},
	{"parameters", "path", []any{"/a", "/b"}, []string{"--name", "dry-run"}},
	{"paths", "path", []any{"/a", "/b"}, []string{"--path", "/b"}},
	{"responses", "statusCode", []any{"200", "201"}, []string{"--status", "201"}},
	{"schemas", "name", []any{"One", "Two"}, []string{"--name", "Two"}},
	{"security", "name", []any{"basic", "key"}, []string{"--name", "key"}},
}

func writeWalkDetailSpec(t *testing.T) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "api.yaml")
	require.NoError(t, os.WriteFile(file, []byte(walkDetailSpec), 0o600))
	return file
}

// Detail output is one JSON array or one YAML sequence, with one match too.
func TestWalkDetailIsOneDocument(t *testing.T) {
	file := writeWalkDetailSpec(t)
	decoders := map[string]func([]byte, any) error{
		FormatJSON: json.Unmarshal,
		FormatYAML: func(data []byte, v any) error { return yaml.Unmarshal(data, v) },
	}

	for _, tt := range walkDetailCases {
		for format, decode := range decoders {
			for name, filter := range map[string][]string{"every match": nil, "one match": tt.filter} {
				t.Run(tt.subcommand+"/"+format+"/"+name, func(t *testing.T) {
					args := []string{tt.subcommand, "--detail", "--format", format}
					if tt.subcommand == "schemas" {
						args = append(args, "--component")
					}
					want := tt.want
					if filter != nil {
						args, want = append(args, filter...), want[1:]
					}

					output := captureStdout(t, func() { require.NoError(t, HandleWalk(append(args, file))) })

					var nodes []map[string]any
					require.NoError(t, decode([]byte(output), &nodes), output)
					got := make([]any, 0, len(nodes))
					for _, node := range nodes {
						got = append(got, node[tt.key])
					}
					assert.ElementsMatch(t, want, got)
				})
			}
		}
	}
}

// The array is laid out as json.MarshalIndent lays out the whole of it.
func TestWalkDetailJSONIsIndentedAsOneArray(t *testing.T) {
	file := writeWalkDetailSpec(t)
	output := captureStdout(t, func() {
		require.NoError(t, HandleWalk([]string{"operations", "--detail", "--format", "json", file}))
	})

	var nodes []json.RawMessage
	require.NoError(t, json.Unmarshal([]byte(output), &nodes))
	want, err := json.MarshalIndent(nodes, "", "  ")
	require.NoError(t, err)
	assert.Equal(t, string(want)+"\n", output)
}

// What follows the file is not read as a flag, so it is refused, not ignored.
func TestWalkTakesExactlyOneFile(t *testing.T) {
	file := writeWalkDetailSpec(t)
	for _, tt := range walkDetailCases {
		t.Run(tt.subcommand, func(t *testing.T) {
			required := "walk " + tt.subcommand + " requires exactly one file path, URL, or '-' for stdin"

			err := HandleWalk(append([]string{tt.subcommand, file}, tt.filter...))
			assert.EqualError(t, err, required+"; write "+tt.filter[0]+" before "+file)

			assert.EqualError(t, HandleWalk([]string{tt.subcommand, file, "extra.yaml"}), required)
			assert.EqualError(t, HandleWalk([]string{tt.subcommand, file, "-"}), required)
			assert.EqualError(t, HandleWalk([]string{tt.subcommand}), required)
		})
	}
}

// The view of a node is made once those before it are written, so that the paths of
// all the nodes are not held at once.
func TestWalkDetailMakesEachViewAsItIsWritten(t *testing.T) {
	for _, format := range []string{FormatText, FormatJSON, FormatYAML} {
		t.Run(format, func(t *testing.T) {
			var out bytes.Buffer
			var made []string
			view := func(name string) map[string]string {
				for _, before := range made {
					assert.Contains(t, out.String(), before, "%s is made before %s is written", name, before)
				}
				made = append(made, name)
				return map[string]string{"name": name}
			}
			nodes := []string{"first", "second", "third"}
			require.NoError(t, renderDetails(&out, nodes, view, format))
			assert.Equal(t, nodes, made)
		})
	}
}
