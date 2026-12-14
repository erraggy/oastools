package parser

import (
	"math"

	"github.com/erraggy/oastools/internal/httputil"
)

// extractExtensionsFromMap collects x-* keys from a map into an extension map,
// for Responses, whose other keys are responses.
// Returns nil if no extensions found (not an empty map).
func extractExtensionsFromMap(m map[string]any) map[string]any {
	var extra map[string]any
	for k, v := range m {
		if isExtensionKey(k) {
			if extra == nil {
				extra = make(map[string]any)
			}
			extra[k] = v
		}
	}
	return extra
}

// mapGetStringSlice extracts a []string from m[key], handling the []any that
// yaml.Unmarshal / json.Unmarshal produce.
func mapGetStringSlice(m map[string]any, key string) []string {
	v, ok := m[key]
	if !ok {
		return nil
	}
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	result := make([]string, 0, len(arr))
	for _, item := range arr {
		if s, ok := item.(string); ok {
			result = append(result, s)
		}
	}
	return result
}

// mapGetFloat64Ptr extracts a *float64 from m[key].
// Handles both float64 (from JSON) and int (from YAML) numeric values.
func mapGetFloat64Ptr(m map[string]any, key string) *float64 {
	v, ok := m[key]
	if !ok {
		return nil
	}
	switch n := v.(type) {
	case float64:
		return &n
	case int:
		f := float64(n)
		return &f
	case int64:
		f := float64(n)
		return &f
	case uint64:
		f := float64(n)
		return &f
	case uint:
		f := float64(n)
		return &f
	case uint32:
		f := float64(n)
		return &f
	case uint16:
		f := float64(n)
		return &f
	case uint8:
		f := float64(n)
		return &f
	default:
		return nil
	}
}

// mapGetIntPtr extracts a *int from m[key].
// Handles both float64 (from JSON) and int (from YAML) numeric values.
func mapGetIntPtr(m map[string]any, key string) *int {
	v, ok := m[key]
	if !ok {
		return nil
	}
	switch n := v.(type) {
	case float64:
		if n != n || n != math.Trunc(n) || n >= -float64(math.MinInt) || n < float64(math.MinInt) {
			return nil
		}
		i := int(n)
		return &i
	case int:
		return &n
	case int64:
		if int64(int(n)) != n {
			return nil
		}
		i := int(n)
		return &i
	case uint64:
		if n > math.MaxInt {
			return nil
		}
		i := int(n)
		return &i
	case uint:
		if n > math.MaxInt {
			return nil
		}
		i := int(n)
		return &i
	case uint32:
		i := int(n)
		return &i
	case uint16:
		i := int(n)
		return &i
	case uint8:
		i := int(n)
		return &i
	default:
		return nil
	}
}

// mapGetBoolPtr extracts a *bool from m[key].
func mapGetBoolPtr(m map[string]any, key string) *bool {
	v, ok := m[key]
	if !ok {
		return nil
	}
	if b, ok := v.(bool); ok {
		return &b
	}
	return nil
}

// decodeSchemaValue decodes one Schema from the generic map representation,
// accepting both the object form and the bare-boolean form that JSON Schema
// 2020-12 allows wherever a schema is expected (see Schema.BoolForm).
//
// It returns nil for anything else, including an absent key. This is the
// decodeFromMap counterpart of the bool handling in Schema.UnmarshalYAML and
// Schema.UnmarshalJSON, which have to agree with it.
func decodeSchemaValue(v any) *Schema {
	switch t := v.(type) {
	case bool:
		return NewBoolSchema(t)
	case map[string]any:
		s := new(Schema)
		s.decodeFromMap(t)
		return s
	default:
		return nil
	}
}

// mapGetStringMap extracts a map[string]string from m[key].
func mapGetStringMap(m map[string]any, key string) map[string]string {
	v, ok := m[key]
	if !ok {
		return nil
	}
	sub, ok := v.(map[string]any)
	if !ok {
		return nil
	}
	result := make(map[string]string, len(sub))
	for k, val := range sub {
		if val == nil {
			result[k] = ""
			continue
		}
		if s, ok := val.(string); ok {
			result[k] = s
		}
	}
	return result
}

// mapGetBoolMap extracts a map[string]bool from m[key].
func mapGetBoolMap(m map[string]any, key string) map[string]bool {
	v, ok := m[key]
	if !ok {
		return nil
	}
	sub, ok := v.(map[string]any)
	if !ok {
		return nil
	}
	result := make(map[string]bool, len(sub))
	for k, val := range sub {
		if val == nil {
			result[k] = false // the key is written, so it is kept
			continue
		}
		if b, ok := val.(bool); ok {
			result[k] = b
		}
	}
	return result
}

// mapGetDependentRequired extracts a map[string][]string from m[key].
func mapGetDependentRequired(m map[string]any, key string) map[string][]string {
	v, ok := m[key]
	if !ok {
		return nil
	}
	sub, ok := v.(map[string]any)
	if !ok {
		return nil
	}
	result := make(map[string][]string, len(sub))
	for k, val := range sub {
		if val == nil {
			result[k] = nil // the key is written, so it is kept
			continue
		}
		if arr, ok := val.([]any); ok {
			strs := make([]string, 0, len(arr))
			for _, item := range arr {
				if s, ok := item.(string); ok {
					strs = append(strs, s)
				}
			}
			result[k] = strs
		}
	}
	return result
}

