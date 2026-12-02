package httpvalidator

import (
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
)

func TestSchemaKeywordsFollowJSONSchema(t *testing.T) {
	one, five := 1, 5
	zero := 0.0
	str := &parser.Schema{Type: "string"}
	null := &parser.Schema{Type: "null"}

	tests := []struct {
		name   string
		schema *parser.Schema
		value  any
		valid  bool
	}{
		{name: "null against an empty schema", schema: &parser.Schema{}, valid: true},
		{name: "null against a string", schema: str},
		{name: "null against nullable", schema: &parser.Schema{Type: "string", Nullable: true}, valid: true},
		{name: "null in a type list", schema: &parser.Schema{Type: []any{"string", "null"}}, valid: true},
		{name: "null through anyOf", schema: &parser.Schema{AnyOf: []*parser.Schema{str, null}}, valid: true},
		{name: "null through oneOf", schema: &parser.Schema{OneOf: []*parser.Schema{str, null}}, valid: true},
		{name: "null no anyOf admits", schema: &parser.Schema{AnyOf: []*parser.Schema{str}}},
		{name: "null outside enum", schema: &parser.Schema{Enum: []any{"a"}}},
		{name: "null in enum", schema: &parser.Schema{Enum: []any{"a", nil}}, valid: true},
		{name: "nullable but outside enum", schema: &parser.Schema{Type: "string", Nullable: true, Enum: []any{"a"}}},

		{name: "above numeric exclusiveMinimum", schema: &parser.Schema{ExclusiveMinimum: 0}, value: int64(1), valid: true},
		{name: "at numeric exclusiveMinimum", schema: &parser.Schema{ExclusiveMinimum: 0}, value: int64(0)},
		{name: "below numeric exclusiveMaximum", schema: &parser.Schema{ExclusiveMaximum: 2.5}, value: 2.4, valid: true},
		{name: "at numeric exclusiveMaximum", schema: &parser.Schema{ExclusiveMaximum: 2.5}, value: 2.5},
		{name: "minimum beside numeric exclusiveMinimum", schema: &parser.Schema{Minimum: &zero, ExclusiveMinimum: 5.0}, value: 3.0},

		{name: "characters within maxLength", schema: &parser.Schema{MaxLength: &five}, value: "héllo", valid: true},
		{name: "characters below minLength", schema: &parser.Schema{MinLength: &five}, value: "héll"},
		{name: "one character in four bytes", schema: &parser.Schema{MaxLength: &one}, value: "\U0001F600", valid: true},

		{name: "array enum by value", schema: &parser.Schema{Enum: []any{[]any{1, 2}}}, value: []any{1.0, 2.0}, valid: true},
		{name: "array enum order", schema: &parser.Schema{Enum: []any{[]any{1, 2}}}, value: []any{2.0, 1.0}},
		{name: "object enum by value", schema: &parser.Schema{Enum: []any{map[string]any{"a": 1}}}, value: map[string]any{"a": 1.0}, valid: true},
		{name: "object enum other key", schema: &parser.Schema{Enum: []any{map[string]any{"a": 1}}}, value: map[string]any{"b": 1.0}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			errs := NewSchemaValidator().Validate(tt.value, tt.schema, "v")
			assert.Equal(t, tt.valid, len(errs) == 0, "%v", errs)
		})
	}
}
