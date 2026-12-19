package httpvalidator

import (
	"cmp"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// outcome is everything a validation returns that a caller can read in order.
type outcome struct {
	valid    bool
	errors   []ValidationError
	warnings []ValidationError
	// params holds the query values the request result read, for a case that
	// chooses between two of them.
	params map[string]any
	err    error
}

func (o outcome) String() string {
	return fmt.Sprintf("valid=%v errors=%v warnings=%v params=%v err=%v", o.valid, o.errors, o.warnings, o.params, o.err)
}

func requestOutcome(result *RequestValidationResult, err error) outcome {
	if err != nil {
		return outcome{err: err}
	}
	return outcome{valid: result.Valid, errors: result.Errors, warnings: result.Warnings, params: result.QueryParams}
}

func responseOutcome(result *ResponseValidationResult, err error) outcome {
	if err != nil {
		return outcome{err: err}
	}
	return outcome{valid: result.Valid, errors: result.Errors, warnings: result.Warnings}
}

func messages(issues []ValidationError) []string {
	out := make([]string, len(issues))
	for i, issue := range issues {
		out[i] = issue.Message
	}
	return out
}

func paths(issues []ValidationError) []string {
	out := make([]string, len(issues))
	for i, issue := range issues {
		out[i] = issue.Path
	}
	return out
}

// Each validation is run many times, and every run has to return the same
// errors and warnings in the same order: by path, then message. A path
// begins with where in the message it lies, so that groups them by location.
func TestValidationOrderDoesNotDependOnMapOrder(t *testing.T) {
	jsonRequest := func(method, target, body string) *http.Request {
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		return req
	}
	formRequest := func(target, body string) *http.Request {
		req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		return req
	}

	tests := []struct {
		name         string
		spec         string
		strict       bool
		warnings     bool
		validate     func(v *Validator, parsed *parser.ParseResult) outcome
		wantErrors   []string
		wantWarnings []string
		// warningPrefix, when set, limits the warnings compared with
		// wantWarnings to those whose path begins with it.
		warningPrefix string
		wantParams    map[string]any
		// wantMessages, when set, are the messages of the errors in order.
		wantMessages []string
	}{
		{
			name: "path parameters",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /items/{c}/{a}/{b}:
    get:
      parameters:
        - {name: a, in: path, required: true, schema: {type: integer}}
        - {name: b, in: path, required: true, schema: {type: integer}}
        - {name: c, in: path, required: true, schema: {type: integer}}
      responses: {"200": {description: ok}}
`,
			validate: func(v *Validator, _ *parser.ParseResult) outcome {
				return requestOutcome(v.ValidateRequest(httptest.NewRequest(http.MethodGet, "/items/x/y/z", nil)))
			},
			wantErrors: []string{"path.a", "path.b", "path.c"},
			wantParams: map[string]any{},
		},
		{
			name: "query parameters",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /items:
    get:
      parameters:
        - {name: limit, in: query, schema: {type: integer}}
        - {name: q, in: query, schema: {type: integer}}
        - {name: offset, in: query, required: true, schema: {type: integer}}
      responses: {"200": {description: ok}}
`,
			validate: func(v *Validator, _ *parser.ParseResult) outcome {
				return requestOutcome(v.ValidateRequest(httptest.NewRequest(http.MethodGet, "/items?q=x&limit=y", nil)))
			},
			wantErrors: []string{"query.limit", "query.offset", "query.q"},
			wantParams: map[string]any{"limit": "y", "q": "x"},
		},
		{
			name: "empty query values",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /items:
    get:
      parameters:
        - {name: b, in: query, schema: {type: string}}
        - {name: a, in: query, schema: {type: string}}
        - {name: c, in: query, schema: {type: string}}
      responses: {"200": {description: ok}}
`,
			warnings: true,
			validate: func(v *Validator, _ *parser.ParseResult) outcome {
				return requestOutcome(v.ValidateRequest(httptest.NewRequest(http.MethodGet, "/items?c=&a=&b=", nil)))
			},
			wantErrors:    []string{},
			wantWarnings:  []string{"query.a", "query.b", "query.c"},
			warningPrefix: "query.",
			wantParams:    map[string]any{"a": "", "b": "", "c": ""},
		},
		{
			name: "unknown query parameters",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /items:
    get:
      responses: {"200": {description: ok}}
`,
			strict: true,
			validate: func(v *Validator, _ *parser.ParseResult) outcome {
				return requestOutcome(v.ValidateRequest(httptest.NewRequest(http.MethodGet, "/items?z=1&x=2&y=3", nil)))
			},
			wantErrors: []string{"query.x", "query.y", "query.z"},
			wantParams: map[string]any{},
		},
		{
			// Only f[a] names the property a: f[a]x, decoded from its percent
			// encoding, names none.
			name: "f[a] beside an encoded f[a]x",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /items:
    get:
      parameters:
        - name: f
          in: query
          style: deepObject
          schema:
            type: object
            properties:
              a: {type: integer}
      responses: {"200": {description: ok}}
`,
			validate: func(v *Validator, _ *parser.ParseResult) outcome {
				return requestOutcome(v.ValidateRequest(httptest.NewRequest(http.MethodGet, "/items?f%5Ba%5Dx=y&f%5Ba%5D=1", nil)))
			},
			wantErrors: []string{},
			wantParams: map[string]any{"f": map[string]any{"a": int64(1)}},
		},
		{
			// minLength is checked before pattern, and its message sorts after.
			name: "two messages at one path",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /items:
    get:
      parameters:
        - name: q
          in: query
          schema: {type: string, minLength: 3, pattern: "^[0-9]+$"}
      responses: {"200": {description: ok}}
`,
			validate: func(v *Validator, _ *parser.ParseResult) outcome {
				return requestOutcome(v.ValidateRequest(httptest.NewRequest(http.MethodGet, "/items?q=x", nil)))
			},
			wantErrors: []string{"query.q", "query.q"},
			wantMessages: []string{
				`string does not match pattern "^[0-9]+$"`,
				"string length 1 is less than minimum 3",
			},
			wantParams: map[string]any{"q": "x"},
		},
		{
			name: "header parameters",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /items:
    get:
      parameters:
        - {name: X-B, in: header, required: true, schema: {type: integer}}
        - {name: X-A, in: header, required: true, schema: {type: integer}}
        - {name: X-C, in: header, required: true, schema: {type: integer}}
      responses: {"200": {description: ok}}
`,
			validate: func(v *Validator, _ *parser.ParseResult) outcome {
				req := httptest.NewRequest(http.MethodGet, "/items", nil)
				req.Header.Set("X-C", "z")
				return requestOutcome(v.ValidateRequest(req))
			},
			wantErrors: []string{"header.X-A", "header.X-B", "header.X-C"},
			wantParams: map[string]any{},
		},
		{
			name: "unknown headers",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /items:
    get:
      responses: {"200": {description: ok}}
`,
			strict: true,
			validate: func(v *Validator, _ *parser.ParseResult) outcome {
				req := httptest.NewRequest(http.MethodGet, "/items", nil)
				req.Header.Set("X-Two", "2")
				req.Header.Set("X-One", "1")
				req.Header.Set("X-Three", "3")
				return requestOutcome(v.ValidateRequest(req))
			},
			wantErrors: []string{"header.X-One", "header.X-Three", "header.X-Two"},
			wantParams: map[string]any{},
		},
		{
			name: "cookie parameters",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /items:
    get:
      parameters:
        - {name: b, in: cookie, required: true, schema: {type: integer}}
        - {name: a, in: cookie, required: true, schema: {type: integer}}
        - {name: c, in: cookie, required: true, schema: {type: integer}}
      responses: {"200": {description: ok}}
`,
			validate: func(v *Validator, _ *parser.ParseResult) outcome {
				req := httptest.NewRequest(http.MethodGet, "/items", nil)
				req.AddCookie(&http.Cookie{Name: "c", Value: "z"})
				return requestOutcome(v.ValidateRequest(req))
			},
			wantErrors: []string{"cookie.a", "cookie.b", "cookie.c"},
			wantParams: map[string]any{},
		},
		{
			name: "body properties",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /items:
    post:
      requestBody:
        content:
          application/json:
            schema:
              type: object
              properties:
                a: {type: integer}
                b: {type: integer}
                c: {type: integer}
      responses: {"200": {description: ok}}
`,
			validate: func(v *Validator, _ *parser.ParseResult) outcome {
				return requestOutcome(v.ValidateRequest(jsonRequest(http.MethodPost, "/items", `{"c": "z", "a": "x", "b": "y"}`)))
			},
			wantErrors: []string{"requestBody.a", "requestBody.b", "requestBody.c"},
			wantParams: map[string]any{},
		},
		{
			name: "additional properties",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /items:
    post:
      requestBody:
        content:
          application/json:
            schema:
              type: object
              additionalProperties: false
      responses: {"200": {description: ok}}
`,
			validate: func(v *Validator, _ *parser.ParseResult) outcome {
				return requestOutcome(v.ValidateRequest(jsonRequest(http.MethodPost, "/items", `{"z": 1, "x": 2, "y": 3}`)))
			},
			wantErrors: []string{"requestBody.x", "requestBody.y", "requestBody.z"},
			wantParams: map[string]any{},
		},
		{
			name: "form fields",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /items:
    post:
      requestBody:
        content:
          application/x-www-form-urlencoded:
            schema:
              type: object
              properties:
                a: {type: integer}
                b: {type: integer}
                c: {type: integer}
      responses: {"200": {description: ok}}
`,
			validate: func(v *Validator, _ *parser.ParseResult) outcome {
				return requestOutcome(v.ValidateRequest(formRequest("/items", "c=z&a=x&b=y")))
			},
			wantErrors: []string{"requestBody.a", "requestBody.b", "requestBody.c"},
			wantParams: map[string]any{},
		},
		{
			name: "formData parameters",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /items:
    post:
      consumes: [application/x-www-form-urlencoded]
      parameters:
        - {name: b, in: formData, type: integer}
        - {name: a, in: formData, type: integer}
        - {name: c, in: formData, type: integer}
      responses: {"200": {description: ok}}
`,
			validate: func(v *Validator, _ *parser.ParseResult) outcome {
				return requestOutcome(v.ValidateRequest(formRequest("/items", "c=z&a=x&b=y")))
			},
			wantErrors: []string{"requestBody.a", "requestBody.b", "requestBody.c"},
			wantParams: map[string]any{},
		},
		{
			name: "a one-off request validation that skips the body",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /items:
    get:
      parameters:
        - {name: b, in: query, schema: {type: integer}}
        - {name: a, in: query, schema: {type: integer}}
        - {name: c, in: query, schema: {type: integer}}
      responses: {"200": {description: ok}}
`,
			validate: func(_ *Validator, parsed *parser.ParseResult) outcome {
				return requestOutcome(ValidateRequestWithOptions(
					httptest.NewRequest(http.MethodGet, "/items?c=z&a=x&b=y", nil),
					WithParsed(parsed), WithSkipBodyValidation(true),
				))
			},
			wantErrors: []string{"query.a", "query.b", "query.c"},
			wantParams: map[string]any{"a": "x", "b": "y", "c": "z"},
		},
		{
			name: "response headers",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /items:
    get:
      responses:
        "200":
          description: ok
          headers:
            X-B: {required: true, schema: {type: integer}}
            X-A: {required: true, schema: {type: integer}}
            X-C: {required: true, schema: {type: integer}}
`,
			validate: func(v *Validator, _ *parser.ParseResult) outcome {
				header := http.Header{}
				header.Set("X-C", "z")
				return responseOutcome(v.ValidateResponseData(httptest.NewRequest(http.MethodGet, "/items", nil), 200, header, nil))
			},
			wantErrors: []string{"response.header.X-A", "response.header.X-B", "response.header.X-C"},
		},
		{
			name: "response headers through ValidateResponse",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /items:
    get:
      responses:
        "200":
          description: ok
          headers:
            X-B: {required: true, schema: {type: integer}}
            X-A: {required: true, schema: {type: integer}}
            X-C: {required: true, schema: {type: integer}}
`,
			validate: func(v *Validator, _ *parser.ParseResult) outcome {
				return responseOutcome(v.ValidateResponse(httptest.NewRequest(http.MethodGet, "/items", nil), httptest.NewRecorder().Result()))
			},
			wantErrors: []string{"response.header.X-A", "response.header.X-B", "response.header.X-C"},
		},
		{
			name: "response body properties",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /items:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema:
                type: object
                properties:
                  a: {type: integer}
                  b: {type: integer}
                  c: {type: integer}
`,
			validate: func(v *Validator, _ *parser.ParseResult) outcome {
				recorder := httptest.NewRecorder()
				recorder.Header().Set("Content-Type", "application/json")
				_, _ = recorder.WriteString(`{"c": "z", "a": "x", "b": "y"}`)
				return responseOutcome(v.ValidateResponse(httptest.NewRequest(http.MethodGet, "/items", nil), recorder.Result()))
			},
			wantErrors: []string{"response.body.a", "response.body.b", "response.body.c"},
		},
		{
			name: "a one-off response validation",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /items:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema:
                type: object
                additionalProperties: false
`,
			validate: func(_ *Validator, parsed *parser.ParseResult) outcome {
				header := http.Header{"Content-Type": []string{"application/json"}}
				return responseOutcome(ValidateResponseDataWithOptions(
					httptest.NewRequest(http.MethodGet, "/items", nil), 200, header, []byte(`{"z": 1, "x": 2, "y": 3}`),
					WithParsed(parsed),
				))
			},
			wantErrors: []string{"response.body.x", "response.body.y", "response.body.z"},
		},
		{
			name: "a schema validated on its own",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
`,
			validate: func(_ *Validator, _ *parser.ParseResult) outcome {
				schema := &parser.Schema{Type: "object", Properties: map[string]*parser.Schema{
					"a": {Type: "integer"}, "b": {Type: "integer"}, "c": {Type: "integer"},
				}}
				errs := NewSchemaValidator().Validate(map[string]any{"c": "z", "a": "x", "b": "y"}, schema, "v")
				return outcome{valid: len(errs) == 0, errors: errs}
			},
			wantErrors: []string{"v.a", "v.b", "v.c"},
		},
		{
			name: "body array items in index order",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /items:
    post:
      requestBody:
        content:
          application/json:
            schema:
              type: array
              items: {type: integer}
      responses: {"200": {description: ok}}
`,
			validate: func(v *Validator, _ *parser.ParseResult) outcome {
				return requestOutcome(v.ValidateRequest(jsonRequest(http.MethodPost, "/items",
					`["a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k", "l", "m"]`)))
			},
			wantErrors: []string{
				"requestBody[0]", "requestBody[1]", "requestBody[2]", "requestBody[3]", "requestBody[4]",
				"requestBody[5]", "requestBody[6]", "requestBody[7]", "requestBody[8]", "requestBody[9]",
				"requestBody[10]", "requestBody[11]", "requestBody[12]",
			},
			wantParams: map[string]any{},
		},
		{
			name: "schema array items in index order",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
`,
			validate: func(_ *Validator, _ *parser.ParseResult) outcome {
				schema := &parser.Schema{Type: "array", Items: &parser.Schema{
					Type: "array", Items: &parser.Schema{Type: "integer"},
				}}
				data := make([]any, 12)
				for i := range data {
					data[i] = []any{"x"}
				}
				data[10] = []any{1, 2, 3, "x", 5, 6, 7, 8, 9, 10, 11, "x"}
				errs := NewSchemaValidator().Validate(data, schema, "v")
				return outcome{valid: len(errs) == 0, errors: errs}
			},
			wantErrors: []string{
				"v[0][0]", "v[1][0]", "v[2][0]", "v[3][0]", "v[4][0]", "v[5][0]", "v[6][0]",
				"v[7][0]", "v[8][0]", "v[9][0]", "v[10][3]", "v[10][11]", "v[11][0]",
			},
		},
		{
			// An allOf failure is reported at the path of the value, so it
			// comes before the errors found below that path.
			name: "allOf failure before the errors below it",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
`,
			validate: func(_ *Validator, _ *parser.ParseResult) outcome {
				schema := &parser.Schema{AllOf: []*parser.Schema{{Type: "object", Properties: map[string]*parser.Schema{
					"a": {Type: "integer"},
				}}}}
				errs := NewSchemaValidator().Validate(map[string]any{"a": "x"}, schema, "v")
				return outcome{valid: len(errs) == 0, errors: errs}
			},
			wantErrors:   []string{"v", "v.a"},
			wantMessages: []string{"allOf[0] validation failed", `expected type integer but got string`},
		},
		{
			// Two messages at one path that differ in an index come in index
			// order, as two paths do.
			name: "allOf failures at one path in index order",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
`,
			validate: func(_ *Validator, _ *parser.ParseResult) outcome {
				branches := make([]*parser.Schema, 11)
				for i := range branches {
					branches[i] = &parser.Schema{}
				}
				branches[2] = &parser.Schema{Type: "integer"}
				branches[10] = &parser.Schema{Type: "boolean"}
				errs := NewSchemaValidator().Validate("x", &parser.Schema{AllOf: branches}, "v")
				return outcome{valid: len(errs) == 0, errors: errs}
			},
			wantErrors: []string{"v", "v", "v", "v"},
			wantMessages: []string{
				"allOf[2] validation failed",
				"allOf[10] validation failed",
				"expected type boolean but got string",
				"expected type integer but got string",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parsed := mustParse(t, tt.spec)
			v, err := New(parsed)
			require.NoError(t, err)
			v.StrictMode = tt.strict
			v.IncludeWarnings = tt.warnings

			first := tt.validate(v, parsed)
			require.NoError(t, first.err)
			seen := map[string]bool{first.String(): true}
			for range 49 {
				seen[tt.validate(v, parsed).String()] = true
			}
			assert.Len(t, seen, 1, "every run returns the same result")

			assert.Equal(t, tt.wantErrors, paths(first.errors))
			if tt.wantWarnings == nil {
				tt.wantWarnings = []string{}
			}
			warnings := first.warnings
			if tt.warningPrefix != "" {
				warnings = slices.DeleteFunc(slices.Clone(warnings), func(w ValidationError) bool {
					return !strings.HasPrefix(w.Path, tt.warningPrefix)
				})
			}
			assert.Equal(t, tt.wantWarnings, paths(warnings))
			assert.Equal(t, tt.wantParams, first.params)
			if tt.wantMessages != nil {
				assert.Equal(t, tt.wantMessages, messages(first.errors))
			}
		})
	}
}

// With several malformed path templates, New names the first of them in
// sorted order, every time.
func TestNewNamesTheFirstMalformedPathInSortedOrder(t *testing.T) {
	parsed := mustParse(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /d/{y}/{y}:
    get:
      responses: {"200": {description: ok}}
  /c/{x:
    get:
      responses: {"200": {description: ok}}
  /b/{}:
    get:
      responses: {"200": {description: ok}}
  /a/{}:
    get:
      responses: {"200": {description: ok}}
`)
	const want = `httpvalidator: empty path parameter at position 3 in template "/a/{}"`

	seen := map[string]bool{}
	for range 50 {
		v, err := New(parsed)
		require.Error(t, err)
		assert.Nil(t, v)
		seen[err.Error()] = true
	}
	assert.Equal(t, map[string]bool{want: true}, seen)

	seen = map[string]bool{}
	for range 50 {
		_, err := ValidateRequestWithOptions(httptest.NewRequest(http.MethodGet, "/a/x", nil), WithParsed(parsed))
		require.Error(t, err)
		seen[err.Error()] = true
	}
	assert.Equal(t, map[string]bool{want: true}, seen)
}

// awkwardPaths are paths in the order sortIssues puts them in. An index
// segment, a run of digits between [ and ], compares by its number and comes
// before any character other than one below '0'; any other character compares
// by its byte.
var awkwardPaths = []string{
	"",
	"2]",
	"a2",
	"a[",
	"a[-1]",
	"a[02]",
	"a[2]",
	"a[2].b",
	"a[2]x",
	"a[10][3]",
	"a[10][20]",
	"a[11]",
	"a[1x",
	"a[2",
	"a[]",
	"a[x]",
	"f[a]",
	"x10]",
	"x2]",
}

func TestSortIssuesOrdersIndexesAsNumbers(t *testing.T) {
	seen := map[string]bool{}
	for seed := range uint64(50) {
		shuffled := slices.Clone(awkwardPaths)
		rand.New(rand.NewPCG(seed, 0)).Shuffle(len(shuffled), func(i, j int) {
			shuffled[i], shuffled[j] = shuffled[j], shuffled[i]
		})
		issues := make([]ValidationError, len(shuffled))
		for i, path := range shuffled {
			issues[i] = ValidationError{Path: path, Message: "m"}
		}
		sortIssues(issues)
		seen[strings.Join(paths(issues), " ")] = true
	}
	assert.Equal(t, map[string]bool{strings.Join(awkwardPaths, " "): true}, seen)
}

// comparePaths is a total order: zero only for equal paths, antisymmetric and
// transitive.
func TestComparePathsIsATotalOrder(t *testing.T) {
	sign := func(a, b string) int { return cmp.Compare(comparePaths(a, b), 0) }
	for _, a := range awkwardPaths {
		for _, b := range awkwardPaths {
			if a == b {
				assert.Zero(t, sign(a, b), "%q against itself", a)
				continue
			}
			assert.NotZero(t, sign(a, b), "%q against %q", a, b)
			assert.Equal(t, -sign(b, a), sign(a, b), "%q against %q", a, b)
			for _, c := range awkwardPaths {
				if sign(a, b) < 0 && sign(b, c) < 0 {
					assert.Negative(t, sign(a, c), "%q < %q < %q", a, b, c)
				}
			}
		}
	}
}

// Sorting allocates nothing, whatever the number of issues.
func TestSortIssuesAllocatesNothing(t *testing.T) {
	for _, n := range []int{0, 1, 2, 5, 100} {
		src := make([]ValidationError, n)
		for i := range src {
			src[i] = ValidationError{Path: fmt.Sprintf("requestBody[%d].items[%d]", n-i, i%3), Message: "m"}
		}
		issues := make([]ValidationError, n)
		allocs := testing.AllocsPerRun(100, func() {
			copy(issues, src)
			sortIssues(issues)
		})
		assert.Zero(t, allocs, "%d issues", n)
	}
}
