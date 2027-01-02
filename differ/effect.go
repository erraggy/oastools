package differ

import (
	"math"
	"math/big"
	"slices"
	"strconv"
	"strings"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/equalutil"
	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/parser"
)

// The functions here say what a change does to the values a schema accepts.

// requiredEffect returns the effect of a requirement changing to required.
func requiredEffect(required bool) effect {
	if required {
		return narrowed
	}
	return widened
}

// formatEffect returns the effect of a changed `format`. Of the formats the
// specification defines, int64 and double take every value of int32 and float, and
// password asks nothing. How any other two relate is not known.
func formatEffect(before, after string) effect {
	asks := func(format string) string {
		if format == "password" {
			return ""
		}
		return format
	}
	before, after = asks(before), asks(after)
	wider := func(format string) string {
		switch format {
		case "int32":
			return "int64"
		case "float":
			return "double"
		}
		return ""
	}
	switch {
	case before == after:
		return 0
	case before == "" || wider(after) == before:
		return narrowed
	case after == "" || wider(before) == after:
		return widened
	}
	return unknown
}

// replacedEffect returns the effect of replacing the value of a keyword that
// limits a value whenever it is written, and that no two values are compared for.
func replacedEffect(before, after string) effect {
	switch {
	case before == "":
		return narrowed
	case after == "":
		return widened
	}
	return unknown
}

// limitEffect returns the effect of a limit moving. An upper limit accepts less
// when it is lowered, and a lower one when it is raised.
func limitEffect[T int | float64](before, after T, upper bool) effect {
	if (after < before) == upper {
		return narrowed
	}
	return widened
}

// limitPresence returns e, the effect of a limit being added or removed, or 0 for one
// that refuses nothing: a lower limit of 0 on a length or a count.
func limitPresence[T int | float64](limit T, upper bool, e effect) effect {
	if _, counts := any(limit).(int); counts && !upper && limit <= 0 {
		return 0
	}
	return e
}

// multipleOfEffect returns the effect of a changed multipleOf. Every multiple of
// 4 is a multiple of 2, and neither holds for 2 and 3. The numbers are compared
// as written, since 0.3 is not a multiple of 0.1 in float64.
func multipleOfEffect(before, after float64) effect {
	divides := func(step, value float64) bool {
		s, ok := new(big.Rat).SetString(strconv.FormatFloat(step, 'g', -1, 64))
		v, valueOK := new(big.Rat).SetString(strconv.FormatFloat(value, 'g', -1, 64))
		return ok && valueOK && s.Sign() != 0 && v.Quo(v, s).IsInt()
	}
	switch {
	case divides(before, after):
		return narrowed
	case divides(after, before):
		return widened
	}
	return unknown
}

// typeEffect returns the effect of a changed `type`. No type allows every one,
// and "number" allows an integer. Two spellings of one set of types, which are
// reported as a change (#697), are graded as one that goes both ways.
func typeEffect(before, after any) effect {
	was, wasNamed := schemautil.TypeNames(before)
	is, isNamed := schemautil.TypeNames(after)
	if !wasNamed && before != nil || !isNamed && after != nil {
		return unknown
	}
	allows := func(types, others []string) bool {
		if len(types) == 0 || len(others) == 0 {
			return len(types) == 0
		}
		return !slices.ContainsFunc(others, func(name string) bool {
			return !slices.Contains(types, name) && (name != "integer" || !slices.Contains(types, "number"))
		})
	}
	switch keepsAll, addsNone := allows(is, was), allows(was, is); {
	case keepsAll && !addsNone:
		return widened
	case addsNone && !keepsAll:
		return narrowed
	}
	return unknown
}

// acceptedEffect returns the effect of replacing one value of a schema-or-bool
// field, or one schema, by another. One that is absent accepts anything. Between
// two that each accept something but not everything it is both.
func acceptedEffect(before, after any) effect {
	was, is := accepted(before), accepted(after)
	switch {
	case is < was:
		return narrowed
	case is > was:
		return widened
	case was == acceptedSome:
		return unknown
	}
	return 0
}

// schemaBesideEffect returns the effect of a parameter or header gaining or losing
// its schema. The side without one can describe its values by content, which a schema
// is not compared with.
func schemaBesideEffect(before, after *parser.Schema, content bool) effect {
	if content {
		return unknown
	}
	return acceptedEffect(before, after)
}

const (
	acceptedNone = iota
	acceptedSome
	acceptedAll
)

func accepted(value any) int {
	if value == nil || acceptsAnything(value) {
		return acceptedAll
	}
	switch v := value.(type) {
	case bool:
		return acceptedNone
	case *parser.Schema:
		switch {
		case v == nil || v.Ref == "" && !constrainsBesideRef(v):
			return acceptedAll
		case acceptsNothing(v):
			return acceptedNone
		}
	}
	return acceptedSome
}

// coversAll reports that a schema-or-bool value is known to accept every value
// another one does: it accepts anything, the other nothing, or the two are written
// alike but for annotations. False is also the answer where that is not worked out.
func coversAll(general, other any) bool {
	if accepted(general) == acceptedAll || accepted(other) == acceptedNone {
		return true
	}
	a, isSchema := general.(*parser.Schema)
	b, otherIsSchema := other.(*parser.Schema)
	if !isSchema || !otherIsSchema || b == nil {
		return false
	}
	// Equals reads an empty enum, which allows nothing, as none written, so two
	// schemas that hold one anywhere are not known to be alike.
	rules, otherRules := withoutAnnotations(a), withoutAnnotations(b)
	return rules.Equals(&otherRules) && !holdsEmptyEnum(a, make(map[*parser.Schema]bool)) && !holdsEmptyEnum(b, make(map[*parser.Schema]bool))
}

