package joiner

import (
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A YAML path collision is reported on the line of the path key, not on the
// line below it where the path item's value begins (issue #783).
func TestYAMLPathCollisionReportsTheKeyLine(t *testing.T) {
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
	_, err := JoinWithOptions(
		WithParsed(first, second),
		WithSourceMaps(map[string]*parser.SourceMap{"a.yaml": first.SourceMap, "b.yaml": second.SourceMap}),
	)
	var collision *CollisionError
	require.ErrorAs(t, err, &collision)
	assert.Equal(t, 6, collision.FirstLine)
	assert.Equal(t, 6, collision.SecondLine)
}
