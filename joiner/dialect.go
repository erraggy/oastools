package joiner

import (
	"fmt"
	"strings"

	"github.com/erraggy/oastools/internal/severity"
	"github.com/erraggy/oastools/parser"
	"github.com/erraggy/oastools/walker"
)

// documentVersion returns the version a document declares, read from parsed,
// the parse result it came in, as declaredVersion reads every document's: the
// text of its openapi field decides.
func documentVersion(parsed *parser.ParseResult) parser.OASVersion {
	_, version := declaredVersion(*parsed)
	return version
}

// dialectBase31 is the id the 3.1.0, 3.1.1, 3.1.2 and 3.2.0 texts each give as "the
// OpenAPI Schema Object dialect for this version of the specification": the
// dialect a Schema Object of a document of 3.2.0 or lower is read against
// when neither it nor its document states one. The
// 3.2.1 text gives "a URI of the form
// https://spec.openapis.org/oas/3.2/dialect/YYYY-MM-DD" instead, which
// dialect32Prefix and a date make.
const (
	dialectBase31   = "https://spec.openapis.org/oas/3.1/dialect/base"
	dialect32Prefix = "https://spec.openapis.org/oas/3.2/dialect/"
	// dialect32 stands for every id of the 3.2 form, which are one dialect
	// here.
	dialect32 = dialect32Prefix + "YYYY-MM-DD"
)

// dialectOf is the dialect a document's schemas that declare no $schema are
// read against: stated, its jsonSchemaDialect, or "" when it states none, in a
// document declaring version.
type dialectOf struct {
	stated  string
	version parser.OASVersion
}

// id returns the dialect's id, an id of the 3.2 form as dialect32. A
// document stating none has the id its own version's text names: dialectBase31
// through 3.2.0, and dialect32 above 3.2.0.
func (d dialectOf) id() string {
	switch {
	case d.stated == "" && d.version > parser.OASVersion320:
		return dialect32
	case d.stated == "":
		return dialectBase31
	case isDialect32(d.stated):
		return dialect32
	default:
		return d.stated
	}
}

// isDialect32 reports whether id has the form the 3.2.1 text gives its OAS
// dialect schema id: dialect32Prefix and a date, YYYY-MM-DD. Only the form of
// the date is checked, not that it names a day or a published dialect.
func isDialect32(id string) bool {
	date, ok := strings.CutPrefix(id, dialect32Prefix)
	if !ok || len(date) != len("YYYY-MM-DD") {
		return false
	}
	for i := range len(date) {
		if i == 4 || i == 7 {
			if date[i] != '-' {
				return false
			}
		} else if date[i] < '0' || date[i] > '9' {
			return false
		}
	}
	return true
}

// sameDialect reports whether a and b are one dialect: whether their ids, as
// id reads them, are equal. The versions count only through the default id a
// document stating none has, so a document stating none and one stating that
// id agree, and the comparison is transitive.
func sameDialect(a, b dialectOf) bool {
	return a.id() == b.id()
}

// dialectChange is a later document whose schemas the joined document reads
// against another dialect than their own: stated is the jsonSchemaDialect it
// states, "" when it states none, kept the joined document's, and version the
// version it declares as statedVersion reads it, "" for a document before OAS
// 3.1.
type dialectChange struct {
	ctx     documentContext
	stated  string
	kept    string
	version string
}

// checkDialect remembers a later document whose schemas are read in the
// joined document against another dialect than their own, by sameDialect, for
// reportDialectChanges. A document before OAS 3.1 has no jsonSchemaDialect,
// and counts as stating none in a document of the joined document's version,
// so its schemas are read against that version's default dialect. The joined
// document writes the first document's jsonSchemaDialect only, so a later one
// that differs is dropped, and a later document stating none has its schemas
// read against the joined document's dialect.
//
// A joined document below OAS 3.1 keeps none, and keepDialect reports each one
// it leaves out, so nothing is checked here.
func (j *Joiner) checkDialect(joined, source *parser.OAS3Document, ctx documentContext, result *JoinResult) {
	if ctx.docIndex == 0 || result.OASVersion < dialectIntroduced {
		return
	}
	kept := dialectOf{stated: joined.JSONSchemaDialect, version: result.OASVersion}
	own := dialectOf{version: result.OASVersion}
	ownText := ""
	if version := documentVersion(ctx.result); version >= dialectIntroduced {
		own = dialectOf{stated: source.JSONSchemaDialect, version: version}
		ownText = statedVersion(*ctx.result)
	}
	if sameDialect(own, kept) {
		return
	}
	result.dialectChanges = append(result.dialectChanges, dialectChange{
		ctx:     ctx,
		stated:  own.stated,
		kept:    joined.JSONSchemaDialect,
		version: ownText,
	})
}

