package httpvalidator

import (
	"net/http"
	"strconv"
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
	// refused are requests to the same operation that validation has to
	// refuse, so the check shows the values are validated and not skipped.
	refused []refusal
}

// refusal is a request validation has to refuse, with every error at
// location and the first naming what was violated.
type refusal struct {
	target   string
	body     string
	location ValidationLocation
	message  string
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

// check asserts what validating the request gives, and validates the
// requests in c.refused with v.
func (c requestBench) check(tb testing.TB, v *Validator, result *RequestValidationResult, err error) {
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
	c.checkRefused(tb, v)
}

// checkRefused validates each request in c.refused.
func (c requestBench) checkRefused(tb testing.TB, v *Validator) {
	tb.Helper()
	if len(c.refused) > 0 {
		require.NotNil(tb, v, "a request with refusals is checked against a Validator")
	}
	for _, r := range c.refused {
		target := r.target
		if target == "" {
			target = c.target
		}
		probe := c
		probe.target = target
		result, err := v.ValidateRequest(probe.requestWithBody(tb, r.body))
		require.NoError(tb, err)
		require.False(tb, result.Valid, "%s %s with body %.40q is refused", c.method, target, r.body)
		require.NotEmpty(tb, result.Errors)
		for _, e := range result.Errors {
			assert.True(tb, strings.HasPrefix(e.Path, string(r.location)), "error at %s: %s", e.Path, e.Message)
		}
		assert.Contains(tb, result.Errors[0].Message, r.message)
	}
}

// run checks the request once and then times validating it. A request with
// a body is built in the loop, since validation reads the body.
func (c requestBench) run(b *testing.B) {
	v := c.validator(b)
	result, err := v.ValidateRequest(c.request(b))
	c.check(b, v, result, err)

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
		body: `{"name":"John Doe","email":"john@example.com"}`,
		refused: []refusal{
			{body: `{"email":"john@example.com"}`, location: LocationRequestBody, message: "name"},
		},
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
		refused: []refusal{
			{
				body:     `{"name": "John Doe", "email": "john@example.com", "address": {"street": "1", "city": "x", "zip": "1"}}`,
				location: LocationRequestBody, message: "pattern",
			},
		},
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
		{"ValidateRequestNumbers", numberBenches},
		{"ValidateRequestGETParams", getParamsBenches},
		{"Single", []requestBench{withParamsBench, withBodyBench, strictModeBench, parameterDeserializationBench, schemaValidationBench}},
	}
	for _, group := range groups {
		for _, c := range group.cases {
			t.Run(group.name+"/"+c.name, func(t *testing.T) {
				v := c.validator(t)
				result, err := v.ValidateRequest(c.request(t))
				c.check(t, v, result, err)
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
		c.check(b, nil, result, err)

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
		c.check(b, nil, result, err)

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

// numbersSpec declares one operation per numeric keyword #683 measures. The
// bounds on /large lie above 2^53, where float64 holds only even integers,
// so a comparison through float64 accepts values an exact one refuses.
const numbersSpec = `openapi: 3.0.3
info:
  title: Numeric keyword benchmark
  version: 1.0.0
paths:
  /number:
    get:
      parameters:
        - name: value
          in: query
          required: true
          schema:
            type: number
            minimum: 0
            maximum: 100
      responses:
        '200':
          description: OK
  /integer:
    get:
      parameters:
        - name: value
          in: query
          required: true
          schema:
            type: integer
            multipleOf: 5
      responses:
        '200':
          description: OK
  /large:
    get:
      parameters:
        - name: value
          in: query
          required: true
          schema:
            type: integer
            minimum: 9007199254740996
            maximum: 9007199254741000
      responses:
        '200':
          description: OK
  /decimal:
    get:
      parameters:
        - name: value
          in: query
          required: true
          schema:
            type: number
            multipleOf: 0.01
      responses:
        '200':
          description: OK
  /numbers:
    post:
      requestBody:
        required: true
        content:
          application/json:
            schema:
              type: array
              items:
                type: number
                minimum: 0
                maximum: 1000
      responses:
        '204':
          description: Stored
  /multiples:
    post:
      requestBody:
        required: true
        content:
          application/json:
            schema:
              type: array
              items:
                type: number
                multipleOf: 0.5
      responses:
        '204':
          description: Stored
  /unique:
    post:
      requestBody:
        required: true
        content:
          application/json:
            schema:
              type: array
              uniqueItems: true
              items:
                type: number
      responses:
        '204':
          description: Stored
`

// oas2ParamsSpec declares an OAS 2.0 GET whose parameters carry their
// constraints on the parameter object, as OAS 2.0 requires.
const oas2ParamsSpec = `swagger: "2.0"
info:
  title: OAS 2.0 parameter benchmark
  version: 1.0.0
paths:
  /pets/{petId}:
    get:
      parameters:
        - name: petId
          in: path
          required: true
          type: integer
          minimum: 1
        - name: limit
          in: query
          type: integer
          minimum: 1
          maximum: 100
        - name: tags
          in: query
          type: array
          collectionFormat: csv
          items:
            type: string
        - name: X-Request-ID
          in: header
          type: string
      responses:
        '200':
          description: OK
`

// refParamSpec declares an OAS 3.0 GET whose parameters are $refs to
// components.parameters.
const refParamSpec = `openapi: 3.0.3
info:
  title: Referenced parameter benchmark
  version: 1.0.0
paths:
  /pets/{petId}:
    parameters:
      - $ref: '#/components/parameters/PetId'
    get:
      parameters:
        - $ref: '#/components/parameters/Limit'
      responses:
        '200':
          description: OK
components:
  parameters:
    PetId:
      name: petId
      in: path
      required: true
      schema:
        type: integer
        minimum: 1
    Limit:
      name: limit
      in: query
      schema:
        type: integer
        minimum: 1
        maximum: 100
`

// numberArray spells a JSON array of n numbers, the ith being element(i).
func numberArray(n int, element func(i int) string) string {
	var sb strings.Builder
	sb.WriteByte('[')
	for i := range n {
		if i > 0 {
			sb.WriteByte(',')
		}
		sb.WriteString(element(i))
	}
	sb.WriteByte(']')
	return sb.String()
}

// withLast returns the array numberArray spells with its last element
// replaced by last.
func withLast(n int, element func(i int) string, last string) string {
	return numberArray(n, func(i int) string {
		if i == n-1 {
			return last
		}
		return element(i)
	})
}

var (
	halves   = func(i int) string { return strconv.Itoa(i) + ".5" }
	quarters = func(i int) string { return strconv.FormatFloat(float64(i)*0.5, 'f', -1, 64) }
	wholes   = strconv.Itoa

	numberBenches = []requestBench{
		{
			name: "NumberMinMax", specYAML: numbersSpec,
			method: http.MethodGet, target: "/number?value=42.5", wantPath: "/number",
			wantQuery: map[string]any{"value": 42.5},
			refused: []refusal{
				{target: "/number?value=100.5", location: LocationQuery, message: "exceeds maximum"},
			},
		},
		{
			name: "IntegerMultipleOf", specYAML: numbersSpec,
			method: http.MethodGet, target: "/integer?value=1500", wantPath: "/integer",
			wantQuery: map[string]any{"value": int64(1500)},
			refused: []refusal{
				{target: "/integer?value=1501", location: LocationQuery, message: "not a multiple of 5"},
			},
		},
		{
			// 2^53+5 and 2^53+9 round to the bounds in float64.
			name: "LargeIntegerMinMax", specYAML: numbersSpec,
			method: http.MethodGet, target: "/large?value=9007199254740998", wantPath: "/large",
			wantQuery: map[string]any{"value": int64(9007199254740998)},
			refused: []refusal{
				{target: "/large?value=9007199254740995", location: LocationQuery, message: "less than minimum"},
				{target: "/large?value=9007199254741001", location: LocationQuery, message: "exceeds maximum"},
			},
		},
		{
			// 19.99 / 0.01 is 1998.9999999999998 in float64, and
			// 1000000000000.0701 / 0.01 is the whole 100000000000007.
			name: "DecimalMultipleOf", specYAML: numbersSpec,
			method: http.MethodGet, target: "/decimal?value=19.99", wantPath: "/decimal",
			wantQuery: map[string]any{"value": 19.99},
			refused: []refusal{
				{target: "/decimal?value=1000000000000.0701", location: LocationQuery, message: "not a multiple of 0.01"},
			},
		},
		{
			name: "NumberArrayMinMax1000", specYAML: numbersSpec,
			method: http.MethodPost, target: "/numbers", wantPath: "/numbers",
			body: numberArray(1000, halves),
			refused: []refusal{
				{body: withLast(1000, halves, "1000.5"), location: LocationRequestBody, message: "exceeds maximum"},
			},
		},
		{
			name: "NumberArrayMultipleOf1000", specYAML: numbersSpec,
			method: http.MethodPost, target: "/multiples", wantPath: "/multiples",
			body: numberArray(1000, quarters),
			refused: []refusal{
				{body: withLast(1000, quarters, "499.25"), location: LocationRequestBody, message: "not a multiple of 0.5"},
			},
		},
		{
			name: "UniqueItems1000", specYAML: numbersSpec,
			method: http.MethodPost, target: "/unique", wantPath: "/unique",
			body: numberArray(1000, wholes),
			refused: []refusal{
				{body: withLast(1000, wholes, "0"), location: LocationRequestBody, message: "must be unique"},
			},
		},
	}

	getParamsBenches = []requestBench{
		{
			name: "OAS2", specYAML: oas2ParamsSpec,
			method: http.MethodGet, target: "/pets/7?limit=10&tags=a,b,c", wantPath: "/pets/{petId}",
			wantQuery: map[string]any{"limit": int64(10), "tags": []any{"a", "b", "c"}},
			refused: []refusal{
				{target: "/pets/7?limit=101", location: LocationQuery, message: "exceeds maximum"},
			},
		},
		{
			name: "OAS3RefParam", specYAML: refParamSpec,
			method: http.MethodGet, target: "/pets/7?limit=10", wantPath: "/pets/{petId}",
			wantQuery: map[string]any{"limit": int64(10)},
			refused: []refusal{
				{target: "/pets/0?limit=10", location: LocationPath, message: "less than minimum"},
				{target: "/pets/7?limit=101", location: LocationQuery, message: "exceeds maximum"},
			},
		},
	}
)

// BenchmarkValidateRequestNumbers benchmarks each numeric keyword #683
// measures, including the two a float64 shortcut gets wrong: an integer above
// 2^53 against its bounds, and a decimal multipleOf.
func BenchmarkValidateRequestNumbers(b *testing.B) {
	for _, c := range numberBenches {
		b.Run(c.name, c.run)
	}
}

// BenchmarkValidateRequestGETParams benchmarks a GET whose parameters are
// declared on the parameter object (OAS 2.0) or reached through a $ref.
func BenchmarkValidateRequestGETParams(b *testing.B) {
	for _, c := range getParamsBenches {
		b.Run(c.name, c.run)
	}
}
