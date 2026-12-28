package converter

import (
	"fmt"
	"strings"
	"testing"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/oaserrors"
	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Each document refers many times to something of which the conversion writes
// little, so what is left out must not be counted at each use.
func TestWhatIsLeftOutOfACopyIsNotCounted(t *testing.T) {
	text := strings.Repeat("d", 1<<20)
	object := func(n int) string {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, "p%d: {type: string}, ", i)
		}
		return "{type: object, properties: {" + b.String() + "}}"
	}
	aliases := func(n int, to string) string {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, "    A%d: {$ref: '#/components/%s'}\n", i, to)
		}
		return b.String()
	}
	for _, tt := range []struct{ name, doc string }{
		{"an operation the path declares itself", oas31Header +
			repeatedPaths(70, "{$ref: '#/components/pathItems/I', get: {"+noBody+"}}") +
			"components: {pathItems: {I: {get: {description: " + text + ", " + noBody + "}}}}\n"},
		{"the callbacks of a path item", oas31Header +
			repeatedPaths(70, "{$ref: '#/components/pathItems/I'}") +
			"components: {pathItems: {I: {get: {callbacks: {c: {u: {get: {description: " + text + ", " + noBody + "}}}}, " + noBody + "}}}}\n"},
		{"a method OAS 2.0 lacks", oas31Header +
			repeatedPaths(70, "{$ref: '#/components/pathItems/I'}") +
			"components: {pathItems: {I: {trace: {description: " + text + ", " + noBody + "}}}}\n"},
		{"the properties of a header", oas30Header +
			repeatedPaths(200, "{get: {responses: {'200': {description: d, headers: {H: {$ref: '#/components/headers/H'}}}}}}") +
			"components: {headers: {H: {schema: " + object(1000) + "}}}\n"},
		{"the properties of a parameter", oas30Header + "paths: {}\ncomponents:\n  parameters:\n" +
			"    P: {name: q, in: query, schema: " + object(1000) + "}\n" + aliases(200, "parameters/P")},
		{"the properties of a deep parameter", oas31Header +
			repeatedPaths(200, "{get: {parameters: [{$ref: '#/webhooks/w/get/parameters/0'}], "+noBody+"}}") +
			"webhooks: {w: {get: {parameters: [{name: q, in: query, schema: " + object(1000) + "}], " + noBody + "}}}\n"},
		{"the other media types of a request body", oas30Header + "paths: {}\ncomponents:\n  requestBodies:\n" +
			"    B: {content: {application/json: {schema: {type: string}}, a/b: {schema: " + object(1000) + "}}}\n" + aliases(200, "requestBodies/B")},
		{"the other flows of a security scheme", oas30Header + "paths: {}\ncomponents:\n  securitySchemes:\n" +
			"    S: {type: oauth2, flows: {implicit: {authorizationUrl: 'https://a.example', scopes: {a: " + text + "}}, password: {tokenUrl: 'https://a.example', scopes: {a: b}}}}\n" + aliases(70, "securitySchemes/S")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			parsed := parseRepeated(t, tt.doc)
			free, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion("2.0"), WithMaxOutputBytes(-1))
			require.NoError(t, err)
			require.Less(t, writtenBytes(t, free.Document), 2<<20)
			got, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion("2.0"), WithMaxOutputBytes(8<<20))
			require.NoError(t, err)
			assert.Equal(t, free.Document, got.Document)
			_, err = ConvertWithOptions(WithParsed(*parsed), WithTargetVersion("2.0"))
			require.NoError(t, err)
		})
	}
}

