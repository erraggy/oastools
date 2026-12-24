package generator

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// issueLines is the issues of a result as "severity path: message".
func issueLines(result *GenerateResult) []string {
	if len(result.Issues) == 0 {
		return nil
	}
	lines := make([]string, 0, len(result.Issues))
	for _, issue := range result.Issues {
		lines = append(lines, issue.Severity.String()+" "+issue.Path+": "+issue.Message)
	}
	return lines
}

const pathItemRefSpec = `
openapi: 3.1.0
info: {title: T, version: "1"}
security: [{key: []}]
paths:
  /direct/{id}: {$ref: '#/components/pathItems/Item'}
  /shared/{id}: {$ref: '#/components/pathItems/Item'}
  /chain/{id}/{part}: {$ref: '#/components/pathItems/Chain'}
  /beside:
    $ref: '#/components/pathItems/Beside'
    post: {operationId: postBeside, responses: {"204": {description: ok}}}
components:
  securitySchemes:
    key: {type: apiKey, in: header, name: X-Key}
  pathItems:
    Item:
      parameters:
        - {name: id, in: path, required: true, schema: {type: integer}}
      get:
        operationId: getItem
        security: []
        parameters: [{name: q, in: query, schema: {type: string}}]
        responses: {"204": {description: ok}}
    Chain: {$ref: '#/components/pathItems/Middle'}
    Middle: {$ref: '#%2Fcomponents%2FpathItems%2FEnd'}
    End:
      parameters:
        - {name: id, in: path, required: true, schema: {type: string}}
        - {name: part, in: path, required: true, schema: {type: integer}}
      delete: {operationId: deleteEnd, responses: {"204": {description: ok}}}
    Beside:
      get: {operationId: getBeside, responses: {"204": {description: ok}}}
`

// The operations behind a path item $ref build, take the parameters of the path
// item they are written in, and are routed at the path that has the $ref.
func TestPathItemRefOperationsAreGeneratedAndRouted(t *testing.T) {
	want := []string{"DeleteEnd", "GetBeside", "GetItem", "GetSharedById", "PostBeside"}
	for name, limit := range map[string]int{"single file": 0, "split": 1} {
		t.Run(name, func(t *testing.T) {
			result := generateFromSpec(t, pathItemRefSpec, WithClient(true), WithServerAll(),
				WithSecurityEnforce(true), WithMaxOperationsPerFile(limit))
			assert.Equal(t, []string{"info paths./shared/{id}.get: paths./direct/{id}.get has the method name GetItem: this one is named GetSharedById"}, issueLines(result))
			assert.Equal(t, 5, result.GeneratedOperations)
			got := readGenerated(t, result)
			assert.Equal(t, want, got.clientMethods)
			assert.Equal(t, want, got.serverMethods)

			var security string
			for _, name := range goFileNames(result, "security_enforce") {
				security += goFiles(result)[name]
			}
			assert.Contains(t, security, `"DeleteEnd"`)
			assert.NotContains(t, security, `"GetItem"`)

			if testing.Short() {
				return
			}
			dir := writeServerModule(t, result)
			require.NoError(t, os.WriteFile(filepath.Join(dir, "spec.yaml"), []byte(pathItemRefSpec), 0o600))
			require.NoError(t, os.WriteFile(filepath.Join(dir, "route_test.go"), []byte(pathItemRefRouteTest), 0o600))
			goInModule(t, dir, "test", "./...")
		})
	}
}

