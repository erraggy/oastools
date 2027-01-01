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

func TestRequiredBodyMustBePresent(t *testing.T) {
	v := newTestValidator(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /p:
    post:
      requestBody:
        required: true
        content:
          application/json: {schema: {type: object}}
          multipart/form-data: {schema: {type: object}}
      responses: {"204": {description: ok}}
`)

	tests := []struct {
		name        string
		body        io.ReadCloser
		contentType string
		valid       bool
	}{
		{name: "nil body"},
		{name: "no body", body: http.NoBody},
		{name: "empty body", body: io.NopCloser(strings.NewReader("")), contentType: "application/json"},
		{name: "empty multipart", body: http.NoBody, contentType: "multipart/form-data; boundary=x"},
		{name: "unreadable", body: io.NopCloser(iotest.ErrReader(io.ErrClosedPipe))},
		{name: "present", body: io.NopCloser(strings.NewReader(`{}`)), contentType: "application/json", valid: true},
		{name: "multipart", body: io.NopCloser(strings.NewReader("--x--")), contentType: "multipart/form-data; boundary=x", valid: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/p", nil)
			req.Body = tt.body
			req.ContentLength = 0 // unknown, as on a client request
			if tt.contentType != "" {
				req.Header.Set("Content-Type", tt.contentType)
			}
			result, err := v.ValidateRequest(req)
			require.NoError(t, err)
			assert.Equal(t, tt.valid, result.Valid, "%v", result.Errors)

			if tt.valid {
				rest, err := io.ReadAll(req.Body)
				require.NoError(t, err)
				assert.NotEmpty(t, rest)
				assert.Contains(t, []string{`{}`, "--x--"}, string(rest), "the body is left whole")
			}
		})
	}
}

func TestOAS2RequiredFormFieldsWithoutABody(t *testing.T) {
	v := newTestValidator(t, `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /f:
    post:
      parameters:
        - {name: b, in: formData, required: true, type: string}
        - {name: a, in: formData, required: true, type: string}
        - {name: c, in: formData, type: string}
      responses: {"204": {description: ok}}
`)
	result, err := v.ValidateRequest(httptest.NewRequest(http.MethodPost, "/f", nil))
	require.NoError(t, err)
	require.Len(t, result.Errors, 2)
	assert.Equal(t, "requestBody.a", result.Errors[0].Path)
	assert.Equal(t, "requestBody.b", result.Errors[1].Path)
}

func TestEmptyOptionalTextBodyWarns(t *testing.T) {
	v := newTestValidator(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /p:
    post:
      requestBody:
        content:
          text/plain: {schema: {type: string}}
      responses: {"204": {description: ok}}
`)
	req := httptest.NewRequest(http.MethodPost, "/p", strings.NewReader(""))
	req.Header.Set("Content-Type", "text/plain")

	result, err := v.ValidateRequest(req)
	require.NoError(t, err)
	assert.True(t, result.Valid, "%v", result.Errors)
	require.Len(t, result.Warnings, 1)
	assert.Equal(t, "request body is empty", result.Warnings[0].Message)
}

