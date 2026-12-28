// headers.go converts Header Objects between the OAS 2.0 and OAS 3.x spellings.
//
// parser.Header is a union of both dialects: Schema, Style, Explode and Content
// are OAS 3.0+, Type, Format, Items and CollectionFormat are OAS 2.0. Each
// direction clears the fields it does not own.

package converter

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/equalutil"
	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/internal/paramutil"
	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/parser"
)

// oas2PrimitiveTypes are the type values a Swagger 2.0 Header Object, Items
// Object and non-body parameter accept.
var oas2PrimitiveTypes = map[string]bool{
	"string":  true,
	"number":  true,
	"integer": true,
	"boolean": true,
	"array":   true,
}

// oas2PrimitiveType reports the type OAS 2.0 can name in a position that takes a
// type declaration, reporting and falling back to string for any other.
func (c *Converter) oas2PrimitiveType(t, subject string, result *ConversionResult, path docpath.Route) string {
	if t == "" || oas2PrimitiveTypes[t] {
		return t
	}
	c.addIssueWithContext(result, path,
		fmt.Sprintf("%s has type '%s', which OAS 2.0 cannot name here; recorded as 'string'", subject, quoted(t)),
		"A Swagger 2.0 Header Object, Items Object and non-body parameter accept only string, number, integer, boolean or array. Describe the value with one of those, or carry it in the body where a Schema Object is allowed")
	return "string"
}

// componentHeadersPrefix is the only $ref target an OAS 3.x Header Object can name.
const componentHeadersPrefix = "#/components/headers/"

// oas2TypedValue is the OAS 2.0 "typed value" field set that a Parameter, a
// Header and an Items Object spell identically, and OAS 3.x replaces with a
// Schema Object.
type oas2TypedValue struct {
	Type             string
	Format           string
	Default          any
	Enum             []any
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
	MultipleOf       *float64
	Items            *parser.Items
	CollectionFormat string
	// Extra holds the extensions of the schema the value was read from.
	Extra map[string]any
}

func oas2TypedValueOfHeader(h *parser.Header) oas2TypedValue {
	return oas2TypedValue{
		Type: h.Type, Format: h.Format,
		Default: deepCopyValue(h.Default), Enum: deepCopyEnumValues(h.Enum),
		Maximum: clonePtr(h.Maximum), ExclusiveMaximum: h.ExclusiveMaximum,
		Minimum: clonePtr(h.Minimum), ExclusiveMinimum: h.ExclusiveMinimum,
		MaxLength: clonePtr(h.MaxLength), MinLength: clonePtr(h.MinLength), Pattern: h.Pattern,
		MaxItems: clonePtr(h.MaxItems), MinItems: clonePtr(h.MinItems), UniqueItems: h.UniqueItems,
		MultipleOf: clonePtr(h.MultipleOf), Items: h.Items.DeepCopy(), CollectionFormat: h.CollectionFormat,
	}
}

func oas2TypedValueOfParameter(p *parser.Parameter) oas2TypedValue {
	return oas2TypedValue{
		Type: p.Type, Format: p.Format,
		Default: deepCopyValue(p.Default), Enum: deepCopyEnumValues(p.Enum),
		Maximum: clonePtr(p.Maximum), ExclusiveMaximum: p.ExclusiveMaximum,
		Minimum: clonePtr(p.Minimum), ExclusiveMinimum: p.ExclusiveMinimum,
		MaxLength: clonePtr(p.MaxLength), MinLength: clonePtr(p.MinLength), Pattern: p.Pattern,
		MaxItems: clonePtr(p.MaxItems), MinItems: clonePtr(p.MinItems), UniqueItems: p.UniqueItems,
		MultipleOf: clonePtr(p.MultipleOf), Items: p.Items.DeepCopy(), CollectionFormat: p.CollectionFormat,
	}
}

