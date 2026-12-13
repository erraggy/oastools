//go:build integration

package corpus

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/erraggy/oastools/cmd/oastools/commands"
	"github.com/erraggy/oastools/internal/corpustest"
	"github.com/erraggy/oastools/parser"
	"github.com/erraggy/oastools/validator"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	updateRecords = flag.Bool("corpus.update", false, "rewrite testdata/corpus/records instead of comparing")
	fullRecordDir = flag.String("corpus.full", "", "also write each record with every message list unabridged to `dir`")
)

// recordsDir holds one committed record per corpus document.
func recordsDir() string {
	return filepath.Join(corpustest.CorpusDir(), "records")
}

// TestCorpusRecords recomputes the record of each available corpus document
// and compares it with the committed one, or rewrites it with -corpus.update.
// Documents run one at a time: the largest needs several gigabytes.
func TestCorpusRecords(t *testing.T) {
	dir := recordsDir()
	if *updateRecords {
		require.NoError(t, os.MkdirAll(dir, 0o755))
	}
	if *fullRecordDir != "" {
		require.NoError(t, os.MkdirAll(*fullRecordDir, 0o755))
	}

	known := make(map[string]bool, len(corpustest.Corpus))
	for _, spec := range corpustest.Corpus {
		known[spec.Name+".txt"] = true
		t.Run(spec.Name, func(t *testing.T) {
			corpustest.SkipIfNotCached(t, spec)
			start := time.Now()
			rec := buildRecord(t, spec)
			t.Logf("%s recorded in %s", spec.Name, time.Since(start).Round(time.Millisecond))

			if *fullRecordDir != "" {
				require.NoError(t, os.WriteFile(filepath.Join(*fullRecordDir, spec.Name+".txt"), []byte(rec.full.String()), 0o644))
			}
			p := filepath.Join(dir, spec.Name+".txt")
			got := rec.short.String()
			if *updateRecords {
				require.NoError(t, os.WriteFile(p, []byte(got), 0o644))
				return
			}
			want, err := os.ReadFile(p)
			if errors.Is(err, fs.ErrNotExist) {
				require.Failf(t, "corpus record missing",
					"%s has no record at testdata/corpus/records/%s.txt: run 'make corpus-record' and review the new file", spec.Name, spec.Name)
			}
			require.NoError(t, err)
			assert.Equal(t, string(want), got,
				"the record of %s changed: run 'make corpus-record' and review 'git diff testdata/corpus/records'", spec.Name)
		})
	}

	t.Run("NoStrayRecords", func(t *testing.T) {
		for name := range unstableSteps {
			assert.True(t, known[name+".txt"], "unstableSteps names %s, which has no manifest entry", name)
		}
		entries, err := os.ReadDir(dir)
		if errors.Is(err, fs.ErrNotExist) {
			return
		}
		require.NoError(t, err)
		for _, e := range entries {
			if known[e.Name()] {
				continue
			}
			if *updateRecords && strings.HasSuffix(e.Name(), ".txt") {
				require.NoError(t, os.Remove(filepath.Join(dir, e.Name())))
				t.Logf("removed %s: no manifest entry", e.Name())
				continue
			}
			assert.Failf(t, "stray corpus record",
				"testdata/corpus/records/%s names no entry in internal/corpustest/sources.json: run 'make corpus-record' to remove it", e.Name())
		}
	})
}

// record is a document's record twice over: short abridges long message
// lists, full keeps every message.
type record struct {
	short, full strings.Builder
	clean       *strings.Replacer
	unstable    map[string]bool // steps whose output differs between runs
}

// unstableSteps names, per document, the steps whose output differs between
// two runs of the same code. The short record writes "unstable" in place of
// such a step's varying values; the full record keeps them.
var unstableSteps = map[string][]string{
	// The schemas "Model" and "model" both become the Go type Model, and
	// which one is generated depends on map iteration order.
	"OpenAI": {"generate"},
}

func newRecord(name string) *record {
	sep := string(filepath.Separator)
	r := &record{
		clean: strings.NewReplacer(
			corpustest.CorpusDir()+sep, "<corpus>/",
			repoRoot()+sep, "<repo>/",
			repoRoot(), "<repo>",
		),
		unstable: make(map[string]bool),
	}
	for _, step := range unstableSteps[name] {
		r.unstable[step] = true
	}
	return r
}

// repoRoot is the repository's absolute path, which a record must not hold.
func repoRoot() string {
	return filepath.Dir(filepath.Dir(corpustest.CorpusDir()))
}

func (r *record) printf(format string, args ...any) {
	s := r.clean.Replace(fmt.Sprintf(format, args...)) + "\n"
	r.short.WriteString(s)
	r.full.WriteString(s)
}

// varying writes actual to the full record, and to the short one unless step
// is unstable for this document, where it writes placeholder instead.
func (r *record) varying(step, placeholder, actual string) {
	actual = r.clean.Replace(actual) + "\n"
	r.full.WriteString(actual)
	if r.unstable[step] {
		r.short.WriteString(placeholder + "\n")
		return
	}
	r.short.WriteString(actual)
}

