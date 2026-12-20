package joiner

import (
	"fmt"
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

// A dialect is reported only for a document some schema of which the joined
// document holds: a collision strategy that discards every one of them leaves
// nothing the dialect governs.
func TestDialectIsReportedForTheSchemasTheJoinKeeps(t *testing.T) {
	spec := func(title, dialect string) string {
		return `openapi: 3.1.0
info:
  title: ` + title + `
  version: "1"
jsonSchemaDialect: ` + dialect + `
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema:
                type: string
`
	}
	dropped := "jsonSchemaDialect 'https://ex.com/E' of doc1.yaml dropped: the joined document keeps " +
		"'https://ex.com/D' from doc0.yaml, and the schemas in doc1.yaml were written against the one dropped"
	tests := []struct {
		name     string
		strategy CollisionStrategy
		want     []string
	}{
		{name: "the path discarded", strategy: StrategyAcceptLeft},
		{name: "the path kept", strategy: StrategyAcceptRight, want: []string{dropped}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			second := spec("l31s", "https://ex.com/E")
			parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(second)), parser.WithSourceMap(true))
			require.NoError(t, err)
			result, err := JoinWithOptions(WithParsed(parseDocs(t, spec("f31", "https://ex.com/D"), second)...),
				WithPathStrategy(tt.strategy), WithSourceMaps(map[string]*parser.SourceMap{"doc1.yaml": parsed.SourceMap}))
			require.NoError(t, err)
			changed := result.StructuredWarnings.ByCategory(WarnDialectChanged)
			if len(tt.want) == 0 {
				assert.Empty(t, changed)
				return
			}
			assert.Equal(t, tt.want, changed.Strings())
			if len(changed) == 1 {
				// At the jsonSchemaDialect the document wrote.
				assert.Equal(t, []int{5, 20}, []int{changed[0].Line, changed[0].Column})
			}
		})
	}
}

// A schema the join keeps under another name than the one its document gave
// it is still a schema of that document.
func TestDialectIsReportedForARenamedSchema(t *testing.T) {
	spec := func(title, dialect, schemaType string) string {
		return `openapi: 3.1.0
info:
  title: ` + title + `
  version: "1"
jsonSchemaDialect: ` + dialect + `
paths: {}
components:
  schemas:
    Pet:
      type: ` + schemaType + `
`
	}
	for _, strategy := range []CollisionStrategy{StrategyRenameLeft, StrategyRenameRight} {
		t.Run(string(strategy), func(t *testing.T) {
			result, err := JoinWithOptions(WithParsed(parseDocs(t, spec("A", "https://ex.com/D", "object"),
				spec("B", "https://ex.com/E", "string"))...), WithSchemaStrategy(strategy))
			require.NoError(t, err)
			assert.Len(t, result.Document.(*parser.OAS3Document).Components.Schemas, 2)
			assert.Equal(t, []string{"jsonSchemaDialect 'https://ex.com/E' of doc1.yaml dropped: the joined document " +
				"keeps 'https://ex.com/D' from doc0.yaml, and the schemas in doc1.yaml were written against the one dropped"},
				result.StructuredWarnings.ByCategory(WarnDialectChanged).Strings())
		})
	}
}

// A document stating no jsonSchemaDialect has the default its version's text
// names: the 3.1 base id through 3.2.0, and an id of the 3.2 form from 3.2.1
// on. Ids are compared alone, so one dialect is one dialect whichever document
// states it, and the comparison is transitive.
func TestSameDialectIsTransitive(t *testing.T) {
	const custom = "https://example.com/custom"
	const dated = "https://spec.openapis.org/oas/3.2/dialect/2025-09-17"
	dialects := []struct {
		dialect dialectOf
		// group names the dialect: two of the table are one dialect exactly
		// when their groups are equal.
		group string
	}{
		{dialectOf{version: parser.OASVersion310}, "3.1"},
		{dialectOf{version: parser.OASVersion312}, "3.1"},
		{dialectOf{version: parser.OASVersion320}, "3.1"},
		{dialectOf{version: parser.OASVersion321}, "3.2"},
		{dialectOf{stated: dialectBase31, version: parser.OASVersion310}, "3.1"},
		{dialectOf{stated: dialectBase31, version: parser.OASVersion312}, "3.1"},
		{dialectOf{stated: dialectBase31, version: parser.OASVersion320}, "3.1"},
		{dialectOf{stated: dialectBase31, version: parser.OASVersion321}, "3.1"},
		{dialectOf{stated: dated, version: parser.OASVersion320}, "3.2"},
		{dialectOf{stated: dated, version: parser.OASVersion321}, "3.2"},
		{dialectOf{stated: custom, version: parser.OASVersion310}, "custom"},
		{dialectOf{stated: custom, version: parser.OASVersion312}, "custom"},
		{dialectOf{stated: custom, version: parser.OASVersion320}, "custom"},
		{dialectOf{stated: custom, version: parser.OASVersion321}, "custom"},
	}
	for _, a := range dialects {
		for _, b := range dialects {
			assert.Equal(t, a.group == b.group, sameDialect(a.dialect, b.dialect), "%+v and %+v", a.dialect, b.dialect)
			for _, c := range dialects {
				if sameDialect(a.dialect, b.dialect) && sameDialect(b.dialect, c.dialect) {
					assert.True(t, sameDialect(a.dialect, c.dialect), "%+v, %+v and %+v", a.dialect, b.dialect, c.dialect)
				}
			}
		}
	}
}

