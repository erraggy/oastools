package converter

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"
	_ "time/tzdata" // the zone a test sets, on a system without a database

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
		{"path item form definition per method", "3.0.3", func(n int) string {
			return oas2Header + "parameters:\n  F: {name: f, in: formData, type: string, x-big: [" + strings.Repeat("{a: },", 5*n) + "]}\n" +
				repeatedPaths(n/7, "{parameters: [{$ref: '#/parameters/F'}], "+sevenMethods+"}")
		}},
		{"path item form parameter per method", "3.0.3", func(n int) string {
			return oas2Header + repeatedPaths(1, "{parameters: [{name: f, in: formData, type: string, x-big: ["+strings.Repeat("{a: },", 25*n)+"]}], "+sevenMethods+"}")
		}},
		{"path item body parameter per method", "3.0.3", func(n int) string {
			return oas2Header + repeatedPaths(1, "{parameters: [{name: b, in: body, schema: {allOf: ["+strings.Repeat("{},", 25*n)+"]}}], "+sevenMethods+"}")
		}},
		{"path item deep body reference per method", "3.0.3", func(n int) string {
			return oas2Header + repeatedPaths(n/7, "{parameters: [{$ref: '#/paths/~1x/post/parameters/0'}], "+sevenMethods+"}") +
				"  /x: {post: {parameters: [{name: f, in: body, schema: " + enum(n) + "}], " + noBody + "}}\n"
		}},
		{"extension beside a path item reference per method", "3.0.3", func(n int) string {
			return oas2Header + "parameters:\n  F: {name: f, in: formData, type: string}\n  B: {name: b, in: body, schema: {type: string}}\n" +
				repeatedPaths(1, "{parameters: [{$ref: '#/parameters/F', x-big: ["+strings.Repeat("{a: },", 25*n)+"]}], "+sevenMethods+"}")
		}},
		{"extension beside a path item body reference per method", "3.0.3", func(n int) string {
			return oas2Header + "parameters:\n  B: {name: b, in: body, schema: {type: string}}\n" +
				repeatedPaths(1, "{parameters: [{$ref: '#/parameters/B', x-big: ["+strings.Repeat("{a: },", 25*n)+"]}], "+sevenMethods+"}")
		}},
		{"many form definitions per method", "3.0.3", func(n int) string {
			var defs, refs strings.Builder
			for i := range 2 * n {
				fmt.Fprintf(&defs, "  F%d: {name: f%d, in: formData, type: string}\n", i, i)
				fmt.Fprintf(&refs, "{$ref: '#/parameters/F%d'},", i)
			}
			return oas2Header + "parameters:\n" + defs.String() + repeatedPaths(1, "{parameters: &refs ["+refs.String()+"], "+sevenMethods+"}") +
				strings.ReplaceAll(strings.TrimPrefix(repeatedPaths(n/200, "{parameters: *refs, "+sevenMethods+"}"), "paths:\n"), "/p", "/q")
		}},
		{"empty schemas per produces", "3.0.3", func(n int) string {
			return oas2Header + "produces: [" + mediaTypeList("a/b", 8) + "]\n" +
				repeatedPaths(1, "{get: {responses: {'200': {description: d, schema: {allOf: ["+strings.Repeat("{},", 20*n)+"]}}}}}")
		}},
		{"nested items of a parameter schema reference", "2.0", func(n int) string {
			return oas30Header + repeatedPaths(n, "{get: {parameters: [{name: q, in: query, schema: {$ref: '#/components/schemas/E'}}], "+noBody+"}}") +
				"components: {schemas: {E: " + strings.Repeat("{type: array, x-e: ["+members(60)+"], items: ", 20) + "{type: string}" + strings.Repeat("}", 20) + "}}\n"
		}},
		{"description of an alias to a parameter", "2.0", describedAliases("parameters", "{name: q, in: query, schema: {type: string}}")},
		{"description of an alias to a request body", "2.0", describedAliases("requestBodies", "{content: {a/b: {schema: {type: string}}}}")},
		{"description of an alias to a security scheme", "2.0", describedAliases("securitySchemes", "{type: apiKey, name: k, in: header}")},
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

