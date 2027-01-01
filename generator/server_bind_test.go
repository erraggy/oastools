package generator

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// writeServerModule writes the generated files into a module that builds against
// this checkout, since the binder and router import oastools.
func writeServerModule(t *testing.T, result *GenerateResult) string {
	t.Helper()
	root, err := filepath.Abs("..")
	require.NoError(t, err)
	goMod, err := os.ReadFile(filepath.Join(root, "go.mod"))
	require.NoError(t, err)
	goSum, err := os.ReadFile(filepath.Join(root, "go.sum"))
	require.NoError(t, err)

	requires := regexp.MustCompile(`(?ms)^require \(.*?^\)`).FindAll(goMod, -1)
	module := testModuleGoMod
	for _, block := range requires {
		module += "\n" + string(block) + "\n"
	}
	// Quoted, since a checkout path may hold a space.
	module += "\nrequire github.com/erraggy/oastools v0.0.0\n\nreplace github.com/erraggy/oastools => " + strconv.Quote(filepath.ToSlash(root)) + "\n"

	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte(module), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.sum"), goSum, 0o600))
	for name, content := range goFiles(result) {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600))
	}
	return dir
}

func goInModule(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("go", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOFLAGS=-mod=mod")
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
}

const bindSpec3 = `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /items/{id}/{when}/{codes}:
    get:
      operationId: listItems
      parameters:
        - {name: id, in: path, required: true, schema: {$ref: '#/components/schemas/ItemID'}}
        - {name: when, in: path, required: true, schema: {type: string, format: date-time}}
        - {name: codes, in: path, required: true, schema: {type: array, items: {type: integer, format: int32}}}
        - {name: ids, in: query, required: true, schema: {type: array, items: {type: integer}}}
        - {name: tags, in: query, schema: {type: array, items: {type: string}}}
        - {name: since, in: query, schema: {type: string, format: date-time}}
        - {name: color, in: query, schema: {$ref: '#/components/schemas/Color'}}
        - {name: size, in: query, required: true, schema: {$ref: '#/components/schemas/Size'}}
        - {name: ratio, in: query, schema: {type: number, format: float}}
        - {name: flag, in: query, schema: {type: boolean}}
        - {name: empty, in: query, allowEmptyValue: true, schema: {type: integer}}
        - {name: anything, in: query, schema: {}}
        - name: doc
          in: query
          content:
            application/json:
              schema: {type: object}
        - {name: token, in: query, schema: {type: string, format: byte}}
        - {name: blob, in: query, schema: {type: string, format: binary}}
        - {name: blobref, in: query, schema: {$ref: '#/components/schemas/Blob'}}
        - {name: blobs, in: query, schema: {type: array, items: {type: string, format: binary}}}
        - {name: odd, in: query, schema: {type: integer, format: binary}}
        - {name: X-Count, in: header, schema: {type: integer}}
        - {name: X-Small, in: header, schema: {type: integer, format: int32}}
        - {name: X-When, in: header, required: true, schema: {type: string, format: date-time}}
        - {name: session, in: cookie, schema: {type: integer}}
        - {name: small, in: cookie, schema: {type: integer, format: int32}}
        - {name: narrow, in: query, schema: {type: integer, format: int32}}
      responses:
        "204": {description: ok}
components:
  schemas:
    ItemID: {type: integer}
    Color: {type: string, enum: [red, blue]}
    Size: {type: integer}
    Blob: {type: string, format: binary}
`

const bindSpec2 = `
swagger: "2.0"
info: {title: T, version: "1"}
paths:
  /items/{id}:
    get:
      operationId: listItems
      parameters:
        - {name: id, in: path, required: true, type: integer, format: int32}
        - {name: ids, in: query, type: array, items: {type: integer}}
        - {name: since, in: query, type: string, format: date-time}
        - {name: X-Count, in: header, required: true, type: integer}
        - {name: blob, in: query, type: string, format: binary}
        - {name: blobs, in: query, type: array, items: {type: string, format: binary}}
        - {name: nested, in: query, type: array, items: {type: array, items: {type: integer}, collectionFormat: pipes}}
      responses:
        "204": {description: ok}
`

// Every server option builds, alone and together. The chi router is not built
// here: it needs a module this repository does not require.
func TestGeneratedServerOptionsCompile(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping compile check in short mode")
	}
	options := map[string][]Option{
		"binder":           {WithServerBinder(true)},
		"router":           {WithServerRouter("stdlib")},
		"responses":        {WithServerResponses(true)},
		"stubs":            {WithServerStubs(true)},
		"middleware":       {WithServerMiddleware(true)},
		"all":              {WithServerAll()},
		"all, no pointers": {WithServerAll(), WithPointers(false)},
	}
	for version, spec := range map[string]string{"3.0": bindSpec3, "2.0": bindSpec2} {
		for name, opts := range options {
			t.Run(version+"/"+name, func(t *testing.T) {
				t.Parallel()
				result := generateFromSpec(t, spec, append([]Option{WithTypes(true), WithServer(true)}, opts...)...)
				goInModule(t, writeServerModule(t, result), "build", "./...")
			})
		}
	}
}

