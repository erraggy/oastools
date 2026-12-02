package httpvalidator

import (
	"encoding"
	"fmt"
	"math"
	"math/big"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/internal/stringutil"
	"github.com/erraggy/oastools/parser"
	"maps"
	"slices"
	"strconv"
	"unicode/utf8"
)

// SchemaValidator validates data values against OpenAPI schemas.
// It implements a minimal subset of JSON Schema validation suitable for
// validating HTTP request and response bodies.
type SchemaValidator struct {
	// patternCache caches compiled regex patterns (sync.Map[string, *regexp.Regexp])
	patternCache sync.Map

	// patternCount tracks the approximate number of cached patterns for size capping
	patternCount atomic.Int32

	// redactValues controls whether actual values appear in error messages.
	// When true, error messages describe the violation without exposing the value.
	// This should be enabled when validating potentially sensitive data like headers.
	redactValues bool
}

// NewSchemaValidator creates a new SchemaValidator.
func NewSchemaValidator() *SchemaValidator {
	return &SchemaValidator{}
}

// NewRedactingSchemaValidator creates a SchemaValidator that omits actual values
// from error messages. Use this when validating potentially sensitive data like
// HTTP headers that may contain credentials.
func NewRedactingSchemaValidator() *SchemaValidator {
	return &SchemaValidator{
		redactValues: true,
	}
}

// Validate validates data against an OpenAPI schema.
// Returns a slice of validation errors (empty if valid).
func (v *SchemaValidator) Validate(data any, schema *parser.Schema, path string) []ValidationError {
	if schema == nil {
		return nil
	}

	data = jsonShape(data)
	var errors []ValidationError

	// null is a value like any other: type decides whether it is admitted (3.0
	// widens that with nullable), then enum and composition apply to it.
	if data != nil || !schema.Nullable {
		errors = v.validateType(data, schema, path)
		// If type validation failed, skip constraint validation
		if len(errors) > 0 {
			if data == nil {
				errors[0].Message = "value cannot be null"
			}
			return errors
		}
	}

	// Validate constraints based on data type
	switch d := data.(type) {
	case string:
		errors = append(errors, v.validateString(d, schema, path)...)
	case float32, float64, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		errors = append(errors, v.validateNumber(d, schema, path)...)
	case bool:
		// No additional constraints for boolean
	case []any:
		errors = append(errors, v.validateArray(d, schema, path)...)
	case map[string]any:
		errors = append(errors, v.validateObject(d, schema, path)...)
	}

	// Validate enum
	if len(schema.Enum) > 0 {
		errors = append(errors, v.validateEnum(data, schema, path)...)
	}

	// Validate composition (allOf, anyOf, oneOf)
	errors = append(errors, v.validateComposition(data, schema, path)...)

	return errors
}

// validateType validates that the data matches the schema type(s).
func (v *SchemaValidator) validateType(data any, schema *parser.Schema, path string) []ValidationError {
	types := getSchemaTypes(schema)
	if len(types) == 0 {
		// No type specified, any type is valid
		return nil
	}

	dataType := getDataType(data)

	fractional := false
	for _, schemaType := range types {
		if typeMatches(dataType, schemaType) {
			// Additional check: if schema expects integer but data is a float64,
			// verify it has no fractional part
			if schemaType == "integer" && dataType == "number" {
				// Trunc rather than an int64 round trip, which a large value overflows.
				if n := reflect.ValueOf(data); n.CanFloat() &&
					(math.IsInf(n.Float(), 0) || n.Float() != math.Trunc(n.Float())) {
					fractional = true
					continue // another type in the list may still admit it
				}
			}
			return nil
		}
	}

	if fractional {
		msg := "value must be an integer"
		if !v.redactValues {
			msg = fmt.Sprintf("value must be an integer, got %v", data)
		}
		return []ValidationError{{Path: path, Message: msg, Severity: SeverityError}}
	}

	return []ValidationError{{
		Path:     path,
		Message:  fmt.Sprintf("expected type %s but got %s", strings.Join(types, " or "), dataType),
		Severity: SeverityError,
	}}
}

