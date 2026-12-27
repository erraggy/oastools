package joiner

import (
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// Neither pass of a join that follows the references of a schema reads where in
// the schema they sit, so a long property name is not written for each of them.
func TestJoiningWritesNoPlaceInsideASchema(t *testing.T) {
	const length, members = 100_000, 500
	source := func(path, long string) parser.ParseResult {
		anyOf := make([]*parser.Schema, members)
		for i := range anyOf {
			anyOf[i] = &parser.Schema{Ref: "#/components/schemas/Pet"}
		}
		return parser.ParseResult{SourcePath: path, Version: "3.0.3", OASVersion: parser.OASVersion303,
			Document: &parser.OAS3Document{OpenAPI: "3.0.3", OASVersion: parser.OASVersion303,
				Info: &parser.Info{Title: path, Version: "1"}, Paths: parser.Paths{},
				Components: &parser.Components{Schemas: map[string]*parser.Schema{
					"Pet":    {Type: "object", Title: path},
					"Holder": {Properties: map[string]*parser.Schema{long: {AnyOf: anyOf}}},
				}},
			}}
	}
	for name, configure := range map[string]func(*JoinerConfig){
		"semantic deduplication": func(c *JoinerConfig) {
			c.DefaultStrategy, c.SchemaStrategy = StrategyAcceptLeft, StrategyAcceptLeft
			c.SemanticDeduplication = true
		},
		"operation context": func(c *JoinerConfig) {
			c.DefaultStrategy, c.SchemaStrategy = StrategyRenameRight, StrategyRenameRight
			c.OperationContext = true
			c.RenameTemplate = "{{.Name}}_{{.Source}}_{{.RefCount}}"
		},
	} {
		t.Run(name, func(t *testing.T) {
			config := DefaultConfig()
			configure(&config)
			docs := []parser.ParseResult{source("a.yaml", strings.Repeat("a", length)), source("b.yaml", strings.Repeat("b", length))}
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			_, err := New(config).JoinParsed(docs)
			runtime.ReadMemStats(&after)
			require.NoError(t, err)
			// The text of the places would be 50 MB for one document.
			assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(10_000_000))
		})
	}
}