// The applied form of the warning is placed at the later document's openapi
// field, which decides the default dialect its schemas were written against.
func TestDialectAppliedWarningIsPlacedAtTheOpenAPIField(t *testing.T) {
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
	assert.Equal(t, []int{1, 10}, []int{changed[0].Line, changed[0].Column})
}

// A document stating no jsonSchemaDialect is read against the default its
// own version's text names: the 3.1 base id for 3.1.x and 3.2.0, an id of the
// 3.2 form for 3.2.1. Two documents agree, in either order, exactly when those
// ids are equal, and any two ids of the 3.2 form are equal whatever their
// dates.
func TestDialectDefaultIsTheOneEachVersionsTextNames(t *testing.T) {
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
		{name: "3.1.0 and 3.2.0 stating none", a: spec("3.1.0", ""), b: spec("3.2.0", "")},
		{name: "3.2.0 stating the base id and 3.2.0 stating none", a: spec("3.2.0", "https://spec.openapis.org/oas/3.1/dialect/base"),
			b: spec("3.2.0", "")},
		{name: "3.2.1 stating none and stating an id of the 3.2 form", a: spec("3.2.1", ""),
			b: spec("3.2.1", "https://spec.openapis.org/oas/3.2/dialect/2025-09-17")},
		{name: "two ids of the 3.2 form", a: spec("3.2.1", "https://spec.openapis.org/oas/3.2/dialect/2025-09-17"),
			b: spec("3.2.1", "https://spec.openapis.org/oas/3.2/dialect/2030-01-31")},
		{name: "3.2.0 and 3.2.1 stating none", a: spec("3.2.0", ""), b: spec("3.2.1", ""), wantChange: true},
		{name: "3.2.0 stating the 3.1 base id and 3.2.1 stating none",
			a: spec("3.2.0", "https://spec.openapis.org/oas/3.1/dialect/base"), b: spec("3.2.1", ""), wantChange: true},
		{name: "3.2.0 stating none and stating an id of the 3.2 form", a: spec("3.2.0", ""),
			b: spec("3.2.0", "https://spec.openapis.org/oas/3.2/dialect/2025-09-17"), wantChange: true},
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
				// Both documents name their schema Pet, and the joined
				// document has to hold the later one's for its dialect to
				// govern anything.
				result, err := JoinWithOptions(WithParsed(parseDocs(t, order[0], order[1])...),
					WithSchemaStrategy(StrategyRenameRight))
				require.NoError(t, err)
				changed := result.StructuredWarnings.ByCategory(WarnDialectChanged)
				assert.Equal(t, tt.wantChange, len(changed) == 1, "%v", changed)
				assert.LessOrEqual(t, len(changed), 1)
			})
		}
	}

	// Each side is named by the default dialect of its own version.
	for _, tt := range []struct{ first, later, want string }{
		{first: "3.2.0", later: "3.2.1", want: "doc1.yaml has no jsonSchemaDialect of its own, so its schemas that " +
			"declare no $schema are read against the default dialect of OpenAPI 3.2.0, which the joined document " +
			"declares, not the default dialect of OpenAPI 3.2.1 they were written against"},
		{first: "3.2.1", later: "3.2.0", want: "doc1.yaml has no jsonSchemaDialect of its own, so its schemas that " +
			"declare no $schema are read against the default dialect of OpenAPI 3.2.1, which the joined document " +
			"declares, not the default dialect of OpenAPI 3.2.0 they were written against"},
	} {
		result, err := JoinWithOptions(WithParsed(parseDocs(t, spec(tt.first, ""), spec(tt.later, ""))...),
			WithSchemaStrategy(StrategyRenameRight))
		require.NoError(t, err)
		assert.Equal(t, []string{tt.want}, result.StructuredWarnings.ByCategory(WarnDialectChanged).Strings())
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

// A components schema that declares no $schema answers undeclaredSchema by
// itself, so a document's paths are not walked to find one. The walk allocates
// more than once per path, and a tenth of one per path is allowed here.
func TestUndeclaredSchemaReadsComponentsBeforeWalking(t *testing.T) {
	const paths = 2000
	doc := &parser.OAS3Document{
		OpenAPI:    "3.1.0",
		OASVersion: parser.OASVersion310,
		Paths:      make(parser.Paths, paths),
		Components: &parser.Components{Schemas: map[string]*parser.Schema{
			"Declared": {Schema: "https://example.com/dialect", Type: "string"},
			"Plain":    {Type: "string"},
		}},
	}
	for i := range paths {
		doc.Paths[fmt.Sprintf("/p%d", i)] = &parser.PathItem{Get: &parser.Operation{
			Responses: &parser.Responses{Codes: map[string]*parser.Response{"200": {Description: "ok"}}},
		}}
	}
	result := &JoinResult{Version: "3.1.0", OASVersion: parser.OASVersion310}

	require.True(t, undeclaredSchema(doc, result))
	allocs := testing.AllocsPerRun(10, func() { undeclaredSchema(doc, result) })
	assert.Less(t, allocs, float64(paths)/10)

	// With every components schema declaring its own, the walk decides: a
	// schema in a path item still counts, and none anywhere gives false.
	delete(doc.Components.Schemas, "Plain")
	assert.False(t, undeclaredSchema(doc, result))
	doc.Components.Schemas["Null"] = nil
	assert.False(t, undeclaredSchema(doc, result))
	doc.Paths["/p0"].Get.Responses.Codes["200"].Content = map[string]*parser.MediaType{
		"application/json": {Schema: &parser.Schema{Type: "string"}},
	}
	assert.True(t, undeclaredSchema(doc, result))
}