// A document that needs no conversion is held to the limit a converted one is.
func TestADocumentOfTheTargetVersionCountsAsAnyOther(t *testing.T) {
	for _, tt := range []struct{ header, version string }{{oas2Header, "2.0"}, {oas30Header, "3.0.3"}, {oas31Header, "3.1.0"}} {
		doc := tt.header + "paths: {}\nx-e: " + strings.Repeat("e", 2000) + "\n"
		parsed := parseRepeated(t, doc)
		for _, target := range []string{"2.0", "3.0.3", "3.1.0"} {
			result, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion(target), WithMaxOutputBytes(1024))
			requireRefused(t, err, 1024)
			assert.Nil(t, result)
			_, err = ConvertWithOptions(WithParsed(*parsed), WithTargetVersion(target), WithMaxOutputBytes(len(doc)-1))
			requireRefused(t, err, int64(len(doc)-1))
			for _, limit := range []int{len(doc) + 100, 0, -1} {
				_, err = ConvertWithOptions(WithParsed(*parsed), WithTargetVersion(target), WithMaxOutputBytes(limit))
				require.NoError(t, err)
			}
		}
	}
}

// cyclicValue is a value of the kind only a document built in Go holds, which
// reaches itself in each way one can.
func cyclicValue() *reachesItself {
	value := &reachesItself{Name: strings.Repeat("n", 100)}
	value.Self = value
	return value
}

// A value may reach itself, and an extension of a type the parser does not know
// is carried as it is, so no conversion meets the end of one it counts.
func TestAValueThatReachesItselfIsCounted(t *testing.T) {
	list := []any{nil, "ab"}
	list[0] = list
	table := map[string]any{"ab": 1}
	table["self"] = table
	type pair struct{ Left, Right *pair }
	both := &pair{}
	both.Left, both.Right = both, both
	for name, value := range map[string]any{"pointer": cyclicValue(), "list": list, "map": table, "two ways": both} {
		assert.Less(t, writtenSize(value), int64(1000), name)
	}
	// Reached twice and not through itself, a value is written twice.
	shared := &reachesItself{Name: strings.Repeat("n", 1000)}
	assert.Greater(t, writtenSize([]any{shared, shared, map[string]any{"a": shared}}), int64(3000))

	extra := func() map[string]any { return map[string]any{"x-value": cyclicValue()} }
	schema := func() *parser.Schema { return &parser.Schema{Type: "string", Extra: extra()} }
	ok := func() *parser.Responses {
		return &parser.Responses{Codes: map[string]*parser.Response{"200": {Description: "d", Headers: map[string]*parser.Header{
			"H": {Ref: "#/components/headers/H"}, "I": {Schema: &parser.Schema{Ref: "#/components/schemas/S"}}}}}}
	}
	at3 := func() any {
		return &parser.OAS3Document{
			OpenAPI: "3.1.0", OASVersion: parser.OASVersion310, Info: &parser.Info{Title: "t", Version: "1", Extra: extra()},
			Paths: parser.Paths{"/a": {Ref: "#/components/pathItems/I"}, "/b": {Get: &parser.Operation{
				Parameters: []*parser.Parameter{{Name: "q", In: "query", Schema: &parser.Schema{Ref: "#/components/schemas/S"}}}, Responses: ok()}}},
			Components: &parser.Components{
				Schemas:         map[string]*parser.Schema{"S": schema()},
				PathItems:       map[string]*parser.PathItem{"I": {Extra: extra(), Get: &parser.Operation{Responses: ok(), Extra: extra()}}},
				Headers:         map[string]*parser.Header{"H": {Schema: schema(), Extra: extra()}},
				Parameters:      map[string]*parser.Parameter{"P": {Name: "p", In: "query", Schema: schema(), Extra: extra()}, "Q": {Ref: "#/components/parameters/P"}},
				RequestBodies:   map[string]*parser.RequestBody{"B": {Content: map[string]*parser.MediaType{"a/b": {Schema: schema()}}, Extra: extra()}, "C": {Ref: "#/components/requestBodies/B"}},
				SecuritySchemes: map[string]*parser.SecurityScheme{"K": {Type: "apiKey", Name: "k", In: "header", Extra: extra()}, "L": {Ref: "#/components/securitySchemes/K"}},
			},
		}
	}
	at2 := func() any {
		return &parser.OAS2Document{
			Swagger: "2.0", OASVersion: parser.OASVersion20, Info: &parser.Info{Title: "t", Version: "1"},
			Produces: []string{"a/b", "a/c"}, Consumes: []string{"a/b", "a/c"},
			Parameters: map[string]*parser.Parameter{
				"F": {Name: "f", In: "formData", Type: "string", Extra: extra()}, "B": {Name: "b", In: "body", Schema: schema(), Extra: extra()}, "C": {Ref: "#/parameters/B"}},
			Paths: parser.Paths{
				"/a": {Post: &parser.Operation{Parameters: []*parser.Parameter{{Ref: "#/parameters/F"}}, Responses: &parser.Responses{Default: &parser.Response{Description: "d", Schema: schema()}}}},
				"/b": {Post: &parser.Operation{Consumes: []string{"c/d"}, Parameters: []*parser.Parameter{{Ref: "#/parameters/B"}}}}},
		}
	}
	for _, tt := range []struct {
		doc             any
		version, target string
	}{{at3(), "3.1.0", "2.0"}, {at3(), "3.1.0", "3.0.3"}, {at2(), "2.0", "3.0.3"}, {at2(), "2.0", "3.1.0"}} {
		version, known := parser.ParseVersion(tt.version)
		require.True(t, known)
		parsed := parser.ParseResult{Document: tt.doc, Version: tt.version, OASVersion: version, SourceSize: 1000}
		for _, limit := range []int{0, 1 << 20} {
			_, err := ConvertWithOptions(WithParsed(parsed), WithTargetVersion(tt.target), WithMaxOutputBytes(limit))
			require.NoError(t, err, "%s to %s", tt.version, tt.target)
		}
	}
}

