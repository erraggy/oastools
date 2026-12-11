package builder

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// serverValidationModes runs each body test with request validation on (the
// default) and off.
var serverValidationModes = []struct {
	name string
	opts []ServerBuilderOption
}{
	{name: "validation on"},
	{name: "validation off", opts: []ServerBuilderOption{WithoutValidation()}},
}

func TestServerHandleFuncReadsBody(t *testing.T) {
	const sent = `{"name":"rex"}`
	for _, mode := range serverValidationModes {
		t.Run(mode.name, func(t *testing.T) {
			srv := NewServerBuilder(parser.OASVersion320, mode.opts...).SetTitle("t").SetVersion("1")
			srv.AddOperation(http.MethodPost, "/p",
				WithOperationID("create"),
				WithRequestBody("application/json", map[string]string{}),
				WithResponse(http.StatusOK, struct{}{}),
			)
			var got []byte
			var readErr error
			srv.HandleFunc(http.MethodPost, "/p", func(w http.ResponseWriter, r *http.Request) {
				got, readErr = io.ReadAll(r.Body)
				w.WriteHeader(http.StatusOK)
			})
			result, err := srv.BuildServer()
			require.NoError(t, err)

			req := httptest.NewRequest(http.MethodPost, "/p", strings.NewReader(sent))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			result.Handler.ServeHTTP(rec, req)

			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			require.NoError(t, readErr)
			assert.Equal(t, sent, string(got))
		})
	}
}

func TestServerTypedHandlerReadsRawBodyAndHTTPBody(t *testing.T) {
	const sent = `{"name":"rex"}`
	for _, mode := range serverValidationModes {
		t.Run(mode.name, func(t *testing.T) {
			srv := NewServerBuilder(parser.OASVersion320, mode.opts...).SetTitle("t").SetVersion("1")
			srv.AddOperation(http.MethodPost, "/p",
				WithOperationID("create"),
				WithRequestBody("application/json", map[string]string{}),
				WithResponse(http.StatusNoContent, nil),
			)
			var raw, fromHTTP []byte
			var readErr error
			srv.Handle(http.MethodPost, "/p", func(_ context.Context, req *Request) Response {
				raw = req.RawBody
				fromHTTP, readErr = io.ReadAll(req.HTTPRequest.Body)
				return NoContent()
			})
			result, err := srv.BuildServer()
			require.NoError(t, err)

			req := httptest.NewRequest(http.MethodPost, "/p", strings.NewReader(sent))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			result.Handler.ServeHTTP(rec, req)

			require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
			assert.Equal(t, sent, string(raw))
			require.NoError(t, readErr)
			assert.Equal(t, sent, string(fromHTTP))
		})
	}
}

func TestServerHandlerReadsURLEncodedForm(t *testing.T) {
	tests := []struct {
		name string
		opts []OperationOption
	}{
		{name: "no declared body"},
		{name: "declared form parameter", opts: []OperationOption{WithFormParam("a", "")}},
	}
	for _, mode := range serverValidationModes {
		for _, tt := range tests {
			t.Run(mode.name+"/"+tt.name, func(t *testing.T) {
				srv := NewServerBuilder(parser.OASVersion320, mode.opts...).SetTitle("t").SetVersion("1")
				opts := append([]OperationOption{
					WithOperationID("submit"),
					WithResponse(http.StatusOK, struct{}{}),
				}, tt.opts...)
				srv.AddOperation(http.MethodPost, "/form", opts...)
				var got string
				srv.HandleFunc(http.MethodPost, "/form", func(w http.ResponseWriter, r *http.Request) {
					got = r.FormValue("a")
					w.WriteHeader(http.StatusOK)
				})
				result, err := srv.BuildServer()
				require.NoError(t, err)

				req := httptest.NewRequest(http.MethodPost, "/form", strings.NewReader("a=hello"))
				req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				rec := httptest.NewRecorder()
				result.Handler.ServeHTTP(rec, req)

				require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
				assert.Equal(t, "hello", got)
			})
		}
	}
}