// holdsEmptyEnum reports whether a schema or one written inside it has an enum with no
// values.
func holdsEmptyEnum(schema *parser.Schema, seen map[*parser.Schema]bool) bool {
	if schema == nil || seen[schema] {
		return false
	}
	seen[schema] = true
	found := schema.Enum != nil && len(schema.Enum) == 0
	eachSubschema(schema, func(child *parser.Schema, _ keyword) {
		found = found || holdsEmptyEnum(child, seen)
	})
	return found
}

// covers is [coversAll] for a value of one document, on the given side, and one of the
// other. Two schemas written alike can ask different things of a request where the
// versions of the documents read readOnly differently, so they are compared there.
func (d *Differ) covers(s side, general, other any) bool {
	if !coversAll(d.namedAlike(s, general, other)) {
		return false
	}
	if d.Mode != ModeBreaking || d.sourceRefs.readOnlyUnsent == d.targetRefs.readOnlyUnsent || accepted(general) == acceptedAll || accepted(other) == acceptedNone {
		return true
	}
	source, target := general.(*parser.Schema), other.(*parser.Schema)
	if s == inTarget {
		source, target = target, source
	}
	var found DiffResult
	d.diffSchemaRecursiveUnified(source, target, docpath.RouteOf("schema"), newSchemaVisited(), &found)
	return !slices.ContainsFunc(found.Changes, func(change Change) bool {
		// Two schemas written alike can have other annotations of their own.
		return change.Severity == SeverityError && change.Path != "schema.readOnly" && change.Path != "schema.writeOnly"
	})
}

// namedAlike returns a schema-or-bool value of the document on the given side, and one of the
// other, with each $ref in them replaced by the name of its component, where their spelling can
// differ: OAS 2.0 and 3.x keep the schemas in different places.
func (d *Differ) namedAlike(s side, general, other any) (any, any) {
	a, isSchema := general.(*parser.Schema)
	b, otherIsSchema := other.(*parser.Schema)
	doc, otherDoc := d.refsOf(s), d.refsOf(s.other())
	if !isSchema || !otherIsSchema || doc.schemaPrefix == otherDoc.schemaPrefix && refOf(a) == refOf(b) {
		return general, other
	}
	return doc.byName(a), otherDoc.byName(b)
}

// leftover is what a document asks of the properties or elements that nothing
// names. rule is nil where that is nothing.
type leftover struct {
	rule any
	// by is the schema whose unevaluated keyword the rule is, if it is one. It does
	// not apply to what a schema around or beside this one names.
	by *parser.Schema
	// closed holds the ways in which a keyword governs them that is known only to
	// refuse something.
	closed direction
	// unstated says that no schema applied to the value writes a keyword for them:
	// see [Differ.stated].
	unstated bool
	// tuple holds what an OAS 2.0 tuple asks of the elements in its positions, where
	// prefixItems of the other document takes its place.
	tuple []*parser.Schema
}

// at returns what is asked of the element at a position.
func (rest leftover) at(position int) leftover {
	if position < len(rest.tuple) {
		return leftover{rule: rest.tuple[position]}
	}
	return rest
}

// ownRest returns the keyword of a schema that governs the properties, or the
// elements, its other keywords do not name: additionalProperties, or items, which
// for an OAS 2.0 tuple is additionalItems.
func ownRest(schema *parser.Schema, kind leftoverKind) any {
	if kind == properties {
		return schema.AdditionalProperties
	}
	if _, isTuple := schema.Items.([]*parser.Schema); isTuple {
		return schema.AdditionalItems
	}
	return schema.Items
}

// leftover returns what one document asks at d.at of what a schema there does not
// name.
func (d *Differ) leftover(s side, kind leftoverKind, schema *parser.Schema) leftover {
	if rule := ownRest(schema, kind); rule != nil {
		return leftover{rule: rule}
	}
	rest := d.unevaluated(s, kind)
	if rest.rule == nil {
		// One that accepts anything is not kept in d.at. It can call the value readOnly.
		if rule := unevaluated(schema, kind); rule != nil {
			rest.rule, rest.by = rule, schema
		} else {
			rest.unstated = !d.stated(s, kind)
		}
	}
	return rest
}

// unevaluated returns what an unevaluatedProperties or unevaluatedItems of one
// document, on the schema at d.at or around it, asks of what is left over there.
func (d *Differ) unevaluated(s side, kind leftoverKind) leftover {
	if by := d.at.scopes[s][kind].by; by != nil {
		return leftover{rule: unevaluated(by, kind), by: by}
	}
	return leftover{closed: d.closedWays(s, kind)}
}

