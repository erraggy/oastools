package parser

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// parseBesideFiles parses spec with references resolved, once with files beside it
// and once with them on a server. EXT in spec stands for where they are.
func parseBesideFiles(t *testing.T, spec string, files map[string]string, check func(t *testing.T, result *ParseResult)) {
	t.Helper()
	parse := func(t *testing.T, dir, ext string, opts ...Option) {
		t.Helper()
		path := filepath.Join(dir, "main.yaml")
		require.NoError(t, os.WriteFile(path, []byte(strings.ReplaceAll(spec, "EXT", ext)), 0o600))
		result, err := ParseWithOptions(append(opts, WithFilePath(path), WithResolveRefs(true))...)
		require.NoError(t, err)
		check(t, result)
	}
	t.Run("file", func(t *testing.T) {
		dir := t.TempDir()
		for name, content := range files {
			require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600))
		}
		parse(t, dir, ".")
	})
	t.Run("url", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = fmt.Fprint(w, files[r.URL.Path[1:]])
		}))
		defer server.Close()
		parse(t, t.TempDir(), server.URL, WithResolveHTTPRefs(true))
	})
}

// TestExternalDocumentKeysAreReadAsText checks that a file or URL a $ref names
// keeps each key as it is written, as the main document does, and that a pointer
// can lead through one.
func TestExternalDocumentKeysAreReadAsText(t *testing.T) {
	parseBesideFiles(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /pets:
    $ref: "EXT/pets.yaml"
components:
  schemas:
    Word: {$ref: "EXT/schemas.yaml#/Null"}
    Tilde: {$ref: "EXT/schemas.yaml#/~0"}
    Version: {$ref: "EXT/schemas.yaml#/1.10"}
  responses:
    OK: {$ref: "EXT/pets.yaml#/get/responses/200"}
`, map[string]string{
		"pets.yaml": `
get:
  responses:
    200:
      description: ok
      content:
        application/json:
          schema: {type: string}
`,
		"schemas.yaml": `
Null: {type: string, description: the word}
~: {type: string, description: the tilde}
1.10: {type: string, description: the version}
`,
	}, func(t *testing.T, result *ParseResult) {
		assert.Empty(t, result.Errors)
		assert.Empty(t, result.Warnings)
		_, err := json.Marshal(result.Data)
		require.NoError(t, err)

		doc := result.Document.(*OAS3Document)
		responses := doc.Paths["/pets"].Get.Responses
		require.NotNil(t, responses)
		require.Contains(t, responses.Codes, "200")
		assert.Equal(t, "ok", responses.Codes["200"].Description)
		assert.Equal(t, "ok", doc.Components.Responses["OK"].Description)
		assert.Equal(t, "the word", doc.Components.Schemas["Word"].Description)
		assert.Equal(t, "the tilde", doc.Components.Schemas["Tilde"].Description)
		assert.Equal(t, "the version", doc.Components.Schemas["Version"].Description)
	})
}

// TestExternalDocumentWithAnEmptyKeyIsRefused checks that a key with no text, which
// the main document may not hold either, is named and not dropped.
func TestExternalDocumentWithAnEmptyKeyIsRefused(t *testing.T) {
	parseBesideFiles(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Pet: {$ref: "EXT/schemas.yaml#/Pet"}
`, map[string]string{
		"schemas.yaml": "Pet: {type: string}\n!!null \"\": {type: integer}\n",
	}, func(t *testing.T, result *ParseResult) {
		require.Len(t, result.Warnings, 1)
		assert.Contains(t, result.Warnings[0], "empty YAML mapping key at line 2, column 1")
	})
}
