package parser

import (
	"runtime"
	"strings"
	"testing"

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

// A parse builds the document from the generic map, which allocates under 10 MB
// for this input. Decoding it into the structs with encoding/json allocates 450
// MB to 5 GB, because each nested Schema.UnmarshalJSON rescans its own bytes.
// Allocation is measured, not elapsed time: it shows the same cliff and does not
// depend on the speed or load of the machine. The test is not parallel, so
// nothing else in the package allocates meanwhile.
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
