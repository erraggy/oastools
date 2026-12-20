package converter

import (
	"strconv"
	"testing"

	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/require"
)

// Note on b.Fatalf usage in benchmarks:
// Using b.Fatalf for errors in benchmark setup or execution is an acceptable pattern.
// These operations (convert, parse) should never fail with valid test fixtures.
// If they do fail, it indicates a bug that should halt the benchmark immediately.

// Benchmark fixtures
const (
	smallOAS3Path  = "../testdata/bench/small-oas3.yaml"
	mediumOAS3Path = "../testdata/bench/medium-oas3.yaml"
	smallOAS2Path  = "../testdata/bench/small-oas2.yaml"
	mediumOAS2Path = "../testdata/bench/medium-oas2.yaml"
)

// BenchmarkConvertOAS2ToOAS3 benchmarks converting OAS 2.0 to 3.0.3
func BenchmarkConvertOAS2ToOAS3(b *testing.B) {
	tests := []struct {
		name string
		path string
	}{
		{"Small", smallOAS2Path},
		{"Medium", mediumOAS2Path},
	}

	for _, tt := range tests {
		b.Run(tt.name, func(b *testing.B) {
			c := New()
			c.StrictMode = false
			c.IncludeInfo = true

			b.ReportAllocs()
			for b.Loop() {
				_, err := c.Convert(tt.path, "3.0.3")
				if err != nil {
					b.Fatalf("Failed to convert: %v", err)
				}
			}
		})
	}
}

// BenchmarkConvertOAS3ToOAS2 benchmarks converting OAS 3.0 to 2.0
func BenchmarkConvertOAS3ToOAS2(b *testing.B) {
	tests := []struct {
		name string
		path string
	}{
		{"Small", smallOAS3Path},
		{"Medium", mediumOAS3Path},
	}

	for _, tt := range tests {
		b.Run(tt.name, func(b *testing.B) {
			c := New()
			c.StrictMode = false
			c.IncludeInfo = true

			b.ReportAllocs()
			for b.Loop() {
				_, err := c.Convert(tt.path, "2.0")
				if err != nil {
					b.Fatalf("Failed to convert: %v", err)
				}
			}
		})
	}
}

// BenchmarkConvertParsedOAS2ToOAS3 benchmarks converting already-parsed OAS 2.0 to 3.0.3
func BenchmarkConvertParsedOAS2ToOAS3(b *testing.B) {
	tests := []struct {
		name string
		path string
	}{
		{"Small", smallOAS2Path},
		{"Medium", mediumOAS2Path},
	}

	for _, tt := range tests {
		b.Run(tt.name, func(b *testing.B) {
			parseResult, err := parser.ParseWithOptions(
				parser.WithFilePath(tt.path),
			)
			if err != nil {
				b.Fatalf("Failed to parse: %v", err)
			}

			c := New()
			c.StrictMode = false
			c.IncludeInfo = true

			b.ReportAllocs()
			for b.Loop() {
				_, err := c.ConvertParsed(*parseResult, "3.0.3")
				if err != nil {
					b.Fatalf("Failed to convert: %v", err)
				}
			}
		})
	}
}

// BenchmarkConvertParsedOAS3ToOAS2 benchmarks converting already-parsed OAS 3.0 to 2.0
func BenchmarkConvertParsedOAS3ToOAS2(b *testing.B) {
	tests := []struct {
		name string
		path string
	}{
		{"Small", smallOAS3Path},
		{"Medium", mediumOAS3Path},
	}

	for _, tt := range tests {
		b.Run(tt.name, func(b *testing.B) {
			parseResult, err := parser.ParseWithOptions(
				parser.WithFilePath(tt.path),
			)
			if err != nil {
				b.Fatalf("Failed to parse: %v", err)
			}

			c := New()
			c.StrictMode = false
			c.IncludeInfo = true

			b.ReportAllocs()
			for b.Loop() {
				_, err := c.ConvertParsed(*parseResult, "2.0")
				if err != nil {
					b.Fatalf("Failed to convert: %v", err)
				}
			}
		})
	}
}

// BenchmarkConvertNoInfo benchmarks conversion without info messages
func BenchmarkConvertNoInfo(b *testing.B) {
	tests := []struct {
		name string
		path string
	}{
		{"Small", smallOAS2Path},
		{"Medium", mediumOAS2Path},
	}

	for _, tt := range tests {
		b.Run(tt.name, func(b *testing.B) {
			c := New()
			c.StrictMode = false
			c.IncludeInfo = false

			b.ReportAllocs()
			for b.Loop() {
				_, err := c.Convert(tt.path, "3.0.3")
				if err != nil {
					b.Fatalf("Failed to convert: %v", err)
				}
			}
		})
	}
}

// BenchmarkConvertWithOptions benchmarks the functional options API
func BenchmarkConvertWithOptions(b *testing.B) {
	b.Run("FilePath/Small", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_, err := ConvertWithOptions(
				WithFilePath(smallOAS2Path),
				WithTargetVersion("3.0.3"),
			)
			if err != nil {
				b.Fatalf("Failed to convert: %v", err)
			}
		}
	})

	b.Run("Parsed/Small", func(b *testing.B) {
		parseResult, err := parser.ParseWithOptions(
			parser.WithFilePath(smallOAS2Path),
		)
		if err != nil {
			b.Fatal(err)
		}

		b.ReportAllocs()
		for b.Loop() {
			_, err := ConvertWithOptions(
				WithParsed(*parseResult),
				WithTargetVersion("3.0.3"),
			)
			if err != nil {
				b.Fatalf("Failed to convert: %v", err)
			}
		}
	})
}

