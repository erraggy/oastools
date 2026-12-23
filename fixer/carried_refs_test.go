package fixer

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// carriedRefsSpec names each schema but Unused from the value of an extension
// that carries an OAS 3.2 field and from nowhere else.
const carriedRefsSpec = `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          content:
            multipart/mixed:
              schema:
                type: object
                discriminator: {propertyName: kind, x-default-mapping: 'SUFFIXFallback'}
              x-item-schema: {type: object, properties: {p: {$ref: '#/components/schemas/SUFFIXItem'}}}
              x-item-encoding:
                headers:
                  X-H: {schema: {$ref: '#/components/schemas/SUFFIXHead'}}
              x-prefix-encoding:
                - x-encoding:
                    n:
                      headers:
                        X-H: {schema: {$ref: '#/components/schemas/SUFFIXDeep'}}
components:
  schemas:
    SUFFIXFallback: {type: object, properties: {a: {type: string}}}
    SUFFIXItem: {type: object, properties: {b: {type: string}}}
    SUFFIXHead: {type: string}
    SUFFIXDeep: {type: integer}
    Unused: {type: boolean}
`

func TestPruneKeepsWhatACarriedFieldNames(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(strings.ReplaceAll(carriedRefsSpec, "SUFFIX", ""))))
	require.NoError(t, err)
	result, err := FixWithOptions(WithParsed(*parsed), WithEnabledFixes(FixTypePrunedUnusedSchema))
	require.NoError(t, err)
	doc := result.Document.(*parser.OAS3Document)
	assert.ElementsMatch(t, []string{"Fallback", "Item", "Head", "Deep"}, slices.Collect(maps.Keys(doc.Components.Schemas)))
}