// describedAliases returns a document with n references to a reference that gives
// target, one of components, another description.
func describedAliases(components, target string) func(n int) string {
	return func(n int) string {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, "    A%d: {$ref: '#/components/%s/M'}\n", i, components)
		}
		return oas31Header + "paths: {}\ncomponents:\n  " + components + ":\n    P: " + target +
			"\n    M: {$ref: '#/components/" + components + "/P', description: " + strings.Repeat("d", 30*n) + "}\n" + b.String()
	}
}

// sevenMethods is the operations of a path item, one for each method of OAS 2.0.
const sevenMethods = "get: {" + noBody + "}, put: {" + noBody + "}, post: {" + noBody + "}, delete: {" + noBody +
	"}, options: {" + noBody + "}, head: {" + noBody + "}, patch: {" + noBody + "}"

// writtenBytes is the length of doc written as JSON.
func writtenBytes(t testing.TB, doc any) int {
	t.Helper()
	data, err := json.Marshal(doc)
	require.NoError(t, err)
	return len(data)
}

// deepCopied returns a copy of a converted document.
func deepCopied(t testing.TB, doc any) any {
	t.Helper()
	switch doc := doc.(type) {
	case *parser.OAS2Document:
		return doc.DeepCopy()
	case *parser.OAS3Document:
		return doc.DeepCopy()
	}
	require.Failf(t, "not a document", "%T", doc)
	return nil
}

// writtenSize is sizeUpTo with no limit.
func writtenSize(value any) int64 { return sizeUpTo(math.MaxInt64, value) }

func requireRefused(t *testing.T, err error, limit int64) {
	t.Helper()
	require.ErrorIs(t, err, oaserrors.ErrResourceLimit)
	var reached *oaserrors.ResourceLimitError
	require.ErrorAs(t, err, &reached)
	assert.Equal(t, "converted_output", reached.ResourceType)
	assert.Equal(t, limit, reached.Limit)
	assert.True(t, strings.HasPrefix(err.Error(), "converter: "), "%v", err)
}

