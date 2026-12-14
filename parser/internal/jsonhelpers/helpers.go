// Package jsonhelpers provides helper functions for JSON marshaling and unmarshaling
// with support for extension fields (x-* properties) in OpenAPI specifications.
//
// This package reduces boilerplate code in custom JSON marshal/unmarshal implementations
// while preserving extension fields that are not part of the OpenAPI schema.
package jsonhelpers

import (
	"bytes"
	"encoding/json"
	"maps"
	"reflect"
	"unicode/utf8"
)

// MarshalWithExtras marshals a base map while merging in extension fields.
// This is used in custom MarshalJSON implementations to combine known fields
// with unknown extension fields (typically x-* properties).
//
// Example:
//
//	func (s *Schema) MarshalJSON() ([]byte, error) {
//	    base := map[string]any{
//	        "type": s.Type,
//	        "format": s.Format,
//	    }
//	    return jsonhelpers.MarshalWithExtras(base, s.Extra)
//	}
func MarshalWithExtras(base map[string]any, extras map[string]any) ([]byte, error) {
	maps.Copy(base, extras)
	return json.Marshal(base)
}

// SetIfNotEmpty sets a field in the map only if the value is not empty.
// This is useful for MarshalJSON to avoid adding empty fields to JSON output.
func SetIfNotEmpty(m map[string]any, key string, value string) {
	if value != "" {
		m[key] = value
	}
}

// SetIfNotNil sets a field in the map only if the value is not nil.
// This is useful for MarshalJSON to avoid adding nil fields to JSON output.
func SetIfNotNil(m map[string]any, key string, value any) {
	if value == nil {
		return
	}
	// Handle typed nil values (e.g., (*int)(nil) wrapped in any is NOT equal to nil)
	// We must use reflection to detect these cases
	v := reflect.ValueOf(value)
	switch v.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Map, reflect.Chan, reflect.Func, reflect.Interface:
		if v.IsNil() {
			return
		}
	}
	m[key] = value
}

// SetIfTrue sets a boolean field in the map only if the value is true.
// This is useful for MarshalJSON to avoid adding false boolean fields.
func SetIfTrue(m map[string]any, key string, value bool) {
	if value {
		m[key] = value
	}
}

// SetIfSliceNotEmpty sets a slice field in the map only if the slice has length > 0.
// This is useful for MarshalJSON to avoid adding empty slice fields.
// Note: In Go, both nil slices and empty slices should be omitted from JSON output.
func SetIfSliceNotEmpty[T any](m map[string]any, key string, value []T) {
	if len(value) > 0 {
		m[key] = value
	}
}

// SetIfSliceNotNil sets a slice field in the map only if the slice is non-nil.
// Unlike SetIfSliceNotEmpty, this preserves empty (non-nil) slices, serializing
// them as []. This is important for fields like operation-level security where
// an empty slice has semantic meaning (disable inherited security requirements).
func SetIfSliceNotNil[T any](m map[string]any, key string, value []T) {
	if value != nil {
		m[key] = value
	}
}

// SetIfMapNotEmpty sets a map field in the map only if the map has length > 0.
// This is useful for MarshalJSON to avoid adding empty map fields.
// Note: In Go, both nil maps and empty maps should be omitted from JSON output.
func SetIfMapNotEmpty[K comparable, V any](m map[string]any, key string, value map[K]V) {
	if len(value) > 0 {
		m[key] = value
	}
}

// OAS2PrimitiveFields holds OAS 2.0 primitive type fields shared across
// Parameter, Items, and Header types in Swagger 2.0 specifications.
type OAS2PrimitiveFields struct {
	Type             string
	Format           string
	Items            any
	CollectionFormat string
	Default          any
}

// SetOAS2PrimitiveFields adds OAS 2.0 primitive type fields to a map.
// This is used by Parameter, Items, and Header MarshalJSON to reduce duplication.
// Note: For Items, Type should be set separately as a required field.
func SetOAS2PrimitiveFields(m map[string]any, f OAS2PrimitiveFields) {
	SetIfNotEmpty(m, "type", f.Type)
	SetIfNotEmpty(m, "format", f.Format)
	SetIfNotNil(m, "items", f.Items)
	SetIfNotEmpty(m, "collectionFormat", f.CollectionFormat)
	SetIfNotNil(m, "default", f.Default)
}

// SchemaConstraints holds JSON Schema validation constraint fields.
// This is used for shared marshaling of constraint fields across
// Parameter, Items, and Header types.
type SchemaConstraints struct {
	Maximum          *float64
	ExclusiveMaximum bool
	Minimum          *float64
	ExclusiveMinimum bool
	MaxLength        *int
	MinLength        *int
	Pattern          string
	MaxItems         *int
	MinItems         *int
	UniqueItems      bool
	Enum             []any
	MultipleOf       *float64
}

// SetSchemaConstraints adds JSON Schema validation constraint fields to a map.
// This is used by Parameter, Items, and Header MarshalJSON to reduce duplication.
func SetSchemaConstraints(m map[string]any, c SchemaConstraints) {
	SetIfNotNil(m, "maximum", c.Maximum)
	SetIfTrue(m, "exclusiveMaximum", c.ExclusiveMaximum)
	SetIfNotNil(m, "minimum", c.Minimum)
	SetIfTrue(m, "exclusiveMinimum", c.ExclusiveMinimum)
	SetIfNotNil(m, "maxLength", c.MaxLength)
	SetIfNotNil(m, "minLength", c.MinLength)
	SetIfNotEmpty(m, "pattern", c.Pattern)
	SetIfNotNil(m, "maxItems", c.MaxItems)
	SetIfNotNil(m, "minItems", c.MinItems)
	SetIfTrue(m, "uniqueItems", c.UniqueItems)
	SetIfNotNil(m, "enum", c.Enum)
	SetIfNotNil(m, "multipleOf", c.MultipleOf)
}

