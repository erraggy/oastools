package commands

import (
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseSpecWarnsAboutValuesOfTheWrongType(t *testing.T) {
	spec := filepath.Join(t.TempDir(), "spec.yaml")
	require.NoError(t, os.WriteFile(spec, []byte(`
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    A: {type: object, required: name}
`), 0o600))
	reader, writer, err := os.Pipe()
	require.NoError(t, err)
	original := os.Stderr
	os.Stderr = writer
	t.Cleanup(func() { os.Stderr = original })

	result, err := parseSpec(spec, false)

	require.NoError(t, writer.Close())
	require.NoError(t, err)
	require.NotNil(t, result)
	warned, err := io.ReadAll(reader)
	require.NoError(t, err)
	assert.Contains(t, string(warned), "components.schemas.A.required")
}