func (r *record) section(title string) {
	r.printf("\n== %s", title)
}

func (r *record) refused(err error) {
	r.printf("refused: %s", oneLine(err.Error()))
}

// list writes msgs indented, abridged in the short record only.
func (r *record) list(msgs []message) {
	r.listIn("", msgs)
}

// listIn is list for a step that may be unstable, whose short record then
// says only that the list is.
func (r *record) listIn(step string, msgs []message) {
	for i := range msgs {
		msgs[i].path = r.clean.Replace(msgs[i].path)
		msgs[i].text = r.clean.Replace(msgs[i].text)
	}
	if r.unstable[step] {
		r.short.WriteString("  list unstable\n")
	} else {
		for _, l := range listLines(msgs) {
			r.short.WriteString("  " + l + "\n")
		}
	}
	for _, l := range messageLines(msgs) {
		r.full.WriteString("  " + l + "\n")
	}
}

// issueMessages spells validator, converter and generator issues, which share
// one type.
func issueMessages(list []validator.ValidationError) []message {
	msgs := make([]message, len(list))
	for i, is := range list {
		text := is.Message
		if is.Context != "" {
			text += " (context: " + is.Context + ")"
		}
		msgs[i] = message{head: is.Severity.String(), path: is.Path, text: text}
	}
	return msgs
}

// marshalSHA256 marshals doc the way the CLI writes it and returns the bytes
// with their hex sha256.
func marshalSHA256(doc any, format parser.SourceFormat) ([]byte, string, error) {
	data, err := commands.MarshalDocument(doc, format)
	if err != nil {
		return nil, "", err
	}
	return data, sha256Hex(data), nil
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// fingerprint identifies the parsed document's content, so a step that changes
// the shared parse result is caught.
func fingerprint(t *testing.T, pr *parser.ParseResult) string {
	t.Helper()
	data, err := json.Marshal(pr.Document)
	require.NoError(t, err)
	return sha256Hex(data)
}

// convertTargets lists the versions a document of version is converted to.
func convertTargets(version string) []string {
	switch {
	case strings.HasPrefix(version, "2."):
		return []string{"3.0.3", "3.1.0", "3.2.0"}
	case strings.HasPrefix(version, "3.0."):
		return []string{"2.0", "3.1.0"}
	case strings.HasPrefix(version, "3.1."):
		return []string{"2.0", "3.0.3", "3.2.0"}
	case strings.HasPrefix(version, "3.2."):
		return []string{"2.0", "3.0.3", "3.1.0"}
	}
	return nil
}

// buildRecord parses spec once and records each step run from that parse.
func buildRecord(t *testing.T, spec corpustest.SpecInfo) *record {
	t.Helper()
	r := newRecord(spec.Name)
	r.printf("document %s  oas %s  %s  sha256 %s", spec.Name, spec.OASVersion, spec.Format, spec.SHA256)

	start := time.Now()
	pr, err := parser.ParseWithOptions(parser.WithFilePath(spec.GetLocalPath()))
	if testing.Verbose() {
		t.Logf("parse: %s", time.Since(start).Round(time.Millisecond))
	}
	r.section("parse")
	if err != nil {
		r.refused(err)
		return r
	}
	recordParse(r, pr)

	want := fingerprint(t, pr)
	step := func(name string, run func(*record, *parser.ParseResult)) {
		start := time.Now()
		run(r, pr)
		if testing.Verbose() {
			t.Logf("%s: %s", name, time.Since(start).Round(time.Millisecond))
		}
		assert.Equal(t, want, fingerprint(t, pr), "%s changed the shared parse result of %s", name, spec.Name)
	}

	step("marshal", recordMarshal)
	step("validate", recordValidate)
	step("fix", recordFix)
	for _, target := range convertTargets(pr.Version) {
		step("convert "+target, func(r *record, pr *parser.ParseResult) { recordConvert(r, pr, target) })
	}
	step("generate", recordGenerate)
	step("diff", recordSelfDiff)
	step("join", recordSelfJoin)
	return r
}

func recordParse(r *record, pr *parser.ParseResult) {
	r.printf("version %s  format %s", pr.Version, pr.SourceFormat)
	r.printf("errors %d  warnings %d", len(pr.Errors), len(pr.Warnings))
	msgs := make([]message, 0, len(pr.Errors)+len(pr.Warnings))
	for _, e := range pr.Errors {
		msgs = append(msgs, message{head: "error", text: e.Error()})
	}
	for _, w := range pr.Warnings {
		msgs = append(msgs, message{head: "warning", text: w})
	}
	r.list(msgs)
	r.printf("paths %d  operations %d  schemas %d", pr.Stats.PathCount, pr.Stats.OperationCount, pr.Stats.SchemaCount)
}

// recordMarshal records the parsed document written back in its own format,
// for comparing with the outputs below.
func recordMarshal(r *record, pr *parser.ParseResult) {
	if _, sum, err := marshalSHA256(pr.Document, pr.SourceFormat); err != nil {
		r.printf("marshaled: refused: %s", oneLine(err.Error()))
	} else {
		r.printf("marshaled sha256 %s", sum)
	}
}
