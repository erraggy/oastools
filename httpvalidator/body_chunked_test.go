package httpvalidator

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A streamed request reaches a server with ContentLength -1, so only reading it
// says whether it has a body.
func TestChunkedRequestBodyPresence(t *testing.T) {
	v := newTestValidator(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /p:
    post:
      requestBody:
        required: true
        content:
          application/json: {schema: {type: object, required: [name]}}
      responses: {"204": {description: ok}}
`)

	type seen struct {
		length int64
		valid  bool
		body   string
		err    error
	}
	got := make(chan seen, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s := seen{length: r.ContentLength}
		result, err := v.ValidateRequest(r)
		s.err = err
		if err == nil {
			s.valid = result.Valid
			body, err := io.ReadAll(r.Body)
			s.body, s.err = string(body), err
		}
		got <- s
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	tests := []struct {
		name, body string
		valid      bool
	}{
		{name: "empty"},
		{name: "valid", body: `{"name":"rex"}`, valid: true},
		{name: "invalid", body: `{}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Wrapped so the client cannot learn the length, and delivered a
			// byte at a time.
			body := io.NopCloser(iotest.OneByteReader(strings.NewReader(tt.body)))
			req, err := http.NewRequest(http.MethodPost, server.URL+"/p", body)
			require.NoError(t, err)
			req.ContentLength = -1
			req.Header.Set("Content-Type", "application/json")

			resp, err := server.Client().Do(req)
			require.NoError(t, err)
			require.NoError(t, resp.Body.Close())

			s := <-got
			require.NoError(t, s.err)
			assert.Equal(t, int64(-1), s.length, "the request must arrive chunked")
			assert.Equal(t, tt.valid, s.valid)
			assert.Equal(t, tt.body, s.body, "the handler reads the whole body")
		})
	}
}
