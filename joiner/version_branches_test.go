package joiner

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/internal/severity"
	"github.com/erraggy/oastools/parser"
)

// An OAS 2.0 document built in Go is read by its swagger field, whatever its
// parse result says, as an OAS 3 document is read by its openapi field.
func TestOAS2DocumentIsReadByItsSwaggerField(t *testing.T) {
	build := func(path, title string) parser.ParseResult {
		return parser.ParseResult{
			SourcePath: path,
			Version:    "3.0.3",
			OASVersion: parser.OASVersion303,
			Document: &parser.OAS2Document{
				Swagger: "2.0",
				Info:    &parser.Info{Title: title, Version: "1"},
				Paths:   parser.Paths{},
			},
		}
	}
	result, err := JoinWithOptions(WithParsed(build("a.yaml", "A"), build("b.yaml", "B")))
	require.NoError(t, err)
	doc, ok := result.Document.(*parser.OAS2Document)
	require.True(t, ok, "%T", result.Document)
	assert.Equal(t, "2.0", doc.Swagger)
	assert.Equal(t, parser.OASVersion20, doc.OASVersion)
	assert.Equal(t, []any{"2.0", parser.OASVersion20}, []any{result.Version, result.OASVersion})
}

// The version the joined document declares is the one the first document's
// field states, and the joined document's OASVersion, what is left out and
// JoinResult's version all follow it, whatever the first document's parse
// result and its own OASVersion say.
func TestJoinedVersionFollowsTheFirstDocumentsField(t *testing.T) {
	ok := &parser.Responses{Codes: map[string]*parser.Response{"200": {Description: "ok"}}}
	t.Run("OAS 3", func(t *testing.T) {
		first := parser.ParseResult{
			SourcePath: "first.yaml",
			Version:    "3.1.0",
			OASVersion: parser.OASVersion310,
			Document: &parser.OAS3Document{
				OpenAPI:    "3.0.3",
				OASVersion: parser.OASVersion310,
				Info:       &parser.Info{Title: "A", Version: "1", Summary: "s"},
				Paths:      parser.Paths{},
			},
		}
		later := parser.ParseResult{
			SourcePath: "later.yaml",
			Version:    "3.1.0",
			OASVersion: parser.OASVersion310,
			Document: &parser.OAS3Document{
				OpenAPI:  "3.1.0",
				Info:     &parser.Info{Title: "B", Version: "1"},
				Webhooks: map[string]*parser.PathItem{"ping": {Post: &parser.Operation{Responses: ok}}},
			},
		}
		result, err := JoinWithOptions(WithParsed(first, later))
		require.NoError(t, err)
		doc := result.Document.(*parser.OAS3Document)
		assert.Equal(t, "3.0.3", doc.OpenAPI)
		assert.Equal(t, parser.OASVersion303, doc.OASVersion)
		assert.Equal(t, []any{"3.0.3", parser.OASVersion303}, []any{result.Version, result.OASVersion})
		assert.Nil(t, doc.Webhooks)
		assert.Empty(t, doc.Info.Summary)
		withheld := result.StructuredWarnings.ByCategory(WarnFieldNotInVersion)
		paths := make([]string, 0, len(withheld))
		for _, w := range withheld {
			paths = append(paths, w.Path)
		}
		assert.Equal(t, []string{"webhooks", "info.summary"}, paths)
	})
	t.Run("OAS 2.0", func(t *testing.T) {
		build := func(path, title string) parser.ParseResult {
			return parser.ParseResult{
				SourcePath: path,
				Document: &parser.OAS2Document{
					Swagger: "2.0",
					Info:    &parser.Info{Title: title, Version: "1"},
					Paths:   parser.Paths{},
				},
			}
		}
		result, err := JoinWithOptions(WithParsed(build("a.yaml", "A"), build("b.yaml", "B")))
		require.NoError(t, err)
		doc := result.Document.(*parser.OAS2Document)
		assert.Equal(t, "2.0", doc.Swagger)
		assert.Equal(t, parser.OASVersion20, doc.OASVersion)
		assert.Equal(t, []any{"2.0", parser.OASVersion20}, []any{result.Version, result.OASVersion})
	})
}

// Two documents of OAS 2.0 and OAS 3 cannot be joined, and the error names
// each by the version its field states.
func TestIncompatibleVersionsAreNamedByTheirFields(t *testing.T) {
	first := parser.ParseResult{
		SourcePath: "first.yaml",
		OASVersion: parser.OASVersion20,
		Document:   &parser.OAS2Document{Swagger: "2.0", Info: &parser.Info{Title: "A", Version: "1"}},
	}
	second := parser.ParseResult{
		SourcePath: "second.yaml",
		Version:    "3.1.0",
		OASVersion: parser.OASVersion310,
		Document:   &parser.OAS3Document{OpenAPI: "3.0.3", Info: &parser.Info{Title: "B", Version: "1"}},
	}
	_, err := JoinWithOptions(WithParsed(first, second))
	require.EqualError(t, err,
		"joiner: incompatible versions: first.yaml (2.0) and second.yaml (3.0.3) cannot be joined")
}

