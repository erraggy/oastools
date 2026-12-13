package corpus

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/erraggy/oastools/internal/corpustest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// recordHeader is the first line of spec's record.
func recordHeader(spec corpustest.SpecInfo) string {
	return fmt.Sprintf("document %s  oas %s  %s  sha256 %s", spec.Name, spec.OASVersion, spec.Format, spec.SHA256)
}

// stepGenerate is the step name recordGenerate passes to varying and listIn.
const stepGenerate = "generate"

// unstableStepNames are the step names the records code passes to varying and
// listIn, so the only keys unstableSteps can usefully hold.
var unstableStepNames = []string{stepGenerate}

// unstableStep says what of a step's record differs between two runs of the
// same code. The short record writes "unstable" in its place; the full record
// keeps the values.
type unstableStep struct {
	// paths matches the text of the messages whose path varies. Nil masks the
	// step's whole message list.
	paths *regexp.Regexp
}

// unstableSteps names, per document, the steps whose record varies between
// runs.
var unstableSteps = map[string]map[string]unstableStep{
	// #590: the schemas "Model" and "model" both become the Go type Model and
	// map iteration order picks the one generated, so the type count, the
	// skipped schema's path and the generated files vary.
	"OpenAI": {stepGenerate: {paths: regexp.MustCompile(`^duplicate type name `)}},
}

// pathReplacer spells the corpus directory and the repository root, joined to
// what follows them by sep, from <corpus>/ and <repo>/, so a record holds no
// path to the checkout. A path into the vendored directory is written with
// slashes throughout.
func pathReplacer(corpusDir, root, sep string) *strings.Replacer {
	return strings.NewReplacer(
		corpusDir+sep+"vendored"+sep, "<corpus>/vendored/",
		corpusDir+sep, "<corpus>/",
		root+sep, "<repo>/",
		root, "<repo>",
	)
}

// removeStaleFullOutputs removes from a -corpus.full directory each record
// (a file <X>.txt) and output directory (<X>) whose X has the form of a
// manifest name (corpustest.IsDocumentName) and is not in names, and returns
// what it removed. It leaves fullDirMarker and every other entry alone.
func removeStaleFullOutputs(dir string, names map[string]bool) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var removed []string
	for _, e := range entries {
		x := e.Name()
		if !e.IsDir() {
			var ok bool
			if x, ok = strings.CutSuffix(x, ".txt"); !ok {
				continue
			}
		}
		if !corpustest.IsDocumentName(x) || names[x] {
			continue
		}
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			return removed, err
		}
		removed = append(removed, e.Name())
	}
	return removed, nil
}

// TestRecordsMatchManifest checks, without the corpus documents, that
// every manifest entry has a committed record whose first line is the header
// the records test writes for it, so a moved pin or a new entry fails here
// until its record is rewritten. go test runs in this package's directory, so
// the records are read relative to it.
func TestRecordsMatchManifest(t *testing.T) {
	dir := filepath.Join("..", "..", "testdata", "corpus", "records")
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	stored := make(map[string]bool, len(entries))
	for _, e := range entries {
		stored[e.Name()] = true
	}
	for _, spec := range corpustest.Corpus {
		t.Run(spec.Name, func(t *testing.T) {
			first, err := firstLine(filepath.Join(dir, spec.Name+".txt"))
			// A case-insensitive file system opens a record whose name differs
			// only in case; a case-sensitive one does not.
			if err == nil && !stored[spec.Name+".txt"] {
				require.Failf(t, "corpus record misnamed",
					"the record of %s is stored under a name that differs from %s.txt only in case: rename it with 'git mv', since git on a case-insensitive volume does not stage a case-only rename", spec.Name, spec.Name)
			}
			if errors.Is(err, fs.ErrNotExist) {
				require.Failf(t, "corpus record missing",
					"%s has no record at testdata/corpus/records/%s.txt: run 'make corpus-download' and 'make corpus-record', and review the new file", spec.Name, spec.Name)
			}
			require.NoError(t, err)
			assert.Equal(t, recordHeader(spec), first,
				"the first line of the record of %s does not match its entry in internal/corpustest/sources.json: run 'make corpus-download' and 'make corpus-record', and review 'git diff testdata/corpus/records'", spec.Name)
		})
	}
}

// firstLine returns the first line of the file at p.
func firstLine(p string) (string, error) {
	data, err := os.ReadFile(p) //nolint:gosec // a record path built from the manifest
	if err != nil {
		return "", err
	}
	line, _, _ := strings.Cut(string(data), "\n")
	return line, nil
}

func TestUnstableSteps(t *testing.T) {
	for name, steps := range unstableSteps {
		assert.NotNil(t, corpustest.GetByName(name), "unstableSteps names %s, which has no manifest entry", name)
		for step := range steps {
			assert.True(t, slices.Contains(unstableStepNames, step),
				"unstableSteps gives %s the step %q, which the records code never passes to varying or listIn", name, step)
		}
	}
}

func TestPathReplacer(t *testing.T) {
	r := pathReplacer(`C:\src\oastools\testdata\corpus`, `C:\src\oastools`, `\`)
	assert.Equal(t, "open <corpus>/vendored/petstore-v30.json: denied",
		r.Replace(`open C:\src\oastools\testdata\corpus\vendored\petstore-v30.json: denied`))
	assert.Equal(t, "open <corpus>/stripe.yaml", r.Replace(`open C:\src\oastools\testdata\corpus\stripe.yaml`))
	assert.Equal(t, "in <repo>/x and <repo>", r.Replace(`in C:\src\oastools\x and C:\src\oastools`))

	r = pathReplacer("/src/oastools/testdata/corpus", "/src/oastools", "/")
	assert.Equal(t, "open <corpus>/vendored/a.json and <corpus>/b.json from <repo>",
		r.Replace("open /src/oastools/testdata/corpus/vendored/a.json and /src/oastools/testdata/corpus/b.json from /src/oastools"))
}

func TestRemoveStaleFullOutputs(t *testing.T) {
	dir := t.TempDir()
	files := []string{"Kept.txt", "Gone.txt", fullDirMarker, "notes", "lower.txt", "Gone.json", "Stray"}
	for _, name := range files {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o600))
	}
	for _, name := range []string{"Kept", "Gone", ".git", "Other.txt"} {
		require.NoError(t, os.MkdirAll(filepath.Join(dir, name, "generate"), 0o750))
	}

	removed, err := removeStaleFullOutputs(dir, map[string]bool{"Kept": true})
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"Gone", "Gone.txt"}, removed)

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	left := make([]string, 0, len(entries))
	for _, e := range entries {
		left = append(left, e.Name())
	}
	assert.ElementsMatch(t, []string{"Kept.txt", "Kept", fullDirMarker, "notes", "lower.txt", "Gone.json", "Stray", ".git", "Other.txt"}, left)

	_, err = removeStaleFullOutputs(filepath.Join(dir, "missing"), nil)
	assert.Error(t, err)
}
