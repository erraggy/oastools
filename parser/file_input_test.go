package parser

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/erraggy/oastools/internal/fileutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const smallSpec = `openapi: 3.0.3
info:
  title: t
  version: "1"
paths: {}
`

func TestParseFileHonorsMaxInputSize(t *testing.T) {
	path := filepath.Join(t.TempDir(), "spec.yaml")
	require.NoError(t, os.WriteFile(path, []byte(smallSpec), 0o600))

	_, err := ParseWithOptions(WithFilePath(path), WithMaxInputSize(len(smallSpec)))
	require.NoError(t, err)

	_, err = ParseWithOptions(WithFilePath(path), WithMaxInputSize(len(smallSpec)-1))
	require.ErrorIs(t, err, fileutil.ErrTooLarge)
}

func TestParseRefusesADevice(t *testing.T) {
	_, err := New().Parse(os.DevNull)
	require.ErrorIs(t, err, fileutil.ErrNotRegular)
}

func TestRefToNonRegularFileIsRefused(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(dir, "sub.yaml"), 0o700))
	main := filepath.Join(dir, "main.yaml")
	require.NoError(t, os.WriteFile(main, []byte(smallSpec+`components:
  schemas:
    A:
      $ref: './sub.yaml'
`), 0o600))

	result, err := ParseWithOptions(WithFilePath(main), WithResolveRefs(true))
	require.NoError(t, err)
	assert.Contains(t, joinWarnings(result), "not a regular file")
}

func joinWarnings(r *ParseResult) string { return strings.Join(r.Warnings, "\n") }
