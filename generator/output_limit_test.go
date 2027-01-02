package generator

import (
	"encoding/json"
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/internal/equalutil"
	"github.com/erraggy/oastools/oaserrors"
	"github.com/erraggy/oastools/parser"
)

const (
	// repeats is how many times each document of repeatedTexts has a text of
	// textLength bytes written, at the least.
	repeats    = 100
	textLength = 64000
	// smallLimit is under what each of those documents would come to, 6 MB or
	// more, and over what it does with a short text.
	smallLimit = 4 << 20
)

// repeated returns format once for each number below repeats.
func repeated(format string) string {
	var b strings.Builder
	for i := range repeats {
		fmt.Fprintf(&b, format, i)
	}
	return b.String()
}

// repeatedTexts holds, by the text concerned, a document that writes it once and
// whose code would hold it, or as much space as it takes, thousands of times.
func repeatedTexts(text string) map[string]string {
	const (
		oas3 = "openapi: 3.0.3\ninfo: {title: t, version: '1'}\n"
		oas2 = "swagger: '2.0'\ninfo: {title: t, version: '1'}\npaths: {}\n"
	)
	schemas := func(shared, schemas string) string {
		return oas3 + "paths: {}\nx-shared: &x " + shared + "\ncomponents:\n  schemas:\n" + schemas
	}
	fields := func(schema string) string {
		return "    U:\n      type: object\n      properties:\n        f: &x " + schema + "\n" + repeated("        p%d: *x\n")
	}
	operations := func(shared, operation string) string {
		return oas3 + shared + "\npaths:\n" + strings.ReplaceAll(repeated("  /p%d: {get: {responses: {}, OPERATION}}\n"), "OPERATION", operation)
	}
	schemes := func(scheme string) string {
		return oas3 + "paths: {/a: {get: {responses: {}}}}\nx-shared: &x " + scheme + "\ncomponents:\n  securitySchemes:\n" + repeated("    s%d: *x\n")
	}
	// again is an alias for each repeat, as entries of a list after the first.
	again := strings.Repeat(", *x", repeats)

	// Within one schema or one step, only a loop that asks as it writes stops
	// before far more than the limit is written.
	many := func(format string) string {
		var b strings.Builder
		for i := range 20 * repeats {
			fmt.Fprintf(&b, format, i)
		}
		return b.String()
	}

	manyAgain := strings.Repeat(", *x", 20*repeats)
	const reference = "&x {$ref: '#/components/schemas/"
	parameters := func(in, more string) string {
		return oas3 + "paths:\n  /a:\n    get:\n      responses: {}\n      parameters:\n" +
			"      - {name: p, in: " + in + more + ", schema: " + reference + text + "'}}\n" +
			many("      - {name: p%d, in: "+in+more+", schema: *x}\n")
	}

	return map[string]string{
		"type of many path parameters":   parameters("path", ", required: true"),
		"type of many header parameters": parameters("header", ""),
		"type of many cookie parameters": parameters("cookie", ""),
		"scheme of many requirements":    oas3 + "paths: {/a: {get: {responses: {}, security: [&x {" + text + ": []}" + manyAgain + "]}}}\n",
		"many scopes":                    oas3 + "paths: {/a: {get: {responses: {}, security: [{o: [&x " + text + manyAgain + "]}]}}}\n",
		"many scopes of the document":    oas3 + "security: [{o: [&x " + text + manyAgain + "]}]\npaths: {/a: {get: {responses: {}}}}\n",
		"2.0 many scopes":                strings.TrimSuffix(oas2, "paths: {}\n") + "security: [{o: [&x " + text + manyAgain + "]}]\npaths: {/a: {get: {responses: {}}}}\n",
		"alias of many schemas":          schemas("{$ref: '#/components/schemas/"+text+"'}", many("    U%d: *x\n")),
		"list in an enum":                schemas("t", "    U: {type: string, enum: [[&t "+text+strings.Repeat(", *t", 20*repeats)+"]]}\n"),
		"many lists in an enum":          schemas("t", "    U: {type: string, enum: [[&t "+text+"]"+many(", [*t, %d]")+"]}\n"),
		"object names in an enum":        schemas("t", "    U: {type: string, enum: [[{&t "+text+" : 1}"+strings.Repeat(", {*t : 1}", 20*repeats)+"]]}\n"),
		"object in an enum":              schemas("t", "    U: {type: string, enum: [{k: &t "+text+many(", k%d: *t")+"}]}\n"),
		"2.0 list in an enum":            oas2 + "definitions:\n  U: {type: string, enum: [[&t " + text + strings.Repeat(", *t", 20*repeats) + "]]}\n",
		// Two schemas of one type name make the generator look for a type that
		// holds itself, through each reference.
		"reference beside a skipped schema": schemas("{$ref: '#/components/schemas/"+text+"'}", "    a_b: {type: string}\n    a-b: {type: string}\n    U: {allOf: [*x"+manyAgain+"]}\n"),
		"path of many issues":               oas3 + "paths:\n  /" + text + ": {get: {responses: {" + repeated("k%d: {}, ") + "}}}\n",
		"type of many query parameters":     oas3 + "x-shared: &x {$ref: '#/components/schemas/" + text + "'}\npaths: {/a: {get: {responses: {}, parameters: [" + many("{name: p%d, in: query, schema: *x}, ") + "]}}}\n",
		"2.0 type of many enum values":      oas2 + "definitions:\n  " + text + ": {type: string, enum: [" + many("e%d, ") + "]}\n",
		"2.0 query parameter": "swagger: '2.0'\ninfo: {title: t, version: '1'}\nparameters: {P: {name: " + text + ", in: query, type: string}}\npaths:\n" +
			repeated("  /p%d: {get: {responses: {}, parameters: [{$ref: '#/parameters/P'}]}}\n"),

		"discriminator of many unions":    schemas("{propertyName: "+text+"}", repeated("    U%d: {discriminator: *x, oneOf: [{type: string}]}\n")),
		"discriminator over many members": schemas("{type: string}", "    U:\n      discriminator: {propertyName: "+text+"}\n      oneOf: [*x"+again+"]\n"),
		"mapping value":                   schemas("{propertyName: k, mapping: {"+text+": A}}", "    A: {type: object}\n"+repeated("    U%d: {discriminator: *x, oneOf: [{$ref: '#/components/schemas/A'}]}\n")),
		"mapping reference":               schemas("t", "    U:\n      oneOf: [{$ref: &r '#/components/schemas/"+text+"'}]\n      discriminator:\n        propertyName: k\n        mapping:\n          first: *r\n"+repeated("          m%d: *r\n")),
		"member reference":                schemas("{$ref: '#/components/schemas/"+text+"'}", repeated("    U%d: {oneOf: [*x]}\n")),
		"allOf of a union":                schemas("t", "    V: {oneOf: [{type: string}]}\n    U:\n      allOf:\n        - $ref: '#/components/schemas/V'\n        - properties:\n            "+text+": {type: string}\n"+repeated("            p%d: {type: string}\n")),
		"allOf reference":                 schemas("{$ref: '#/components/schemas/"+text+"'}", "    U: {allOf: [*x"+again+"]}\n"),
		"allOf property":                  schemas("{properties: {"+text+": {type: string}}}", "    U: {allOf: [*x"+again+"]}\n"),
		"property of many schemas":        schemas("{type: object, properties: {"+text+": {type: string}}}", repeated("    U%d: *x\n")),
		"one property among many":         schemas("t", "    U:\n      type: object\n      properties:\n        "+text+": &p {type: string}\n"+repeated("        p%d: *p\n")),
		"one property type among many":    schemas("t", "    U:\n      type: object\n      properties:\n        f: {$ref: '#/components/schemas/"+text+"'}\n"+repeated("        p%d: {type: string}\n")),
		"enum value of many properties":   schemas("t", fields("{type: string, enum: ["+text+"]}")),
		"type of many properties":         schemas("t", fields("{$ref: '#/components/schemas/"+text+"'}")),
		"type of many enum values":        schemas("t", "    "+text+": {type: string, enum: ["+repeated("e%d, ")+"]}\n"),
		"additionalProperties":            schemas("{type: object, additionalProperties: {$ref: '#/components/schemas/"+text+"'}}", repeated("    U%d: *x\n")),
		"array items":                     schemas("{type: array, items: {$ref: '#/components/schemas/"+text+"'}}", repeated("    U%d: *x\n")),
		"summary":                         operations("x-shared: &x "+text, "summary: *x"),
		"description":                     operations("x-shared: &x "+text, "description: *x"),
		"response description":            strings.ReplaceAll(operations("x-shared: &x {'500': {description: "+text+"}}", "x: y"), "responses: {}", "responses: *x"),
		"media type":                      operations("x-shared: &x {content: {application/"+text+": {}}}", "requestBody: *x"),
		"scope":                           operations("x-shared: &x [{o: ["+text+"]}]", "security: *x"),
		"scheme of a requirement":         operations("x-shared: &x [{"+text+": []}]", "security: *x"),
		"query parameter":                 operations("components: {parameters: {P: {name: "+text+", in: query, schema: {type: string}}}}", "parameters: [{$ref: '#/components/parameters/P'}]"),
		"header parameter":                operations("components: {parameters: {P: {name: "+text+", in: header, schema: {type: string}}}}", "parameters: [{$ref: '#/components/parameters/P'}]"),
		"scheme description":              schemes("{type: http, scheme: bearer, description: " + text + "}"),
		"scheme header":                   schemes("{type: apiKey, in: header, name: " + text + "}"),
		"token URL":                       schemes("{type: oauth2, flows: {password: {tokenUrl: 'https://a.example/" + text + "', scopes: {}}}}"),
		"discovery URL":                   schemes("{type: openIdConnect, openIdConnectUrl: 'http://a.example/" + text + "'}"),

		"2.0 tuple type":        oas2 + "definitions:\n  " + text + ": {type: array, items: [&x {type: string}" + again + "]}\n",
		"2.0 allOf property":    oas2 + "x-shared: &x {properties: {" + text + ": {type: string}}}\ndefinitions:\n  U: {allOf: [*x" + again + "]}\n",
		"2.0 allOf reference":   oas2 + "x-shared: &x {$ref: '#/definitions/" + text + "'}\ndefinitions:\n  U: {allOf: [*x" + again + "]}\n",
		"2.0 property of many":  oas2 + "x-shared: &x {type: object, properties: {" + text + ": {type: string}}}\ndefinitions:\n" + repeated("  U%d: *x\n"),
		"2.0 summary":           strings.Replace(operations("x-shared: &x "+text, "summary: *x"), "openapi: 3.0.3", "swagger: '2.0'", 1),
		"2.0 one property wide": oas2 + "definitions:\n  U:\n    type: object\n    properties:\n      " + text + ": &x {type: string}\n" + repeated("      p%d: *x\n"),
	}
}

