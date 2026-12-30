package builder

import (
	"net/http"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuilderRejectsInvalidExtensionKeys(t *testing.T) {
	cases := []struct {
		name      string
		key       string
		component ComponentType
		add       func(*Builder, string)
	}{
		{"operation", "summary", ComponentOperation, func(b *Builder, key string) {
			b.AddOperation(http.MethodPost, "/items",
				WithSummary("Original"), WithOperationExtension(key, "replacement"),
				WithResponse(http.StatusOK, struct{}{}))
		}},
		{"request body", "in", ComponentRequestBody, func(b *Builder, key string) {
			b.AddOperation(http.MethodPost, "/items",
				WithRequestBody("application/json", struct{}{}, WithRequestBodyExtension(key, "query")),
				WithResponse(http.StatusOK, struct{}{}))
		}},
		{"parameter", "in", ComponentParameter, func(b *Builder, key string) {
			b.AddOperation(http.MethodPost, "/items",
				WithQueryParam("q", "", WithParamExtension(key, "header")),
				WithResponse(http.StatusOK, struct{}{}))
		}},
		{"response", "description", ComponentResponse, func(b *Builder, key string) {
			b.AddOperation(http.MethodPost, "/items",
				WithResponse(http.StatusOK, struct{}{}, WithResponseExtension(key, "replacement")))
		}},
		{"reusable parameter", "name", ComponentParameter, func(b *Builder, key string) {
			b.AddParameter("Limit", parser.ParamInQuery, "limit", 1, WithParamExtension(key, "replacement"))
		}},
		{"reusable response", "description", ComponentResponse, func(b *Builder, key string) {
			b.AddResponse("Shared", "Original", struct{}{}, WithResponseExtension(key, "replacement"))
		}},
		{"form parameter", "in", ComponentParameter, func(b *Builder, key string) {
			b.AddOperation(http.MethodPost, "/items",
				WithFormParam("q", "", WithParamExtension(key, "header")),
				WithResponse(http.StatusOK, struct{}{}))
		}},
		{"file parameter", "in", ComponentParameter, func(b *Builder, key string) {
			b.AddOperation(http.MethodPost, "/items", WithFileParam("file", WithParamExtension(key, "header")),
				WithResponse(http.StatusOK, struct{}{}))
		}},
		{"empty key", "", ComponentOperation, func(b *Builder, key string) {
			b.AddOperation(http.MethodPost, "/items", WithOperationExtension(key, true), WithResponse(http.StatusOK, struct{}{}))
		}},
		{"uppercase prefix", "X-custom", ComponentOperation, func(b *Builder, key string) {
			b.AddOperation(http.MethodPost, "/items", WithOperationExtension(key, true), WithResponse(http.StatusOK, struct{}{}))
		}},
		{"missing hyphen", "xfoo", ComponentOperation, func(b *Builder, key string) {
			b.AddOperation(http.MethodPost, "/items", WithOperationExtension(key, true), WithResponse(http.StatusOK, struct{}{}))
		}},
		{"underscore prefix", "x_custom", ComponentOperation, func(b *Builder, key string) {
			b.AddOperation(http.MethodPost, "/items", WithOperationExtension(key, true), WithResponse(http.StatusOK, struct{}{}))
		}},
	}
	for _, version := range []parser.OASVersion{parser.OASVersion20, parser.OASVersion303, parser.OASVersion310, parser.OASVersion320} {
		t.Run(version.String(), func(t *testing.T) {
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					b := New(version).SetTitle("Test").SetVersion("1.0.0")
					tc.add(b, tc.key)

					_, err := b.BuildResult()
					var errs BuilderErrors
					if assert.ErrorAs(t, err, &errs) {
						require.Len(t, errs, 1)
						assert.Equal(t, tc.component, errs[0].Component)
						assert.Equal(t, tc.key, errs[0].Field)
						assert.ErrorContains(t, err, "must start with")
					}

					_, err = b.MarshalJSON()
					assert.ErrorContains(t, err, "must start with")
					assert.NotPanics(t, func() {
						_, err = b.MarshalYAML()
						assert.ErrorContains(t, err, "must start with")
					})
				})
			}
		})
	}
}