// ExtractUndeclared returns the members of the JSON object in data whose key
// declared does not report, which are the specification extensions (x-*) and any
// other key the type has no field for. It returns nil when there is none, and for
// data that is not an object.
//
// The object's own keys are scanned first, without decoding a value. Only the
// values to keep are decoded; the whole object is decoded only when a key is
// written with an escape.
//
// Example:
//
//	func (c *Contact) UnmarshalJSON(data []byte) error {
//	    type Alias Contact
//	    if err := json.Unmarshal(data, (*Alias)(c)); err != nil {
//	        return err
//	    }
//	    c.Extra = jsonhelpers.ExtractUndeclared(data, declaresContactJSON)
//	    return nil
//	}
func ExtractUndeclared(data []byte, declared func(key []byte) bool) map[string]any {
	if !mayHoldUndeclaredKey(data, declared) {
		return nil
	}
	// Only the values to keep are decoded, each alone, so that one that cannot
	// be decoded does not cost the others, and so that the rest of the object,
	// which holds everything nested in it, is not copied at every level.
	if extra, ok := scanUndeclared(data, declared); ok {
		return extra
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(data, &m); err != nil {
		return nil
	}
	var extra map[string]any
	for k, raw := range m {
		if !declared([]byte(k)) {
			if extra == nil {
				extra = make(map[string]any)
			}
			extra[k] = decodeKept(raw)
		}
	}
	return extra
}

// scanUndeclared walks the members of the JSON object in data and decodes the
// value of each key that declared refuses. ok is false when it meets a key
// written with an escape or text that is not well formed, which it does not
// read, or a key to keep that is not valid UTF-8.
func scanUndeclared(data []byte, declared func(key []byte) bool) (extra map[string]any, ok bool) {
	i := skipJSONSpace(data, 0)
	if i >= len(data) || data[i] != '{' {
		return nil, false
	}
	i++
	for {
		i = skipJSONSpace(data, i)
		if i >= len(data) {
			return nil, false
		}
		switch data[i] {
		case '}':
			return extra, true
		case ',':
			i++
			continue
		case '"':
		default:
			return nil, false
		}
		start := i + 1
		end := start
		for end < len(data) && data[end] != '"' {
			if data[end] == '\\' {
				return nil, false
			}
			end++
		}
		i = skipJSONSpace(data, end+1)
		if i >= len(data) || data[i] != ':' {
			return nil, false
		}
		valueStart := skipJSONSpace(data, i+1)
		i = skipJSONValue(data, valueStart)
		if valueStart >= i {
			return nil, false
		}
		if key := data[start:end]; !declared(key) {
			if !utf8.Valid(key) {
				// The decoder replaces what is not UTF-8, so the key it
				// would keep is not these bytes.
				return nil, false
			}
			if extra == nil {
				extra = make(map[string]any)
			}
			extra[string(key)] = decodeKept(data[valueStart:i])
		}
	}
}

// decodeKept decodes one value to keep. A number too large for a float64, such
// as 1e400, is kept as the json.Number that spells it, along with the other
// numbers of the value it is in.
func decodeKept(raw json.RawMessage) any {
	var v any
	if err := json.Unmarshal(raw, &v); err == nil {
		return v
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return nil
	}
	return v
}

// mayHoldUndeclaredKey scans the keys of the JSON object in data and reports
// whether declared refuses one. It answers true for anything it does not read
// (a key written with an escape, or text that is not well formed), so the
// decode that follows decides; it never answers false for an object holding an
// undeclared key.
func mayHoldUndeclaredKey(data []byte, declared func(key []byte) bool) bool {
	i := skipJSONSpace(data, 0)
	if i >= len(data) || data[i] != '{' {
		return false
	}
	i++
	for {
		i = skipJSONSpace(data, i)
		if i >= len(data) {
			return true
		}
		switch data[i] {
		case '}':
			return false
		case ',':
			i++
			continue
		case '"':
		default:
			return true
		}
		start := i + 1
		end := start
		for end < len(data) && data[end] != '"' {
			if data[end] == '\\' {
				return true
			}
			end++
		}
		if end >= len(data) || !declared(data[start:end]) {
			return true
		}
		i = skipJSONSpace(data, end+1)
		if i >= len(data) || data[i] != ':' {
			return true
		}
		i = skipJSONValue(data, i+1)
	}
}

func skipJSONSpace(data []byte, i int) int {
	for i < len(data) && (data[i] == ' ' || data[i] == '\n' || data[i] == '\t' || data[i] == '\r') {
		i++
	}
	return i
}

// skipJSONString returns the index after the string that opens at data[i].
func skipJSONString(data []byte, i int) int {
	for i++; i < len(data); i++ {
		switch data[i] {
		case '\\':
			i++
		case '"':
			return i + 1
		}
	}
	return i
}

// skipJSONValue returns the index after the value that starts at or after
// data[i]. It does not check the value: text that is not well formed ends the
// scan early or at the end of data, and the caller's decode reports it.
func skipJSONValue(data []byte, i int) int {
	i = skipJSONSpace(data, i)
	if i >= len(data) {
		return i
	}
	switch data[i] {
	case '"':
		return skipJSONString(data, i)
	case '{', '[':
		depth := 0
		for i < len(data) {
			switch data[i] {
			case '"':
				i = skipJSONString(data, i)
				continue
			case '{', '[':
				depth++
			case '}', ']':
				depth--
				if depth == 0 {
					return i + 1
				}
			}
			i++
		}
		return i
	}
	for i < len(data) && data[i] != ',' && data[i] != '}' {
		i++
	}
	return i
}
