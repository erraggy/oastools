package generator

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/internal/stringutil"
	"github.com/erraggy/oastools/oaserrors"
	"github.com/erraggy/oastools/parser"
)

const basePathSpec2 = `
swagger: "2.0"
info: {title: T, version: "1"}
host: api.example.com
basePath: /v1
paths:
  /pets/{id}:
    get:
      operationId: getPet
      parameters:
        - {name: id, in: path, required: true, type: integer}
      responses: {"204": {description: ok}}
`

const basePathSpec3 = `
openapi: 3.0.3
info: {title: T, version: "1"}
servers:
  - url: https://api.example.com/{version}
    variables: {version: {default: v1, enum: [v1, v2]}}
paths:
  /pets/{id}:
    get:
      operationId: getPet
      parameters:
        - {name: id, in: path, required: true, schema: {type: integer}}
      responses: {"204": {description: ok}}
  /own:
    post:
      operationId: own
      servers: [{url: /write}]
      responses: {"204": {description: ok}}
    get:
      operationId: read
      responses: {"204": {description: ok}}
  /v1/own:
    servers: [{url: /}]
    get:
      operationId: readOld
      responses: {"204": {description: ok}}
`

const basePathServer2 = `
type server struct{ UnimplementedServer }

func (server) GetPet(context.Context, *GetPetRequest) (*http.Response, error) { return nil, nil }
`

const basePathServer3 = basePathServer2 + `
func (server) Own(context.Context, *OwnRequest) (*http.Response, error) { return nil, nil }
func (server) ReadOld(context.Context, *ReadOldRequest) (*http.Response, error) { return nil, nil }
func (server) Read(context.Context, *ReadRequest) (*http.Response, error) { return nil, nil }
`

const basePathImports = `package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/erraggy/oastools/parser"
`

// The handler, the middleware and the binder all read a request alike.
const basePathTests = `
func check(t *testing.T, h http.Handler, want map[string]int) {
	t.Helper()
	for request, status := range want {
		method, target, _ := strings.Cut(request, " ")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(method, target, nil))
		assert.Equal(t, status, w.Code, "%s: %s", request, w.Body)
	}
}

func document(t *testing.T) *parser.ParseResult {
	t.Helper()
	parsed, err := parser.ParseWithOptions(parser.WithFilePath("spec.yaml"))
	require.NoError(t, err)
	return parsed
}

func validation(t *testing.T, prefix *string) func(http.Handler) http.Handler {
	t.Helper()
	cfg := DefaultValidationConfig()
	cfg.PathPrefix = prefix
	mw, err := ValidationMiddlewareWithConfig(document(t), cfg)
	require.NoError(t, err)
	return mw
}

func TestBinder(t *testing.T) {
	binder, err := NewRequestBinder(document(t))
	require.NoError(t, err)
	req, bindErr := binder.BindGetPetRequest(httptest.NewRequest("GET", "/v1/pets/7", nil))
	require.Nil(t, bindErr)
	assert.EqualValues(t, 7, req.Id)
	_, bindErr = binder.BindGetPetRequest(httptest.NewRequest("GET", "/pets/7", nil))
	require.NotNil(t, bindErr)
}
`

const basePathStdlibTests = `	"strings"
)

func router(t *testing.T, opts ...RouterOption) http.Handler {
	t.Helper()
	r, err := NewServerRouter(server{}, document(t), opts...)
	require.NoError(t, err)
	return r
}

func TestRouter(t *testing.T) {
	check(t, router(t), documented)
	none := ""
	stripped := router(t, WithPathPrefix(none))
	check(t, stripped, atTheRoot)
	check(t, http.StripPrefix("/v1", router(t, WithPathPrefix(none), WithMiddleware(validation(t, &none)))), map[string]int{"GET /v1/pets/7": 200, "GET /pets/7": 404})

	_, err := NewServerRouter(server{}, document(t), WithPathPrefix("v1"))
	require.ErrorContains(t, err, "must begin with a slash")
}

func TestRouterWithValidation(t *testing.T) {
	h := router(t, WithMiddleware(validation(t, nil)))
	check(t, h, map[string]int{"GET /v1/pets/7": 200, "GET /pets/7": 400})
}
`

