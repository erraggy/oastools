package joiner

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/internal/severity"
	"github.com/erraggy/oastools/parser"
)

// assertWarnings requires got to be want, comparing every field of each
// warning, so a field a constructor leaves unset (a zero Severity is
// SeverityError) fails as surely as a wrong message.
func assertWarnings(t *testing.T, want []JoinWarning, got JoinWarnings) {
	t.Helper()
	values := make([]JoinWarning, 0, len(got))
	for _, w := range got {
		values = append(values, *w)
	}
	assert.Equal(t, want, values)
}

// parseMapped parses each spec with a source map, naming the documents
// doc0.yaml, doc1.yaml and on, and returns them with the source maps keyed by
// those names.
func parseMapped(t *testing.T, specs ...string) ([]parser.ParseResult, map[string]*parser.SourceMap) {
	t.Helper()
	docs := make([]parser.ParseResult, 0, len(specs))
	maps := make(map[string]*parser.SourceMap, len(specs))
	for i, spec := range specs {
		pr, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)), parser.WithSourceMap(true))
		require.NoError(t, err)
		require.Empty(t, pr.Errors)
		pr.SourcePath = fmt.Sprintf("doc%d.yaml", i)
		maps[pr.SourcePath] = pr.SourceMap
		docs = append(docs, *pr)
	}
	return docs, maps
}

// The categories are public, and a caller filters on their values.
func TestVersionWarningCategoryValues(t *testing.T) {
	assert.Equal(t, WarningCategory("field_not_in_version"), WarnFieldNotInVersion)
	assert.Equal(t, WarningCategory("field_beyond_version"), WarnFieldBeyondVersion)
	assert.Equal(t, WarningCategory("dialect_changed"), WarnDialectChanged)
}

