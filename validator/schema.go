package validator

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/internal/stringutil"
	"github.com/erraggy/oastools/parser"
)

// validateSchemaName checks if a schema name is valid (non-empty, non-whitespace).
func (v *Validator) validateSchemaName(name string, pathPrefix docpath.Route, result *ValidationResult) {
	if name == "" {
		v.addError(result, pathPrefix, "schema name cannot be empty",
			withField("name"),
			withValue(""),
		)
		return
	}
	if strings.TrimSpace(name) == "" {
		v.addError(result, pathPrefix.Key(name),
			fmt.Sprintf("schema name cannot be whitespace-only: %q", stringutil.Quoted(name)),
			withField("name"),
			withValue(name),
		)
	}
}

// validateSchemaAt performs basic schema validation
func (v *Validator) validateSchemaAt(schema *parser.Schema, path docpath.Route, result *ValidationResult) {
	v.validateSchemaWithVisited(schema, path, result, make(map[*parser.Schema]bool), 0)
}

// validateSchemaWithVisited performs basic schema validation with cycle
// detection. visited holds the schemas the walk has been to, with true for one
// visited where it counts and false for one visited only where it is ignored.
func (v *Validator) validateSchemaWithVisited(schema *parser.Schema, path docpath.Route, result *ValidationResult, visited map[*parser.Schema]bool, depth int) {
	if schema == nil {
		return
	}

	// Before OAS 3.1 whatever stands beside a $ref is ignored.
	defer v.leaveIgnored(v.enterIgnored(!schemaDialect2020Applies(v.oasVersion) && v.isReference(schema.Ref, path)))
	if v.skipsIgnored() {
		return
	}

	// Each schema is visited once, which is what ends a cycle, and once more
	// if the first visit was in an ignored place and this one is not.
	counted, seen := visited[schema]
	if counted || (seen && v.ignored) {
		return
	}
	visited[schema] = !v.ignored

	// A bare-boolean schema has no keywords, so it is the whole check when
	// present: nothing below applies to it.
	if _, isBool := schema.IsBool(); isBool {
		if !seen {
			v.validateBoolSchemaVersion(schema, path, result)
		}
		return
	}

	// Check for excessive nesting depth to prevent resource exhaustion
	if depth > maxSchemaNestingDepth {
		v.addError(result, path,
			fmt.Sprintf("Schema nesting depth (%d) exceeds maximum allowed (%d)", depth, maxSchemaNestingDepth),
			withSpecRef(getJSONSchemaRef()),
		)
		return
	}

	// These speak in an ignored place too, so the first visit was enough.
	if !seen {
		// Validate enum values match the schema type
		if len(schema.Enum) > 0 && schema.Type != "" {
			v.validateEnumValues(schema, path, result)
		}

		// Validate type-specific constraints
		v.validateSchemaTypeConstraints(schema, path, result)

		// Validate the discriminator meets the varying requirements of each OAS version
		v.validateDiscriminatorFormAt(schema, path, result)

		// Validate the OAS 3.2 schema-level fields (xml.nodeType, discriminator.defaultMapping)
		v.validateOAS32SchemaFields(schema, path, result)
	}

	// Validate that type names types this version has
	v.validateSchemaType(schema, path, depth, result)
	v.validateOAS30Type(schema, path, result)
	v.validateNullableRemoved(schema, path, result)

	// `required` is deliberately not checked against `properties`: it constrains
	// the instance, and allOf siblings, additionalProperties, patternProperties
	// and composition into another schema can each supply the name (#605).

	// Validate nested schemas
	v.validateNestedSchemas(schema, path, result, visited, depth)
}

// validateHeldSchema validates a schema that the object at path holds at the given
// step. It is not inlined: see heldAt.
//
//go:noinline
func (v *Validator) validateHeldSchema(schema *parser.Schema, path docpath.Route, at heldAt, result *ValidationResult, visited map[*parser.Schema]bool, depth int) {
	v.validateSchemaWithVisited(schema, at.from(path), result, visited, depth)
}

