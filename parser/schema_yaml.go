package parser

import (
	"fmt"

	"go.yaml.in/yaml/v4"
)

// UnmarshalYAML implements custom YAML unmarshaling for Schema.
//
// The fields are decoded as declared, including the inline Extra map, except the
// any-typed schema-or-bool fields, which are read as a *Schema, a []*Schema or a
// bool (see yamlSchemaOrBool). Left to the decoder, a nested mapping there would
// be a map[string]any, and every consumer that type-asserts to *Schema would
// silently skip the subtree: validation, $ref rewriting, and fixes inside
// `items:` would all no-op.
//
// Schema.UnmarshalJSON does the same job for JSON, and decodeFromMap for a
// parse. All three must agree on the decoded types.
//
// It takes the unmarshal function and not the node, as every UnmarshalYAML in
// this package does: yaml_shape.go says what decoding the node loses, and why a
// schema looks over what is below it before it is decoded.
func (s *Schema) UnmarshalYAML(unmarshal func(any) error) error {
	node, err := yamlCheckedNodeOf(unmarshal)
	if err != nil {
		return err
	}
	return s.unmarshalYAMLNode(node, unmarshal)
}

// unmarshalYAMLNode decodes node, which is what unmarshal decodes, into s. The
// caller has seen that no anchor below it holds itself.
func (s *Schema) unmarshalYAMLNode(node *yaml.Node, unmarshal func(any) error) error {
	type Alias Schema
	if node == nil {
		// Another YAML library: the fields as declared.
		return unmarshal((*Alias)(s))
	}
	if node.Kind == yaml.MappingNode {
		return s.unmarshalYAMLMapping(unmarshal)
	}
	// A schema may be a bare boolean in JSON Schema 2020-12, which OAS 3.1+
	// adopts: `true` accepts anything, `false` accepts nothing. Record the
	// spelling. See Schema.BoolForm.
	//
	// Only a genuine `!!bool` counts. A quoted "true" is a string scalar and is
	// not a boolean schema, so the tag is checked rather than the raw value.
	if b, ok := yamlBoolNode(node, unmarshal); ok {
		*s = Schema{BoolForm: &b}
		return nil
	}
	// Not a schema. The alias type sheds this method, and the library's refusal
	// names it and the kind that was written.
	return unmarshal(new(Alias))
}

// yamlCheckedSchema is a Schema held by a schema: a keyword's schema, or an
// entry of a keyword's list or map. The schema at the top has looked over
// everything below itself, so this one is decoded without looking again, which
// would visit a document of nested schemas once for every level of it.
//
// It is a struct of one field so that it is laid out as a Schema is (see
// readHeldAs) without being one of the package's document types, which the
// generators find by their fields.
type yamlCheckedSchema struct {
	schema Schema
}

// UnmarshalYAML decodes as Schema.UnmarshalYAML does, without the look.
func (s *yamlCheckedSchema) UnmarshalYAML(unmarshal func(any) error) error {
	node, err := yamlNodeOf(unmarshal)
	if err != nil {
		return err
	}
	return s.schema.unmarshalYAMLNode(node, unmarshal)
}

// unmarshalYAMLMapping decodes the mapping unmarshal decodes into s. The caller
// has seen that it is a mapping, and that no anchor below it holds itself.
func (s *Schema) unmarshalYAMLMapping(unmarshal func(any) error) error {
	shape, err := schemaYAMLShape().decode(unmarshal, s)
	if err != nil {
		return err
	}
	s.Items = yamlShapeValue[yamlSchemaOrBool](shape, "Items").value
	s.AdditionalProperties = yamlShapeValue[yamlSchemaOrBool](shape, "AdditionalProperties").value
	s.AdditionalItems = yamlShapeValue[yamlSchemaOrBool](shape, "AdditionalItems").value
	s.UnevaluatedItems = yamlShapeValue[yamlSchemaOrBool](shape, "UnevaluatedItems").value
	s.UnevaluatedProperties = yamlShapeValue[yamlSchemaOrBool](shape, "UnevaluatedProperties").value
	return nil
}

