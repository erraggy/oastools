package httpvalidator

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const pathReadingsSpec = `openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "https://h.exampleBASE"}]
paths:
  /files/{name}:
    delete:
      parameters:
        - {name: name, in: path, required: true, schema: {type: string, pattern: '^[a-z]+$'}}
        - {name: X-Confirm, in: header, required: true, schema: {type: string}}
      responses: {"204": {description: ok}}
  /files/{dir}/{name}:
    delete:
      parameters:
        - {name: dir, in: path, required: true, schema: {type: string}}
        - {name: name, in: path, required: true, schema: {type: string}}
      responses: {"204": {description: ok}}
  /books/{id}:
    get:
      parameters: [{name: id, in: path, required: true, schema: {type: integer}}]
      responses: {"200": {description: ok}}
  /books/settings:
    get: {responses: {"200": {description: ok}}}
  /only/{dir}/{name}:
    get:
      parameters:
        - {name: dir, in: path, required: true, schema: {type: string}}
        - {name: name, in: path, required: true, schema: {type: string}}
      responses: {"200": {description: ok}}
  /one/{name}:
    get:
      parameters: [{name: name, in: path, required: true, schema: {type: string}}]
      responses: {"200": {description: ok}}
  /tree/{dir}/{name}:
    get:
      parameters:
        - {name: dir, in: path, required: true, schema: {type: string}}
        - {name: name, in: path, required: true, schema: {type: string}}
      responses: {"200": {description: ok}}
    delete:
      parameters:
        - {name: dir, in: path, required: true, schema: {type: string}}
        - {name: name, in: path, required: true, schema: {type: string}}
      responses: {"204": {description: ok}}
  /tree/:
    get: {responses: {"200": {description: ok}}}
  /deep/:
    get: {responses: {"200": {description: ok}}}
  /deep/sub/:
    get: {responses: {"200": {description: ok}}}
  /deep/sub/{dir}/{name}:
    get:
      parameters:
        - {name: dir, in: path, required: true, schema: {type: string}}
        - {name: name, in: path, required: true, schema: {type: string}}
      responses: {"200": {description: ok}}
  /jobs/{name}:
    get:
      parameters: [{name: name, in: path, required: true, schema: {type: string}}]
      responses: {"200": {description: ok}}
  /jobs/{name}:stop:
    delete:
      parameters: [{name: name, in: path, required: true, schema: {type: string}}]
      responses: {"204": {description: ok}}
  /heads/{name}:
    get:
      parameters: [{name: name, in: path, required: true, schema: {type: string}}]
      responses: {"200": {description: ok}}
  /heads/{dir}/{name}:
    head:
      parameters:
        - {name: dir, in: path, required: true, schema: {type: string}}
        - {name: name, in: path, required: true, schema: {type: string}}
      responses: {"200": {description: ok}}
  /team/{id}/settings:
    get:
      parameters: [{name: id, in: path, required: true, schema: {type: string}}]
      responses: {"200": {description: ok}}
  /team/{id}/{part}:
    delete:
      parameters:
        - {name: id, in: path, required: true, schema: {type: string}}
        - {name: part, in: path, required: true, schema: {type: string}}
      responses: {"204": {description: ok}}
  /tags/a b:
    get: {responses: {"200": {description: ok}}}
  /tags/{tag}:
    get:
      parameters: [{name: tag, in: path, required: true, schema: {type: integer}}]
      responses: {"200": {description: ok}}
`

// pathReadingsValidator returns a validator for the document served under base.
func pathReadingsValidator(t *testing.T, base string) *Validator {
	t.Helper()
	spec := strings.Replace(pathReadingsSpec, "BASE", base, 1)
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	require.NoError(t, err)
	v, err := New(parsed)
	require.NoError(t, err)
	return v
}

