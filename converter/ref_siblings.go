// ref_siblings.go handles the keywords a schema writes beside a $ref. OAS 2.0
// and 3.0 ignore them, and OAS 3.1 applies them, so a conversion that carries
// them across as written, or moves the $ref away from them, makes a keyword that
// refused nothing start refusing values, and one going the other way makes a
// keyword that refused values stop.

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
// is the 3.0 keyword, which the nullable rewrite handles where it applies. The
// identifiers and $defs are what a $ref elsewhere may name, so removing them
// would leave that $ref naming nothing; contentSchema describes decoded content
// and refuses nothing either.
var refSiblingAnnotations = map[string]bool{
	"$schema": true, "$comment": true, "title": true, "description": true,
	"default": true, "example": true, "examples": true, "deprecated": true,
	"readOnly": true, "writeOnly": true, "externalDocs": true, "xml": true,
	"discriminator": true, "nullable": true,
	"contentEncoding": true, "contentMediaType": true, "contentSchema": true,
	"$id": true, "$anchor": true, "$dynamicAnchor": true, "$vocabulary": true,
	"$defs": true,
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
// The annotations are kept: they refuse nothing either way. So is a keyword
// holding a schema that a $ref elsewhere points into, since removing it would
// leave that $ref naming nothing; it is reported as now applying.
//
// A keyword that was meant to apply belongs in an allOf with the $ref, which
// every version reads, and is not touched here.
func (c *Converter) dropIgnoredRefSiblings(schema *parser.Schema, result *ConversionResult, path string, becomeLive func(*parser.Schema) string) {
	var trail docpath.Path
	walkSchemasTrail(schema, &trail, func(s *parser.Schema) {
		if s.Ref == "" || !hasConstrainingKeyword(s) {
			return
		}
		why := becomeLive(s)
		if why == "" {
			return
		}
		at := trail.Under(path)
		source := sourceVersionName(result)
		v := reflect.ValueOf(s).Elem()
		for _, k := range constrainingKeywords() {
			field := v.Field(k.index)
			if field.IsZero() {
				continue
			}
			if holdsRefMark(k.index, field) {
				c.addIssueWithContext(result, at+"."+k.keyword,
					fmt.Sprintf("'%s' beside a $ref kept, since a $ref points into it, so %s applies what OAS %s ignored", k.keyword, why, source),
					"Move what the $ref points to out of the schema, and the keyword into an 'allOf' with the $ref if it is meant to apply")
				continue
			}
			field.SetZero()
			c.addIssueWithContext(result, at+"."+k.keyword,
				fmt.Sprintf("'%s' beside a $ref dropped: OAS %s ignores it there, and %s would apply it", k.keyword, source, why),
				"Move it into an 'allOf' with the $ref if it is meant to apply")
		}
	})
}

// holdsRefMark reports whether the field of parser.Schema at index, holding
// value, holds a schema that a $ref of this conversion points to.
func holdsRefMark(index int, value reflect.Value) bool {
	var holder parser.Schema
	reflect.ValueOf(&holder).Elem().Field(index).Set(value)
	found := false
	walkSchemas(&holder, func(s *parser.Schema) {
		found = found || hasRefMark(s.Extra)
	})
	return found
}

// wrapRefsBesideKeywords moves each $ref in schema and everything nested in it
// that has a keyword beside it that keepsApplying names into an allOf, so the
// keyword keeps applying in an OAS 2.0 or 3.0 output, which ignores a keyword
// beside a $ref, as the OAS 3.1 or later source applied it. The $ref is
// appended to any allOf already there, so a $ref into one of its members keeps
// its position. Any other $ref is left as it is.
func (c *Converter) wrapRefsBesideKeywords(schema *parser.Schema, result *ConversionResult, path string) {
	if !c.isOAS31OrLater(result.SourceOASVersion) {
		return
	}
	var trail docpath.Path
	walkSchemasTrail(schema, &trail, func(s *parser.Schema) {
		if s.Ref == "" || !keepsApplying(s) {
			return
		}
		ref := moveRefIntoAllOf(s)
		c.addInfoWithContext(result, trail.Under(path),
			fmt.Sprintf("$ref %s moved into 'allOf' with the keywords beside it, which OAS %s applies and OAS %s ignores beside a $ref", ref, result.SourceVersion, result.TargetVersion),
			"An 'allOf' is read in every version, so the keywords keep applying")
	})
}

// keepsApplying reports whether s holds, beside its $ref, a keyword that has to
// keep applying where the output ignores a keyword beside a $ref: one that can
// refuse a value, or readOnly, writeOnly or deprecated, which say when a value
// is sent and whether to use it. Every other annotation stays beside the $ref,
// where it round trips as written. Going up from OAS 2.0, wrapRefBesideFlags
// moves a $ref for writeOnly and deprecated alone, the two keywords this
// predicate names that only an extension can give a 2.0 schema, since what
// else stands there the source ignored.
//
// The builder's wrapRef answers a different question: it wraps for any keyword
// beside the $ref, extensions included, and puts the $ref first, since the
// schema it builds holds no deep $ref whose position it has to keep.
func keepsApplying(s *parser.Schema) bool {
	return s.ReadOnly || s.WriteOnly || s.Deprecated || hasConstrainingKeyword(s)
}

// moveRefIntoAllOf moves the $ref of s to the end of its allOf, so a $ref into
// a member already there keeps its position, and returns it.
func moveRefIntoAllOf(s *parser.Schema) string {
	ref := s.Ref
	s.Ref = ""
	s.AllOf = append(s.AllOf, &parser.Schema{Ref: ref})
	return ref
}

// hasConstrainingKeyword reports whether s holds a keyword that can refuse a
// value, other than $ref.
func hasConstrainingKeyword(s *parser.Schema) bool {
	v := reflect.ValueOf(s).Elem()
	for _, k := range constrainingKeywords() {
		if !v.Field(k.index).IsZero() {
			return true
		}
	}
	return false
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
// $ref that an extension read as applying moves into an anyOf or an allOf,
// which leaves them standing alone.
func (c *Converter) oas2RefSiblingsBecomeLive(result *ConversionResult) func(*parser.Schema) string {
	if c.isOAS31OrLater(result.TargetOASVersion) {
		return refSiblingsApplyAtTarget(result)
	}
	return func(s *parser.Schema) string {
		switch {
		case !c.ApplyExtensionsBesideRef:
			return ""
		case s.Extra[schemautil.ExtensionNullable] == true:
			return "the 'anyOf' that 'x-nullable: true' becomes"
		case s.Extra[schemautil.ExtensionWriteOnly] == true || s.Extra[schemautil.ExtensionDeprecated] == true:
			return "the 'allOf' the $ref moves into so the extensions beside it apply"
		}
		return ""
	}
}
