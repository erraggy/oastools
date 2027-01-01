package fixer

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/equalutil"
	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/internal/stringutil"
	"github.com/erraggy/oastools/parser"
)

// fixCSVEnumsOAS2 expands CSV enum values in OAS 2.0 documents.
// This handles a common pattern where enum values for integer/number types
// are mistakenly stored as comma-separated strings (e.g., "1,2,3" instead of [1, 2, 3]).
func (f *Fixer) fixCSVEnumsOAS2(doc *parser.OAS2Document, result *FixResult) {
	if doc == nil {
		return
	}

	// Fix definitions
	for _, name := range maputil.SortedKeys(doc.Definitions) {
		f.fixSchemaCSVEnumsAt(doc.Definitions[name], docpath.Route{}.Child("definitions", name), result)
	}

	// Fix parameters
	for _, name := range maputil.SortedKeys(doc.Parameters) {
		f.fixParameterCSVEnumsOAS2(doc.Parameters[name], docpath.Route{}.Child("parameters", name), result)
	}

	// Fix responses
	for _, name := range maputil.SortedKeys(doc.Responses) {
		f.fixResponseCSVEnumsOAS2(doc.Responses[name], docpath.Route{}.Child("responses", name), result)
	}

	// Fix path operations
	for _, path := range maputil.SortedKeys(doc.Paths) {
		f.fixPathItemCSVEnumsOAS2(doc.Paths[path], docpath.Route{}.Child("paths", path), result)
	}
}

// fixPathItemCSVEnumsOAS2 fixes CSV enums in a path item.
func (f *Fixer) fixPathItemCSVEnumsOAS2(pathItem *parser.PathItem, path docpath.Route, result *FixResult) {
	if pathItem == nil {
		return
	}

	// A path item's parameters apply to every operation it holds, so they are
	// visited once here rather than inside the operation loop below.
	f.fixParametersCSVEnumsOAS2(pathItem.Parameters, path, result)

	operations := parser.GetOperations(pathItem, parser.OASVersion20)
	for _, method := range maputil.SortedKeys(operations) {
		op := operations[method]
		if op == nil {
			continue
		}
		basePath := path.Key(method)

		f.fixParametersCSVEnumsOAS2(op.Parameters, basePath, result)

		if op.Responses != nil {
			f.fixResponseCSVEnumsOAS2(op.Responses.Default, basePath.Field("responses.default"), result)
			for _, code := range maputil.SortedKeys(op.Responses.Codes) {
				f.fixResponseCSVEnumsOAS2(op.Responses.Codes[code], basePath.Child("responses", code), result)
			}
		}
	}
}

// fixParametersCSVEnumsOAS2 fixes CSV enums in one OAS 2.0 parameter list,
// reporting each fix by the parameter's position.
func (f *Fixer) fixParametersCSVEnumsOAS2(params []*parser.Parameter, path docpath.Route, result *FixResult) {
	for i, param := range params {
		f.fixParameterCSVEnumsOAS2(param, path.At("parameters", i), result)
	}
}

// fixParameterCSVEnumsOAS2 fixes CSV enums in one OAS 2.0 parameter.
//
// Only a body parameter describes its values through a schema. Every other `in`
// carries type and enum on the parameter object itself, and OAS 2.0 offers it
// nowhere else to put them, so reaching the enum through Schema alone leaves
// those parameters unexamined (#513).
func (f *Fixer) fixParameterCSVEnumsOAS2(param *parser.Parameter, path docpath.Route, result *FixResult) {
	if param == nil {
		return
	}
	f.fixSchemaCSVEnumsAt(param.Schema, path.Field("schema"), result)
	f.fixTypedCSVEnum(param.Type, &param.Enum, path, result)
	f.fixItemsCSVEnumsOAS2(param.Items, path.Field("items"), result)
}

// fixResponseCSVEnumsOAS2 fixes CSV enums in one OAS 2.0 response: its schema
// and each of its headers.
func (f *Fixer) fixResponseCSVEnumsOAS2(resp *parser.Response, path docpath.Route, result *FixResult) {
	if resp == nil {
		return
	}
	f.fixSchemaCSVEnumsAt(resp.Schema, path.Field("schema"), result)
	for _, name := range maputil.SortedKeys(resp.Headers) {
		f.fixHeaderCSVEnumsOAS2(resp.Headers[name], path.Child("headers", name), result)
	}
}

