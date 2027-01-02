package converter

import (
	"fmt"
	"slices"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/parser"
)

// reportOptionalDiscriminators reports each discriminator, in schema and
// everything nested in it, that a conversion to OAS 3.2 or later leaves invalid.
// 3.2 asks for a defaultMapping where the discriminating property is optional,
// and no earlier version has that field. Which schema is the default is for the
// author to say, so the discriminator is left as written. One under a keyword that
// a later pass drops is not in the output, and is not reported.
// https://spec.openapis.org/oas/v3.2.0.html#discriminator-default-mapping
func (c *Converter) reportOptionalDiscriminators(schema *parser.Schema, held schemaSurvey, result *ConversionResult, path docpath.Route) {
	if !held.optionalDiscriminator {
		return
	}
	dropped := map[*parser.Schema]bool{}
	reported := func(s *parser.Schema) bool {
		if dropped[s] {
			return false // and so is all that it holds, marked with it
		}
		for _, sub := range droppedForOAS32(s) {
			walkSchemas(sub, func(held *parser.Schema) { dropped[held] = true })
		}
		return lacksDefaultMapping(s)
	}
	walkSchemasHolding(schema, path, reported, func(s *parser.Schema, at docpath.Route) {
		c.addIssueWithContext(result, at.Field("discriminator"),
			fmt.Sprintf("discriminator has no 'defaultMapping', which OAS 3.2 requires because its property '%s' is optional", quoted(s.Discriminator.PropertyName)),
			fmt.Sprintf("The discriminator is preserved in the output, which is not a valid OAS %s document; "+
				"add a 'defaultMapping', or list the property in 'required'", result.TargetVersion))
	})
}

// lacksDefaultMapping reports whether s has a discriminator without the
// defaultMapping that OAS 3.2 asks for. Only a property that s itself declares
// and leaves out of required is known to be optional. The same conditions as
// validator.validateDiscriminatorDefaultMapping.
func lacksDefaultMapping(s *parser.Schema) bool {
	return declaresDiscriminatingProperty(s) && !slices.Contains(s.Required, s.Discriminator.PropertyName)
}

// mayLackDefaultMapping is lacksDefaultMapping for a schema not converted yet. A
// required beside a $ref may be dropped and the rest of the schema kept.
func mayLackDefaultMapping(s *parser.Schema) bool {
	return s.Ref != "" && declaresDiscriminatingProperty(s) || lacksDefaultMapping(s)
}

// declaresDiscriminatingProperty reports whether s declares the property that its
// discriminator, one without a defaultMapping, names.
func declaresDiscriminatingProperty(s *parser.Schema) bool {
	d := s.Discriminator
	if d == nil || d.PropertyName == "" || d.DefaultMapping != "" {
		return false
	}
	_, declared := s.Properties[d.PropertyName]
	return declared
}

// droppedForOAS32 returns the schemas that s itself holds and a conversion to OAS
// 3.2 leaves out: those of a prefixItems that the tuple in items replaces, and of an
// additionalItems with no such tuple beside it (tupleToPrefixItems), and those of an
// array where a schema or a boolean belongs (dropOwnArrayValues).
func droppedForOAS32(s *parser.Schema) []*parser.Schema {
	var dropped []*parser.Schema
	if _, tuple := s.Items.([]*parser.Schema); tuple {
		dropped = append(dropped, s.PrefixItems...)
	} else if rest, ok := s.AdditionalItems.(*parser.Schema); ok {
		dropped = append(dropped, rest)
	}
	for _, value := range []any{s.AdditionalItems, s.AdditionalProperties, s.UnevaluatedItems, s.UnevaluatedProperties} {
		if list, ok := value.([]*parser.Schema); ok {
			dropped = append(dropped, list...)
		}
	}
	return dropped
}
