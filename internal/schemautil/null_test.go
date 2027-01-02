package schemautil

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/erraggy/oastools/parser"
)

func TestAdmitNull(t *testing.T) {
	ref := func() *parser.Schema { return &parser.Schema{Ref: "#/components/schemas/Pet"} }
	tests := []struct {
		name         string
		version      parser.OASVersion
		in           *parser.Schema
		want         *parser.Schema
		widened, any bool
	}{
		{
			name:    "2.0 a type",
			version: parser.OASVersion20,
			in:      &parser.Schema{Type: "string"},
			want:    &parser.Schema{Type: "string", Extra: map[string]any{ExtensionNullable: true}},
			widened: true,
		},
		{
			name:    "2.0 a $ref",
			version: parser.OASVersion20,
			in:      ref(),
			want:    &parser.Schema{Ref: "#/components/schemas/Pet", Extra: map[string]any{ExtensionNullable: true}},
		},
		{
			name:    "3.0 a type",
			version: parser.OASVersion303,
			in:      &parser.Schema{Type: "string", Enum: []any{"a"}},
			want:    &parser.Schema{Type: "string", Enum: []any{"a"}, Nullable: true},
			widened: true,
		},
		{
			name:    "3.1 a type",
			version: parser.OASVersion310,
			in:      &parser.Schema{Type: "string"},
			want:    &parser.Schema{Type: []any{"string", "null"}},
			widened: true,
		},
		{
			name:    "3.2 a type list",
			version: parser.OASVersion320,
			in:      &parser.Schema{Type: []any{"string", "integer"}},
			want:    &parser.Schema{Type: []any{"string", "integer", "null"}},
			widened: true,
		},
		{
			name:    "3.0 a $ref",
			version: parser.OASVersion303,
			in:      ref(),
			want:    &parser.Schema{AnyOf: []*parser.Schema{ref(), {Enum: []any{nil}}}},
			any:     true,
		},
		{
			name:    "3.1 an allOf of one $ref, with a description",
			version: parser.OASVersion310,
			in:      &parser.Schema{AllOf: []*parser.Schema{ref()}, Description: "d"},
			want:    &parser.Schema{AnyOf: []*parser.Schema{ref(), {Type: "null"}}, Description: "d"},
			any:     true,
		},
		{
			name:    "3.0 an allOf of two",
			version: parser.OASVersion303,
			in:      &parser.Schema{AllOf: []*parser.Schema{ref(), {Type: "object"}}},
			want: &parser.Schema{AnyOf: []*parser.Schema{
				{AllOf: []*parser.Schema{ref(), {Type: "object"}}},
				{Enum: []any{nil}},
			}},
			any: true,
		},
		{
			name:    "3.1 a type and an allOf",
			version: parser.OASVersion310,
			in:      &parser.Schema{Type: "object", AllOf: []*parser.Schema{ref()}},
			want: &parser.Schema{
				Type:  []any{"object", "null"},
				AnyOf: []*parser.Schema{ref(), {Type: "null"}},
			},
			widened: true,
			any:     true,
		},
		{
			name:    "3.1 oneOf and not move together",
			version: parser.OASVersion310,
			in:      &parser.Schema{OneOf: []*parser.Schema{ref()}, Not: &parser.Schema{Type: "string"}},
			want: &parser.Schema{AnyOf: []*parser.Schema{
				{OneOf: []*parser.Schema{ref()}, Not: &parser.Schema{Type: "string"}},
				{Type: "null"},
			}},
			any: true,
		},
		{
			name:    "3.0 a $ref beside an allOf of one moves whole",
			version: parser.OASVersion303,
			in:      &parser.Schema{Ref: "#/components/schemas/Pet", AllOf: []*parser.Schema{{Type: "object"}}},
			want: &parser.Schema{AnyOf: []*parser.Schema{
				{Ref: "#/components/schemas/Pet", AllOf: []*parser.Schema{{Type: "object"}}},
				{Enum: []any{nil}},
			}},
			any: true,
		},
		{
			name:    "3.0 an allOf of one beside an anyOf moves whole",
			version: parser.OASVersion303,
			in:      &parser.Schema{AllOf: []*parser.Schema{ref()}, AnyOf: []*parser.Schema{{Type: "string"}, {Type: "integer"}}},
			want: &parser.Schema{AnyOf: []*parser.Schema{
				{AllOf: []*parser.Schema{ref()}, AnyOf: []*parser.Schema{{Type: "string"}, {Type: "integer"}}},
				{Enum: []any{nil}},
			}},
			any: true,
		},
		{
			name:    "3.1 a not alone",
			version: parser.OASVersion310,
			in:      &parser.Schema{Not: &parser.Schema{Type: "string"}},
			want:    &parser.Schema{AnyOf: []*parser.Schema{{Not: &parser.Schema{Type: "string"}}, {Type: "null"}}},
			any:     true,
		},
		{
			name:    "3.1 a oneOf alone",
			version: parser.OASVersion310,
			in:      &parser.Schema{OneOf: []*parser.Schema{ref(), {Type: "string"}}},
			want: &parser.Schema{AnyOf: []*parser.Schema{
				{OneOf: []*parser.Schema{ref(), {Type: "string"}}},
				{Type: "null"},
			}},
			any: true,
		},
		{
			name:    "3.0.0 a type",
			version: parser.OASVersion300,
			in:      &parser.Schema{Type: "string"},
			want:    &parser.Schema{Type: "string", Nullable: true},
			widened: true,
		},
		{
			name:    "3.1 nothing refuses null",
			version: parser.OASVersion310,
			in:      &parser.Schema{Description: "d"},
			want:    &parser.Schema{Description: "d"},
		},
		{
			name:    "2.0 nothing refuses null",
			version: parser.OASVersion20,
			in:      &parser.Schema{Properties: map[string]*parser.Schema{"a": {}}},
			want:    &parser.Schema{Properties: map[string]*parser.Schema{"a": {}}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			widened, wrapped := AdmitNull(tt.in, tt.version)
			assert.Equal(t, tt.want, tt.in)
			assert.Equal(t, tt.widened, widened, "widened")
			assert.Equal(t, tt.any, wrapped, "wrapped")
		})
	}
}

