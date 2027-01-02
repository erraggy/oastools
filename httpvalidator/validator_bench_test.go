package httpvalidator

import (
	"io"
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
	benchSmallOAS3Path  = "../testdata/bench/small-oas3.yaml"
	benchMediumOAS3Path = "../testdata/bench/medium-oas3.yaml"
	benchLargeOAS3Path  = "../testdata/bench/large-oas3.yaml"
)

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

	method  string
	target  string
	headers map[string]string
	body    string

	// wantPath is the template the request matches. Empty means the request
	// matches no path, and validating it reports that alone.
	wantPath string
	// wantQuery holds the query parameters validation deserializes.
	wantQuery map[string]any
	// refused are requests to the same operation that validation has to
	// refuse: one for each keyword and parameter an inline document declares,
	// and for each a file fixture's benchmark names, so a check that is
	// skipped fails the benchmark. A path parameter's required: true has
	// none, since a request without it matches no path.
	refused []benchRefusal
}

// benchRefusal is a request or response validation has to refuse with one
// error, at path and containing message. In a request, an empty target or a
// nil headers is the case's own; an empty body is no body.
type benchRefusal struct {
	target  string
	headers map[string]string
	body    string
	path    string
	message string
}

// benchVerdict is what validating a refusal gave: the operation it matched,
// whether it was valid, and its errors.
type benchVerdict struct {
	matchedPath   string
	matchedMethod string
	valid         bool
	errs          []ValidationError
}

