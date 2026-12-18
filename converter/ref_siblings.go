// ref_siblings.go handles the keywords a schema writes beside a $ref. OAS 2.0
// and 3.0 ignore them, and OAS 3.1 applies them, so a conversion that carries
// them across as written, or moves the $ref away from them, makes a keyword that
// refused nothing start refusing values.

package converter

import (
	"fmt"
	"reflect"
	"strings"
	"sync"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/parser"
)

// refSiblingAnnotations are the keywords beside a $ref that refuse no value in
// any version, so carrying them does not change what a schema accepts. nullable
// is the 3.0 keyword, which the nullable rewrite handles where it applies.
var refSiblingAnnotations = map[string]bool{
	"$schema": true, "$comment": true, "title": true, "description": true,
	"default": true, "example": true, "examples": true, "deprecated": true,
	"readOnly": true, "writeOnly": true, "externalDocs": true, "xml": true,
	"discriminator": true, "nullable": true,
	"contentEncoding": true, "contentMediaType": true,
}

// schemaKeyword is a field of parser.Schema with the keyword it holds.
type schemaKeyword struct {
	index   int
	keyword string
}

// constrainingKeywords lists the fields of parser.Schema holding a keyword that
// can refuse a value: every keyword but $ref and the annotations. A field the
// parser adds later is counted as one until it is listed as an annotation, so it
// is reported rather than carried across silently.
var constrainingKeywords = sync.OnceValue(func() []schemaKeyword {
	t := reflect.TypeFor[parser.Schema]()
	var keywords []schemaKeyword
	for i := range t.NumField() {
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("yaml"), ",")
		if name == "" || name == "-" || name == "$ref" || refSiblingAnnotations[name] {
			continue
		}
		keywords = append(keywords, schemaKeyword{index: i, keyword: name})
	}
	return keywords
})

// dropIgnoredRefSiblings removes, from each schema holding a $ref in schema and
// everything nested in it, the keywords beside the $ref that the source version
// ignores and the output would apply, and reports each at its path. becomeLive
// says why the output would apply them to a schema, or "" where it would not.
// The annotations are kept: they refuse nothing either way.
//
// A keyword that was meant to apply belongs in an allOf with the $ref, which
// every version reads, and is not touched here.
func (c *Converter) dropIgnoredRefSiblings(schema *parser.Schema, result *ConversionResult, path string, becomeLive func(*parser.Schema) string) {
	var trail docpath.Path
	walkSchemasTrail(schema, &trail, func(s *parser.Schema) {
		if s.Ref == "" {
			return
		}
		var dropped []string
		v := reflect.ValueOf(s).Elem()
		for _, k := range constrainingKeywords() {
			if !v.Field(k.index).IsZero() {
				dropped = append(dropped, k.keyword)
			}
		}
		if len(dropped) == 0 {
			return
		}
		why := becomeLive(s)
		if why == "" {
			return
		}
		at := trail.Under(path)
		source := sourceVersionName(result)
		for _, k := range constrainingKeywords() {
			field := v.Field(k.index)
			if field.IsZero() {
				continue
			}
			field.SetZero()
			c.addIssueWithContext(result, at+"."+k.keyword,
				fmt.Sprintf("'%s' beside a $ref dropped: OAS %s ignores it there, and %s would apply it", k.keyword, source, why),
				"Move it into an 'allOf' with the $ref if it is meant to apply")
		}
	})
}

// sourceVersionName is the source version as an issue names it: 2.0 or 3.0.
func sourceVersionName(result *ConversionResult) string {
	if result.SourceOASVersion == parser.OASVersion20 {
		return "2.0"
	}
	return "3.0"
}

// refSiblingsApplyAtTarget is the becomeLive of a conversion to OAS 3.1 or
// later, which applies every keyword beside a $ref.
func refSiblingsApplyAtTarget(result *ConversionResult) func(*parser.Schema) string {
	why := "OAS " + result.TargetVersion
	return func(*parser.Schema) string { return why }
}

// oas2RefSiblingsBecomeLive is the becomeLive of an OAS 2.0 source: every
// keyword beside a $ref at a 3.1 or later target, and at 3.0 those beside a
// $ref that x-nullable moves into an anyOf, which leaves them standing alone.
func (c *Converter) oas2RefSiblingsBecomeLive(result *ConversionResult) func(*parser.Schema) string {
	if c.isOAS31OrLater(result.TargetOASVersion) {
		return refSiblingsApplyAtTarget(result)
	}
	return func(s *parser.Schema) string {
		if extensionsBesideRefApply && s.Extra[schemautil.ExtensionNullable] == true {
			return "the 'anyOf' that 'x-nullable: true' becomes"
		}
		return ""
	}
}
