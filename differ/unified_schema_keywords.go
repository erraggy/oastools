package differ

import (
	"fmt"
	"slices"
	"strconv"

	"github.com/erraggy/oastools/internal/equalutil"
	"github.com/erraggy/oastools/parser"
)

// diffBoolSchemaUnified reports a schema becoming, or ceasing to be, the boolean
// schema false, which accepts nothing and has no keywords. true is the empty
// schema, so it is left to be compared by its keywords. done reports that nothing
// is left to compare.
func (d *Differ) diffBoolSchemaUnified(source, target *parser.Schema, path string, result *DiffResult) (done bool) {
	sourceNothing, targetNothing := acceptsNothing(source), acceptsNothing(target)
	switch {
	case !sourceNothing && !targetNothing:
		return false
	case !sourceNothing:
		d.addChange(result, path, ChangeTypeModified, CategorySchema,
			SeverityError, source, target, "schema changed to accept nothing")
	case !targetNothing:
		d.addChange(result, path, ChangeTypeModified, CategorySchema,
			SeverityInfo, source, target, "schema no longer accepts nothing")
	}
	return true
}

// acceptsNothing reports whether a schema is the boolean schema false.
func acceptsNothing(schema *parser.Schema) bool {
	value, isBool := schema.IsBool()
	return isBool && !value
}

// acceptsAnything reports whether the value of a schema-or-bool field is true or
// the empty schema, which are one schema written two ways.
func acceptsAnything(value any) bool {
	switch v := value.(type) {
	case bool:
		return v
	case *parser.Schema:
		if value, isBool := v.IsBool(); isBool {
			return value
		}
		// Equals reads an empty enum, which allows nothing, as none written.
		return v != nil && v.Enum == nil && v.Equals(&parser.Schema{})
	}
	return false
}

// diffSchemaValuesUnified compares the values a schema is limited to by enum and
// const. const is an enum of one value, so the two spellings of it are alike.
// A const of null is read as no const, since the parser holds both as nil.
func (d *Differ) diffSchemaValuesUnified(source, target *parser.Schema, path string, result *DiffResult) {
	if source.Const == nil && target.Const == nil {
		d.diffEnumUnified(source.Enum, target.Enum, path+".enum", result)
		return
	}

	before, wasLimited := allowedValues(source)
	after, isLimited := allowedValues(target)
	switch {
	case !wasLimited:
		d.addChange(result, path+".const", ChangeTypeAdded, CategorySchema,
			SeverityError, nil, target.Const, "const constraint added")
	case !isLimited:
		d.addChange(result, path+".const", ChangeTypeRemoved, CategorySchema,
			SeverityInfo, source.Const, nil, "const constraint removed")
	case len(before) == 1 && len(after) == 1:
		if !equalutil.JSONEqual(before[0], after[0]) {
			d.addChange(result, path+".const", ChangeTypeModified, CategorySchema,
				SeverityError, before[0], after[0],
				fmt.Sprintf("const changed from %s to %s", valueText(before[0]), valueText(after[0])))
		}
	default:
		// One side holds at most the const, so this is one pass over the other.
		// Values are compared as JSON, which tells "1" from 1.
		for _, value := range distinctValues(before) {
			if !containsValue(after, value) {
				d.addChange(result, path+".enum", ChangeTypeRemoved, CategoryParameter,
					SeverityError, value, nil, fmt.Sprintf("enum value %s removed", valueText(value)))
			}
		}
		for _, value := range distinctValues(after) {
			if !containsValue(before, value) {
				d.addChange(result, path+".enum", ChangeTypeAdded, CategoryParameter,
					SeverityInfo, nil, value, fmt.Sprintf("enum value %s added", valueText(value)))
			}
		}
	}
}

// allowedValues returns the values const and enum together limit a schema to. A
// value has to satisfy both, so there are none when enum leaves the const out.
// limited is false when neither is written, which an empty enum is not.
func allowedValues(schema *parser.Schema) (values []any, limited bool) {
	switch {
	case schema.Const == nil:
		return schema.Enum, schema.Enum != nil
	case schema.Enum == nil || containsValue(schema.Enum, schema.Const):
		return []any{schema.Const}, true
	}
	return nil, true
}

// containsValue reports whether values holds one equal to value as JSON.
func containsValue(values []any, value any) bool {
	return slices.ContainsFunc(values, func(other any) bool { return equalutil.JSONEqual(other, value) })
}

// distinctValues returns values without those equal as JSON to an earlier one.
func distinctValues(values []any) []any {
	distinct := make([]any, 0, len(values))
	seen := make(map[string]bool, len(values))
	var key []byte
	for _, value := range values {
		var ok bool
		if key, ok = equalutil.AppendJSONKey(key[:0], value); ok {
			if seen[string(key)] {
				continue
			}
			seen[string(key)] = true
		} else if containsValue(distinct, value) {
			continue
		}
		distinct = append(distinct, value)
	}
	return distinct
}

// valueText writes a value for a message, quoting a string.
func valueText(value any) string {
	if text, ok := value.(string); ok {
		return strconv.Quote(text)
	}
	return fmt.Sprint(value)
}

// diffSchemaMapUnified compares a keyword that maps names to schemas. label names
// an entry in messages, and removed and added grade one present on a single side.
func (d *Differ) diffSchemaMapUnified(source, target map[string]*parser.Schema, path, keyword, label string, removed, added Severity, visited *schemaVisited, result *DiffResult) {
	// Most schemas write none of these, so the path is built only when needed.
	if len(source) == 0 && len(target) == 0 {
		return
	}
	path += "." + keyword

	for name, sourceSchema := range source {
		if targetSchema, ok := target[name]; ok {
			d.diffSchemaRecursiveUnified(sourceSchema, targetSchema, path+"."+name, visited, result)
			continue
		}
		d.addChange(result, path+"."+name, ChangeTypeRemoved, CategorySchema,
			removed, sourceSchema, nil, fmt.Sprintf("%s %q removed", label, name))
	}
	for name, targetSchema := range target {
		if _, ok := source[name]; !ok {
			d.addChange(result, path+"."+name, ChangeTypeAdded, CategorySchema,
				added, nil, targetSchema, fmt.Sprintf("%s %q added", label, name))
		}
	}
}

// diffSchemaIdentifiersUnified compares the keywords that name a schema, or
// refer to one by such a name. What a changed one reaches is not followed.
func (d *Differ) diffSchemaIdentifiersUnified(source, target *parser.Schema, path string, result *DiffResult) {
	for _, keyword := range [...]struct{ name, before, after string }{
		{"$id", source.ID, target.ID},
		{"$anchor", source.Anchor, target.Anchor},
		{"$dynamicAnchor", source.DynamicAnchor, target.DynamicAnchor},
		{"$dynamicRef", source.DynamicRef, target.DynamicRef},
	} {
		if keyword.before != keyword.after {
			d.addChange(result, path+"."+keyword.name, ChangeTypeModified, CategorySchema,
				SeverityWarning, keyword.before, keyword.after,
				fmt.Sprintf("%s changed from %q to %q", keyword.name, keyword.before, keyword.after))
		}
	}
}
