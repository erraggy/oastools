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
type SpecInfo struct {
	Name             string // Identifier used by GetByName (e.g., "Stripe")
	Filename         string // File name under testdata/corpus/ (or its vendored/ directory)
	URL              string // Download URL: the live URL, or the raw GitHub URL at Commit
	Commit           string // Pinned commit, empty for a live URL
	OASVersion       string // The document's own openapi or swagger value
	Format           string // "json" or "yaml"
	SizeBytes        int64  // Exact size of the pinned bytes
	SHA256           string // Hex sha256 of the pinned bytes
	Vendored         bool   // Committed under testdata/corpus/vendored/
	License          string // License the document is published under
	ExpectedValid    bool   // Whether strict validation should pass
	ExpectedErrors   int    // Error count under strict validation
	IsLarge          bool   // Left out of -short runs and GetSpecs(false)
	HasParsingIssues bool   // True if spec uses features our parser doesn't handle
}

// GetLocalPath returns the absolute path to the spec file: under
// testdata/corpus/vendored/ for a vendored document, testdata/corpus/ otherwise.
func (s SpecInfo) GetLocalPath() string {
	return source{Filename: s.Filename, Vendored: s.Vendored}.localPath(CorpusDir())
}

// IsAvailable checks if the spec is present locally.
func (s SpecInfo) IsAvailable() bool {
	_, err := os.Stat(s.GetLocalPath())
	return err == nil
}

// manifest holds the entries of the embedded sources.json, in its order.
var manifest = mustParseManifest()

// Corpus describes each document in internal/corpustest/sources.json,
// smallest first.
var Corpus = specInfos(manifest)

func mustParseManifest() []source {
	sources, err := parseManifest(embeddedManifest, true)
	if err != nil {
		panic(err)
	}
	return sources
}

func specInfos(sources []source) []SpecInfo {
	specs := make([]SpecInfo, len(sources))
	for i, s := range sources {
		specs[i] = s.specInfo()
	}
	return specs
}

// packageDir returns this package's source directory.
//
// It panics rather than falling back to a relative path. runtime.Caller does not
// fail for depth 0 in any ordinary build, and a relative path resolves against
// the working directory, which for `go test` is the package directory rather
// than the repository root: the fallback would find nothing and every corpus
// test would skip itself as though the corpus had not been downloaded.
func packageDir() string {
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		panic("corpustest: cannot resolve this file's location")
	}
	return filepath.Dir(thisFile)
}

// CorpusDir returns the absolute path to the corpus directory.
func CorpusDir() string {
	// Go up from internal/corpustest to project root
	projectRoot := filepath.Dir(filepath.Dir(packageDir()))
	return filepath.Join(projectRoot, "testdata", "corpus")
}

// GetSpecs returns specs filtered by the includeLarge flag.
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

// SkipIfNotCached skips the test if a downloaded document is not present. A
// vendored document that is missing, and a document whose bytes differ from the
// manifest, fail the test instead.
func SkipIfNotCached(t testing.TB, spec SpecInfo) {
	t.Helper()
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
	sum, err := fileSHA256Once(p)
	switch {
	case errors.Is(err, fs.ErrNotExist) && spec.Vendored:
		return "", fmt.Errorf("vendored corpus document %s is missing: it is committed to the repository", p)
	case errors.Is(err, fs.ErrNotExist):
		return fmt.Sprintf("Corpus file %s not cached locally; run 'make corpus-download' to fetch", spec.Filename), nil
	case err != nil:
		return "", fmt.Errorf("reading corpus document %s: %w", p, err)
	case sum != spec.SHA256:
		return "", fmt.Errorf("corpus document %s has sha256 %s, the manifest records %s: run 'make corpus-download' to replace it", p, sum, spec.SHA256)
	}
	return "", nil
}

// fileHashes memoizes fileSHA256 by path for the life of the process.
var fileHashes sync.Map

func fileSHA256Once(p string) (string, error) {
	f, _ := fileHashes.LoadOrStore(p, sync.OnceValues(func() (string, error) {
		return fileSHA256(p)
	}))
	return f.(func() (string, error))()
}

// fileSHA256 returns the hex sha256 of the file at p.
func fileSHA256(p string) (string, error) {
	f, err := os.Open(p) //nolint:gosec // p is a corpus path built from the manifest
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// SkipLargeInShortMode skips large specs when running with -short flag.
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