func parseLenient(t *testing.T, doc string) parser.ParseResult {
	t.Helper()
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(doc)), parser.WithValidateStructure(false))
	require.NoError(t, err)
	return *parsed
}

func everything(parsed parser.ParseResult, more ...Option) []Option {
	return append([]Option{WithParsed(parsed), WithClient(true), WithServerAll(), WithOAuth2Flows(true),
		WithCredentialMgmt(true), WithSecurityEnforce(true), WithOIDCDiscovery(true)}, more...)
}

// allocatedBy returns how many bytes f allocates.
func allocatedBy(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

func parseMap(t *testing.T, doc map[string]any) parser.ParseResult {
	t.Helper()
	data, err := json.Marshal(doc)
	require.NoError(t, err)
	return parseLenient(t, string(data))
}

// withoutAlignment returns formatted source with one space between the parts of
// each struct field and constant.
func withoutAlignment(source string) string {
	lines := strings.Split(source, "\n")
	inBlock := false
	for i, line := range lines {
		switch {
		case strings.HasSuffix(line, " struct {") && strings.HasPrefix(line, "type "), line == "const (":
			inBlock = true
		case line == "}" || line == ")":
			inBlock = false
		case inBlock && line != "" && !strings.HasPrefix(line, "\t//"):
			end := strings.IndexAny(line, "\"`")
			if end < 0 {
				end = len(line)
			}
			lines[i] = "\t" + strings.TrimSpace(strings.Join(strings.Fields(line[:end]), " ")+" "+line[end:])
		}
	}
	return strings.Join(lines, "\n")
}

func outputSize(result *GenerateResult) (size int) {
	for _, file := range result.Files {
		size += len(file.Content)
	}
	return size
}

func TestARepeatedTextStopsAtTheLimit(t *testing.T) {
	if testing.Short() {
		t.Skip("large documents: skipped in short mode, which the race detector run uses")
	}
	short, long := repeatedTexts("a"), repeatedTexts(strings.Repeat("a", textLength))
	for name, doc := range long {
		// Other code writes the files of a document that is split.
		for _, split := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/split %v", name, split), func(t *testing.T) {
				run := func(doc string) (result *GenerateResult, allocated uint64, err error) {
					options := everything(parseLenient(t, doc), WithMaxOutputBytes(smallLimit))
					options = append(options, WithMaxLinesPerFile(0), WithMaxTypesPerFile(0), WithMaxOperationsPerFile(0))
					if split {
						options = append(options, WithMaxTypesPerFile(1), WithMaxOperationsPerFile(repeats/3))
					}
					allocated = allocatedBy(func() { result, err = GenerateWithOptions(options...) })
					return result, allocated, err
				}
				result, ordinary, err := run(short[name])
				require.NoError(t, err)
				require.NotEmpty(t, result.Files)

				result, allocated, err := run(doc)
				require.ErrorIs(t, err, oaserrors.ErrResourceLimit)
				assert.Nil(t, result)
				// Text up to the limit is copied from buffer to buffer and
				// formatted before the limit is met.
				assert.Less(t, allocated, ordinary+24*smallLimit, "allocated %d MB, and %d MB with a short text", allocated>>20, ordinary>>20)
			})
		}
	}
}

