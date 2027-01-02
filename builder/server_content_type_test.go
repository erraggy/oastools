package builder

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
)

// The sender chooses the header, and a server takes one of about a megabyte.
func TestALongContentTypeIsReadForItsTypeAlone(t *testing.T) {
	srv := NewServerBuilder(parser.OASVersion303, WithoutValidation()).SetTitle("t").SetVersion("1")
	srv.AddOperation(http.MethodPost, "/p", WithOperationID("p"), WithResponse(http.StatusOK, struct{}{}))
	var body any
	srv.Handle(http.MethodPost, "/p", func(_ context.Context, r *Request) Response {
		body = r.Body
		return JSON(http.StatusOK, nil)
	})
	handler := srv.MustBuildServer().Handler

	var header strings.Builder
	header.WriteString("Application/JSON")
	for i := 0; header.Len() < 100_000; i++ {
		fmt.Fprintf(&header, ";a*%d=b", i)
	}
	req := httptest.NewRequest(http.MethodPost, "/p", strings.NewReader(`{"a":1}`))
	req.Header.Set("Content-Type", header.String())
	handler.ServeHTTP(httptest.NewRecorder(), req)
	assert.Equal(t, map[string]any{"a": 1.0}, body)

	cost := testing.Benchmark(func(b *testing.B) {
		for b.Loop() {
			req.Body = io.NopCloser(strings.NewReader(`{"a":1}`))
			handler.ServeHTTP(httptest.NewRecorder(), req)
		}
	}).AllocedBytesPerOp()
	assert.Less(t, cost, int64(20_000))
}
