package builder

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/erraggy/oastools/validator"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newOAS2() *Builder {
	return New(parser.OASVersion20).SetTitle("t").SetVersion("1")
}

func requireValidOAS2(t *testing.T, b *Builder) *parser.OAS2Document {
	t.Helper()
	pr, err := b.BuildResult()
	require.NoError(t, err)
	res, err := validator.ValidateWithOptions(validator.WithParsed(*pr), validator.WithStrictMode(true))
	require.NoError(t, err)
	assert.Empty(t, res.Errors)
	doc, ok := pr.OAS2Document()
	require.True(t, ok)
	return doc
}

func TestOAS2NonBodyArrayParameter(t *testing.T) {
	b := newOAS2().
		AddParameter("status", parser.ParamInQuery, "status", []string{}).
		AddOperation(http.MethodPost, "/pet/{ids}",
			WithPathParam("ids", []int64{}),
			WithQueryParam("tags", []string{}, WithParamCollectionFormat("multi")),
			WithHeaderParam("X-Flags", []bool{}),
			WithFormParam("matrix", [][]int32{}),
			WithResponse(http.StatusOK, nil),
		)
	doc := requireValidOAS2(t, b)

	params := append([]*parser.Parameter{doc.Parameters["status"]}, doc.Paths["/pet/{ids}"].Post.Parameters...)
	require.Len(t, params, 5)
	for _, p := range params {
		assert.Nil(t, p.Schema, p.Name)
		assert.Equal(t, "array", p.Type, p.Name)
		require.NotNil(t, p.Items, p.Name)
	}
	assert.Equal(t, &parser.Items{Type: "string"}, params[0].Items)
	assert.Equal(t, &parser.Items{Type: "integer", Format: "int64"}, params[1].Items)
	assert.Equal(t, "multi", params[2].CollectionFormat)
	assert.Equal(t, &parser.Items{Type: "boolean"}, params[3].Items)
	assert.Equal(t, &parser.Items{Type: "array", Items: &parser.Items{Type: "integer", Format: "int32"}}, params[4].Items)
}

func TestOAS2ScalarParameterHasNoSchema(t *testing.T) {
	b := newOAS2().AddOperation(http.MethodGet, "/p",
		WithQueryParam("limit", int32(0)),
		WithResponse(http.StatusOK, nil),
	)
	p := requireValidOAS2(t, b).Paths["/p"].Get.Parameters[0]
	assert.Nil(t, p.Schema)
	assert.Equal(t, "integer", p.Type)
	assert.Equal(t, "int32", p.Format)
	assert.Nil(t, p.Items)
}

func TestOAS2ParameterCarriesSchemaOverrideKeywords(t *testing.T) {
	limit, length := 3.0, 8
	schema := &parser.Schema{
		Type:     "array",
		MaxItems: &length,
		Items: &parser.Schema{
			Type:             "number",
			Enum:             []any{1.0, 2.0},
			Default:          1.0,
			ExclusiveMaximum: limit,
		},
	}
	b := newOAS2().AddOperation(http.MethodPost, "/p",
		WithQueryParam("q", nil, WithParamSchema(schema)),
		WithFormParam("f", nil, WithParamSchema(schema)),
		WithResponse(http.StatusOK, nil),
	)
	params := requireValidOAS2(t, b).Paths["/p"].Post.Parameters
	require.Len(t, params, 2)
	for _, p := range params {
		assert.Nil(t, p.Schema, p.Name)
		assert.Equal(t, "array", p.Type, p.Name)
		assert.Equal(t, &length, p.MaxItems, p.Name)
		assert.Equal(t, &parser.Items{
			Type:             "number",
			Enum:             []any{1.0, 2.0},
			Default:          1.0,
			Maximum:          &limit,
			ExclusiveMaximum: true,
		}, p.Items, p.Name)
	}

	params[0].Items.Enum[0] = 9.0
	assert.Equal(t, 1.0, schema.Items.(*parser.Schema).Enum[0], "caller's schema must not be shared")
	assert.Equal(t, 1.0, params[1].Items.Enum[0], "parameters must not share an enum")
}

