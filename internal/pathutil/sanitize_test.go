package pathutil

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSanitizeOutputPath(t *testing.T) {
	t.Run("clean path accepted", func(t *testing.T) {
		tmpDir := t.TempDir()
		target := filepath.Join(tmpDir, "output.yaml")

		// Create the file so it exists
		require.NoError(t, os.WriteFile(target, []byte("test"), 0o600))

		got, err := SanitizeOutputPath(target)
		require.NoError(t, err)
		assert.Equal(t, target, got)
	})

	t.Run("returns absolute path from relative", func(t *testing.T) {
		// Use a relative path that will be resolved
		got, err := SanitizeOutputPath("output.yaml")
		require.NoError(t, err)
		assert.True(t, filepath.IsAbs(got), "expected absolute path, got %s", got)
	})

	t.Run("dot-dot path resolved by filepath.Abs", func(t *testing.T) {
		// filepath.Clean + filepath.Abs resolves ".." traversal on all platforms.
		// The function relies on this rather than string matching (which would
		// false-positive on legitimate paths like /data/my..config/).
		got, err := SanitizeOutputPath("/tmp/../etc/passwd")
		require.NoError(t, err)
		assert.NotContains(t, got, "..", "filepath.Abs should resolve all '..' components")
	})

	t.Run("symlink target rejected", func(t *testing.T) {
		tmpDir := t.TempDir()
		realFile := filepath.Join(tmpDir, "real.yaml")
		linkFile := filepath.Join(tmpDir, "link.yaml")

		require.NoError(t, os.WriteFile(realFile, []byte("test"), 0o600))
		require.NoError(t, os.Symlink(realFile, linkFile))

		_, err := SanitizeOutputPath(linkFile)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "symlink")
	})

	t.Run("new file in existing directory accepted", func(t *testing.T) {
		tmpDir := t.TempDir()
		newFile := filepath.Join(tmpDir, "newfile.yaml")

		got, err := SanitizeOutputPath(newFile)
		require.NoError(t, err)
		assert.Equal(t, newFile, got)
	})

	t.Run("regular file accepted", func(t *testing.T) {
		tmpDir := t.TempDir()
		target := filepath.Join(tmpDir, "existing.json")
		require.NoError(t, os.WriteFile(target, []byte("{}"), 0o600))

		got, err := SanitizeOutputPath(target)
		require.NoError(t, err)
		assert.Equal(t, target, got)
	})

	t.Run("directory accepted", func(t *testing.T) {
		tmpDir := t.TempDir()

		got, err := SanitizeOutputPath(tmpDir)
		require.NoError(t, err)
		assert.Equal(t, tmpDir, got)
	})

	t.Run("symlink directory rejected", func(t *testing.T) {
		tmpDir := t.TempDir()
		realDir := filepath.Join(tmpDir, "realdir")
		linkDir := filepath.Join(tmpDir, "linkdir")

		require.NoError(t, os.Mkdir(realDir, 0o755))
		require.NoError(t, os.Symlink(realDir, linkDir))

		_, err := SanitizeOutputPath(linkDir)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "symlink")
	})

	t.Run("lstat permission error fails closed", func(t *testing.T) {
		if os.Getuid() == 0 {
			t.Skip("test requires non-root user")
		}
		tmpDir := t.TempDir()
		noAccessDir := filepath.Join(tmpDir, "noaccess")
		require.NoError(t, os.Mkdir(noAccessDir, 0o000))
		t.Cleanup(func() { _ = os.Chmod(noAccessDir, 0o755) })

		target := filepath.Join(noAccessDir, "file.yaml")
		_, err := SanitizeOutputPath(target)
		require.Error(t, err, "should fail closed when Lstat returns a permission error")
		assert.Contains(t, err.Error(), "cannot stat path")
	})
}

func TestWriteFile(t *testing.T) {
	t.Run("writes through a symlinked parent to the real directory", func(t *testing.T) {
		real := t.TempDir()
		link := filepath.Join(t.TempDir(), "link")
		require.NoError(t, os.Symlink(real, link))

		require.NoError(t, WriteFile(filepath.Join(link, "out.yaml"), []byte("data"), 0o600))
		got, err := os.ReadFile(filepath.Join(real, "out.yaml"))
		require.NoError(t, err)
		assert.Equal(t, "data", string(got))
	})

	t.Run("refuses a symlink in the final position", func(t *testing.T) {
		dir := t.TempDir()
		outside := filepath.Join(t.TempDir(), "victim")
		require.NoError(t, os.WriteFile(outside, []byte("original"), 0o600))
		require.NoError(t, os.Symlink(outside, filepath.Join(dir, "out.yaml")))

		require.Error(t, WriteFile(filepath.Join(dir, "out.yaml"), []byte("overwritten"), 0o600))
		got, _ := os.ReadFile(outside)
		assert.Equal(t, "original", string(got))
	})

	t.Run("replaces an existing regular file", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "out.yaml")
		require.NoError(t, os.WriteFile(path, []byte("a much longer previous body"), 0o600))
		require.NoError(t, WriteFile(path, []byte("new"), 0o600))
		got, _ := os.ReadFile(path)
		assert.Equal(t, "new", string(got))
	})
}

