package builder

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/erraggy/oastools/httpvalidator"
	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// routingTestServer builds a server with GET /pets (required integer query
// parameter "limit") and GET /pets/{petId}. The handler for GET /pets records
// the Request it receives.
func routingTestServer(t *testing.T, validation bool, opts ...ServerBuilderOption) (*ServerResult, *[]*Request) {
	t.Helper()

	if !validation {
		opts = append(opts, WithoutValidation())
	}
	srv := NewServerBuilder(parser.OASVersion320, opts...).
		SetTitle("Routing API").
		SetVersion("1.0.0")

	var seen []*Request
	srv.AddOperation(http.MethodGet, "/pets",
		WithOperationID("listPets"),
		WithQueryParam("limit", int32(0), WithParamRequired(true)),
		WithResponse(http.StatusOK, []string{}),
		WithHandler(func(_ context.Context, req *Request) Response {
			seen = append(seen, req)
			return JSON(http.StatusOK, []string{})
		}),
	)
	srv.AddOperation(http.MethodGet, "/pets/{petId}",
		WithOperationID("getPet"),
		WithPathParam("petId", ""),
		WithResponse(http.StatusOK, struct{}{}),
		WithHandler(func(_ context.Context, _ *Request) Response {
			return JSON(http.StatusOK, struct{}{})
		}),
	)

	result, err := srv.BuildServer()
	require.NoError(t, err)
	return result, &seen
}

func serve(h http.Handler, method, target string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
	return rec
}

func TestServer_RoutingRunsBeforeValidation(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		method    string
		target    string
		wantCode  int
		wantAllow string
	}{
		{name: "unknown path", method: http.MethodGet, target: "/owners", wantCode: http.StatusNotFound},
		{name: "wrong method", method: http.MethodDelete, target: "/pets?limit=1", wantCode: http.StatusMethodNotAllowed, wantAllow: http.MethodGet},
		{name: "valid request", method: http.MethodGet, target: "/pets?limit=1", wantCode: http.StatusOK},
	}

	for _, validation := range []bool{true, false} {
		for _, tc := range cases {
			name := tc.name + " validation off"
			if validation {
				name = tc.name + " validation on"
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				result, _ := routingTestServer(t, validation)

				rec := serve(result.Handler, tc.method, tc.target)

				assert.Equal(t, tc.wantCode, rec.Code)
				assert.Equal(t, tc.wantAllow, rec.Header().Get("Allow"))
			})
		}
	}
}

func TestServer_NotFoundAndMethodNotAllowedDefaultsMatchAcrossValidationModes(t *testing.T) {
	t.Parallel()

	on, _ := routingTestServer(t, true)
	off, _ := routingTestServer(t, false)

	for _, tc := range []struct{ method, target string }{
		{http.MethodGet, "/owners"},
		{http.MethodDelete, "/pets"},
		{http.MethodPost, "/pets/1"},
	} {
		recOn := serve(on.Handler, tc.method, tc.target)
		recOff := serve(off.Handler, tc.method, tc.target)

		assert.Equal(t, recOff.Code, recOn.Code, "%s %s", tc.method, tc.target)
		assert.Equal(t, recOff.Header(), recOn.Header(), "%s %s", tc.method, tc.target)
		assert.Equal(t, recOff.Body.String(), recOn.Body.String(), "%s %s", tc.method, tc.target)
	}
}

