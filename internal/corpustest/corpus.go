package corpustest

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

const formatJSON = "json"

// SpecInfo contains metadata about a corpus specification.
type SpecInfo struct {
	Name             string // Human-readable name (e.g., "Stripe")
	Filename         string // Local filename in testdata/corpus/
	URL              string // Remote source URL
	OASVersion       string // Expected OAS version (e.g., "3.0.0", "2.0")
	Format           string // "json" or "yaml"
	ExpectedValid    bool   // Whether strict validation should pass
	ExpectedErrors   int    // Approximate error count if invalid (for tolerance)
	IsLarge          bool   // True if file size >5MB
	SizeBytes        int64  // Approximate file size in bytes
	HasParsingIssues bool   // True if spec uses features our parser doesn't handle
}

// GetLocalPath returns the absolute path to the cached spec file.
func (s SpecInfo) GetLocalPath() string {
	return filepath.Join(CorpusDir(), s.Filename)
}

// IsAvailable checks if the spec is cached locally.
func (s SpecInfo) IsAvailable() bool {
	_, err := os.Stat(s.GetLocalPath())
	return err == nil
}

// Corpus defines all 10 public specifications for integration testing.
// Specifications are ordered by size (smallest first) for faster test feedback.
var Corpus = []SpecInfo{
	{
		Name:           "Petstore",
		Filename:       "petstore-swagger.json",
		URL:            "https://petstore.swagger.io/v2/swagger.json",
		OASVersion:     "2.0",
		Format:         formatJSON,
		ExpectedValid:  true,
		ExpectedErrors: 0,
		IsLarge:        false,
		SizeBytes:      20_000,
	},
	{
		Name:           "DigitalOcean",
		Filename:       "digitalocean-public.v2.yaml",
		URL:            "https://api-engineering.nyc3.digitaloceanspaces.com/spec-ci/DigitalOcean-public.v2.yaml",
		OASVersion:     "3.0.0",
		Format:         "yaml",
		ExpectedValid:  true,
		ExpectedErrors: 0, // Was 128 (and 496 before #374) until a required name stopped needing a local property (#605)
		IsLarge:        false,
		SizeBytes:      2_500_000,
		// Note: Uses bundled version from DigitalOcean's CI. The unbundled source
		// uses non-standard $ref in info.description and 1,300+ external ref files.
	},
	{
		Name:           "Asana",
		Filename:       "asana-oas.yaml",
		URL:            "https://raw.githubusercontent.com/Asana/openapi/master/defs/asana_oas.yaml",
		OASVersion:     "3.0.0",
		Format:         "yaml",
		ExpectedValid:  true,
		ExpectedErrors: 0, // Was 9 (and 302 before #374) until a required name stopped needing a local property (#605) and a nullable 3.0 enum stopped rejecting null (#614)
		IsLarge:        false,
		SizeBytes:      405_000,
	},
	{
		Name:       "GoogleMaps",
		Filename:   "google-maps-platform.json",
		URL:        "https://raw.githubusercontent.com/googlemaps/openapi-specification/main/dist/google-maps-platform-openapi3.json",
		OASVersion: "3.0.3",
		Format:     formatJSON,
		// Valid, with 10 warnings. Two parameters declare `"type": "string"` with
		// `"enum": [0, 1, 2, 3, 4]`, five integers in a string-typed enum. The spec's
		// own description says the values "range between 0 and 4", so the type is the
		// mistake, not the enum. JSON Schema lets an enum hold a value of any type, so
		// the document is valid and the validator warns about each member (#614).
		//
		// It was an error from #423, when parameter schemas began to be validated,
		// until then. The earlier note below is still true of the $ref work it
		// describes.
		ExpectedValid:  true, // Was true after $ref parameter validation removed 228 false positives
		ExpectedErrors: 0,
		IsLarge:        false,
		SizeBytes:      500_000,
	},
	{
		Name:           "USNWS",
		Filename:       "nws-openapi.json",
		URL:            "https://api.weather.gov/openapi.json",
		OASVersion:     "3.0.3",
		Format:         formatJSON,
		ExpectedValid:  true, // Now valid: #374 resolved $ref path parameters, and every error this spec emitted was that false positive
		ExpectedErrors: 0,
		IsLarge:        false,
		SizeBytes:      800_000,
	},
	{
		Name:           "Plaid",
		Filename:       "plaid-2020-09-14.yml",
		URL:            "https://raw.githubusercontent.com/plaid/plaid-openapi/master/2020-09-14.yml",
		OASVersion:     "3.0.0",
		Format:         "yaml",
		ExpectedValid:  true,
		ExpectedErrors: 0, // Was 101 until a required name stopped needing a local property (#605), a nullable 3.0 enum stopped rejecting null, and a mismatched enum member became a warning (#614)
		IsLarge:        false,
		SizeBytes:      1_200_000,
	},
	{
		Name:           "Discord",
		Filename:       "discord-openapi.json",
		URL:            "https://raw.githubusercontent.com/discord/discord-api-spec/main/specs/openapi.json",
		OASVersion:     "3.1.0",
		Format:         formatJSON,
		ExpectedValid:  true,
		ExpectedErrors: 0,
		IsLarge:        false,
		SizeBytes:      3_000_000,
	},
	{
		Name:           "GitHub",
		Filename:       "github-api.json",
		URL:            "https://raw.githubusercontent.com/github/rest-api-description/main/descriptions/api.github.com/api.github.com.json",
		OASVersion:     "3.0.3",
		Format:         formatJSON,
		ExpectedValid:  false,
		ExpectedErrors: 2, // Was 115 (and 2224 before #374) until a required name stopped needing a local property (#605) and a nullable 3.0 enum stopped rejecting null (#614). The two left are the spec's own pairs of equivalent templated paths (#607)
		IsLarge:        false,
		SizeBytes:      5_000_000,
	},
	{
		Name:           "Stripe",
		Filename:       "stripe-spec3.json",
		URL:            "https://raw.githubusercontent.com/stripe/openapi/master/openapi/spec3.json",
		OASVersion:     "3.0.0",
		Format:         formatJSON,
		ExpectedValid:  true,
		ExpectedErrors: 0,
		IsLarge:        true,
		SizeBytes:      14_000_000,
	},
	{
		Name:           "MicrosoftGraph",
		Filename:       "msgraph-openapi.yaml",
		URL:            "https://raw.githubusercontent.com/microsoftgraph/msgraph-metadata/master/openapi/v1.0/openapi.yaml",
		OASVersion:     "3.0.4",
		Format:         "yaml",
		ExpectedValid:  true, // Now valid after fixing $ref parameter/requestBody validation (was 30,000 false positives!)
		ExpectedErrors: 0,
		IsLarge:        true,
		SizeBytes:      34_000_000,
	},
}

