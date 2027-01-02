package differ

import (
	"fmt"
	"math"
	"slices"
	"strconv"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/equalutil"
	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/parser"
)

// diffBoolSchemaUnified reports a schema becoming, or ceasing to be, the boolean
// schema false, which accepts nothing and has no keywords. true is the empty
// schema, so it is left to be compared by its keywords. done reports that nothing
// is left to compare.
func (d *Differ) diffBoolSchemaUnified(source, target *parser.Schema, path docpath.Route, result *DiffResult) (done bool) {
	sourceNothing, targetNothing := acceptsNothing(source), acceptsNothing(target)
	switch {
	case !sourceNothing && !targetNothing:
		return false
	case !sourceNothing:
		d.addChange(result, path, ChangeTypeModified, CategorySchema,
			d.grade(narrowed, SeverityError, SeverityInfo), source, target, "schema changed to accept nothing")
	case !targetNothing:
		d.addChange(result, path, ChangeTypeModified, CategorySchema,
			d.grade(widened, SeverityError, SeverityInfo), source, target, "schema no longer accepts nothing")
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
func (d *Differ) diffSchemaValuesUnified(source, target *parser.Schema, path docpath.Route, result *DiffResult) {
	if source.Const == nil && target.Const == nil {
		d.diffEnumUnified(source.Enum, target.Enum, path.Field("enum"), result)
		return
	}

	before, wasLimited := allowedValues(source)
	after, isLimited := allowedValues(target)
	switch {
	case !wasLimited:
		d.addChange(result, path.Field("const"), ChangeTypeAdded, CategorySchema,
			d.grade(narrowed, SeverityError, SeverityInfo), nil, target.Const, "const constraint added")
	case !isLimited:
		d.addChange(result, path.Field("const"), ChangeTypeRemoved, CategorySchema,
			d.grade(widened, SeverityError, SeverityInfo), source.Const, nil, "const constraint removed")
	case len(before) == 1 && len(after) == 1:
		if !equalutil.JSONEqual(before[0], after[0]) {
			d.addChange(result, path.Field("const"), ChangeTypeModified, CategorySchema,
				d.grade(narrowed|widened, SeverityError, SeverityInfo), before[0], after[0],
				fmt.Sprintf("const changed from %s to %s", valueText(before[0]), valueText(after[0])))
		}
	default:
		// One side holds at most the const, so this is one pass over the other.
		// Values are compared as JSON, which tells "1" from 1.
		for _, value := range distinctValues(before) {
			if !containsValue(after, value) {
				d.addChange(result, path.Field("enum"), ChangeTypeRemoved, CategorySchema,
					d.grade(narrowed, SeverityError, SeverityInfo), value, nil, fmt.Sprintf("enum value %s removed", valueText(value)))
			}
		}
		for _, value := range distinctValues(after) {
			if !containsValue(before, value) {
				d.addChange(result, path.Field("enum"), ChangeTypeAdded, CategorySchema,
					d.grade(widened, SeverityError, SeverityInfo), nil, value, fmt.Sprintf("enum value %s added", valueText(value)))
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
	return missingValues(values, &valueSet{})
}

// missingValues returns the values set lacks, each once and in their order.
func missingValues(values []any, set *valueSet) []any {
	var missing []any
	var met valueSet
	for _, value := range values {
		if !set.has(value) && !met.has(value) {
			met.add(value)
			missing = append(missing, value)
		}
	}
	return missing
}

// valueSet is a set of values told apart as JSON values. The zero value is empty.
type valueSet struct {
	keyed   map[string]bool
	unkeyed []any // values equalutil.AppendJSONKey has no key for
	key     []byte
}

func (s *valueSet) has(value any) bool {
	var ok bool
	if s.key, ok = equalutil.AppendJSONKey(s.key[:0], value); ok {
		return s.keyed[string(s.key)]
	}
	return containsValue(s.unkeyed, value)
}

func (s *valueSet) add(value any) {
	var ok bool
	if s.key, ok = equalutil.AppendJSONKey(s.key[:0], value); !ok {
		s.unkeyed = append(s.unkeyed, value)
		return
	}
	if s.keyed == nil {
		s.keyed = make(map[string]bool)
	}
	s.keyed[string(s.key)] = true
}

// valueText writes a value for a message as JSON, so that no two values the differ
// tells apart read the same: a string is quoted, and a number is written in full,
// a float32 as the float64 of the same value.
func valueText(value any) string {
	return string(appendValueText(nil, value))
}

func appendValueText(text []byte, value any) []byte {
	switch v := equalutil.JSONShape(value).(type) {
	case nil:
		return append(text, "null"...)
	case string:
		return strconv.AppendQuote(text, v)
	case []any:
		text = append(text, '[')
		for i, item := range v {
			if i > 0 {
				text = append(text, ", "...)
			}
			text = appendValueText(text, item)
		}
		return append(text, ']')
	case map[string]any:
		text = append(text, '{')
		for i, name := range maputil.SortedKeys(v) {
			if i > 0 {
				text = append(text, ", "...)
			}
			text = append(strconv.AppendQuote(text, name), ": "...)
			text = appendValueText(text, v[name])
		}
		return append(text, '}')
	case float32:
		return appendValueText(text, float64(v))
	case float64:
		// An integer in full, since a shorter spelling may be that of another one.
		// Past the largest uint64 only another float64 could be meant.
		if v == math.Trunc(v) && v >= math.MinInt64 && v < 1<<64 {
			return append(text, equalutil.Text(v)...)
		}
		return strconv.AppendFloat(text, v, 'f', -1, 64)
	default:
		return append(text, equalutil.Text(v)...)
	}
}

// enumText writes a member of an enum for a message, given the strings the enum
// holds before and after. A number or a bool is put in quotes unless one of the
// strings reads the same.
func enumText(value any, texts map[string]bool) string {
	text := valueText(value)
	switch equalutil.JSONShape(value).(type) {
	case nil, string, []any, map[string]any:
		return text
	}
	if texts[text] {
		return text
	}
	return strconv.Quote(text)
}

// diffSchemaMapUnified compares a keyword that maps names to schemas. label names
// an entry in messages, removed and added grade one present on a single side, and
// compare is given the entries both have.
func (d *Differ) diffSchemaMapUnified(source, target map[string]*parser.Schema, path docpath.Route, keyword, label string, removed, added func(name string, entry *parser.Schema) Severity,
	compare func(source, target *parser.Schema, path docpath.Route, visited *schemaVisited, result *DiffResult), visited *schemaVisited, result *DiffResult) {
	// Most schemas write none of these, so the path is built only when needed.
	if len(source) == 0 && len(target) == 0 {
		return
	}
	path = path.Field(keyword)

	for name, sourceSchema := range source {
		if targetSchema, ok := target[name]; ok {
			compare(sourceSchema, targetSchema, path.Key(name), visited, result)
			continue
		}
		d.addChange(result, path.Key(name), ChangeTypeRemoved, CategorySchema,
			removed(name, sourceSchema), sourceSchema, nil, fmt.Sprintf("%s %q removed", label, name))
	}
	for name, targetSchema := range target {
		if _, ok := source[name]; !ok {
			d.addChange(result, path.Key(name), ChangeTypeAdded, CategorySchema,
				added(name, targetSchema), nil, targetSchema, fmt.Sprintf("%s %q added", label, name))
		}
	}
}

// always is a grade that does not depend on the entry.
func always(severity Severity) func(string, *parser.Schema) Severity {
	return func(string, *parser.Schema) Severity { return severity }
}

// diffSchemaIdentifiersUnified compares the keywords that name a schema, or
// refer to one by such a name. What a changed one reaches is not followed, so
// what it does is not known, except that nothing referred to a new $anchor.
func (d *Differ) diffSchemaIdentifiersUnified(source, target *parser.Schema, path docpath.Route, result *DiffResult) {
	for _, keyword := range [...]struct{ name, before, after string }{
		{"$id", source.ID, target.ID},
		{"$anchor", source.Anchor, target.Anchor},
		{"$dynamicAnchor", source.DynamicAnchor, target.DynamicAnchor},
		{"$dynamicRef", source.DynamicRef, target.DynamicRef},
	} {
		if keyword.before != keyword.after {
			severity := SeverityWarning
			if keyword.name != "$anchor" || keyword.before != "" {
				severity = d.grade(unknown, SeverityError, SeverityWarning)
			}
			d.addChange(result, path.Key(keyword.name), ChangeTypeModified, CategorySchema,
				severity, keyword.before, keyword.after,
				fmt.Sprintf("%s changed from %q to %q", keyword.name, keyword.before, keyword.after))
		}
	}
}