func TestARequestPathReadTwoWaysIsRefused(t *testing.T) {
	tests := []struct {
		name, method, target string
		// wantPath is the template matched; empty where the request is refused.
		wantPath   string
		wantParams map[string]any
		wantError  string
	}{
		{
			name: "encoded slash between two templates", method: "DELETE", target: "/files/a%2Fb",
			wantError: `the path "/files/a%2Fb" matches /files/{dir}/{name} once decoded and /files/{name} when read another way`,
		},
		{
			name: "lowercase encoded slash", method: "DELETE", target: "/files/a%2fb",
			wantError: `the path "/files/a%2fb" matches /files/{dir}/{name} once decoded and /files/{name} when read another way`,
		},
		{
			name: "literal written encoded", method: "GET", target: "/books/%73ettings",
			wantError: `the path "/books/%73ettings" matches /books/settings once decoded and /books/{id} when read another way`,
		},
		{
			// As sent it matches no template, since "%66iles" is no literal here.
			// A router that decodes each segment runs /files/{name}.
			name: "encoded slash beside an encoded literal", method: "DELETE", target: "/%66iles/a%2Fb",
			wantError: `the path "/%66iles/a%2Fb" matches /files/{dir}/{name} once decoded and /files/{name} when read another way`,
		},
		{
			name: "encoded slash below a template ending in a slash", method: "GET", target: "/tree/a%2Fb",
			wantError: `the path "/tree/a%2Fb" matches /tree/{dir}/{name} once decoded and /tree/ when read another way`,
		},
		{
			name: "a template ending in a slash without the method", method: "DELETE", target: "/tree/a%2Fb",
			wantPath: "/tree/{dir}/{name}", wantParams: map[string]any{"dir": "a", "name": "b"},
		},
		{
			name: "no encoded slash below a template ending in a slash", method: "GET", target: "/tree/%61/b",
			wantPath: "/tree/{dir}/{name}", wantParams: map[string]any{"dir": "a", "name": "b"},
		},
		{
			name: "a literal written encoded below a template ending in a slash", method: "GET", target: "/deep/%73ub/a/b",
			wantPath: "/deep/sub/{dir}/{name}", wantParams: map[string]any{"dir": "a", "name": "b"},
		},
		{
			name: "the longest template ending in a slash", method: "GET", target: "/deep/sub/a%2Fb",
			wantError: `the path "/deep/sub/a%2Fb" matches /deep/sub/{dir}/{name} once decoded and /deep/sub/ when read another way`,
		},
		{
			name: "HEAD answered by a GET operation", method: "HEAD", target: "/heads/a%2Fb",
			wantError: `the path "/heads/a%2Fb" matches /heads/{dir}/{name} once decoded and /heads/{name} when read another way`,
		},
		{
			name: "the other template does not define the method", method: "DELETE", target: "/jobs/a%3Astop",
			wantPath: "/jobs/{name}:stop", wantParams: map[string]any{"name": "a"},
		},
		{
			name: "plain path", method: "DELETE", target: "/files/a/b",
			wantPath: "/files/{dir}/{name}", wantParams: map[string]any{"dir": "a", "name": "b"},
		},
		{
			name: "encoded slash with one template to match", method: "GET", target: "/only/a%2Fb",
			wantPath: "/only/{dir}/{name}", wantParams: map[string]any{"dir": "a", "name": "b"},
		},
		{
			name: "encoded slash with no template once decoded", method: "GET", target: "/one/a%2Fb",
			wantError: `no matching path found for "/one/a/b"`,
		},
		{
			name: "an encoding that changes no match", method: "GET", target: "/one/a%40b",
			wantPath: "/one/{name}", wantParams: map[string]any{"name": "a@b"},
		},
		{
			name: "an encoded percent sign is no encoded slash", method: "GET", target: "/one/a%252Fb%40",
			wantPath: "/one/{name}", wantParams: map[string]any{"name": "a%2Fb@"},
		},
		{
			name: "a literal that has to be encoded", method: "GET", target: "/tags/a%20b",
			wantPath: "/tags/a b", wantParams: map[string]any{},
		},
	}
	deployments := []struct {
		name, base string
		prefix     *string
		sent       string // in front of each target
	}{
		{name: "at the root"},
		{name: "under a base path", base: "/v1", sent: "/v1"},
		{name: "under a prefix set in its place", base: "/v1", prefix: new("/edge/"), sent: "/edge"},
	}
	for _, d := range deployments {
		for _, tt := range tests {
			t.Run(d.name+"/"+tt.name, func(t *testing.T) {
				v := pathReadingsValidator(t, d.base)
				options := []Option{WithParsed(v.parsed), WithSkipCookieValidation(true)}
				if d.prefix != nil {
					v.PathPrefix = d.prefix
					options = append(options, WithPathPrefix(*d.prefix))
				}
				req := httptest.NewRequest(tt.method, d.sent+tt.target, nil)
				// The path is the first text quoted.
				wantError := strings.Replace(tt.wantError, `"/`, `"`+d.sent+`/`, 1)
				where := " at the root"
				if d.sent != "" {
					where = " under " + d.sent
				}
				wantError = strings.Replace(wantError, " once decoded", where+" once decoded", 1)
				wantError = strings.Replace(wantError, " when read", where+" when read", 1)

				plain, err := v.ValidateRequest(req)
				require.NoError(t, err)
				withOptions, err := ValidateRequestWithOptions(req, options...)
				require.NoError(t, err)
				for _, result := range []*RequestValidationResult{plain, withOptions} {
					assert.Equal(t, tt.wantPath, result.MatchedPath)
					if wantError != "" {
						assert.False(t, result.Valid)
						require.Len(t, result.Errors, 1)
						assert.Equal(t, "request.path", result.Errors[0].Path)
						assert.Contains(t, result.Errors[0].Message, wantError)
						continue
					}
					assert.True(t, result.Valid, "%v", result.Errors)
					assert.Equal(t, tt.wantParams, result.PathParams)
				}

				status := map[string]int{"GET": 200, "HEAD": 200, "DELETE": 204}[tt.method]
				response, err := v.ValidateResponseData(req, status, http.Header{}, nil)
				require.NoError(t, err)
				assert.Equal(t, tt.wantPath, response.MatchedPath)
				assert.Equal(t, wantError == "", response.Valid, "%v", response.Errors)
			})
		}
	}
}