// checkBenchRefusals validates each refusal with validate. Each has to reach
// the operation at wantPath and method, so an error another operation gives
// at the same path does not pass for this one's.
func checkBenchRefusals(tb testing.TB, wantPath, method string, refusals []benchRefusal, validate func(benchRefusal) benchVerdict) {
	tb.Helper()
	for _, r := range refusals {
		got := validate(r)
		require.Equal(tb, wantPath, got.matchedPath, "%s %v with body %.60q", r.target, r.headers, r.body)
		require.Equal(tb, method, got.matchedMethod, "%s %v with body %.60q", r.target, r.headers, r.body)
		require.False(tb, got.valid, "%s %v with body %.60q is refused", r.target, r.headers, r.body)
		require.Len(tb, got.errs, 1, "%s %v with body %.60q", r.target, r.headers, r.body)
		assert.Equal(tb, r.path, got.errs[0].Path, "%s %v with body %.60q", r.target, r.headers, r.body)
		assert.Contains(tb, got.errs[0].Message, r.message, "%s %v with body %.60q", r.target, r.headers, r.body)
	}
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

// newBenchRequest builds a request; a body is sent as JSON.
func newBenchRequest(method, target string, headers map[string]string, body string) (*http.Request, error) {
	var req *http.Request
	var err error
	if body == "" {
		req, err = http.NewRequest(method, target, nil)
	} else {
		req, err = http.NewRequest(method, target, strings.NewReader(body))
	}
	if err != nil {
		return nil, err
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	return req, nil
}

func (c requestBench) request(tb testing.TB) *http.Request {
	tb.Helper()
	req, err := newBenchRequest(c.method, c.target, c.headers, c.body)
	require.NoError(tb, err)
	return req
}

// validateRequest is a call that validates one request: a Validator's
// ValidateRequest, or ValidateRequestWithOptions with its options.
type validateRequest func(*http.Request) (*RequestValidationResult, error)

// check asserts what validating the request gives, and validates the
// requests in c.refused with validate, the call that gave result.
func (c requestBench) check(tb testing.TB, validate validateRequest, result *RequestValidationResult, err error) {
	tb.Helper()
	require.NoError(tb, err)
	c.checkResult(tb, result)
	if c.wantPath == "" {
		require.Empty(tb, c.refused, "a request that matches no path has no refusals to check")
		return
	}
	c.checkRefused(tb, validate)
}

// checkResult asserts what validating the request gives.
func (c requestBench) checkResult(tb testing.TB, result *RequestValidationResult) {
	tb.Helper()
	require.NotNil(tb, result)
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

// checkRefused validates each request in c.refused with validate.
func (c requestBench) checkRefused(tb testing.TB, validate validateRequest) {
	tb.Helper()
	refusals := make([]benchRefusal, len(c.refused))
	for i, r := range c.refused {
		if r.target == "" {
			r.target = c.target
		}
		if r.headers == nil {
			r.headers = c.headers
		}
		refusals[i] = r
	}
	checkBenchRefusals(tb, c.wantPath, c.method, refusals, func(r benchRefusal) benchVerdict {
		req, err := newBenchRequest(c.method, r.target, r.headers, r.body)
		require.NoError(tb, err)
		result, err := validate(req)
		require.NoError(tb, err)
		return benchVerdict{result.MatchedPath, result.MatchedMethod, result.Valid, result.Errors}
	})
}

// benchBody is the body of a request that is validated more than once.
// Validation reads a body and leaves the request holding a reader that
// replays what it read, so each call after the first would read through the
// replays of the calls before it. giveTo puts back the body a new request
// has.
type benchBody struct {
	text   string
	reader *strings.Reader
	closer io.ReadCloser
}

func newBenchBody(text string) *benchBody {
	reader := strings.NewReader(text)
	return &benchBody{text: text, reader: reader, closer: io.NopCloser(reader)}
}

// giveTo makes req's body the whole of the text, unread, as http.NewRequest
// does. A request sent without a body is left without one.
func (body *benchBody) giveTo(req *http.Request) {
	if body.text == "" {
		return
	}
	body.reader.Reset(body.text)
	req.Body = body.closer
}

// run checks the request once and then times validating it. One request is
// validated every time, given its body back before each call, so the loop
// times no request being built. What the last call gave is checked after the
// loop.
func (c requestBench) run(b *testing.B) {
	v := c.validator(b)
	result, err := v.ValidateRequest(c.request(b))
	c.check(b, v.ValidateRequest, result, err)

	req := c.request(b)
	body := newBenchBody(c.body)

	b.ReportAllocs()
	for b.Loop() {
		body.giveTo(req)
		if result, err = v.ValidateRequest(req); err != nil {
			b.Fatal(err)
		}
	}
	c.checkResult(b, result)
}

// checkBodyGivenBack validates one request three times, and asserts that
// before each call it holds the body it was built with, unread.
func (c requestBench) checkBodyGivenBack(tb testing.TB, v *Validator) {
	tb.Helper()
	req := c.request(tb)
	body := newBenchBody(c.body)
	for range 3 {
		body.giveTo(req)
		require.Equal(tb, body.closer, req.Body)
		require.Equal(tb, len(c.body), body.reader.Len())
		result, err := v.ValidateRequest(req)
		require.NoError(tb, err)
		c.checkResult(tb, result)
	}
}

var (
	benchListUsersSmall = requestBench{
		name: "SmallOAS3", specPath: benchSmallOAS3Path,
		method: http.MethodGet, target: "/v1/users", wantPath: "/users",
	}

	validateRequestBenches = []requestBench{
		benchListUsersSmall,
		{
			name: "MediumOAS3", specPath: benchMediumOAS3Path,
			method: http.MethodGet, target: "/v1/users", wantPath: "/users",
		},
		{
			name: "LargeOAS3", specPath: benchLargeOAS3Path,
			method: http.MethodGet, target: "/v1/resource1", wantPath: "/resource1",
		},
	}

	pathMatchingBenches = []requestBench{
		{
			name: "SmallOAS3", specPath: benchSmallOAS3Path,
			method: http.MethodGet, target: "/v1/users/123", wantPath: "/users/{id}",
		},
		{
			name: "MediumOAS3", specPath: benchMediumOAS3Path,
			method: http.MethodGet, target: "/v1/users/123", wantPath: "/users/{userId}",
		},
		{
			name: "LargeOAS3", specPath: benchLargeOAS3Path,
			method: http.MethodGet, target: "/v1/resource20/123", wantPath: "/resource20/{id}",
		},
	}

	noMatchingPathBenches = []requestBench{
		{name: "SmallOAS3", specPath: benchSmallOAS3Path, method: http.MethodGet, target: "/api/users/123"},
		{name: "MediumOAS3", specPath: benchMediumOAS3Path, method: http.MethodGet, target: "/api/users/123"},
		{name: "LargeOAS3", specPath: benchLargeOAS3Path, method: http.MethodGet, target: "/api/users/123"},
	}

	withParamsBench = requestBench{
		name: "WithParams", specPath: benchMediumOAS3Path,
		method: http.MethodGet, target: "/v1/users?limit=10&offset=20&sort=name", wantPath: "/users",
		wantQuery: map[string]any{"limit": int64(10), "offset": int64(20), "sort": "name"},
		refused: []benchRefusal{
			{target: "/v1/users?limit=ten&offset=20&sort=name", path: "query.limit", message: "expected type integer but got string"},
			{target: "/v1/users?limit=10&offset=twenty&sort=name", path: "query.offset", message: "expected type integer but got string"},
			{target: "/v1/users?limit=10&offset=20&sort=size", path: "query.sort", message: "value size is not one of the allowed values"},
		},
	}

	withBodyBench = requestBench{
		name: "WithBody", specPath: benchSmallOAS3Path,
		method: http.MethodPost, target: "/v1/users", wantPath: "/users",
		body: `{"name":"John Doe","email":"john@example.com"}`,
		refused: []benchRefusal{
			{path: "requestBody", message: "request body is required but missing"},
			{body: `[]`, path: "requestBody", message: "expected type object but got array"},
			{body: `{"email":"john@example.com"}`, path: "requestBody.name", message: `required property "name" is missing`},
			{body: `{"name":5}`, path: "requestBody.name", message: "expected type string but got number"},
		},
	}

	strictModeBench = requestBench{
		name: "StrictMode", specPath: benchMediumOAS3Path, strict: true,
		method: http.MethodGet, target: "/v1/users?limit=10", wantPath: "/users",
		wantQuery: map[string]any{"limit": int64(10)},
		refused: []benchRefusal{
			{target: "/v1/users?limit=10&extra=1", path: "query.extra", message: `unknown query parameter "extra"`},
		},
	}

	// oneOffParamsBench is a request ValidateRequestWithOptions validates on its
	// own, to an operation taking path, query and header parameters, one of
	// them from the path item.
	oneOffParamsBench = requestBench{
		name: "OAS3Params",
		specYAML: `openapi: 3.0.3
info:
  title: One-off parameters benchmark
  version: 1.0.0
paths:
  /pets/{petId}:
    parameters:
      - name: petId
        in: path
        required: true
        schema:
          type: integer
          minimum: 1
    get:
      parameters:
        - name: limit
          in: query
          schema:
            type: integer
            maximum: 100
        - name: X-Trace
          in: header
          required: true
          schema:
            type: string
            maxLength: 8
      responses:
        '200':
          description: OK
`,
		method: http.MethodGet, target: "/pets/7?limit=10", wantPath: "/pets/{petId}",
		headers:   map[string]string{"X-Trace": "abc"},
		wantQuery: map[string]any{"limit": int64(10)},
		refused: []benchRefusal{
			{target: "/pets/0?limit=10", path: "path.petId", message: "value 0 is less than minimum 1"},
			{target: "/pets/7?limit=101", path: "query.limit", message: "value 101 exceeds maximum 100"},
			{headers: map[string]string{}, path: "header.X-Trace", message: `required header parameter "X-Trace" is missing`},
			{headers: map[string]string{"X-Trace": "abcdefghi"}, path: "header.X-Trace", message: "exceeds maximum 8"},
		},
	}

	parameterDeserializationBench = requestBench{
		name: "ParameterDeserialization",
		specYAML: `openapi: 3.0.3
info:
  title: Parameter deserialization benchmark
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
        - name: ids
          in: query
          explode: false
          schema:
            type: array
            items:
              type: integer
        - name: sort
          in: query
          schema:
            enum: [name, created]
        - name: active
          in: query
          schema:
            type: boolean
      responses:
        '200':
          description: OK
`,
		method: http.MethodGet, target: "/users?page=1&limit=10&ids=1,2,3&sort=name&active=true", wantPath: "/users",
		wantQuery: map[string]any{
			"page":   int64(1),
			"limit":  int64(10),
			"ids":    []any{int64(1), int64(2), int64(3)},
			"sort":   "name",
			"active": true,
		},
		refused: []benchRefusal{
			{target: "/users?page=0", path: "query.page", message: "value 0 is less than minimum 1"},
			{target: "/users?limit=0", path: "query.limit", message: "value 0 is less than minimum 1"},
			{target: "/users?limit=101", path: "query.limit", message: "value 101 exceeds maximum 100"},
			{target: "/users?ids=1,x", path: "query.ids[1]", message: "expected type integer but got string"},
			{target: "/users?sort=size", path: "query.sort", message: "value size is not one of the allowed values"},
			{target: "/users?active=maybe", path: "query.active", message: "expected type boolean but got string"},
		},
	}

	schemaValidationBench = requestBench{
		name: "SchemaValidation",
		specYAML: `openapi: 3.0.3
info:
  title: Schema validation benchmark
  version: 1.0.0
paths:
  /users:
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
`,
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
		refused: []benchRefusal{
			{path: "requestBody", message: "request body is required but missing"},
			{body: `[]`, path: "requestBody", message: "expected type object but got array"},
			{body: `{"name": "a", "email": "a@example.com", "extra": 1}`, path: "requestBody.extra", message: `additional property "extra" is not allowed`},
			{body: `{"name": "a"}`, path: "requestBody.email", message: `required property "email" is missing`},
			{body: `{"email": "a@example.com"}`, path: "requestBody.name", message: `required property "name" is missing`},
			{body: `{"name": 5, "email": "a@example.com"}`, path: "requestBody.name", message: "expected type string but got number"},
			{body: `{"name": "", "email": "a@example.com"}`, path: "requestBody.name", message: "string length 0 is less than minimum 1"},
			{body: `{"name": "a", "email": 5}`, path: "requestBody.email", message: "expected type string but got number"},
			{body: `{"name": "a", "email": "not an address"}`, path: "requestBody.email", message: `"not an address" is not a valid email address`},
			{body: `{"name": "a", "email": "a@example.com", "age": 1.5}`, path: "requestBody.age", message: "value must be an integer, got 1.5"},
			{body: `{"name": "a", "email": "a@example.com", "age": -1}`, path: "requestBody.age", message: "value -1 is less than minimum 0"},
			{body: `{"name": "a", "email": "a@example.com", "tags": "go"}`, path: "requestBody.tags", message: "expected type array but got string"},
			{body: `{"name": "a", "email": "a@example.com", "tags": ["go", "go"]}`, path: "requestBody.tags", message: "array items must be unique"},
			{body: `{"name": "a", "email": "a@example.com", "tags": [5]}`, path: "requestBody.tags[0]", message: "expected type string but got number"},
			{body: `{"name": "a", "email": "a@example.com", "address": "x"}`, path: "requestBody.address", message: "expected type object but got string"},
			{body: `{"name": "a", "email": "a@example.com", "address": {"street": "1", "city": "x"}}`, path: "requestBody.address.zip", message: `required property "zip" is missing`},
			{body: `{"name": "a", "email": "a@example.com", "address": {"street": 1, "city": "x", "zip": "12345"}}`, path: "requestBody.address.street", message: "expected type string but got number"},
			{body: `{"name": "a", "email": "a@example.com", "address": {"street": "1", "city": 1, "zip": "12345"}}`, path: "requestBody.address.city", message: "expected type string but got number"},
			{body: `{"name": "a", "email": "a@example.com", "address": {"street": "1", "city": "x", "zip": 12345}}`, path: "requestBody.address.zip", message: "expected type string but got number"},
			{body: `{"name": "a", "email": "a@example.com", "address": {"street": "1", "city": "x", "zip": "1"}}`, path: "requestBody.address.zip", message: `string does not match pattern "^[0-9]{5}$"`},
		},
	}
)

// benchListUsersResponse is a 200 response to GET /users in the small fixture,
// whose schema is an array of objects.
const benchListUsersResponse = `[{"id":"1","name":"John"}]`

func benchListUsersResponseHeaders() http.Header {
	headers := http.Header{}
	headers.Set("Content-Type", "application/json")
	return headers
}

// checkBenchListUsersResponse asserts that benchListUsersResponse is valid,
// and that a response breaking each type the schema declares is refused.
func checkBenchListUsersResponse(tb testing.TB, v *Validator) {
	tb.Helper()
	req := benchListUsersSmall.request(tb)
	result, err := v.ValidateResponseData(req, http.StatusOK, benchListUsersResponseHeaders(), []byte(benchListUsersResponse))
	require.NoError(tb, err)
	require.Empty(tb, result.Errors)
	require.True(tb, result.Valid)
	assert.Equal(tb, "/users", result.MatchedPath)
	assert.Equal(tb, http.MethodGet, result.MatchedMethod)

	refusals := []benchRefusal{
		{body: `{"users":[]}`, path: "response.body", message: "expected type array but got object"},
		{body: `["John"]`, path: "response.body[0]", message: "expected type object but got string"},
		{body: `[{"id":1,"name":"John"}]`, path: "response.body[0].id", message: "expected type string but got number"},
		{body: `[{"id":"1","name":5}]`, path: "response.body[0].name", message: "expected type string but got number"},
	}
	checkBenchRefusals(tb, "/users", http.MethodGet, refusals, func(r benchRefusal) benchVerdict {
		result, err := v.ValidateResponseData(req, http.StatusOK, benchListUsersResponseHeaders(), []byte(r.body))
		require.NoError(tb, err)
		return benchVerdict{result.MatchedPath, result.MatchedMethod, result.Valid, result.Errors}
	})
}

// benchArrayLen is the length of each array the numeric benchmarks send.
const benchArrayLen = 1000

// benchLastElement names the last element of such an array in an error path.
var benchLastElement = "requestBody[" + strconv.Itoa(benchArrayLen-1) + "]"

// benchNumberArray spells a JSON array of benchArrayLen numbers, the ith
// being element(i).
func benchNumberArray(element func(i int) string) string {
	var sb strings.Builder
	sb.WriteByte('[')
	for i := range benchArrayLen {
		if i > 0 {
			sb.WriteByte(',')
		}
		sb.WriteString(element(i))
	}
	sb.WriteByte(']')
	return sb.String()
}

// benchArrayWithLast returns the array benchNumberArray spells with its
// last element replaced by last.
func benchArrayWithLast(element func(i int) string, last string) string {
	return benchNumberArray(func(i int) string {
		if i == benchArrayLen-1 {
			return last
		}
		return element(i)
	})
}

var (
	// benchPointFives yields 0.5, 1.5, 2.5 and so on.
	benchPointFives = func(i int) string { return strconv.Itoa(i) + ".5" }
	// benchHalfSteps yields 0, 0.5, 1, 1.5 and so on.
	benchHalfSteps = func(i int) string { return strconv.FormatFloat(float64(i)*0.5, 'f', -1, 64) }
	// benchIntegers yields 0, 1, 2 and so on.
	benchIntegers = strconv.Itoa

	numberBenches = []requestBench{
		{
			name: "NumberMinMax",
			specYAML: `openapi: 3.0.3
info:
  title: Number bounds benchmark
  version: 1.0.0
paths:
  /number:
    get:
      parameters:
        - name: value
          in: query
          schema:
            type: number
            minimum: 0
            maximum: 100
      responses:
        '200':
          description: OK
`,
			method: http.MethodGet, target: "/number?value=42.5", wantPath: "/number",
			wantQuery: map[string]any{"value": 42.5},
			refused: []benchRefusal{
				{target: "/number?value=x", path: "query.value", message: "expected type number but got string"},
				{target: "/number?value=-0.5", path: "query.value", message: "value -0.5 is less than minimum 0"},
				{target: "/number?value=100.5", path: "query.value", message: "value 100.5 exceeds maximum 100"},
			},
		},
		{
			name: "IntegerMultipleOf",
			specYAML: `openapi: 3.0.3
info:
  title: Integer multipleOf benchmark
  version: 1.0.0
paths:
  /integer:
    get:
      parameters:
        - name: value
          in: query
          schema:
            type: integer
            multipleOf: 5
      responses:
        '200':
          description: OK
`,
			method: http.MethodGet, target: "/integer?value=1500", wantPath: "/integer",
			wantQuery: map[string]any{"value": int64(1500)},
			refused: []benchRefusal{
				{target: "/integer?value=1500.5", path: "query.value", message: "expected type integer but got string"},
				{target: "/integer?value=1501", path: "query.value", message: "value 1501 is not a multiple of 5"},
			},
		},
		{
			// float64 holds only even integers above 2^53, and rounds 2^53+3
			// up to the minimum (2^53+4) and 2^53+9 down to the maximum (2^53+8).
			name: "LargeIntegerMinMax",
			specYAML: `openapi: 3.0.3
info:
  title: Large integer bounds benchmark
  version: 1.0.0
paths:
  /large:
    get:
      parameters:
        - name: value
          in: query
          schema:
            type: integer
            minimum: 9007199254740996
            maximum: 9007199254741000
      responses:
        '200':
          description: OK
`,
			method: http.MethodGet, target: "/large?value=9007199254740998", wantPath: "/large",
			wantQuery: map[string]any{"value": int64(9007199254740998)},
			refused: []benchRefusal{
				{target: "/large?value=9007199254740998.5", path: "query.value", message: "expected type integer but got string"},
				{target: "/large?value=9007199254740995", path: "query.value", message: "value 9007199254740995 is less than minimum"},
				{target: "/large?value=9007199254741001", path: "query.value", message: "value 9007199254741001 exceeds maximum"},
			},
		},
		{
			// In float64, 19.99 / 0.01 is 1998.9999999999998, and
			// 1000000000000.0701 / 0.01 is the whole 100000000000007.
			name: "DecimalMultipleOf",
			specYAML: `openapi: 3.0.3
info:
  title: Decimal multipleOf benchmark
  version: 1.0.0
paths:
  /decimal:
    get:
      parameters:
        - name: value
          in: query
          schema:
            type: number
            multipleOf: 0.01
      responses:
        '200':
          description: OK
`,
			method: http.MethodGet, target: "/decimal?value=19.99", wantPath: "/decimal",
			wantQuery: map[string]any{"value": 19.99},
			refused: []benchRefusal{
				{target: "/decimal?value=x", path: "query.value", message: "expected type number but got string"},
				{target: "/decimal?value=1000000000000.0701", path: "query.value", message: "is not a multiple of 0.01"},
			},
		},
		{
			name: "NumberArrayMinMax" + strconv.Itoa(benchArrayLen),
			specYAML: `openapi: 3.0.3
info:
  title: Number array bounds benchmark
  version: 1.0.0
paths:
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
`,
			method: http.MethodPost, target: "/numbers", wantPath: "/numbers",
			body: benchNumberArray(benchPointFives),
			refused: []benchRefusal{
				{path: "requestBody", message: "request body is required but missing"},
				{body: `{}`, path: "requestBody", message: "expected type array but got object"},
				{body: benchArrayWithLast(benchPointFives, `"x"`), path: benchLastElement, message: "expected type number but got string"},
				{body: benchArrayWithLast(benchPointFives, "-0.5"), path: benchLastElement, message: "value -0.5 is less than minimum 0"},
				{body: benchArrayWithLast(benchPointFives, "1000.5"), path: benchLastElement, message: "value 1000.5 exceeds maximum 1000"},
			},
		},
		{
			name: "NumberArrayMultipleOf" + strconv.Itoa(benchArrayLen),
			specYAML: `openapi: 3.0.3
info:
  title: Number array multipleOf benchmark
  version: 1.0.0
paths:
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
`,
			method: http.MethodPost, target: "/multiples", wantPath: "/multiples",
			body: benchNumberArray(benchHalfSteps),
			refused: []benchRefusal{
				{path: "requestBody", message: "request body is required but missing"},
				{body: `{}`, path: "requestBody", message: "expected type array but got object"},
				{body: benchArrayWithLast(benchHalfSteps, `"x"`), path: benchLastElement, message: "expected type number but got string"},
				{body: benchArrayWithLast(benchHalfSteps, "499.25"), path: benchLastElement, message: "value 499.25 is not a multiple of 0.5"},
			},
		},
		{
			name: "UniqueItems" + strconv.Itoa(benchArrayLen),
			specYAML: `openapi: 3.0.3
info:
  title: Unique items benchmark
  version: 1.0.0
paths:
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
`,
			method: http.MethodPost, target: "/unique", wantPath: "/unique",
			body: benchNumberArray(benchIntegers),
			refused: []benchRefusal{
				{path: "requestBody", message: "request body is required but missing"},
				{body: `{}`, path: "requestBody", message: "expected type array but got object"},
				{body: benchArrayWithLast(benchIntegers, `"x"`), path: benchLastElement, message: "expected type number but got string"},
				{body: benchArrayWithLast(benchIntegers, "0"), path: "requestBody", message: "array items must be unique"},
			},
		},
	}

	getParamsBenches = []requestBench{
		{
			// OAS 2.0 puts a non-body parameter's constraints on the
			// parameter object.
			name: "OAS2",
			specYAML: `swagger: "2.0"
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
        - name: ids
          in: query
          type: array
          collectionFormat: pipes
          items:
            type: integer
        - name: X-Page-Size
          in: header
          required: true
          type: integer
          maximum: 50
      responses:
        '200':
          description: OK
`,
			method: http.MethodGet, target: "/pets/7?limit=10&ids=1|2|3", wantPath: "/pets/{petId}",
			headers:   map[string]string{"X-Page-Size": "20"},
			wantQuery: map[string]any{"limit": int64(10), "ids": []any{int64(1), int64(2), int64(3)}},
			refused: []benchRefusal{
				{target: "/pets/x?limit=10", path: "path.petId", message: "expected type integer but got string"},
				{target: "/pets/0?limit=10", path: "path.petId", message: "value 0 is less than minimum 1"},
				{target: "/pets/7?limit=x", path: "query.limit", message: "expected type integer but got string"},
				{target: "/pets/7?limit=0", path: "query.limit", message: "value 0 is less than minimum 1"},
				{target: "/pets/7?limit=101", path: "query.limit", message: "value 101 exceeds maximum 100"},
				{target: "/pets/7?ids=1|x", path: "query.ids[1]", message: "expected type integer but got string"},
				{headers: map[string]string{}, path: "header.X-Page-Size", message: `required header parameter "X-Page-Size" is missing`},
				{headers: map[string]string{"X-Page-Size": "x"}, path: "header.X-Page-Size", message: "expected type integer but got string"},
				{headers: map[string]string{"X-Page-Size": "51"}, path: "header.X-Page-Size", message: "value exceeds maximum 50"},
			},
		},
		{
			name: "OAS3RefParam",
			specYAML: `openapi: 3.0.3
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
`,
			method: http.MethodGet, target: "/pets/7?limit=10", wantPath: "/pets/{petId}",
			wantQuery: map[string]any{"limit": int64(10)},
			refused: []benchRefusal{
				{target: "/pets/x?limit=10", path: "path.petId", message: "expected type integer but got string"},
				{target: "/pets/0?limit=10", path: "path.petId", message: "value 0 is less than minimum 1"},
				{target: "/pets/7?limit=x", path: "query.limit", message: "expected type integer but got string"},
				{target: "/pets/7?limit=0", path: "query.limit", message: "value 0 is less than minimum 1"},
				{target: "/pets/7?limit=101", path: "query.limit", message: "value 101 exceeds maximum 100"},
			},
		},
	}
)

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
				c.check(t, v.ValidateRequest, result, err)
				if c.body != "" {
					c.checkBodyGivenBack(t, v)
				}
			})
		}
	}

	for _, o := range optionsBenches {
		t.Run("ValidateRequestWithOptions/"+o.option+"/"+o.bench.name, func(t *testing.T) {
			c := o.bench
			validate := o.setup(t, c)
			result, err := validate(c.request(t))
			c.check(t, validate, result, err)
		})
	}

	t.Run("ValidateResponse", func(t *testing.T) {
		checkBenchListUsersResponse(t, benchListUsersSmall.validator(t))
	})
}

