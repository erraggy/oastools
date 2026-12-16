package joiner

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"

	"github.com/erraggy/oastools/parser"
)

// A message names at most ten values, sorted, and counts the rest; the
// warning's Context holds every name, and its location is the first one's.
func TestFieldNotInVersionNamesAtMostTen(t *testing.T) {
	tests := []struct {
		count int
		want  string
	}{
		{1, "webhooks 'w00' of doc1.yaml is not kept: the joined document declares OpenAPI 3.0.3, which has no webhooks (introduced in OpenAPI 3.1.0)"},
		{2, "webhooks 'w00', 'w01' of doc1.yaml are not kept: the joined document declares OpenAPI 3.0.3, which has no webhooks (introduced in OpenAPI 3.1.0)"},
		{10, "webhooks 'w00', 'w01', 'w02', 'w03', 'w04', 'w05', 'w06', 'w07', 'w08', 'w09' of doc1.yaml are not kept: the joined document declares OpenAPI 3.0.3, which has no webhooks (introduced in OpenAPI 3.1.0)"},
		{11, "webhooks 'w00', 'w01', 'w02', 'w03', 'w04', 'w05', 'w06', 'w07', 'w08', 'w09' and 1 more of doc1.yaml are not kept: the joined document declares OpenAPI 3.0.3, which has no webhooks (introduced in OpenAPI 3.1.0)"},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprint(tt.count), func(t *testing.T) {
			var later strings.Builder
			later.WriteString(`openapi: 3.1.0
info:
  title: B
  version: "1"
webhooks:
`)
			names := make([]string, 0, tt.count)
			// Written in reverse, so the message's order is its own.
			for i := tt.count - 1; i >= 0; i-- {
				fmt.Fprintf(&later, `  w%02d:
    post:
      responses:
        "200":
          description: ok
`, i)
			}
			for i := range tt.count {
				names = append(names, fmt.Sprintf("w%02d", i))
			}
			docs := parseDocs(t, `openapi: 3.0.3
info:
  title: A
  version: "1"
paths: {}
`, later.String())
			mapped, err := parser.ParseWithOptions(parser.WithBytes([]byte(later.String())), parser.WithSourceMap(true))
			require.NoError(t, err)
			maps := map[string]*parser.SourceMap{docs[1].SourcePath: mapped.SourceMap}

			result, err := JoinWithOptions(WithParsed(docs...), WithSourceMaps(maps))
			require.NoError(t, err)
			warnings := result.StructuredWarnings.ByCategory(WarnFieldNotInVersion)
			require.Len(t, warnings, 1)
			assert.Equal(t, tt.want, warnings[0].Message)
			assert.Equal(t, names, warnings[0].Context["names"])
			first := mapped.SourceMap.GetPath("$.webhooks.w00")
			require.NotZero(t, first.Line)
			assert.Equal(t, first.Line, warnings[0].Line)
		})
	}
}

// A tag's warning locates the tag it was cleared from: the merge keeps each
// tag of a document in order, so one written twice under one name is told
// apart by its position, and one a deduplicating merge drops is skipped.
func TestTagFieldWarningLocatesTheTag(t *testing.T) {
	base := `openapi: 3.0.3
info:
  title: A
  version: "1"
paths: {}
tags:
  - name: shared
`
	later := `openapi: 3.2.0
info:
  title: B
  version: "1"
paths: {}
tags:
  - name: shared
    summary: Dropped by deduplication
  - name: dup
  - name: dup
    kind: nav
  - name: extra
    parent: dup
`
	tests := []struct {
		name        string
		deduplicate bool
		want        []string
	}{
		{
			name:        "deduplicated",
			deduplicate: true,
			want: []string{
				"tags[3]: parent on tag 'extra' of doc1.yaml is not kept: the joined document declares OpenAPI 3.0.3, which has no parent on a Tag Object (introduced in OpenAPI 3.2.0)",
			},
		},
		{
			name: "each kept",
			want: []string{
				"tags[0]: summary on tag 'shared' of doc1.yaml is not kept: the joined document declares OpenAPI 3.0.3, which has no summary on a Tag Object (introduced in OpenAPI 3.2.0)",
				"tags[3]: parent on tag 'extra' of doc1.yaml is not kept: the joined document declares OpenAPI 3.0.3, which has no parent on a Tag Object (introduced in OpenAPI 3.2.0)",
				"tags[2]: kind on tag 'dup' of doc1.yaml is not kept: the joined document declares OpenAPI 3.0.3, which has no kind on a Tag Object (introduced in OpenAPI 3.2.0)",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := JoinWithOptions(WithParsed(parseDocs(t, base, later)...), WithDeduplicateTags(tt.deduplicate))
			require.NoError(t, err)
			var got []string
			for _, w := range result.StructuredWarnings.ByCategory(WarnFieldNotInVersion) {
				got = append(got, w.Path+": "+w.Message)
			}
			assert.Equal(t, tt.want, got)
		})
	}
}

