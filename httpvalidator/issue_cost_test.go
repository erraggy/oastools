package httpvalidator

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/internal/docpath"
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

// TestWhatARequestCostsIsBounded holds requests of 10 KB and 40 KB, each
// against a document of a few KB unless it says otherwise, to a cost in memory
// that does not grow with how many errors they have or how long each one is. The
// limits are small so that the test is fast: TestTheDefaultLimits covers the
// default ones.
func TestWhatARequestCostsIsBounded(t *testing.T) {
	const mb = 1 << 20
	// The most a request may hold, and allocate in all.
	const maxRetained, maxAllocated = uint64(2 * mb), uint64(8 * mb)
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
		valid   bool
	}{
		{
			name:    "items that each fail several keywords",
			spec:    bodySpec("{type: array, items: " + badString + "}"),
			request: func(size int) *http.Request { return jsonPost(arrayOf(`"x"`, size)) },
		},
		{
			name:    "items that each lack many properties",
			spec:    bodySpec("{type: array, items: " + requiring(20) + "}"),
			request: func(size int) *http.Request { return jsonPost(arrayOf(`{}`, size)) },
		},
		{
			name:    "nested allOf around the items",
			spec:    bodySpec(nested("allOf", 2, 3, "{type: array, items: "+badString+"}")),
			request: func(size int) *http.Request { return jsonPost(arrayOf(`"x"`, size)) },
		},
		{
			name:    "nested anyOf around the items",
			spec:    bodySpec(nested("anyOf", 3, 3, "{type: array, items: "+badString+"}")),
			request: func(size int) *http.Request { return jsonPost(arrayOf(`"x"`, size)) },
		},
		{
			name:    "nested oneOf around the items",
			spec:    bodySpec(nested("oneOf", 3, 3, "{type: array, items: "+badString+"}")),
			request: func(size int) *http.Request { return jsonPost(arrayOf(`"x"`, size)) },
		},
		{
			name:    "nested anyOf of each item",
			spec:    bodySpec("{type: array, items: " + nested("anyOf", 3, 5, "{type: integer}") + "}"),
			request: func(size int) *http.Request { return jsonPost(arrayOf(`"x"`, size)) },
		},
		{
			name: "branches that fail before one that passes",
			spec: bodySpec("{anyOf: [" + strings.Repeat("{type: array, items: "+badString+"}, ", 25) + "{type: array}]}"),
			request: func(size int) *http.Request {
				return jsonPost(arrayOf(`"x"`, size))
			},
			valid: true,
		},
		{
			name: "a long string quoted in many messages",
			spec: bodySpec("{allOf: [" + strings.Repeat(`{pattern: "^[0-9]+$", format: email, enum: [a]}, {format: date}, {format: uri}, {format: uuid}, {format: date-time}, `, 30) + "{}]}"),
			request: func(size int) *http.Request {
				return jsonPost(`"` + strings.Repeat("x", size) + `"`)
			},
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
		},
		{
			name: "a long path value quoted in many messages",
			spec: paramSpec("/items/{q}", "path", "{allOf: ["+strings.Repeat(`{enum: [a]}, {format: email}, `, 50)+"{}]}"),
			request: func(size int) *http.Request {
				return httptest.NewRequest(http.MethodGet, "/items/"+strings.Repeat("x", size), nil)
			},
		},
		{
			name: "a header of many values",
			spec: paramSpec("/items", "header", "{type: array, items: "+nested("allOf", 2, 3, "{type: integer}")+"}"),
			request: func(size int) *http.Request {
				req := httptest.NewRequest(http.MethodGet, "/items", nil)
				req.Header.Set("Q", strings.Repeat("x,", size/2))
				return req
			},
		},
		{
			name: "items under a property with a name of 20 KB",
			spec: bodySpec("{properties: {" + strings.Repeat("n", 20_000) + ": {items: {type: integer}}}}"),
			request: func(size int) *http.Request {
				return jsonPost(`{"` + strings.Repeat("n", 20_000) + `":` + arrayOf(`"x"`, size) + `}`)
			},
		},
		{
			name: "valid items under a property with a name of 20 KB",
			spec: bodySpec("{properties: {" + strings.Repeat("n", 20_000) + ": {items: {type: integer}}}}"),
			request: func(size int) *http.Request {
				return jsonPost(`{"` + strings.Repeat("n", 20_000) + `":` + arrayOf(`1`, size) + `}`)
			},
			valid: true,
		},
		{
			name:    "a pattern Go cannot compile",
			spec:    bodySpec(`{type: array, items: {type: string, pattern: "^(?!` + strings.Repeat("a", 1000) + `)"}}`),
			request: func(size int) *http.Request { return jsonPost(arrayOf(`"x"`, size)) },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := costValidator(t, tt.spec)
			v.StrictMode = tt.strict
			v.MaxIssues, v.MaxIssueBytes = 500, mb/2
			for _, size := range []int{10_000, 40_000} {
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
				assert.LessOrEqual(t, retained, maxRetained, "%d KB request retains %d MB", size/1000, retained/mb)
				assert.LessOrEqual(t, allocated, maxAllocated, "%d KB request allocates %d MB", size/1000, allocated/mb)
				runtime.KeepAlive(held)
			}
		})
	}
}

