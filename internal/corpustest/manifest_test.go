package corpustest

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const validManifest = `[
  {
    "name": "Small",
    "filename": "small.json",
    "oasVersion": "3.1.0",
    "format": "json",
    "sizeBytes": 10,
    "sha256": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
    "url": "https://example.com/small.json",
    "vendored": true,
    "license": "Apache-2.0",
    "large": false,
    "expectedValid": true,
    "expectedErrors": 0
  },
  {
    "name": "Big",
    "filename": "big.yaml",
    "oasVersion": "2.0",
    "format": "yaml",
    "sizeBytes": 20,
    "sha256": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
    "repo": "owner/repo",
    "ref": "main",
    "path": "api/big.yaml",
    "commit": "1111111111111111111111111111111111111111",
    "vendored": false,
    "license": "MIT",
    "large": true,
    "expectedValid": false,
    "expectedErrors": 3,
    "note": "A note."
  }
]
`

func TestParseManifest_Valid(t *testing.T) {
	sources, err := parseManifest([]byte(validManifest), true)
	require.NoError(t, err)
	require.Len(t, sources, 2)

	small := sources[0].specInfo()
	assert.Equal(t, "https://example.com/small.json", small.URL)
	assert.Empty(t, small.Commit)
	assert.True(t, small.Vendored)

	big := sources[1].specInfo()
	assert.Equal(t, "https://raw.githubusercontent.com/owner/repo/1111111111111111111111111111111111111111/api/big.yaml", big.URL)
	assert.True(t, big.IsLarge)
	assert.Equal(t, 3, big.ExpectedErrors)
	assert.Equal(t, int64(20), big.SizeBytes)
}

func TestEncodeManifest_RoundTrips(t *testing.T) {
	for name, data := range map[string][]byte{
		"fixture":      []byte(validManifest),
		"sources.json": embeddedManifest,
	} {
		t.Run(name, func(t *testing.T) {
			sources, err := parseManifest(data, true)
			require.NoError(t, err)
			encoded, err := encodeManifest(sources)
			require.NoError(t, err)
			assert.Equal(t, string(data), string(encoded))
		})
	}
}

func TestParseManifest_Invalid(t *testing.T) {
	tests := []struct {
		name    string
		find    string
		replace string
		want    string
	}{
		{"unknown field", `"note": "A note."`, `"notes": "A note."`, "unknown field"},
		{"url and repo", `"repo": "owner/repo",`, `"repo": "owner/repo", "url": "https://example.com/x",`, "names both url and a repository"},
		{"http url", `"url": "https://example.com/small.json"`, `"url": "http://example.com/small.json"`, "is not https"},
		{"short commit", `"commit": "1111111111111111111111111111111111111111"`, `"commit": "1111"`, "commit"},
		{"bad sha256", `"sha256": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"`, `"sha256": "AA"`, "sha256"},
		{"duplicate name", `"name": "Big"`, `"name": "Small"`, "duplicate name Small"},
		{"duplicate filename", `"filename": "big.yaml"`, `"filename": "small.json"`, "duplicate filename"},
		{"format mismatch", `"format": "yaml"`, `"format": "json"`, "format json with extension"},
		{"unknown format", `"format": "yaml"`, `"format": "toml"`, "neither json nor yaml"},
		{"name not identifier", `"name": "Big"`, `"name": "big-one"`, "not an exported Go identifier"},
		{"filename with directory", `"filename": "big.yaml"`, `"filename": "../big.yaml"`, "not a plain file name"},
		{"repo option", `"repo": "owner/repo"`, `"repo": "-x/repo"`, "is not owner/name"},
		{"ref option", `"ref": "main"`, `"ref": "--upload-pack"`, "is not a branch name"},
		{"absolute path", `"path": "api/big.yaml"`, `"path": "/api/big.yaml"`, "not relative"},
		{"parent in path", `"path": "api/big.yaml"`, `"path": "api/../big.yaml"`, "not relative"},
		{"parent in ref", `"ref": "main"`, `"ref": "a..b"`, "is not a branch name"},
		{"parent in repo", `"repo": "owner/repo"`, `"repo": "owner/re..po"`, "is not owner/name"},
		{"hidden filename", `"filename": "big.yaml"`, `"filename": ".big.yaml"`, "not a plain file name"},
		{"filenames differ in case", `"filename": "big.yaml"`, `"filename": "Small.json"`, "filenames small.json and Small.json differ only in case"},
		{"unsorted", `"sizeBytes": 20`, `"sizeBytes": 5`, "is listed after the larger"},
		{"valid with errors", `"expectedErrors": 0`, `"expectedErrors": 2`, "expectedValid true with expectedErrors 2"},
		{"invalid without errors", `"expectedErrors": 3`, `"expectedErrors": 0`, "expectedValid false with expectedErrors 0"},
		{"no license", `"license": "MIT"`, `"license": ""`, "license is empty"},
		{"trailing data", "]\n", "]\n[]", "data after its array"},
		{"empty", validManifest, "[]", "no entries"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data := replaceOnce(t, validManifest, tt.find, tt.replace)
			_, err := parseManifest([]byte(data), true)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.want)
		})
	}
}

