// schema_oas3_to_oas3.go runs the per-schema passes a conversion between two
// OAS 3.x versions needs.

package converter

import (
	"fmt"
	"slices"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/equalutil"
	"github.com/erraggy/oastools/parser"
)

// applyOAS3SchemaPasses converts a schema in place for a target OAS 3.x version.
// The caller owns the deep copy. The nullable rewrite also keys on the source
// version in result; every other pass keys on the target alone.
func (c *Converter) applyOAS3SchemaPasses(schema *parser.Schema, targetVersion parser.OASVersion, result *ConversionResult, path docpath.Route) {
	if schema == nil {
		return
	}

	held := surveySchemas(schema, result, func(s *parser.Schema) { dropOwnArrayValues(c, s, result, path) })

	if c.isOAS31OrLater(targetVersion) {
		// Only a 3.0 source gives nullable a meaning: later versions have no
		// such keyword. Before the tuple rewrite, so paths name what was written.
		if c.isOAS30(result.SourceOASVersion) {
			c.dropIgnoredRefSiblings(schema, held, result, path, c.refSiblingsApplyAtTarget(held, result))
		}
		c.reportOptionalDiscriminators(schema, held, result, path)
		if c.isOAS30(result.SourceOASVersion) {
			c.rewriteNullable(schema, result, path)
		}
		fixSchemaExclusiveMinMaxForOAS31(c, schema, result, path)
		tupleToPrefixItems(c, schema, result, path)
	} else {
		// Before the tuple rewrite, so paths name what was written.
		types := c.typesForOAS30(schema, held, result, path)
		var consts []placedSchema
		if held.constForOAS30 {
			consts = schemasHolding(schema, path, func(s *parser.Schema) bool { return s.Const != nil })
		}
		holders := findUnevaluatedItems(schema, held, path)
		c.wrapRefsBesideKeywords(schema, held, result, path)
		// After the wrap, since OAS 3.0 ignores the pair beside a $ref left there,
		// and before the types, which move a schema.
		c.reportReadOnlyAndWriteOnly(readAndWriteOnlySchemas(schema, held, path), result)
		c.spellTypesForOAS30(types, held, holders, result)
		// After the types, which read the const.
		c.constsToEnums(consts, held, result)
		c.fixSchemaExclusiveMinMaxForOAS30(schema, result, path)
		prefixItemsForOAS30(c, schema, holders, result, path)
	}
}

// constsToEnums writes the const of each schema of found as an enum of that one
// value, since OAS 3.0 has no const. An enum beside it that allows the value is
// replaced, as inlineEnum replaces it. One that does not is kept, with the value
// under allOf, so that the schema still accepts nothing.
func (c *Converter) constsToEnums(found []placedSchema, held schemaSurvey, result *ConversionResult) {
	c.eachBackward(found, result, func(p placedSchema) {
		s, value := p.schema, p.schema.Const
		s.Const = nil
		if dialect := c.dialectOf(s, held); draftOf(dialect) == draft04 {
			c.addInfoWithContext(result, p.at, "'const' dropped, where it had no effect",
				fmt.Sprintf("The dialect '%s' has no 'const', and neither has OAS %s. Write it as an 'enum' of one value if it is meant to apply", dialect, result.TargetVersion))
			return
		}
		allows := func(member any) bool { return equalutil.JSONEqual(member, value) }
		if s.Enum != nil && !slices.ContainsFunc(s.Enum, allows) {
			s.AllOf = append(s.AllOf, &parser.Schema{Enum: []any{value}})
			c.addInfoWithContext(result, p.at,
				"'const' replaced by an 'allOf' member with an 'enum' of its value, beside an 'enum' that does not allow it",
				"No value satisfies both, in the source or in the output")
			return
		}
		s.Enum = []any{value}
	})
}

// prefixItemsForOAS30 rewrites a 2020-12 tuple into what OAS 3.0 can spell.
// prefixItemsToTuple produces the draft 4 array form, which is not legal OAS 3.0
// either, and tupleForOAS30 then collapses or drops it.
func prefixItemsForOAS30(c *Converter, schema *parser.Schema, holders unevaluatedHolders, result *ConversionResult, path docpath.Route) {
	prefixItemsToTuple(c, schema, result, path, oas30Spelling)
	// Diagnostics name prefixItems, not the draft 4 form produced above.
	tupleForOAS30(c, schema, holders, result, path, prefixItemsTuple)
}

