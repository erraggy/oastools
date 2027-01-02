package fixer

import (
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/parser"
)

// TestABareMappingValueKeepsTheSchemaItDecodesTo holds the prune to keeping
// the schema a bare mapping value decodes to, which is the one a rename takes
// the value to name where no schema is called what it spells.
func TestABareMappingValueKeepsTheSchemaItDecodesTo(t *testing.T) {
	spec := `openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {$ref: "#/components/schemas/Holder"}
components:
  schemas:
    Holder:
      type: object
      discriminator: {propertyName: kind, mapping: {a: "x%41", b: "z~1A"}, defaultMapping: "y%41"}
    xA: {type: object}
    yA: {type: object}
    "z/A": {type: object}
    "x%2541": {type: object}
    Unused: {type: object}
`
	for slashed, fixes := range map[string][]FixType{
		"z/A": {FixTypePrunedUnusedSchema},
		"z.A": {FixTypeRenamedGenericSchema, FixTypePrunedUnusedSchema},
	} {
		parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
		require.NoError(t, err)
		result, err := FixWithOptions(WithParsed(*parsed), WithEnabledFixes(fixes...))
		require.NoError(t, err)
		schemas := schemaNames(t, result.Document)
		assert.Contains(t, schemas, "xA", "%v", fixes)
		assert.Contains(t, schemas, "yA", "%v", fixes)
		assert.Contains(t, schemas, slashed, "%v", fixes)
		assert.Len(t, schemas, 4, "%v", fixes)
		assert.NotContains(t, schemas, "Unused", "%v", fixes)
		assert.Equal(t, "x%41", schemas["Holder"].Discriminator.Mapping["a"], "%v", fixes)
	}
}

// TestAMappingValueIsReadOnce holds the rename to working out a discriminator
// mapping value once, as it does a reference: an alias writes one long value at
// many places. Every use of a renamed one is given the same string.
func TestAMappingValueIsReadOnce(t *testing.T) {
	long := strings.Repeat("x", 1000)
	renames := buildRefRenameMap(map[string]string{long + "[": long}, nil, &parser.OAS2Document{})
	for value, want := range map[string]string{
		long + "%5B":                         long,
		"#/definitions/" + long + "%5B":      pathutil.RefPrefixDefinitions + long,
		"%41" + long:                         "",
		"#/definitions/" + long + "%5B/a%41": pathutil.RefPrefixDefinitions + long + "/aA",
	} {
		first, ok := lookupRenamedMappingValue(value, renames)
		assert.Equal(t, want != "", ok)
		assert.Equal(t, want, first)
		assert.Zero(t, testing.AllocsPerRun(10, func() { _, _ = lookupRenamedMappingValue(value, renames) }))
	}
}

// TestAnAliasedMappingValueIsReadOnce builds a document that writes one long
// bare mapping value at many places, as a YAML alias allows for a few bytes
// each, and holds the prune and rename passes to working it out once.
func TestAnAliasedMappingValueIsReadOnce(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a large document")
	}
	const (
		uses      = 2000
		valueSize = 100_000
	)
	var spec strings.Builder
	spec.WriteString("openapi: 3.1.0\ninfo: {title: t, version: \"1\"}\n")
	spec.WriteString("x-value: &value \"%41" + strings.Repeat("x", valueSize) + "\"\n")
	spec.WriteString("paths:\n  /a:\n    get:\n      responses:\n        \"200\":\n          description: ok\n")
	spec.WriteString("          content: {application/json: {schema: {$ref: \"#/components/schemas/Holder\"}}}\n")
	spec.WriteString("components:\n  schemas:\n    \"Page[User]\": {type: object}\n    Holder:\n      type: object\n")
	spec.WriteString("      discriminator:\n        propertyName: kind\n        mapping:\n")
	for i := range uses {
		fmt.Fprintf(&spec, "          m%d: *value\n", i)
	}
	for _, fix := range []FixType{FixTypePrunedUnusedSchema, FixTypeRenamedGenericSchema} {
		parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec.String())))
		require.NoError(t, err)

		f := New()
		f.EnabledFixes = []FixType{fix}
		f.MutableInput = true

		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		result, err := f.FixParsed(*parsed)
		runtime.ReadMemStats(&after)
		require.NoError(t, err)
		require.Equal(t, 1, result.FixCount, "%v", fix)
		// A string for each use would be uses times valueSize, 200 MB.
		assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(30*valueSize), "%v", fix)
	}
}

// TestABareMappingValueFollowsTheSchemaItNames holds the rename to one order of
// reading a bare value: the schema called what it spells, the one called what it
// decodes to, and only then one whose own name decodes to the same.
func TestABareMappingValueFollowsTheSchemaItNames(t *testing.T) {
	for _, tc := range []struct {
		name, value, want string
		schemas           []string
	}{
		{"spelled, and another decodes to it", "P%5B", "P_5B", []string{"P%5B", "P%255B", "P["}},
		{"decoded, kept, beside a name that decodes to the value", "P%41", "P%41", []string{"PA", "P%2541"}},
		{"decoded, renamed, beside a name that decodes to the value", "P%5B", "P", []string{"P[", "P%255B"}},
		{"only a name that decodes to the value", "P%41", "P_2541", []string{"P%2541"}},
		{"only a name that decodes to the same", "P%5B%41", "P_5BA", []string{"P%5BA"}},
		{"an escaped slash", "a~1b[", "a.b", []string{"a/b["}},
		{"an escaped tilde", "a~0b[", "a_b", []string{"a~b["}},
		{"none", "Q%41", "Q%41", []string{"P["}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := "openapi: 3.0.3\ninfo: {title: t, version: \"1\"}\npaths: {}\ncomponents:\n  schemas:\n" +
				"    Holder: {type: object, discriminator: {propertyName: kind, mapping: {a: \"" + tc.value + "\", b: \"" + tc.value + "\"}}}\n"
			for _, name := range tc.schemas {
				spec += "    \"" + name + "\": {type: object}\n"
			}
			parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
			require.NoError(t, err)
			result, err := FixWithOptions(WithParsed(*parsed), WithEnabledFixes(FixTypeRenamedGenericSchema))
			require.NoError(t, err)
			schemas := schemaNames(t, result.Document)
			assert.Equal(t, map[string]string{"a": tc.want, "b": tc.want}, schemas["Holder"].Discriminator.Mapping, "%v", schemas)
		})
	}
}