// The base path comes off each reading by itself, and a template counts only
// under a base path it is served at.
func TestAPathReadTwoWaysUnderSeveralBasePaths(t *testing.T) {
	const spec = `openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: /v1}, {url: /v2}]
paths:
  /a/{name}:
    get: {responses: {"200": {description: ok}}}
  /a/{dir}/{name}:
    get: {responses: {"200": {description: ok}}}
  /b/{name}:
    servers: [{url: /v2}]
    get: {responses: {"200": {description: ok}}}
  /b/{dir}/{name}:
    get: {responses: {"200": {description: ok}}}
  /v1/c/{name}:
    servers: [{url: /}]
    get: {responses: {"200": {description: ok}}}
  /c/{dir}/{name}:
    get: {responses: {"200": {description: ok}}}
  /{version}/d/{name}:
    servers: [{url: /v2}]
    get: {responses: {"200": {description: ok}}}
  /d/{dir}/{name}:
    get: {responses: {"200": {description: ok}}}
  /e/{name}:
    get: {responses: {"200": {description: ok}}}
  /v1/e/{name}:
    servers: [{url: /}]
    get: {responses: {"200": {description: ok}}}
  /v1/e/settings:
    servers: [{url: /v2}]
    get: {responses: {"200": {description: ok}}}
  /f/{name}:
    get: {responses: {"200": {description: ok}}}
    head: {servers: [{url: /v2}], responses: {"200": {description: ok}}}
  /f/{dir}/{name}:
    head: {responses: {"200": {description: ok}}}
  /g/{name}:
    servers: [{url: /v1}, {url: /v1/g}]
    get: {responses: {"200": {description: ok}}}
`
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	require.NoError(t, err)
	v, err := New(parsed)
	require.NoError(t, err)
	for request, wantPath := range map[string]string{
		"GET /v1/a/x%2Fy":   "",
		"GET /v2/a/x%2Fy":   "",
		"GET /%761/a/x%2Fy": "", // net/http decodes the base path too
		"GET /v1/b/x%2Fy":   "/b/{dir}/{name}",
		"GET /v2/b/x%2Fy":   "",
		"GET /v1/c/x%2Fy":   "", // the other path is served at the root
		"GET /v2/c/x%2Fy":   "/c/{dir}/{name}",
		"GET /v1/d/x%2Fy":   "/d/{dir}/{name}", // the other path is not under /v1
		// /e/{name} under /v1, and /v1/e/{name} at the root.
		"GET /v1/e/%73ettings": "",
		// net/http runs the GET operation, since HEAD is served under /v2 alone.
		"HEAD /v1/f/x%2Fy": "",
		// One template with the value "x", or "g/x" under /v1.
		"GET /v1/g/g%2Fx": "",
		"GET /v1/g/g/%78": "/g/{name}",
	} {
		method, target, _ := strings.Cut(request, " ")
		result, err := v.ValidateRequest(httptest.NewRequest(method, target, nil))
		require.NoError(t, err)
		assert.Equal(t, wantPath, result.MatchedPath, target)
		if wantPath == "" {
			require.Len(t, result.Errors, 1, target)
			assert.Regexp(t, "when read another way|names both", result.Errors[0].Message, target)
		}
	}
}

