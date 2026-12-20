package joiner

import (
	"errors"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// A document with no source path is named by its position in warnings only.
// Renaming, the namespace prefix, the collision handler and the collision
// report read the source path the caller gave, and the caller's documents are
// left as they were.
func TestDocumentWithNoSourcePathIsNamedInWarningsOnly(t *testing.T) {
	spec := func(title string) string {
		return `openapi: 3.0.3
info:
  title: ` + title + `
  version: "1"
paths: {}
components:
  schemas:
    Pet:
      type: ` + title + `
`
	}
	docs := parseDocs(t, spec("object"), spec("string"))
	for i := range docs {
		docs[i].SourcePath = ""
	}

	t.Run("rename and report", func(t *testing.T) {
		var seen []CollisionContext
		result, err := JoinWithOptions(
			WithParsed(docs...),
			WithSchemaStrategy(StrategyRenameRight),
			WithCollisionReport(true),
			WithCollisionHandlerFor(func(c CollisionContext) (CollisionResolution, error) {
				seen = append(seen, c)
				return CollisionResolution{Action: ResolutionContinue}, nil
			}, CollisionTypeSchema),
		)
		require.NoError(t, err)

		schemas := result.Document.(*parser.OAS3Document).Components.Schemas
		require.Len(t, schemas, 2)
		require.Contains(t, schemas, "Pet")
		newName := ""
		for _, name := range keysOf(schemas) {
			if name != "Pet" {
				newName = name
			}
		}
		require.Len(t, seen, 1)
		assert.Equal(t, []string{"", ""}, []string{seen[0].LeftSource, seen[0].RightSource})
		require.Len(t, result.CollisionDetails.Events, 1)
		event := result.CollisionDetails.Events[0]
		assert.Equal(t, []string{"", ""}, []string{event.LeftSource, event.RightSource})

		renamed := result.StructuredWarnings.ByCategory(WarnSchemaRenamed)
		require.Len(t, renamed, 1)
		assert.Equal(t, "schema 'Pet' from document 1 renamed to '"+newName+"'", renamed[0].Message)
		assert.Equal(t, []string{"", ""}, []string{docs[0].SourcePath, docs[1].SourcePath})
	})

	t.Run("namespace prefix", func(t *testing.T) {
		result, err := JoinWithOptions(
			WithParsed(docs...),
			WithSchemaStrategy(StrategyRenameRight),
			WithNamespacePrefix("", "Ns"),
		)
		require.NoError(t, err)
		schemas := result.Document.(*parser.OAS3Document).Components.Schemas
		assert.ElementsMatch(t, []string{"Pet", "Ns_Pet"}, keysOf(schemas))
	})
}

func keysOf[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}

// unnamed returns specs parsed, each with no source path.
func unnamed(t *testing.T, specs ...string) []parser.ParseResult {
	t.Helper()
	docs := parseDocs(t, specs...)
	for i := range docs {
		docs[i].SourcePath = ""
	}
	return docs
}

// Warnings name documents with no source path by position on both sides of a
// collision: a path, a deferred rename or deduplication, and a collision
// handler's error.
func TestCollisionWarningsNameUnnamedDocuments(t *testing.T) {
	spec := func(title, pet string) string {
		return `openapi: 3.0.3
info:
  title: ` + title + `
  version: "1"
paths:
  /pets:
    get:
      responses:
        "200":
          description: ` + title + `
components:
  schemas:
    Pet:
      type: ` + pet + `
`
	}
	messages := func(result *JoinResult, category WarningCategory) []string {
		warnings := result.StructuredWarnings.ByCategory(category)
		got := make([]string, 0, len(warnings))
		for _, w := range warnings {
			got = append(got, w.Message+" ["+w.SourceFile+"]")
		}
		return got
	}

	result, err := JoinWithOptions(
		WithParsed(unnamed(t, spec("A", "object"), spec("B", "string"))...),
		WithPathStrategy(StrategyAcceptRight),
		WithSchemaStrategy(StrategyDeduplicateOrRename),
	)
	require.NoError(t, err)
	assert.Equal(t, []string{"path '/pets' overwritten: document 0 -> document 1 [document 1]"},
		messages(result, WarnPathCollision))
	assert.Equal(t, []string{"schema 'Pet' from document 1 renamed to 'Pet_' [document 1]"},
		messages(result, WarnSchemaRenamed))

	result, err = JoinWithOptions(
		WithParsed(unnamed(t, spec("A", "object"), spec("B", "object"))...),
		WithPathStrategy(StrategyAcceptLeft),
		WithSchemaStrategy(StrategyDeduplicateOrRename),
	)
	require.NoError(t, err)
	assert.Equal(t, []string{"schema 'Pet' deduplicated (structurally equivalent): document 1 [document 1]"},
		messages(result, WarnSchemaDeduplicated))

}

// A collision handler's error is reported against the document whose entry
// collided, named by position when it was given no source path, for every
// kind of entry a handler is asked about.
func TestHandlerErrorNamesUnnamedDocuments(t *testing.T) {
	oas3 := func(title, pet string) string {
		return `openapi: 3.1.0
info:
  title: ` + title + `
  version: "1"
paths:
  /pets:
    get:
      responses:
        "200":
          description: ` + title + `
webhooks:
  hook:
    post:
      responses:
        "200":
          description: ` + title + `
components:
  schemas:
    Pet:
      type: ` + pet + `
  responses:
    Gone:
      description: ` + title + `
`
	}
	oas2 := func(title, pet string) string {
		return `swagger: "2.0"
info:
  title: ` + title + `
  version: "1"
paths: {}
definitions:
  Pet:
    type: ` + pet + `
`
	}
	failing := func(CollisionContext) (CollisionResolution, error) { return CollisionResolution{}, errors.New("no") }
	tests := []struct {
		name string
		docs []parser.ParseResult
		want []string
	}{
		{
			name: "OAS 3",
			docs: unnamed(t, oas3("A", "object"), oas3("B", "string")),
			want: []string{"$.components.responses.Gone", "$.components.schemas.Pet", "$.paths['/pets']", "$.webhooks.hook"},
		},
		{name: "OAS 2.0", docs: unnamed(t, oas2("A", "object"), oas2("B", "string")), want: []string{"$.definitions.Pet"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := JoinWithOptions(WithParsed(tt.docs...),
				WithPathStrategy(StrategyAcceptLeft), WithComponentStrategy(StrategyAcceptLeft),
				WithCollisionHandler(failing))
			require.NoError(t, err)
			var got []string
			for _, w := range result.StructuredWarnings.ByCategory(WarnHandlerError) {
				assert.Equal(t, "document 1", w.SourceFile, w.Path)
				got = append(got, w.Path)
			}
			slices.Sort(got)
			assert.Equal(t, tt.want, got)
		})
	}
}