// A document built in Go can hold one value at more places than there is time to
// read, and it is then larger than any limit.
func TestASizeIsReadNoFurtherThanTheLimit(t *testing.T) {
	type pair struct{ Left, Right *pair }
	value := &pair{}
	for range 80 {
		value = &pair{value, value}
	}
	assert.Greater(t, sizeUpTo(1<<20, value), int64(1<<20))
	doc := &parser.OAS3Document{
		OpenAPI: "3.0.3", OASVersion: parser.OASVersion303, Info: &parser.Info{Title: "t", Version: "1"}, Paths: parser.Paths{},
		Components: &parser.Components{SecuritySchemes: map[string]*parser.SecurityScheme{
			"K": {Type: "apiKey", Name: "k", In: "header", Extra: map[string]any{"x-v": value}}, "L": {Ref: "#/components/securitySchemes/K"}}},
	}
	parsed := parser.ParseResult{Document: doc, Version: "3.0.3", OASVersion: parser.OASVersion303, SourceSize: 1000}
	_, err := ConvertWithOptions(WithParsed(parsed), WithTargetVersion("2.0"), WithMaxOutputBytes(1<<20))
	requireRefused(t, err, 1<<20)
	_, err = ConvertWithOptions(WithParsed(parsed), WithTargetVersion("2.0"), WithMaxOutputBytes(-1))
	require.NoError(t, err)
}

