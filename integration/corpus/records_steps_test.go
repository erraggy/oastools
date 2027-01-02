//go:build integration

package corpus

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"

	"github.com/erraggy/oastools/cmd/oastools/commands"
	"github.com/erraggy/oastools/converter"
	"github.com/erraggy/oastools/differ"
	"github.com/erraggy/oastools/fixer"
	"github.com/erraggy/oastools/generator"
	"github.com/erraggy/oastools/joiner"
	"github.com/erraggy/oastools/parser"
	"github.com/erraggy/oastools/validator"
)

func recordValidate(r *record, pr *parser.ParseResult) {
	r.section("validate (strict)")
	vr, err := validator.ValidateWithOptions(
		validator.WithParsed(*pr),
		validator.WithStrictMode(true),
		validator.WithIncludeWarnings(true),
	)
	if err != nil {
		r.refused(err)
		return
	}
	recordValidation(r, "", vr)
}

// recordValidation writes a validation's counts and messages, then, when there
// are two or more, the sha256 of the message lines in the order the validator
// returned them.
func recordValidation(r *record, label string, vr *validator.ValidationResult) {
	r.printf("%serrors %d  warnings %d", label, vr.ErrorCount, vr.WarningCount)
	msgs := append(issueMessages(vr.Errors), issueMessages(vr.Warnings)...)
	order := make([]string, len(msgs))
	for i, m := range msgs {
		order[i] = r.clean.Replace(m.line())
	}
	r.list(msgs)
	if len(order) >= 2 {
		r.printf("order sha256 %s", linesSHA256(order))
	}
}

func recordFix(r *record, pr *parser.ParseResult, label, file string, opts ...fixer.Option) {
	r.section("fix (" + label + ")")
	fr, err := fixer.FixWithOptions(append([]fixer.Option{fixer.WithParsed(*pr)}, opts...)...)
	if err != nil {
		r.refused(err)
		return
	}
	r.printf("fixes %d", fr.FixCount)
	msgs := make([]message, len(fr.Fixes))
	for i, f := range fr.Fixes {
		msgs[i] = message{head: string(f.Type), path: f.Path, text: f.Description}
	}
	r.list(msgs)
	if data := recordOutput(r, "output", file, fr.Document, pr.SourceFormat); data != nil {
		recordReread(r, data)
	}
}

// recordOutput records the sha256 of doc as the CLI writes it, writes it under
// the -corpus.full directory as file, and returns the bytes, or nil when it
// cannot be written.
func recordOutput(r *record, label, file string, doc any, format parser.SourceFormat) []byte {
	data, err := commands.MarshalDocument(doc, format)
	if err != nil {
		r.printf("%s: refused: %s", label, oneLine(err.Error()))
		return nil
	}
	r.printf("%s sha256 %s", label, sha256Hex(data))
	r.writeOutput(file+r.ext, data)
	return data
}

func recordConvert(r *record, pr *parser.ParseResult, target string) {
	r.section("convert " + target)
	cr, err := converter.ConvertWithOptions(
		converter.WithParsed(*pr),
		converter.WithTargetVersion(target),
	)
	if err != nil {
		r.refused(err)
		return
	}
	r.printf("issues: critical %d  warning %d  info %d", cr.CriticalCount, cr.WarningCount, cr.InfoCount)
	r.list(issueMessages(cr.Issues))
	if data := recordOutput(r, "output", "convert-"+target, cr.Document, cr.SourceFormat); data != nil {
		recordReread(r, data)
	}
}

// recordReread reads output bytes back the way a user would, from bytes, and
// validates them.
func recordReread(r *record, data []byte) {
	rr, err := parser.ParseWithOptions(parser.WithBytes(data))
	if err != nil {
		r.printf("output parse: refused: %s", oneLine(err.Error()))
		return
	}
	r.printf("output parse: version %s  errors %d  warnings %d", rr.Version, len(rr.Errors), len(rr.Warnings))
	msgs := make([]message, 0, len(rr.Errors)+len(rr.Warnings))
	for _, e := range rr.Errors {
		msgs = append(msgs, message{head: "error", text: e.Error()})
	}
	for _, w := range rr.Warnings {
		msgs = append(msgs, message{head: "warning", text: w})
	}
	r.list(msgs)

	vr, err := validator.ValidateWithOptions(validator.WithParsed(*rr))
	if err != nil {
		r.printf("output validate (not strict): refused: %s", oneLine(err.Error()))
		return
	}
	recordValidation(r, "output validate (not strict): ", vr)
}

