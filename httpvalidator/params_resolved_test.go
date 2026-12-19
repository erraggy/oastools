package httpvalidator

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const resolvedParamsSpec = `
openapi: "3.0.3"
info:
  title: Resolved parameters
  version: "1.0"
paths:
  /pets/{petId}:
    parameters:
      - $ref: '#/components/parameters/PetId'
    get:
      parameters:
        - $ref: '#/components/parameters/Limit'
        - {name: X-Trace, in: header, required: true, schema: {type: string, maxLength: 8}}
      responses:
        "200":
          description: OK
components:
  parameters:
    PetId:
      name: petId
      in: path
      required: true
      schema: {type: integer, minimum: 1}
    Limit:
      name: limit
      in: query
      schema: {type: integer, minimum: 1, maximum: 100}
`

// Many goroutines share one Validator, and each gets the answer its own
// request has (#683). Run under the race detector, this also shows that the
// parameters New resolves are only read afterwards.
func TestValidateRequestConcurrentlyWithResolvedParameters(t *testing.T) {
	v, err := New(mustParse(t, resolvedParamsSpec))
	require.NoError(t, err)

	cases := []struct {
		target, trace string
		wantPath      string
	}{
		{target: "/pets/7?limit=10", trace: "t"},
		{target: "/pets/0?limit=10", trace: "t", wantPath: "path.petId"},
		{target: "/pets/7?limit=101", trace: "t", wantPath: "query.limit"},
		{target: "/pets/7?limit=10", wantPath: "header.X-Trace"},
	}

	const goroutines = 16
	var wg sync.WaitGroup
	failures := make(chan string, goroutines*len(cases)*20)
	for g := range goroutines {
		wg.Go(func() {
			for i := range 20 {
				c := cases[(g+i)%len(cases)]
				req := httptest.NewRequest(http.MethodGet, c.target, nil)
				if c.trace != "" {
					req.Header.Set("X-Trace", c.trace)
				}
				result, err := v.ValidateRequest(req)
				switch {
				case err != nil:
					failures <- err.Error()
				case c.wantPath == "" && !result.Valid:
					failures <- fmt.Sprintf("%s: %v", c.target, result.Errors)
				case c.wantPath != "" && (len(result.Errors) != 1 || result.Errors[0].Path != c.wantPath):
					failures <- fmt.Sprintf("%s: want one error at %s, got %v", c.target, c.wantPath, result.Errors)
				}
			}
		})
	}
	wg.Wait()
	close(failures)
	var all []string
	for f := range failures {
		all = append(all, f)
	}
	assert.Empty(t, all)
}

// An operation New did not see, such as one added to the document afterwards,
// still has its parameters, path item's included, resolved when a request
// reaches it.
func TestOperationAddedAfterNewHasItsParameters(t *testing.T) {
	parsed := mustParse(t, resolvedParamsSpec)
	v, err := New(parsed)
	require.NoError(t, err)

	doc, ok := parsed.OAS3Document()
	require.True(t, ok)
	doc.Paths["/pets/{petId}"].Delete = &parser.Operation{
		Parameters: []*parser.Parameter{{Ref: "#/components/parameters/Limit"}},
		Responses:  &parser.Responses{Codes: map[string]*parser.Response{"204": {Description: "Deleted"}}},
	}

	result, err := v.ValidateRequest(httptest.NewRequest(http.MethodDelete, "/pets/0?limit=500", nil))
	require.NoError(t, err)
	require.Len(t, result.Errors, 2, "%v", result.Errors)
	paths := []string{result.Errors[0].Path, result.Errors[1].Path}
	assert.ElementsMatch(t, []string{"path.petId", "query.limit"}, paths)
}

// Validating a request reads the parameters New resolved instead of merging
// the path item's and the operation's lists and following each $ref again for
// every location (#683). The bound has room above what the request costs, and
// is far below the 72 allocations it cost when the lists were merged per
// location.
func TestValidateRequestDoesNotResolveParametersAgain(t *testing.T) {
	v, err := New(mustParse(t, resolvedParamsSpec))
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodGet, "/pets/7?limit=10", nil)
	req.Header.Set("X-Trace", "t")

	result, err := v.ValidateRequest(req)
	require.NoError(t, err)
	require.True(t, result.Valid, "%v", result.Errors)

	allocs := testing.AllocsPerRun(100, func() {
		_, _ = v.ValidateRequest(req)
	})
	assert.LessOrEqual(t, allocs, 36.0)
}

