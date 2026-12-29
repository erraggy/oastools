package builder

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"math"
	"math/big"
	"reflect"
	"regexp"

	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/oaserrors"
	"github.com/erraggy/oastools/parser"
)

// ConstraintError represents an invalid constraint configuration.
// It provides context about which field failed validation and why.
type ConstraintError struct {
	// Field is the constraint field that failed (e.g., "minimum", "pattern").
	Field string
	// Message describes the constraint violation.
	Message string
	// ParamName is the parameter name where this constraint was applied (optional).
	ParamName string
	// OperationContext describes the operation context (e.g., "POST /users").
	OperationContext string
}

// Error implements the error interface.
func (e *ConstraintError) Error() string {
	if e.ParamName != "" {
		return fmt.Sprintf("constraint error on parameter %q field %s: %s", e.ParamName, e.Field, e.Message)
	}
	return fmt.Sprintf("constraint error on %s: %s", e.Field, e.Message)
}

// HasLocation returns true if this error has location context.
func (e *ConstraintError) HasLocation() bool {
	return e.ParamName != "" || e.OperationContext != ""
}

// Location returns a descriptive location string.
func (e *ConstraintError) Location() string {
	if e.OperationContext != "" && e.ParamName != "" {
		return fmt.Sprintf("%s parameter %q", e.OperationContext, e.ParamName)
	}
	if e.ParamName != "" {
		return fmt.Sprintf("parameter %q", e.ParamName)
	}
	if e.OperationContext != "" {
		return e.OperationContext
	}
	return e.Field
}

// Unwrap returns nil as ConstraintError has no underlying cause.
// This method exists for interface consistency with BuilderError.
func (e *ConstraintError) Unwrap() error {
	return nil
}

// Is reports whether target matches this error type.
// ConstraintError matches oaserrors.ErrConfig for programmatic error handling.
func (e *ConstraintError) Is(target error) bool {
	return target == oaserrors.ErrConfig
}

// paramConfig holds configuration for parameter building.
type paramConfig struct {
	description string
	required    bool
	deprecated  bool
	example     any

	// Type/Format override fields
	typeOverride   string         // Explicit type override (e.g., "string", "integer")
	formatOverride string         // Explicit format override (e.g., "uuid", "email", "date")
	schemaOverride *parser.Schema // Complete schema override (takes precedence)

	// Constraint fields
	minimum          *float64
	maximum          *float64
	exclusiveMinimum bool
	exclusiveMaximum bool
	multipleOf       *float64
	minLength        *int
	maxLength        *int
	pattern          string
	minItems         *int
	maxItems         *int
	uniqueItems      bool
	enum             []any
	defaultValue     any

	// OAS 2.0 specific fields
	allowEmptyValue  bool
	collectionFormat string

	// Extension fields
	extensions map[string]any
}

// ParamOption configures a parameter.
type ParamOption func(*paramConfig)

// WithParamDescription sets the parameter description.
func WithParamDescription(desc string) ParamOption {
	return func(cfg *paramConfig) {
		cfg.description = desc
	}
}

// WithParamRequired sets whether the parameter is required.
func WithParamRequired(required bool) ParamOption {
	return func(cfg *paramConfig) {
		cfg.required = required
	}
}

// WithParamExample sets the parameter example.
func WithParamExample(example any) ParamOption {
	return func(cfg *paramConfig) {
		cfg.example = example
	}
}

// WithParamDeprecated marks the parameter as deprecated.
func WithParamDeprecated(deprecated bool) ParamOption {
	return func(cfg *paramConfig) {
		cfg.deprecated = deprecated
	}
}

// WithParamType sets an explicit OpenAPI type for the parameter.
// This overrides the type that would be inferred from the Go type.
//
// Valid types per OpenAPI specification: "string", "integer", "number",
// "boolean", "array", "object".
//
// Example:
//
//	builder.WithQueryParam("data", []byte{},
//	    builder.WithParamType("string"),
//	    builder.WithParamFormat("byte"),
//	)
func WithParamType(typeName string) ParamOption {
	return func(cfg *paramConfig) {
		cfg.typeOverride = typeName
	}
}

// WithParamFormat sets an explicit OpenAPI format for the parameter.
// This overrides the format that would be inferred from the Go type.
//
// Common formats include: "int32", "int64", "float", "double", "byte",
// "binary", "date", "date-time", "password", "email", "uri", "uuid",
// "hostname", "ipv4", "ipv6".
//
// Example:
//
//	builder.WithQueryParam("user_id", "",
//	    builder.WithParamFormat("uuid"),
//	)
func WithParamFormat(format string) ParamOption {
	return func(cfg *paramConfig) {
		cfg.formatOverride = format
	}
}

