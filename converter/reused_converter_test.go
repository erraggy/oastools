package converter

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// configured returns a Converter with the options of c and nothing else.
func configured(c *Converter) *Converter {
	return &Converter{
		StrictMode: c.StrictMode, IncludeInfo: c.IncludeInfo, UserAgent: c.UserAgent, SourceMap: c.SourceMap,
		ApplyExtensionsBesideRef: c.ApplyExtensionsBesideRef,
		MaxIssues:                c.MaxIssues, MaxIssueBytes: c.MaxIssueBytes, MaxOutputBytes: c.MaxOutputBytes,
	}
}

// requireAsFresh converts parsed with c and requires what a new Converter gives,
// and that c holds nothing of the conversion afterwards, so that a field added to
// Converter and not cleared fails here.
func requireAsFresh(t *testing.T, c *Converter, parsed *parser.ParseResult, target, name string) error {
	t.Helper()
	want, wantErr := configured(c).ConvertParsed(*parsed, target)
	got, err := c.ConvertParsed(*parsed, target)
	require.Equal(t, wantErr, err, name)
	require.Equal(t, configured(c), c, "%s: the Converter holds something of the conversion", name)
	if want == nil {
		require.Nil(t, got, name)
		return err
	}
	require.Equal(t, want, got, name)
	wantText, err := json.Marshal(want.Document)
	require.NoError(t, err)
	gotText, err := json.Marshal(got.Document)
	require.NoError(t, err)
	require.Equal(t, string(wantText), string(gotText), name)
	return wantErr
}

// One Converter gives each of many documents what a new one gives it, in any
// order, with conversions that are refused or fail between them.
func TestAReusedConverterConvertsAsAFreshOne(t *testing.T) {
	if testing.Short() {
		t.Skip("large documents: skipped in short mode, which the race detector run uses")
	}
	type run struct {
		name, target string
		parsed       *parser.ParseResult
	}
	cases := append(limitCases(), longTextCases()...)
	runs := make([]run, 0, len(cases)+len(repeatedTexts())+2*len(reportedParts)+3)
	for _, tt := range cases {
		runs = append(runs, run{tt.name, tt.target, parseForLimit(t, tt.doc)})
	}
	for _, tt := range repeatedTexts() {
		runs = append(runs, run{tt.name, tt.target, parseRepeated(t, tt.doc(20))})
	}
	for _, part := range reportedParts {
		parsed := parseRepeated(t, oas31Header+repeatedPaths(2, "{get: {parameters: [{name: q, in: query, schema: {type: array, items: "+part+"}}], "+noBody+"}}")+
			"components: {schemas: {T: {type: string}}}\n")
		runs = append(runs, run{part, "2.0", parsed}, run{part, "3.0.3", parsed})
	}
	loop := &parser.PathItem{Get: &parser.Operation{}}
	loop.Get.Callbacks = map[string]*parser.Callback{"c": {"u": loop}}
	runs = append(runs,
		run{"no conversion", "3.1.0", parseRepeated(t, oas31Header+"paths: {}\n")},
		run{"a cycle", "3.1.0", &parser.ParseResult{Version: "3.0.3", OASVersion: parser.OASVersion303, Document: &parser.OAS3Document{Paths: parser.Paths{"/a": loop}}}},
		run{"another type", "2.0", &parser.ParseResult{Version: "3.0.3", OASVersion: parser.OASVersion303, Document: &parser.OAS2Document{}}},
	)

	c := New()
	r := rand.New(rand.NewPCG(1, 2))
	refused, failed := 0, 0
	for range 2 {
		for _, i := range r.Perm(len(runs)) {
			tt := runs[i]
			c.SourceMap, c.StrictMode, c.MaxOutputBytes = tt.parsed.SourceMap, r.IntN(4) == 0, 0
			if r.IntN(2) == 0 && tt.parsed.SourceSize > 0 {
				// Stopped somewhere on the way, or not at all.
				c.MaxOutputBytes = int(tt.parsed.SourceSize) * (1 + r.IntN(20))
				if requireAsFresh(t, c, tt.parsed, tt.target, tt.name) != nil && !c.StrictMode {
					refused++
				}
				c.MaxOutputBytes = 0
			}
			if requireAsFresh(t, c, tt.parsed, tt.target, tt.name) != nil {
				failed++
			}
		}
	}
	assert.Greater(t, refused, 5)
	assert.Greater(t, failed, 5)
}

