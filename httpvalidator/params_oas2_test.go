package httpvalidator

import (
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOAS2InlineParameters(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`
swagger: "2.0"
info:
  title: t
  version: "1"
paths:
  /p/{ids}:
    post:
      consumes: [application/x-www-form-urlencoded]
      parameters:
        - {name: ids, in: path, required: true, type: array, items: {type: integer}}
        - {name: csv, in: query, type: array, items: {type: string, enum: [a, b]}}
        - {name: pipes, in: query, type: array, collectionFormat: pipes, items: {type: integer}}
        - {name: multi, in: query, type: array, collectionFormat: multi, items: {type: integer}}
        - {name: limit, in: query, type: integer, maximum: 10, exclusiveMaximum: true}
        - {name: ratio, in: query, type: number, maximum: 10}
        - {name: X-Flag, in: header, type: boolean}
        - {name: count, in: formData, type: integer, enum: [1, 2]}
      responses:
        "200": {description: ok}
`)))
	require.NoError(t, err)
	v, err := New(parsed)
	require.NoError(t, err)

	tests := []struct {
		name, target, header, body string
		valid                      bool
	}{
		{name: "csv path and query", target: "/p/1,2?csv=a,b", valid: true},
		{name: "repeated csv query", target: "/p/1?csv=a&csv=b", valid: true},
		{name: "pipes and multi", target: "/p/1?pipes=1|2&multi=1&multi=2", valid: true},
		{name: "typed values", target: "/p/1?limit=9", header: "true", body: "count=2", valid: true},
		{name: "bad path element", target: "/p/1,x"},
		{name: "bad enum element", target: "/p/1?csv=a,c"},
		{name: "bad pipes element", target: "/p/1?pipes=1|x"},
		{name: "bad multi element", target: "/p/1?multi=1,2"},
		{name: "exclusive maximum", target: "/p/1?limit=10"},
		{name: "not a number", target: "/p/1?ratio=NaN"},
		{name: "infinity", target: "/p/1?ratio=-Inf"},
		{name: "bad header", target: "/p/1", header: "maybe"},
		{name: "bad form value", target: "/p/1", body: "count=3"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, tt.target, strings.NewReader(tt.body))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			if tt.header != "" {
				req.Header.Set("X-Flag", tt.header)
			}
			result, err := v.ValidateRequest(req)
			require.NoError(t, err)
			assert.Equal(t, tt.valid, result.Valid, "%v", result.Errors)

			body, err := io.ReadAll(req.Body)
			require.NoError(t, err)
			assert.Equal(t, tt.body, string(body), "validation must leave the body readable")
		})
	}
}

func TestEnumComparesNumbersByValue(t *testing.T) {
	schema := &parser.Schema{Enum: []any{1, 2.5, uint64(3), int64(9007199254740993)}}
	tests := []struct {
		value any
		valid bool
	}{
		{value: int64(1), valid: true},
		{value: int32(1), valid: true},
		{value: uint(1), valid: true},
		{value: float32(2.5), valid: true},
		{value: 1.0, valid: true},
		{value: 2.5, valid: true},
		{value: int64(3), valid: true},
		{value: int64(9007199254740993), valid: true},
		{value: int64(9007199254740992)},
		{value: int64(2)},
		{value: "1"},
	}
	for _, tt := range tests {
		errs := NewSchemaValidator().Validate(tt.value, schema, "v")
		assert.Equal(t, tt.valid, len(errs) == 0, "%T %v: %v", tt.value, tt.value, errs)
	}
}

func TestNumberBoundsApplyToEveryNumericType(t *testing.T) {
	minimum, maximum := 2.0, 10.0
	schema := &parser.Schema{Minimum: &minimum, Maximum: &maximum}
	for _, value := range []any{int8(5), int16(5), int32(5), uint(5), uint64(5), float32(5)} {
		assert.Empty(t, NewSchemaValidator().Validate(value, schema, "v"), "%T", value)
	}
	for _, value := range []any{int8(11), int32(1), uint(11), uint64(1), float32(11)} {
		assert.NotEmpty(t, NewSchemaValidator().Validate(value, schema, "v"), "%T %v", value, value)
	}
}

