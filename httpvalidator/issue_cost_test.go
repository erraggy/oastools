package httpvalidator

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// costs returns the bytes f allocated in all, and the heap in use once it has
// run while what it returned is still held.
func costs(f func() any) (allocated, retained uint64, held any) {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	held = f()
	runtime.ReadMemStats(&after)
	allocated = after.TotalAlloc - before.TotalAlloc
	runtime.GC()
	runtime.ReadMemStats(&after)
	if after.HeapAlloc > before.HeapAlloc {
		retained = after.HeapAlloc - before.HeapAlloc
	}
	return allocated, retained, held
}

// bodySpec is a document with one operation that takes a JSON body of schema.
func bodySpec(schema string) string {
	return `openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /items:
    post:
      requestBody: {required: true, content: {application/json: {schema: ` + schema + `}}}
      responses: {"200": {description: ok}}
`
}

func costValidator(t *testing.T, spec string) *Validator {
	t.Helper()
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	require.NoError(t, err)
	require.Empty(t, parsed.Errors)
	v, err := New(parsed)
	require.NoError(t, err)
	return v
}

func jsonPost(body string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/items", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	return req
}

// arrayOf is a JSON array of about size bytes holding item over and over.
func arrayOf(item string, size int) string {
	return "[" + strings.TrimSuffix(strings.Repeat(item+",", size/(len(item)+1)), ",") + "]"
}

// nested is a schema of branches applied under keyword, depth levels deep.
func nested(keyword string, depth, branches int, leaf string) string {
	schema := leaf
	for range depth {
		schema = "{" + keyword + ": [" + strings.TrimSuffix(strings.Repeat(schema+", ", branches), ", ") + "]}"
	}
	return schema
}

// requiring is an object schema that requires count properties.
func requiring(count int) string {
	var b strings.Builder
	b.WriteString("{type: object, required: [")
	for i := range count {
		fmt.Fprintf(&b, "property%d, ", i)
	}
	return b.String() + "z]}"
}

