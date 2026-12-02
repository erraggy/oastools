package httpvalidator

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestValidator(t *testing.T, spec string) *Validator {
	t.Helper()
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	require.NoError(t, err)
	v, err := New(parsed)
	require.NoError(t, err)
	return v
}

func TestReferencedObjectsAreFollowed(t *testing.T) {
	v := newTestValidator(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /p:
    parameters:
      - $ref: '#/components/parameters/A'
    get:
      parameters:
        - $ref: '#/components/parameters/Alias'
      responses:
        "200": {$ref: '#/components/responses/OK'}
    post:
      parameters:
        - $ref: '#/components/parameters/Missing'
        - $ref: '#/components/parameters/Loop'
      requestBody: {$ref: '#/components/requestBodies/R'}
      responses:
        "200": {$ref: '#/components/responses/Missing'}
components:
  parameters:
    A: {name: a, in: query, required: true, schema: {type: integer}}
    Alias: {$ref: '#/components/parameters/B'}
    B: {name: b, in: query, schema: {type: integer}}
    Loop: {$ref: '#/components/parameters/Loop'}
  requestBodies:
    R:
      required: true
      content:
        application/json:
          schema: {type: object, required: [x]}
  responses:
    OK:
      description: ok
      headers:
        X-Count: {$ref: '#/components/headers/Count'}
      content:
        application/json:
          schema: {type: object, required: [x]}
  headers:
    Count: {required: true, schema: {type: integer}}
`)

	requests := []struct {
		name, method, target, body string
		valid                      bool
	}{
		{name: "valid parameters", method: http.MethodGet, target: "/p?a=1&b=2", valid: true},
		{name: "missing required", method: http.MethodGet, target: "/p"},
		{name: "wrong type", method: http.MethodGet, target: "/p?a=x"},
		{name: "wrong type through an alias", method: http.MethodGet, target: "/p?a=1&b=x"},
		{name: "valid body", method: http.MethodPost, target: "/p?a=1", body: `{"x":1}`, valid: true},
		{name: "invalid body", method: http.MethodPost, target: "/p?a=1", body: `{}`},
	}
	for _, tt := range requests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(tt.method, tt.target, strings.NewReader(tt.body))
			if tt.body != "" {
				req.Header.Set("Content-Type", "application/json")
			}
			result, err := v.ValidateRequest(req)
			require.NoError(t, err)
			assert.Equal(t, tt.valid, result.Valid, "%v", result.Errors)
		})
	}

	responses := []struct {
		name, count, body string
		valid             bool
	}{
		{name: "valid", count: "1", body: `{"x":1}`, valid: true},
		{name: "invalid body", count: "1", body: `{}`},
		{name: "invalid header", count: "x", body: `{"x":1}`},
		{name: "missing header", body: `{"x":1}`},
	}
	for _, tt := range responses {
		t.Run("response "+tt.name, func(t *testing.T) {
			headers := http.Header{"Content-Type": {"application/json"}}
			if tt.count != "" {
				headers.Set("X-Count", tt.count)
			}
			req := httptest.NewRequest(http.MethodGet, "/p?a=1", nil)
			result, err := v.ValidateResponseData(req, http.StatusOK, headers, []byte(tt.body))
			require.NoError(t, err)
			assert.Equal(t, tt.valid, result.Valid, "%v", result.Errors)
		})
	}
}

func TestOAS2ReferencedObjectsAreFollowed(t *testing.T) {
	v := newTestValidator(t, `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /p:
    get:
      parameters:
        - $ref: '#/parameters/A'
      responses:
        "200": {$ref: '#/responses/OK'}
parameters:
  A: {name: a, in: query, required: true, type: integer}
responses:
  OK:
    description: ok
    schema: {type: object, required: [x]}
`)

	for target, valid := range map[string]bool{"/p?a=1": true, "/p": false, "/p?a=x": false} {
		result, err := v.ValidateRequest(httptest.NewRequest(http.MethodGet, target, nil))
		require.NoError(t, err)
		assert.Equal(t, valid, result.Valid, "%s: %v", target, result.Errors)
	}

	req := httptest.NewRequest(http.MethodGet, "/p?a=1", nil)
	headers := http.Header{"Content-Type": {"application/json"}}
	result, err := v.ValidateResponseData(req, http.StatusOK, headers, []byte(`{}`))
	require.NoError(t, err)
	assert.False(t, result.Valid)
}

func TestOAS3FormFieldsAreTyped(t *testing.T) {
	v := newTestValidator(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /f:
    post:
      requestBody:
        content:
          application/x-www-form-urlencoded:
            schema:
              type: object
              properties:
                n: {type: integer}
                r: {type: number}
                b: {type: boolean}
                s: {type: string}
                ids: {type: array, items: {type: integer}}
      responses: {"200": {description: ok}}
`)

	for body, valid := range map[string]bool{
		"n=5&r=1.5&b=true&s=7": true,
		"ids=1&ids=2":          true,
		"ids=1":                true,
		"other=x":              true,
		"n=x":                  false,
		"b=maybe":              false,
		"ids=1&ids=x":          false,
	} {
		req := httptest.NewRequest(http.MethodPost, "/f", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		result, err := v.ValidateRequest(req)
		require.NoError(t, err)
		assert.Equal(t, valid, result.Valid, "%s: %v", body, result.Errors)
	}
}

func TestLongReferenceChainIsFollowed(t *testing.T) {
	var chain strings.Builder
	for i := range 20 {
		fmt.Fprintf(&chain, "    R%d: {$ref: '#/components/requestBodies/R%d'}\n", i, i+1)
	}
	v := newTestValidator(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /p:
    post:
      requestBody: {$ref: '#/components/requestBodies/R0'}
      responses: {"200": {description: ok}}
  /loop:
    post:
      requestBody: {$ref: '#/components/requestBodies/Loop'}
      responses: {"200": {description: ok}}
components:
  requestBodies:
    Loop: {$ref: '#/components/requestBodies/Loop'}
    R20: {required: true, content: {application/json: {schema: {type: object}}}}
`+chain.String())

	for target, valid := range map[string]bool{"/p": false, "/loop": true} {
		result, err := v.ValidateRequest(httptest.NewRequest(http.MethodPost, target, nil))
		require.NoError(t, err)
		assert.Equal(t, valid, result.Valid, "%s: %v", target, result.Errors)
	}
}

func TestSelfReferentialItemsDoNotRecurse(t *testing.T) {
	self := &parser.Items{Type: "array"}
	self.Items = self
	first := &parser.Items{Type: "array", Items: &parser.Items{Type: "array"}}
	first.Items.Items = first.Items

	for _, items := range []*parser.Items{self, first} {
		v, err := New(&parser.ParseResult{
			OASVersion: parser.OASVersion20,
			Document: &parser.OAS2Document{Paths: parser.Paths{"/p": {Get: &parser.Operation{
				Parameters: []*parser.Parameter{{Name: "q", In: parser.ParamInQuery, Type: "array", Items: items}},
			}}}},
		})
		require.NoError(t, err)

		result, err := v.ValidateRequest(httptest.NewRequest(http.MethodGet, "/p?q=a,b", nil))
		require.NoError(t, err)
		assert.True(t, result.Valid, "%v", result.Errors)
		assert.Equal(t, []any{"a", "b"}, result.QueryParams["q"])
	}
}

func TestReferenceNamesAndUnfollowableReferences(t *testing.T) {
	v := newTestValidator(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /encoded:
    post:
      requestBody: {$ref: '#/components/requestBodies/P%65t'}
      responses: {"200": {description: ok}}
  /external:
    post:
      requestBody: {$ref: 'other.yaml#/components/requestBodies/Pet'}
      responses: {"200": {description: ok}}
components:
  requestBodies:
    Pet: {required: true, content: {application/json: {schema: {type: object}}}}
`)

	for target, valid := range map[string]bool{"/encoded": false, "/external": true} {
		result, err := v.ValidateRequest(httptest.NewRequest(http.MethodPost, target, nil))
		require.NoError(t, err)
		assert.Equal(t, valid, result.Valid, "%s: %v", target, result.Errors)
	}
}

// A document with no components has nothing for a reference to name.
func TestReferencesWithoutComponents(t *testing.T) {
	v := newTestValidator(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /p:
    post:
      parameters: [{$ref: '#/components/parameters/A'}]
      requestBody: {$ref: '#/components/requestBodies/R'}
      responses:
        "200":
          description: ok
          headers:
            X-A: {$ref: '#/components/headers/H'}
`)

	req := httptest.NewRequest(http.MethodPost, "/p", nil)
	result, err := v.ValidateRequest(req)
	require.NoError(t, err)
	assert.True(t, result.Valid, "%v", result.Errors)

	response, err := v.ValidateResponseData(req, http.StatusOK, http.Header{}, nil)
	require.NoError(t, err)
	assert.True(t, response.Valid, "%v", response.Errors)
}
