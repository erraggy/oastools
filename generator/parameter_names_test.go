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

// requireCompiles builds the generated types, client and server.
func requireCompiles(t *testing.T, spec string) {
	t.Helper()
	if testing.Short() {
		return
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
	names := []string{"bytes", "body", "body_data", "c", "ctx", "err", "fmt", "http", "io", "json", "params", "path", "query", "req", "resp", "result", "url"}
	var path, params strings.Builder
	for _, name := range names {
		path.WriteString("/{" + name + "}")
		params.WriteString("        - {name: " + name + ", in: path, required: true, schema: {type: string}}\n")
	}
	spec := `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  ` + path.String() + `:
    post:
      operationId: sendAll
      parameters:
` + params.String() + `        - {name: limit, in: query, schema: {type: integer}}
      requestBody:
        content:
          application/json:
            schema: {type: object}
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {type: object, properties: {a: {type: string}}}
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
	assert.Contains(t, client, `fmt.Sprintf("/a/%v/b/%v", userId, userIdParam)`)
	assert.Contains(t, client, `query.Set("sort_by", fmt.Sprintf("%v", *params.SortBy))`)
	assert.Contains(t, client, `query.Set("sortBy", fmt.Sprintf("%v", *params.SortByQuery))`)
	assert.Contains(t, client, `query.Set("sort-by", fmt.Sprintf("%v", *params.SortByQuery2))`)
	assert.Contains(t, client, `query.Set("sort.by", fmt.Sprintf("%v", *params.SortByQuery3))`)
	assert.Regexp(t, `srvReq\.UserId = PathParam\(req, "user_id"\)`, files["server_router.go"])
	assert.Regexp(t, `srvReq\.UserIdPath = PathParam\(req, "userId"\)`, files["server_router.go"])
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
			assert.Contains(t, binder, `req.Id = `)
			assert.Contains(t, binder, `req.IdQuery = `)
			assert.Contains(t, binder, `req.IdHeader = `)
			assert.Contains(t, binder, `req.BodyQuery = `)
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
