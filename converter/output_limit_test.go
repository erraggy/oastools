package converter

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/erraggy/oastools/oaserrors"
	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// repeatedText is a document in which something written once is written many
// times by a conversion to target, n times over.
type repeatedText struct {
	name, target string
	doc          func(n int) string
}

// repeatedTexts holds a document for each place a conversion writes a copy per
// site of something the document writes once.
func repeatedTexts() []repeatedText {
	enum := func(n int) string { return "{type: string, enum: [" + members(5*n) + "]}" }
	return []repeatedText{
		{"response schema per produces", "3.0.3", func(n int) string {
			return oas2Header + "produces: [" + mediaTypeList("a/b", n) + "]\n" +
				repeatedPaths(1, "{get: {responses: {'200': {description: d, schema: "+enum(n)+"}}}}")
		}},
		{"component response schema per produces", "3.1.0", func(n int) string {
			return oas2Header + "produces: [" + mediaTypeList("a/b", n) + "]\npaths: {}\nresponses:\n  R: {description: d, schema: " + enum(n) + "}\n"
		}},
		{"body schema per consumes", "3.0.3", func(n int) string {
			return oas2Header + "consumes: [" + mediaTypeList("a/b", n) + "]\n" +
				repeatedPaths(1, "{post: {parameters: [{name: b, in: body, schema: "+enum(n)+"}], "+noBody+"}}")
		}},
		{"form schema per consumes", "3.0.3", func(n int) string {
			return oas2Header + "consumes: [" + mediaTypeList("multipart/b", n) + "]\n" +
				repeatedPaths(1, "{post: {parameters: [{name: b, in: formData, type: string, enum: ["+members(5*n)+"]}], "+noBody+"}}")
		}},
		{"schemaless media types per response", "3.0.3", func(n int) string {
			return oas2Header + "produces: [" + mediaTypeList("a/b", 2*n) + "]\n" + repeatedPaths(2*n, "{get: {"+noBody+"}}")
		}},
		{"form definition per operation", "3.0.3", func(n int) string {
			return oas2Header + "parameters:\n  F: {name: f, in: formData, type: string, enum: [" + members(5*n) + "]}\n" +
				repeatedPaths(n, "{post: {parameters: [{$ref: '#/parameters/F'}], "+noBody+"}}")
		}},
		{"body definition per operation", "3.0.3", func(n int) string {
			return oas2Header + "parameters:\n  F: {name: f, in: body, schema: " + enum(n) + "}\n" +
				repeatedPaths(n, "{post: {consumes: [a/b], parameters: [{$ref: '#/parameters/F'}], "+noBody+"}}")
		}},
		{"body alias definitions", "3.0.3", func(n int) string {
			var b strings.Builder
			for i := range n {
				fmt.Fprintf(&b, "  A%d: {$ref: '#/parameters/F'}\n", i)
			}
			return oas2Header + "paths: {}\nparameters:\n  F: {name: f, in: body, schema: " + enum(n) + "}\n" + b.String()
		}},
		{"items of a form definition", "3.0.3", func(n int) string {
			return oas2Header + "parameters:\n  F: {name: f, in: formData, type: array, items: {type: string, enum: [" + members(5*n) + "]}}\n" +
				repeatedPaths(n, "{post: {parameters: [{$ref: '#/parameters/F'}], "+noBody+"}}")
		}},
		{"deep body reference", "3.0.3", func(n int) string {
			return oas2Header + repeatedPaths(n, "{post: {parameters: [{$ref: '#/paths/~1x/post/parameters/0'}], "+noBody+"}}") +
				"  /x: {post: {parameters: [{name: f, in: body, schema: " + enum(n) + "}], " + noBody + "}}\n"
		}},
		{"extension beside a form reference", "3.0.3", func(n int) string {
			return oas2Header + "parameters:\n  F: {name: f, in: formData, type: string}\n  G: {$ref: '#/parameters/F', x-big: [" + members(5*n) + "]}\n" +
				repeatedPaths(n, "{post: {parameters: [{$ref: '#/parameters/G'}], "+noBody+"}}")
		}},
		{"host and basePath per operation schemes", "3.0.3", func(n int) string {
			return oas2Header + "host: a.example\nbasePath: /" + strings.Repeat("a", 30*n) + "\n" +
				repeatedPaths(n, "{get: {schemes: [http], "+noBody+"}}")
		}},
		{"discriminator mapping of a renamed child", "3.0.3", func(n int) string {
			var parents, refs strings.Builder
			for i := range n {
				fmt.Fprintf(&parents, "  P%d: {type: object, discriminator: k, properties: {k: {type: string}}}\n", i)
				fmt.Fprintf(&refs, "{$ref: '#/definitions/P%d'},", i)
			}
			return oas2Header + "paths: {}\ndefinitions:\n  '*" + strings.Repeat("a", 30*n) + "': {allOf: [" + refs.String() + "]}\n" + parents.String()
		}},
		{"parameter schema reference", "2.0", func(n int) string {
			return oas30Header + repeatedPaths(n, "{get: {parameters: [{name: q, in: query, schema: {$ref: '#/components/schemas/E'}}], "+noBody+"}}") +
				"components: {schemas: {E: " + enum(n) + "}}\n"
		}},
		{"extension of a parameter schema reference", "2.0", func(n int) string {
			return oas30Header + repeatedPaths(n, "{get: {parameters: [{name: q, in: query, schema: {$ref: '#/components/schemas/E'}}], "+noBody+"}}") +
				"components: {schemas: {E: {type: string, x-big: [" + members(5*n) + "]}}}\n"
		}},
		{"parameter items reference", "2.0", func(n int) string {
			return oas30Header + repeatedPaths(n, "{get: {parameters: [{name: q, in: query, schema: {type: array, items: {$ref: '#/components/schemas/E'}}}], "+noBody+"}}") +
				"components: {schemas: {E: " + enum(n) + "}}\n"
		}},
		{"header schema reference", "2.0", func(n int) string {
			return oas30Header + repeatedPaths(n, "{get: {responses: {'200': {description: d, headers: {H: {schema: {$ref: '#/components/schemas/E'}}}}}}}") +
				"components: {schemas: {E: " + enum(n) + "}}\n"
		}},
		{"header reference", "2.0", func(n int) string {
			return oas30Header + repeatedPaths(n, "{get: {responses: {'200': {description: d, headers: {H: {$ref: '#/components/headers/H'}}}}}}") +
				"components: {headers: {H: {schema: " + enum(n) + "}}}\n"
		}},
		{"example of a header reference", "2.0", func(n int) string {
			return oas30Header + repeatedPaths(n, "{get: {responses: {'200': {description: d, headers: {H: {$ref: '#/components/headers/H'}}}}}}") +
				"components: {headers: {H: {schema: {type: string}, example: [" + members(5*n) + "]}}}\n"
		}},
		{"parameter alias definitions", "2.0", func(n int) string {
			var b strings.Builder
			for i := range n {
				fmt.Fprintf(&b, "    A%d: {$ref: '#/components/parameters/P'}\n", i)
			}
			return oas30Header + "paths: {}\ncomponents:\n  parameters:\n    P: {name: q, in: query, schema: " + enum(n) + "}\n" + b.String()
		}},
		{"request body alias definitions", "2.0", func(n int) string {
			var b strings.Builder
			for i := range n {
				fmt.Fprintf(&b, "    A%d: {$ref: '#/components/requestBodies/B'}\n", i)
			}
			return oas30Header + "paths: {}\ncomponents:\n  requestBodies:\n    B: {content: {a/b: {schema: " + enum(n) + "}}}\n" + b.String()
		}},
		{"consumes of a request body reference", "2.0", func(n int) string {
			var b strings.Builder
			for i := range 2 * n {
				fmt.Fprintf(&b, "a/b%d: {}, ", i)
			}
			return oas30Header + repeatedPaths(2*n, "{post: {requestBody: {$ref: '#/components/requestBodies/B'}, "+noBody+"}}") +
				"components: {requestBodies: {B: {content: {" + b.String() + "}}}}\n"
		}},
		{"path item reference", "2.0", func(n int) string {
			return oas31Header + repeatedPaths(n, "{$ref: '#/components/pathItems/I'}") +
				"components: {pathItems: {I: {post: {requestBody: {content: {a/b: {schema: " + enum(n) + "}}}, " + noBody + "}}}}\n"
		}},
		{"deep request body reference", "2.0", func(n int) string {
			return oas31Header + repeatedPaths(n, "{post: {requestBody: {$ref: '#/paths/~1x/post/requestBody'}, "+noBody+"}}") +
				"  /x: {post: {requestBody: {content: {a/b: {schema: " + enum(n) + "}}}, " + noBody + "}}\n"
		}},
		{"deep parameter reference", "2.0", func(n int) string {
			return oas31Header + repeatedPaths(n, "{get: {parameters: [{$ref: '#/webhooks/w/get/parameters/0'}], "+noBody+"}}") +
				"webhooks: {w: {get: {parameters: [{name: q, in: query, schema: " + enum(n) + "}], " + noBody + "}}}\n"
		}},
		{"security scheme alias", "2.0", func(n int) string {
			var b, scopes strings.Builder
			for i := range n {
				fmt.Fprintf(&b, "    A%d: {$ref: '#/components/securitySchemes/S'}\n", i)
			}
			for i := range 3 * n {
				fmt.Fprintf(&scopes, "s%d: d, ", i)
			}
			return oas30Header + "paths: {}\ncomponents:\n  securitySchemes:\n    S: {type: oauth2, flows: {implicit: {authorizationUrl: 'https://a.example', scopes: {" + scopes.String() + "}}}}\n" + b.String()
		}},
	}
}