// BenchmarkValidateRequest benchmarks validating a GET that sends no
// parameters against documents of three sizes.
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
	v := benchListUsersSmall.validator(b)
	checkBenchListUsersResponse(b, v)

	req := benchListUsersSmall.request(b)
	headers := benchListUsersResponseHeaders()
	body := []byte(benchListUsersResponse)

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

// optionsBenches are the calls BenchmarkValidateRequestWithOptions times.
// setup does what is done once and returns the call that is timed, so
// TestBenchmarkRequestsAreWhatTheirNamesSay checks the same call. Each is
// named by its option and the request it validates.
var optionsBenches = []struct {
	option string
	bench  requestBench
	setup  func(tb testing.TB, c requestBench) validateRequest
}{
	{
		option: "FilePath",
		bench:  benchListUsersSmall,
		setup: func(_ testing.TB, c requestBench) validateRequest {
			return func(req *http.Request) (*RequestValidationResult, error) {
				return ValidateRequestWithOptions(req, WithFilePath(c.specPath), WithStrictMode(false))
			}
		},
	},
	{
		option: "Parsed",
		bench:  benchListUsersSmall,
		setup:  validateWithParsed,
	},
	// An operation with parameters, which a one-off Validator resolves for
	// the request alone.
	{
		option: "Parsed",
		bench:  oneOffParamsBench,
		setup:  validateWithParsed,
	},
}

// validateWithParsed parses c's document once and returns a call that
// validates a request against it with a Validator of its own.
func validateWithParsed(tb testing.TB, c requestBench) validateRequest {
	parsed := c.parse(tb)
	return func(req *http.Request) (*RequestValidationResult, error) {
		return ValidateRequestWithOptions(req, WithParsed(parsed))
	}
}

// BenchmarkValidateRequestWithOptions benchmarks the functional options API.
func BenchmarkValidateRequestWithOptions(b *testing.B) {
	for _, o := range optionsBenches {
		b.Run(o.option+"/"+o.bench.name, func(b *testing.B) {
			c := o.bench
			validate := o.setup(b, c)
			req := c.request(b)
			result, err := validate(req)
			c.check(b, validate, result, err)

			b.ReportAllocs()
			for b.Loop() {
				if _, err := validate(req); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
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