// WithParamSchema sets a complete schema for the parameter.
// This takes precedence over type/format inference and the
// WithParamType/WithParamFormat options.
//
// Use this for complex schemas that cannot be easily represented
// with Go types (e.g., oneOf, arrays with specific item constraints).
//
// An OAS 2.0 non-body parameter is written inline (type, items and constraints on
// the parameter), so allOf, anyOf, oneOf, not, if and const are build errors there.
//
// Example:
//
//	builder.WithQueryParam("ids", nil,
//	    builder.WithParamSchema(&parser.Schema{
//	        Type:  "array",
//	        Items: &parser.Schema{Type: "string", Format: "uuid"},
//	    }),
//	)
func WithParamSchema(schema *parser.Schema) ParamOption {
	return func(cfg *paramConfig) {
		cfg.schemaOverride = schema
	}
}

// WithParamMinimum sets the minimum value for numeric parameters.
func WithParamMinimum(min float64) ParamOption {
	return func(cfg *paramConfig) {
		cfg.minimum = &min
	}
}

// WithParamMaximum sets the maximum value for numeric parameters.
func WithParamMaximum(max float64) ParamOption {
	return func(cfg *paramConfig) {
		cfg.maximum = &max
	}
}

// WithParamExclusiveMinimum sets whether the minimum is exclusive.
func WithParamExclusiveMinimum(exclusive bool) ParamOption {
	return func(cfg *paramConfig) {
		cfg.exclusiveMinimum = exclusive
	}
}

// WithParamExclusiveMaximum sets whether the maximum is exclusive.
func WithParamExclusiveMaximum(exclusive bool) ParamOption {
	return func(cfg *paramConfig) {
		cfg.exclusiveMaximum = exclusive
	}
}

// WithParamMultipleOf sets the multipleOf constraint for numeric parameters.
func WithParamMultipleOf(value float64) ParamOption {
	return func(cfg *paramConfig) {
		cfg.multipleOf = &value
	}
}

// WithParamMinLength sets the minimum length for string parameters.
func WithParamMinLength(min int) ParamOption {
	return func(cfg *paramConfig) {
		cfg.minLength = &min
	}
}

// WithParamMaxLength sets the maximum length for string parameters.
func WithParamMaxLength(max int) ParamOption {
	return func(cfg *paramConfig) {
		cfg.maxLength = &max
	}
}

// WithParamPattern sets the pattern (regex) for string parameters.
func WithParamPattern(pattern string) ParamOption {
	return func(cfg *paramConfig) {
		cfg.pattern = pattern
	}
}

// WithParamMinItems sets the minimum number of items for array parameters.
func WithParamMinItems(min int) ParamOption {
	return func(cfg *paramConfig) {
		cfg.minItems = &min
	}
}

// WithParamMaxItems sets the maximum number of items for array parameters.
func WithParamMaxItems(max int) ParamOption {
	return func(cfg *paramConfig) {
		cfg.maxItems = &max
	}
}

// WithParamUniqueItems sets whether array items must be unique.
func WithParamUniqueItems(unique bool) ParamOption {
	return func(cfg *paramConfig) {
		cfg.uniqueItems = unique
	}
}

// WithParamEnum sets the allowed values for the parameter.
func WithParamEnum(values ...any) ParamOption {
	return func(cfg *paramConfig) {
		cfg.enum = values
	}
}

// WithParamDefault sets the default value for the parameter.
func WithParamDefault(value any) ParamOption {
	return func(cfg *paramConfig) {
		cfg.defaultValue = value
	}
}

// WithParamAllowEmptyValue sets whether the parameter allows empty values.
// This is only applicable to OAS 2.0 specifications for query and formData parameters.
// Setting this to true allows sending a parameter with an empty value.
//
// Example:
//
//	builder.WithQueryParam("filter", "",
//	    builder.WithParamAllowEmptyValue(true),
//	)
func WithParamAllowEmptyValue(allow bool) ParamOption {
	return func(cfg *paramConfig) {
		cfg.allowEmptyValue = allow
	}
}

