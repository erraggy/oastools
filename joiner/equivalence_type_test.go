package joiner

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/parser"
)

// TestCompareSchemasReadsTypeAsItsNames covers the spellings of `type`: from
// OAS 3.1 it is a name or a list of names, a list of one name means what the
// name alone means, and a list built in Go may be []string where a parsed one
// is []any (#860).
func TestCompareSchemasReadsTypeAsItsNames(t *testing.T) {
	tests := []struct {
		name        string
		left, right any
		equal       bool
	}{
		{name: "a name and a list of that name", left: "string", right: []any{"string"}, equal: true},
		{name: "a name and a []string of that name", left: "string", right: []string{"string"}, equal: true},
		{name: "a []string and a []any of the same names", left: []string{"string", "null"}, right: []any{"string", "null"}, equal: true},
		{name: "the same names in another order", left: []any{"null", "string"}, right: []string{"string", "null"}, equal: true},
		{name: "a name and a list of another name", left: "string", right: []any{"integer"}},
		{name: "a name and a list that also admits null", left: "string", right: []any{"string", "null"}},
		{name: "a name and a list repeating it", left: "string", right: []any{"string", "string"}},
		{name: "a name and an empty list", left: "string", right: []any{}},
		{name: "no type and an empty list", left: nil, right: []any{}},
		{name: "no type and a list of one name", left: nil, right: []any{"string"}},
		{name: "a name and a list holding a number", left: "string", right: []any{1}},
		{name: "a list holding a number and itself", left: []any{1}, right: []any{1}},
	}

	hasher := schemautil.NewSchemaHasher()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			left := &parser.Schema{Type: tt.left, MinLength: new(1)}
			right := &parser.Schema{Type: tt.right, MinLength: new(1)}

			for _, mode := range []EquivalenceMode{EquivalenceModeShallow, EquivalenceModeDeep} {
				forward := CompareSchemas(left, right, mode)
				backward := CompareSchemas(right, left, mode)
				assert.Equal(t, tt.equal, forward.Equivalent, "%s, left against right", mode)
				assert.Equal(t, tt.equal, backward.Equivalent, "%s, right against left", mode)
				if !tt.equal {
					require.Len(t, forward.Differences, 1)
					assert.Equal(t, "type", forward.Differences[0].Path)
					assert.Equal(t, "type mismatch", forward.Differences[0].Description)
				}
			}

			if tt.equal {
				// The deduplication pass asks the comparison only about schemas
				// whose hashes match, so two spellings it calls equal must hash alike.
				assert.Equal(t, hasher.Hash(left), hasher.Hash(right), "equal schemas hash alike")
			}
		})
	}
}

// TestJoinDeduplicatesASchemaWhoseTypeIsSpelledBothWays is the join the two
// spellings refused: the deduplicate strategy takes the schema as one.
func TestJoinDeduplicatesASchemaWhoseTypeIsSpelledBothWays(t *testing.T) {
	parse := func(typ string) parser.ParseResult {
		result, err := parser.New().ParseBytes([]byte(`
openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Name:
      type: ` + typ + `
      minLength: 1
`))
		require.NoError(t, err)
		require.Empty(t, result.Errors)
		return *result
	}

	config := DefaultConfig()
	config.SchemaStrategy = StrategyDeduplicateEquivalent
	config.EquivalenceMode = "deep"

	for _, order := range [][2]string{{"string", "[string]"}, {"[string]", "string"}} {
		joined, err := New(config).JoinParsed([]parser.ParseResult{parse(order[0]), parse(order[1])})
		require.NoError(t, err, "%s then %s", order[0], order[1])

		doc, ok := joined.Document.(*parser.OAS3Document)
		require.True(t, ok)
		require.Len(t, doc.Components.Schemas, 1)
		assert.Equal(t, parse(order[0]).Document.(*parser.OAS3Document).Components.Schemas["Name"].Type,
			doc.Components.Schemas["Name"].Type, "the first document's spelling is kept")
	}
}
