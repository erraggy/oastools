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
	// MaxIssues is the most errors Validate returns. It finds every error and
	// returns the first ones in its order: ValidateCounted counts the rest. Zero
	// is the default, 10,000, and a negative number is no limit.
	MaxIssues int

	// MaxIssueBytes is about how much text the errors Validate returns may hold:
	// the path and the message of each, and 64 bytes for the error itself. The
	// error that reaches it is the last one returned, so there is always one.
	// Zero is the default, 16 MiB, and a negative number is no limit.
	MaxIssueBytes int

	// patternCache caches compiled regex patterns (sync.Map[string, *compiledPattern])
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

	// access is what the document's version says readOnly and writeOnly do. The
	// Validator sets it; by itself a SchemaValidator knows no version.
	access accessRule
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
// array index by its number), then message. It returns the first of them, within
// MaxIssues and MaxIssueBytes: ValidateCounted says how many more there are.
//
// A json.Number is validated as the number its text spells: a whole number
// exactly where an int64 or a uint64 holds it, and otherwise the nearest
// float64. One with no such reading is the only error returned, under any
// schema, wherever it is in the slices and maps of data: text that is no JSON
// number, a number past the range of a float64, and a fraction whose nearest
// float64 is a whole number (1.00000000000000000001).
func (v *SchemaValidator) Validate(data any, schema *parser.Schema, path string) []ValidationError {
	errors, _ := v.ValidateCounted(data, schema, path)
	return errors
}

// ValidateCounted is Validate, and also returns how many errors were found and
// not returned, since the limits were reached (see SchemaValidator.MaxIssues).
func (v *SchemaValidator) ValidateCounted(data any, schema *parser.Schema, path string) (errors []ValidationError, omitted int) {
	kept := newKeptIssues(v.MaxIssues, v.MaxIssueBytes)
	v.check(data, schema, path, noMessage, &kept, &errors)
	omitted = kept.finish(&errors)
	return errors, omitted
}

// validateValue finds what is wrong with a value of its own, an item or a
// property of the one being validated, under its schema.
func (v *SchemaValidator) validateValue(r *schemaRun, data any, schema *parser.Schema, at *valuePath) {
	around := r.whole
	r.whole = schema
	v.validate(r, data, schema, at)
	r.whole = around
}

// validate finds what is wrong with data under schema. The schema is one of
// those applied to the value r.whole is for: that schema, or one its
// composition leads to.
func (v *SchemaValidator) validate(r *schemaRun, data any, schema *parser.Schema, at *valuePath) {
	if schema == nil {
		return
	}
	// A boolean schema has no keywords: true admits any value and false none.
	if admits, ok := schema.IsBool(); ok {
		if !admits && r.fails(at) {
			r.add(at, SeverityError, "no value is allowed by the schema false")
		}
		return
	}

	data = equalutil.JSONShape(data)

	// An OAS 2.0 schema has only x-nullable to admit null with, so it admits null
	// whatever else the schema says, short of an enum that leaves null out.
	if data == nil && v.xNullable && schemautil.HasNullableExtension(schema) {
		if len(schema.Enum) > 0 {
			v.validateEnum(r, data, schema, at)
		}
		return
	}

	// null is a value like any other: type decides whether it is admitted (3.0
	// widens that with nullable), then enum and composition apply to it.
	if data != nil || !schema.Nullable {
		// If type validation failed, skip constraint validation
		if !v.validateType(r, data, schema, at) {
			return
		}
	}

	// Validate constraints based on data type
	switch d := data.(type) {
	case string:
		v.validateString(r, d, schema, at)
	case float32, float64, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		v.validateNumber(r, d, schema, at)
	case bool:
		// No additional constraints for boolean
	case []any:
		v.validateArray(r, d, schema, at)
	case map[string]any:
		v.validateObject(r, d, schema, at)
	}

	// Validate enum
	if len(schema.Enum) > 0 {
		v.validateEnum(r, data, schema, at)
	}

	// Validate composition (allOf, anyOf, oneOf)
	v.validateComposition(r, data, schema, at)
}

