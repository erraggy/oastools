//go:build corpus

// Corpus benchmarks require the corpus build tag to run.
// Run with: go test -tags=corpus -bench=BenchmarkCorpus ./builder/...
// Or use: make bench-corpus

package builder

import (
	"testing"

	"github.com/erraggy/oastools/internal/corpustest"
	"github.com/erraggy/oastools/parser"
)

// BenchmarkCorpus_FromDocument benchmarks making a builder from a corpus
// document that is parsed once and building it, with the default copy and
// with WithOwnedDocument(true) (#769). Nothing in the loop writes through the
// builder, so the owned document is the same at every iteration.
func BenchmarkCorpus_FromDocument(b *testing.B) {
	modes := []struct {
		name string
		opts []BuilderOption
	}{
		{name: "Copy"},
		{name: "Owned", opts: []BuilderOption{WithOwnedDocument(true)}},
	}

	for _, name := range []string{"Stripe", "GitHub", "DockerEngineSwagger"} {
		spec := corpustest.GetByName(name)
		if spec == nil {
			b.Fatalf("%s spec not found", name)
		}
		for _, mode := range modes {
			b.Run(name+"/"+mode.name, func(b *testing.B) {
				corpustest.SkipIfNotCached(b, *spec)
				parsed, err := parser.ParseWithOptions(parser.WithFilePath(spec.GetLocalPath()))
				if err != nil {
					b.Fatalf("Failed to parse %s: %v", name, err)
				}

				if doc, ok := parsed.OAS2Document(); ok {
					b.ReportAllocs()
					for b.Loop() {
						if _, err := FromOAS2Document(doc, mode.opts...).BuildOAS2(); err != nil {
							b.Fatal(err)
						}
					}
					return
				}
				doc, ok := parsed.OAS3Document()
				if !ok {
					b.Fatalf("%s is neither OAS 2.0 nor OAS 3.x", name)
				}
				b.ReportAllocs()
				for b.Loop() {
					if _, err := FromDocument(doc, mode.opts...).BuildOAS3(); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}