// Where the validator accepts a request and net/http's ServeMux runs an operation
// for it, the two are the same one.
func TestAnAcceptedRequestIsTheOneServeMuxRuns(t *testing.T) {
	const base = "/v1"
	v := pathReadingsValidator(t, base)
	var ran string
	mux := http.NewServeMux()
	for _, template := range []string{
		"DELETE /files/{name}", "DELETE /files/{dir}/{name}", "GET /books/{id}", "GET /books/settings",
		"GET /only/{dir}/{name}", "GET /one/{name}",
		"GET /tree/", "GET /tree/{dir}/{name}", "GET /heads/{name}", "HEAD /heads/{dir}/{name}",
		"GET /deep/", "GET /deep/sub/", "GET /deep/sub/{dir}/{name}",
	} {
		method, path, _ := strings.Cut(template, " ")
		mux.HandleFunc(method+" "+base+path, func(http.ResponseWriter, *http.Request) { ran = path })
	}
	accepted := 0
	for _, prefix := range []string{"/files/", "/%66iles/", "/books/", "/only/", "/one/", "/o%6Ee/", "/tree/", "/deep/", "/deep/sub/", "/heads/"} {
		for _, rest := range []string{
			"a", "a/b", "a%2Fb", "a%2fb", "a%2F", "%2Fa", "a%2Fb/c", "a%252Fb", "settings", "%73ettings", "set%2Ftings", "1", "%31", "a%40",
		} {
			for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodDelete} {
				req := httptest.NewRequest(method, base+prefix+rest, nil)
				req.Header.Set("X-Confirm", "yes")
				result, err := v.ValidateRequest(req)
				require.NoError(t, err)
				if !result.Valid {
					continue
				}
				accepted++
				ran = ""
				mux.ServeHTTP(httptest.NewRecorder(), req)
				if ran != "" {
					assert.Equal(t, ran, result.MatchedPath, "%s %s%s", method, prefix, rest)
				}
			}
		}
	}
	assert.Greater(t, accepted, 20)
}

// A path every reading takes the same way is refused for its method alone.
func TestAnEncodedPathWithoutTheMethodIsReportedAsThePlainOne(t *testing.T) {
	v := pathReadingsValidator(t, "")
	messages := map[string]string{}
	for _, target := range []string{"/team/a/settings", "/team/%61/settings"} {
		result, err := v.ValidateRequest(httptest.NewRequest(http.MethodPatch, target, nil))
		require.NoError(t, err)
		require.Len(t, result.Errors, 1)
		assert.Equal(t, "/team/{id}/settings", result.MatchedPath)
		messages[result.Errors[0].String()] = target
	}
	assert.Len(t, messages, 1, "%v", messages)
}

// A middleware may change Path and leave RawPath: the encoding then no longer
// belongs to the path, but chi still reads it.
func TestAStaleRawPathIsStillRead(t *testing.T) {
	v := pathReadingsValidator(t, "")
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.URL = &url.URL{Path: "/books/settings", RawPath: "/books/%37"}
	result, err := v.ValidateRequest(req)
	require.NoError(t, err)
	assert.False(t, result.Valid)

	req.URL = &url.URL{Path: "/books/settings", RawPath: "/v1/books/%73ettings"}
	result, err = v.ValidateRequest(req)
	require.NoError(t, err)
	assert.True(t, result.Valid, "%v", result.Errors)
}

