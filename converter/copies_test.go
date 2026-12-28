package converter

import (
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	oas2Header  = "swagger: '2.0'\ninfo: {title: t, version: '1'}\n"
	oas30Header = "openapi: 3.0.3\ninfo: {title: t, version: '1'}\n"
	oas31Header = "openapi: 3.1.0\ninfo: {title: t, version: '1'}\n"
)

const noBody = "responses: {'200': {description: d}}"

// members is the text of n enum members.
func members(n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "m%d,", i)
	}
	return b.String()
}

// mediaTypeList is n media types whose names begin with prefix.
func mediaTypeList(prefix string, n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "%s%d,", prefix, i)
	}
	return b.String()
}

// repeatedPaths is n paths, each with the given path item.
func repeatedPaths(n int, item string) string {
	var b strings.Builder
	b.WriteString("paths:\n")
	for i := range n {
		fmt.Fprintf(&b, "  /p%d: %s\n", i, item)
	}
	return b.String()
}

func parseRepeated(t testing.TB, doc string) *parser.ParseResult {
	t.Helper()
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(doc)))
	require.NoError(t, err)
	require.Empty(t, parsed.Errors)
	return parsed
}

// bytesAllocatedBy returns how many bytes f allocates.
func bytesAllocatedBy(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// A copy that nothing keeps is not made: what these conversions allocate stays
// near what their output holds.
func TestACopyIsNotMadeToBeDropped(t *testing.T) {
	if testing.Short() {
		t.Skip("large documents: skipped in short mode, which the race detector run uses")
	}
	properties := func(n int) string {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, "p%d: {type: string}, ", i)
		}
		return "{type: object, properties: {" + b.String() + "}}"
	}
	param := "{get: {parameters: [{name: q, in: query, schema: SCHEMA}], " + noBody + "}}"
	// each is 300 parameters whose schema is one component.
	each := func(header, component string) string {
		return header + repeatedPaths(300, strings.ReplaceAll(param, "SCHEMA", "{$ref: '#/components/schemas/O'}")) +
			"components: {schemas: {T: {type: string}, O: " + component + "}}\n"
	}
	discriminated := strings.Replace(properties(1000), "properties: {", "properties: {z: {discriminator: {propertyName: k, mapping: {a: b}}}, ", 1)
	var ownDialects strings.Builder
	ownDialects.WriteString("paths:\n")
	for i := range 300 {
		fmt.Fprintf(&ownDialects, "  /p%d: %s\n", i, strings.ReplaceAll(param, "SCHEMA",
			fmt.Sprintf("{$schema: 'https://a.example/%d', type: array, items: {$ref: '#/components/schemas/O'}}", i)))
	}
	consumes := "consumes: [" + mediaTypeList("a/b", 3000) + "]\n"
	tests := []struct {
		name, target, doc string
		// most is the most MiB the conversion may allocate.
		most uint64
	}{
		{"a media type listed again", "3.0.3", oas2Header + "produces: [" + strings.Repeat("a/b,", 3000) + "]\n" +
			repeatedPaths(1, "{get: {responses: {'200': {description: d, schema: {type: string, enum: ["+members(3000)+"]}}}}}"), 24},
		{"properties no parameter declares", "2.0", oas30Header +
			repeatedPaths(300, strings.ReplaceAll(param, "SCHEMA", "{$ref: '#/components/schemas/O'}")) +
			"components: {schemas: {O: " + properties(1000) + "}}\n", 24},
		{"properties of the elements of a parameter", "2.0", oas30Header +
			repeatedPaths(300, strings.ReplaceAll(param, "SCHEMA", "{type: array, items: {$ref: '#/components/schemas/O'}}")) +
			"components: {schemas: {O: " + properties(1000) + "}}\n", 24},
		{"an example no parameter declares", "2.0", oas30Header +
			repeatedPaths(300, strings.ReplaceAll(param, "SCHEMA", "{$ref: '#/components/schemas/O'}")) +
			"components: {schemas: {O: {type: string, example: [" + members(10_000) + "]}}}\n", 24},
		{"an enum each parameter declares", "2.0", oas30Header +
			repeatedPaths(300, strings.ReplaceAll(param, "SCHEMA", "{$ref: '#/components/schemas/O'}")) +
			"components: {schemas: {O: {type: string, enum: [" + members(5000) + "]}}}\n", 40},
		{"an enum of each position of a tuple", "2.0", oas31Header +
			repeatedPaths(2, strings.ReplaceAll(param, "SCHEMA", "{type: array, prefixItems: ["+strings.Repeat("{$ref: '#/components/schemas/O'},", 300)+"]}")) +
			"components: {schemas: {O: {type: string, enum: [" + members(20_000) + "]}}}\n", 24},
		{"an enum of each position of a draft 4 tuple", "2.0", oas30Header +
			repeatedPaths(2, strings.ReplaceAll(param, "SCHEMA", "{type: array, items: ["+strings.Repeat("{$ref: '#/components/schemas/O'},", 300)+"]}")) +
			"components: {schemas: {O: {type: string, enum: [" + members(20_000) + "]}}}\n", 24},
		{"properties beside one that is reported", "2.0", each(oas30Header, "{type: array, items: "+discriminated+"}"), 24},
		{"properties beside a $ref that is reported", "2.0", each(oas31Header,
			"{type: array, items: "+strings.Replace(properties(1000), "properties: {", "properties: {z: {$ref: '#/components/schemas/T', maxLength: 1}, ", 1)+"}"), 24},
		{"properties read by a dialect of each parameter's own", "2.0", oas31Header + ownDialects.String() +
			"components: {schemas: {T: {type: string}, O: " +
			strings.Replace(properties(1000), "properties: {", "properties: {z: {$ref: '#/components/schemas/T', maxLength: 1}, ", 1) + "}}\n", 24},
		{"properties of a later position", "2.0", each(oas31Header, "{type: array, prefixItems: [{type: string}, "+discriminated+"]}"), 24},
		{"the elements of what is no array", "2.0", each(oas30Header, "{type: string, items: "+discriminated+"}"), 24},
		{"the elements past a tuple", "2.0", each(oas31Header, "{type: array, prefixItems: [{type: string}], items: "+discriminated+"}"), 24},
		{"the positions of a tuple", "2.0", each(oas31Header, "{type: array, prefixItems: ["+strings.Repeat("{},", 1000)+"]}"), 24},
		{"the members of an allOf", "2.0", each(oas30Header, "{type: string, allOf: ["+strings.Repeat("{allOf: [{}]},", 900)+"]}"), 24},
		{"the members of nested allOfs", "2.0", each(oas30Header, strings.Repeat("{maxLength: 1, allOf: [", 900)+"{type: string}"+strings.Repeat("]}", 900)), 24},
		{"the positions of a tuple of references", "2.0", each(oas31Header, "{type: array, prefixItems: ["+strings.Repeat("{$ref: '#/components/schemas/T'},", 900)+"]}"), 24},
		{"the types of alternatives", "2.0", each(oas31Header, "{anyOf: [{type: array, prefixItems: ["+strings.Repeat("{},", 1000)+"]}, {type: object}]}"), 24},
		{"the types of alternatives that are references", "2.0", each(oas31Header, "{anyOf: [{type: array, prefixItems: ["+strings.Repeat("{$ref: '#/components/schemas/T'},", 900)+"]}, {type: object}]}"), 24},
		{"the types of nested alternatives", "2.0", each(oas31Header, strings.Repeat("{anyOf: [", 100)+"{type: array, prefixItems: ["+strings.Repeat("{},", 1000)+"]}"+strings.Repeat(", {type: object}]}", 100)), 24},
		{"the types of alternatives read many times for one parameter", "2.0", oas31Header +
			repeatedPaths(1, strings.ReplaceAll(param, "SCHEMA", "{$ref: '#/components/schemas/O'}")) +
			"components: {schemas: {O: {allOf: [" + strings.Repeat("{$ref: '#/components/schemas/P'},", 300) + "]}, P: {anyOf: [{type: array, prefixItems: [" + strings.Repeat("{},", 1000) + "]}, {type: object}]}}}\n", 48},
		{"the root media types of a body reference", "3.0.3", oas2Header + consumes +
			"parameters:\n  B: {name: b, in: body, schema: {type: string}}\n" +
			repeatedPaths(1000, "{post: {parameters: [{$ref: '#/parameters/B'}], "+noBody+"}}"), 24},
		{"the root media types of a form", "3.0.3", oas2Header + consumes +
			repeatedPaths(1000, "{post: {parameters: [{name: f, in: formData, type: string}], "+noBody+"}}"), 24},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parsed := parseRepeated(t, tt.doc)
			var result *ConversionResult
			spent := bytesAllocatedBy(func() {
				var err error
				result, err = ConvertWithOptions(WithParsed(*parsed), WithTargetVersion(tt.target))
				require.NoError(t, err)
			})
			assert.Less(t, spent, tt.most<<20, "allocated %d MB", spent>>20)
			runtime.KeepAlive(result)
		})
	}
}

