package joiner

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// fieldWarnings returns the message and path of each WarnFieldNotInVersion
// warning.
func fieldWarnings(result *JoinResult) [][2]string {
	warnings := result.StructuredWarnings.ByCategory(WarnFieldNotInVersion)
	got := make([][2]string, 0, len(warnings))
	for _, w := range warnings {
		got = append(got, [2]string{w.Message, w.Path})
	}
	return got
}

// One warning per field names every tag that set it once, in bytewise order,
// with a plural noun, and is placed at the first named where it is first
// written. The first document's own tags are held to its version too.
func TestTagFieldWarningNamesEachTagOnce(t *testing.T) {
	first := parser.ParseResult{
		SourcePath: "first.yaml",
		OASVersion: parser.OASVersion303,
		Document: &parser.OAS3Document{
			OpenAPI: "3.0.3",
			Info:    &parser.Info{Title: "A", Version: "1"},
			Paths:   parser.Paths{},
			Tags:    []*parser.Tag{{Name: "own", Kind: "nav"}},
		},
	}
	later := parser.ParseResult{
		SourcePath: "later.yaml",
		OASVersion: parser.OASVersion320,
		Document: &parser.OAS3Document{
			OpenAPI: "3.2.0",
			Info:    &parser.Info{Title: "B", Version: "1"},
			Tags: []*parser.Tag{
				{Name: "beta", Summary: "b"},
				{Name: "alpha", Summary: "a"},
				{Name: "alpha", Summary: "again"},
			},
		},
	}
	result, err := JoinWithOptions(WithParsed(first, later), WithDeduplicateTags(false))
	require.NoError(t, err)
	assert.Equal(t, [][2]string{
		{"kind on tag 'own' of first.yaml is not kept: the joined document declares OpenAPI 3.0.3, which has no kind on a Tag Object (introduced in OpenAPI 3.2.0)", "tags[0]"},
		{"summary on tags 'alpha', 'beta' of later.yaml is not kept: the joined document declares OpenAPI 3.0.3, which has no summary on a Tag Object (introduced in OpenAPI 3.2.0)", "tags[1]"},
	}, fieldWarnings(result))
	for _, tag := range result.Document.(*parser.OAS3Document).Tags {
		assert.Empty(t, tag.Summary+tag.Kind, tag.Name)
	}
}

// A server's name the joined document's version lacks is left out of the root
// servers, and the warning names the document those servers came from, which
// is not the first when the first has no paths.
func TestServerNameWarningNamesTheDocumentTheRootServersCameFrom(t *testing.T) {
	ok := &parser.Responses{Codes: map[string]*parser.Response{"200": {Description: "ok"}}}
	first := parser.ParseResult{
		SourcePath: "first.yaml",
		OASVersion: parser.OASVersion303,
		Document:   &parser.OAS3Document{OpenAPI: "3.0.3", Info: &parser.Info{Title: "A", Version: "1"}},
	}
	later := parser.ParseResult{
		SourcePath: "later.yaml",
		OASVersion: parser.OASVersion320,
		Document: &parser.OAS3Document{
			OpenAPI: "3.2.0",
			Info:    &parser.Info{Title: "B", Version: "1"},
			Servers: []*parser.Server{{URL: "https://b.example.com", Name: "prod"}, {URL: "https://a.example.com", Name: "dev"}},
			Paths:   parser.Paths{"/b": {Get: &parser.Operation{Responses: ok}}},
		},
	}
	result, err := JoinWithOptions(WithParsed(first, later))
	require.NoError(t, err)
	assert.Equal(t, [][2]string{
		{"name on servers 'https://a.example.com', 'https://b.example.com' of later.yaml is not kept: the joined document declares OpenAPI 3.0.3, which has no name on a Server Object (introduced in OpenAPI 3.2.0)", "servers[1]"},
	}, fieldWarnings(result))
	joined := result.Document.(*parser.OAS3Document)
	require.Len(t, joined.Servers, 2)
	assert.Empty(t, joined.Servers[0].Name+joined.Servers[1].Name)
	assert.Equal(t, "prod", later.Document.(*parser.OAS3Document).Servers[0].Name, "the source's server is left alone")
}

// The servers the join states on a document's path items leave out a name the
// joined document's version lacks, in copies: the document's own servers keep
// it.
func TestMountedServersLeaveTheSourcesNames(t *testing.T) {
	ok := &parser.Responses{Codes: map[string]*parser.Response{"200": {Description: "ok"}}}
	servers := []*parser.Server{{URL: "https://b.example.com", Name: "prod"}}
	first := parser.ParseResult{
		SourcePath: "first.yaml",
		OASVersion: parser.OASVersion303,
		Document: &parser.OAS3Document{
			OpenAPI: "3.0.3",
			Info:    &parser.Info{Title: "A", Version: "1"},
			Servers: []*parser.Server{{URL: "https://a.example.com"}},
			Paths:   parser.Paths{"/a": {Get: &parser.Operation{Responses: ok}}},
		},
	}
	later := parser.ParseResult{
		SourcePath: "later.yaml",
		OASVersion: parser.OASVersion320,
		Document: &parser.OAS3Document{
			OpenAPI: "3.2.0",
			Info:    &parser.Info{Title: "B", Version: "1"},
			Servers: servers,
			Paths:   parser.Paths{"/b": {Get: &parser.Operation{Responses: ok}}},
		},
	}
	result, err := JoinWithOptions(WithParsed(first, later))
	require.NoError(t, err)
	assert.Equal(t, [][2]string{
		{"name on server 'https://b.example.com' of later.yaml is not kept: the joined document declares OpenAPI 3.0.3, which has no name on a Server Object (introduced in OpenAPI 3.2.0)", "servers[0]"},
	}, fieldWarnings(result))
	stated := result.Document.(*parser.OAS3Document).Paths["/b"].Servers
	require.Len(t, stated, 1)
	assert.Equal(t, parser.Server{URL: "https://b.example.com"}, *stated[0])
	assert.Equal(t, "prod", servers[0].Name)
}

// The joined document's $self is the first document's only when the version
// the joined document declares has $self: a document built in Go whose parse
// result says OAS 3.2 but whose openapi field declares 3.1 states none, as a
// 3.1 document does.
func TestFirstDocumentsSelfFollowsTheDeclaredVersion(t *testing.T) {
	first := parser.ParseResult{
		SourcePath: "first.yaml",
		OASVersion: parser.OASVersion320,
		Document: &parser.OAS3Document{
			OpenAPI: "3.1.0",
			Info:    &parser.Info{Title: "A", Version: "1"},
			Paths:   parser.Paths{},
			Self:    "https://api.example.com/openapi",
		},
	}
	second := parser.ParseResult{
		SourcePath: "second.yaml",
		OASVersion: parser.OASVersion310,
		Document:   &parser.OAS3Document{OpenAPI: "3.1.0", Info: &parser.Info{Title: "B", Version: "1"}, Paths: parser.Paths{}},
	}
	result, err := JoinWithOptions(WithParsed(first, second))
	require.NoError(t, err)
	assert.Empty(t, result.StructuredWarnings)
	assert.Empty(t, result.Document.(*parser.OAS3Document).Self)
}
