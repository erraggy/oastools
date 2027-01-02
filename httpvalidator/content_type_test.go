package httpvalidator

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func contentTypeValidator(t *testing.T) *Validator {
	t.Helper()
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /p:
    post:
      requestBody: {required: true, content: {application/problem+json: {schema: {type: object}}}}
      responses: {"200": {description: ok, content: {application/problem+json: {schema: {type: object}}}}}
`)))
	require.NoError(t, err)
	v, err := New(parsed)
	require.NoError(t, err)
	return v
}

// longContentType returns a media type with parameters that are costly to parse.
func longContentType(size int) string {
	var b strings.Builder
	b.WriteString("application/problem+json")
	for i := 0; b.Len() < size; i++ {
		fmt.Fprintf(&b, ";a*%d=b", i)
	}
	return b.String()
}

func TestContentTypeHeaderLength(t *testing.T) {
	v := contentTypeValidator(t)
	for _, tt := range []struct {
		name, contentType         string
		wantRequest, wantResponse string // the error; empty for a valid message
	}{
		{name: "parameter", contentType: "application/problem+json; charset=utf-8"},
		{name: "malformed parameter", contentType: "application/problem+json; charset", wantRequest: "invalid Content-Type header"},
		{
			name: "too long", contentType: longContentType(2 << 10),
			wantRequest: "invalid Content-Type header", wantResponse: "invalid Content-Type header",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/p", strings.NewReader(`{}`))
			req.Header.Set("Content-Type", tt.contentType)
			request, err := v.ValidateRequest(req)
			require.NoError(t, err)
			response, err := v.ValidateResponseData(req, 200, req.Header, []byte(`{}`))
			require.NoError(t, err)

			for _, got := range []struct {
				errs       []ValidationError
				path, want string
			}{
				{request.Errors, "requestBody", tt.wantRequest},
				{response.Errors, "response.body", tt.wantResponse},
			} {
				if got.want == "" {
					assert.Empty(t, got.errs)
					continue
				}
				require.Len(t, got.errs, 1)
				assert.Equal(t, got.path, got.errs[0].Path)
				assert.Contains(t, got.errs[0].Message, got.want)
				assert.Less(t, len(got.errs[0].Message), 300)
			}
		})
	}
}

// The sender chooses the header, and a server takes one of about a megabyte.
func TestALongContentTypeCostsLittle(t *testing.T) {
	v := contentTypeValidator(t)
	req := httptest.NewRequest(http.MethodPost, "/p", nil)
	req.Header.Set("Content-Type", longContentType(100_000))
	cost := testing.Benchmark(func(b *testing.B) {
		for b.Loop() {
			req.Body = io.NopCloser(strings.NewReader(`{}`))
			_, _ = v.ValidateRequest(req)
			_, _ = v.ValidateResponseData(req, 200, req.Header, []byte(`{}`))
		}
	}).AllocedBytesPerOp()
	assert.Less(t, cost, int64(20_000))
}