// leftoverRefuses returns the impact of a change with effect e where the leftovers of
// one document are to take every value a schema of the other accepts. Whatever is not
// known to is taken to refuse some, and so are leftovers of the target that are readOnly
// (see [Differ.readOnlyArrives]).
func (d *Differ) leftoverRefuses(rest leftover, s side, value any, e effect) impact {
	if !d.covers(s, rest.rule, value) {
		return impact{effect: e}
	}
	if accepted(value) == acceptedNone {
		return impact{}
	}
	change := impact{closed: rest.closed, inClosed: e}
	if s == inTarget {
		change.closed |= d.readOnlyArrives(value, rest.rule)
	}
	return change
}

// takesLeftover reports whether a schema is known to accept whatever one document
// accepted among leftovers, given what those are asked. mayName says whether a
// schema may name what is asked about, and evaluates that its own unevaluated
// keyword is what the leftovers are asked.
func (d *Differ) takesLeftover(value any, rest leftover, s side, mayName func(schema *parser.Schema, evaluates bool) bool) bool {
	if accepted(value) == acceptedAll {
		return true
	}
	return d.covers(s.other(), value, rest.rule) && d.ruleApplies(rest, s, mayName)
}

// ruleApplies reports whether the rule of leftovers is known to be asked of what mayName
// is asked about (see [Differ.takesLeftover]).
func (d *Differ) ruleApplies(rest leftover, s side, mayName func(schema *parser.Schema, evaluates bool) bool) bool {
	return rest.by == nil || !d.refsOf(s).anyInPlace(rest.by, func(schema *parser.Schema) bool {
		return mayName(schema, schema == rest.by)
	})
}

// leftoverTook returns the impact of a change with effect e that breaks where one
// document accepted among leftovers a value the given schema refuses.
//
// Where no schema applied to the value writes a keyword for them, the author has not
// said that values nothing names are part of what the document describes, so a
// client that relied on one relied on nothing it states. The change then has an
// effect only in the ways an unevaluated keyword around the schema governs them, and
// in those where a schema that accepts less makes the whole accept more (see
// [Differ.turnedWays]): there the whole lets through, or refuses, a value whatever
// it holds under other names. Where a keyword is written, in the schema, around it
// or beside it, and what it asks is not at hand, the value is taken to have been
// accepted.
func (d *Differ) leftoverTook(value any, rest leftover, s side, mayName func(schema *parser.Schema, evaluates bool) bool, e effect) impact {
	switch {
	case accepted(value) == acceptedAll:
		return impact{}
	case rest.unstated:
		change := impact{closed: rest.closed, inClosed: e}
		if d.turnedWays().breaks(e) {
			change.effect = e
		}
		return change
	case d.takesLeftover(value, rest, s, mayName):
		return impact{}
	}
	return impact{effect: e}
}

// takeover returns the impact of replacing one value of a keyword that governs
// what is left over by another. Where it is absent an unevaluated one does, so
// adding the keyword can let through what that refused, and removing it the
// reverse.
func (d *Differ) takeover(kind leftoverKind, before, after any) impact {
	var change impact
	switch {
	case before == nil:
		change = d.leftoverRefuses(d.unevaluated(inSource, kind), inSource, after, widened)
	case after == nil:
		change = d.leftoverRefuses(d.unevaluated(inTarget, kind), inTarget, before, narrowed)
	}
	change.effect |= acceptedEffect(before, after)
	return change
}

// entryAdded returns the impact of adding schemas that a value now has to satisfy
// too. An unevaluated keyword does not apply to what they name, so where there is
// one they can also let through what it refused.
func (d *Differ) entryAdded(entries ...*parser.Schema) impact {
	return d.entryImpact(inSource, narrowed, entries)
}

// entryRemoved returns the impact of removing such schemas.
func (d *Differ) entryRemoved(entries ...*parser.Schema) impact {
	return d.entryImpact(inTarget, widened, entries)
}

// ruleAdded grades the addition of a schema that by itself is one more a value has to
// satisfy, as an entry of allOf is.
func (d *Differ) ruleAdded(entry *parser.Schema, harmless Severity) Severity {
	return d.ruleSeverity(inTarget, entry, d.entryAdded, harmless)
}

// ruleRemoved grades the removal of such a schema.
func (d *Differ) ruleRemoved(entry *parser.Schema, harmless Severity) Severity {
	return d.ruleSeverity(inSource, entry, d.entryRemoved, harmless)
}

// ruleSeverity grades a schema of one document coming or going. One that accepts
// anything asks nothing, though it can say that the value is readOnly or writeOnly.
func (d *Differ) ruleSeverity(s side, entry *parser.Schema, change func(...*parser.Schema) impact, harmless Severity) Severity {
	severity := harmless
	if accepted(entry) != acceptedAll {
		severity = d.gradeImpact(change(entry), harmless)
	}
	return graver(severity, d.annotationSeverity(s, entry))
}

// annotationSeverity returns what the readOnly and the writeOnly of a schema of one
// document that comes or goes are graded by themselves: as either keyword changing is
// (see [Differ.readOnlyGrade]), since the schema says it of the value it applies to (see
// [refDoc.annotated]).
func (d *Differ) annotationSeverity(s side, schema *parser.Schema) Severity {
	severity := SeverityInfo
	if d.gradeWhere(readOnlyBreaks) == SeverityError && d.refsOf(s).annotated(schema, saysReadOnly) == yes {
		severity = d.readOnlyGrade(s)
	}
	if severity != SeverityError && d.gradeWhere(writeOnlyBreaks) == SeverityError && d.refsOf(s).annotated(schema, saysWriteOnly) == yes {
		severity = SeverityError
	}
	return severity
}