// An alias gives many $refs one text in memory, and so does the conversion,
// which writes it once.
func TestALongRefWrittenOnceIsHeldOnce(t *testing.T) {
	const uses = 2000
	long := strings.Repeat("n", 50_000)
	list := func(item string) string { return strings.Repeat("        - {$ref: *r}\n", uses) + item }
	param := "      parameters:\n"
	tests := []struct{ name, target, doc string }{
		{"schemas up", "3.0.3", oas2Header + "paths: {}\ndefinitions:\n  A: {$ref: &r '#/definitions/" + long + "'}\n  B:\n    allOf:\n" + list("") + "  " + long + ": {type: string}\n"},
		{"schemas down", "2.0", oas30Header + "components:\n  schemas:\n    A: {$ref: &r '#/components/schemas/" + long + "'}\n    B:\n      allOf:\n" + list("") + "    " + long + ": {type: string}\npaths: {}\n"},
		{"parameters down", "2.0", oas30Header + "x-r: &r '#/components/parameters/" + long + "'\npaths:\n  /a:\n    get:\n      " + noBody + "\n" + param + list("") +
			"components: {parameters: {" + long + ": {name: q, in: query, schema: {type: string}}}}\n"},
		{"request bodies down", "2.0", oas30Header + "x-r: &r '#/components/requestBodies/" + long + "'\n" +
			repeatedPaths(uses, "{post: {requestBody: {$ref: *r}, "+noBody+"}}") +
			"components: {requestBodies: {" + long + ": {content: {a/b: {schema: {type: string}}}}}}\n"},
		{"request bodies up", "3.0.3", oas2Header + "x-r: &r '#/parameters/" + long + "'\n" +
			repeatedPaths(uses, "{post: {parameters: [{$ref: *r}], "+noBody+"}}") +
			"parameters: {" + long + ": {name: b, in: body, schema: {type: string}}}\n"},
		{"responses down", "2.0", oas30Header + "x-r: &r '#/components/responses/" + long + "'\n" +
			repeatedPaths(uses, "{get: {responses: {'200': {$ref: *r}}}}") +
			"components: {responses: {" + long + ": {description: d}}}\n"},
		{"deep references", "3.0.3", oas2Header + "x-r: &r '#/definitions/" + long + "/properties/p'\npaths: {}\ndefinitions:\n  B:\n    allOf:\n" + list("") +
			"  " + long + ": {properties: {p: {type: string}}}\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parsed := parseRepeated(t, tt.doc)
			held, kept := heapAfter(func() any {
				result, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion(tt.target))
				require.NoError(t, err)
				return result
			})
			assert.Less(t, held, uint64(12<<20), "the result holds %d MB", held>>20)
			runtime.KeepAlive(kept)
			spent := bytesAllocatedBy(func() {
				_, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion(tt.target))
				require.NoError(t, err)
			})
			assert.Less(t, spent, uint64(24<<20), "allocated %d MB", spent>>20)
			runtime.KeepAlive(parsed)
		})
	}
}