// The binder and router give each field the value sent, in the field's type.
func TestGeneratedServerBindsValues(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping compile check in short mode")
	}
	result := generateFromSpec(t, bindSpec3, WithTypes(true), WithServer(true), WithServerAll())
	dir := writeServerModule(t, result)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "spec.yaml"), []byte(bindSpec3), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "bind_test.go"), []byte(`package api

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const target = "/items/7/2024-01-02T03:04:05Z/1,2?ids=3&ids=4&tags=a&tags=b&since=2024-05-06T07:08:09Z" +
	"&color=red&size=9&ratio=1.5&flag=true&empty=&anything=x&doc=%7B%7D&token=aGk%3D&blob=raw!&blobref=aGk%3D&blobs=cd&odd=5"

func request(url string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, url, nil)
	r.Header.Set("X-Count", "12")
	r.Header.Set("X-When", "2024-02-03T04:05:06Z")
	r.AddCookie(&http.Cookie{Name: "session", Value: "42"})
	return r
}

func check(t *testing.T, name string, got, want any) {
	t.Helper()
	assert.Equal(t, want, got, name)
}

func ptr[T any](v T) *T { return &v }

func TestBinder(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithFilePath("spec.yaml"))
	require.NoError(t, err)
	binder, err := NewRequestBinder(parsed)
	require.NoError(t, err)
	got, err := binder.BindListItemsRequest(request(target))
	require.NoError(t, err)
	at := func(s string) time.Time {
		v, _ := time.Parse(time.RFC3339, s)
		return v
	}
	check(t, "Id", got.Id, ItemID(7))
	check(t, "When", got.When, at("2024-01-02T03:04:05Z"))
	check(t, "Codes", got.Codes, []int32{1, 2})
	check(t, "Ids", got.Ids, []int64{3, 4})
	check(t, "Tags", got.Tags, []string{"a", "b"})
	check(t, "Since", got.Since, ptr(at("2024-05-06T07:08:09Z")))
	check(t, "Color", got.Color, ptr(Color("red")))
	check(t, "Size", got.Size, Size(9))
	check(t, "Ratio", got.Ratio, ptr(float32(1.5)))
	check(t, "Flag", got.Flag, ptr(true))
	check(t, "Empty", got.Empty, (*int64)(nil))
	check(t, "Doc", got.Doc, "{}")
	check(t, "Token", got.Token, []byte("hi"))
	check(t, "Blob", got.Blob, []byte("raw!"))
	check(t, "Blobref", got.Blobref, ptr(Blob("aGk=")))
	check(t, "Blobs", got.Blobs, [][]byte{[]byte("cd")})
	check(t, "Odd", got.Odd, ptr(int64(5)))
	check(t, "XCount", got.XCount, ptr(int64(12)))
	check(t, "XWhen", got.XWhen, at("2024-02-03T04:05:06Z"))
	check(t, "Session", got.Session, ptr(int64(42)))

	// The validator accepts a number wider than the field's format. The binder
	// refuses it in every location, naming the parameter and not the value.
	const wide = "9999999999"
	refused := map[string]func(*http.Request){
		"invalid query parameter: narrow":   func(r *http.Request) { r.URL.RawQuery += "&narrow=" + wide },
		"invalid header parameter: X-Small": func(r *http.Request) { r.Header.Set("X-Small", wide) },
		"invalid cookie parameter: small":   func(r *http.Request) { r.AddCookie(&http.Cookie{Name: "small", Value: wide}) },
		"invalid path parameter: codes":     func(r *http.Request) { r.URL.Path = "/items/7/2024-01-02T03:04:05Z/" + wide },
	}
	for message, spoil := range refused {
		r := request(target)
		spoil(r)
		_, err := binder.BindListItemsRequest(r)
		assert.EqualError(t, err, message)
	}
}

type (
	cycle        []cycle
	pointerCycle []*pointerCycle
	first        []second
	second       []first
	// An optional member as --no-pointers generates it.
	sparse struct {
		Active bool "json:\"active,omitempty\""
	}
)

// The conversion itself, for the shapes a request cannot easily produce.
func TestBindValue(t *testing.T) {
	type stamp time.Time
	type object struct{ A int64 }
	at := time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)

	tests := []struct {
		name  string
		field any // a zero value of the field's type
		value any
		want  any // nil when an error is expected
	}{
		{"absent", int64(0), nil, int64(0)},
		{"empty is no number pointer", (*int64)(nil), "", nil},
		{"empty into a string pointer", (*string)(nil), "", ptr("")},
		{"empty is no number", int64(0), "", nil},
		{"whole float", int64(0), float64(1000000), int64(1000000)},
		{"fraction into an integer", int64(0), 1.5, nil},
		{"two to the sixty third", int64(0), "9223372036854775808", nil},
		{"past int32", int32(0), int64(1) << 40, nil},
		{"huge unsigned", int64(0), uint64(1) << 63, nil},
		{"number into a string", "", int64(7), "7"},
		{"list into a string", "", []any{"a"}, nil},
		{"bool from text", false, "true", true},
		{"not a bool", false, "maybe", nil},
		{"named time", stamp{}, "2024-01-02T03:04:05Z", stamp(at)},
		{"not a time", time.Time{}, "soon", nil},
		{"not base64", []byte(nil), "!", nil},
		{"one value into a list", []int64(nil), int64(3), []int64{3}},
		{"strings into numbers", []int64(nil), []string{"1", "2"}, []int64{1, 2}},
		{"a bad item", []int64(nil), []any{"x"}, nil},
		{"object into a map", map[string]int64(nil), map[string]any{"a": int64(1)}, map[string]int64{"a": 1}},
		{"object into a struct", object{}, map[string]any{"A": int64(2)}, object{A: 2}},
		{"text that is JSON into a struct", object{}, "{\"A\":3}", object{A: 3}},
		{"text in another style into a struct", object{}, "A,3", object{}},
		{"a mistyped object is left unset", object{}, map[string]any{"A": "x"}, object{}},
		{"an unread optional object stays nil", (*object)(nil), "A,3", (*object)(nil)},
		{"map entries are converted", map[string]int64(nil), map[string]any{"a": "1"}, map[string]int64{"a": 1}},
		{"a map entry that cannot be read leaves the map", map[string]int64(nil), map[string]any{"a": "x"}, map[string]int64(nil)},
		{"exponent text", int64(0), "1e1", nil},
		{"hex float text", int64(0), "0x1p4", nil},
		{"decimal text", int64(0), "5.0", nil},
		{"a float of two to the sixty third", int64(0), math.Pow(2, 63), nil},
		{"a float past int32", int32(0), math.Pow(2, 40), nil},
		{"a large number into a string", "", 1e21, "1000000000000000000000"},
		{"a field of no readable kind", make(chan int), "x", nil},
		{"a zero member is still read", (*object)(nil), "{\"A\":0}", &object{}},
		{"a list of zero valued members is kept", []sparse(nil), []any{"{\"active\":false}", "{\"active\":true}"}, []sparse{{}, {Active: true}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			field := reflect.New(reflect.TypeOf(tt.field))
			err := bindValue(field.Interface(), tt.value)
			if tt.want == nil {
				assert.Error(t, err, "stored %#v", field.Elem().Interface())
				return
			}
			require.NoError(t, err)
			check(t, "field", field.Elem().Interface(), tt.want)
		})
	}

	var raw []byte
	require.NoError(t, bindPathValue(&raw, "aGk="))
	check(t, "bytes in a path are not a list", raw, []byte("hi"))

	// Where the parameter allows an empty value it stands for nothing, unless the
	// field is text.
	var number *int64
	require.NoError(t, bindEmptyAllowed(&number, ""))
	assert.Nil(t, number)
	var text *string
	require.NoError(t, bindEmptyAllowed(&text, ""))
	assert.Equal(t, ptr(""), text)
	require.NoError(t, bindEmptyAllowed(&number, "4"))
	assert.Equal(t, ptr(int64(4)), number)

	// An empty value is a value of text and of bytes, raw or not, and stands for
	// nothing in any other field.
	var bytes, plainBytes *[]byte
	require.NoError(t, bindEmptyAllowed(&bytes, ""))
	require.NoError(t, bindRawEmptyAllowed(&plainBytes, ""))
	assert.Equal(t, ptr([]byte{}), bytes)
	assert.Equal(t, ptr([]byte{}), plainBytes)
	require.NoError(t, bindRawEmptyAllowed(&plainBytes, "hi!"))
	assert.Equal(t, ptr([]byte("hi!")), plainBytes)
	var odd *int64
	require.NoError(t, bindRawEmptyAllowed(&odd, ""))
	assert.Nil(t, odd)

	// A path segment is never absent, so an empty one is no number or list.
	for _, field := range []any{new(int64), new(float64), new(bool), new(time.Time), new([]int64), new([]string)} {
		assert.Error(t, bindPathValue(field, ""), "%T", field)
	}
	empty := "x"
	require.NoError(t, bindPathValue(&empty, ""))
	check(t, "an empty string segment", empty, "")

	var plain *[]byte
	require.NoError(t, bindRaw(&plain, "hi!"))
	check(t, "raw bytes", plain, ptr([]byte("hi!")))
}

type capture struct {
	UnimplementedServer
	got *ListItemsRequest
}

func (c *capture) ListItems(_ context.Context, req *ListItemsRequest) (*http.Response, error) {
	c.got = req
	return nil, nil
}

func TestRouter(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithFilePath("spec.yaml"))
	require.NoError(t, err)
	server := &capture{}
	router, err := NewServerRouter(server, parsed)
	require.NoError(t, err)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, request(target))
	require.NotNil(t, server.got, "not called: %d %s", w.Code, w.Body)
	check(t, "Id", server.got.Id, ItemID(7))
	check(t, "When", server.got.When.UTC().Format(time.RFC3339), "2024-01-02T03:04:05Z")
	check(t, "Codes", server.got.Codes, []int32{1, 2})

	for _, bad := range []string{"/items/x/2024-01-02T03:04:05Z/1", "/items/7/soon/1", "/items/7/2024-01-02T03:04:05Z/1,9999999999"} {
		w = httptest.NewRecorder()
		router.ServeHTTP(w, request(bad))
		check(t, bad, w.Code, http.StatusBadRequest)
	}
}
`), 0o600))
	goInModule(t, dir, "test", "./...")
}