// yamlBoolNode reports whether node, which unmarshal decodes, is a boolean, and
// its value.
func yamlBoolNode(node *yaml.Node, unmarshal func(any) error) (value, ok bool) {
	if node.Kind != yaml.ScalarNode || node.Tag != "!!bool" {
		return false, false
	}
	if err := unmarshal(&value); err != nil {
		return false, false
	}
	return value, true
}

var schemaYAMLShape = newYAMLShape[Schema](
	readHeldAs[Schema, yamlCheckedSchema](),
	readAs[yamlSchemaOrBool]("Items"),
	readAs[yamlSchemaOrBool]("AdditionalProperties"),
	readAs[yamlSchemaOrBool]("AdditionalItems"),
	readAs[yamlSchemaOrBool]("UnevaluatedItems"),
	readAs[yamlSchemaOrBool]("UnevaluatedProperties"),
)

// yamlSchemaOrBool reads an any-typed schema-or-bool field: a mapping as a
// *Schema and a sequence, the OAS 2.0 tuple form, as a []*Schema, so that a
// nested schema gets the same decoding, and the same errors, as a top-level
// one. A bool, or any other scalar, is kept as the decoder reads it, and a null
// or a missing key leaves the value nil.
//
// It is only ever a field of a schema, which has looked over everything below
// itself, so a mapping here is decoded without looking again.
type yamlSchemaOrBool struct {
	value any
}

// UnmarshalYAML implements the reading yamlSchemaOrBool describes.
func (v *yamlSchemaOrBool) UnmarshalYAML(unmarshal func(any) error) error {
	node, err := yamlNodeOf(unmarshal)
	if err != nil {
		return err
	}
	switch {
	case node != nil && node.Kind == yaml.MappingNode:
		schema := new(Schema)
		if err := schema.unmarshalYAMLMapping(unmarshal); err != nil {
			return err
		}
		v.value = schema

	case node != nil && node.Kind == yaml.SequenceNode:
		var schemas []*yamlCheckedSchema
		if err := unmarshal(&schemas); err != nil {
			return err
		}
		// The tuple form is rare enough to take a slice of its own.
		tuple := make([]*Schema, len(schemas))
		for i, schema := range schemas {
			if schema != nil {
				tuple[i] = &schema.schema
			}
		}
		v.value = tuple

	default:
		var scalar any
		if err := unmarshal(&scalar); err != nil {
			return err
		}
		v.value = scalar
	}
	return nil
}

// UnmarshalYAML implements custom YAML unmarshaling for Discriminator.
//
// Both dialects are accepted: the OAS 2.0 string-only form (`discriminator:
// petType`) decodes into PropertyName with StringForm set to true, and the
// OAS 3.0+ mapping form decodes normally. Rejecting the form that is wrong
// for the document's version is the validator's job, since the parser cannot
// see the version from here.
//
// The node is only looked at, to tell the two forms apart. The library has
// followed any alias by then, so `discriminator: *petTypeAnchor` is classified
// by the kind of the node it points at.
func (d *Discriminator) UnmarshalYAML(unmarshal func(any) error) error {
	node, err := yamlNodeOf(unmarshal)
	if err != nil {
		return err
	}
	if node == nil {
		// Another YAML library: the fields as declared.
		type Alias Discriminator
		return unmarshal((*Alias)(d))
	}

	switch node.Kind {
	case yaml.ScalarNode:
		// OAS 2.0: a scalar naming the property.
		var name string
		if err := unmarshal(&name); err != nil {
			return err
		}
		// The whole value, since a key a caller lets be written twice comes
		// here with what the first reading left.
		*d = Discriminator{PropertyName: name, StringForm: true}
		return nil

	case yaml.MappingNode:
		// OAS 3.0+: the alias type sheds this method so default struct
		// decoding (including the inline Extra map) applies.
		type Alias Discriminator
		var alias Alias
		if err := unmarshal(&alias); err != nil {
			return err
		}
		*d = Discriminator(alias)
		return nil

	default:
		// Naming the offending kind is better than yaml's default message,
		// which would report the unexported Alias type rather than Discriminator.
		// yaml prefixes its own "line N:", so this message must not add one.
		return fmt.Errorf("'discriminator' must be a string (OAS 2.0) "+
			"or a mapping (OAS 3.0+), but got: %s", yamlKindName(node.Kind))
	}
}