// One text can be a $ref in one place and the name of a component in another.
func TestALongTextIsWrittenOnceForEachForm(t *testing.T) {
	c := newConverter()
	name := "#/components/schemas/" + strings.Repeat("n", longText)
	written := 0
	for range 2 {
		assert.Equal(t, "#/definitions/"+strings.Repeat("n", longText), c.oas3RefRewriter()(name))
		assert.Equal(t, pathutil.ParameterRef(name, true), c.oas2ParameterRef(name))
		assert.Equal(t, "a"+name, c.oneText(movedRef, name, func(from string) string { written++; return "a" + from }))
	}
	assert.Equal(t, 1, written)
	assert.Equal(t, "#/definitions/A", c.oas3RefRewriter()("#/components/schemas/A"))
	assert.Len(t, c.texts, 3, "a short text is not remembered")
}

// The name a long $ref is given depends on the other names of its document.
func TestALongRefIsWrittenAnewForEachDocument(t *testing.T) {
	long := strings.Repeat("n", longText)
	c := New()
	for _, other := range []string{"T", long} {
		parsed := parseRepeated(t, oas2Header+"paths: {}\ndefinitions:\n  '"+long+"*': {type: string}\n  "+other+": {type: integer}\n  R: {allOf: [{$ref: '#/definitions/"+long+"*'}]}\n")
		want, err := New().ConvertParsed(*parsed, "3.0.3")
		require.NoError(t, err)
		got, err := c.ConvertParsed(*parsed, "3.0.3")
		require.NoError(t, err)
		assert.Equal(t, want.Document, got.Document)
	}
}

