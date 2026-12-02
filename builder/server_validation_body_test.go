package builder

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Validation is on by default, and the handler behind it still gets the body.
func TestServerHandlerReadsBodyAfterValidation(t *testing.T) {
	srv := NewServerBuilder(parser.OASVersion320)
	srv.SetTitle("t").SetVersion("1")
	srv.AddOperation(http.MethodPost, "/p",
		WithOperationID("create"),
		WithRequestBody("application/json", map[string]string{}),
		WithResponse(http.StatusNoContent, nil),
	)
	var raw string
	srv.Handle(http.MethodPost, "/p", func(_ context.Context, req *Request) Response {
		raw = string(req.RawBody)
		return NoContent()
	})
	result, err := srv.BuildServer()
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/p", strings.NewReader(`{"name":"rex"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	result.Handler.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	assert.Equal(t, `{"name":"rex"}`, raw)
}
