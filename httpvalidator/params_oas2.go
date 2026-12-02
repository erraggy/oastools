package httpvalidator

import (
	"strings"

	"github.com/erraggy/oastools/parser"
)

// OAS 2.0 declares a non-body parameter on the parameter itself (type, items,
// collectionFormat and the constraints) and gives it no schema.

// isInlineParam reports whether param declares its value in the OAS 2.0 form.
func isInlineParam(param *parser.Parameter) bool {
	return param.Schema == nil && param.Type != "" && param.In != parser.ParamInBody
}

// paramSchema returns the schema a parameter's value is validated against, or
// nil when there is nothing to check.
func (v *Validator) paramSchema(param *parser.Parameter) *parser.Schema {
	if param.Schema != nil || !v.parsed.IsOAS2() || !isInlineParam(param) || param.Type == "file" {
		return param.Schema
	}

	schema := &parser.Schema{
		Type:        param.Type,
		Format:      param.Format,
		Enum:        param.Enum,
		Maximum:     param.Maximum,
		Minimum:     param.Minimum,
		MaxLength:   param.MaxLength,
		MinLength:   param.MinLength,
		Pattern:     param.Pattern,
		MaxItems:    param.MaxItems,
		MinItems:    param.MinItems,
		UniqueItems: param.UniqueItems,
		MultipleOf:  param.MultipleOf,
	}
	if param.ExclusiveMaximum {
		schema.ExclusiveMaximum = true
	}
	if param.ExclusiveMinimum {
		schema.ExclusiveMinimum = true
	}
	if items := finiteItems(param.Items); items != nil {
		schema.Items = itemsObjectSchema(items)
	}
	return schema
}

// finiteItems returns items, or nil when its chain loops back on itself. No
// document decodes to such a chain, but one assembled in Go can hold it, and
// following it would exhaust the stack.
func finiteItems(items *parser.Items) *parser.Items {
	slow, fast := items, items
	for fast != nil && fast.Items != nil {
		slow, fast = slow.Items, fast.Items.Items
		if slow == fast && slow != nil {
			return nil
		}
	}
	return items
}

// itemsObjectSchema returns the schema equivalent of an OAS 2.0 Items Object.
func itemsObjectSchema(items *parser.Items) *parser.Schema {
	schema := &parser.Schema{
		Type:        items.Type,
		Format:      items.Format,
		Enum:        items.Enum,
		Maximum:     items.Maximum,
		Minimum:     items.Minimum,
		MaxLength:   items.MaxLength,
		MinLength:   items.MinLength,
		Pattern:     items.Pattern,
		MaxItems:    items.MaxItems,
		MinItems:    items.MinItems,
		UniqueItems: items.UniqueItems,
		MultipleOf:  items.MultipleOf,
	}
	if items.ExclusiveMaximum {
		schema.ExclusiveMaximum = true
	}
	if items.ExclusiveMinimum {
		schema.ExclusiveMinimum = true
	}
	if items.Items != nil {
		schema.Items = itemsObjectSchema(items.Items)
	}
	return schema
}

// deserializeInline deserializes the values of an OAS 2.0 non-body parameter.
func (d *ParamDeserializer) deserializeInline(values []string, param *parser.Parameter) any {
	if param.Type == "array" {
		if len(values) == 0 {
			return values // absent, not one empty element
		}
		return coerceItems(splitCollection(values, param.CollectionFormat), finiteItems(param.Items))
	}
	if len(values) == 1 {
		return coerceType(values[0], param.Type)
	}
	return values
}

// splitCollection splits values by an OAS 2.0 collectionFormat (csv when
// empty). Under "multi" each value is already one element.
func splitCollection(values []string, format string) []string {
	delimiter := ","
	switch format {
	case "multi":
		return values
	case "ssv":
		delimiter = " "
	case "tsv":
		delimiter = "\t"
	case "pipes":
		delimiter = "|"
	}
	// Joined first, so a repeated parameter keeps every element.
	return strings.Split(strings.Join(values, delimiter), delimiter)
}

// coerceItems types each element as items declares, splitting a nested array by
// its own collectionFormat.
func coerceItems(values []string, items *parser.Items) []any {
	result := make([]any, len(values))
	for i, value := range values {
		switch {
		case items == nil:
			result[i] = value
		case items.Type == "array":
			result[i] = coerceItems(splitCollection([]string{value}, items.CollectionFormat), items.Items)
		default:
			result[i] = coerceType(value, items.Type)
		}
	}
	return result
}