// readOnlyGrade grades a readOnly that one document alone says of a value.
//
// One that comes can have a request refused for holding the value, at every version:
// OAS 2.0 and 3.0 say that it should not be sent, and from OAS 3.1 a server may treat one
// as an error. One that goes lets the value be sent. In OAS 2.0 and 3.0 its required entry
// comes into effect for a request, which can then be refused for leaving it out. From OAS
// 3.1 the entry held for a request before, so nothing accepted is refused. No response
// changes.
func (d *Differ) readOnlyGrade(s side) Severity {
	if s == inSource && !d.sourceRefs.readOnlyUnsent {
		return SeverityWarning
	}
	return d.gradeWhere(readOnlyBreaks)
}

// branchSeverity grades an if, a then or an else of one document coming or going, given
// what that does to the values accepted and the branches that come or go with it. A
// branch says who sends the value as an entry of allOf does, and nothing without an if.
func (d *Differ) branchSeverity(s side, change impact, condition *parser.Schema, branches ...*parser.Schema) Severity {
	severity := d.gradeImpact(change, SeverityWarning)
	if condition == nil {
		return severity
	}
	for _, branch := range branches {
		severity = graver(severity, d.annotationSeverity(s, branch))
	}
	return severity
}

func (d *Differ) entryImpact(without side, change effect, entries []*parser.Schema) impact {
	out := impact{effect: change}
	if d.Mode != ModeBreaking {
		return out
	}
	doc := d.refsOf(without.other())
	for kind := range leftoverKinds {
		if !slices.ContainsFunc(entries, func(entry *parser.Schema) bool { return doc.names(entry, kind) }) {
			continue
		}
		rest := d.unevaluated(without, kind)
		if accepted(rest.rule) != acceptedAll {
			out.effect = unknown
		}
		out.closed |= rest.closed
		if without == inTarget {
			out.closed |= d.readOnlyArrives(nil, rest.rule)
		}
		out.inClosed = unknown
	}
	return out
}

// names reports whether a schema may say something about a property, or an
// element, by its name or place, so that an unevaluated keyword around the schema
// does not apply to it.
func (r *refDoc) names(schema *parser.Schema, kind leftoverKind) bool {
	return r.anyInPlace(schema, func(s *parser.Schema) bool { return mayNameAny(kind)(s, false) })
}

// mayNameAny returns a function that reports whether the keywords of one schema say
// something about a property or an element. evaluates says to leave out its
// unevaluated keyword.
func mayNameAny(kind leftoverKind) func(schema *parser.Schema, evaluates bool) bool {
	return func(s *parser.Schema, evaluates bool) bool {
		if ownRest(s, kind) != nil || !evaluates && unevaluated(s, kind) != nil {
			return true
		}
		if kind == items {
			return s.Items != nil || len(s.PrefixItems) > 0 || s.Contains != nil
		}
		return len(s.Properties) > 0 || len(s.PatternProperties) > 0
	}
}

// patternImpact returns the impact of adding an entry to the patternProperties of
// a schema of one document. A name it matches is no longer left over, and one that
// properties or another pattern names has to satisfy the entry too.
func (d *Differ) patternImpact(s side, schema *parser.Schema, pattern string, entry *parser.Schema) impact {
	rest := d.leftover(s, properties, schema)
	change := d.leftoverRefuses(rest, s, entry, widened)
	takes := d.takesLeftover(entry, rest, s, mayNameAny(properties))
	for name, property := range schema.Properties {
		if matches, known := plainPatternMatches(pattern, name); matches || !known {
			takes = takes && coversAll(entry, property)
		}
	}
	for _, rule := range schema.PatternProperties {
		takes = takes && coversAll(entry, rule)
	}
	if !takes {
		change.effect |= narrowed
	}
	return change
}

// conditionImpact returns the impact of adding an if, with the then and else
// beside it. Without either it asks nothing of a value.
func (d *Differ) conditionImpact(without side, condition, then, otherwise *parser.Schema) impact {
	change := d.entryImpact(without, narrowed, []*parser.Schema{condition, then, otherwise})
	if accepted(then) == acceptedAll && accepted(otherwise) == acceptedAll {
		change.effect &^= narrowed
	}
	return change
}

// branchImpact returns the impact of adding a then or an else, which without an if
// has no effect.
func (d *Differ) branchImpact(without side, condition, branch *parser.Schema) impact {
	if condition == nil {
		return impact{}
	}
	change := d.entryImpact(without, narrowed, []*parser.Schema{branch})
	if accepted(branch) == acceptedAll {
		change.effect &^= narrowed
	}
	return change
}

// anyInPlace reports whether test holds for a schema or for one it applies to the
// same value: those of allOf, anyOf, oneOf, if, then, else and dependentSchemas,
// and what a $ref names (see [refDoc.schemaAt]). A reference that cannot be followed
// counts as one for which it does.
func (r *refDoc) anyInPlace(schema *parser.Schema, test func(*parser.Schema) bool) bool {
	return r.anyUnseen(schema, test, make(map[*parser.Schema]bool))
}