// fixHeaderCSVEnumsOAS2 fixes CSV enums in one OAS 2.0 response header, which
// declares type and enum directly just as a non-body parameter does.
func (f *Fixer) fixHeaderCSVEnumsOAS2(header *parser.Header, path docpath.Route, result *FixResult) {
	if header == nil {
		return
	}
	f.fixTypedCSVEnum(header.Type, &header.Enum, path, result)
	f.fixItemsCSVEnumsOAS2(header.Items, path.Field("items"), result)
}

// fixItemsCSVEnumsOAS2 fixes CSV enums down an OAS 2.0 items chain. An array
// parameter constrains its elements here, so this is where such a parameter's
// enum lives.
func (f *Fixer) fixItemsCSVEnumsOAS2(items *parser.Items, path docpath.Route, result *FixResult) {
	if items == nil {
		return
	}
	f.fixTypedCSVEnum(items.Type, &items.Enum, path, result)
	f.fixItemsCSVEnumsOAS2(items.Items, path.Field("items"), result)
}

// fixCSVEnumsOAS3 expands CSV enum values in OAS 3.x documents.
func (f *Fixer) fixCSVEnumsOAS3(doc *parser.OAS3Document, result *FixResult) {
	if doc == nil {
		return
	}

	if comp := doc.Components; comp != nil {
		for _, name := range maputil.SortedKeys(comp.Schemas) {
			f.fixSchemaCSVEnumsAt(comp.Schemas[name], docpath.Route{}.Child("components.schemas", name), result)
		}

		for _, name := range maputil.SortedKeys(comp.Parameters) {
			f.fixParameterCSVEnumsOAS3(comp.Parameters[name], docpath.Route{}.Child("components.parameters", name), result)
		}

		for _, name := range maputil.SortedKeys(comp.Headers) {
			f.fixHeaderCSVEnumsOAS3(comp.Headers[name], docpath.Route{}.Child("components.headers", name), result)
		}

		for _, name := range maputil.SortedKeys(comp.RequestBodies) {
			if reqBody := comp.RequestBodies[name]; reqBody != nil {
				f.fixContentCSVEnums(reqBody.Content, docpath.Route{}.Child("components.requestBodies", name).Field("content"), result)
			}
		}

		for _, name := range maputil.SortedKeys(comp.Responses) {
			f.fixResponseCSVEnumsOAS3(comp.Responses[name], docpath.Route{}.Child("components.responses", name), result)
		}

		for _, name := range maputil.SortedKeys(comp.MediaTypes) {
			f.fixMediaTypeCSVEnums(comp.MediaTypes[name], docpath.Route{}.Child("components.mediaTypes", name), result)
		}

		f.fixCallbacksCSVEnums(comp.Callbacks, docpath.Route{}, "components.callbacks", doc.OASVersion, result)

		for _, name := range maputil.SortedKeys(comp.PathItems) {
			f.fixPathItemCSVEnumsOAS3(comp.PathItems[name], docpath.Route{}.Child("components.pathItems", name), doc.OASVersion, result)
		}
	}

	// Fix path operations
	for _, path := range maputil.SortedKeys(doc.Paths) {
		f.fixPathItemCSVEnumsOAS3(doc.Paths[path], docpath.Route{}.Child("paths", path), doc.OASVersion, result)
	}

	// Fix webhooks, which OAS 3.1 places alongside paths rather than under them
	for _, name := range maputil.SortedKeys(doc.Webhooks) {
		f.fixPathItemCSVEnumsOAS3(doc.Webhooks[name], docpath.Route{}.Child("webhooks", name), doc.OASVersion, result)
	}
}