// validateEnumValues reports enum values that do not match the schema type.
//
// The report is a warning. JSON Schema lets an enum hold a value of any type, so
// a schema whose enum has a member of the wrong type is valid; the member is one
// no instance can match, which usually means a mistake in the document but does
// not make the document invalid.
//
// A nullable enum lists null among its values, and each version spells
// nullability differently: OAS 3.0 has `nullable: true`, OAS 2.0 has the
// `x-nullable` extension that generators and the OAS 2.0 converter write, and
// OAS 3.1 and later put it in `type`, where the array form never reaches this
// check. A null member is accepted only where its version's spelling is set.
func (v *Validator) validateEnumValues(schema *parser.Schema, path docpath.Route, result *ValidationResult) {
	nullAllowed := v.schemaIsNullable(schema)

	for i, enumVal := range schema.Enum {
		if enumVal == nil && nullAllowed {
			continue
		}

		enumPath := path.At("enum", i)

		switch schema.Type {
		case "string":
			if _, ok := enumVal.(string); !ok {
				v.addEnumTypeMismatch(result, enumPath, "Enum value must be a string (found "+enumMemberKind(enumVal)+")", enumVal)
			}
		case "integer":
			isNumber, isInteger := enumNumberKind(enumVal)
			if isInteger {
				continue
			}
			message := "Enum value must be an integer (found " + enumMemberKind(enumVal) + ")"
			if isNumber && !isNonFiniteFloat(enumVal) {
				message = fmt.Sprintf("Enum value must be an integer (found %v)", enumVal)
			}
			v.addEnumTypeMismatch(result, enumPath, message, enumVal)
		case "number":
			if isNumber, _ := enumNumberKind(enumVal); !isNumber || isNonFiniteFloat(enumVal) {
				v.addEnumTypeMismatch(result, enumPath, "Enum value must be a number (found "+enumMemberKind(enumVal)+")", enumVal)
			}
		case "boolean":
			if _, ok := enumVal.(bool); !ok {
				v.addEnumTypeMismatch(result, enumPath, "Enum value must be a boolean (found "+enumMemberKind(enumVal)+")", enumVal)
			}
		case "null":
			if enumVal != nil {
				v.addEnumTypeMismatch(result, enumPath, "Enum value must be null", enumVal)
			}
		}
	}
}

// enumMemberKind names what an enum member is, in the document's terms, for the
// warning about a member of the wrong type. A parse holds the number 1 as an int
// when it read YAML and as a float64 when it read JSON, so naming the Go type
// gave one document two messages.
//
// A NaN or an infinity, which only YAML can write, is named as YAML writes it,
// since it is the one number a number enum warns about.
//
// A value of a type no parse yields, which only a document built in Go can
// hold, is named by its Go type.
func enumMemberKind(val any) string {
	switch val.(type) {
	case nil:
		return "null"
	case string:
		return "string"
	case bool:
		return "boolean"
	case []any:
		return "array"
	case map[string]any, map[any]any:
		return "object"
	case time.Time:
		return "date"
	}
	if isNonFiniteFloat(val) {
		return nonFiniteText(val)
	}
	if isNumber, _ := enumNumberKind(val); isNumber {
		return "number"
	}
	return fmt.Sprintf("%T", val)
}

// nonFiniteText writes a NaN or an infinity as YAML does.
func nonFiniteText(val any) string {
	var f float64
	switch n := val.(type) {
	case float32:
		f = float64(n)
	case float64:
		f = n
	}
	switch {
	case math.IsInf(f, 1):
		return ".inf"
	case math.IsInf(f, -1):
		return "-.inf"
	}
	return ".nan"
}

// addEnumTypeMismatch records an enum member that does not match the schema's
// type as a warning.
func (v *Validator) addEnumTypeMismatch(result *ValidationResult, enumPath docpath.Route, message string, enumVal any) {
	v.addSchemaWarning(result, enumPath, message,
		withField("enum"),
		withValue(enumVal),
	)
}

// addSchemaWarning records a warning about a schema. A schema that no value can
// satisfy is valid JSON Schema, so it is something to point out, not a reason to
// fail a document.
func (v *Validator) addSchemaWarning(result *ValidationResult, path docpath.Route, message string, opts ...func(*ValidationError)) {
	v.addWarning(result, path, message, append([]func(*ValidationError){withSpecRef(getJSONSchemaRef())}, opts...)...)
}

// schemaIsNullable reports whether schema declares itself nullable in the
// spelling its document's OAS version uses.
func (v *Validator) schemaIsNullable(schema *parser.Schema) bool {
	switch {
	case isOAS30x(v.oasVersion):
		return schema.Nullable
	case v.oasVersion == parser.OASVersion20:
		return schemautil.HasNullableExtension(schema)
	}
	return false
}

