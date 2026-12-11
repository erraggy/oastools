package builder

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/erraggy/oastools/validator"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// querySchema is written inline, so request validation applies it.
func querySchema() *parser.Schema {
	return &parser.Schema{
		Type:       "object",
		Required:   []string{"term"},
		Properties: map[string]*parser.Schema{"term": {Type: "string"}},
	}
}

func TestServerQueryMethod(t *testing.T) {
	for _, mode := range serverValidationModes {
		t.Run(mode.name, func(t *testing.T) {
			srv := NewServerBuilder(parser.OASVersion320, mode.opts...).SetTitle("t").SetVersion("1")
			srv.AddOperation("QUERY", "/search",
				WithOperationID("search"),
				WithRequestBodyRawSchema("application/json", querySchema(), WithRequired(true)),
				WithResponse(http.StatusOK, struct{}{}),
			)
			var got []byte
			srv.HandleFunc("QUERY", "/search", func(w http.ResponseWriter, r *http.Request) {
				got, _ = io.ReadAll(r.Body)
				w.WriteHeader(http.StatusOK)
			})
			result, err := srv.BuildServer()
			require.NoError(t, err)

			req := httptest.NewRequest("QUERY", "/search", strings.NewReader(`{"term":"rex"}`))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			result.Handler.ServeHTTP(rec, req)
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			assert.Equal(t, `{"term":"rex"}`, string(got))
		})
	}

	t.Run("an invalid body is refused by validation", func(t *testing.T) {
		srv := NewServerBuilder(parser.OASVersion320).SetTitle("t").SetVersion("1")
		srv.AddOperation("QUERY", "/search",
			WithOperationID("search"),
			WithRequestBodyRawSchema("application/json", querySchema(), WithRequired(true)),
			WithResponse(http.StatusOK, struct{}{}),
		)
		called := false
		srv.HandleFunc("QUERY", "/search", func(w http.ResponseWriter, _ *http.Request) {
			called = true
			w.WriteHeader(http.StatusOK)
		})
		result, err := srv.BuildServer()
		require.NoError(t, err)

		req := httptest.NewRequest("QUERY", "/search", strings.NewReader(`{"term":5}`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		result.Handler.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
		assert.False(t, called)
	})
}

func buildPurgeServer(t *testing.T, opts ...ServerBuilderOption) *ServerResult {
	t.Helper()
	srv := NewServerBuilder(parser.OASVersion320, opts...).SetTitle("t").SetVersion("1")
	ok := func(_ context.Context, _ *Request) Response { return JSON(http.StatusOK, map[string]string{}) }
	srv.AddOperation(http.MethodGet, "/items", WithOperationID("list"), WithResponse(http.StatusOK, struct{}{}), WithHandler(ok))
	srv.AddOperation("QUERY", "/items", WithOperationID("query"), WithResponse(http.StatusOK, struct{}{}), WithHandler(ok))
	srv.AddOperation("PURGE", "/items", WithOperationID("purge"), WithResponse(http.StatusOK, struct{}{}), WithHandler(ok))
	result, err := srv.BuildServer()
	require.NoError(t, err)
	return result
}

func TestServerCustomMethod(t *testing.T) {
	for _, mode := range serverValidationModes {
		t.Run(mode.name, func(t *testing.T) {
			result := buildPurgeServer(t, mode.opts...)

			rec := httptest.NewRecorder()
			result.Handler.ServeHTTP(rec, httptest.NewRequest("PURGE", "/items", nil))
			assert.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

			rec = httptest.NewRecorder()
			result.Handler.ServeHTTP(rec, httptest.NewRequest("purge", "/items", nil))
			assert.Equal(t, http.StatusMethodNotAllowed, rec.Code, "a custom method matches with its own capitalization only")
			assert.Equal(t, "GET, PURGE, QUERY", rec.Header().Get("Allow"))
		})
	}
}

func TestServerCustomMethodDocument(t *testing.T) {
	result := buildPurgeServer(t)
	doc, ok := result.Spec.(*parser.OAS3Document)
	require.True(t, ok)
	item := doc.Paths["/items"]
	require.NotNil(t, item)
	require.NotNil(t, item.AdditionalOperations["PURGE"])
	assert.Equal(t, "purge", item.AdditionalOperations["PURGE"].OperationID)
	assert.NotNil(t, item.Query)

	vr, err := validator.New().ValidateParsed(*result.ParseResult)
	require.NoError(t, err)
	assert.True(t, vr.Valid, "%v", vr.Errors)
	assert.Empty(t, vr.Errors)

	data, err := json.Marshal(doc)
	require.NoError(t, err)
	assert.Contains(t, string(data), `"additionalOperations":{"PURGE":`)

	for _, format := range []string{"json", "yaml"} {
		t.Run(format, func(t *testing.T) {
			b := New(parser.OASVersion320).SetTitle("t").SetVersion("1")
			b.AddOperation("PURGE", "/items", WithOperationID("purge"), WithResponse(http.StatusOK, struct{}{}))
			var out []byte
			var err error
			if format == "json" {
				out, err = b.MarshalJSON()
			} else {
				out, err = b.MarshalYAML()
			}
			require.NoError(t, err)
			assert.Contains(t, string(out), "additionalOperations")

			parsed, err := parser.ParseWithOptions(parser.WithBytes(out))
			require.NoError(t, err)
			require.Empty(t, parsed.Errors)
			vr, err := validator.New().ValidateParsed(*parsed)
			require.NoError(t, err)
			assert.True(t, vr.Valid, "%v", vr.Errors)
			item := parsed.Document.(*parser.OAS3Document).Paths["/items"]
			require.NotNil(t, item.AdditionalOperations["PURGE"])
			assert.Equal(t, "purge", item.AdditionalOperations["PURGE"].OperationID)
		})
	}
}

func TestServerLowercaseMethodSpellings(t *testing.T) {
	tests := []struct {
		name   string
		method string
		setup  func(srv *ServerBuilder, h HandlerFunc)
	}{
		{
			name:   "AddOperation get with WithHandler",
			method: http.MethodGet,
			setup: func(srv *ServerBuilder, h HandlerFunc) {
				srv.AddOperation("get", "/x", WithOperationID("x"), WithResponse(http.StatusOK, struct{}{}), WithHandler(h))
			},
		},
		{
			name:   "AddOperation post with WithHandlerFunc",
			method: http.MethodPost,
			setup: func(srv *ServerBuilder, h HandlerFunc) {
				srv.AddOperation("post", "/x", WithOperationID("x"), WithResponse(http.StatusOK, struct{}{}),
					WithHandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						h(r.Context(), nil)
						w.WriteHeader(http.StatusOK)
					}))
			},
		},
		{
			name:   "Handle query",
			method: "QUERY",
			setup: func(srv *ServerBuilder, h HandlerFunc) {
				srv.AddOperation("QUERY", "/x", WithOperationID("x"), WithResponse(http.StatusOK, struct{}{}))
				srv.Handle("query", "/x", h)
			},
		},
		{
			name:   "HandleFunc delete",
			method: http.MethodDelete,
			setup: func(srv *ServerBuilder, h HandlerFunc) {
				srv.AddOperation(http.MethodDelete, "/x", WithOperationID("x"), WithResponse(http.StatusOK, struct{}{}))
				srv.HandleFunc("delete", "/x", func(w http.ResponseWriter, r *http.Request) {
					h(r.Context(), nil)
					w.WriteHeader(http.StatusOK)
				})
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := NewServerBuilder(parser.OASVersion320).SetTitle("t").SetVersion("1")
			called := false
			tt.setup(srv, func(_ context.Context, _ *Request) Response {
				called = true
				return JSON(http.StatusOK, map[string]string{})
			})
			result, err := srv.BuildServer()
			require.NoError(t, err)

			rec := httptest.NewRecorder()
			result.Handler.ServeHTTP(rec, httptest.NewRequest(tt.method, "/x", nil))
			assert.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			assert.True(t, called)
		})
	}
}