// validateString validates string-specific constraints.
func (v *SchemaValidator) validateString(s string, schema *parser.Schema, path string) []ValidationError {
	var errors []ValidationError

	// JSON Schema counts characters, not bytes.
	var length int
	if schema.MinLength != nil || schema.MaxLength != nil {
		length = utf8.RuneCountInString(s)
	}

	// minLength
	if schema.MinLength != nil && length < *schema.MinLength {
		errors = append(errors, ValidationError{
			Path:     path,
			Message:  fmt.Sprintf("string length %d is less than minimum %d", length, *schema.MinLength),
			Severity: SeverityError,
		})
	}

	// maxLength
	if schema.MaxLength != nil && length > *schema.MaxLength {
		errors = append(errors, ValidationError{
			Path:     path,
			Message:  fmt.Sprintf("string length %d exceeds maximum %d", length, *schema.MaxLength),
			Severity: SeverityError,
		})
	}

	// pattern
	if schema.Pattern != "" {
		matched, err := v.matchPattern(schema.Pattern, s)
		if err != nil {
			errors = append(errors, ValidationError{
				Path:     path,
				Message:  fmt.Sprintf("invalid pattern %q: %v", schema.Pattern, err),
				Severity: SeverityError,
			})
		} else if !matched {
			errors = append(errors, ValidationError{
				Path:     path,
				Message:  fmt.Sprintf("string does not match pattern %q", schema.Pattern),
				Severity: SeverityError,
			})
		}
	}

	// format (basic validation for common formats)
	if schema.Format != "" {
		errors = append(errors, v.validateFormat(s, schema.Format, path)...)
	}

	return errors
}

// validateNumber validates numeric constraints.
func (v *SchemaValidator) validateNumber(n any, schema *parser.Schema, path string) []ValidationError {
	// A type-only schema costs nothing more, however many numbers it types.
	// OAS 3.1 gives an exclusive bound as a number of its own; nil here for the
	// 3.0 boolean form, which qualifies minimum or maximum instead.
	var above, below *big.Float
	if schema.ExclusiveMinimum != nil {
		above = exactNumber(schema.ExclusiveMinimum)
	}
	if schema.ExclusiveMaximum != nil {
		below = exactNumber(schema.ExclusiveMaximum)
	}
	if schema.Minimum == nil && schema.Maximum == nil && schema.MultipleOf == nil &&
		above == nil && below == nil {
		return nil
	}

	var errors []ValidationError

	// Named in messages after "value", and left out when redacting.
	shown := ""
	if !v.redactValues {
		shown = fmt.Sprintf(" %v", n)
	}

	// Compared without rounding: a large integer has no float64 of its own.
	// order is nil for NaN, which no bound rejects.
	var exact *big.Float
	if schema.Minimum != nil || schema.Maximum != nil || above != nil || below != nil {
		exact = exactNumber(n)
	}
	order := func(bound float64) (int, bool) {
		if exact == nil || math.IsNaN(bound) {
			return 0, false
		}
		return exact.Cmp(big.NewFloat(bound)), true
	}

	// minimum
	if schema.Minimum != nil {
		excl := isExclusiveMinimum(schema)
		cmp, ok := order(*schema.Minimum)
		if ok && excl && cmp <= 0 {
			errors = append(errors, ValidationError{
				Path:     path,
				Message:  fmt.Sprintf("value%s must be greater than %v", shown, *schema.Minimum),
				Severity: SeverityError,
			})
		} else if ok && !excl && cmp < 0 {
			errors = append(errors, ValidationError{
				Path:     path,
				Message:  fmt.Sprintf("value%s is less than minimum %v", shown, *schema.Minimum),
				Severity: SeverityError,
			})
		}
	}

	// maximum
	if schema.Maximum != nil {
		excl := isExclusiveMaximum(schema)
		cmp, ok := order(*schema.Maximum)
		if ok && excl && cmp >= 0 {
			errors = append(errors, ValidationError{
				Path:     path,
				Message:  fmt.Sprintf("value%s must be less than %v", shown, *schema.Maximum),
				Severity: SeverityError,
			})
		} else if ok && !excl && cmp > 0 {
			errors = append(errors, ValidationError{
				Path:     path,
				Message:  fmt.Sprintf("value%s exceeds maximum %v", shown, *schema.Maximum),
				Severity: SeverityError,
			})
		}
	}

	if exact != nil && above != nil && exact.Cmp(above) <= 0 {
		errors = append(errors, ValidationError{
			Path:     path,
			Message:  fmt.Sprintf("value%s must be greater than %v", shown, schema.ExclusiveMinimum),
			Severity: SeverityError,
		})
	}
	if exact != nil && below != nil && exact.Cmp(below) >= 0 {
		errors = append(errors, ValidationError{
			Path:     path,
			Message:  fmt.Sprintf("value%s must be less than %v", shown, schema.ExclusiveMaximum),
			Severity: SeverityError,
		})
	}

	// multipleOf
	if schema.MultipleOf != nil && *schema.MultipleOf != 0 {
		if !isMultipleOf(n, *schema.MultipleOf) {
			errors = append(errors, ValidationError{
				Path:     path,
				Message:  fmt.Sprintf("value%s is not a multiple of %v", shown, *schema.MultipleOf),
				Severity: SeverityError,
			})
		}
	}

	return errors
}

