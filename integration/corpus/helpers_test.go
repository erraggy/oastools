//go:build integration

package corpus

import (
	"testing"

	"github.com/erraggy/oastools/fixer"
	"github.com/erraggy/oastools/internal/corpustest"
	"github.com/erraggy/oastools/parser"
	"github.com/erraggy/oastools/validator"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// parseCorpusSpec parses a corpus spec by name, skipping if not cached.
func parseCorpusSpec(t *testing.T, name string) *parser.ParseResult {
	t.Helper()
	spec := corpustest.GetByName(name)
	require.NotNilf(t, spec, "Corpus spec %q not found", name)
	corpustest.SkipIfNotCached(t, *spec)

	result, err := parser.ParseWithOptions(
		parser.WithFilePath(spec.GetLocalPath()),
	)
	require.NoError(t, err, "Failed to parse %s", name)
	// Note: Some corpus specs have validation errors but can still be parsed.
	// We don't require result.Errors to be empty since these are real-world specs.
	return result
}

// assertFixCount asserts that a FixResult has the expected fix count within tolerance.
func assertFixCount(t *testing.T, result *fixer.FixResult, expected, tolerance int) {
	t.Helper()
	diff := abs(result.FixCount - expected)
	assert.LessOrEqual(t, diff, tolerance,
		"Fix count %d not within %d of expected %d",
		result.FixCount, tolerance, expected)
}

// countFixesByType counts fixes of a specific type.
func countFixesByType(result *fixer.FixResult, fixType fixer.FixType) int {
	count := 0
	for _, fix := range result.Fixes {
		if fix.Type == fixType {
			count++
		}
	}
	return count
}

// fixPathsByType returns the paths of the fixes of a specific type.
func fixPathsByType(result *fixer.FixResult, fixType fixer.FixType) []string {
	var paths []string
	for _, fix := range result.Fixes {
		if fix.Type == fixType {
			paths = append(paths, fix.Path)
		}
	}
	return paths
}

// assertStillValid asserts that the fixed document validates without errors, so
// that pruning something still referenced fails whatever the fix count says.
// It applies to specs that are valid before fixing.
func assertStillValid(t *testing.T, result *fixer.FixResult) {
	t.Helper()
	validation, err := validator.ValidateWithOptions(
		validator.WithParsed(*result.ToParseResult()),
	)
	require.NoError(t, err)
	assert.Empty(t, validation.Errors, "fixed document should have no validation errors")
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}