func (r *refDoc) anyUnseen(schema *parser.Schema, test func(*parser.Schema) bool, seen map[*parser.Schema]bool) bool {
	if schema == nil || seen[schema] {
		return false
	}
	seen[schema] = true
	if schema.Ref != "" {
		target, ok := r.schemaAt(schema.Ref)
		if !ok || r.anyUnseen(target, test, seen) {
			return true
		}
		if !r.besideSchemaRef {
			return false // what stands beside the reference is ignored
		}
	}
	if schema.DynamicRef != "" || test(schema) {
		return true
	}
	found := false
	eachSubschema(schema, func(child *parser.Schema, under keyword) {
		switch under {
		case inAllOf, inAlternative, inOneOf, inIf:
			found = found || r.anyUnseen(child, test, seen)
		}
	})
	return found
}

// undefinedRefuses returns the impact of a change with effect e that breaks where
// a schema whose properties leave out a name refuses under it a value the given
// property schema accepts. What it asks of such a value is in its patternProperties
// and then, unless one of them matches, in additionalProperties or an
// unevaluatedProperties. An entry of patternProperties the defining schema holds
// too was asked of the value already, and what a new version changes in it is graded
// at the entry.
//
// The reverse of e breaks where the property schema refuses a value that was
// accepted there: see [Differ.undefinedTook].
func (d *Differ) undefinedRefuses(s side, schema *parser.Schema, name string, property, defining *parser.Schema, e effect) impact {
	matched := false
	for pattern, rule := range schema.PatternProperties {
		matches, known := plainPatternMatches(pattern, name)
		if known && !matches {
			continue
		}
		shared, isShared := defining.PatternProperties[pattern]
		if !d.covers(s, rule, property) && (!isShared || !coversAll(rule, shared)) {
			return impact{effect: e}
		}
		matched = matched || matches
	}
	if matched {
		return impact{}
	}
	return d.leftoverRefuses(d.leftover(s, properties, schema), s, property, e)
}

// undefinedTook returns the impact of a change with effect e that breaks where a
// schema whose properties leave out a name accepted under it a value the given
// property schema refuses. A patternProperties entry that may match the name says
// what was accepted, and otherwise [Differ.leftoverTook] does. A required entry for
// the name counts as a keyword written for it, in the schema or in one applied to the
// same value beside or around it, and so does a patternProperties entry there: see
// [Differ.namedBeside].
func (d *Differ) undefinedTook(property *parser.Schema, s side, schema *parser.Schema, name string, e effect) impact {
	takesAll := true
	for pattern, rule := range schema.PatternProperties {
		matches, known := plainPatternMatches(pattern, name)
		if known && !matches {
			continue
		}
		takes := d.covers(s.other(), property, rule)
		if matches && takes {
			return impact{}
		}
		takesAll = takesAll && takes
	}
	if !takesAll {
		return impact{effect: e}
	}
	rest := d.leftover(s, properties, schema)
	rest.unstated = rest.unstated && !d.namesProperty(s, schema, name, property) && !d.namedBeside(s, name, property)
	return d.leftoverTook(property, rest, s, func(other *parser.Schema, evaluates bool) bool {
		return mayNameProperty(other, name, evaluates)
	}, e)
}

// namedBeside reports whether a schema of one document that applies to the value at
// d.at, in place around or beside the one there, says that a property of the given
// name is part of what it describes: see [Differ.namesProperty]. Such a schema stands around
// or beside the one at d.at, or around or beside a use of the component d.at is at
// the root of: see [Differ.anyBeside].
func (d *Differ) namedBeside(s side, name string, property *parser.Schema) bool {
	if d.Mode != ModeBreaking {
		return false
	}
	return d.anyBesideNaming(s, &name, func(other *parser.Schema) bool { return d.namesProperty(s, other, name, property) })
}

// namesProperty reports whether the keywords of a schema of one document say that a
// property of the given name is part of what it describes, where its own properties do
// not define the name or define it otherwise than the given property schema of the other:
//
//   - required lists the name
//   - properties holds an entry for the name that is not known to accept only what
//     the property schema does
//   - patternProperties holds an entry that may match the name and is not known to
//     accept only what the property schema does
//   - dependentRequired holds the name, as a key or in a list
//   - dependentSchemas holds an entry for the name
//   - propertyNames holds the name in its enum, or as its const, in the schema written
//     there or in one that schema applies to the name (see [refDoc.anyInPlace])
func (d *Differ) namesProperty(s side, schema *parser.Schema, name string, property *parser.Schema) bool {
	if isPropertyRequired(name, schema.Required) {
		return true
	}
	if entry, defined := schema.Properties[name]; defined && !d.covers(s.other(), property, entry) {
		return true
	}
	for pattern, rule := range schema.PatternProperties {
		if matches, known := plainPatternMatches(pattern, name); (matches || !known) && !d.covers(s.other(), property, rule) {
			return true
		}
	}
	for key, names := range schema.DependentRequired {
		if key == name || slices.Contains(names, name) {
			return true
		}
	}
	if _, depends := schema.DependentSchemas[name]; depends {
		return true
	}
	return d.refsOf(s).anyInPlace(schema.PropertyNames, func(names *parser.Schema) bool {
		return containsValue(names.Enum, name) || names.Const != nil && equalutil.JSONEqual(names.Const, name)
	})
}

