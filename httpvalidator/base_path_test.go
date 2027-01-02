package httpvalidator

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// basePathValidator returns a Validator for a document written in YAML.
func basePathValidator(t *testing.T, doc string) *Validator {
	t.Helper()
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(doc)))
	require.NoError(t, err)
	v, err := New(parsed)
	require.NoError(t, err)
	return v
}

// reading sends a request through each entry point that finds an operation and
// returns the template and whether the request was accepted, which all of them
// have to agree on.
func reading(t *testing.T, v *Validator, method, target string) (template string, ok bool) {
	t.Helper()
	req := httptest.NewRequest(method, target, nil)

	request, err := v.ValidateRequest(req)
	require.NoError(t, err)
	skipping, err := v.validateRequestWithSkips(req, &config{skipQueryValidation: true})
	require.NoError(t, err)
	data, err := v.ValidateResponseData(req, http.StatusOK, http.Header{}, nil)
	require.NoError(t, err)
	response, err := v.ValidateResponse(req, &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: http.NoBody})
	require.NoError(t, err)

	assert.Equal(t, request.MatchedPath, skipping.MatchedPath)
	assert.Equal(t, request.MatchedPath, data.MatchedPath)
	assert.Equal(t, request.MatchedPath, response.MatchedPath)
	assert.Equal(t, request.Valid, skipping.Valid)
	assert.Equal(t, request.Valid, data.Valid)
	assert.Equal(t, request.Valid, response.Valid)
	return request.MatchedPath, request.Valid
}

// petsServedAt is a document with the two paths /pets and /pets/{id}, and root
// holding the fields that say where it is served.
func petsServedAt(version, root string) string {
	return version + `
info: {title: t, version: "1"}
` + root + `
paths:
  /pets:
    get:
      responses: {"200": {description: ok}}
  /pets/{id}:
    get:
      parameters:
        - ` + map[bool]string{
		true:  `{name: id, in: path, required: true, type: integer}`,
		false: `{name: id, in: path, required: true, schema: {type: integer}}`,
	}[strings.HasPrefix(version, "swagger")] + `
      responses: {"200": {description: ok}}
`
}

