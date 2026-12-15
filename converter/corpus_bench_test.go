//go:build corpus

// Corpus benchmarks require the corpus build tag to run.
// Run with: go test -tags=corpus -bench=BenchmarkCorpus ./converter/...
// Or use: make bench-corpus

package converter

import (
	"os"
	"testing"

	"github.com/erraggy/oastools/internal/corpustest"
	"github.com/erraggy/oastools/parser"
)

// BenchmarkCorpus_ConvertParsed benchmarks ConvertParsed on real documents in
// every direction: 3.x to 2.0, 3.0 to 3.1, 3.1 to 3.0, 2.0 to 3.0 and 3.2 to
// 3.1. Each document is parsed once, outside the timed loop.
// Run with: go test -tags=corpus -bench=BenchmarkCorpus_ConvertParsed ./converter/...
func BenchmarkCorpus_ConvertParsed(b *testing.B) {
	cases := []struct {
		name   string
		spec   string
		target string
	}{
		{"Stripe_to_2.0", "Stripe", "2.0"},
		{"Stripe_to_3.1.0", "Stripe", "3.1.0"},
		{"GitHub_to_3.1.0", "GitHub", "3.1.0"},
		{"GitHub_to_2.0", "GitHub", "2.0"},
		{"Discord_to_3.0.3", "Discord", "3.0.3"},
		{"Kubernetes_to_3.0.3", "Kubernetes", "3.0.3"},
		{"DockerEngineSwagger_to_3.0.3", "DockerEngineSwagger", "3.0.3"},
		{"TrainTravel_to_3.1.0", "TrainTravel", "3.1.0"},
	}

	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			spec := corpustest.GetByName(tc.spec)
			if spec == nil {
				b.Skipf("%s spec not found", tc.spec)
			}
			if spec.IsLarge && os.Getenv("SKIP_LARGE_TESTS") == "1" {
				b.Skipf("Skipping large spec %s (SKIP_LARGE_TESTS=1)", tc.spec)
			}
			corpustest.SkipIfNotCached(b, *spec)

			parsed, err := parser.ParseWithOptions(parser.WithFilePath(spec.GetLocalPath()))
			if err != nil {
				b.Fatalf("parse %s: %v", tc.spec, err)
			}
			c := New()
			c.IncludeInfo = true

			b.ReportAllocs()
			for b.Loop() {
				if _, err := c.ConvertParsed(*parsed, tc.target); err != nil {
					b.Fatalf("convert %s to %s: %v", tc.spec, tc.target, err)
				}
			}
		})
	}
}
