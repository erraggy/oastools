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
	refused []refusal
}

// refusal is a request validation has to refuse, with every error at
// location and the first containing message. An empty target or a nil
// headers is the case's own; an empty body is no body.
type refusal struct {
	target   string
	headers  map[string]string
	body     string
	location string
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

// newRequest builds a request; a body is sent as JSON.
func newRequest(method, target string, headers map[string]string, body string) (*http.Request, error) {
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
	req, err := newRequest(c.method, c.target, c.headers, c.body)
	require.NoError(tb, err)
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
		target, headers := r.target, r.headers
		if target == "" {
			target = c.target
		}
		if headers == nil {
			headers = c.headers
		}
		req, err := newRequest(c.method, target, headers, r.body)
		require.NoError(tb, err)
		result, err := v.ValidateRequest(req)
		require.NoError(tb, err)
		require.False(tb, result.Valid, "%s %s %v with body %.60q is refused", c.method, target, headers, r.body)
		require.NotEmpty(tb, result.Errors)
		for _, e := range result.Errors {
			assert.True(tb, strings.HasPrefix(e.Path, r.location), "%s %s: error at %s: %s", c.method, target, e.Path, e.Message)
		}
		assert.Contains(tb, result.Errors[0].Message, r.message, "%s %s with body %.60q", c.method, target, r.body)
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
		req, err := newRequest(c.method, c.target, c.headers, c.body)
		if err != nil {
			b.Fatal(err)
		}
		if _, err := v.ValidateRequest(req); err != nil {
			b.Fatal(err)
		}
	}
}