// A body over the dispatcher's limit is not held in RawBody, but the handler
// can still stream every byte of it.
func TestServerHandlerStreamsBodyOverLimit(t *testing.T) {
	srv := NewServerBuilder(parser.OASVersion320, WithoutValidation()).SetTitle("t").SetVersion("1")
	srv.AddOperation(http.MethodPost, "/upload",
		WithOperationID("upload"),
		WithResponse(http.StatusNoContent, nil),
	)
	var raw []byte
	var got []byte
	var readErr error
	srv.Handle(http.MethodPost, "/upload", func(_ context.Context, req *Request) Response {
		raw = req.RawBody
		got, readErr = io.ReadAll(req.HTTPRequest.Body)
		return NoContent()
	})
	result, err := srv.BuildServer()
	require.NoError(t, err)

	sent := make([]byte, maxDispatchBodySize+5)
	for i := range sent {
		sent[i] = byte('a' + i%26)
	}
	copy(sent[len(sent)-5:], "tail!")
	req := httptest.NewRequest(http.MethodPost, "/upload", bytes.NewReader(sent))
	req.ContentLength = -1
	req.Header.Set("Content-Type", "text/plain")
	rec := httptest.NewRecorder()
	result.Handler.ServeHTTP(rec, req)

	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	assert.Nil(t, raw)
	require.NoError(t, readErr)
	require.Len(t, got, len(sent))
	assert.Equal(t, sha256.Sum256(sent), sha256.Sum256(got))
	assert.Equal(t, "tail!", string(got[len(got)-5:]))
}

// failingReader delivers data, fails with err once, and reports a clean end
// after that, so only a reader that kept the error can tell the body was cut.
type failingReader struct {
	data   []byte
	err    error
	failed bool
}

func (r *failingReader) Read(p []byte) (int, error) {
	if len(r.data) == 0 {
		if r.failed {
			return 0, io.EOF
		}
		r.failed = true
		return 0, r.err
	}
	n := copy(p, r.data)
	r.data = r.data[n:]
	return n, nil
}

func TestServerHandlerSeesBodyReadError(t *testing.T) {
	boom := errors.New("connection reset")
	for _, mode := range serverValidationModes {
		t.Run(mode.name, func(t *testing.T) {
			srv := NewServerBuilder(parser.OASVersion320, mode.opts...).SetTitle("t").SetVersion("1")
			srv.AddOperation(http.MethodPost, "/p",
				WithOperationID("create"),
				WithResponse(http.StatusNoContent, nil),
			)
			var raw []byte
			var got []byte
			var readErr error
			srv.Handle(http.MethodPost, "/p", func(_ context.Context, req *Request) Response {
				raw = req.RawBody
				got, readErr = io.ReadAll(req.HTTPRequest.Body)
				return NoContent()
			})
			result, err := srv.BuildServer()
			require.NoError(t, err)

			req := httptest.NewRequest(http.MethodPost, "/p", nil)
			req.Body = io.NopCloser(&failingReader{data: []byte("partial"), err: boom})
			req.ContentLength = -1
			req.Header.Set("Content-Type", "text/plain")
			rec := httptest.NewRecorder()
			result.Handler.ServeHTTP(rec, req)

			require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
			assert.Nil(t, raw)
			require.ErrorIs(t, readErr, boom, "a failed read must never pass for a complete body")
			assert.Equal(t, "partial", string(got))
		})
	}
}

// closeTrackingBody records whether Close was called.
type closeTrackingBody struct {
	io.Reader
	closed bool
}

func (b *closeTrackingBody) Close() error {
	b.closed = true
	return nil
}