// A schema that a pruned walk reaches through another schema is kept too.
func TestPruneFollowsACarriedDefaultMappingBetweenSchemas(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json: {schema: {$ref: '#/components/schemas/Pet'}}
components:
  schemas:
    Pet:
      type: object
      discriminator: {propertyName: kind, x-default-mapping: '#/components/schemas/Cat'}
    Cat: {type: object}
    Unused: {type: boolean}
`)))
	require.NoError(t, err)
	result, err := FixWithOptions(WithParsed(*parsed), WithEnabledFixes(FixTypePrunedUnusedSchema))
	require.NoError(t, err)
	doc := result.Document.(*parser.OAS3Document)
	assert.ElementsMatch(t, []string{"Pet", "Cat"}, slices.Collect(maps.Keys(doc.Components.Schemas)))
}

func TestRenameFollowsWhatACarriedFieldNames(t *testing.T) {
	spec := strings.ReplaceAll(carriedRefsSpec, "'#/components/schemas/SUFFIX", "'#/components/schemas/Of%5BInt%5D")
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(strings.ReplaceAll(spec, "SUFFIX", "Of[Int]"))))
	require.NoError(t, err)
	result, err := FixWithOptions(WithParsed(*parsed), WithEnabledFixes(FixTypeRenamedGenericSchema))
	require.NoError(t, err)
	doc := result.Document.(*parser.OAS3Document)
	mt := doc.Paths["/a"].Get.Responses.Codes["200"].Content["multipart/mixed"]
	named := fmt.Sprint(mt.Extra, mt.Schema.Discriminator.Extra)
	for name := range doc.Components.Schemas {
		assert.NotContains(t, name, "[")
		if name != "Unused" {
			assert.Contains(t, named, name)
		}
	}
	assert.NotContains(t, named, "%5B")
	assert.NotContains(t, named, "Of[Int]")
}

// A rename changes the references that name the renamed schema and leaves the
// rest of a carried value as it was written.
func TestRenameLeavesTheRestOfACarriedValue(t *testing.T) {
	const spec = `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {$ref: '#/components/schemas/A%5Bb%5D'}
              x-item-schema: {type: string, nullable: true, default: null, example: null, enum: [a, null], x-n: null, minLength: 1.0, properties: {}, required: []}
              x-item-encoding: {contentType: a/b, headers: {}, explode: false, allowReserved: false, style: "", title: 5}
            text/plain:
              x-item-schema: {default: null, maxLength: 9007199254740993, properties: {}, discriminator: {propertyName: k, mapping: {a: 'A[b]', c: 'A%5Bb%5D'}}, not: {$ref: '#/components/schemas/A%5Bb%5D', x-n: {a: [null]}}}
components:
  schemas:
    "A[b]": {type: string}
`
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	require.NoError(t, err)
	source := parsed.Document.(*parser.OAS3Document).DeepCopy()
	result, err := FixWithOptions(WithParsed(*parsed), WithEnabledFixes(FixTypeRenamedGenericSchema))
	require.NoError(t, err)
	fixed := result.Document.(*parser.OAS3Document)
	content := func(doc *parser.OAS3Document, name string) map[string]any {
		return doc.Paths["/a"].Get.Responses.Codes["200"].Content[name].Extra
	}
	assert.Equal(t, content(source, "application/json"), content(fixed, "application/json"))
	renamed := slices.Collect(maps.Keys(fixed.Components.Schemas))[0]
	want := content(source, "text/plain")
	want["x-item-schema"].(map[string]any)["not"].(map[string]any)["$ref"] = "#/components/schemas/" + renamed
	want["x-item-schema"].(map[string]any)["discriminator"].(map[string]any)["mapping"] = map[string]any{"a": renamed, "c": renamed}
	assert.Equal(t, want, content(fixed, "text/plain"))
}

func TestFixOfNestedCarriersIsLinear(t *testing.T) {
	document := func(depth int) *parser.ParseResult {
		spec := `{"openapi":"3.1.0","info":{"title":"t","version":"1"},"paths":{"/a":{"post":{"requestBody":{"content":{"multipart/mixed":` +
			strings.Repeat(`{"x-item-encoding":{"headers":{"X":{"content":{"a/b":`, depth) +
			`{"x-item-schema":{"$ref":"#/components/schemas/A[b]"}}` + strings.Repeat(`}}}}}`, depth) +
			`}},"responses":{"200":{"description":"k"}}}}},"components":{"schemas":{"A[b]":{"type":"string"}}}}`
		parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
		require.NoError(t, err)
		return parsed
	}
	allocs := func(depth int) float64 {
		parsed := document(depth)
		return testing.AllocsPerRun(2, func() {
			if _, err := FixWithOptions(WithParsed(*parsed), WithEnabledFixes(FixTypeRenamedGenericSchema, FixTypePrunedUnusedSchema)); err != nil {
				panic(err)
			}
		})
	}
	assert.Less(t, allocs(400), 2.5*allocs(200))
}

// A reference inside a carried value is collected as it is from the field, at the
// path of the extension.
func TestCollectorReadsCarriedValues(t *testing.T) {
	const spec = `
openapi: VERSION
info: {title: t, version: "1"}
paths:
  /a:
    post:
      requestBody:
        content:
          a/b:
            ITEM-SCHEMA:
              properties: {p: {$ref: '#/components/schemas/A'}}
              discriminator: {propertyName: k, mapping: {x: '#/components/schemas/B'}}
            ITEM-ENCODING:
              headers:
                H: {$ref: '#/components/headers/H'}
                I: {schema: {type: string}, examples: {e: {$ref: '#/components/examples/E'}}}
`
	collect := func(replacements ...string) *RefCollector {
		parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(strings.NewReplacer(replacements...).Replace(spec))))
		require.NoError(t, err)
		collector := NewRefCollector()
		collector.CollectOAS3(parsed.Document.(*parser.OAS3Document))
		return collector
	}
	field := collect("VERSION", "3.2.0", "ITEM-SCHEMA", "itemSchema", "ITEM-ENCODING", "itemEncoding")
	carried := collect("VERSION", "3.1.0", "ITEM-SCHEMA", "x-item-schema", "ITEM-ENCODING", "x-item-encoding")
	assert.Len(t, field.Refs, 4)
	assert.Equal(t, field.RefsByType, carried.RefsByType)
	toExtension := strings.NewReplacer("itemSchema", "x-item-schema", "itemEncoding", "x-item-encoding")
	for ref, paths := range field.Refs {
		for i := range paths {
			paths[i] = toExtension.Replace(paths[i])
		}
		assert.Equal(t, paths, carried.Refs[ref])
	}
}

// An extension is its author's, so a reference in one that names nothing brings no
// stub, and one in a field does, whatever an extension names too.
func TestStubLeavesWhatOnlyACarriedValueNames(t *testing.T) {
	const spec = `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          content:
            multipart/mixed:
              schema:
                type: object
                properties: {p: {$ref: '#/components/schemas/Both'}}
                discriminator: {propertyName: kind, x-default-mapping: '#/components/schemas/GoneDefault'}
              x-item-schema: {type: object, properties: {p: {$ref: '#/components/schemas/Gone'}, q: {$ref: '#/components/schemas/Both'}}}
              encoding: {e: {x-encoding: {n: {headers: {X-H: {schema: {$ref: '#/components/schemas/GoneDeep'}}}}}}}
`
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	require.NoError(t, err)
	result, err := FixWithOptions(WithParsed(*parsed), WithEnabledFixes(FixTypeStubMissingRef))
	require.NoError(t, err)
	doc := result.Document.(*parser.OAS3Document)
	assert.Equal(t, []string{"Both"}, slices.Collect(maps.Keys(doc.Components.Schemas)))
}
