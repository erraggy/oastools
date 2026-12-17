//go:build corpus

// Corpus benchmarks require the corpus build tag to run.
// Run with: go test -tags=corpus -bench=BenchmarkCorpus ./parser/...
// Or use: make bench-corpus

package parser

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/erraggy/oastools/internal/corpustest"
)

// BenchmarkCorpus_LargeSpecs benchmarks parsing of the corpus specifications marked large.
// This benchmark is excluded by default to prevent memory exhaustion.
// Run with: go test -tags=corpus -bench=BenchmarkCorpus_LargeSpecs ./parser/...
func BenchmarkCorpus_LargeSpecs(b *testing.B) {
	if os.Getenv("SKIP_LARGE_TESTS") == "1" {
		b.Skip("Skipping large spec benchmarks (SKIP_LARGE_TESTS=1)")
	}

	for _, spec := range corpustest.GetLargeSpecs() {
		b.Run(spec.Name, func(b *testing.B) {
			corpustest.SkipIfNotCached(b, spec)
			p := New()
			p.ResolveRefs = false
			p.ValidateStructure = true

			for b.Loop() {
				_, err := p.Parse(spec.GetLocalPath())
				if err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// BenchmarkCorpus_ParseBytes benchmarks parsing each cached corpus document from
// memory, so the file read is not measured. It is the benchmark to compare two
// revisions of the parser with: the fixtures of BenchmarkParseCore are too small
// to show a cost that grows with nesting or with the number of schemas.
// Run with: go test -tags=corpus -bench=BenchmarkCorpus_ParseBytes ./parser/...
func BenchmarkCorpus_ParseBytes(b *testing.B) {
	for _, spec := range corpustest.GetSpecs(os.Getenv("SKIP_LARGE_TESTS") != "1") {
		b.Run(spec.Name, func(b *testing.B) {
			corpustest.SkipIfNotCached(b, spec)
			data, err := os.ReadFile(spec.GetLocalPath())
			if err != nil {
				b.Fatal(err)
			}
			p := New()

			b.ReportAllocs()
			for b.Loop() {
				if _, err := p.ParseBytes(data); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// BenchmarkCorpus_ParseBytesResolved is BenchmarkCorpus_ParseBytes with $ref
// resolution on, which inlines every target at each place that refers to it.
// Run with: go test -tags=corpus -bench=BenchmarkCorpus_ParseBytesResolved ./parser/...
func BenchmarkCorpus_ParseBytesResolved(b *testing.B) {
	for _, spec := range corpustest.GetSpecs(os.Getenv("SKIP_LARGE_TESTS") != "1") {
		b.Run(spec.Name, func(b *testing.B) {
			corpustest.SkipIfNotCached(b, spec)
			data, err := os.ReadFile(spec.GetLocalPath())
			if err != nil {
				b.Fatal(err)
			}
			p := New()
			p.ResolveRefs = true

			b.ReportAllocs()
			for b.Loop() {
				if _, err := p.ParseBytes(data); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// BenchmarkCorpus_MarshalJSON benchmarks JSON marshaling of parsed corpus specifications.
// This measures the performance benefit of the marshal buffer pool.
// Run with: go test -tags=corpus -bench=BenchmarkCorpus_MarshalJSON ./parser/...
func BenchmarkCorpus_MarshalJSON(b *testing.B) {
	if os.Getenv("SKIP_LARGE_TESTS") == "1" {
		b.Skip("Skipping large spec benchmarks (SKIP_LARGE_TESTS=1)")
	}

	// Include all parseable specs (both regular and large) to test pool benefits at scale
	for _, spec := range corpustest.GetParseableSpecs(true) {
		b.Run(spec.Name, func(b *testing.B) {
			corpustest.SkipIfNotCached(b, spec)
			// Parse once during setup (outside benchmark loop)
			p := New()
			p.ResolveRefs = false
			p.ValidateStructure = true

			result, err := p.Parse(spec.GetLocalPath())
			if err != nil {
				b.Fatalf("Failed to parse %s: %v", spec.Name, err)
			}

			// Get the appropriate marshaler based on document type
			var marshaler json.Marshaler
			switch doc := result.Document.(type) {
			case *OAS2Document:
				marshaler = doc
			case *OAS3Document:
				marshaler = doc
			default:
				b.Fatalf("Unexpected document type: %T", result.Document)
			}

			// Report bytes per operation for context
			data, _ := marshaler.MarshalJSON()
			b.SetBytes(int64(len(data)))

			b.ResetTimer()
			for b.Loop() {
				_, err := marshaler.MarshalJSON()
				if err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