const pathItemRefRouteTest = `package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/erraggy/oastools/parser"
)

type server struct {
	UnimplementedServer
	got string
}

func (s *server) GetItem(_ context.Context, req *GetItemRequest) (*http.Response, error) {
	if req.Id == 7 {
		s.got = "item"
	}
	return nil, nil
}

func (s *server) GetSharedById(_ context.Context, req *GetSharedByIdRequest) (*http.Response, error) {
	if req.Id == 7 {
		s.got = "shared"
	}
	return nil, nil
}

func (s *server) DeleteEnd(_ context.Context, req *DeleteEndRequest) (*http.Response, error) {
	if req.Id == "x" && req.Part == 3 {
		s.got = "end"
	}
	return nil, nil
}

func (s *server) GetBeside(context.Context, *GetBesideRequest) (*http.Response, error) {
	s.got = "get beside"
	return nil, nil
}

func (s *server) PostBeside(context.Context, *PostBesideRequest) (*http.Response, error) {
	s.got = "post beside"
	return nil, nil
}

func TestRoutes(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithFilePath("spec.yaml"), parser.WithResolveRefs(true))
	if err != nil {
		t.Fatal(err)
	}
	binder, err := NewRequestBinder(parsed)
	if err != nil {
		t.Fatal(err)
	}
	bound, errs := binder.BindGetItemRequest(httptest.NewRequest("GET", "/direct/7?q=x", nil))
	if errs != nil || bound.Id != 7 || bound.Q == nil || *bound.Q != "x" {
		t.Errorf("bound %+v, %v", bound, errs)
	}
	for _, tt := range [][3]string{
		{"GET", "/direct/7", "item"},
		{"GET", "/shared/7", "shared"},
		{"DELETE", "/chain/x/3", "end"},
		{"GET", "/beside", "get beside"},
		{"POST", "/beside", "post beside"},
	} {
		s := &server{}
		router, err := NewServerRouter(s, parsed)
		if err != nil {
			t.Fatal(err)
		}
		router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(tt[0], tt[1], nil))
		if s.got != tt[2] {
			t.Errorf("%s %s reached %q, want %q", tt[0], tt[1], s.got, tt[2])
		}
	}
}
`

