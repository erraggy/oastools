package builder

import (
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/parser"
)

// tagConfig holds configuration for tag building.
type tagConfig struct {
	description      string
	externalDocsURL  string
	externalDocsDesc string
}

// TagOption configures a tag.
type TagOption func(*tagConfig)

// WithTagDescription sets the tag description.
func WithTagDescription(desc string) TagOption {
	return func(cfg *tagConfig) {
		cfg.description = desc
	}
}

// WithTagExternalDocs sets the external documentation for a tag.
func WithTagExternalDocs(url, description string) TagOption {
	return func(cfg *tagConfig) {
		cfg.externalDocsURL = url
		cfg.externalDocsDesc = description
	}
}

// copyPtr creates a copy of a pointer value.
// Returns nil if src is nil, otherwise returns a new pointer to a copy of the value.
func copyPtr[T any](src *T) *T {
	if src == nil {
		return nil
	}
	v := *src
	return &v
}

// parseJSONTag parses a struct field's json tag.
// Returns the field name and options (like "omitempty").
func parseJSONTag(tag string) (name string, opts []string) {
	if tag == "" {
		return "", nil
	}

	parts := strings.Split(tag, ",")
	name = parts[0]
	if len(parts) > 1 {
		opts = parts[1:]
	}
	return name, opts
}

// hasOmitempty checks if json tag options include omitempty.
func hasOmitempty(opts []string) bool {
	return slices.Contains(opts, "omitempty")
}

// isFieldRequired determines if a struct field should be marked as required.
// Rules:
//  1. Non-pointer fields without omitempty are required
//  2. Fields with oas:"required=true" are explicitly required
//  3. Fields with oas:"required=false" are explicitly optional
//  4. Pointer fields are optional by default
func isFieldRequired(field reflect.StructField, jsonOpts []string) bool {
	// Check for explicit required setting in oas tag
	oasTag := field.Tag.Get("oas")
	if oasTag != "" {
		opts := parseOASTag(oasTag)
		if val, ok := opts["required"]; ok {
			return val == "true"
		}
	}

	// Pointer fields are optional by default
	if field.Type.Kind() == reflect.Pointer {
		return false
	}

	// Non-pointer fields without omitempty are required
	return !hasOmitempty(jsonOpts)
}

// parseOASTag parses the oas struct tag into a map of key-value pairs.
// Supports formats like: oas:"description=User ID,minLength=1,maxLength=100"
func parseOASTag(tag string) map[string]string {
	result := make(map[string]string)
	if tag == "" {
		return result
	}

	for part := range strings.SplitSeq(tag, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}

		// Handle key=value pairs
		if idx := strings.Index(part, "="); idx > 0 {
			key := strings.TrimSpace(part[:idx])
			value := strings.TrimSpace(part[idx+1:])
			result[key] = value
		} else {
			// Handle boolean flags (e.g., "deprecated" without =true)
			result[part] = "true"
		}
	}

	return result
}

