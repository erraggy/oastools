package differ

import (
	"math/big"
	"slices"
	"strconv"
	"strings"

	"github.com/erraggy/oastools/internal/pathutil"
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

// limitEffect returns the effect of a limit moving. An upper limit accepts less
// when it is lowered, and a lower one when it is raised.
func limitEffect[T int | float64](before, after T, upper bool) effect {
	if (after < before) == upper {
		return narrowed
	}
	return widened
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
	return narrowed | widened
}

// typeEffect returns the effect of a changed `type`. No type allows every one,
// and "number" allows an integer. Two spellings of one set of types, which are
// reported as a change (#697), are graded as one that goes both ways.
func typeEffect(before, after any) effect {
	was, wasNamed := schemautil.TypeNames(before)
	is, isNamed := schemautil.TypeNames(after)
	if !wasNamed && before != nil || !isNamed && after != nil {
		return narrowed | widened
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
	return narrowed | widened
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
		return narrowed | widened
	}
	return 0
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
	// Equals reads an empty enum, which allows nothing, as none written. Only one
	// written directly in either schema is told apart here.
	rules, otherRules := withoutAnnotations(a), withoutAnnotations(b)
	return (a.Enum == nil) == (b.Enum == nil) && rules.Equals(&otherRules)
}

// leftover is what a document asks of the properties or elements that nothing
// names. rule is nil where that is nothing.
type leftover struct {
	rule any
	// closed holds the ways in which a keyword governs them that is known only to
	// refuse something.
	closed direction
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
	return d.unevaluated(s, kind)
}

// unevaluated returns what an unevaluatedProperties or unevaluatedItems of one
// document, on the schema at d.at or around it, asks of what is left over there.
func (d *Differ) unevaluated(s side, kind leftoverKind) leftover {
	if by := d.at.scopes[s][kind].by; by != nil {
		return leftover{rule: unevaluated(by, kind)}
	}
	return leftover{closed: d.closedWays(s, kind)}
}

// refuses returns the impact of a change with effect e where these leftovers are
// to take every value the given schema accepts. Whatever is not known to is taken
// to refuse some.
func (l leftover) refuses(value any, e effect) impact {
	if !coversAll(l.rule, value) {
		return impact{effect: e}
	}
	if accepted(value) == acceptedNone {
		return impact{}
	}
	return impact{closed: l.closed, inClosed: e}
}

// takeover returns the impact of replacing one value of a keyword that governs
// what is left over by another. Where it is absent an unevaluated one does, so
// adding the keyword can let through what that refused, and removing it the
// reverse.
func (d *Differ) takeover(kind leftoverKind, before, after any) impact {
	var change impact
	switch {
	case before == nil:
		change = d.unevaluated(inSource, kind).refuses(after, widened)
	case after == nil:
		change = d.unevaluated(inTarget, kind).refuses(before, narrowed)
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

func (d *Differ) entryImpact(without side, change effect, entries []*parser.Schema) impact {
	out := impact{effect: change}
	if d.Mode != ModeBreaking {
		return out
	}
	doc := &d.targetRefs
	if without == inTarget {
		doc = &d.sourceRefs
	}
	for kind := range leftoverKinds {
		if !slices.ContainsFunc(entries, func(entry *parser.Schema) bool { return doc.names(entry, kind) }) {
			continue
		}
		rest := d.unevaluated(without, kind)
		if rest.rule != nil {
			out.effect = narrowed | widened
		}
		out.closed |= rest.closed
		out.inClosed = narrowed | widened
	}
	return out
}

// names reports whether a schema may say something about a property, or an
// element, by its name or place, so that an unevaluated keyword around the schema
// does not apply to it.
func (r *refDoc) names(schema *parser.Schema, kind leftoverKind) bool {
	return r.anyInPlace(schema, func(s *parser.Schema) bool {
		if ownRest(s, kind) != nil || unevaluated(s, kind) != nil {
			return true
		}
		if kind == items {
			return s.Items != nil || len(s.PrefixItems) > 0 || s.Contains != nil
		}
		return len(s.Properties) > 0 || len(s.PatternProperties) > 0
	})
}

// anyInPlace reports whether test holds for a schema or for one it applies to the
// same value: those of allOf, anyOf, oneOf, if, then, else and dependentSchemas,
// and what a $ref names. A reference that cannot be followed counts as one for
// which it does.
func (r *refDoc) anyInPlace(schema *parser.Schema, test func(*parser.Schema) bool) bool {
	return r.anyUnseen(schema, test, make(map[*parser.Schema]bool))
}

func (r *refDoc) anyUnseen(schema *parser.Schema, test func(*parser.Schema) bool, seen map[*parser.Schema]bool) bool {
	if schema == nil || seen[schema] {
		return false
	}
	seen[schema] = true
	if schema.DynamicRef != "" || test(schema) {
		return true
	}
	if schema.Ref != "" {
		_, target, ok := pathutil.LookupComponent(r.schemas, schema.Ref, r.schemaPrefix)
		if !ok || r.anyUnseen(target, test, seen) {
			return true
		}
	}
	found := false
	eachSubschema(schema, func(child *parser.Schema, under keyword) {
		if under == inAllOf || under == inAlternative || under == inIf {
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
// too was asked of the value already.
func (d *Differ) undefinedRefuses(s side, schema *parser.Schema, name string, property, defining *parser.Schema, e effect) impact {
	matched := false
	for pattern, rule := range schema.PatternProperties {
		matches, known := plainPatternMatches(pattern, name)
		if known && !matches {
			continue
		}
		shared, isShared := defining.PatternProperties[pattern]
		if !coversAll(rule, property) && (!isShared || !coversAll(rule, shared)) {
			return impact{effect: e}
		}
		matched = matched || matches
	}
	if matched {
		return impact{}
	}
	return d.leftover(s, properties, schema).refuses(property, e)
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
// the tuple of a schema at d.at. Only a changed length has to know.
func (d *Differ) elementsAfter(s side, schema *parser.Schema) func() leftover {
	return func() leftover { return d.leftover(s, items, schema) }
}

func nothingAsked() leftover { return leftover{} }

// elementRemoved grades the removal of tuple positions, given what the target asks
// of the elements that stood there.
func (d *Differ) elementRemoved(rest leftover, elements ...*parser.Schema) Severity {
	return d.elementSeverity(narrowed, SeverityWarning, rest, elements)
}

// elementAdded grades the addition of tuple positions, given what the source asked
// of the elements that stand there.
func (d *Differ) elementAdded(rest leftover, elements ...*parser.Schema) Severity {
	return d.elementSeverity(widened, SeverityInfo, rest, elements)
}

func (d *Differ) elementSeverity(change effect, harmless Severity, rest leftover, elements []*parser.Schema) Severity {
	severity := harmless
	for _, element := range elements {
		severity = graver(severity, d.gradeImpact(rest.refuses(element, change), harmless))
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