// fixPathItemCSVEnumsOAS3 fixes CSV enums in an OAS 3.x path item. The version
// decides which operations the path item may hold: TRACE arrives in 3.0, QUERY
// and additionalOperations in 3.2.
func (f *Fixer) fixPathItemCSVEnumsOAS3(pathItem *parser.PathItem, path docpath.Route, version parser.OASVersion, result *FixResult) {
	if pathItem == nil {
		return
	}

	// A path item's parameters apply to every operation it holds, so they are
	// visited once here rather than inside the operation loop below.
	f.fixParametersCSVEnumsOAS3(pathItem.Parameters, path, result)

	operations := parser.GetOperations(pathItem, version)
	for _, method := range maputil.SortedKeys(operations) {
		op := operations[method]
		if op == nil {
			continue
		}
		basePath := docpath.OperationAt(path, pathItem.AdditionalOperations, method, op)

		f.fixParametersCSVEnumsOAS3(op.Parameters, basePath, result)

		if op.RequestBody != nil {
			f.fixContentCSVEnums(op.RequestBody.Content, basePath.Field("requestBody.content"), result)
		}

		f.fixCallbacksCSVEnums(op.Callbacks, basePath, "callbacks", version, result)

		if op.Responses != nil {
			f.fixResponseCSVEnumsOAS3(op.Responses.Default, basePath.Field("responses.default"), result)
			for _, code := range maputil.SortedKeys(op.Responses.Codes) {
				f.fixResponseCSVEnumsOAS3(op.Responses.Codes[code], basePath.Child("responses", code), result)
			}
		}
	}
}

// fixParametersCSVEnumsOAS3 fixes CSV enums in one OAS 3.x parameter list,
// reporting each fix by the parameter's position.
func (f *Fixer) fixParametersCSVEnumsOAS3(params []*parser.Parameter, path docpath.Route, result *FixResult) {
	for i, param := range params {
		f.fixParameterCSVEnumsOAS3(param, path.At("parameters", i), result)
	}
}

// fixParameterCSVEnumsOAS3 fixes CSV enums in one OAS 3.x parameter. A
// parameter describes its values through either schema or content, never both.
func (f *Fixer) fixParameterCSVEnumsOAS3(param *parser.Parameter, path docpath.Route, result *FixResult) {
	if param == nil {
		return
	}
	f.fixSchemaCSVEnumsAt(param.Schema, path.Field("schema"), result)
	f.fixContentCSVEnums(param.Content, path.Field("content"), result)
}

// fixHeaderCSVEnumsOAS3 fixes CSV enums in one OAS 3.x header, which takes the
// same schema-or-content form as a parameter.
func (f *Fixer) fixHeaderCSVEnumsOAS3(header *parser.Header, path docpath.Route, result *FixResult) {
	if header == nil {
		return
	}
	f.fixSchemaCSVEnumsAt(header.Schema, path.Field("schema"), result)
	f.fixContentCSVEnums(header.Content, path.Field("content"), result)
}

// fixResponseCSVEnumsOAS3 fixes CSV enums in one OAS 3.x response: each media
// type it offers and each of its headers.
func (f *Fixer) fixResponseCSVEnumsOAS3(resp *parser.Response, path docpath.Route, result *FixResult) {
	if resp == nil {
		return
	}
	f.fixContentCSVEnums(resp.Content, path.Field("content"), result)
	for _, name := range maputil.SortedKeys(resp.Headers) {
		f.fixHeaderCSVEnumsOAS3(resp.Headers[name], path.Child("headers", name), result)
	}
}

// fixContentCSVEnums fixes CSV enums in every media type of a content map.
func (f *Fixer) fixContentCSVEnums(content map[string]*parser.MediaType, path docpath.Route, result *FixResult) {
	for _, mediaType := range maputil.SortedKeys(content) {
		f.fixMediaTypeCSVEnums(content[mediaType], path.Key(mediaType), result)
	}
}

// fixMediaTypeCSVEnums fixes CSV enums in one media type: the schema of the
// payload, and the schema of each item when the payload is sequential.
func (f *Fixer) fixMediaTypeCSVEnums(mediaType *parser.MediaType, path docpath.Route, result *FixResult) {
	if mediaType == nil {
		return
	}
	f.fixSchemaCSVEnumsAt(mediaType.Schema, path.Field("schema"), result)
	f.fixSchemaCSVEnumsAt(mediaType.ItemSchema, path.Field("itemSchema"), result)
	f.fixEncodingsCSVEnums(mediaType.Encoding, mediaType.ItemEncoding, mediaType.PrefixEncoding, path, result)
}