// validateArray validates array-specific constraints.
func (v *SchemaValidator) validateArray(arr []any, schema *parser.Schema, path string) []ValidationError {
	var errors []ValidationError

	// minItems
	if schema.MinItems != nil && len(arr) < *schema.MinItems {
		errors = append(errors, ValidationError{
			Path:     path,
			Message:  fmt.Sprintf("array has %d items, minimum is %d", len(arr), *schema.MinItems),
			Severity: SeverityError,
		})
	}

	// maxItems
	if schema.MaxItems != nil && len(arr) > *schema.MaxItems {
		errors = append(errors, ValidationError{
			Path:     path,
			Message:  fmt.Sprintf("array has %d items, maximum is %d", len(arr), *schema.MaxItems),
			Severity: SeverityError,
		})
	}

	// uniqueItems
	if schema.UniqueItems && hasDuplicates(arr) {
		errors = append(errors, ValidationError{
			Path:     path,
			Message:  "array items must be unique",
			Severity: SeverityError,
		})
	}

	// items schema: the single-schema form constrains every element, while the
	// OAS 2.0 tuple form constrains each position by the schema at its own
	// index and hands the positions past its end to additionalItems.
	for i, item := range arr {
		itemSchema := itemSchemaAt(schema, i)
		if itemSchema == nil {
			continue
		}
		itemPath := fmt.Sprintf("%s[%d]", path, i)
		errors = append(errors, v.Validate(item, itemSchema, itemPath)...)
	}

	// additionalItems: false caps the array at the length of the tuple. The
	// schema form is applied per position by the loop above, and both forms are
	// meaningless without a tuple, since the single-schema form already
	// constrains every element.
	if tuple, ok := schemautil.SchemaTuple(schema.Items); ok && len(arr) > len(tuple) {
		if allowed, ok := schema.AdditionalItems.(bool); ok && !allowed {
			errors = append(errors, ValidationError{
				Path:     path,
				Message:  fmt.Sprintf("array has %d items, additionalItems is false so the maximum is %d", len(arr), len(tuple)),
				Severity: SeverityError,
			})
		}
	}

	return errors
}