// TestAnUnappliedKeywordPastTheLimitBuildsNoPath holds a keyword that could not
// be applied to what any other error past the limits costs: no text of its
// path, however long, and however many values reach it.
func TestAnUnappliedKeywordPastTheLimitBuildsNoPath(t *testing.T) {
	const count, nameSize = 5_000, 50_000
	name := strings.Repeat("n", nameSize)
	broken := &parser.Schema{ExclusiveMinimum: json.Number("x"), ExclusiveMaximum: json.Number("y")}
	schema := &parser.Schema{Properties: map[string]*parser.Schema{name: {AllOf: []*parser.Schema{{Items: broken}, {Items: broken}}}}}
	items := make([]any, count)
	for i := range items {
		items[i] = 1.0
	}
	data := map[string]any{name: items}
	sv := NewSchemaValidator()
	sv.MaxIssues = 10
	allocated, _, held := costs(func() any {
		got, omitted := sv.ValidateCounted(data, schema, "body")
		return limited{errors: got, omittedErrors: omitted}
	})
	result := held.(limited)
	assert.Len(t, result.errors, 10)
	assert.Equal(t, 2*count-10, result.omittedErrors)
	t.Logf("%.1f MB allocated", float64(allocated)/(1<<20))
	// Written once for each value, the paths are 250 MB.
	assert.Less(t, allocated, uint64(16<<20))
}

// TestThePathAboveAnErrorIsReadOnce counts the work an error past the limits
// takes: the path above it, which may be nearly as long as the request, is
// neither written nor compared again. It is overwritten here once it was read,
// which a second reading or writing of it would show.
func TestThePathAboveAnErrorIsReadOnce(t *testing.T) {
	const base = "body"
	long := strings.Repeat("n", 1000)
	var list []ValidationError
	kept := newKeptIssues(1, -1)
	run := schemaRun{schemaIssues: schemaIssues{kept: &kept, list: &list}, report: reportAll, paths: &pathWriter{base: base}}
	root := valuePath{}
	above := valuePath{parent: &root, depth: 1}
	item := valuePath{parent: &above, depth: 2, isItem: true}
	run.paths.toProperty(&above, long)
	for i := range 3 { // the third is past the first, and says so with a cut
		run.paths.toItem(&item, i)
		if run.fails(&item) {
			run.add(&item, SeverityError, "wrong")
		}
	}
	require.Len(t, list, 1)
	require.True(t, strings.HasSuffix(list[0].Path, long+"[0]"))

	end := len(base) + 1 + len(long)
	copy(run.paths.buf, strings.Repeat("!", end)) // which sorts before what was there
	for i := 3; i < 20; i++ {
		run.paths.toItem(&item, i)
		assert.False(t, run.fails(&item), "item %d: the path above it was compared again", i)
		assert.Equal(t, fmt.Sprintf("%s[%d]", strings.Repeat("!", end), i), string(run.paths.bytes(&item)),
			"item %d: the path above it was written again", i)
	}

	// Another value is another path, whatever its depth.
	run.paths.toProperty(&above, "a")
	run.paths.toItem(&item, 0)
	assert.Equal(t, "!!!!.a[0]", string(run.paths.bytes(&item)))
	assert.Equal(t, "!!!!.a", string(run.paths.bytes(&above)))
}

// TestAPathIsWrittenAsItsSteps moves over the values of a tree in the ways a
// validation does, up and down and from one to the next, and holds every path, and
// what it is compared as, to one built from its steps.
func TestAPathIsWrittenAsItsSteps(t *testing.T) {
	names := []string{"a", "b[1", "b", "12", "[2]", "", strings.Repeat("n", 100), strings.Repeat("n", 100) + "1"}
	r := rand.New(rand.NewPCG(7, 8))
	checked := 0
	for range 200 {
		paths := &pathWriter{base: "body[1"}
		last := "zzz"
		check := func(at *valuePath, want string) {
			for range r.IntN(3) {
				checked++
				switch r.IntN(5) {
				case 0:
					require.Equal(t, want, string(paths.bytes(at)))
				case 1:
					require.Equal(t, want, paths.text(at))
				case 2:
					message := strings.Repeat("m", r.IntN(300))
					require.Equal(t, (&pathWriter{base: want}).hash(&valuePath{}, message), paths.hash(at, message))
				default:
					require.Equal(t, docpath.Compare(want, last) > 0, paths.after(at, last), "%q after %q", want, last)
					if r.IntN(4) == 0 {
						last = []string{want, want + ".a", want + "[1]", want + "2]", "body[1.a", "body[1[1]"}[r.IntN(6)]
					}
				}
			}
		}
		var walk func(at *valuePath, want string)
		walk = func(at *valuePath, want string) {
			check(at, want)
			for range r.IntN(3) { // the members of a composition read one value again
				if at.depth == 5 {
					return
				}
				step := valuePath{parent: at, depth: at.depth + 1, isItem: r.IntN(2) == 0}
				for i := range r.IntN(4) {
					below := want
					if step.isItem {
						i *= r.IntN(12)
						paths.toItem(&step, i)
						below += fmt.Sprintf("[%d]", i)
					} else {
						name := names[r.IntN(len(names))]
						paths.toProperty(&step, name)
						below += "." + name
					}
					walk(&step, below)
					check(at, want)
					check(&step, below)
				}
				check(at, want)
			}
		}
		walk(&valuePath{}, paths.base)
	}
	require.Greater(t, checked, 5000)
}

// TestTwoErrorsHaveTwoHashes covers a path and a message that read alike once
// joined.
func TestTwoErrorsHaveTwoHashes(t *testing.T) {
	hash := func(path, message string) [32]byte { return (&pathWriter{base: path}).hash(&valuePath{}, message) }
	assert.Equal(t, hash("ab", "c"), hash("ab", "c"))
	assert.NotEqual(t, hash("ab", "c"), hash("a", "bc"))
}