// Of two templated paths that fit, one that lacks the method or is served
// elsewhere gives way, as it does in a router. A literal path does not.
func TestATemplatedPathWithoutTheOperationGivesWay(t *testing.T) {
	const ok = `{responses: {"200": {description: ok}}}`
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: /v1}]
paths:
  /books/{id}:
    parameters: [{name: id, in: path, required: true, schema: {type: integer}}]
    get: ` + ok + `
  /books/list:
    get: ` + ok + `
  /{entity}/settings:
    parameters: [{name: entity, in: path, required: true, schema: {type: string, maxLength: 5}}]
    post: ` + ok + `
  /cars/{id}:
    servers: [{url: /v2}]
    parameters: [{name: id, in: path, required: true, schema: {type: integer}}]
    get: ` + ok + `
    post: ` + ok + `
  /{entity}/list:
    parameters: [{name: entity, in: path, required: true, schema: {type: string}}]
    post: ` + ok + `
`)))
	require.NoError(t, err)
	v, err := New(parsed)
	require.NoError(t, err)
	prefix := "/v1"
	for _, pathPrefix := range []*string{nil, &prefix} {
		v.PathPrefix = pathPrefix
		for request, want := range map[string]string{
			"GET /v1/books/settings":    "/books/{id}",
			"POST /v1/books/settings":   "/{entity}/settings",
			"DELETE /v1/books/settings": "/books/{id}",
			"POST /v1/books/list":       "/books/list",
		} {
			method, target, _ := strings.Cut(request, " ")
			result, err := v.ValidateRequest(httptest.NewRequest(method, target, nil))
			require.NoError(t, err)
			assert.Equal(t, want, result.MatchedPath, request)
			assert.Equal(t, method == http.MethodPost && want == "/{entity}/settings", result.Valid, request)
			if result.Valid {
				assert.Equal(t, map[string]any{"entity": "books"}, result.PathParams)
			}
		}
	}
	v.PathPrefix = nil
	// No path has the method: the first that is served there answers.
	lacks, err := v.ValidateRequest(httptest.NewRequest(http.MethodDelete, "/v1/cars/list", nil))
	require.NoError(t, err)
	assert.Equal(t, "/{entity}/list", lacks.MatchedPath)
	require.Len(t, lacks.Errors, 1)
	assert.Contains(t, lacks.Errors[0].Message, "not allowed")

	result, err := v.ValidateRequest(httptest.NewRequest(http.MethodPost, "/v1/cars/settings", nil))
	require.NoError(t, err)
	assert.Equal(t, "/{entity}/settings", result.MatchedPath, "/cars/{id} is served under /v2")
	assert.True(t, result.Valid)
}

// chi ends the parameter of "{name}.json" at the first ".", and tries
// "{a}.json" and "{a}-{b}" in the order they were added.
func TestAPathThatRoutersSplitDifferentlyIsRefused(t *testing.T) {
	const ok = `{responses: {"200": {description: ok}}}`
	const doc = `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: /v1}]
paths:
  /files/{name}.json: {get: ` + ok + `, delete: ` + ok + `}
  /h/x/{name}.json: {get: ` + ok + `, head: ` + ok + `}
  /h/x/{name}: {get: ` + ok + `}
  /files/{name}: {get: ` + ok + `}
  /only/{name}.json: {get: ` + ok + `}
  /jobs/{id}:stop: {get: ` + ok + `}
  /jobs/{id}: {get: ` + ok + `}
  /pairs/{a}.json: {get: ` + ok + `}
  /pairs/{a}-{b}: {get: ` + ok + `}
  /apart/{name}.json: {get: ` + ok + `}
  /apart/{name}: {servers: [{url: /v2}], get: ` + ok + `}
  /{any}/{name}: {head: ` + ok + `}
  /files/{name}/x: {get: ` + ok + `}
