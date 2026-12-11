package httputil

import (
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type closeTracker struct {
	io.Reader
	closed bool
}

func (c *closeTracker) Close() error {
	c.closed = true
	return nil
}

func TestReplayBody(t *testing.T) {
	t.Run("the bytes read come first, then the rest", func(t *testing.T) {
		orig := &closeTracker{Reader: strings.NewReader("world")}
		body := ReplayBody(orig, []byte("hello "), nil)
		got, err := io.ReadAll(body)
		require.NoError(t, err)
		assert.Equal(t, "hello world", string(got))
	})

	t.Run("a read error is returned after the bytes read, on every later read", func(t *testing.T) {
		boom := errors.New("boom")
		orig := &closeTracker{Reader: strings.NewReader("never read")}
		body := ReplayBody(orig, []byte("part"), boom)
		got, err := io.ReadAll(body)
		require.ErrorIs(t, err, boom)
		assert.Equal(t, "part", string(got))
		_, err = body.Read(make([]byte, 4))
		require.ErrorIs(t, err, boom)
	})

	t.Run("close closes the original", func(t *testing.T) {
		orig := &closeTracker{Reader: strings.NewReader("")}
		body := ReplayBody(orig, nil, nil)
		require.NoError(t, body.Close())
		assert.True(t, orig.closed)
	})
}