// TestWhatARequestCostsIsBounded holds requests of 25 KB to 100 KB, each
// against a document of a few KB unless it says otherwise, to a cost in memory
// that does not grow with how many errors they have or how long each one is.
func TestWhatARequestCostsIsBounded(t *testing.T) {
	const mb = 1 << 20
	badString := `{type: string, minLength: 9, pattern: "^[0-9]+$", format: email, enum: [a]}`
	paramSpec := func(path, in, schema string) string {
		return `openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  ` + path + `:
    get:
      parameters: [{name: q, in: ` + in + `, required: true, schema: ` + schema + `}]
      responses: {"200": {description: ok}}
`
	}

	tests := []struct {
		name    string
		spec    string
		strict  bool
		request func(size int) *http.Request
		// retained and allocated are the most a request may hold and allocate.
		retained, allocated uint64
		valid               bool
	}{
		{
			name:     "items that each fail several keywords",
			spec:     bodySpec("{type: array, items: " + badString + "}"),
			request:  func(size int) *http.Request { return jsonPost(arrayOf(`"x"`, size)) },
			retained: 16 * mb, allocated: 32 * mb,
		},
		{
			name:     "items that each lack many properties",
			spec:     bodySpec("{type: array, items: " + requiring(20) + "}"),
			request:  func(size int) *http.Request { return jsonPost(arrayOf(`{}`, size)) },
			retained: 16 * mb, allocated: 64 * mb,
		},
		{
			name:     "nested allOf around the items",
			spec:     bodySpec(nested("allOf", 2, 3, "{type: array, items: "+badString+"}")),
			request:  func(size int) *http.Request { return jsonPost(arrayOf(`"x"`, size)) },
			retained: 16 * mb, allocated: 64 * mb,
		},
		{
			name:     "nested anyOf around the items",
			spec:     bodySpec(nested("anyOf", 3, 3, "{type: array, items: "+badString+"}")),
			request:  func(size int) *http.Request { return jsonPost(arrayOf(`"x"`, size)) },
			retained: 4 * mb, allocated: 16 * mb,
		},
		{
			name:     "nested oneOf around the items",
			spec:     bodySpec(nested("oneOf", 3, 3, "{type: array, items: "+badString+"}")),
			request:  func(size int) *http.Request { return jsonPost(arrayOf(`"x"`, size)) },
			retained: 4 * mb, allocated: 16 * mb,
		},
		{
			name:     "nested anyOf of each item",
			spec:     bodySpec("{type: array, items: " + nested("anyOf", 3, 5, "{type: integer}") + "}"),
			request:  func(size int) *http.Request { return jsonPost(arrayOf(`"x"`, size)) },
			retained: 16 * mb, allocated: 32 * mb,
		},
		{
			name: "branches that fail before one that passes",
			spec: bodySpec("{anyOf: [" + strings.Repeat("{type: array, items: "+badString+"}, ", 25) + "{type: array}]}"),
			request: func(size int) *http.Request {
				return jsonPost(arrayOf(`"x"`, size))
			},
			valid:    true,
			retained: 4 * mb, allocated: 16 * mb,
		},
		{
			name: "a long string quoted in many messages",
			spec: bodySpec("{allOf: [" + strings.Repeat(`{pattern: "^[0-9]+$", format: email, enum: [a]}, {format: date}, {format: uri}, {format: uuid}, {format: date-time}, `, 30) + "{}]}"),
			request: func(size int) *http.Request {
				return jsonPost(`"` + strings.Repeat("x", size) + `"`)
			},
			retained: 1 * mb, allocated: 4 * mb,
		},
		{
			name: "a large array and a large object quoted in many messages",
			spec: bodySpec("{allOf: [" + strings.Repeat(`{enum: [a]}, {items: {enum: [b]}}, `, 50) + "{}]}"),
			request: func(size int) *http.Request {
				var b strings.Builder
				for i := range size / 20 {
					fmt.Fprintf(&b, `"k%d":%d,`, i, i)
				}
				return jsonPost("[" + arrayOf("1", size/2) + ",{" + strings.TrimSuffix(b.String(), ",") + "}]")
			},
			retained: 4 * mb, allocated: 16 * mb,
		},
		{
			name:   "unknown query parameters",
			spec:   paramSpec("/items", "query", "{type: string}"),
			strict: true,
			request: func(size int) *http.Request {
				var b strings.Builder
				for i := range size / 12 {
					fmt.Fprintf(&b, "param%06d&", i)
				}
				return httptest.NewRequest(http.MethodGet, "/items?"+b.String(), nil)
			},
			retained: 16 * mb, allocated: 32 * mb,
		},
		{
			name:   "unknown headers",
			spec:   paramSpec("/items", "header", "{type: string}"),
			strict: true,
			request: func(size int) *http.Request {
				req := httptest.NewRequest(http.MethodGet, "/items", nil)
				for i := range size / 12 {
					req.Header[fmt.Sprintf("X%d", i)] = []string{""}
				}
				return req
			},
			retained: 16 * mb, allocated: 32 * mb,
		},
		{
			name: "a long path value quoted in many messages",
			spec: paramSpec("/items/{q}", "path", "{allOf: ["+strings.Repeat(`{enum: [a]}, {format: email}, `, 50)+"{}]}"),
			request: func(size int) *http.Request {
				return httptest.NewRequest(http.MethodGet, "/items/"+strings.Repeat("x", size), nil)
			},
			retained: 1 * mb, allocated: 8 * mb,
		},
		{
			name: "a header of many values",
			spec: paramSpec("/items", "header", "{type: array, items: "+nested("allOf", 2, 3, "{type: integer}")+"}"),
			request: func(size int) *http.Request {
				req := httptest.NewRequest(http.MethodGet, "/items", nil)
				req.Header.Set("Q", strings.Repeat("x,", size/2))
				return req
			},
			retained: 24 * mb, allocated: 64 * mb,
		},
		{
			name: "items under a property with a name of 20 KB",
			spec: bodySpec("{properties: {" + strings.Repeat("n", 20_000) + ": {items: {type: integer}}}}"),
			request: func(size int) *http.Request {
				return jsonPost(`{"` + strings.Repeat("n", 20_000) + `":` + arrayOf(`"x"`, size) + `}`)
			},
			retained: 24 * mb, allocated: 80 * mb,
		},
		{
			name: "valid items under a property with a name of 20 KB",
			spec: bodySpec("{properties: {" + strings.Repeat("n", 20_000) + ": {items: {type: integer}}}}"),
			request: func(size int) *http.Request {
				return jsonPost(`{"` + strings.Repeat("n", 20_000) + `":` + arrayOf(`1`, size) + `}`)
			},
			valid:    true,
			retained: 4 * mb, allocated: 12 * mb,
		},
		{
			name:     "a pattern Go cannot compile",
			spec:     bodySpec(`{type: array, items: {type: string, pattern: "^(?!` + strings.Repeat("a", 1000) + `)"}}`),
			request:  func(size int) *http.Request { return jsonPost(arrayOf(`"x"`, size)) },
			retained: 16 * mb, allocated: 40 * mb,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := costValidator(t, tt.spec)
			v.StrictMode = tt.strict
			for _, size := range []int{25_000, 50_000, 100_000} {
				req := tt.request(size)
				allocated, retained, held := costs(func() any {
					result, err := v.ValidateRequest(req)
					require.NoError(t, err)
					return result
				})
				result := held.(*RequestValidationResult)
				assert.Equal(t, tt.valid, result.Valid)
				t.Logf("%3d KB: %7.1f MB allocated, %7.1f MB retained, %d errors listed",
					size/1000, float64(allocated)/mb, float64(retained)/mb, len(result.Errors))
				assert.LessOrEqual(t, retained, tt.retained, "%d KB request retains %d MB", size/1000, retained/mb)
				assert.LessOrEqual(t, allocated, tt.allocated, "%d KB request allocates %d MB", size/1000, allocated/mb)
				runtime.KeepAlive(held)
			}
		})
	}
}
