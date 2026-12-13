package parser

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// dottedKeysDoc holds a key of every shape the map spells in bracket notation and
// the dot-joined spelling the validator, fixer, converter and generator report.
// The line of each node is asserted below, so a line added here moves them. A
// block mapping's value starts on the line after its key.
const dottedKeysDoc = `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /v1.0/users:
    get:
      security: [{missingA: []}, {missingB: []}]
      responses:
        "200":
          description: ok
  /plain:
    get:
      responses:
        "200":
          description: ok
          content:
            application/vnd.api+json:
              schema: {type: string}
components:
  schemas:
    Dotted.Name: {type: integer}
    Deep.Name.Here: {type: integer}
    Brackets[0]: {type: integer}
    "it's": {type: integer}
    "with space": {type: integer}
    Plain: {type: integer}
    a.b: {type: string}
    a:
      b: {type: object}
`

func dottedKeysMap(t *testing.T) *SourceMap {
	t.Helper()
	result, err := ParseWithOptions(WithBytes([]byte(dottedKeysDoc)), WithSourceMap(true))
	require.NoError(t, err)
	return result.SourceMap
}

func TestSourceMap_GetPath(t *testing.T) {
	sm := dottedKeysMap(t)

	tests := []struct {
		name string
		path string
		line int
	}{
		{"plain key", "paths./plain.get", 12},
		{"response code", "paths./plain.get.responses.200", 14},
		{"a field under a response code", "paths./plain.get.responses.200.description", 14},
		{"path that holds a dot", "paths./v1.0/users", 5},
		{"operation under a path that holds a dot", "paths./v1.0/users.get", 6},
		{"response code under a path that holds a dot", "paths./v1.0/users.get.responses.200.description", 9},
		{"media type that holds a dot and a plus", "paths./plain.get.responses.200.content.application/vnd.api+json.schema", 17},
		{"sequence element", "paths./v1.0/users.get.security[1]", 6},
		{"key inside a sequence element", "paths./v1.0/users.get.security[0].missingA", 6},
		{"component that holds a dot", "components.schemas.Dotted.Name", 20},
		{"component that holds several dots", "components.schemas.Deep.Name.Here", 21},
		{"component that holds brackets", "components.schemas.Brackets[0]", 22},
		{"component that holds a quote", "components.schemas.it's", 23},
		{"component that holds a space", "components.schemas.with space", 24},
		{"field inside a component that holds a dot", "components.schemas.Dotted.Name.type", 20},
		{"plain component", "components.schemas.Plain", 25},
		{"prefix with the dollar and a dot", "$.paths./v1.0/users.get", 6},
		{"the root", "$", 1},
		{"already in bracket notation", "$.paths['/v1.0/users'].get", 6},
		{"a path the document does not hold", "paths./nope.get", 0},
		{"a prefix of a real key is not that key", "components.schemas.Dotted", 0},
		{"a key that is only part of a longer one", "components.schemas.Deep.Name", 0},
		{"empty", "", 0},
		{"text glued to an index is no index", "paths./v1.0/users.get.security[0]x", 0},
		{"an empty index", "paths./v1.0/users.get.security[]", 0},
		{"an index past the end", "paths./v1.0/users.get.security[2]", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.line, sm.GetPath(tt.path).Line)
		})
	}
}

// A key spelled "a.b" and a key "b" under "a" give one dot-joined path. The
// spelling the map holds verbatim wins, and the document is the only thing that
// could say otherwise.
func TestSourceMap_GetPath_Ambiguous(t *testing.T) {
	sm := dottedKeysMap(t)

	for range 20 {
		assert.Equal(t, 28, sm.GetPath("components.schemas.a.b").Line, "the nested b is the exact spelling")
	}

	onlyDotted, err := ParseWithOptions(WithBytes([]byte(`openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    a.b: {type: string}
    a: {type: object}
`)), WithSourceMap(true))
	require.NoError(t, err)
	assert.Equal(t, 6, onlyDotted.SourceMap.GetPath("components.schemas.a.b").Line,
		"with no nested b the dotted key is the only reading")
}