// oas2TypedValueToSchema builds the OAS 3.x Schema Object that an OAS 2.0 typed
// value describes. subject names the object in diagnostics.
//
// OAS 3.1 spells an exclusive bound as a number rather than a flag on
// maximum/minimum, so a true with no bound beside it has nothing to become.
func (c *Converter) oas2TypedValueToSchema(v oas2TypedValue, subject string, result *ConversionResult, path docpath.Route) *parser.Schema {
	s := &parser.Schema{
		Type:        v.Type,
		Format:      v.Format,
		Default:     v.Default,
		Enum:        v.Enum,
		Maximum:     v.Maximum,
		Minimum:     v.Minimum,
		MaxLength:   v.MaxLength,
		MinLength:   v.MinLength,
		Pattern:     v.Pattern,
		MaxItems:    v.MaxItems,
		MinItems:    v.MinItems,
		UniqueItems: v.UniqueItems,
		MultipleOf:  v.MultipleOf,
	}

	if v.ExclusiveMaximum {
		switch {
		case !c.isOAS31OrLater(result.TargetOASVersion):
			s.ExclusiveMaximum = true
		case v.Maximum != nil:
			s.ExclusiveMaximum = *v.Maximum
			s.Maximum = nil
		default:
			c.addIssueWithContext(result, path,
				fmt.Sprintf("%s has 'exclusiveMaximum: true' but no 'maximum' value; constraint dropped in OAS 3.1 conversion", subject),
				"Add a 'maximum' value to preserve this exclusive boundary in OAS 3.1")
		}
	}
	if v.ExclusiveMinimum {
		switch {
		case !c.isOAS31OrLater(result.TargetOASVersion):
			s.ExclusiveMinimum = true
		case v.Minimum != nil:
			s.ExclusiveMinimum = *v.Minimum
			s.Minimum = nil
		default:
			c.addIssueWithContext(result, path,
				fmt.Sprintf("%s has 'exclusiveMinimum: true' but no 'minimum' value; constraint dropped in OAS 3.1 conversion", subject),
				"Add a 'minimum' value to preserve this exclusive boundary in OAS 3.1")
		}
	}

	if v.Items != nil {
		s.Items = convertOAS2ItemsToSchema(c, v.Items, result, path.Field("items"))
		if v.Type == schemaTypeArray {
			c.reportNestedArray(v.Items, subject, result, path)
		}
	}

	return s
}

// convertOAS2HeaderToOAS3 promotes an OAS 2.0 header's type declaration into the
// Schema Object OAS 3.x uses, leaving no OAS 2.0 field on the result.
func (c *Converter) convertOAS2HeaderToOAS3(header *parser.Header, result *ConversionResult, path docpath.Route) *parser.Header {
	if header == nil {
		return nil
	}

	converted := &parser.Header{
		Ref:         header.Ref,
		Description: header.Description,
		Required:    header.Required,
		Extra:       parser.DeepCopyExtensions(header.Extra),
	}

	c.flagFromExtension(&converted.Extra, schemautil.ExtensionDeprecated, "deprecated", &converted.Deprecated, result, path)
	c.exampleFromExtension(&converted.Extra, &converted.Example, result, path)

	switch {
	case header.Schema != nil:
		// Already the OAS 3.x spelling, and still subject to the per-schema passes.
		converted.Schema = c.convertOAS2SchemaToOAS3(header.Schema, result.TargetOASVersion, result, path.Field("schema"))
	case header.Type != "":
		converted.Schema = c.oas2TypedValueToSchema(oas2TypedValueOfHeader(header), "Header", result, path)
		if header.Type == schemaTypeArray {
			c.reportNonCSV(header.CollectionFormat, "Header", result, path)
		}
	}

	return converted
}