// WithParamCollectionFormat sets the collection format for array parameters.
// This is only applicable to OAS 2.0 specifications.
//
// Valid values are:
//   - "csv": comma separated values (default) - foo,bar
//   - "ssv": space separated values - foo bar
//   - "tsv": tab separated values - foo\tbar
//   - "pipes": pipe separated values - foo|bar
//   - "multi": corresponds to multiple parameter instances - foo=bar&foo=baz
//
// Example:
//
//	builder.WithQueryParam("tags", []string{},
//	    builder.WithParamCollectionFormat("csv"),
//	)
func WithParamCollectionFormat(format string) ParamOption {
	return func(cfg *paramConfig) {
		cfg.collectionFormat = format
	}
}

// WithParamExtension adds a vendor extension (x-* field) to the parameter.
// The key must start with "x-" as per the OpenAPI specification.
// An invalid key produces an error when the document is built.
// Extensions are preserved in both OAS 2.0 and OAS 3.x output.
//
// Example:
//
//	builder.WithQueryParam("limit", 0,
//	    builder.WithParamExtension("x-example-values", []int{10, 25, 50}),
//	)
func WithParamExtension(key string, value any) ParamOption {
	return func(cfg *paramConfig) {
		if cfg.extensions == nil {
			cfg.extensions = make(map[string]any)
		}
		cfg.extensions[key] = value
	}
}

// AddParameter adds a reusable parameter to components.parameters (OAS 3.x)
// or parameters (OAS 2.0).
//
// Constraint validation is performed and any errors are accumulated in the builder.
// Use BuildOAS2() or BuildOAS3() to check for accumulated errors.
func (b *Builder) AddParameter(name string, in string, paramName string, paramType any, opts ...ParamOption) *Builder {
	pCfg := &paramConfig{}
	for _, opt := range opts {
		opt(pCfg)
	}

	b.checkExtensionKeys(pCfg.extensions, BuilderError{Component: ComponentParameter, Path: name}, func() string {
		return fmt.Sprintf("%s parameter %q", in, paramName)
	})

	// Validate constraints
	if err := validateParamConstraints(pCfg); err != nil {
		b.errors = append(b.errors, err)
		return b
	}

	// Path parameters are always required
	required := pCfg.required
	if in == parser.ParamInPath {
		required = true
	}

	// Generate schema from Go type
	schema := b.generateSchema(paramType)

	// Apply type/format overrides (schemaOverride takes precedence)
	schema = applyTypeFormatOverrides(schema, pCfg)

	param := &parser.Parameter{
		Name:        paramName,
		In:          in,
		Description: pCfg.description,
		Required:    required,
		Deprecated:  pCfg.deprecated,
		Example:     pCfg.example,
	}

	if b.version == parser.OASVersion20 {
		if err := finishOAS2Param(param, schema, pCfg); err != nil {
			b.errors = append(b.errors, err)
			return b
		}
	} else {
		param.Schema = applyParamConstraintsToSchema(schema, pCfg, b.version)
		// OAS 3.x: Extensions are still applied to the parameter (not schema)
		if len(pCfg.extensions) > 0 {
			param.Extra = pCfg.extensions
		}
	}

	b.parameters[name] = param
	return b
}