func TestOAS2ParameterKeepsSchemaCollectionFormat(t *testing.T) {
	schema := &parser.Schema{
		Type:             "array",
		CollectionFormat: "multi",
		Items: &parser.Schema{
			Type:             "array",
			CollectionFormat: "pipes",
			Items:            &parser.Schema{Type: "integer"},
		},
	}
	b := newOAS2().AddOperation(http.MethodGet, "/p",
		WithQueryParam("q", nil, WithParamSchema(schema)),
		WithQueryParam("o", nil, WithParamSchema(schema), WithParamCollectionFormat("csv")),
		WithResponse(http.StatusOK, nil),
	)
	params := requireValidOAS2(t, b).Paths["/p"].Get.Parameters
	require.Len(t, params, 2)
	assert.Equal(t, "multi", params[0].CollectionFormat)
	assert.Equal(t, "csv", params[1].CollectionFormat, "the option overrides the schema")
	require.NotNil(t, params[0].Items)
	assert.Equal(t, "pipes", params[0].Items.CollectionFormat)
}

// An element OAS 2.0 cannot name is left without items, so validation reports it.
func TestOAS2ArrayParameterWithUnnameableElement(t *testing.T) {
	type pet struct{ Name string }
	tests := map[string]any{
		"struct":    []pet{},
		"interface": []any{},
		"map":       []map[string]string{},
	}
	for name, value := range tests {
		t.Run(name, func(t *testing.T) {
			doc, err := newOAS2().AddOperation(http.MethodGet, "/p",
				WithQueryParam("q", value),
				WithResponse(http.StatusOK, nil),
			).BuildOAS2()
			require.NoError(t, err)
			p := doc.Paths["/p"].Get.Parameters[0]
			assert.Nil(t, p.Schema)
			assert.Equal(t, "array", p.Type)
			assert.Nil(t, p.Items)
		})
	}
}

func TestOAS2BodyParameterKeepsSchema(t *testing.T) {
	b := newOAS2().AddParameter("b", parser.ParamInBody, "body", []string{}, WithParamMinItems(1))
	p := requireValidOAS2(t, b).Parameters["b"]
	require.NotNil(t, p.Schema)
	assert.Empty(t, p.Type)
	assert.Nil(t, p.Items)
	assert.Nil(t, p.MinItems)
	require.NotNil(t, p.Schema.MinItems)
	assert.Equal(t, 1, *p.Schema.MinItems)
}

func TestOAS2ReusableResponseUsesSchema(t *testing.T) {
	b := newOAS2().
		AddResponse("list", "d", []string{}, WithResponseExample([]string{"a"})).
		AddResponse("empty", "d", nil)
	doc := requireValidOAS2(t, b)

	list := doc.Responses["list"]
	assert.Nil(t, list.Content)
	require.NotNil(t, list.Schema)
	assert.Equal(t, "array", list.Schema.Type)
	assert.Equal(t, map[string]any{"application/json": []string{"a"}}, list.Examples)

	empty := doc.Responses["empty"]
	assert.Nil(t, empty.Content)
	assert.Nil(t, empty.Schema)
}

// A 2.0 server still type checks and coerces the parameters its builder was given.
func TestOAS2ServerStillValidatesParameters(t *testing.T) {
	srv := NewServerBuilder(parser.OASVersion20)
	srv.SetTitle("t").SetVersion("1")

	var seen any
	srv.AddOperation(http.MethodGet, "/p",
		WithOperationID("get"),
		WithQueryParam("limit", int32(0)),
		WithResponse(http.StatusOK, nil),
	)
	srv.Handle(http.MethodGet, "/p", func(_ context.Context, req *Request) Response {
		seen = req.QueryParams["limit"]
		return NoContent()
	})

	result, err := srv.BuildServer()
	require.NoError(t, err)

	serve := func(target string) int {
		rec := httptest.NewRecorder()
		result.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
		return rec.Code
	}
	assert.Equal(t, http.StatusBadRequest, serve("/p?limit=abc"))
	assert.Equal(t, http.StatusNoContent, serve("/p?limit=5"))
	assert.EqualValues(t, 5, seen)
	assert.IsType(t, int64(0), seen)

	doc, ok := result.Spec.(*parser.OAS2Document)
	require.True(t, ok)
	assert.Nil(t, doc.Paths["/p"].Get.Parameters[0].Schema, "the published document stays OAS 2.0")
}