const basePathChiTests = `	"strings"

	"github.com/go-chi/chi/v5"
)

func TestRouter(t *testing.T) {
	check(t, NewChiRouter(server{}), documented)
	check(t, NewChiRouterAt(server{}, ""), atTheRoot)
	check(t, NewChiRouterAt(server{}, "/edge/"), map[string]int{"GET /edge/pets/7": 200, "GET /v1/pets/7": 404})

	// A parent router routes by what is left of the path and leaves the URL as
	// it is, so the middleware reads the document's own base path.
	parent := chi.NewRouter()
	parent.Mount("/v1", NewChiRouterAt(server{}, "", WithMiddleware(validation(t, nil))))
	check(t, parent, map[string]int{"GET /v1/pets/7": 200, "GET /pets/7": 404})

	// The mount serves an operation with servers of its own under "/v1" too,
	// which the middleware is told.
	at := "/v1"
	parent = chi.NewRouter()
	parent.Mount("/v1", NewChiRouterAt(server{}, "", WithMiddleware(validation(t, &at))))
	check(t, parent, underTheMount)
}
`

// A generated server serves each path where the document says it is, and
// nowhere else.
func TestGeneratedServersServeTheBasePath(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping generated module check in short mode")
	}
	const atTheRoot2 = `"GET /pets/7": 200, "GET /v1/pets/7": 404`
	const documented2 = `"GET /v1/pets/7": 200, "GET /v1/pets/x": 400, "GET /pets/7": 404`
	const underTheMount2 = `"GET /v1/pets/7": 200, "GET /v1/pets/x": 400`
	documents := map[string]struct{ spec, server, documented, atTheRoot, underTheMount string }{
		"2.0": {basePathSpec2, basePathServer2, documented2, atTheRoot2, underTheMount2},
		"3.0": {
			basePathSpec3, basePathServer3,
			documented2 + `, "GET /v2/pets/7": 200, "GET /v3/pets/7": 404, "POST /write/own": 200, "POST /v1/own": 405, "POST /v2/own": notServed, "GET /v2/own": 200, "GET /write/own": notServed, "DELETE /write/own": 405` +
				// Both /own and /v1/own are served at /v1/own.
				`, "GET /v1/own": 404`,
			atTheRoot2 + `, "POST /own": 200, "GET /own": 200, "GET /v1/own": 200`,
			underTheMount2 + `, "POST /v1/own": 200, "GET /v1/own": 200`,
		},
	}
	for version, doc := range documents {
		for framework, tests := range map[string]string{"stdlib": basePathStdlibTests, "chi": basePathChiTests} {
			t.Run(version+" "+framework, func(t *testing.T) {
				t.Parallel()
				result := generateFromSpec(t, doc.spec, WithTypes(true), WithServer(true), WithServerRouter(framework), WithServerMiddleware(true), WithServerBinder(true))
				dir := writeServerModule(t, result)
				notServed := "404"
				if framework == "chi" {
					goInModule(t, dir, "mod", "edit", "-require="+chiPathModule)
					notServed = "405" // chi has the path, for the other method
				}
				test := basePathImports + tests + doc.server + basePathTests +
					"\nconst notServed = " + notServed +
					"\nvar documented = map[string]int{" + doc.documented + "}\nvar atTheRoot = map[string]int{" + doc.atTheRoot +
					"}\nvar underTheMount = map[string]int{" + doc.underTheMount + "}\n"
				require.NoError(t, os.WriteFile(filepath.Join(dir, "base_path_test.go"), []byte(test), 0o600))
				require.NoError(t, os.WriteFile(filepath.Join(dir, "spec.yaml"), []byte(doc.spec), 0o600))
				goInModule(t, dir, "test", "./...")
			})
		}
	}
}