func TestServer_CustomNotFoundAndMethodNotAllowedHandlers(t *testing.T) {
	t.Parallel()

	for _, validation := range []bool{true, false} {
		name := "validation off"
		if validation {
			name = "validation on"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var notFoundCalls, methodNotAllowedCalls int
			var allowSeen string
			notFound := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				notFoundCalls++
				w.WriteHeader(http.StatusTeapot)
			})
			methodNotAllowed := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				methodNotAllowedCalls++
				allowSeen = w.Header().Get("Allow")
				w.WriteHeader(http.StatusPaymentRequired)
			})

			result, _ := routingTestServer(t, validation,
				WithNotFoundHandler(notFound),
				WithMethodNotAllowedHandler(methodNotAllowed),
			)

			rec := serve(result.Handler, http.MethodGet, "/owners")
			assert.Equal(t, http.StatusTeapot, rec.Code)
			assert.Equal(t, 1, notFoundCalls)

			rec = serve(result.Handler, http.MethodDelete, "/pets")
			assert.Equal(t, http.StatusPaymentRequired, rec.Code)
			assert.Equal(t, 1, methodNotAllowedCalls)
			assert.Equal(t, http.MethodGet, allowSeen)
			assert.Equal(t, http.MethodGet, rec.Header().Get("Allow"))

			rec = serve(result.Handler, http.MethodGet, "/pets?limit=1")
			assert.Equal(t, http.StatusOK, rec.Code)
			assert.Equal(t, 1, notFoundCalls)
			assert.Equal(t, 1, methodNotAllowedCalls)
		})
	}
}

func TestServer_CustomNotFoundDoesNotMutateConfiguredRouter(t *testing.T) {
	t.Parallel()

	router := &stdlibRouter{}
	notFound := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	})
	result, _ := routingTestServer(t, true, WithRouter(router), WithNotFoundHandler(notFound))

	assert.Equal(t, http.StatusTeapot, serve(result.Handler, http.MethodGet, "/owners").Code)
	assert.Nil(t, router.notFound)
}

func TestDispatcher_NotFoundUsesCustomHandler(t *testing.T) {
	t.Parallel()

	notFound := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	})
	srv := NewServerBuilder(parser.OASVersion320, WithNotFoundHandler(notFound))
	d := srv.buildDispatcher([]operationRoute{{Method: http.MethodGet, Path: "/pets"}}, nil, nil)

	// No matched path in the context.
	rec := serve(d, http.MethodGet, "/pets")
	assert.Equal(t, http.StatusTeapot, rec.Code)

	// A matched path the dispatcher has no route for.
	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/owners", nil)
	req = req.WithContext(context.WithValue(req.Context(), matchedPathKey{}, matchedRoute{template: "/owners"}))
	d.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusTeapot, rec.Code)

	// A dispatcher without a document matcher still knows the route's methods.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodDelete, "/pets", nil)
	req = req.WithContext(context.WithValue(req.Context(), matchedPathKey{}, matchedRoute{template: "/pets"}))
	d.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusMethodNotAllowed, rec.Code)
	assert.Equal(t, "GET", rec.Header().Get("Allow"))
}

func TestServer_ValidationStillAppliesToMatchedRoutes(t *testing.T) {
	t.Parallel()

	t.Run("default error response", func(t *testing.T) {
		t.Parallel()
		result, seen := routingTestServer(t, true)

		rec := serve(result.Handler, http.MethodGet, "/pets")

		assert.Equal(t, http.StatusBadRequest, rec.Code)
		assert.Contains(t, rec.Body.String(), "validation failed")
		assert.Empty(t, *seen)
	})

	t.Run("OnValidationError", func(t *testing.T) {
		t.Parallel()
		var got *httpvalidator.RequestValidationResult
		cfg := DefaultValidationConfig()
		cfg.OnValidationError = func(w http.ResponseWriter, _ *http.Request, result *httpvalidator.RequestValidationResult) {
			got = result
			w.WriteHeader(http.StatusUnprocessableEntity)
		}
		result, seen := routingTestServer(t, true, WithValidationConfig(cfg))

		rec := serve(result.Handler, http.MethodGet, "/pets")

		assert.Equal(t, http.StatusUnprocessableEntity, rec.Code)
		require.NotNil(t, got)
		assert.NotEmpty(t, got.Errors)
		assert.Empty(t, *seen)
	})

	t.Run("validated params reach the handler", func(t *testing.T) {
		t.Parallel()
		result, seen := routingTestServer(t, true)

		rec := serve(result.Handler, http.MethodGet, "/pets?limit=5")

		require.Equal(t, http.StatusOK, rec.Code)
		require.Len(t, *seen, 1)
		limit := (*seen)[0].QueryParams["limit"]
		assert.NotNil(t, limit)
		assert.IsNotType(t, "", limit, "validation deserializes the query parameter")
	})
}

