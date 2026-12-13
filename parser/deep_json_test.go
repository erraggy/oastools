package parser

import (
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/erraggy/oastools/internal/corpustest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func deepSchemaJSON(kind string, depth int) string {
	open := map[string]string{
		"props": `{"type":"object","properties":{"a":`,
		"allof": `{"allOf":[`,
		"not":   `{"not":`,
		"addl":  `{"type":"object","additionalProperties":`,
	}[kind]
	closer := map[string]string{"props": "}}", "allof": "]}", "not": "}", "addl": "}"}[kind]
	inner := strings.Repeat(open, depth) + `{"type":"string"}` + strings.Repeat(closer, depth)
	return `{"openapi":"3.0.3","info":{"title":"deep","version":"1"},"paths":{},"components":{"schemas":{"Deep":` + inner + `}}}`
}

func TestJSONNestingDepth(t *testing.T) {
	assert.Equal(t, 0, jsonNestingDepth([]byte(`"x"`)))
	assert.Equal(t, 3, jsonNestingDepth([]byte(`{"a":[{"b":1}]}`)))
	assert.Equal(t, 1, jsonNestingDepth([]byte(`{"a":"{{[[","b":"\"{[","c":"\\"}`)), "brackets inside strings, escaped quotes and a trailing escaped backslash do not count")
}

// The map route and the struct route must build the same document, or the
// depth threshold would change what a parse returns.
func TestJSONDecodeRoutesAgree(t *testing.T) {
	orig := maxStructDecodeDepth
	t.Cleanup(func() { maxStructDecodeDepth = orig })

	for _, kind := range []string{"props", "allof", "not", "addl"} {
		t.Run(kind, func(t *testing.T) {
			spec := []byte(deepSchemaJSON(kind, 20))

			maxStructDecodeDepth = 1 << 30
			viaStruct, err := New().ParseBytes(spec)
			require.NoError(t, err)

			maxStructDecodeDepth = 0
			viaMap, err := New().ParseBytes(spec)
			require.NoError(t, err)

			assert.Equal(t, viaStruct.Document, viaMap.Document)
		})
	}
}

func TestJSONDecodeRoutesAgreeOnCorpus(t *testing.T) {
	orig := maxStructDecodeDepth
	t.Cleanup(func() { maxStructDecodeDepth = orig })

	for _, spec := range corpustest.Corpus {
		if spec.Format != "json" {
			continue
		}
		t.Run(spec.Filename, func(t *testing.T) {
			corpustest.SkipIfNotCached(t, spec)
			data, err := os.ReadFile(spec.GetLocalPath())
			require.NoError(t, err)

			maxStructDecodeDepth = 1 << 30
			viaStruct, err := New().ParseBytes(data)
			require.NoError(t, err)
			maxStructDecodeDepth = 0
			viaMap, err := New().ParseBytes(data)
			require.NoError(t, err)

			assert.True(t, assert.ObjectsAreEqual(viaStruct.Document, viaMap.Document))
			assert.LessOrEqual(t, jsonNestingDepth(data), orig, "real documents should stay on the struct route")
		})
	}
}

// Decoding into structs allocates 450 MB to 5 GB for this input, because each
// nested Schema.UnmarshalJSON rescans its own bytes; decoding from the generic
// map allocates under 10 MB. Allocation is measured, not elapsed time: it shows
// the same cliff and does not depend on the speed or load of the machine. The
// test is not parallel, so nothing else in the package allocates meanwhile.
func TestDeepJSONDecodeAllocatesLittle(t *testing.T) {
	const budget = 64 << 20

	for _, kind := range []string{"props", "allof", "not", "addl"} {
		t.Run(kind, func(t *testing.T) {
			spec := []byte(deepSchemaJSON(kind, 4000))

			var before, after runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&before)
			res, err := New().ParseBytes(spec)
			runtime.ReadMemStats(&after)
			require.NoError(t, err)

			doc, ok := res.Document.(*OAS3Document)
			require.True(t, ok)
			require.NotNil(t, doc.Components.Schemas["Deep"])
			assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(budget))
		})
	}
}