// The field name of a discriminator is made for each union before any template
// writes it.
func TestADiscriminatorNameOfManyUnionsStopsAtTheLimit(t *testing.T) {
	if testing.Short() {
		t.Skip("large documents: skipped in short mode, which the race detector run uses")
	}
	var unions strings.Builder
	for i := range 30 * repeats {
		fmt.Fprintf(&unions, "    U%d: {oneOf: [{$ref: '#/components/schemas/A'}], discriminator: *x}\n", i)
	}
	doc := "openapi: 3.0.3\ninfo: {title: t, version: '1'}\npaths: {}\n" +
		"x-shared: &x {propertyName: " + strings.Repeat("a", textLength) + "}\n" +
		"components:\n  schemas:\n    A: {type: object}\n" + unions.String()
	parsed := parseLenient(t, doc)
	var err error
	allocated := allocatedBy(func() {
		_, err = GenerateWithOptions(WithParsed(parsed), WithTypes(true), WithMaxOutputBytes(smallLimit),
			WithMaxLinesPerFile(0), WithMaxTypesPerFile(0), WithMaxOperationsPerFile(0))
	})
	require.ErrorIs(t, err, oaserrors.ErrResourceLimit)
	assert.Less(t, allocated, uint64(16*smallLimit), "allocated %d MB", allocated>>20)
}

