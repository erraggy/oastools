// inline_schema.go reads the declaration a Schema Object amounts to, for the
// positions OAS 2.0 declares inline: a parameter outside the body and a response
// header. OAS 2.0 admits no reference or composition there, so a $ref is
// followed to the component it names, allOf members are merged, and one of the
// anyOf or oneOf alternatives is chosen.

package converter

import (
	"fmt"
	"maps"
	"math"
	"reflect"
	"slices"
	"strings"

	"github.com/erraggy/oastools/internal/docpath"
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
	// made makes each schema that holds what is read.
	made *madeSchemas
	// siblings returns whether the keywords beside a $ref apply in a schema read
	// by a dialect.
	siblings func(dialect string) refSiblingReading
	// consts is set where the source gives const meaning (OAS 3.1+).
	consts bool
	// dialect is the one the schema being read is written in, and
	// documentDialect the one a component that names none is.
	dialect, documentDialect string
	// unread holds each $ref whose siblings are left out, since its dialect is
	// not known.
	unread []unreadSiblings
	steps  int

	unfollowed string
	// alternatives is the keyword whose other branches were dropped.
	alternatives string
	conflict     bool
	incomplete   bool
	// unsaid names the constraints met that have no inline spelling.
	unsaid map[string]bool

	// at is where read stands: under base, a path under the schema being
	// declared, with what a $ref names standing in the $ref's place.
	base string
	at   docpath.Path
}

// unreadSiblings is where a $ref stands, and its dialect.
type unreadSiblings struct{ path, dialect string }

// origin says where the values of a declaration read came from.
type origin struct {
	// flags holds each schema read that has a flag no declaration carries.
	flags []flagAt
	// items and prefixItems say where the elements under each keyword came from.
	items, prefixItems elements
}

// holdsFlags reports whether declaredFlags may find one in o.
func (o *origin) holdsFlags() bool {
	return len(o.flags) > 0 || len(o.items.from) > 0 || len(o.prefixItems.from) > 0
}

// elements says where the elements an array holds under one keyword came from.
type elements struct {
	// read is set once they have been read, and from then says where each came
	// from, up to the last that holds a flag.
	read bool
	from []origin
	// holder is where the schema holding elements not yet read stands, or ""
	// where that is the schema being read, and dialect the one it is written in.
	holder, dialect string
}

// flagAt is a schema with a nullable, writeOnly or deprecated and where it was
// met.
type flagAt struct {
	schema *parser.Schema
	path   string
}