// Chi reads some characters in a route as its own syntax.
func TestChiRouterReportsABasePathItCannotHold(t *testing.T) {
	const spec = `
openapi: 3.0.3
info: {title: T, version: "1"}
servers: [{url: /v1}, {url: "/a*b"}, {url: "/%7Bx%7D"}]
paths:
  /pets:
    servers: [{url: "/c*"}]
    get:
      operationId: listPets
      responses: {"204": {description: ok}}
`
	result := generateFromSpec(t, spec, WithServer(true), WithServerRouter("chi"))
	var messages []string
	for _, issue := range result.Issues {
		if issue.Path == "server_router.go" {
			messages = append(messages, issue.Message)
		}
	}
	const why = " is not served: a chi route cannot hold the characters {, } and *"
	assert.ElementsMatch(t, []string{
		"base path /a*b of the document" + why,
		"base path /{x} of the document" + why,
		"base path /c* of ListPets" + why,
	}, messages)
	assert.NotContains(t, goFiles(result)["server_router.go"], "documentPrefixes", "no operation is served there")
}

// Chi keeps one handler for a method and a route, so two operations that come to
// one route are reported, and neither is served there.
func TestChiRouterReportsTwoOperationsOfOneRoute(t *testing.T) {
	const spec = `
openapi: 3.0.3
info: {title: T, version: "1"}
servers: [{url: /v1}, {url: /v2}]
paths:
  /pets:
    get: {operationId: listPets, responses: {"204": {description: ok}}}
    post: {operationId: addPet, responses: {"204": {description: ok}}}
  /v1/pets:
    servers: [{url: ""}]
    get: {operationId: listOldPets, responses: {"204": {description: ok}}}
  /{id}/x:
    servers: [{url: /a}]
    get: {operationId: getX, responses: {"204": {description: ok}}}
  /{other}/x:
    servers: [{url: /a}]
    get: {operationId: getOtherX, responses: {"204": {description: ok}}}
  /a/{name}/x:
    servers: [{url: /}]
    get: {operationId: getAX, responses: {"204": {description: ok}}}
    put: {operationId: putAX, responses: {"204": {description: ok}}}
`
	const why = ", and a chi router keeps one handler for a route: NewChiRouter answers it with not found"
	for range 20 {
		result := generateFromSpec(t, spec, WithServer(true), WithServerRouter("chi"))
		var messages []string
		for _, issue := range result.Issues {
			if issue.Path == "server_router.go" {
				messages = append(messages, issue.Message)
			}
		}
		require.Equal(t, []string{
			"GET /a/{name}/x is the route of GetAX, GetX and 1 more" + why,
			"GET /v1/pets is the route of ListPets and ListOldPets" + why,
		}, messages)
		router := goFiles(result)["server_router.go"]
		assert.Regexp(t, `prefixes\(\[\]string{"/v2"}\) {\s+r\.Get\(prefix\+"/pets"`, router)
		assert.Regexp(t, `documentPrefixes {\s+r\.Post\(prefix\+"/pets"`, router)
		assert.Regexp(t, `prefixes\(\[\]string{}\) {\s+r\.Get\(prefix\+"/v1/pets"`, router)
		assert.Regexp(t, `prefixes\(\[\]string{}\) {\s+r\.Get\(prefix\+"/{id}/x"`, router)
		assert.Regexp(t, `prefixes\(\[\]string{}\) {\s+r\.Get\(prefix\+"/a/{name}/x"`, router)
		assert.Regexp(t, `prefixes\(\[\]string{""}\) {\s+r\.Put\(prefix\+"/a/{name}/x"`, router)
		assert.Contains(t, router, `r.Method("GET", "/a/{name}/x", http.HandlerFunc(notFound))`)
		assert.Contains(t, router, `r.Method("GET", "/v1/pets", http.HandlerFunc(notFound))`)
		assert.Equal(t, 2, strings.Count(router, "http.HandlerFunc(notFound)"))
	}

	// With no operation left under the document's servers, their list would be
	// a variable nothing uses.
	const none = `
openapi: 3.0.3
info: {title: T, version: "1"}
servers: [{url: /v1}]
paths:
  /pets:
    get: {operationId: listPets, responses: {"204": {description: ok}}}
  /v1/pets:
    servers: [{url: ""}]
    get: {operationId: listOldPets, responses: {"204": {description: ok}}}
`
	router := goFiles(generateFromSpec(t, none, WithServer(true), WithServerRouter("chi")))["server_router.go"]
	assert.NotContains(t, router, "documentPrefixes")
	assert.Contains(t, router, "NewChiRouterAt")

	// Two paths that differ in a parameter's name are one route under any
	// prefix, which is the document's fault and not a base path's.
	const alike = `
openapi: 3.0.3
info: {title: T, version: "1"}
servers: [{url: /v1}]
paths:
  /{a}/x:
    get: {operationId: getA, responses: {"204": {description: ok}}}
  /{b}/x:
    get: {operationId: getB, responses: {"204": {description: ok}}}
  /r/{a}:go:
    get: {operationId: goA, responses: {"204": {description: ok}}}
  /v1/r/{b}:go:
    servers: [{url: /}]
    get: {operationId: goB, responses: {"204": {description: ok}}}
`
	result := generateFromSpec(t, alike, WithServer(true), WithServerRouter("chi"))
	var shared []string
	for _, issue := range result.Issues {
		if strings.Contains(issue.Message, "is the route of") {
			shared = append(shared, issue.Message)
		}
	}
	assert.Equal(t, []string{"GET /v1/r/{a}:go is the route of GoA and GoB" + why}, shared)
}

