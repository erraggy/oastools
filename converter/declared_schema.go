// declared_schema.go copies the schema of a value OAS 2.0 declares inline. A
// parameter or header takes a few keywords from it, and the component a $ref
// names can hold any number of others, which a copy made for each use of the
// component would copy each time only to drop them. What those others report is
// worked out once, and reported at each use from there.

package converter

import (
	"maps"
	"strconv"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/parser"
)

// undeclared returns s without the keywords holding schemas that no inline
// declaration takes anything from, whatever its type.
func undeclared(s *parser.Schema) parser.Schema {
	own := *s
	own.Properties, own.PatternProperties, own.DependentSchemas, own.Defs = nil, nil, nil, nil
	own.AdditionalProperties, own.UnevaluatedProperties, own.UnevaluatedItems = nil, nil, nil
	own.PropertyNames, own.Not, own.Contains, own.ContentSchema = nil, nil, nil, nil
	own.If, own.Then, own.Else = nil, nil, nil
	return own
}

// holdsUndeclared reports whether s has a keyword that undeclared takes out.
func holdsUndeclared(s *parser.Schema) bool {
	return s.Properties != nil || s.PatternProperties != nil || s.DependentSchemas != nil || s.Defs != nil ||
		s.AdditionalProperties != nil || s.UnevaluatedProperties != nil || s.UnevaluatedItems != nil ||
		s.PropertyNames != nil || s.Not != nil || s.Contains != nil || s.ContentSchema != nil ||
		s.If != nil || s.Then != nil || s.Else != nil
}

// onlyUndeclared returns the keywords of s that undeclared takes out.
func onlyUndeclared(s *parser.Schema) *parser.Schema {
	return &parser.Schema{
		Properties: s.Properties, PatternProperties: s.PatternProperties, DependentSchemas: s.DependentSchemas, Defs: s.Defs,
		AdditionalProperties: s.AdditionalProperties, UnevaluatedProperties: s.UnevaluatedProperties, UnevaluatedItems: s.UnevaluatedItems,
		PropertyNames: s.PropertyNames, Not: s.Not, Contains: s.Contains, ContentSchema: s.ContentSchema,
		If: s.If, Then: s.Then, Else: s.Else,
	}
}

// declaredPass is one of the passes over a declaration, by where it reports.
type declaredPass int

const (
	// wrapPass reports at the schema it changes.
	wrapPass declaredPass = iota
	// keywordPass reports at the declaration, whichever schema in it has the
	// keyword.
	keywordPass
	// tuplePass reports as keywordPass does. It does not reach the schemas of a
	// list it drops.
	tuplePass
	declaredPasses
)

// spellDeclaration writes s, a copy of a declaration or of part of one, in the
// OAS 2.0 spelling. s stands at at, and the declaration at path. It calls before
// with each pass it is about to make.
func (c *Converter) spellDeclaration(s *parser.Schema, result *ConversionResult, at, path docpath.Route, before func(declaredPass)) {
	rewrite := c.oas3RefRewriter()
	held := surveySchemas(s, result, func(s *parser.Schema) { rewriteOwnRefs(s, rewrite) })
	before(wrapPass)
	c.wrapRefsBesideKeywords(s, held, result, at)
	before(keywordPass)
	discriminatorToStringForm(c, s, result, path)
	dropArrayValuedSchemaOrBool(c, s, result, path)
	before(tuplePass)
	prefixItemsToTuple(c, s, result, path, oas20Spelling)
}

// rewriteDeclaredSchema returns what a declaration takes from s in the OAS 2.0
// spelling, and reports what all of s has to report. The schema returned lasts
// until the next declaration is read.
func (c *Converter) rewriteDeclaredSchema(s *parser.Schema, result *ConversionResult, path docpath.Route) *parser.Schema {
	d := &c.declared
	d.c, d.result, d.path = c, result, path
	converted := d.copy(s, "", true, true)
	c.spellDeclaration(converted, result, path, path, func(declaredPass) {})
	return converted
}

// declaredCopier copies the declarations of one conversion in turn, and reports
// for what it leaves out what the passes of spellDeclaration would have.
type declaredCopier struct {
	c      *Converter
	result *ConversionResult
	// path is where the declaration being copied is, and at where under it what is
	// being copied is.
	path docpath.Route
	at   docpath.Path
	// left stands for an element left out, which has to be counted. No pass writes
	// to it, since it holds nothing.
	left *parser.Schema
	// reports holds what each part left out has to report, nil for nothing, and
	// remembered is about how much text that is.
	reports    map[partReading]*declaredReports
	remembered int
}

// maxRememberedReports is about how much text of reports a conversion remembers.
// The document's author chooses how many reports a part has and how long the path
// of each is, so a part that has more is read again at each use, which holds none.
const maxRememberedReports = 16 << 20