// validateParamConstraints validates that parameter constraints are logically consistent.
// It checks for:
//   - minimum <= maximum (if both set)
//   - minLength <= maxLength (if both set)
//   - minItems <= maxItems (if both set)
//   - non-negative values for length and items constraints
//   - valid regex pattern syntax
//   - positive multipleOf value
//
// All validation errors are collected and returned as a joined error using errors.Join.
func validateParamConstraints(cfg *paramConfig) error {
	var errs []error

	// Validate min/max numeric bounds
	if cfg.minimum != nil && cfg.maximum != nil && *cfg.minimum > *cfg.maximum {
		errs = append(errs, &ConstraintError{
			Field:   "minimum/maximum",
			Message: fmt.Sprintf("minimum (%v) cannot be greater than maximum (%v)", *cfg.minimum, *cfg.maximum),
		})
	}

	// Validate minLength/maxLength bounds
	if cfg.minLength != nil && cfg.maxLength != nil && *cfg.minLength > *cfg.maxLength {
		errs = append(errs, &ConstraintError{
			Field:   "minLength/maxLength",
			Message: fmt.Sprintf("minLength (%d) cannot be greater than maxLength (%d)", *cfg.minLength, *cfg.maxLength),
		})
	}

	// Validate non-negative minLength
	if cfg.minLength != nil && *cfg.minLength < 0 {
		errs = append(errs, &ConstraintError{
			Field:   "minLength",
			Message: fmt.Sprintf("minLength (%d) cannot be negative", *cfg.minLength),
		})
	}

	// Validate non-negative maxLength
	if cfg.maxLength != nil && *cfg.maxLength < 0 {
		errs = append(errs, &ConstraintError{
			Field:   "maxLength",
			Message: fmt.Sprintf("maxLength (%d) cannot be negative", *cfg.maxLength),
		})
	}

	// Validate minItems/maxItems bounds
	if cfg.minItems != nil && cfg.maxItems != nil && *cfg.minItems > *cfg.maxItems {
		errs = append(errs, &ConstraintError{
			Field:   "minItems/maxItems",
			Message: fmt.Sprintf("minItems (%d) cannot be greater than maxItems (%d)", *cfg.minItems, *cfg.maxItems),
		})
	}

	// Validate non-negative minItems
	if cfg.minItems != nil && *cfg.minItems < 0 {
		errs = append(errs, &ConstraintError{
			Field:   "minItems",
			Message: fmt.Sprintf("minItems (%d) cannot be negative", *cfg.minItems),
		})
	}

	// Validate non-negative maxItems
	if cfg.maxItems != nil && *cfg.maxItems < 0 {
		errs = append(errs, &ConstraintError{
			Field:   "maxItems",
			Message: fmt.Sprintf("maxItems (%d) cannot be negative", *cfg.maxItems),
		})
	}

	// Validate positive multipleOf
	if cfg.multipleOf != nil && *cfg.multipleOf <= 0 {
		errs = append(errs, &ConstraintError{
			Field:   "multipleOf",
			Message: fmt.Sprintf("multipleOf (%v) must be greater than 0", *cfg.multipleOf),
		})
	}

	// Validate regex pattern syntax
	if cfg.pattern != "" {
		if _, err := regexp.Compile(cfg.pattern); err != nil {
			errs = append(errs, &ConstraintError{
				Field:   "pattern",
				Message: fmt.Sprintf("invalid regex pattern: %v", err),
			})
		}
	}

	return errors.Join(errs...)
}

// applyParamConstraintsToSchema applies parameter constraints to a schema,
// spelled for version. This is used for OAS 3.x and an OAS 2.0 body parameter,
// where constraints are applied to the schema field.
//
// The function creates a copy of the schema to avoid mutating shared schema references.
// If no constraints are set, the original schema is returned unchanged.
//
// Parameters:
//   - schema: The schema to apply constraints to (may be nil)
//   - cfg: The parameter configuration containing constraint values
//   - version: The OAS version the schema is written for
//
// Returns the schema with constraints applied, or nil if the input schema is nil.
func applyParamConstraintsToSchema(schema *parser.Schema, cfg *paramConfig, version parser.OASVersion) *parser.Schema {
	if schema == nil {
		return nil
	}

	// Check if any constraints are set
	if !hasParamConstraints(cfg) {
		return wrapRef(schema, version)
	}

	// Create a copy if we're modifying a referenced schema
	result := copySchema(schema)

	// Apply constraints directly to schema fields
	if cfg.minimum != nil {
		result.Minimum = cfg.minimum
	}
	if cfg.maximum != nil {
		result.Maximum = cfg.maximum
	}
	// The flag makes a bound exclusive, so with no bound it writes nothing. From
	// OAS 3.1 an exclusive bound is the number itself, in place of the inclusive
	// one, and a stricter exclusive bound the schema already has is kept.
	if cfg.exclusiveMinimum && result.Minimum != nil {
		if version < parser.OASVersion310 {
			result.Minimum, _ = oas2Bound(result.Minimum, result.ExclusiveMinimum, false)
			result.ExclusiveMinimum = true
		} else {
			result.ExclusiveMinimum = exclusiveBound(result.Minimum, result.ExclusiveMinimum, false)
			result.Minimum = nil
		}
	}
	if cfg.exclusiveMaximum && result.Maximum != nil {
		if version < parser.OASVersion310 {
			result.Maximum, _ = oas2Bound(result.Maximum, result.ExclusiveMaximum, true)
			result.ExclusiveMaximum = true
		} else {
			result.ExclusiveMaximum = exclusiveBound(result.Maximum, result.ExclusiveMaximum, true)
			result.Maximum = nil
		}
	}
	if cfg.multipleOf != nil {
		result.MultipleOf = cfg.multipleOf
	}
	if cfg.minLength != nil {
		result.MinLength = cfg.minLength
	}
	if cfg.maxLength != nil {
		result.MaxLength = cfg.maxLength
	}
	if cfg.pattern != "" {
		result.Pattern = cfg.pattern
	}
	if cfg.minItems != nil {
		result.MinItems = cfg.minItems
	}
	if cfg.maxItems != nil {
		result.MaxItems = cfg.maxItems
	}
	if cfg.uniqueItems {
		result.UniqueItems = cfg.uniqueItems
	}
	if len(cfg.enum) > 0 {
		result.Enum = cfg.enum
	}
	if cfg.defaultValue != nil {
		result.Default = cfg.defaultValue
	}

	result = wrapRef(result, version)
	return result
}