func TestRequestUnderABasePath(t *testing.T) {
	const oas2, oas3 = `swagger: "2.0"`, `openapi: 3.0.3`
	tests := []struct {
		name    string
		version string
		root    string
		accept  []string
		refuse  []string
	}{
		{
			name: "a server url with a path", version: oas3,
			root:   `servers: [{url: "https://api.example.com/v1"}]`,
			accept: []string{"/v1/pets"},
			refuse: []string{"/pets", "/v1", "/v1/", "/v1pets", "/v1.evil/pets", "/v11/pets", "/V1/pets", "/v2/pets", "/v1/v1/pets", "/v1/pets/", "/v1//pets"},
		},
		{
			name: "an OAS 2.0 basePath", version: oas2,
			root:   `basePath: /v1`,
			accept: []string{"/v1/pets"},
			refuse: []string{"/pets", "/v1", "/v1pets", "/v2/pets"},
		},
		{name: "no servers", version: oas3, accept: []string{"/pets"}, refuse: []string{"/v1/pets"}},
		{name: "no basePath", version: oas2, accept: []string{"/pets"}, refuse: []string{"/v1/pets"}},
		{name: "a trailing slash", version: oas3, root: `servers: [{url: "https://h/v1/"}]`, accept: []string{"/v1/pets"}, refuse: []string{"/v1//pets", "/pets"}},
		{name: "a basePath with a trailing slash", version: oas2, root: `basePath: /v1/`, accept: []string{"/v1/pets"}},
		{name: "a basePath of a slash", version: oas2, root: `basePath: /`, accept: []string{"/pets"}, refuse: []string{"//pets"}},
		{name: "a basePath with no leading slash", version: oas2, root: `basePath: v1`, accept: []string{"/pets"}, refuse: []string{"/v1/pets"}},
		{name: "a url that is a path", version: oas3, root: `servers: [{url: /api/v1}]`, accept: []string{"/api/v1/pets"}, refuse: []string{"/api/pets", "/v1/pets", "/pets"}},
		{name: "a url relative to the document", version: oas3, root: `servers: [{url: v1}]`, accept: []string{"/pets"}, refuse: []string{"/v1/pets"}},
		{name: "a url that is no url", version: oas3, root: `servers: [{url: "https://h:port/v1"}]`, accept: []string{"/pets"}, refuse: []string{"/v1/pets"}},
		{name: "a percent-encoded path", version: oas3, root: `servers: [{url: "https://h/my%20api"}]`, accept: []string{"/my%20api/pets"}},
		{name: "a percent-encoded basePath", version: oas2, root: `basePath: /my%20api`, accept: []string{"/my%20api/pets"}},
		{name: "a basePath with a bad escape", version: oas2, root: `basePath: /a%zz`, accept: []string{"/pets"}, refuse: []string{"/a%25zz/pets"}},
		{name: "a path outside ASCII", version: oas3, root: `servers: [{url: "https://h/é"}]`, accept: []string{"/%C3%A9/pets"}},
		{
			name: "several servers", version: oas3,
			root:   `servers: [{url: "https://h/v1"}, {url: "https://h/v1/beta"}, {url: "https://h"}]`,
			accept: []string{"/v1/pets", "/v1/beta/pets", "/pets"},
			refuse: []string{"/beta/pets"},
		},
		{
			name: "a variable with an enum", version: oas3,
			root:   `servers: [{url: "https://{env}.h/{v}", variables: {env: {default: a, enum: [a, b]}, v: {default: v1, enum: [v1, v2]}}}]`,
			accept: []string{"/v1/pets", "/v2/pets"},
			refuse: []string{"/v3/pets", "/a/pets", "/pets"},
		},
		{
			name: "a variable without an enum is read at its default", version: oas3,
			root:   `servers: [{url: "https://h/{v}", variables: {v: {default: v1}}}]`,
			accept: []string{"/v1/pets"},
			refuse: []string{"/v2/pets", "/pets"},
		},
		{
			name: "a variable that holds the whole address", version: oas3,
			root:   `servers: [{url: "{base}/x", variables: {base: {default: "https://h/v1", enum: ["https://h/v1", "https://h/v2"]}}}]`,
			accept: []string{"/v1/x/pets", "/v2/x/pets"},
			refuse: []string{"/x/pets"},
		},
		{name: "a variable nothing declares", version: oas3, root: `servers: [{url: "https://h/{v}"}]`, accept: []string{"/pets"}, refuse: []string{"/v1/pets", "/%7Bv%7D/pets"}},
		{name: "a server with no value", version: oas3, root: "servers:\n  -\n  - {url: /v1}", accept: []string{"/v1/pets"}, refuse: []string{"/pets"}},
		{name: "a url that cannot be read beside one that can", version: oas3, root: `servers: [{url: v2}, {url: /v1}]`, accept: []string{"/v1/pets"}, refuse: []string{"/pets", "/v2/pets"}},
		{name: "an empty url", version: oas3, root: `servers: [{url: ""}]`, accept: []string{"/pets"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := basePathValidator(t, petsServedAt(tt.version, tt.root))
			for _, target := range tt.accept {
				template, ok := reading(t, v, http.MethodGet, target)
				assert.True(t, ok, target)
				assert.Equal(t, "/pets", template, target)
			}
			for _, target := range tt.refuse {
				_, ok := reading(t, v, http.MethodGet, target)
				assert.False(t, ok, target)
			}
		})
	}
}