// OAS 2.0 has no cookie parameters, so validate rejects the document, but a
// server built from it still checks the value.
func TestOAS2ServerStillValidatesCookieParameter(t *testing.T) {
	srv := NewServerBuilder(parser.OASVersion20)
	srv.SetTitle("t").SetVersion("1")
	srv.AddOperation(http.MethodGet, "/p",
		WithOperationID("get"),
		WithCookieParam("n", int32(0)),
		WithResponse(http.StatusOK, nil),
	)
	srv.Handle(http.MethodGet, "/p", func(_ context.Context, _ *Request) Response { return NoContent() })

	result, err := srv.BuildServer()
	require.NoError(t, err)

	serve := func(value string) int {
		req := httptest.NewRequest(http.MethodGet, "/p", nil)
		req.AddCookie(&http.Cookie{Name: "n", Value: value})
		rec := httptest.NewRecorder()
		result.Handler.ServeHTTP(rec, req)
		return rec.Code
	}
	assert.Equal(t, http.StatusBadRequest, serve("abc"))
	assert.Equal(t, http.StatusNoContent, serve("5"))
}

func TestOAS2BoundOptionsMergeWithNumericExclusiveBounds(t *testing.T) {
	tests := []struct {
		name      string
		schema    parser.Schema
		opts      []ParamOption
		bound     float64
		exclusive bool
	}{
		{name: "exclusive only", schema: parser.Schema{ExclusiveMaximum: 10.0}, bound: 10, exclusive: true},
		{name: "stricter option", schema: parser.Schema{ExclusiveMaximum: 10.0}, opts: []ParamOption{WithParamMaximum(5)}, bound: 5},
		{name: "looser option", schema: parser.Schema{ExclusiveMaximum: 10.0}, opts: []ParamOption{WithParamMaximum(20)}, bound: 10, exclusive: true},
		{name: "equal option", schema: parser.Schema{ExclusiveMaximum: 10.0}, opts: []ParamOption{WithParamMaximum(10)}, bound: 10, exclusive: true},
		{
			name:   "exclusive option",
			schema: parser.Schema{ExclusiveMaximum: 10.0},
			opts:   []ParamOption{WithParamMaximum(5), WithParamExclusiveMaximum(true)},
			bound:  5, exclusive: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			schema := tt.schema
			schema.Type = "number"
			opts := append([]ParamOption{WithParamSchema(&schema)}, tt.opts...)
			p := requireValidOAS2(t, newOAS2().AddParameter("p", parser.ParamInQuery, "q", nil, opts...)).Parameters["p"]
			require.NotNil(t, p.Maximum)
			assert.InDelta(t, tt.bound, *p.Maximum, 0)
			assert.Equal(t, tt.exclusive, p.ExclusiveMaximum)
		})
	}
}

func TestOAS2NumericExclusiveBoundOfAnyType(t *testing.T) {
	for _, limit := range []any{float32(5), float64(5), int(5), int8(5), int32(5), int64(5), uint(5), uint64(5)} {
		schema := &parser.Schema{Type: "number", ExclusiveMinimum: limit, ExclusiveMaximum: limit}
		p := requireValidOAS2(t, newOAS2().AddParameter("p", parser.ParamInQuery, "q", nil, WithParamSchema(schema))).Parameters["p"]
		require.NotNil(t, p.Minimum, "%T", limit)
		require.NotNil(t, p.Maximum, "%T", limit)
		assert.InDelta(t, 5, *p.Minimum, 0, "%T", limit)
		assert.InDelta(t, 5, *p.Maximum, 0, "%T", limit)
		assert.True(t, p.ExclusiveMinimum && p.ExclusiveMaximum, "%T", limit)
	}
}

func TestOAS2ParameterDropsReferencedItems(t *testing.T) {
	schema := &parser.Schema{Type: "array", Items: &parser.Schema{Ref: "#/definitions/Name", Type: "string"}}
	doc, err := newOAS2().AddParameter("p", parser.ParamInQuery, "q", nil, WithParamSchema(schema)).BuildOAS2()
	require.NoError(t, err)
	assert.Nil(t, doc.Parameters["p"].Items)
}

func TestOAS2ParameterBoundsAreCopied(t *testing.T) {
	minimum, maximum := 1.0, 10.0
	schema := &parser.Schema{Type: "number", Minimum: &minimum, Maximum: &maximum}
	doc, err := newOAS2().AddParameter("p", parser.ParamInQuery, "q", nil, WithParamSchema(schema)).BuildOAS2()
	require.NoError(t, err)
	minimum, maximum = 2, 20
	assert.InDelta(t, 1, *doc.Parameters["p"].Minimum, 0)
	assert.InDelta(t, 10, *doc.Parameters["p"].Maximum, 0)
}