// enumNumberKind reports whether an enum member is a number and whether it is an
// integer. Which Go type a number has depends on where it came from: YAML yields
// int, uint64 above the int64 range, or float64; JSON yields float64 for every
// number, including one past 2^63; a document built in Go can hold any width.
// A float64 is an integer when it is finite and has no fractional part, which
// holds past the int64 range too, so the test is math.Trunc and not a round trip
// through int64.
func enumNumberKind(val any) (isNumber, isInteger bool) {
	switch n := val.(type) {
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return true, true
	case float32:
		return true, isIntegralFloat(float64(n))
	case float64:
		return true, isIntegralFloat(n)
	}
	return false, false
}

// isNonFiniteFloat reports whether val is a NaN or an infinity, which YAML can
// decode (.inf, .nan) and JSON cannot spell, so neither is a JSON number.
func isNonFiniteFloat(val any) bool {
	switch n := val.(type) {
	case float32:
		return math.IsInf(float64(n), 0) || math.IsNaN(float64(n))
	case float64:
		return math.IsInf(n, 0) || math.IsNaN(n)
	}
	return false
}

// isIntegralFloat reports whether f is finite and has no fractional part.
func isIntegralFloat(f float64) bool {
	return !math.IsInf(f, 0) && !math.IsNaN(f) && f == math.Trunc(f)
}

// validateSchemaTypeConstraints validates type-specific constraints for a schema
func (v *Validator) validateSchemaTypeConstraints(schema *parser.Schema, path docpath.Route, result *ValidationResult) {
	if schema.Type == "" {
		return
	}

	switch schema.Type {
	case "array":
		// No OAS version requires `items` on an array-typed *Schema Object*.
		// It is absent from schema.yaml, meta.yaml and dialect.yaml, and no
		// version's prose states it. OAS 2.0 does require it when `type` is
		// "array" — but only on the Items Object and on non-body Parameters
		// and Headers, which are `parser.Items`, not `parser.Schema`. That
		// rule lives in validateOAS2PrimitiveParameter,
		// validateOAS2ResponseHeaders and validateOAS2Items.
	case "string":
		// Validate min/max length
		if schema.MinLength != nil && schema.MaxLength != nil && *schema.MinLength > *schema.MaxLength {
			v.addSchemaWarning(result, path,
				fmt.Sprintf("minLength (%d) cannot be greater than maxLength (%d), so no string can satisfy this schema", *schema.MinLength, *schema.MaxLength),
			)
		}
	case "number", "integer":
		// Validate minimum/maximum
		if schema.Minimum != nil && schema.Maximum != nil && *schema.Minimum > *schema.Maximum {
			v.addSchemaWarning(result, path,
				fmt.Sprintf("minimum (%v) cannot be greater than maximum (%v), so no number can satisfy this schema", *schema.Minimum, *schema.Maximum),
			)
		}
	}
}

// validateBoolSchemaVersion rejects the bare-boolean schema form for the
// versions that predate it.
//
// JSON Schema 2020-12 allows `true` and `false` wherever a schema is expected,
// and OAS 3.1 adopted that dialect wholesale. OAS 3.0 is based on an earlier
// draft where a schema is always an object, and OAS 2.0 more so. The parser
// accepts the form regardless of version — a Schema Object is decoded before
// the document version is known to it — which makes this check the only thing
// standing between a 3.0 document and a silently accepted boolean schema.
//
// The same division of labour as validateDiscriminatorFormAt.
func (v *Validator) validateBoolSchemaVersion(schema *parser.Schema, path docpath.Route, result *ValidationResult) {
	// An unrecognized version says nothing about which forms are legal.
	if !v.oasVersion.IsValid() || v.oasVersion >= parser.OASVersion310 {
		return
	}
	b, _ := schema.IsBool()
	v.addError(result, path,
		fmt.Sprintf("Boolean schemas (%t) require OpenAPI 3.1 or later; in this version a schema must be an object", b),
		withSpecRef(getJSONSchemaRef()),
		withValue(b),
	)
}

// isOAS30x reports whether the given version is in the OAS 3.0.x family,
// where "null" is not a valid schema type.
func isOAS30x(version parser.OASVersion) bool {
	return version >= parser.OASVersion300 && version <= parser.OASVersion304
}