func TestServer_OuterMiddlewareSeesRoutingResponses(t *testing.T) {
	t.Parallel()

	var statuses []int
	result, _ := routingTestServer(t, true,
		WithRequestLogging(func(_, _ string, status int, _ time.Duration) {
			statuses = append(statuses, status)
		}),
	)

	serve(result.Handler, http.MethodGet, "/owners")
	serve(result.Handler, http.MethodDelete, "/pets")
	serve(result.Handler, http.MethodGet, "/pets")

	assert.Equal(t, []int{http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusBadRequest}, statuses)
}

// A literal path governs a request ahead of a templated one that matches the
// same URL, as it does in validation, even with no operation for the method.
func TestServer_LiteralPathWithoutTheMethodIsNotAllowed(t *testing.T) {
	t.Parallel()

	get := func(id string) *parser.Operation {
		return &parser.Operation{
			OperationID: id,
			Responses:   &parser.Responses{Codes: map[string]*parser.Response{"200": {Description: "ok"}}},
		}
	}
	byID := get("getPet")
	byID.Parameters = []*parser.Parameter{{Name: "id", In: "path", Required: true, Schema: &parser.Schema{Type: "string"}}}

	for name, tc := range map[string]struct {
		mine      *parser.PathItem
		wantAllow string
	}{
		"no operation":   {mine: &parser.PathItem{}},
		"written blank":  {mine: nil},
		"another method": {mine: &parser.PathItem{Post: get("addMine")}, wantAllow: http.MethodPost},
	} {
		for _, opts := range [][]ServerBuilderOption{nil, {WithoutValidation()}} {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				doc := &parser.OAS3Document{
					OpenAPI: "3.1.0",
					Info:    &parser.Info{Title: "t", Version: "1"},
					Paths:   parser.Paths{"/pets/{id}": {Get: byID}, "/pets/mine": tc.mine},
				}
				srv := FromBuilder(FromDocument(doc), opts...)
				srv.Handle(http.MethodGet, "/pets/{id}", func(_ context.Context, _ *Request) Response {
					return JSON(http.StatusOK, struct{}{})
				})
				result, err := srv.BuildServer()
				require.NoError(t, err)

				rec := serve(result.Handler, http.MethodGet, "/pets/mine")
				assert.Equal(t, http.StatusMethodNotAllowed, rec.Code, rec.Body.String())
				assert.Equal(t, []string{tc.wantAllow}, rec.Header().Values("Allow"))

				assert.Equal(t, http.StatusOK, serve(result.Handler, http.MethodGet, "/pets/7").Code)
				assert.Equal(t, http.StatusNotFound, serve(result.Handler, http.MethodGet, "/owners").Code)
			})
		}
	}
}

// A method a path lacks gets 405 wherever another of its operations is served.
func TestServer_MethodNotAllowedUnderTheServersOfAnOperation(t *testing.T) {
	t.Parallel()

	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: /read}]
paths:
  /pets:
    get: {operationId: list, responses: {"204": {description: ok}}}
    post:
      operationId: add
      servers: [{url: /write}]
      responses: {"204": {description: ok}}