func TestOAS2RefusesInexactIntegerExclusiveBound(t *testing.T) {
	const inexact = 1<<53 + 1
	for name, limit := range map[string]any{"signed": int64(inexact), "unsigned": uint64(inexact)} {
		for field, element := range map[string]*parser.Schema{
			"exclusiveMinimum": {Type: "integer", ExclusiveMinimum: limit},
			"exclusiveMaximum": {Type: "integer", ExclusiveMaximum: limit},
		} {
			t.Run(name+" "+field, func(t *testing.T) {
				array := &parser.Schema{Type: "array", Items: element}
				for _, b := range []*Builder{
					newOAS2().AddParameter("p", parser.ParamInQuery, "q", nil, WithParamSchema(element)),
					newOAS2().AddOperation(http.MethodPost, "/p",
						WithQueryParam("q", nil, WithParamSchema(array)),
						WithResponse(http.StatusOK, nil),
					),
					newOAS2().AddOperation(http.MethodPost, "/p",
						WithFormParam("f", nil, WithParamSchema(element)),
						WithResponse(http.StatusOK, nil),
					),
				} {
					_, err := b.BuildOAS2()
					require.ErrorContains(t, err, field)
				}
			})
		}
	}

	exact := &parser.Schema{Type: "integer", ExclusiveMaximum: int64(1 << 53)}
	requireValidOAS2(t, newOAS2().AddParameter("p", parser.ParamInQuery, "q", nil, WithParamSchema(exact)))
}

func TestOAS2ReplacedInexactBoundIsAccepted(t *testing.T) {
	const inexact = int64(1<<53 + 1)
	for name, tt := range map[string]struct {
		option ParamOption
		want   float64
	}{
		"far stricter": {WithParamMaximum(5), 5},
		// Equal to the exclusive bound once rounded, yet stricter than it.
		"stricter by one": {WithParamMaximum(1 << 53), 1 << 53},
	} {
		t.Run(name, func(t *testing.T) {
			schema := &parser.Schema{Type: "integer", ExclusiveMaximum: inexact}
			b := newOAS2().AddParameter("p", parser.ParamInQuery, "q", nil, WithParamSchema(schema), tt.option)
			p := requireValidOAS2(t, b).Parameters["p"]
			require.NotNil(t, p.Maximum)
			assert.InDelta(t, tt.want, *p.Maximum, 0)
			assert.False(t, p.ExclusiveMaximum)
		})
	}
}

func TestOAS2RefusesKeywordsAParameterWouldLose(t *testing.T) {
	sub := &parser.Schema{Pattern: "^a"}
	for keyword, schema := range map[string]*parser.Schema{
		"allOf": {Type: "string", AllOf: []*parser.Schema{sub}},
		"anyOf": {Type: "string", AnyOf: []*parser.Schema{sub}},
		"oneOf": {Type: "string", OneOf: []*parser.Schema{sub}},
		"not":   {Type: "string", Not: sub},
		"if":    {Type: "string", If: sub},
		"const": {Type: "string", Const: "a"},
	} {
		t.Run(keyword, func(t *testing.T) {
			for _, s := range []*parser.Schema{schema, {Type: "array", Items: schema}} {
				_, err := newOAS2().AddParameter("p", parser.ParamInQuery, "q", nil, WithParamSchema(s)).BuildOAS2()
				require.ErrorContains(t, err, keyword)
			}
			// A body parameter has a schema to keep it in.
			_, err := newOAS2().AddParameter("p", parser.ParamInBody, "body", nil, WithParamSchema(schema)).BuildOAS2()
			require.NoError(t, err)
		})
	}
}

func TestOAS2RefusesSelfReferentialItems(t *testing.T) {
	schema := &parser.Schema{Type: "array"}
	schema.Items = schema
	_, err := newOAS2().AddParameter("p", parser.ParamInQuery, "q", nil, WithParamSchema(schema)).BuildOAS2()
	require.ErrorContains(t, err, "refer to themselves")
}

