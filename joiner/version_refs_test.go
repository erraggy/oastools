package joiner

import (
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const oas30WithOnePath = `openapi: 3.0.3
info:
  title: A
  version: "1"
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
`

// A reference into webhooks the joined document does not keep names nothing
// there, and the join says so.
func TestJoinReportsReferencesIntoWebhooksItLeavesOut(t *testing.T) {
	tests := []struct {
		name  string
		later string
		want  []string
	}{
		{
			name: "one path item reference",
			later: `openapi: 3.1.0
info:
  title: B
  version: "1"
paths:
  /mirror:
    $ref: '#/webhooks/hook'
webhooks:
  hook:
    post:
      responses:
        "200":
          description: ok
`,
			want: []string{"reference '#/webhooks/hook' in doc1.yaml names nothing in the joined document: it declares " +
				"OpenAPI 3.0.3, which has no webhooks (introduced in OpenAPI 3.1.0), so the webhooks of doc1.yaml are not kept"},
		},
		{
			name: "a path item reference and an operationRef",
			later: `openapi: 3.1.0
info:
  title: B
  version: "1"
paths:
  /mirror:
    $ref: '#/webhooks/later'
  /l:
    get:
      responses:
        "200":
          description: ok
          links:
            toHook:
              operationRef: '#/webhooks/hook/post'
webhooks:
  hook:
    post:
      responses:
        "200":
          description: ok
  later:
    $ref: '#/webhooks/hook'
`,
			want: []string{"2 references in doc1.yaml (the first is '#/webhooks/hook/post') name nothing in the joined " +
				"document: it declares OpenAPI 3.0.3, which has no webhooks (introduced in OpenAPI 3.1.0), so the webhooks " +
				"of doc1.yaml are not kept"},
		},
		{
			name: "references only among the webhooks",
			later: `openapi: 3.1.0
info:
  title: B
  version: "1"
paths: {}
webhooks:
  hook:
    post:
      responses:
        "200":
          description: ok
  later:
    $ref: '#/webhooks/hook'
`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := JoinWithOptions(WithParsed(parseDocs(t, oas30WithOnePath, tt.later)...))
			require.NoError(t, err)
			var got []string
			for _, w := range result.StructuredWarnings.ByCategory(WarnFieldNotInVersion) {
				if w.Path == "webhooks" && w.Context["example"] != nil {
					got = append(got, w.Message)
				}
			}
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestJoinKeepingWebhooksReportsNoReferenceIntoThem(t *testing.T) {
	first := `openapi: 3.1.0
info:
  title: A
  version: "1"
paths: {}
`
	later := `openapi: 3.1.0
info:
  title: B
  version: "1"
paths:
  /mirror:
    $ref: '#/webhooks/hook'
webhooks:
  hook:
    post:
      responses:
        "200":
          description: ok
`
	result, err := JoinWithOptions(WithParsed(parseDocs(t, first, later)...))
	require.NoError(t, err)
	assert.Empty(t, result.StructuredWarnings.ByCategory(WarnFieldNotInVersion))
	assert.Contains(t, result.Document.(*parser.OAS3Document).Webhooks, "hook")
}

// components.pathItems and components.mediaTypes are carried into a joined
// document of a version that does not define them, and each is reported.
func TestJoinReportsTheComponentsItCarriesBeyondItsVersion(t *testing.T) {
	later := `openapi: 3.2.0
info:
  title: B
  version: "1"
paths:
  /b:
    $ref: '#/components/pathItems/Beta'
components:
  pathItems:
    Beta:
      get:
        responses:
          "200":
            description: ok
    Alpha:
      get:
        responses:
          "200":
            description: ok
  mediaTypes:
    Json:
      schema:
        type: object
`
	tests := []struct {
		name  string
		first string
		want  []string
	}{
		{
			name:  "into a 3.0 result",
			first: oas30WithOnePath,
			want: []string{
				"components.pathItems 'Alpha', 'Beta' of doc1.yaml are kept, since a $ref to one would otherwise name " +
					"nothing, though the joined document declares OpenAPI 3.0.3, which has no components.pathItems " +
					"(introduced in OpenAPI 3.1.0)",
				"components.mediaTypes 'Json' of doc1.yaml is kept, since a $ref to one would otherwise name nothing, " +
					"though the joined document declares OpenAPI 3.0.3, which has no components.mediaTypes (introduced " +
					"in OpenAPI 3.2.0)",
			},
		},
		{
			name: "into a 3.1 result",
			first: `openapi: 3.1.0
info:
  title: A
  version: "1"
paths: {}
`,
			want: []string{
				"components.mediaTypes 'Json' of doc1.yaml is kept, since a $ref to one would otherwise name nothing, " +
					"though the joined document declares OpenAPI 3.1.0, which has no components.mediaTypes (introduced " +
					"in OpenAPI 3.2.0)",
			},
		},
		{
			name: "into a 3.2 result",
			first: `openapi: 3.2.0
info:
  title: A
  version: "1"
paths: {}
`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := JoinWithOptions(WithParsed(parseDocs(t, tt.first, later)...))
			require.NoError(t, err)
			got := result.StructuredWarnings.ByCategory(WarnFieldBeyondVersion).Strings()
			if len(tt.want) == 0 {
				assert.Empty(t, got)
			} else {
				assert.Equal(t, tt.want, got)
			}
			components := result.Document.(*parser.OAS3Document).Components
			require.NotNil(t, components)
			assert.Len(t, components.PathItems, 2)
			assert.Len(t, components.MediaTypes, 1)
		})
	}
}

// The first document's own entries are carried and reported the same way.
func TestJoinReportsTheFirstDocumentsComponentsBeyondItsVersion(t *testing.T) {
	first := `openapi: 3.0.3
info:
  title: A
  version: "1"
paths: {}
components:
  pathItems:
    Own:
      get:
        responses:
          "200":
            description: ok
`
	result, err := JoinWithOptions(WithParsed(parseDocs(t, first, oas30WithOnePath)...))
	require.NoError(t, err)
	assert.Equal(t, []string{"components.pathItems 'Own' of doc0.yaml is kept, since a $ref to one would otherwise name " +
		"nothing, though the joined document declares OpenAPI 3.0.3, which has no components.pathItems (introduced in " +
		"OpenAPI 3.1.0)"}, result.StructuredWarnings.ByCategory(WarnFieldBeyondVersion).Strings())
}

// The warning that a later document's schemas are read against another
// dialect is placed in the document as written, also when the join folds
// that document's server path into its path keys.
func TestDialectAppliedWarningIsPlacedInAFoldedDocument(t *testing.T) {
	first := `openapi: 3.1.0
info:
  title: A
  version: "1"
jsonSchemaDialect: https://example.com/a
servers:
  - url: https://api.example.com/v1
paths:
  /x:
    get:
      responses:
        "200":
          description: ok
`
	second := `openapi: 3.1.0
info:
  title: B
  version: "1"
servers:
  - url: https://api.example.com/v2
paths:
  /x:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema:
                type: object
`
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(second)), parser.WithSourceMap(true))
	require.NoError(t, err)
	result, err := JoinWithOptions(WithParsed(parseDocs(t, first, second)...),
		WithSourceMaps(map[string]*parser.SourceMap{"doc1.yaml": parsed.SourceMap}))
	require.NoError(t, err)
	require.Contains(t, result.Document.(*parser.OAS3Document).Paths, "/v2/x")
	changed := result.StructuredWarnings.ByCategory(WarnDialectChanged)
	require.Len(t, changed, 1)
	assert.Equal(t, []int{16, 17}, []int{changed[0].Line, changed[0].Column})
}