func TestPathParametersUnderABasePath(t *testing.T) {
	v := basePathValidator(t, petsServedAt(`openapi: 3.0.3`, `servers: [{url: /v1}]`))

	result, err := v.ValidateRequest(httptest.NewRequest(http.MethodGet, "/v1/pets/7", nil))
	require.NoError(t, err)
	assert.True(t, result.Valid, result.Errors)
	assert.Equal(t, "/pets/{id}", result.MatchedPath)
	assert.Equal(t, int64(7), result.PathParams["id"])

	result, err = v.ValidateRequest(httptest.NewRequest(http.MethodGet, "/v1/pets/seven", nil))
	require.NoError(t, err)
	assert.False(t, result.Valid)
	assert.Equal(t, "/pets/{id}", result.MatchedPath)
}

func TestAMethodThePathLacksUnderABasePath(t *testing.T) {
	v := basePathValidator(t, petsServedAt(`openapi: 3.0.3`, `servers: [{url: /v1}]`))

	result, err := v.ValidateRequest(httptest.NewRequest(http.MethodDelete, "/v1/pets", nil))
	require.NoError(t, err)
	require.Len(t, result.Errors, 1)
	assert.Equal(t, "/pets", result.MatchedPath)
	assert.Contains(t, result.Errors[0].Message, "not allowed")
}

// A path that fits two base paths and names another template under each is
// refused: checking one operation while the server runs the other would skip
// what the other requires.
func TestAPathThatFitsTwoBasePaths(t *testing.T) {
	const doc = `openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "http://localhost:8080"}, {url: "https://api.example.com/v1"}]
paths:
  /pets:
    parameters:
      - {name: X-Key, in: header, required: true, schema: {type: string}}
    get: {responses: {"200": {description: ok}}}
  /{version}/pets:
    parameters:
      - {name: version, in: path, required: true, schema: {type: string}}
    get: {responses: {"200": {description: ok}}}
    post: {responses: {"200": {description: ok}}}
`
	v := basePathValidator(t, doc)
	for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodDelete} {
		result, err := v.ValidateRequest(httptest.NewRequest(method, "/v1/pets", nil))
		require.NoError(t, err)
		assert.Empty(t, result.MatchedPath)
		require.Len(t, result.Errors, 1)
		assert.Equal(t, "request.path", result.Errors[0].Path)
		assert.Equal(t, `path "/v1/pets" names both /pets under /v1 and /{version}/pets at the root: set the path prefix to say which is meant`, result.Errors[0].Message)
		_, ok := reading(t, v, method, "/v1/pets")
		assert.False(t, ok)
	}
	template, ok := reading(t, v, http.MethodGet, "/v2/pets")
	assert.True(t, ok)
	assert.Equal(t, "/{version}/pets", template)

	// The prefix settles it, and then the operation meant is the one checked.
	for prefix, want := range map[string]string{"/v1": "/pets", "": "/{version}/pets"} {
		v.PathPrefix = &prefix
		result, err := v.ValidateRequest(httptest.NewRequest(http.MethodGet, "/v1/pets", nil))
		require.NoError(t, err)
		assert.Equal(t, want, result.MatchedPath)
		assert.Equal(t, prefix == "", result.Valid, "only /pets requires the header")
	}
}

// A literal path hides a templated one under a base path where only the
// templated one is served. A router that was given the routes served there runs
// it, so a path that fits another base path as well is refused.
func TestAHiddenPathStillCountsBesideAnotherBasePath(t *testing.T) {
	const doc = `openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: /}]
paths:
  /a:
    servers: [{url: /v2}]
    get: {responses: {"200": {description: ok}}}
  /{any}:
    servers: [{url: /a}]
    parameters:
      - {name: any, in: path, required: true, schema: {type: string}}
    get: {responses: {"200": {description: ok}}}
  /{first}/a:
    parameters:
      - {name: first, in: path, required: true, schema: {type: string}}
    get: {responses: {"200": {description: ok}}}
    head: {responses: {"200": {description: ok}}}
    post: {responses: {"200": {description: ok}}}
`
	v := basePathValidator(t, doc)
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		result, err := v.ValidateRequest(httptest.NewRequest(method, "/a/a", nil))
		require.NoError(t, err)
		assert.Empty(t, result.MatchedPath, method)
		require.Len(t, result.Errors, 1, method)
		assert.Equal(t, `path "/a/a" names both /{any} under /a and /{first}/a at the root: set the path prefix to say which is meant`, result.Errors[0].Message)
	}
	// Only one operation can be meant.
	template, ok := reading(t, v, http.MethodPost, "/a/a")
	assert.True(t, ok)
	assert.Equal(t, "/{first}/a", template)
}