func TestBuilder_SetOperationMethodOutcomes(t *testing.T) {
	tests := []struct {
		name    string
		version parser.OASVersion
		method  string
		wantErr string
		check   func(t *testing.T, item *parser.PathItem)
	}{
		{name: "mixed case Get", version: parser.OASVersion320, method: "Get", wantErr: "unsupported HTTP method: Get"},
		{name: "mixed case Query", version: parser.OASVersion320, method: "Query", wantErr: "unsupported HTTP method: Query"},
		{name: "not a token", version: parser.OASVersion320, method: "BAD METHOD", wantErr: "unsupported HTTP method: BAD METHOD"},
		{name: "empty", version: parser.OASVersion320, method: "", wantErr: "unsupported HTTP method: "},
		{name: "custom at 3.1", version: parser.OASVersion310, method: "PURGE", wantErr: "HTTP method PURGE requires OAS version 3.2.0 or later"},
		{name: "custom at 2.0", version: parser.OASVersion20, method: "PURGE", wantErr: "HTTP method PURGE requires OAS version 3.2.0 or later"},
		{
			name: "CONNECT at 3.2 is custom", version: parser.OASVersion320, method: "CONNECT",
			check: func(t *testing.T, item *parser.PathItem) {
				require.NotNil(t, item.AdditionalOperations["CONNECT"])
				assert.Equal(t, "op", item.AdditionalOperations["CONNECT"].OperationID)
			},
		},
		{
			name: "lowercase custom kept as written", version: parser.OASVersion320, method: "purge",
			check: func(t *testing.T, item *parser.PathItem) {
				require.NotNil(t, item.AdditionalOperations["purge"])
				assert.Nil(t, item.AdditionalOperations["PURGE"])
			},
		},
		{
			name: "lowercase fixed field", version: parser.OASVersion320, method: "get",
			check: func(t *testing.T, item *parser.PathItem) {
				require.NotNil(t, item.Get)
				assert.Empty(t, item.AdditionalOperations)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := New(tt.version).SetTitle("t").SetVersion("1")
			b.AddOperation(tt.method, "/x", WithOperationID("op"), WithResponse(http.StatusOK, struct{}{}))
			item := b.paths["/x"]
			require.NotNil(t, item)
			if tt.wantErr != "" {
				require.Len(t, b.errors, 1)
				assert.Contains(t, b.errors[0].Error(), tt.wantErr)
				assert.Empty(t, item.AdditionalOperations, "nothing is written")
				for method, op := range parser.GetOperations(item, parser.OASVersion320) {
					assert.Nil(t, op, "nothing is written at %s", method)
				}
				return
			}
			require.Empty(t, b.errors)
			tt.check(t, item)
		})
	}
}

