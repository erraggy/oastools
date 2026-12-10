package fileutil

import (
	"bytes"
	"errors"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBoundedReads(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f.yaml")
	require.NoError(t, os.WriteFile(path, []byte("12345"), 0o600))

	root, err := os.OpenRoot(dir)
	require.NoError(t, err)
	t.Cleanup(func() { _ = root.Close() })

	for name, readFile := range map[string]func(string, int64) ([]byte, error){
		"path":          ReadRegular,
		"pipes allowed": Read,
		"root": func(p string, limit int64) ([]byte, error) {
			return ReadRegularIn(root, filepath.Base(p), limit)
		},
	} {
		t.Run(name, func(t *testing.T) {
			data, err := readFile(path, 5)
			require.NoError(t, err)
			assert.Equal(t, "12345", string(data))

			data, err = readFile(path, math.MaxInt64)
			require.NoError(t, err)
			assert.Equal(t, "12345", string(data))

			_, err = readFile(path, 4)
			require.ErrorIs(t, err, ErrTooLarge)

			_, err = readFile(dir+"/.", 5)
			require.ErrorIs(t, err, ErrNotRegular)

			_, err = readFile(filepath.Join(dir, "absent"), 5)
			require.ErrorIs(t, err, os.ErrNotExist)
		})
	}
}

// changingFile reports one file to Stat and opens another, as a file that
// changes between the two calls would.
type changingFile struct{ statted, opened string }

func (c changingFile) Stat(string) (fs.FileInfo, error) { return os.Stat(c.statted) }
func (c changingFile) OpenFile(_ string, flag int, perm os.FileMode) (*os.File, error) {
	if c.opened == "" {
		return nil, errors.New("opened a file already known to be too large")
	}
	return os.OpenFile(c.opened, flag, perm)
}

func TestReadRegularChecksSizeBeforeAndAfterReading(t *testing.T) {
	dir := t.TempDir()
	short, long := filepath.Join(dir, "short"), filepath.Join(dir, "long")
	require.NoError(t, os.WriteFile(short, []byte("12"), 0o600))
	require.NoError(t, os.WriteFile(long, bytes.Repeat([]byte("x"), 4<<10), 0o600))

	_, err := read(changingFile{statted: long}, "f", 8, 0)
	require.ErrorIs(t, err, ErrTooLarge)

	_, err = read(changingFile{statted: short, opened: long}, "f", 8, 0)
	require.ErrorIs(t, err, ErrTooLarge)

	data, err := read(changingFile{statted: short, opened: long}, "f", 1<<20, 0)
	require.NoError(t, err)
	assert.Len(t, data, 4<<10)
}

func TestBufferCapacity(t *testing.T) {
	assert.Equal(t, bytes.MinRead, bufferCapacity(0))
	assert.Equal(t, 10+bytes.MinRead, bufferCapacity(10))
	// A size that int cannot hold with the margin leaves the buffer to grow.
	assert.Equal(t, 0, bufferCapacity(math.MaxInt64))
	assert.Equal(t, 0, bufferCapacity(int64(math.MaxInt-bytes.MinRead)+1))
}
