package generator

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

const chiPathSpec3 = `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /files/{name}/{id}:
    get:
      operationId: getFile
      parameters:
        - {name: name, in: path, required: true, schema: {type: string}}
        - {name: id, in: path, required: true, schema: {type: integer}}
      responses: {"204": {description: ok}}
  /binary/{data}:
    get:
      operationId: getBinary
      parameters:
        - {name: data, in: path, required: true, schema: {type: string, format: binary}}
      responses: {"204": {description: ok}}
`

const chiPathSpec2 = `
swagger: "2.0"
info: {title: T, version: "1"}
paths:
  /files/{name}/{id}:
    get:
      operationId: getFile
      parameters:
        - {name: name, in: path, required: true, type: string}
        - {name: id, in: path, required: true, type: integer}
      responses: {"204": {description: ok}}
  /binary/{data}:
    get:
      operationId: getBinary
      parameters:
        - {name: data, in: path, required: true, type: string, format: binary}
      responses: {"204": {description: ok}}
`

// Chi is a dependency of the generated router, not of oastools itself.
const chiPathModule = "github.com/go-chi/chi/v5@v5.5.0"

const chiPathTest = `package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type capture struct {
	received chan *GetFileRequest
	receivedBinary chan *GetBinaryRequest
}

func (c *capture) GetFile(_ context.Context, req *GetFileRequest) (*http.Response, error) {
	c.received <- req
	return nil, nil
}

func (c *capture) GetBinary(_ context.Context, req *GetBinaryRequest) (*http.Response, error) {
	c.receivedBinary <- req
	return nil, nil
}

func TestRoundTrip(t *testing.T) {
	server := &capture{received: make(chan *GetFileRequest, 1)}
	httpServer := httptest.NewServer(NewChiRouter(server))
	defer httpServer.Close()
	client, err := NewClient(httpServer.URL)
	require.NoError(t, err)

	for _, tc := range []struct {
		name string
		raw bool
	}{
		{"plain", false},
		{"user@example.com", true},
		{"a,b", true},
		{"a+b", true},
		{"a:b", true},
		{"a/b", true},
		{"50%", false},
		{"%41", false},
		{"a%2Fb", false},
		{"caf\u00e9", false},
		{"a b", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := client.GetFile(context.Background(), tc.name, 7)
			require.NoError(t, err)
			select {
			case got := <-server.received:
				assert.Equal(t, tc.name, got.Name)
				assert.EqualValues(t, 7, got.Id)
				assert.Equal(t, tc.raw, got.HTTPRequest.URL.RawPath != "")
			default:
				t.Fatal("server was not called")
			}
		})
	}
}

func TestStripSlashesPathValues(t *testing.T) {
	for _, mounted := range []bool{false, true} {
		name := "direct"
		if mounted {
			name = "mounted"
		}
		t.Run(name, func(t *testing.T) {
			server := &capture{received: make(chan *GetFileRequest, 1)}
			var router http.Handler = NewChiRouter(server, WithMiddleware(middleware.StripSlashes))
			prefix := ""
			if mounted {
				parent := chi.NewRouter()
				parent.Mount("/api", router)
				router = parent
				prefix = "/api"
			}
			for _, tc := range []struct {
				path string
				want string
				raw  bool
			}{
				{"/files/%2541/%37/", "%41", true},
				{"/files/50%25/%37/", "50%", true},
				{"/files/a%2Fb/%37/", "a/b", true},
				{"/files/%2541/7/", "%41", false},
				{"/files/ordinary/7/", "ordinary", false},
				{"/files/%2541/%37", "%41", true},
			} {
				t.Run(tc.path, func(t *testing.T) {
					r := httptest.NewRequest(http.MethodGet, prefix+tc.path, nil)
					require.Equal(t, tc.raw, r.URL.RawPath != "")
					w := httptest.NewRecorder()
					router.ServeHTTP(w, r)
					require.Equal(t, http.StatusOK, w.Code, w.Body.String())
					select {
					case got := <-server.received:
						assert.Equal(t, tc.want, got.Name)
						assert.EqualValues(t, 7, got.Id)
					default:
						t.Fatal("server was not called")
					}
				})
			}
		})
	}
}

func TestNoncanonicalAndInvalidPath(t *testing.T) {
	server := &capture{
		received: make(chan *GetFileRequest, 1),
		receivedBinary: make(chan *GetBinaryRequest, 1),
	}
	router := NewChiRouter(server)

	// When RawPath is present, both a noncanonical escape and an escaped
	// literal percent need exactly one decoding pass before binding.
	r := httptest.NewRequest(http.MethodGet, "/files/%61%2541/%37", nil)
	require.NotEmpty(t, r.URL.RawPath)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, r)
	require.Equal(t, http.StatusOK, w.Code)
	select {
	case got := <-server.received:
		assert.Equal(t, "a%41", got.Name)
		assert.EqualValues(t, 7, got.Id)
	default:
		t.Fatal("server was not called")
	}

	// A literal '+' stays '+' even when other escapes force RawPath.
	r = httptest.NewRequest(http.MethodGet, "/files/a+%62/7", nil)
	require.NotEmpty(t, r.URL.RawPath)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, r)
	require.Equal(t, http.StatusOK, w.Code)
	select {
	case got := <-server.received:
		assert.Equal(t, "a+b", got.Name)
	default:
		t.Fatal("server was not called")
	}

	r = httptest.NewRequest(http.MethodGet, "/binary/a%2Bb", nil)
	require.NotEmpty(t, r.URL.RawPath)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, r)
	require.Equal(t, http.StatusOK, w.Code)
	select {
	case got := <-server.receivedBinary:
		assert.Equal(t, []byte("a+b"), got.Data)
	default:
		t.Fatal("binary handler was not called")
	}

	// A manually supplied malformed RawPath is not produced by net/http's
	// request parser, but the generated router must not pass it to a handler.
	r = httptest.NewRequest(http.MethodGet, "/files/name/7", nil)
	r.URL.RawPath = "/files/%ZZ/7"
	w = httptest.NewRecorder()
	router.ServeHTTP(w, r)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	require.Empty(t, server.received)

	// Decoding does not make invalid numeric parameters valid.
	r = httptest.NewRequest(http.MethodGet, "/files/name/%78", nil)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, r)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	require.Empty(t, server.received)
}
`

func TestGeneratedChiRouterPathValues(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping generated module check in short mode")
	}
	for version, spec := range map[string]string{"2.0": chiPathSpec2, "3.0": chiPathSpec3} {
		t.Run(version, func(t *testing.T) {
			result := generateFromSpec(t, spec, WithTypes(true), WithClient(true), WithServer(true), WithServerRouter("chi"))
			dir := writeServerModule(t, result)
			goInModule(t, dir, "mod", "edit", "-require="+chiPathModule)
			require.NoError(t, os.WriteFile(filepath.Join(dir, "chi_path_test.go"), []byte(chiPathTest), 0o600))
			goInModule(t, dir, "test", "./...")
		})
	}
}

func TestGeneratedChiRouterOmitsUnusedPathBinder(t *testing.T) {
	spec := `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /health:
    get:
      operationId: health
      responses: {"204": {description: ok}}
`
	router := goFiles(generateFromSpec(t, spec, WithServer(true), WithServerRouter("chi")))["server_router.go"]
	require.NotContains(t, router, `"net/url"`)
	require.NotContains(t, router, "bindChiPathParam")
	require.NotContains(t, router, "preserveChiRawPath")
}
