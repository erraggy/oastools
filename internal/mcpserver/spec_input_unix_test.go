//go:build unix

package mcpserver

import (
	"context"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/erraggy/oastools/internal/fileutil"
	"github.com/stretchr/testify/require"
)

// Nothing writes to this pipe, so opening it would block the server.
func TestFileInputsMustBeRegularFiles(t *testing.T) {
	fifo := filepath.Join(t.TempDir(), "pipe.yaml")
	require.NoError(t, syscall.Mkfifo(fifo, 0o600))

	_, err := specInput{File: fifo}.resolve()
	require.ErrorIs(t, err, fileutil.ErrNotRegular)

	_, err = resolveOverlayInput(context.Background(), specInput{File: fifo})
	require.ErrorIs(t, err, fileutil.ErrNotRegular)
}