`)))
	require.NoError(t, err)
	doc, ok := parsed.OAS3Document()
	require.True(t, ok)
	for _, options := range [][]ServerBuilderOption{nil, {WithoutValidation()}} {
		result, err := FromBuilder(FromDocument(doc), options...).BuildServer()
		require.NoError(t, err)
		for request, want := range map[string]struct {
			status int
			allow  string
		}{
			"DELETE /read/pets":  {405, "GET"},
			"DELETE /write/pets": {405, "POST"},
			"DELETE /pets":       {404, ""},
			"GET /write/pets":    {404, ""},
			"POST /read/pets":    {404, ""},
			"POST /write/pets":   {501, ""},
		} {
			method, target, _ := strings.Cut(request, " ")
			response := serve(result.Handler, method, target)
			assert.Equal(t, want.status, response.Code, request)
			assert.Equal(t, want.allow, response.Header().Get("Allow"), request)
		}
	}
}

// A path is served where the document says it is, and nowhere else.
func TestServer_ServesTheBasePath(t *testing.T) {
	t.Parallel()

	build := func(t *testing.T, version parser.OASVersion, opts ...ServerBuilderOption) (*ServerResult, error) {
		t.Helper()
		srv := NewServerBuilder(version, opts...).
			SetTitle("Routing API").
			SetVersion("1.0.0").
			AddServer("https://api.example.com/v1")
		srv.AddOperation(http.MethodGet, "/pets/{petId}",
			WithOperationID("getPet"),
			WithPathParam("petId", int64(0)),
			WithResponse(http.StatusOK, ""),
			WithHandler(func(_ context.Context, req *Request) Response {
				return JSON(http.StatusOK, req.MatchedPath+" "+fmt.Sprint(req.PathParams["petId"]))
			}),
		)
		return srv.BuildServer()
	}
	tests := []struct {
		name string
		opts []ServerBuilderOption
		want map[string]int
	}{
		{"from the document", nil, map[string]int{"/v1/pets/7": 200, "/v1/pets/x": 400, "/pets/7": 404, "/v2/pets/7": 404}},
		{"another prefix", []ServerBuilderOption{WithPathPrefix("/edge")}, map[string]int{"/edge/pets/7": 200, "/edge/pets/x": 400, "/v1/pets/7": 404, "/pets/7": 404}},
		{"no prefix", []ServerBuilderOption{WithPathPrefix("")}, map[string]int{"/pets/7": 200, "/pets/x": 400, "/v1/pets/7": 404}},
	}
	for _, version := range []parser.OASVersion{parser.OASVersion303, parser.OASVersion320} {
		for _, tt := range tests {
			t.Run(version.String()+" "+tt.name, func(t *testing.T) {
				t.Parallel()
				result, err := build(t, version, tt.opts...)
				require.NoError(t, err)
				for target, status := range tt.want {
					rec := serve(result.Handler, http.MethodGet, target)
					assert.Equal(t, status, rec.Code, "%s: %s", target, rec.Body)
					if status == http.StatusOK {
						assert.JSONEq(t, `"/pets/{petId} 7"`, rec.Body.String())
					}
				}
			})
		}
	}
	for _, opts := range [][]ServerBuilderOption{{WithPathPrefix("v1")}, {WithPathPrefix("v1"), WithoutValidation()}} {
		_, err := build(t, parser.OASVersion320, opts...)
		require.ErrorContains(t, err, `path prefix "v1" must begin with a slash`)
	}
}

// A server made from an OAS 2.0 document serves its paths under the basePath.
func TestServer_ServesTheBasePathOfADocument(t *testing.T) {
	t.Parallel()

	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`
swagger: "2.0"
info: {title: T, version: "1"}
basePath: /v1/
paths:
  /pets:
    get: {operationId: listPets, responses: {"200": {description: ok}}}
`)))
	require.NoError(t, err)
	doc, ok := parsed.OAS2Document()
	require.True(t, ok)
	srv := FromBuilder(FromOAS2Document(doc))
	srv.Handle(http.MethodGet, "/pets", func(context.Context, *Request) Response { return JSON(http.StatusOK, "ok") })
	result, err := srv.BuildServer()
	require.NoError(t, err)

	assert.Equal(t, http.StatusOK, serve(result.Handler, http.MethodGet, "/v1/pets").Code)
	assert.Equal(t, http.StatusNotFound, serve(result.Handler, http.MethodGet, "/pets").Code)
}

// The Allow header describes the selected URL, with the same server precedence
// as route matching. Custom 405 handlers must see the scoped header too.
func TestServer_AllowUsesTheMatchedBasePath(t *testing.T) {
	t.Parallel()
	const spec = `