func TestRedactingValidatorOmitsNumbersFromBoundErrors(t *testing.T) {
	low, high, step := 100.0, 10.0, 7.0
	tests := map[string]*parser.Schema{
		"minimum":           {Minimum: &low},
		"exclusive minimum": {Minimum: &low, ExclusiveMinimum: true},
		"maximum":           {Maximum: &high},
		"exclusive maximum": {Maximum: &high, ExclusiveMaximum: true},
		"multipleOf":        {MultipleOf: &step},
	}
	for name, schema := range tests {
		t.Run(name, func(t *testing.T) {
			redacted := NewRedactingSchemaValidator().Validate(int64(45), schema, "header.X")
			require.Len(t, redacted, 1)
			assert.NotContains(t, redacted[0].Message, "45")

			shown := NewSchemaValidator().Validate(int64(45), schema, "query.x")
			require.Len(t, shown, 1)
			assert.Contains(t, shown[0].Message, "value 45 ")
		})
	}
}

func TestMultipleOfOverLargeAndNonFiniteNumbers(t *testing.T) {
	one, two, three, tenth := 1.0, 2.0, 3.0, 0.1
	tests := []struct {
		value any
		of    *float64
		valid bool
	}{
		{value: uint64(math.MaxUint64), of: &one, valid: true},
		{value: 1e300, of: &one, valid: true},
		{value: int64(4), of: &two, valid: true},
		{value: int64(3), of: &two},
		{value: 1.5, of: &one},
		{value: math.Inf(1), of: &one},
		{value: math.NaN(), of: &one},
		{value: 1e20, of: &two, valid: true},
		{value: 1e20, of: &three},
		{value: 0.3, of: &tenth, valid: true},
		{value: float32(0.3), of: &tenth, valid: true},
		{value: 0.35, of: &tenth},
		{value: uint64(math.MaxUint64), of: &two},
	}
	for _, tt := range tests {
		errs := NewSchemaValidator().Validate(tt.value, &parser.Schema{MultipleOf: tt.of}, "v")
		assert.Equal(t, tt.valid, len(errs) == 0, "%T %v: %v", tt.value, tt.value, errs)
	}
}

func TestBoundsCompareLargeIntegersExactly(t *testing.T) {
	limit := math.Pow(2, 64)
	below := &parser.Schema{Maximum: &limit, ExclusiveMaximum: true}
	assert.Empty(t, NewSchemaValidator().Validate(uint64(math.MaxUint64), below, "v"))
	assert.NotEmpty(t, NewSchemaValidator().Validate(limit, below, "v"))

	atLeast := &parser.Schema{Minimum: &limit}
	assert.NotEmpty(t, NewSchemaValidator().Validate(uint64(math.MaxUint64), atLeast, "v"))
}

func TestOAS2CollectionFormatsAndNestedItems(t *testing.T) {
	v := newTestValidator(t, `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /p:
    get:
      parameters:
        - {name: spaces, in: query, type: array, collectionFormat: ssv, items: {type: integer}}
        - {name: tabs, in: query, type: array, collectionFormat: tsv, items: {type: integer}}
        - name: grid
          in: query
          type: array
          collectionFormat: pipes
          items:
            type: array
            items: {type: integer, minimum: 0, exclusiveMinimum: true, maximum: 10, exclusiveMaximum: true}
        - {name: positive, in: query, type: integer, minimum: 0, exclusiveMinimum: true}
        - {name: flag, in: query, type: boolean}
      responses: {"200": {description: ok}}
`)

	for query, valid := range map[string]bool{
		"spaces=1%202":         true,
		"spaces=1%20x":         false,
		"tabs=1%092":           true,
		"tabs=1%09x":           false,
		"grid=1,2%7C3":         true,
		"grid=1,0":             false,
		"grid=1,10":            false,
		"grid=1,x":             false,
		"positive=1":           true,
		"positive=0":           false,
		"flag=true&flag=false": false,
	} {
		result, err := v.ValidateRequest(httptest.NewRequest(http.MethodGet, "/p?"+query, nil))
		require.NoError(t, err)
		assert.Equal(t, valid, result.Valid, "%s: %v", query, result.Errors)
	}
}