`
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(doc)))
	require.NoError(t, err)
	v, err := New(parsed)
	require.NoError(t, err)
	for request, want := range map[string]string{
		"GET /v1/files/a.json":   "/files/{name}.json",
		"GET /v1/files/a.txt":    "/files/{name}",
		"GET /v1/files/a.b.json": "",
		// As sent, its first "." is the one before "json".
		"GET /v1/files/a%2Eb.json":  "/files/{name}.json",
		"GET /v1/files/a.b.json/x":  "/files/{name}/x",
		"DELETE /v1/files/a.b.json": "/files/{name}.json", // no other path has it
		"HEAD /v1/h/x/a.b.json":     "/h/x/{name}.json",   // chi answers HEAD with no GET operation
		"HEAD /v1/files/a.b.json":   "/{any}/{name}",      // the only path with a HEAD that fits
		"GET /v1/h/x/a.b.json":      "",
		"GET /v1/only/a.b.json":     "/only/{name}.json",
		"GET /v1/jobs/7:stop":       "/jobs/{id}:stop",
		"GET /v1/jobs/a:b:stop":     "",
		"GET /v1/jobs/:stop":        "", // chi takes an empty id
		"GET /v1/pairs/a-b.json":    "",
		"GET /v1/pairs/a.json":      "/pairs/{a}.json",
		"GET /v1/apart/a.b.json":    "/apart/{name}.json",
	} {
		method, target, _ := strings.Cut(request, " ")
		result, err := v.ValidateRequest(httptest.NewRequest(method, target, nil))
		require.NoError(t, err)
		assert.Equal(t, want, result.MatchedPath, request)
		assert.Equal(t, want != "", result.Valid, request)
	}

	result, err := v.ValidateRequest(httptest.NewRequest(http.MethodGet, "/v1/files/a.b.json", nil))
	require.NoError(t, err)
	require.Len(t, result.Errors, 1)
	assert.Equal(t, "request.path", result.Errors[0].Path)
	assert.Equal(t, `the path "/v1/files/a.b.json" fits /files/{name}.json under /v1 and /files/{name} under /v1, and which of the two runs depends on the router, so which operation it asks for is unclear`, result.Errors[0].Message)

	// A prefix takes the place of every base path.
	prefix := "/edge"
	v.PathPrefix = &prefix
	for target, valid := range map[string]bool{"/edge/files/a.json": true, "/edge/files/a.b.json": false, "/edge/apart/a.b.json": false} {
		result, err = v.ValidateRequest(httptest.NewRequest(http.MethodGet, target, nil))
		require.NoError(t, err)
		assert.Equal(t, valid, result.Valid, target)
	}
}

// A literal path that lacks the method hides a templated one that has it, and a
// router runs the templated one, so it counts beside the path another base path
// names.
func TestAPathHiddenByOneThatLacksTheMethod(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: /v1}]
paths:
  /v1/c:
    post: {servers: [{url: /}], responses: {"200": {description: ok}}}
  /{x}/{y}:
    servers: [{url: /}]
    get: {responses: {"200": {description: ok}}}
  /{z}:
    get: {responses: {"200": {description: ok}}}
`)))
	require.NoError(t, err)
	v, err := New(parsed)
	require.NoError(t, err)
	result, err := v.ValidateRequest(httptest.NewRequest(http.MethodGet, "/v1/c", nil))
	require.NoError(t, err)
	require.Len(t, result.Errors, 1)
	assert.Contains(t, result.Errors[0].Message, "names both /{z} under /v1 and /{x}/{y} at the root")
}

// The path under another base path may be the one a router runs.
func TestAPathSplitDifferentlyUnderAnotherBasePath(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: /v1}]
paths:
  /{name}:
    get: {responses: {"200": {description: ok}}}
  /v1/{name}:stop:
    servers: [{url: /}]
    get: {responses: {"200": {description: ok}}}
  /v1{beta}/b:
    servers: [{url: /}]
    get: {responses: {"200": {description: ok}}}
`)))
	require.NoError(t, err)
	v, err := New(parsed)
	require.NoError(t, err)
	for target, valid := range map[string]bool{
		"/v1/a":     true,
		"/v1/b":     true, // the "/" of /v1/{name} comes before {beta}
		"/v1/:stop": false,
	} {
		result, err := v.ValidateRequest(httptest.NewRequest(http.MethodGet, target, nil))
		require.NoError(t, err)
		assert.Equal(t, valid, result.Valid, target)
	}
}

// What a path item $ref that was not resolved holds is not known, so no path
// behind it is taken for the one meant.
func TestAPathBehindAnUnresolvedRefIsNotMeant(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /books/{id}:
    $ref: '#/components/pathItems/Book'
  /{entity}/settings:
    get: {responses: {"200": {description: ok}}}
components:
  pathItems:
    Book:
      get: {responses: {"200": {description: ok}}}
`)))
	require.NoError(t, err)
	require.NotEmpty(t, parsed.Document.(*parser.OAS3Document).Paths["/books/{id}"].Ref, "not resolved")
	v, err := New(parsed)
	require.NoError(t, err)
	result, err := v.ValidateRequest(httptest.NewRequest(http.MethodGet, "/books/settings", nil))
	require.NoError(t, err)
	assert.Equal(t, "/books/{id}", result.MatchedPath)
	assert.False(t, result.Valid)
}

