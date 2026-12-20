package joiner

import (
	"testing"

	"github.com/erraggy/oastools/internal/severity"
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

// The references counted are the ones the joined document holds of the
// document: a path item or component the collision strategy discards takes
// its references with it.
func TestWebhookReferencesAreCountedInWhatTheJoinKeeps(t *testing.T) {
	first := `openapi: 3.0.3
info:
  title: A
  version: "1"
paths:
  /shared:
    get:
      responses:
        "200":
          description: ok
components:
  callbacks:
    cb:
      '{$url}':
        post:
          responses:
            "200":
              description: ok
`
	later := `openapi: 3.1.0
info:
  title: B
  version: "1"
paths:
  /shared:
    get:
      callbacks:
        c1:
          '{$url}':
            $ref: '#/webhooks/wa'
      responses:
        "200":
          description: ok
webhooks:
  wa:
    post:
      responses:
        "200":
          description: ok
components:
  callbacks:
    cb:
      '{$url}':
        $ref: '#/webhooks/wa'
`
	withheld := "webhooks 'wa' of doc1.yaml is not kept: the joined document declares OpenAPI 3.0.3, which has no " +
		"webhooks (introduced in OpenAPI 3.1.0)"
	tests := []struct {
		name              string
		paths, components CollisionStrategy
		wantRefs          []string
		wantCount         int
		wantExample       string
	}{
		{name: "both discarded", paths: StrategyAcceptLeft, components: StrategyAcceptLeft},
		{
			name: "both kept", paths: StrategyAcceptRight, components: StrategyAcceptRight,
			wantRefs: []string{"2 references in doc1.yaml (the first is '#/webhooks/wa') name nothing in the joined " +
				"document: it declares OpenAPI 3.0.3, which has no webhooks (introduced in OpenAPI 3.1.0), so the " +
				"webhooks of doc1.yaml are not kept"},
			wantCount: 2, wantExample: "#/webhooks/wa",
		},
		{
			name: "the component kept", paths: StrategyAcceptLeft, components: StrategyAcceptRight,
			wantRefs: []string{"reference '#/webhooks/wa' in doc1.yaml names nothing in the joined document: it " +
				"declares OpenAPI 3.0.3, which has no webhooks (introduced in OpenAPI 3.1.0), so the webhooks of " +
				"doc1.yaml are not kept"},
			wantCount: 1, wantExample: "#/webhooks/wa",
		},
		{
			name: "the path kept", paths: StrategyAcceptRight, components: StrategyAcceptLeft,
			wantRefs: []string{"reference '#/webhooks/wa' in doc1.yaml names nothing in the joined document: it " +
				"declares OpenAPI 3.0.3, which has no webhooks (introduced in OpenAPI 3.1.0), so the webhooks of " +
				"doc1.yaml are not kept"},
			wantCount: 1, wantExample: "#/webhooks/wa",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := JoinWithOptions(WithParsed(parseDocs(t, first, later)...),
				WithPathStrategy(tt.paths), WithComponentStrategy(tt.components))
			require.NoError(t, err)
			var refs, others []*JoinWarning
			for _, w := range result.StructuredWarnings.ByCategory(WarnFieldNotInVersion) {
				if w.Context["example"] != nil {
					refs = append(refs, w)
				} else {
					others = append(others, w)
				}
			}
			require.Len(t, others, 1)
			assert.Equal(t, withheld, others[0].Message)
			got := make([]string, 0, len(refs))
			for _, w := range refs {
				got = append(got, w.Message)
			}
			if len(tt.wantRefs) == 0 {
				assert.Empty(t, got)
				return
			}
			assert.Equal(t, tt.wantRefs, got)
			assert.Equal(t, &JoinWarning{
				Category:   WarnFieldNotInVersion,
				Path:       "webhooks",
				Message:    tt.wantRefs[0],
				SourceFile: "doc1.yaml",
				Severity:   severity.SeverityWarning,
				Context: map[string]any{
					"example":          tt.wantExample,
					"count":            tt.wantCount,
					"declared_version": "3.0.3",
					"introduced_in":    "3.1.0",
				},
			}, refs[0])
		})
	}
}