// A router generated without the response helpers declares the writers it calls,
// and one generated with them does not declare them twice.
func TestGeneratedRouterDeclaresItsWriters(t *testing.T) {
	for _, framework := range []string{"stdlib", "chi"} {
		alone := goFiles(generateFromSpec(t, bindSpec3, WithServer(true), WithServerRouter(framework)))
		assert.Contains(t, alone["server_router.go"], "func WriteError(", framework)
		assert.Contains(t, alone["server_router.go"], "func WriteJSON(", framework)

		with := goFiles(generateFromSpec(t, bindSpec3, WithServer(true), WithServerRouter(framework), WithServerResponses(true)))
		assert.NotContains(t, with["server_router.go"], "func WriteError(", framework)
		assert.NotContains(t, with["server_router.go"], "func WriteJSON(", framework)
	}
}

// A field type that cannot hold every value its parameter admits is left unset
// for the others, and does not fail a request the validator accepts.
func TestGeneratedBinderToleratesWideParameters(t *testing.T) {
	spec := `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a:
    get:
      operationId: getA
      parameters:
        - {name: either, in: query, schema: {type: [integer, string]}}
        - {name: list, in: query, schema: {type: array, items: {type: [number, boolean]}}}
        - {name: maybe, in: query, schema: {type: [integer, "null"]}}
      responses: {"204": {description: ok}}
`
	binder := goFiles(generateFromSpec(t, spec, WithServer(true), WithServerBinder(true)))["server_binder.go"]
	assert.Contains(t, binder, `_ = bindValue(&req.Either, v)`)
	assert.Contains(t, binder, `_ = bindValue(&req.List, v)`)
	// Null beside one type is still one type.
	assert.Contains(t, binder, `if err := bindValue(&req.Maybe, v); err != nil`)

	nested := goFiles(generateFromSpec(t, bindSpec2, WithServer(true), WithServerBinder(true)))["server_binder.go"]
	assert.Contains(t, nested, `_ = bindValue(&req.Nested, v)`)

	// A router does not refuse a path value the binder would leave unset.
	path := `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a/{u}:
    get:
      operationId: getA
      parameters:
        - {name: u, in: path, required: true, schema: {type: [integer, string]}}
      responses: {"204": {description: ok}}
`
	for framework, binding := range map[string]string{"stdlib": `_ = bindPathValue(&srvReq.U, PathParam(req, "u"))`, "chi": `_ = bindChiPathParam(&srvReq.U, req, "u", bindPathValue)`} {
		router := goFiles(generateFromSpec(t, path, WithServer(true), WithServerRouter(framework)))["server_router.go"]
		assert.Contains(t, router, binding, framework)
		assert.NotContains(t, router, "invalid path parameter: u", framework)
	}
}