openapi: 3.0.3
info: {title: t, version: "1"}
servers:
  - {url: /root}
  - {url: /common}
  - url: /r/{v}
    variables: {v: {default: v1, enum: [v1, v2]}}
paths:
  /top:
    get: {responses: {"204": {description: ok}}}
    post: {responses: {"204": {description: ok}}}
  /pets/{id}:
    servers: [{url: /item}, {url: /common}]
    parameters:
      - {name: id, in: path, required: true, schema: {type: string}}
    get: {responses: {"204": {description: ok}}}
    post:
      servers:
        - {url: /write}
        - {url: /common}
        - url: /tenant/{v}
          variables: {v: {default: a, enum: [a, b]}}
      responses: {"204": {description: ok}}
    patch: {servers: [{url: /}], responses: {"204": {description: ok}}}
    head: {servers: [{url: relative}], responses: {"204": {description: ok}}}
`
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	require.NoError(t, err)
	doc, ok := parsed.OAS3Document()
	require.True(t, ok)
	type requestCase struct {
		method, url string
		status      int
		allow       string
	}
	tests := []struct {
		name     string
		options  []ServerBuilderOption
		requests []requestCase
	}{
		{"document", nil, []requestCase{
			{"DELETE", "/item/pets/7", 405, "GET"},
			{"DELETE", "/common/pets/7", 405, "GET, POST"},
			{"DELETE", "/write/pets/7", 405, "POST"},
			{"DELETE", "/tenant/a/pets/7", 405, "POST"},
			{"DELETE", "/tenant/b/pets/7", 405, "POST"},
			{"DELETE", "/pets/7", 405, "HEAD, PATCH"},
			{"DELETE", "/root/pets/7", 404, ""},
			{"DELETE", "/tenant/c/pets/7", 404, ""},
			{"DELETE", "/root/top", 405, "GET, POST"},
			{"DELETE", "/r/v2/top", 405, "GET, POST"},
			{"DELETE", "/top", 404, ""},
			{"GET", "/write/pets/7", 404, ""},
			{"POST", "/item/pets/7", 404, ""},
			{"GET", "/item/pets/7", 501, ""},
			{"get", "/item/pets/7", 405, "GET"},
		}},
		{"prefix", []ServerBuilderOption{WithPathPrefix("/edge/")}, []requestCase{
			{"DELETE", "/edge/pets/7", 405, "GET, HEAD, PATCH, POST"},
			{"DELETE", "/write/pets/7", 404, ""},
			{"GET", "/edge/pets/7", 501, ""},
		}},
		{"root prefix", []ServerBuilderOption{WithPathPrefix("")}, []requestCase{
			{"DELETE", "/pets/7", 405, "GET, HEAD, PATCH, POST"},
			{"DELETE", "/item/pets/7", 404, ""},
		}},
	}
	for _, validation := range []bool{true, false} {
		for _, test := range tests {
			t.Run(fmt.Sprintf("%s/validation=%v", test.name, validation), func(t *testing.T) {
				var allowSeen string
				seen := 0
				custom := WithMethodNotAllowedHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					allowSeen = w.Header().Get("Allow")
					seen++
					w.WriteHeader(http.StatusMethodNotAllowed)
				}))
				options := append(append([]ServerBuilderOption{}, test.options...), custom)
				if !validation {
					options = append(options, WithoutValidation())
				}
				result, err := FromBuilder(FromDocument(doc), options...).BuildServer()
				require.NoError(t, err)
				for _, tc := range test.requests {
					before := seen
					rec := serve(result.Handler, tc.method, tc.url)
					assert.Equal(t, tc.status, rec.Code, "%s %s", tc.method, tc.url)
					assert.Equal(t, tc.allow, rec.Header().Get("Allow"), "%s %s", tc.method, tc.url)
					if tc.status == http.StatusMethodNotAllowed {
						assert.Equal(t, before+1, seen)
						assert.Equal(t, tc.allow, allowSeen)
					} else {
						assert.Equal(t, before, seen)
					}
				}
			})
		}
	}
}

// When a URL names two templates under different bases, keep rejecting it
// rather than combining their methods in Allow. An explicit prefix settles it.
func TestServer_AllowDoesNotChangeAmbiguousBaseMatching(t *testing.T) {
	t.Parallel()
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: /}, {url: /v1}]
paths:
  /pets:
    servers: [{url: /v1}]
    get: {responses: {"204": {description: ok}}}
  /{version}/pets:
    servers: [{url: /}]
    parameters:
      - {name: version, in: path, required: true, schema: {type: string}}
    post: {responses: {"204": {description: ok}}}
`)))
	require.NoError(t, err)
	doc, ok := parsed.OAS3Document()
	require.True(t, ok)
	for _, tt := range []struct {
		options []ServerBuilderOption
		status  int
		allow   string
	}{
		{nil, 404, ""},
		{[]ServerBuilderOption{WithPathPrefix("/v1")}, 405, "GET"},
		{[]ServerBuilderOption{WithPathPrefix("")}, 405, "POST"},
	} {
		result, err := FromBuilder(FromDocument(doc), tt.options...).BuildServer()
		require.NoError(t, err)
		rec := serve(result.Handler, http.MethodDelete, "/v1/pets")
		assert.Equal(t, tt.status, rec.Code)
		assert.Equal(t, tt.allow, rec.Header().Get("Allow"))
	}
}

