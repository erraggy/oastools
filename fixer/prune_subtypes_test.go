package fixer

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// prunedSchemas prunes a document that refers to the schema Pet alone, and returns the
// schemas removed. schemas is written for OAS 3.x with REF before each name.
func prunedSchemas(t *testing.T, version, schemas string) []string {
	t.Helper()
	ref := "#/components/schemas/"
	doc := `
openapi: ` + version + `
info: {title: Pets, version: "1"}
paths:
  /pets:
    get:
      responses:
        "200":
          description: ok
          content: {application/json: {schema: {$ref: "REFPet"}}}
components:
  schemas:
`
	if version == "2.0" {
		ref = "#/definitions/"
		doc = `
swagger: "2.0"
info: {title: Pets, version: "1"}
paths:
  /pets:
    get:
      responses:
        "200": {description: ok, schema: {$ref: "REFPet"}}
definitions:
`
		schemas = strings.ReplaceAll(schemas, "{propertyName: petType}", "petType")
	}
	for line := range strings.Lines(strings.TrimSpace(schemas)) {
		doc += "    " + strings.TrimSpace(line) + "\n"
	}
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(strings.ReplaceAll(doc, "REF", ref))))
	require.NoError(t, err)
	require.Empty(t, parsed.Errors)
	result, err := FixWithOptions(WithParsed(*parsed), WithEnabledFixes(FixTypePrunedUnusedSchema))
	require.NoError(t, err)
	pruned := make([]string, 0, len(result.Fixes))
	for _, fix := range result.Fixes {
		pruned = append(pruned, fix.Path[strings.LastIndexByte(fix.Path, '.')+1:])
	}
	return pruned
}

// A discriminator selects a schema that inherits from its own by name, so nothing refers
// to it (#585).
func TestPruneKeepsSubtypesOfADiscriminator(t *testing.T) {
	const pet = `Pet: {type: object, required: [petType], properties: {petType: {type: string}}, discriminator: {propertyName: petType}}
`
	for _, tt := range []struct {
		name, schemas string
		want          []string
	}{
		{"children", pet + `Cat: {allOf: [{$ref: "REFPet"}, {type: object}]}
			Dog: {allOf: [{type: object}, {$ref: "REFPet"}]}
			Unused: {type: object}`, []string{"Unused"}},
		{"a child of a child", pet + `Cat: {allOf: [{$ref: "REFPet"}]}
			Lion: {allOf: [{$ref: "REFCat"}]}
			Cub: {allOf: [{$ref: "REFLion"}]}`, nil},
		{"what a child refers to", pet + `Cat: {allOf: [{$ref: "REFPet"}, {properties: {claw: {$ref: "REFClaw"}}}]}
			Claw: {type: object}
			Hoof: {type: object}`, []string{"Hoof"}},
		{"an allOf inside an allOf", pet + `Cat: {allOf: [{allOf: [{$ref: "REFPet"}]}]}`, nil},
		{"a discriminator in an allOf", `Pet: {allOf: [{type: object, required: [petType], properties: {petType: {type: string}}, discriminator: {propertyName: petType}}]}
			Cat: {allOf: [{$ref: "REFPet"}]}`, nil},
		{"a parent the document reaches through a child", `Pet: {type: object, properties: {owner: {$ref: "REFPerson"}}}
			Base: {type: object, required: [petType], properties: {petType: {type: string}}, discriminator: {propertyName: petType}}
			Person: {allOf: [{$ref: "REFBase"}]}
			Company: {allOf: [{$ref: "REFBase"}]}
			Startup: {allOf: [{$ref: "REFCompany"}]}`, nil},
		{"schemas that inherit from each other", pet + `Cat: {allOf: [{$ref: "REFPet"}, {$ref: "REFDog"}]}
			Dog: {allOf: [{$ref: "REFCat"}]}`, nil},

		// Nothing selects these.
		{"no discriminator", `Pet: {type: object}
			Cat: {allOf: [{$ref: "REFPet"}]}`, []string{"Cat"}},
		{"a discriminator nothing reaches", `Pet: {type: object}
			Base: {type: object, required: [petType], properties: {petType: {type: string}}, discriminator: {propertyName: petType}}
			Cat: {allOf: [{$ref: "REFBase"}]}`, []string{"Base", "Cat"}},
		{"a property of that type", pet + `House: {type: object, properties: {pet: {$ref: "REFPet"}}}`, []string{"House"}},
	} {
		for _, version := range []string{"2.0", "3.0.3", "3.1.0"} {
			assert.ElementsMatch(t, tt.want, prunedSchemas(t, version, tt.schemas), "%s at %s", tt.name, version)
		}
	}
}