// A recursive array schema generates a list type that holds itself. A request
// for it is answered, and the process lives.
func TestGeneratedRouterSurvivesRecursiveArray(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping compile check in short mode")
	}
	spec := `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /s/{v}:
    get:
      operationId: getS
      parameters:
        - {name: v, in: path, required: true, schema: {$ref: '#/components/schemas/Cyc'}}
      responses: {"204": {description: ok}}
components:
  schemas:
    Cyc: {type: array, items: {$ref: '#/components/schemas/Cyc'}}
`
	result := generateFromSpec(t, spec, WithTypes(true), WithServer(true), WithServerRouter("stdlib"))
	dir := writeServerModule(t, result)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "spec.yaml"), []byte(spec), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "cycle_test.go"), []byte(`package api

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCycle(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithFilePath("spec.yaml"))
	require.NoError(t, err)
	router, err := NewServerRouter(&UnimplementedServer{}, parsed)
	require.NoError(t, err)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/s/1", nil))
	assert.Equal(t, http.StatusBadRequest, w.Code)
}
`), 0o600))
	goInModule(t, dir, "test", "./...")
}

// The converter's file has a name no operation group can take.
func TestGeneratedParamValuesFileIsNotAGroupFile(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping compile check in short mode")
	}
	spec := `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /a:
    get: {operationId: getA, tags: [param values], responses: {"204": {description: ok}}}
  /b:
    get: {operationId: getB, tags: [other], responses: {"204": {description: ok}}}
`
	result := generateFromSpec(t, spec, WithTypes(true), WithServer(true), WithServerBinder(true),
		WithMaxLinesPerFile(1), WithMaxOperationsPerFile(1))
	assert.NotNil(t, result.GetFile("param_values.go"))
	goInModule(t, writeServerModule(t, result), "build", "./...")
}

