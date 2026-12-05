// inline_schema.go reads the declaration a Schema Object amounts to, for the
// positions OAS 2.0 declares inline: a parameter outside the body and a response
// header. OAS 2.0 admits no reference or composition there, so a $ref is
// followed to the component it names, allOf members are merged, and one of the
// anyOf or oneOf alternatives is chosen.

package converter

import (
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"

	"github.com/erraggy/oastools/internal/equalutil"
	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/parser"
)

// maxInlineSchemaSteps bounds the schemas read for one declaration, since
// components that name each other twice over expand without end.
const maxInlineSchemaSteps = 1000

// inlineReader reads one declaration and records what it could not carry.
type inlineReader struct {
	schemas map[string]*parser.Schema
	// siblings reports whether the keywords beside a $ref apply (OAS 3.1+).
	siblings bool
	// open holds the schemas being read, to stop at a cycle.
	open  map[*parser.Schema]bool
	steps int

	unfollowed string
	// alternatives is the keyword whose other branches were dropped.
	alternatives string
	conflict     bool
	incomplete   bool
	// unsaid names the constraints met that have no inline spelling.
	unsaid map[string]bool
}

// inlineSchema returns schema with its references and compositions read into the
// keywords an inline declaration has, and reports what that loses. A schema
// holding neither is returned as it is, and one that only refers back to itself
// reads as nil. The source is not written to.
func (c *Converter) inlineSchema(schema *parser.Schema, subject string, result *ConversionResult, path string) *parser.Schema {
	if schema == nil {
		return nil
	}
	r := inlineReader{schemas: c.sourceSchemas, siblings: c.isOAS31OrLater(result.SourceOASVersion)}
	declared := r.read(schema)

	if r.unfollowed != "" {
		c.addIssueWithContext(result, path,
			fmt.Sprintf("%s schema $ref %q cannot be followed", subject, r.unfollowed),
			"OAS 2.0 declares this value inline, and only a reference to a component schema is read")
	}
	if r.alternatives != "" {
		c.addIssueWithContext(result, path,
			fmt.Sprintf("%s schema offers alternatives under '%s', which an OAS 2.0 inline declaration cannot", subject, r.alternatives),
			"Only one alternative's type is kept")
	}
	if r.conflict {
		c.addIssueWithContext(result, path,
			fmt.Sprintf("%s schema declares a keyword more than once with different values", subject),
			"An OAS 2.0 inline declaration holds one value for each; the outermost, then the first, is kept")
	}
	if len(r.unsaid) > 0 {
		c.addIssueWithContext(result, path,
			fmt.Sprintf("%s schema uses '%s', which an OAS 2.0 inline declaration cannot say",
				subject, strings.Join(maputil.SortedKeys(r.unsaid), "', '")),
			"The declaration accepts values the source does not, or rejects ones it accepts")
	}
	if r.incomplete {
		c.addIssueWithContext(result, path,
			fmt.Sprintf("%s schema refers to itself or is too large to read in full", subject),
			"An OAS 2.0 inline declaration cannot be recursive; the unread part is left out")
	}
	return declared
}

// inlineEnum returns the enum of an inline declaration. OAS 2.0 declares no
// const there, so one becomes the single member, and one its schema's enum does
// not allow is reported. Only OAS 3.1 and later give const meaning.
func (c *Converter) inlineEnum(schema *parser.Schema, result *ConversionResult, path string) []any {
	if schema.Const == nil || !c.isOAS31OrLater(result.SourceOASVersion) {
		return deepCopyEnumValues(schema.Enum)
	}
	if len(schema.Enum) > 0 && !slices.ContainsFunc(schema.Enum, func(member any) bool { return equalutil.JSONEqual(member, schema.Const) }) {
		c.addIssueWithContext(result, path,
			"Schema declares a const that its enum does not allow",
			"No value satisfies the source; the inline declaration admits the const")
	}
	return []any{deepCopyValue(schema.Const)}
}

