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
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/erraggy/oastools/fixer"
	"github.com/erraggy/oastools/internal/corpustest"
	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	updateRecords = flag.Bool("corpus.update", false, "rewrite testdata/corpus/records instead of comparing")
	vendoredOnly  = flag.Bool("corpus.vendored", false, "run only the documents committed under testdata/corpus/vendored, which are the ones CI has")
	fullRecordDir = flag.String("corpus.full", "", "also write each record with every message list unabridged, and every output document, under the absolute `dir`, which must be new, empty, or one an earlier run wrote")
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
	require.True(t, filepath.IsAbs(dir), "cannot locate the repository: the records path %q is not absolute, as when the tests are built with -trimpath; run them without -trimpath", dir)
	if *updateRecords {
		require.NoError(t, os.MkdirAll(dir, 0o755))
	}
	// full is the -corpus.full directory as adoptFullDir checked it, empty
	// without the flag.
	var full string
	if *fullRecordDir != "" {
		var err error
		full, err = adoptFullDir(*fullRecordDir, repoRoot())
		require.NoError(t, err)
	}

	known := make(map[string]bool, len(corpustest.Corpus))
	names := make(map[string]bool, len(corpustest.Corpus))
	for _, spec := range corpustest.Corpus {
		known[spec.Name+".txt"] = true
		names[spec.Name] = true
		if *vendoredOnly && !spec.Vendored {
			// A document that is left out leaves no earlier output behind.
			if full != "" {
				require.NoError(t, clearFullOutputs(full, spec.Name))
			}
			continue
		}
		t.Run(spec.Name, func(t *testing.T) {
			// Nor does one that is skipped or fails.
			if full != "" {
				require.NoError(t, clearFullOutputs(full, spec.Name))
			}
			corpustest.SkipIfNotCached(t, spec)
			start := time.Now()
			rec := buildRecord(t, spec, full)
			t.Logf("%s recorded in %s", spec.Name, time.Since(start).Round(time.Millisecond))

			if full != "" {
				require.NoError(t, os.WriteFile(filepath.Join(full, spec.Name+".txt"), []byte(rec.full.String()), 0o644))
			}
			p := filepath.Join(dir, spec.Name+".txt")
			got := rec.short.String()
			if *updateRecords {
				// A case-insensitive file system would write into a record whose
				// name differs only in case and keep that name, so the file is
				// removed first.
				if err := os.Remove(p); err != nil {
					require.ErrorIs(t, err, fs.ErrNotExist)
				}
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

	// The outputs under a name no manifest entry has are removed too.
	if full != "" {
		removed, err := removeStaleFullOutputs(full, names)
		require.NoError(t, err)
		for _, name := range removed {
			t.Logf("removed %s from -corpus.full: no manifest entry", name)
		}
	}

	// A record is a .txt file; any other file in dir is left alone.
	t.Run("NoStrayRecords", func(t *testing.T) {
		entries, err := os.ReadDir(dir)
		if errors.Is(err, fs.ErrNotExist) {
			return
		}
		require.NoError(t, err)
		stored := make(map[string]bool, len(entries))
		for _, e := range entries {
			stored[e.Name()] = true
		}
		// folded gives, for a record name in lower case, the name as the
		// manifest spells it.
		folded := make(map[string]string, len(known))
		for name := range known {
			folded[strings.ToLower(name)] = name
		}
		for _, e := range entries {
			if known[e.Name()] || !strings.HasSuffix(e.Name(), ".txt") {
				continue
			}
			// A record whose name differs from an entry's only in case, with no
			// record under the entry's own spelling, is that entry's record.
			if want, ok := folded[strings.ToLower(e.Name())]; ok && !stored[want] {
				if *updateRecords {
					require.NoError(t, os.Rename(filepath.Join(dir, e.Name()), filepath.Join(dir, want)))
					t.Logf("renamed %s to %s, as the manifest spells it", e.Name(), want)
					continue
				}
				assert.Failf(t, "corpus record misnamed",
					"testdata/corpus/records/%s differs only in case from %s: run 'git mv %s x.tmp' and 'git mv x.tmp %s' in that directory, since git on a case-insensitive volume does not stage a case-only rename", e.Name(), want, e.Name(), want)
				continue
			}
			if *updateRecords {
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
	t           *testing.T
	short, full strings.Builder
	clean       *strings.Replacer
	unstable    map[string]unstableStep
	out         string // where every output document is written; empty without -corpus.full
	ext         string // the source format's file extension
}

// newRecord starts spec's record; full is the -corpus.full directory, or empty.
func newRecord(t *testing.T, spec corpustest.SpecInfo, full string) *record {
	r := &record{
		t:        t,
		clean:    pathReplacer(corpustest.CorpusDir(), repoRoot(), string(filepath.Separator)),
		unstable: unstableSteps[spec.Name],
		ext:      "." + spec.Format,
	}
	if full != "" {
		r.out = filepath.Join(full, spec.Name)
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
	if _, ok := r.unstable[step]; ok {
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

// listIn is list for a step that may be unstable for this document.
func (r *record) listIn(step string, msgs []message) {
	for i := range msgs {
		msgs[i].path = r.clean.Replace(msgs[i].path)
		msgs[i].text = r.clean.Replace(msgs[i].text)
		msgs[i].detail = r.clean.Replace(msgs[i].detail)
	}
	for _, l := range messageLines(msgs) {
		r.full.WriteString("  " + l + "\n")
	}
	u, unstable := r.unstable[step]
	if unstable && u.paths == nil {
		r.short.WriteString("  list unstable\n")
		return
	}
	short := msgs
	if unstable {
		short = slices.Clone(msgs)
		for i := range short {
			if u.paths.MatchString(short[i].text) {
				short[i].path = "unstable"
			}
		}
	}
	for _, l := range listLines(short) {
		r.short.WriteString("  " + l + "\n")
	}
}

// writeOutput writes an output document under the -corpus.full directory.
func (r *record) writeOutput(name string, data []byte) {
	if r.out == "" {
		return
	}
	require.True(r.t, filepath.IsLocal(name), "output name %q leaves the output directory", name)
	p := filepath.Join(r.out, name)
	require.NoError(r.t, os.MkdirAll(filepath.Dir(p), 0o755))
	require.NoError(r.t, os.WriteFile(p, data, 0o644))
}

// fingerprint is the sha256 of the parsed document as encoding/json writes it.
// It sees every field JSON writes, and not json:"-" fields, ParseResult.Data
// or the source map.
func fingerprint(t *testing.T, pr *parser.ParseResult) string {
	t.Helper()
	data, err := json.Marshal(pr.Document)
	require.NoError(t, err)
	return sha256Hex(data)
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// buildRecord parses spec once and records each step run from that parse,
// writing every output document under full unless it is empty.
func buildRecord(t *testing.T, spec corpustest.SpecInfo, full string) *record {
	t.Helper()
	r := newRecord(t, spec, full)
	r.printf("%s", recordHeader(spec))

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
		require.Equal(t, want, fingerprint(t, pr), "%s changed the shared parse result of %s", name, spec.Name)
	}

	step("write back", recordWriteBack)
	step("validate", recordValidate)
	step("fix default", func(r *record, pr *parser.ParseResult) { recordFix(r, pr, "default fix types", "fix-default") })
	step("fix all", func(r *record, pr *parser.ParseResult) {
		recordFix(r, pr, "all fix types", "fix-all", fixer.WithEnabledFixes(allFixTypes...))
	})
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

// recordWriteBack records the parsed document written back in its own
// format: an output whose sha256 equals it is the parse written back unchanged.
func recordWriteBack(r *record, pr *parser.ParseResult) {
	recordOutput(r, "written back", "written-back", pr.Document, pr.SourceFormat)
}
