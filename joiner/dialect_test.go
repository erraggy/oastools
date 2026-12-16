package joiner

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// A later document whose schemas the joined document reads against another
// dialect than their own is reported, as a later $self is, and what is written
// stays the first document's jsonSchemaDialect.
func TestJoinReportsAChangedDialect(t *testing.T) {
	tests := []struct {
		name  string
		specs []string
		// wantDialect is the joined document's jsonSchemaDialect.
		wantDialect string
		// wantWarnings are the join's warnings other than version mismatches,
		// each prefixed by its category.
		wantWarnings []string
	}{
		{
			name: "later states one and holds no schema",
			specs: []string{`openapi: 3.1.0
info:
  title: A
  version: "1"
paths: {}
`, `openapi: 3.1.0
info:
  title: B
  version: "1"
jsonSchemaDialect: https://example.com/b
paths: {}
`},
		},
		{
			name: "later states one and the first none",
			specs: []string{`openapi: 3.1.0
info:
  title: A
  version: "1"
paths: {}
`, `openapi: 3.1.0
info:
  title: B
  version: "1"
jsonSchemaDialect: https://example.com/b
paths: {}
components:
  schemas:
    Pet:
      type: object
`},
			wantWarnings: []string{
				"dialect_changed: jsonSchemaDialect 'https://example.com/b' of doc1.yaml dropped: the joined document keeps no jsonSchemaDialect from doc0.yaml, and the schemas in doc1.yaml were written against the one dropped",
			},
		},
		{
			name: "both state the same one",
			specs: []string{`openapi: 3.1.0
info:
  title: A
  version: "1"
jsonSchemaDialect: https://example.com/same
paths: {}
`, `openapi: 3.2.0
info:
  title: B
  version: "1"
jsonSchemaDialect: https://example.com/same
paths: {}
components:
  schemas:
    Pet:
      type: object
`},
			wantDialect: "https://example.com/same",
		},
		{
			name: "both state different ones",
			specs: []string{`openapi: 3.1.0
info:
  title: A
  version: "1"
jsonSchemaDialect: https://example.com/a
paths: {}
`, `openapi: 3.1.0
info:
  title: B
  version: "1"
jsonSchemaDialect: https://example.com/b
paths: {}
components:
  schemas:
    Pet:
      type: object
`},
			wantDialect: "https://example.com/a",
			wantWarnings: []string{
				"dialect_changed: jsonSchemaDialect 'https://example.com/b' of doc1.yaml dropped: the joined document keeps 'https://example.com/a' from doc0.yaml, and the schemas in doc1.yaml were written against the one dropped",
			},
		},
		{
			name: "first states one and the later none, with a schema",
			specs: []string{`openapi: 3.1.0
info:
  title: A
  version: "1"
jsonSchemaDialect: https://example.com/a
paths: {}
`, `openapi: 3.1.0
info:
  title: B
  version: "1"
paths: {}
components:
  schemas:
    Pet:
      type: object
`},
			wantDialect: "https://example.com/a",
			wantWarnings: []string{
				"dialect_changed: doc1.yaml has no jsonSchemaDialect of its own, so its schemas that declare no $schema are read against the jsonSchemaDialect 'https://example.com/a' the joined document keeps from doc0.yaml, not the default dialect of OpenAPI 3.1.0 they were written against",
			},
		},
		{
			name: "first states one and a later 3.0 document has schemas",
			specs: []string{`openapi: 3.1.0
info:
  title: A
  version: "1"
jsonSchemaDialect: https://example.com/a
paths: {}
`, `openapi: 3.0.3
info:
  title: B
  version: "1"
paths: {}
components:
  schemas:
    Pet:
      type: object
`},
			wantDialect: "https://example.com/a",
			wantWarnings: []string{
				"dialect_changed: doc1.yaml has no jsonSchemaDialect of its own, so its schemas that declare no $schema are read against the jsonSchemaDialect 'https://example.com/a' the joined document keeps from doc0.yaml, not the default dialect they were written against",
			},
		},
		{
			name: "first states one and the later none, with every schema declaring its own",
			specs: []string{`openapi: 3.1.0
info:
  title: A
  version: "1"
jsonSchemaDialect: https://example.com/a
paths: {}
`, `openapi: 3.1.0
info:
  title: B
  version: "1"
paths: {}
components:
  schemas:
    Pet:
      $schema: https://json-schema.org/draft/2020-12/schema
      properties:
        name:
          type: string
`},
			wantDialect: "https://example.com/a",
		},
		{
			name: "the first states the default and the later none",
			specs: []string{`openapi: 3.1.0
info:
  title: A
  version: "1"
jsonSchemaDialect: https://spec.openapis.org/oas/3.1/dialect/base
paths: {}
`, `openapi: 3.1.0
info:
  title: B
  version: "1"
paths: {}
components:
  schemas:
    Pet:
      type: object
`},
			wantDialect: "https://spec.openapis.org/oas/3.1/dialect/base",
		},
		{
			name: "the first states none and the later the default",
			specs: []string{`openapi: 3.1.0
info:
  title: A
  version: "1"
paths: {}
`, `openapi: 3.2.0
info:
  title: B
  version: "1"
jsonSchemaDialect: https://spec.openapis.org/oas/3.1/dialect/base
paths: {}
components:
  schemas:
    Pet:
      type: object
`},
		},
		{
			name: "a 3.2.1 document states the default 3.1 lacks",
			specs: []string{`openapi: 3.1.0
info:
  title: A
  version: "1"
paths: {}
`, `openapi: 3.2.1
info:
  title: B
  version: "1"
jsonSchemaDialect: https://spec.openapis.org/oas/3.2/dialect/2025-09-17
paths: {}
components:
  schemas:
    Pet:
      type: object
`},
			wantWarnings: []string{
				"dialect_changed: jsonSchemaDialect 'https://spec.openapis.org/oas/3.2/dialect/2025-09-17' of doc1.yaml dropped: the joined document keeps no jsonSchemaDialect from doc0.yaml, and the schemas in doc1.yaml were written against the one dropped",
			},
		},
		{
			name: "a 3.2.1 document states none, with a schema",
			specs: []string{`openapi: 3.1.0
info:
  title: A
  version: "1"
paths: {}
`, `openapi: 3.2.1
info:
  title: B
  version: "1"
paths: {}
components:
  schemas:
    Pet:
      type: object
`},
			wantWarnings: []string{
				"dialect_changed: doc1.yaml has no jsonSchemaDialect of its own, so its schemas that declare no $schema are read against the default dialect of OpenAPI 3.1.0, which the joined document declares, not the default dialect of OpenAPI 3.2.1 they were written against",
			},
		},
		{
			name: "a 3.2.1 document states none, with a schema, and the first one",
			specs: []string{`openapi: 3.2.1
info:
  title: A
  version: "1"
jsonSchemaDialect: https://example.com/a
paths: {}
`, `openapi: 3.2.1
info:
  title: B
  version: "1"
paths: {}
components:
  schemas:
    Pet:
      type: object
`},
			wantDialect: "https://example.com/a",
			wantWarnings: []string{
				"dialect_changed: doc1.yaml has no jsonSchemaDialect of its own, so its schemas that declare no $schema are read against the jsonSchemaDialect 'https://example.com/a' the joined document keeps from doc0.yaml, not the default dialect of OpenAPI 3.2.1 they were written against",
			},
		},
		{
			name: "a later 3.0 document's jsonSchemaDialect is not its dialect",
			specs: []string{`openapi: 3.1.0
info:
  title: A
  version: "1"
jsonSchemaDialect: https://example.com/a
paths: {}
`, `openapi: 3.0.3
info:
  title: B
  version: "1"
jsonSchemaDialect: https://example.com/a
paths: {}
components:
  schemas:
    Pet:
      type: object
`},
			wantDialect: "https://example.com/a",
			wantWarnings: []string{
				"dialect_changed: doc1.yaml has no jsonSchemaDialect of its own, so its schemas that declare no $schema are read against the jsonSchemaDialect 'https://example.com/a' the joined document keeps from doc0.yaml, not the default dialect they were written against",
			},
		},
		{
			name: "a 3.0 result reports the dialect it leaves out once",
			specs: []string{`openapi: 3.0.3
info:
  title: A
  version: "1"
paths: {}
`, `openapi: 3.1.0
info:
  title: B
  version: "1"
jsonSchemaDialect: https://example.com/b
paths: {}
`},
			wantWarnings: []string{
				"field_not_in_version: jsonSchemaDialect 'https://example.com/b' of doc1.yaml is not kept: the joined document declares OpenAPI 3.0.3, which has no jsonSchemaDialect (introduced in OpenAPI 3.1.0)",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := JoinWithOptions(WithParsed(parseDocs(t, tt.specs...)...))
			require.NoError(t, err)

			var warnings []string
			for _, w := range result.StructuredWarnings {
				if w.Category != WarnVersionMismatch {
					warnings = append(warnings, string(w.Category)+": "+w.Message)
				}
			}
			assert.Equal(t, tt.wantWarnings, warnings)
			assert.Equal(t, tt.wantDialect, result.Document.(*parser.OAS3Document).JSONSchemaDialect)
		})
	}
}

