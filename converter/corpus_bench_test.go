//go:build corpus

// Corpus benchmarks require the corpus build tag to run.
// Run with: go test -tags=corpus -bench=BenchmarkCorpus ./converter/...
// Or use: make bench-corpus

package converter

import (
	"os"
	"testing"

	"github.com/erraggy/oastools/internal/corpustest"
	"github.com/erraggy/oastools/internal/pathutil"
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
		// deepRef, when set, is a $ref past a component that a schema added to
		// the document holds.
		deepRef string
	}{
		{"Stripe_to_2.0", "Stripe", "2.0", ""},
		{"Stripe_to_3.1.0", "Stripe", "3.1.0", ""},
		{"Stripe_to_3.1.0_deep_ref", "Stripe", "3.1.0", "#/components/schemas/account/properties/id"},
		{"GitHub_to_3.1.0", "GitHub", "3.1.0", ""},
		{"GitHub_to_2.0", "GitHub", "2.0", ""},
		{"Discord_to_3.0.3", "Discord", "3.0.3", ""},
		{"Kubernetes_to_3.0.3", "Kubernetes", "3.0.3", ""},
		{"Kubernetes_to_3.0.3_deep_ref", "Kubernetes", "3.0.3", "#/definitions/io.k8s.api.core.v1.Pod/properties/spec"},
		{"DockerEngineSwagger_to_3.0.3", "DockerEngineSwagger", "3.0.3", ""},
		{"TrainTravel_to_3.1.0", "TrainTravel", "3.1.0", ""},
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
			if tc.deepRef != "" {
				addDeepRef(b, parsed, tc.deepRef)
			}
			c := New()
			c.IncludeInfo = true
			if tc.deepRef != "" {
				requireDeepRefArrives(b, c, parsed, tc.target)
			}

			b.ReportAllocs()
			for b.Loop() {
				if _, err := c.ConvertParsed(*parsed, tc.target); err != nil {
					b.Fatalf("convert %s to %s: %v", tc.spec, tc.target, err)
				}
			}
		})
	}
}

// addDeepRef adds to a parsed document a schema holding ref, which has to name
// something the document holds.
func addDeepRef(b *testing.B, parsed *parser.ParseResult, ref string) {
	b.Helper()
	switch doc := parsed.Document.(type) {
	case *parser.OAS2Document:
		doc.Definitions[deepRefSchema] = &parser.Schema{Ref: ref}
	case *parser.OAS3Document:
		doc.Components.Schemas[deepRefSchema] = &parser.Schema{Ref: ref}
	}
	if _, found := pathutil.ResolvePointer(parsed.Data, ref); !found {
		b.Fatalf("%s names nothing", ref)
	}
}