// convertOAS3HeaderToOAS2 demotes an OAS 3.x header's Schema Object to the type
// declaration OAS 2.0 uses, and reports the OAS 3.x-only fields that have no
// OAS 2.0 spelling. The schema goes through the OAS 2.0 schema conversion before
// anything is read off it.
func (c *Converter) convertOAS3HeaderToOAS2(header *parser.Header, result *ConversionResult, path docpath.Route) *parser.Header {
	if header == nil {
		return nil
	}

	converted := &parser.Header{
		Description: header.Description,
		Extra:       parser.DeepCopyExtensions(header.Extra),
	}

	// The Swagger 2.0 Header Object lists no $ref member and forbids the unlisted.
	// A reference still present here is one the caller could not inline.
	if header.Ref != "" {
		advice := "A Swagger 2.0 Header Object takes no '$ref'. Define the header inline"
		if strings.HasPrefix(header.Ref, componentHeadersPrefix) {
			advice = "OAS 2.0 has no components.headers section. Define the header inline, or add the missing component so it can be inlined"
		}
		c.addIssueWithContext(result, path,
			fmt.Sprintf("Header references %s, which an OAS 2.0 Header Object cannot carry; reference dropped", quotedRef(header.Ref)),
			advice)
	}

	if header.Schema != nil {
		schema := c.convertOAS3InlineSchemaToOAS2(header.Schema, "Header", result, path)
		if schema != nil {
			value := c.oas2TypedValueFromSchema(schema, "Header", result, path)
			value.applyToHeader(converted)
			c.mergeInlineExtensions(&converted.Extra, value.Extra, "Header", result, path)
			if converted.Type == "" {
				c.addIssueWithContext(result, path,
					"Header schema has no type OAS 2.0 can name",
					"An OAS 2.0 Header Object requires 'type'. Give the header schema an explicit primitive type")
			}
		}
	}

	if len(header.Content) > 0 {
		c.addIssueWithContext(result, path,
			"Header uses 'content', which OAS 2.0 does not define; dropped",
			"An OAS 2.0 Header Object describes its value with 'type' and cannot carry a media type. Describe the header with a primitive schema instead")
	}
	// A header takes the simple style, which joins an array with commas whatever
	// explode says, and csv is the OAS 2.0 default.
	if header.Style != "" && header.Style != paramutil.StyleSimple {
		c.addIssueWithContext(result, path,
			fmt.Sprintf("Header uses style '%s'", quoted(header.Style)),
			"OAS 2.0 has no equivalent; the header is described without it")
	}
	if header.Required {
		c.addIssueWithContext(result, path,
			"Header uses 'required', which an OAS 2.0 Header Object does not define; dropped",
			"OAS 2.0 has no way to mark a response header required")
	}
	converted.Deprecated = header.Deprecated
	c.flagToExtension(&converted.Extra, schemautil.ExtensionDeprecated, "deprecated", &converted.Deprecated, result, path)
	converted.Example = deepCopyValue(header.Example)
	c.exampleToExtension(&converted.Extra, &converted.Example, header.Examples, result, path)
	c.examplesToExtension(header.Examples, &converted.Extra, "header", result, path)

	// 'type' is required on an OAS 2.0 Header Object, and several paths reach
	// here without one. Applied once so no branch can skip it.
	if converted.Type == "" {
		converted.Type = "string"
	}

	return converted
}

// oas2ExclusiveBound splits an OAS 3.1 numeric exclusive bound back into the
// draft 4 pair OAS 2.0 uses: a boolean flag beside maximum or minimum. A bool is
// already that spelling and passes through with the bound it qualified. A schema
// may give both bounds, and the one that admits less is kept.
func (c *Converter) oas2ExclusiveBound(v any, bound *float64, field string, result *ConversionResult, path docpath.Route) (bool, *float64) {
	if b, isBool := v.(bool); isBool {
		return b, bound
	}
	if e, ok, exact := numericBound(v); ok {
		if bound != nil && (field == fieldExclusiveMaximum && *bound < e || field == fieldExclusiveMinimum && *bound > e) {
			return false, bound
		}
		c.reportInexactBound(exact, field, v, e, result, path)
		return true, &e
	}
	return false, bound
}

