//go:build unix

package fileutil

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// pipeHolding returns a named pipe that a writer fills with data once it is
// opened for reading, as shell process substitution does.
func pipeHolding(t *testing.T, data string) string {
	t.Helper()
	fifo := filepath.Join(t.TempDir(), "pipe")
	require.NoError(t, syscall.Mkfifo(fifo, 0o600))
	go func() { _ = os.WriteFile(fifo, []byte(data), 0o600) }()
	return fifo
}

func TestReadReadsAPipeUpToTheLimit(t *testing.T) {
	data, err := Read(pipeHolding(t, "12345"), 5)
	require.NoError(t, err)
	assert.Equal(t, "12345", string(data))

	_, err = Read(pipeHolding(t, "12345"), 4)
	require.ErrorIs(t, err, ErrTooLarge)
}

// A pipe with no writer blocks in open, so refusing it must not open it.
func TestReadRegularRefusesAPipe(t *testing.T) {
	fifo := filepath.Join(t.TempDir(), "pipe")
	require.NoError(t, syscall.Mkfifo(fifo, 0o600))

	_, err := ReadRegular(fifo, 1<<10)
	require.ErrorIs(t, err, ErrNotRegular)
	require.ErrorIs(t, CheckRegular(fifo), ErrNotRegular)
}

// A device has no end.
func TestDevicesAreRefused(t *testing.T) {
	for _, path := range []string{os.DevNull, "/dev/zero"} {
		_, err := Read(path, 1<<10)
		assert.ErrorIs(t, err, ErrNotRegular, path)
		_, err = ReadRegular(path, 1<<10)
		assert.ErrorIs(t, err, ErrNotRegular, path)
	}
}

// A path that held a regular file when examined may hold a pipe when opened.
// Nothing writes to this one, so a blocking open would never return.
func TestReadRegularRefusesAPipeSwappedIn(t *testing.T) {
	dir := t.TempDir()
	regular, fifo := filepath.Join(dir, "f"), filepath.Join(dir, "pipe")
	require.NoError(t, os.WriteFile(regular, []byte("12"), 0o600))
	require.NoError(t, syscall.Mkfifo(fifo, 0o600))

	_, err := read(changingFile{statted: regular, opened: fifo}, "f", 8, 0)
	require.ErrorIs(t, err, ErrNotRegular)
}