// applyTypeFormatOverrides applies explicit type and format overrides to a schema.
// This function handles the precedence rules:
//  1. schemaOverride takes highest precedence (returns as-is)
//  2. typeOverride replaces the inferred type
//  3. formatOverride replaces the inferred format
//
// The function creates a copy of the schema to avoid mutating shared references.
// If no overrides are set, the original schema is returned unchanged.
//
// Parameters:
//   - schema: The schema to apply overrides to (may be nil)
//   - cfg: The parameter configuration containing override values
//
// Returns the schema with overrides applied, or the schemaOverride if set.
func applyTypeFormatOverrides(schema *parser.Schema, cfg *paramConfig) *parser.Schema {
	// Schema override takes highest precedence
	if cfg.schemaOverride != nil {
		return cfg.schemaOverride
	}

	// If no type/format overrides, return original
	if cfg.typeOverride == "" && cfg.formatOverride == "" {
		return schema
	}

	// Handle nil schema (for cases like WithQueryParam("x", nil, WithParamSchema(...)))
	if schema == nil {
		schema = &parser.Schema{}
	}

	// Create a copy to avoid mutating shared references
	result := copySchema(schema)

	// Apply type override
	if cfg.typeOverride != "" {
		overrideType(result, cfg.typeOverride)
	}

	// Apply format override
	if cfg.formatOverride != "" {
		result.Format = cfg.formatOverride
	}

	return result
}

// overrideType sets s's type to typ, keeping the "null" s's type list holds.
func overrideType(s *parser.Schema, typ string) {
	if schemautil.IsNullable(s) {
		s.Type, _ = schemautil.WithNullType(typ)
		return
	}
	s.Type = typ
}

// finishOAS2Param describes a parameter the way OAS 2.0 does. A body parameter
// carries a schema. Every other location declares the value on the parameter
// itself and has no schema field.
//
// schema must already carry the type, format and schema overrides. An error
// means OAS 2.0 cannot hold what the schema says, and param is not to be used.
func finishOAS2Param(param *parser.Parameter, schema *parser.Schema, cfg *paramConfig) error {
	if param.In == parser.ParamInBody {
		param.Schema = applyParamConstraintsToSchema(schema, cfg, parser.OASVersion20)
		if len(cfg.extensions) > 0 {
			param.Extra = cfg.extensions
		}
		oas2ParamExtensions(param)
		return nil
	}

	if err := checkOAS2Schema(schema, cfg); err != nil {
		return err
	}

	param.Schema = nil
	// Copied so the parameter shares nothing with the caller's schema.
	schema = oas2Fields(schema).DeepCopy()
	applyTypeFormatOverridesToOAS2Param(param, schema, cfg)
	applyParamConstraintsToParam(param, cfg)

	// A numeric exclusive bound on the schema and a bound option both apply, so
	// the two are merged rather than one overwriting half of the other.
	if schema != nil {
		param.Maximum, param.ExclusiveMaximum = oas2Bound(cmp.Or(cfg.maximum, schema.Maximum), schema.ExclusiveMaximum, true)
		param.Minimum, param.ExclusiveMinimum = oas2Bound(cmp.Or(cfg.minimum, schema.Minimum), schema.ExclusiveMinimum, false)
		param.ExclusiveMaximum = param.ExclusiveMaximum || cfg.exclusiveMaximum
		param.ExclusiveMinimum = param.ExclusiveMinimum || cfg.exclusiveMinimum
	}
	// The flag makes a bound exclusive, and OAS 2.0 does not allow it alone.
	param.ExclusiveMaximum = param.ExclusiveMaximum && param.Maximum != nil
	param.ExclusiveMinimum = param.ExclusiveMinimum && param.Minimum != nil
	oas2ParamExtensions(param)
	return nil
}

// oas2ParamExtensions moves what the OAS 2.0 Parameter Object has no field for,
// deprecated and example, to the extensions x-deprecated and x-example. An
// extension the caller set under either name is kept.
func oas2ParamExtensions(param *parser.Parameter) {
	if !param.Deprecated && param.Example == nil {
		return
	}
	extra := make(map[string]any, len(param.Extra)+2)
	maps.Copy(extra, param.Extra)
	if _, set := extra[xDeprecated]; param.Deprecated && !set {
		extra[xDeprecated] = true
	}
	if _, set := extra[xExample]; param.Example != nil && !set {
		extra[xExample] = param.Example
	}
	param.Deprecated, param.Example = false, nil
	param.Extra = extra
}