// copy returns a copy of s for the passes of spellDeclaration to change. The
// values s holds (its enum, const and default, and those of its extensions) are
// shared with s: no pass changes one, and the declaration is given copies of its
// own. The copy lasts as long as the declaration read does (see madeSchemas).
// Reading s has left it no $ref. dialect is the one a schema holding s names, or "", kept is whether the
// declaration takes anything from s, and tuples whether tuplePass reaches it.
func (d *declaredCopier) copy(s *parser.Schema, dialect string, kept, tuples bool) *parser.Schema {
	if s == nil {
		return nil
	}
	if s.Schema != "" {
		dialect = s.Schema
	}
	if holdsUndeclared(s) {
		// They are those of the schema a copy was made from. One that was made
		// from none has none.
		from, made := d.c.made.source(s)
		if !made {
			from = s
		}
		d.report(declaredPart{schema: from, rest: true}, dialect, tuples)
	}
	own := undeclared(s)
	own.Enum, own.Const, own.Default, own.Extra = nil, nil, nil, nil
	own.Example, own.Examples = nil, nil
	own.Items, own.PrefixItems, own.AdditionalItems = nil, nil, nil
	copied := d.c.made.blank()
	own.DeepCopyInto(copied)
	copied.Enum, copied.Const, copied.Default, copied.Extra = s.Enum, s.Const, s.Default, maps.Clone(s.Extra)

	// A declaration takes the first element schema of an array and nothing from
	// any other.
	kept = kept && schemautil.GetPrimaryType(s) == schemaTypeArray
	listed := len(s.PrefixItems) > 0
	copied.PrefixItems = d.list(fieldPrefixItems, s.PrefixItems, dialect, kept, tuples)
	copied.Items = d.schemaOrBool(fieldItems, s.Items, dialect, kept && !listed, tuples, listed)
	// Beside prefixItems, what items holds takes the place of additionalItems,
	// except a list.
	_, itemsList := s.Items.([]*parser.Schema)
	copied.AdditionalItems = d.schemaOrBool(fieldAdditionalItems, s.AdditionalItems, dialect, false, tuples && (!listed || itemsList), true)
	return copied
}

// schemaOrBool is copy for what a field holding a schema, a list of them or a
// boolean holds. listDropped is whether tuplePass drops a list there.
func (d *declaredCopier) schemaOrBool(field string, value any, dialect string, kept, tuples, listDropped bool) any {
	switch value := value.(type) {
	case *parser.Schema:
		return d.element(field, schemautil.SingleForm, value, dialect, kept, tuples)
	case []*parser.Schema:
		return d.list(field, value, dialect, kept, tuples && !listDropped)
	}
	return value
}

// list is copy for each of schemas, of which a declaration takes the first at
// most.
func (d *declaredCopier) list(field string, schemas []*parser.Schema, dialect string, kept, tuples bool) []*parser.Schema {
	if schemas == nil {
		return nil
	}
	copied := make([]*parser.Schema, len(schemas))
	for i, s := range schemas {
		if s == nil {
			continue
		}
		// tuplePass puts another schema in the place of a boolean position.
		_, isBool := s.IsBool()
		copied[i] = d.element(field, i, s, dialect, kept, tuples && (!isBool || field != fieldPrefixItems))
		kept = false
	}
	return copied
}

// element is copy for an element schema. For one the declaration takes nothing
// from it returns a schema that has nothing left to report, except that it is a
// boolean where s is one.
func (d *declaredCopier) element(field string, i int, s *parser.Schema, dialect string, kept, tuples bool) *parser.Schema {
	if s == nil {
		return nil
	}
	d.at.At(field, i)
	defer d.at.Pop()
	if _, made := d.c.made.source(s); kept || made {
		return d.copy(s, dialect, kept, tuples)
	}
	if s.Schema != "" {
		dialect = s.Schema
	}
	d.report(declaredPart{schema: s}, dialect, tuples)
	if _, isBool := s.IsBool(); isBool {
		return &parser.Schema{BoolForm: s.BoolForm}
	}
	if d.left == nil {
		d.left = &parser.Schema{}
	}
	return d.left
}

// declaredPart is a schema of the source, or only the keywords of it that
// undeclared takes out.
type declaredPart struct {
	schema *parser.Schema
	rest   bool
}

// partReading is a part and what the dialect it stands in says of a keyword
// beside a $ref, which is all that the passes take from a dialect but its name.
type partReading struct {
	declaredPart
	siblings refSiblingReading
}

// declaredReports is what the passes of spellDeclaration report on part of a
// schema, each with the place it is at under where the pass reports.
type declaredReports struct {
	issues [declaredPasses][]placedIssue
	// naming is the message that names the dialect the part stands in, where that
	// is not known. It holds another name in its place.
	naming string
	// unkept is whether the reports are more than is remembered, and so not here.
	unkept bool
}

// report reports what the passes have to say about part, which stands at d.at in
// a schema of dialect. The answer is remembered, since a component is asked about
// at each use.
func (d *declaredCopier) report(part declaredPart, dialect string, tuples bool) {
	if dialect == "" {
		dialect = d.c.documentDialect
	}
	reading := partReading{part, d.c.refSiblingsUnder(d.result.SourceOASVersion, dialect)}
	reports, known := d.reports[reading]
	if !known || reports != nil && reports.unkept {
		reports = d.read(reading, dialect, tuples, !known)
		if d.reports == nil {
			d.reports = make(map[partReading]*declaredReports)
		}
		d.reports[reading] = reports
		return
	}
	if reports == nil {
		return
	}
	for pass, issues := range reports.issues {
		for _, placed := range issues {
			d.add(declaredPass(pass), placed.at, placed.issue, reports.naming, dialect, tuples)
		}
	}
}

