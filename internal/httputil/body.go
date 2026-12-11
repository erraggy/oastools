package httputil

import (
	"bytes"
	"io"
)

// ReplayBody returns body with the bytes already read from it back in front.
// When readErr is nil the rest of body follows them; otherwise every read after
// them fails with readErr, so a partial body never passes for a complete one.
// Closing the result closes body, which must not be nil.
func ReplayBody(body io.ReadCloser, read []byte, readErr error) io.ReadCloser {
	var rest io.Reader = body
	if readErr != nil {
		rest = errorReader{readErr}
	}
	return struct {
		io.Reader
		io.Closer
	}{io.MultiReader(bytes.NewReader(read), rest), body}
}

// errorReader fails every read with err.
type errorReader struct{ err error }

func (r errorReader) Read([]byte) (int, error) { return 0, r.err }