func TestOAS2TupleItemsAndBooleanExclusiveBounds(t *testing.T) {
	tuple := &parser.Schema{Type: "array", Items: []*parser.Schema{{Type: "string"}}}
	doc, err := newOAS2().AddParameter("p", parser.ParamInQuery, "q", nil, WithParamSchema(tuple)).BuildOAS2()
	require.NoError(t, err)
	assert.Nil(t, doc.Parameters["p"].Items, "an Items Object cannot describe a tuple")

	limit := 5.0
	flagged := &parser.Schema{Type: "number", Maximum: &limit, ExclusiveMaximum: true}
	p := requireValidOAS2(t, newOAS2().AddParameter("p", parser.ParamInQuery, "q", nil, WithParamSchema(flagged))).Parameters["p"]
	assert.True(t, p.ExclusiveMaximum)
	assert.InDelta(t, limit, *p.Maximum, 0)
}

func TestOAS2BodyParameterKeepsExtensions(t *testing.T) {
	b := newOAS2().AddParameter("b", parser.ParamInBody, "body", []string{}, WithParamExtension("x-a", 1))
	assert.Equal(t, map[string]any{"x-a": 1}, requireValidOAS2(t, b).Parameters["b"].Extra)
}

func TestOAS2ParameterWithSeveralTypesIsNotNarrowed(t *testing.T) {
	both := []any{"string", "integer"}
	for name, tt := range map[string]struct {
		schema *parser.Schema
		check  func(*testing.T, *parser.Parameter)
	}{
		"element": {&parser.Schema{Type: "array", Items: &parser.Schema{Type: both}}, func(t *testing.T, p *parser.Parameter) {
			assert.Nil(t, p.Items)
		}},
		"parameter": {&parser.Schema{Type: both}, func(t *testing.T, p *parser.Parameter) {
			assert.Empty(t, p.Type)
		}},
		"nullable element": {&parser.Schema{Type: "array", Items: &parser.Schema{Type: []any{"null", "string"}}}, func(t *testing.T, p *parser.Parameter) {
			assert.Equal(t, &parser.Items{Type: "string"}, p.Items)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			doc, err := newOAS2().AddParameter("p", parser.ParamInQuery, "q", nil, WithParamSchema(tt.schema)).BuildOAS2()
			require.NoError(t, err)
			tt.check(t, doc.Parameters["p"])
		})
	}
}

func TestOAS2RefusesNaNExclusiveBound(t *testing.T) {
	limit := 1.0
	for field, schema := range map[string]*parser.Schema{
		"exclusiveMaximum": {Type: "number", Maximum: &limit, ExclusiveMaximum: math.NaN()},
		"exclusiveMinimum": {Type: "array", Items: &parser.Schema{Type: "number", Minimum: &limit, ExclusiveMinimum: float32(math.NaN())}},
	} {
		_, err := newOAS2().AddParameter("p", parser.ParamInQuery, "q", nil, WithParamSchema(schema)).BuildOAS2()
		require.ErrorContains(t, err, field)
	}
}

func TestOAS2ParameterSchemaThatReachesItself(t *testing.T) {
	object := &parser.Schema{Type: "object", Properties: map[string]*parser.Schema{}}
	object.Properties["self"] = object
	tuple := &parser.Schema{Type: "array"}
	tuple.Items = []*parser.Schema{tuple}
	elem := &parser.Schema{Type: "string"}
	elem.AdditionalProperties = elem

	for name, schema := range map[string]*parser.Schema{
		"properties": object,
		"tuple":      tuple,
		"element":    {Type: "array", Items: elem},
	} {
		t.Run(name, func(t *testing.T) {
			// Returning at all is the point: a stack overflow cannot be recovered.
			_, err := newOAS2().AddParameter("p", parser.ParamInQuery, "q", nil, WithParamSchema(schema)).BuildOAS2()
			require.NoError(t, err)
		})
	}
}

func TestOAS2ParameterSharesNothingWithItsSchema(t *testing.T) {
	schema := &parser.Schema{Type: "array", Items: &parser.Schema{Type: "string", Enum: []any{"a"}}, Default: []any{"a"}}
	doc := requireValidOAS2(t, newOAS2().AddParameter("p", parser.ParamInQuery, "q", nil, WithParamSchema(schema)))
	schema.Items.(*parser.Schema).Enum[0] = "changed"
	schema.Default.([]any)[0] = "changed"
	assert.Equal(t, []any{"a"}, doc.Parameters["p"].Items.Enum)
	assert.Equal(t, []any{"a"}, doc.Parameters["p"].Default)
}