// decodeSchemaOrBool decodes a value that can be either a *Schema (map) or a
// bool, as used by Schema.Items, Schema.AdditionalProperties, etc.
func decodeSchemaOrBool(v any) any {
	switch val := v.(type) {
	case map[string]any:
		s := new(Schema)
		s.decodeFromMap(val)
		return s
	case []any:
		// OAS 2.0 tuple validation: items can be an array of schemas.
		//
		// The slice is allocated at full length and written by index, not
		// appended to, so an element this path cannot represent leaves a nil
		// at its own index instead of shifting the rest down. The tuple form
		// is positional: a shift renumbers every later element and silently
		// changes what the document says (#510).
		//
		// A bool becomes the *Schema spelling because []*Schema cannot hold a
		// bare bool.
		schemas := make([]*Schema, len(val))
		for i, elem := range val {
			switch e := elem.(type) {
			case map[string]any:
				s := new(Schema)
				s.decodeFromMap(e)
				schemas[i] = s
			case bool:
				schemas[i] = NewBoolSchema(e)
			}
		}
		return schemas
	default:
		return v // bool, nil, etc.
	}
}

// decodeDiscriminator decodes a value that can be either the OAS 2.0
// bare-string form (`discriminator: petType`) or the OAS 3.0+ object form.
// Anything else yields nil, matching how the generated decoder skips values of
// an unexpected shape.
func decodeDiscriminator(v any) *Discriminator {
	switch val := v.(type) {
	case string:
		return &Discriminator{PropertyName: val, StringForm: true}
	case map[string]any:
		d := new(Discriminator)
		d.decodeFromMap(val)
		return d
	default:
		return nil
	}
}

// decodePaths decodes a map[string]any into a Paths value.
func decodePaths(m map[string]any) Paths {
	if m == nil {
		return nil
	}
	result := make(Paths, len(m))
	for k, v := range m {
		if sub, ok := v.(map[string]any); ok {
			pi := new(PathItem)
			pi.decodeFromMap(sub)
			result[k] = pi
		} else if v == nil {
			result[k] = nil // the key is written, so it is kept
		}
	}
	return result
}

// decodeCallbackMap decodes a `callbacks` object into the two fields that carry
// it, classifying each entry by the presence of a `$ref` key the way the YAML
// and JSON paths do. See [Callback].
func decodeCallbackMap(m map[string]any) (map[string]*Callback, map[string]*Reference) {
	// Allocated whether or not an entry ends up in it, because reaching here
	// means the document carried a `callbacks` key and an empty map is how the
	// other two decode paths report that. Returning nil for an object holding
	// only references, or holding nothing, would make this path the odd one out
	// and would leave a caller unable to tell either from an absent key.
	callbacks := make(map[string]*Callback, len(m))
	var refs map[string]*Reference
	for k, v := range m {
		vm, ok := v.(map[string]any)
		if !ok {
			if v == nil {
				callbacks[k] = nil // the key is written, so it is kept
			}
			continue
		}
		if _, isRef := vm[jsonKeyRef]; isRef {
			ref := new(Reference)
			ref.decodeFromMap(vm)
			if refs == nil {
				refs = make(map[string]*Reference)
			}
			refs[k] = ref
			continue
		}
		callbacks[k] = decodeCallback(vm)
	}
	return callbacks, refs
}

// decodeCallback decodes a map[string]any into a Callback value.
func decodeCallback(m map[string]any) *Callback {
	if m == nil {
		return nil
	}
	cb := make(Callback, len(m))
	for k, v := range m {
		if sub, ok := v.(map[string]any); ok {
			pi := new(PathItem)
			pi.decodeFromMap(sub)
			cb[k] = pi
		} else if v == nil {
			cb[k] = nil // the key is written, so it is kept
		}
	}
	return &cb
}

// decodeSecurityRequirements decodes a []any into []SecurityRequirement.
func decodeSecurityRequirements(arr []any) []SecurityRequirement {
	if arr == nil {
		return nil
	}
	result := make([]SecurityRequirement, 0, len(arr))
	for _, item := range arr {
		if im, ok := item.(map[string]any); ok {
			sr := make(SecurityRequirement, len(im))
			for sk, sv := range im {
				if sv == nil {
					sr[sk] = nil // still requires the scheme
					continue
				}
				if sarr, ok := sv.([]any); ok {
					strs := make([]string, 0, len(sarr))
					for _, s := range sarr {
						if str, ok := s.(string); ok {
							strs = append(strs, str)
						}
					}
					sr[sk] = strs
				}
			}
			result = append(result, sr)
		} else if item == nil {
			// An entry written with no value is a requirement naming no scheme,
			// which makes authentication optional. Leaving it out would make
			// the requirements after it mandatory.
			result = append(result, nil)
		}
	}
	return result
}

// isExtensionKey returns true if the key starts with "x-".
func isExtensionKey(key string) bool {
	return httputil.IsExtensionKey(key)
}