// With no client, which writes the same texts before it, the server has to stop
// by itself.
func TestAServerAloneStopsAtTheLimit(t *testing.T) {
	if testing.Short() {
		t.Skip("large documents: skipped in short mode, which the race detector run uses")
	}
	text := strings.Repeat("a", textLength)
	paths := func(operation string) string {
		var b strings.Builder
		for i := range 10 * repeats {
			fmt.Fprintf(&b, "  /p%d: {get: %s}\n", i, operation)
		}
		return b.String()
	}
	var codes strings.Builder
	for code := 200; code < 600; code++ {
		fmt.Fprintf(&codes, "'%d': *x, ", code)
	}
	for name, doc := range map[string]string{
		"response types": "openapi: 3.0.3\ninfo: {title: t, version: '1'}\n" +
			"x-shared: &x {content: {application/json: {schema: {$ref: '#/components/schemas/" + text + "'}}}}\n" +
			"paths: {/a: {get: {responses: {" + codes.String() + "}}}}\n",
		"2.0 query parameter": "swagger: '2.0'\ninfo: {title: t, version: '1'}\nparameters: {P: {name: " + text + ", in: query, type: string}}\npaths:\n" +
			paths("{responses: {}, parameters: [{$ref: '#/parameters/P'}]}"),
	} {
		t.Run(name, func(t *testing.T) {
			parsed := parseLenient(t, doc)
			var err error
			allocated := allocatedBy(func() {
				_, err = GenerateWithOptions(WithParsed(parsed), WithServerAll(), WithMaxOutputBytes(smallLimit),
					WithMaxLinesPerFile(0), WithMaxTypesPerFile(0), WithMaxOperationsPerFile(0))
			})
			require.ErrorIs(t, err, oaserrors.ErrResourceLimit)
			copies := uint64(0)
			if strings.Contains(name, "parameter") {
				// Comparing the parameters makes a short-lived copy of each name.
				copies = 2 * 10 * repeats * textLength
			}
			assert.Less(t, allocated, copies+16*smallLimit, "allocated %d MB", allocated>>20)
		})
	}
}