// reportDialectChanges warns, in document order, for each document
// checkDialect remembered, when what the joined document holds of that
// document, its view in views (from contributedViews), has a schema the
// dialect governs. A document whose jsonSchemaDialect is dropped is
// told so at that field; one stating none is told its schemas are read against
// the joined document's dialect, at its openapi field, which decides the
// default dialect they were written against.
func (j *Joiner) reportDialectChanges(views []*parser.OAS3Document, result *JoinResult) {
	for _, change := range result.dialectChanges {
		if !undeclaredSchema(views[change.ctx.docIndex], result) {
			continue
		}
		first, second := sourceName(result.firstFilePath, 0), change.ctx.name()
		if change.stated != "" {
			line, col := j.getLocation(change.ctx.filePath, "$.jsonSchemaDialect")
			result.AddWarning(newDialectDroppedWarning(change.stated, change.kept, first, second, line, col))
			continue
		}
		line, col := j.getLocation(change.ctx.filePath, "$.openapi")
		result.AddWarning(newDialectAppliedWarning(change.kept, result.Version, change.version, first, second, line, col))
	}
}

// undeclaredSchema reports whether doc holds a schema that a document's
// dialect governs: one with no $schema of its own and no $schema above it.
func undeclaredSchema(doc *parser.OAS3Document, result *JoinResult) bool {
	// A components schema answers without a walk, which visits every path
	// item before it reaches components.
	if doc.Components != nil {
		for _, schema := range doc.Components.Schemas {
			if schema != nil && schema.Schema == "" {
				return true
			}
		}
	}
	found := false
	walked := parser.ParseResult{Document: doc, OASVersion: result.OASVersion, Version: result.Version}
	_ = walker.Walk(&walked, walker.WithSchemaHandler(func(_ *walker.WalkContext, schema *parser.Schema) walker.Action {
		if schema.Schema != "" {
			return walker.SkipChildren
		}
		found = true
		return walker.Stop
	}))
	return found
}

// newDialectDroppedWarning reports that dropped, the jsonSchemaDialect of
// secondFile, is not the one the joined document keeps, which is kept and is
// firstFile's (empty when it states none).
func newDialectDroppedWarning(dropped, kept, firstFile, secondFile string, line, col int) *JoinWarning {
	keptText := "no jsonSchemaDialect"
	if kept != "" {
		keptText = "'" + kept + "'"
	}
	return &JoinWarning{
		Category: WarnDialectChanged,
		Path:     "jsonSchemaDialect",
		Message: fmt.Sprintf("jsonSchemaDialect '%s' of %s dropped: the joined document keeps %s from %s, "+
			"and the schemas in %s were written against the one dropped",
			dropped, secondFile, keptText, firstFile, secondFile),
		SourceFile: secondFile,
		Line:       line,
		Column:     col,
		Severity:   severity.SeverityWarning,
		Context: map[string]any{
			"dropped":         dropped,
			"kept":            kept,
			contextFirstFile:  firstFile,
			contextSecondFile: secondFile,
		},
	}
}

// newDialectAppliedWarning reports that secondFile states no jsonSchemaDialect,
// so its schemas that declare no $schema are read against the joined
// document's dialect: written, the one it keeps from firstFile, or when it
// writes none, the default of declared, the version it declares. own is the
// version secondFile declares, whose default dialect its schemas were written
// against, "" for a document before OAS 3.1. line and col are where
// secondFile writes its openapi field, which decides that default.
func newDialectAppliedWarning(written, declared, own, firstFile, secondFile string, line, col int) *JoinWarning {
	readAgainst := fmt.Sprintf("the default dialect of OpenAPI %s, which the joined document declares", declared)
	if written != "" {
		readAgainst = fmt.Sprintf("the jsonSchemaDialect '%s' the joined document keeps from %s", written, firstFile)
	}
	writtenAgainst := "the default dialect"
	if own != "" {
		writtenAgainst = "the default dialect of OpenAPI " + own
	}
	message := fmt.Sprintf("%s has no jsonSchemaDialect of its own, so its schemas that declare no $schema are "+
		"read against %s, not %s they were written against", secondFile, readAgainst, writtenAgainst)
	return &JoinWarning{
		Category:   WarnDialectChanged,
		Path:       "jsonSchemaDialect",
		Message:    message,
		SourceFile: secondFile,
		Line:       line,
		Column:     col,
		Severity:   severity.SeverityWarning,
		Context: map[string]any{
			"dropped":         "",
			"kept":            written,
			contextFirstFile:  firstFile,
			contextSecondFile: secondFile,
		},
	}
}
