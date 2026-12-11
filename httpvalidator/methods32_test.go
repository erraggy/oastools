package httpvalidator

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const methods32Spec = `
openapi: "3.2.0"
info:
  title: Test
  version: "1.0"
paths:
  /items:
    query:
      requestBody:
        required: true
        content:
          application/json:
            schema:
              type: object
              required: [term]
              properties:
                term:
                  type: string
      responses:
        "200":
          description: OK
          content:
            application/json:
              schema:
                type: object
                required: [count]
                properties:
                  count:
                    type: integer
    additionalOperations:
      PURGE:
        responses:
          "204":
            description: Purged
          "200":
            description: OK
            content:
              application/json:
                schema:
                  type: object
                  required: [purged]
                  properties:
                    purged:
                      type: boolean
`

const methods31Spec = `
openapi: "3.1.0"
info:
  title: Test
  version: "1.0"
paths:
  /items:
    get:
      responses:
        "200":
          description: OK
    query:
      responses:
        "200":
          description: OK
    additionalOperations:
      PURGE:
        responses:
          "200":
            description: OK
`

const fixedKeySpec = `
openapi: "3.2.0"
info:
  title: Test
  version: "1.0"
paths:
  /items:
    post:
      responses:
        "200":
          description: OK
    additionalOperations:
      GET:
        responses:
          "200":
            description: OK
      get:
        responses:
          "200":
            description: OK
`

func jsonRequest(method, target, body string) *http.Request {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	return req
}

func TestValidateRequest_OAS32Methods(t *testing.T) {
	tests := []struct {
		name      string
		spec      string
		req       func() *http.Request
		wantValid bool
		wantMsg   string
	}{
		{
			name:      "QUERY with a valid body",
			spec:      methods32Spec,
			req:       func() *http.Request { return jsonRequest("QUERY", "/items", `{"term":"rex"}`) },
			wantValid: true,
		},
		{
			name:    "QUERY with an invalid body",
			spec:    methods32Spec,
			req:     func() *http.Request { return jsonRequest("QUERY", "/items", `{"term":5}`) },
			wantMsg: "expected type string but got number",
		},
		{
			name:      "custom method",
			spec:      methods32Spec,
			req:       func() *http.Request { return httptest.NewRequest("PURGE", "/items", nil) },
			wantValid: true,
		},
		{
			name:    "custom method in another capitalization",
			spec:    methods32Spec,
			req:     func() *http.Request { return httptest.NewRequest("purge", "/items", nil) },
			wantMsg: "method purge not allowed",
		},
		{
			name:    "QUERY below 3.2",
			spec:    methods31Spec,
			req:     func() *http.Request { return jsonRequest("QUERY", "/items", `{}`) },
			wantMsg: "method QUERY not allowed",
		},
		{
			name:    "custom method below 3.2",
			spec:    methods31Spec,
			req:     func() *http.Request { return httptest.NewRequest("PURGE", "/items", nil) },
			wantMsg: "method PURGE not allowed",
		},
		{
			name:    "an additionalOperations key naming a fixed method never answers it",
			spec:    fixedKeySpec,
			req:     func() *http.Request { return httptest.NewRequest(http.MethodGet, "/items", nil) },
			wantMsg: "method GET not allowed",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v, err := New(mustParse(t, tt.spec))
			require.NoError(t, err)
			result, err := v.ValidateRequest(tt.req())
			require.NoError(t, err)
			assert.Equal(t, tt.wantValid, result.Valid, "%v", result.Errors)
			if tt.wantMsg != "" {
				require.NotEmpty(t, result.Errors)
				assert.Contains(t, result.Errors[0].Message, tt.wantMsg)
			}

			// The same through the entry point that skips some checks.
			skipped, err := ValidateRequestWithOptions(tt.req(),
				WithParsed(mustParse(t, tt.spec)), WithSkipCookieValidation(true))
			require.NoError(t, err)
			assert.Equal(t, tt.wantValid, skipped.Valid, "%v", skipped.Errors)
			if tt.wantMsg != "" {
				require.NotEmpty(t, skipped.Errors)
				assert.Contains(t, skipped.Errors[0].Message, tt.wantMsg)
			}
		})
	}
}