// Each side of the output has to stop by itself, whatever another one writes
// before it.
func TestEachSideStopsAtTheLimit(t *testing.T) {
	if testing.Short() {
		t.Skip("large documents: skipped in short mode, which the race detector run uses")
	}
	docs := repeatedTexts(strings.Repeat("a", textLength))
	short := repeatedTexts("a")
	client := []Option{WithClient(true), WithSecurity(true), WithSecurityEnforce(true)}
	server := []Option{WithServerAll()}
	for _, tt := range []struct {
		doc  string
		side string
		with []Option
	}{
		{"type of many path parameters", "client", client},
		{"type of many path parameters", "server", server},
		{"type of many header parameters", "server", server},
		{"type of many cookie parameters", "server", server},
		{"type of many query parameters", "client", client},
		{"type of many query parameters", "server", server},
		{"many scopes", "client", client},
		{"many scopes of the document", "client", client},
		{"2.0 many scopes", "client", client},
	} {
		for _, split := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/%s/split %v", tt.doc, tt.side, split), func(t *testing.T) {
				run := func(doc string) (allocated uint64, err error) {
					options := append([]Option{WithParsed(parseLenient(t, doc)), WithMaxOutputBytes(smallLimit), WithMaxLinesPerFile(0)}, tt.with...)
					if split {
						options = append(options, WithMaxLinesPerFile(1))
					}
					allocated = allocatedBy(func() { _, err = GenerateWithOptions(options...) })
					return allocated, err
				}
				ordinary, err := run(short[tt.doc])
				require.NoError(t, err)
				allocated, err := run(docs[tt.doc])
				require.ErrorIs(t, err, oaserrors.ErrResourceLimit)
				assert.Less(t, allocated, ordinary+16*smallLimit, "allocated %d MB, and %d MB with a short text", allocated>>20, ordinary>>20)
			})
		}
	}
}