// Every operation has a route for each server of the document, and all of them
// are compared.
func TestRoutesOfManyServersAreLimited(t *testing.T) {
	document := func(servers int, path string) string {
		var b strings.Builder
		b.WriteString("openapi: 3.0.3\ninfo: {title: T, version: '1'}\nservers:\n")
		if servers < 0 {
			servers = -servers
			b.WriteString("  - {url: /server-number-0/below}\n")
		}
		for i := range servers {
			fmt.Fprintf(&b, "  - {url: /server-number-%d}\n", i)
		}
		b.WriteString("paths:\n")
		for i := range 300 {
			fmt.Fprintf(&b, "  "+path+": {get: {responses: {'204': {description: ok}}}}\n", i)
		}
		return b.String()
	}
	run := func(servers int, path string) (allocated uint64, err error) {
		parsed := parseLenient(t, document(servers, path))
		allocated = allocatedBy(func() {
			_, err = GenerateWithOptions(WithParsed(parsed), WithServer(true), WithServerRouter("chi"), WithMaxOutputBytes(4<<20))
		})
		return allocated, err
	}
	// Paths that differ in a parameter's name come to one route for each server.
	for _, path := range []string{"/p%d", "/{p%d}"} {
		ordinary, err := run(1, path)
		require.NoError(t, err)
		// No route of one server can be a route of another.
		allocated, err := run(4000, path)
		require.NoError(t, err)
		assert.Less(t, allocated, ordinary+(24<<20), "%s: %d MB, and %d MB with one server", path, allocated>>20, ordinary>>20)
		// One server's path begins with another's, so the routes are compared.
		allocated, err = run(-4000, path)
		require.ErrorIs(t, err, oaserrors.ErrResourceLimit)
		assert.Less(t, allocated, ordinary+(24<<20), "%s: %d MB, and %d MB with one server", path, allocated>>20, ordinary>>20)
	}
}

// A base path is the document's text, and is written as a Go string.
func TestChiRouterQuotesABasePath(t *testing.T) {
	const spec = `
openapi: 3.0.3
info: {title: T, version: "1"}
servers: [{url: "/%22%0A%60)"}]
paths:
  /pets:
    get: {operationId: listPets, responses: {"204": {description: ok}}}
    post:
      operationId: addPet
      servers: [{url: "/%22%0A%5C"}]
      responses: {"204": {description: ok}}
`
	router := goFiles(generateFromSpec(t, spec, WithServer(true), WithServerRouter("chi")))["server_router.go"]
	assert.Contains(t, router, `prefixes([]string{"/\"\n`+"`"+`)"})`)
	assert.Contains(t, router, `prefixes([]string{"/\"\n\\"})`)
}