func TestServerHandlerClosesOriginalBody(t *testing.T) {
	for _, mode := range serverValidationModes {
		t.Run(mode.name, func(t *testing.T) {
			srv := NewServerBuilder(parser.OASVersion320, mode.opts...).SetTitle("t").SetVersion("1")
			srv.AddOperation(http.MethodPost, "/p",
				WithOperationID("create"),
				WithRequestBody("application/json", map[string]string{}),
				WithResponse(http.StatusOK, struct{}{}),
			)
			var closeErr error
			srv.HandleFunc(http.MethodPost, "/p", func(w http.ResponseWriter, r *http.Request) {
				closeErr = r.Body.Close()
				w.WriteHeader(http.StatusOK)
			})
			result, err := srv.BuildServer()
			require.NoError(t, err)

			body := &closeTrackingBody{Reader: strings.NewReader(`{"a":"b"}`)}
			req := httptest.NewRequest(http.MethodPost, "/p", nil)
			req.Body = body
			req.ContentLength = -1
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			result.Handler.ServeHTTP(rec, req)

			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			require.NoError(t, closeErr)
			assert.True(t, body.closed)
		})
	}
}

func TestServerHandlerReadsMultipartFile(t *testing.T) {
	for _, mode := range serverValidationModes {
		t.Run(mode.name, func(t *testing.T) {
			srv := NewServerBuilder(parser.OASVersion320, mode.opts...).SetTitle("t").SetVersion("1")
			srv.AddOperation(http.MethodPost, "/upload",
				WithOperationID("upload"),
				WithFileParam("file", WithParamRequired(true)),
				WithResponse(http.StatusOK, struct{}{}),
			)
			var content []byte
			var fileErr error
			srv.HandleFunc(http.MethodPost, "/upload", func(w http.ResponseWriter, r *http.Request) {
				f, _, err := r.FormFile("file")
				if err != nil {
					fileErr = err
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				content, fileErr = io.ReadAll(f)
				if closeErr := f.Close(); fileErr == nil {
					fileErr = closeErr
				}
				w.WriteHeader(http.StatusOK)
			})
			result, err := srv.BuildServer()
			require.NoError(t, err)

			var buf bytes.Buffer
			mw := multipart.NewWriter(&buf)
			part, err := mw.CreateFormFile("file", "a.txt")
			require.NoError(t, err)
			_, err = part.Write([]byte("file contents"))
			require.NoError(t, err)
			require.NoError(t, mw.Close())

			req := httptest.NewRequest(http.MethodPost, "/upload", &buf)
			req.Header.Set("Content-Type", mw.FormDataContentType())
			rec := httptest.NewRecorder()
			result.Handler.ServeHTTP(rec, req)

			require.NoError(t, fileErr)
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			assert.Equal(t, "file contents", string(content))
		})
	}
}

// countingReader counts the bytes taken from it.
type countingReader struct {
	io.Reader
	n int64
}

func (r *countingReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	r.n += int64(n)
	return n, err
}

func TestDispatcher_DoesNotReadABodyDeclaredOverTheLimit(t *testing.T) {
	srv := NewServerBuilder(parser.OASVersion320, WithoutValidation()).SetTitle("t").SetVersion("1")
	srv.AddOperation(http.MethodPost, "/in", WithOperationID("in"), WithResponse(http.StatusNoContent, nil))
	src := &countingReader{Reader: strings.NewReader(strings.Repeat("a", maxDispatchBodySize+1))}
	var raw []byte
	var taken int64
	var got int64
	srv.Handle(http.MethodPost, "/in", func(_ context.Context, req *Request) Response {
		raw = req.RawBody
		taken = src.n
		got, _ = io.Copy(io.Discard, req.HTTPRequest.Body)
		return NoContent()
	})
	result, err := srv.BuildServer()
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/in", src)
	req.ContentLength = maxDispatchBodySize + 1
	req.Header.Set("Content-Type", "text/plain")
	rec := httptest.NewRecorder()
	result.Handler.ServeHTTP(rec, req)

	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	assert.Nil(t, raw)
	assert.Zero(t, taken, "a body that declares a length over the limit must not be read before the handler runs")
	assert.Equal(t, int64(maxDispatchBodySize+1), got)
}
