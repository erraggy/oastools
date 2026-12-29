package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSuggestCommand(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		// Typos within edit distance 2
		{"valiate", "validate"},
		{"validat", "validate"},
		{"vlidate", "validate"},
		{"conert", "convert"},
		{"convrt", "convert"},
		{"genrate", "generate"},
		{"generae", "generate"},
		{"dif", "diff"},
		{"prase", "parse"},
		{"parce", "parse"},
		{"joi", "join"},
		{"fixx", "fix"},
		{"overla", "overlay"},
		{"versio", "version"},
		{"hep", "help"},

		// Too far - no suggestion (distance > 2)
		{"xyz", ""},
		{"foobar", ""},
		{"validatation", ""},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got := suggestCommand(tt.input)
			assert.Equal(t, tt.expected, got)
		})
	}
}

const mainInSubprocess = "OASTOOLS_TEST_MAIN_ARGS"

// TestMainInSubprocess is the process runMain starts. It does nothing in an
// ordinary test run.
func TestMainInSubprocess(t *testing.T) {
	encoded := os.Getenv(mainInSubprocess)
	if encoded == "" {
		return
	}
	var args []string
	require.NoError(t, json.Unmarshal([]byte(encoded), &args))
	os.Args = append([]string{"oastools"}, args...)
	main()
	os.Exit(0)
}

// runMain runs the CLI with args in a process of its own and returns what it
// wrote to stderr and its exit status.
func runMain(t *testing.T, args ...string) (string, int) {
	t.Helper()
	encoded, err := json.Marshal(args)
	require.NoError(t, err)
	cmd := exec.Command(os.Args[0], "-test.run=^TestMainInSubprocess$")
	cmd.Env = append(os.Environ(), mainInSubprocess+"="+string(encoded))
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	err = cmd.Run()
	if err == nil {
		return stderr.String(), 0
	}
	var exit *exec.ExitError
	require.ErrorAs(t, err, &exit, "stderr: %s", stderr.String())
	return stderr.String(), exit.ExitCode()
}

// TestErrorLine_EscapesDocumentText covers the error every command can end
// with: it quotes the document, here the version the document declares.
func TestErrorLine_EscapesDocumentText(t *testing.T) {
	dir := t.TempDir()
	spec := filepath.Join(dir, "version.yaml")
	require.NoError(t, os.WriteFile(spec, []byte(`openapi: "3.0.3\e[2K\rforged\u202E\u2028\u2029\t."
info: {title: t, version: "1"}
paths: {}
`), 0o600))
	overlayFile := filepath.Join(dir, "overlay.yaml")
	require.NoError(t, os.WriteFile(overlayFile, []byte(`overlay: 1.0.0
info: {title: t, version: "1"}
actions:
  - target: "$.info"
    update: {description: d}
`), 0o600))
	out := filepath.Join(dir, "out")

	tests := []struct {
		name string
		args []string
	}{
		{"validate", []string{"validate", spec}},
		{"parse", []string{"parse", spec}},
		{"join", []string{"join", "-o", out, spec, spec}},
		{"convert", []string{"convert", "-t", "3.1.0", "-o", out, spec}},
		{"diff", []string{"diff", spec, spec}},
		{"generate", []string{"generate", "--client", "-o", out, spec}},
		{"fix", []string{"fix", "-o", out, spec}},
		{"overlay", []string{"overlay", "apply", "-s", spec, "-o", out, overlayFile}},
		{"walk", []string{"walk", "paths", spec}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stderr, status := runMain(t, tt.args...)

			assert.Equal(t, 1, status)
			assert.Contains(t, stderr, "Error: ")
			assert.Contains(t, stderr, `invalid OAS version: 3.0.3\x1b[2K\rforged\u202e\u2028\u2029\t.`)
			for _, written := range []string{"\x1b", "\r", "\u202e", "\u2028", "\u2029", "\t"} {
				assert.NotContains(t, stderr, written, "%q is printed as written", written)
			}
		})
	}
}

// TestErrorLine_KeepsTheLinesOfAnError covers an error that is a list: each
// colliding name of a join is on a line of its own.
func TestErrorLine_KeepsTheLinesOfAnError(t *testing.T) {
	dir := t.TempDir()
	spec := filepath.Join(dir, "a.yaml")
	require.NoError(t, os.WriteFile(spec, []byte(`openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  "/a\e[2K":
    get:
      responses:
        "200": {description: ok}
`), 0o600))

	stderr, status := runMain(t, "join", "-o", filepath.Join(dir, "out.yaml"), spec, spec)

	assert.Equal(t, 1, status)
	assert.Contains(t, stderr, "Error: joining specifications: joiner: collision in paths: '/a\\x1b[2K'\n  First defined in:  ")
	assert.Contains(t, stderr, "\n  Also defined in:   ")
	assert.NotContains(t, stderr, "\x1b")
}
