package schemautil

import (
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
)

func TestGetSchemaTypes(t *testing.T) {
	tests := []struct {
		name     string
		schema   *parser.Schema
		expected []string
	}{
		{
			name:     "nil schema",
			schema:   nil,
			expected: nil,
		},
		{
			name:     "empty type",
			schema:   &parser.Schema{Type: ""},
			expected: nil,
		},
		{
			name:     "string type",
			schema:   &parser.Schema{Type: "string"},
			expected: []string{"string"},
		},
		{
			name:     "integer type",
			schema:   &parser.Schema{Type: "integer"},
			expected: []string{"integer"},
		},
		{
			name:     "array of any (OAS 3.1 style)",
			schema:   &parser.Schema{Type: []any{"string", "null"}},
			expected: []string{"string", "null"},
		},
		{
			name:     "array of strings",
			schema:   &parser.Schema{Type: []string{"string", "null"}},
			expected: []string{"string", "null"},
		},
		{
			name:     "array with non-string values filtered",
			schema:   &parser.Schema{Type: []any{"string", 123, "null"}},
			expected: []string{"string", "null"},
		},
		{
			name:     "unsupported type returns nil",
			schema:   &parser.Schema{Type: 123},
			expected: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := GetSchemaTypes(tt.schema)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestGetPrimaryType(t *testing.T) {
	tests := []struct {
		name     string
		schema   *parser.Schema
		expected string
	}{
		{
			name:     "nil schema",
			schema:   nil,
			expected: "",
		},
		{
			name:     "single string type",
			schema:   &parser.Schema{Type: "string"},
			expected: "string",
		},
		{
			name:     "array with null first",
			schema:   &parser.Schema{Type: []any{"null", "string"}},
			expected: "string",
		},
		{
			name:     "array with string first",
			schema:   &parser.Schema{Type: []any{"string", "null"}},
			expected: "string",
		},
		{
			name:     "only null type",
			schema:   &parser.Schema{Type: []any{"null"}},
			expected: "null",
		},
		{
			name:     "multiple non-null types",
			schema:   &parser.Schema{Type: []any{"string", "integer"}},
			expected: "string",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := GetPrimaryType(tt.schema)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestIsNullable(t *testing.T) {
	tests := []struct {
		name     string
		schema   *parser.Schema
		expected bool
	}{
		{
			name:     "nil schema",
			schema:   nil,
			expected: false,
		},
		{
			name:     "string type not nullable",
			schema:   &parser.Schema{Type: "string"},
			expected: false,
		},
		{
			name:     "array with null",
			schema:   &parser.Schema{Type: []any{"string", "null"}},
			expected: true,
		},
		{
			name:     "array without null",
			schema:   &parser.Schema{Type: []any{"string", "integer"}},
			expected: false,
		},
		{
			name:     "only null",
			schema:   &parser.Schema{Type: "null"},
			expected: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := IsNullable(tt.schema)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestWithNullType(t *testing.T) {
	tests := []struct {
		name string
		typ  any
		want any
		ok   bool
	}{
		{name: "absent", typ: nil, want: nil},
		{name: "empty string", typ: "", want: ""},
		{name: "string", typ: "string", want: []any{"string", "null"}, ok: true},
		{name: "null", typ: "null", want: "null", ok: true},
		{name: "empty list", typ: []any{}, want: []any{}},
		{name: "list", typ: []any{"string", "integer"}, want: []any{"string", "integer", "null"}, ok: true},
		{name: "list with null", typ: []any{"null", "string"}, want: []any{"null", "string"}, ok: true},
		{name: "empty string list", typ: []string{}, want: []string{}},
		{name: "string list", typ: []string{"string"}, want: []string{"string", "null"}, ok: true},
		{name: "string list with null", typ: []string{"string", "null"}, want: []string{"string", "null"}, ok: true},
		{name: "other", typ: 5, want: 5},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := WithNullType(tt.typ)
			assert.Equal(t, tt.ok, ok)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestHasNullableExtension(t *testing.T) {
	tests := []struct {
		name  string
		extra map[string]any
		want  bool
	}{
		{"no extensions", nil, false},
		{"true", map[string]any{ExtensionNullable: true}, true},
		{"false", map[string]any{ExtensionNullable: false}, false},
		{"not a boolean", map[string]any{ExtensionNullable: "true"}, false},
		{"another extension", map[string]any{"x-other": true}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, HasNullableExtension(&parser.Schema{Extra: tt.extra}))
		})
	}
}

func TestTypeNames(t *testing.T) {
	tests := []struct {
		name string
		typ  any
		want []string
		ok   bool
	}{
		{name: "a name", typ: "string", want: []string{"string"}, ok: true},
		{name: "an empty name", typ: "", want: []string{""}, ok: true},
		{name: "a parsed list", typ: []any{"string", "null"}, want: []string{"string", "null"}, ok: true},
		{name: "a list built in Go", typ: []string{"string", "null"}, want: []string{"string", "null"}, ok: true},
		{name: "an empty list", typ: []any{}, want: []string{}, ok: true},
		{name: "a list holding a number", typ: []any{"string", 1}},
		{name: "a list holding null", typ: []any{nil}},
		{name: "no type", typ: nil},
		{name: "a number", typ: 5},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := TypeNames(tt.typ)
			assert.Equal(t, tt.ok, ok)
			assert.Equal(t, tt.want, got)
		})
	}
}