func TestServersOfAPathItemAndAnOperation(t *testing.T) {
	const doc = `openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: /v1}]
paths:
  /pets:
    get: {responses: {"200": {description: ok}}}
    post:
      servers: [{url: /write}]
      responses: {"200": {description: ok}}
  /files:
    servers: [{url: /files-api}]
    get: {responses: {"200": {description: ok}}}
    post:
      servers: [{url: /upload}]
      responses: {"200": {description: ok}}
  /{any}:
    parameters:
      - {name: any, in: path, required: true, schema: {type: string}}
    post: {responses: {"200": {description: ok}}}
  /{any}/{id}:
    servers: [{url: /write}]
    parameters:
      - {name: any, in: path, required: true, schema: {type: string}}
      - {name: id, in: path, required: true, schema: {type: string}}
    post: {responses: {"200": {description: ok}}}
  /{b}/pets/a:
    parameters:
      - {name: b, in: path, required: true, schema: {type: string}}
    get:
      servers: [{url: ""}]
      responses: {"200": {description: ok}}
  /own:
    post:
      servers: [{url: /only}]
      responses: {"200": {description: ok}}
  /empty:
    servers: []
    get: {servers: [], responses: {"200": {description: ok}}}
`
	v := basePathValidator(t, doc)
	tests := []struct {
		method, target, template string
		ok                       bool
	}{
		{http.MethodGet, "/v1/pets", "/pets", true},
		{http.MethodPost, "/write/pets", "/pets", true},
		{http.MethodGet, "/write/pets", "", false},
		{http.MethodGet, "/files-api/files", "/files", true},
		{http.MethodGet, "/files", "", false},
		// /files is not served there, and hides the /{any} that is.
		{http.MethodPost, "/v1/files", "", false},
		{http.MethodGet, "/v1/files", "", false},
		{http.MethodPost, "/upload/files", "/files", true},
		{http.MethodPost, "/files-api/files", "", false},
		{http.MethodPost, "/v1/pets", "", false},
		{http.MethodPost, "/v1/other", "/{any}", true},
		// An empty list names no server, so the one around it counts.
		{http.MethodGet, "/v1/empty", "/empty", true},
		{http.MethodDelete, "/files-api/files", "/files", false},
		// A method the path lacks is found wherever another one is served.
		{http.MethodDelete, "/v1/pets", "/pets", false},
		{http.MethodDelete, "/write/pets", "/pets", false},
		{http.MethodDelete, "/upload/files", "/files", false},
		{http.MethodDelete, "/v1/files", "", false},
		{http.MethodGet, "/only/own", "/own", false},
		// No operation of /own is served under the document's servers, so it is
		// not named there.
		{http.MethodGet, "/v1/own", "", false},
		{http.MethodDelete, "/v1/own", "", false},
		// The path that has the method is the one meant.
		{http.MethodPost, "/write/pets/a", "/{any}/{id}", true},
	}
	for _, tt := range tests {
		t.Run(tt.method+" "+tt.target, func(t *testing.T) {
			template, ok := reading(t, v, tt.method, tt.target)
			assert.Equal(t, tt.ok, ok)
			assert.Equal(t, tt.template, template)
		})
	}
}