// validateObject validates object-specific constraints.
func (v *SchemaValidator) validateObject(obj map[string]any, schema *parser.Schema, path string) []ValidationError {
	var errors []ValidationError

	// required properties
	for _, req := range schema.Required {
		if _, exists := obj[req]; !exists {
			errors = append(errors, ValidationError{
				Path:     path + "." + req,
				Message:  fmt.Sprintf("required property %q is missing", req),
				Severity: SeverityError,
			})
		}
	}

	// minProperties
	if schema.MinProperties != nil && len(obj) < *schema.MinProperties {
		errors = append(errors, ValidationError{
			Path:     path,
			Message:  fmt.Sprintf("object has %d properties, minimum is %d", len(obj), *schema.MinProperties),
			Severity: SeverityError,
		})
	}

	// maxProperties
	if schema.MaxProperties != nil && len(obj) > *schema.MaxProperties {
		errors = append(errors, ValidationError{
			Path:     path,
			Message:  fmt.Sprintf("object has %d properties, maximum is %d", len(obj), *schema.MaxProperties),
			Severity: SeverityError,
		})
	}

	// property schemas
	for name, value := range obj {
		if propSchema, ok := schema.Properties[name]; ok {
			propPath := path + "." + name
			errors = append(errors, v.Validate(value, propSchema, propPath)...)
		}
	}

	// additionalProperties enforcement
	if allowed, ok := schema.AdditionalProperties.(bool); ok && !allowed {
		for name := range obj {
			if _, defined := schema.Properties[name]; !defined {
				// The name comes from the value, so redaction covers it too.
				at, msg := path, "additional property is not allowed"
				if !v.redactValues {
					at, msg = path+"."+name, fmt.Sprintf("additional property %q is not allowed", name)
				}
				errors = append(errors, ValidationError{
					Path:     at,
					Message:  msg,
					Severity: SeverityError,
				})
			}
		}
	}

	return errors
}

// jsonShape returns v as the type a JSON decoder would give back for it, so that
// a named type, a typed slice or a typed map is held to the same constraints as
// the plain value, and a nil slice, map or pointer is null. A byte slice is left
// alone, since JSON writes it as a string. Only the outer value is converted;
// its members are converted when reached.
func jsonShape(v any) any {
	switch x := v.(type) {
	case nil, string, bool, float32, float64, int, int8, int16, int32, int64,
		uint, uint8, uint16, uint32, uint64:
		return v
	case []any:
		if x == nil {
			return nil
		}
		return v
	case map[string]any:
		if x == nil {
			return nil
		}
		return v
	}

	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.String:
		return rv.String()
	case reflect.Bool:
		return rv.Bool()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return rv.Int()
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return rv.Uint()
	case reflect.Float32:
		return float32(rv.Float())
	case reflect.Float64:
		return rv.Float()
	case reflect.Pointer:
		if rv.IsNil() {
			return nil
		}
	case reflect.Slice:
		if rv.IsNil() {
			return nil
		}
		// An array of bytes, unlike a slice of them, is written as an array.
		if rv.Type().Elem().Kind() == reflect.Uint8 {
			return v
		}
		return jsonArray(rv)
	case reflect.Array:
		return jsonArray(rv)
	case reflect.Map:
		if rv.IsNil() {
			return nil
		}
		out := make(map[string]any, rv.Len())
		for iter := rv.MapRange(); iter.Next(); {
			name, ok := jsonName(iter.Key())
			if !ok {
				return v
			}
			out[name] = iter.Value().Interface()
		}
		return out
	}
	return v
}

// jsonArray returns the elements of a slice or array value.
func jsonArray(rv reflect.Value) []any {
	out := make([]any, rv.Len())
	for i := range out {
		out[i] = rv.Index(i).Interface()
	}
	return out
}

// jsonName returns the member name JSON writes for a map key, if it can write it.
func jsonName(key reflect.Value) (string, bool) {
	if key.Kind() == reflect.String {
		return key.String(), true
	}
	if m, ok := key.Interface().(encoding.TextMarshaler); ok {
		// A nil pointer key is written as "", and its method may not accept it.
		if p := reflect.ValueOf(m); p.Kind() == reflect.Pointer && p.IsNil() {
			return "", true
		}
		text, err := m.MarshalText()
		return string(text), err == nil
	}
	switch key.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.FormatInt(key.Int(), 10), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return strconv.FormatUint(key.Uint(), 10), true
	}
	return "", false
}