// What the converter remembers of one document may be right for the next one
// almost always, so each of these differs only in what is remembered.
func TestAConverterTakesNothingFromTheDocumentBefore(t *testing.T) {
	body := func(consumes string) string {
		return oas2Header + "consumes: [" + consumes + "]\nparameters:\n  B: {name: b, in: body, schema: {type: string, enum: [" + members(300) + "]}}\n" +
			repeatedPaths(3, "{post: {consumes: [application/json], parameters: [{$ref: '#/parameters/B'}], "+noBody+"}}") +
			"  /q: {post: {consumes: [a/b], parameters: [{$ref: '#/parameters/B'}], " + noBody + "}}\n"
	}
	served := func(host, basePath string) string {
		return oas2Header + "host: " + host + "\nbasePath: " + basePath + "\nschemes: [https]\n" +
			repeatedPaths(300, "{get: {schemes: [https], "+noBody+"}}")
	}
	for name, tt := range map[string]struct{ first, second, target string }{
		"root media types": {body("application/json"), body("application/xml"), "3.0.3"},
		"server address":   {served("first.example", "/v1"), served("second.example", "/v2"), "3.0.3"},
	} {
		t.Run(name, func(t *testing.T) {
			first, second := parseRepeated(t, tt.first), parseRepeated(t, tt.second)
			c := New()
			for range 2 {
				require.NoError(t, requireAsFresh(t, c, first, tt.target, "first"))
				require.NoError(t, requireAsFresh(t, c, second, tt.target, "second"))
				// Refused by the output limit, once the first copies are written.
				c.MaxOutputBytes = int(first.SourceSize) + 5000
				requireRefused(t, requireAsFresh(t, c, first, tt.target, "refused"), int64(c.MaxOutputBytes))
				c.MaxOutputBytes = 0
				require.NoError(t, requireAsFresh(t, c, second, tt.target, "after a refusal"))
				c.StrictMode = true
				_ = requireAsFresh(t, c, first, tt.target, "strict")
				c.StrictMode = false
				require.NoError(t, requireAsFresh(t, c, second, tt.target, "after an error"))
			}
		})
	}
}

// What a const says depends on the version, and one schema may be in documents of
// two versions.
func TestAConverterReadsASchemaAnewForEachVersion(t *testing.T) {
	at31 := parseRepeated(t, oas31Header+`
paths:
  /a:
    get:
      parameters: [{name: q, in: query, schema: {anyOf: [{const: 1}, {type: object}]}}]
      responses: {'200': {description: d}}
`)
	at30 := *at31
	at30.Version, at30.OASVersion = "3.0.3", parser.OASVersion303
	c := New()
	for range 2 {
		require.NoError(t, requireAsFresh(t, c, at31, "2.0", "3.1"))
		require.NoError(t, requireAsFresh(t, c, &at30, "2.0", "3.0"))
	}
}

// Each declaration is read into the schemas of the one before it, so what is kept
// of one must not change when the next is read.
func TestADeclarationIsKeptApartFromTheNext(t *testing.T) {
	parsed := parseRepeated(t, oas30Header+`
paths:
  /a:
    get:
      parameters:
        - {name: a, in: query, schema: {$ref: '#/components/schemas/A'}}
        - {name: b, in: query, schema: {$ref: '#/components/schemas/B'}}
        - {name: c, in: query, schema: {type: array, maxItems: 7, x-e: {k: [c]}, items: {type: number, maximum: 7, enum: [7], x-e: {k: [ci]}}}}
      responses:
        '200':
          description: d
          headers:
            H: {schema: {$ref: '#/components/schemas/A'}}
            I: {schema: {$ref: '#/components/schemas/B'}}
components:
  schemas:
    A: {x-e: {k: [a]}, allOf: [{type: array, maxItems: 2, default: [x], items: {x-e: {k: [ai]}, allOf: [{type: string, maxLength: 3, enum: [x, y]}]}}]}
    B: {x-e: {k: [b]}, allOf: [{type: array, maxItems: 4, default: [1], items: {x-e: {k: [bi]}, allOf: [{type: integer, maximum: 5, enum: [1, 2]}]}}]}
`)
	ptr := func(n int) *int { return &n }
	bound := func(n float64) *float64 { return &n }
	ext := func(name string) map[string]any { return map[string]any{"x-e": map[string]any{"k": []any{name}}} }
	itemsOfA := &parser.Items{Type: "string", MaxLength: ptr(3), Enum: []any{"x", "y"}, Extra: ext("ai")}
	itemsOfB := &parser.Items{Type: "integer", Maximum: bound(5), Enum: []any{1, 2}, Extra: ext("bi")}
	itemsOfC := &parser.Items{Type: "number", Maximum: bound(7), Enum: []any{7}, Extra: ext("ci")}

	result, err := New().ConvertParsed(*parsed, "2.0")
	require.NoError(t, err)
	doc, ok := result.Document.(*parser.OAS2Document)
	require.True(t, ok)
	get := doc.Paths["/a"].Get
	require.Len(t, get.Parameters, 3)
	for i, want := range []struct {
		items    *parser.Items
		maxItems int
		extra    map[string]any
		byDef    any
	}{{itemsOfA, 2, ext("a"), []any{"x"}}, {itemsOfB, 4, ext("b"), []any{1}}, {itemsOfC, 7, ext("c"), nil}} {
		param := get.Parameters[i]
		assert.Equal(t, want.items, param.Items, param.Name)
		assert.Equal(t, ptr(want.maxItems), param.MaxItems, param.Name)
		assert.Equal(t, want.extra, param.Extra, param.Name)
		assert.Equal(t, want.byDef, param.Default, param.Name)
	}
	headers := get.Responses.Codes["200"].Headers
	assert.Equal(t, itemsOfA, headers["H"].Items)
	assert.Equal(t, itemsOfB, headers["I"].Items)

	// Nor do two uses of one component share anything.
	get.Parameters[0].Items.Enum[0] = "changed"
	get.Parameters[0].Items.Extra["x-e"].(map[string]any)["k"].([]any)[0] = "changed"
	*get.Parameters[0].Items.MaxLength = 9
	assert.Equal(t, itemsOfA, headers["H"].Items)
	src, ok := parsed.OAS3Document()
	require.True(t, ok)
	assert.Equal(t, []any{"x", "y"}, src.Components.Schemas["A"].AllOf[0].Items.(*parser.Schema).AllOf[0].Enum)
}

