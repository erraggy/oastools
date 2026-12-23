package differ

import (
	"math/big"
	"slices"
	"strconv"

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

// isClosed reports whether a schema refuses every property it does not define.
func isClosed(schema *parser.Schema) bool {
	return len(schema.PatternProperties) == 0 && schema.AdditionalProperties != nil &&
		accepted(schema.AdditionalProperties) == acceptedNone
}