// A path none of whose operations is served under the document's servers does not
// stand in the way of one that is.
func TestAPathServedElsewhereIsNotNamed(t *testing.T) {
	v := basePathValidator(t, `openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: /v1}, {url: /pets}]
paths:
  /pets:
    get: {servers: [{url: /read}], responses: {"200": {description: ok}}}
  /{version}/pets:
    parameters:
      - {name: version, in: path, required: true, schema: {type: string}}
    post: {servers: [{url: ""}], responses: {"200": {description: ok}}}
`)
	template, ok := reading(t, v, http.MethodPost, "/v1/pets")
	assert.True(t, ok)
	assert.Equal(t, "/{version}/pets", template)
	template, ok = reading(t, v, http.MethodGet, "/v1/pets")
	assert.False(t, ok, "only /{version}/pets is served there, and lacks the method")
	assert.Equal(t, "/{version}/pets", template)
}

// Neither path has the method, so either gives the same answer, and it is the one
// under the longer base path.
func TestAMethodTwoPathsLack(t *testing.T) {
	v := basePathValidator(t, `openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: /v1}]
paths:
  /pets:
    get: {servers: [{url: /a}], responses: {"200": {description: ok}}}
  /{b}/pets:
    parameters:
      - {name: b, in: path, required: true, schema: {type: string}}
    get: {servers: [{url: /}], responses: {"200": {description: ok}}}
`)
	template, ok := reading(t, v, http.MethodDelete, "/a/pets")
	assert.False(t, ok)
	assert.Equal(t, "/pets", template)
	_, ok = reading(t, v, http.MethodGet, "/a/pets")
	assert.False(t, ok, "two paths have the method")
}

func TestPathPrefix(t *testing.T) {
	tests := []struct {
		name   string
		prefix string
		accept []string
		refuse []string
	}{
		{"one prefix", "/edge", []string{"/edge/pets"}, []string{"/pets", "/v1/pets", "/edgepets", "/edge", "/edge/v1/pets"}},
		{"a trailing slash", "/edge/", []string{"/edge/pets"}, []string{"/pets", "/edge//pets"}},
		{"none", "", []string{"/pets"}, []string{"/v1/pets"}},
		{"a slash", "/", []string{"/pets"}, []string{"/v1/pets", "//pets"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := petsServedAt(`openapi: 3.0.3`, `servers: [{url: /v1}]`)
			v := basePathValidator(t, doc)
			v.PathPrefix = &tt.prefix
			check := func(target string, want bool) {
				_, ok := reading(t, v, http.MethodGet, target)
				assert.Equal(t, want, ok, target)

				req := httptest.NewRequest(http.MethodGet, target, nil)
				opts := []Option{WithParsed(v.parsed), WithPathPrefix(tt.prefix)}
				request, err := ValidateRequestWithOptions(req, opts...)
				require.NoError(t, err)
				assert.Equal(t, want, request.Valid, target)
				response, err := ValidateResponseWithOptions(req, &http.Response{StatusCode: 200, Body: http.NoBody}, opts...)
				require.NoError(t, err)
				assert.Equal(t, want, response.Valid, target)
				data, err := ValidateResponseDataWithOptions(req, 200, nil, nil, opts...)
				require.NoError(t, err)
				assert.Equal(t, want, data.Valid, target)
			}
			for _, target := range tt.accept {
				check(target, true)
			}
			for _, target := range tt.refuse {
				check(target, false)
			}
		})
	}
}

func TestPathPrefixWithNoLeadingSlash(t *testing.T) {
	v := basePathValidator(t, petsServedAt(`openapi: 3.0.3`, ``))
	req := httptest.NewRequest(http.MethodGet, "/v1/pets", nil)

	_, err := ValidateRequestWithOptions(req, WithParsed(v.parsed), WithPathPrefix("v1"))
	assert.ErrorContains(t, err, `path prefix "v1" must begin with a slash`)

	v.PathPrefix = new("v1")
	_, ok := reading(t, v, http.MethodGet, "/v1/pets")
	assert.False(t, ok)
	_, ok = reading(t, v, http.MethodGet, "/pets")
	assert.False(t, ok)
}