// Format binary and a refusal reach every location, in the binder and in both
// routers, for each version.
func TestGeneratedBindCallsByLocation(t *testing.T) {
	specs := map[string]string{
		"3.0": `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /a/{p}:
    get:
      operationId: getA
      parameters:
        - {name: p, in: path, required: true, schema: {type: string, format: binary}}
        - {name: q, in: query, schema: {type: string, format: binary}}
        - {name: h, in: header, schema: {type: string, format: binary}}
        - {name: c, in: cookie, schema: {type: string, format: binary}}
        - {name: e, in: query, allowEmptyValue: true, schema: {type: integer}}
      responses: {"204": {description: ok}}
`,
		"3.0 map values": `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /a/{p}:
    get:
      operationId: getA
      parameters:
        - {name: p, in: path, required: true, schema: {type: string, format: binary}}
        - {name: q, in: query, style: deepObject, explode: true, schema: {type: object, additionalProperties: {type: string, format: binary}}}
        - {name: h, in: header, schema: {type: object, additionalProperties: {type: array, items: {type: string, format: binary}}}}
        - {name: c, in: cookie, schema: {$ref: '#/components/schemas/Blobs'}}
        - {name: e, in: query, allowEmptyValue: true, schema: {type: integer}}
      responses: {"204": {description: ok}}
components:
  schemas:
    Blobs: {type: object, additionalProperties: {type: string, format: binary}}
`,
		"2.0": `
swagger: "2.0"
info: {title: T, version: "1"}
paths:
  /a/{p}:
    get:
      operationId: getA
      parameters:
        - {name: p, in: path, required: true, type: string, format: binary}
        - {name: q, in: query, type: string, format: binary}
        - {name: h, in: header, type: string, format: binary}
        - {name: c, in: query, type: array, items: {type: string, format: binary}}
        - {name: e, in: query, allowEmptyValue: true, type: integer}
        - {name: b, in: query, allowEmptyValue: true, type: string, format: binary}
      responses: {"204": {description: ok}}
`,
	}
	for version, spec := range specs {
		t.Run(version, func(t *testing.T) {
			for framework, binding := range map[string]string{
				"stdlib": `bindRawPathValue(&srvReq.P, PathParam(req, "p"))`,
				"chi":    `bindChiPathParam(&srvReq.P, req, "p", bindRawPathValue)`,
			} {
				files := goFiles(generateFromSpec(t, spec, WithServer(true), WithServerBinder(true), WithServerRouter(framework)))
				assert.Contains(t, files["server_router.go"], binding, framework)
				binder := files["server_binder.go"]
				for _, field := range []string{"P", "Q", "H", "C"} {
					assert.Contains(t, binder, "if err := bindRaw(&req."+field+", v); err != nil {", framework)
				}
				assert.Contains(t, binder, "if err := bindEmptyAllowed(&req.E, v); err != nil {", framework)
				refusals := 5
				if strings.Contains(spec, "name: b, in: query") {
					assert.Contains(t, binder, "if err := bindRawEmptyAllowed(&req.B, v); err != nil {", framework)
					refusals++
				}
				assert.Equal(t, refusals, strings.Count(binder, "return nil, &BindingError{Message:"), "every location refuses")
			}
		})
	}
}
