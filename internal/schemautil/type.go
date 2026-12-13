// Package schemautil provides utilities for working with OpenAPI schema types.
//
// This package centralizes type assertion patterns for OAS version-specific fields,
// particularly handling the differences between OAS 2.0/3.0 (string types) and
// OAS 3.1+ (array types for nullable support).
package schemautil

import (
	"slices"

	"github.com/erraggy/oastools/parser"
)

// GetSchemaTypes returns the type(s) from a schema, handling both
// string (OAS 2.0/3.0) and []any (OAS 3.1+) representations.
//
// Examples:
//   - OAS 3.0: {"type": "string"} returns ["string"]
//   - OAS 3.1: {"type": ["string", "null"]} returns ["string", "null"]
func GetSchemaTypes(schema *parser.Schema) []string {
	if schema == nil {
		return nil
	}
	switch t := schema.Type.(type) {
	case string:
		if t == "" {
			return nil
		}
		return []string{t}
	case []any:
		result := make([]string, 0, len(t))
		for _, v := range t {
			if s, ok := v.(string); ok {
				result = append(result, s)
			}
		}
		return result
	case []string:
		return t
	}
	return nil
}

// GetPrimaryType returns the first non-null type from a schema.
// This is useful for OAS 3.1+ where type arrays may include "null".
//
// Returns an empty string if the schema is nil or has no types.
func GetPrimaryType(schema *parser.Schema) string {
	types := GetSchemaTypes(schema)
	for _, t := range types {
		if t != "null" {
			return t
		}
	}
	if len(types) > 0 {
		return types[0]
	}
	return ""
}

// IsNullable checks if the schema allows null values.
// In OAS 3.1+, this is indicated by "null" in the type array.
// In OAS 3.0, this is indicated by the nullable field (not checked here).
func IsNullable(schema *parser.Schema) bool {
	for _, t := range GetSchemaTypes(schema) {
		if t == "null" {
			return true
		}
	}
	return false
}

// ExtensionNullable is the extension OAS 2.0 tooling reads as nullable, since
// OAS 2.0 has no keyword for null.
const ExtensionNullable = "x-nullable"

// HasNullableExtension reports whether schema carries `x-nullable: true`. Only
// an OAS 2.0 document gives the extension a meaning.
func HasNullableExtension(schema *parser.Schema) bool {
	nullable, _ := schema.Extra[ExtensionNullable].(bool)
	return nullable
}

// WithNullType returns the value of `type` that also admits null, and whether
// there was a type to add it to. It may append to the slice it is given.
func WithNullType(typ any) (any, bool) {
	const null = "null"
	switch t := typ.(type) {
	case string:
		switch t {
		case "":
			return typ, false
		case null:
			return typ, true
		}
		return []any{t, null}, true
	case []any:
		if len(t) == 0 {
			return typ, false
		}
		if slices.Contains(t, any(null)) {
			return typ, true
		}
		return append(t, null), true
	case []string:
		if len(t) == 0 {
			return typ, false
		}
		if slices.Contains(t, null) {
			return typ, true
		}
		return append(t, null), true
	}
	return typ, false
}
