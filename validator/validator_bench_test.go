package validator

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// Note on b.Fatalf usage in benchmarks:
// Using b.Fatalf for errors in benchmark setup or execution is an acceptable pattern.
// These operations (validate, parse) should never fail with valid test fixtures.
// If they do fail, it indicates a bug that should halt the benchmark immediately.

// Benchmark fixtures
const (
	smallOAS3Path  = "../testdata/bench/small-oas3.yaml"
	mediumOAS3Path = "../testdata/bench/medium-oas3.yaml"
	largeOAS3Path  = "../testdata/bench/large-oas3.yaml"
	smallOAS2Path  = "../testdata/bench/small-oas2.yaml"
	mediumOAS2Path = "../testdata/bench/medium-oas2.yaml"
)

// BenchmarkValidate benchmarks validating OAS documents of various sizes
func BenchmarkValidate(b *testing.B) {
	tests := []struct {
		name string
		path string
	}{
		{"SmallOAS3", smallOAS3Path},
		{"MediumOAS3", mediumOAS3Path},
		{"LargeOAS3", largeOAS3Path},
		{"SmallOAS2", smallOAS2Path},
		{"MediumOAS2", mediumOAS2Path},
	}

	for _, tt := range tests {
		b.Run(tt.name, func(b *testing.B) {
			v := New()
			v.IncludeWarnings = true
			v.StrictMode = false

			b.ReportAllocs()
			for b.Loop() {
				_, err := v.Validate(tt.path)
				if err != nil {
					b.Fatalf("Failed to validate: %v", err)
				}
			}
		})
	}
}

// BenchmarkValidateNoWarnings benchmarks validation without collecting warnings
func BenchmarkValidateNoWarnings(b *testing.B) {
	tests := []struct {
		name string
		path string
	}{
		{"SmallOAS3", smallOAS3Path},
		{"MediumOAS3", mediumOAS3Path},
		{"LargeOAS3", largeOAS3Path},
	}

	for _, tt := range tests {
		b.Run(tt.name, func(b *testing.B) {
			v := New()
			v.IncludeWarnings = false
			v.StrictMode = false

			b.ReportAllocs()
			for b.Loop() {
				_, err := v.Validate(tt.path)
				if err != nil {
					b.Fatalf("Failed to validate: %v", err)
				}
			}
		})
	}
}

// BenchmarkValidateParsed benchmarks validating already-parsed documents
func BenchmarkValidateParsed(b *testing.B) {
	tests := []struct {
		name string
		path string
	}{
		{"SmallOAS3", smallOAS3Path},
		{"MediumOAS3", mediumOAS3Path},
		{"LargeOAS3", largeOAS3Path},
	}

	for _, tt := range tests {
		b.Run(tt.name, func(b *testing.B) {
			parseResult, err := parser.ParseWithOptions(
				parser.WithFilePath(tt.path),
			)
			if err != nil {
				b.Fatalf("Failed to parse: %v", err)
			}

			v := New()
			v.IncludeWarnings = true
			v.StrictMode = false

			b.ReportAllocs()
			for b.Loop() {
				_, err := v.ValidateParsed(*parseResult)
				if err != nil {
					b.Fatalf("Failed to validate: %v", err)
				}
			}
		})
	}
}

// BenchmarkValidateStrictMode benchmarks strict mode validation
func BenchmarkValidateStrictMode(b *testing.B) {
	tests := []struct {
		name string
		path string
	}{
		{"SmallOAS3", smallOAS3Path},
		{"MediumOAS3", mediumOAS3Path},
		{"LargeOAS3", largeOAS3Path},
	}

	for _, tt := range tests {
		b.Run(tt.name, func(b *testing.B) {
			v := New()
			v.IncludeWarnings = true
			v.StrictMode = true

			b.ReportAllocs()
			for b.Loop() {
				_, err := v.Validate(tt.path)
				if err != nil {
					b.Fatalf("Failed to validate: %v", err)
				}
			}
		})
	}
}

// BenchmarkValidateWithOptions benchmarks the functional options API
func BenchmarkValidateWithOptions(b *testing.B) {
	b.Run("FilePath/SmallOAS3", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_, err := ValidateWithOptions(
				WithFilePath(smallOAS3Path),
				WithIncludeWarnings(true),
			)
			if err != nil {
				b.Fatalf("Failed to validate: %v", err)
			}
		}
	})

	b.Run("Parsed/SmallOAS3", func(b *testing.B) {
		parseResult, err := parser.ParseWithOptions(
			parser.WithFilePath(smallOAS3Path),
		)
		if err != nil {
			b.Fatal(err)
		}

		b.ReportAllocs()
		for b.Loop() {
			_, err := ValidateWithOptions(
				WithParsed(*parseResult),
			)
			if err != nil {
				b.Fatalf("Failed to validate: %v", err)
			}
		}
	})
}

// ringDocument returns an OAS 3 document with ops operations and schemas
// schemas, in which each operation references one schema and each schema
// references the next, so every operation reaches every schema. When
// conflicting is set, a property of the first schema carries bounds no string
// satisfies, which puts a warning under a component.
func ringDocument(ops, schemas int, conflicting bool) string {
	var sb strings.Builder
	sb.WriteString(`openapi: 3.0.3
info: {title: ring, version: "1"}
paths:
`)
	for i := range ops {
		fmt.Fprintf(&sb, `  /op%[1]d:
    get:
      operationId: op%[1]d
      summary: Operation %[1]d
      responses:
        '200':
          description: ok
          content:
            application/json:
              schema: {$ref: '#/components/schemas/S%[2]d'}
`, i, i%schemas)
	}
	sb.WriteString(`components:
  schemas:
`)
	for i := range schemas {
		fmt.Fprintf(&sb, `    S%d:
      type: object
      properties:
        next: {$ref: '#/components/schemas/S%d'}
`, i, (i+1)%schemas)
		if i == 0 && conflicting {
			sb.WriteString(`        name: {type: string, minLength: 5, maxLength: 1}
`)
		}
	}
	return sb.String()
}

// BenchmarkValidateParsedSchemaRing validates a document whose operations all
// reach a ring of schemas, with and without an issue under a component.
func BenchmarkValidateParsedSchemaRing(b *testing.B) {
	for _, tt := range []struct {
		name        string
		conflicting bool
	}{
		{"NoComponentIssue", false},
		{"ComponentIssue", true},
	} {
		b.Run(tt.name, func(b *testing.B) {
			parseResult, err := parser.ParseWithOptions(
				parser.WithBytes([]byte(ringDocument(200, 300, tt.conflicting))),
			)
			require.NoError(b, err)

			v := New()
			v.IncludeWarnings = true

			b.ReportAllocs()
			for b.Loop() {
				_, err := v.ValidateParsed(*parseResult)
				require.NoError(b, err)
			}
		})
	}
}
