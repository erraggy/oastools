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

// TestAStubTakesNoPointerFromTheSchemaItLeadsInto runs the three passes that
// read a $ref over a document that refers to a property of a schema, and, as
// one escaped name, to a schema that is missing. The stub for the second is
// called what the first says after its prefix.
func TestAStubTakesNoPointerFromTheSchemaItLeadsInto(t *testing.T) {
	spec := `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {$ref: "#/components/schemas/User/properties/data"}
        "201":
          description: ok
          content:
            application/json:
              schema: {$ref: "#/components/schemas/User~1properties~1data"}
components:
  schemas:
    User:
      type: object
      properties:
        data: {type: string}
`
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	require.NoError(t, err)
	result, err := FixWithOptions(WithParsed(*parsed),
		WithEnabledFixes(FixTypeStubMissingRef, FixTypeRenamedGenericSchema, FixTypePrunedUnusedSchema))
	require.NoError(t, err)

	doc, ok := result.Document.(*parser.OAS3Document)
	require.True(t, ok)
	responses := doc.Paths["/a"].Get.Responses.Codes
	assert.Equal(t, "#/components/schemas/User/properties/data", responses["200"].Content["application/json"].Schema.Ref)
	assert.Equal(t, "#/components/schemas/User.properties.data", responses["201"].Content["application/json"].Schema.Ref)
	assert.Contains(t, doc.Components.Schemas, "User")
	assert.Contains(t, doc.Components.Schemas, "User.properties.data")

	// The first still leads to the property it led to, and the second to the stub.
	property, found := resolvedRef(t, doc, responses["200"].Content["application/json"].Schema.Ref)
	require.True(t, found)
	assert.Equal(t, "string", property["type"])
	stub, found := resolvedRef(t, doc, responses["201"].Content["application/json"].Schema.Ref)
	require.True(t, found)
	assert.Empty(t, stub)
}

// TestAnUnescapedNameIsReadAsOneWhereNothingElseLeads holds a reference that
// leads nowhere as a pointer to being taken as one name, which is how a
// generator writes a name that holds a "/".
func TestAnUnescapedNameIsReadAsOneWhereNothingElseLeads(t *testing.T) {
	tests := []struct {
		name    string
		renames map[string]string
		kept    []string
		ref     string
		want    string // empty: the reference stands
	}{
		{
			name:    "a slash that is the name's own",
			renames: map[string]string{"pkg/store.Pet": "Renamed"},
			ref:     "#/definitions/pkg/store.Pet",
			want:    "#/definitions/Renamed",
		},
		{
			name:    "beside a schema the pointer leads nowhere in",
			renames: map[string]string{"pkg/store.Pet": "Renamed"},
			kept:    []string{"pkg"},
			ref:     "#/definitions/pkg/store.Pet",
			want:    "#/definitions/Renamed",
		},
		{
			name:    "beside a renamed schema the pointer leads nowhere in",
			renames: map[string]string{"A[/b": "Whole", "A[": "First"},
			ref:     "#/definitions/A[/b",
			want:    "#/definitions/Whole",
		},
		{
			name:    "a schema that keeps its name",
			renames: map[string]string{"A[": "First"},
			kept:    []string{"A[/b"},
			ref:     "#/definitions/A[/b",
		},
		{
			name:    "its escapes undone before it is taken as written",
			renames: map[string]string{"pkg/a/b[": "Slash", "pkg/a~1b[": "Literal"},
			ref:     "#/definitions/pkg/a~1b[",
			want:    "#/definitions/Slash",
		},
		{
			name:    "its escapes undone and a percent sign kept",
			renames: map[string]string{"pkg/%41/b[": "Renamed"},
			ref:     "#/definitions/pkg/%41~1b[",
			want:    "#/definitions/Renamed",
		},
		{
			name:    "a name written with a literal escape, which no pointer leads to",
			renames: map[string]string{"a~1b[": "Literal"},
			ref:     "#/definitions/a~1b[",
			want:    "#/definitions/Literal",
		},
		{
			name:    "as written before what another name decodes to",
			renames: map[string]string{"x/a~1b[": "Literal", "x/a%2Fb[": "Encoded"},
			ref:     "#/definitions/x/a~1b[",
			want:    "#/definitions/Literal",
		},
		{
			name:    "a name the reference decodes to comes before one that only decodes to what it spells",
			renames: map[string]string{"P%2541[": "Twice", "PA[": "Decoded"},
			ref:     "#/definitions/P%41[",
			want:    "#/definitions/Decoded",
		},
		{
			name:    "the same behind a slash that is the name's own",
			renames: map[string]string{"pkg/P%2541[": "Twice", "pkg/PA[": "Decoded"},
			ref:     "#/definitions/pkg/P%41[",
			want:    "#/definitions/Decoded",
		},
		{
			name:    "behind an encoded prefix decoded only",
			renames: map[string]string{"pkg/a%41/b[": "Literal", "pkg/aA/b[": "Decoded"},
			ref:     "#%2Fdefinitions%2Fpkg/a%41~1b[",
			want:    "#/definitions/Decoded",
		},
		{
			name:    "behind an encoded prefix a pointer that leads nowhere still follows the rename",
			renames: map[string]string{"A[": "Renamed"},
			ref:     "#%2Fdefinitions%2FA[%2Fproperties%2Fmissing",
			want:    "#/definitions/Renamed/properties/missing",
		},
		{
			name:    "a name with an escape is read as written before it is decoded",
			renames: map[string]string{"a/b%41[": "Literal", "a/bA[": "Decoded"},
			ref:     "#/definitions/a~1b%41[",
			want:    "#/definitions/Literal",
		},
		{
			name:    "a name the decoded reading finds comes before one called what the reference spells",
			renames: map[string]string{"a/A[": "Decoded", "a~1%41[": "Spelled"},
			ref:     "#/definitions/a~1%41[",
			want:    "#/definitions/Decoded",
		},
		{
			name:    "where nothing else is left, by what a schema's name decodes to",
			renames: map[string]string{"a%41[": "Literal"},
			ref:     "#%2Fdefinitions%2Fa%41[",
			want:    "#/definitions/Literal",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := &parser.OAS2Document{Definitions: map[string]*parser.Schema{}}
			for _, name := range tt.kept {
				doc.Definitions[name] = &parser.Schema{}
			}
			for _, newName := range tt.renames {
				doc.Definitions[newName] = &parser.Schema{}
			}
			renames := buildRefRenameMap(tt.renames, tt.kept, doc)
			// Twice: the second answer is the remembered one.
			for range 2 {
				got, ok := lookupRenamedRef(tt.ref, renames)
				assert.Equal(t, tt.want != "", ok)
				assert.Equal(t, tt.want, got)
			}
		})
	}
}

