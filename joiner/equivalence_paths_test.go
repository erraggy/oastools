package joiner

import (
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestCompareSchemasReportsEachDifferenceAtItsPath compares one pair of schemas
// per case and checks every difference's path and description. Each pair runs
// twice: as the root, and as the schema of property "p" under an otherwise equal
// object. A path segment pushed and not popped, or popped and not pushed, shows
// only in a difference recorded after it, so the nested run and the cases with
// several differences are what catch one.
//
// A want entry with an empty description checks the path alone.
//
// Every case holds either one difference or several whose order is the order the
// comparison reads the fields in, so no expectation depends on map order.
func TestCompareSchemasReportsEachDifferenceAtItsPath(t *testing.T) {
	type diff struct{ path, description string }

	str := func() *parser.Schema { return &parser.Schema{Type: "string"} }
	num := func() *parser.Schema { return &parser.Schema{Type: "integer"} }

	tests := []struct {
		name        string
		left, right *parser.Schema
		want        []diff
	}{
		// Documentation fields.
		{
			name:  "examples",
			left:  &parser.Schema{Type: "string", Examples: []any{"a"}},
			right: &parser.Schema{Type: "string", Examples: []any{"b"}},
			want:  []diff{{"examples", "examples mismatch"}},
		},
		{
			name:  "$comment",
			left:  &parser.Schema{Type: "string", Comment: "one"},
			right: &parser.Schema{Type: "string", Comment: "two"},
			want:  []diff{{"$comment", "$comment mismatch"}},
		},
		{
			name:  "externalDocs presence",
			left:  &parser.Schema{Type: "string", ExternalDocs: &parser.ExternalDocs{URL: "https://a.example"}},
			right: &parser.Schema{Type: "string"},
			want:  []diff{{"externalDocs", "externalDocs mismatch"}},
		},
		{
			name:  "externalDocs url",
			left:  &parser.Schema{Type: "string", ExternalDocs: &parser.ExternalDocs{URL: "https://a.example"}},
			right: &parser.Schema{Type: "string", ExternalDocs: &parser.ExternalDocs{URL: "https://b.example"}},
			want:  []diff{{"externalDocs", "externalDocs mismatch"}},
		},
		{
			name:  "externalDocs description",
			left:  &parser.Schema{Type: "string", ExternalDocs: &parser.ExternalDocs{URL: "u", Description: "a"}},
			right: &parser.Schema{Type: "string", ExternalDocs: &parser.ExternalDocs{URL: "u", Description: "b"}},
			want:  []diff{{"externalDocs", "externalDocs mismatch"}},
		},
		{
			name:  "externalDocs extension",
			left:  &parser.Schema{Type: "string", ExternalDocs: &parser.ExternalDocs{URL: "u", Extra: map[string]any{"x-a": 1}}},
			right: &parser.Schema{Type: "string", ExternalDocs: &parser.ExternalDocs{URL: "u", Extra: map[string]any{"x-a": 2}}},
			want:  []diff{{"externalDocs", "externalDocs mismatch"}},
		},
		{
			name:  "deprecated",
			left:  &parser.Schema{Type: "string", Deprecated: true},
			right: &parser.Schema{Type: "string"},
			want:  []diff{{"deprecated", "deprecated mismatch"}},
		},

		// type, in each of the shapes equalTypes reads.
		{
			name:  "type as string slices",
			left:  &parser.Schema{Type: []string{"string", "null"}},
			right: &parser.Schema{Type: []string{"string"}},
			want:  []diff{{"type", "type mismatch"}},
		},
		{
			name:  "type as any slices with different members",
			left:  &parser.Schema{Type: []any{"string", "null"}},
			right: &parser.Schema{Type: []any{"string", "integer"}},
			want:  []diff{{"type", "type mismatch"}},
		},

		// Value and constraint fields read by compareDeep.
		{
			name:  "const",
			left:  &parser.Schema{Const: "a"},
			right: &parser.Schema{Const: "b"},
			want:  []diff{{"const", "const value mismatch"}},
		},
		{
			name:  "minimum",
			left:  &parser.Schema{Type: "number", Minimum: new(1.0)},
			right: &parser.Schema{Type: "number", Minimum: new(2.0)},
			want:  []diff{{"minimum", "minimum constraint mismatch"}},
		},
		{
			name:  "minLength",
			left:  &parser.Schema{Type: "string", MinLength: new(1)},
			right: &parser.Schema{Type: "string"},
			want:  []diff{{"minLength", "minLength constraint mismatch"}},
		},
		{
			name:  "minItems",
			left:  &parser.Schema{Type: "array", MinItems: new(1)},
			right: &parser.Schema{Type: "array", MinItems: new(2)},
			want:  []diff{{"minItems", "minItems constraint mismatch"}},
		},
		{
			name:  "maxItems",
			left:  &parser.Schema{Type: "array", MaxItems: new(1)},
			right: &parser.Schema{Type: "array", MaxItems: new(2)},
			want:  []diff{{"maxItems", "maxItems constraint mismatch"}},
		},
		{
			name:  "uniqueItems",
			left:  &parser.Schema{Type: "array", UniqueItems: true},
			right: &parser.Schema{Type: "array"},
			want:  []diff{{"uniqueItems", "uniqueItems constraint mismatch"}},
		},
		{
			name:  "minProperties",
			left:  &parser.Schema{Type: "object", MinProperties: new(1)},
			right: &parser.Schema{Type: "object", MinProperties: new(2)},
			want:  []diff{{"minProperties", "minProperties constraint mismatch"}},
		},
		{
			name:  "maxProperties",
			left:  &parser.Schema{Type: "object", MaxProperties: new(1)},
			right: &parser.Schema{Type: "object", MaxProperties: new(2)},
			want:  []diff{{"maxProperties", "maxProperties constraint mismatch"}},
		},

		// not.
		{
			name:  "not presence",
			left:  &parser.Schema{Not: str()},
			right: &parser.Schema{},
			want:  []diff{{"not", "not schema presence mismatch"}},
		},
		{
			name:  "not schemas differ",
			left:  &parser.Schema{Not: str()},
			right: &parser.Schema{Not: num()},
			want:  []diff{{"not.type", "type mismatch"}},
		},

		// items, additionalProperties and additionalItems share compareSchemaOrBool.
		{
			name:  "items presence",
			left:  &parser.Schema{Type: "array", Items: str()},
			right: &parser.Schema{Type: "array"},
			want:  []diff{{"items", "items presence mismatch"}},
		},
		{
			name:  "items booleans differ",
			left:  &parser.Schema{Type: "array", Items: true},
			right: &parser.Schema{Type: "array", Items: false},
			want:  []diff{{"items", "items boolean value mismatch"}},
		},
		{
			name:  "items schema against boolean",
			left:  &parser.Schema{Type: "array", Items: str()},
			right: &parser.Schema{Type: "array", Items: true},
			want:  []diff{{"items", ""}},
		},
		{
			name:  "items schemas differ",
			left:  &parser.Schema{Type: "array", Items: str()},
			right: &parser.Schema{Type: "array", Items: num()},
			want:  []diff{{"items.type", "type mismatch"}},
		},
		{
			name:  "items schema against tuple",
			left:  &parser.Schema{Type: "array", Items: str()},
			right: &parser.Schema{Type: "array", Items: []*parser.Schema{str()}},
			want:  []diff{{"items", "items type mismatch"}},
		},
		{
			name:  "additionalProperties presence",
			left:  &parser.Schema{Type: "object", AdditionalProperties: str()},
			right: &parser.Schema{Type: "object"},
			want:  []diff{{"additionalProperties", "additionalProperties presence mismatch"}},
		},
		{
			name:  "additionalProperties booleans differ",
			left:  &parser.Schema{Type: "object", AdditionalProperties: true},
			right: &parser.Schema{Type: "object", AdditionalProperties: false},
			want:  []diff{{"additionalProperties", "additionalProperties boolean value mismatch"}},
		},
		{
			name:  "additionalProperties schemas differ",
			left:  &parser.Schema{Type: "object", AdditionalProperties: str()},
			right: &parser.Schema{Type: "object", AdditionalProperties: num()},
			want:  []diff{{"additionalProperties.type", "type mismatch"}},
		},
		{
			name:  "additionalProperties schema against tuple",
			left:  &parser.Schema{Type: "object", AdditionalProperties: str()},
			right: &parser.Schema{Type: "object", AdditionalProperties: []*parser.Schema{str()}},
			want:  []diff{{"additionalProperties", "additionalProperties type mismatch"}},
		},
		{
			name:  "additionalItems presence",
			left:  &parser.Schema{Type: "array", AdditionalItems: str()},
			right: &parser.Schema{Type: "array"},
			want:  []diff{{"additionalItems", "additionalItems presence mismatch"}},
		},
		{
			name:  "additionalItems booleans differ",
			left:  &parser.Schema{Type: "array", AdditionalItems: true},
			right: &parser.Schema{Type: "array", AdditionalItems: false},
			want:  []diff{{"additionalItems", "additionalItems boolean value mismatch"}},
		},
		{
			name:  "additionalItems schemas differ",
			left:  &parser.Schema{Type: "array", AdditionalItems: str()},
			right: &parser.Schema{Type: "array", AdditionalItems: num()},
			want:  []diff{{"additionalItems.type", "type mismatch"}},
		},
		{
			name:  "additionalItems schema against tuple",
			left:  &parser.Schema{Type: "array", AdditionalItems: str()},
			right: &parser.Schema{Type: "array", AdditionalItems: []*parser.Schema{str()}},
			want:  []diff{{"additionalItems", "additionalItems type mismatch"}},
		},

		// unevaluatedProperties and unevaluatedItems share comparePolymorphicSchemas.
		{
			name:  "unevaluatedProperties presence",
			left:  &parser.Schema{Type: "object", UnevaluatedProperties: str()},
			right: &parser.Schema{Type: "object"},
			want:  []diff{{"unevaluatedProperties", ""}},
		},
		{
			name:  "unevaluatedProperties booleans differ",
			left:  &parser.Schema{Type: "object", UnevaluatedProperties: true},
			right: &parser.Schema{Type: "object", UnevaluatedProperties: false},
			want:  []diff{{"unevaluatedProperties", ""}},
		},
		{
			name:  "unevaluatedProperties schemas differ",
			left:  &parser.Schema{Type: "object", UnevaluatedProperties: str()},
			right: &parser.Schema{Type: "object", UnevaluatedProperties: num()},
			want:  []diff{{"unevaluatedProperties.type", ""}},
		},
		{
			name:  "unevaluatedItems presence",
			left:  &parser.Schema{Type: "array", UnevaluatedItems: str()},
			right: &parser.Schema{Type: "array"},
			want:  []diff{{"unevaluatedItems", ""}},
		},
		{
			name:  "unevaluatedItems booleans differ",
			left:  &parser.Schema{Type: "array", UnevaluatedItems: true},
			right: &parser.Schema{Type: "array", UnevaluatedItems: false},
			want:  []diff{{"unevaluatedItems", ""}},
		},
		{
			name:  "unevaluatedItems schemas differ",
			left:  &parser.Schema{Type: "array", UnevaluatedItems: str()},
			right: &parser.Schema{Type: "array", UnevaluatedItems: num()},
			want:  []diff{{"unevaluatedItems.type", ""}},
		},

		// Schema identity and dialect.
		{
			name:  "$ref",
			left:  &parser.Schema{Ref: "#/components/schemas/A"},
			right: &parser.Schema{Ref: "#/components/schemas/B"},
			want:  []diff{{"$ref", "$ref target mismatch"}},
		},
		{
			name:  "$schema",
			left:  &parser.Schema{Schema: "https://json-schema.org/draft/2020-12/schema"},
			right: &parser.Schema{Schema: "http://json-schema.org/draft-07/schema#"},
			want:  []diff{{"$schema", "$schema mismatch"}},
		},
		{
			name:  "$id",
			left:  &parser.Schema{ID: "https://a.example/s"},
			right: &parser.Schema{ID: "https://b.example/s"},
			want:  []diff{{"$id", "$id mismatch"}},
		},
		{
			name:  "$anchor",
			left:  &parser.Schema{Anchor: "a"},
			right: &parser.Schema{Anchor: "b"},
			want:  []diff{{"$anchor", "$anchor mismatch"}},
		},
		{
			name:  "$dynamicRef",
			left:  &parser.Schema{DynamicRef: "#a"},
			right: &parser.Schema{DynamicRef: "#b"},
			want:  []diff{{"$dynamicRef", "$dynamicRef mismatch"}},
		},
		{
			name:  "$dynamicAnchor",
			left:  &parser.Schema{DynamicAnchor: "a"},
			right: &parser.Schema{DynamicAnchor: "b"},
			want:  []diff{{"$dynamicAnchor", "$dynamicAnchor mismatch"}},
		},
		{
			name:  "$vocabulary",
			left:  &parser.Schema{Vocabulary: map[string]bool{"https://a.example/v": true}},
			right: &parser.Schema{Vocabulary: map[string]bool{"https://a.example/v": false}},
			want:  []diff{{"$vocabulary", "$vocabulary mismatch"}},
		},

		// Value and serialization semantics.
		{
			name:  "default",
			left:  &parser.Schema{Type: "string", Default: "a"},
			right: &parser.Schema{Type: "string", Default: "b"},
			want:  []diff{{"default", "default mismatch"}},
		},
		{
			name:  "collectionFormat",
			left:  &parser.Schema{Type: "array", CollectionFormat: "csv"},
			right: &parser.Schema{Type: "array", CollectionFormat: "pipes"},
			want:  []diff{{"collectionFormat", "collectionFormat mismatch"}},
		},
		{
			name:  "nullable",
			left:  &parser.Schema{Type: "string", Nullable: true},
			right: &parser.Schema{Type: "string"},
			want:  []diff{{"nullable", "nullable mismatch"}},
		},
		{
			name:  "readOnly",
			left:  &parser.Schema{Type: "string", ReadOnly: true},
			right: &parser.Schema{Type: "string"},
			want:  []diff{{"readOnly", "readOnly mismatch"}},
		},
		{
			name:  "writeOnly",
			left:  &parser.Schema{Type: "string", WriteOnly: true},
			right: &parser.Schema{Type: "string"},
			want:  []diff{{"writeOnly", "writeOnly mismatch"}},
		},
		{
			name:  "extensions",
			left:  &parser.Schema{Type: "string", Extra: map[string]any{"x-nullable": true}},
			right: &parser.Schema{Type: "string"},
			want:  []diff{{"extensions", "extensions mismatch"}},
		},

		// Numeric and array constraints.
		{
			name:  "multipleOf",
			left:  &parser.Schema{Type: "number", MultipleOf: new(2.0)},
			right: &parser.Schema{Type: "number", MultipleOf: new(3.0)},
			want:  []diff{{"multipleOf", "multipleOf constraint mismatch"}},
		},
		{
			name:  "exclusiveMaximum",
			left:  &parser.Schema{Type: "number", ExclusiveMaximum: true},
			right: &parser.Schema{Type: "number", ExclusiveMaximum: false},
			want:  []diff{{"exclusiveMaximum", "exclusiveMaximum constraint mismatch"}},
		},
		{
			name:  "exclusiveMinimum",
			left:  &parser.Schema{Type: "number", ExclusiveMinimum: 1.0},
			right: &parser.Schema{Type: "number", ExclusiveMinimum: 2.0},
			want:  []diff{{"exclusiveMinimum", "exclusiveMinimum constraint mismatch"}},
		},
		{
			name:  "maxContains",
			left:  &parser.Schema{Type: "array", MaxContains: new(1)},
			right: &parser.Schema{Type: "array", MaxContains: new(2)},
			want:  []diff{{"maxContains", "maxContains constraint mismatch"}},
		},
		{
			name:  "minContains",
			left:  &parser.Schema{Type: "array", MinContains: new(1)},
			right: &parser.Schema{Type: "array", MinContains: new(2)},
			want:  []diff{{"minContains", "minContains constraint mismatch"}},
		},
		{
			name:  "dependentRequired with different counts",
			left:  &parser.Schema{Type: "object"},
			right: &parser.Schema{Type: "object", DependentRequired: map[string][]string{"a": {"b"}}},
			want:  []diff{{"dependentRequired", "dependentRequired mismatch"}},
		},
		{
			name:  "dependentRequired with different keys",
			left:  &parser.Schema{Type: "object", DependentRequired: map[string][]string{"a": {"b"}}},
			right: &parser.Schema{Type: "object", DependentRequired: map[string][]string{"c": {"b"}}},
			want:  []diff{{"dependentRequired", "dependentRequired mismatch"}},
		},
		{
			name:  "dependentRequired with different lists",
			left:  &parser.Schema{Type: "object", DependentRequired: map[string][]string{"a": {"b"}}},
			right: &parser.Schema{Type: "object", DependentRequired: map[string][]string{"a": {"c"}}},
			want:  []diff{{"dependentRequired", "dependentRequired mismatch"}},
		},

		// Discriminator, in each way equalDiscriminators can refuse.
		{
			name:  "discriminator presence",
			left:  &parser.Schema{Discriminator: &parser.Discriminator{PropertyName: "kind"}},
			right: &parser.Schema{},
			want:  []diff{{"discriminator", "discriminator mismatch"}},
		},
		{
			name:  "discriminator property name",
			left:  &parser.Schema{Discriminator: &parser.Discriminator{PropertyName: "kind"}},
			right: &parser.Schema{Discriminator: &parser.Discriminator{PropertyName: "type"}},
			want:  []diff{{"discriminator", "discriminator mismatch"}},
		},
		{
			name:  "discriminator default mapping",
			left:  &parser.Schema{Discriminator: &parser.Discriminator{PropertyName: "kind", DefaultMapping: "A"}},
			right: &parser.Schema{Discriminator: &parser.Discriminator{PropertyName: "kind", DefaultMapping: "B"}},
			want:  []diff{{"discriminator", "discriminator mismatch"}},
		},
		{
			name:  "discriminator mapping size",
			left:  &parser.Schema{Discriminator: &parser.Discriminator{PropertyName: "kind"}},
			right: &parser.Schema{Discriminator: &parser.Discriminator{PropertyName: "kind", Mapping: map[string]string{"a": "A"}}},
			want:  []diff{{"discriminator", "discriminator mismatch"}},
		},
		{
			name:  "discriminator mapping key",
			left:  &parser.Schema{Discriminator: &parser.Discriminator{PropertyName: "kind", Mapping: map[string]string{"a": "A"}}},
			right: &parser.Schema{Discriminator: &parser.Discriminator{PropertyName: "kind", Mapping: map[string]string{"b": "A"}}},
			want:  []diff{{"discriminator", "discriminator mismatch"}},
		},
		{
			name:  "discriminator mapping target",
			left:  &parser.Schema{Discriminator: &parser.Discriminator{PropertyName: "kind", Mapping: map[string]string{"a": "A"}}},
			right: &parser.Schema{Discriminator: &parser.Discriminator{PropertyName: "kind", Mapping: map[string]string{"a": "B"}}},
			want:  []diff{{"discriminator", "discriminator mismatch"}},
		},

		// Name-keyed schema maps whose key sets differ.
		{
			name:  "patternProperties names",
			left:  &parser.Schema{Type: "object", PatternProperties: map[string]*parser.Schema{"^a": str()}},
			right: &parser.Schema{Type: "object", PatternProperties: map[string]*parser.Schema{"^b": str()}},
			want:  []diff{{"patternProperties", "patternProperties names mismatch"}},
		},
		{
			name:  "$defs names",
			left:  &parser.Schema{Type: "object", Defs: map[string]*parser.Schema{"A": str()}},
			right: &parser.Schema{Type: "object"},
			want:  []diff{{"$defs", "$defs names mismatch"}},
		},
		{
			name:  "patternProperties entries differ",
			left:  &parser.Schema{Type: "object", PatternProperties: map[string]*parser.Schema{"^a": str()}},
			right: &parser.Schema{Type: "object", PatternProperties: map[string]*parser.Schema{"^a": num()}},
			want:  []diff{{"patternProperties.^a.type", "type mismatch"}},
		},

		// if, then and else.
		{
			name:  "if presence",
			left:  &parser.Schema{If: str()},
			right: &parser.Schema{},
			want:  []diff{{"if", "if presence mismatch"}},
		},
		{
			name:  "then presence",
			left:  &parser.Schema{},
			right: &parser.Schema{Then: str()},
			want:  []diff{{"then", "then presence mismatch"}},
		},
		{
			name:  "else presence",
			left:  &parser.Schema{Else: str()},
			right: &parser.Schema{},
			want:  []diff{{"else", "else presence mismatch"}},
		},
		{
			name:  "if schemas differ",
			left:  &parser.Schema{If: str()},
			right: &parser.Schema{If: num()},
			want:  []diff{{"if.type", "type mismatch"}},
		},
		{
			name:  "then schemas differ",
			left:  &parser.Schema{Then: str()},
			right: &parser.Schema{Then: num()},
			want:  []diff{{"then.type", "type mismatch"}},
		},
		{
			name:  "else schemas differ",
			left:  &parser.Schema{Else: str()},
			right: &parser.Schema{Else: num()},
			want:  []diff{{"else.type", "type mismatch"}},
		},

		// Several differences in one schema: each is reported at its own field, with
		// no segment left over from the one before, in the order the fields are read.
		{
			name:  "two constraints read by compareDeep",
			left:  &parser.Schema{Type: "number", Minimum: new(1.0), MinLength: new(1)},
			right: &parser.Schema{Type: "number", Minimum: new(2.0), MinLength: new(2)},
			want: []diff{
				{"minimum", "minimum constraint mismatch"},
				{"minLength", "minLength constraint mismatch"},
			},
		},
		{
			name:  "const then minimum then uniqueItems",
			left:  &parser.Schema{Const: "a", Minimum: new(1.0), UniqueItems: true},
			right: &parser.Schema{Const: "b", Minimum: new(2.0)},
			want: []diff{
				{"const", "const value mismatch"},
				{"minimum", "minimum constraint mismatch"},
				{"uniqueItems", "uniqueItems constraint mismatch"},
			},
		},
		{
			name:  "examples then $comment then type",
			left:  &parser.Schema{Type: "string", Examples: []any{"a"}, Comment: "one"},
			right: &parser.Schema{Type: "integer", Examples: []any{"b"}},
			want: []diff{
				{"examples", "examples mismatch"},
				{"$comment", "$comment mismatch"},
				{"type", "type mismatch"},
			},
		},
		{
			name:  "a nested difference then a sibling field",
			left:  &parser.Schema{Not: str(), UnevaluatedProperties: true},
			right: &parser.Schema{Not: num(), UnevaluatedProperties: false},
			want: []diff{
				{"not.type", "type mismatch"},
				{"unevaluatedProperties", ""},
			},
		},
		{
			name:  "a presence difference then a sibling field",
			left:  &parser.Schema{Items: str(), Not: str()},
			right: &parser.Schema{Not: str(), UnevaluatedItems: true},
			want: []diff{
				{"items", "items presence mismatch"},
				{"unevaluatedItems", ""},
			},
		},
		{
			name:  "structural fields followed by schema-or-bool fields",
			left:  &parser.Schema{Nullable: true, Items: str(), AdditionalProperties: true},
			right: &parser.Schema{Items: num(), AdditionalProperties: false},
			want: []diff{
				{"nullable", "nullable mismatch"},
				{"items.type", "type mismatch"},
				{"additionalProperties", "additionalProperties boolean value mismatch"},
			},
		},
		{
			name:  "if then else each differing",
			left:  &parser.Schema{If: str(), Then: str(), Else: str()},
			right: &parser.Schema{If: num(), Then: num(), Else: num()},
			want: []diff{
				{"if.type", "type mismatch"},
				{"then.type", "type mismatch"},
				{"else.type", "type mismatch"},
			},
		},
	}

	// CompareSchemas reports nothing for a root schema that isEmptySchema counts
	// as empty, so a case that leaves out its type is given one, the same on both
	// sides.
	typed := func(s *parser.Schema) *parser.Schema {
		c := *s
		if c.Type == nil {
			c.Type = "object"
		}
		return &c
	}

	check := func(t *testing.T, left, right *parser.Schema, prefix string, want []diff) {
		t.Helper()
		result := CompareSchemas(left, right, EquivalenceModeDeep)
		assert.False(t, result.Equivalent)
		require.Len(t, result.Differences, len(want))
		for i, w := range want {
			assert.Equal(t, prefix+w.path, result.Differences[i].Path, "difference %d path", i)
			if w.description != "" {
				assert.Equal(t, w.description, result.Differences[i].Description, "difference %d description", i)
			}
		}
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			check(t, typed(tt.left), typed(tt.right), "", tt.want)
		})
		t.Run(tt.name+" nested", func(t *testing.T) {
			left := &parser.Schema{Type: "object", Properties: map[string]*parser.Schema{"p": typed(tt.left)}}
			right := &parser.Schema{Type: "object", Properties: map[string]*parser.Schema{"p": typed(tt.right)}}
			check(t, left, right, "properties.p.", tt.want)
		})
	}
}
