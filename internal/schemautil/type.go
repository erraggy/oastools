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

// TypeNames returns the names a value of `type` holds, and false for a value
// that is neither a name nor a list of names. Unlike [GetSchemaTypes] it keeps
// an empty name and refuses a list holding anything else, so two values can be
// compared by what it returns. A []string is returned as held, not copied.
func TypeNames(typ any) ([]string, bool) {
	switch v := typ.(type) {
	case string:
		return []string{v}, true
	case []string:
		return v, true
	case []any:
		names := make([]string, len(v))
		for i, item := range v {
			name, ok := item.(string)
			if !ok {
				return nil, false
			}
			names[i] = name
		}
		return names, true
	}
	return nil, false
}

// NotTypeNames returns the entries of a list in `type` that are not strings, and
// so name no type. A null written without quotes is one.
func NotTypeNames(typ any) []any {
	list, _ := typ.([]any)
	var found []any
	for _, item := range list {
		if _, ok := item.(string); !ok {
			found = append(found, item)
		}
	}
	return found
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

// The extensions that stand in at OAS 2.0 for keywords it lacks. The builder
// writes them at OAS 2.0, and the converter turns them into the OAS 3.x keywords
// and back (#806).
const (
	// ExtensionNullable is the extension OAS 2.0 tooling reads as nullable,
	// since OAS 2.0 has no keyword for null.
	ExtensionNullable = "x-nullable"
	// ExtensionWriteOnly stands for a schema's writeOnly.
	ExtensionWriteOnly = "x-write-only"
	// ExtensionDeprecated stands for deprecated on a schema or a parameter.
	ExtensionDeprecated = "x-deprecated"
	// ExtensionExample stands for a parameter's example.
	ExtensionExample = "x-example"
)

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