// jsonEqual reports whether a and b are the same JSON value. Numbers compare by
// value at any depth, since a decoded enum member and a request value need not
// share a Go type.
func jsonEqual(a, b any) bool {
	if x, y := exactNumber(a), exactNumber(b); x != nil && y != nil {
		return x.Cmp(y) == 0
	}
	a, b = jsonShape(a), jsonShape(b)
	switch x := a.(type) {
	case []any:
		y, ok := b.([]any)
		return ok && slices.EqualFunc(x, y, jsonEqual)
	case map[string]any:
		y, ok := b.(map[string]any)
		return ok && maps.EqualFunc(x, y, jsonEqual)
	}
	return reflect.DeepEqual(a, b)
}

// exactNumber returns v without rounding, or nil when v is not a number.
func exactNumber(v any) *big.Float {
	rv := reflect.ValueOf(v)
	switch {
	case rv.CanInt():
		return new(big.Float).SetInt64(rv.Int())
	case rv.CanUint():
		return new(big.Float).SetUint64(rv.Uint())
	case rv.CanFloat() && !math.IsNaN(rv.Float()):
		return big.NewFloat(rv.Float())
	}
	return nil
}

// isMultipleOf reports whether n divides exactly by divisor. A float is read as
// the shortest decimal that spells it, the number a JSON document most likely
// wrote, so 0.3 is a multiple of 0.1 and 1e20 is not a multiple of 3. Beyond
// 2^53 a whole number can be written to more digits than that spelling keeps, so
// its exact binary value is accepted too.
func isMultipleOf(n any, divisor float64) bool {
	return divides(decimalRat(divisor), decimalRat(n)) || divides(wholeRat(divisor), wholeRat(n))
}

// divides reports whether x is a whole multiple of divisor.
func divides(divisor, x *big.Rat) bool {
	return x != nil && divisor != nil && divisor.Sign() != 0 && new(big.Rat).Quo(x, divisor).IsInt()
}

// wholeRat returns the exact value of v, or nil when it is not a whole number.
func wholeRat(v any) *big.Rat {
	x := exactNumber(v)
	if x == nil || !x.IsInt() {
		return nil
	}
	r, _ := x.Rat(nil)
	return r
}

// decimalRat returns the number v spells, or nil when v is not a finite number.
func decimalRat(v any) *big.Rat {
	// fmt prints a number in its shortest form, which Rat reads exactly.
	r, ok := new(big.Rat).SetString(fmt.Sprint(v))
	if !ok {
		return nil
	}
	return r
}

// validateEnum validates that the value is one of the allowed enum values.
func (v *SchemaValidator) validateEnum(data any, schema *parser.Schema, path string) []ValidationError {
	for _, allowed := range schema.Enum {
		if jsonEqual(data, allowed) {
			return nil
		}
	}

	msg := "value is not one of the allowed values"
	if !v.redactValues {
		msg = fmt.Sprintf("value %v is not one of the allowed values", data)
	}

	return []ValidationError{{
		Path:     path,
		Message:  msg,
		Severity: SeverityError,
	}}
}

// validateComposition validates allOf, anyOf, oneOf.
func (v *SchemaValidator) validateComposition(data any, schema *parser.Schema, path string) []ValidationError {
	var errors []ValidationError

	// allOf - all schemas must match
	if len(schema.AllOf) > 0 {
		for i, subSchema := range schema.AllOf {
			subErrors := v.Validate(data, subSchema, path)
			if len(subErrors) > 0 {
				errors = append(errors, ValidationError{
					Path:     path,
					Message:  fmt.Sprintf("allOf[%d] validation failed", i),
					Severity: SeverityError,
				})
				errors = append(errors, subErrors...)
			}
		}
	}

	// anyOf - at least one schema must match
	if len(schema.AnyOf) > 0 {
		matched := false
		for _, subSchema := range schema.AnyOf {
			if len(v.Validate(data, subSchema, path)) == 0 {
				matched = true
				break
			}
		}
		if !matched {
			errors = append(errors, ValidationError{
				Path:     path,
				Message:  "value does not match any of the anyOf schemas",
				Severity: SeverityError,
			})
		}
	}

	// oneOf - exactly one schema must match
	if len(schema.OneOf) > 0 {
		matchCount := 0
		for _, subSchema := range schema.OneOf {
			if len(v.Validate(data, subSchema, path)) == 0 {
				matchCount++
			}
		}
		if matchCount == 0 {
			errors = append(errors, ValidationError{
				Path:     path,
				Message:  "value does not match any of the oneOf schemas",
				Severity: SeverityError,
			})
		} else if matchCount > 1 {
			errors = append(errors, ValidationError{
				Path:     path,
				Message:  fmt.Sprintf("value matches %d oneOf schemas, expected exactly 1", matchCount),
				Severity: SeverityError,
			})
		}
	}

	return errors
}