// typeOfValues returns the OAS 2.0 type that every value other than null has, or
// "" when they have no one type.
func typeOfValues(values []any) string {
	var found string
	for _, value := range values {
		var t string
		switch v := reflect.ValueOf(value); {
		case value == nil:
			continue
		case v.Kind() == reflect.String:
			t = "string"
		case v.Kind() == reflect.Bool:
			t = "boolean"
		case v.CanInt() || v.CanUint():
			t = "integer"
		case v.CanFloat() && !math.IsInf(v.Float(), 0) && !math.IsNaN(v.Float()):
			t = "number"
			if v.Float() == math.Trunc(v.Float()) {
				t = "integer"
			}
		default:
			return ""
		}
		switch {
		case found == "" || found == t:
			found = t
		case found == "integer" && t == "number", found == "number" && t == "integer":
			found = "number"
		default:
			return ""
		}
	}
	return found
}

// admitsNothing reports whether schema is the boolean schema false.
func admitsNothing(schema *parser.Schema) bool {
	value, isBool := schema.IsBool()
	return isBool && !value
}

// read returns the declaration schema amounts to, or nil when reading it would
// not end.
func (r *inlineReader) read(schema *parser.Schema) *parser.Schema {
	if schema == nil {
		return nil
	}
	// OAS 3.0 ignores whatever stands beside a $ref.
	if schema.Ref == "" || r.siblings {
		for _, keyword := range unsayableKeywords(schema) {
			r.cannotSay(keyword)
		}
	}
	composed := isComposed(schema)
	// The common declarations need no reading, and cost nothing.
	if !composed && (schemautil.GetPrimaryType(schema) != schemaTypeArray || hasPlainElements(schema)) {
		return schema
	}
	if r.open[schema] || r.steps >= maxInlineSchemaSteps {
		r.incomplete = true
		return nil
	}
	r.steps++
	if r.open == nil {
		r.open = make(map[*parser.Schema]bool)
	}
	r.open[schema] = true
	defer delete(r.open, schema)

	declared := schema
	if composed {
		var referenced *parser.Schema
		if schema.Ref != "" {
			_, target, found := lookupComponent(r.schemas, schema.Ref, pathutil.RefPrefixSchemas)
			if !found || target == nil {
				r.unfollowed = schema.Ref
			}
			referenced = r.read(target)
			// OAS 3.0 ignores whatever stands beside a $ref.
			if !r.siblings {
				return referenced
			}
		}
		own := *schema
		own.Ref, own.AllOf, own.AnyOf, own.OneOf = "", nil, nil, nil
		declared = &own
		r.merge(declared, referenced)
		for _, member := range schema.AllOf {
			r.merge(declared, r.read(member))
		}
		r.choose(declared, "anyOf", schema.AnyOf)
		r.choose(declared, "oneOf", schema.OneOf)
	}
	if schemautil.GetPrimaryType(declared) == schemaTypeArray {
		declared = r.readElements(declared)
	}
	return declared
}

// unsaidFalse names the boolean schema false among the unsayable constraints.
const unsaidFalse = "false"

func (r *inlineReader) cannotSay(keyword string) {
	if r.unsaid == nil {
		r.unsaid = make(map[string]bool)
	}
	r.unsaid[keyword] = true
}

// unsayableKeywords returns the constraints of schema that an inline OAS 2.0
// declaration cannot hold and that nothing else reports.
func unsayableKeywords(schema *parser.Schema) []string {
	var keywords []string
	if admitsNothing(schema) {
		keywords = append(keywords, unsaidFalse)
	}
	if schema.Items == false {
		keywords = append(keywords, "items")
	}
	if schema.Not != nil {
		keywords = append(keywords, "not")
	}
	// A declaration names one type.
	if _, single := schema.Type.(string); !single {
		types := schemautil.GetSchemaTypes(schema)
		if len(types) > 2 || len(types) == 2 && !slices.Contains(types, "null") {
			keywords = append(keywords, "type")
		}
	}
	// true admits anything, which saying nothing does too.
	if schema.AdditionalItems != nil && schema.AdditionalItems != true {
		keywords = append(keywords, "additionalItems")
	}
	if schema.UnevaluatedItems != nil && schema.UnevaluatedItems != true {
		keywords = append(keywords, "unevaluatedItems")
	}
	if schema.DynamicRef != "" {
		keywords = append(keywords, "$dynamicRef")
	}
	return keywords
}

// isComposed reports whether schema takes keywords from somewhere else.
func isComposed(schema *parser.Schema) bool {
	return schema.Ref != "" || len(schema.AllOf) > 0 || len(schema.AnyOf) > 0 || len(schema.OneOf) > 0
}

