//go:build corpus

// Corpus benchmarks require the corpus build tag to run.
// Run with: go test -tags=corpus -bench=BenchmarkCorpus ./joiner/...
// Or use: make bench-corpus

package joiner

import (
	"testing"

	"github.com/erraggy/oastools/internal/corpustest"
	"github.com/erraggy/oastools/parser"
)

// BenchmarkCorpus_JoinParsed benchmarks joining pairs of corpus documents that
// are parsed once, so it measures the join alone. Every strategy is
// accept-left, since unrelated documents collide. Each pair names different
// servers, or a different basePath, so each document's paths are mounted.
func BenchmarkCorpus_JoinParsed(b *testing.B) {
	pairs := []struct {
		name          string
		first, second string
	}{
		{name: "StripeGitHub", first: "Stripe", second: "GitHub"},
		{name: "BoxDiscord", first: "Box", second: "Discord"},
		{name: "KubernetesDockerEngineSwagger", first: "Kubernetes", second: "DockerEngineSwagger"},
	}

	config := DefaultConfig()
	config.DefaultStrategy = StrategyAcceptLeft
	config.PathStrategy = StrategyAcceptLeft
	config.SchemaStrategy = StrategyAcceptLeft
	config.ComponentStrategy = StrategyAcceptLeft
	j := New(config)

	for _, pair := range pairs {
		b.Run(pair.name, func(b *testing.B) {
			docs := make([]parser.ParseResult, 0, 2)
			for _, name := range []string{pair.first, pair.second} {
				spec := corpustest.GetByName(name)
				if spec == nil {
					b.Skipf("%s spec not found", name)
				}
				corpustest.SkipIfNotCached(b, *spec)
				parsed, err := parser.ParseWithOptions(parser.WithFilePath(spec.GetLocalPath()))
				if err != nil {
					b.Fatalf("Failed to parse %s: %v", name, err)
				}
				docs = append(docs, *parsed)
			}

			b.ReportAllocs()
			for b.Loop() {
				if _, err := j.JoinParsed(docs); err != nil {
					b.Fatalf("Failed to join: %v", err)
				}
			}
		})
	}
}
