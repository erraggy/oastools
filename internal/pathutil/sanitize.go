package pathutil

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// SanitizeOutputPath validates and cleans an output file path.
// It resolves ".." components via filepath.Clean + filepath.Abs and
// rejects paths that resolve to symlinks. New files in existing
// directories are accepted. Returns the cleaned absolute path.
func SanitizeOutputPath(path string) (string, error) {
	cleaned := filepath.Clean(path)

	abs, err := filepath.Abs(cleaned)
	if err != nil {
		return "", fmt.Errorf("pathutil: cannot resolve absolute path: %w", err)
	}

	info, err := os.Lstat(abs)
	switch {
	case err == nil:
		if info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("pathutil: refusing to write to symlink: %s", abs)
		}
	case os.IsNotExist(err):
		// New file — safe to proceed.
	default:
		return "", fmt.Errorf("pathutil: cannot stat path: %w", err)
	}

	return abs, nil
}

// WriteFile writes data to path, which is first checked as by
// [SanitizeOutputPath]. The write goes through the real directory the path's
// parent resolves to, opened as a root, so a symlink put in the final
// position between the check and the write cannot send the data elsewhere.
func WriteFile(path string, data []byte, perm os.FileMode) error {
	abs, err := SanitizeOutputPath(path)
	if err != nil {
		return err
	}
	dir, err := filepath.EvalSymlinks(filepath.Dir(abs))
	if err != nil {
		return fmt.Errorf("pathutil: cannot resolve output directory: %w", err)
	}
	return writeFileIn(dir, filepath.Base(abs), data, perm)
}

// writeFileIn writes name inside dir without following a symlink at name.
func writeFileIn(dir, name string, data []byte, perm os.FileMode) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return fmt.Errorf("pathutil: cannot open output directory: %w", err)
	}
	defer func() { _ = root.Close() }()

	if info, err := root.Lstat(name); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("pathutil: refusing to write to symlink: %s", filepath.Join(dir, name))
	}
	f, err := openForWrite(root, name, perm)
	if err != nil {
		return fmt.Errorf("pathutil: cannot write %s: %w", filepath.Join(dir, name), err)
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// openForWrite opens name inside root for writing and empties it, but only if
// name is a regular file, not a symlink. os.Root refuses a link that leaves the
// root yet follows one that stays inside, and it ignores O_NOFOLLOW for the final
// component, so the check is made on the open file: it is opened WITHOUT
// truncating, then compared with an Lstat of the name. If a link was swapped in
// at any point before the open, Lstat reports the link and the inode differs, and
// nothing has been truncated. Once the comparison passes the descriptor is the
// file that was checked, so a later swap cannot redirect the write.
func openForWrite(root *os.Root, name string, perm os.FileMode) (*os.File, error) {
	// Open what is there first, without O_CREATE: with it, a link in the final
	// position that points at a file not yet created would create that file
	// before the link was noticed. A file that is missing is made exclusively.
	f, err := root.OpenFile(name, os.O_WRONLY, perm)
	if errors.Is(err, fs.ErrNotExist) {
		f, err = root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	}
	if err != nil {
		return nil, err
	}
	opened, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	named, err := root.Lstat(name)
	if err != nil || named.Mode()&os.ModeSymlink != 0 || !os.SameFile(opened, named) {
		_ = f.Close()
		return nil, fmt.Errorf("pathutil: %s is not the regular file that was opened (a symlink was put in its place)", name)
	}
	if err := f.Truncate(0); err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}