func TestBuilder_AddWebhookCustomMethod(t *testing.T) {
	b := New(parser.OASVersion320).SetTitle("t").SetVersion("1")
	b.AddWebhook("itemPurged", "PURGE", WithOperationID("onPurge"), WithResponse(http.StatusOK, struct{}{}))
	require.Empty(t, b.errors)
	doc, err := b.BuildOAS3()
	require.NoError(t, err)
	item := doc.Webhooks["itemPurged"]
	require.NotNil(t, item)
	require.NotNil(t, item.AdditionalOperations["PURGE"])
	assert.Equal(t, "onPurge", item.AdditionalOperations["PURGE"].OperationID)

	b31 := New(parser.OASVersion310).SetTitle("t").SetVersion("1")
	b31.AddWebhook("itemPurged", "PURGE", WithOperationID("onPurge"), WithResponse(http.StatusOK, struct{}{}))
	require.Len(t, b31.errors, 1)
	assert.Contains(t, b31.errors[0].Error(), "3.2.0")
}

func TestServerLowercaseCustomMethod(t *testing.T) {
	srv := NewServerBuilder(parser.OASVersion320, WithoutValidation()).SetTitle("t").SetVersion("1")
	srv.AddOperation("purge", "/items", WithOperationID("purge"), WithResponse(http.StatusOK, struct{}{}),
		WithHandler(func(_ context.Context, _ *Request) Response { return JSON(http.StatusOK, map[string]string{}) }))
	result, err := srv.BuildServer()
	require.NoError(t, err)

	rec := httptest.NewRecorder()
	result.Handler.ServeHTTP(rec, httptest.NewRequest("purge", "/items", nil))
	assert.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	rec = httptest.NewRecorder()
	result.Handler.ServeHTTP(rec, httptest.NewRequest("PURGE", "/items", nil))
	assert.Equal(t, http.StatusMethodNotAllowed, rec.Code)
	assert.Equal(t, "purge", rec.Header().Get("Allow"))
}

// serverFromDocument builds a server over a document written by hand, which can
// hold what AddOperation refuses.
func serverFromDocument(t *testing.T, openapi string, item *parser.PathItem) http.Handler {
	t.Helper()
	doc := &parser.OAS3Document{
		OpenAPI: openapi,
		Info:    &parser.Info{Title: "t", Version: "1"},
		Paths:   parser.Paths{"/items": item},
	}
	result, err := FromBuilder(FromDocument(doc), WithoutValidation()).BuildServer()
	require.NoError(t, err)
	return result.Handler
}

func documentOperation(id string) *parser.Operation {
	return &parser.Operation{
		OperationID: id,
		Responses:   &parser.Responses{Codes: map[string]*parser.Response{"200": {Description: "ok"}}},
	}
}