// Documents built in Go carry no source path and may carry no version string:
// a message names such a document by its position and states the version the
// joined document declares.
func TestFieldNotInVersionForDocumentsBuiltInGo(t *testing.T) {
	ok := &parser.Responses{Codes: map[string]*parser.Response{"200": {Description: "ok"}}}
	first := parser.ParseResult{
		Document: &parser.OAS3Document{
			OpenAPI:  "3.0.3",
			Info:     &parser.Info{Title: "A", Version: "1"},
			Paths:    parser.Paths{},
			Webhooks: map[string]*parser.PathItem{"own": {Post: &parser.Operation{Responses: ok}}},
		},
		OASVersion: parser.OASVersion303,
	}
	later := parser.ParseResult{
		Document: &parser.OAS3Document{
			OpenAPI:  "3.1.0",
			Info:     &parser.Info{Title: "B", Version: "1"},
			Webhooks: map[string]*parser.PathItem{"ping": {Post: &parser.Operation{Responses: ok}}},
		},
		OASVersion: parser.OASVersion310,
	}

	docs := []parser.ParseResult{first, later}
	result, err := JoinWithOptions(WithParsed(docs...))
	require.NoError(t, err)

	var got []string
	for _, w := range result.StructuredWarnings {
		if w.Category != WarnGenericSourceName {
			got = append(got, string(w.Category)+": "+w.Message)
		}
	}
	assert.Equal(t, []string{
		"version_mismatch: joining documents with different minor versions: document 0 (3.0.3) and document 1 (3.1.0). Result will use version 3.0.3",
		"field_not_in_version: webhooks 'own' of document 0 is not kept: the joined document declares OpenAPI 3.0.3, which has no webhooks (introduced in OpenAPI 3.1.0)",
		"field_not_in_version: webhooks 'ping' of document 1 is not kept: the joined document declares OpenAPI 3.0.3, which has no webhooks (introduced in OpenAPI 3.1.0)",
	}, got)
	assert.Nil(t, result.Document.(*parser.OAS3Document).Webhooks)
	assert.Equal(t, []string{"", ""}, []string{docs[0].SourcePath, docs[1].SourcePath}, "the caller's documents are left alone")
}

// Clearing tag fields costs the same per tag however many there are, and adds
// one warning per field rather than one per tag.
func TestTagFieldsInVersionCostIsLinear(t *testing.T) {
	join := func(count int) (allocs float64, warnings int) {
		tags := make([]*parser.Tag, count)
		for i := range tags {
			tags[i] = &parser.Tag{Name: fmt.Sprintf("t%d", i), Parent: "t0"}
		}
		docs := []parser.ParseResult{
			{SourcePath: "a.yaml", OASVersion: parser.OASVersion303, Document: &parser.OAS3Document{
				OpenAPI: "3.0.3", Info: &parser.Info{Title: "A", Version: "1"}, Paths: parser.Paths{},
			}},
			{SourcePath: "b.yaml", OASVersion: parser.OASVersion320, Document: &parser.OAS3Document{
				OpenAPI: "3.2.0", Info: &parser.Info{Title: "B", Version: "1"}, Tags: tags,
			}},
		}
		var kept []*JoinResult
		allocs = testing.AllocsPerRun(1, func() {
			result, err := JoinWithOptions(WithParsed(docs...))
			require.NoError(t, err)
			kept = append(kept, result)
		})
		return allocs, len(kept[len(kept)-1].StructuredWarnings.ByCategory(WarnFieldNotInVersion))
	}

	small, smallWarnings := join(1_000)
	large, largeWarnings := join(10_000)
	assert.Equal(t, 1, smallWarnings)
	assert.Equal(t, 1, largeWarnings)
	// Each tag is copied once, and its name kept for the warning.
	assert.LessOrEqual(t, large-small, float64(9_000*3), "allocations for 9,000 more tags: %v", large-small)
}