func TestBuilderExtensionErrorsIdentifyParameterAndResponse(t *testing.T) {
	b := New(parser.OASVersion310).SetTitle("Test").SetVersion("1.0.0").
		AddOperation(http.MethodPost, "/items/{id}",
			WithHeaderParam("h", "", WithParamExtension("foo", 1)),
			WithCookieParam("c", "", WithParamExtension("foo", 1)),
			WithPathParam("id", "", WithParamExtension("foo", 1)),
			WithQueryParam("q", "", WithParamExtension("foo", 1)),
			WithFormParam("name", "", WithParamExtension("foo", 1)),
			WithFileParam("file", WithParamExtension("foo", 1)),
			WithResponse(http.StatusBadRequest, struct{}{}, WithResponseExtension("foo", 1)),
			WithResponse(http.StatusOK, struct{}{}, WithResponseExtension("foo", 1)),
			WithDefaultResponse(struct{}{}, WithResponseExtension("foo", 1))).
		AddParameter("Limit", parser.ParamInQuery, "limit", 1, WithParamExtension("foo", 1))
	_, err := b.BuildResult()
	var errs BuilderErrors
	require.ErrorAs(t, err, &errs)
	require.Len(t, errs, 10)

	want := []string{
		`header parameter "h"`,
		`cookie parameter "c"`,
		`path parameter "id"`,
		`query parameter "q"`,
		`form parameter "name"`,
		`form parameter "file"`,
		"response 200",
		"response 400",
		"response default",
		`query parameter "limit"`,
	}
	for i, detail := range want {
		assert.Equal(t, "foo", errs[i].Field)
		assert.ErrorContains(t, errs[i], detail)
		assert.ErrorContains(t, errs[i], `extension name "foo" must start with x-`)
		if i < len(want)-1 {
			assert.Equal(t, "/items/{id}", errs[i].Path)
			assert.Equal(t, http.MethodPost, errs[i].Method)
		} else {
			assert.Equal(t, "Limit", errs[i].Path)
		}
	}
}

func TestWebhookRejectsInvalidExtensionKeys(t *testing.T) {
	b := New(parser.OASVersion310).SetTitle("Test").SetVersion("1.0.0").
		AddWebhook("itemCreated", http.MethodPost,
			WithOperationExtension("summary", "replacement"),
			WithQueryParam("q", "", WithParamExtension("in", "header")),
			WithResponse(http.StatusOK, struct{}{}, WithResponseExtension("description", "replacement")),
			WithRequestBody("application/json", struct{}{}, WithRequestBodyExtension("required", true)))
	_, err := b.BuildOAS3()
	var errs BuilderErrors
	require.ErrorAs(t, err, &errs)
	require.Len(t, errs, 4)
	for _, e := range errs {
		assert.Equal(t, "itemCreated", e.Path)
		assert.Equal(t, http.MethodPost, e.Method)
	}
}

func TestBuilderExtensionErrorsAreDeterministic(t *testing.T) {
	b := New(parser.OASVersion303).SetTitle("Test").SetVersion("1.0.0").
		AddOperation(http.MethodPost, "/items",
			WithOperationExtension("z", true), WithOperationExtension("a", true),
			WithResponse(http.StatusBadRequest, struct{}{}, WithResponseExtension("second", true)),
			WithResponse(http.StatusOK, struct{}{}, WithResponseExtension("first", true)))
	_, err := b.BuildOAS3()
	var errs BuilderErrors
	require.ErrorAs(t, err, &errs)
	require.Len(t, errs, 4)
	assert.Equal(t, "a", errs[0].Field)
	assert.Equal(t, "z", errs[1].Field)
	assert.Equal(t, "first", errs[2].Field)
	assert.Equal(t, "second", errs[3].Field)
}

func TestBuilderPreservesValidExtensionKeys(t *testing.T) {
	for _, version := range []parser.OASVersion{parser.OASVersion20, parser.OASVersion303, parser.OASVersion310, parser.OASVersion320} {
		t.Run(version.String(), func(t *testing.T) {
			b := New(version).SetTitle("Test").SetVersion("1.0.0").
				AddOperation(http.MethodPost, "/items",
					WithOperationExtension("x-operation", "op"),
					WithQueryParam("q", "", WithParamExtension("x-param", "param")),
					WithRequestBody("application/json", struct{}{}, WithRequestBodyExtension("x-request", "request")),
					WithResponse(http.StatusOK, struct{}{}, WithResponseExtension("x-response", "response"))).
				AddParameter("Limit", parser.ParamInQuery, "limit", 1, WithParamExtension("x-shared-param", "shared-param")).
				AddResponse("Shared", "Original", struct{}{}, WithResponseExtension("x-shared-response", "shared-response"))
			dataJSON, err := b.MarshalJSON()
			require.NoError(t, err)
			dataYAML, err := b.MarshalYAML()
			require.NoError(t, err)
			for _, key := range []string{"x-operation", "x-param", "x-request", "x-response", "x-shared-param", "x-shared-response"} {
				assert.Contains(t, string(dataJSON), key)
				assert.Contains(t, string(dataYAML), key)
			}
		})
	}
}

func TestBuilderDoesNotRejectImportedUnknownFields(t *testing.T) {
	doc := &parser.OAS3Document{
		OpenAPI: "3.2.0", OASVersion: parser.OASVersion320,
		Info: &parser.Info{Title: "Test", Version: "1.0.0"},
		Paths: parser.Paths{"/items": &parser.PathItem{Get: &parser.Operation{
			Extra: map[string]any{"unknown-field": "preserved"},
		}}},
	}
	result, err := FromDocument(doc).BuildOAS3()
	require.NoError(t, err)
	assert.Equal(t, "preserved", result.Paths["/items"].Get.Extra["unknown-field"])
}