// chi ends a parameter at the first byte that fits what follows it, and the
// validator at the last, so one path can be read with two sets of values.
func TestValuesThatRoutersSplitDifferentlyAreRefused(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`
swagger: "2.0"
info: {title: t, version: "1"}
basePath: /a{b
paths:
  /p/{a}-{b}:
    get:
      parameters:
        - {name: a, in: path, required: true, type: string, minLength: 3}
        - {name: b, in: path, required: true, type: string, maxLength: 1}
      responses: {"200": {description: ok}}
  /r/{a}2{b}:
    get:
      parameters:
        - {name: a, in: path, required: true, type: string}
        - {name: b, in: path, required: true, type: string}
      responses: {"200": {description: ok}}
  /q/{a}{b}:
    get:
      parameters:
        - {name: a, in: path, required: true, type: string}
        - {name: b, in: path, required: true, type: string}
      responses: {"200": {description: ok}}
  /f/{n}.json:
    get:
      parameters: [{name: n, in: path, required: true, type: string}]
      responses: {"200": {description: ok}}
  /f/{n}:
    get:
      parameters: [{name: n, in: path, required: true, type: string}]
      responses: {"200": {description: ok}}
`)))
	require.NoError(t, err)
	v, err := New(parsed)
	require.NoError(t, err)
	for target, valid := range map[string]bool{
		"/a%7Bb/p/xyz-w":     true,
		"/a%7Bb/p/x-y-z":     false,
		"/a%7Bb/p/x%2Dy-z":   true, // as sent, only one "-" ends a value
		"/a%7Bb/p/x%2Dy-z-w": false,
		"/a%7Bb/q/xyz":       false, // chi reads an empty a
		"/%61%7Bb/p/xyz-w":   false, // the base path is spelled in a way of its own
		"/a%7Bb/p/x%2541-y":  true,  // sent in the usual encoding, so "%41" is the value's text
		"/a%7Bb/r/x%2D2y":    false, // chi cuts at the 2 of "%2D"
		// A base path is not read as a template.
		"/a%7Bb/f/a.json":   true,
		"/a%7Bb/f/a.b.json": false,
	} {
		result, err := v.ValidateRequest(httptest.NewRequest(http.MethodGet, target, nil))
		require.NoError(t, err)
		assert.Equal(t, valid, result.Valid, "%s %v", target, result.Errors)
		if !valid {
			require.Len(t, result.Errors, 1, target)
			assert.Equal(t, "request.path", result.Errors[0].Path)
		}
	}
	result, err := v.ValidateRequest(httptest.NewRequest(http.MethodGet, "/a%7Bb/p/x-y-z", nil))
	require.NoError(t, err)
	assert.Equal(t, `the path "/a%7Bb/p/x-y-z" fits /p/{a}-{b} under /a{b with more than one set of values, and which is read depends on the router, so what it asks for is unclear`, result.Errors[0].Message)
}

