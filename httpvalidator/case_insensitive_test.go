package httpvalidator

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A request's media type reaches the validator already lower-cased by
// mime.ParseMediaType, so a document key spelled in another case still has to
// find its schema: the body is validated, not waved through.
func TestRequestBodyMediaTypeKeyIsCaseInsensitive(t *testing.T) {
	for _, key := range []string{"Application/JSON", "APPLICATION/*", "application/json"} {
		t.Run(key, func(t *testing.T) {
			v, err := New(mustParse(t, `
openapi: "3.0.3"
info: {title: T, version: "1"}
paths:
  /pets:
    post:
      requestBody:
        content:
          `+key+`:
            schema: {type: object, required: [name]}
      responses:
        "200": {description: OK}
`))
			require.NoError(t, err)

			req := httptest.NewRequest("POST", "/pets", bytes.NewBufferString(`{}`))
			req.Header.Set("Content-Type", "application/json")
			result, err := v.ValidateRequest(req)
			require.NoError(t, err)
			assert.False(t, result.Valid, "the body lacks a required property and must be rejected")
		})
	}
}

func TestResponseMediaTypeKeyIsCaseInsensitive(t *testing.T) {
	v, err := New(mustParse(t, `
openapi: "3.0.3"
info: {title: T, version: "1"}
paths:
  /pets:
    get:
      responses:
        "200":
          description: OK
          content:
            Application/JSON:
              schema: {type: object, required: [name]}
`))
	require.NoError(t, err)

	req := httptest.NewRequest("GET", "/pets", nil)
	result, err := v.ValidateResponseData(req, 200, http.Header{"Content-Type": []string{"application/json"}}, []byte(`{}`))
	require.NoError(t, err)
	assert.False(t, result.Valid)
}

// A more specific key wins over a broader one whatever order the map is
// ranged in.
func TestMediaTypeLookupPrefersMostSpecificKey(t *testing.T) {
	v, err := New(mustParse(t, `
openapi: "3.0.3"
info: {title: T, version: "1"}
paths:
  /pets:
    post:
      requestBody:
        content:
          "*/*":
            schema: {type: string}
          "application/*":
            schema: {type: object}
          Application/JSON:
            schema: {type: object, required: [name]}
      responses:
        "200": {description: OK}
`))
	require.NoError(t, err)

	for i := 0; i < 50; i++ {
		req := httptest.NewRequest("POST", "/pets", bytes.NewBufferString(`{"name":"x"}`))
		req.Header.Set("Content-Type", "application/json")
		result, err := v.ValidateRequest(req)
		require.NoError(t, err)
		require.True(t, result.Valid, "run %d: %v", i, result.Errors)

		// {} satisfies application/* and not the exact entry, so a rejection
		// proves the exact entry's schema was the one applied.
		req = httptest.NewRequest("POST", "/pets", bytes.NewBufferString(`{}`))
		req.Header.Set("Content-Type", "application/json")
		result, err = v.ValidateRequest(req)
		require.NoError(t, err)
		require.False(t, result.Valid, "run %d: the exact entry must win", i)
	}
}

// The specification says a header parameter named Accept, Content-Type or
// Authorization SHALL be ignored, in any capitalization.
func TestIgnoredHeaderParametersAreNotValidated(t *testing.T) {
	v, err := New(mustParse(t, `
openapi: "3.0.3"
info: {title: T, version: "1"}
paths:
  /pets:
    get:
      parameters:
        - {name: authorization, in: header, required: true, schema: {type: integer}}
        - {name: ACCEPT, in: header, required: true, schema: {type: integer}}
      responses:
        "200":
          description: OK
          headers:
            content-type:
              required: true
              schema: {type: integer}
`))
	require.NoError(t, err)

	req := httptest.NewRequest("GET", "/pets", nil)
	req.Header.Set("Authorization", "Bearer abc")
	result, err := v.ValidateRequest(req)
	require.NoError(t, err)
	assert.True(t, result.Valid, "got: %v", result.Errors)

	resp, err := v.ValidateResponseData(req, 200, http.Header{"Content-Type": []string{"application/json"}}, nil)
	require.NoError(t, err)
	assert.True(t, resp.Valid, "got: %v", resp.Errors)
}