// A $ref that leads to no path item, and a field the specification leaves
// undefined, are reported.
func TestPathItemRefIssues(t *testing.T) {
	const tail = " responses: {\"204\": {description: ok}}}\n"
	tests := []struct {
		name, spec string
		want       []string
		methods    []string
	}{
		{"names nothing", `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a: {$ref: '#/components/pathItems/Nope'}
  /b:
    get: {operationId: getB,` + tail,
			[]string{`warning paths./a: path item $ref "#/components/pathItems/Nope" names no path item under paths or components.pathItems: no code is generated for the operations behind it`},
			[]string{"GetB"}},
		{"another document, with an operation beside it", `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a:
    $ref: 'items.yaml#/A'
    get: {operationId: getA,` + tail,
			[]string{`warning paths./a: path item $ref "items.yaml#/A" points outside the document, which is not followed: no code is generated for the operations behind it`},
			[]string{"GetA"}},
		{"a chain that ends in another document", `
swagger: "2.0"
info: {title: T, version: "1"}
paths:
  /a: {$ref: '#/paths/~1b'}
  /b:
    $ref: 'https://example.com/b.yaml'
    get: {operationId: getB,` + tail,
			[]string{
				`warning paths./a: path item $ref "https://example.com/b.yaml" points outside the document, which is not followed: no code is generated for the operations behind it`,
				`info paths./a.get: paths./b.get has the method name GetB: this one is named GetA`,
				`warning paths./b: path item $ref "https://example.com/b.yaml" points outside the document, which is not followed: no code is generated for the operations behind it`,
			},
			[]string{"GetA", "GetB"}},
		{"itself", `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /a: {$ref: '#/paths/~1b'}
  /b: {$ref: '#/paths/~1a'}
  /c:
    get: {operationId: getC,` + tail,
			[]string{
				`info paths./a: path item $ref "#/paths/~1a" leads back to a path item already followed: there is nothing more behind it`,
				`info paths./b: path item $ref "#/paths/~1b" leads back to a path item already followed: there is nothing more behind it`,
			},
			[]string{"GetC"}},
		{"a loop with operations", `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a:
    $ref: '#/paths/~1b'
    get: {operationId: getOne, responses: {"204": {description: ok}}}
  /b:
    $ref: '#/paths/~1a'
    put: {operationId: putTwo,` + tail,
			[]string{
				`info paths./a.put: paths./b.put has the method name PutTwo: this one is named PutA`,
				`info paths./a: path item $ref "#/paths/~1a" leads back to a path item already followed: there is nothing more behind it`,
				`info paths./b.get: paths./a.get has the method name GetOne: this one is named GetB`,
				`info paths./b: path item $ref "#/paths/~1b" leads back to a path item already followed: there is nothing more behind it`,
			},
			[]string{"GetB", "GetOne", "PutA", "PutTwo"}},
		{"a path with no value beside one with a $ref", `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /0:
  /a: {$ref: '#/components/pathItems/A'}
components:
  pathItems:
    A:
      get: {operationId: getA,` + tail,
			nil,
			[]string{"GetA"}},
		{"a path with no value in 3.2", `
openapi: 3.2.0
info: {title: T, version: "1"}
paths:
  /0:
  /a:
    get: {operationId: getA,` + tail,
			nil,
			[]string{"GetA"}},
		{"a path item reached twice", `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a: {$ref: '#/components/pathItems/A'}
  /b: {$ref: '#/components/pathItems/A'}
components:
  pathItems:
    A:
      put: {responses: {"204": {description: ok}}}
      get: {operationId: getIt,` + tail,
			[]string{`info paths./b.get: paths./a.get has the method name GetIt: this one is named GetB`},
			[]string{"GetB", "GetIt", "PutA", "PutB"}},
		{"a custom method beside it", `
openapi: 3.2.0
info: {title: T, version: "1"}
paths:
  /a:
    $ref: '#/components/pathItems/A'
    additionalOperations:
      PURGE: {responses: {"204": {description: ok}}}
components:
  pathItems:
    A:
      get: {operationId: getA,` + tail,
			[]string{`warning paths./a.additionalOperations.PURGE: custom method PURGE is not supported: no code is generated for the operation`},
			[]string{"GetA"}},
		{"fields on both sides", `
openapi: 3.2.0
info: {title: T, version: "1"}
paths:
  /a:
    $ref: '#/components/pathItems/A'
    parameters: [{name: X-One, in: header, schema: {type: string}}]
    get: {operationId: beside, responses: {"204": {description: ok}}}
    additionalOperations:
      PURGE: {responses: {"204": {description: ok}}}
components:
  pathItems:
    A:
      parameters: [{name: X-Two, in: header, schema: {type: string}}]
      get: {operationId: behind, responses: {"204": {description: ok}}}
      additionalOperations:
        PURGE: {responses: {"204": {description: ok}}}
        COPY: {responses: {"204": {description: ok}}}
`,
			[]string{
				`warning paths./a: get is written both beside a path item $ref and in the path item "#/components/pathItems/A" names: the one beside the $ref is used`,
				`warning paths./a: parameters is written both beside a path item $ref and in the path item "#/components/pathItems/A" names: the lists are merged, and the one beside the $ref is used for a parameter in both`,
				`warning paths./a: additionalOperations.PURGE is written both beside a path item $ref and in the path item "#/components/pathItems/A" names: the one beside the $ref is used`,
				`warning paths./a.additionalOperations.COPY: custom method COPY is not supported: no code is generated for the operation`,
				`warning paths./a.additionalOperations.PURGE: custom method PURGE is not supported: no code is generated for the operation`,
			},
			[]string{"Beside"}},
		{"parameters in two path items of a chain", `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a: {$ref: '#/components/pathItems/A'}
components:
  pathItems:
    A:
      $ref: '#/components/pathItems/B'
      parameters: [{name: q, in: query, schema: {type: string}}]
    B:
      parameters: [{name: r, in: query, schema: {type: string}}]
      get: {operationId: getA,` + tail,
			[]string{`warning paths./a: parameters is written both beside a path item $ref and in the path item "#/components/pathItems/B" names: the lists are merged, and the one beside the $ref is used for a parameter in both`},
			[]string{"GetA"}},
		{"custom methods on both sides in 3.1, which has none", `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a:
    $ref: '#/components/pathItems/A'
    additionalOperations:
      PURGE: {responses: {"204": {description: ok}}}
components:
  pathItems:
    A:
      additionalOperations:
        PURGE: {responses: {"204": {description: ok}}}
      get: {operationId: getA,` + tail,
			nil,
			[]string{"GetA"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := generateFromSpec(t, tt.spec, WithClient(true), WithServer(true))
			assert.ElementsMatch(t, tt.want, issueLines(result))
			got := readGenerated(t, result)
			assert.Equal(t, tt.methods, got.clientMethods)
			assert.Equal(t, tt.methods, got.serverMethods)
		})
	}
}