func TestRequestMatcher(t *testing.T) {
	_, err := NewRequestMatcher(nil)
	require.Error(t, err)

	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(petsServedAt(`openapi: 3.0.3`, `servers: [{url: /v1}]`))))
	require.NoError(t, err)
	m, err := NewRequestMatcher(parsed)
	require.NoError(t, err)

	template, params, err := m.Match(http.MethodGet, "/v1/pets/7")
	require.NoError(t, err)
	assert.Equal(t, "/pets/{id}", template)
	assert.Equal(t, map[string]string{"id": "7"}, params)
	// The path is there, and has no such method.
	template, _, err = m.Match(http.MethodDelete, "/v1/pets")
	require.NoError(t, err)
	assert.Equal(t, "/pets", template)
	_, _, err = m.Match(http.MethodGet, "/pets")
	require.EqualError(t, err, `no matching path found for "/pets"`)

	require.ErrorContains(t, m.SetPathPrefix("v1"), "must begin with a slash")
	_, _, err = m.Match(http.MethodGet, "/v1/pets")
	require.NoError(t, err, "a refused prefix changes nothing")
	require.NoError(t, m.SetPathPrefix(""))
	_, _, err = m.Match(http.MethodGet, "/pets")
	require.NoError(t, err)
	_, _, err = m.Match(http.MethodGet, "/v1/pets")
	require.Error(t, err)
}

// A document built in Go may hold no document at all, or a nil one.
func TestRequestMatcherWithoutADocument(t *testing.T) {
	for _, parsed := range []*parser.ParseResult{
		{},
		{OASVersion: parser.OASVersion303, Document: (*parser.OAS3Document)(nil)},
		{OASVersion: parser.OASVersion20, Document: (*parser.OAS2Document)(nil)},
	} {
		v, err := New(parsed)
		require.NoError(t, err)
		result, err := v.ValidateRequest(httptest.NewRequest(http.MethodGet, "/pets", nil))
		require.NoError(t, err)
		assert.False(t, result.Valid)
	}
}

// A base path ends where a segment does.
func TestCutBasePath(t *testing.T) {
	for _, tt := range []struct {
		path, base, rest string
		ok               bool
	}{
		{"/v1/pets", "/v1", "/pets", true},
		{"/v1beta/pets", "/v1", "beta/pets", false},
		{"/v1", "/v1", "", false},
		{"/pets", "", "/pets", true},
		{"/pets", "/v1", "/pets", false},
	} {
		rest, ok := cutBasePath(tt.path, tt.base)
		assert.Equal(t, tt.ok, ok, tt.path)
		assert.Equal(t, tt.rest, rest, tt.path)
	}
}

// However many base paths a request fits, each template is tried once.
func TestRequestMatcherTriesEachTemplateOnce(t *testing.T) {
	doc := &parser.OAS3Document{Paths: parser.Paths{}}
	const nested = 200
	for i := range nested {
		doc.Servers = append(doc.Servers, &parser.Server{URL: strings.Repeat("/a", i+1)})
	}
	for i := range 50 {
		doc.Paths[fmt.Sprintf("/{x}/{y}/%d", i)] = &parser.PathItem{}
	}
	m, err := NewRequestMatcher(&parser.ParseResult{OASVersion: parser.OASVersion300, Document: doc})
	require.NoError(t, err)

	tried := 0
	path := strings.Repeat("/a", nested) + "/b/c/d"
	for _, base := range m.bases.All() {
		rest, ok := cutBasePath(path, base)
		require.True(t, ok)
		tried += len(m.templates.bySlashes[strings.Count(rest, "/")])
	}
	assert.Equal(t, len(doc.Paths), tried)

	m.templates.matchers = nil // Match has no use for the whole list
	template, _, err := m.Match("GET", strings.Repeat("/a", nested)+"/b/c/7")
	require.NoError(t, err)
	assert.Equal(t, "/{x}/{y}/7", template)
}