// writtenBytes is the length of doc written as JSON.
func writtenBytes(t testing.TB, doc any) int {
	t.Helper()
	data, err := json.Marshal(doc)
	require.NoError(t, err)
	return len(data)
}

func requireRefused(t *testing.T, err error, limit int64) {
	t.Helper()
	require.ErrorIs(t, err, oaserrors.ErrResourceLimit)
	var reached *oaserrors.ResourceLimitError
	require.ErrorAs(t, err, &reached)
	assert.Equal(t, "converted_output", reached.ResourceType)
	assert.Equal(t, limit, reached.Limit)
	assert.True(t, strings.HasPrefix(err.Error(), "converter: "), "%v", err)
}

// Each document is about 150 KB at most and writes over 100 MB.
func TestARepeatedTextIsRefusedBeforeItIsWritten(t *testing.T) {
	for _, tt := range repeatedTexts() {
		t.Run(tt.name, func(t *testing.T) {
			parsed := parseRepeated(t, tt.doc(1600))
			require.Less(t, parsed.SourceSize, int64(400_000))
			var result *ConversionResult
			var err error
			spent := bytesAllocatedBy(func() {
				result, err = ConvertWithOptions(WithParsed(*parsed), WithTargetVersion(tt.target))
			})
			requireRefused(t, err, 64<<20)
			assert.Nil(t, result)
			assert.Less(t, spent, uint64(400<<20), "allocated %d MB", spent>>20)
		})
	}
}