// Every declaration of a document is what it is alone, whichever were read before
// it. The elements of an array, of an array in it and of a tuple are read into
// schemas used again, as the array itself is.
func TestEachOfManyDeclarationsIsAsItIsAlone(t *testing.T) {
	both := []string{
		"{type: array, items: {allOf: [{type: string}]}}",
		"{allOf: [{type: integer}]}",
		"{allOf: [{type: array, items: {allOf: [{type: boolean}]}}]}",
		"{type: array, items: {type: array, items: {allOf: [{type: string, maxLength: 3}]}}}",
		"{type: array, items: {allOf: [{type: array, maxItems: 2, items: {allOf: [{type: number, maximum: 4, x-e: [n]}]}}]}}",
		"{type: array, items: [{allOf: [{type: integer, minimum: 2}]}, {allOf: [{type: string}]}]}",
		"{type: array, items: {type: array, items: [{allOf: [{type: boolean}]}, {type: string}]}}",
		"{anyOf: [{type: array, items: {allOf: [{type: number}]}}, {type: object}]}",
		"{oneOf: [{type: array, items: {$ref: '#/components/schemas/T'}}, {type: string}]}",
		"{$ref: '#/components/schemas/T'}",
	}
	later := []string{
		"{type: array, prefixItems: [{allOf: [{type: integer, maximum: 9}]}, {allOf: [{type: string}]}]}",
		"{type: array, prefixItems: [{type: array, prefixItems: [{allOf: [{type: boolean}]}]}], items: {allOf: [{type: string}]}}",
		"{allOf: [{type: array, prefixItems: [{$ref: '#/components/schemas/T'}]}]}",
		"{type: array, items: {anyOf: [{const: 1}, {type: object}]}}",
	}
	const components = "components: {schemas: {T: {allOf: [{type: array, minItems: 1, items: {allOf: [{type: string, enum: [t]}]}}]}}}\n"
	for header, schemas := range map[string][]string{oas30Header: both, oas31Header: append(later, both...)} {
		convert := func(schemas []string) *parser.Operation {
			var params, headers strings.Builder
			for i, schema := range schemas {
				fmt.Fprintf(&params, "        - {name: q%d, in: query, schema: %s}\n", i, schema)
				fmt.Fprintf(&headers, "            H%d: {schema: %s}\n", i, schema)
			}
			parsed := parseRepeated(t, header+"paths:\n  /a:\n    get:\n      parameters:\n"+params.String()+
				"      responses:\n        '200':\n          description: d\n          headers:\n"+headers.String()+components)
			result, err := New().ConvertParsed(*parsed, "2.0")
			require.NoError(t, err)
			doc, ok := result.Document.(*parser.OAS2Document)
			require.True(t, ok)
			return doc.Paths["/a"].Get
		}
		alone := make([]*parser.Operation, len(schemas))
		for i, schema := range schemas {
			alone[i] = convert([]string{schema})
			require.NotEmpty(t, alone[i].Responses.Codes["200"].Headers["H0"].Type, schema)
		}
		r := rand.New(rand.NewPCG(1, 2))
		for range 30 {
			order := r.Perm(len(schemas))
			listed := make([]string, len(order))
			for at, i := range order {
				listed[at] = schemas[i]
			}
			got := convert(listed)
			for at, i := range order {
				want := *alone[i].Parameters[0]
				want.Name = got.Parameters[at].Name
				require.Equal(t, &want, got.Parameters[at], "%s after %v", schemas[i], listed[:at])
				require.Equal(t, alone[i].Responses.Codes["200"].Headers["H0"], got.Responses.Codes["200"].Headers[fmt.Sprintf("H%d", at)], schemas[i])
			}
		}
	}
}
