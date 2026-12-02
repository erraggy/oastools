package httpvalidator

import (
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const oas2FormSpec = `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /f:
    post:
      parameters:
        - {name: n, in: formData, required: true, type: integer, allowEmptyValue: true}
      responses: {"200": {description: ok}}
`

func TestRequiredFormFieldsNeedAFormPayload(t *testing.T) {
	v := newTestValidator(t, oas2FormSpec)
	for contentType, valid := range map[string]bool{
		"text/plain":                        false,
		"application/json":                  false,
		"":                                  false,
		"application/x-www-form-urlencoded": true,
		"multipart/form-data; boundary=x":   true,
	} {
		req := httptest.NewRequest(http.MethodPost, "/f", strings.NewReader("n=1"))
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		result, err := v.ValidateRequest(req)
		require.NoError(t, err)
		assert.Equal(t, valid, result.Valid, "%q: %v", contentType, result.Errors)
	}
}

func TestParsedFormIsCheckedWithoutABody(t *testing.T) {
	v := newTestValidator(t, oas2FormSpec)
	req := httptest.NewRequest(http.MethodPost, "/f", strings.NewReader("n=x"))
	req.Header.Set("Content-Type", mediaTypeForm)
	require.NoError(t, req.ParseForm())
	req.Body = nil

	result, err := v.ValidateRequest(req)
	require.NoError(t, err)
	assert.False(t, result.Valid)
}

func TestParsedFormSizeIsTheDeclaredLength(t *testing.T) {
	v := newTestValidator(t, oas2FormSpec)
	for _, tt := range []struct {
		body  string
		limit int64
		valid bool
	}{
		{body: "n=%31", limit: 4},                // five bytes that encode back to three
		{body: "n=1&x=/", limit: 7, valid: true}, // seven that encode to nine
	} {
		v.maxBodySize = tt.limit
		req := httptest.NewRequest(http.MethodPost, "/f", strings.NewReader(tt.body))
		req.Header.Set("Content-Type", mediaTypeForm)
		require.NoError(t, req.ParseForm())

		result, err := v.ValidateRequest(req)
		require.NoError(t, err)
		assert.Equal(t, tt.valid, result.Valid, "%q: %v", tt.body, result.Errors)
	}
}

type byteThenError struct{ done bool }

func (r *byteThenError) Read(p []byte) (int, error) {
	if r.done {
		return 0, io.EOF
	}
	r.done = true
	p[0] = 'a'
	return 1, io.ErrUnexpectedEOF
}

func TestProbeReportsAnErrorThatCameWithAByte(t *testing.T) {
	v := newTestValidator(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /p:
    post:
      requestBody: {required: true, content: {text/plain: {schema: {type: string}}}}
      responses: {"200": {description: ok}}
`)
	req := httptest.NewRequest(http.MethodPost, "/p", nil)
	req.Body = io.NopCloser(&byteThenError{})

	result, err := v.ValidateRequest(req)
	require.NoError(t, err)
	assert.False(t, result.Valid)
	got, err := io.ReadAll(req.Body)
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
	assert.Equal(t, "a", string(got))
}

func TestAllowEmptyValue(t *testing.T) {
	v := newTestValidator(t, `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /q:
    get:
      parameters: [{name: n, in: query, required: true, type: integer, allowEmptyValue: true}]
      responses: {"200": {description: ok}}
`)
	for target, valid := range map[string]bool{"/q?n=": true, "/q?n=1": true, "/q?n=x": false, "/q": false} {
		result, err := v.ValidateRequest(httptest.NewRequest(http.MethodGet, target, nil))
		require.NoError(t, err)
		assert.Equal(t, valid, result.Valid, "%s: %v", target, result.Errors)
	}

	form := newTestValidator(t, oas2FormSpec)
	req := httptest.NewRequest(http.MethodPost, "/f", strings.NewReader("n="))
	req.Header.Set("Content-Type", mediaTypeForm)
	result, err := form.ValidateRequest(req)
	require.NoError(t, err)
	assert.True(t, result.Valid, "%v", result.Errors)
}

func TestRepeatedAndEmptyRequestHeaders(t *testing.T) {
	specs := map[string]string{
		"2.0": `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /h:
    get:
      parameters:
        - {name: X-Ids, in: header, type: array, maxItems: 2, items: {type: integer}}
        - {name: X-Count, in: header, type: integer}
      responses: {"200": {description: ok}}
`,
		"3.0": `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /h:
    get:
      parameters:
        - {name: X-Ids, in: header, schema: {type: array, maxItems: 2, items: {type: integer}}}
        - {name: X-Count, in: header, schema: {type: integer}}
      responses: {"200": {description: ok}}
`,
	}
	for version, spec := range specs {
		v := newTestValidator(t, spec)

		req := httptest.NewRequest(http.MethodGet, "/h", nil)
		req.Header.Add("X-Ids", "1")
		req.Header.Add("X-Ids", "2")
		result, err := v.ValidateRequest(req)
		require.NoError(t, err)
		assert.True(t, result.Valid, "%s: %v", version, result.Errors)
		assert.Equal(t, []any{int64(1), int64(2)}, result.HeaderParams["X-Ids"], version)

		req.Header.Add("X-Ids", "3")
		result, err = v.ValidateRequest(req)
		require.NoError(t, err)
		assert.False(t, result.Valid, "%s: every field line counts", version)

		req = httptest.NewRequest(http.MethodGet, "/h", nil)
		req.Header.Set("X-Count", "")
		result, err = v.ValidateRequest(req)
		require.NoError(t, err)
		assert.False(t, result.Valid, "%s: an empty integer header", version)
	}
}

func TestAbsentInlineArrayStaysAbsent(t *testing.T) {
	param := &parser.Parameter{Name: "q", In: parser.ParamInQuery, Type: "array", Items: &parser.Items{Type: "integer"}}
	assert.Empty(t, NewParamDeserializer().DeserializeQueryParam(nil, param))
}

func TestResponseHeaders(t *testing.T) {
	check := func(t *testing.T, v *Validator, name, value string) *ResponseValidationResult {
		t.Helper()
		headers := http.Header{}
		headers.Set(name, value)
		result, err := v.ValidateResponseData(httptest.NewRequest(http.MethodGet, "/p", nil), http.StatusOK, headers, nil)
		require.NoError(t, err)
		return result
	}

	v3 := newTestValidator(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /p:
    get:
      responses:
        "200":
          description: ok
          headers:
            X-Token: {$ref: '#/components/headers/Token'}
            X-Who: {explode: true, schema: {type: object, required: [name], additionalProperties: false, properties: {role: {type: string}, name: {type: string}}}}
components:
  headers:
    Token: {schema: {type: string, enum: [a]}}
`)
	rejected := check(t, v3, "X-Token", "s3cret")
	require.False(t, rejected.Valid)
	for _, e := range rejected.Errors {
		assert.NotContains(t, e.Message, "s3cret")
	}
	exploded := check(t, v3, "X-Who", "role=admin,name=Alex")
	assert.True(t, exploded.Valid, "%v", exploded.Errors)

	v2 := newTestValidator(t, `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /p:
    get:
      responses:
        "200":
          description: ok
          headers:
            X-Rate: {type: integer, maximum: 10}
            X-Ids: {type: array, collectionFormat: pipes, items: {type: integer}}
`)
	assert.True(t, check(t, v2, "X-Rate", "5").Valid)
	assert.False(t, check(t, v2, "X-Rate", "fast").Valid)
	assert.False(t, check(t, v2, "X-Rate", "11").Valid)
	assert.True(t, check(t, v2, "X-Ids", "1|2").Valid)
	assert.False(t, check(t, v2, "X-Ids", "1|x").Valid)
}

func TestMultipleOfReadsALargeIntegralFloatEitherWay(t *testing.T) {
	for _, tt := range []struct {
		value, of float64
		valid     bool
	}{
		{value: 1000000000000000128, of: 128, valid: true},
		{value: 1e23, of: 1e23, valid: true},
		{value: 1e23, of: 5, valid: true},
		{value: 1e20, of: 3},
		{value: 0.3, of: 0.1, valid: true},
		{value: 0.35, of: 0.1},
	} {
		errs := NewSchemaValidator().Validate(tt.value, &parser.Schema{MultipleOf: &tt.of}, "v")
		assert.Equal(t, tt.valid, len(errs) == 0, "%v of %v: %v", tt.value, tt.of, errs)
	}
}

func TestLargeValuesRedactionAndReplay(t *testing.T) {
	v := newTestValidator(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /p:
    get:
      parameters:
        - {name: big, in: query, schema: {type: integer}}
        - {name: X-O, in: header, schema: {type: object, additionalProperties: false}}
      responses:
        "200":
          description: ok
          headers: {X-Nil: , X-N: {schema: {type: integer}}}
          content: {application/json: {schema: {type: integer}}}
`)

	t.Run("integer beyond int64", func(t *testing.T) {
		result, err := v.ValidateRequest(httptest.NewRequest(http.MethodGet, "/p?big=18446744073709551615", nil))
		require.NoError(t, err)
		assert.True(t, result.Valid, "%v", result.Errors)
	})
	t.Run("object header names are redacted", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/p", nil)
		req.Header.Set("X-O", "s3cretkey,s3cretval")
		result, err := v.ValidateRequest(req)
		require.NoError(t, err)
		require.False(t, result.Valid)
		for _, e := range result.Errors {
			assert.NotContains(t, e.Path+e.Message, "s3cret")
		}
	})
	t.Run("null header declaration and large integer body", func(t *testing.T) {
		headers := http.Header{"Content-Type": {"application/json"}}
		result, err := v.ValidateResponseData(httptest.NewRequest(http.MethodGet, "/p", nil), http.StatusOK, headers, []byte("1e20"))
		require.NoError(t, err)
		assert.True(t, result.Valid, "%v", result.Errors)
	})
	t.Run("empty and repeated response headers", func(t *testing.T) {
		headers := http.Header{"X-N": {""}}
		result, err := v.ValidateResponseData(httptest.NewRequest(http.MethodGet, "/p", nil), http.StatusOK, headers, nil)
		require.NoError(t, err)
		assert.False(t, result.Valid)
	})
	t.Run("response body is left readable", func(t *testing.T) {
		for _, limit := range []int64{0, 1} {
			v.maxBodySize = limit
			resp := &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": {"application/json"}},
				Body:       io.NopCloser(strings.NewReader("12345")),
			}
			_, err := v.ValidateResponse(httptest.NewRequest(http.MethodGet, "/p", nil), resp)
			require.NoError(t, err)
			rest, err := io.ReadAll(resp.Body)
			require.NoError(t, err)
			assert.Equal(t, "12345", string(rest), "limit %d", limit)
		}
	})
	t.Run("absent delimited values stay absent", func(t *testing.T) {
		param := &parser.Parameter{Name: "q", Style: "pipeDelimited", Schema: &parser.Schema{Type: "array"}}
		assert.Empty(t, NewParamDeserializer().DeserializeQueryParam(nil, param))
	})
}

type namedCount int

// String must not be what numeric checks read.
func (namedCount) String() string { return "many" }

type namedText string

func TestGoValuesAreHeldToTheirJSONConstraints(t *testing.T) {
	one, ten := 1, 10.0
	for name, tt := range map[string]struct {
		data   any
		schema *parser.Schema
		valid  bool
	}{
		"named int below minimum":  {namedCount(5), &parser.Schema{Type: "integer", Minimum: &ten, Enum: []any{5}}, false},
		"named int multiple":       {namedCount(20), &parser.Schema{Type: "integer", MultipleOf: &ten}, true},
		"named int not a multiple": {namedCount(25), &parser.Schema{Type: "integer", MultipleOf: &ten}, false},
		"named string too long":    {namedText("abc"), &parser.Schema{Type: "string", MaxLength: &one}, false},
		"named string in enum":     {namedText("a"), &parser.Schema{Type: "string", Enum: []any{"a"}}, true},
		"string in named enum":     {"a", &parser.Schema{Enum: []any{namedText("a")}}, true},
		"typed slice too long":     {[]string{"a", "b"}, &parser.Schema{Type: "array", MaxItems: &one}, false},
		"typed map too large":      {map[string]string{"a": "", "b": ""}, &parser.Schema{Type: "object", MaxProperties: &one}, false},
		"fraction as number":       {float32(1.5), &parser.Schema{Type: []string{"integer", "number"}}, true},
		"fraction as integer":      {float32(1.5), &parser.Schema{Type: []string{"integer", "string"}}, false},
		"equal numbers repeat":     {[]any{1, 1.0}, &parser.Schema{UniqueItems: true}, false},
		"zeros repeat":             {[]any{0.0, math.Copysign(0, -1)}, &parser.Schema{UniqueItems: true}, false},
		"arrays that print alike":  {[]any{[]any{"a b"}, []any{"a", "b"}}, &parser.Schema{UniqueItems: true}, true},
		"objects that repeat":      {[]any{map[string]any{"a": 1, "b": 2}, map[string]any{"b": 2.0, "a": 1.0}}, &parser.Schema{UniqueItems: true}, false},
		"number beside its text":   {[]any{1, "1"}, &parser.Schema{UniqueItems: true}, true},
	} {
		t.Run(name, func(t *testing.T) {
			errs := NewSchemaValidator().Validate(tt.data, tt.schema, "v")
			assert.Equal(t, tt.valid, len(errs) == 0, "%v", errs)
		})
	}
}

func TestStylesTypeListsAndRepeatedValues(t *testing.T) {
	v := newTestValidator(t, `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /p:
    get:
      parameters:
        - {name: sp, in: query, style: spaceDelimited, allowEmptyValue: true, schema: {type: array, items: {type: integer}}}
        - {name: pi, in: query, style: pipeDelimited, allowEmptyValue: true, schema: {type: array, items: {type: integer}}}
        - {name: fo, in: query, allowEmptyValue: true, schema: {type: array, items: {type: integer}}}
        - {name: n, in: query, schema: {type: [integer, number]}}
        - {name: b, in: query, schema: {type: ["null", boolean, integer]}}
        - name: f
          in: query
          style: deepObject
          schema:
            type: object
            properties:
              tags: {type: array, maxItems: 1}
              ids: {type: array, items: {type: integer}}
        - {name: X-O, in: header, schema: {type: object, required: [b], properties: {a: {type: integer}, b: {type: integer}}}}
      responses: {"200": {description: ok}}
`)
	for target, valid := range map[string]bool{
		"/p?sp=":                  false,
		"/p?pi=":                  false,
		"/p?fo=":                  true,
		"/p?n=1.5":                true,
		"/p?n=x":                  false,
		"/p?b=5":                  true,
		"/p?f[tags]=a":            true,
		"/p?f[tags]=a&f[tags]=b":  false,
		"/p?f[ids]=1&f[ids]=2":    true,
		"/p?f[ids]=1&f[ids]=nope": false,
	} {
		result, err := v.ValidateRequest(httptest.NewRequest(http.MethodGet, target, nil))
		require.NoError(t, err)
		assert.Equal(t, valid, result.Valid, "%s: %v", target, result.Errors)
	}

	req := httptest.NewRequest(http.MethodGet, "/p", nil)
	req.Header.Add("X-O", "a,1")
	req.Header.Add("X-O", "b,2")
	result, err := v.ValidateRequest(req)
	require.NoError(t, err)
	assert.True(t, result.Valid, "%v", result.Errors)
}

func TestNilAndContainerGoValues(t *testing.T) {
	one := 1
	array, object := &parser.Schema{Type: "array"}, &parser.Schema{Type: "object"}
	for name, tt := range map[string]struct {
		data   any
		schema *parser.Schema
		valid  bool
	}{
		"byte array is an array":      {[2]byte{1, 2}, &parser.Schema{Type: "array", MaxItems: &one}, false},
		"byte slice is left alone":    {[]byte{1, 2}, &parser.Schema{MaxItems: &one}, true},
		"nil slice is not an array":   {[]string(nil), array, false},
		"nil any slice is null":       {[]any(nil), &parser.Schema{Type: "null"}, true},
		"nil map is not an object":    {map[string]any(nil), object, false},
		"nil typed map is null":       {map[string]int(nil), &parser.Schema{Type: "null"}, true},
		"nil pointer is null":         {(*string)(nil), &parser.Schema{Type: "null"}, true},
		"empty slice stays an array":  {[]string{}, array, true},
		"empty array is not null":     {[]any{}, &parser.Schema{Enum: []any{[]string(nil)}}, false},
		"empty object is not null":    {map[string]any{}, &parser.Schema{Enum: []any{map[string]int(nil)}}, false},
		"null matches a nil member":   {nil, &parser.Schema{Enum: []any{[]string(nil)}}, true},
		"integer keyed map too large": {map[int]string{1: "", 2: ""}, &parser.Schema{Type: "object", MaxProperties: &one}, false},
		"integer keys are names":      {map[uint]int{7: 1}, &parser.Schema{Type: "object", Required: []string{"7"}}, true},
	} {
		t.Run(name, func(t *testing.T) {
			errs := NewSchemaValidator().Validate(tt.data, tt.schema, "v")
			assert.Equal(t, tt.valid, len(errs) == 0, "%v", errs)
		})
	}
}

func TestMatrixArrayWithoutItsNameIsEmpty(t *testing.T) {
	param := &parser.Parameter{Name: "id", In: parser.ParamInPath, Style: styleMatrix, Schema: &parser.Schema{Type: "array"}}
	value := NewParamDeserializer().DeserializePathParam(";other=1", param)
	assert.Equal(t, []any{}, value)
}

func TestEarlyDuplicateAllocatesLittle(t *testing.T) {
	arr := make([]any, 1<<20)
	for i := range arr {
		arr[i] = 0.0
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	require.True(t, hasDuplicates(arr))
	runtime.ReadMemStats(&after)
	assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(1<<20))
}

func TestNilPointerMapKeysAreNamedEmpty(t *testing.T) {
	schema := &parser.Schema{Type: "object", Required: []string{""}}
	for name, data := range map[string]any{
		"typed key": map[*time.Time]int{nil: 1},
		"any key":   map[any]int{(*time.Time)(nil): 1},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Empty(t, NewSchemaValidator().Validate(data, schema, "v"))
		})
	}
}
