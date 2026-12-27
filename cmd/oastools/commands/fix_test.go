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
	// Each fix holds the long path, so 200 of them are over the size limit.
	const count = 200
	var doc strings.Builder
	doc.WriteString("openapi: 3.0.0\ninfo: {title: Many, version: '1'}\npaths:\n  /" + strings.Repeat("a", 500_000))
	for i := range count {
		fmt.Fprintf(&doc, "/{v%d}", i)
	}
	doc.WriteString(": {get: {responses: {'200': {description: d}}}}\n")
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
	// Compared as booleans, since a failure would print all of the output.
	has := func(text string) bool { return strings.Contains(string(written), text) }
	assert.True(t, has("Fixes Applied (200):\n"))
	listed := strings.Count(string(written), "\n  - [")
	require.Positive(t, listed)
	require.Less(t, listed, count)
	assert.True(t, has(fmt.Sprintf("\n  ... and %d more fixes, which are not listed\n", count-listed)), "%d listed", listed)
	assert.True(t, has("Applied 200 fix(es)\n"))
}