// oas2ItemsFromSchema builds the Items Object OAS 2.0 uses for an array value
// from the schema of its elements. Only the keywords an Items Object defines
// come across.
//
// An Items Object describes every element with one schema, so a tuple keeps only
// its first position.
func (c *Converter) oas2ItemsFromSchema(schema *parser.Schema, subject string, result *ConversionResult, path docpath.Route) *parser.Items {
	var elem *parser.Schema
	count := 0
	for _, s := range schemautil.SchemaOrBoolSchemas(schema.Items) {
		if count == 0 {
			elem = s
		}
		count++
	}
	if count > 1 {
		c.addIssueWithContext(result, path,
			fmt.Sprintf("%s describes a %d element tuple, which OAS 2.0 cannot express here; only the first position is kept", subject, count),
			"An OAS 2.0 'items' declaration applies one schema to every element. Describe the value with a single element schema, or keep the document at OAS 3.1 or later")
	}
	if elem == nil {
		// OAS 2.0 requires 'items' beside `type: array`, so an array with no
		// element schema still needs one to describe.
		c.addIssueWithContext(result, path,
			fmt.Sprintf("%s is an array with no element schema; OAS 2.0 requires 'items', recorded as 'string'", subject),
			"An OAS 2.0 'items' declaration describes every element. Give the array an element schema with an explicit primitive type")
		return &parser.Items{Type: "string"}
	}

	enum := c.inlineEnum(elem, result, path)
	items := &parser.Items{
		Type:        c.oas2PrimitiveType(cmp.Or(schemautil.GetPrimaryType(elem), typeOfValues(enum)), subject+" items", result, path),
		Format:      elem.Format,
		Default:     deepCopyValue(elem.Default),
		Enum:        enum,
		Maximum:     elem.Maximum,
		Minimum:     elem.Minimum,
		MaxLength:   elem.MaxLength,
		MinLength:   elem.MinLength,
		Pattern:     elem.Pattern,
		MaxItems:    elem.MaxItems,
		MinItems:    elem.MinItems,
		UniqueItems: elem.UniqueItems,
		MultipleOf:  elem.MultipleOf,
		Extra:       inlineExtensions(elem.Extra),
	}
	items.ExclusiveMaximum, items.Maximum = c.oas2ExclusiveBound(elem.ExclusiveMaximum, items.Maximum, fieldExclusiveMaximum, result, path)
	items.ExclusiveMinimum, items.Minimum = c.oas2ExclusiveBound(elem.ExclusiveMinimum, items.Minimum, fieldExclusiveMinimum, result, path)
	if items.Type == "" {
		// A $ref-only or untyped element names no type, and an Items Object
		// with an empty one is not a legal OAS 2.0 document.
		c.addIssueWithContext(result, path,
			fmt.Sprintf("%s has an element schema with no type OAS 2.0 can name; recorded as 'string'", subject),
			"An OAS 2.0 'items' declaration requires a primitive type. Give the element schema an explicit type")
		items.Type = "string"
	}
	if items.Type == "array" {
		items.Items = c.oas2ItemsFromSchema(elem, subject, result, path.Field("items"))
	}
	return items
}

// convertHeadersToOAS3 converts a response's header map into the OAS 3.x
// spelling, preserving a nil entry as nil.
func (c *Converter) convertHeadersToOAS3(headers map[string]*parser.Header, result *ConversionResult, path docpath.Route) map[string]*parser.Header {
	if headers == nil {
		return nil
	}
	converted := make(map[string]*parser.Header, len(headers))
	for name, header := range headers {
		converted[name] = c.convertOAS2HeaderToOAS3(header, result, path.Child("headers", name))
	}
	return converted
}

// convertHeadersToOAS2 converts a response's header map into the OAS 2.0
// spelling. A header naming a component is inlined first, because OAS 2.0 has no
// components.headers to point at.
func (c *Converter) convertHeadersToOAS2(headers map[string]*parser.Header, result *ConversionResult, path docpath.Route) map[string]*parser.Header {
	if headers == nil {
		return nil
	}
	converted := make(map[string]*parser.Header, len(headers))
	for name, header := range headers {
		headerPath := path.Child("headers", name)
		if header != nil && header.Ref != "" && c.sourceHeaders != nil {
			if component := c.resolveHeaderRef(header.Ref, result, headerPath); component != nil {
				used := c.output.used
				inlined := *component
				inlined.Ref = ""
				converted[name] = c.convertOAS3HeaderToOAS2(&inlined, result, headerPath)
				c.output.addWritten(component, converted[name], used)
				continue
			}
		}
		converted[name] = c.convertOAS3HeaderToOAS2(header, result, headerPath)
	}
	return converted
}