func TestServerRoutesOnlyWhatTheVersionDefines(t *testing.T) {
	item := func() *parser.PathItem {
		return &parser.PathItem{
			Get:                  documentOperation("list"),
			Query:                documentOperation("query"),
			AdditionalOperations: map[string]*parser.Operation{"PURGE": documentOperation("purge")},
		}
	}
	tests := []struct {
		openapi string
		allow   string
	}{
		{"3.1.0", "GET"},
		{"3.2.0", "GET, PURGE, QUERY"},
	}
	for _, tt := range tests {
		t.Run(tt.openapi, func(t *testing.T) {
			h := serverFromDocument(t, tt.openapi, item())
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/items", nil))
			require.Equal(t, http.StatusMethodNotAllowed, rec.Code)
			assert.Equal(t, tt.allow, rec.Header().Get("Allow"))
		})
	}
}

func TestServerDoesNotRouteACustomKeyNamingAFixedMethod(t *testing.T) {
	h := serverFromDocument(t, "3.2.0", &parser.PathItem{
		Post: documentOperation("create"),
		AdditionalOperations: map[string]*parser.Operation{
			"GET":   documentOperation("upper"),
			"Get":   documentOperation("mixed"),
			"bad m": documentOperation("space"),
		},
	})
	for _, method := range []string{"GET", "Get"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(method, "/items", nil))
		assert.Equal(t, http.StatusMethodNotAllowed, rec.Code, method)
		assert.Equal(t, "POST", rec.Header().Get("Allow"), method)
	}
}

func TestServerRoutesOAS2Document(t *testing.T) {
	doc := &parser.OAS2Document{
		Swagger: "2.0",
		Info:    &parser.Info{Title: "t", Version: "1"},
		Paths: parser.Paths{"/items": &parser.PathItem{
			Get:   documentOperation("list"),
			Trace: documentOperation("trace"),
			Query: documentOperation("query"),
		}},
	}
	result, err := FromBuilder(FromOAS2Document(doc), WithoutValidation()).BuildServer()
	require.NoError(t, err)

	rec := httptest.NewRecorder()
	result.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodTrace, "/items", nil))
	require.Equal(t, http.StatusMethodNotAllowed, rec.Code, "OAS 2.0 has no trace field")
	assert.Equal(t, "GET", rec.Header().Get("Allow"))
}

func TestServerHandleRefusesAMethodNoRouteAnswers(t *testing.T) {
	ok := func(_ context.Context, _ *Request) Response { return JSON(http.StatusOK, map[string]string{}) }
	tests := []struct {
		name   string
		method string
	}{
		{name: "fixed method in mixed case", method: "Post"},
		{name: "not a token", method: "BAD METHOD"},
		{name: "empty", method: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := NewServerBuilder(parser.OASVersion320).SetTitle("t").SetVersion("1")
			srv.AddOperation(http.MethodPost, "/items", WithOperationID("create"), WithResponse(http.StatusOK, struct{}{}))
			srv.Handle(tt.method, "/items", ok)
			_, err := srv.BuildServer()
			require.Error(t, err)
			assert.Contains(t, err.Error(), "unsupported HTTP method: "+tt.method)
		})
	}

	t.Run("AddOperation reports the method once", func(t *testing.T) {
		srv := NewServerBuilder(parser.OASVersion320).SetTitle("t").SetVersion("1")
		srv.AddOperation("Post", "/items", WithResponse(http.StatusOK, struct{}{}), WithHandler(ok))
		_, err := srv.BuildServer()
		require.Error(t, err)
		assert.Equal(t, 1, strings.Count(err.Error(), "unsupported HTTP method: Post"), err.Error())
	})
}

func TestServerHandleErrorStaysOutOfTheDocument(t *testing.T) {
	ok := func(_ context.Context, _ *Request) Response { return JSON(http.StatusOK, map[string]string{}) }
	b := New(parser.OASVersion320).SetTitle("t").SetVersion("1")
	b.AddOperation(http.MethodGet, "/items", WithResponse(http.StatusOK, struct{}{}))

	refused := FromBuilder(b)
	refused.Handle("Get", "/items", ok)
	refused.Handle("Get", "/items", ok)
	_, err := refused.BuildServer()
	require.Error(t, err)
	assert.Equal(t, 1, strings.Count(err.Error(), "unsupported HTTP method: Get"), err.Error())

	_, err = b.BuildOAS3()
	require.NoError(t, err, "a refused handler is no fault of the document")

	_, err = FromBuilder(b).BuildServer()
	require.NoError(t, err, "another server over the same builder is unaffected")

	b.AddOperation("BAD METHOD", "/items")
	_, err = refused.BuildServer()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unsupported HTTP method: BAD METHOD")
	assert.Contains(t, err.Error(), "unsupported HTTP method: Get", "a document error must not hide the refused handler")
}