// An empty parameters list beside a $ref adds nothing to the target's, and is
// reported as any list written there is. One left out is not.
func TestPathItemRefParametersWrittenEmpty(t *testing.T) {
	tests := []struct {
		name, spec string
		issues     []string
		method     string
	}{
		{"empty", `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a:
    $ref: '#/components/pathItems/A'
    parameters: []
components:
  pathItems:
    A:
      parameters: [{name: q, in: query, schema: {type: string}}]
      get: {operationId: getA, responses: {"204": {description: ok}}}
`,
			[]string{`warning paths./a: parameters is written both beside a path item $ref and in the path item "#/components/pathItems/A" names: the lists are merged, and the one beside the $ref is used for a parameter in both`},
			"GetA(ctx context.Context, params *GetAParams) ("},
		{"left out", `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a: {$ref: '#/components/pathItems/A'}
components:
  pathItems:
    A:
      parameters: [{name: q, in: query, schema: {type: string}}]
      get: {operationId: getA, responses: {"204": {description: ok}}}
`,
			nil,
			"GetA(ctx context.Context, params *GetAParams) ("},
		{"empty on both sides", `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a:
    $ref: '#/components/pathItems/A'
    parameters: []
components:
  pathItems:
    A:
      parameters: []
      get: {operationId: getA, responses: {"204": {description: ok}}}
`,
			nil,
			"GetA(ctx context.Context) ("},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := generateFromSpec(t, tt.spec, WithClient(true))
			assert.Equal(t, tt.issues, issueLines(result))
			assert.Contains(t, goFiles(result)["client.go"], tt.method)
		})
	}
}

// mergedParamsSpecs holds, for each version, a path with parameters beside its
// $ref and in the path items the $ref leads to. Each operation takes id, limit
// as an integer, q, page and X-One.
var mergedParamsSpecs = map[string]string{
	"2.0": `
swagger: "2.0"
info: {title: T, version: "1"}
security: [{key: []}]
securityDefinitions:
  key: {type: apiKey, in: header, name: X-Key}
parameters:
  id: {name: id, in: path, required: true, type: integer}
  one: {name: x-one, in: header, type: integer}
paths:
  /items/{id}:
    $ref: '#/paths/~1middle~1{id}'
    parameters:
      - $ref: '#/parameters/one'
      - {name: limit, in: query, type: integer}
    post: {operationId: postItem, tags: [b], responses: {"204": {description: ok}}}
  /middle/{id}:
    $ref: '#/paths/~1end~1{id}'
    parameters:
      - {name: page, in: query, type: integer}
      - {name: limit, in: query, type: boolean}
  /end/{id}:
    parameters:
      - $ref: '#/parameters/id'
      - {name: limit, in: query, type: string}
      - {name: page, in: query, type: string}
      - {name: q, in: query, type: string}
      - {name: X-One, in: header, type: string}
    get: {operationId: getEnd, tags: [a], responses: {"204": {description: ok}}}
`,
	"3.1": `
openapi: 3.1.0
info: {title: T, version: "1"}
security: [{key: []}]
paths:
  /items/{id}:
    $ref: '#/components/pathItems/Middle'
    parameters:
      - $ref: '#/components/parameters/one'
      - {name: limit, in: query, schema: {type: integer}}
    post: {operationId: postItem, tags: [b], responses: {"204": {description: ok}}}
components:
  securitySchemes:
    key: {type: apiKey, in: header, name: X-Key}
  parameters:
    id: {name: id, in: path, required: true, schema: {type: integer}}
    one: {name: x-one, in: header, schema: {type: integer}}
  pathItems:
    Middle:
      $ref: '#/components/pathItems/End'
      parameters:
        - {name: page, in: query, schema: {type: integer}}
        - {name: limit, in: query, schema: {type: boolean}}
    End:
      parameters:
        - $ref: '#/components/parameters/id'
        - {name: limit, in: query, schema: {type: string}}
        - {name: page, in: query, schema: {type: string}}
        - {name: q, in: query, schema: {type: string}}
        - {name: X-One, in: header, schema: {type: string}}
      get: {operationId: getItemsById, tags: [a], responses: {"204": {description: ok}}}
`,
}