// validateFormat validates common string formats.
func (v *SchemaValidator) validateFormat(s, format, path string) []ValidationError {
	switch format {
	case "email":
		if !isValidEmail(s) {
			msg := "value is not a valid email address"
			if !v.redactValues {
				msg = fmt.Sprintf("%q is not a valid email address", s)
			}
			return []ValidationError{{
				Path:     path,
				Message:  msg,
				Severity: SeverityWarning, // Format validation is typically a warning
			}}
		}
	case "uri", "uri-reference":
		if !isValidURI(s) {
			msg := "value is not a valid URI"
			if !v.redactValues {
				msg = fmt.Sprintf("%q is not a valid URI", s)
			}
			return []ValidationError{{
				Path:     path,
				Message:  msg,
				Severity: SeverityWarning,
			}}
		}
	case "date":
		if !isValidDate(s) {
			msg := "value is not a valid date (expected YYYY-MM-DD)"
			if !v.redactValues {
				msg = fmt.Sprintf("%q is not a valid date (expected YYYY-MM-DD)", s)
			}
			return []ValidationError{{
				Path:     path,
				Message:  msg,
				Severity: SeverityWarning,
			}}
		}
	case "date-time":
		if !isValidDateTime(s) {
			msg := "value is not a valid date-time (expected RFC 3339)"
			if !v.redactValues {
				msg = fmt.Sprintf("%q is not a valid date-time (expected RFC 3339)", s)
			}
			return []ValidationError{{
				Path:     path,
				Message:  msg,
				Severity: SeverityWarning,
			}}
		}
	case "uuid":
		if !isValidUUID(s) {
			msg := "value is not a valid UUID"
			if !v.redactValues {
				msg = fmt.Sprintf("%q is not a valid UUID", s)
			}
			return []ValidationError{{
				Path:     path,
				Message:  msg,
				Severity: SeverityWarning,
			}}
		}
	}
	// Unknown formats are ignored (as per JSON Schema spec)
	return nil
}

// maxPatternCacheSize is the upper bound on cached compiled regex patterns.
// When exceeded, the cache is cleared to prevent unbounded memory growth
// from specs with many unique patterns.
const maxPatternCacheSize = 1000

// matchPattern compiles and matches a regex pattern.
func (v *SchemaValidator) matchPattern(pattern, s string) (bool, error) {
	if cached, ok := v.patternCache.Load(pattern); ok {
		return cached.(*regexp.Regexp).MatchString(s), nil
	}

	re, err := regexp.Compile(pattern)
	if err != nil {
		return false, err
	}

	// Size cap: if cache exceeds limit, clear and start fresh.
	// This prevents unbounded growth from specs with many unique patterns.
	// NOTE: The count check and clear are not atomic — under high concurrency,
	// multiple goroutines may clear simultaneously. This is acceptable because
	// the cache is a performance optimization; worst case is extra recompilation.
	if v.patternCount.Add(1) > maxPatternCacheSize {
		v.patternCache.Range(func(key, _ any) bool {
			v.patternCache.Delete(key)
			return true
		})
		v.patternCount.Store(1)
	}
	v.patternCache.Store(pattern, re)
	return re.MatchString(s), nil
}

// Helper functions

// getSchemaTypes returns the type(s) defined in a schema.
func getSchemaTypes(schema *parser.Schema) []string {
	if schema.Type == nil {
		return nil
	}

	switch t := schema.Type.(type) {
	case string:
		return []string{t}
	case []any:
		types := make([]string, 0, len(t))
		for _, v := range t {
			if s, ok := v.(string); ok {
				types = append(types, s)
			}
		}
		return types
	case []string:
		return t
	}
	return nil
}

