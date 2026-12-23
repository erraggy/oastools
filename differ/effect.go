package differ

import (
	"math/big"
	"slices"
	"strconv"
	"strings"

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

// additionalEffect returns the effect of replacing one value of items,
// additionalItems or additionalProperties by another. Where the keyword is absent
// the unevaluated one beside it governs what it would have, so adding the keyword
// can let through what that refused, and removing it the reverse.
func additionalEffect(before, after, unevaluatedBefore, unevaluatedAfter any) effect {
	change := acceptedEffect(before, after)
	if before == nil && !coversAll(unevaluatedBefore, after) {
		change |= widened
	}
	if after == nil && !coversAll(unevaluatedAfter, before) {
		change |= narrowed
	}
	return change
}

// undefinedPropertyTakes reports that a schema whose properties leave out a name
// is known to accept under it every value the given property schema accepts. What
// it asks of such a value is in its patternProperties and then, unless one of them
// matches, in additionalProperties or unevaluatedProperties. An entry of
// patternProperties the defining schema holds too was asked of the value already.
func undefinedPropertyTakes(schema *parser.Schema, name string, property *parser.Schema, defining *parser.Schema) bool {
	matched := false
	for pattern, rule := range schema.PatternProperties {
		matches, known := plainPatternMatches(pattern, name)
		if known && !matches {
			continue
		}
		shared, isShared := defining.PatternProperties[pattern]
		if !coversAll(rule, property) && (!isShared || !coversAll(rule, shared)) {
			return false
		}
		matched = matched || matches
	}
	rest := schema.AdditionalProperties
	if rest == nil {
		rest = schema.UnevaluatedProperties
	}
	return matched || coversAll(rest, property)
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

// restOfItems returns what a schema asks of the elements after its prefixItems, or
// after the last one of an OAS 2.0 tuple.
func restOfItems(schema *parser.Schema) any {
	_, isTuple := schema.Items.([]*parser.Schema)
	switch {
	case schema.Items != nil && !isTuple:
		return schema.Items
	case isTuple && schema.AdditionalItems != nil:
		return schema.AdditionalItems
	}
	return schema.UnevaluatedItems
}

// elementRemoved grades the removal of tuple positions, given what the target asks
// of the elements that stood there.
func (d *Differ) elementRemoved(rest any, elements ...*parser.Schema) Severity {
	return d.elementSeverity(narrowed, SeverityWarning, rest, elements)
}

// elementAdded grades the addition of tuple positions, given what the source asked
// of the elements that stand there.
func (d *Differ) elementAdded(rest any, elements ...*parser.Schema) Severity {
	return d.elementSeverity(widened, SeverityInfo, rest, elements)
}

func (d *Differ) elementSeverity(change effect, harmless Severity, rest any, elements []*parser.Schema) Severity {
	if slices.ContainsFunc(elements, func(element *parser.Schema) bool { return !coversAll(rest, element) }) {
		return d.grade(change, SeverityError, harmless)
	}
	return harmless
}

// additionalSeverity grades a change to additionalProperties, additionalItems,
// unevaluatedProperties or unevaluatedItems. One that only refuses more is
// SeverityInfo where it is harmless.
func (d *Differ) additionalSeverity(change effect, harmless Severity) Severity {
	if change == narrowed {
		harmless = SeverityInfo
	}
	return d.grade(change, SeverityError, harmless)
}