// Whatever reads a size stops at the limit: a value an operation takes from its
// path item, and each value a declaration takes from its schema.
func TestEveryReaderOfASizeStopsAtTheLimit(t *testing.T) {
	if testing.Short() {
		t.Skip("large documents: skipped in short mode, which the race detector run uses")
	}
	type pair struct{ Left, Right *pair }
	value := &pair{}
	for range 80 {
		value = &pair{value, value}
	}
	extra := map[string]any{"x-v": value}
	inherited := &parser.OAS2Document{
		Swagger: "2.0", OASVersion: parser.OASVersion20, Info: &parser.Info{Title: "t", Version: "1"},
		Parameters: map[string]*parser.Parameter{"B": {Name: "b", In: "body", Schema: &parser.Schema{Type: "string"}}},
		Paths: parser.Paths{"/a": {
			Parameters: []*parser.Parameter{{Ref: "#/parameters/B", Extra: extra}}, Post: &parser.Operation{}, Put: &parser.Operation{}}},
	}
	parsed := map[string]parser.ParseResult{
		"inherited": {Document: inherited, Version: "2.0", OASVersion: parser.OASVersion20},
	}
	ref := "#/components/schemas/S"
	for name, held := range map[string]struct{ named, use *parser.Schema }{
		"default": {&parser.Schema{Type: "string", Default: value}, &parser.Schema{Ref: ref}},
		"const":   {&parser.Schema{Type: "string", Const: value}, &parser.Schema{Ref: ref}},
		"enum":    {&parser.Schema{Type: "string", Enum: []any{value}}, &parser.Schema{Ref: ref}},
		"extra":   {&parser.Schema{Type: "string"}, &parser.Schema{AllOf: []*parser.Schema{{Ref: ref}}, Extra: extra}},
	} {
		parsed[name] = parser.ParseResult{Version: "3.1.0", OASVersion: parser.OASVersion310, Document: &parser.OAS3Document{
			OpenAPI: "3.1.0", OASVersion: parser.OASVersion310, Info: &parser.Info{Title: "t", Version: "1"},
			Paths:      parser.Paths{"/a": {Get: &parser.Operation{Parameters: []*parser.Parameter{{Name: "q", In: "query", Schema: held.use}}}}},
			Components: &parser.Components{Schemas: map[string]*parser.Schema{"S": held.named}},
		}}
	}
	for _, name := range maputil.SortedKeys(parsed) {
		t.Run(name, func(t *testing.T) {
			source := parsed[name]
			source.SourceSize = 1000
			target := "2.0"
			if source.OASVersion == parser.OASVersion20 {
				target = "3.0.3"
			}
			// Read to its end, the value takes longer than there is.
			for _, limit := range []int{0, 1 << 20} {
				_, err := ConvertWithOptions(WithParsed(source), WithTargetVersion(target), WithMaxOutputBytes(limit))
				require.ErrorIs(t, err, oaserrors.ErrResourceLimit)
			}
		})
	}
}

// A value that nests deeper than sizer has room to list is read to its end, and
// one that then reaches itself no further.
func TestADeepValueIsReadToItsEnd(t *testing.T) {
	chain := func(end any) any {
		for range 100 {
			end = []any{end}
		}
		return end
	}
	assert.Equal(t, int64(24+100*(16+24)-24+16+3), writtenSize(chain("abc")))
	table := map[string]any{}
	table["self"] = chain(table)
	assert.Less(t, writtenSize(chain(table)), int64(20_000))
	// The same list beside itself is written twice, at any depth.
	list := []any{"abc"}
	once, twice := writtenSize(chain([]any{list, nil})), writtenSize(chain([]any{list, list}))
	assert.Equal(t, int64(24+16+16+3), twice-once)
}