// inlineSchema returns schema with its references and compositions read into the
// keywords an inline declaration has, and reports what that loses. A schema
// holding neither is returned as it is, and one that only refers back to itself
// reads as nil. The source is not written to.
//
// The OAS 3.x features reported are those the schema itself uses, and the
// nullable, writeOnly and deprecated of the components it was read from. Both
// can name one place, and one flag there is reported once.
func (c *Converter) inlineSchema(schema *parser.Schema, subject string, result *ConversionResult, path docpath.Route) *parser.Schema {
	if schema == nil {
		return nil
	}
	c.made.reset()
	r := inlineReader{
		schemas: c.sourceSchemas, made: &c.made,
		siblings: func(dialect string) refSiblingReading {
			return c.refSiblingsUnder(result.SourceOASVersion, dialect)
		},
		consts:  c.isOAS31OrLater(result.SourceOASVersion),
		dialect: c.documentDialect, documentDialect: c.documentDialect,
		at: c.made.at,
	}
	declared, from := r.read(schema)
	c.made.at = r.at
	flags := declaredFlags(nil, declared, from)
	at := path.Field("schema")
	c.unreported = newUnreportedFlags(flags, result, at)
	walkSchemaFeatures(c, schema, result, at, true)
	c.reportInlineFlags(flags, result, at)
	for _, u := range r.unread {
		c.addIssueWithContext(result, at.Text(u.path),
			fmt.Sprintf("Keywords beside a $ref left out: the converter does not know the dialect '%s', so it cannot tell whether they apply", quotedRef(u.dialect)),
			"An OAS 2.0 inline declaration has no $ref to leave them beside. Move the $ref into an 'allOf' with them if they are meant to apply, or remove them if not")
	}

	if r.unfollowed != "" {
		c.addIssueWithContext(result, path,
			fmt.Sprintf("%s schema $ref %q cannot be followed", subject, quotedRef(r.unfollowed)),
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

// inlineReport is the path, under the schema declared, and the message of a
// report of a keyword an inline declaration loses.
type inlineReport struct{ path, message string }

// unreportedFlags is the reports the flags of a declaration call for that no
// issue has made. Nil is none.
type unreportedFlags struct {
	// at is where the schema declared stands, which every path is under.
	at      docpath.Route
	reports map[inlineReport]bool
	// longest is the length of the longest path in reports.
	longest int
}

// newUnreportedFlags returns the reports flags call for, at paths under at, where
// the schema they were met reading stands. They are gathered before the schema is
// walked, since the walk reports those no $ref led to, and addIssueAt takes each
// of them out as it does: the issues kept cannot be asked what was reported.
func newUnreportedFlags(flags []flagAt, result *ConversionResult, at docpath.Route) *unreportedFlags {
	if len(flags) == 0 {
		return nil
	}
	u := &unreportedFlags{at: at, reports: make(map[inlineReport]bool)}
	for _, flag := range flags {
		for _, f := range inlineFlags(flag.schema, result) {
			u.reports[inlineReport{flag.path, f.message}] = true
			u.longest = max(u.longest, len(flag.path))
		}
	}
	return u
}

// took takes out the report of message at at, if it is one of them.
func (u *unreportedFlags) took(at docpath.Route, message string) {
	// Most issues are at another place, and one below a name that no declaration
	// reads has a path longer than any here.
	if u == nil || at.Len()-u.at.Len() > u.longest {
		return
	}
	if path, under := at.After(u.at); under {
		delete(u.reports, inlineReport{path, message})
	}
}

// holds reports whether the report of message at path is still to be made.
func (u *unreportedFlags) holds(path, message string) bool {
	return u != nil && u.reports[inlineReport{path, message}]
}

// reportInlineFlags reports each of flags, met reading the schema at path, that
// is still unreported.
func (c *Converter) reportInlineFlags(flags []flagAt, result *ConversionResult, path docpath.Route) {
	for _, flag := range flags {
		for _, f := range inlineFlags(flag.schema, result) {
			// Reporting one takes it out, so that it is reported once.
			if c.unreported.holds(flag.path, f.message) {
				c.reportInlineFlag(f, result, path.Text(flag.path))
			}
		}
	}
	c.unreported = nil
}

// inlineFlagContext is the context of a report of a keyword a declaration loses,
// at the schema declared or at any nested in it, whether or not the declaration
// takes anything from that one.
// The extensions a schema writes are carried to the parameter, header or Items
// Object declaring it, but none is written there for a keyword: x-nullable and
// x-write-only are not read there, and x-deprecated says that the parameter or
// header is deprecated, which its schema's keyword does not.
const inlineFlagContext = "OAS 2.0 declares the parameter or header without a schema, and x-nullable, x-write-only and x-deprecated do not describe the value there. Say it in the description if clients need it"

// inlineFlag is the report of a keyword an inline declaration does not carry.
type inlineFlag struct {
	severity         Severity
	message, context string
}

// inlineFlags returns a report for each of nullable, writeOnly and deprecated
// that schema holds. OAS 2.0 spells them as extensions on a schema, and has no
// keyword for them in a declaration. A nullable that has no effect at the source
// version, or that stands beside an enum of its own with no null member, is no
// loss.
func inlineFlags(schema *parser.Schema, result *ConversionResult) []inlineFlag {
	var flags []inlineFlag
	lost := func(keyword string) {
		flags = append(flags, inlineFlag{SeverityWarning, fmt.Sprintf("Schema uses '%s' which is OAS 3.0+; dropped", keyword), inlineFlagContext})
	}
	switch {
	case !schema.Nullable:
	case !schemautil.NullableApplies(schema, result.SourceOASVersion):
		message, context := nullableWithoutEffect(result)
		flags = append(flags, inlineFlag{SeverityInfo, message, context})
	case schemautil.ReadNull(schema, result.SourceOASVersion) == schemautil.NullRefused:
		flags = append(flags, inlineFlag{SeverityInfo, "'nullable: true' dropped, where 'enum' has no null member and refuses null",
			"The enum refuses null in the source whatever 'nullable' says, so dropping 'nullable' loses nothing"})
	default:
		lost("nullable")
	}
	if schema.WriteOnly {
		lost("writeOnly")
	}
	if schema.Deprecated {
		lost("deprecated")
	}
	return flags
}

// reportInlineFlag adds the issue flag describes.
func (c *Converter) reportInlineFlag(flag inlineFlag, result *ConversionResult, path docpath.Route) {
	if flag.severity == SeverityInfo {
		c.addInfoWithContext(result, path, flag.message, flag.context)
		return
	}
	c.addIssueWithContext(result, path, flag.message, flag.context)
}

// inlineEnum returns the enum of an inline declaration. OAS 2.0 declares no
// const there, so one becomes the single member, and one its schema's enum does
// not allow is reported. Only OAS 3.1 and later give const meaning.
func (c *Converter) inlineEnum(schema *parser.Schema, result *ConversionResult, path docpath.Route) []any {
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

// declaredFlags adds to flags those of the schemas declared was read from, whose
// values are the ones in the declaration: its own, and those of its elements
// where it is an array.
func declaredFlags(flags []flagAt, declared *parser.Schema, from origin) []flagAt {
	flags = append(flags, from.flags...)
	if declared == nil || schemautil.GetPrimaryType(declared) != schemaTypeArray {
		return flags
	}
	for i, items := range schemautil.SchemaOrBoolSchemas(declared.Items) {
		if at := max(i, 0); at < len(from.items.from) {
			flags = declaredFlags(flags, items, from.items.from[at])
		}
	}
	for i, items := range declared.PrefixItems {
		if i < len(from.prefixItems.from) {
			flags = declaredFlags(flags, items, from.prefixItems.from[i])
		}
	}
	return flags
}

// read returns the declaration schema amounts to, or nil when reading it would
// not end, and where its values came from.
func (r *inlineReader) read(schema *parser.Schema) (*parser.Schema, origin) {
	var from origin
	if schema == nil {
		return nil, from
	}
	defer func(outer string) { r.dialect = outer }(r.dialect)
	if schema.Schema != "" {
		r.dialect = schema.Schema
	}
	siblings := refSiblingsApply
	if schema.Ref != "" {
		siblings = r.siblings(r.dialect)
	}
	if siblings == refSiblingsApply {
		for _, keyword := range unsayableKeywords(schema) {
			r.cannotSay(keyword)
		}
	}
	composed := isComposed(schema)
	isArray := schemautil.GetPrimaryType(schema) == schemaTypeArray
	// The common declarations need no reading, and cost nothing.
	if !composed && (!isArray || hasPlainElements(schema)) {
		r.noteFlags(&from, schema)
		r.placeElements(&from, schema)
		return schema, from
	}
	if r.made.open[schema] || r.steps >= maxInlineSchemaSteps {
		r.incomplete = true
		return nil, from
	}
	r.steps++
	if r.made.open == nil {
		r.made.open = make(map[*parser.Schema]bool)
	}
	r.made.open[schema] = true
	defer delete(r.made.open, schema)

	declared := schema
	if composed {
		var referenced *parser.Schema
		var behind origin
		if schema.Ref != "" {
			_, target, found := pathutil.LookupComponent(r.schemas, schema.Ref, pathutil.RefPrefixSchemas)
			if !found || target == nil {
				r.unfollowed = schema.Ref
			}
			own := r.dialect
			r.dialect = r.documentDialect
			referenced, behind = r.read(target)
			r.dialect = own
			if siblings != refSiblingsApply {
				if siblings == refSiblingsUnknown && hasAppliedRefSibling(schema) {
					r.unread = append(r.unread, unreadSiblings{r.at.Under(r.base), r.dialect})
				}
				return referenced, behind
			}
		}
		declared = r.made.copyOf(schema)
		declared.Ref, declared.AllOf, declared.AnyOf, declared.OneOf = "", nil, nil, nil
		r.merge(declared, referenced, &from, behind)
		for i, member := range schema.AllOf {
			r.at.At("allOf", i)
			read, behind := r.read(member)
			r.at.Pop()
			r.merge(declared, read, &from, behind)
		}
		r.choose(declared, &from, "anyOf", schema.AnyOf)
		r.choose(declared, &from, "oneOf", schema.OneOf)
	}
	r.noteFlags(&from, schema)
	if schemautil.GetPrimaryType(declared) == schemaTypeArray {
		declared = r.readElements(declared, &from)
	}
	r.placeElements(&from, declared)
	return declared, from
}

// holdsInlineFlag reports whether schema has a flag that a declaration does not
// carry.
func holdsInlineFlag(schema *parser.Schema) bool {
	return schema.Nullable || schema.WriteOnly || schema.Deprecated
}

// noteFlags records schema in from where it has a flag that a declaration does
// not carry.
func (r *inlineReader) noteFlags(from *origin, schema *parser.Schema) {
	if holdsInlineFlag(schema) {
		from.flags = append(from.flags, flagAt{schema, r.at.Under(r.base)})
	}
}

// placeElements records in from where schema stands, if it holds elements that
// were not read, since it is not an array. The type that makes it one may be on
// the schema it is merged into, which then reads them.
func (r *inlineReader) placeElements(from *origin, schema *parser.Schema) {
	if schemautil.GetPrimaryType(schema) == schemaTypeArray {
		return
	}
	for _, e := range [...]struct {
		present bool
		*elements
	}{{schema.Items != nil, &from.items}, {len(schema.PrefixItems) > 0, &from.prefixItems}} {
		if e.present && e.holder == "" {
			e.holder, e.dialect = r.at.Under(r.base), r.dialect
		}
	}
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
// that is neither composed nor itself an array, and has no flag to record.
func hasPlainElements(array *parser.Schema) bool {
	items, ok := array.Items.(*parser.Schema)
	return ok && items != nil && len(array.PrefixItems) == 0 &&
		!isComposed(items) && schemautil.GetPrimaryType(items) != schemaTypeArray &&
		!holdsInlineFlag(items) && len(unsayableKeywords(items)) == 0
}

// notRead stands for an element that reading did not come to the end of. Nothing
// writes to it.
var notRead = &parser.Schema{}

// readElements reads the element schemas of an array declaration that have not
// been read, each where the schema holding it stands, and records in from where
// they came from. It copies the array only when one of them changes.
func (r *inlineReader) readElements(array *parser.Schema, from *origin) *parser.Schema {
	read := func(e *elements, keyword string, i int, s *parser.Schema) *parser.Schema {
		if e.holder != "" {
			base, at, dialect := r.base, r.at, r.dialect
			defer func() { r.base, r.at, r.dialect = base, at, dialect }()
			r.base, r.at, r.dialect = e.holder, docpath.Path{}, e.dialect
		}
		r.at.At(keyword, i)
		defer r.at.Pop()
		declared, behind := r.read(s)
		if behind.holdsFlags() {
			// A list this long and no longer, since most hold none.
			e.from = append(e.from, make([]origin, max(i, 0)-len(e.from))...)
			e.from = append(e.from, behind)
		}
		if declared == nil && s != nil {
			return notRead
		}
		return declared
	}
	out := array
	set := func() *parser.Schema {
		if out == array {
			out = r.made.copyOf(array)
		}
		return out
	}
	readList := func(e *elements, keyword string, schemas []*parser.Schema) ([]*parser.Schema, bool) {
		return replaceEach(schemas, func(i int, s *parser.Schema) *parser.Schema { return read(e, keyword, i, s) })
	}
	if !from.items.read {
		switch items := array.Items.(type) {
		case *parser.Schema:
			if declared := read(&from.items, fieldItems, schemautil.SingleForm, items); declared != items {
				set().Items = declared
			}
		case []*parser.Schema:
			if declared, changed := readList(&from.items, fieldItems, items); changed {
				set().Items = declared
			}
		}
		from.items.read = true
	}
	if !from.prefixItems.read && len(array.PrefixItems) > 0 {
		if declared, changed := readList(&from.prefixItems, fieldPrefixItems, array.PrefixItems); changed {
			set().PrefixItems = declared
		}
		from.prefixItems.read = true
	}
	return out
}

// choose reads the anyOf or oneOf alternatives into declared. Each is judged by
// what it reads as, so "null" and false may be written behind a $ref. A false
// alternative admits nothing and so is none. A lone alternative beside "null", or
// beside an enum of null alone, is read in full. Of several, only the types of
// the first OAS 2.0 can name are taken, since one alternative's constraints would
// narrow what the value may be. from gains where the alternative read came from.
func (r *inlineReader) choose(declared *parser.Schema, from *origin, keyword string, branches []*parser.Schema) {
	if len(branches) == 0 {
		return
	}
	live := 0
	type candidate struct {
		*parser.Schema
		from origin
	}
	var candidates, nullEnums []candidate
	for i, branch := range branches {
		if branch == nil {
			continue
		}
		reported := r.unsaid[unsaidFalse]
		r.at.At(keyword, i)
		read, behind := r.read(branch)
		r.at.Pop()
		if admitsNothing(read) {
			if !reported {
				delete(r.unsaid, unsaidFalse)
			}
			continue
		}
		live++
		switch {
		case schemautil.GetPrimaryType(read) == "null":
		case enumOnlyNull(read):
			nullEnums = append(nullEnums, candidate{read, behind})
		default:
			candidates = append(candidates, candidate{read, behind})
		}
	}
	if len(candidates) == 0 {
		candidates = nullEnums
	}
	if live == 0 {
		r.cannotSay(unsaidFalse)
		return
	}
	if live > 1 {
		r.alternatives = keyword
	}
	if len(candidates) == 1 {
		r.merge(declared, candidates[0].Schema, from, candidates[0].from)
		return
	}
	var chosen candidate
	for _, read := range candidates {
		types := r.made.typesOnly(read.Schema, r.consts)
		t := schemautil.GetPrimaryType(types)
		if t == "" {
			continue
		}
		if chosen.Schema == nil {
			chosen = candidate{types, read.from}
		}
		if oas2PrimitiveTypes[t] {
			chosen = candidate{types, read.from}
			break
		}
	}
	if chosen.Schema != nil && schemautil.GetPrimaryType(declared) == "" {
		declared.Type = chosen.Type
		declared.Items, declared.PrefixItems = chosen.Items, chosen.PrefixItems
		from.flags = append(from.flags, chosen.from.flags...)
		from.items, from.prefixItems = chosen.from.items, chosen.from.prefixItems
	}
}

// enumOnlyNull reports whether schema has an enum of null alone, which is how OAS
// 3.0 says a type of "null".
func enumOnlyNull(schema *parser.Schema) bool {
	return schema != nil && len(schema.Enum) > 0 &&
		!slices.ContainsFunc(schema.Enum, func(member any) bool { return member != nil })
}

// merge fills the keywords of an inline declaration that dst leaves unset from
// src, and records a keyword the two set differently. A default is an
// annotation, so the one already held stands without remark. from, where dst came
// from, gains behind, where src did, with the elements only where dst takes
// them.
func (r *inlineReader) merge(dst, src *parser.Schema, from *origin, behind origin) {
	if src == nil {
		return
	}
	from.flags = append(from.flags, behind.flags...)
	if dst.Items == nil {
		from.items = behind.items
	}
	if len(dst.PrefixItems) == 0 {
		from.prefixItems = behind.prefixItems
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
	// Element and tuple schemas are compared whole: merging them would have to
	// resolve references, bound cycles and apply each tuple's tail by position.
	mergeKeywordFunc(r, &dst.Items, src.Items, func(a, b any) bool {
		return (&parser.Schema{Items: a}).Equals(&parser.Schema{Items: b})
	})
	mergeKeywordFunc(r, &dst.PrefixItems, src.PrefixItems, func(a, b []*parser.Schema) bool {
		return (&parser.Schema{PrefixItems: a}).Equals(&parser.Schema{PrefixItems: b})
	})
}

// sameMembers reports whether two enums admit the same values.
func sameMembers(a, b []any) bool {
	// Written in the same order, which needs no sets.
	if slices.EqualFunc(a, b, equalutil.JSONEqual) {
		return true
	}
	keys := func(values []any) (map[string]bool, bool) {
		set := make(map[string]bool, len(values))
		var key []byte
		for _, value := range values {
			var ok bool
			if key, ok = equalutil.AppendJSONKey(key[:0], value); !ok {
				return nil, false
			}
			set[string(key)] = true
		}
		return set, true
	}
	if x, ok := keys(a); ok {
		if y, ok := keys(b); ok {
			return maps.Equal(x, y)
		}
	}
	// A value with no key, such as a date in YAML, which decodes to a time.Time.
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

// mergeKeyword takes src where dst is unset, and records a conflict where the two
// hold different JSON values. A keyword that holds schemas goes to
// mergeKeywordFunc with their own comparison.
func mergeKeyword[T any](r *inlineReader, dst *T, src T) {
	mergeKeywordFunc(r, dst, src, func(a, b T) bool { return equalutil.JSONEqual(a, b) })
}

func mergeKeywordFunc[T any](r *inlineReader, dst *T, src T, equal func(a, b T) bool) {
	switch {
	case reflect.ValueOf(&src).Elem().IsZero():
	case reflect.ValueOf(dst).Elem().IsZero():
		*dst = src
	case !equal(*dst, src):
		r.conflict = true
	}
}