// The servers of a path item apply to the path whose $ref names it.
func TestChiRouterFollowsThePathItemRefForServers(t *testing.T) {
	const spec = `
openapi: 3.1.0
info: {title: T, version: "1"}
servers: [{url: /v1}]
paths:
  /pets: {$ref: "#/components/pathItems/Pets"}
  /cats: {$ref: "#/components/pathItems/Pets", servers: [{url: /beside}]}
components:
  pathItems:
    Pets:
      servers: [{url: /item}]
      get: {operationId: listPets, responses: {"204": {description: ok}}}
`
	result := generateFromSpec(t, spec, WithServer(true), WithServerRouter("chi"))
	router := goFiles(result)["server_router.go"]
	assert.Regexp(t, `prefixes\(\[\]string{"/item"}\) {\s+r\.Get\(prefix\+"/pets"`, router)
	assert.Regexp(t, `prefixes\(\[\]string{"/beside"}\) {\s+r\.Get\(prefix\+"/cats"`, router)
	var messages []string
	for _, issue := range result.Issues {
		if issue.Path == "paths./cats" {
			messages = append(messages, issue.Message)
		}
	}
	assert.Contains(t, messages, `servers is written both beside a path item $ref and in the path item "#/components/pathItems/Pets" names: the one beside the $ref is used`)
}

// Many paths can name one path item, whose servers a chi route is written for at
// each of them.
func TestServersOfAPathItemNamedManyTimesAreLimited(t *testing.T) {
	document := func(servers int) string {
		var b strings.Builder
		b.WriteString("openapi: 3.1.0\ninfo: {title: T, version: '1'}\ncomponents:\n  pathItems:\n    P:\n      get: {responses: {'204': {description: ok}}}\n      servers:\n")
		for i := range servers {
			fmt.Fprintf(&b, "      - {url: /server-number-%05d}\n", i)
		}
		b.WriteString("paths:\n")
		for i := range 300 {
			fmt.Fprintf(&b, "  /p%d: {$ref: '#/components/pathItems/P'}\n", i)
		}
		return b.String()
	}
	run := func(router string, servers int) (allocated uint64, err error) {
		parsed := parseLenient(t, document(servers))
		allocated = allocatedBy(func() {
			_, err = GenerateWithOptions(WithParsed(parsed), WithServer(true), WithServerRouter(router), WithMaxOutputBytes(4<<20))
		})
		return allocated, err
	}
	for _, router := range []string{"stdlib", "chi"} {
		ordinary, err := run(router, 1)
		require.NoError(t, err)
		allocated, err := run(router, 4000)
		if router == "chi" {
			require.ErrorIs(t, err, oaserrors.ErrResourceLimit)
		} else {
			require.NoError(t, err)
		}
		assert.Less(t, allocated, ordinary+(8<<20), "%s: %d MB, and %d MB with one server", router, allocated>>20, ordinary>>20)
	}
}