// Of three documents holding one path and one component under the same
// names, the references are counted for the document whose entries the joined
// document holds: the last under accept-right, so the second gets no warning,
// and the first under accept-left, so neither later document gets one.
func TestWebhookReferencesFollowTheEntryTheJoinKeeps(t *testing.T) {
	first := `openapi: 3.0.3
info:
  title: A
  version: "1"
paths:
  /shared:
    get:
      responses:
        "200":
          description: ok
components:
  callbacks:
    cb:
      '{$url}':
        post:
          responses:
            "200":
              description: ok
`
	later := func(title string) string {
		return `openapi: 3.1.0
info:
  title: ` + title + `
  version: "1"
paths:
  /shared:
    $ref: '#/webhooks/w` + title + `'
webhooks:
  w` + title + `:
    post:
      responses:
        "200":
          description: ok
components:
  callbacks:
    cb:
      '{$url}':
        $ref: '#/webhooks/w` + title + `'
`
	}
	for _, tt := range []struct {
		name     string
		strategy CollisionStrategy
		want     []string
	}{
		{name: "accept-right", strategy: StrategyAcceptRight, want: []string{"2 references in doc2.yaml (the first is " +
			"'#/webhooks/wC') name nothing in the joined document: it declares OpenAPI 3.0.3, which has no webhooks " +
			"(introduced in OpenAPI 3.1.0), so the webhooks of doc2.yaml are not kept"}},
		{name: "accept-left", strategy: StrategyAcceptLeft},
	} {
		t.Run(tt.name, func(t *testing.T) {
			result, err := JoinWithOptions(WithParsed(parseDocs(t, first, later("B"), later("C"))...),
				WithPathStrategy(tt.strategy), WithComponentStrategy(tt.strategy))
			require.NoError(t, err)
			var got []string
			for _, w := range result.StructuredWarnings.ByCategory(WarnFieldNotInVersion) {
				if w.Context["example"] != nil {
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
    Epsilon: {}
    Beta:
      get:
        responses:
          "200":
            description: ok
    Delta: {}
    Alpha: {}
    Gamma: {}
  mediaTypes:
    Json:
      schema:
        type: object
`
	pathItems := "the joined document keeps components.pathItems 'Alpha', 'Beta', 'Delta', 'Epsilon', 'Gamma', so " +
		"that a $ref to one still names it, though it declares OpenAPI 3.0.3, which has no components.pathItems " +
		"(introduced in OpenAPI 3.1.0)"
	mediaTypes := func(declared string) string {
		return "the joined document keeps components.mediaTypes 'Json', so that a $ref to one still names it, though " +
			"it declares OpenAPI " + declared + ", which has no components.mediaTypes (introduced in OpenAPI 3.2.0)"
	}
	tests := []struct {
		name  string
		first string
		want  []string
	}{
		{name: "into a 3.0 result", first: oas30WithOnePath, want: []string{pathItems, mediaTypes("3.0.3")}},
		{
			name: "into a 3.1 result",
			first: `openapi: 3.1.0
info:
  title: A
  version: "1"
paths: {}
`,
			want: []string{mediaTypes("3.1.0")},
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
			assert.Len(t, components.PathItems, 5)
			assert.Len(t, components.MediaTypes, 1)
		})
	}
}

// The warning names what the joined document holds, so an entry two documents
// wrote is named once, whichever the collision strategy kept.
func TestCarriedComponentsAreNamedOnceUnderEveryStrategy(t *testing.T) {
	first := `openapi: 3.0.3
info:
  title: A
  version: "1"
paths: {}
components:
  pathItems:
    Shared:
      get:
        responses:
          "200":
            description: first
`
	later := `openapi: 3.1.0
info:
  title: B
  version: "1"
paths: {}
components:
  pathItems:
    Shared:
      post:
        responses:
          "200":
            description: later
    Own: {}
`
	for _, strategy := range []CollisionStrategy{StrategyAcceptLeft, StrategyAcceptRight} {
		t.Run(string(strategy), func(t *testing.T) {
			result, err := JoinWithOptions(WithParsed(parseDocs(t, first, later)...), WithComponentStrategy(strategy))
			require.NoError(t, err)
			assert.Equal(t, []string{"the joined document keeps components.pathItems 'Own', 'Shared', so that a $ref " +
				"to one still names it, though it declares OpenAPI 3.0.3, which has no components.pathItems (introduced " +
				"in OpenAPI 3.1.0)"}, result.StructuredWarnings.ByCategory(WarnFieldBeyondVersion).Strings())
		})
	}
}

// A schema under a path key the join folds a server path into is still a
// schema of the document that wrote it, and the warning is placed at that
// document's openapi field.
func TestDialectAppliedWarningIsGivenForAFoldedDocument(t *testing.T) {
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
	assert.Equal(t, []int{1, 10}, []int{changed[0].Line, changed[0].Column})
}