// A message quotes a long text in part, so these documents come to little.
func TestAMessageQuotesALongTextInPart(t *testing.T) {
	text := strings.Repeat("a", textLength)
	const head = "openapi: 3.0.3\ninfo: {title: t, version: '1'}\n"
	for name, doc := range map[string]string{
		"parameter reference": head + "x-shared: &x {parameters: [{$ref: '#/components/parameters/" + text + "'}], responses: {}}\npaths:\n" +
			repeated("  /p%d: {get: *x}\n"),
		"path item reference": head + "x-shared: &x {$ref: '#/components/pathItems/" + text + "'}\npaths:\n" + repeated("  /p%d: *x\n"),
		"operationId behind a $ref": head + "components: {pathItems: {P: {get: {operationId: " + text + ", responses: {}}}}}\npaths:\n" +
			repeated("  /p%d: {$ref: '#/components/pathItems/P'}\n"),
	} {
		t.Run(name, func(t *testing.T) {
			result, err := GenerateWithOptions(everything(parseLenient(t, doc))...)
			require.NoError(t, err)
			require.GreaterOrEqual(t, len(result.Issues), repeats-1)
			size := 0
			for _, issue := range result.Issues {
				size += len(issue.Path) + len(issue.Message)
			}
			assert.Less(t, size, 1<<20)
		})
	}
}

// The names a document refused for its names has are quoted in part too.
func TestARefusedNameIsQuotedInPart(t *testing.T) {
	text := strings.Repeat("a", textLength)
	const head = "openapi: 3.0.3\ninfo: {title: t, version: '1'}\n"
	for name, doc := range map[string]string{
		"a name no tag can hold": head + "paths: {}\nx-shared: &x {type: object, properties: {'`" + text + "': {type: string}}}\ncomponents:\n  schemas:\n" +
			repeated("    U%d: *x\n"),
		"a parameter given twice": head + "x-p: &p {name: " + text + ", in: header, schema: {type: string}}\nx-shared: &x {parameters: [*p, *p], responses: {}}\npaths:\n" +
			repeated("  /p%d: {get: *x}\n"),
	} {
		t.Run(name, func(t *testing.T) {
			parsed := parseLenient(t, doc)
			_, err := GenerateWithOptions(WithParsed(parsed), WithClient(true))
			require.Error(t, err)
			assert.NotErrorIs(t, err, oaserrors.ErrResourceLimit)
			assert.Less(t, len(err.Error()), 4096)
		})
	}
}

func TestTheDefaultOutputLimit(t *testing.T) {
	if testing.Short() {
		t.Skip("large documents: skipped in short mode, which the race detector run uses")
	}
	assert.Equal(t, int64(64<<20), maxOutput(0, 1))
	assert.Equal(t, int64(64<<20), maxOutput(0, 2<<20))
	assert.Equal(t, int64(32*(10<<20)), maxOutput(0, 10<<20))
	assert.Equal(t, int64(512<<20), maxOutput(0, 0))
	assert.Equal(t, int64(1), maxOutput(1, 10<<20))
	assert.Zero(t, maxOutput(-1, 10<<20))

	// It is on when nothing asks for it, in both entry points.
	doc := repeatedTexts(strings.Repeat("a", 3*textLength))["discriminator of many unions"]
	require.Less(t, len(doc), 256<<10)
	parsed := parseLenient(t, doc)
	_, err := GenerateWithOptions(WithParsed(parsed))
	require.ErrorIs(t, err, oaserrors.ErrResourceLimit)
	assert.Contains(t, err.Error(), "limit: 67108864")
	assert.Contains(t, err.Error(), "MaxOutputBytes")
	_, err = New().GenerateParsed(parsed)
	require.ErrorIs(t, err, oaserrors.ErrResourceLimit)
}

// The limit is on the size of the output, so a result is given exactly when all of
// it, as far as it can be told before the code is formatted, is within the limit.
func TestTheLimitIsTheSizeOfTheOutput(t *testing.T) {
	doc := injectionSpec("")
	all := generateAll(t, doc, "stdlib")
	issues := 0
	for _, issue := range all.Issues {
		issues += len(issue.Path) + len(issue.Message)
	}
	size := outputSize(all) + issues
	parsed := parseMap(t, doc)
	generate := func(limit int) (*GenerateResult, error) {
		return GenerateWithOptions(append(everything(parsed, WithServerEmbedSpec(true)), WithMaxOutputBytes(limit))...)
	}

	limited, err := generate(size + size/20)
	require.NoError(t, err)
	assert.Len(t, limited.Files, len(all.Files))
	assert.Equal(t, all.Issues, limited.Issues)
	assert.Nil(t, limited.limit)

	for _, limit := range []int{1, size / 10, size / 2, size - size/20} {
		result, err := generate(limit)
		require.ErrorIs(t, err, oaserrors.ErrResourceLimit, "limit %d of %d", limit, size)
		assert.Nil(t, result)
	}
	unlimited, err := generate(-1)
	require.NoError(t, err)
	assert.Len(t, unlimited.Files, len(all.Files))
}