// The parameters beside a path item $ref and those behind it are one list, for
// the operations on both sides and in every file that reads it.
func TestPathItemRefParametersAreMerged(t *testing.T) {
	for version, spec := range mergedParamsSpecs {
		for name, limit := range map[string]int{"single file": 0, "split": 1} {
			t.Run(version+" "+name, func(t *testing.T) {
				result := generateFromSpec(t, spec, WithClient(true), WithServerAll(),
					WithSecurityEnforce(true), WithMaxOperationsPerFile(limit))
				outcome := strings.Join(issueLines(result), "\n")
				assert.Equal(t, 2, strings.Count(outcome, "warning paths./items/{id}: parameters is written both beside a path item $ref"))

				var all string
				for _, name := range maputil.SortedKeys(goFiles(result)) {
					all += goFiles(result)[name]
				}
				code := strings.Join(strings.Fields(all), " ")
				for _, method := range []string{"GetItemsById", "PostItem"} {
					assert.Contains(t, code, "func (c *Client) "+method+"(ctx context.Context, id int64, params *"+method+"Params)")
					assert.Contains(t, code, "type "+method+"Params struct { "+
						"Q *string `json:\"q,omitempty\"` "+
						"Page *int64 `json:\"page,omitempty\"` "+
						"Limit *int64 `json:\"limit,omitempty\"` }")
				}

				if testing.Short() {
					return
				}
				dir := writeServerModule(t, result)
				require.NoError(t, os.WriteFile(filepath.Join(dir, "spec.yaml"), []byte(spec), 0o600))
				require.NoError(t, os.WriteFile(filepath.Join(dir, "merged_test.go"), []byte(mergedParamsRouteTest), 0o600))
				goInModule(t, dir, "test", "./...")
			})
		}
	}
}

const mergedParamsRouteTest = `package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/erraggy/oastools/parser"
)

type server struct {
	UnimplementedServer
	get  *GetItemsByIdRequest
	post *PostItemRequest
}

func (s *server) GetItemsById(_ context.Context, req *GetItemsByIdRequest) (*http.Response, error) {
	s.get = req
	return nil, nil
}

func (s *server) PostItem(_ context.Context, req *PostItemRequest) (*http.Response, error) {
	s.post = req
	return nil, nil
}

func TestMergedParameters(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithFilePath("spec.yaml"), parser.WithResolveRefs(true))
	if err != nil {
		t.Fatal(err)
	}
	s := &server{}
	router, err := NewServerRouter(s, parsed)
	if err != nil {
		t.Fatal(err)
	}
	var url string
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		url = r.Method + " " + r.URL.String()
		router.ServeHTTP(w, r)
	}))
	defer httpServer.Close()

	client, err := NewClient(httpServer.URL)
	if err != nil {
		t.Fatal(err)
	}
	q, page, limit := "x", int64(2), int64(5)
	_, _ = client.GetItemsById(context.Background(), 7, &GetItemsByIdParams{Q: &q, Page: &page, Limit: &limit})
	if want := "GET /items/7?limit=5&page=2&q=x"; url != want {
		t.Errorf("sent %q, want %q", url, want)
	}
	if s.get == nil || s.get.Id != 7 {
		t.Errorf("GetItemsById got %+v", s.get)
	}
	_, _ = client.PostItem(context.Background(), 8, &PostItemParams{Q: &q, Page: &page, Limit: &limit})
	if want := "POST /items/8?limit=5&page=2&q=x"; url != want {
		t.Errorf("sent %q, want %q", url, want)
	}
	if s.post == nil || s.post.Id != 8 {
		t.Errorf("PostItem got %+v", s.post)
	}

	one := int64(3)
	_ = GetItemsByIdRequest{Id: 7, Q: &q, Page: &page, Limit: &limit, XOne: &one}
	_ = PostItemRequest{Id: 8, Q: &q, Page: &page, Limit: &limit, XOne: &one}

	binder, err := NewRequestBinder(parsed)
	if err != nil {
		t.Fatal(err)
	}
	bound, err := binder.BindGetItemsByIdRequest(httptest.NewRequest("GET", "/items/7?limit=5&page=2&q=x", nil))
	if err != nil {
		t.Fatal(err)
	}
	if bound.Id != 7 || bound.Q == nil || *bound.Q != q || bound.Page == nil || *bound.Page != page ||
		bound.Limit == nil || *bound.Limit != limit {
		t.Errorf("bound %+v", bound)
	}

	for _, method := range []string{"GetItemsById", "PostItem"} {
		if len(OperationSecurity[method]) == 0 {
			t.Errorf("%s has no security requirement", method)
		}
	}
}
`