// chi takes an empty value for a parameter that has text behind it, so it runs
// "/v1/{x}/b" for a path that only a template with an empty segment fits here.
func TestAnEmptySegmentThatRoutersReadDifferentlyIsRefused(t *testing.T) {
	const ok = `{responses: {"200": {description: ok}}}`
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /v1/{x}/b: {get: ` + ok + `}
  /{v}//{y}: {get: ` + ok + `, post: ` + ok + `}
`)))
	require.NoError(t, err)
	v, err := New(parsed)
	require.NoError(t, err)
	for request, valid := range map[string]bool{"GET /v1//b": false, "POST /v1//b": true, "GET /v2//b": true, "GET /v1/a/b": true} {
		method, target, _ := strings.Cut(request, " ")
		result, err := v.ValidateRequest(httptest.NewRequest(method, target, nil))
		require.NoError(t, err)
		assert.Equal(t, valid, result.Valid, request)
	}
}

// chi is given a base path as the document's text and reads RawPath when it is
// set, so there it does not run a route under a base path that the request
// spells percent-encoded, and another route that fits the path as it was sent is
// the one it runs.
func TestARouteUnderABasePathSentEncodedIsNotTheFirstTried(t *testing.T) {
	const ok = `{responses: {"200": {description: ok}}}`
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /{z}/{w}: {servers: [{url: "https://h/a%20b"}], get: ` + ok + `}
  /{q}/{r}/{x}.json: {servers: [{url: /}], get: ` + ok + `}
  /{z}/{w}.txt: {servers: [{url: "https://h/a%20b"}], get: ` + ok + `}
`)))
	require.NoError(t, err)
	v, err := New(parsed)
	require.NoError(t, err)
	for target, want := range map[string]string{
		"/a%20b/%41/.json": "",
		"/a%20b/%41/b":     "/{z}/{w}",
		"/a%20b/A/b.txt":   "/{z}/{w}.txt",
	} {
		result, err := v.ValidateRequest(httptest.NewRequest(http.MethodGet, target, nil))
		require.NoError(t, err)
		assert.Equal(t, want, result.MatchedPath, target)
		assert.Equal(t, want != "", result.Valid, target)
	}
}

// A method the path lacks is not allowed, for HEAD as for any other, where the
// path's GET is served under a base path of its own.
func TestHeadOnAPathServedForGetAlone(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: /v9}]
paths:
  /p/{x}:
    get: {servers: [{url: /}], responses: {"200": {description: ok}}}
`)))
	require.NoError(t, err)
	v, err := New(parsed)
	require.NoError(t, err)
	for _, method := range []string{http.MethodHead, http.MethodPost} {
		result, err := v.ValidateRequest(httptest.NewRequest(method, "/p/q", nil))
		require.NoError(t, err)
		assert.Equal(t, "/p/{x}", result.MatchedPath, method)
		require.Len(t, result.Errors, 1, method)
		assert.Contains(t, result.Errors[0].Message, "not allowed", method)
	}
}

// Every way to the operation of a request asks the same questions.
func TestEachEntryPointRefusesWhatRoutersSplitDifferently(t *testing.T) {
	const ok = `{responses: {"200": {description: ok}}}`
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /files/{name}.json: {get: ` + ok + `}
  /files/{name}: {get: ` + ok + `}
  /p/{a}-{b}: {get: ` + ok + `}
`)))
	require.NoError(t, err)
	v, err := New(parsed)
	require.NoError(t, err)
	for target, want := range map[string]string{
		"/files/a.json":   "",
		"/files/a.b.json": "which of the two runs depends on the router",
		"/p/x-y":          "",
		"/p/x-y-z":        "more than one set of values",
	} {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		plain, err := v.ValidateRequest(req)
		require.NoError(t, err)
		withOptions, err := ValidateRequestWithOptions(req, WithParsed(parsed))
		require.NoError(t, err)
		withSkips, err := ValidateRequestWithOptions(req, WithParsed(parsed), WithSkipCookieValidation(true))
		require.NoError(t, err)
		response, err := v.ValidateResponseData(req, 200, http.Header{}, nil)
		require.NoError(t, err)
		responseWithOptions, err := ValidateResponseDataWithOptions(req, 200, http.Header{}, nil, WithParsed(parsed))
		require.NoError(t, err)
		for name, errs := range map[string][]ValidationError{
			"request": plain.Errors, "request with options": withOptions.Errors, "request with skips": withSkips.Errors,
			"response": response.Errors, "response with options": responseWithOptions.Errors,
		} {
			if want == "" {
				assert.Empty(t, errs, "%s %s", name, target)
				continue
			}
			require.Len(t, errs, 1, "%s %s", name, target)
			assert.Equal(t, "request.path", errs[0].Path, "%s %s", name, target)
			assert.Contains(t, errs[0].Message, want, "%s %s", name, target)
		}
	}
}
