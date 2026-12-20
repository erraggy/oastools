package commands

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A document the overlay package refuses fails the command, and no output file
// is written.
func TestHandleOverlayApplyFailsOnADocumentJSONCannotHold(t *testing.T) {
	dir := t.TempDir()
	spec := filepath.Join(dir, "openapi.yaml")
	require.NoError(t, os.WriteFile(spec, []byte(`
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Reading: {type: number, example: .nan}
`), 0o600))
	overlayFile := filepath.Join(dir, "overlay.yaml")
	require.NoError(t, os.WriteFile(overlayFile, []byte(`
overlay: 1.0.0
info: {title: o, version: "1"}
actions:
  - target: $
    update: {x-note: added}
`), 0o600))

	t.Run("apply", func(t *testing.T) {
		out := filepath.Join(dir, "out.yaml")
		err := HandleOverlay([]string{"apply", "-q", "-s", spec, "-o", out, overlayFile})
		require.ErrorContains(t, err, "the document cannot be written as JSON")
		assert.NoFileExists(t, out)
	})

	t.Run("dry run", func(t *testing.T) {
		err := HandleOverlay([]string{"apply", "-q", "--dry-run", "-s", spec, overlayFile})
		require.ErrorContains(t, err, "the document cannot be written as JSON")
	})
}