// checkOAS2Schema refuses a schema, or an items schema under it, that says
// something an OAS 2.0 parameter would silently lose: a keyword with no inline
// spelling, or an integer exclusive bound that the float64 holding it would
// move. A $ref is left to validation, which reports the type it leaves unnamed.
func checkOAS2Schema(schema *parser.Schema, cfg *paramConfig) error {
	minimum, maximum := cfg.minimum, cfg.maximum
	seen := make(map[*parser.Schema]bool)
	for schema != nil {
		if seen[schema] {
			return &ConstraintError{Field: "items", Message: "schema items refer to themselves"}
		}
		seen[schema] = true

		for _, keyword := range []struct {
			name string
			set  bool
		}{
			{"allOf", len(schema.AllOf) > 0},
			{"anyOf", len(schema.AnyOf) > 0},
			{"oneOf", len(schema.OneOf) > 0},
			{"not", schema.Not != nil},
			{"if", schema.If != nil},
			{"const", schema.Const != nil},
		} {
			if keyword.set {
				return &ConstraintError{Field: keyword.name, Message: "an OAS 2.0 non-body parameter cannot express this keyword"}
			}
		}

		for _, bound := range []struct {
			field     string
			exclusive any
			inclusive *float64
			upper     bool
		}{
			{"exclusiveMinimum", schema.ExclusiveMinimum, cmp.Or(minimum, schema.Minimum), false},
			{"exclusiveMaximum", schema.ExclusiveMaximum, cmp.Or(maximum, schema.Maximum), true},
		} {
			if v := reflect.ValueOf(bound.exclusive); v.CanFloat() && math.IsNaN(v.Float()) {
				return &ConstraintError{Field: bound.field, Message: "NaN is not a bound"}
			}
			exact := exactInteger(bound.exclusive)
			if exact == nil {
				continue
			}
			// A stricter inclusive bound replaces this one, so it is never written.
			if bound.inclusive != nil && stricterBound(*bound.inclusive, exact, bound.upper) {
				continue
			}
			if _, accuracy := exact.Float64(); accuracy != big.Exact {
				return &ConstraintError{
					Field:   bound.field,
					Message: fmt.Sprintf("%v has no exact OAS 2.0 representation", bound.exclusive),
				}
			}
		}

		// The options apply to the parameter, not to its elements.
		minimum, maximum = nil, nil
		schema, _ = schema.Items.(*parser.Schema) // a tuple has no OAS 2.0 form
	}
	return nil
}

// exactInteger returns v without rounding when it is of an integer type, and
// nil otherwise.
func exactInteger(v any) *big.Float {
	switch n := reflect.ValueOf(v); {
	case n.CanInt():
		return new(big.Float).SetInt64(n.Int())
	case n.CanUint():
		return new(big.Float).SetUint64(n.Uint())
	}
	return nil
}

// stricterBound reports whether bound admits less than limit does.
func stricterBound(bound float64, limit *big.Float, upper bool) bool {
	if math.IsNaN(bound) {
		return false
	}
	order := big.NewFloat(bound).Cmp(limit)
	return (upper && order < 0) || (!upper && order > 0)
}

// oas2Fields returns the part of a schema that an OAS 2.0 parameter can hold,
// following items only. A deep copy of the whole schema would never return for
// one that reaches itself through any other keyword. The caller refuses a cycle
// through items first.
func oas2Fields(schema *parser.Schema) *parser.Schema {
	if schema == nil {
		return nil
	}
	fields := &parser.Schema{
		Ref:              schema.Ref,
		Type:             schema.Type,
		Format:           schema.Format,
		CollectionFormat: schema.CollectionFormat,
		Default:          schema.Default,
		Enum:             schema.Enum,
		Maximum:          schema.Maximum,
		ExclusiveMaximum: schema.ExclusiveMaximum,
		Minimum:          schema.Minimum,
		ExclusiveMinimum: schema.ExclusiveMinimum,
		MaxLength:        schema.MaxLength,
		MinLength:        schema.MinLength,
		Pattern:          schema.Pattern,
		MaxItems:         schema.MaxItems,
		MinItems:         schema.MinItems,
		UniqueItems:      schema.UniqueItems,
		MultipleOf:       schema.MultipleOf,
	}
	// A tuple has no Items Object, so it is left behind with everything else.
	if elem, ok := schema.Items.(*parser.Schema); ok {
		fields.Items = oas2Fields(elem)
	}
	return fields
}