// yamlKindName renders a yaml.Kind as its constant name for error messages.
// yaml.Kind is a bare integer constant with no String method, so formatting it
// directly yields an unhelpful number.
func yamlKindName(k yaml.Kind) string {
	switch k {
	case yaml.DocumentNode:
		return "DocumentNode"
	case yaml.SequenceNode:
		return "SequenceNode"
	case yaml.MappingNode:
		return "MappingNode"
	case yaml.ScalarNode:
		return "ScalarNode"
	case yaml.AliasNode:
		return "AliasNode"
	default:
		return fmt.Sprintf("unknown yaml.Kind(%d)", k)
	}
}

// MarshalYAML implements custom YAML marshaling for Schema.
//
// When BoolForm is set the bare-boolean form is emitted, so `MySchema: true`
// is not silently rewritten into the empty object `MySchema: {}` — which is a
// different schema, and one that constrains nothing rather than the `false`
// case that permits nothing. Every other field is dropped, since a boolean
// schema has no keywords.
func (s *Schema) MarshalYAML() (any, error) {
	if s == nil {
		return nil, nil
	}
	if b, ok := s.IsBool(); ok {
		return b, nil
	}
	type Alias Schema
	// The JSON writer uses omitzero for these collections. YAML has no
	// equivalent tag; put back only explicit empties in declaration order.
	// Ordinary schemas still take the alias fast path.
	empty := []struct {
		key     string
		present bool
		mapping bool
	}{
		{jsonKeyEnum, s.Enum != nil && len(s.Enum) == 0, false},
		{"prefixItems", s.PrefixItems != nil && len(s.PrefixItems) == 0, false},
		{"properties", s.Properties != nil && len(s.Properties) == 0, true},
		{"patternProperties", s.PatternProperties != nil && len(s.PatternProperties) == 0, true},
		{"required", s.Required != nil && len(s.Required) == 0, false},
		{"dependentRequired", s.DependentRequired != nil && len(s.DependentRequired) == 0, true},
		{"dependentSchemas", s.DependentSchemas != nil && len(s.DependentSchemas) == 0, true},
		{"allOf", s.AllOf != nil && len(s.AllOf) == 0, false},
		{"anyOf", s.AnyOf != nil && len(s.AnyOf) == 0, false},
		{"oneOf", s.OneOf != nil && len(s.OneOf) == 0, false},
		{"$vocabulary", s.Vocabulary != nil && len(s.Vocabulary) == 0, true},
		{"$defs", s.Defs != nil && len(s.Defs) == 0, true},
	}
	var node *yaml.Node
	for _, field := range empty {
		if !field.present {
			continue
		}
		if node == nil {
			var err error
			node, err = yamlEncodedMapping((*Alias)(s))
			if err != nil {
				return nil, err
			}
		}
		value := emptyYAMLSequence()
		if field.mapping {
			value = emptyYAMLMapping()
		}
		insertYAMLKey(node, schemaYAMLOrder(), field.key, value)
	}
	if node == nil {
		return (*Alias)(s), nil
	}
	return node, nil
}

var schemaYAMLOrder = yamlFieldOrder[Schema]()

// MarshalYAML implements custom YAML marshaling for Discriminator.
//
// When StringForm is set the OAS 2.0 bare-string form is emitted, so a 2.0
// document is not silently rewritten into the OAS 3.x object form. Mapping and
// Extra have no representation in that form and are dropped.
func (d *Discriminator) MarshalYAML() (any, error) {
	if d == nil {
		return nil, nil
	}
	if d.StringForm {
		return d.PropertyName, nil
	}
	type Alias Discriminator
	return (*Alias)(d), nil
}