// fixEncodingCSVEnums fixes CSV enums in one encoding: the headers it declares
// for the part it encodes, and the encodings it nests.
func (f *Fixer) fixEncodingCSVEnums(encoding *parser.Encoding, path docpath.Route, result *FixResult) {
	if encoding == nil {
		return
	}
	for _, name := range maputil.SortedKeys(encoding.Headers) {
		f.fixHeaderCSVEnumsOAS3(encoding.Headers[name], path.Child("headers", name), result)
	}
	f.fixEncodingsCSVEnums(encoding.Encoding, encoding.ItemEncoding, encoding.PrefixEncoding, path, result)
}

// fixEncodingsCSVEnums fixes CSV enums in the three places an encoding may
// nest another, which a media type and an encoding hold alike: by property
// name, for each item of a sequence, and positionally for its leading items.
func (f *Fixer) fixEncodingsCSVEnums(
	byName map[string]*parser.Encoding,
	item *parser.Encoding,
	prefix []*parser.Encoding,
	path docpath.Route,
	result *FixResult,
) {
	for _, name := range maputil.SortedKeys(byName) {
		f.fixEncodingCSVEnums(byName[name], path.Child("encoding", name), result)
	}
	f.fixEncodingCSVEnums(item, path.Field("itemEncoding"), result)
	for i, encoding := range prefix {
		f.fixEncodingCSVEnums(encoding, path.At("prefixEncoding", i), result)
	}
}

// fixCallbacksCSVEnums fixes CSV enums in the callbacks map that field holds in
// the object at path. Each callback holds path items keyed by a runtime
// expression, so an enum may be declared as deeply inside one as inside the
// document's own paths.
func (f *Fixer) fixCallbacksCSVEnums(
	callbacks map[string]*parser.Callback,
	path docpath.Route,
	field string,
	version parser.OASVersion,
	result *FixResult,
) {
	for _, name := range maputil.SortedKeys(callbacks) {
		callback := callbacks[name]
		if callback == nil {
			continue
		}
		at := path.Child(field, name)
		for _, expression := range maputil.SortedKeys(*callback) {
			f.fixPathItemCSVEnumsOAS3((*callback)[expression], at.Key(expression), version, result)
		}
	}
}

// fixSchemaCSVEnumsAt recursively fixes CSV enum values in a schema.
func (f *Fixer) fixSchemaCSVEnumsAt(schema *parser.Schema, path docpath.Route, result *FixResult) {
	if schema == nil {
		return
	}

	f.fixTypedCSVEnum(csvEnumType(schema), &schema.Enum, path, result)

	// Recurse into nested schemas
	for _, propName := range maputil.SortedKeys(schema.Properties) {
		f.fixSchemaCSVEnumsAt(schema.Properties[propName], path.Child("properties", propName), result)
	}

	// Schema-or-bool fields, each of which may also hold the OAS 2.0 tuple form
	for _, field := range []struct {
		name  string
		value any
	}{
		{"items", schema.Items},
		{"additionalProperties", schema.AdditionalProperties},
		{"additionalItems", schema.AdditionalItems},
		{"unevaluatedProperties", schema.UnevaluatedProperties},
		{"unevaluatedItems", schema.UnevaluatedItems},
	} {
		for i, contained := range schemautil.SchemaOrBoolSchemas(field.value) {
			f.fixSchemaCSVEnumsAt(contained, path.At(field.name, i), result)
		}
	}

	// Composition
	for _, branch := range []struct {
		name    string
		schemas []*parser.Schema
	}{
		{"allOf", schema.AllOf},
		{"anyOf", schema.AnyOf},
		{"oneOf", schema.OneOf},
		{"prefixItems", schema.PrefixItems},
	} {
		for i, member := range branch.schemas {
			f.fixSchemaCSVEnumsAt(member, path.At(branch.name, i), result)
		}
	}

	// Single-schema keywords
	for _, single := range []struct {
		name   string
		schema *parser.Schema
	}{
		{"not", schema.Not},
		{"contains", schema.Contains},
		{"propertyNames", schema.PropertyNames},
		{"if", schema.If},
		{"then", schema.Then},
		{"else", schema.Else},
		{"contentSchema", schema.ContentSchema},
	} {
		if single.schema != nil {
			f.fixSchemaCSVEnumsAt(single.schema, path.Field(single.name), result)
		}
	}

	// Keyword maps
	for _, keyed := range []struct {
		name    string
		schemas map[string]*parser.Schema
	}{
		{"dependentSchemas", schema.DependentSchemas},
		{"patternProperties", schema.PatternProperties},
		{"$defs", schema.Defs},
	} {
		for _, name := range maputil.SortedKeys(keyed.schemas) {
			f.fixSchemaCSVEnumsAt(keyed.schemas[name], path.Child(keyed.name, name), result)
		}
	}
}

