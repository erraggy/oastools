package httpvalidator

import (
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"unicode/utf8"

	"github.com/erraggy/oastools/internal/equalutil"
	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/internal/stringutil"
	"github.com/erraggy/oastools/parser"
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

	// xNullable makes `x-nullable: true` admit null. The Validator sets it for an
	// OAS 2.0 document, which has no keyword for null.
	xNullable bool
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
// Returns a slice of validation errors (empty if valid), ordered by path (an
// array index by its number), then message.
//
// A json.Number is validated as the number its text spells: a whole number
// exactly where an int64 or a uint64 holds it, and otherwise the nearest
// float64. One with no such reading is the only error returned, under any
// schema, wherever it is in the slices and maps of data: text that is no JSON
// number, a number past the range of a float64, and a fraction whose nearest
// float64 is a whole number (1.00000000000000000001).
func (v *SchemaValidator) Validate(data any, schema *parser.Schema, path string) []ValidationError {
	if schema == nil {
		return nil
	}
	if n, at, found := equalutil.UnreadNumber(data); found {
		// A key of the data is a value too, so redaction leaves where out.
		for _, step := range at {
			if v.redactValues {
				break
			}
			if index, ok := step.(int); ok {
				path += "[" + strconv.Itoa(index) + "]"
			} else {
				path += "." + step.(string)
			}
		}
		return []ValidationError{{Path: path, Message: v.unreadNumberMessage(n), Severity: SeverityError}}
	}
	errors := v.validate(data, schema, path)
	sortIssues(errors)
	return errors
}

// validate is Validate without the ordering, which the outermost call applies
// once.
func (v *SchemaValidator) validate(data any, schema *parser.Schema, path string) []ValidationError {
	if schema == nil {
		return nil
	}
	// A boolean schema has no keywords: true admits any value and false none.
	if admits, ok := schema.IsBool(); ok {
		if admits {
			return nil
		}
		return []ValidationError{{Path: path, Message: "no value is allowed by the schema false", Severity: SeverityError}}
	}

	data = equalutil.JSONShape(data)
	var errors []ValidationError

	// An OAS 2.0 schema has only x-nullable to admit null with, so it admits null
	// whatever else the schema says, short of an enum that leaves null out.
	if data == nil && v.xNullable && schemautil.HasNullableExtension(schema) {
		if len(schema.Enum) > 0 {
			return v.validateEnum(data, schema, path)
		}
		return nil
	}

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

// unreadBound reports an exclusive bound that a schema built in Go holds as a
// json.Number no number is read from. Such a bound orders against nothing, so
// passed over it would admit every value. The text is the schema's, not a
// value's, so it is named whatever the redaction. The error is critical, which
// is how allOf, anyOf and oneOf tell a keyword that could not be applied from
// a branch that did not match (see unapplied).
func unreadBound(keyword string, bound any) (message string, unread bool) {
	n, spelled := bound.(json.Number)
	if !spelled || equalutil.ExactNumber(n) != nil {
		return "", false
	}
	return keyword + " " + strconv.Quote(string(n)) + " cannot be read as a number", true
}

// unreadNumberMessage says why a json.Number was not validated, naming it
// unless values are redacted.
func (v *SchemaValidator) unreadNumberMessage(n json.Number) string {
	name := ""
	if !v.redactValues {
		name = " " + strconv.Quote(string(n))
	}
	if !equalutil.IsJSONNumber(string(n)) {
		return fmt.Sprintf("json.Number%s is not a JSON number", name)
	}
	return fmt.Sprintf("json.Number%s cannot be validated: it is past the range of a float64, or rounding it to one would make a fraction a whole number", name)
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
	if schema.Minimum == nil && schema.Maximum == nil && schema.MultipleOf == nil &&
		schema.ExclusiveMinimum == nil && schema.ExclusiveMaximum == nil {
		return nil
	}

	var errors []ValidationError

	// shown names the value in messages after "value", and is empty when
	// redacting. It is spelled only for a message, since a valid number has none.
	shown := func() string {
		if v.redactValues {
			return ""
		}
		return fmt.Sprintf(" %v", n)
	}

	// Each bound is compared without rounding: a large integer has no float64 of
	// its own. ok is false for NaN, which no bound rejects.

	// minimum
	if schema.Minimum != nil {
		excl := isExclusiveMinimum(schema)
		cmp, ok := compareToBound(n, *schema.Minimum)
		if ok && excl && cmp <= 0 {
			errors = append(errors, ValidationError{
				Path:     path,
				Message:  fmt.Sprintf("value%s must be greater than %v", shown(), *schema.Minimum),
				Severity: SeverityError,
			})
		} else if ok && !excl && cmp < 0 {
			errors = append(errors, ValidationError{
				Path:     path,
				Message:  fmt.Sprintf("value%s is less than minimum %v", shown(), *schema.Minimum),
				Severity: SeverityError,
			})
		}
	}

	// maximum
	if schema.Maximum != nil {
		excl := isExclusiveMaximum(schema)
		cmp, ok := compareToBound(n, *schema.Maximum)
		if ok && excl && cmp >= 0 {
			errors = append(errors, ValidationError{
				Path:     path,
				Message:  fmt.Sprintf("value%s must be less than %v", shown(), *schema.Maximum),
				Severity: SeverityError,
			})
		} else if ok && !excl && cmp > 0 {
			errors = append(errors, ValidationError{
				Path:     path,
				Message:  fmt.Sprintf("value%s exceeds maximum %v", shown(), *schema.Maximum),
				Severity: SeverityError,
			})
		}
	}

	// OAS 3.1 gives an exclusive bound as a number of its own. The 3.0 boolean
	// form, which qualifies minimum or maximum instead, is no number, so it
	// orders nothing here.
	if schema.ExclusiveMinimum != nil {
		if message, unread := unreadBound("exclusiveMinimum", schema.ExclusiveMinimum); unread {
			errors = append(errors, ValidationError{Path: path, Message: message, Severity: SeverityCritical})
		} else if cmp, ok := compareNumbers(n, schema.ExclusiveMinimum); ok && cmp <= 0 {
			errors = append(errors, ValidationError{
				Path:     path,
				Message:  fmt.Sprintf("value%s must be greater than %v", shown(), schema.ExclusiveMinimum),
				Severity: SeverityError,
			})
		}
	}
	if schema.ExclusiveMaximum != nil {
		if message, unread := unreadBound("exclusiveMaximum", schema.ExclusiveMaximum); unread {
			errors = append(errors, ValidationError{Path: path, Message: message, Severity: SeverityCritical})
		} else if cmp, ok := compareNumbers(n, schema.ExclusiveMaximum); ok && cmp >= 0 {
			errors = append(errors, ValidationError{
				Path:     path,
				Message:  fmt.Sprintf("value%s must be less than %v", shown(), schema.ExclusiveMaximum),
				Severity: SeverityError,
			})
		}
	}

	// multipleOf
	if schema.MultipleOf != nil && *schema.MultipleOf != 0 {
		if !isMultipleOf(n, *schema.MultipleOf) {
			errors = append(errors, ValidationError{
				Path:     path,
				Message:  fmt.Sprintf("value%s is not a multiple of %v", shown(), *schema.MultipleOf),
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
	// Each element's path is path[i], spelled in one buffer that keeps path.
	var itemPath []byte
	for i, item := range arr {
		itemSchema := itemSchemaAt(schema, i)
		if itemSchema == nil {
			continue
		}
		if itemPath == nil {
			// Room for path, the brackets and the digits of the last index.
			size := len(path) + 3
			for last := len(arr) - 1; last >= 10; last /= 10 {
				size++
			}
			itemPath = append(make([]byte, 0, size), path...)
		}
		itemPath = append(strconv.AppendInt(append(itemPath[:len(path)], '['), int64(i), 10), ']')
		errors = append(errors, v.validate(item, itemSchema, string(itemPath))...)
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
			errors = append(errors, v.validate(value, propSchema, propPath)...)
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

// isMultipleOf reports whether n divides exactly by divisor. A float is read as
// the shortest decimal that spells it, the number a JSON document most likely
// wrote, so 0.3 is a multiple of 0.1 and 1e20 is not a multiple of 3. Beyond
// 2^53 a whole number can be written to more digits than that spelling keeps, so
// its exact binary value is accepted too.
func isMultipleOf(n any, divisor float64) bool {
	if multiple, decided := decimalMultiple(n, divisor); decided {
		return multiple
	}
	return divides(decimalRat(divisor), decimalRat(n)) || divides(wholeRat(divisor), wholeRat(n))
}

// divides reports whether x is a whole multiple of divisor.
func divides(divisor, x *big.Rat) bool {
	return x != nil && divisor != nil && divisor.Sign() != 0 && new(big.Rat).Quo(x, divisor).IsInt()
}

// wholeRat returns the exact value of v, or nil when it is not a whole number.
func wholeRat(v any) *big.Rat {
	x := equalutil.ExactNumber(v)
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
		if equalutil.JSONEqual(data, allowed) {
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

// unapplied reports whether a branch matches once the keywords that could not
// be applied are left out (see unreadBound), and returns the errors that name
// those keywords. A composition counts such a branch as matching and reports
// the errors beside its verdict, since the verdict rests on them. A branch that
// fails some other keyword fails either way, and its errors are not returned.
func unapplied(branch []ValidationError) (critical []ValidationError, matches bool) {
	for _, e := range branch {
		if e.Severity != SeverityCritical {
			return nil, false
		}
	}
	return branch, true
}

// appendNew appends each of more that errors does not hold yet, so that two
// branches naming one keyword at one path report it once.
func appendNew(errors, more []ValidationError) []ValidationError {
	for _, e := range more {
		if !slices.ContainsFunc(errors, func(held ValidationError) bool {
			return held.Path == e.Path && held.Message == e.Message && held.Severity == e.Severity
		}) {
			errors = append(errors, e)
		}
	}
	return errors
}

// validateComposition validates allOf, anyOf, oneOf.
func (v *SchemaValidator) validateComposition(data any, schema *parser.Schema, path string) []ValidationError {
	var errors []ValidationError

	// allOf - all schemas must match
	if len(schema.AllOf) > 0 {
		for i, subSchema := range schema.AllOf {
			subErrors := v.validate(data, subSchema, path)
			if _, matches := unapplied(subErrors); !matches {
				errors = append(errors, ValidationError{
					Path:     path,
					Message:  fmt.Sprintf("allOf[%d] validation failed", i),
					Severity: SeverityError,
				})
			}
			errors = append(errors, subErrors...)
		}
	}

	// anyOf - at least one schema must match
	if anyOf := schemautil.Members(schema.AnyOf); len(anyOf) > 0 {
		// A branch that matches with nothing left out settles it, whatever came
		// before, so the order of the branches does not decide what is reported.
		matched := false
		var leftOut []ValidationError
		for _, subSchema := range anyOf {
			critical, matches := unapplied(v.validate(data, subSchema, path))
			if !matches {
				continue
			}
			matched = true
			if len(critical) == 0 {
				leftOut = nil
				break
			}
			leftOut = appendNew(leftOut, critical)
		}
		errors = append(errors, leftOut...)
		if !matched {
			errors = append(errors, ValidationError{
				Path:     path,
				Message:  "value does not match any of the anyOf schemas",
				Severity: SeverityError,
			})
		}
	}

	// oneOf - exactly one schema must match
	if oneOf := schemautil.Members(schema.OneOf); len(oneOf) > 0 {
		matchCount := 0
		for _, subSchema := range oneOf {
			critical, matches := unapplied(v.validate(data, subSchema, path))
			errors = appendNew(errors, critical)
			if matches {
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

// floatKey returns v as a float64 when v is a number other than NaN that a
// float64 holds exactly, whatever its Go type.
func floatKey(v any) (float64, bool) {
	switch v.(type) {
	case float64, float32, int, int64, int32, uint64:
		// exactFloat decides every value of these types, so one it refuses is
		// not read a second time.
		f, exact := exactFloat(v)
		return f, exact && !math.IsNaN(f)
	}
	n := equalutil.ExactNumber(v)
	if n == nil {
		return 0, false
	}
	f, accuracy := n.Float64()
	return f, accuracy == big.Exact
}

// hasDuplicates reports whether two elements are the same JSON value.
func hasDuplicates(arr []any) bool {
	seen := make(map[string]bool) // unsized, as a duplicate may end the scan early
	// A number a float64 holds exactly is keyed by that float64: two such
	// numbers are the same JSON value exactly when they are equal float64
	// values, and no other value is the same as one. Any other number, and NaN,
	// is keyed as before.
	var numbers map[float64]struct{}
	var key []byte
	var unkeyed []any
	for _, item := range arr {
		if f, exact := floatKey(item); exact {
			if _, dup := numbers[f]; dup {
				return true
			}
			if numbers == nil {
				numbers = make(map[float64]struct{})
			}
			numbers[f] = struct{}{}
			continue
		}
		var ok bool
		if key, ok = equalutil.AppendJSONKey(key[:0], item); !ok {
			if slices.ContainsFunc(unkeyed, func(other any) bool { return equalutil.JSONEqual(item, other) }) {
				return true
			}
			unkeyed = append(unkeyed, item)
			continue
		}
		if seen[string(key)] {
			return true
		}
		seen[string(key)] = true
	}
	return false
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