// namesAProperty reports whether a schema holds any of the keywords [Differ.namesProperty]
// and [Differ.namesPosition] read, whatever the name or the position.
func namesAProperty(schema *parser.Schema) bool {
	_, tuple := schemautil.SchemaTuple(schema.Items)
	return len(schema.Required)+len(schema.Properties)+len(schema.PatternProperties)+len(schema.DependentRequired)+len(schema.DependentSchemas)+len(schema.PrefixItems) > 0 ||
		schema.PropertyNames != nil || tuple
}

// positionNamedBeside is [Differ.namedBeside] for an element: it reports whether a
// schema applied to the array at d.at defines the given position otherwise than the
// given element schema.
func (d *Differ) positionNamedBeside(s side, position int, element *parser.Schema) bool {
	if d.Mode != ModeBreaking {
		return false
	}
	return d.anyBeside(s, func(other *parser.Schema) bool { return d.namesPosition(s, other, position, element) })
}

// namesPositions reports whether a schema of one document, or one applied with it to every array
// it is asked of, defines a position, in prefixItems or in an OAS 2.0 tuple: what the schema
// itself always applies, and what the outermost schema at d.at does. A schema that applies to
// some of those arrays only does not count: another entry of an anyOf, one beside another use
// of the component, one behind a reference that is not followed.
func (d *Differ) namesPositions(s side, schema *parser.Schema) bool {
	found := false
	for _, from := range [...]*parser.Schema{schema, d.at.whole[s]} {
		if found || from == nil {
			continue
		}
		d.refsOf(s).eachApplied(from, func(part *parser.Schema, always bool) bool {
			tuple, _ := schemautil.SchemaTuple(part.Items)
			found = always && len(tuple)+len(part.PrefixItems) > 0
			return !found
		})
	}
	return found
}

// namesPosition reports whether prefixItems, or an OAS 2.0 tuple, of a schema of one
// document holds the given position with a schema that is not known to accept only what
// the given element schema of the other does.
func (d *Differ) namesPosition(s side, schema *parser.Schema, position int, element *parser.Schema) bool {
	tuple, _ := schemautil.SchemaTuple(schema.Items)
	for _, positions := range [...][]*parser.Schema{schema.PrefixItems, tuple} {
		if position < len(positions) && !d.covers(s.other(), element, positions[position]) {
			return true
		}
	}
	return false
}

// anyBeside reports whether test holds for a schema of one document that applies to
// the value at d.at:
//
//   - the outermost schema there and what it applies in place, where a reference that
//     cannot be followed counts as one for which test holds
//   - for the value a component schema applies to, the same for each use of the
//     component, and of each component the use is in turn the root of
//   - the uses, as an instance, of a schema whose values can be of this component by
//     a discriminator, and those of another name for that schema
//   - the use of any place inside the component by a reference, since which place it
//     leads to is not worked out
//   - a schema with a reference that is not followed, which may lead here, though not
//     what that reference names
func (d *Differ) anyBeside(s side, test func(*parser.Schema) bool) bool {
	return d.anyBesideNaming(s, nil, test)
}

// anyBesideNaming is [Differ.anyBeside] for a test that holds only for a schema
// [Differ.namesProperty] may hold for with the given name, where one is given.
func (d *Differ) anyBesideNaming(s side, name *string, test func(*parser.Schema) bool) bool {
	doc := d.refsOf(s)
	seen := make(map[*parser.Schema]bool)
	if whole := d.at.whole[s]; whole != nil && appliesOthers(whole) && doc.anyUnseen(whole, test, seen) {
		return true
	}
	beside := &d.documentUses()[s].beside
	if len(beside.loose) > 0 {
		written := make(map[*parser.Schema]bool)
		for whole := range beside.loose {
			if doc.anyWritten(whole, test, written) {
				return true
			}
		}
	}
	return d.anyBesideUses(s, name, test, false)
}

// usesNameProperties reports whether a schema of one document that applies with a use
// of the component d.at is in names a property or a position in a way
// [Differ.namedBeside] reads, whatever the name. The component itself and what only
// it leads to are left out: they are the same for every place the component stands.
func (d *Differ) usesNameProperties(s side) bool {
	if d.at.component.kind != schemaComponent {
		return false
	}
	return d.anyBesideUses(s, nil, namesAProperty, true)
}

// anyBesideUses is [Differ.anyBeside] for the schemas applied with a use of the
// component d.at is in. withoutOwn leaves out the component itself and what only it
// leads to, and name is as in [Differ.anyBesideNaming].
func (d *Differ) anyBesideUses(s side, name *string, test func(*parser.Schema) bool, withoutOwn bool) bool {
	if d.at.component.kind != schemaComponent {
		return false
	}
	beside := &d.documentUses()[s].beside
	key := usesRead{d.at.component.name, d.at.rooted, withoutOwn}
	read, ok := beside.read[key]
	if !ok {
		read = d.readBesideUses(s, withoutOwn)
		if beside.read == nil {
			beside.read = make(map[usesRead]*usesSchemas)
		}
		beside.read[key] = read
	}
	if read.any {
		return true
	}
	if name == nil {
		return slices.ContainsFunc(read.schemas, test)
	}
	return slices.ContainsFunc(read.naming(*name), test) || slices.ContainsFunc(read.anyName, test)
}