// A symlink that appears after the check must not redirect the write. This
// drives the write step alone, as it would run after a lost race.
func TestWriteFileIn_NeverFollowsTheFinalComponent(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "victim")
	require.NoError(t, os.WriteFile(outside, []byte("original"), 0o600))
	require.NoError(t, os.Symlink(outside, filepath.Join(dir, "out.yaml")))

	require.Error(t, writeFileIn(dir, "out.yaml", []byte("overwritten"), 0o600))
	got, _ := os.ReadFile(outside)
	assert.Equal(t, "original", string(got))

	// Even with the Lstat check out of the picture, the root refuses to leave.
	require.NoError(t, os.Remove(filepath.Join(dir, "out.yaml")))
	require.NoError(t, os.Symlink(outside, filepath.Join(dir, "out.yaml")))
	root, err := os.OpenRoot(dir)
	require.NoError(t, err)
	defer func() { _ = root.Close() }()
	_, err = root.OpenFile("out.yaml", os.O_WRONLY|os.O_TRUNC, 0o600)
	require.Error(t, err, "os.Root must refuse a link that leaves the directory")
}

func TestWriteFileIn_RefusesAnyFinalSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "real.txt")
	require.NoError(t, os.WriteFile(target, []byte("original"), 0o600))
	require.NoError(t, os.Symlink("real.txt", filepath.Join(dir, "alias.txt")))

	require.Error(t, writeFileIn(dir, "alias.txt", []byte("overwritten"), 0o600), "a link that stays inside is still a link")
	got, _ := os.ReadFile(target)
	assert.Equal(t, "original", string(got))
}

// The Lstat in writeFileIn can lose a race: a link put in the final position
// after it would then be followed. This drives the open step alone, as it would
// run after losing that race, with a link that stays inside the root (os.Root
// would follow that one).
func TestOpenForWrite_RefusesAFinalSymlinkWithoutTruncating(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "real.txt")
	require.NoError(t, os.WriteFile(target, []byte("original"), 0o600))
	require.NoError(t, os.Symlink("real.txt", filepath.Join(dir, "alias.txt")))

	root, err := os.OpenRoot(dir)
	require.NoError(t, err)
	defer func() { _ = root.Close() }()

	f, err := openForWrite(root, "alias.txt", 0o600)
	if f != nil {
		_ = f.Close()
	}
	require.Error(t, err, "the link must not be written through")
	got, _ := os.ReadFile(target)
	assert.Equal(t, "original", string(got), "and the file behind it must not be truncated")
}

func TestOpenForWrite_ReplacesRegularFilesAndCreatesNewOnes(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "old.txt"), []byte("a much longer previous body"), 0o600))
	root, err := os.OpenRoot(dir)
	require.NoError(t, err)
	defer func() { _ = root.Close() }()

	for _, name := range []string{"old.txt", "new.txt"} {
		f, err := openForWrite(root, name, 0o600)
		require.NoError(t, err, name)
		_, err = f.Write([]byte("new"))
		require.NoError(t, err)
		require.NoError(t, f.Close())
		got, _ := os.ReadFile(filepath.Join(dir, name))
		assert.Equal(t, "new", string(got), name)
	}
}

// A link that appears in the final position and points at a file that does not
// exist yet must not make the open create that file before it is refused.
func TestOpenForWrite_DoesNotCreateThroughADanglingSymlink(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(dir, "private"), 0o700))
	require.NoError(t, os.Symlink("private/new.yaml", filepath.Join(dir, "out.yaml")))

	root, err := os.OpenRoot(dir)
	require.NoError(t, err)
	defer func() { _ = root.Close() }()

	f, err := openForWrite(root, "out.yaml", 0o600)
	if f != nil {
		_ = f.Close()
	}
	require.Error(t, err)
	_, statErr := os.Lstat(filepath.Join(dir, "private", "new.yaml"))
	assert.True(t, os.IsNotExist(statErr), "the link's target must not have been created")
}
