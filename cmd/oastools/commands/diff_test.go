package commands

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSetupDiffFlags(t *testing.T) {
	fs, flags := SetupDiffFlags()

	t.Run("default values", func(t *testing.T) {
		assert.False(t, flags.Breaking, "expected Breaking to be false by default")
		assert.False(t, flags.NoInfo, "expected NoInfo to be false by default")
		assert.Equal(t, FormatText, flags.Format)
	})

	t.Run("parse flags", func(t *testing.T) {
		args := []string{"--breaking", "--no-info", "--format", "json", "v1.yaml", "v2.yaml"}
		require.NoError(t, fs.Parse(args))

		assert.True(t, flags.Breaking, "expected Breaking to be true")
		assert.True(t, flags.NoInfo, "expected NoInfo to be true")
		assert.Equal(t, "json", flags.Format)
		assert.Equal(t, 2, fs.NArg())
	})
}

func TestHandleDiff_NotEnoughArgs(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{"no args", []string{}},
		{"one arg", []string{"v1.yaml"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := HandleDiff(tt.args)
			assert.Error(t, err)
		})
	}
}

func TestHandleDiff_Help(t *testing.T) {
	err := HandleDiff([]string{"--help"})
	assert.NoError(t, err)
}

func TestHandleDiff_InvalidFormat(t *testing.T) {
	err := HandleDiff([]string{"--format", "invalid", "v1.yaml", "v2.yaml"})
	assert.Error(t, err)
}

// The severity summary in the help text must match what differ assigns (#583).
func TestSetupDiffFlags_UsageSeverities(t *testing.T) {
	fs, _ := SetupDiffFlags()
	var out strings.Builder
	fs.SetOutput(&out)
	fs.Usage()

	assert.Contains(t, out.String(), `    - Critical: Removed endpoints
    - Error:    Removed operations, success responses or required parameters,
                added required parameters, new entries in the required list of
                a schema, schema type changes, a lowered maximum
    - Warning:  Deprecated operations, added error responses, removed optional
                parameters, a raised maximum
    - Info:     Added endpoints, operations or optional parameters
`)
}

// Breaking mode lists changes by category, and every category is listed.
func TestHandleDiff_BreakingListsExtensionChanges(t *testing.T) {
	spec := func(owner string) string {
		path := filepath.Join(t.TempDir(), "api.yaml")
		require.NoError(t, os.WriteFile(path, []byte(`
openapi: 3.0.3
info: {title: T, version: "1"}
paths: {}
x-owner: `+owner+`
`), 0o600))
		return path
	}

	var err error
	output := captureStdout(t, func() {
		err = HandleDiff([]string{"--breaking", spec("a"), spec("b")})
	})
	require.NoError(t, err)
	assert.Contains(t, output, "document.x-owner")
}
