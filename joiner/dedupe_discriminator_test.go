package joiner

import (
	"strings"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Cat and Dog have one shape, and the discriminator of Pet chooses between
// them by name. #897.
const discriminatedPets = `
openapi: %VERSION%
info: {title: pets, version: "1"}
paths: {}
components:
  schemas:
    Pet:
      type: object
      required: [kind]
      properties:
        kind: {type: string}
      discriminator:
        propertyName: kind%MAPPING%
    Cat:
      allOf:
        - $ref: '#/components/schemas/Pet'
        - type: object
          properties: {name: {type: string}}
    Dog:
      allOf:
        - $ref: '#/components/schemas/Pet'
        - type: object
          properties: {name: {type: string}}
    Left: {type: object, properties: {size: {type: integer}}}
    Right: {type: object, properties: {size: {type: integer}}}
`

func TestJoiner_SemanticDeduplication_KeepsNamesADiscriminatorChooses(t *testing.T) {
	for _, version := range []string{"3.0.3", "3.1.0"} {
		for name, mapping := range map[string]map[string]string{
			"implicit": nil,
			"references": {
				"cat": "#/components/schemas/Cat",
				"dog": "#/components/schemas/Dog",
			},
			"bare names": {"cat": "Cat", "dog": "Dog"},
		} {
			t.Run(version+" "+name, func(t *testing.T) {
				written := ""
				if mapping != nil {
					written = "\n        mapping: {cat: '" + mapping["cat"] + "', dog: '" + mapping["dog"] + "'}"
				}
				doc := strings.NewReplacer("%VERSION%", version, "%MAPPING%", written).Replace(discriminatedPets)
				parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(doc)))
				require.NoError(t, err)

				res := joinDeduplicated(t, parsed.OASVersion, *parsed)

				// Left and Right are named by nothing, so one of them still goes.
				assert.Equal(t, []string{"Cat", "Dog", "Left", "Pet"}, sortedSchemaNames(t, res.Document))
				pet := res.Document.(*parser.OAS3Document).Components.Schemas["Pet"]
				assert.Equal(t, mapping, pet.Discriminator.Mapping)
			})
		}
	}
}