// A one-off validation resolves the parameters of the operation its request
// reaches, path item's and $ref ones included, and gives what a Validator made
// by New gives.
func TestOneOffValidationResolvesTheOperationItReaches(t *testing.T) {
	parsed := mustParse(t, resolvedParamsSpec)
	v, err := New(parsed)
	require.NoError(t, err)
	for _, tc := range []struct{ target, trace string }{
		{"/pets/7?limit=10", "t"},
		{"/pets/0?limit=101", "t"},
		{"/pets/x", "t"},
		{"/pets/7?limit=10", "longer than eight"},
	} {
		target := tc.target + " X-Trace: " + tc.trace
		newRequest := func() *http.Request {
			req := httptest.NewRequest(http.MethodGet, tc.target, nil)
			req.Header.Set("X-Trace", tc.trace)
			return req
		}
		oneOff, err := ValidateRequestWithOptions(newRequest(), WithParsed(parsed))
		require.NoError(t, err)
		reused, err := v.ValidateRequest(newRequest())
		require.NoError(t, err)
		assert.ElementsMatch(t, reused.Errors, oneOff.Errors, target)
		assert.Equal(t, reused.Valid, oneOff.Valid, target)
	}
	oneOff, err := ValidateRequestWithOptions(httptest.NewRequest(http.MethodGet, "/pets/0?limit=101", nil), WithParsed(parsed))
	require.NoError(t, err)
	paths := make([]string, 0, len(oneOff.Errors))
	for _, e := range oneOff.Errors {
		paths = append(paths, e.Path)
	}
	assert.ElementsMatch(t, []string{"path.petId", "query.limit", "header.X-Trace"}, paths)
}

// A one-off validation costs no more than making a Validator and validating
// the request with it, though it resolves only the operation it reaches.
func TestOneOffValidationCostsNoMoreThanAReusedValidator(t *testing.T) {
	p := oneOffParamsBench
	parsed := p.parse(t)
	req := p.request(t)

	result, err := ValidateRequestWithOptions(req, WithParsed(parsed))
	require.NoError(t, err)
	require.True(t, result.Valid, "%v", result.Errors)

	oneOff := testing.AllocsPerRun(50, func() {
		_, _ = ValidateRequestWithOptions(req, WithParsed(parsed))
	})
	build := testing.AllocsPerRun(50, func() {
		_, _ = New(parsed)
	})
	v, err := New(parsed)
	require.NoError(t, err)
	validate := testing.AllocsPerRun(50, func() {
		_, _ = v.ValidateRequest(req)
	})
	// Resolving the operation at each of a request's lookups cost about 20
	// allocations more than this; the slack keeps the bound clear of the count.
	assert.LessOrEqual(t, oneOff, build+validate+8)

	headers := http.Header{"Content-Type": []string{"application/json"}}
	oneOffResponse := testing.AllocsPerRun(50, func() {
		_, _ = ValidateResponseDataWithOptions(req, http.StatusOK, headers, nil, WithParsed(parsed))
	})
	validateResponse := testing.AllocsPerRun(50, func() {
		_, _ = v.ValidateResponseData(req, http.StatusOK, headers, nil)
	})
	assert.LessOrEqual(t, oneOffResponse, build+validateResponse)
}

