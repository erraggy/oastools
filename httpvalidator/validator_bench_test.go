package httpvalidator

import (
	"net/http"
	"strings"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Benchmark fixtures
const (
	smallOAS3Path  = "../testdata/bench/small-oas3.yaml"
	mediumOAS3Path = "../testdata/bench/medium-oas3.yaml"
	largeOAS3Path  = "../testdata/bench/large-oas3.yaml"
)

// paramsAndBodySpec declares a query parameter of each kind the deserializer
// reads, and a request body whose schema uses nested objects, arrays and
// keyword checks, for the benchmarks the bench fixtures have no operation for.
const paramsAndBodySpec = `openapi: 3.0.3
info:
  title: Parameter and schema benchmark
  version: 1.0.0
paths:
  /users:
    get:
      parameters:
        - name: page
          in: query
          schema:
            type: integer
            minimum: 1
        - name: limit
          in: query
          schema:
            type: integer
            minimum: 1
            maximum: 100
        - name: tags
          in: query
          style: form
          explode: false
          schema:
            type: array
            items:
              type: string
        - name: sort
          in: query
          schema:
            type: string
            enum: [name, created]
        - name: active
          in: query
          schema:
            type: boolean
      responses:
        '200':
          description: OK
    post:
      requestBody:
        required: true
        content:
          application/json:
            schema:
              type: object
              additionalProperties: false
              required: [name, email]
              properties:
                name:
                  type: string
                  minLength: 1
                email:
                  type: string
                  format: email
                age:
                  type: integer
                  minimum: 0
                tags:
                  type: array
                  uniqueItems: true
                  items:
                    type: string
                address:
                  type: object
                  required: [street, city, zip]
                  properties:
                    street:
                      type: string
                    city:
                      type: string
                    zip:
                      type: string
                      pattern: '^[0-9]{5}$'
      responses:
        '201':
          description: Created
`

// requestBench is a request a benchmark sends and what validating it has to
// give. Each benchmark checks its request once before timing it, and
// TestBenchmarkRequestsAreWhatTheirNamesSay checks every one under go test,
// so a request that stops matching what its benchmark names fails (#683).
type requestBench struct {
	name string
	// specPath is the document's file; specYAML is used when it is empty.
	specPath string
	specYAML string
	strict   bool

	method string
	target string
	body   string

	// wantPath is the template the request matches. Empty means the request
	// matches no path, and validating it reports that alone.
	wantPath string
	// wantQuery holds the query parameters validation deserializes.
	wantQuery map[string]any
	// invalidBody is a body the operation's schema refuses, so the check can
	// show the body is validated and not skipped.
	invalidBody string
}

func (c requestBench) parse(tb testing.TB) *parser.ParseResult {
	tb.Helper()
	opt := parser.WithFilePath(c.specPath)
	if c.specPath == "" {
		opt = parser.WithBytes([]byte(c.specYAML))
	}
	parsed, err := parser.ParseWithOptions(opt)
	require.NoError(tb, err)
	return parsed
}

func (c requestBench) validator(tb testing.TB) *Validator {
	tb.Helper()
	v, err := New(c.parse(tb))
	require.NoError(tb, err)
	v.StrictMode = c.strict
	return v
}

func (c requestBench) request(tb testing.TB) *http.Request {
	tb.Helper()
	return c.requestWithBody(tb, c.body)
}

func (c requestBench) requestWithBody(tb testing.TB, body string) *http.Request {
	tb.Helper()
	if body == "" {
		req, err := http.NewRequest(c.method, c.target, nil)
		require.NoError(tb, err)
		return req
	}
	req, err := http.NewRequest(c.method, c.target, strings.NewReader(body))
	require.NoError(tb, err)
	req.Header.Set("Content-Type", "application/json")
	return req
}

// check asserts what validating the request gives.
func (c requestBench) check(tb testing.TB, result *RequestValidationResult, err error) {
	tb.Helper()
	require.NoError(tb, err)
	if c.wantPath == "" {
		require.False(tb, result.Valid)
		require.Len(tb, result.Errors, 1)
		assert.Equal(tb, "request.path", result.Errors[0].Path)
		assert.Contains(tb, result.Errors[0].Message, "no matching path found")
		return
	}
	require.Empty(tb, result.Errors)
	require.True(tb, result.Valid)
	assert.Equal(tb, c.wantPath, result.MatchedPath)
	assert.Equal(tb, c.method, result.MatchedMethod)
	if c.wantQuery != nil {
		assert.Equal(tb, c.wantQuery, result.QueryParams)
	}
}

// run checks the request once and then times validating it. A request with
// a body is built in the loop, since validation reads the body.
func (c requestBench) run(b *testing.B) {
	v := c.validator(b)
	result, err := v.ValidateRequest(c.request(b))
	c.check(b, result, err)

	b.ReportAllocs()
	if c.body == "" {
		req := c.request(b)
		for b.Loop() {
			if _, err := v.ValidateRequest(req); err != nil {
				b.Fatal(err)
			}
		}
		return
	}
	for b.Loop() {
		req, _ := http.NewRequest(c.method, c.target, strings.NewReader(c.body))
		req.Header.Set("Content-Type", "application/json")
		if _, err := v.ValidateRequest(req); err != nil {
			b.Fatal(err)
		}
	}
}

var (
	listUsersSmall = requestBench{
		name: "SmallOAS3", specPath: smallOAS3Path,
		method: http.MethodGet, target: "/users", wantPath: "/users",
	}

	validateRequestBenches = []requestBench{
		listUsersSmall,
		{
			name: "MediumOAS3", specPath: mediumOAS3Path,
			method: http.MethodGet, target: "/users", wantPath: "/users",
		},
		{
			name: "LargeOAS3", specPath: largeOAS3Path,
			method: http.MethodGet, target: "/resource1", wantPath: "/resource1",
		},
	}

	pathMatchingBenches = []requestBench{
		{
			name: "SmallOAS3", specPath: smallOAS3Path,
			method: http.MethodGet, target: "/users/123", wantPath: "/users/{id}",
		},
		{
			name: "MediumOAS3", specPath: mediumOAS3Path,
			method: http.MethodGet, target: "/users/123", wantPath: "/users/{userId}",
		},
		{
			name: "LargeOAS3", specPath: largeOAS3Path,
			method: http.MethodGet, target: "/resource20/123", wantPath: "/resource20/{id}",
		},
	}

	noMatchingPathBenches = []requestBench{
		{name: "SmallOAS3", specPath: smallOAS3Path, method: http.MethodGet, target: "/api/users/123"},
		{name: "MediumOAS3", specPath: mediumOAS3Path, method: http.MethodGet, target: "/api/users/123"},
		{name: "LargeOAS3", specPath: largeOAS3Path, method: http.MethodGet, target: "/api/users/123"},
	}

	withParamsBench = requestBench{
		name: "WithParams", specPath: mediumOAS3Path,
		method: http.MethodGet, target: "/users?limit=10&offset=20&sort=name", wantPath: "/users",
		wantQuery: map[string]any{"limit": int64(10), "offset": int64(20), "sort": "name"},
	}

	withBodyBench = requestBench{
		name: "WithBody", specPath: smallOAS3Path,
		method: http.MethodPost, target: "/users", wantPath: "/users",
		body:        `{"name":"John Doe","email":"john@example.com"}`,
		invalidBody: `{"email":"john@example.com"}`,
	}

	strictModeBench = requestBench{
		name: "StrictMode", specPath: mediumOAS3Path, strict: true,
		method: http.MethodGet, target: "/users?limit=10", wantPath: "/users",
		wantQuery: map[string]any{"limit": int64(10)},
	}

	parameterDeserializationBench = requestBench{
		name: "ParameterDeserialization", specYAML: paramsAndBodySpec,
		method: http.MethodGet, target: "/users?page=1&limit=10&tags=foo,bar,baz&sort=name&active=true", wantPath: "/users",
		wantQuery: map[string]any{
			"page":   int64(1),
			"limit":  int64(10),
			"tags":   []any{"foo", "bar", "baz"},
			"sort":   "name",
			"active": true,
		},
	}

	schemaValidationBench = requestBench{
		name: "SchemaValidation", specYAML: paramsAndBodySpec,
		method: http.MethodPost, target: "/users", wantPath: "/users",
		body: `{
	"name": "John Doe",
	"email": "john@example.com",
	"age": 30,
	"tags": ["developer", "golang"],
	"address": {
		"street": "123 Main St",
		"city": "Springfield",
		"zip": "12345"
	}
}`,
		invalidBody: `{"name": "John Doe", "email": "john@example.com", "address": {"street": "1", "city": "x", "zip": "1"}}`,
	}
)

// listUsersResponse is a 200 response to GET /users in the small fixture.
const listUsersResponse = `[{"id":"1","name":"John"}]`

func listUsersResponseHeaders() http.Header {
	headers := http.Header{}
	headers.Set("Content-Type", "application/json")
	return headers
}

func checkListUsersResponse(tb testing.TB, result *ResponseValidationResult, err error) {
	tb.Helper()
	require.NoError(tb, err)
	require.Empty(tb, result.Errors)
	require.True(tb, result.Valid)
	assert.Equal(tb, "/users", result.MatchedPath)
	assert.Equal(tb, http.MethodGet, result.MatchedMethod)
}

// TestBenchmarkRequestsAreWhatTheirNamesSay checks each benchmark's request
// under go test, so a fixture edit that stops one matching shows up without
// running the benchmarks (#683).
func TestBenchmarkRequestsAreWhatTheirNamesSay(t *testing.T) {
	groups := []struct {
		name  string
		cases []requestBench
	}{
		{"ValidateRequest", validateRequestBenches},
		{"PathMatching", pathMatchingBenches},
		{"ValidateRequestNoMatchingPath", noMatchingPathBenches},
		{"Single", []requestBench{withParamsBench, withBodyBench, strictModeBench, parameterDeserializationBench, schemaValidationBench}},
	}
	for _, group := range groups {
		for _, c := range group.cases {
			t.Run(group.name+"/"+c.name, func(t *testing.T) {
				v := c.validator(t)
				result, err := v.ValidateRequest(c.request(t))
				c.check(t, result, err)

				if c.invalidBody != "" {
					result, err := v.ValidateRequest(c.requestWithBody(t, c.invalidBody))
					require.NoError(t, err)
					require.False(t, result.Valid)
					require.NotEmpty(t, result.Errors)
					for _, e := range result.Errors {
						assert.True(t, strings.HasPrefix(e.Path, string(LocationRequestBody)), "error at %s", e.Path)
					}
				}
			})
		}
	}

	t.Run("ValidateResponse", func(t *testing.T) {
		v := listUsersSmall.validator(t)
		result, err := v.ValidateResponseData(listUsersSmall.request(t), http.StatusOK, listUsersResponseHeaders(), []byte(listUsersResponse))
		checkListUsersResponse(t, result, err)

		result, err = v.ValidateResponseData(listUsersSmall.request(t), http.StatusOK, listUsersResponseHeaders(), []byte(`{"users":[]}`))
		require.NoError(t, err)
		assert.False(t, result.Valid, "the response body is validated")
	})
}

// BenchmarkValidateRequest benchmarks validating a GET with no parameters
// against documents of three sizes.
func BenchmarkValidateRequest(b *testing.B) {
	for _, c := range validateRequestBenches {
		b.Run(c.name, c.run)
	}
}

// BenchmarkValidateRequestWithParams benchmarks validating a GET with
// integer and enum query parameters.
func BenchmarkValidateRequestWithParams(b *testing.B) {
	withParamsBench.run(b)
}

// BenchmarkValidateRequestWithBody benchmarks validating a POST with a JSON body.
func BenchmarkValidateRequestWithBody(b *testing.B) {
	withBodyBench.run(b)
}

// BenchmarkValidateResponse benchmarks validating a response body against
// its operation's schema.
func BenchmarkValidateResponse(b *testing.B) {
	v := listUsersSmall.validator(b)
	req := listUsersSmall.request(b)
	headers := listUsersResponseHeaders()
	body := []byte(listUsersResponse)

	result, err := v.ValidateResponseData(req, http.StatusOK, headers, body)
	checkListUsersResponse(b, result, err)

	b.ReportAllocs()
	for b.Loop() {
		if _, err := v.ValidateResponseData(req, http.StatusOK, headers, body); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkValidateStrictMode benchmarks validating a request in strict mode.
func BenchmarkValidateStrictMode(b *testing.B) {
	strictModeBench.run(b)
}

// BenchmarkValidateRequestWithOptions benchmarks the functional options API.
func BenchmarkValidateRequestWithOptions(b *testing.B) {
	c := listUsersSmall

	b.Run("FilePath/SmallOAS3", func(b *testing.B) {
		req := c.request(b)
		result, err := ValidateRequestWithOptions(req, WithFilePath(c.specPath), WithStrictMode(false))
		c.check(b, result, err)

		b.ReportAllocs()
		for b.Loop() {
			if _, err := ValidateRequestWithOptions(req, WithFilePath(c.specPath), WithStrictMode(false)); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("Parsed/SmallOAS3", func(b *testing.B) {
		parsed := c.parse(b)
		req := c.request(b)
		result, err := ValidateRequestWithOptions(req, WithParsed(parsed))
		c.check(b, result, err)

		b.ReportAllocs()
		for b.Loop() {
			if _, err := ValidateRequestWithOptions(req, WithParsed(parsed)); err != nil {
				b.Fatal(err)
			}
		}
	})
}

// BenchmarkPathMatching benchmarks validating a request whose path has a
// parameter, so matching runs past the paths without one.
func BenchmarkPathMatching(b *testing.B) {
	for _, c := range pathMatchingBenches {
		b.Run(c.name, c.run)
	}
}

// BenchmarkValidateRequestNoMatchingPath benchmarks a request no path in the
// document matches, which is checked against every path template.
func BenchmarkValidateRequestNoMatchingPath(b *testing.B) {
	for _, c := range noMatchingPathBenches {
		b.Run(c.name, c.run)
	}
}

// BenchmarkParameterDeserialization benchmarks deserializing and validating
// query parameters of integer, array, enum and boolean types.
func BenchmarkParameterDeserialization(b *testing.B) {
	parameterDeserializationBench.run(b)
}

// BenchmarkSchemaValidation benchmarks validating a JSON body against a
// schema with nested objects, arrays, formats and patterns.
func BenchmarkSchemaValidation(b *testing.B) {
	schemaValidationBench.run(b)
}