// Finding where each tag the join kept was written reads each written position
// at most once, however many tags there are and however many the merge
// dropped.
func TestTagPositionsReadTheListOnce(t *testing.T) {
	const count = 10_000
	written := make([]*parser.Tag, count)
	var kept []*parser.Tag
	for i := range written {
		written[i] = &parser.Tag{Name: fmt.Sprintf("t%d", i)}
		if i%3 != 0 {
			kept = append(kept, written[i])
		}
	}
	written[3] = nil
	reads := 0
	nameAt := func(i int) (string, bool) {
		reads++
		if written[i] == nil {
			return "", false
		}
		return written[i].Name, true
	}
	var positions []int
	positionsIn(kept, count, nameAt, func(tag *parser.Tag, at int) {
		assert.Same(t, written[at], tag)
		positions = append(positions, at)
	})
	assert.Len(t, positions, len(kept))
	assert.LessOrEqual(t, reads, count)
}

// The first document's own fields are held to the version it declares like
// any other document's, including when it was built in Go and holds fields
// its version does not define.
func TestFirstDocumentFieldsNotInVersion(t *testing.T) {
	ok := &parser.Responses{Codes: map[string]*parser.Response{"200": {Description: "ok"}}}
	first := parser.ParseResult{
		SourcePath: "first.yaml",
		Document: &parser.OAS3Document{
			OpenAPI:           "3.0.3",
			Info:              &parser.Info{Title: "A", Version: "1"},
			JSONSchemaDialect: "https://example.com/dialect",
			Paths:             parser.Paths{},
			Webhooks:          map[string]*parser.PathItem{"ping": {Post: &parser.Operation{Responses: ok}}},
			Components:        &parser.Components{},
		},
		OASVersion: parser.OASVersion303,
	}
	second := parseDocs(t, `openapi: 3.0.3
info:
  title: B
  version: "1"
paths: {}
`)[0]
	second.SourcePath = "second.yaml"

	result, err := JoinWithOptions(WithParsed(first, second))
	require.NoError(t, err)

	got := make([]string, 0, len(result.StructuredWarnings))
	for _, w := range result.StructuredWarnings {
		got = append(got, string(w.Category)+": "+w.Message)
	}
	assert.Equal(t, []string{
		"field_not_in_version: jsonSchemaDialect 'https://example.com/dialect' of first.yaml is not kept: the joined document declares OpenAPI 3.0.3, which has no jsonSchemaDialect (introduced in OpenAPI 3.1.0)",
		"field_not_in_version: webhooks 'ping' of first.yaml is not kept: the joined document declares OpenAPI 3.0.3, which has no webhooks (introduced in OpenAPI 3.1.0)",
	}, got)

	out, err := yaml.Marshal(result.Document)
	require.NoError(t, err)
	assert.Equal(t, `openapi: 3.0.3
info:
    title: A
    version: "1"
paths: {}
components: {}
`, string(out))
}