// A path built by SourceMapChildPath names the one key it was built from, where
// the dot-joined spelling of the same key reads as the nested one.
func TestSourceMapChildPath_NamesTheDottedKey(t *testing.T) {
	sm := dottedKeysMap(t)
	schemas := SourceMapChildPath(SourceMapChildPath("$", "components"), "schemas")
	assert.Equal(t, 26, sm.GetPath(SourceMapChildPath(schemas, "a.b")).Line)
	assert.Equal(t, 28, sm.GetPath(SourceMapChildPath(SourceMapChildPath(schemas, "a"), "b")).Line)
}

// A path that leads nowhere through the shorter key must go back and try a longer one.
func TestSourceMap_GetPath_Backtracks(t *testing.T) {
	result, err := ParseWithOptions(WithBytes([]byte(`openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    a:
      x: {type: object}
    a.b:
      c: {type: string}
`)), WithSourceMap(true))
	require.NoError(t, err)

	assert.Equal(t, 9, result.SourceMap.GetPath("components.schemas.a.b.c").Line,
		"a is a real key but holds no b.c, so the reading goes back to a.b")
	assert.False(t, result.SourceMap.GetPath("components.schemas.a.b.c.nope").IsKnown())
}

// When two readings both reach a node, the one with the shorter key wins, which
// is the same choice the exact spelling makes.
func TestSourceMap_GetPath_ShorterKeyFirst(t *testing.T) {
	result, err := ParseWithOptions(WithBytes([]byte(`openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    a.b:
      c: {type: string}
    a:
      b.c: {type: object}
`)), WithSourceMap(true))
	require.NoError(t, err)

	for range 20 {
		assert.Equal(t, 9, result.SourceMap.GetPath("components.schemas.a.b.c").Line)
	}
}

func TestSourceMap_GetPath_NilAndEmpty(t *testing.T) {
	var sm *SourceMap
	assert.False(t, sm.GetPath("paths./x").IsKnown())
	assert.False(t, NewSourceMap().GetPath("paths./x").IsKnown())
}

// GetPath and Get agree on every path the map holds, so a caller that already
// has the exact spelling loses nothing by asking GetPath.
func TestSourceMap_GetPath_AgreesWithGet(t *testing.T) {
	sm := dottedKeysMap(t)
	for _, p := range sm.Paths() {
		assert.Equal(t, sm.Get(p), sm.GetPath(p), p)
	}
}

func TestIndexGroupsEnd(t *testing.T) {
	tests := []struct {
		s     string
		start int
		end   int
	}{
		{"a[0]", 1, 4},
		{"a[0][12]", 1, 8},
		{"a[0][12].b", 1, 8},
		{"a[0]x", 1, 4},
		{"a[]", 1, 1},
		{"a[x]", 1, 1},
		{"a[1", 1, 1},
		{"a[1[2]", 1, 1},
		{"a[0][", 1, 4},
		{"a", 1, 1},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.end, indexGroupsEnd(tt.s, tt.start), tt.s)
	}
}

// A trailing dot names a key that is the empty string, not the container before it.
func TestSourceMap_GetPath_EmptyKey(t *testing.T) {
	result, err := ParseWithOptions(WithBytes([]byte(`openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Pet:
      properties:
        "":
          type: string
`)), WithSourceMap(true))
	require.NoError(t, err)

	assert.Equal(t, 9, result.SourceMap.GetPath("components.schemas.Pet.properties.").Line)
	assert.Equal(t, 8, result.SourceMap.GetPath("components.schemas.Pet.properties").Line)
	assert.False(t, result.SourceMap.GetPath("components.schemas.Pet.").IsKnown())

	inSequence, err := ParseWithOptions(WithBytes([]byte(`openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
x-list:
  - "":
      deep: 1
`)), WithSourceMap(true))
	require.NoError(t, err)
	assert.Equal(t, 6, inSequence.SourceMap.GetPath("x-list[0].").Line)
	assert.Equal(t, 5, inSequence.SourceMap.GetPath("x-list[0]").Line)
}
