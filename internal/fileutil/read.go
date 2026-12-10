package fileutil

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
)

// DefaultMaxReadSize bounds a read whose caller configures no limit of its own.
const DefaultMaxReadSize int64 = 100 * 1024 * 1024

// ErrNotRegular reports a path that names a kind of file the read does not take,
// such as a directory or a device.
var ErrNotRegular = errors.New("not a regular file")

// ErrTooLarge reports a file longer than the limit it was read under.
var ErrTooLarge = errors.New("exceeds maximum size limit")

// fileSystem is what a bounded read needs. *os.Root is one.
type fileSystem interface {
	Stat(name string) (fs.FileInfo, error)
	OpenFile(name string, flag int, perm os.FileMode) (*os.File, error)
}

type hostFileSystem struct{}

func (hostFileSystem) Stat(name string) (fs.FileInfo, error) { return os.Stat(name) }
func (hostFileSystem) OpenFile(name string, flag int, perm os.FileMode) (*os.File, error) {
	return os.OpenFile(name, flag, perm) //nolint:gosec // the caller chooses the path
}

// Read reads the regular file or named pipe at path, up to limit bytes. A pipe
// is what shell process substitution and a piped /dev/stdin name, and opening one
// blocks until it has a writer.
func Read(path string, limit int64) ([]byte, error) {
	return read(hostFileSystem{}, path, limit, fs.ModeNamedPipe)
}

// ReadRegular is Read for a regular file only.
func ReadRegular(path string, limit int64) ([]byte, error) {
	return read(hostFileSystem{}, path, limit, 0)
}

// ReadRegularIn is ReadRegular for a name within root.
func ReadRegularIn(root *os.Root, name string, limit int64) ([]byte, error) {
	return read(root, name, limit, 0)
}

// CheckRegular returns an error if path names something that exists and is not a
// regular file. A path that cannot be examined is left for the read to report.
func CheckRegular(path string) error {
	if info, err := os.Stat(path); err == nil && !info.Mode().IsRegular() {
		return &fs.PathError{Op: "read", Path: path, Err: ErrNotRegular}
	}
	return nil
}

// read reads name if it is a regular file or of a type in also.
func read(fsys fileSystem, name string, limit int64, also fs.FileMode) ([]byte, error) {
	// Checked before opening, because opening a named pipe blocks until it has a
	// writer.
	info, err := fsys.Stat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() && info.Mode().Type()&also == 0 {
		return nil, &fs.PathError{Op: "read", Path: name, Err: ErrNotRegular}
	}
	tooLarge := func() error {
		return &fs.PathError{Op: "read", Path: name, Err: fmt.Errorf("%w (%d bytes)", ErrTooLarge, limit)}
	}
	size := info.Size()
	if size > limit {
		return nil, tooLarge()
	}

	// A read that takes no pipe must not wait on one that has replaced the file
	// since it was examined, so it opens without blocking and looks again.
	flag := os.O_RDONLY
	if also&fs.ModeNamedPipe == 0 {
		flag |= nonBlocking
	}
	f, err := fsys.OpenFile(name, flag, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	opened, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !opened.Mode().IsRegular() && opened.Mode().Type()&also == 0 {
		return nil, &fs.PathError{Op: "read", Path: name, Err: ErrNotRegular}
	}

	// One byte more than the limit shows a file that grew past it.
	readLimit := limit
	if readLimit < math.MaxInt64 {
		readLimit++
	}
	// Sized so that a file that did not change is read into one allocation.
	buf := bytes.NewBuffer(make([]byte, 0, bufferCapacity(size)))
	if _, err := buf.ReadFrom(io.LimitReader(f, readLimit)); err != nil {
		return nil, err
	}
	if int64(buf.Len()) > limit {
		return nil, tooLarge()
	}
	return buf.Bytes(), nil
}

// bufferCapacity returns the capacity that holds size bytes and the room
// ReadFrom wants free, or 0 where int cannot count that far.
func bufferCapacity(size int64) int {
	if size > int64(math.MaxInt-bytes.MinRead) {
		return 0
	}
	return int(size) + bytes.MinRead
}