// BenchmarkConvertOAS30ToOAS31 benchmarks OAS 3.0 to OAS 3.1 version update
func BenchmarkConvertOAS30ToOAS31(b *testing.B) {
	b.Run("Small", func(b *testing.B) {
		c := New()
		c.StrictMode = false
		c.IncludeInfo = true

		b.ReportAllocs()
		for b.Loop() {
			_, err := c.Convert(smallOAS3Path, "3.1.0")
			if err != nil {
				b.Fatalf("Failed to convert: %v", err)
			}
		}
	})
}

// BenchmarkConvertParsedDeepRef benchmarks converting a parsed document holding
// one $ref past a component, against the same document without it (#707).
func BenchmarkConvertParsedDeepRef(b *testing.B) {
	for _, target := range []string{"3.1.0", "2.0"} {
		for _, ref := range []string{"", "#/components/schemas/User/properties/id"} {
			name := target + "/none"
			if ref != "" {
				name = target + "/deep_ref"
			}
			b.Run(name, func(b *testing.B) {
				parseResult, err := parser.ParseWithOptions(parser.WithFilePath(mediumOAS3Path))
				if err != nil {
					b.Fatalf("Failed to parse: %v", err)
				}
				if ref != "" {
					doc := parseResult.Document.(*parser.OAS3Document)
					doc.Components.Schemas[deepRefSchema] = &parser.Schema{Ref: ref}
				}
				c := New()
				c.IncludeInfo = true
				if ref != "" {
					requireDeepRefArrives(b, c, parseResult, target)
				}

				b.ReportAllocs()
				for b.Loop() {
					if _, err := c.ConvertParsed(*parseResult, target); err != nil {
						b.Fatalf("Failed to convert: %v", err)
					}
				}
			})
		}
	}
}

// deepRefSchema names the schema a deep $ref benchmark adds to its document.
const deepRefSchema = "DeepRefBenchmark"

// requireDeepRefArrives converts parsed once to target and requires that the
// $ref held by the deepRefSchema schema names something in the converted
// document, so that a benchmark does not time a conversion losing it.
func requireDeepRefArrives(b *testing.B, c *Converter, parsed *parser.ParseResult, target string) {
	b.Helper()
	res, err := c.ConvertParsed(*parsed, target)
	require.NoError(b, err)
	var schema *parser.Schema
	switch doc := res.Document.(type) {
	case *parser.OAS2Document:
		schema = doc.Definitions[deepRefSchema]
	case *parser.OAS3Document:
		require.NotNil(b, doc.Components)
		schema = doc.Components.Schemas[deepRefSchema]
	}
	require.NotNil(b, schema)
	require.NotEmpty(b, schema.Ref)
	_, found := pathutil.ResolvePointer(decodedValue(res.Document), schema.Ref)
	require.True(b, found, "%s names nothing in the converted document", schema.Ref)
}

// BenchmarkConvertParsedManyDeepRefs benchmarks converting a document of 10,000
// schemas holding k $refs past a component, each into a different schema, so
// that what each deep $ref costs shows against the number of them (#707).
func BenchmarkConvertParsedManyDeepRefs(b *testing.B) {
	for _, k := range []int{1, 1000, 5000, 10000} {
		b.Run(strconv.Itoa(k), func(b *testing.B) {
			const schemas = 10000
			doc := &parser.OAS3Document{
				OpenAPI:    "3.0.3",
				Info:       &parser.Info{Title: "t", Version: "1"},
				Paths:      parser.Paths{},
				Components: &parser.Components{Schemas: make(map[string]*parser.Schema, schemas+1)},
				OASVersion: parser.OASVersion303,
			}
			for i := range schemas {
				doc.Components.Schemas["S"+strconv.Itoa(i)] = &parser.Schema{
					Type:       "object",
					Properties: map[string]*parser.Schema{"id": {Type: "string"}},
				}
			}
			use := &parser.Schema{Type: "object", Properties: make(map[string]*parser.Schema, k)}
			for i := range k {
				use.Properties["p"+strconv.Itoa(i)] = &parser.Schema{Ref: "#/components/schemas/S" + strconv.Itoa(i) + "/properties/id"}
			}
			doc.Components.Schemas["Use"] = use
			parsed := parser.ParseResult{Document: doc, Version: "3.0.3", OASVersion: parser.OASVersion303}
			c := New()

			// A conversion losing a $ref is not the one to time.
			res, err := c.ConvertParsed(parsed, "3.1.0")
			require.NoError(b, err)
			converted, ok := res.Document.(*parser.OAS3Document)
			require.True(b, ok)
			require.NotNil(b, converted.Components)
			arrived := converted.Components.Schemas["Use"]
			require.NotNil(b, arrived)
			require.Len(b, arrived.Properties, k)
			root := decodedValue(converted)
			for i := range k {
				name := "p" + strconv.Itoa(i)
				property := arrived.Properties[name]
				require.NotNil(b, property, name)
				require.NotEmpty(b, property.Ref, name)
				_, found := pathutil.ResolvePointer(root, property.Ref)
				require.True(b, found, "%s: %s names nothing in the converted document", name, property.Ref)
			}

			b.ReportAllocs()
			for b.Loop() {
				if _, err := c.ConvertParsed(parsed, "3.1.0"); err != nil {
					b.Fatalf("Failed to convert: %v", err)
				}
			}
		})
	}
}