// naming returns the schemas that write the given property name in a keyword
// [Differ.namesProperty] reads. Those of anyName may name it by a pattern too.
func (u *usesSchemas) naming(name string) []*parser.Schema {
	if u.named == nil {
		u.named = make(map[string][]*parser.Schema)
		for _, schema := range u.schemas {
			if len(schema.PatternProperties) > 0 || schema.PropertyNames != nil {
				u.anyName = append(u.anyName, schema)
			}
			eachNameWritten(schema, func(written string) {
				if held := u.named[written]; len(held) == 0 || held[len(held)-1] != schema {
					u.named[written] = append(held, schema)
				}
			})
		}
	}
	return u.named[name]
}

// eachNameWritten calls yield with each property name a schema writes in required,
// properties, dependentRequired or dependentSchemas.
func eachNameWritten(schema *parser.Schema, yield func(string)) {
	for _, name := range schema.Required {
		yield(name)
	}
	for name := range schema.Properties {
		yield(name)
	}
	for name, names := range schema.DependentRequired {
		yield(name)
		for _, other := range names {
			yield(other)
		}
	}
	for name := range schema.DependentSchemas {
		yield(name)
	}
}

// readBesideUses collects the schemas [Differ.anyBesideUses] asks about, once for a
// component: a comparison asks for each property that one side alone defines.
func (d *Differ) readBesideUses(s side, withoutOwn bool) *usesSchemas {
	doc, beside := d.refsOf(s), &d.documentUses()[s].beside
	read := &usesSchemas{}
	seen := make(map[*parser.Schema]bool)
	if root := doc.schemas[d.at.component.name]; withoutOwn && root != nil {
		seen[root] = true
	}
	collect := func(schema *parser.Schema) bool {
		read.schemas = append(read.schemas, schema)
		return false
	}

	// todo holds the components whose uses are still to be read, and whether only
	// those as an instance are.
	type use struct {
		key          componentKey
		instanceOnly bool
	}
	todo := []use{{componentKey{insideSchema, d.at.component.name}, false}}
	if d.at.rooted {
		todo = append(todo, use{d.at.component, false})
	}
	done := make(map[use]bool)
	for len(todo) > 0 {
		next := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if done[next] || done[use{next.key, false}] {
			continue
		}
		done[next] = true
		for at := range beside.places[next.key] {
			if next.instanceOnly && !at.instance {
				continue
			}
			if doc.anyUnseen(at.whole, collect, seen) {
				read.any = true
				return read
			}
			if name, ok := doc.rootName(at.whole); ok {
				todo = append(todo, use{componentKey{schemaComponent, name}, false})
			}
		}
		for holder := range beside.heldBy[next.key] {
			todo = append(todo, use{componentKey{schemaComponent, holder}, true})
		}
	}
	return read
}

// anyWritten is [refDoc.anyUnseen] without the references that cannot be followed:
// it reports only what the schemas at hand write.
func (r *refDoc) anyWritten(schema *parser.Schema, test func(*parser.Schema) bool, seen map[*parser.Schema]bool) bool {
	if schema == nil || seen[schema] {
		return false
	}
	seen[schema] = true
	if test(schema) {
		return true
	}
	if schema.Ref != "" {
		if target, ok := r.schemaAt(schema.Ref); ok && r.anyWritten(target, test, seen) {
			return true
		}
	}
	found := false
	eachSubschema(schema, func(child *parser.Schema, under keyword) {
		switch under {
		case inAllOf, inAlternative, inOneOf, inIf:
			found = found || r.anyWritten(child, test, seen)
		}
	})
	return found
}

// mayNameProperty reports whether the keywords of one schema say something about a
// property of the given name. evaluates says to leave out unevaluatedProperties.
func mayNameProperty(schema *parser.Schema, name string, evaluates bool) bool {
	if schema.AdditionalProperties != nil || !evaluates && schema.UnevaluatedProperties != nil {
		return true
	}
	if _, defined := schema.Properties[name]; defined {
		return true
	}
	for pattern := range schema.PatternProperties {
		if matches, known := plainPatternMatches(pattern, name); matches || !known {
			return true
		}
	}
	return false
}

// plainPatternMatches reports whether a pattern of letters, digits, "_" and "-",
// anchored by "^" or "$" or not, matches a name. known is false for any other
// pattern: it is an ECMA-262 one, which Go's regexp can read differently.
func plainPatternMatches(pattern, name string) (matches, known bool) {
	text, atStart := strings.CutPrefix(pattern, "^")
	text, atEnd := strings.CutSuffix(text, "$")
	for _, r := range text {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '_' && r != '-' {
			return false, false
		}
	}
	switch {
	case atStart && atEnd:
		return name == text, true
	case atStart:
		return strings.HasPrefix(name, text), true
	case atEnd:
		return strings.HasSuffix(name, text), true
	}
	return strings.Contains(name, text), true
}

// elementsAfter returns a function for what one document asks of the elements after
// the tuple of a schema at d.at. Only a changed length has to know. OAS 2.0 writes in items
// what prefixItems is from OAS 3.1, so a schema without prefixItems can ask something of the
// positions of the other's there.
func (d *Differ) elementsAfter(s side, schema *parser.Schema) func() leftover {
	return func() leftover {
		rest := d.leftover(s, items, schema)
		if len(schema.PrefixItems) == 0 {
			rest.tuple, _ = schemautil.SchemaTuple(schema.Items)
		}
		return rest
	}
}