// With no key naming the media type, `type/*` outranks `*/*`, however the map
// is ranged and whichever key sorts first.
func TestMediaTypeRangesPreferTheNarrowerOne(t *testing.T) {
	v, err := New(mustParse(t, `
openapi: "3.0.3"
info: {title: T, version: "1"}
paths:
  /pets:
    post:
      requestBody:
        content:
          "*/*":
            schema: {type: string}
          "application/*":
            schema: {type: object, required: [name]}
      responses:
        "200": {description: OK}
`))
	require.NoError(t, err)

	for i := 0; i < 50; i++ {
		req := httptest.NewRequest("POST", "/pets", bytes.NewBufferString(`{"name":"x"}`))
		req.Header.Set("Content-Type", "application/json")
		result, err := v.ValidateRequest(req)
		require.NoError(t, err)
		require.True(t, result.Valid, "run %d: %v", i, result.Errors)
	}
}

// In strict mode a header the document defines is known whatever case the
// document and the request spell it in.
func TestStrictModeKnowsDefinedHeadersInAnyCase(t *testing.T) {
	v, err := New(mustParse(t, `
openapi: "3.0.3"
info: {title: T, version: "1"}
paths:
  /pets:
    get:
      parameters:
        - {name: x-api-key, in: header, required: true, schema: {type: string}}
      responses:
        "200": {description: OK}
`))
	require.NoError(t, err)
	v.StrictMode = true

	req := httptest.NewRequest("GET", "/pets", nil)
	req.Header.Set("X-API-KEY", "secret")
	result, err := v.ValidateRequest(req)
	require.NoError(t, err)
	assert.True(t, result.Valid, "got: %v", result.Errors)
}

// A key's parameters do not make it less of a range, and do not make a range
// more specific than a key naming the media type.
func TestMediaTypeKeysWithParametersKeepTheirSpecificity(t *testing.T) {
	for _, wildcard := range []string{"application/*; charset=utf-8", "*/*; q=0.5"} {
		t.Run(wildcard, func(t *testing.T) {
			v, err := New(mustParse(t, `
openapi: "3.0.3"
info: {title: T, version: "1"}
paths:
  /pets:
    post:
      requestBody:
        content:
          "`+wildcard+`":
            schema: {type: object}
          application/json:
            schema: {type: object, required: [name]}
      responses:
        "200": {description: OK}
`))
			require.NoError(t, err)

			req := httptest.NewRequest("POST", "/pets", bytes.NewBufferString(`{}`))
			req.Header.Set("Content-Type", "application/json")
			result, err := v.ValidateRequest(req)
			require.NoError(t, err)
			assert.False(t, result.Valid, "the exact entry's required property must be enforced")
		})
	}
}

// Two keys spelling the same media type differently are equally specific, and
// the sorted-first one is applied every time, whatever order the map is ranged in.
func TestEquallySpecificKeysResolveInSortedOrder(t *testing.T) {
	v, err := New(mustParse(t, `
openapi: "3.0.3"
info: {title: T, version: "1"}
paths:
  /pets:
    post:
      requestBody:
        content:
          application/json:
            schema: {type: object}
          Application/JSON:
            schema: {type: object, required: [name]}
      responses:
        "200": {description: OK}
`))
	require.NoError(t, err)

	for i := 0; i < 50; i++ {
		req := httptest.NewRequest("POST", "/pets", bytes.NewBufferString(`{}`))
		req.Header.Set("Content-Type", "application/json")
		result, err := v.ValidateRequest(req)
		require.NoError(t, err)
		require.False(t, result.Valid, "run %d: Application/JSON sorts first and must apply", i)
	}
}