// A parameter's name may hold a slash, and its value does not.
func TestPathMatcherSetCountsTheSlashesOfTheText(t *testing.T) {
	set, err := NewPathMatcherSet([]string{"/a/{x/y}", "/{b}/c/d"})
	require.NoError(t, err)
	template, params, found := set.Match("/a/1")
	assert.True(t, found)
	assert.Equal(t, "/a/{x/y}", template)
	assert.Equal(t, map[string]string{"x/y": "1"}, params)
}

// A base path of the wrong type is not in the parsed document, so the document
// does not say where its paths are served.
func TestNewRequestMatcherRefusesAValueOfTheWrongType(t *testing.T) {
	for _, spec := range []string{
		`{"swagger": "2.0", "info": {"title": "T", "version": "1"}, "basePath": 5, "paths": {"/pets": {}}}`,
		`{"openapi": "3.0.3", "info": {"title": "T", "version": "1"}, "servers": "/v1", "paths": {"/pets": {}}}`,
	} {
		parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
		require.NoError(t, err)
		_, err = NewRequestMatcher(parsed)
		require.ErrorContains(t, err, "invalid type", spec)
	}
}

// A Validator made without New has no document, so no path matches.
func TestZeroValidatorMatchesNoPath(t *testing.T) {
	result, err := (&Validator{}).ValidateRequest(httptest.NewRequest(http.MethodGet, "/pets", nil))
	require.NoError(t, err)
	require.NotEmpty(t, result.Errors)
	assert.Contains(t, result.Errors[0].Message, "no matching path found")
}

func TestRequestMatcherMatchWithBaseAndServesMethod(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: /read}]
paths:
  /pets/{id}:
    parameters:
      - {name: id, in: path, required: true, schema: {type: string}}
    get: {responses: {"204": {description: ok}}}
    post:
      servers: [{url: /write}, {url: /}]
      responses: {"204": {description: ok}}
`)))
	require.NoError(t, err)
	matcher, err := NewRequestMatcher(parsed)
	require.NoError(t, err)
	for _, tt := range []struct {
		path, base string
		get, post  bool
	}{
		{"/read/pets/7", "/read", true, false},
		{"/write/pets/7", "/write", false, true},
		{"/pets/7", "", false, true},
	} {
		template, base, params, err := matcher.MatchWithBase(http.MethodDelete, tt.path)
		require.NoError(t, err)
		assert.Equal(t, "/pets/{id}", template)
		assert.Equal(t, tt.base, base)
		assert.Equal(t, map[string]string{"id": "7"}, params)
		original, originalParams, err := matcher.Match(http.MethodDelete, tt.path)
		require.NoError(t, err)
		assert.Equal(t, template, original)
		assert.Equal(t, params, originalParams)
		assert.Equal(t, tt.get, matcher.ServesMethod(template, base, http.MethodGet))
		assert.Equal(t, tt.post, matcher.ServesMethod(template, base, http.MethodPost))
		assert.False(t, matcher.ServesMethod(template, base, http.MethodDelete))
	}
	_, _, _, err = matcher.MatchWithBase(http.MethodDelete, "/missing/pets/7")
	require.Error(t, err)
	require.NoError(t, matcher.SetPathPrefix("/edge/"))
	template, base, _, err := matcher.MatchWithBase(http.MethodDelete, "/edge/pets/7")
	require.NoError(t, err)
	assert.Equal(t, "/edge", base)
	assert.True(t, matcher.ServesMethod(template, base, http.MethodGet))
	assert.True(t, matcher.ServesMethod(template, base, http.MethodPost))
	assert.False(t, matcher.ServesMethod(template, "/read", http.MethodGet))
}