// The first document's openapi field decides the version the joined document
// declares, writes and holds every other document to, whatever else its parse
// result says. With no openapi field, the parse result's version string, then
// its version, decide.
func TestFirstDocumentsOpenAPIFieldDecidesTheVersion(t *testing.T) {
	ok := &parser.Responses{Codes: map[string]*parser.Response{"200": {Description: "ok"}}}
	later := parser.ParseResult{
		SourcePath: "later.yaml",
		OASVersion: parser.OASVersion310,
		Document: &parser.OAS3Document{
			OpenAPI:  "3.1.0",
			Info:     &parser.Info{Title: "B", Version: "1"},
			Webhooks: map[string]*parser.PathItem{"ping": {Post: &parser.Operation{Responses: ok}}},
		},
	}
	tests := []struct {
		name    string
		openapi string
		version string
		oas     parser.OASVersion
		want    string
	}{
		{name: "the openapi field over both", openapi: "3.0.3", version: "3.1.0", oas: parser.OASVersion310, want: "3.0.3"},
		{name: "the version string with no openapi field", version: "3.0.2", oas: parser.OASVersion310, want: "3.0.2"},
		{name: "the version with neither", oas: parser.OASVersion301, want: "3.0.1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			first := parser.ParseResult{
				SourcePath: "first.yaml",
				Version:    tt.version,
				OASVersion: tt.oas,
				Document:   &parser.OAS3Document{OpenAPI: tt.openapi, Info: &parser.Info{Title: "A", Version: "1"}, Paths: parser.Paths{}},
			}
			result, err := JoinWithOptions(WithParsed(first, later))
			require.NoError(t, err)
			doc := result.Document.(*parser.OAS3Document)
			assert.Equal(t, tt.want, doc.OpenAPI)
			want, known := parser.ParseVersion(tt.want)
			require.True(t, known)
			assert.Equal(t, want, result.OASVersion)
			assert.Equal(t, tt.want, result.Version)
			assert.Equal(t, []any{tt.want, want}, []any{result.ToParseResult().Version, result.ToParseResult().OASVersion})
			assert.Nil(t, doc.Webhooks)
			withheld := result.StructuredWarnings.ByCategory(WarnFieldNotInVersion)
			require.Len(t, withheld, 1)
			assert.Equal(t, "webhooks 'ping' of later.yaml is not kept: the joined document declares OpenAPI "+tt.want+
				", which has no webhooks (introduced in OpenAPI 3.1.0)", withheld[0].Message)
		})
	}
}

// Whether two documents' versions differ is read from the version each
// declares, as the joined document's is.
func TestVersionMismatchReadsTheDeclaredVersions(t *testing.T) {
	build := func(openapi string, version parser.OASVersion, path string) parser.ParseResult {
		return parser.ParseResult{SourcePath: path, OASVersion: version, Document: &parser.OAS3Document{
			OpenAPI: openapi, Info: &parser.Info{Title: path, Version: "1"}, Paths: parser.Paths{},
		}}
	}
	tests := []struct {
		name  string
		first parser.ParseResult
		want  []string
	}{
		{name: "the same declared version", first: build("3.1.0", parser.OASVersion303, "first.yaml")},
		{name: "a declared version the parse result does not say", first: build("3.0.3", parser.OASVersion310, "first.yaml"),
			want: []string{"joining documents with different minor versions: first.yaml (3.0.3) and second.yaml (3.1.0). Result will use version 3.0.3"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := JoinWithOptions(WithParsed(tt.first, build("3.1.0", parser.OASVersion310, "second.yaml")))
			require.NoError(t, err)
			var got []string
			for _, w := range result.StructuredWarnings.ByCategory(WarnVersionMismatch) {
				got = append(got, w.Message)
			}
			assert.Equal(t, tt.want, got)
		})
	}
}

// An OAS 2.0 join writes the version it declares, which the first document's
// parse result gives when its swagger field is empty.
func TestOAS2JoinWritesTheDeclaredVersion(t *testing.T) {
	build := func(title string) parser.ParseResult {
		return parser.ParseResult{OASVersion: parser.OASVersion20, Document: &parser.OAS2Document{
			Info: &parser.Info{Title: title, Version: "1"}, Paths: parser.Paths{},
		}}
	}
	result, err := JoinWithOptions(WithParsed(build("A"), build("B")))
	require.NoError(t, err)
	assert.Equal(t, "2.0", result.Document.(*parser.OAS2Document).Swagger)
	assert.Equal(t, []any{"2.0", parser.OASVersion20}, []any{result.Version, result.OASVersion})
}