// unreadBound reports an exclusive bound that a schema built in Go holds as a
// json.Number no number is read from. Such a bound orders against nothing, so
// passed over it would admit every value. The text is the schema's, not a
// value's, so it is named whatever the redaction. The error is critical, which
// is how a caller tells a keyword that could not be applied from a value that
// did not match (see schemaRun.unapplied).
func unreadBound(keyword string, bound any) (message string, unread bool) {
	n, spelled := bound.(json.Number)
	if !spelled || equalutil.ExactNumber(n) != nil {
		return "", false
	}
	return keyword + " " + strconv.Quote(stringutil.Quoted(string(n))) + " cannot be read as a number", true
}

// unreadNumberMessage says why a json.Number was not validated, naming it
// unless values are redacted.
func (v *SchemaValidator) unreadNumberMessage(n json.Number) string {
	name := ""
	if !v.redactValues {
		name = " " + strconv.Quote(stringutil.Quoted(string(n)))
	}
	if !equalutil.IsJSONNumber(string(n)) {
		return fmt.Sprintf("json.Number%s is not a JSON number", name)
	}
	return fmt.Sprintf("json.Number%s cannot be validated: it is past the range of a float64, or rounding it to one would make a fraction a whole number", name)
}

// validateType validates that the data matches the schema type(s), and reports
// whether it does.
func (v *SchemaValidator) validateType(r *schemaRun, data any, schema *parser.Schema, at *valuePath) bool {
	types := getSchemaTypes(schema)
	if len(types) == 0 {
		// No type specified, any type is valid
		return true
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
			return true
		}
	}

	if !r.fails(at) {
		return false
	}
	var msg string
	switch {
	case data == nil:
		msg = "value cannot be null"
	case !fractional:
		msg = fmt.Sprintf("expected type %s but got %s", typeNames(types), dataType)
	case v.redactValues:
		msg = "value must be an integer"
	default:
		msg = fmt.Sprintf("value must be an integer, got %v", data)
	}
	r.add(at, SeverityError, msg)
	return false
}

// validateString validates string-specific constraints.
func (v *SchemaValidator) validateString(r *schemaRun, s string, schema *parser.Schema, at *valuePath) {
	// JSON Schema counts characters, not bytes.
	var length int
	if schema.MinLength != nil || schema.MaxLength != nil {
		length = utf8.RuneCountInString(s)
	}

	// minLength
	if schema.MinLength != nil && length < *schema.MinLength && r.fails(at) {
		r.add(at, SeverityError, fmt.Sprintf("string length %d is less than minimum %d", length, *schema.MinLength))
	}

	// maxLength
	if schema.MaxLength != nil && length > *schema.MaxLength && r.fails(at) {
		r.add(at, SeverityError, fmt.Sprintf("string length %d exceeds maximum %d", length, *schema.MaxLength))
	}

	// pattern
	if schema.Pattern != "" {
		matched, err := v.matchPattern(schema.Pattern, s)
		switch {
		case matched || !r.fails(at):
		case err != nil:
			r.add(at, SeverityError, fmt.Sprintf("invalid pattern %q: %s", stringutil.Quoted(schema.Pattern), stringutil.QuotedPath(err.Error())))
		default:
			r.add(at, SeverityError, fmt.Sprintf("string does not match pattern %q", stringutil.Quoted(schema.Pattern)))
		}
	}

	// format (basic validation for common formats)
	if schema.Format != "" {
		v.validateFormat(r, s, schema.Format, at)
	}
}