// A reference may give what it names another description, and each reference to
// that one takes it.
func TestTheDescriptionOfAReferenceIsCountedForEachCopy(t *testing.T) {
	text := strings.Repeat("d", 100_000)
	for components, target := range map[string]string{
		"parameters":      "{name: q, in: query, schema: {type: string}}",
		"requestBodies":   "{content: {a/b: {schema: {type: string}}}}",
		"securitySchemes": "{type: apiKey, name: k, in: header}",
	} {
		doc := func(version string) *parser.ParseResult {
			var b strings.Builder
			for i := range 1000 {
				fmt.Fprintf(&b, "    A%d: {$ref: '#/components/%s/M'}\n", i, components)
			}
			return parseRepeated(t, strings.Replace(oas31Header, "3.1.0", version, 1)+"paths: {}\ncomponents:\n  "+components+
				":\n    P: "+target+"\n    M: {$ref: '#/components/"+components+"/P', description: "+text+"}\n"+b.String())
		}
		_, err := ConvertWithOptions(WithParsed(*doc("3.1.0")), WithTargetVersion("2.0"))
		requireRefused(t, err, 64<<20)
		// OAS 3.0 ignores a description beside a $ref.
		_, err = ConvertWithOptions(WithParsed(*doc("3.0.3")), WithTargetVersion("2.0"))
		require.NoError(t, err, components)
	}
	deep := parseRepeated(t, oas31Header+repeatedPaths(1000, "{post: {parameters: [{$ref: '#/webhooks/w/get/parameters/0'}], requestBody: {$ref: '#/webhooks/w/post/requestBody'}, "+noBody+"}}")+
		"webhooks: {w: {get: {parameters: [{$ref: '#/webhooks/v/get/parameters/0', description: "+text+"}], "+noBody+"}, post: {requestBody: {$ref: '#/webhooks/v/post/requestBody', description: d}, "+noBody+"}}, "+
		"v: {get: {parameters: [{name: q, in: query, schema: {type: string}}], "+noBody+"}, post: {requestBody: {content: {a/b: {schema: {type: string}}}}, "+noBody+"}}}\n")
	_, err := ConvertWithOptions(WithParsed(*deep), WithTargetVersion("2.0"))
	requireRefused(t, err, 64<<20)

	// One that gives none leaves the description of what it names.
	plain := parseRepeated(t, oas31Header+"paths: {}\ncomponents:\n  parameters:\n"+
		"    P: {name: q, in: query, description: own, schema: {type: string}}\n    A: {$ref: '#/components/parameters/P'}\n")
	result, err := ConvertWithOptions(WithParsed(*plain), WithTargetVersion("2.0"))
	require.NoError(t, err)
	doc, ok := result.Document.(*parser.OAS2Document)
	require.True(t, ok)
	assert.Equal(t, "own", doc.Parameters["A"].Description)
}

// A copy that is given the description of its reference does not hold that of what
// it names, whichever of the two copies is made first.
func TestADescriptionThatIsReplacedIsNotCounted(t *testing.T) {
	const size, limit = 1 << 20, 8 << 20
	big := strings.Repeat("d", size)
	for components, target := range map[string]string{
		"parameters":      "{name: q, in: query, schema: {type: string}, description: " + big + "}",
		"requestBodies":   "{content: {a/b: {schema: {type: string}}}, description: " + big + "}",
		"securitySchemes": "{type: apiKey, name: k, in: header, description: " + big + "}",
	} {
		aliases := func(name string, count int, beside string) string {
			var b strings.Builder
			for i := range count {
				fmt.Fprintf(&b, "    %s%03d: {$ref: '#/components/%s/P'%s}\n", name, i, components, beside)
			}
			return b.String()
		}
		convert := func(aliases string) error {
			parsed := parseRepeated(t, oas31Header+"paths: {}\ncomponents:\n  "+components+":\n    P: "+target+"\n"+aliases)
			_, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion("2.0"), WithMaxOutputBytes(limit))
			return err
		}
		const short = ", description: short"
		require.NoError(t, convert(aliases("A", 100, short)), components)
		// Those that keep the long one count it, before others and after them.
		require.NoError(t, convert(aliases("A", 3, "")+aliases("B", 100, short)), components)
		requireRefused(t, convert(aliases("A", 100, short)+aliases("B", 10, "")), limit)
		requireRefused(t, convert(aliases("A", 10, "")+aliases("B", 100, short)), limit)
	}
	// The same for what is named by its place in an operation.
	body, param := "{content: {a/b: {schema: {type: string}}}, description: "+big+"}", "{name: q, in: query, schema: {type: string}, description: "+big+"}"
	deep := func(beside string) error {
		parsed := parseRepeated(t, oas31Header+repeatedPaths(100, "{post: {parameters: [{$ref: '#/webhooks/w/post/parameters/0'"+beside+"}], requestBody: {$ref: '#/webhooks/w/post/requestBody'"+beside+"}, "+noBody+"}}")+
			"webhooks: {w: {post: {parameters: ["+param+"], requestBody: "+body+", "+noBody+"}}}\n")
		_, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion("2.0"), WithMaxOutputBytes(limit))
		return err
	}
	require.NoError(t, deep(", description: short"))
	requireRefused(t, deep(""), limit)
}