const (
	query = string(LocationQuery)
	path  = string(LocationPath)
	body  = string(LocationRequestBody)
)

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
		refused: []refusal{
			{target: "/users?limit=ten&offset=20&sort=name", location: query, message: "expected type integer"},
			{target: "/users?limit=10&offset=twenty&sort=name", location: query, message: "expected type integer"},
			{target: "/users?limit=10&offset=20&sort=size", location: query, message: "not one of the allowed values"},
		},
	}

	withBodyBench = requestBench{
		name: "WithBody", specPath: smallOAS3Path,
		method: http.MethodPost, target: "/users", wantPath: "/users",
		body: `{"name":"John Doe","email":"john@example.com"}`,
		refused: []refusal{
			{location: body, message: "request body is required"},
			{body: `[]`, location: body, message: "expected type object"},
			{body: `{"email":"john@example.com"}`, location: body, message: `required property "name"`},
			{body: `{"name":5}`, location: body, message: "expected type string"},
		},
	}

	strictModeBench = requestBench{
		name: "StrictMode", specPath: mediumOAS3Path, strict: true,
		method: http.MethodGet, target: "/users?limit=10", wantPath: "/users",
		wantQuery: map[string]any{"limit": int64(10)},
		refused: []refusal{
			{target: "/users?limit=10&extra=1", location: query, message: `unknown query parameter "extra"`},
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
		refused: []refusal{
			{target: "/users?page=0", location: query, message: "less than minimum 1"},
			{target: "/users?limit=0", location: query, message: "less than minimum 1"},
			{target: "/users?limit=101", location: query, message: "exceeds maximum 100"},
			{target: "/users?ids=1,x", location: query, message: "expected type integer"},
			{target: "/users?sort=size", location: query, message: "not one of the allowed values"},
			{target: "/users?active=maybe", location: query, message: "expected type boolean"},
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
		refused: []refusal{
			{location: body, message: "request body is required"},
			{body: `[]`, location: body, message: "expected type object"},
			{body: `{"name": "a", "email": "a@example.com", "extra": 1}`, location: body, message: `additional property "extra"`},
			{body: `{"name": "a"}`, location: body, message: `required property "email"`},
			{body: `{"email": "a@example.com"}`, location: body, message: `required property "name"`},
			{body: `{"name": 5, "email": "a@example.com"}`, location: body, message: "expected type string"},
			{body: `{"name": "", "email": "a@example.com"}`, location: body, message: "less than minimum 1"},
			{body: `{"name": "a", "email": 5}`, location: body, message: "expected type string"},
			{body: `{"name": "a", "email": "not an address"}`, location: body, message: "not a valid email address"},
			{body: `{"name": "a", "email": "a@example.com", "age": 1.5}`, location: body, message: "must be an integer"},
			{body: `{"name": "a", "email": "a@example.com", "age": -1}`, location: body, message: "less than minimum 0"},
			{body: `{"name": "a", "email": "a@example.com", "tags": "go"}`, location: body, message: "expected type array"},
			{body: `{"name": "a", "email": "a@example.com", "tags": ["go", "go"]}`, location: body, message: "must be unique"},
			{body: `{"name": "a", "email": "a@example.com", "tags": [5]}`, location: body, message: "expected type string"},
			{body: `{"name": "a", "email": "a@example.com", "address": "x"}`, location: body, message: "expected type object"},
			{body: `{"name": "a", "email": "a@example.com", "address": {"street": "1", "city": "x"}}`, location: body, message: `required property "zip"`},
			{body: `{"name": "a", "email": "a@example.com", "address": {"street": 1, "city": "x", "zip": "12345"}}`, location: body, message: "expected type string"},
			{body: `{"name": "a", "email": "a@example.com", "address": {"street": "1", "city": 1, "zip": "12345"}}`, location: body, message: "expected type string"},
			{body: `{"name": "a", "email": "a@example.com", "address": {"street": "1", "city": "x", "zip": 12345}}`, location: body, message: "expected type string"},
			{body: `{"name": "a", "email": "a@example.com", "address": {"street": "1", "city": "x", "zip": "1"}}`, location: body, message: "pattern"},
		},
	}
)

// listUsersResponse is a 200 response to GET /users in the small fixture,
// whose schema is an array of objects.
const listUsersResponse = `[{"id":"1","name":"John"}]`

func listUsersResponseHeaders() http.Header {
	headers := http.Header{}
	headers.Set("Content-Type", "application/json")
	return headers
}

// checkListUsersResponse asserts that listUsersResponse is valid and that
// a body of the wrong type and a property of the wrong type are refused.
func checkListUsersResponse(tb testing.TB, v *Validator) {
	tb.Helper()
	req := listUsersSmall.request(tb)
	result, err := v.ValidateResponseData(req, http.StatusOK, listUsersResponseHeaders(), []byte(listUsersResponse))
	require.NoError(tb, err)
	require.Empty(tb, result.Errors)
	require.True(tb, result.Valid)
	assert.Equal(tb, "/users", result.MatchedPath)
	assert.Equal(tb, http.MethodGet, result.MatchedMethod)

	for _, refused := range []struct{ body, message string }{
		{`{"users":[]}`, "expected type array"},
		{`["John"]`, "expected type object"},
		{`[{"id":1,"name":"John"}]`, "expected type string"},
		{`[{"id":"1","name":5}]`, "expected type string"},
	} {
		result, err := v.ValidateResponseData(req, http.StatusOK, listUsersResponseHeaders(), []byte(refused.body))
		require.NoError(tb, err)
		require.False(tb, result.Valid, "response %s is refused", refused.body)
		require.NotEmpty(tb, result.Errors)
		for _, e := range result.Errors {
			assert.True(tb, strings.HasPrefix(e.Path, string(LocationResponse)), "error at %s: %s", e.Path, e.Message)
		}
		assert.Contains(tb, result.Errors[0].Message, refused.message)
	}
}

// arrayLen is the length of each array the numeric benchmarks send.
const arrayLen = 1000

// numberArray spells a JSON array of arrayLen numbers, the ith being
// element(i).
func numberArray(element func(i int) string) string {
	var sb strings.Builder
	sb.WriteByte('[')
	for i := range arrayLen {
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
func withLast(element func(i int) string, last string) string {
	return numberArray(func(i int) string {
		if i == arrayLen-1 {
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
			refused: []refusal{
				{target: "/number?value=x", location: query, message: "expected type number"},
				{target: "/number?value=-0.5", location: query, message: "less than minimum 0"},
				{target: "/number?value=100.5", location: query, message: "exceeds maximum 100"},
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
			refused: []refusal{
				{target: "/integer?value=1500.5", location: query, message: "expected type integer"},
				{target: "/integer?value=1501", location: query, message: "not a multiple of 5"},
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
			refused: []refusal{
				{target: "/large?value=9007199254740998.5", location: query, message: "expected type integer"},
				{target: "/large?value=9007199254740995", location: query, message: "less than minimum"},
				{target: "/large?value=9007199254741001", location: query, message: "exceeds maximum"},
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
			refused: []refusal{
				{target: "/decimal?value=x", location: query, message: "expected type number"},
				{target: "/decimal?value=1000000000000.0701", location: query, message: "not a multiple of 0.01"},
			},
		},
		{
			name: "NumberArrayMinMax1000",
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
			body: numberArray(halves),
			refused: []refusal{
				{location: body, message: "request body is required"},
				{body: `{}`, location: body, message: "expected type array"},
				{body: withLast(halves, `"x"`), location: body, message: "expected type number"},
				{body: withLast(halves, "-0.5"), location: body, message: "less than minimum 0"},
				{body: withLast(halves, "1000.5"), location: body, message: "exceeds maximum 1000"},
			},
		},
		{
			name: "NumberArrayMultipleOf1000",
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
			body: numberArray(quarters),
			refused: []refusal{
				{location: body, message: "request body is required"},
				{body: `{}`, location: body, message: "expected type array"},
				{body: withLast(quarters, `"x"`), location: body, message: "expected type number"},
				{body: withLast(quarters, "499.25"), location: body, message: "not a multiple of 0.5"},
			},
		},
		{
			name: "UniqueItems1000",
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
			body: numberArray(wholes),
			refused: []refusal{
				{location: body, message: "request body is required"},
				{body: `{}`, location: body, message: "expected type array"},
				{body: withLast(wholes, `"x"`), location: body, message: "expected type number"},
				{body: withLast(wholes, "0"), location: body, message: "must be unique"},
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
			refused: []refusal{
				{target: "/pets/x?limit=10", location: path, message: "expected type integer"},
				{target: "/pets/0?limit=10", location: path, message: "less than minimum 1"},
				{target: "/pets/7?limit=x", location: query, message: "expected type integer"},
				{target: "/pets/7?limit=0", location: query, message: "less than minimum 1"},
				{target: "/pets/7?limit=101", location: query, message: "exceeds maximum 100"},
				{target: "/pets/7?ids=1|x", location: query, message: "expected type integer"},
				{headers: map[string]string{}, location: "header", message: `required header parameter "X-Page-Size"`},
				{headers: map[string]string{"X-Page-Size": "x"}, location: "header", message: "expected type integer"},
				{headers: map[string]string{"X-Page-Size": "51"}, location: "header", message: "exceeds maximum 50"},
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
			refused: []refusal{
				{target: "/pets/x?limit=10", location: path, message: "expected type integer"},
				{target: "/pets/0?limit=10", location: path, message: "less than minimum 1"},
				{target: "/pets/7?limit=x", location: query, message: "expected type integer"},
				{target: "/pets/7?limit=0", location: query, message: "less than minimum 1"},
				{target: "/pets/7?limit=101", location: query, message: "exceeds maximum 100"},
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
				c.check(t, v, result, err)
			})
		}
	}

	t.Run("ValidateResponse", func(t *testing.T) {
		checkListUsersResponse(t, listUsersSmall.validator(t))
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
	v := listUsersSmall.validator(b)
	checkListUsersResponse(b, v)

	req := listUsersSmall.request(b)
	headers := listUsersResponseHeaders()
	body := []byte(listUsersResponse)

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