// getDataType returns the JSON Schema type of a Go value.
func getDataType(data any) string {
	if data == nil {
		return "null"
	}

	switch data.(type) {
	case string:
		return "string"
	case float64:
		return "number"
	case int, int32, int64, uint, uint32, uint64:
		return "integer"
	case bool:
		return "boolean"
	case []any:
		return "array"
	case map[string]any:
		return "object"
	default:
		rv := reflect.ValueOf(data)
		switch rv.Kind() {
		case reflect.Slice, reflect.Array:
			return "array"
		case reflect.Map:
			return "object"
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
			reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			return "integer"
		case reflect.Float32, reflect.Float64:
			return "number"
		case reflect.String:
			return "string"
		case reflect.Bool:
			return "boolean"
		}
		return "unknown"
	}
}

// typeMatches checks if a data type matches a schema type.
func typeMatches(dataType, schemaType string) bool {
	if dataType == schemaType {
		return true
	}
	// "integer" is a subset of "number"
	if schemaType == "number" && dataType == "integer" {
		return true
	}
	// JSON numbers that are whole numbers can match "integer"
	// This is a common case since JSON only has one number type
	if schemaType == "integer" && dataType == "number" {
		return true // Will be validated for fractional part separately
	}
	return false
}

// isExclusiveMinimum checks if minimum is exclusive.
func isExclusiveMinimum(schema *parser.Schema) bool {
	if schema.ExclusiveMinimum == nil {
		return false
	}
	// OAS 3.0 uses bool, OAS 3.1+ uses number
	if b, ok := schema.ExclusiveMinimum.(bool); ok {
		return b
	}
	// If it's a number, the exclusiveMinimum field itself is the bound
	return false
}

// isExclusiveMaximum checks if maximum is exclusive.
func isExclusiveMaximum(schema *parser.Schema) bool {
	if schema.ExclusiveMaximum == nil {
		return false
	}
	if b, ok := schema.ExclusiveMaximum.(bool); ok {
		return b
	}
	return false
}

// hasDuplicates reports whether two elements are the same JSON value.
func hasDuplicates(arr []any) bool {
	seen := make(map[string]bool) // unsized, as a duplicate may end the scan early
	var key []byte
	for _, item := range arr {
		key = appendJSONKey(key[:0], item)
		if seen[string(key)] {
			return true
		}
		seen[string(key)] = true
	}
	return false
}

// appendJSONKey appends a spelling of v that two values share exactly when
// jsonEqual holds, so duplicates are found without comparing every pair.
func appendJSONKey(key []byte, v any) []byte {
	if n := exactNumber(v); n != nil {
		if n.Sign() == 0 {
			return append(key, '0')
		}
		return n.Append(key, 'p', 0)
	}
	switch x := jsonShape(v).(type) {
	case string:
		return strconv.AppendQuote(key, x)
	case []any:
		key = append(key, '[')
		for _, item := range x {
			key = append(appendJSONKey(key, item), ',')
		}
		return append(key, ']')
	case map[string]any:
		key = append(key, '{')
		for _, name := range slices.Sorted(maps.Keys(x)) {
			key = append(strconv.AppendQuote(key, name), ':')
			key = append(appendJSONKey(key, x[name]), ',')
		}
		return append(key, '}')
	default:
		return fmt.Appendf(key, "%T:%v", x, x)
	}
}

// Format validation helpers

var uuidRegex = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
var dateRegex = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
var dateTimeRegex = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}`)

func isValidEmail(s string) bool {
	return stringutil.IsValidEmail(s)
}

func isValidURI(s string) bool {
	return strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") || strings.Contains(s, "://")
}

func isValidDate(s string) bool {
	return dateRegex.MatchString(s)
}

func isValidDateTime(s string) bool {
	return dateTimeRegex.MatchString(s)
}

func isValidUUID(s string) bool {
	return uuidRegex.MatchString(s)
}
