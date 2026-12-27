package converter

import (
	"fmt"
	"runtime"
	"strings"
	"testing"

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
	properties := func(n int) string {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, "p%d: {type: string}, ", i)
		}
		return "{type: object, properties: {" + b.String() + "}}"
	}
	param := "{get: {parameters: [{name: q, in: query, schema: SCHEMA}], " + noBody + "}}"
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

// An alias gives many $refs one text in memory, and so does the conversion.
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
			runtime.KeepAlive(parsed)
		})
	}
}

// The schema of a declaration is copied without what no declaration takes from
// it, and what that part has to report is still reported.
func TestACopyOfADeclaredSchemaReportsWhatTheWholeDoes(t *testing.T) {
	kept := []string{
		"properties: {p: {$ref: '#/components/schemas/T', maxLength: 1}}",
		"properties: {p: {discriminator: {propertyName: k, mapping: {a: b}}}}",
		"patternProperties: {p: {prefixItems: [false]}}",
		"not: {items: [{}], additionalItems: [{}]}",
		"additionalProperties: [{}]",
		"unevaluatedItems: [{}]",
		"unevaluatedProperties: [{}]",
		"if: {additionalProperties: [{}]}",
	}
	dropped := []string{
		"properties: {p: {type: string}}", "patternProperties: {p: {}}", "dependentSchemas: {p: {}}", "$defs: {p: {}}",
		"additionalProperties: false", "unevaluatedProperties: {}", "unevaluatedItems: {}", "propertyNames: {}",
		"not: {}", "contains: {}", "contentSchema: {}", "if: {}", "then: {}", "else: {}",
	}
	read := func(t *testing.T, keyword string) *parser.Schema {
		parsed := parseRepeated(t, oas31Header+"paths: {}\ncomponents: {schemas: {T: {type: string}, S: {type: string, enum: [a], x-e: 1, default: a, "+keyword+"}}}\n")
		doc, ok := parsed.OAS3Document()
		require.True(t, ok)
		return doc.Components.Schemas["S"]
	}
	for _, keyword := range kept {
		s, c := read(t, keyword), New()
		assert.False(t, c.nothingToReport(s), keyword)
		assert.False(t, c.nothingToReport(s), "remembered: %s", keyword)
		want := s.DeepCopy()
		assert.Equal(t, want, c.copyDeclared(s), keyword)
	}
	// Beside a $ref every keyword is reported.
	s := read(t, "$ref: 'other.yaml#/S', properties: {p: {type: string}}")
	assert.Equal(t, s.DeepCopy(), New().copyDeclared(s))
	for _, keyword := range dropped {
		s, c := read(t, keyword), New()
		assert.True(t, c.nothingToReport(s), keyword)
		got := c.copyDeclared(s)
		assert.Equal(t, &parser.Schema{Type: "string", Enum: []any{"a"}, Default: "a", Extra: map[string]any{"x-e": 1}}, got, keyword)
		// The map is its own, since a pass may write to it.
		got.Extra["x-f"] = true
		assert.NotContains(t, s.Extra, "x-f")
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