// validateNumber validates numeric constraints.
func (v *SchemaValidator) validateNumber(r *schemaRun, n any, schema *parser.Schema, at *valuePath) {
	// A type-only schema costs nothing more, however many numbers it types.
	if schema.Minimum == nil && schema.Maximum == nil && schema.MultipleOf == nil &&
		schema.ExclusiveMinimum == nil && schema.ExclusiveMaximum == nil {
		return
	}

	// spelled names the value in messages after "value", and is empty when
	// redacting. It is spelled only for a message, since a valid number has none.
	spelled := func() string {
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
		if ok && excl && cmp <= 0 && r.fails(at) {
			r.add(at, SeverityError, fmt.Sprintf("value%s must be greater than %v", spelled(), *schema.Minimum))
		} else if ok && !excl && cmp < 0 && r.fails(at) {
			r.add(at, SeverityError, fmt.Sprintf("value%s is less than minimum %v", spelled(), *schema.Minimum))
		}
	}

	// maximum
	if schema.Maximum != nil {
		excl := isExclusiveMaximum(schema)
		cmp, ok := compareToBound(n, *schema.Maximum)
		if ok && excl && cmp >= 0 && r.fails(at) {
			r.add(at, SeverityError, fmt.Sprintf("value%s must be less than %v", spelled(), *schema.Maximum))
		} else if ok && !excl && cmp > 0 && r.fails(at) {
			r.add(at, SeverityError, fmt.Sprintf("value%s exceeds maximum %v", spelled(), *schema.Maximum))
		}
	}

	// OAS 3.1 gives an exclusive bound as a number of its own. The 3.0 boolean
	// form, which qualifies minimum or maximum instead, is no number, so it
	// orders nothing here.
	if schema.ExclusiveMinimum != nil {
		if message, unread := unreadBound("exclusiveMinimum", schema.ExclusiveMinimum); unread {
			r.addUnapplied(at, message)
		} else if cmp, ok := compareNumbers(n, schema.ExclusiveMinimum); ok && cmp <= 0 && r.fails(at) {
			r.add(at, SeverityError, fmt.Sprintf("value%s must be greater than %v", spelled(), shown(schema.ExclusiveMinimum)))
		}
	}
	if schema.ExclusiveMaximum != nil {
		if message, unread := unreadBound("exclusiveMaximum", schema.ExclusiveMaximum); unread {
			r.addUnapplied(at, message)
		} else if cmp, ok := compareNumbers(n, schema.ExclusiveMaximum); ok && cmp >= 0 && r.fails(at) {
			r.add(at, SeverityError, fmt.Sprintf("value%s must be less than %v", spelled(), shown(schema.ExclusiveMaximum)))
		}
	}

	// multipleOf
	if schema.MultipleOf != nil && *schema.MultipleOf != 0 {
		if !isMultipleOf(n, *schema.MultipleOf) && r.fails(at) {
			r.add(at, SeverityError, fmt.Sprintf("value%s is not a multiple of %v", spelled(), *schema.MultipleOf))
		}
	}
}

// validateArray validates array-specific constraints.
func (v *SchemaValidator) validateArray(r *schemaRun, arr []any, schema *parser.Schema, at *valuePath) {
	// minItems
	if schema.MinItems != nil && len(arr) < *schema.MinItems && r.fails(at) {
		r.add(at, SeverityError, fmt.Sprintf("array has %d items, minimum is %d", len(arr), *schema.MinItems))
	}

	// maxItems
	if schema.MaxItems != nil && len(arr) > *schema.MaxItems && r.fails(at) {
		r.add(at, SeverityError, fmt.Sprintf("array has %d items, maximum is %d", len(arr), *schema.MaxItems))
	}

	// uniqueItems
	if schema.UniqueItems && hasDuplicates(arr) && r.fails(at) {
		r.add(at, SeverityError, "array items must be unique")
	}

	// items schema: the single-schema form constrains every element, while the
	// OAS 2.0 tuple form constrains each position by the schema at its own
	// index and hands the positions past its end to additionalItems.
	step := valuePath{parent: at, depth: at.depth + 1, isItem: true}
	for i, item := range arr {
		if itemSchema := itemSchemaAt(schema, i); itemSchema != nil {
			r.paths.toItem(&step, i)
			v.validateValue(r, item, itemSchema, &step)
		}
	}

	// additionalItems: false caps the array at the length of the tuple. The
	// schema form is applied per position by the loop above, and both forms are
	// meaningless without a tuple, since the single-schema form already
	// constrains every element.
	if tuple, ok := schemautil.SchemaTuple(schema.Items); ok && len(arr) > len(tuple) {
		if allowed, ok := schema.AdditionalItems.(bool); ok && !allowed && r.fails(at) {
			r.add(at, SeverityError, fmt.Sprintf("array has %d items, additionalItems is false so the maximum is %d", len(arr), len(tuple)))
		}
	}
}