// Each schema is walked once however long the line of descent is.
func TestPruneKeepsALongLineOfSubtypes(t *testing.T) {
	var schemas strings.Builder
	schemas.WriteString("Pet: {type: object, required: [petType], properties: {petType: {type: string}}, discriminator: {propertyName: petType}}\n")
	parent := "Pet"
	for i := range 2000 {
		name := fmt.Sprintf("S%d", i)
		fmt.Fprintf(&schemas, "%s: {allOf: [{$ref: \"REF%s\"}]}\n", name, parent)
		parent = name
	}
	assert.Empty(t, prunedSchemas(t, "3.0.3", schemas.String()))
}

// A schema-or-bool field of a document built in Go may hold a raw map. What one in a kept
// subtype refers to is kept under every keyword, and a map that holds itself is read once.
func TestPruneReadsTheRawMapsOfASubtype(t *testing.T) {
	ref := func(name string) map[string]any {
		return map[string]any{"$ref": "#/components/schemas/" + name}
	}
	loop := map[string]any{"not": ref("InLoop")}
	loop["items"] = loop
	raw := map[string]any{"discriminator": map[string]any{
		"mapping":        map[string]any{"mapped": "Mapped"},
		"defaultMapping": "#/components/schemas/Default",
	}}
	schemas := map[string]*parser.Schema{
		"Pet":     {Type: "object", Discriminator: &parser.Discriminator{PropertyName: "petType"}},
		"Cat":     {AllOf: []*parser.Schema{{Ref: "#/components/schemas/Pet"}}, AdditionalProperties: raw, Items: loop},
		"InLoop":  {Type: "string"},
		"Mapped":  {Type: "object"},
		"Default": {Type: "object"},
		"Unused":  {Type: "object"},
	}
	add := func(key string, value func(name string) any) {
		name := "In_" + strings.TrimPrefix(key, "$")
		schemas[name] = &parser.Schema{Type: "string"}
		raw[key] = value(name)
	}
	for _, key := range []string{
		"items", "additionalProperties", "additionalItems", "unevaluatedProperties", "unevaluatedItems",
		"contentSchema", "not", "if", "then", "else", "contains", "propertyNames",
	} {
		add(key, func(name string) any { return ref(name) })
	}
	for _, key := range []string{"allOf", "anyOf", "oneOf", "prefixItems"} {
		add(key, func(name string) any { return []any{true, ref(name)} })
	}
	for _, key := range []string{"properties", "patternProperties", "dependentSchemas", "$defs"} {
		add(key, func(name string) any { return map[string]any{"x": ref(name)} })
	}
	doc := &parser.OAS3Document{
		OpenAPI:    "3.2.0",
		OASVersion: parser.OASVersion320,
		Info:       &parser.Info{Title: "Pets", Version: "1"},
		Paths: parser.Paths{"/pets": {Get: &parser.Operation{Responses: &parser.Responses{Codes: map[string]*parser.Response{
			"200": {Description: "ok", Content: map[string]*parser.MediaType{
				"application/json": {Schema: &parser.Schema{Ref: "#/components/schemas/Pet"}},
			}},
		}}}}},
		Components: &parser.Components{Schemas: schemas},
	}
	result, err := FixWithOptions(
		WithParsed(parser.ParseResult{Document: doc, Version: "3.2.0", OASVersion: parser.OASVersion320}),
		WithEnabledFixes(FixTypePrunedUnusedSchema),
		WithMutableInput(true),
	)
	require.NoError(t, err)
	require.Len(t, result.Fixes, 1)
	assert.Equal(t, "components.schemas.Unused", result.Fixes[0].Path)
}