// A declaration keeps the first position of a tuple, and what the others lose is
// reported all the same.
func TestTheLaterPositionsOfADeclaredTupleAreReported(t *testing.T) {
	parsed := parseRepeated(t, oas31Header+`
paths:
  /a:
    get:
      parameters:
        - name: q
          in: query
          schema:
            type: array
            prefixItems:
              - {type: string, enum: [a]}
              - false
              - {type: object, properties: {p: {$ref: '#/components/schemas/T', maxLength: 1}}}
              - {type: array, prefixItems: [{type: string}, false]}
              - {type: object, not: {discriminator: {propertyName: k, mapping: {a: b}}}}
              -
              - {type: object, additionalProperties: [{}]}
      responses: {'200': {description: d}}
components:
  schemas:
    T: {type: string}
`)
	result, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion("2.0"))
	require.NoError(t, err)
	at := "paths./a.get.parameters[0]"
	got := make([]string, 0, len(result.Issues))
	for _, issue := range result.Issues {
		message, _, _ := strings.Cut(issue.Message, ",")
		got = append(got, strings.TrimPrefix(issue.Path, at)+" "+message)
	}
	for _, want := range []string{
		".schema.prefixItems[1] Schema uses the boolean schema 'false' at a tuple position",
		".schema.prefixItems[2].properties.p $ref #/definitions/T moved into 'allOf' with the keywords beside it",
		".schema Schema discriminator uses 'mapping' which has no OAS 2.0 equivalent; mapping dropped",
		".schema Schema holds a 1 element array in 'additionalProperties'",
		" Parameter describes a 6 element tuple",
	} {
		assert.Contains(t, got, want)
	}
	// Both tuples hold a false in their second position.
	count := 0
	for _, issue := range got {
		if strings.HasPrefix(issue, ".schema.prefixItems[1] Schema uses the boolean") {
			count++
		}
	}
	assert.Equal(t, 2, count)
	doc, ok := result.Document.(*parser.OAS2Document)
	require.True(t, ok)
	assert.Equal(t, &parser.Items{Type: "string", Enum: []any{"a"}}, doc.Paths["/a"].Get.Parameters[0].Items)
}

// The media types of one document's root list are not those of the next.
func TestAConverterReadsTheRootMediaTypesOfEachDocument(t *testing.T) {
	doc := func(consumes string) string {
		return oas2Header + "consumes: [" + consumes + "]\nparameters:\n  B: {name: b, in: body, schema: {type: string}}\npaths:\n" +
			"  /form: {post: {parameters: [{name: f, in: formData, type: string}], " + noBody + "}}\n" +
			"  /body: {post: {consumes: [a/b], parameters: [{$ref: '#/parameters/B'}], " + noBody + "}}\n"
	}
	c := New()
	for _, consumes := range []string{"multipart/form-data", "a/b", "application/x-www-form-urlencoded"} {
		parsed := parseRepeated(t, doc(consumes))
		want, err := New().ConvertParsed(*parsed, "3.0.3")
		require.NoError(t, err)
		got, err := c.ConvertParsed(*parsed, "3.0.3")
		require.NoError(t, err)
		assert.Equal(t, want.Document, got.Document, consumes)
	}
}
