// schema_survey.go finds, in a walk a conversion makes anyway, which of the
// passes over keywords and extensions have something to do, so that one with
// nothing to do walks nothing.

package converter

import (
	"github.com/erraggy/oastools/parser"
)

// schemaSurvey says what a schema and everything nested in it hold.
type schemaSurvey struct {
	// refSibling is set for a $ref with a keyword beside it that
	// appliedRefSiblings names.
	refSibling bool
	// oas2Extension is set, in a conversion from OAS 2.0, for an x-nullable,
	// x-write-only or x-deprecated.
	oas2Extension bool
	// oas3Keyword is set, in a conversion to OAS 2.0, for a schema that
	// extensionsFromOAS3Keywords has to change or report. A $ref with a keyword
	// beside it is one, since wrapRefsBesideKeywords moves the $ref away from
	// keywords that say nothing here until then.
	oas3Keyword bool
	// readAndWriteOnly is set, in a conversion to OAS 3.0, for a schema that
	// holdsReadAndWriteOnly names.
	readAndWriteOnly bool
	// typeForOAS30 is set, in a conversion to OAS 3.0, for a schema that
	// spellTypesForOAS30 has to change or report.
	typeForOAS30 bool
	// constForOAS30 is set, in a conversion from OAS 3.1 or later to OAS 3.0, for
	// a schema with a const.
	constForOAS30 bool
	// unevaluatedItems is set, in a conversion from OAS 3.1 or later to OAS 3.0,
	// for a schema that unevaluatedItemsApply names.
	unevaluatedItems bool
	// optionalDiscriminator is set, in a conversion to OAS 3.2 or later from an
	// earlier version, for a schema that mayLackDefaultMapping names.
	optionalDiscriminator bool
	// dialects holds the dialect of each schema that a `$schema` names, its own
	// or the nearest above it, and is nil where none is written.
	dialects map[*parser.Schema]string
}

// surveySchemas calls first, if there is one, for schema and everything nested
// in it, and returns what they hold after that call. A pass that runs on the
// strength of a survey may take out what a later pass would have found, so a
// survey can send a later pass to look for nothing.
//
// One pass adds to what a later one finds: wrapRefsBesideKeywords clears the
// $ref of a schema, and holdsOAS3KeywordToWrite reads a null in a type list or
// in an anyOf only where there is no $ref. Each schema it does that to is a $ref
// with a keyword beside it, which sets oas3Keyword as well, so no pass that has
// something to do is skipped. A schema that becomes its one member gains the
// keywords of the member, but becomeMember writes no readOnly beside a writeOnly
// that neither held.
func surveySchemas(schema *parser.Schema, result *ConversionResult, first func(*parser.Schema)) schemaSurvey {
	fromOAS2 := result.SourceOASVersion < parser.OASVersion300
	fromOAS31 := result.SourceOASVersion >= parser.OASVersion310
	toOAS2 := result.TargetOASVersion < parser.OASVersion300
	toOAS30 := !toOAS2 && result.TargetOASVersion < parser.OASVersion310
	toOAS32 := result.SourceOASVersion < parser.OASVersion320 && result.TargetOASVersion >= parser.OASVersion320
	var held schemaSurvey
	namesDialect := false
	walkSchemas(schema, func(s *parser.Schema) {
		if first != nil {
			first(s)
		}
		namesDialect = namesDialect || s.Schema != ""
		sibling := holdsRefWithSibling(s)
		held.refSibling = held.refSibling || sibling
		if toOAS30 {
			held.readAndWriteOnly = held.readAndWriteOnly || holdsReadAndWriteOnly(s)
			held.typeForOAS30 = held.typeForOAS30 || holdsTypeForOAS30(s, result.SourceOASVersion)
			held.constForOAS30 = held.constForOAS30 || fromOAS31 && s.Const != nil
			held.unevaluatedItems = held.unevaluatedItems || fromOAS31 && unevaluatedItemsApply(s)
		}
		if toOAS32 {
			held.optionalDiscriminator = held.optionalDiscriminator || mayLackDefaultMapping(s)
		}
		if fromOAS2 {
			held.oas2Extension = held.oas2Extension || holdsOAS2KeywordExtension(s)
		}
		if toOAS2 {
			held.oas3Keyword = held.oas3Keyword || sibling || holdsOAS3KeywordToWrite(s, result.SourceOASVersion)
		}
	})
	if namesDialect {
		held.dialects = enclosingDialects(schema)
	}
	return held
}
