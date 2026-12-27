package commands

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/erraggy/oastools/internal/issuecap"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSetupConvertFlags(t *testing.T) {
	fs, flags := SetupConvertFlags()

	t.Run("default values", func(t *testing.T) {
		assert.Equal(t, "", flags.Target)
		assert.Equal(t, "", flags.Output)
		assert.False(t, flags.Strict, "expected Strict to be false by default")
		assert.False(t, flags.NoWarnings, "expected NoWarnings to be false by default")
		assert.False(t, flags.Quiet, "expected Quiet to be false by default")
		assert.False(t, flags.ApplyExtensionsBesideRef)
	})

	t.Run("parse flags", func(t *testing.T) {
		args := []string{"-t", "3.0.3", "-o", "output.yaml", "--strict", "--no-warnings", "-q", "--apply-extensions-beside-ref", "input.yaml"}
		require.NoError(t, fs.Parse(args))

		assert.Equal(t, "3.0.3", flags.Target)
		assert.Equal(t, "output.yaml", flags.Output)
		assert.True(t, flags.Strict, "expected Strict to be true")
		assert.True(t, flags.NoWarnings, "expected NoWarnings to be true")
		assert.True(t, flags.Quiet, "expected Quiet to be true")
		assert.True(t, flags.ApplyExtensionsBesideRef)
		assert.Equal(t, "input.yaml", fs.Arg(0))
	})

	t.Run("long flags", func(t *testing.T) {
		fs2, flags2 := SetupConvertFlags()
		args := []string{"--target", "2.0", "--output", "out.yaml", "in.yaml"}
		require.NoError(t, fs2.Parse(args))

		assert.Equal(t, "2.0", flags2.Target)
		assert.Equal(t, "out.yaml", flags2.Output)
	})
}

func TestHandleConvert_NoArgs(t *testing.T) {
	err := HandleConvert([]string{})
	assert.Error(t, err)
}

func TestHandleConvert_Help(t *testing.T) {
	err := HandleConvert([]string{"--help"})
	assert.NoError(t, err)
}

func TestHandleConvert_NoTarget(t *testing.T) {
	err := HandleConvert([]string{"input.yaml"})
	assert.Error(t, err)
}

// TestHandleConvert_ApplyExtensionsBesideRef checks that the flag reaches the
// conversion, with and without a source map.
func TestHandleConvert_ApplyExtensionsBesideRef(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "in.yaml")
	require.NoError(t, os.WriteFile(in, []byte(`swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  Str: {type: string}
  Bare: {$ref: '#/definitions/Str', x-nullable: true}
`), 0o600))
	tests := []struct {
		name  string
		args  []string
		stdin bool
		apply bool
	}{
		{"default", nil, false, false},
		{"flag", []string{"--apply-extensions-beside-ref"}, false, true},
		{"flag with a source map", []string{"--apply-extensions-beside-ref", "-s"}, false, true},
		{"flag reading stdin", []string{"--apply-extensions-beside-ref"}, true, true},
		{"default reading stdin", nil, true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := filepath.Join(dir, tt.name+".yaml")
			args := append([]string{"-q", "-t", "3.1.0", "-o", out}, tt.args...)
			source := in
			if tt.stdin {
				f, err := os.Open(in)
				require.NoError(t, err)
				saved := os.Stdin
				os.Stdin = f
				t.Cleanup(func() {
					os.Stdin = saved
					_ = f.Close()
				})
				source = StdinFilePath
			}
			require.NoError(t, HandleConvert(append(args, source)))
			written, err := os.ReadFile(out)
			require.NoError(t, err)
			if tt.apply {
				assert.Contains(t, string(written), "anyOf")
			} else {
				assert.Contains(t, string(written), "x-nullable: true")
			}
		})
	}
}

// TestHandleConvert_SaysHowManyIssuesAreNotListed checks the count of every
// issue in the heading and the line after the listed ones.
func TestHandleConvert_SaysHowManyIssuesAreNotListed(t *testing.T) {
	// Every issue holds the long path, so the parameters pass the size limit.
	const found = 137
	long := strings.Repeat("a", 500_000)
	require.Greater(t, found*len(long), issuecap.DefaultMaxBytes)
	doc := "openapi: 3.0.3\ninfo: {title: t, version: '1'}\npaths:\n  /" + long + ":\n    get:\n      responses: {'200': {description: d}}\n      parameters: [" +
		strings.TrimSuffix(strings.Repeat("{name: q, in: query, deprecated: true, schema: {type: string}},", found), ",") + "]\n"
	dir := t.TempDir()
	in := filepath.Join(dir, "in.yaml")
	require.NoError(t, os.WriteFile(in, []byte(doc), 0o600))
	log, err := os.Create(filepath.Join(dir, "stderr"))
	require.NoError(t, err)
	saved := os.Stderr
	os.Stderr = log
	t.Cleanup(func() {
		os.Stderr = saved
		_ = log.Close()
	})
	require.NoError(t, HandleConvert([]string{"-t", "2.0", "-o", filepath.Join(dir, "out.yaml"), in}))
	_, err = log.Seek(0, io.SeekStart)
	require.NoError(t, err)
	written, err := io.ReadAll(log)
	require.NoError(t, err)
	text := strings.ReplaceAll(string(written), long, "LONG")
	listed := strings.Count(text, "paths./LONG.get.parameters[")
	require.Positive(t, listed)
	require.Less(t, listed, found)
	assert.Contains(t, text, fmt.Sprintf("Conversion Issues (%d):\n", found))
	assert.Contains(t, text, fmt.Sprintf("  ... and %d more issues, which are not listed\n", found-listed))
	assert.Contains(t, text, fmt.Sprintf("Conversion successful (%d info, 0 warnings)", found))
}