// add adds issue, which pass reports at the place under where it reports on the
// part at d.at in a schema of dialect.
func (d *declaredCopier) add(pass declaredPass, under docpath.Route, issue ConversionIssue, naming, dialect string, tuples bool) {
	if pass == tuplePass && !tuples {
		return
	}
	at := d.path
	if pass == wrapPass {
		at = d.at.RouteUnder(at)
	}
	d.addWhole(at.Join(under), issue, naming, dialect)
}

// addWhole is add for an issue with its whole place.
func (d *declaredCopier) addWhole(at docpath.Route, issue ConversionIssue, naming, dialect string) {
	if issue.Message == naming {
		issue.Message = keptBesideRef(dialect)
	}
	d.c.countIssue(d.result, at, issue, true)
}

// read adds what the passes of spellDeclaration report on part, as report does,
// and returns what to remember of it, nil for nothing. keep is false for a part
// known to have more than that. It copies the part only where there may be
// something to report.
func (d *declaredCopier) read(part partReading, dialect string, tuples, keep bool) *declaredReports {
	s := part.schema
	if part.rest {
		s = onlyUndeclared(s)
	}
	if nothingToReport(s) {
		return nil
	}
	copied := s.DeepCopy()
	reports := &declaredReports{}
	copied.Schema = dialect
	if part.siblings == refSiblingsUnknown {
		copied.Schema = unnamedDialect(s)
		reports.naming = keptBesideRef(copied.Schema)
	}
	defer func() { d.c.captured = nil }()
	if !keep {
		reports.unkept = true
		d.c.spellDeclaration(copied, d.result, d.at.RouteUnder(d.path), d.path, func(pass declaredPass) {
			d.c.captured = func(at docpath.Route, issue ConversionIssue) {
				if pass != tuplePass || tuples {
					d.addWhole(at, issue, reports.naming, dialect)
				}
			}
		})
		return reports
	}
	before := d.remembered
	d.c.spellDeclaration(copied, d.result, docpath.Route{}, docpath.Route{}, func(pass declaredPass) {
		d.c.captured = func(under docpath.Route, issue ConversionIssue) {
			d.add(pass, under, issue, reports.naming, dialect, tuples)
			if reports.unkept {
				return
			}
			d.remembered += issueSize(issue) + under.Len()
			if d.remembered > maxRememberedReports {
				d.remembered = before
				*reports = declaredReports{naming: reports.naming, unkept: true}
				return
			}
			// As one step, however many led there.
			placed := placedIssue{docpath.RouteOf(under.String()), issue}
			reports.issues[pass] = append(reports.issues[pass], placed)
		}
	})
	return reports
}

// unnamedDialect returns a dialect that is not known and that no schema in s
// names.
func unnamedDialect(s *parser.Schema) string {
	named := make(map[string]bool)
	walkSchemas(s, func(sub *parser.Schema) { named[sub.Schema] = true })
	dialect := "?"
	for i := 1; named[dialect]; i++ {
		dialect = "?" + strconv.Itoa(i)
	}
	return dialect
}

// nothingToReport reports whether the passes of spellDeclaration have nothing to
// say about s or any schema in it.
func nothingToReport(s *parser.Schema) bool {
	holdsList := func(value any) bool {
		_, list := value.([]*parser.Schema)
		return list
	}
	quiet := true
	walkSchemas(s, func(sub *parser.Schema) {
		quiet = quiet && !holdsRefWithSibling(sub) && sub.Discriminator == nil && len(sub.PrefixItems) == 0 &&
			!holdsList(sub.AdditionalItems) && !holdsList(sub.AdditionalProperties) &&
			!holdsList(sub.UnevaluatedProperties) && !holdsList(sub.UnevaluatedItems)
	})
	return quiet
}

// declaredSize is about how many bytes the declaration s amounts to takes.
func (c *Converter) declaredSize(s *parser.Schema) int64 {
	if c.output.max == 0 {
		return 0
	}
	var size int64
	for s != nil {
		size = plus(size, itemsBytes+plus(c.output.sizeOf(s.Extra), plus(c.output.sizeOf(s.Default), c.output.sizeOf(s.Format)+c.output.sizeOf(s.Pattern))))
		if s.Const != nil {
			size = plus(size, c.output.sizeOf(s.Const))
		} else {
			size = plus(size, c.output.sizeOf(s.Enum))
		}
		s = firstElement(s)
	}
	return size
}

// firstElement returns the schema an Items Object is made from for s, or nil
// where s is no array or gives its elements none.
func firstElement(s *parser.Schema) *parser.Schema {
	if schemautil.GetPrimaryType(s) != schemaTypeArray {
		return nil
	}
	if len(s.PrefixItems) > 0 {
		return s.PrefixItems[0]
	}
	for _, element := range schemautil.SchemaOrBoolSchemas(s.Items) {
		return element
	}
	return nil
}