// Every warning a join of documents of different versions gives says, in
// each of its fields, what was left out, of which document, where that
// document wrote it, and why.
func TestVersionWarningsCarryEveryField(t *testing.T) {
	const notKept = "the joined document declares OpenAPI %s, which has no %s (introduced in OpenAPI %s)"
	tests := []struct {
		name     string
		specs    []string
		opts     []Option
		category WarningCategory
		want     []JoinWarning
	}{
		{
			name: "webhooks and jsonSchemaDialect of a later document",
			specs: []string{`openapi: 3.0.3
info:
  title: A
  version: "1"
paths: {}
`, `openapi: 3.1.0
info:
  title: B
  version: "1"
jsonSchemaDialect: https://example.com/d
webhooks:
  pong:
    post:
      responses:
        "200":
          description: ok
  ping:
    post:
      responses:
        "200":
          description: ok
`},
			category: WarnFieldNotInVersion,
			want: []JoinWarning{
				{
					Category: WarnFieldNotInVersion,
					Path:     "jsonSchemaDialect",
					Message: "jsonSchemaDialect 'https://example.com/d' of doc1.yaml is not kept: " +
						fmt.Sprintf(notKept, "3.0.3", "jsonSchemaDialect", "3.1.0"),
					SourceFile: "doc1.yaml",
					Line:       5,
					Column:     20,
					Severity:   severity.SeverityWarning,
					Context: map[string]any{
						"names":            []string{"https://example.com/d"},
						"declared_version": "3.0.3",
						"introduced_in":    "3.1.0",
					},
				},
				{
					Category: WarnFieldNotInVersion,
					Path:     "webhooks",
					Message: "webhooks 'ping', 'pong' of doc1.yaml are not kept: " +
						fmt.Sprintf(notKept, "3.0.3", "webhooks", "3.1.0"),
					SourceFile: "doc1.yaml",
					Line:       13,
					Column:     5,
					Severity:   severity.SeverityWarning,
					Context: map[string]any{
						"names":            []string{"ping", "pong"},
						"declared_version": "3.0.3",
						"introduced_in":    "3.1.0",
					},
				},
			},
		},
		{
			name: "info, license, servers and tags of the first document",
			specs: []string{`openapi: 3.0.3
info:
  title: A
  summary: S
  version: "1"
  license:
    name: MIT
    identifier: MIT
servers:
  - url: https://a.example.com
    name: prod
tags:
  - name: t
    kind: nav
paths: {}
`, `openapi: 3.0.3
info:
  title: B
  version: "1"
paths: {}
`},
			category: WarnFieldNotInVersion,
			want: []JoinWarning{
				{
					Category: WarnFieldNotInVersion,
					Path:     "tags[0]",
					Message: "kind on tag 't' of doc0.yaml is not kept: " +
						fmt.Sprintf(notKept, "3.0.3", "kind on a Tag Object", "3.2.0"),
					SourceFile: "doc0.yaml",
					Line:       13,
					Column:     5,
					Severity:   severity.SeverityWarning,
					Context: map[string]any{
						"names":            []string{"t"},
						"declared_version": "3.0.3",
						"introduced_in":    "3.2.0",
					},
				},
				{
					Category: WarnFieldNotInVersion,
					Path:     "info.summary",
					Message: "info.summary of doc0.yaml is not kept: " +
						fmt.Sprintf(notKept, "3.0.3", "summary on an Info Object", "3.1.0"),
					SourceFile: "doc0.yaml",
					Line:       4,
					Column:     12,
					Severity:   severity.SeverityWarning,
					Context: map[string]any{
						"names":            []string{"summary"},
						"declared_version": "3.0.3",
						"introduced_in":    "3.1.0",
					},
				},
				{
					Category: WarnFieldNotInVersion,
					Path:     "info.license.identifier",
					Message: "info.license.identifier of doc0.yaml is not kept: " +
						fmt.Sprintf(notKept, "3.0.3", "identifier on a License Object", "3.1.0"),
					SourceFile: "doc0.yaml",
					Line:       8,
					Column:     17,
					Severity:   severity.SeverityWarning,
					Context: map[string]any{
						"names":            []string{"identifier"},
						"declared_version": "3.0.3",
						"introduced_in":    "3.1.0",
					},
				},
				{
					Category: WarnFieldNotInVersion,
					Path:     "servers[0]",
					Message: "name on server 'https://a.example.com' of doc0.yaml is not kept: " +
						fmt.Sprintf(notKept, "3.0.3", "name on a Server Object", "3.2.0"),
					SourceFile: "doc0.yaml",
					Line:       10,
					Column:     5,
					Severity:   severity.SeverityWarning,
					Context: map[string]any{
						"names":            []string{"https://a.example.com"},
						"declared_version": "3.0.3",
						"introduced_in":    "3.2.0",
					},
				},
			},
		},
		{
			name: "the servers a later document's path items are given",
			specs: []string{`openapi: 3.0.3
info:
  title: A
  version: "1"
servers:
  - url: https://a.example.com
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
`, `openapi: 3.2.0
info:
  title: B
  version: "1"
servers:
  - url: https://c.example.com
  - url: https://b.example.com
    name: prod
paths:
  /b:
    get:
      responses:
        "200":
          description: ok
`},
			category: WarnFieldNotInVersion,
			want: []JoinWarning{
				{
					Category: WarnFieldNotInVersion,
					Path:     "servers[1]",
					Message: "name on server 'https://b.example.com' of doc1.yaml is not kept: " +
						fmt.Sprintf(notKept, "3.0.3", "name on a Server Object", "3.2.0"),
					SourceFile: "doc1.yaml",
					Line:       7,
					Column:     5,
					Severity:   severity.SeverityWarning,
					Context: map[string]any{
						"names":            []string{"https://b.example.com"},
						"declared_version": "3.0.3",
						"introduced_in":    "3.2.0",
					},
				},
			},
		},
		{
			name: "the $self of a later document below its version",
			specs: []string{`openapi: 3.1.0
info:
  title: A
  version: "1"
paths: {}
`, `openapi: 3.1.0
info:
  title: B
  version: "1"
$self: https://b.example.com/openapi
paths: {}
`},
			category: WarnFieldNotInVersion,
			want: []JoinWarning{
				{
					Category: WarnFieldNotInVersion,
					Path:     "$self",
					Message: "$self 'https://b.example.com/openapi' of doc1.yaml is not kept: " +
						fmt.Sprintf(notKept, "3.1.0", "$self", "3.2.0"),
					SourceFile: "doc1.yaml",
					Line:       5,
					Column:     8,
					Severity:   severity.SeverityWarning,
					Context: map[string]any{
						"names":            []string{"https://b.example.com/openapi"},
						"declared_version": "3.1.0",
						"introduced_in":    "3.2.0",
					},
				},
			},
		},
		{
			name: "the $self of a later OAS 3.2 document",
			specs: []string{`openapi: 3.1.0
info:
  title: A
  version: "1"
paths: {}
`, `openapi: 3.2.0
info:
  title: B
  version: "1"
$self: https://b.example.com/openapi
paths: {}
`},
			category: WarnSelfDropped,
			want: []JoinWarning{
				{
					Category: WarnSelfDropped,
					Path:     "$self",
					Message: "$self 'https://b.example.com/openapi' of doc1.yaml dropped: " +
						fmt.Sprintf(notKept, "3.1.0", "$self", "3.2.0") +
						", and relative references in doc1.yaml were written against the one dropped",
					SourceFile: "doc1.yaml",
					Line:       5,
					Column:     8,
					Severity:   severity.SeverityWarning,
					Context: map[string]any{
						"dropped":          "https://b.example.com/openapi",
						"kept":             "",
						"declared_version": "3.1.0",
						"introduced_in":    "3.2.0",
						contextSecondFile:  "doc1.yaml",
					},
				},
			},
		},
		{
			name: "a later OAS 2.0 document's tags and the first's info",
			specs: []string{`swagger: "2.0"
info:
  title: A
  summary: S
  version: "1"
  license:
    name: MIT
    identifier: MIT
tags:
  - name: a
paths: {}
`, `swagger: "2.0"
info:
  title: B
  version: "1"
tags:
  - name: x
  - name: b
    kind: nav
paths: {}
`},
			category: WarnFieldNotInVersion,
			want: []JoinWarning{
				{
					Category: WarnFieldNotInVersion,
					Path:     "tags[1]",
					Message: "kind on tag 'b' of doc1.yaml is not kept: " +
						fmt.Sprintf(notKept, "2.0", "kind on a Tag Object", "3.2.0"),
					SourceFile: "doc1.yaml",
					Line:       7,
					Column:     5,
					Severity:   severity.SeverityWarning,
					Context: map[string]any{
						"names":            []string{"b"},
						"declared_version": "2.0",
						"introduced_in":    "3.2.0",
					},
				},
				{
					Category: WarnFieldNotInVersion,
					Path:     "info.summary",
					Message: "info.summary of doc0.yaml is not kept: " +
						fmt.Sprintf(notKept, "2.0", "summary on an Info Object", "3.1.0"),
					SourceFile: "doc0.yaml",
					Line:       4,
					Column:     12,
					Severity:   severity.SeverityWarning,
					Context: map[string]any{
						"names":            []string{"summary"},
						"declared_version": "2.0",
						"introduced_in":    "3.1.0",
					},
				},
				{
					Category: WarnFieldNotInVersion,
					Path:     "info.license.identifier",
					Message: "info.license.identifier of doc0.yaml is not kept: " +
						fmt.Sprintf(notKept, "2.0", "identifier on a License Object", "3.1.0"),
					SourceFile: "doc0.yaml",
					Line:       8,
					Column:     17,
					Severity:   severity.SeverityWarning,
					Context: map[string]any{
						"names":            []string{"identifier"},
						"declared_version": "2.0",
						"introduced_in":    "3.1.0",
					},
				},
			},
		},
		{
			name: "a carried components map",
			specs: []string{`openapi: 3.0.3
info:
  title: A
  version: "1"
paths: {}
`, `openapi: 3.1.0
info:
  title: B
  version: "1"
paths: {}
components:
  pathItems:
    Beta: {}
    Alpha: {}
`},
			category: WarnFieldBeyondVersion,
			want: []JoinWarning{
				{
					Category: WarnFieldBeyondVersion,
					Path:     "components.pathItems",
					Message: "the joined document keeps components.pathItems 'Alpha', 'Beta', so that a $ref to one " +
						"still names it, though it declares OpenAPI 3.0.3, which has no components.pathItems " +
						"(introduced in OpenAPI 3.1.0)",
					Severity: severity.SeverityWarning,
					Context: map[string]any{
						"names":            []string{"Alpha", "Beta"},
						"declared_version": "3.0.3",
						"introduced_in":    "3.1.0",
					},
				},
			},
		},
		{
			name: "a later document's jsonSchemaDialect dropped",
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
			category: WarnDialectChanged,
			want: []JoinWarning{
				{
					Category: WarnDialectChanged,
					Path:     "jsonSchemaDialect",
					Message: "jsonSchemaDialect 'https://example.com/b' of doc1.yaml dropped: the joined document " +
						"keeps 'https://example.com/a' from doc0.yaml, and the schemas in doc1.yaml were written " +
						"against the one dropped",
					SourceFile: "doc1.yaml",
					Line:       5,
					Column:     20,
					Severity:   severity.SeverityWarning,
					Context: map[string]any{
						"dropped":         "https://example.com/b",
						"kept":            "https://example.com/a",
						contextFirstFile:  "doc0.yaml",
						contextSecondFile: "doc1.yaml",
					},
				},
			},
		},
		{
			name: "a later document's jsonSchemaDialect dropped where the first states none",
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
			category: WarnDialectChanged,
			want: []JoinWarning{
				{
					Category: WarnDialectChanged,
					Path:     "jsonSchemaDialect",
					Message: "jsonSchemaDialect 'https://example.com/b' of doc1.yaml dropped: the joined document " +
						"keeps no jsonSchemaDialect from doc0.yaml, and the schemas in doc1.yaml were written " +
						"against the one dropped",
					SourceFile: "doc1.yaml",
					Line:       5,
					Column:     20,
					Severity:   severity.SeverityWarning,
					Context: map[string]any{
						"dropped":         "https://example.com/b",
						"kept":            "",
						contextFirstFile:  "doc0.yaml",
						contextSecondFile: "doc1.yaml",
					},
				},
			},
		},
		{
			name: "a later document stating no jsonSchemaDialect",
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
			category: WarnDialectChanged,
			want: []JoinWarning{
				{
					Category: WarnDialectChanged,
					Path:     "jsonSchemaDialect",
					Message: "doc1.yaml has no jsonSchemaDialect of its own, so its schemas that declare no $schema " +
						"are read against the jsonSchemaDialect 'https://example.com/a' the joined document keeps " +
						"from doc0.yaml, not the default dialect of OpenAPI 3.1.0 they were written against",
					SourceFile: "doc1.yaml",
					Line:       1,
					Column:     10,
					Severity:   severity.SeverityWarning,
					Context: map[string]any{
						"dropped":         "",
						"kept":            "https://example.com/a",
						contextFirstFile:  "doc0.yaml",
						contextSecondFile: "doc1.yaml",
					},
				},
			},
		},
		{
			name: "a later document before OAS 3.1",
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
			category: WarnDialectChanged,
			want: []JoinWarning{
				{
					Category: WarnDialectChanged,
					Path:     "jsonSchemaDialect",
					Message: "doc1.yaml has no jsonSchemaDialect of its own, so its schemas that declare no $schema " +
						"are read against the jsonSchemaDialect 'https://example.com/a' the joined document keeps " +
						"from doc0.yaml, not the default dialect they were written against",
					SourceFile: "doc1.yaml",
					Line:       1,
					Column:     10,
					Severity:   severity.SeverityWarning,
					Context: map[string]any{
						"dropped":         "",
						"kept":            "https://example.com/a",
						contextFirstFile:  "doc0.yaml",
						contextSecondFile: "doc1.yaml",
					},
				},
			},
		},
		{
			name: "a later OAS 3.1 document stating none in a 3.2.1 join",
			specs: []string{`openapi: 3.2.1
info:
  title: A
  version: "1"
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
			category: WarnDialectChanged,
			want: []JoinWarning{
				{
					Category: WarnDialectChanged,
					Path:     "jsonSchemaDialect",
					Message: "doc1.yaml has no jsonSchemaDialect of its own, so its schemas that declare no $schema " +
						"are read against the default dialect of OpenAPI 3.2.1, which the joined document declares, " +
						"not the default dialect of OpenAPI 3.1.0 they were written against",
					SourceFile: "doc1.yaml",
					Line:       1,
					Column:     10,
					Severity:   severity.SeverityWarning,
					Context: map[string]any{
						"dropped":         "",
						"kept":            "",
						contextFirstFile:  "doc0.yaml",
						contextSecondFile: "doc1.yaml",
					},
				},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			docs, maps := parseMapped(t, tt.specs...)
			result, err := JoinWithOptions(append([]Option{WithParsed(docs...), WithSourceMaps(maps)}, tt.opts...)...)
			require.NoError(t, err)
			assertWarnings(t, tt.want, result.StructuredWarnings.ByCategory(tt.category))
		})
	}
}