func TestServer_AllowForOAS2BasePath(t *testing.T) {
	t.Parallel()
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`
swagger: "2.0"
info: {title: t, version: "1"}
basePath: /v2
paths:
  /pets:
    get: {responses: {"204": {description: ok}}}
    post: {responses: {"204": {description: ok}}}
`)))
	require.NoError(t, err)
	doc, ok := parsed.OAS2Document()
	require.True(t, ok)
	result, err := FromBuilder(FromOAS2Document(doc)).BuildServer()
	require.NoError(t, err)
	rec := serve(result.Handler, http.MethodDelete, "/v2/pets")
	assert.Equal(t, http.StatusMethodNotAllowed, rec.Code)
	assert.Equal(t, "GET, POST", rec.Header().Get("Allow"))
	rec = serve(result.Handler, http.MethodDelete, "/pets")
	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.Empty(t, rec.Header().Get("Allow"))
}

func TestServer_AllowForCustomMethodsUnderDifferentServers(t *testing.T) {
	t.Parallel()
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`
openapi: 3.2.0
info: {title: t, version: "1"}
servers: [{url: /read}]
paths:
  /items:
    get: {responses: {"204": {description: ok}}}
    query: {responses: {"204": {description: ok}}}
    additionalOperations:
      PURGE:
        servers: [{url: /purge}]
        responses: {"204": {description: ok}}
      purge:
        servers: [{url: /write}]
        responses: {"204": {description: ok}}
`)))
	require.NoError(t, err)
	doc, ok := parsed.OAS3Document()
	require.True(t, ok)
	result, err := FromBuilder(FromDocument(doc)).BuildServer()
	require.NoError(t, err)
	for _, tt := range []struct{ path, allow string }{
		{"/read/items", "GET, QUERY"},
		{"/purge/items", "PURGE"},
		{"/write/items", "purge"},
	} {
		rec := serve(result.Handler, http.MethodDelete, tt.path)
		assert.Equal(t, http.StatusMethodNotAllowed, rec.Code)
		assert.Equal(t, tt.allow, rec.Header().Get("Allow"))
	}
	assert.Equal(t, http.StatusNotFound, serve(result.Handler, "PURGE", "/write/items").Code)
}