// validateDiscriminatorFormAt checks that a schema's discriminator uses the
// form its OAS version requires: a bare string in OAS 2.0, an object with
// propertyName in OAS 3.0+.
//
// The parser accepts both forms regardless of version, because a Schema Object
// is decoded before the document version is known to it. That makes this check
// the only thing standing between a document and a silently accepted
// cross-dialect discriminator.
func (v *Validator) validateDiscriminatorFormAt(schema *parser.Schema, path docpath.Route, result *ValidationResult) {
	if schema.Discriminator == nil {
		return
	}

	// An unrecognized version says nothing about which form is correct, so
	// there is nothing to enforce. ValidateParsed always sets this; a
	// hand-assembled ParseResult may not.
	if !v.oasVersion.IsValid() {
		return
	}

	switch {
	case v.oasVersion == parser.OASVersion20 && !schema.Discriminator.StringForm:
		v.addError(result, path,
			"discriminator must be a string naming the property in OpenAPI 2.0; the object form with 'propertyName' was introduced in OpenAPI 3.0",
			withSpecRef("https://spec.openapis.org/oas/v2.0.html#schema-object"),
			withField("discriminator"),
			withValue(schema.Discriminator.PropertyName),
		)

	case v.oasVersion != parser.OASVersion20 && schema.Discriminator.StringForm:
		v.addError(result, path,
			"discriminator must be an object with 'propertyName' in OpenAPI 3.0+; the bare string form is OpenAPI 2.0 only",
			withSpecRef("https://spec.openapis.org/oas/v3.0.0.html#discriminator-object"),
			withField("discriminator"),
			withValue(schema.Discriminator.PropertyName),
		)

	case v.oasVersion != parser.OASVersion20 && schema.Discriminator.PropertyName == "":
		// `propertyName` is REQUIRED by the Discriminator Object in every 3.x
		// version, and the 3.2 meta schema asserts it (`required`).
		v.addError(result, path.Field("discriminator"),
			"discriminator must include 'propertyName', the name of the property that holds the discriminating value",
			withSpecRef(v.specRef("#discriminator-object")),
			withField("propertyName"),
		)
	}
}

// validateNestedSchemas validates every schema that schema holds directly
func (v *Validator) validateNestedSchemas(schema *parser.Schema, path docpath.Route, result *ValidationResult, visited map[*parser.Schema]bool, depth int) {
	nextDepth := depth + 1

	// Validate properties, in order: a schema that two of them share is reported
	// at the first.
	//
	// The names go after those of the schemas around this one, so that the walk
	// allocates one buffer and not one for each schema.
	outer := len(v.propNames)
	v.propNames = slices.AppendSeq(v.propNames, maps.Keys(schema.Properties))
	names := v.propNames[outer:]
	slices.Sort(names)
	for _, propName := range names {
		if propSchema := schema.Properties[propName]; propSchema != nil {
			v.validateHeldSchema(propSchema, path, atKey("properties", propName), result, visited, nextDepth)
		}
	}
	v.propNames = v.propNames[:outer]

	// Validate additionalProperties
	for i, addProps := range schemautil.SchemaOrBoolSchemas(schema.AdditionalProperties) {
		v.validateHeldSchema(addProps, path, atIndex("additionalProperties", i), result, visited, nextDepth)
	}

	// Validate items
	for i, items := range schemautil.SchemaOrBoolSchemas(schema.Items) {
		v.validateHeldSchema(items, path, atIndex("items", i), result, visited, nextDepth)
	}

	// Validate allOf
	for i, subSchema := range schema.AllOf {
		if subSchema == nil {
			continue
		}
		v.validateHeldSchema(subSchema, path, atIndex("allOf", i), result, visited, nextDepth)
	}

	// Validate the keywords JSON Schema 2020-12 brought
	v.validateDialectSchemas(schema, path, result, visited, nextDepth)

	// OAS 2.0 takes allOf from JSON Schema and leaves out the three below.
	defer v.leaveIgnored(v.enterIgnored(v.oasVersion == parser.OASVersion20))

	// Validate oneOf
	for i, subSchema := range schema.OneOf {
		if subSchema == nil {
			continue
		}
		v.validateHeldSchema(subSchema, path, atIndex("oneOf", i), result, visited, nextDepth)
	}

	// Validate anyOf
	for i, subSchema := range schema.AnyOf {
		if subSchema == nil {
			continue
		}
		v.validateHeldSchema(subSchema, path, atIndex("anyOf", i), result, visited, nextDepth)
	}

	// Validate not
	if schema.Not != nil {
		v.validateHeldSchema(schema.Not, path, atField("not"), result, visited, nextDepth)
	}
}
