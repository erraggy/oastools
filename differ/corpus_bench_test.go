//go:build corpus

// Corpus benchmarks require the corpus build tag to run.
// Run with: go test -tags=corpus -bench=BenchmarkCorpus ./differ/...
// Or use: make bench-corpus

package differ

import (
	"testing"

	"github.com/erraggy/oastools/internal/corpustest"
)

// BenchmarkCorpus_Diff benchmarks diffing of corpus specifications.
// This benchmark is excluded by default to prevent memory exhaustion.
// Run with: go test -tags=corpus -bench=BenchmarkCorpus_Diff ./differ/...
func BenchmarkCorpus_Diff(b *testing.B) {
	spec := corpustest.GetByName("Petstore")
	if spec == nil {
		b.Skip("Petstore spec not found")
	}
	corpustest.SkipIfNotCached(b, *spec)

	d := New()
	d.Mode = ModeBreaking

	for b.Loop() {
		_, err := d.Diff(spec.GetLocalPath(), spec.GetLocalPath())
		if err != nil {
			b.Fatal(err)
		}
	}
}