// validateObject validates object-specific constraints.
func (v *SchemaValidator) validateObject(r *schemaRun, obj map[string]any, schema *parser.Schema, at *valuePath) {
	step := valuePath{parent: at, depth: at.depth + 1}

	// required properties
	for _, req := range schema.Required {
		if _, exists := obj[req]; !exists {
			if v.notAsked(r, schema, req) {
				continue
			}
			r.paths.toProperty(&step, req)
			if r.fails(&step) {
				r.add(&step, SeverityError, fmt.Sprintf("required property %q is missing", stringutil.Quoted(req)))
			}
		}
	}

	// minProperties
	if schema.MinProperties != nil && len(obj) < *schema.MinProperties && r.fails(at) {
		r.add(at, SeverityError, fmt.Sprintf("object has %d properties, minimum is %d", len(obj), *schema.MinProperties))
	}

	// maxProperties
	if schema.MaxProperties != nil && len(obj) > *schema.MaxProperties && r.fails(at) {
		r.add(at, SeverityError, fmt.Sprintf("object has %d properties, maximum is %d", len(obj), *schema.MaxProperties))
	}

	// property schemas
	for name, value := range obj {
		if propSchema, ok := schema.Properties[name]; ok {
			r.paths.toProperty(&step, name)
			if v.mustNotBeSent(r, propSchema) && r.fails(&step) {
				r.add(&step, SeverityError, "a readOnly property must not be sent in a request")
			}
			v.validateValue(r, value, propSchema, &step)
		}
	}

	// additionalProperties enforcement
	if allowed, ok := schema.AdditionalProperties.(bool); ok && !allowed {
		for name := range obj {
			if _, defined := schema.Properties[name]; defined {
				continue
			}
			// The name comes from the value, so redaction covers it too.
			if v.redactValues {
				if r.fails(at) {
					r.add(at, SeverityError, "additional property is not allowed")
				}
				continue
			}
			r.paths.toProperty(&step, name)
			if r.fails(&step) {
				r.add(&step, SeverityError, fmt.Sprintf("additional property %q is not allowed", stringutil.Quoted(name)))
			}
		}
	}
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
func (v *SchemaValidator) validateEnum(r *schemaRun, data any, schema *parser.Schema, at *valuePath) {
	for _, allowed := range schema.Enum {
		if equalutil.JSONEqual(data, allowed) {
			return
		}
	}
	if !r.fails(at) {
		return
	}
	msg := "value is not one of the allowed values"
	if !v.redactValues {
		msg = fmt.Sprintf("value %v is not one of the allowed values", shown(data))
	}
	r.add(at, SeverityError, msg)
}

// validateComposition validates allOf, anyOf, oneOf. A member matches when
// nothing says the value fails it once the keywords that could not be applied
// (see unreadBound) are left out. Those are passed on whether or not the member
// matches: an error of the member that is not one of them may itself rest on a
// keyword left out.
func (v *SchemaValidator) validateComposition(r *schemaRun, data any, schema *parser.Schema, at *valuePath) {
	// allOf - all schemas must match, so every error of a member is one of the
	// value.
	for i, subSchema := range schema.AllOf {
		failed, unapplied := v.branch(r, data, subSchema, at, r.report)
		r.unapplied = r.unapplied || unapplied
		if failed && r.fails(at) {
			r.add(at, SeverityError, fmt.Sprintf("allOf[%d] validation failed", i))
		}
	}

	// anyOf - at least one schema must match
	if anyOf := schemautil.Members(schema.AnyOf); len(anyOf) > 0 {
		v.validateAnyOf(r, data, anyOf, at)
	}

	// oneOf - exactly one schema must match
	if oneOf := schemautil.Members(schema.OneOf); len(oneOf) > 0 {
		matchCount := 0
		for _, subSchema := range oneOf {
			failed, unapplied := v.branch(r, data, subSchema, at, min(r.report, reportUnapplied))
			r.unapplied = r.unapplied || unapplied
			if !failed {
				matchCount++
			}
		}
		if matchCount == 0 && r.fails(at) {
			r.add(at, SeverityError, "value does not match any of the oneOf schemas")
		} else if matchCount > 1 && r.fails(at) {
			r.add(at, SeverityError, fmt.Sprintf("value matches %d oneOf schemas, expected exactly 1", matchCount))
		}
	}
}

// validateAnyOf validates anyOf. A member that matches with nothing left out
// settles it, whatever came before, so the order of the members does not decide
// what is reported.
func (v *SchemaValidator) validateAnyOf(r *schemaRun, data any, anyOf []*parser.Schema, at *valuePath) {
	matched, unapplied := false, false
	for _, subSchema := range anyOf {
		failed, left := v.branch(r, data, subSchema, at, reportNone)
		if !failed && !left {
			return
		}
		matched = matched || !failed
		unapplied = unapplied || left
	}
	// Whether a keyword left out is reported is known only now. The members are
	// read again for that, which only a schema built in Go can ask for, so that
	// nothing has to be held until then.
	if unapplied {
		r.unapplied = true
		if r.report != reportNone {
			for _, subSchema := range anyOf {
				v.branch(r, data, subSchema, at, reportUnapplied)
			}
		}
	}
	if !matched && r.fails(at) {
		r.add(at, SeverityError, "value does not match any of the anyOf schemas")
	}
}

// validateFormat validates common string formats.
func (v *SchemaValidator) validateFormat(r *schemaRun, s, format string, at *valuePath) {
	var valid bool
	var kind string
	switch format {
	case "email":
		valid, kind = isValidEmail(s), "email address"
	case "uri", "uri-reference":
		valid, kind = isValidURI(s), "URI"
	case "date":
		valid, kind = isValidDate(s), "date (expected YYYY-MM-DD)"
	case "date-time":
		valid, kind = isValidDateTime(s), "date-time (expected RFC 3339)"
	case "uuid":
		valid, kind = isValidUUID(s), "UUID"
	default:
		// Unknown formats are ignored (as per JSON Schema spec)
		return
	}
	if valid || !r.fails(at) {
		return
	}
	msg := "value is not a valid " + kind
	if !v.redactValues {
		msg = fmt.Sprintf("%q is not a valid %s", stringutil.Quoted(s), kind)
	}
	r.add(at, SeverityWarning, msg) // Format validation is typically a warning
}

// maxPatternCacheSize is the upper bound on cached compiled regex patterns.
// When exceeded, the cache is cleared to prevent unbounded memory growth
// from specs with many unique patterns.
const maxPatternCacheSize = 1000

// compiledPattern is a regex pattern as Go reads it, or why it does not. ECMA-262
// has patterns Go refuses, and a value for each item of an array would have one
// compiled as many times.
type compiledPattern struct {
	re  *regexp.Regexp
	err error
}

// matchPattern compiles and matches a regex pattern.
func (v *SchemaValidator) matchPattern(pattern, s string) (bool, error) {
	if cached, ok := v.patternCache.Load(pattern); ok {
		return cached.(*compiledPattern).match(s)
	}

	compiled := &compiledPattern{}
	compiled.re, compiled.err = regexp.Compile(pattern)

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
	v.patternCache.Store(pattern, compiled)
	return compiled.match(s)
}

func (c *compiledPattern) match(s string) (bool, error) {
	if c.err != nil {
		return false, c.err
	}
	return c.re.MatchString(s), nil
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
