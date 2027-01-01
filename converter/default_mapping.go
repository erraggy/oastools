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
// author to say, so the discriminator is left as written.
// https://spec.openapis.org/oas/v3.2.0.html#discriminator-default-mapping
func (c *Converter) reportOptionalDiscriminators(schema *parser.Schema, held schemaSurvey, result *ConversionResult, path docpath.Route) {
	if !held.optionalDiscriminator {
		return
	}
	walkSchemasHolding(schema, path, lacksDefaultMapping, func(s *parser.Schema, at docpath.Route) {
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
	d := s.Discriminator
	if d == nil || d.PropertyName == "" || d.DefaultMapping != "" {
		return false
	}
	_, declared := s.Properties[d.PropertyName]
	return declared && !slices.Contains(s.Required, d.PropertyName)
}