// csvEnumType returns the type an expanded enum of schema would have: number or
// integer, the wider one where the schema names both, and "" where the schema
// names neither or a string as well, which a CSV text is a valid value of.
func csvEnumType(schema *parser.Schema) string {
	if len(schema.Enum) == 0 {
		return ""
	}
	types := schemautil.GetSchemaTypes(schema)
	switch {
	case slices.Contains(types, "string"):
		return ""
	case slices.Contains(types, "number"):
		return "number"
	case slices.Contains(types, "integer"):
		return "integer"
	default:
		return ""
	}
}

// fixTypedCSVEnum expands one enum declaration in place and records the fix.
// The enum is addressed through a pointer because the declaration may be a
// schema's or an OAS 2.0 parameter's, header's, or items' own, and those share
// no type.
func (f *Fixer) fixTypedCSVEnum(schemaType string, enum *[]any, path docpath.Route, result *FixResult) {
	// A run that has reached MaxOutputBytes expands nothing more. The walk goes
	// on to its end, which costs no more than reading the document.
	if result.output.reached {
		return
	}
	// The expansion stops at one value more than there is room for, which add
	// then refuses: one enum can list a CSV text any number of times.
	expanded, skipped, hadExpansion := expandCSVEnumValues(schemaType, *enum, result.output.room(enumValueBytes))
	if !hadExpansion || len(expanded) == 0 {
		return
	}
	if !result.output.add(FixTypeEnumCSVExpanded, int64(len(expanded))*enumValueBytes) {
		return
	}

	before := *enum
	*enum = expanded

	f.addFix(result, func() Fix {
		description := fmt.Sprintf("expanded CSV enum string to %d individual values", len(expanded))
		if skipped.count > 0 {
			description = fmt.Sprintf("expanded CSV enum string to %d values (skipped %d invalid: %s)",
				len(expanded), skipped.count, quotedList(skipped.first, skipped.count))
		}
		return Fix{
			Type:        FixTypeEnumCSVExpanded,
			Path:        path.String(),
			Description: description,
			Before:      before,
			After:       expanded,
		}
	})
}

// quotedList joins values as a description quotes them: each one shortened, and
// once the list is long the number of those left out in their place. values are
// the first of count.
func quotedList(values []string, count int) string {
	var b strings.Builder
	for i, value := range values {
		if i > 0 {
			b.WriteString(", ")
		}
		if b.Len() >= stringutil.MaxQuotedPath {
			fmt.Fprintf(&b, "... and %d more", count-i)
			return b.String()
		}
		b.WriteString(stringutil.Quoted(value))
	}
	if count > len(values) {
		fmt.Fprintf(&b, ", ... and %d more", count-len(values))
	}
	return b.String()
}

// skippedParts is the parts of an enum's CSV texts that are no number of its
// type: how many, and the first of them, which are all a description names. One
// enum can list a text of many such parts any number of times, so a list of
// every one is as long as the document's author likes.
type skippedParts struct {
	count int
	first []string
}

// maxSkippedNamed is how many skipped parts are kept to be named. quotedList
// stops at stringutil.MaxQuotedPath bytes, and each part takes at least one.
const maxSkippedNamed = stringutil.MaxQuotedPath

