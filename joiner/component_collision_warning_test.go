package joiner

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

const everyComponentOAS3 = `openapi: 3.2.0
info: {title: t, version: "1"}
paths: {}
components:
  parameters:
    N: {name: limit, in: query, schema: {type: integer}}
  responses:
    N: {description: ok}
  requestBodies:
    N: {content: {text/plain: {schema: {type: string}}}}
  headers:
    N: {schema: {type: string}}
  examples:
    N: {value: 1}
  links:
    N: {operationId: a}
  callbacks:
    N: {'{$request.query.url}': {post: {responses: {'200': {description: ok}}}}}
    Alias: {$ref: '#/components/callbacks/N'}
  pathItems:
    N: {get: {responses: {'200': {description: ok}}}}
  mediaTypes:
    N: {schema: {type: string}}
  securitySchemes:
    N: {type: apiKey, name: k, in: header}
`

const everyComponentOAS2 = `swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
parameters:
  N: {name: limit, in: query, type: integer}
responses:
  N: {description: ok}
securityDefinitions:
  N: {type: apiKey, name: k, in: header}
`

// Each collision a join counts in a map of components is named by one warning.
func TestComponentCollisionsAreReported(t *testing.T) {
	sections := map[string][]string{
		everyComponentOAS3: {
			"components.callbacks.Alias", "components.callbacks.N", "components.examples.N", "components.headers.N",
			"components.links.N", "components.mediaTypes.N", "components.parameters.N", "components.pathItems.N",
			"components.requestBodies.N", "components.responses.N", "components.securitySchemes.N",
		},
		everyComponentOAS2: {"parameters.N", "responses.N", "securityDefinitions.N"},
	}
	handler := func(resolution CollisionResolution) CollisionHandler {
		return func(CollisionContext) (CollisionResolution, error) { return resolution, nil }
	}

	tests := []struct {
		name       string
		strategy   CollisionStrategy
		handler    CollisionHandler
		resolution string
		category   WarningCategory
	}{
		{"accept left", StrategyAcceptLeft, nil, "kept existing value", WarnComponentCollision},
		{"accept right", StrategyAcceptRight, nil, "overwritten", WarnComponentCollision},
		{"handler keeps the left", StrategyAcceptRight, handler(AcceptLeft()), "kept existing value", WarnComponentCollision},
		{"handler takes the right", StrategyAcceptLeft, handler(AcceptRight()), "overwritten", WarnComponentCollision},
		{"handler leaves it to the strategy", StrategyAcceptRight, handler(ContinueWithStrategy()), "overwritten", WarnComponentCollision},
		{"handler deduplicates", StrategyAcceptLeft, handler(Deduplicate()), "", WarnSchemaDeduplicated},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for spec, want := range sections {
				docs := make([]parser.ParseResult, 2)
				for i, path := range []string{"a.yaml", "b.yaml"} {
					parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
					require.NoError(t, err)
					require.Empty(t, parsed.Errors)
					parsed.SourcePath = path
					docs[i] = *parsed
				}
				opts := []Option{WithParsed(docs...), WithDefaultStrategy(tt.strategy), WithComponentStrategy(tt.strategy)}
				if tt.handler != nil {
					opts = append(opts, WithCollisionHandler(tt.handler))
				}
				result, err := JoinWithOptions(opts...)
				require.NoError(t, err)

				reported := result.StructuredWarnings.ByCategory(tt.category)
				assert.Len(t, result.StructuredWarnings, len(want))
				assert.Equal(t, len(want), result.CollisionCount)
				require.Len(t, reported, len(want))
				if tt.category != WarnComponentCollision {
					continue
				}
				var paths []string
				for _, w := range reported {
					paths = append(paths, w.Path)
					assert.Equal(t, tt.resolution, w.Context["resolution"])
					assert.Contains(t, w.Message, tt.resolution+": a.yaml -> b.yaml")
					assert.Equal(t, "b.yaml", w.SourceFile)
				}
				assert.ElementsMatch(t, want, paths)
			}
		})
	}
}

// The left side a warning names is the document the kept value came from, and
// the location is that of the later one.
func TestComponentCollisionWarningNamesTheContributingDocument(t *testing.T) {
	spec := func(description string) string {
		return "openapi: 3.0.3\ninfo: {title: t, version: \"1\"}\npaths: {}\ncomponents:\n  responses:\n    Ok: {description: " + description + "}\n"
	}
	docs := make([]parser.ParseResult, 3)
	sourceMaps := map[string]*parser.SourceMap{}
	for i, path := range []string{"a.yaml", "b.yaml", "c.yaml"} {
		parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec(path))), parser.WithSourceMap(true))
		require.NoError(t, err)
		parsed.SourcePath = path
		docs[i], sourceMaps[path] = *parsed, parsed.SourceMap
	}
	result, err := JoinWithOptions(WithParsed(docs...), WithComponentStrategy(StrategyAcceptRight), WithSourceMaps(sourceMaps))
	require.NoError(t, err)

	warnings := result.StructuredWarnings.ByCategory(WarnComponentCollision)
	require.Len(t, warnings, 2)
	assert.Equal(t, "components.responses 'Ok' overwritten: a.yaml -> b.yaml", warnings[0].Message)
	assert.Equal(t, "components.responses 'Ok' overwritten: b.yaml -> c.yaml", warnings[1].Message)
	assert.Equal(t, "c.yaml:6:9", warnings[1].Location())
}