// A parameter whose `in` names no location the specification has is passed
// over, and the parameters beside it are still enforced.
func TestParameterAtAnUnknownLocationIsPassedOver(t *testing.T) {
	v, err := New(mustParse(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /pets:
    get:
      parameters:
        - {name: color, in: matrix, required: true, schema: {type: string}}
        - {name: limit, in: query, schema: {type: integer, maximum: 100}}
      responses:
        "200":
          description: OK
`))
	require.NoError(t, err)

	result, err := v.ValidateRequest(httptest.NewRequest(http.MethodGet, "/pets?limit=10", nil))
	require.NoError(t, err)
	assert.True(t, result.Valid, "%v", result.Errors)

	result, err = v.ValidateRequest(httptest.NewRequest(http.MethodGet, "/pets?limit=101", nil))
	require.NoError(t, err)
	require.Len(t, result.Errors, 1, "%v", result.Errors)
	assert.Equal(t, "query.limit", result.Errors[0].Path)
}

// A path item or parameter entry written with no value is nil in the
// document. New passes over it, and the operations beside it keep their
// parameters.
func TestNewWithBlankPathItemsAndParameters(t *testing.T) {
	for _, tc := range []struct {
		name   string
		spec   string
		target string
		want   []string
	}{
		{
			name: "blank path item",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /blank:
  /pets:
    get:
      parameters:
        - {name: limit, in: query, schema: {type: integer, maximum: 10}}
      responses: {"200": {description: ok}}
`,
			target: "/blank",
			want:   []string{"/blank.get: method GET not allowed for path /blank"},
		},
		{
			name: "operation beside a blank path item",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /blank:
  /pets:
    get:
      parameters:
        - {name: limit, in: query, schema: {type: integer, maximum: 10}}
      responses: {"200": {description: ok}}
`,
			target: "/pets?limit=11",
			want:   []string{"query.limit: value 11 exceeds maximum 10"},
		},
		{
			name: "blank parameter entries",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /pets/{petId}:
    parameters:
      -
      - {name: petId, in: path, required: true, schema: {type: integer, minimum: 1}}
    get:
      parameters:
        - {name: limit, in: query, schema: {type: integer, maximum: 10}}
        -
      responses: {"200": {description: ok}}
`,
			target: "/pets/0?limit=11",
			want:   []string{"path.petId: value 0 is less than minimum 1", "query.limit: value 11 exceeds maximum 10"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v, err := New(mustParse(t, tc.spec))
			require.NoError(t, err)
			result, err := v.ValidateRequest(httptest.NewRequest(http.MethodGet, tc.target, nil))
			require.NoError(t, err)
			got := make([]string, 0, len(result.Errors))
			for _, e := range result.Errors {
				got = append(got, e.Path+": "+e.Message)
			}
			assert.Equal(t, tc.want, got)
		})
	}
}