// tupleRewritten reports whether one of two schemas defines the positions of an array in an
// OAS 2.0 tuple, and the other in prefixItems, where items is what additionalItems is
// beside a tuple.
func tupleRewritten(a, b *parser.Schema) bool {
	_, isTuple := schemautil.SchemaTuple(a.Items)
	_, otherIsTuple := schemautil.SchemaTuple(b.Items)
	if otherIsTuple {
		a, b = b, a
	}
	return isTuple != otherIsTuple && len(a.PrefixItems) == 0 && len(b.PrefixItems) > 0
}

// tupleRewrittenSeverity grades the items of two such schemas. The positions that
// prefixItems holds are graded there, so what is left is the positions of a longer tuple
// and the elements after both.
func (d *Differ) tupleRewrittenSeverity(source, target *parser.Schema) Severity {
	before, after := d.elementsAfter(inSource, source)(), d.elementsAfter(inTarget, target)()
	severity := d.gradeImpact(d.afterTuple(before, after), SeverityWarning)
	if held := len(source.PrefixItems); held < len(after.tuple) {
		severity = graver(severity, d.elementAdded(before, held, after.tuple[held:]...))
	}
	if held := len(target.PrefixItems); held < len(before.tuple) {
		severity = graver(severity, d.elementRemoved(after, held, before.tuple[held:]...))
	}
	return severity
}

// afterTuple returns the impact of a change in what is asked of the elements after the
// positions of an array.
func (d *Differ) afterTuple(before, after leftover) impact {
	if before.rule == nil && after.rule == nil {
		return impact{}
	}
	mayName := mayNameElementAt(math.MaxInt)
	change := d.leftoverRefuses(before, inSource, after.rule, widened).with(d.leftoverRefuses(after, inTarget, before.rule, narrowed))
	if !d.takesLeftover(after.rule, before, inSource, mayName) {
		change.effect |= narrowed
	}
	if !d.takesLeftover(before.rule, after, inTarget, mayName) {
		change.effect |= widened
	}
	return change
}

func tupleLengths(schema *parser.Schema) (prefix, tuple int) {
	positions, _ := schemautil.SchemaTuple(schema.Items)
	return len(schema.PrefixItems), len(positions)
}

// mayNameElementAt returns a function that reports whether the keywords of one schema
// say something about the element at a position. evaluates says to leave out
// unevaluatedItems.
func mayNameElementAt(position int) func(schema *parser.Schema, evaluates bool) bool {
	return func(schema *parser.Schema, evaluates bool) bool {
		if schema.Contains != nil || !evaluates && schema.UnevaluatedItems != nil || ownRest(schema, items) != nil {
			return true
		}
		return max(tupleLengths(schema)) > position
	}
}

func nothingAsked() leftover { return leftover{} }

// elementRemoved grades the removal of tuple positions, the first of them the given
// one, given what the target asks of the elements that stood there.
func (d *Differ) elementRemoved(rest leftover, first int, elements ...*parser.Schema) Severity {
	return d.elementSeverity(narrowed, SeverityWarning, rest, inTarget, first, elements)
}

// elementAdded grades the addition of tuple positions, the first of them the given
// one, given what the source asked of the elements that stand there. From OAS 3.1 a
// request can be refused for an element the target calls readOnly, unless the source
// called it that already.
func (d *Differ) elementAdded(rest leftover, first int, elements ...*parser.Schema) Severity {
	severity := d.elementSeverity(widened, SeverityInfo, rest, inSource, first, elements)
	if d.targetRefs.readOnlyUnsent {
		return severity
	}
	hidden := d.at.hidden
	defer func() { d.at.hidden = hidden }()
	d.at.hidden |= everyWay &^ readOnlyBreaks
	for i, element := range elements {
		if d.targetRefs.annotated(element, saysReadOnly) == yes && !d.leftoverReadOnly(rest.at(first+i), mayNameElementAt(first+i)) {
			severity = graver(severity, d.elementSeverity(widened, SeverityInfo, rest, inSource, first+i, []*parser.Schema{parser.NewBoolSchema(false)}))
		}
	}
	return severity
}

// elementSeverity grades a change with the given effect where the document without
// the elements refuses a value they accept, and with the opposite one where it
// accepts a value they refuse, by a keyword it writes for the elements after its
// tuple (see [Differ.leftoverTook]).
func (d *Differ) elementSeverity(change effect, harmless Severity, rest leftover, without side, first int, elements []*parser.Schema) Severity {
	severity := harmless
	for i, element := range elements {
		rest := rest.at(first + i)
		rest.unstated = rest.unstated && !d.positionNamedBeside(without, first+i, element)
		what := d.leftoverRefuses(rest, without, element, change).with(d.leftoverTook(element, rest, without, mayNameElementAt(first+i), change.opposite()))
		severity = graver(severity, d.gradeImpact(what, harmless))
	}
	return severity
}

// additionalSeverity grades a change to additionalProperties, additionalItems,
// unevaluatedProperties or unevaluatedItems. One that only refuses more is
// SeverityInfo where it is harmless.
func (d *Differ) additionalSeverity(change impact, harmless Severity) Severity {
	if change.effect == narrowed {
		harmless = SeverityInfo
	}
	return d.gradeImpact(change, harmless)
}