// TestAdmitNullKeepsTheAllOfMember checks that the one member of an allOf is
// the anyOf's first member itself, so whatever it holds goes with it.
func TestAdmitNullKeepsTheAllOfMember(t *testing.T) {
	member := &parser.Schema{Ref: "#/components/schemas/Pet", Extra: map[string]any{"x-a": 1}}
	s := &parser.Schema{AllOf: []*parser.Schema{member}}
	AdmitNull(s, parser.OASVersion303)
	assert.Same(t, member, s.AnyOf[0])
}

func TestNullOnly(t *testing.T) {
	for _, version := range []parser.OASVersion{parser.OASVersion300, parser.OASVersion304, parser.OASVersion310, parser.OASVersion321} {
		assert.True(t, IsNullOnly(NullOnly(version)), version.String())
	}
	assert.Equal(t, &parser.Schema{Enum: []any{nil}}, NullOnly(parser.OASVersion303))
	assert.Equal(t, &parser.Schema{Type: "null"}, NullOnly(parser.OASVersion320))

	tests := []struct {
		name string
		s    *parser.Schema
		want bool
	}{
		{"nil", nil, false},
		{"empty", &parser.Schema{}, false},
		{"type list of null", &parser.Schema{Type: []any{"null"}}, true},
		{"type string list of null", &parser.Schema{Type: []string{"null"}}, true},
		{"type list with another", &parser.Schema{Type: []any{"string", "null"}}, false},
		{"type list of null then another", &parser.Schema{Type: []any{"null", "string"}}, false},
		{"a type and an empty enum", &parser.Schema{Type: "null", Enum: []any{}}, false},
		{"a type and an enum", &parser.Schema{Type: "null", Enum: []any{nil}}, false},
		{"enum of two", &parser.Schema{Enum: []any{nil, "a"}}, false},
		{"enum of a value", &parser.Schema{Enum: []any{"a"}}, false},
		{"an extension", &parser.Schema{Type: "null", Extra: map[string]any{"x-a": 1}}, false},
		{"a description", &parser.Schema{Enum: []any{nil}, Description: "d"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, IsNullOnly(tt.s))
		})
	}
}