// The warning that a later document's schemas are read against another
// dialect is placed at the first schema it means.
func TestDialectAppliedWarningIsPlacedAtTheSchema(t *testing.T) {
	second := `openapi: 3.1.0
info:
  title: B
  version: "1"
paths: {}
components:
  schemas:
    Declared:
      $schema: https://json-schema.org/draft/2020-12/schema
    Pet:
      type: object
`
	docs := parseDocs(t, `openapi: 3.1.0
info:
  title: A
  version: "1"
jsonSchemaDialect: https://example.com/a
paths: {}
`, second)
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(second)), parser.WithSourceMap(true))
	require.NoError(t, err)
	result, err := JoinWithOptions(WithParsed(docs...), WithSourceMaps(map[string]*parser.SourceMap{"doc1.yaml": parsed.SourceMap}))
	require.NoError(t, err)
	changed := result.StructuredWarnings.ByCategory(WarnDialectChanged)
	require.Len(t, changed, 1)
	// The source map places a mapping at its first key.
	assert.Equal(t, []int{11, 7}, []int{changed[0].Line, changed[0].Column})
}

// Two documents of one minor version that each state none, or their version's
// OAS dialect schema id, agree in either order, as do two ids of the 3.2 form,
// whatever their dates.
func TestDialectDefaultsOfOneMinorVersionAgree(t *testing.T) {
	spec := func(version, dialect string) string {
		stated := ""
		if dialect != "" {
			stated = "jsonSchemaDialect: " + dialect
		}
		return "openapi: " + version + `
info:
  title: T
  version: "1"
` + stated + `
paths: {}
components:
  schemas:
    Pet:
      type: object
`
	}
	pairs := []struct {
		name       string
		a, b       string
		wantChange bool
	}{
		{name: "3.2.0 and 3.2.1 stating none", a: spec("3.2.0", ""), b: spec("3.2.1", "")},
		{name: "3.2.1 stating none and stating an id of the 3.2 form", a: spec("3.2.1", ""),
			b: spec("3.2.1", "https://spec.openapis.org/oas/3.2/dialect/2025-09-17")},
		{name: "two ids of the 3.2 form", a: spec("3.2.1", "https://spec.openapis.org/oas/3.2/dialect/2025-09-17"),
			b: spec("3.2.1", "https://spec.openapis.org/oas/3.2/dialect/2030-01-31")},
		{name: "3.2.0 stating the 3.1 base and 3.2.1 stating none", a: spec("3.2.0", "https://spec.openapis.org/oas/3.1/dialect/base"),
			b: spec("3.2.1", "")},
		{name: "3.1.1 and 3.2.1 stating none", a: spec("3.1.1", ""), b: spec("3.2.1", ""), wantChange: true},
		{name: "an id with no date is not of the 3.2 form", a: spec("3.2.1", ""),
			b: spec("3.2.1", "https://spec.openapis.org/oas/3.2/dialect/base"), wantChange: true},
		{name: "an id with a short date is not of the 3.2 form", a: spec("3.2.1", ""),
			b: spec("3.2.1", "https://spec.openapis.org/oas/3.2/dialect/2025-9-17"), wantChange: true},
		{name: "an id with a long date is not of the 3.2 form", a: spec("3.2.1", ""),
			b: spec("3.2.1", "https://spec.openapis.org/oas/3.2/dialect/2025-09-170"), wantChange: true},
		{name: "an id with a misplaced dash is not of the 3.2 form", a: spec("3.2.1", ""),
			b: spec("3.2.1", "https://spec.openapis.org/oas/3.2/dialect/202-509-17"), wantChange: true},
		{name: "an id with a digit for the second dash is not of the 3.2 form", a: spec("3.2.1", ""),
			b: spec("3.2.1", "https://spec.openapis.org/oas/3.2/dialect/2026-2-06x"), wantChange: true},
		{name: "an id with a letter for the first dash is not of the 3.2 form", a: spec("3.2.1", ""),
			b: spec("3.2.1", "https://spec.openapis.org/oas/3.2/dialect/2026x02-26"), wantChange: true},
		{name: "an id with a letter for a digit is not of the 3.2 form", a: spec("3.2.1", ""),
			b: spec("3.2.1", "https://spec.openapis.org/oas/3.2/dialect/2026-02-2x"), wantChange: true},
	}
	for _, tt := range pairs {
		for _, order := range [][2]string{{tt.a, tt.b}, {tt.b, tt.a}} {
			t.Run(tt.name, func(t *testing.T) {
				result, err := JoinWithOptions(WithParsed(parseDocs(t, order[0], order[1])...))
				require.NoError(t, err)
				changed := result.StructuredWarnings.ByCategory(WarnDialectChanged)
				assert.Equal(t, tt.wantChange, len(changed) == 1, "%v", changed)
				assert.LessOrEqual(t, len(changed), 1)
			})
		}
	}
}