// Middleware calling FormValue drains the body into PostForm before validation.
func TestAlreadyParsedFormIsTheBody(t *testing.T) {
	specs := map[string]string{
		"2.0": `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /f:
    post:
      parameters: [{name: n, in: formData, required: true, type: integer}]
      responses: {"200": {description: ok}}
`,
		"3.0": `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /f:
    post:
      requestBody:
        required: true
        content:
          application/x-www-form-urlencoded:
            schema: {type: object, required: [n], properties: {n: {type: integer}}}
      responses: {"200": {description: ok}}
`,
	}
	for version, spec := range specs {
		v := newTestValidator(t, spec)
		for body, valid := range map[string]bool{"n=1": true, "n=x": false, "": false} {
			req := httptest.NewRequest(http.MethodPost, "/f", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			require.NoError(t, req.ParseForm())

			result, err := v.ValidateRequest(req)
			require.NoError(t, err)
			assert.Equal(t, valid, result.Valid, "%s %q: %v", version, body, result.Errors)
		}
	}
}

func TestAlreadyParsedMultipartCountsAsPresent(t *testing.T) {
	v := newTestValidator(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /f:
    post:
      requestBody:
        required: true
        content:
          multipart/form-data: {schema: {type: object}}
      responses: {"200": {description: ok}}
`)
	req := httptest.NewRequest(http.MethodPost, "/f",
		strings.NewReader("--x\r\nContent-Disposition: form-data; name=\"n\"\r\n\r\n1\r\n--x--\r\n"))
	req.Header.Set("Content-Type", "multipart/form-data; boundary=x")
	require.NoError(t, req.ParseMultipartForm(1<<10))

	result, err := v.ValidateRequest(req)
	require.NoError(t, err)
	assert.True(t, result.Valid, "%v", result.Errors)
}

// failOnce reports its error once and then EOF, as a broken connection can.
type failOnce struct{ err error }

func (f *failOnce) Read([]byte) (int, error) {
	err := f.err
	f.err = io.EOF
	return 0, err
}

func TestBodyReadErrorReachesTheHandler(t *testing.T) {
	v := newTestValidator(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /p:
    post:
      requestBody:
        required: true
        content:
          text/plain: {schema: {type: string}}
      responses: {"204": {description: ok}}
`)
	for _, sent := range []string{"", "partial"} {
		req := httptest.NewRequest(http.MethodPost, "/p", nil)
		req.Header.Set("Content-Type", "text/plain")
		req.Body = io.NopCloser(io.MultiReader(strings.NewReader(sent), &failOnce{err: io.ErrUnexpectedEOF}))

		result, err := v.ValidateRequest(req)
		require.NoError(t, err)
		assert.False(t, result.Valid, "%q", sent)

		got, err := io.ReadAll(req.Body)
		require.ErrorIs(t, err, io.ErrUnexpectedEOF, "%q", sent)
		assert.Equal(t, sent, string(got))
	}
}

func TestAlreadyParsedFormIsHeldToTheSizeLimit(t *testing.T) {
	v := newTestValidator(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /f:
    post:
      requestBody:
        content:
          application/x-www-form-urlencoded: {schema: {type: object}}
      responses: {"200": {description: ok}}
`)
	v.maxBodySize = 8
	for body, valid := range map[string]bool{"n=123456": true, "n=1234567": false} {
		req := httptest.NewRequest(http.MethodPost, "/f", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		require.NoError(t, req.ParseForm())

		result, err := v.ValidateRequest(req)
		require.NoError(t, err)
		assert.Equal(t, valid, result.Valid, "%q: %v", body, result.Errors)
	}
}

func TestMissingContentTypeWarnsOnlyWithABody(t *testing.T) {
	v := newTestValidator(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /p:
    get:
      responses: {"200": {description: ok}}
    post:
      requestBody:
        content:
          application/json: {schema: {type: object}}
      responses: {"204": {description: ok}}
`)

	tests := []struct {
		name   string
		method string
		body   io.Reader
		warns  bool
	}{
		{name: "no body declared or sent", method: http.MethodGet},
		{name: "optional body not sent", method: http.MethodPost},
		{name: "empty body of unknown length", method: http.MethodPost, body: io.NopCloser(strings.NewReader(""))},
		{name: "body not declared", method: http.MethodGet, body: strings.NewReader(`{}`), warns: true},
		{name: "optional body sent", method: http.MethodPost, body: strings.NewReader(`{}`), warns: true},
		{name: "unreadable body", method: http.MethodPost, body: iotest.ErrReader(io.ErrClosedPipe), warns: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(tt.method, "/p", tt.body)
			result, err := v.ValidateRequest(req)
			require.NoError(t, err)
			assert.True(t, result.Valid, "%v", result.Errors)
			if !tt.warns {
				assert.Empty(t, result.Warnings)
				return
			}
			require.Len(t, result.Warnings, 1)
			assert.Equal(t, "Content-Type header is missing", result.Warnings[0].Message)
			if tt.name != "unreadable body" {
				rest, err := io.ReadAll(req.Body)
				require.NoError(t, err)
				assert.Equal(t, `{}`, string(rest), "the body is left whole")
			}
		})
	}
}
