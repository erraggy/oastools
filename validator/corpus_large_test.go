//go:build !short

package validator

import (
	"os"
	"testing"

	"github.com/erraggy/oastools/internal/corpustest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestCorpus_LargeSpecs_Validate validates each corpus specification marked IsLarge.
// This file is left out of a build with the short tag (go test -tags short),
// and the test skips when SKIP_LARGE_TESTS=1; the -short flag does not skip it.
func TestCorpus_LargeSpecs_Validate(t *testing.T) {
	if os.Getenv("SKIP_LARGE_TESTS") == "1" {
		t.Skip("Skipping large spec tests (SKIP_LARGE_TESTS=1)")
	}

	for _, spec := range corpustest.GetLargeSpecs() {
		t.Run(spec.Name, func(t *testing.T) {
			corpustest.SkipIfNotCached(t, spec)

			v := New()
			v.IncludeWarnings = false // Skip warnings for large specs

			result, err := v.Validate(spec.GetLocalPath())
			require.NoError(t, err, "Validation should complete for %s", spec.Name)
			require.NotNil(t, result)

			// Check expected validation outcome
			if spec.ExpectedValid {
				assert.True(t, result.Valid,
					"%s should be valid", spec.Name)
			} else {
				assert.False(t, result.Valid,
					"%s should be invalid", spec.Name)
			}

			t.Logf("%s: Valid=%v, Errors=%d",
				spec.Name, result.Valid, result.ErrorCount)
		})
	}
}

// TestCorpus_Stripe_Validate tests validation of the Stripe specification.
func TestCorpus_Stripe_Validate(t *testing.T) {
	if os.Getenv("SKIP_LARGE_TESTS") == "1" {
		t.Skip("Skipping large spec tests (SKIP_LARGE_TESTS=1)")
	}

	spec := corpustest.GetByName("Stripe")
	require.NotNil(t, spec)
	corpustest.SkipIfNotCached(t, *spec)

	v := New()
	v.IncludeWarnings = true

	result, err := v.Validate(spec.GetLocalPath())
	require.NoError(t, err)

	// Stripe should be valid
	assert.True(t, result.Valid, "Stripe should pass validation")

	t.Logf("Stripe: Valid=%v, Errors=%d, Warnings=%d",
		result.Valid, result.ErrorCount, result.WarningCount)
}

// TestCorpus_MicrosoftGraph_Validate tests validation of Microsoft Graph.
func TestCorpus_MicrosoftGraph_Validate(t *testing.T) {
	if os.Getenv("SKIP_LARGE_TESTS") == "1" {
		t.Skip("Skipping large spec tests (SKIP_LARGE_TESTS=1)")
	}

	spec := corpustest.GetByName("MicrosoftGraph")
	require.NotNil(t, spec)
	corpustest.SkipIfNotCached(t, *spec)

	v := New()
	v.IncludeWarnings = false // Too many warnings

	result, err := v.Validate(spec.GetLocalPath())
	require.NoError(t, err)

	// Microsoft Graph is now valid after fixing $ref parameter/requestBody validation
	// (previously had 30,000+ false positives)
	assert.True(t, result.Valid, "Microsoft Graph should pass validation")

	t.Logf("Microsoft Graph: Valid=%v, Errors=%d",
		result.Valid, result.ErrorCount)
}

// Note: BenchmarkCorpus_LargeSpecs_Validate has been moved to corpus_bench_test.go
// Run with: go test -tags=corpus -bench=BenchmarkCorpus ./validator/...