// oas2Items builds the Items Object for the elements of an array schema. It
// returns nil when OAS 2.0 cannot name the element (an object, a $ref, an
// untyped schema or a tuple), which leaves validation to report the array.
func oas2Items(schema *parser.Schema) *parser.Items {
	if _, isTuple := schemautil.SchemaTuple(schema.Items); isTuple {
		return nil
	}
	elem, ok := schema.Items.(*parser.Schema)
	// A $ref names its own constraints, which an Items Object cannot carry.
	if !ok || elem == nil || elem.Ref != "" {
		return nil
	}

	items := &parser.Items{
		Type:             soleType(elem),
		Format:           elem.Format,
		CollectionFormat: elem.CollectionFormat,
		Default:          elem.Default,
		Enum:             elem.Enum,
		MaxLength:        elem.MaxLength,
		MinLength:        elem.MinLength,
		Pattern:          elem.Pattern,
		MaxItems:         elem.MaxItems,
		MinItems:         elem.MinItems,
		UniqueItems:      elem.UniqueItems,
		MultipleOf:       elem.MultipleOf,
	}
	items.Maximum, items.ExclusiveMaximum = oas2Bound(elem.Maximum, elem.ExclusiveMaximum, true)
	items.Minimum, items.ExclusiveMinimum = oas2Bound(elem.Minimum, elem.ExclusiveMinimum, false)

	switch items.Type {
	case "string", "number", "integer", "boolean":
		return items
	case "array":
		if items.Items = oas2Items(elem); items.Items != nil {
			return items
		}
	}
	return nil
}

// oas2Bound spells a bound as OAS 2.0 does: a number beside a boolean flag. A
// numeric exclusive bound (OAS 3.1) gives way only to a stricter inclusive one.
func oas2Bound(bound *float64, exclusive any, upper bool) (*float64, bool) {
	if flag, ok := exclusive.(bool); ok {
		return bound, flag
	}
	var limit float64
	switch v := reflect.ValueOf(exclusive); {
	case v.CanInt():
		limit = float64(v.Int())
	case v.CanUint():
		limit = float64(v.Uint())
	case v.CanFloat():
		limit = v.Float()
	default:
		return bound, false
	}
	if exact := exactInteger(exclusive); bound != nil {
		if exact == nil {
			exact = big.NewFloat(limit)
		}
		if stricterBound(*bound, exact, upper) {
			return bound, false
		}
	}
	return &limit, true
}

// exclusiveBound spells a bound made exclusive as OAS 3.1 does: the number
// itself. A stricter numeric exclusive bound the schema already has is returned
// as it was written, since a float64 cannot hold every integer.
func exclusiveBound(bound *float64, exclusive any, upper bool) any {
	if stricter, _ := oas2Bound(bound, exclusive, upper); stricter != bound {
		return exclusive
	}
	return *bound
}

// applyTypeFormatOverridesToOAS2Param copies the value a schema describes onto
// an OAS 2.0 parameter's own fields and applies any type or format overrides.
//
// Precedence:
//  1. schemaOverride.Type/Format takes highest precedence
//  2. typeOverride/formatOverride replace the inferred values
//  3. schema.Type/Format (inferred from Go type) is the default
//
// The schema parameter provides the inferred type/format from Go type reflection.
// For Schema.Type, we perform type assertion since it may be any in OAS 3.1+.
func applyTypeFormatOverridesToOAS2Param(param *parser.Parameter, schema *parser.Schema, cfg *paramConfig) {
	// Start with inferred type/format from schema
	if schema != nil {
		if typeStr := soleType(schema); typeStr != "" {
			param.Type = typeStr
		}
		param.Format = schema.Format
		param.CollectionFormat = schema.CollectionFormat
		param.Default = schema.Default
		param.Enum = schema.Enum
		param.Maximum, param.ExclusiveMaximum = oas2Bound(schema.Maximum, schema.ExclusiveMaximum, true)
		param.Minimum, param.ExclusiveMinimum = oas2Bound(schema.Minimum, schema.ExclusiveMinimum, false)
		param.MaxLength = schema.MaxLength
		param.MinLength = schema.MinLength
		param.Pattern = schema.Pattern
		param.MaxItems = schema.MaxItems
		param.MinItems = schema.MinItems
		param.UniqueItems = schema.UniqueItems
		param.MultipleOf = schema.MultipleOf
	}

	// Apply overrides (schemaOverride takes precedence over individual overrides)
	if cfg.schemaOverride != nil {
		// Schema.Type is any to support OAS 3.1 array types
		// For OAS 2.0, extract the primary (non-null) type
		if typeStr := soleType(cfg.schemaOverride); typeStr != "" {
			param.Type = typeStr
		}
		param.Format = cfg.schemaOverride.Format
	} else {
		if cfg.typeOverride != "" {
			param.Type = cfg.typeOverride
		}
		if cfg.formatOverride != "" {
			param.Format = cfg.formatOverride
		}
	}

	if schema != nil && param.Type == "array" {
		param.Items = oas2Items(schema)
	}
}

