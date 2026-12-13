package builder

import (
	"cmp"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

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
// Returns a new schema with the tag options applied. A value that is not what
// its key takes is recorded as an error, which fails the build, against field
// of the struct type owner. A time.Duration field also takes a value in
// time.ParseDuration's form, written as the nanoseconds encoding/json sends.
func (b *Builder) applyOASTag(schema *parser.Schema, tag string, owner reflect.Type, field reflect.StructField) *parser.Schema {
	opts := parseOASTag(tag)
	if len(opts) == 0 {
		return schema
	}

	// Create a copy to avoid modifying the original
	result := copySchema(schema)
	// Read before null is admitted, which turns the type into a list from OAS 3.1.
	valueType := soleType(result)

	var faults []*BuilderError
	fault := func(key, value, want string) {
		faults = append(faults, &BuilderError{
			Component: ComponentSchema,
			Path:      describeType(owner) + "." + field.Name,
			Message:   fmt.Sprintf("oas tag: %s value %q is not %s", key, value, want),
		})
	}
	isDuration := valueType == "integer" && derefType(field.Type) == durationType
	typed := func(key, value string) any {
		v, ok := parseTagValue(value, valueType)
		if ok {
			return v
		}
		if isDuration {
			if d, err := time.ParseDuration(value); err == nil {
				return int64(d)
			}
			fault(key, value, "an integer or a duration")
			return v
		}
		fault(key, value, tagTypeNames[valueType])
		return v
	}
	number := func(key, value string) *float64 {
		f, ok := tagNumber(value)
		if ok {
			return &f
		}
		if isDuration {
			if d, err := time.ParseDuration(value); err == nil {
				f = float64(d)
				return &f
			}
			fault(key, value, "a number or a duration")
			return nil
		}
		fault(key, value, tagTypeNames["number"])
		return nil
	}
	count := func(key, value string) *int {
		n, err := strconv.Atoi(value)
		if err != nil || n < 0 {
			fault(key, value, "an integer of 0 or more")
			return nil
		}
		return &n
	}
	flag := func(key, value string) bool {
		if value != "true" && value != "false" {
			fault(key, value, tagTypeNames["boolean"])
		}
		return value == "true"
	}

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
				result.Enum[i] = typed(key, strings.TrimSpace(v))
			}

		case minimumKeyword:
			result.Minimum = number(key, value)

		case "maximum":
			result.Maximum = number(key, value)

		case "minLength":
			result.MinLength = count(key, value)

		case "maxLength":
			result.MaxLength = count(key, value)

		case "pattern":
			result.Pattern = value

		case "minItems":
			result.MinItems = count(key, value)

		case "maxItems":
			result.MaxItems = count(key, value)

		case "readOnly":
			result.ReadOnly = flag(key, value)

		case "writeOnly":
			result.WriteOnly = b.setFlag(result, xWriteOnly, flag(key, value))

		case "deprecated":
			result.Deprecated = b.setFlag(result, xDeprecated, flag(key, value))

		case "example":
			result.Example = typed(key, value)

		case "title":
			result.Title = value

		case defaultKeyword:
			result.Default = typed(key, value)

		case "required", "nullable":
			// Read elsewhere; checked here with the tag's other values.
			flag(key, value)
		}
	}

	// A tag's keys are read in map order, so the errors are put in one order.
	slices.SortFunc(faults, func(x, y *BuilderError) int {
		return cmp.Compare(x.Message, y.Message)
	})
	faults = slices.CompactFunc(faults, func(x, y *BuilderError) bool { return x.Message == y.Message })
	for _, f := range faults {
		b.errors = append(b.errors, f)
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

// copySchema returns a copy of s whose keywords the builder sets can be changed
// without changing s: the type list, enum, required list, extensions and the
// bounds copied below. Everything else s points at is shared.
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
// none or several. It is the type an OAS 2.0 parameter is given and the type a
// tag's values are read as, and picking one of several would be wrong for both.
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

// tagNumber reads a tag's text as a number a document can hold: finite and
// written in decimal. NaN, an infinity and a hexadecimal float have no JSON form.
func tagNumber(value string) (float64, bool) {
	if strings.ContainsAny(value, "xX") {
		return 0, false
	}
	f, err := strconv.ParseFloat(value, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false
	}
	return f, true
}

var durationType = reflect.TypeFor[time.Duration]()

// derefType returns the type t points to, however many pointers deep.
func derefType(t reflect.Type) reflect.Type {
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t
}

// tagTypeNames names, for an error, the types a tag's value is read as.
var tagTypeNames = map[string]string{
	"integer": "an integer",
	"number":  "a number",
	"boolean": "true or false",
}

// parseTagValue reads a tag's value as a value of typ, a schema's sole type. It
// reports false for text that is not an integer, number or boolean when typ is
// one of those. Any other type takes the text as it is.
func parseTagValue(value, typ string) (any, bool) {
	switch typ {
	case "integer":
		if n, err := strconv.ParseInt(value, 10, 64); err == nil {
			return n, true
		}
		// Above the int64 range, where a uint64 field's values still are.
		n, err := strconv.ParseUint(value, 10, 64)
		return n, err == nil
	case "number":
		return tagNumber(value)
	case "boolean":
		switch value {
		case "true":
			return true, true
		case "false":
			return false, true
		}
		return nil, false
	}
	return value, true
}