// What is counted has to be near what is written: a place that is not counted
// writes a document many times the limit it is held to.
func TestWhatIsCountedCoversWhatIsWritten(t *testing.T) {
	for _, tt := range repeatedTexts() {
		t.Run(tt.name, func(t *testing.T) {
			parsed := parseRepeated(t, tt.doc(60))
			free, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion(tt.target), WithMaxOutputBytes(-1))
			require.NoError(t, err)
			written := writtenBytes(t, free.Document)
			require.Greater(t, written, 3*int(parsed.SourceSize)/2, "the document repeats nothing")

			// The refusal is the same on every run, though the passes range maps.
			for range 20 {
				_, err = ConvertWithOptions(WithParsed(*parsed), WithTargetVersion(tt.target), WithMaxOutputBytes(written*2/3))
				requireRefused(t, err, int64(written*2/3))
			}
			got, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion(tt.target), WithMaxOutputBytes(written*20))
			require.NoError(t, err, "what is counted is over 20 times what is written")
			assert.Equal(t, free.Document, got.Document)
			assert.Equal(t, free.Issues, got.Issues)
		})
	}
}

func TestTheSourceCountsOnce(t *testing.T) {
	const doc = oas30Header + "paths: {}\n"
	parsed := parseRepeated(t, doc)
	_, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion("3.1.0"), WithMaxOutputBytes(len(doc)))
	require.NoError(t, err)
	_, err = ConvertWithOptions(WithParsed(*parsed), WithTargetVersion("3.1.0"), WithMaxOutputBytes(len(doc)-1))
	requireRefused(t, err, int64(len(doc)-1))
}