func (s *skippedParts) add(part string) {
	s.count++
	if len(s.first) < maxSkippedNamed {
		s.first = append(s.first, part)
	}
}

// isCSVEnumCandidate returns true if the enum declared under schemaType looks
// like it contains CSV values that should be expanded.
func isCSVEnumCandidate(schemaType string, enum []any) bool {
	if len(enum) == 0 {
		return false
	}

	// Only apply to integer or number types
	if schemaType != "integer" && schemaType != "number" {
		return false
	}

	// Check if any enum value is a string containing a comma
	for _, v := range enum {
		if s, ok := v.(string); ok && strings.Contains(s, ",") {
			return true
		}
	}

	return false
}

// expandCSVEnumValues expands CSV strings in enum values to individual values.
// Returns the expanded enum, the parts that were skipped due to parse errors,
// and whether any expansion occurred. Invalid values within a CSV string
// (e.g., non-numeric strings for integer type) are tracked in skipped.
//
// It stops once the expanded enum holds more than most values, and returns what
// it has: the caller keeps none of an enum that long.
func expandCSVEnumValues(schemaType string, enum []any, most int) (expanded []any, skipped skippedParts, hadExpansion bool) {
	if !isCSVEnumCandidate(schemaType, enum) {
		return enum, skipped, false
	}
	// A candidate holds a CSV text. This is said here and not where the loop
	// meets one, since a loop that stops for want of room may not get that far.
	hadExpansion = true

	for _, v := range enum {
		if len(expanded) > most {
			break
		}
		switch val := v.(type) {
		case string:
			if strings.Contains(val, ",") {
				// This is a CSV string - expand it
				for part := range strings.SplitSeq(val, ",") {
					part = strings.TrimSpace(part)
					if part == "" {
						continue
					}
					parsed, ok := parseNumericValue(part, schemaType)
					if !ok {
						// Track skipped parts for reporting
						skipped.add(part)
						continue
					}
					expanded = append(expanded, parsed)
					if len(expanded) > most {
						break
					}
				}
			} else {
				// Single value string - keep as-is
				expanded = append(expanded, val)
			}
		default:
			// Keep non-string values (already proper numeric types)
			expanded = append(expanded, v)
		}
	}

	return expanded, skipped, hadExpansion
}

// maxExactInteger is the size from which a float64 may stand for an integer
// other than the one written.
const maxExactInteger = 1 << 53

// maxNumberText is the longest text, in bytes, that is read as a number.
// strconv.ParseFloat keeps 800 digits and reads the first five of an exponent.
// Past the one, or with enough zeros to make up for the other, it reads some
// texts as another number: 1 written as 0.000...1e100000 as 0.
const maxNumberText = 800

// parseNumericValue parses a string into the numeric type schemaType names, and
// reports whether it is one. It makes no error to say why not: a CSV text can
// hold any number of parts that are not. NaN and the infinities are none, since
// JSON has no way to write them, and neither is a text over maxNumberText.
//
// A whole number written in digits alone is an int64 or a uint64 under either
// type, and is read in base 10 whatever it begins with: a float64 would round a
// large one, and YAML would spell a million 1e+06. One written with a point or an
// exponent is a float64 under "number".
func parseNumericValue(s string, schemaType string) (any, bool) {
	if schemaType != "integer" && schemaType != "number" || len(s) > maxNumberText {
		return nil, false
	}
	// A part that is no number is refused here, by the one call that makes an
	// error of its own for it.
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return nil, false
	}
	if v != math.Trunc(v) {
		return v, schemaType == "number"
	}
	if whole, err := strconv.ParseInt(s, 10, 64); err == nil {
		return whole, true
	}
	if v >= math.MaxInt64 {
		if whole, err := strconv.ParseUint(s, 10, 64); err == nil {
			return whole, true
		}
	}
	if schemaType == "number" {
		return v, true
	}
	// JSON Schema counts 1.0 and 1e3 as integers, in JSON's spelling, and not
	// 1.9999999999999999, which v holds as 2.
	return int64(v), math.Abs(v) < maxExactInteger && equalutil.IsWholeJSONNumber(s)
}
