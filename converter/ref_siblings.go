// ref_siblings.go handles the keywords a schema writes beside a $ref. OAS 2.0
// and 3.0 ignore them, and OAS 3.1 applies them unless the schema names a
// dialect that does not (see dialect.go), so a conversion that carries
// them across as written, or moves the $ref away from them, makes a keyword that
// refused nothing start refusing values, and one going the other way makes a
// keyword that refused values stop.

package converter

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/parser"
)

// refSiblingAnnotations are the keywords beside a $ref that say the same thing
// whether or not they apply, so carrying them does not change what a schema
// means. nullable is the 3.0 keyword, which the nullable rewrite handles where
// it applies. The identifiers and $defs are what a $ref elsewhere may name, so
// removing them would leave that $ref naming nothing; contentSchema describes
// decoded content and refuses nothing either. readOnly, writeOnly and
// deprecated are not listed: they refuse no value, but they say when a value
// is sent and whether to use it, so one that starts or stops applying changes
// what a client or server does.
var refSiblingAnnotations = map[string]bool{
	"$schema": true, "$comment": true, "title": true, "description": true,
	"default": true, "example": true, "examples": true,
	"externalDocs": true, "xml": true,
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

// appliedRefSiblings lists the fields of parser.Schema holding a keyword that
// OAS 3.1 and later apply beside a $ref and OAS 2.0 and 3.0 ignore there, so
// that a conversion between the two has to keep applying or keep ignoring:
// every keyword but $ref and the annotations. Both directions read it:
// dropIgnoredRefSiblings going up and wrapRefsBesideKeywords going down. A
// field the parser adds later is counted as one until it is listed as an
// annotation, so it is reported rather than carried across silently.
var appliedRefSiblings = sync.OnceValue(func() []schemaKeyword {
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
// ignores and the output would apply, and reports each at its path. whyApplied
// says what in the output would apply them to a schema, the zero value where
// nothing would, and is nil where the output applies none.
// The annotations are kept: they refuse nothing either way. So is a keyword
// holding a schema, or a boolean, that a $ref elsewhere points into, since
// removing it would leave that $ref naming nothing; it is reported as now
// applying. An additionalItems is kept only with the tuple in items that gives
// it meaning, and keeps that tuple: without one the tuple rewrites remove it.
// A keyword that extensionSets names is removed with no report.
//
// A keyword that was meant to apply belongs in an allOf with the $ref, which
// every version reads, and is not touched here.
func (c *Converter) dropIgnoredRefSiblings(schema *parser.Schema, held schemaSurvey, result *ConversionResult, path docpath.Route, whyApplied func(*parser.Schema) siblingApplier) {
	if !held.refSibling || whyApplied == nil {
		return
	}
	applied := func(s *parser.Schema) bool { return holdsRefWithSibling(s) && whyApplied(s).name != "" }
	walkSchemasHolding(schema, path, applied, func(s *parser.Schema, at docpath.Route) {
		why := whyApplied(s)
		would, applies := "would", "applies"
		if why.unsure {
			would, applies = "may", "may apply"
		}
		source := sourceVersionName(result)
		v := reflect.ValueOf(s).Elem()
		named := func(k schemaKeyword) bool {
			return holdsRefMark(k.index, v.Field(k.index)) || c.moved.namesBoolean(s, k.keyword)
		}
		_, tuple := schemautil.SchemaTuple(s.Items)
		restNamed := tuple && slices.ContainsFunc(appliedRefSiblings(), func(k schemaKeyword) bool {
			return k.keyword == fieldAdditionalItems && named(k)
		})
		for _, k := range appliedRefSiblings() {
			field := v.Field(k.index)
			if field.IsZero() {
				continue
			}
			if c.extensionSets(s, k.keyword, result) {
				field.SetZero()
				continue
			}
			keep := named(k)
			since := "kept, since a $ref points into it"
			switch {
			case k.keyword == fieldAdditionalItems:
				keep = restNamed
			case k.keyword == fieldItems && !keep && restNamed:
				keep = true
				since = "kept with 'additionalItems', which a $ref points into and which says nothing without it"
			}
			if keep {
				c.addIssueWithContext(result, at.Field(k.keyword),
					fmt.Sprintf("'%s' beside a $ref %s, so %s %s what OAS %s ignored", k.keyword, since, why.name, applies, source),
					"Move what the $ref points to out of the schema, and the keyword into an 'allOf' with the $ref if it is meant to apply")
				continue
			}
			field.SetZero()
			c.addIssueWithContext(result, at.Field(k.keyword),
				fmt.Sprintf("'%s' beside a $ref dropped: OAS %s ignores it there, and %s %s apply it", k.keyword, source, why.name, would),
				"Move it into an 'allOf' with the $ref if it is meant to apply")
		}
	})
}

// siblingApplier is what in an output applies the keywords beside a $ref.
type siblingApplier struct {
	// name is what applies them, as an issue names it.
	name string
	// unsure is set where it may apply them and may not.
	unsure bool
}

// extensionSets reports whether an OAS 2.0 extension beside the $ref of s is to
// set keyword, a writeOnly or deprecated also written there, so that the output
// holds the keyword and flagFromExtension reports where it came from.
func (c *Converter) extensionSets(s *parser.Schema, keyword string, result *ConversionResult) bool {
	if !c.ApplyExtensionsBesideRef || result.SourceOASVersion != parser.OASVersion20 {
		return false
	}
	switch keyword {
	case "writeOnly":
		return s.Extra[schemautil.ExtensionWriteOnly] == true
	case "deprecated":
		return s.Extra[schemautil.ExtensionDeprecated] == true
	}
	return false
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
// that has a keyword beside it that appliedRefSiblings names into an allOf, so the
// keyword keeps applying in an OAS 2.0 or 3.0 output, which ignores a keyword
// beside a $ref, as the OAS 3.1 or later source applied it. The $ref is
// appended to any allOf already there, so a $ref into one of its members keeps
// its position. Any other $ref is left as it is, as is one whose dialect ignores
// the keywords beside it, and one whose dialect is not known, which is reported.
func (c *Converter) wrapRefsBesideKeywords(schema *parser.Schema, held schemaSurvey, result *ConversionResult, path docpath.Route) {
	if !held.refSibling || !c.isOAS31OrLater(result.SourceOASVersion) {
		return
	}
	read := func(s *parser.Schema) bool {
		return holdsRefWithSibling(s) && c.refSiblingsIn(result.SourceOASVersion, s, held) != refSiblingsIgnored
	}
	walkSchemasHolding(schema, path, read, func(s *parser.Schema, at docpath.Route) {
		if c.refSiblingsIn(result.SourceOASVersion, s, held) == refSiblingsUnknown {
			c.addIssueWithContext(result, at,
				keptBesideRef(c.dialectOf(s, held)),
				fmt.Sprintf("OAS %s ignores a keyword beside a $ref. Move the $ref into an 'allOf' with them if they are meant to apply, or remove them if not", result.TargetVersion))
			return
		}
		ref := moveRefIntoAllOf(s)
		c.addInfoWithContext(result, at,
			fmt.Sprintf("$ref %s moved into 'allOf' with the keywords beside it, which OAS %s applies and OAS %s ignores beside a $ref", quotedRef(ref), quoted(result.SourceVersion), result.TargetVersion),
			"An 'allOf' is read in every version, so the keywords keep applying")
	})
}

// keptBesideRef is the message of a $ref that wrapRefsBesideKeywords leaves where
// it is, since dialect is not known.
func keptBesideRef(dialect string) string {
	return fmt.Sprintf("Keywords kept beside a $ref, not moved with it into an 'allOf': the converter does not know the dialect '%s', so it cannot tell whether they apply", quotedRef(dialect))
}

// holdsRefWithSibling reports whether s has a $ref with a keyword beside it that
// appliedRefSiblings names.
func holdsRefWithSibling(s *parser.Schema) bool {
	return s.Ref != "" && hasAppliedRefSibling(s)
}

// moveRefIntoAllOf moves the $ref of s to the end of its allOf, so a $ref into
// a member already there keeps its position, and returns it.
func moveRefIntoAllOf(s *parser.Schema) string {
	ref := s.Ref
	s.Ref = ""
	s.AllOf = append(s.AllOf, &parser.Schema{Ref: ref})
	return ref
}

// hasAppliedRefSibling reports whether s holds a keyword that
// appliedRefSiblings names. A readOnly, writeOnly, deprecated or uniqueItems
// written false is the zero value, so it is not one: it says nothing in either
// reading, and the output omits it. An exclusive bound written false is one,
// since the field holds the false.
//
// It runs on every $ref of a document, so it names the fields rather than
// reading them by reflection.
//
// The builder's wrapRef answers a different question: it wraps for any keyword
// beside the $ref, extensions included, and puts the $ref first, since the
// schema it builds holds no deep $ref whose position it has to keep.
func hasAppliedRefSibling(s *parser.Schema) bool {
	return s.Type != nil || s.Enum != nil || s.Const != nil || s.Format != "" || s.Pattern != "" ||
		s.MultipleOf != nil || s.Maximum != nil || s.Minimum != nil ||
		s.ExclusiveMaximum != nil || s.ExclusiveMinimum != nil ||
		s.MaxLength != nil || s.MinLength != nil || s.MaxItems != nil || s.MinItems != nil ||
		s.MaxContains != nil || s.MinContains != nil || s.MaxProperties != nil || s.MinProperties != nil ||
		s.UniqueItems || s.ReadOnly || s.WriteOnly || s.Deprecated ||
		s.Items != nil || s.PrefixItems != nil || s.AdditionalItems != nil || s.UnevaluatedItems != nil || s.Contains != nil ||
		s.Properties != nil || s.PatternProperties != nil || s.PropertyNames != nil ||
		s.AdditionalProperties != nil || s.UnevaluatedProperties != nil ||
		s.Required != nil || s.DependentRequired != nil || s.DependentSchemas != nil ||
		s.AllOf != nil || s.AnyOf != nil || s.OneOf != nil || s.Not != nil ||
		s.If != nil || s.Then != nil || s.Else != nil ||
		s.DynamicRef != "" || s.CollectionFormat != ""
}

// sourceVersionName is the source version as an issue names it: 2.0 or 3.0.
func sourceVersionName(result *ConversionResult) string {
	if result.SourceOASVersion == parser.OASVersion20 {
		return "2.0"
	}
	return "3.0"
}

// refSiblingsApplyAtTarget says what applies the keywords beside a $ref in an
// output of OAS 3.1 or later: the version, unless the schema's dialect ignores
// them. It is unsure for a dialect that is not known.
func (c *Converter) refSiblingsApplyAtTarget(held schemaSurvey, result *ConversionResult) func(*parser.Schema) siblingApplier {
	return func(s *parser.Schema) siblingApplier {
		switch c.refSiblingsIn(result.TargetOASVersion, s, held) {
		case refSiblingsApply:
			return siblingApplier{name: "OAS " + result.TargetVersion}
		case refSiblingsUnknown:
			return siblingApplier{name: fmt.Sprintf("the dialect '%s', which the converter does not know,", quotedRef(c.dialectOf(s, held))), unsure: true}
		}
		return siblingApplier{}
	}
}

// whyOAS2RefSiblingsApply says what applies, in a conversion of an OAS 2.0
// source, the keywords it ignored beside a $ref: at a 3.1 or later target what
// refSiblingsApplyAtTarget says, and where the output does not apply them there,
// as at 3.0, the anyOf or allOf that a $ref moves into for an extension read as
// applying, which leaves them standing alone. It is nil at 3.0 where no
// extension is read that way.
func (c *Converter) whyOAS2RefSiblingsApply(held schemaSurvey, result *ConversionResult) func(*parser.Schema) siblingApplier {
	atTarget := c.refSiblingsApplyAtTarget(held, result)
	if !c.ApplyExtensionsBesideRef {
		if c.isOAS31OrLater(result.TargetOASVersion) {
			return atTarget
		}
		return nil
	}
	return func(s *parser.Schema) siblingApplier {
		applier := atTarget(s)
		if applier.name != "" && !applier.unsure {
			return applier
		}
		switch {
		case s.Extra[schemautil.ExtensionNullable] == true:
			return siblingApplier{name: "the 'anyOf' that 'x-nullable: true' becomes"}
		case s.Extra[schemautil.ExtensionWriteOnly] == true || s.Extra[schemautil.ExtensionDeprecated] == true:
			return siblingApplier{name: "the 'allOf' the $ref moves into so the extensions beside it apply"}
		}
		return applier
	}
}