func TestValidateResponse_OAS32Methods(t *testing.T) {
	tests := []struct {
		name      string
		method    string
		body      string
		wantValid bool
	}{
		{name: "QUERY matching response", method: "QUERY", body: `{"count":3}`, wantValid: true},
		{name: "QUERY mismatched response", method: "QUERY", body: `{"count":"three"}`},
		{name: "PURGE matching response", method: "PURGE", body: `{"purged":true}`, wantValid: true},
		{name: "PURGE mismatched response", method: "PURGE", body: `{"purged":"yes"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v, err := New(mustParse(t, methods32Spec))
			require.NoError(t, err)
			headers := http.Header{"Content-Type": []string{"application/json"}}

			req := httptest.NewRequest(tt.method, "/items", nil)
			result, err := v.ValidateResponseData(req, http.StatusOK, headers, []byte(tt.body))
			require.NoError(t, err)
			assert.Equal(t, tt.wantValid, result.Valid, "%v", result.Errors)

			rec := httptest.NewRecorder()
			rec.Header().Set("Content-Type", "application/json")
			rec.WriteHeader(http.StatusOK)
			_, _ = rec.WriteString(tt.body)
			result, err = v.ValidateResponse(req, rec.Result())
			require.NoError(t, err)
			assert.Equal(t, tt.wantValid, result.Valid, "%v", result.Errors)
		})
	}
}

// A ParseResult built in Go may carry no version, and every operation its
// document holds then counts.
func TestGetOperation_UnknownVersionCountsEveryOperation(t *testing.T) {
	query := &parser.Operation{OperationID: "q"}
	purge := &parser.Operation{OperationID: "p"}
	doc := &parser.OAS3Document{
		OpenAPI: "3.2.0",
		Info:    &parser.Info{Title: "t", Version: "1"},
		Paths: parser.Paths{"/items": {
			Query:                query,
			AdditionalOperations: map[string]*parser.Operation{"PURGE": purge},
		}},
	}
	v, err := New(&parser.ParseResult{Document: doc})
	require.NoError(t, err)

	result, err := v.ValidateRequest(httptest.NewRequest("QUERY", "/items", nil))
	require.NoError(t, err)
	assert.True(t, result.Valid, "%v", result.Errors)

	result, err = v.ValidateRequest(httptest.NewRequest("PURGE", "/items", nil))
	require.NoError(t, err)
	assert.True(t, result.Valid, "%v", result.Errors)
}

func TestValidateRequest_UndeclaredMethodPath(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(methods32Spec)))
	require.NoError(t, err)
	v, err := New(parsed)
	require.NoError(t, err)

	tests := []struct {
		method string
		path   string
	}{
		{method: "GET", path: "/items.get"},
		{method: "get", path: "/items.get"},
		{method: "LINK", path: "/items.LINK"},
		{method: "purge", path: "/items.purge"},
	}
	for _, tt := range tests {
		t.Run(tt.method, func(t *testing.T) {
			result, err := v.ValidateRequest(httptest.NewRequest(tt.method, "/items", nil))
			require.NoError(t, err)
			require.Len(t, result.Errors, 1)
			assert.Equal(t, tt.path, result.Errors[0].Path)

			skipped, err := ValidateRequestWithOptions(httptest.NewRequest(tt.method, "/items", nil),
				WithParsed(parsed), WithSkipBodyValidation(true))
			require.NoError(t, err)
			require.Len(t, skipped.Errors, 1)
			assert.Equal(t, tt.path, skipped.Errors[0].Path)
		})
	}
}

func TestValidateRequest_TraceNeedsOAS3(t *testing.T) {
	tests := []struct {
		name    string
		spec    string
		allowed bool
	}{
		{
			name: "2.0",
			spec: `
swagger: "2.0"
info:
  title: Test
  version: "1.0"
paths:
  /items:
    trace:
      responses:
        "200":
          description: OK
`,
			allowed: false,
		},
		{
			name: "3.0.3",
			spec: `
openapi: "3.0.3"
info:
  title: Test
  version: "1.0"
paths:
  /items:
    trace:
      responses:
        "200":
          description: OK
`,
			allowed: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(tt.spec)))
			require.NoError(t, err)
			v, err := New(parsed)
			require.NoError(t, err)

			result, err := v.ValidateRequest(httptest.NewRequest(http.MethodTrace, "/items", nil))
			require.NoError(t, err)
			if tt.allowed {
				assert.Empty(t, result.Errors)
				return
			}
			require.Len(t, result.Errors, 1)
			assert.Contains(t, result.Errors[0].Message, "method TRACE not allowed")
		})
	}
}