// applyParamConstraintsToParam applies parameter constraints directly to a parameter.
// This is used for OAS 2.0 where constraints are set on the parameter itself,
// rather than on a nested schema field.
//
// In OAS 2.0, parameters have their own constraint fields (minimum, maximum,
// minLength, etc.) that are applied directly, whereas in OAS 3.x these
// constraints are placed on the parameter's Schema object.
//
// Parameters:
//   - param: The parameter to apply constraints to
//   - cfg: The parameter configuration containing constraint values
func applyParamConstraintsToParam(param *parser.Parameter, cfg *paramConfig) {
	// Apply constraints directly to parameter fields
	if cfg.minimum != nil {
		param.Minimum = cfg.minimum
	}
	if cfg.maximum != nil {
		param.Maximum = cfg.maximum
	}
	if cfg.exclusiveMinimum {
		param.ExclusiveMinimum = cfg.exclusiveMinimum
	}
	if cfg.exclusiveMaximum {
		param.ExclusiveMaximum = cfg.exclusiveMaximum
	}
	if cfg.multipleOf != nil {
		param.MultipleOf = cfg.multipleOf
	}
	if cfg.minLength != nil {
		param.MinLength = cfg.minLength
	}
	if cfg.maxLength != nil {
		param.MaxLength = cfg.maxLength
	}
	if cfg.pattern != "" {
		param.Pattern = cfg.pattern
	}
	if cfg.minItems != nil {
		param.MinItems = cfg.minItems
	}
	if cfg.maxItems != nil {
		param.MaxItems = cfg.maxItems
	}
	if cfg.uniqueItems {
		param.UniqueItems = cfg.uniqueItems
	}
	if len(cfg.enum) > 0 {
		param.Enum = cfg.enum
	}
	if cfg.defaultValue != nil {
		param.Default = cfg.defaultValue
	}

	// OAS 2.0 specific fields
	if cfg.allowEmptyValue {
		param.AllowEmptyValue = cfg.allowEmptyValue
	}
	if cfg.collectionFormat != "" {
		param.CollectionFormat = cfg.collectionFormat
	}

	// Extensions (applicable to all OAS versions)
	if len(cfg.extensions) > 0 {
		param.Extra = cfg.extensions
	}
}

// hasParamConstraints checks if any constraint field is set in the parameter configuration.
// This is used to determine whether schema copying is necessary before applying constraints,
// avoiding unnecessary allocations when no constraints are specified.
//
// Returns true if any of the following are set:
//   - Numeric constraints: minimum, maximum, exclusiveMinimum, exclusiveMaximum, multipleOf
//   - String constraints: minLength, maxLength, pattern
//   - Array constraints: minItems, maxItems, uniqueItems
//   - Value constraints: enum, defaultValue
func hasParamConstraints(cfg *paramConfig) bool {
	return cfg.minimum != nil || cfg.maximum != nil ||
		cfg.exclusiveMinimum || cfg.exclusiveMaximum ||
		cfg.multipleOf != nil ||
		cfg.minLength != nil || cfg.maxLength != nil ||
		cfg.pattern != "" ||
		cfg.minItems != nil || cfg.maxItems != nil ||
		cfg.uniqueItems ||
		len(cfg.enum) > 0 ||
		cfg.defaultValue != nil
}

// ParameterRef returns a reference to a named parameter.
// This method returns the version-appropriate ref path.
func (b *Builder) ParameterRef(name string) string {
	return pathutil.ParameterRef(name, b.version == parser.OASVersion20)
}

// WithParameterRef adds a parameter reference to the operation.
func WithParameterRef(ref string) OperationOption {
	return func(cfg *operationConfig) {
		cfg.parameters = append(cfg.parameters, &parameterBuilder{
			param: &parser.Parameter{
				Ref: ref,
			},
		})
	}
}
