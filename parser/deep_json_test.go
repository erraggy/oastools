package parser

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
	files, _ := filepath.Glob("../testdata/corpus/*.json")
	if len(files) == 0 {
		t.Skip("corpus not downloaded (make corpus-download)")
	}
	orig := maxStructDecodeDepth
	t.Cleanup(func() { maxStructDecodeDepth = orig })

	for _, f := range files {
		t.Run(filepath.Base(f), func(t *testing.T) {
			data, err := os.ReadFile(f)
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

func TestDeepJSONDecodeIsLinear(t *testing.T) {
	for _, kind := range []string{"props", "allof", "not", "addl"} {
		t.Run(kind, func(t *testing.T) {
			start := time.Now()
			res, err := New().ParseBytes([]byte(deepSchemaJSON(kind, 4000)))
			require.NoError(t, err)
			// Struct decoding took 1 to 7 seconds here; the map route takes milliseconds.
			assert.Less(t, time.Since(start), 750*time.Millisecond)
			doc, ok := res.Document.(*OAS3Document)
			require.True(t, ok)
			require.NotNil(t, doc.Components.Schemas["Deep"])
		})
	}
}