func TestAlignmentIsWhatFormattingAdds(t *testing.T) {
	const source = "package api\n\n" +
		"type A struct {\n\tID int `json:\"id\"`\n\t// ALongerName is commented.\n\tALongerName map[string]any `json:\"n\"`\n\tC B\n\n\tX int\n\tLonger int\n}\n\n" +
		"type B struct {\n\tA\n}\n\n" +
		"const (\n\tOne A = 1\n\tThree Longer = 3\n)\n\n" +
		"func f() {\n\tveryLongNameOfAFunction(1)\n\tg(2)\n}\n"
	formatted, err := formatAndFixImports("generated.go", []byte(source))
	require.NoError(t, err)
	estimate := len(source) + alignment([]byte(source))
	assert.GreaterOrEqual(t, estimate, len(formatted))
	// A type column is counted for the lines that end before it.
	assert.LessOrEqual(t, estimate, len(formatted)+40)

	assert.Zero(t, alignment([]byte("func f() {\n\ta b\n\tlonger c\n}\n")))
	assert.Zero(t, alignment([]byte("type A struct {")))
	assert.Zero(t, alignment(nil))
}

// A type declared in a function is aligned as one outside is.
func TestAlignmentCountsATypeInAFunction(t *testing.T) {
	const source = "package api\n\nfunc f() {\n\ttype own struct {\n\t\tA int\n\t\tALongerName string\n\t}\n\tg(1)\n\tlongStatement := own{}\n}\n"
	formatted, err := formatAndFixImports("generated.go", []byte(source))
	require.NoError(t, err)
	estimate := len(source) + alignment([]byte(source))
	assert.GreaterOrEqual(t, estimate, len(formatted))
	assert.LessOrEqual(t, estimate, len(formatted)+10)
}

func TestAlignmentCoversEveryFileGenerated(t *testing.T) {
	if testing.Short() {
		t.Skip("large documents: skipped in short mode, which the race detector run uses")
	}
	docs := repeatedTexts("a rather Long_name")
	aligned := 0
	for name, doc := range docs {
		result, err := GenerateWithOptions(everything(parseLenient(t, doc))...)
		require.NoError(t, err)
		for _, file := range result.Files {
			if !strings.HasSuffix(file.Name, ".go") {
				continue
			}
			// Formatted source has its spaces already: taking them out gives
			// back what alignment reads.
			plain := withoutAlignment(string(file.Content))
			require.GreaterOrEqual(t, len(plain)+alignment([]byte(plain)), len(file.Content), "%s of %s", file.Name, name)
			aligned += len(file.Content) - len(plain)
		}
	}
	require.Greater(t, aligned, 10_000, "the files hold little alignment to cover")
}

func TestAnotherPanicIsNotTheLimits(t *testing.T) {
	assert.PanicsWithValue(t, "another", func() { _ = recovered("another") })
}