// An operation's own parameter overrides one of the merged list, whichever side
// of the $ref the operation is written on.
func TestPathItemRefParametersAreOverriddenByTheOperation(t *testing.T) {
	result := generateFromSpec(t, `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a:
    $ref: '#/components/pathItems/A'
    parameters: [{name: q, in: query, schema: {type: integer}}]
    put:
      operationId: putA
      parameters: [{name: r, in: query, schema: {type: number}}]
      responses: {"204": {description: ok}}
components:
  pathItems:
    A:
      parameters: [{name: r, in: query, schema: {type: string}}]
      get:
        operationId: getA
        parameters: [{name: q, in: query, schema: {type: boolean}}]
        responses: {"204": {description: ok}}
`, WithClient(true))
	code := strings.Join(strings.Fields(goFiles(result)["client.go"]), " ")
	assert.Contains(t, code, "type GetAParams struct { R *string `json:\"r,omitempty\"` Q *bool `json:\"q,omitempty\"` }")
	assert.Contains(t, code, "type PutAParams struct { Q *int64 `json:\"q,omitempty\"` R *float64 `json:\"r,omitempty\"` }")
}

// A list on either side of a $ref that repeats a parameter is refused, though
// merging the two would hide it.
func TestPathItemRefParameterListsAreCheckedAsWritten(t *testing.T) {
	const twice = `[{name: q, in: query, schema: {type: string}}, {name: q, in: query, schema: {type: integer}}]`
	const once = `[{name: q, in: query, schema: {type: string}}]`
	tests := []struct {
		name, beside, behind, want string
	}{
		{"beside", twice, once, `duplicate parameter "q" in query at paths./a.parameters[1] (first at parameters[0])`},
		{"behind", once, twice, `duplicate parameter "q" in query at components.pathItems.A.parameters[1] (first at parameters[0])`},
		{"behind, with none beside", `[]`, twice, `duplicate parameter "q" in query at components.pathItems.A.parameters[1] (first at parameters[0])`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a:
    $ref: '#/components/pathItems/A'
    parameters: ` + tt.beside + `
  /b: {$ref: '#/components/pathItems/A'}
components:
  pathItems:
    A:
      parameters: ` + tt.behind + `
      get: {responses: {"204": {description: ok}}}
`)))
			require.NoError(t, err)
			_, err = GenerateWithOptions(WithParsed(*parsed), WithClient(true))
			require.ErrorContains(t, err, tt.want)
			assert.Equal(t, 1, strings.Count(err.Error(), "duplicate parameter"))
		})
	}
}

// A path item under paths that a $ref names is checked once for itself and once
// behind the $ref, and what it repeats is reported once, where it is written.
func TestPathItemRefToAPathReportsARepeatedParameterOnce(t *testing.T) {
	const spec = `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a: {$ref: '#/paths/~1b'}
  /b:
    parameters:
      - {name: q, in: query, schema: {type: string}}
      - {name: q, in: query, schema: {type: string}}
    get: {responses: {"204": {description: ok}}}
`
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	require.NoError(t, err)
	_, err = GenerateWithOptions(WithParsed(*parsed), WithClient(true))
	require.ErrorContains(t, err, `duplicate parameter "q" in query at paths./b.parameters[1] (first at parameters[0])`)
	assert.Equal(t, 1, strings.Count(err.Error(), "duplicate parameter"))
}

// An OAS 2.0 operation has one body, so the one beside a $ref replaces the
// target's whatever the two are called, and the warning says so.
func TestPathItemRefBodyParameters(t *testing.T) {
	const warning = `warning paths./a: parameters is written both beside a path item $ref and in the path item "#/paths/~1b" names: ` +
		`the lists are merged, and the one beside the $ref is used for a parameter in both, and for the body if both have one`
	tests := []struct {
		name, spec, method string
	}{
		{"on both sides", `
swagger: "2.0"
info: {title: T, version: "1"}
paths:
  /a:
    $ref: '#/paths/~1b'
    parameters: [{name: pay, in: body, schema: {type: string}}]
  /b:
    parameters: [{name: data, in: body, schema: {type: integer}}]
    post: {responses: {"204": {description: ok}}}
`,
			"PostA(ctx context.Context, body string) ("},
		{"behind alone", `
swagger: "2.0"
info: {title: T, version: "1"}
paths:
  /a:
    $ref: '#/paths/~1b'
    parameters: [{name: q, in: query, type: string}]
  /b:
    parameters: [{name: data, in: body, schema: {type: integer}}]
    post: {responses: {"204": {description: ok}}}
`,
			"PostA(ctx context.Context, params *PostAParams, body int64) ("},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := generateFromSpec(t, tt.spec, WithClient(true))
			assert.Equal(t, []string{warning}, issueLines(result))
			assert.Contains(t, goFiles(result)["client.go"], tt.method)
		})
	}
}

// What is refused in a path item under paths is refused behind a $ref.
func TestPathItemRefTargetIsChecked(t *testing.T) {
	const spec = `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a: {$ref: '#/components/pathItems/A'}
components:
  pathItems:
    A:
      get:
        parameters:
          - {name: X-One, in: header, schema: {type: string}}
          - {name: x-one, in: header, schema: {type: string}}
        responses: {"204": {description: ok}}
`
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	require.NoError(t, err)
	_, err = GenerateWithOptions(WithParsed(*parsed), WithClient(true))
	require.ErrorContains(t, err, `duplicate parameter "x-one" in header at paths./a.get.parameters[1] (first at parameters[0])`)

	const hostileName = `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a: {$ref: '#/components/pathItems/A'}
components:
  pathItems:
    A:
      get:
        parameters: [{name: 'a", b', in: query, schema: {type: string}}]
        responses: {"204": {description: ok}}
`
	parsed, err = parser.ParseWithOptions(parser.WithBytes([]byte(hostileName)))
	require.NoError(t, err)
	_, err = GenerateWithOptions(WithParsed(*parsed), WithClient(true))
	require.ErrorContains(t, err, "a name that becomes a Go struct tag")
}

// Following a $ref leaves the caller's document as it was.
func TestPathItemRefLeavesTheDocumentAlone(t *testing.T) {
	const custom = `
openapi: 3.2.0
info: {title: T, version: "1"}
paths:
  /a:
    $ref: '#/components/pathItems/A'
    additionalOperations:
      PURGE: {responses: {"204": {description: ok}}}
components:
  pathItems:
    A:
      get: {responses: {"204": {description: ok}}}
      additionalOperations:
        COPY: {responses: {"204": {description: ok}}}
`
	for _, spec := range []string{pathItemRefSpec, custom, mergedParamsSpecs["3.1"]} {
		parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
		require.NoError(t, err)
		doc, ok := parsed.OAS3Document()
		require.True(t, ok)
		before := doc.DeepCopy()
		_, err = GenerateWithOptions(WithParsed(*parsed), WithClient(true), WithServer(true))
		require.NoError(t, err)
		assert.Equal(t, before, doc)
	}
}

// Types alone use no operation, so nothing is said about a $ref that leads to
// none.
func TestPathItemRefsAreNotReadForTypesAlone(t *testing.T) {
	result := generateFromSpec(t, `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a: {$ref: '#/components/pathItems/Nope'}
components:
  schemas:
    A: {type: object, properties: {v: {type: string}}}
`, WithTypes(true))
	assert.Empty(t, result.Issues)
}

// pathItemRefChain is a document whose paths each lead to the next one and have
// a get of their own.
func pathItemRefChain(paths int) string {
	var spec strings.Builder
	spec.WriteString("openapi: 3.1.0\ninfo: {title: T, version: \"1\"}\npaths:\n")
	for i := range paths {
		fmt.Fprintf(&spec, "  /p%d:\n    get: {responses: {\"204\": {description: ok}}}\n", i)
		if i < paths-1 {
			fmt.Fprintf(&spec, "    $ref: '#/paths/~1p%d'\n", i+1)
		}
	}
	return spec.String()
}

// The operations of ten path items in a row are found, and what lies past them
// is reported.
func TestPathItemRefChainLimit(t *testing.T) {
	spec := func(items int) string {
		var spec strings.Builder
		spec.WriteString("openapi: 3.1.0\ninfo: {title: T, version: \"1\"}\npaths:\n  /a: {$ref: '#/components/pathItems/I1'}\ncomponents:\n  pathItems:\n")
		for i := 1; i < items; i++ {
			fmt.Fprintf(&spec, "    I%d: {$ref: '#/components/pathItems/I%d'}\n", i, i+1)
		}
		fmt.Fprintf(&spec, "    I%d:\n      get: {operationId: getA, responses: {\"204\": {description: ok}}}\n", items)
		return spec.String()
	}
	result := generateFromSpec(t, spec(10), WithClient(true))
	assert.Empty(t, issueLines(result))
	assert.Equal(t, 1, result.GeneratedOperations)

	result = generateFromSpec(t, spec(11), WithClient(true))
	assert.Equal(t, []string{`warning paths./a: path item $ref "#/components/pathItems/I11" is more than 10 path items away: no code is generated for the operations behind it`}, issueLines(result))
	assert.Zero(t, result.GeneratedOperations)
}

// Twice the paths in a chain give about twice the issues, not four times.
func TestPathItemRefChainIssuesGrowWithTheDocument(t *testing.T) {
	issues := func(paths int) int {
		return len(generateFromSpec(t, pathItemRefChain(paths), WithClient(true), WithMaxOperationsPerFile(0)).Issues)
	}
	assert.Less(t, issues(200), 3*issues(100))
}

// Which path keeps the operationId of a path item reached from several does not
// change between runs.
func TestPathItemRefsAreTheSameOnEveryRun(t *testing.T) {
	const spec = `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a: {$ref: '#/components/pathItems/A'}
  /b: {$ref: '#/components/pathItems/A'}
  /c: {$ref: '#/components/pathItems/A'}
  /d: {$ref: '#/components/pathItems/Nope'}
  /e: {$ref: 'other.yaml'}
components:
  pathItems:
    A:
      get: {operationId: getIt, responses: {"204": {description: ok}}}
`
	for _, spec := range []string{spec, mergedParamsSpecs["2.0"], mergedParamsSpecs["3.1"]} {
		parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
		require.NoError(t, err)
		outcomes := make(map[string]int)
		for range 50 {
			result, err := GenerateWithOptions(WithParsed(*parsed), WithClient(true), WithServer(true), WithReadme(false))
			require.NoError(t, err)
			files := goFiles(result)
			outcomes[files["client.go"]+files["server.go"]+strings.Join(issueLines(result), "\n")]++
		}
		assert.Len(t, outcomes, 1)
	}
}
