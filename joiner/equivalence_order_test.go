package joiner

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// differencePaths returns the path of each difference, in the order listed.
func differencePaths(result EquivalenceResult) []string {
	paths := make([]string, 0, len(result.Differences))
	for _, d := range result.Differences {
		paths = append(paths, d.Path)
	}
	return paths
}

// TestCompareSchemasListsMapEntriesInKeyOrder covers each schema map the deep
// comparison walks (#861): with several entries differing, the differences
// came in the order the map was ranged in, which varies from call to call.
func TestCompareSchemasListsMapEntriesInKeyOrder(t *testing.T) {
	names := []string{"f", "b", "e", "a", "d", "c"}
	entries := func(typ string) map[string]*parser.Schema {
		m := make(map[string]*parser.Schema, len(names))
		for _, name := range names {
			m[name] = &parser.Schema{Type: typ}
		}
		return m
	}
	inKeyOrder := func(field string) []string {
		return []string{
			field + ".a.type", field + ".b.type", field + ".c.type",
			field + ".d.type", field + ".e.type", field + ".f.type",
		}
	}

	tests := []struct {
		name  string
		build func(typ string) *parser.Schema
		want  []string
	}{
		{
			name: "properties",
			build: func(typ string) *parser.Schema {
				return &parser.Schema{Type: "object", Properties: entries(typ)}
			},
			want: inKeyOrder("properties"),
		},
		{
			name: "patternProperties",
			build: func(typ string) *parser.Schema {
				return &parser.Schema{Type: "object", PatternProperties: entries(typ)}
			},
			want: inKeyOrder("patternProperties"),
		},
		{
			name: "dependentSchemas",
			build: func(typ string) *parser.Schema {
				return &parser.Schema{Type: "object", DependentSchemas: entries(typ)}
			},
			want: inKeyOrder("dependentSchemas"),
		},
		{
			name: "$defs",
			build: func(typ string) *parser.Schema {
				return &parser.Schema{Type: "object", Defs: entries(typ)}
			},
			want: inKeyOrder("$defs"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			left, right := tt.build("string"), tt.build("integer")
			first := CompareSchemas(left, right, EquivalenceModeDeep)
			require.False(t, first.Equivalent)
			for range 200 {
				result := CompareSchemas(left, right, EquivalenceModeDeep)
				require.Equal(t, tt.want, differencePaths(result))
				require.Equal(t, first.String(), result.String())
				for _, d := range result.Differences {
					require.Equal(t, "string", d.LeftValue, d.Path)
					require.Equal(t, "integer", d.RightValue, d.Path)
				}
			}
		})
	}
}

// TestCompareSchemasOrdersTwoEntries covers the smallest map that has an order:
// one entry is walked without sorting, and two must not be.
func TestCompareSchemasOrdersTwoEntries(t *testing.T) {
	build := func(typ string) *parser.Schema {
		return &parser.Schema{Type: "object", Properties: map[string]*parser.Schema{
			"b": {Type: typ},
			"a": {Type: typ},
		}}
	}
	left, right := build("string"), build("integer")

	for range 200 {
		result := CompareSchemas(left, right, EquivalenceModeDeep)
		require.Equal(t, []string{"properties.a.type", "properties.b.type"}, differencePaths(result))
	}

	one := func(typ string) *parser.Schema {
		return &parser.Schema{Type: "object", Properties: map[string]*parser.Schema{"only": {Type: typ}}}
	}
	result := CompareSchemas(one("string"), one("integer"), EquivalenceModeDeep)
	assert.Equal(t, []string{"properties.only.type"}, differencePaths(result))
}

// TestCompareSchemasReportsASharedSchemaAtItsFirstKey covers one schema value
// reached under two keys. The comparison visits a pair of schemas once, so the
// difference inside it was reported under whichever key the map gave first.
func TestCompareSchemasReportsASharedSchemaAtItsFirstKey(t *testing.T) {
	build := func(typ string) *parser.Schema {
		shared := &parser.Schema{Type: typ}
		return &parser.Schema{Type: "object", Properties: map[string]*parser.Schema{
			"f": shared, "b": shared, "e": shared, "a": shared, "d": shared, "c": shared,
		}}
	}
	left, right := build("string"), build("integer")

	for range 200 {
		result := CompareSchemas(left, right, EquivalenceModeDeep)
		assert.False(t, result.Equivalent)
		require.Equal(t, []string{"properties.a.type"}, differencePaths(result))
	}
}
