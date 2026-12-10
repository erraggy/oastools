package parser

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const onDisk = "ON-DISK-VALUE"

func serveDocs(t *testing.T, docs map[string]string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		doc, ok := docs[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(doc))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// projectWith writes a main document whose schemas are the given lines, beside
// files a remote document has no business reading.
func projectWith(t *testing.T, schemas string) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"secret.yaml":   "token: " + onDisk + "\n",
		"sub/deep.json": `{"k":"` + onDisk + `"}`,
		"main.yaml":     "openapi: 3.0.3\ninfo: {title: t, version: \"1\"}\npaths: {}\ncomponents:\n  schemas:\n" + schemas,
	}
	// Names shaped like the refs under test. Windows has no file with a colon.
	if runtime.GOOS != "windows" {
		for _, name := range []string{"file:/secret.yaml", "http:secret.yaml", "urn:x"} {
			files[name] = "token: " + onDisk + "\n"
		}
	}
	for name, body := range files {
		path := filepath.Join(dir, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
		require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
	}
	return filepath.Join(dir, "main.yaml")
}

func resolveHTTPAndFiles(t *testing.T, path string) (string, string) {
	t.Helper()
	result, err := ParseWithOptions(WithFilePath(path), WithResolveRefs(true), WithResolveHTTPRefs(true))
	require.NoError(t, err)
	data, err := json.Marshal(result.Data)
	require.NoError(t, err)
	return string(data), strings.Join(result.Warnings, "\n")
}

// A document reached over HTTP has no location on disk.
func TestRemoteDocumentReadsNoLocalFile(t *testing.T) {
	for name, ref := range map[string]string{
		"relative":       "./secret.yaml",
		"bare":           "secret.yaml",
		"subdirectory":   "sub/deep.json",
		"fragment":       "secret.yaml#/token",
		"file scheme":    "file:/secret.yaml",
		"other scheme":   "urn:x",
		"network path":   "//other.invalid/secret.yaml",
		"parent":         "../secret.yaml",
		"scheme no host": "http:secret.yaml",
	} {
		t.Run(name, func(t *testing.T) {
			srv := serveDocs(t, map[string]string{"/r.yaml": `components:
  schemas:
    Direct: {$ref: '` + ref + `'}
    Nested: {type: object, properties: {p: {$ref: '` + ref + `'}}, allOf: [{$ref: '` + ref + `'}]}
`})
			// Again and Third reach the remote content a second time, through the
			// copy of it the root document holds.
			out, warnings := resolveHTTPAndFiles(t, projectWith(t, `    A: {$ref: '`+srv.URL+`/r.yaml#/components/schemas/Direct'}
    B: {$ref: '`+srv.URL+`/r.yaml#/components/schemas/Nested'}
    Again: {$ref: '#/components/schemas/B'}
    Third: {$ref: '#/components/schemas/A'}
`))
			assert.NotContains(t, out, onDisk)
			assert.NotEmpty(t, warnings)
		})
	}
}

func TestRemoteDocumentRefsResolveAgainstItsOwnURL(t *testing.T) {
	srv := serveDocs(t, map[string]string{
		"/api/v1/r.yaml": `components:
  schemas:
    A: {type: object, properties: {sibling: {$ref: 'secret.yaml'}, up: {$ref: '../common/c.yaml#/C'}, rooted: {$ref: '/top.yaml'}}}
`,
		"/api/v1/secret.yaml": "title: FROM-SIBLING\n",
		"/api/common/c.yaml":  "C: {$ref: 'd.yaml'}\nOther: {title: NOT-ASKED-FOR}\n",
		"/api/common/d.yaml":  "title: FROM-D\n",
		"/top.yaml":           "title: FROM-TOP\n",
	})
	out, warnings := resolveHTTPAndFiles(t, projectWith(t, `    A: {$ref: '`+srv.URL+`/api/v1/r.yaml#/components/schemas/A'}
    Local: {$ref: './secret.yaml'}
`))
	for _, want := range []string{"FROM-SIBLING", "FROM-D", "FROM-TOP"} {
		assert.Contains(t, out, want)
	}
	assert.NotContains(t, out, "NOT-ASKED-FOR", "the fragment picks the target")
	// The root document's own file refs still resolve.
	assert.Contains(t, out, onDisk)
	assert.Empty(t, warnings)
}

// The same holds when the root document was itself fetched from a URL.
func TestReferencedDocumentUnderAURLRootUsesItsOwnURL(t *testing.T) {
	var base string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		docs := map[string]string{
			"/main.yaml":     "openapi: 3.0.3\ninfo: {title: t, version: \"1\"}\npaths: {}\ncomponents:\n  schemas:\n    A: {$ref: '" + base + "/sub/r.yaml#/A'}\n",
			"/sub/r.yaml":    "A: {$ref: 'leaf.yaml'}\n",
			"/sub/leaf.yaml": "title: FROM-SUB\n",
			"/leaf.yaml":     "title: FROM-ROOT-DIR\n",
		}
		_, _ = w.Write([]byte(docs[r.URL.Path]))
	}))
	t.Cleanup(srv.Close)
	base = srv.URL

	out, _ := resolveHTTPAndFiles(t, srv.URL+"/main.yaml")
	assert.Contains(t, out, "FROM-SUB")
	assert.NotContains(t, out, "FROM-ROOT-DIR")
}

func TestRemoteRefInAListResolvesAgainstItsOwnURL(t *testing.T) {
	srv := serveDocs(t, map[string]string{
		"/d/r.yaml":    "A: {allOf: [{$ref: 'leaf.yaml'}]}\n",
		"/d/leaf.yaml": "title: FROM-LEAF\n",
	})
	out, warnings := resolveHTTPAndFiles(t, projectWith(t, "    A: {$ref: '"+srv.URL+"/d/r.yaml#/A'}\n"))
	assert.Contains(t, out, "FROM-LEAF")
	assert.Empty(t, warnings)
}

// A refusal belongs to the ref a remote document wrote, not to every ref spelled
// the same way.
func TestRemoteRefusalLeavesTheRootsOwnRefAlone(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fixture is a file with a colon in its name")
	}
	srv := serveDocs(t, map[string]string{"/r.yaml": "A: {$ref: 'urn:x'}\n"})
	path := projectWith(t, "    A: {$ref: '"+srv.URL+"/r.yaml#/A'}\n    B: {$ref: 'urn:x'}\n")
	for range 20 {
		out, warnings := resolveHTTPAndFiles(t, path)
		assert.Contains(t, out, `"B":{"token":"`+onDisk+`"}`)
		assert.Contains(t, warnings, "cannot refer to urn:x")
	}
}
