package corpustest

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

// SpecInfo contains metadata about a corpus specification.
//
// IsLarge does three things: GetSpecs, GetValidSpecs, GetInvalidSpecs and
// GetParseableSpecs leave the spec out when includeLarge is false,
// GetLargeSpecs returns only such specs, and SkipLargeInShortMode skips it
// under -short.
type SpecInfo struct {
	Name             string // Identifier used by GetByName (e.g., "Stripe")
	Filename         string // File name under testdata/corpus/ (or its vendored/ directory)
	OASVersion       string // The document's own openapi or swagger value
	Format           string // "json" or "yaml"
	SizeBytes        int64  // Exact size of the pinned bytes
	SHA256           string // Hex sha256 of the pinned bytes
	Vendored         bool   // Committed under testdata/corpus/vendored/
	ExpectedValid    bool   // Whether strict validation should pass
	ExpectedErrors   int    // Error count under strict validation
	IsLarge          bool   // Set by hand on the documents slowest to process, by no size rule
	HasParsingIssues bool   // True if spec uses features our parser doesn't handle
}

// GetLocalPath returns the path to the spec file: under
// testdata/corpus/vendored/ for a vendored document, testdata/corpus/ otherwise.
func (s SpecInfo) GetLocalPath() string {
	return source{Filename: s.Filename, Vendored: s.Vendored}.localPath(CorpusDir())
}

// manifest holds the entries of the embedded sources.json, in its order.
// manifestErr is every fault the full check of sources.json finds, such as an
// entry 'make corpus-update' has not pinned yet or a field the manifest does
// not define; SkipIfNotCached and Download refuse to run while it is set.
// Update reads sources.json from disk and checks it itself.
var manifest, manifestErr = loadManifest(embeddedManifest)

// Corpus describes each document in internal/corpustest/sources.json,
// smallest first.
var Corpus = specInfos(manifest)

// loadManifest decodes raw and returns its entries with every fault the full
// check finds. It panics only when raw is not an array of entries or holds
// none, so Corpus is never empty without notice.
func loadManifest(raw []byte) ([]source, error) {
	sources, err := decodeManifest(raw, false)
	if err == nil && len(sources) == 0 {
		err = errors.New("corpustest: manifest has no entries")
	}
	if err != nil {
		panic(err)
	}
	_, err = parseManifest(raw, true)
	return sources, err
}

// manifestReady wraps a manifest fault with what to do about it.
func manifestReady(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("corpustest: internal/corpustest/sources.json fails its check: %w; correct what is named, or, where it names an empty commit, sha256, sizeBytes or oasVersion, run 'make corpus-update' to fill it in", err)
}

func specInfos(sources []source) []SpecInfo {
	specs := make([]SpecInfo, len(sources))
	for i, s := range sources {
		specs[i] = s.specInfo()
	}
	return specs
}

// packageDir returns this package's source directory as runtime.Caller reports
// it: absolute in an ordinary build, and module-relative
// (github.com/erraggy/oastools/internal/corpustest) in a -trimpath build, which
// would resolve against the working directory and find nothing there.
// checkPath and checkedManifestPath refuse a path that is not absolute, so in
// such a build SkipIfNotCached fails its test, rather than skipping it as
// though the corpus had not been downloaded, and the corpus tool refuses to
// run. It panics when runtime.Caller reports no location.
func packageDir() string {
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		panic("corpustest: cannot resolve this file's location")
	}
	return filepath.Dir(thisFile)
}

// CorpusDir returns the path to the corpus directory, from packageDir.
func CorpusDir() string {
	return corpusDirFor(packageDir())
}

// corpusDirFor returns testdata/corpus at the repository root holding the
// package directory pkgDir (internal/corpustest).
func corpusDirFor(pkgDir string) string {
	return filepath.Join(filepath.Dir(filepath.Dir(pkgDir)), "testdata", "corpus")
}

// checkedManifestPath returns sources.json in pkgDir, refusing a directory that
// is not absolute (as runtime.Caller reports under -trimpath) or that lacks it.
func checkedManifestPath(pkgDir string) (string, error) {
	if !filepath.IsAbs(pkgDir) {
		return "", fmt.Errorf("corpustest: this package's directory %q is not an absolute path (was the tool built with -trimpath?); run it with 'go run' from the repository", pkgDir)
	}
	p := filepath.Join(pkgDir, "sources.json")
	if _, err := os.Stat(p); err != nil {
		return "", fmt.Errorf("corpustest: sources.json not found in %s: %w", pkgDir, err)
	}
	return p, nil
}

// GetSpecs returns every spec, or with includeLarge false every spec not
// marked IsLarge.
func GetSpecs(includeLarge bool) []SpecInfo {
	result := make([]SpecInfo, 0, len(Corpus))
	for _, spec := range Corpus {
		if !includeLarge && spec.IsLarge {
			continue
		}
		result = append(result, spec)
	}
	return result
}

// GetValidSpecs returns only specs expected to pass validation.
func GetValidSpecs(includeLarge bool) []SpecInfo {
	result := make([]SpecInfo, 0)
	for _, spec := range GetSpecs(includeLarge) {
		if spec.ExpectedValid {
			result = append(result, spec)
		}
	}
	return result
}