// Of the copies of an operation one keeps its operationId, and the others do not
// count it.
func TestADroppedOperationIDIsNotCounted(t *testing.T) {
	doc := repeatedPaths(100, "{$ref: '#/components/pathItems/I'}") +
		"components: {pathItems: {I: {get: {operationId: " + strings.Repeat("o", 1<<20) + ", " + noBody + "}}}}\n"
	parsed := parseRepeated(t, oas31Header+doc)
	_, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion("2.0"), WithMaxOutputBytes(8<<20))
	require.NoError(t, err)
	// The source and the copy that keeps it come to over 2 MiB.
	_, err = ConvertWithOptions(WithParsed(*parsed), WithTargetVersion("2.0"), WithMaxOutputBytes(2<<20))
	requireRefused(t, err, 2<<20)
}

// An extension or a parameter the path item writes itself takes the place of its
// target's, and one it does not is written at each path.
func TestWhatAPathItemTakesFromItsTargetIsCounted(t *testing.T) {
	big := strings.Repeat("e", 1<<20)
	for name, tt := range map[string]struct {
		own, target string
		refused     bool
	}{
		"its extension":     {"x-e: 1", "x-e: " + big, false},
		"another extension": {"x-f: 1", "x-e: " + big, true},
		"one of two":        {"x-e: 1", "x-e: 2, x-f: " + big, true},
		"its parameters":    {"parameters: [{name: q, in: query, schema: {type: string}}]", "parameters: [{name: r, in: query, description: " + big + ", schema: {type: string}}]", false},
		"no parameters":     {"x-f: 1", "parameters: [{name: r, in: query, description: " + big + ", schema: {type: string}}]", true},
		"its servers":       {"servers: [{url: 'https://a.example'}]", "servers: [{url: 'https://b.example', description: " + big + "}]", false},
		"no servers":        {"x-f: 1", "servers: [{url: 'https://b.example', description: " + big + "}]", true},
		"no operation":      {"x-f: 1", "get: {description: " + big + ", " + noBody + "}", true},
		"named operation":   {"x-f: 1", "get: {operationId: o, description: " + big + ", " + noBody + "}", true},
	} {
		parsed := parseRepeated(t, oas31Header+repeatedPaths(70, "{$ref: '#/components/pathItems/I', "+tt.own+"}")+
			"components: {pathItems: {I: {"+tt.target+"}}}\n")
		_, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion("2.0"))
		if tt.refused {
			requireRefused(t, err, 64<<20)
		} else {
			require.NoError(t, err, name)
		}
	}
}

// What a path item writes itself is written once, whatever its $ref gives it.
func TestWhatAPathItemWritesItselfIsNoCopy(t *testing.T) {
	own := strings.Repeat("e", 1000)
	for _, field := range []string{
		"parameters: [{name: q, in: query, description: TEXT, schema: {type: string}}]",
		"servers: [{url: 'https://a.example', description: TEXT}]",
		"get: {operationId: o, description: TEXT, " + noBody + "}",
	} {
		parsed := parseRepeated(t, oas31Header+repeatedPaths(20, "{$ref: '#/components/pathItems/I', "+strings.Replace(strings.Replace(field, "TEXT", own, 1), "operationId: o, ", "", 1)+"}")+
			"components: {pathItems: {I: {"+strings.Replace(field, "TEXT", "d", 1)+"}}}\n")
		result, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion("2.0"), WithMaxOutputBytes(int(parsed.SourceSize)))
		require.NoError(t, err, field)
		for _, issue := range result.Issues {
			assert.NotContains(t, issue.Message, "is dropped: another path", field)
		}
	}
}