// A tags list holding a null entry is read past it: the tag after it is
// placed at its own position, whether the null is in the first document or a
// later one and whether or not the merge keeps it.
func TestTagFieldWarningSkipsANullTag(t *testing.T) {
	withNull := func(version string) string {
		return "openapi: " + version + `
info:
  title: T
  version: "1"
paths: {}
tags:
  - null
  - name: b
    kind: nav
`
	}
	plain := `openapi: 3.0.3
info:
  title: P
  version: "1"
paths: {}
`
	tests := []struct {
		name  string
		specs []string
		opts  []Option
		file  string
	}{
		{name: "the first document", specs: []string{withNull("3.0.3"), plain}, file: "doc0.yaml"},
		{name: "a later document, deduplicating", specs: []string{plain, withNull("3.2.0")}, file: "doc1.yaml"},
		{
			name: "a later document, not deduplicating", specs: []string{plain, withNull("3.2.0")},
			opts: []Option{WithDeduplicateTags(false)}, file: "doc1.yaml",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			docs, maps := parseMapped(t, tt.specs...)
			result, err := JoinWithOptions(append([]Option{WithParsed(docs...), WithSourceMaps(maps)}, tt.opts...)...)
			require.NoError(t, err)
			assertWarnings(t, []JoinWarning{{
				Category: WarnFieldNotInVersion,
				Path:     "tags[1]",
				Message: "kind on tag 'b' of " + tt.file + " is not kept: the joined document declares OpenAPI " +
					"3.0.3, which has no kind on a Tag Object (introduced in OpenAPI 3.2.0)",
				SourceFile: tt.file,
				Line:       8,
				Column:     5,
				Severity:   severity.SeverityWarning,
				Context: map[string]any{
					"names":            []string{"b"},
					"declared_version": "3.0.3",
					"introduced_in":    "3.2.0",
				},
			}}, result.StructuredWarnings.ByCategory(WarnFieldNotInVersion))
			for _, tag := range result.Document.(*parser.OAS3Document).Tags {
				if tag != nil {
					assert.Empty(t, tag.Kind, tag.Name)
				}
			}
		})
	}
}

// A join declaring OAS 3.2 keeps a $self, so no warning says the joined
// document has none, whatever version a later document that wrote one
// declares.
func TestJoinDeclaringSelfsVersionSaysItHasOne(t *testing.T) {
	spec := func(version, title, self string) string {
		return "openapi: " + version + `
info:
  title: ` + title + `
  version: "1"
$self: ` + self + `
paths: {}
`
	}
	for _, later := range []string{"3.1.0", "3.2.0"} {
		t.Run(later, func(t *testing.T) {
			docs := parseDocs(t, spec("3.2.0", "A", "https://a.example.com/openapi"),
				spec(later, "B", "https://b.example.com/openapi"))
			result, err := JoinWithOptions(WithParsed(docs...))
			require.NoError(t, err)
			assert.Equal(t, "https://a.example.com/openapi", result.Document.(*parser.OAS3Document).Self)
			for _, w := range result.StructuredWarnings {
				assert.NotContains(t, w.Message, "declares OpenAPI 3.2.0, which has no $self", w.Message)
			}
		})
	}
}

// A server's name the joined document's version lacks is reported against
// the document that wrote the servers, by position when it was given no
// source path: for the servers stated on a later document's path items, and
// for the root servers taken from a later document.
func TestServerNameWarningNamesALaterUnnamedDocument(t *testing.T) {
	ok := &parser.Responses{Codes: map[string]*parser.Response{"200": {Description: "ok"}}}
	build := func(openapi string, version parser.OASVersion, servers []*parser.Server, paths parser.Paths) parser.ParseResult {
		return parser.ParseResult{OASVersion: version, Document: &parser.OAS3Document{
			OpenAPI: openapi, Info: &parser.Info{Title: openapi, Version: "1"}, Servers: servers, Paths: paths,
		}}
	}
	tests := []struct {
		name  string
		first parser.ParseResult
	}{
		{
			name: "path items",
			first: build("3.0.3", parser.OASVersion303, []*parser.Server{{URL: "https://a.example.com"}},
				parser.Paths{"/a": {Get: &parser.Operation{Responses: ok}}}),
		},
		{name: "the root", first: build("3.0.3", parser.OASVersion303, nil, nil)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			later := build("3.2.0", parser.OASVersion320,
				[]*parser.Server{{URL: "https://b.example.com", Name: "prod"}},
				parser.Paths{"/b": {Get: &parser.Operation{Responses: ok}}})
			result, err := JoinWithOptions(WithParsed(tt.first, later))
			require.NoError(t, err)
			assertWarnings(t, []JoinWarning{{
				Category: WarnFieldNotInVersion,
				Path:     "servers[0]",
				Message: "name on server 'https://b.example.com' of document 1 is not kept: the joined document " +
					"declares OpenAPI 3.0.3, which has no name on a Server Object (introduced in OpenAPI 3.2.0)",
				SourceFile: "document 1",
				Severity:   severity.SeverityWarning,
				Context: map[string]any{
					"names":            []string{"https://b.example.com"},
					"declared_version": "3.0.3",
					"introduced_in":    "3.2.0",
				},
			}}, result.StructuredWarnings.ByCategory(WarnFieldNotInVersion))
		})
	}
}