// What a document writes at the one place it is used is no copy.
func TestWhatIsWrittenOnceCountsOnce(t *testing.T) {
	parsed := parseRepeated(t, oas30Header+
		repeatedPaths(20, "{get: {parameters: [{name: q, in: query, schema: {type: string, enum: ["+members(50)+"]}}], "+noBody+"}}"))
	_, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion("2.0"), WithMaxOutputBytes(int(parsed.SourceSize)))
	require.NoError(t, err)
}

func TestMaxOutput(t *testing.T) {
	assert.Equal(t, int64(5), maxOutput(5, 1<<40))
	assert.Zero(t, maxOutput(-1, 1<<40), "no limit")
	assert.Equal(t, int64(64<<20), maxOutput(0, 0), "a document that does not say its size")
	assert.Equal(t, int64(64<<20), maxOutput(0, 2<<20))
	assert.Equal(t, int64(96<<20), maxOutput(0, 3<<20))
	assert.Equal(t, int64(math.MaxInt64), maxOutput(0, math.MaxInt64/2))
}

func TestABudgetStopsAtItsLimitAndDoesNotOverflow(t *testing.T) {
	stops := func(b outputBudget, count int, size int64) bool {
		stopped := false
		func() {
			defer func() { stopped = recover() != nil }()
			b.add(count, size)
		}()
		return stopped
	}
	assert.False(t, stops(outputBudget{max: 100, used: 40}, 3, 20))
	assert.True(t, stops(outputBudget{max: 100, used: 41}, 3, 20))
	assert.True(t, stops(outputBudget{max: math.MaxInt64, used: 1}, 1<<40, 1<<40))
	assert.False(t, stops(outputBudget{}, 1<<40, 1<<40), "no limit")
	assert.Equal(t, int64(math.MaxInt64), plus(math.MaxInt64-1, 2))
	assert.PanicsWithValue(t, "another panic", func() { _ = outputRefusal("another panic") })
}

// The default limit follows the document as it is held where that is larger than
// its source says, and the size a caller sets does not.
func TestTheDefaultLimitFollowsTheDocumentHeld(t *testing.T) {
	doc := oas2Header + "produces: [a/a, a/b, a/c, a/d, a/e]\n" +
		repeatedPaths(20, "{get: {responses: {'200': {description: d, schema: {$ref: '#/definitions/D'}}}}}") +
		"definitions: {D: {type: string, description: " + strings.Repeat("d", 1<<20) + "}}\n"
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(doc)), parser.WithResolveRefs(true))
	require.NoError(t, err)
	require.Empty(t, parsed.Errors)

	// Writing the text at 20 responses for 5 media types comes to 100 MiB.
	_, err = ConvertWithOptions(WithParsed(*parsed), WithTargetVersion("3.0.3"))
	require.NoError(t, err)
	_, err = ConvertWithOptions(WithParsed(*parsed), WithTargetVersion("3.0.3"), WithMaxOutputBytes(64<<20))
	requireRefused(t, err, 64<<20)

	held := &parser.Schema{Type: "string", Description: strings.Repeat("d", 1000)}
	size := writtenSize(held)
	b := outputBudget{max: 100, held: held}
	b.add(1, 8*size)
	assert.Equal(t, 8*size, b.used)
	assert.PanicsWithValue(t, outputLimitReached{8 * size}, func() { b.add(1, 1) })
}

// A refused conversion leaves nothing behind in the Converter that a later one
// reads.
func TestAConverterConvertsAfterARefusal(t *testing.T) {
	c := New()
	refused := parseRepeated(t, oas30Header+repeatedPaths(50, "{get: {responses: {'200': {description: d, headers: {H: {$ref: '#/components/headers/H'}}}}}}")+
		"components: {headers: {H: {schema: {type: string, enum: ["+members(100)+"]}}}}\n")
	next := parseRepeated(t, oas30Header+repeatedPaths(1, "{get: {responses: {'200': {description: d, headers: {H: {$ref: '#/components/headers/H'}}}}}}"))
	want, err := New().ConvertParsed(*next, "2.0")
	require.NoError(t, err)

	c.MaxOutputBytes = 20_000
	_, err = c.ConvertParsed(*refused, "2.0")
	requireRefused(t, err, 20_000)
	assert.Equal(t, &Converter{IncludeInfo: true, MaxOutputBytes: 20_000}, c)

	got, err := c.ConvertParsed(*next, "2.0")
	require.NoError(t, err)
	assert.Equal(t, want.Document, got.Document)
	assert.Equal(t, want.Issues, got.Issues)
}