// applyOASTag applies oas tag options to a schema, spelled for b's version.
// Returns a new schema with the tag options applied.
func (b *Builder) applyOASTag(schema *parser.Schema, tag string) *parser.Schema {
	opts := parseOASTag(tag)
	if len(opts) == 0 {
		return schema
	}

	// Create a copy to avoid modifying the original
	result := copySchema(schema)
	// Read before null is admitted, which turns the type into a list from OAS 3.1.
	valueType := soleType(result)

	for key, value := range opts {
		switch key {
		case "description":
			result.Description = value

		case "format":
			result.Format = value

		case "enum":
			// Parse pipe-separated enum values
			enumValues := strings.Split(value, "|")
			result.Enum = make([]any, len(enumValues))
			for i, v := range enumValues {
				result.Enum[i] = parseTagValue(strings.TrimSpace(v), valueType)
			}

		case minimumKeyword:
			if f, err := strconv.ParseFloat(value, 64); err == nil {
				result.Minimum = &f
			}

		case "maximum":
			if f, err := strconv.ParseFloat(value, 64); err == nil {
				result.Maximum = &f
			}

		case "minLength":
			if n, err := strconv.Atoi(value); err == nil {
				result.MinLength = &n
			}

		case "maxLength":
			if n, err := strconv.Atoi(value); err == nil {
				result.MaxLength = &n
			}

		case "pattern":
			result.Pattern = value

		case "minItems":
			if n, err := strconv.Atoi(value); err == nil {
				result.MinItems = &n
			}

		case "maxItems":
			if n, err := strconv.Atoi(value); err == nil {
				result.MaxItems = &n
			}

		case "readOnly":
			result.ReadOnly = value == "true"

		case "writeOnly":
			result.WriteOnly = b.setFlag(result, "x-write-only", value == "true")

		case "deprecated":
			result.Deprecated = b.setFlag(result, "x-deprecated", value == "true")

		case "example":
			result.Example = parseTagValue(value, valueType)

		case "title":
			result.Title = value

		case defaultKeyword:
			result.Default = parseTagValue(value, valueType)
		}
	}

	// Applied last: admitting null changes the type the values above are read by.
	nullable, written := opts["nullable"]
	if nullable == "true" {
		b.admitNull(result)
		return result
	}
	if written {
		excludeNull(result)
	}
	b.wrapRef(result)

	return result
}

// setFlag returns the value for a boolean keyword OAS 2.0 lacks. At OAS 2.0 that
// is always false, and a true flag is written to s as the extension instead.
func (b *Builder) setFlag(s *parser.Schema, extension string, on bool) bool {
	if b.version != parser.OASVersion20 {
		return on
	}
	if on {
		if s.Extra == nil {
			s.Extra = make(map[string]any, 1)
		}
		s.Extra[extension] = true
	}
	return false
}

// copySchema returns a copy of s that can be changed at the top level without
// changing s: its type list, enum, required list, extensions and bounds are
// copied too. Subschemas are shared.
func copySchema(s *parser.Schema) *parser.Schema {
	if s == nil {
		return nil
	}

	result := *s
	switch t := s.Type.(type) {
	case []any:
		result.Type = slices.Clone(t)
	case []string:
		result.Type = slices.Clone(t)
	}
	result.Enum = slices.Clone(s.Enum)
	result.Required = slices.Clone(s.Required)
	result.Extra = parser.DeepCopyExtensions(s.Extra)

	result.Minimum = copyPtr(s.Minimum)
	result.Maximum = copyPtr(s.Maximum)
	result.MinLength = copyPtr(s.MinLength)
	result.MaxLength = copyPtr(s.MaxLength)
	result.MinItems = copyPtr(s.MinItems)
	result.MaxItems = copyPtr(s.MaxItems)
	result.MinProperties = copyPtr(s.MinProperties)
	result.MaxProperties = copyPtr(s.MaxProperties)
	result.MultipleOf = copyPtr(s.MultipleOf)

	return &result
}

// soleType returns the one type a schema names beside null, or "" when it names
// none or several. OAS 2.0 holds a single type, and picking one of several
// would reject values the schema admits.
func soleType(schema *parser.Schema) string {
	if schema == nil {
		return ""
	}
	if t, ok := schema.Type.(string); ok {
		if t == "null" {
			return ""
		}
		return t
	}
	var found string
	for _, t := range schemautil.GetSchemaTypes(schema) {
		if t == "null" || t == found {
			continue
		}
		if found != "" {
			return ""
		}
		found = t
	}
	return found
}

// parseTagValue reads a tag's value as a value of typ, a schema's sole type: an
// integer, number or boolean when it parses as one, and the text otherwise.
func parseTagValue(value, typ string) any {
	switch typ {
	case "integer":
		if n, err := strconv.ParseInt(value, 10, 64); err == nil {
			return n
		}
	case "number":
		if f, err := strconv.ParseFloat(value, 64); err == nil {
			return f
		}
	case "boolean":
		switch value {
		case "true":
			return true
		case "false":
			return false
		}
	}

	return value
}