// What a copy holds of another component counts itself, and once.
func TestACopyInACopyIsCountedOnce(t *testing.T) {
	const uses = 40
	big := "{type: string, enum: [" + members(2000) + "]}"
	for name, doc := range map[string]string{
		"header": repeatedPaths(uses, "{get: {responses: {'200': {description: d, headers: {H: {$ref: '#/components/headers/H'}}}}}}") +
			"components: {headers: {H: {schema: {$ref: '#/components/schemas/E'}}}, schemas: {E: " + big + "}}\n",
		"path item": repeatedPaths(uses, "{$ref: '#/components/pathItems/I'}") +
			"components: {pathItems: {I: {get: {responses: {'200': {description: d, headers: {H: {schema: {$ref: '#/components/schemas/E'}}}}}}}}, schemas: {E: " + big + "}}\n",
	} {
		parsed := parseRepeated(t, oas31Header+doc)
		src, ok := parsed.OAS3Document()
		require.True(t, ok)
		size := int(writtenSize(src.Components.Schemas["E"].Enum))
		_, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion("2.0"), WithMaxOutputBytes(size*uses*5/4))
		require.NoError(t, err, name)
		_, err = ConvertWithOptions(WithParsed(*parsed), WithTargetVersion("2.0"), WithMaxOutputBytes(size*uses*4/5))
		requireRefused(t, err, int64(size*uses*4/5))
	}
	var unlimited outputBudget
	unlimited.addWritten(&parser.Header{}, &parser.Header{}, 0)
	assert.Empty(t, unlimited, "nothing is read where there is no limit")
}

// Two things that begin at one place in memory are two things.
func TestASizeTellsApartWhatBeginsAtOnePlace(t *testing.T) {
	type first struct{ Text string }
	type whole struct {
		First first
		Again *first
	}
	value := &whole{First: first{"abc"}}
	value.Again = &value.First
	assert.Equal(t, int64(8+24+3+16+3), writtenSize(value))

	list := []any{nil, nil}
	list[0] = list[:1]
	assert.Equal(t, int64(24+2*16+24+16+24), writtenSize(list), "a list holding the start of itself")
}

// The reports of a part left out are remembered up to a size, past which they are
// worked out at each use. Either way each use reports the same.
func TestManyLongReportsAreNotRemembered(t *testing.T) {
	refs := func(name string, n int) string {
		return "{type: object, properties: {" + name + ": {allOf: [" + strings.Repeat("{$ref: '#/components/schemas/T', maxLength: 1},", n) + "]}, d: {prefixItems: [false]}}}"
	}
	parsed := parseRepeated(t, oas31Header+repeatedPaths(3, "{get: {parameters: [{name: q, in: query, schema: {$ref: '#/components/schemas/E'}}], "+noBody+"}}")+
		"components: {schemas: {T: {type: string}, E: {type: array, prefixItems: [{type: string}, "+refs(strings.Repeat("n", 100_000), 400)+", "+refs("m", 3)+"]}}}\n")
	src, ok := parsed.OAS3Document()
	require.True(t, ok)

	c := New()
	c.conversion = conversion{issues: c.newKeeper(), sourceSchemas: src.Components.Schemas}
	result := &ConversionResult{SourceVersion: "3.1.0", SourceOASVersion: src.OASVersion, TargetVersion: "2.0", TargetOASVersion: parser.OASVersion20}
	c.leaveOutInfo = true // each is made and none is kept
	held, _ := heapAfter(func() any {
		for range 3 {
			c.rewriteDeclaredSchema(src.Components.Schemas["E"], result, docpath.RouteOf("p"))
		}
		return c
	})
	assert.Less(t, held, uint64(10<<20), "%d MB held", held>>20)
	assert.Len(t, c.declared.reports, 2)
	assert.Positive(t, c.declared.remembered, "the short ones are remembered")
	assert.Less(t, c.declared.remembered, 10_000)

	all, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion("2.0"), WithMaxIssueBytes(-1))
	require.NoError(t, err)
	at := map[string][]ConversionIssue{}
	for _, issue := range all.Issues {
		for i := range 3 {
			use := fmt.Sprintf("paths./p%d.", i)
			if rest, under := strings.CutPrefix(issue.Path, use); under {
				issue.Path = rest
				at[use] = append(at[use], issue)
			}
		}
	}
	require.Len(t, at, 3)
	require.Greater(t, len(at["paths./p0."]), 403)
	assert.Equal(t, at["paths./p0."], at["paths./p1."])
	assert.Equal(t, at["paths./p0."], at["paths./p2."])
}