// Each document is 400 KB at most and what is made of it takes over 64 MiB, which
// is the least a document is allowed by default. Some of these are allowed more,
// for what they take before they are converted.
func TestARepeatedTextIsRefusedBeforeItIsWritten(t *testing.T) {
	if testing.Short() {
		t.Skip("large documents: skipped in short mode, which the race detector run uses")
	}
	for _, tt := range repeatedTexts() {
		t.Run(tt.name, func(t *testing.T) {
			parsed := parseRepeated(t, tt.doc(1600))
			require.Less(t, parsed.SourceSize, int64(400_000))
			var result *ConversionResult
			var err error
			spent := bytesAllocatedBy(func() {
				result, err = ConvertWithOptions(WithParsed(*parsed), WithTargetVersion(tt.target), WithMaxOutputBytes(64<<20))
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
			// A copy shares its texts, which writing it repeats.
			held := int(bytesAllocatedBy(func() { deepCopied(t, free.Document) }))

			// The refusal is the same on every run, though the passes range maps.
			low := max(written, held) * 2 / 3
			for range 20 {
				_, err = ConvertWithOptions(WithParsed(*parsed), WithTargetVersion(tt.target), WithMaxOutputBytes(low))
				requireRefused(t, err, int64(low))
			}
			got, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion(tt.target), WithMaxOutputBytes(2*(written+held)))
			require.NoError(t, err, "what is counted is over twice what is written and held")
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
	b := outputBudget{max: 100, held: held, source: 1000}
	b.add(1, 8*size)
	assert.Equal(t, 8*size, b.used)
	assert.PanicsWithValue(t, outputLimitReached{max: 8 * size}, func() { b.add(1, 1) })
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

// A path item's body parameter is written once for the first operation to take
// it, and no more where no other does.
func TestAPathItemParameterOfOneOperationIsNoCopy(t *testing.T) {
	for _, param := range []string{
		"{name: b, in: body, schema: {type: string, enum: [" + members(50) + "]}}",
		"{name: f, in: formData, type: string, enum: [" + members(50) + "]}",
	} {
		// The second operation of each has a body parameter of its own.
		own := strings.Replace(param, members(50), "a", 1)
		parsed := parseRepeated(t, oas2Header+
			repeatedPaths(20, "{parameters: ["+param+"], post: {"+noBody+"}, put: {parameters: ["+own+"], "+noBody+"}}"))
		// Each request body names its media type.
		limit := int(parsed.SourceSize) + 40*int(mediaTypeBytes+50)
		_, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion("3.0.3"), WithMaxOutputBytes(limit))
		require.NoError(t, err)
	}
}

// A date in the zone the process runs in holds that zone, which belongs to the
// process and not to the document.
func TestADateIsCountedAlikeInEveryZone(t *testing.T) {
	zone, err := time.LoadLocation("America/New_York")
	require.NoError(t, err)
	local := time.Local
	t.Cleanup(func() { time.Local = local })

	written, err := time.Parse(time.RFC3339, "2001-12-14T21:59:43-05:00")
	require.NoError(t, err)
	doc := oas30Header + repeatedPaths(400, "{get: {parameters: [{name: q, in: query, schema: {$ref: '#/components/schemas/E'}}], "+noBody+"}}") +
		"components: {schemas: {E: {type: string, enum: [" + strings.Repeat("a,", 30) + "]}}}\n"
	sizes := map[int64]bool{}
	for _, at := range []*time.Location{time.UTC, zone} {
		time.Local = at
		parsed := parseRepeated(t, doc)
		src, ok := parsed.OAS3Document()
		require.True(t, ok)
		// A document built in Go can hold a time, which a parsed one does not.
		for i := range src.Components.Schemas["E"].Enum {
			src.Components.Schemas["E"].Enum[i] = written.In(at)
		}
		sizes[writtenSize(src.Components.Schemas["E"])] = true

		_, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion("2.0"))
		require.NoError(t, err, "in %s", at)
	}
	assert.Len(t, sizes, 1)
}

// What a type keeps to itself is not written, and may not be the document's.
func TestOnlyWhatIsWrittenOfAValueIsCounted(t *testing.T) {
	type embedded struct{ Text string }
	type value struct {
		embedded
		Shown  string
		hidden *parser.Schema
		inside struct{ Text string }
	}
	plain := writtenSize(&value{})
	big := strings.Repeat("a", 1000)
	assert.Equal(t, plain, writtenSize(&value{hidden: &parser.Schema{Description: big}}))
	assert.Equal(t, plain, writtenSize(&value{inside: struct{ Text string }{big}}))
	assert.Equal(t, plain+1000, writtenSize(&value{Shown: big}))
	assert.Equal(t, plain+1000, writtenSize(&value{embedded: embedded{big}}))
}

// Each part of a value counts at what it takes: a string its text beside the 16
// bytes it is held by, a map a table with room for 8, 16 and so on entries.
func TestWhatEachPartOfAValueCounts(t *testing.T) {
	entries := func(n int) map[string]any {
		m := make(map[string]any, n)
		for i := range n {
			m[string(rune('a'+i))] = nil
		}
		return m
	}
	const pointer, text, slot = 8, 16, 2*16 + 1
	schema := int64(reflect.TypeFor[parser.Schema]().Size())
	for name, tt := range map[string]struct {
		value any
		want  int64
	}{
		"nothing":                 {nil, 0},
		"a nil pointer":           {(*parser.Schema)(nil), pointer},
		"a schema":                {&parser.Schema{}, pointer + schema},
		"a text":                  {"abc", text + 3},
		"a nil map":               {map[string]any(nil), pointer},
		"an empty map":            {entries(0), pointer + 48},
		"a map of one":            {entries(1), pointer + 48 + 8*slot + 1},
		"a full map":              {entries(8), pointer + 48 + 8*slot + 8},
		"a map that has grown":    {entries(9), pointer + 48 + 16*slot + 9},
		"a list":                  {[]string{"ab", "c"}, 24 + 2*text + 3},
		"an array":                {[2]string{"ab", "c"}, 2*text + 3},
		"a list of empty structs": {[]struct{}{{}, {}}, 24},
		"a list of any value":     {[]any{nil, "ab", entries(0), &parser.Schema{}}, 24 + 4*text + (text + 2) + 48 + schema},
		"a date":                  {[]any{time.Now()}, 24 + text + 24},
	} {
		assert.Equal(t, tt.want, writtenSize(tt.value), name)
	}

	// An array declares its elements in an Items Object of their own.
	c := New()
	c.output.max = 1
	element := &parser.Schema{Type: "string"}
	assert.GreaterOrEqual(t, c.declaredSize(&parser.Schema{Type: "array", Items: element})-c.declaredSize(element),
		int64(reflect.TypeFor[parser.Items]().Size()))

	c.output.max = 1 << 20
	c.schemeServers(&parser.OAS2Document{Host: "h"}, []string{"http"})
	assert.Greater(t, c.output.used, int64(reflect.TypeFor[parser.Server]().Size()))

	b := outputBudget{max: 100, source: 60}
	b.addSource()
	assert.Equal(t, int64(60), b.used)
}

// An operation refers to a body parameter that has a component, so a path item
// gives its operations no copies of it.
func TestAPathItemReferenceToABodyIsNoCopy(t *testing.T) {
	for _, beside := range []string{"", ", x-e: 1"} {
		parsed := parseRepeated(t, oas2Header+"parameters:\n  B: {name: b, in: body, schema: {type: string, enum: ["+members(2000)+"]}}\n"+
			repeatedPaths(1, "{parameters: [{$ref: '#/parameters/B'"+beside+"}], "+sevenMethods+"}"))
		_, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion("3.0.3"), WithMaxOutputBytes(int(parsed.SourceSize)+7000))
		require.NoError(t, err, beside)
	}
}

// A size is near what a copy of the value takes, whatever it is made of.
func TestASizeIsNearWhatACopyTakes(t *testing.T) {
	for _, value := range []string{"{}", "[]", "{a: }", "{a: 1.5}", "[1.5]", "[a]", "1.5", "2001-12-14",
		"{a: 1, b: 2, c: 3, d: 4, e: 5, f: 6, g: 7, h: 8, i: 9}"} {
		for name, list := range map[string]string{
			"value":  "x-e: [" + strings.Repeat(value+", ", 2000) + "]",
			"schema": "allOf: [" + strings.Repeat("{x-e: "+value+"}, ", 2000) + "]",
		} {
			parsed := parseRepeated(t, oas31Header+"paths: {}\ncomponents: {schemas: {S: {"+list+"}}}\n")
			doc, ok := parsed.OAS3Document()
			require.True(t, ok)
			s := doc.Components.Schemas["S"]
			held := int64(bytesAllocatedBy(func() { _ = s.DeepCopy() }))
			assert.Greater(t, writtenSize(s), held*4/5, "%s %s", name, value)
			assert.Less(t, writtenSize(s), 100_000+held*2, "%s %s", name, value)
		}
	}
}

// Schemas that say nothing take little text and much memory, so the size of the
// document as held allows only so much for each byte of its source.
func TestASmallSourceHasACeilingOnItsLimit(t *testing.T) {
	doc := oas2Header + "produces: [" + mediaTypeList("a/b", 8) + "]\n" +
		repeatedPaths(1, "{get: {responses: {'200': {description: d, schema: {allOf: ["+strings.Repeat("{},", 160_000)+"]}}}}}")
	parsed := parseRepeated(t, doc)
	limit := int64(len(doc)) * maxHeldSourceRatio
	var err error
	spent := bytesAllocatedBy(func() {
		_, err = ConvertWithOptions(WithParsed(*parsed), WithTargetVersion("3.0.3"))
	})
	requireRefused(t, err, limit)
	assert.Less(t, spent, uint64(600<<20), "allocated %d MB", spent>>20)

	// A document that does not say its size has the smallest default.
	parsed.SourceSize = 0
	_, err = ConvertWithOptions(WithParsed(*parsed), WithTargetVersion("3.0.3"))
	requireRefused(t, err, 64<<20)
}

// The refusal says what is too large: the copies, or the source before any copy.
func TestARefusalSaysWhatIsTooLarge(t *testing.T) {
	const copies = "uses many times"
	small := parseRepeated(t, oas30Header+"paths: {}\n")
	_, err := ConvertWithOptions(WithParsed(*small), WithTargetVersion("2.0"), WithMaxOutputBytes(10))
	requireRefused(t, err, 10)
	assert.NotContains(t, err.Error(), copies)
	assert.Contains(t, err.Error(), "the source document alone")

	repeated := parseRepeated(t, repeatedTexts()[0].doc(60))
	_, err = ConvertWithOptions(WithParsed(*repeated), WithTargetVersion("3.0.3"), WithMaxOutputBytes(int(repeated.SourceSize)))
	requireRefused(t, err, repeated.SourceSize)
	assert.Contains(t, err.Error(), copies)
	assert.NotContains(t, err.Error(), "the source document alone")
}
