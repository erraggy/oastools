package corpustest

import (
	"bufio"
	"fmt"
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

	assert.Equal(t, "https://example.com/small.json", sources[0].downloadURL(rawGitHubBase))
	small := sources[0].specInfo()
	assert.True(t, small.Vendored)

	assert.Equal(t, "https://raw.githubusercontent.com/owner/repo/1111111111111111111111111111111111111111/api/big.yaml", sources[1].downloadURL(rawGitHubBase))
	big := sources[1].specInfo()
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
		{"absolute path", `"path": "api/big.yaml"`, `"path": "/api/big.yaml"`, "not a plain path"},
		{"parent in path", `"path": "api/big.yaml"`, `"path": "api/../big.yaml"`, "not a plain path"},
		{"empty path", `"path": "api/big.yaml"`, `"path": ""`, "not a plain path"},
		{"fragment in path", `"path": "api/big.yaml"`, `"path": "api/v1#2.yaml"`, "not a plain path"},
		{"query in path", `"path": "api/big.yaml"`, `"path": "api/big.yaml?raw=1"`, "not a plain path"},
		{"percent in path", `"path": "api/big.yaml"`, `"path": "api/big%20one.yaml"`, "not a plain path"},
		{"space in path", `"path": "api/big.yaml"`, `"path": "api/big one.yaml"`, "not a plain path"},
		{"tab in path", `"path": "api/big.yaml"`, `"path": "api/big\tone.yaml"`, "not a plain path"},
		{"empty segment in path", `"path": "api/big.yaml"`, `"path": "api//big.yaml"`, "not a plain path"},
		{"trailing slash in path", `"path": "api/big.yaml"`, `"path": "api/big.yaml/"`, "not a plain path"},
		{"dot segment in path", `"path": "api/big.yaml"`, `"path": "api/./big.yaml"`, "not a plain path"},
		{"negative error count", `"expectedErrors": 3`, `"expectedErrors": -1`, "expectedErrors -1 is negative"},
		{"parent in ref", `"ref": "main"`, `"ref": "a..b"`, "is not a branch name"},
		{"parent in repo", `"repo": "owner/repo"`, `"repo": "owner/re..po"`, "is not owner/name"},
		{"hidden filename", `"filename": "big.yaml"`, `"filename": ".big.yaml"`, "not a plain file name"},
		{"filenames differ in case", `"filename": "big.yaml"`, `"filename": "Small.json"`, "filenames small.json and Small.json differ only in case"},
		{"unsorted", `"sizeBytes": 20`, `"sizeBytes": 5`, "is listed after the larger"},
		{"valid with errors", `"expectedErrors": 0`, `"expectedErrors": 2`, "expectedValid true with expectedErrors 2"},
		{"invalid without errors", `"expectedErrors": 3`, `"expectedErrors": 0`, "expectedValid false with expectedErrors 0"},
		{"no license", `"license": "MIT"`, `"license": ""`, "license is empty"},
		{"oasVersion not a version", `"oasVersion": "2.0"`, `"oasVersion": "|"`, `oasVersion "|" is not an OAS version`},
		{"oasVersion with two parts for OAS 3", `"oasVersion": "3.1.0"`, `"oasVersion": "3.1"`, `oasVersion "3.1" is not an OAS version`},
		{"trailing data", "]\n", "]\n[]", "data after its array"},
		{"trailing bracket", "]\n", "]\n]", "data after its array"},
		{"trailing brace", "]\n", "]\n}", "data after its array"},
		{"names differ in case", `"name": "Big"`, `"name": "SMALL"`, "names Small and SMALL differ only in case"},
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

// TestParseManifest_UpdateSkipsWhatItOverwrites checks that each fault in a
// field update fills, or in a pin update moves, refuses the manifest only when
// the pins are required.
func TestParseManifest_UpdateSkipsWhatItOverwrites(t *testing.T) {
	tests := []struct {
		name string
		data func(t *testing.T) string
		want string
	}{
		{
			name: "malformed commit",
			data: func(t *testing.T) string {
				return replaceOnce(t, validManifest, `"commit": "1111111111111111111111111111111111111111"`, `"commit": "main"`)
			},
			want: `commit "main" is not 40 lowercase hex digits`,
		},
		{
			name: "malformed sha256",
			data: func(t *testing.T) string {
				return replaceOnce(t, validManifest, `"sha256": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"`, `"sha256": "AA"`)
			},
			want: `sha256 "AA" is not 64 lowercase hex digits`,
		},
		{
			name: "one branch at two commits",
			data: func(t *testing.T) string {
				sources, err := parseManifest([]byte(validManifest), true)
				require.NoError(t, err)
				second := sources[1]
				second.Name = "Bigger"
				second.Filename = "bigger.yaml"
				second.SizeBytes = 30
				second.Commit = "2222222222222222222222222222222222222222"
				data, err := encodeManifest(append(sources, second))
				require.NoError(t, err)
				return string(data)
			},
			want: "pins owner/repo@main at 2222222222222222222222222222222222222222",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data := []byte(tt.data(t))
			_, err := parseManifest(data, false)
			require.NoError(t, err)
			_, err = parseManifest(data, true)
			assert.ErrorContains(t, err, tt.want)
		})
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
		{"json pre-release", "json", `{"openapi": "3.1.0-rc1"}`, "3.1.0-rc1"},
		{"yaml comment after a tab", "yaml", "openapi: 3.1.0\t# version\ninfo: {}\n", "3.1.0"},
		{"yaml byte order mark", "yaml", "\uFEFFopenapi: 3.1.0\ninfo: {}\n", "3.1.0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := documentVersion([]byte(tt.doc), tt.format)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

// TestYAMLDocumentVersion_ReadsTheValue checks where yamlDocumentVersion ends
// a value, before documentVersion checks its shape.
func TestYAMLDocumentVersion_ReadsTheValue(t *testing.T) {
	tests := []struct {
		name string
		doc  string
		want string
	}{
		{"hash inside the value", `openapi: 3.1.0#x # version
`, "3.1.0#x"},
		{"hash inside a quoted value", `openapi: "3.0 #1"
`, "3.0 #1"},
		{"hash inside a single-quoted value with a comment", `openapi: '3.0 #1' # version
`, "3.0 #1"},
		{"tag", `openapi: !!str 3.1.0
`, "!!str 3.1.0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := yamlDocumentVersion([]byte(tt.doc))
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestDocumentVersion_RefusesWhatIsNotAVersion(t *testing.T) {
	tests := []struct {
		name   string
		format string
		doc    string
		value  string
	}{
		{"yaml tag", "yaml", `openapi: !!str 3.1.0
`, "!!str 3.1.0"},
		{"yaml anchor", "yaml", `openapi: &v 3.1.0
`, "&v 3.1.0"},
		{"yaml literal block", "yaml", `openapi: |
  3.1.0
`, "|"},
		{"yaml folded block", "yaml", `openapi: >-
  3.1.0
`, ">-"},
		{"yaml flow sequence", "yaml", `openapi: [3.1.0]
`, "[3.1.0]"},
		{"yaml flow mapping", "yaml", `openapi: {v: 3.1.0}
`, "{v: 3.1.0}"},
		{"yaml tilde", "yaml", `openapi: ~
`, "~"},
		{"yaml null", "yaml", `swagger: null
`, "null"},
		{"yaml hash inside the value", "yaml", `openapi: 3.1.0#x
`, "3.1.0#x"},
		{"yaml two parts for OAS 3", "yaml", `openapi: 3.1
`, "3.1"},
		{"yaml four parts", "yaml", `openapi: 3.1.0.1
`, "3.1.0.1"},
		{"json prefix", "json", `{"openapi": "v3.1.0"}`, "v3.1.0"},
		{"json build suffix", "json", `{"openapi": "3.1.0+build"}`, "3.1.0+build"},
		{"json empty pre-release", "json", `{"openapi": "3.1.0-"}`, "3.1.0-"},
		{"json three parts for OAS 2", "json", `{"swagger": "2.0.0"}`, "2.0.0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := documentVersion([]byte(tt.doc), tt.format)
			require.Error(t, err)
			assert.ErrorContains(t, err, fmt.Sprintf("%q is not an OAS version", tt.value))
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
		{"yaml unclosed quote", "yaml", `openapi: "3.0.0
`},
		{"yaml text after a quoted value", "yaml", `openapi: "3.0" 3.1
`},
		{"yaml comment touching a quoted value", "yaml", `openapi: "3.0"#x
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

	// A line longer than the scanner reads ends the scan, which is an error and
	// not an absent head.
	_, err = parseLsRemote([]byte(head+"\trefs/heads/main\n"+strings.Repeat("x", bufio.MaxScanTokenSize+1)), "refs/heads/main")
	assert.ErrorContains(t, err, "reading what git ls-remote printed")
}

func TestCheckManifest_OneBranchOneCommit(t *testing.T) {
	first := "0123456789abcdef0123456789abcdef01234567"
	second := "89abcdef0123456789abcdef0123456789abcdef"
	pair := func(repo, commit string) []source {
		return []source{
			{Name: "A", Repo: "Owner/Repo", Ref: "main", Commit: first},
			{Name: "B", Repo: repo, Ref: "main", Commit: commit},
		}
	}
	const want = "B pins"
	assert.ErrorContains(t, checkManifest(pair("Owner/Repo", second), true), want)
	assert.ErrorContains(t, checkManifest(pair("owner/repo", second), true), want, "a repository name is read ignoring case")
	assert.NotContains(t, checkManifest(pair("owner/repo", first), true).Error(), want)
	assert.NotContains(t, checkManifest(pair("owner/other", second), true).Error(), want)
}

func TestIsDocumentName(t *testing.T) {
	for _, name := range []string{"Petstore", "MicrosoftGraph", "OAS30", "A"} {
		assert.True(t, IsDocumentName(name), name)
	}
	for _, name := range []string{"", "petstore", "Pet-store", "Pet_store", "Pet.txt", "Pét", "9Lives"} {
		assert.False(t, IsDocumentName(name), name)
	}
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

	t.Run("any other fault loads and is reported", func(t *testing.T) {
		for name, data := range map[string]string{
			"valid with errors":             replaceOnce(t, validManifest, `"expectedErrors": 0`, `"expectedErrors": 1`),
			"unknown field":                 replaceOnce(t, validManifest, `"note": "A note."`, `"notes": "A note."`),
			"filenames differ only in case": replaceOnce(t, validManifest, `"filename": "big.yaml"`, `"filename": "Small.json"`),
			"listed out of order":           replaceOnce(t, validManifest, `"sizeBytes": 20`, `"sizeBytes": 5`),
			"data after the array":          validManifest + "[]",
		} {
			t.Run(name, func(t *testing.T) {
				got, err := loadManifest([]byte(data))
				assert.Len(t, got, 2)
				require.Error(t, err)
				assert.ErrorContains(t, manifestReady(err), "sources.json fails its check")
			})
		}
	})

	t.Run("a manifest that cannot be decoded panics", func(t *testing.T) {
		assert.Panics(t, func() { _, _ = loadManifest([]byte("{")) })
		assert.Panics(t, func() { _, _ = loadManifest([]byte(`{"name": "Small"}`)) })
		assert.Panics(t, func() { _, _ = loadManifest([]byte(`[{"sizeBytes": "ten"}]`)) })
	})

	t.Run("a manifest with no entries panics", func(t *testing.T) {
		assert.Panics(t, func() { _, _ = loadManifest([]byte("[]")) })
	})
}