func TestParseManifest_SharedBranchSharesCommit(t *testing.T) {
	sources, err := parseManifest([]byte(validManifest), true)
	require.NoError(t, err)
	second := sources[1]
	second.Name = "Bigger"
	second.Filename = "bigger.yaml"
	second.SizeBytes = 30
	second.Commit = "2222222222222222222222222222222222222222"
	err = checkManifest(append(sources, second), true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "pins owner/repo@main at 2222222222222222222222222222222222222222")
}

func TestParseManifest_PinsOptionalForUpdate(t *testing.T) {
	data := replaceOnce(t, validManifest, `"commit": "1111111111111111111111111111111111111111",`, ``)
	data = replaceOnce(t, data, `"sha256": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",`, ``)
	data = replaceOnce(t, data, `"oasVersion": "2.0",`, ``)
	data = replaceOnce(t, data, `"sizeBytes": 10,`, `"sizeBytes": 50,`)

	_, err := parseManifest([]byte(data), false)
	require.NoError(t, err)

	_, err = parseManifest([]byte(data), true)
	require.Error(t, err)
	for _, want := range []string{"commit", "sha256", "oasVersion is empty", "is listed after the larger"} {
		assert.Contains(t, err.Error(), want)
	}
}

func TestDocumentVersion(t *testing.T) {
	tests := []struct {
		name   string
		format string
		doc    string
		want   string
	}{
		{"json first key", "json", `{"openapi": "3.1.0", "info": {}}`, "3.1.0"},
		{"json after nested values", "json", `{"info": {"openapi": "no"}, "x": [1, {"swagger": "no"}], "swagger": "2.0"}`, "2.0"},
		{"yaml plain", "yaml", `
info:
  openapi: nested
openapi: 3.0.4
`, "3.0.4"},
		{"yaml quoted value and comment", "yaml", `swagger: "2.0" # Swagger
info: {}
`, "2.0"},
		{"yaml quoted key", "yaml", `'openapi': '3.2.0'
`, "3.2.0"},
		{"yaml comment after a tab", "yaml", "openapi: 3.1.0\t# version\ninfo: {}\n", "3.1.0"},
		{"yaml hash inside the value", "yaml", "openapi: 3.1.0#x # version\n", "3.1.0#x"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := documentVersion([]byte(tt.doc), tt.format)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestDocumentVersion_Missing(t *testing.T) {
	tests := []struct {
		name   string
		format string
		doc    string
	}{
		{"json no key", "json", `{"info": {"openapi": "3.1.0"}}`},
		{"json array", "json", `[]`},
		{"json number version", "json", `{"openapi": 3}`},
		{"yaml nested only", "yaml", `
info:
  openapi: 3.1.0
`},
		{"yaml block value", "yaml", `openapi:
  - 3.1.0
`},
		{"yaml no space after colon", "yaml", `openapi:3.0.0
`},
		{"json empty version", "json", `{"openapi": ""}`},
		{"yaml empty quoted version", "yaml", `openapi: ""
`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := documentVersion([]byte(tt.doc), tt.format)
			assert.Error(t, err)
		})
	}
}

func TestParseLsRemote(t *testing.T) {
	head := "0123456789abcdef0123456789abcdef01234567"
	got, err := parseLsRemote([]byte(head+"\trefs/heads/main\n"+
		"89abcdef0123456789abcdef0123456789abcdef\trefs/heads/x/refs/heads/main\n"), "refs/heads/main")
	require.NoError(t, err)
	assert.Equal(t, head, got)

	_, err = parseLsRemote(nil, "refs/heads/main")
	assert.ErrorContains(t, err, "printed 0 heads")

	_, err = parseLsRemote([]byte("nothex\trefs/heads/main\n"), "refs/heads/main")
	assert.ErrorContains(t, err, "not a commit")
}

func replaceOnce(t *testing.T, s, find, replace string) string {
	t.Helper()
	require.Equal(t, 1, strings.Count(s, find), "fixture should contain %q exactly once", find)
	return strings.Replace(s, find, replace, 1)
}

func TestLoadManifest(t *testing.T) {
	t.Run("the committed manifest is ready", func(t *testing.T) {
		require.NoError(t, manifestErr)
		require.NoError(t, manifestReady(manifestErr))
		assert.Len(t, Corpus, len(manifest))
	})

	t.Run("an entry without pins loads and is reported", func(t *testing.T) {
		sources, err := parseManifest([]byte(validManifest), true)
		require.NoError(t, err)
		sources[0].SHA256 = ""
		raw, err := encodeManifest(sources)
		require.NoError(t, err)

		got, err := loadManifest(raw)
		assert.Len(t, got, len(sources))
		require.ErrorContains(t, err, sources[0].Name)
		assert.ErrorContains(t, manifestReady(err), "make corpus-update")
	})

	t.Run("a manifest that cannot be decoded panics", func(t *testing.T) {
		assert.Panics(t, func() { _, _ = loadManifest([]byte("{")) })
	})
}
