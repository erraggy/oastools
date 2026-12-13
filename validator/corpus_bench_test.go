//go:build corpus

// Corpus benchmarks require the corpus build tag to run.
// Run with: go test -tags=corpus -bench=BenchmarkCorpus ./validator/...
// Or use: make bench-corpus

package validator

import (
	"os"
	"testing"

	"github.com/erraggy/oastools/internal/corpustest"
)

// BenchmarkCorpus_Validate benchmarks validation of corpus specifications.
// This benchmark is excluded by default to prevent memory exhaustion.
// Run with: go test -tags=corpus -bench=BenchmarkCorpus_Validate ./validator/...
func BenchmarkCorpus_Validate(b *testing.B) {
	// Benchmark with Petstore (small, valid)
	spec := corpustest.GetByName("Petstore")
	if spec == nil {
		b.Skip("Petstore spec not found")
	}
	corpustest.SkipIfNotCached(b, *spec)

	b.Run("Petstore", func(b *testing.B) {
		v := New()
		for b.Loop() {
			_, err := v.Validate(spec.GetLocalPath())
			if err != nil {
				b.Fatal(err)
			}
		}
	})

	// Benchmark with DigitalOcean (medium, valid)
	spec = corpustest.GetByName("DigitalOcean")
	if spec == nil {
		return
	}

	b.Run("DigitalOcean", func(b *testing.B) {
		corpustest.SkipIfNotCached(b, *spec)
		v := New()
		for b.Loop() {
			_, err := v.Validate(spec.GetLocalPath())
			if err != nil {
				b.Fatal(err)
			}
		}
	})
}

// BenchmarkCorpus_LargeSpecs_Validate benchmarks validation of Stripe, one of the corpus specs marked large.
// This benchmark is excluded by default to prevent memory exhaustion.
// Run with: go test -tags=corpus -bench=BenchmarkCorpus_LargeSpecs_Validate ./validator/...
func BenchmarkCorpus_LargeSpecs_Validate(b *testing.B) {
	if os.Getenv("SKIP_LARGE_TESTS") == "1" {
		b.Skip("Skipping large spec benchmarks (SKIP_LARGE_TESTS=1)")
	}

	spec := corpustest.GetByName("Stripe")
	if spec == nil {
		b.Skip("Stripe spec not found")
	}
	corpustest.SkipIfNotCached(b, *spec)

	b.Run("Stripe", func(b *testing.B) {
		v := New()
		v.IncludeWarnings = false

		for b.Loop() {
			_, err := v.Validate(spec.GetLocalPath())
			if err != nil {
				b.Fatal(err)
			}
		}
	})
}