// fixSchemaExclusiveMinMaxForOAS30 rewrites 2020-12's numeric exclusive bounds
// into the draft 4 pair: a boolean flag qualifying maximum or minimum. The
// counterpart of fixSchemaExclusiveMinMaxForOAS31.
//
// Where both bounds are present only the binding one survives, which is lossless:
// `x <= M and x < E` is `x < E` when E <= M and `x <= M` otherwise.
func (c *Converter) fixSchemaExclusiveMinMaxForOAS30(schema *parser.Schema, result *ConversionResult, path docpath.Route) {
	walkSchemas(schema, func(s *parser.Schema) {
		if e, ok, exact := numericBound(s.ExclusiveMaximum); ok {
			source := s.ExclusiveMaximum
			if s.Maximum != nil && *s.Maximum < e {
				s.ExclusiveMaximum = nil
			} else {
				bound := e
				s.Maximum = &bound
				s.ExclusiveMaximum = true
				c.reportInexactBound(exact, fieldExclusiveMaximum, source, e, result, path)
			}
		}
		if e, ok, exact := numericBound(s.ExclusiveMinimum); ok {
			source := s.ExclusiveMinimum
			if s.Minimum != nil && *s.Minimum > e {
				s.ExclusiveMinimum = nil
			} else {
				bound := e
				s.Minimum = &bound
				s.ExclusiveMinimum = true
				c.reportInexactBound(exact, fieldExclusiveMinimum, source, e, result, path)
			}
		}
	})
}

// reportInexactBound notes a bound that the float64 the OAS 2.0 and 3.0 models
// use cannot hold. The converted document states a different boundary from the
// source, so it is a change in meaning rather than a rounding detail.
func (c *Converter) reportInexactBound(exact bool, field string, source any, converted float64, result *ConversionResult, path docpath.Route) {
	if exact {
		return
	}
	c.addIssueWithContext(result, path,
		fmt.Sprintf("Bound '%s' is %v, which the target's number model cannot hold exactly; recorded as %.0f", field, source, converted),
		"OAS 2.0 and OAS 3.0 state a numeric bound as a JSON number, which is read as a float64 here, and integers above 2^53 are not all representable. Use a bound the target can hold exactly, or keep the document at OAS 3.1 or later")
}

// numericBound reports the value of a 2020-12 exclusive bound, and whether the
// float64 that the OAS 2.0 and 3.0 models use holds it exactly. A bool is draft
// 4's spelling and is not a numeric bound.
//
// Exactness is not a formality above 2^53: float64(math.MaxUint64) is one
// greater than math.MaxUint64, so a bound converted without a word would reject
// a value the source accepted.
func numericBound(v any) (value float64, ok, exact bool) {
	switch n := v.(type) {
	case float64:
		return n, true, true
	case float32:
		return float64(n), true, true
	case int:
		return float64(n), true, exactInt64(int64(n))
	case int64:
		return float64(n), true, exactInt64(n)
	case uint:
		return float64(n), true, exactUint64(uint64(n))
	case uint64:
		// The YAML path yields this for a bound above math.MaxInt64.
		return float64(n), true, exactUint64(n)
	default:
		return 0, false, false
	}
}

// exactUint64 reports whether float64 holds n exactly. The magnitude guard
// matters because converting a float64 at or above 2^64 back to uint64 is not
// defined, and math.MaxUint64 rounds to exactly 2^64.
func exactUint64(n uint64) bool {
	f := float64(n)
	if f >= twoTo64 {
		return false
	}
	return uint64(f) == n
}

func exactInt64(n int64) bool {
	f := float64(n)
	if f >= twoTo63 || f < -twoTo63 {
		return false
	}
	return int64(f) == n
}

const (
	twoTo63 = float64(1 << 63)
	twoTo64 = twoTo63 * 2
)