// hasPlainElements reports whether an array declares a single element schema
// that is neither composed nor itself an array.
func hasPlainElements(array *parser.Schema) bool {
	items, ok := array.Items.(*parser.Schema)
	return ok && items != nil && len(array.PrefixItems) == 0 &&
		!isComposed(items) && schemautil.GetPrimaryType(items) != schemaTypeArray &&
		len(unsayableKeywords(items)) == 0
}

// readElements reads the element schemas of an array declaration, copying it
// only when one of them changes.
func (r *inlineReader) readElements(array *parser.Schema) *parser.Schema {
	element := func(s *parser.Schema) *parser.Schema {
		if read := r.read(s); read != nil || s == nil {
			return read
		}
		return &parser.Schema{}
	}
	out := array
	set := func() *parser.Schema {
		if out == array {
			own := *array
			out = &own
		}
		return out
	}
	switch items := array.Items.(type) {
	case *parser.Schema:
		if read := element(items); read != items {
			set().Items = read
		}
	case []*parser.Schema:
		read := slices.Clone(items)
		for i, s := range items {
			read[i] = element(s)
		}
		if !slices.Equal(read, items) {
			set().Items = read
		}
	}
	if len(array.PrefixItems) > 0 {
		read := slices.Clone(array.PrefixItems)
		for i, s := range array.PrefixItems {
			read[i] = element(s)
		}
		if !slices.Equal(read, array.PrefixItems) {
			set().PrefixItems = read
		}
	}
	return out
}

// choose reads the anyOf or oneOf alternatives into declared. Each is judged by
// what it reads as, so "null" and false may be written behind a $ref. A false
// alternative admits nothing and so is none. A lone alternative beside "null" is
// read in full. Of several, only the types of the first OAS 2.0 can name are
// taken, since one alternative's constraints would narrow what the value may be.
func (r *inlineReader) choose(declared *parser.Schema, keyword string, branches []*parser.Schema) {
	if len(branches) == 0 {
		return
	}
	live := 0
	var candidates []*parser.Schema
	for _, branch := range branches {
		if branch == nil {
			continue
		}
		reported := r.unsaid[unsaidFalse]
		read := r.read(branch)
		if admitsNothing(read) {
			if !reported {
				delete(r.unsaid, unsaidFalse)
			}
			continue
		}
		live++
		if schemautil.GetPrimaryType(read) != "null" {
			candidates = append(candidates, read)
		}
	}
	if live == 0 {
		r.cannotSay(unsaidFalse)
		return
	}
	if live > 1 {
		r.alternatives = keyword
	}
	if len(candidates) == 1 {
		r.merge(declared, candidates[0])
		return
	}
	var chosen *parser.Schema
	for _, read := range candidates {
		types := r.typesOnly(read)
		t := schemautil.GetPrimaryType(types)
		if t == "" {
			continue
		}
		if chosen == nil {
			chosen = types
		}
		if oas2PrimitiveTypes[t] {
			chosen = types
			break
		}
	}
	if chosen != nil && schemautil.GetPrimaryType(declared) == "" {
		declared.Type = chosen.Type
		declared.Items, declared.PrefixItems = chosen.Items, chosen.PrefixItems
	}
}

// typesOnly returns the types a declaration and its elements have, and none of
// their constraints. schema is one read has returned, so it holds no cycle.
func (r *inlineReader) typesOnly(schema *parser.Schema) *parser.Schema {
	if schema == nil {
		return nil
	}
	out := &parser.Schema{Type: schema.Type}
	if schemautil.GetPrimaryType(schema) == "" {
		values := schema.Enum
		if r.siblings && schema.Const != nil {
			values = []any{schema.Const}
		}
		if t := typeOfValues(values); t != "" {
			out.Type = t
		}
	}
	each := func(schemas []*parser.Schema) []*parser.Schema {
		if schemas == nil {
			return nil
		}
		types := make([]*parser.Schema, len(schemas))
		for i, s := range schemas {
			types[i] = r.typesOnly(s)
		}
		return types
	}
	switch items := schema.Items.(type) {
	case *parser.Schema:
		if items != nil {
			out.Items = r.typesOnly(items)
		}
	case []*parser.Schema:
		out.Items = each(items)
	}
	out.PrefixItems = each(schema.PrefixItems)
	return out
}