// Chi reads "*" and the text after a ":" in a parameter as its own syntax, and
// has no way to write either as text, so a path that holds one is refused:
// left out, its requests would run whatever other route fits them.
func TestChiRouterRefusesAPathItReadsOtherwise(t *testing.T) {
	const spec = `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  %s:
    get:
      operationId: odd
      responses: {"204": {description: ok}}
  /{a}/{b}:
    get:
      operationId: pair
      parameters:
        - {name: a, in: path, required: true, schema: {type: string}}
        - {name: b, in: path, required: true, schema: {type: string}}
      responses: {"204": {description: ok}}
`
	refused := map[string]string{
		"/files/*":      `a "*" outside a parameter, which chi reads as a wildcard`,
		"/a*b/{c}":      `a "*" outside a parameter, which chi reads as a wildcard`,
		"/{c}/x*":       `a "*" outside a parameter, which chi reads as a wildcard`,
		"/{c}*":         `a "*" outside a parameter, which chi reads as a wildcard`,
		"/{id:a}/b":     `a ":" in a parameter, which chi reads as the beginning of a pattern`,
		"/x/{c}/{id:}":  `a ":" in a parameter, which chi reads as the beginning of a pattern`,
		"/x/{c{d}}":     `a "{" in a parameter, which chi reads as part of its name`,
		"/x/{c":         `a parameter that is not closed`,
		"/x/{c}/{d*}/{": `a parameter that is not closed`,
	}
	for path, why := range refused {
		t.Run(path, func(t *testing.T) {
			parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(fmt.Sprintf(spec, `"`+path+`"`))))
			require.NoError(t, err)
			_, err = GenerateWithOptions(WithParsed(*parsed), WithPackageName("testapi"), WithServer(true), WithServerRouter("chi"))
			require.Error(t, err)
			assert.Equal(t, "generator: failed to generate server router: a chi router reads a path otherwise than the document does, so it cannot serve it: "+
				path+" holds "+why, err.Error())

			_, err = GenerateWithOptions(WithParsed(*parsed), WithPackageName("testapi"), WithServer(true), WithServerRouter("stdlib"))
			assert.NoError(t, err, "only the chi router is refused")
		})
	}

	// What chi reads as the document does.
	for _, path := range []string{"/x/{c*}", "/x/{*}", "/x/}/{c}", "/x/a:b/{c}", "/x:go/{c}.json"} {
		t.Run(path, func(t *testing.T) {
			result := generateFromSpec(t, fmt.Sprintf(spec, `"`+path+`"`), WithServer(true), WithServerRouter("chi"))
			assert.Contains(t, goFiles(result)["server_router.go"], fmt.Sprintf("prefix+%q", path))
		})
	}
}

// Every such path is named, the first of them in the order of the document's
// paths, and one path once however many operations it has.
func TestChiRouterNamesThePathsItRefuses(t *testing.T) {
	const star = ` holds a "*" outside a parameter, which chi reads as a wildcard`
	const five = "generator: failed to generate server router: a chi router reads a path otherwise than the document does, so it cannot serve it: " +
		"/p1/*" + star + "; /p2/*" + star + "; /p3/*" + star + "; /p4/*" + star + "; /p5/*" + star
	for paths, want := range map[int]string{5: five, 7: five + " (and 2 more)"} {
		var spec strings.Builder
		spec.WriteString("openapi: 3.0.3\ninfo: {title: T, version: \"1\"}\npaths:\n")
		for i := paths; i >= 1; i-- {
			fmt.Fprintf(&spec, "  /p%d/*:\n    get:\n      operationId: get%d\n      responses: {\"204\": {description: ok}}\n    post:\n      operationId: post%d\n      responses: {\"204\": {description: ok}}\n", i, i, i)
		}
		spec.WriteString("  /fine:\n    get:\n      operationId: fine\n      responses: {\"204\": {description: ok}}\n")
		for range 20 {
			parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec.String())))
			require.NoError(t, err)
			_, err = GenerateWithOptions(WithParsed(*parsed), WithServer(true), WithServerRouter("chi"))
			require.Error(t, err)
			require.Equal(t, want, err.Error())
		}
	}
}

// A path is quoted in part, since its author chooses how long it is.
func TestChiRouterQuotesAPathItRefuses(t *testing.T) {
	path := "/" + strings.Repeat("a", 5000) + "/*"
	spec := "openapi: 3.0.3\ninfo: {title: T, version: \"1\"}\npaths:\n  " + path + ":\n    get:\n      operationId: long\n      responses: {\"204\": {description: ok}}\n"
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	require.NoError(t, err)
	_, err = GenerateWithOptions(WithParsed(*parsed), WithServer(true), WithServerRouter("chi"))
	require.Error(t, err)
	assert.Less(t, len(err.Error()), 1000)
	assert.Contains(t, err.Error(), stringutil.QuotedPath(path))
}
