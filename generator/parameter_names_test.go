package generator

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// requireCompiles builds the generated types, client and server, which need no
// module but their own.
func requireCompiles(t *testing.T, spec string) {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping compile check in short mode")
	}
	result := generateFromSpec(t, spec, WithTypes(true), WithClient(true), WithServer(true))
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte(testModuleGoMod), 0o600))
	for name, content := range goFiles(result) {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600))
	}
	cmd := exec.Command("go", "build", "./...")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
}

// A path parameter may have the name of anything the client method declares or
// calls. Its argument is renamed; the name on the wire is not.
func TestGenerateClientArgumentNamesAvoidMethodLocals(t *testing.T) {
	names := []string{"any", "int64", "len", "make", "nil", "string", "time", "true", "bytes", "body", "body_data", "c", "ctx", "err", "fmt", "http", "io", "json", "params", "path", "query", "req", "resp", "result", "url"}
	var path, params strings.Builder
	for _, name := range names {
		path.WriteString("/{" + name + "}")
		params.WriteString(`
        - {name: '` + name + `', in: path, required: true, schema: {type: string}}`)
	}
	spec := `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  ` + path.String() + `:
    post:
      operationId: sendAll
      parameters:` + params.String() + `
        - {name: limit, in: query, schema: {type: integer}}
      requestBody:
        content:
          application/json:
            schema: {type: object}
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {type: object, additionalProperties: {type: string, format: date-time}}
`
	client := goFiles(generateFromSpec(t, spec, WithClient(true)))["client.go"]
	assert.Contains(t, client, "pathParam string")
	assert.Contains(t, client, "ctxParam string")
	assert.Contains(t, client, "bodyDataParam string")
	requireCompiles(t, spec)
}

// Two path parameters whose names convert to one Go name take two arguments, and
// each fills its own place in the path.
func TestGenerateNamesParametersThatConvertAlike(t *testing.T) {
	spec := `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /a/{user_id}/b/{userId}:
    get:
      operationId: getA
      parameters:
        - {name: user_id, in: path, required: true, schema: {type: string}}
        - {name: userId, in: path, required: true, schema: {type: string}}
        - {name: sort_by, in: query, schema: {type: string}}
        - {name: sortBy, in: query, schema: {type: string}}
        - {name: sort-by, in: query, schema: {type: string}}
        - {name: sort.by, in: query, schema: {type: string}}
      responses: {"204": {description: ok}}
`
	files := goFiles(generateFromSpec(t, spec, WithClient(true), WithServer(true), WithServerRouter("stdlib")))
	client := files["client.go"]
	assert.Contains(t, client, "userId string, userIdParam string")
	assert.Contains(t, client, `c.requestPath("/a/{user_id}/b/{userId}", "user_id", userId, "userId", userIdParam)`)
	assert.Contains(t, client, `query.Set("sort_by", fmt.Sprintf("%v", *params.SortBy))`)
	assert.Contains(t, client, `query.Set("sortBy", fmt.Sprintf("%v", *params.SortByQuery))`)
	assert.Contains(t, client, `query.Set("sort-by", fmt.Sprintf("%v", *params.SortByQuery2))`)
	assert.Contains(t, client, `query.Set("sort.by", fmt.Sprintf("%v", *params.SortByQuery3))`)
	assert.Regexp(t, `bindPathValue\(&srvReq\.UserId, PathParam\(req, "user_id"\)\)`, files["server_router.go"])
	assert.Regexp(t, `bindPathValue\(&srvReq\.UserIdPath, PathParam\(req, "userId"\)\)`, files["server_router.go"])
	requireCompiles(t, spec)
}

