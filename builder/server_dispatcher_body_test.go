package builder

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func dispatchBodyOf(t *testing.T, body string) *Request {
	t.Helper()
	return dispatchReader(t, strings.NewReader(body))
}

// endlessReader yields 'a' forever and counts what was taken.
type endlessReader struct{ n int64 }

func (r *endlessReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 'a'
	}
	r.n += int64(len(p))
	return len(p), nil
}

func dispatchReader(t *testing.T, body io.Reader) *Request {
	t.Helper()
	srv := NewServerBuilder(parser.OASVersion320, WithoutValidation()).SetTitle("T").SetVersion("1")
	srv.AddOperation(http.MethodPost, "/in", WithOperationID("in"), WithResponse(http.StatusOK, struct{}{}))

	var got *Request
	srv.Handle(http.MethodPost, "/in", func(_ context.Context, req *Request) Response {
		got = req
		return JSON(http.StatusOK, map[string]string{})
	})
	result, err := srv.BuildServer()
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/in", body)
	req.ContentLength = -1 // chunked: the size is not known up front
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	result.Handler.ServeHTTP(rec, req)
	require.NotNil(t, got, "handler must run")
	return got
}

func TestDispatcher_BodyAtLimitIsRead(t *testing.T) {
	// 10 MiB exactly: `"` + padding + `"` is valid JSON.
	body := `"` + strings.Repeat("a", maxDispatchBodySize-2) + `"`
	require.Len(t, body, maxDispatchBodySize)
	got := dispatchBodyOf(t, body)
	assert.Len(t, got.RawBody, maxDispatchBodySize)
}

func TestDispatcher_BodyOverLimitIsNotRead(t *testing.T) {
	body := `"` + strings.Repeat("a", maxDispatchBodySize) + `"`
	got := dispatchBodyOf(t, body)
	assert.Nil(t, got.RawBody, "an oversized body must not be held in memory")
	assert.Nil(t, got.Body)
}

func TestDispatcher_StopsReadingAtTheLimit(t *testing.T) {
	src := &endlessReader{}
	got := dispatchReader(t, src)
	assert.Nil(t, got.RawBody)
	assert.Equal(t, int64(maxDispatchBodySize)+1, src.n, "the dispatcher must stop one byte past the limit")
}
