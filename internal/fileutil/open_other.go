//go:build !unix

package fileutil

// nonBlocking is empty where there are no named pipes in the file system to wait
// on.
const nonBlocking = 0