// TestAnEncodedPrefixIsStubbedUnderItsDecodedName holds the stub pass to
// reading a reference that percent-encodes its prefix only decoded, for a kind
// stubbed under any name and for one stubbed under a component name alone. An
// entry called what the reference spells is not the one it leads to.
func TestAnEncodedPrefixIsStubbedUnderItsDecodedName(t *testing.T) {
	spec := `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    post:
      requestBody: {$ref: "#%2Fcomponents%2FrequestBodies%2FRate%2DLimit"}
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {$ref: "#%2Fcomponents%2Fschemas%2FRate%2DLimit"}
components:
  requestBodies:
    Rate%2DLimit: {content: {"*/*": {}}}
  schemas:
    Rate%2DLimit: {type: string}
`
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	require.NoError(t, err)
	result, err := FixWithOptions(WithParsed(*parsed), WithEnabledFixes(FixTypeStubMissingRef))
	require.NoError(t, err)
	assert.Equal(t, 2, result.FixCount)

	post := result.Document.(*parser.OAS3Document).Paths["/a"].Post
	for _, ref := range []string{post.RequestBody.Ref, post.Responses.Codes["200"].Content["application/json"].Schema.Ref} {
		_, found := resolvedRef(t, result.Document, ref)
		assert.True(t, found, ref)
	}
}

// TestASchemaWithNoNameGivesNoDefaultMapping renames a schema called "" and
// holds a discriminator with no defaultMapping to having none afterwards.
func TestASchemaWithNoNameGivesNoDefaultMapping(t *testing.T) {
	spec := `openapi: 3.2.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    "": {type: string}
    Pet: {type: object, oneOf: [{type: object}], discriminator: {propertyName: kind}}
`
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	require.NoError(t, err)
	result, err := FixWithOptions(WithParsed(*parsed), WithEnabledFixes(FixTypeRenamedGenericSchema))
	require.NoError(t, err)
	require.Equal(t, 1, result.FixCount)
	assert.Empty(t, schemaNames(t, result.Document)["Pet"].Discriminator.DefaultMapping)
}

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
      discriminator: {propertyName: kind, mapping: {a: "x%41"}, defaultMapping: "y%41"}
    xA: {type: object}
    yA: {type: object}
    "x%2541": {type: object}
    Unused: {type: object}
`
	for _, fixes := range [][]FixType{
		{FixTypePrunedUnusedSchema},
		{FixTypeRenamedGenericSchema, FixTypePrunedUnusedSchema},
	} {
		parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
		require.NoError(t, err)
		result, err := FixWithOptions(WithParsed(*parsed), WithEnabledFixes(fixes...))
		require.NoError(t, err)
		schemas := schemaNames(t, result.Document)
		assert.Contains(t, schemas, "xA", "%v", fixes)
		assert.Contains(t, schemas, "yA", "%v", fixes)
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