func recordGenerate(r *record, pr *parser.ParseResult) {
	r.section("generate (client, server, types)")
	gr, err := generator.GenerateWithOptions(
		generator.WithParsed(*pr),
		generator.WithClient(true),
		generator.WithServer(true),
		generator.WithTypes(true),
	)
	if err != nil {
		r.refused(err)
		return
	}
	const step = stepGenerate
	r.varying(step,
		fmt.Sprintf("files %d  types unstable  operations %d", len(gr.Files), gr.GeneratedOperations),
		fmt.Sprintf("files %d  types %d  operations %d", len(gr.Files), gr.GeneratedTypes, gr.GeneratedOperations))
	r.printf("issues: critical %d  warning %d  info %d", gr.CriticalCount, gr.WarningCount, gr.InfoCount)
	r.listIn(step, issueMessages(gr.Issues))

	files := slices.Clone(gr.Files)
	slices.SortFunc(files, func(a, b generator.GeneratedFile) int { return strings.Compare(a.Name, b.Name) })
	h := sha256.New()
	var goFiles int
	var others []string
	for _, f := range files {
		if !strings.HasSuffix(f.Name, ".go") {
			others = append(others, f.Name)
			continue
		}
		// Only the hashed files are written: README.md holds a timestamp,
		// so writing it would make two runs differ.
		r.writeOutput("generate/"+f.Name, f.Content)
		goFiles++
		h.Write([]byte(f.Name))
		h.Write([]byte{0})
		h.Write(f.Content)
		h.Write([]byte{0})
	}
	r.varying(step,
		fmt.Sprintf("go files %d  sha256 unstable", goFiles),
		fmt.Sprintf("go files %d  sha256 %s", goFiles, hex.EncodeToString(h.Sum(nil))))
	if len(others) > 0 {
		r.printf("other files (not hashed): %s", strings.Join(others, " "))
	}
}

func recordSelfDiff(r *record, pr *parser.ParseResult) {
	r.section("diff with itself")
	recordDiff(r, pr, pr, "changes")
}

// recordDiff records what differ reports from source to target.
func recordDiff(r *record, source, target *parser.ParseResult, label string) {
	dr, err := differ.DiffWithOptions(
		differ.WithSourceParsed(*source),
		differ.WithTargetParsed(*target),
		differ.WithMode(differ.ModeBreaking),
	)
	if err != nil {
		r.printf("%s: refused: %s", label, oneLine(err.Error()))
		return
	}
	r.printf("%s %d", label, len(dr.Changes))
	msgs := make([]message, len(dr.Changes))
	for i, c := range dr.Changes {
		msgs[i] = message{head: c.Severity.String() + " " + string(c.Type) + " " + string(c.Category), path: c.Path, text: c.Message}
	}
	r.list(msgs)
}

// collisionWarnings are the joiner warning categories that report a collision.
var collisionWarnings = []joiner.WarningCategory{
	joiner.WarnPathCollision,
	joiner.WarnSchemaCollision,
	joiner.WarnComponentCollision,
	joiner.WarnWebhookCollision,
	joiner.WarnExtensionCollision,
}

func recordSelfJoin(r *record, pr *parser.ParseResult) {
	r.section("join with itself (accept-left)")
	jr, err := joiner.JoinWithOptions(
		joiner.WithParsed(*pr, *pr),
		joiner.WithDefaultStrategy(joiner.StrategyAcceptLeft),
		joiner.WithPathStrategy(joiner.StrategyAcceptLeft),
		joiner.WithSchemaStrategy(joiner.StrategyAcceptLeft),
		joiner.WithComponentStrategy(joiner.StrategyAcceptLeft),
	)
	if err != nil {
		r.refused(err)
		return
	}
	var reported int
	msgs := make([]message, len(jr.StructuredWarnings))
	for i, w := range jr.StructuredWarnings {
		if slices.Contains(collisionWarnings, w.Category) {
			reported++
		}
		msgs[i] = message{head: w.Severity.String() + " " + string(w.Category), path: w.Path, text: w.Message}
	}
	r.printf("version %s", jr.Version)
	r.printf("collisions %d: %d reported by a collision warning, %d not reported", jr.CollisionCount, reported, jr.CollisionCount-reported)
	r.printf("warnings %d", len(jr.StructuredWarnings))
	r.list(msgs)
	r.printf("paths %d  operations %d  schemas %d", jr.Stats.PathCount, jr.Stats.OperationCount, jr.Stats.SchemaCount)
	recordOutput(r, "output", "join", jr.Document, jr.SourceFormat)
	recordDiff(r, pr, jr.ToParseResult(), "changes from source")
}