// One operation reached under two paths takes each path item's parameters
// where it is reached through that path.
func TestOperationSharedByTwoPathsTakesEachPathItemsParameters(t *testing.T) {
	parsed := mustParse(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a/{x}:
    parameters:
      - {name: x, in: path, required: true, schema: {type: integer, maximum: 5}}
    get:
      responses: {"200": {description: ok}}
  /b/{x}:
    parameters:
      - {name: x, in: path, required: true, schema: {type: integer, minimum: 100}}
`)
	doc, ok := parsed.OAS3Document()
	require.True(t, ok)
	doc.Paths["/b/{x}"].Get = doc.Paths["/a/{x}"].Get

	v, err := New(parsed)
	require.NoError(t, err)
	for target, want := range map[string][]string{
		"/a/3":   {},
		"/a/7":   {"path.x: value 7 exceeds maximum 5"},
		"/b/3":   {"path.x: value 3 is less than minimum 100"},
		"/b/300": {},
	} {
		result, err := v.ValidateRequest(httptest.NewRequest(http.MethodGet, target, nil))
		require.NoError(t, err)
		got := make([]string, 0, len(result.Errors))
		for _, e := range result.Errors {
			got = append(got, e.Path+": "+e.Message)
		}
		assert.Equal(t, want, got, target)
	}
}

// Many goroutines requesting an operation added after New get the answers a
// Validator made from the edited document gives.
func TestOperationAddedAfterNewConcurrently(t *testing.T) {
	parsed := mustParse(t, resolvedParamsSpec)
	v, err := New(parsed)
	require.NoError(t, err)

	doc, ok := parsed.OAS3Document()
	require.True(t, ok)
	doc.Paths["/pets/{petId}"].Delete = &parser.Operation{
		Parameters: []*parser.Parameter{{Ref: "#/components/parameters/Limit"}},
		Responses:  &parser.Responses{Codes: map[string]*parser.Response{"204": {Description: "Deleted"}}},
	}
	fresh, err := New(parsed)
	require.NoError(t, err)

	targets := []string{"/pets/7?limit=10", "/pets/0?limit=10", "/pets/7?limit=500", "/pets/0?limit=500"}
	want := make(map[string][]ValidationError, len(targets))
	for _, target := range targets {
		result, err := fresh.ValidateRequest(httptest.NewRequest(http.MethodDelete, target, nil))
		require.NoError(t, err)
		want[target] = result.Errors
	}

	const goroutines = 16
	var wg sync.WaitGroup
	failures := make(chan string, goroutines*20)
	for g := range goroutines {
		wg.Go(func() {
			for i := range 20 {
				target := targets[(g+i)%len(targets)]
				result, err := v.ValidateRequest(httptest.NewRequest(http.MethodDelete, target, nil))
				switch {
				case err != nil:
					failures <- err.Error()
				case !assert.ObjectsAreEqual(want[target], result.Errors):
					failures <- fmt.Sprintf("%s: want %v, got %v", target, want[target], result.Errors)
				}
			}
		})
	}
	wg.Wait()
	close(failures)
	var all []string
	for f := range failures {
		all = append(all, f)
	}
	assert.Empty(t, all)
}

// QUERY and a custom method of additionalOperations are resolved by New as a
// GET is, so a request to either costs about what a GET with the same
// parameters does.
func TestOAS32OperationsAreResolvedByNew(t *testing.T) {
	v, err := New(mustParse(t, `
openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /pets/{petId}:
    parameters:
      - {name: petId, in: path, required: true, schema: {type: integer, minimum: 1}}
    get:
      parameters:
        - {name: limit, in: query, schema: {type: integer, maximum: 100}}
      responses: {"200": {description: ok}}
    query:
      parameters:
        - {name: limit, in: query, schema: {type: integer, maximum: 100}}
      responses: {"200": {description: ok}}
    additionalOperations:
      PURGE:
        parameters:
          - {name: limit, in: query, schema: {type: integer, maximum: 100}}
        responses: {"200": {description: ok}}
`))
	require.NoError(t, err)

	cost := func(method string) float64 {
		req := httptest.NewRequest(method, "/pets/7?limit=10", nil)
		result, err := v.ValidateRequest(req)
		require.NoError(t, err)
		require.True(t, result.Valid, "%s: %v", method, result.Errors)
		return testing.AllocsPerRun(50, func() {
			_, _ = v.ValidateRequest(req)
		})
	}
	// An operation New left unresolved costs its resolution at each of the
	// request's lookups, more than twice what the GET costs here.
	get := cost(http.MethodGet)
	assert.LessOrEqual(t, cost("QUERY"), get+8)
	assert.LessOrEqual(t, cost("PURGE"), get+8)
}

// An OAS 2.0 body parameter says whether the request needs a body.
func TestOAS2BodyParameterRequired(t *testing.T) {
	for _, tc := range []struct {
		name string
		spec string
		want []string
	}{
		{
			name: "required body missing",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /b:
    post:
      consumes: [application/json]
      parameters:
        - {name: b, in: body, required: true, schema: {type: object}}
      responses: {"200": {description: ok}}
`,
			want: []string{"requestBody: request body is required but missing"},
		},
		{
			name: "optional body missing",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /b:
    post:
      consumes: [application/json]
      parameters:
        - {name: b, in: body, required: false, schema: {type: object}}
      responses: {"200": {description: ok}}
`,
			want: []string{},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v, err := New(mustParse(t, tc.spec))
			require.NoError(t, err)
			result, err := v.ValidateRequest(httptest.NewRequest(http.MethodPost, "/b", nil))
			require.NoError(t, err)
			got := make([]string, 0, len(result.Errors))
			for _, e := range result.Errors {
				got = append(got, e.Path+": "+e.Message)
			}
			assert.Equal(t, tc.want, got)
		})
	}
}

// A Validator made by New may be shared between goroutines, so resolving an
// operation New did not see stores nothing in it.
func TestOperationAddedAfterNewIsNotStored(t *testing.T) {
	parsed := mustParse(t, resolvedParamsSpec)
	v, err := New(parsed)
	require.NoError(t, err)
	before := len(v.operationParams)

	doc, ok := parsed.OAS3Document()
	require.True(t, ok)
	doc.Paths["/pets/{petId}"].Delete = &parser.Operation{
		Parameters: []*parser.Parameter{{Ref: "#/components/parameters/Limit"}},
		Responses:  &parser.Responses{Codes: map[string]*parser.Response{"204": {Description: "Deleted"}}},
	}
	_, err = v.ValidateRequest(httptest.NewRequest(http.MethodDelete, "/pets/7?limit=10", nil))
	require.NoError(t, err)
	assert.Len(t, v.operationParams, before)
}