// A later document's dialect is the one its openapi field's version reads it
// against: a document built in Go whose openapi field says 3.0.3 has no
// jsonSchemaDialect, whatever its parse result says, so its schemas were
// written against the default dialect.
func TestLaterDocumentsDialectFollowsItsOpenAPIField(t *testing.T) {
	first := parseDocs(t, `openapi: 3.1.0
info:
  title: A
  version: "1"
jsonSchemaDialect: https://example.com/a
paths: {}
`)[0]
	later := parser.ParseResult{
		SourcePath: "built.yaml",
		OASVersion: parser.OASVersion310,
		Document: &parser.OAS3Document{
			OpenAPI: "3.0.3",
			Info:    &parser.Info{Title: "B", Version: "1"},
			Paths:   parser.Paths{},
			Components: &parser.Components{Schemas: map[string]*parser.Schema{
				"Pet": {Type: "object"},
			}},
		},
	}
	result, err := JoinWithOptions(WithParsed(first, later))
	require.NoError(t, err)
	changed := result.StructuredWarnings.ByCategory(WarnDialectChanged)
	got := make([]string, 0, len(changed))
	for _, w := range changed {
		got = append(got, w.Message)
	}
	assert.Equal(t, []string{"built.yaml has no jsonSchemaDialect of its own, so its schemas that declare no " +
		"$schema are read against the jsonSchemaDialect 'https://example.com/a' the joined document keeps from " +
		"doc0.yaml, not the default dialect they were written against"}, got)
}
