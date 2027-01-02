package joiner

import (
	"errors"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A YAML path collision is reported on the line of the path key, not on the
// line below it where the path item's value begins (issue #783).
func TestYAMLPathCollisionReportsTheKeyLine(t *testing.T) {
	sources, maps := pathCollisionSources(t)
	_, err := JoinWithOptions(WithParsed(sources...), WithSourceMaps(maps))
	var collision *CollisionError
	require.ErrorAs(t, err, &collision)
	assert.Equal(t, 6, collision.FirstLine)
	assert.Equal(t, 6, collision.SecondLine)
}

// So is one a strategy or a handler settles.
func TestSettledYAMLPathCollisionReportsTheKeyLine(t *testing.T) {
	sources, maps := pathCollisionSources(t)
	for _, strategy := range []CollisionStrategy{StrategyAcceptLeft, StrategyAcceptRight} {
		result, err := JoinWithOptions(WithParsed(sources...), WithSourceMaps(maps), WithPathStrategy(strategy))
		require.NoError(t, err)
		warnings := result.StructuredWarnings.ByCategory(WarnPathCollision)
		require.Len(t, warnings, 1, strategy)
		assert.Equal(t, 6, warnings[0].Line, strategy)
		assert.Equal(t, 3, warnings[0].Column, strategy)
	}

	var seen CollisionContext
	result, err := JoinWithOptions(WithParsed(sources...), WithSourceMaps(maps), WithPathStrategy(StrategyAcceptLeft),
		WithCollisionHandler(func(collision CollisionContext) (CollisionResolution, error) {
			seen = collision
			return CollisionResolution{}, errors.New("no answer")
		}))
	require.NoError(t, err)
	want := &SourceLocation{Line: 6, Column: 3}
	assert.Equal(t, want, seen.LeftLocation)
	assert.Equal(t, want, seen.RightLocation)
	warnings := result.StructuredWarnings.ByCategory(WarnHandlerError)
	require.Len(t, warnings, 1)
	assert.Equal(t, 6, warnings[0].Line)
}

// pathCollisionSources returns two documents that both define /pets, with their
// source maps.
func pathCollisionSources(t *testing.T) ([]parser.ParseResult, map[string]*parser.SourceMap) {
	t.Helper()
	spec := `openapi: 3.0.3
info:
  title: A
  version: "1"
paths:
  /pets:
    get:
      responses:
        "200":
          description: ok
`
	parse := func(name string) parser.ParseResult {
		res, err := parser.ParseWithOptions(
			parser.WithBytes([]byte(spec)),
			parser.WithSourceMap(true),
		)
		require.NoError(t, err)
		res.SourcePath = name
		return *res
	}
	first, second := parse("a.yaml"), parse("b.yaml")
	return []parser.ParseResult{first, second}, map[string]*parser.SourceMap{"a.yaml": first.SourceMap, "b.yaml": second.SourceMap}
}
