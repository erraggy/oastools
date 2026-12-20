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

// dialectBase31 is the OAS dialect schema id the texts of 3.1.0 through 3.2.0
// name: the dialect a Schema Object is read against when neither it nor its
// document states one. From 3.2.1 the text names "a URI of the form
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

// id returns the dialect's id, an id of the 3.2 form as dialect32, and
// whether it is the OAS dialect schema id of the document's version, which a
// document stating none has.
func (d dialectOf) id() (id string, isDefault bool) {
	byVersion := dialectBase31
	if d.version > parser.OASVersion320 {
		byVersion = dialect32
	}
	switch {
	case d.stated == "":
		return byVersion, true
	case isDialect32(d.stated):
		id = dialect32
	default:
		id = d.stated
	}
	return id, id == byVersion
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

// sameDialect reports whether a and b are one dialect: a document stating
// none and one stating its version's OAS dialect schema id agree, two
// documents of one minor version that each state their version's agree, and
// any other two are compared by id, exactly.
func sameDialect(a, b dialectOf) bool {
	aID, aDefault := a.id()
	bID, bDefault := b.id()
	if aDefault && bDefault && sameMinor(a.version, b.version) {
		return true
	}
	return aID == bID
}

// sameMinor reports whether a and b are versions of one minor version.
func sameMinor(a, b parser.OASVersion) bool {
	minor := func(v parser.OASVersion) string {
		s := v.String()
		if i := strings.LastIndexByte(s, '.'); i > 0 {
			return s[:i]
		}
		return s
	}
	return minor(a) == minor(b)
}

// checkDialect warns when a later document's schemas are read in the joined
// document against another dialect than their own, by sameDialect. A
// document before OAS 3.1 has no jsonSchemaDialect, and counts as stating
// none in a document of the joined document's version, so its schemas are
// read against that version's default dialect. The joined document writes the
// first document's jsonSchemaDialect only, so a later one that differs is
// dropped, and a later document stating none has its schemas read against the
// joined document's dialect. Either is reported only when the document holds
// a schema that declares no $schema of its own, which the dialect governs.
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
	// The document as written, since a path key of the view the merge reads
	// may carry a server path the source file does not hold.
	written := source
	if doc, ok := ctx.result.Document.(*parser.OAS3Document); ok && doc != nil {
		written = doc
	}
	at, holds := undeclaredSchema(written, ctx.result)
	if !holds {
		return
	}
	if own.stated != "" {
		line, col := j.getLocation(ctx.filePath, "$.jsonSchemaDialect")
		result.AddWarning(newDialectDroppedWarning(own.stated, joined.JSONSchemaDialect, sourceName(result.firstFilePath, 0), ctx.name(), line, col))
		return
	}
	line, col := j.getLocation(ctx.filePath, at)
	result.AddWarning(newDialectAppliedWarning(joined.JSONSchemaDialect, result.Version, ownText,
		sourceName(result.firstFilePath, 0), ctx.name(), line, col))
}

// undeclaredSchema returns where doc holds its first schema that the
// document's dialect governs, one with no $schema of its own and no $schema
// above it, as a dot-joined path, which SourceMap.GetPath reads against the
// keys the document holds.
//
// The path is the walker's JSON path with its brackets taken off, so a key
// that itself holds [' or '] gives a path naming no position, and the
// warning is then given without a line.
func undeclaredSchema(doc *parser.OAS3Document, parsed *parser.ParseResult) (string, bool) {
	at, found := "", false
	walked := parser.ParseResult{Document: doc, OASVersion: parsed.OASVersion, Version: parsed.Version}
	_ = walker.Walk(&walked, walker.WithSchemaHandler(func(wc *walker.WalkContext, schema *parser.Schema) walker.Action {
		if schema.Schema != "" {
			return walker.SkipChildren
		}
		at, found = strings.NewReplacer("['", ".", "']", "").Replace(wc.JSONPath), true
		return walker.Stop
	}))
	return at, found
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
// so its schemas that declare no $schema, the first at line and col, are read
// against the joined document's dialect: written, the one it keeps from
// firstFile, or when it writes none, the default of declared, the version it
// declares. own is the version secondFile declares, whose default dialect its
// schemas were written against, "" for a document before OAS 3.1.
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
