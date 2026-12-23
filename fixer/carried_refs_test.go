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
