package joiner

import (
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/erraggy/oastools/parser"
)

// The search for a schema with no $schema reads no path, so it writes none.
func TestUndeclaredSchemaWritesNoPath(t *testing.T) {
	const length, schemas = 100_000, 500
	declared := make([]*parser.Schema, schemas)
	for i := range declared {
		declared[i] = &parser.Schema{Schema: "https://json-schema.org/draft/2020-12/schema"}
	}
	content := map[string]*parser.MediaType{}
	for i, schema := range declared {
		content["a/"+strings.Repeat("b", i+1)] = &parser.MediaType{Schema: schema}
	}
	doc := &parser.OAS3Document{OpenAPI: "3.1.0", OASVersion: parser.OASVersion310, Paths: parser.Paths{
		"/" + strings.Repeat("a", length): {Post: &parser.Operation{RequestBody: &parser.RequestBody{Content: content}}},
	}}

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	found := undeclaredSchema(doc, &JoinResult{OASVersion: parser.OASVersion310, Version: "3.1.0"})
	runtime.ReadMemStats(&after)
	assert.False(t, found)
	// The text of the paths alone would be 50 MB.
	assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(1_000_000))
}