// A media type of a document built in Go may be at any number of places.
func TestTheReportedPlacesOfAMediaTypeAreFoundByHash(t *testing.T) {
	var places reportedPlaces
	assert.False(t, places.holds(docpath.RouteOf("")))
	const count = 5000
	for i := range count {
		places.add(reportedMediaAt{fmt.Sprintf("p%d", i), "a.content.b"})
	}
	assert.Len(t, places.few, maxScannedPlaces)
	assert.Len(t, places.many, count-maxScannedPlaces)
	for i := range count {
		require.True(t, places.holds(docpath.RouteOf(fmt.Sprintf("p%d.content.a.content.b", i))))
	}
	// Written the same, wherever the name begins.
	places.add(reportedMediaAt{"q.content.a", "b"})
	places.add(reportedMediaAt{"q", "a.content.b"})
	assert.True(t, places.holds(docpath.RouteOf("q.content.a.content.b")))
	few := reportedPlaces{few: []reportedMediaAt{{"q", "b"}}}
	assert.True(t, few.holds(docpath.RouteOf("q.content.b")))
	for _, path := range []string{".content.b", "qb", "q.content.", "q.content.bb", "r.content.b"} {
		assert.False(t, few.holds(docpath.RouteOf(path)), path)
	}
	for _, path := range []string{"p1", "p1.content.a", "p5000.content.a.content.b", "p1.content.a.content.bb"} {
		assert.False(t, places.holds(docpath.RouteOf(path)), path)
	}

	media := &parser.MediaType{ItemSchema: &parser.Schema{Type: "string"}}
	doc := &parser.OAS3Document{OpenAPI: "3.2.0", OASVersion: parser.OASVersion320, Info: &parser.Info{Title: "t", Version: "1"}, Paths: parser.Paths{}}
	for i := range 40 {
		doc.Paths[fmt.Sprintf("/p%d", i)] = &parser.PathItem{Post: &parser.Operation{
			RequestBody: &parser.RequestBody{Content: map[string]*parser.MediaType{"a/b": media}},
			Responses:   &parser.Responses{Codes: map[string]*parser.Response{"200": {Description: "d", Content: map[string]*parser.MediaType{"a/b": media}}}},
		}}
	}
	result, err := New().ConvertParsed(parser.ParseResult{Document: doc, Version: "3.2.0", OASVersion: parser.OASVersion320}, "2.0")
	require.NoError(t, err)
	bodies, responses := 0, 0
	for _, issue := range result.Issues {
		if strings.Contains(issue.Message, "itemSchema") {
			if strings.Contains(issue.Path, ".requestBody.") {
				bodies++
			} else {
				responses++
			}
		}
	}
	assert.Equal(t, 40, bodies, "reported once at each request body")
	assert.Equal(t, 40, responses, "and at each response, which nothing else reports")
}

func TestAListIsQuotedNoFurtherThanItIsWritten(t *testing.T) {
	names := make([]string, 100_000)
	for i := range names {
		names[i] = strings.Repeat("n", 600)
	}
	assert.Less(t, bytesAllocatedBy(func() { _ = quotedList(names, ", ") }), uint64(100_000))
	assert.Less(t, bytesAllocatedBy(func() { _ = quotedNames(names, ", ") }), uint64(100_000))
}