func TestCleanDescriptionOfALongText(t *testing.T) {
	// The text is cut before it is cleaned, which must not show.
	whole := func(s string) string {
		runes := []rune(strings.TrimSpace(oneLine(s)))
		if len(string(runes)) > maxDescriptionLength && len(runes) > maxDescriptionLength-3 {
			return string(runes[:maxDescriptionLength-3]) + "..."
		}
		return string(runes)
	}
	for _, unit := range []string{"a", "é", "漢", "😀", "\r\n", "a\u2028", "a\r\n", " a", "\u2029\u2028"} {
		for _, count := range []int{1, 49, 50, 51, 66, 67, 68, 99, 100, 101, 196, 197, 198, 199, 200, 201, 202, 268, 402, 403, 804, 805, 5000} {
			for _, end := range []string{"", "z", " "} {
				text := "\n " + strings.Repeat(unit, count) + end
				assert.Equal(t, whole(text), cleanDescription(text), "%q x %d + %q", unit, count, end)
			}
		}
	}
	text := strings.Repeat("a b\n", 1<<18)
	assert.Less(t, allocatedBy(func() { cleanDescription(text) }), uint64(64<<10))
}

// A list or an object an enum repeats is one constant, so its text counts once.
func TestARepeatedEnumMemberCountsOnce(t *testing.T) {
	member := []any{strings.Repeat("a", 1000)}
	one := enumTexts([]any{member}, nil)
	require.Len(t, one, 1)
	limit := &outputLimit{max: int64(len(one[0]))}
	assert.Equal(t, one, enumTexts([]any{member, member, member}, limit))
	other := []any{strings.Repeat("b", 1000)}
	assert.Panics(t, func() { enumTexts([]any{member, other}, limit) }, "two members are over the limit together")

	// A member over the limit by itself is refused before its text is made.
	huge := []any{strings.Repeat("a", 8<<20)}
	allocated := allocatedBy(func() {
		assert.Panics(t, func() { enumTexts([]any{huge}, limit) })
	})
	assert.Less(t, allocated, uint64(1<<20))
}

// The values of a list built in Go can be reached over many ways, and the text
// of one holds each value once for every way to it.
func TestValuesReachedOverManyWaysStopAtTheLimit(t *testing.T) {
	doubled := func(value any, wrap func(any) any) any {
		for range 24 {
			value = wrap(value)
		}
		return value
	}
	list := func(v any) any { return []any{v, v} }
	for name, value := range map[string]any{
		"numbers":     doubled(0, list),
		"empty texts": doubled("", list),
		"empty lists": doubled([]any{}, list),
		"objects":     doubled(map[string]any{}, func(v any) any { return map[string]any{"": v, "a": v} }),
	} {
		t.Run(name, func(t *testing.T) {
			doc := &parser.OAS3Document{
				OpenAPI: "3.0.3", OASVersion: parser.OASVersion303, Info: &parser.Info{Title: "t", Version: "1"}, Paths: parser.Paths{},
				Components: &parser.Components{Schemas: map[string]*parser.Schema{"S": {Type: "string", Enum: []any{value}}}},
			}
			var err error
			allocated := allocatedBy(func() {
				_, err = GenerateWithOptions(WithParsed(parser.ParseResult{Document: doc, Version: "3.0.3", OASVersion: parser.OASVersion303}), WithMaxOutputBytes(1<<20))
			})
			require.ErrorIs(t, err, oaserrors.ErrResourceLimit)
			assert.Less(t, allocated, uint64(16<<20), "allocated %d MB", allocated>>20)
		})
	}
}

// What holdValue counts is never more than the text, or a document that fits
// would be refused.
func TestAValueIsHeldAtNoMoreThanItsText(t *testing.T) {
	limit := &outputLimit{max: 1 << 20}
	for want, value := range map[string]any{
		"0":                       0,
		"[]":                      []any{},
		"[a]":                     []any{"a"},
		"[a b [] 7]":              []any{"a", "b", []any{}, 7},
		"map[]":                   map[string]any{},
		"map[k:v]":                map[string]any{"k": "v"},
		"map[a:1 b:map[c:[2 3]]]": map[string]any{"a": 1, "b": map[string]any{"c": []any{2, 3}}},
	} {
		require.Equal(t, want, equalutil.Text(value))
		assert.Equal(t, len(want), limit.holdValue(0, value), "%s", want)
	}
	assert.LessOrEqual(t, limit.holdValue(0, []any{nil, true, 12.5}), len(equalutil.Text([]any{nil, true, 12.5})))
}
