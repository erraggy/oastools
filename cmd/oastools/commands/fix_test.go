package commands

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSetupFixFlags(t *testing.T) {
	fs, flags := SetupFixFlags()

	t.Run("default values", func(t *testing.T) {
		assert.Equal(t, "", flags.Output)
		assert.False(t, flags.Infer, "expected Infer to be false by default")
		assert.False(t, flags.Quiet, "expected Quiet to be false by default")
	})

	t.Run("parse flags", func(t *testing.T) {
		args := []string{"-o", "fixed.yaml", "--infer", "-q", "input.yaml"}
		require.NoError(t, fs.Parse(args))

		assert.Equal(t, "fixed.yaml", flags.Output)
		assert.True(t, flags.Infer, "expected Infer to be true")
		assert.True(t, flags.Quiet, "expected Quiet to be true")
		assert.Equal(t, "input.yaml", fs.Arg(0))
	})

	t.Run("long flags", func(t *testing.T) {
		fs2, flags2 := SetupFixFlags()
		args := []string{"--output", "out.yaml", "--quiet", "in.yaml"}
		require.NoError(t, fs2.Parse(args))

		assert.Equal(t, "out.yaml", flags2.Output)
		assert.True(t, flags2.Quiet, "expected Quiet to be true")
	})
}

func TestHandleFix_NoArgs(t *testing.T) {
	err := HandleFix([]string{})
	assert.Error(t, err)
}

func TestHandleFix_Help(t *testing.T) {
	err := HandleFix([]string{"--help"})
	assert.NoError(t, err)
}

func TestHandleFix_CountsFixesNotListed(t *testing.T) {
	var doc strings.Builder
	doc.WriteString("openapi: 3.0.0\ninfo: {title: Many, version: '1'}\npaths:\n")
	for i := range 1001 {
		fmt.Fprintf(&doc, "  /p%d/{a}/{b}/{c}/{d}/{e}/{f}/{g}/{h}/{i}/{j}: {get: {responses: {'200': {description: d}}}}\n", i)
	}
	dir := t.TempDir()
	input := filepath.Join(dir, "in.yaml")
	require.NoError(t, os.WriteFile(input, []byte(doc.String()), 0o600))

	// A file, since a pipe would fill up before anything reads it.
	stderr, err := os.Create(filepath.Join(dir, "stderr.txt"))
	require.NoError(t, err)
	oldStderr := os.Stderr
	os.Stderr = stderr
	fixErr := HandleFix([]string{"-o", filepath.Join(dir, "out.yaml"), input})
	os.Stderr = oldStderr
	require.NoError(t, stderr.Close())
	require.NoError(t, fixErr)

	written, err := os.ReadFile(stderr.Name())
	require.NoError(t, err)
	assert.Contains(t, string(written), "Fixes Applied (10010):\n")
	assert.Equal(t, 10_000, strings.Count(string(written), "\n  - ["))
	assert.Contains(t, string(written), "\n  ... and 10 more fixes, which are not listed\n")
	assert.Contains(t, string(written), "Applied 10010 fix(es)\n")
}