// CorpusDir returns the absolute path to the corpus directory.
//
// It panics rather than falling back to a relative path. runtime.Caller does not
// fail for depth 0 in any ordinary build, and "testdata/corpus" resolves against
// the working directory, which for `go test` is the package directory rather
// than the repository root: the fallback would find nothing and every corpus
// test would skip itself as though the corpus had not been downloaded.
func CorpusDir() string {
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		panic("corpustest: cannot resolve this file's location")
	}
	// Go up from internal/corpustest to project root
	projectRoot := filepath.Dir(filepath.Dir(filepath.Dir(thisFile)))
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

// GetOAS2Specs returns OAS 2.0 (Swagger) specifications.
func GetOAS2Specs() []SpecInfo {
	result := make([]SpecInfo, 0)
	for _, spec := range Corpus {
		if spec.OASVersion == "2.0" {
			result = append(result, spec)
		}
	}
	return result
}

// GetOAS3Specs returns OAS 3.x specifications.
func GetOAS3Specs(includeLarge bool) []SpecInfo {
	result := make([]SpecInfo, 0)
	for _, spec := range GetSpecs(includeLarge) {
		if spec.OASVersion != "2.0" {
			result = append(result, spec)
		}
	}
	return result
}

// GetLargeSpecs returns only large (>5MB) specifications.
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

// SkipIfNotCached skips the test if the corpus file is not available locally.
func SkipIfNotCached(t testing.TB, spec SpecInfo) {
	t.Helper()
	if !spec.IsAvailable() {
		t.Skipf("Corpus file %s not cached locally; run 'make corpus-download' to fetch", spec.Filename)
	}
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