// Parameters of one name in different locations are different parameters, and a
// request struct holds a field for each, in the struct and the binder alike. The
// struct's own fields keep their names.
func TestGenerateRequestFieldNamesAreUnique(t *testing.T) {
	specs := map[string]string{
		"3.0": `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /zones/{id}:
    post:
      operationId: listZones
      parameters:
        - {name: id, in: header, schema: {type: string}}
        - {name: id, in: query, schema: {type: string}}
        - {name: id, in: path, required: true, schema: {type: string}}
        - {name: body, in: query, schema: {type: string}}
        - {name: HTTPRequest, in: query, schema: {type: string}}
      requestBody:
        content:
          application/json:
            schema: {type: object}
      responses: {"204": {description: ok}}
`,
		"2.0": `
swagger: "2.0"
info: {title: T, version: "1"}
paths:
  /zones/{id}:
    post:
      operationId: listZones
      parameters:
        - {name: id, in: header, type: string}
        - {name: id, in: query, type: string}
        - {name: id, in: path, required: true, type: string}
        - {name: body, in: query, type: string}
        - {name: HTTPRequest, in: query, type: string}
        - {name: payload, in: body, schema: {type: object}}
      responses: {"204": {description: ok}}
`,
	}
	for version, spec := range specs {
		t.Run(version, func(t *testing.T) {
			files := goFiles(generateFromSpec(t, spec, WithClient(true), WithServer(true), WithServerBinder(true)))
			server := files["server.go"]
			binder := files["server_binder.go"]
			// The path parameter keeps the plain name, then query, then header.
			for _, field := range []string{"Id", "IdQuery", "IdHeader", "BodyQuery", "HTTPRequestQuery", "HTTPRequest", "Body"} {
				assert.Regexp(t, `(?m)^\t`+field+` +`, server, field)
			}
			assert.Contains(t, binder, `bindValue(&req.Id, v)`)
			assert.Contains(t, binder, `bindValue(&req.IdQuery, v)`)
			assert.Contains(t, binder, `bindValue(&req.IdHeader, v)`)
			assert.Contains(t, binder, `bindValue(&req.BodyQuery, v)`)
			requireCompiles(t, spec)
		})
	}
}

// A path segment is never absent, so a nullable path parameter is not a pointer,
// which the client would send as its address.
func TestGeneratePathParametersAreNotPointers(t *testing.T) {
	spec := `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /a/{x}/{y}:
    get:
      operationId: getA
      parameters:
        - {name: x, in: path, required: true, schema: {type: string, nullable: true}}
        - {name: y, in: path, required: true, schema: {type: integer, nullable: true}}
      responses: {"204": {description: ok}}
`
	files := goFiles(generateFromSpec(t, spec, WithClient(true), WithServer(true)))
	assert.Contains(t, files["client.go"], "GetA(ctx context.Context, x string, y int64)")
	assert.Regexp(t, `(?m)^\tX +string$`, files["server.go"])
	requireCompiles(t, spec)
}

// An OAS 2.0 client renames its arguments the same way.
func TestGenerateOAS2ClientArgumentNames(t *testing.T) {
	spec := `
swagger: "2.0"
info: {title: T, version: "1"}
paths:
  /a/{path}/{ctx}:
    get:
      operationId: getA
      parameters:
        - {name: path, in: path, required: true, type: string}
        - {name: ctx, in: path, required: true, type: string}
        - {name: limit, in: query, type: integer}
      responses: {"204": {description: ok}}
`
	client := goFiles(generateFromSpec(t, spec, WithClient(true)))["client.go"]
	assert.Contains(t, client, "GetA(ctx context.Context, pathParam string, ctxParam string, params *GetAParams)")
	// A query parameter that may be left out is a pointer.
	assert.Regexp(t, `(?m)^\tLimit +\*int64 `, client)
	requireCompiles(t, spec)
}

// A query parameter reaches the wire as its value, whether it may be left out,
// is nullable, or neither. The generated client is built and called.
func TestGeneratedClientSendsQueryValuesNotPointers(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping compile check in short mode")
	}
	spec := `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /a:
    get:
      operationId: getA
      parameters:
        - {name: s, in: query, schema: {type: string}}
        - {name: n, in: query, schema: {type: integer}}
        - {name: r, in: query, required: true, schema: {type: string, nullable: true}}
        - {name: q, in: query, required: true, schema: {type: string}}
        - {name: unset, in: query, schema: {type: string}}
      responses: {"204": {description: ok}}
`
	result := generateFromSpec(t, spec, WithTypes(true), WithClient(true))
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte(testModuleGoMod), 0o600))
	for name, content := range goFiles(result) {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600))
	}
	require.NoError(t, os.WriteFile(filepath.Join(dir, "wire_test.go"), []byte(`package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestWire(t *testing.T) {
	var got string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.URL.RawQuery
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	client, err := NewClient(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	s, n, r := "x", int64(7), "y"
	resp, err := client.GetA(context.Background(), &GetAParams{S: &s, N: &n, R: &r, Q: "z"})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if want := "n=7&q=z&r=y&s=x"; got != want {
		t.Fatalf("query = %q, want %q", got, want)
	}
}
`), 0o600))

	cmd := exec.Command("go", "test", "./...")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
}