// merge fills the keywords of an inline declaration that dst leaves unset from
// src, and records a keyword the two set differently. A default is an
// annotation, so the one already held stands without remark.
func (r *inlineReader) merge(dst, src *parser.Schema) {
	if src == nil {
		return
	}
	// A conjunct that admits nothing leaves the whole admitting nothing.
	if admitsNothing(src) {
		dst.BoolForm = src.BoolForm
	}
	if dst.Default == nil {
		dst.Default = src.Default
	}
	// Types are compared by name: "integer" and ["integer", "null"] agree.
	switch have, add := schemautil.GetPrimaryType(dst), schemautil.GetPrimaryType(src); {
	case add == "":
	case have == "":
		dst.Type = src.Type
	case have != add:
		r.conflict = true
	}
	mergeKeyword(r, &dst.Format, src.Format)
	mergeKeyword(r, &dst.Const, src.Const)
	// An enum is a set, so the order its members are written in says nothing.
	if len(dst.Enum) == 0 || len(src.Enum) == 0 || !sameMembers(dst.Enum, src.Enum) {
		mergeKeyword(r, &dst.Enum, src.Enum)
	}
	r.mergeBound(&dst.Maximum, &dst.ExclusiveMaximum, src.Maximum, src.ExclusiveMaximum)
	r.mergeBound(&dst.Minimum, &dst.ExclusiveMinimum, src.Minimum, src.ExclusiveMinimum)
	mergeKeyword(r, &dst.MaxLength, src.MaxLength)
	mergeKeyword(r, &dst.MinLength, src.MinLength)
	mergeKeyword(r, &dst.Pattern, src.Pattern)
	mergeKeyword(r, &dst.MaxItems, src.MaxItems)
	mergeKeyword(r, &dst.MinItems, src.MinItems)
	mergeKeyword(r, &dst.UniqueItems, src.UniqueItems)
	mergeKeyword(r, &dst.MultipleOf, src.MultipleOf)
	r.mergeItems(dst, src)
	dst.PrefixItems = r.mergePositions(dst.PrefixItems, src.PrefixItems)
}

// mergeItems merges the element schema of src into dst's. Both apply to every
// element, so two single schemas are merged keyword by keyword.
func (r *inlineReader) mergeItems(dst, src *parser.Schema) {
	have, haveOne := dst.Items.(*parser.Schema)
	add, addOne := src.Items.(*parser.Schema)
	if !haveOne || !addOne || have == nil || add == nil {
		mergeKeyword(r, &dst.Items, src.Items)
		return
	}
	merged := *have
	r.merge(&merged, add)
	dst.Items = &merged
}

// mergePositions merges two tuples position by position, since both apply.
func (r *inlineReader) mergePositions(have, add []*parser.Schema) []*parser.Schema {
	if len(have) == 0 {
		return add
	}
	merged := slices.Clone(have)
	for i, schema := range add {
		switch {
		case i >= len(merged):
			merged = append(merged, schema)
		case merged[i] == nil:
			merged[i] = schema
		case schema != nil:
			position := *merged[i]
			r.merge(&position, schema)
			merged[i] = &position
		}
	}
	return merged
}

// sameMembers reports whether two enums admit the same values.
func sameMembers(a, b []any) bool {
	within := func(values, set []any) bool {
		return !slices.ContainsFunc(values, func(v any) bool {
			return !slices.ContainsFunc(set, func(member any) bool { return equalutil.JSONEqual(v, member) })
		})
	}
	return within(a, b) && within(b, a)
}

// mergeBound merges one bound with its exclusive keyword. The boolean spelling
// of that keyword qualifies the bound written beside it, so it is not taken
// across to a different one.
func (r *inlineReader) mergeBound(bound **float64, exclusive *any, srcBound *float64, srcExclusive any) {
	if _, flag := srcExclusive.(bool); flag && *bound != nil && srcBound != nil && **bound != *srcBound {
		r.conflict = true
		return
	}
	mergeKeyword(r, bound, srcBound)
	mergeKeyword(r, exclusive, srcExclusive)
}

func mergeKeyword[T any](r *inlineReader, dst *T, src T) {
	switch {
	case reflect.ValueOf(&src).Elem().IsZero():
	case reflect.ValueOf(dst).Elem().IsZero():
		*dst = src
	case !equalutil.JSONEqual(*dst, src):
		r.conflict = true
	}
}