// GetInvalidSpecs returns only specs expected to fail validation.
func GetInvalidSpecs(includeLarge bool) []SpecInfo {
	result := make([]SpecInfo, 0)
	for _, spec := range GetSpecs(includeLarge) {
		if !spec.ExpectedValid {
			result = append(result, spec)
		}
	}
	return result
}

// GetLargeSpecs returns only the specifications marked large.
func GetLargeSpecs() []SpecInfo {
	result := make([]SpecInfo, 0)
	for _, spec := range Corpus {
		if spec.IsLarge {
			result = append(result, spec)
		}
	}
	return result
}

// GetByName returns a spec by name, or nil if not found.
func GetByName(name string) *SpecInfo {
	for i := range Corpus {
		if Corpus[i].Name == name {
			return &Corpus[i]
		}
	}
	return nil
}

// SkipIfNotCached skips the test if a downloaded document is not present. It
// fails the test instead when sources.json fails its check, the corpus path is
// not absolute (as under -trimpath), a vendored document is missing, the
// document cannot be read, or its bytes differ from the manifest.
func SkipIfNotCached(t testing.TB, spec SpecInfo) {
	t.Helper()
	if err := manifestReady(manifestErr); err != nil {
		require.Fail(t, err.Error())
	}
	skip, err := checkPath(spec.GetLocalPath(), spec)
	if err != nil {
		require.Fail(t, err.Error())
	}
	if skip != "" {
		t.Skip(skip)
	}
}

// checkPath decides whether a test of spec, kept at p, can run: it returns a
// reason to skip, an error that should fail the test, or neither.
func checkPath(p string, spec SpecInfo) (string, error) {
	if !filepath.IsAbs(p) {
		return "", fmt.Errorf("corpustest: cannot locate the repository: the corpus path %q is not absolute, as when the tests are built with -trimpath; run them without -trimpath", p)
	}
	got, err := fileDigestOnce(p)
	switch {
	case errors.Is(err, fs.ErrNotExist) && spec.Vendored:
		return "", fmt.Errorf("corpustest: vendored corpus document %s is missing: restore it with 'git checkout -- %s'", p, p)
	case errors.Is(err, fs.ErrNotExist):
		return fmt.Sprintf("Corpus file %s not cached locally; run 'make corpus-download' to fetch", spec.Filename), nil
	case err != nil:
		return "", fmt.Errorf("corpustest: reading corpus document %s: %w", p, err)
	}
	if mismatch := got.mismatch(spec.SHA256, spec.SizeBytes); mismatch != "" {
		if spec.Vendored {
			return "", fmt.Errorf("corpustest: vendored corpus document %s %s: restore it with 'git checkout -- %s', or run 'make corpus-update' if upstream moved on purpose", p, mismatch, p)
		}
		return "", fmt.Errorf("corpustest: corpus document %s %s: run 'make corpus-download' to replace it", p, mismatch)
	}
	return "", nil
}

// digest identifies a file's bytes.
type digest struct {
	sha256 string
	size   int64
}

// mismatch describes how d differs from the recorded checksum and size, or is
// empty when it does not.
func (d digest) mismatch(sha string, size int64) string {
	switch {
	case d.sha256 != sha:
		return fmt.Sprintf("has sha256 %s, the manifest records %s", d.sha256, sha)
	case d.size != size:
		return fmt.Sprintf("has %d bytes, the manifest records %d", d.size, size)
	}
	return ""
}

// fileDigests memoizes fileDigest by path for the life of the process.
var fileDigests sync.Map

func fileDigestOnce(p string) (digest, error) {
	f, _ := fileDigests.LoadOrStore(p, sync.OnceValues(func() (digest, error) {
		return fileDigest(p)
	}))
	return f.(func() (digest, error))()
}

// fileDigest returns the sha256 and size of the file at p.
func fileDigest(p string) (digest, error) {
	f, err := os.Open(p) //nolint:gosec // p is a corpus path built from the manifest
	if err != nil {
		return digest{}, err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return digest{}, err
	}
	return digest{sha256: hex.EncodeToString(h.Sum(nil)), size: n}, nil
}

// SkipLargeInShortMode skips a spec marked IsLarge when the tests run with -short.
func SkipLargeInShortMode(t testing.TB, spec SpecInfo) {
	t.Helper()
	if testing.Short() && spec.IsLarge {
		t.Skipf("Skipping large spec %s in short mode", spec.Name)
	}
}

// SkipIfHasParsingIssues skips specs that have known parsing issues.
func SkipIfHasParsingIssues(t testing.TB, spec SpecInfo) {
	t.Helper()
	if spec.HasParsingIssues {
		t.Skipf("Skipping %s: has known parsing issues", spec.Name)
	}
}

// GetParseableSpecs returns only specs without known parsing issues.
func GetParseableSpecs(includeLarge bool) []SpecInfo {
	result := make([]SpecInfo, 0)
	for _, spec := range GetSpecs(includeLarge) {
		if !spec.HasParsingIssues {
			result = append(result, spec)
		}
	}
	return result
}