// oas2TypedValueFromSchema reads the OAS 2.0 type declaration a Schema Object
// describes. It is the inverse of oas2TypedValueToSchema, and serves the
// positions OAS 2.0 spells with a type rather than a schema: Header Objects, and
// parameters outside the body.
func (c *Converter) oas2TypedValueFromSchema(schema *parser.Schema, subject string, result *ConversionResult, path docpath.Route) oas2TypedValue {
	enum := c.inlineEnum(schema, result, path)
	v := oas2TypedValue{
		Type:        c.oas2PrimitiveType(cmp.Or(schemautil.GetPrimaryType(schema), typeOfValues(enum)), subject, result, path),
		Format:      schema.Format,
		Default:     deepCopyValue(schema.Default),
		Enum:        enum,
		Maximum:     schema.Maximum,
		Minimum:     schema.Minimum,
		MaxLength:   schema.MaxLength,
		MinLength:   schema.MinLength,
		Pattern:     schema.Pattern,
		MaxItems:    schema.MaxItems,
		MinItems:    schema.MinItems,
		UniqueItems: schema.UniqueItems,
		MultipleOf:  schema.MultipleOf,
		Extra:       inlineExtensions(schema.Extra),
	}
	v.ExclusiveMaximum, v.Maximum = c.oas2ExclusiveBound(schema.ExclusiveMaximum, v.Maximum, fieldExclusiveMaximum, result, path)
	v.ExclusiveMinimum, v.Minimum = c.oas2ExclusiveBound(schema.ExclusiveMinimum, v.Minimum, fieldExclusiveMinimum, result, path)
	if v.Type == "array" {
		v.Items = c.oas2ItemsFromSchema(schema, subject, result, path)
	}
	return v
}

// inlineExtensions copies the extensions of a schema OAS 2.0 declares inline,
// for the object that declares it. Only the x- keys come across, since the
// objects OAS 2.0 declares a value on take no other key. A mark a $ref left
// comes across with them and names a parameter, header or Items Object, which
// no schema $ref lands on, so that $ref is reported and the mark removed.
func inlineExtensions(extra map[string]any) map[string]any {
	var out map[string]any
	for key, value := range extra {
		if !strings.HasPrefix(key, "x-") {
			continue
		}
		if out == nil {
			out = make(map[string]any, len(extra))
		}
		out[key] = parser.DeepCopyExtensionValue(value)
	}
	return out
}

// mergeInlineExtensions adds the extensions of the schema a parameter or header
// was read from to its own. One it already holds with another value is kept,
// and the schema's is reported.
func (c *Converter) mergeInlineExtensions(dst *map[string]any, from map[string]any, subject string, result *ConversionResult, path docpath.Route) {
	if len(from) == 0 {
		return
	}
	if *dst == nil {
		*dst = from
		return
	}
	for _, key := range maputil.SortedKeys(from) {
		if held, present := (*dst)[key]; present {
			if !equalutil.JSONEqual(held, from[key]) {
				c.addIssueWithContext(result, path,
					fmt.Sprintf("Schema extension '%s' left out: the %s holds another value for it", quotedName(key), strings.ToLower(subject)),
					"OAS 2.0 declares the value on the "+strings.ToLower(subject)+" itself, which can hold the extension once")
			}
			continue
		}
		(*dst)[key] = from[key]
	}
}

func (v oas2TypedValue) applyToHeader(h *parser.Header) {
	h.Type, h.Format, h.Default, h.Enum = v.Type, v.Format, v.Default, v.Enum
	h.Maximum, h.ExclusiveMaximum = v.Maximum, v.ExclusiveMaximum
	h.Minimum, h.ExclusiveMinimum = v.Minimum, v.ExclusiveMinimum
	h.MaxLength, h.MinLength, h.Pattern = v.MaxLength, v.MinLength, v.Pattern
	h.MaxItems, h.MinItems, h.UniqueItems = v.MaxItems, v.MinItems, v.UniqueItems
	h.MultipleOf, h.Items = v.MultipleOf, v.Items
}

func (v oas2TypedValue) applyToParameter(p *parser.Parameter) {
	p.Type, p.Format, p.Default, p.Enum = v.Type, v.Format, v.Default, v.Enum
	p.Maximum, p.ExclusiveMaximum = v.Maximum, v.ExclusiveMaximum
	p.Minimum, p.ExclusiveMinimum = v.Minimum, v.ExclusiveMinimum
	p.MaxLength, p.MinLength, p.Pattern = v.MaxLength, v.MinLength, v.Pattern
	p.MaxItems, p.MinItems, p.UniqueItems = v.MaxItems, v.MinItems, v.UniqueItems
	p.MultipleOf, p.Items = v.MultipleOf, v.Items
}