func TestReadNull(t *testing.T) {
	str := &parser.Schema{Type: "string"}
	const v20, v30, v31 = parser.OASVersion20, parser.OASVersion303, parser.OASVersion310
	tests := []struct {
		name    string
		schema  *parser.Schema
		version parser.OASVersion
		want    NullReading
	}{
		{"no keyword", &parser.Schema{}, v30, NullAdmitted},
		{"a type", &parser.Schema{Type: "string"}, v31, NullRefused},
		{"null in a list", &parser.Schema{Type: []any{"string", "null"}}, v31, NullAdmitted},
		{"null alone", &parser.Schema{Type: "null"}, v31, NullAdmitted},
		{"nullable with a type", &parser.Schema{Type: "string", Nullable: true}, v30, NullAdmitted},
		{"nullable with a type at 3.1", &parser.Schema{Type: "string", Nullable: true}, v31, NullRefused},
		{"nullable with a type at 2.0", &parser.Schema{Type: "string", Nullable: true}, v20, NullRefused},
		{"x-nullable at 2.0", &parser.Schema{Type: "string", Extra: map[string]any{"x-nullable": true}}, v20, NullAdmitted},
		{"x-nullable at 2.0 beside allOf", &parser.Schema{AllOf: []*parser.Schema{str}, Extra: map[string]any{"x-nullable": true}}, v20, NullAdmitted},
		{"x-nullable at 3.0", &parser.Schema{Type: "string", Extra: map[string]any{"x-nullable": true}}, v30, NullRefused},
		{"a const", &parser.Schema{Const: "a"}, v31, NullRefused},
		{"a const at 3.0", &parser.Schema{Const: "a"}, v30, NullAdmitted},
		{"an enum without null", &parser.Schema{Enum: []any{"a"}}, v31, NullRefused},
		{"an enum without null beside x-nullable", &parser.Schema{Enum: []any{"a"}, Extra: map[string]any{"x-nullable": true}}, v20, NullRefused},
		{"an enum without null beside nullable", &parser.Schema{Type: "string", Nullable: true, Enum: []any{"a"}}, v30, NullRefused},
		{"an enum with null", &parser.Schema{Enum: []any{"a", nil}}, v30, NullAdmitted},
		{"a $ref", &parser.Schema{Ref: "#/x"}, v31, NullUnsettled},
		{"a type beside a $ref", &parser.Schema{Ref: "#/x", Type: "string"}, v31, NullRefused},
		{"a type beside a $ref that hides it", &parser.Schema{Ref: "#/x", Type: "string"}, v30, NullUnsettled},
		{"a $dynamicRef", &parser.Schema{DynamicRef: "#x"}, v31, NullUnsettled},
		{"a $dynamicRef at 3.0", &parser.Schema{DynamicRef: "#x"}, v30, NullAdmitted},
		{"an allOf", &parser.Schema{AllOf: []*parser.Schema{str}}, v31, NullUnsettled},
		{"a type beside an allOf", &parser.Schema{Type: "string", AllOf: []*parser.Schema{str}}, v31, NullRefused},
		{"an anyOf", &parser.Schema{AnyOf: []*parser.Schema{str}}, v31, NullUnsettled},
		{"an anyOf with null", &parser.Schema{AnyOf: []*parser.Schema{str, {Type: "null"}}}, v31, NullAdmitted},
		{"an anyOf with null beside an allOf", &parser.Schema{AllOf: []*parser.Schema{str}, AnyOf: []*parser.Schema{str, {Type: "null"}}}, v31, NullUnsettled},
		{"a oneOf", &parser.Schema{OneOf: []*parser.Schema{str, {Type: "null"}}}, v31, NullUnsettled},
		{"a not", &parser.Schema{Not: str}, v31, NullUnsettled},
		{"an if", &parser.Schema{If: str}, v31, NullUnsettled},
		{"null in a list beside an if", &parser.Schema{Type: []any{"string", "null"}, If: str}, v31, NullUnsettled},
		{"an if at 3.0", &parser.Schema{If: str}, v30, NullAdmitted},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, ReadNull(tt.schema, tt.version))
		})
	}
}
