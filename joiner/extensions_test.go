package joiner

import (
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/erraggy/oastools/internal/equalutil"
	"github.com/erraggy/oastools/internal/severity"
	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// parseNamed parses spec with locations recorded and names it name, so a
// warning can be traced to a line of the document it names.
func parseNamed(t *testing.T, name, spec string) parser.ParseResult {
	t.Helper()
	res, err := parser.ParseWithOptions(
		parser.WithBytes([]byte(spec)),
		parser.WithSourceMap(true),
	)
	require.NoError(t, err)
	require.Empty(t, res.Errors)
	res.SourcePath = name
	return *res
}

// sourceMapsOf returns the source maps of docs, keyed by their names.
func sourceMapsOf(docs ...parser.ParseResult) map[string]*parser.SourceMap {
	maps := make(map[string]*parser.SourceMap, len(docs))
	for _, doc := range docs {
		maps[doc.SourcePath] = doc.SourceMap
	}
	return maps
}

// joinWith joins docs under the default configuration with the extension
// strategy set to strategy.
func joinWith(strategy CollisionStrategy, docs ...parser.ParseResult) (*JoinResult, error) {
	config := DefaultConfig()
	config.ExtensionStrategy = strategy
	j := New(config)
	j.SourceMaps = sourceMapsOf(docs...)
	return j.JoinParsed(docs)
}

// extensionWarnings returns the messages of the extension collision warnings.
func extensionWarnings(result *JoinResult) []string {
	return result.StructuredWarnings.ByCategory(WarnExtensionCollision).Strings()
}

func TestJoinKeepsRootComponentsExtensionsAndSelf(t *testing.T) {
	first := parseNamed(t, "first.yaml", `openapi: 3.2.0
$self: https://api.example.com/openapi
info:
  title: First
  version: 1.0.0
x-tagGroups:
  - name: Pets
    tags: [pets]
paths:
  /pets:
    get:
      responses:
        '200':
          description: ok
components:
  x-internal: true
`)
	second := parseNamed(t, "second.yaml", `openapi: 3.2.0
info:
  title: Second
  version: 1.0.0
paths:
  /stores:
    get:
      responses:
        '200':
          description: ok
`)

	result, err := joinWith(StrategyAcceptLeft, first, second)
	require.NoError(t, err)
	joined, ok := result.Document.(*parser.OAS3Document)
	require.True(t, ok)

	assert.Equal(t, "https://api.example.com/openapi", joined.Self)
	assert.Equal(t, map[string]any{
		"x-tagGroups": []any{map[string]any{"name": "Pets", "tags": []any{"pets"}}},
	}, joined.Extra)
	require.NotNil(t, joined.Components)
	assert.Equal(t, map[string]any{"x-internal": true}, joined.Components.Extra)
	assert.Empty(t, extensionWarnings(result))
	assert.Empty(t, result.StructuredWarnings.ByCategory(WarnSelfDropped))
	assert.Zero(t, result.CollisionCount)
}

func TestJoinKeepsOAS2RootExtensions(t *testing.T) {
	first := parseNamed(t, "first.yaml", `swagger: '2.0'
info:
  title: First
  version: 1.0.0
x-logo:
  url: https://example.com/logo.png
paths:
  /pets:
    get:
      responses:
        '200':
          description: ok
`)
	second := parseNamed(t, "second.yaml", `swagger: '2.0'
info:
  title: Second
  version: 1.0.0
x-audience: public
paths:
  /stores:
    get:
      responses:
        '200':
          description: ok
`)

	result, err := joinWith(StrategyAcceptLeft, first, second)
	require.NoError(t, err)
	joined, ok := result.Document.(*parser.OAS2Document)
	require.True(t, ok)

	assert.Equal(t, map[string]any{
		"x-logo":     map[string]any{"url": "https://example.com/logo.png"},
		"x-audience": "public",
	}, joined.Extra)
	assert.Empty(t, extensionWarnings(result))
	assert.Zero(t, result.CollisionCount)
}

func TestJoinWithoutExtensionsLeavesExtraNil(t *testing.T) {
	t.Run("OAS 3", func(t *testing.T) {
		first := parseNamed(t, "first.yaml", `openapi: 3.1.0
info:
  title: First
  version: 1.0.0
paths: {}
components:
  schemas:
    Pet:
      type: object
`)
		second := parseNamed(t, "second.yaml", `openapi: 3.1.0
info:
  title: Second
  version: 1.0.0
paths: {}
`)
		result, err := joinWith(StrategyAcceptLeft, first, second)
		require.NoError(t, err)
		joined := result.Document.(*parser.OAS3Document)
		assert.Nil(t, joined.Extra)
		assert.Nil(t, joined.Components.Extra)
		assert.Empty(t, joined.Self)
	})
	t.Run("OAS 2", func(t *testing.T) {
		first := parseNamed(t, "first.yaml", `swagger: '2.0'
info:
  title: First
  version: 1.0.0
paths: {}
`)
		second := parseNamed(t, "second.yaml", `swagger: '2.0'
info:
  title: Second
  version: 1.0.0
paths: {}
`)
		result, err := joinWith(StrategyAcceptLeft, first, second)
		require.NoError(t, err)
		assert.Nil(t, result.Document.(*parser.OAS2Document).Extra)
	})
}

func TestJoinExtensionLaterDocumentAddsKeys(t *testing.T) {
	first := parseNamed(t, "first.yaml", `openapi: 3.1.0
info:
  title: First
  version: 1.0.0
x-a: 1
paths: {}
`)
	second := parseNamed(t, "second.yaml", `openapi: 3.1.0
info:
  title: Second
  version: 1.0.0
x-b: 2
paths: {}
components:
  x-c: 3
`)
	result, err := joinWith(StrategyFailOnCollision, first, second)
	require.NoError(t, err)
	joined := result.Document.(*parser.OAS3Document)
	assert.Equal(t, map[string]any{"x-a": 1, "x-b": 2}, joined.Extra)
	assert.Equal(t, map[string]any{"x-c": 3}, joined.Components.Extra)
	assert.Empty(t, extensionWarnings(result))
	assert.Zero(t, result.CollisionCount)
}

func TestJoinExtensionEqualValuesAreSilent(t *testing.T) {
	spec := func(title string) string {
		return `openapi: 3.1.0
info:
  title: ` + title + `
  version: 1.0.0
x-tagGroups:
  - name: Pets
    tags: [pets, cats]
paths: {}
components:
  x-internal:
    owner: platform
`
	}
	for _, strategy := range []CollisionStrategy{StrategyAcceptLeft, StrategyAcceptRight, StrategyFailOnCollision} {
		t.Run(string(strategy), func(t *testing.T) {
			first := parseNamed(t, "first.yaml", spec("First"))
			second := parseNamed(t, "second.yaml", spec("Second"))
			result, err := joinWith(strategy, first, second)
			require.NoError(t, err)
			joined := result.Document.(*parser.OAS3Document)
			assert.Equal(t, first.Document.(*parser.OAS3Document).Extra, joined.Extra)
			assert.Equal(t, map[string]any{"x-internal": map[string]any{"owner": "platform"}}, joined.Components.Extra)
			assert.Empty(t, extensionWarnings(result))
			assert.Zero(t, result.CollisionCount)
		})
	}
}

// The YAML document writes the integer 3 and the JSON one 3.0, so they decode
// to different Go types, and are still the same value.
func TestJoinExtensionEqualNumbersAcrossFormatsAreSilent(t *testing.T) {
	first := parseNamed(t, "first.yaml", `openapi: 3.1.0
info:
  title: First
  version: 1.0.0
x-rank: 3
paths: {}
`)
	second := parseNamed(t, "second.json", `{
  "openapi": "3.1.0",
  "info": {"title": "Second", "version": "1.0.0"},
  "x-rank": 3.0,
  "paths": {}
}`)
	require.IsType(t, 0, first.Document.(*parser.OAS3Document).Extra["x-rank"])
	require.IsType(t, 0.0, second.Document.(*parser.OAS3Document).Extra["x-rank"])
	result, err := joinWith(StrategyFailOnCollision, first, second)
	require.NoError(t, err)
	assert.Empty(t, extensionWarnings(result))
	assert.Zero(t, result.CollisionCount)
}

func TestJoinExtensionDifferingValues(t *testing.T) {
	first := `openapi: 3.1.0
info:
  title: First
  version: 1.0.0
x-audience: internal
paths: {}
components:
  x-owner: platform
`
	second := `openapi: 3.1.0
info:
  title: Second
  version: 1.0.0
x-audience: public
paths: {}
components:
  x-owner: payments
`
	tests := []struct {
		name          string
		strategy      CollisionStrategy
		wantRoot      string
		wantComponent string
		wantWarnings  []string
	}{
		{
			name:          "accept-left keeps the first value",
			strategy:      StrategyAcceptLeft,
			wantRoot:      "internal",
			wantComponent: "platform",
			wantWarnings: []string{
				"extension 'x-audience' on the document root kept existing value: first.yaml -> second.yaml",
				"extension 'x-owner' on components kept existing value: first.yaml -> second.yaml",
			},
		},
		{
			name:          "accept-right takes the later value",
			strategy:      StrategyAcceptRight,
			wantRoot:      "public",
			wantComponent: "payments",
			wantWarnings: []string{
				"extension 'x-audience' on the document root overwritten: first.yaml -> second.yaml",
				"extension 'x-owner' on components overwritten: first.yaml -> second.yaml",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := joinWith(tt.strategy, parseNamed(t, "first.yaml", first), parseNamed(t, "second.yaml", second))
			require.NoError(t, err)
			joined := result.Document.(*parser.OAS3Document)
			assert.Equal(t, map[string]any{"x-audience": tt.wantRoot}, joined.Extra)
			assert.Equal(t, map[string]any{"x-owner": tt.wantComponent}, joined.Components.Extra)
			assert.ElementsMatch(t, tt.wantWarnings, extensionWarnings(result))
			assert.Equal(t, 2, result.CollisionCount)
		})
	}

	t.Run("fail refuses the join", func(t *testing.T) {
		later := parseNamed(t, "second.yaml", `openapi: 3.1.0
info:
  title: Second
  version: 1.0.0
paths: {}
components:
  x-owner: payments
x-audience: public
`)
		_, err := joinWith(StrategyFailOnCollision, parseNamed(t, "first.yaml", first), later)
		require.Error(t, err)
		var collision *CollisionError
		require.ErrorAs(t, err, &collision)
		assert.Equal(t, 5, collision.FirstLine)
		assert.Equal(t, 13, collision.FirstColumn)
		assert.Equal(t, 8, collision.SecondLine)
		assert.Equal(t, "joiner: collision in document root: 'x-audience'\n"+
			"  First defined in:  first.yaml (line 5) at x-audience\n"+
			"  Also defined in:   second.yaml (line 8) at x-audience\n"+
			"  Strategy: fail (set --extension-strategy to 'accept-left' or 'accept-right' to resolve)",
			err.Error())
	})

	t.Run("fail refuses a components collision", func(t *testing.T) {
		firstOnly := parseNamed(t, "first.yaml", `openapi: 3.1.0
info:
  title: First
  version: 1.0.0
paths: {}
components:
  x-owner: platform
`)
		secondOnly := parseNamed(t, "second.yaml", `openapi: 3.1.0
info:
  title: Second
  version: 1.0.0
paths: {}
components:
  schemas: {}
  x-owner: payments
`)
		_, err := joinWith(StrategyFailOnCollision, firstOnly, secondOnly)
		require.Error(t, err)
		var collision *CollisionError
		require.ErrorAs(t, err, &collision)
		assert.Equal(t, "components object", collision.Section)
		assert.Equal(t, "x-owner", collision.Key)
		assert.Equal(t, "components.x-owner", collision.FirstPath)
		assert.Equal(t, "components.x-owner", collision.SecondPath)
		assert.Equal(t, 7, collision.FirstLine)
		assert.Equal(t, 8, collision.SecondLine)
		assert.Equal(t, "joiner: collision in components object: 'x-owner'\n"+
			"  First defined in:  first.yaml (line 7) at components.x-owner\n"+
			"  Also defined in:   second.yaml (line 8) at components.x-owner\n"+
			"  Strategy: fail (set --extension-strategy to 'accept-left' or 'accept-right' to resolve)",
			err.Error())
	})
}

func TestJoinExtensionWarningLocations(t *testing.T) {
	first := parseNamed(t, "first.yaml", `openapi: 3.2.0
$self: https://a.example.com/openapi
info:
  title: First
  version: 1.0.0
x-audience: internal
paths: {}
components:
  x-owner: platform
`)
	second := parseNamed(t, "second.yaml", `openapi: 3.2.0
info:
  title: Second
  version: 1.0.0
paths: {}
components:
  schemas: {}
  x-owner: payments
$self: https://b.example.com/openapi
x-audience: public
`)
	result, err := joinWith(StrategyAcceptLeft, first, second)
	require.NoError(t, err)

	byPath := map[string]*JoinWarning{}
	for _, w := range result.StructuredWarnings {
		byPath[w.Path] = w
	}
	require.Contains(t, byPath, "x-audience")
	assert.Equal(t, 10, byPath["x-audience"].Line)
	assert.Equal(t, 13, byPath["x-audience"].Column)
	assert.Equal(t, "second.yaml", byPath["x-audience"].SourceFile)
	require.Contains(t, byPath, "components.x-owner")
	assert.Equal(t, 8, byPath["components.x-owner"].Line)
	assert.Equal(t, 12, byPath["components.x-owner"].Column)
	assert.Equal(t, "second.yaml", byPath["components.x-owner"].SourceFile)
	require.Contains(t, byPath, "$self")
	assert.Equal(t, 9, byPath["$self"].Line)
	assert.Equal(t, 8, byPath["$self"].Column)
	assert.Equal(t, "second.yaml", byPath["$self"].SourceFile)
}

// A key that holds a dot is located as that one key, not as a key of the same
// spelling nested under its first part.
func TestJoinExtensionDottedKeyLocation(t *testing.T) {
	tests := []struct {
		name     string
		first    string
		second   string
		key      string
		path     string
		wantLine int
		// wantSecondLine is the line of the key in the second document.
		wantSecondLine int
	}{
		{
			name: "on the document root",
			first: `openapi: 3.1.0
info:
  title: First
  version: 1.0.0
x-team.owner: platform
x-team:
  owner: nested
paths: {}
`,
			second: `openapi: 3.1.0
info:
  title: Second
  version: 1.0.0
paths: {}
x-team:
  owner: nested
x-team.owner: payments
`,
			key:            "x-team.owner",
			path:           "x-team.owner",
			wantLine:       5,
			wantSecondLine: 8,
		},
		{
			name: "on components",
			first: `openapi: 3.1.0
info:
  title: First
  version: 1.0.0
paths: {}
components:
  x-team.owner: platform
  x-team:
    owner: nested
`,
			second: `openapi: 3.1.0
info:
  title: Second
  version: 1.0.0
paths: {}
components:
  x-team:
    owner: nested
  x-team.owner: payments
`,
			key:            "x-team.owner",
			path:           "components.x-team.owner",
			wantLine:       7,
			wantSecondLine: 9,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Run("fail", func(t *testing.T) {
				_, err := joinWith(StrategyFailOnCollision, parseNamed(t, "first.yaml", tt.first), parseNamed(t, "second.yaml", tt.second))
				var collision *CollisionError
				require.ErrorAs(t, err, &collision)
				assert.Equal(t, tt.key, collision.Key)
				assert.Equal(t, tt.path, collision.FirstPath)
				assert.Equal(t, tt.path, collision.SecondPath)
				assert.Equal(t, tt.wantLine, collision.FirstLine)
				assert.Equal(t, tt.wantSecondLine, collision.SecondLine)
			})
			t.Run("accept-left", func(t *testing.T) {
				result, err := joinWith(StrategyAcceptLeft, parseNamed(t, "first.yaml", tt.first), parseNamed(t, "second.yaml", tt.second))
				require.NoError(t, err)
				warnings := result.StructuredWarnings.ByCategory(WarnExtensionCollision)
				require.Len(t, warnings, 1)
				assert.Equal(t, tt.path, warnings[0].Path)
				assert.Equal(t, tt.wantSecondLine, warnings[0].Line)
			})
		})
	}
}

func TestJoinExtensionLeftOriginFollowsReplacement(t *testing.T) {
	doc := func(name, value string) parser.ParseResult {
		return parseNamed(t, name, `openapi: 3.1.0
info:
  title: `+name+`
  version: 1.0.0
x-k: `+value+`
paths: {}
components:
  x-k: `+value+`
`)
	}
	result, err := joinWith(StrategyAcceptRight, doc("a.yaml", "one"), doc("b.yaml", "two"), doc("c.yaml", "three"))
	require.NoError(t, err)
	assert.Equal(t, []string{
		"extension 'x-k' on the document root overwritten: a.yaml -> b.yaml",
		"extension 'x-k' on components overwritten: a.yaml -> b.yaml",
		"extension 'x-k' on the document root overwritten: b.yaml -> c.yaml",
		"extension 'x-k' on components overwritten: b.yaml -> c.yaml",
	}, extensionWarnings(result))
	joined := result.Document.(*parser.OAS3Document)
	assert.Equal(t, map[string]any{"x-k": "three"}, joined.Extra)
	assert.Equal(t, 4, result.CollisionCount)
}

// A document that adds a key the join lacks is its origin, including when no
// document before it wrote an extension on that object at all.
func TestJoinExtensionLeftOriginIsTheDocumentThatAddedTheKey(t *testing.T) {
	doc := func(name, extensions string) parser.ParseResult {
		return parseNamed(t, name, `openapi: 3.1.0
info:
  title: `+name+`
  version: 1.0.0
`+extensions+`paths: {}
`)
	}
	tests := []struct {
		name  string
		first string
	}{
		{name: "first document writes no extension", first: ``},
		{name: "first document writes another key", first: `x-other: 1
`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := joinWith(StrategyAcceptLeft,
				doc("a.yaml", tt.first),
				doc("b.yaml", `x-k: two
`),
				doc("c.yaml", `x-k: three
`))
			require.NoError(t, err)
			assert.Equal(t, []string{
				"extension 'x-k' on the document root kept existing value: b.yaml -> c.yaml",
			}, extensionWarnings(result))
		})
	}
}

func TestJoinExtensionRootAndComponentsAreSeparate(t *testing.T) {
	first := parseNamed(t, "first.yaml", `openapi: 3.1.0
info:
  title: First
  version: 1.0.0
x-k: root
paths: {}
`)
	second := parseNamed(t, "second.yaml", `openapi: 3.1.0
info:
  title: Second
  version: 1.0.0
paths: {}
components:
  x-k: components
`)
	result, err := joinWith(StrategyFailOnCollision, first, second)
	require.NoError(t, err)
	joined := result.Document.(*parser.OAS3Document)
	assert.Equal(t, map[string]any{"x-k": "root"}, joined.Extra)
	assert.Equal(t, map[string]any{"x-k": "components"}, joined.Components.Extra)
	assert.Empty(t, extensionWarnings(result))
	assert.Zero(t, result.CollisionCount)
}

func TestJoinExtensionStrategyRefusesOtherStrategies(t *testing.T) {
	docs := func(t *testing.T) []parser.ParseResult {
		return []parser.ParseResult{
			parseNamed(t, "first.yaml", `openapi: 3.1.0
info:
  title: First
  version: 1.0.0
x-k: left
paths: {}
`),
			parseNamed(t, "second.yaml", `openapi: 3.1.0
info:
  title: Second
  version: 1.0.0
x-k: right
paths: {}
`),
		}
	}
	invalid := []CollisionStrategy{
		StrategyRenameLeft, StrategyRenameRight, StrategyDeduplicateEquivalent,
		StrategyDeduplicateOrRename, StrategyFailOnPaths, "garbage",
	}
	for _, strategy := range invalid {
		t.Run(string(strategy), func(t *testing.T) {
			want := fmt.Sprintf("joiner: invalid extension strategy %q: valid values are accept-left, accept-right, fail", strategy)

			config := DefaultConfig()
			config.ExtensionStrategy = strategy
			_, err := New(config).JoinParsed(docs(t))
			require.EqualError(t, err, want)

			_, err = JoinWithOptions(WithParsed(docs(t)...), WithExtensionStrategy(strategy))
			require.EqualError(t, err, want)
		})
	}
}

func TestJoinExtensionStrategyEmptyFallsBack(t *testing.T) {
	first := `openapi: 3.1.0
info:
  title: First
  version: 1.0.0
x-k: left
paths: {}
`
	second := `openapi: 3.1.0
info:
  title: Second
  version: 1.0.0
x-k: right
paths: {}
`
	tests := []struct {
		defaultStrategy CollisionStrategy
		want            string
		wantErr         bool
	}{
		{defaultStrategy: StrategyAcceptLeft, want: "left"},
		{defaultStrategy: StrategyAcceptRight, want: "right"},
		{defaultStrategy: StrategyFailOnCollision, wantErr: true},
		{defaultStrategy: StrategyFailOnPaths, want: "left"},
		{defaultStrategy: StrategyRenameLeft, want: "left"},
		{defaultStrategy: StrategyDeduplicateOrRename, want: "left"},
		{defaultStrategy: "", want: "left"},
	}
	for _, tt := range tests {
		t.Run(string(tt.defaultStrategy), func(t *testing.T) {
			j := New(JoinerConfig{DefaultStrategy: tt.defaultStrategy})
			result, err := j.JoinParsed([]parser.ParseResult{
				parseNamed(t, "first.yaml", first), parseNamed(t, "second.yaml", second),
			})
			if tt.wantErr {
				require.Error(t, err)
				assert.Equal(t, "joiner: collision in document root: 'x-k'\n"+
					"  First defined in:  first.yaml at x-k\n"+
					"  Also defined in:   second.yaml at x-k\n"+
					"  Strategy: fail (set --extension-strategy to 'accept-left' or 'accept-right' to resolve)",
					err.Error())
				return
			}
			require.NoError(t, err)
			assert.Equal(t, map[string]any{"x-k": tt.want}, result.Document.(*parser.OAS3Document).Extra)
		})
	}
}

func TestDefaultConfigExtensionStrategy(t *testing.T) {
	assert.Equal(t, StrategyAcceptLeft, DefaultConfig().ExtensionStrategy)
}

func TestWithConfigCarriesExtensionStrategy(t *testing.T) {
	config := DefaultConfig()
	config.ExtensionStrategy = StrategyAcceptRight
	first := parseNamed(t, "first.yaml", `openapi: 3.1.0
info:
  title: First
  version: 1.0.0
x-k: left
paths: {}
`)
	second := parseNamed(t, "second.yaml", `openapi: 3.1.0
info:
  title: Second
  version: 1.0.0
x-k: right
paths: {}
`)
	result, err := JoinWithOptions(WithParsed(first, second), WithConfig(config))
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"x-k": "right"}, result.Document.(*parser.OAS3Document).Extra)
}

func TestJoinExtensionWarningsAreDeterministic(t *testing.T) {
	first := `openapi: 3.1.0
info:
  title: First
  version: 1.0.0
x-e: 1
x-a: 1
x-d: 1
x-c: 1
x-b: 1
paths: {}
components:
  x-z: 1
  x-y: 1
  x-x: 1
`
	second := `openapi: 3.1.0
info:
  title: Second
  version: 1.0.0
x-b: 2
x-d: 2
x-a: 2
x-c: 2
x-e: 2
paths: {}
components:
  x-x: 2
  x-z: 2
  x-y: 2
`
	var want []string
	for range 20 {
		result, err := joinWith(StrategyAcceptLeft, parseNamed(t, "first.yaml", first), parseNamed(t, "second.yaml", second))
		require.NoError(t, err)
		got := extensionWarnings(result)
		require.Len(t, got, 8)
		if want == nil {
			want = got
			continue
		}
		require.Equal(t, want, got)
	}
	assert.Equal(t, "extension 'x-a' on the document root kept existing value: first.yaml -> second.yaml", want[0])
	assert.Equal(t, "extension 'x-e' on the document root kept existing value: first.yaml -> second.yaml", want[4])
	assert.Equal(t, "extension 'x-x' on components kept existing value: first.yaml -> second.yaml", want[5])
}

func TestJoinSelf(t *testing.T) {
	tests := []struct {
		name        string
		first       string
		second      string
		wantSelf    string
		wantWarning string
	}{
		{
			name: "equal",
			first: `openapi: 3.2.0
$self: https://a.example.com/api
info:
  title: First
  version: 1.0.0
paths: {}
`,
			second: `openapi: 3.2.0
$self: https://a.example.com/api
info:
  title: Second
  version: 1.0.0
paths: {}
`,
			wantSelf: "https://a.example.com/api",
		},
		{
			name: "absent on the later document",
			first: `openapi: 3.2.0
$self: https://a.example.com/api
info:
  title: First
  version: 1.0.0
paths: {}
`,
			second: `openapi: 3.2.0
info:
  title: Second
  version: 1.0.0
paths: {}
`,
			wantSelf: "https://a.example.com/api",
		},
		{
			name: "different",
			first: `openapi: 3.2.0
$self: https://a.example.com/api
info:
  title: First
  version: 1.0.0
paths: {}
`,
			second: `openapi: 3.2.0
$self: https://b.example.com/api
info:
  title: Second
  version: 1.0.0
paths: {}
`,
			wantSelf: "https://a.example.com/api",
			wantWarning: "$self 'https://b.example.com/api' of second.yaml dropped: the joined document keeps " +
				"'https://a.example.com/api' from first.yaml, and relative references in second.yaml were written against the one dropped",
		},
		{
			name: "absent on the first document",
			first: `openapi: 3.2.0
info:
  title: First
  version: 1.0.0
paths: {}
`,
			second: `openapi: 3.2.0
$self: https://b.example.com/api
info:
  title: Second
  version: 1.0.0
paths: {}
`,
			wantWarning: "$self 'https://b.example.com/api' of second.yaml dropped: the joined document keeps " +
				"no $self from first.yaml, and relative references in second.yaml were written against the one dropped",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := joinWith(StrategyAcceptLeft, parseNamed(t, "first.yaml", tt.first), parseNamed(t, "second.yaml", tt.second))
			require.NoError(t, err)
			assert.Equal(t, tt.wantSelf, result.Document.(*parser.OAS3Document).Self)
			got := result.StructuredWarnings.ByCategory(WarnSelfDropped).Strings()
			if tt.wantWarning == "" {
				assert.Empty(t, got)
				return
			}
			assert.Equal(t, []string{tt.wantWarning}, got)
			assert.Zero(t, result.CollisionCount)
		})
	}
}

// references collects every pointer, map and non-empty slice reachable from v,
// so two values that share none can be told apart from two that share one.
func references(v reflect.Value, into map[uintptr]string, path string) {
	switch v.Kind() {
	case reflect.Pointer:
		if v.IsNil() {
			return
		}
		into[v.Pointer()] = path
		references(v.Elem(), into, path)
	case reflect.Interface:
		if !v.IsNil() {
			references(v.Elem(), into, path)
		}
	case reflect.Map:
		if v.IsNil() {
			return
		}
		into[v.Pointer()] = path
		for iter := v.MapRange(); iter.Next(); {
			references(iter.Value(), into, fmt.Sprintf("%s[%v]", path, iter.Key()))
		}
	case reflect.Slice:
		if v.IsNil() || v.Cap() == 0 {
			return
		}
		into[v.Pointer()] = path
		for i := range v.Len() {
			references(v.Index(i), into, fmt.Sprintf("%s[%d]", path, i))
		}
	case reflect.Struct:
		for i := range v.NumField() {
			if v.Type().Field(i).IsExported() {
				references(v.Field(i), into, path+"."+v.Type().Field(i).Name)
			}
		}
	}
}

// rootReferences collects what the root objects of an OAS 3 document hold.
func rootReferences(doc *parser.OAS3Document, label string) map[uintptr]string {
	into := map[uintptr]string{}
	references(reflect.ValueOf(doc.Info), into, label+".Info")
	references(reflect.ValueOf(doc.Tags), into, label+".Tags")
	references(reflect.ValueOf(doc.ExternalDocs), into, label+".ExternalDocs")
	references(reflect.ValueOf(doc.Security), into, label+".Security")
	references(reflect.ValueOf(doc.Servers), into, label+".Servers")
	references(reflect.ValueOf(doc.Extra), into, label+".Extra")
	if doc.Components != nil {
		references(reflect.ValueOf(doc.Components.Extra), into, label+".Components.Extra")
	}
	return into
}

const sharingFirst = `openapi: 3.1.0
info:
  title: First
  version: 1.0.0
  x-info: {a: [1, 2]}
  contact:
    name: Team
    x-contact: {b: 1}
  license:
    name: MIT
    x-license: [c]
externalDocs:
  url: https://example.com/docs
  x-docs: {d: 1}
servers:
  - url: https://api.example.com
    x-server: {e: 1}
security:
  - key: []
tags:
  - name: pets
    x-tag: {f: 1}
    externalDocs:
      url: https://example.com/pets
      x-tag-docs: {g: 1}
x-root: {h: [1]}
paths: {}
components:
  x-comp: {i: 1}
`

const sharingSecond = `openapi: 3.1.0
info:
  title: Second
  version: 1.0.0
servers:
  - url: https://api.example.com
security:
  - other: [read]
tags:
  - name: pets
    x-tag: {f: 2}
  - name: stores
    description: Stores
    x-tag: {j: 1}
    externalDocs:
      url: https://example.com/stores
      x-tag-docs: {k: 1}
x-later: {l: [1]}
paths: {}
components:
  x-later: {m: 1}
`

func TestJoinSharesNothingAtTheRoot(t *testing.T) {
	for _, dedupe := range []bool{true, false} {
		t.Run(fmt.Sprintf("DeduplicateTags=%v", dedupe), func(t *testing.T) {
			first := parseNamed(t, "first.yaml", sharingFirst)
			second := parseNamed(t, "second.yaml", sharingSecond)
			config := DefaultConfig()
			config.DeduplicateTags = dedupe
			result, err := New(config).JoinParsed([]parser.ParseResult{first, second})
			require.NoError(t, err)

			joined := rootReferences(result.Document.(*parser.OAS3Document), "joined")
			for i, input := range []parser.ParseResult{first, second} {
				for ptr, at := range rootReferences(input.Document.(*parser.OAS3Document), fmt.Sprintf("input%d", i)) {
					if shared, ok := joined[ptr]; ok {
						assert.Failf(t, "joined document shares a value with an input", "%s is %s", shared, at)
					}
				}
			}
		})
	}
}

func TestJoinRootEditsLeaveInputsUnchanged(t *testing.T) {
	for _, dedupe := range []bool{true, false} {
		t.Run(fmt.Sprintf("DeduplicateTags=%v", dedupe), func(t *testing.T) {
			first := parseNamed(t, "first.yaml", sharingFirst)
			second := parseNamed(t, "second.yaml", sharingSecond)
			firstBefore, secondBefore := snapshot(t, first), snapshot(t, second)
			firstInfo := first.Document.(*parser.OAS3Document).Info.DeepCopy()

			config := DefaultConfig()
			config.DeduplicateTags = dedupe
			result, err := New(config).JoinParsed([]parser.ParseResult{first, second})
			require.NoError(t, err)
			joined := result.Document.(*parser.OAS3Document)

			joined.Info.Extra["x-info"] = "edited"
			joined.Info.Contact.Extra["x-contact"] = "edited"
			var stores *parser.Tag
			for _, tag := range joined.Tags {
				if tag.Name == "stores" {
					stores = tag
				}
			}
			require.NotNil(t, stores)
			stores.Description = "edited"
			stores.ExternalDocs.Extra["x-tag-docs"] = "edited"
			joined.Extra["x-later"].(map[string]any)["l"] = "edited"
			joined.Components.Extra["x-comp"].(map[string]any)["i"] = "edited"

			assert.Equal(t, firstInfo, first.Document.(*parser.OAS3Document).Info)
			assert.Equal(t, firstBefore, snapshot(t, first))
			assert.Equal(t, secondBefore, snapshot(t, second))
			assert.Equal(t, "Stores", second.Document.(*parser.OAS3Document).Tags[1].Description)
			assert.Equal(t, map[string]any{"k": 1}, second.Document.(*parser.OAS3Document).Tags[1].ExternalDocs.Extra["x-tag-docs"])
			assert.Equal(t, map[string]any{"l": []any{1}}, second.Document.(*parser.OAS3Document).Extra["x-later"])
			assert.Equal(t, map[string]any{"i": 1}, first.Document.(*parser.OAS3Document).Components.Extra["x-comp"])
		})
	}
}

func TestJoinOAS2RootEditsLeaveInputsUnchanged(t *testing.T) {
	first := parseNamed(t, "first.yaml", `swagger: '2.0'
info:
  title: First
  version: 1.0.0
  x-info: {a: 1}
externalDocs:
  url: https://example.com/docs
  x-docs: {d: 1}
tags:
  - name: pets
x-root: {h: 1}
paths: {}
`)
	second := parseNamed(t, "second.yaml", `swagger: '2.0'
info:
  title: Second
  version: 1.0.0
tags:
  - name: stores
    x-tag: {j: 1}
x-later: {l: 1}
paths: {}
`)
	result, err := joinWith(StrategyAcceptLeft, first, second)
	require.NoError(t, err)
	joined := result.Document.(*parser.OAS2Document)
	joined.Info.Extra["x-info"] = "edited"
	joined.ExternalDocs.Extra["x-docs"] = "edited"
	joined.Tags[1].Extra["x-tag"] = "edited"
	joined.Extra["x-root"].(map[string]any)["h"] = "edited"
	joined.Extra["x-later"].(map[string]any)["l"] = "edited"

	firstDoc, secondDoc := first.Document.(*parser.OAS2Document), second.Document.(*parser.OAS2Document)
	assert.Equal(t, map[string]any{"a": 1}, firstDoc.Info.Extra["x-info"])
	assert.Equal(t, map[string]any{"d": 1}, firstDoc.ExternalDocs.Extra["x-docs"])
	assert.Equal(t, map[string]any{"j": 1}, secondDoc.Tags[0].Extra["x-tag"])
	assert.Equal(t, map[string]any{"h": 1}, firstDoc.Extra["x-root"])
	assert.Equal(t, map[string]any{"l": 1}, secondDoc.Extra["x-later"])
}

// fillValue sets v to a value that is not its zero value, as far as depth
// allows. Each map takes one entry keyed after field, so two maps of one
// document never share a key.
func fillValue(v reflect.Value, field string, depth int) {
	if depth > 2 {
		return
	}
	switch v.Kind() {
	case reflect.String:
		v.SetString("fill")
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v.SetInt(1)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		v.SetUint(1)
	case reflect.Float32, reflect.Float64:
		v.SetFloat(1)
	case reflect.Interface:
		v.Set(reflect.ValueOf("fill"))
	case reflect.Pointer:
		elem := reflect.New(v.Type().Elem())
		fillValue(elem.Elem(), field, depth+1)
		v.Set(elem)
	case reflect.Struct:
		for i := range v.NumField() {
			if v.Type().Field(i).IsExported() {
				fillValue(v.Field(i), v.Type().Field(i).Name, depth+1)
			}
		}
	case reflect.Slice:
		slice := reflect.MakeSlice(v.Type(), 1, 1)
		fillValue(slice.Index(0), field, depth+1)
		v.Set(slice)
	case reflect.Map:
		key := "/fill" + field
		if v.Type().Elem().Kind() == reflect.Interface {
			key = "x-fill-" + strings.ToLower(field)
		}
		value := reflect.New(v.Type().Elem()).Elem()
		if value.Kind() == reflect.Pointer {
			value.Set(reflect.New(value.Type().Elem()))
		} else {
			fillValue(value, field, depth+1)
		}
		m := reflect.MakeMap(v.Type())
		m.SetMapIndex(reflect.ValueOf(key).Convert(v.Type().Key()), value)
		v.Set(m)
	}
}

// fillFields fills every exported field of the struct s points to and fails on
// one the filler could not set.
func fillFields(t *testing.T, s any) {
	t.Helper()
	v := reflect.ValueOf(s).Elem()
	for i := range v.NumField() {
		f := v.Type().Field(i)
		if !f.IsExported() {
			continue
		}
		fillValue(v.Field(i), f.Name, 1)
		require.Falsef(t, v.Field(i).IsZero(), "the filler cannot set %s.%s; give it a value by hand", v.Type().Name(), f.Name)
	}
}

// assertCarried fails for each exported field set on input that joined leaves
// zero, naming it.
func assertCarried(t *testing.T, input, joined any) {
	t.Helper()
	in, out := reflect.ValueOf(input).Elem(), reflect.ValueOf(joined).Elem()
	for i := range in.NumField() {
		f := in.Type().Field(i)
		if !f.IsExported() || in.Field(i).IsZero() {
			continue
		}
		assert.Falsef(t, out.Field(i).IsZero(), "the joined document drops %s.%s, which the first input sets", in.Type().Name(), f.Name)
	}
}

// TestJoinCarriesEveryRootField fills every field of the first document and
// checks the joined document carries each, so a field added to the parser
// fails here until the joiner carries it too.
func TestJoinCarriesEveryRootField(t *testing.T) {
	t.Run("OAS 3", func(t *testing.T) {
		first := &parser.OAS3Document{}
		fillFields(t, first)
		first.OpenAPI = "3.2.0"
		first.OASVersion = parser.OASVersion320
		first.Components = &parser.Components{}
		fillFields(t, first.Components)
		second := &parser.OAS3Document{
			OpenAPI:    "3.2.0",
			Info:       &parser.Info{Title: "Second", Version: "1.0.0"},
			OASVersion: parser.OASVersion320,
		}

		result, err := New(DefaultConfig()).JoinParsed([]parser.ParseResult{
			{Document: first, SourcePath: "first.yaml", Version: "3.2.0", OASVersion: parser.OASVersion320},
			{Document: second, SourcePath: "second.yaml", Version: "3.2.0", OASVersion: parser.OASVersion320},
		})
		require.NoError(t, err)
		joined := result.Document.(*parser.OAS3Document)
		assertCarried(t, first, joined)
		require.NotNil(t, joined.Components)
		assertCarried(t, first.Components, joined.Components)
	})
	t.Run("OAS 2", func(t *testing.T) {
		first := &parser.OAS2Document{}
		fillFields(t, first)
		first.Swagger = "2.0"
		first.OASVersion = parser.OASVersion20
		second := &parser.OAS2Document{
			Swagger:    "2.0",
			Info:       &parser.Info{Title: "Second", Version: "1.0.0"},
			OASVersion: parser.OASVersion20,
		}

		result, err := New(DefaultConfig()).JoinParsed([]parser.ParseResult{
			{Document: first, SourcePath: "first.yaml", Version: "2.0", OASVersion: parser.OASVersion20},
			{Document: second, SourcePath: "second.yaml", Version: "2.0", OASVersion: parser.OASVersion20},
		})
		require.NoError(t, err)
		assertCarried(t, first, result.Document.(*parser.OAS2Document))
	})
}

// A later document's $self is reported when the join drops it, whatever the
// document's version. One equal to the joined $self is not dropped.
func TestJoinSelfDropped(t *testing.T) {
	first := `openapi: 3.2.0
$self: https://a.example.com/api
info:
  title: First
  version: 1.0.0
paths: {}
`
	tests := []struct {
		name        string
		second      string
		wantWarning []string
	}{
		{
			name: "3.1 later document",
			second: `openapi: 3.1.0
$self: https://b.example.com/api
info:
  title: Second
  version: 1.0.0
paths: {}
`,
			wantWarning: []string{"$self 'https://b.example.com/api' of second.yaml dropped: the joined document keeps " +
				"'https://a.example.com/api' from first.yaml, and second.yaml declares a version before OpenAPI 3.2.0, " +
				"where $self has no meaning, so no relative reference in it was written against the one dropped"},
		},
		{
			name: "3.1 later document with the joined $self",
			second: `openapi: 3.1.0
$self: https://a.example.com/api
info:
  title: Second
  version: 1.0.0
paths: {}
`,
		},
		{
			name: "3.2 later document",
			second: `openapi: 3.2.0
$self: https://b.example.com/api
info:
  title: Second
  version: 1.0.0
paths: {}
`,
			wantWarning: []string{"$self 'https://b.example.com/api' of second.yaml dropped: the joined document keeps " +
				"'https://a.example.com/api' from first.yaml, and relative references in second.yaml were written against the one dropped"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := joinWith(StrategyAcceptLeft, parseNamed(t, "first.yaml", first), parseNamed(t, "second.yaml", tt.second))
			require.NoError(t, err)
			joined := result.Document.(*parser.OAS3Document)
			assert.Equal(t, "https://a.example.com/api", joined.Self)
			assert.Nil(t, joined.Extra)
			assert.Empty(t, result.StructuredWarnings.ByCategory(WarnRelativeRefsRebased), "no document holds a relative reference")
			if tt.wantWarning == nil {
				assert.Empty(t, result.StructuredWarnings.ByCategory(WarnSelfDropped))
				return
			}
			assert.Equal(t, tt.wantWarning, result.StructuredWarnings.ByCategory(WarnSelfDropped).Strings())
		})
	}
}

// A later document that has no $self of its own resolved its relative
// references beside itself, and in the joined document they resolve against
// the $self the join keeps.
func TestJoinSelfRebasesRelativeReferences(t *testing.T) {
	const selfFirst = `openapi: 3.2.0
$self: https://a.example.com/api
info:
  title: First
  version: 1.0.0
paths: {}
`
	const rebased = "second.yaml has no $self of its own, so its relative reference './shared.yaml#/Pet' " +
		"now resolves against the $self 'https://a.example.com/api' the joined document keeps from first.yaml: " +
		"resolve or rebase it before joining"
	tests := []struct {
		name        string
		first       string
		second      string
		wantRebased []string
		wantDropped []string
	}{
		{
			name:  "no $self and a relative reference",
			first: selfFirst,
			second: `openapi: 3.2.0
info:
  title: Second
  version: 1.0.0
paths:
  /pets:
    get:
      responses:
        '200':
          description: ok
          content:
            application/json:
              schema:
                $ref: ./shared.yaml#/Pet
`,
			wantRebased: []string{rebased},
		},
		{
			name: "the same relative $self and a relative reference",
			first: `openapi: 3.2.0
$self: base.yaml
info:
  title: First
  version: 1.0.0
paths: {}
`,
			second: `openapi: 3.2.0
$self: base.yaml
info:
  title: Second
  version: 1.0.0
paths:
  /pets:
    get:
      responses:
        '200':
          description: ok
          content:
            application/json:
              schema:
                $ref: ./shared.yaml#/Pet
`,
			wantRebased: []string{"second.yaml states the same relative $self 'base.yaml' as first.yaml, which names a base only " +
				"with where each document was fetched from, so its relative reference './shared.yaml#/Pet' may resolve elsewhere " +
				"in the joined document: resolve or rebase it before joining"},
		},
		{
			name: "the same relative $self and only references into the document",
			first: `openapi: 3.2.0
$self: base.yaml
info:
  title: First
  version: 1.0.0
paths:
  /cats:
    get:
      responses:
        '200':
          $ref: ./first-shared.yaml#/Ok
`,
			second: `openapi: 3.2.0
$self: base.yaml
info:
  title: Second
  version: 1.0.0
paths:
  /pets:
    get:
      responses:
        '200':
          $ref: '#/components/responses/Ok'
components:
  responses:
    Ok:
      description: ok
`,
		},
		{
			name: "a relative $self kept and none on the later document",
			first: `openapi: 3.2.0
$self: /api/base.yaml
info:
  title: First
  version: 1.0.0
paths: {}
`,
			second: `openapi: 3.2.0
info:
  title: Second
  version: 1.0.0
paths:
  /pets:
    get:
      responses:
        '200':
          $ref: ./shared.yaml#/Ok
`,
			wantRebased: []string{"second.yaml has no $self of its own, so its relative reference './shared.yaml#/Ok' " +
				"now resolves against the $self '/api/base.yaml' the joined document keeps from first.yaml: " +
				"resolve or rebase it before joining"},
		},
		{
			name: "a relative $self kept and a different one on the later document",
			first: `openapi: 3.2.0
$self: /api/base.yaml
info:
  title: First
  version: 1.0.0
paths: {}
`,
			second: `openapi: 3.2.0
$self: other.yaml
info:
  title: Second
  version: 1.0.0
paths:
  /pets:
    get:
      responses:
        '200':
          $ref: ./shared.yaml#/Ok
`,
			wantDropped: []string{"$self 'other.yaml' of second.yaml dropped: the joined document keeps " +
				"'/api/base.yaml' from first.yaml, and relative references in second.yaml were written against the one dropped"},
		},
		{
			name:  "no $self and no reference",
			first: selfFirst,
			second: `openapi: 3.2.0
info:
  title: Second
  version: 1.0.0
paths:
  /pets:
    get:
      responses:
        '200':
          description: ok
`,
		},
		{
			name:  "no $self and only references into the document",
			first: selfFirst,
			second: `openapi: 3.2.0
info:
  title: Second
  version: 1.0.0
paths:
  /pets:
    get:
      responses:
        '200':
          $ref: '#/components/responses/Ok'
components:
  responses:
    Ok:
      description: ok
      content:
        application/json:
          schema:
            $ref: '#/components/schemas/Pet'
  schemas:
    Pet:
      type: object
`,
		},
		{
			name:  "no $self and only absolute references",
			first: selfFirst,
			second: `openapi: 3.2.0
info:
  title: Second
  version: 1.0.0
paths:
  /pets:
    get:
      responses:
        '200':
          description: ok
          content:
            application/json:
              schema:
                $ref: https://schemas.example.com/pet.yaml#/Pet
`,
		},
		{
			name:  "a 3.1 document's $self means nothing, so its relative reference is rebased",
			first: selfFirst,
			second: `openapi: 3.1.0
$self: https://a.example.com/api
info:
  title: Second
  version: 1.0.0
paths:
  /pets:
    get:
      responses:
        '200':
          description: ok
          content:
            application/json:
              schema:
                $ref: ./shared.yaml#/Pet
`,
			wantRebased: []string{"the $self of second.yaml has no meaning before OpenAPI 3.2.0, so its relative reference " +
				"'./shared.yaml#/Pet' now resolves against the $self 'https://a.example.com/api' the joined document keeps " +
				"from first.yaml: resolve or rebase it before joining"},
		},
		{
			name:  "the same $self",
			first: selfFirst,
			second: `openapi: 3.2.0
$self: https://a.example.com/api
info:
  title: Second
  version: 1.0.0
paths:
  /pets:
    get:
      responses:
        '200':
          description: ok
          content:
            application/json:
              schema:
                $ref: ./shared.yaml#/Pet
`,
		},
		{
			name:  "a different $self is reported once, as dropped",
			first: selfFirst,
			second: `openapi: 3.2.0
$self: https://b.example.com/api
info:
  title: Second
  version: 1.0.0
paths:
  /pets:
    get:
      responses:
        '200':
          description: ok
          content:
            application/json:
              schema:
                $ref: ./shared.yaml#/Pet
`,
			wantDropped: []string{"$self 'https://b.example.com/api' of second.yaml dropped: the joined document keeps " +
				"'https://a.example.com/api' from first.yaml, and relative references in second.yaml were written against the one dropped"},
		},
		{
			name:  "a different $self of a version without one is reported as dropped, and the reference as rebased",
			first: selfFirst,
			second: `openapi: 3.1.0
$self: https://b.example.com/api
info:
  title: Second
  version: 1.0.0
paths:
  /pets:
    get:
      responses:
        '200':
          description: ok
          content:
            application/json:
              schema:
                $ref: ./shared.yaml#/Pet
`,
			wantRebased: []string{"the $self of second.yaml has no meaning before OpenAPI 3.2.0, so its relative reference " +
				"'./shared.yaml#/Pet' now resolves against the $self 'https://a.example.com/api' the joined document keeps " +
				"from first.yaml: resolve or rebase it before joining"},
			wantDropped: []string{"$self 'https://b.example.com/api' of second.yaml dropped: the joined document keeps " +
				"'https://a.example.com/api' from first.yaml, and second.yaml declares a version before OpenAPI 3.2.0, " +
				"where $self has no meaning, so no relative reference in it was written against the one dropped"},
		},
		{
			name: "a $self of a version without one, where the joined document keeps none, moves no reference",
			first: `openapi: 3.2.0
info:
  title: First
  version: 1.0.0
paths: {}
`,
			second: `openapi: 3.1.0
$self: https://b.example.com/api
info:
  title: Second
  version: 1.0.0
paths:
  /pets:
    get:
      responses:
        '200':
          description: ok
          content:
            application/json:
              schema:
                $ref: ./shared.yaml#/Pet
`,
			wantDropped: []string{"$self 'https://b.example.com/api' of second.yaml dropped: the joined document keeps " +
				"no $self from first.yaml, and second.yaml declares a version before OpenAPI 3.2.0, " +
				"where $self has no meaning, so no relative reference in it was written against the one dropped"},
		},
		{
			name: "a first document without $self",
			first: `openapi: 3.2.0
info:
  title: First
  version: 1.0.0
paths: {}
`,
			second: `openapi: 3.2.0
info:
  title: Second
  version: 1.0.0
paths:
  /pets:
    get:
      responses:
        '200':
          description: ok
          content:
            application/json:
              schema:
                $ref: ./shared.yaml#/Pet
`,
		},
		{
			name: "a first document whose version has no $self",
			first: `openapi: 3.1.0
$self: https://a.example.com/api
info:
  title: First
  version: 1.0.0
paths: {}
`,
			second: `openapi: 3.1.0
info:
  title: Second
  version: 1.0.0
paths:
  /pets:
    get:
      responses:
        '200':
          description: ok
          content:
            application/json:
              schema:
                $ref: ./shared.yaml#/Pet
`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := joinWith(StrategyAcceptLeft, parseNamed(t, "first.yaml", tt.first), parseNamed(t, "second.yaml", tt.second))
			require.NoError(t, err)
			assert.Equal(t, tt.wantRebased, nilIfEmpty(result.StructuredWarnings.ByCategory(WarnRelativeRefsRebased).Strings()))
			assert.Equal(t, tt.wantDropped, nilIfEmpty(result.StructuredWarnings.ByCategory(WarnSelfDropped).Strings()))
		})
	}
}

// A later document before OAS 3.2 that writes a $self the join does not keep
// gets both warnings, each with every field, and its references are counted as
// those of a document with no $self are.
func TestJoinSelfBelowItsVersionCarriesEveryWarningField(t *testing.T) {
	first := parseNamed(t, "first.yaml", `openapi: 3.2.0
$self: https://a.example.com/api
info:
  title: First
  version: 1.0.0
paths: {}
`)
	second := parseNamed(t, "second.yaml", `openapi: 3.1.0
info:
  title: Second
  version: 1.0.0
$self: https://b.example.com/api
paths:
  /pets:
    $ref: ./pets.yaml#/item
  /stores:
    $ref: ./a.yaml#/item
`)
	result, err := joinWith(StrategyAcceptLeft, first, second)
	require.NoError(t, err)

	assert.Equal(t, JoinWarnings{{
		Category: WarnSelfDropped,
		Path:     "$self",
		Message: "$self 'https://b.example.com/api' of second.yaml dropped: the joined document keeps " +
			"'https://a.example.com/api' from first.yaml, and second.yaml declares a version before OpenAPI 3.2.0, " +
			"where $self has no meaning, so no relative reference in it was written against the one dropped",
		SourceFile: "second.yaml",
		Line:       5,
		Column:     8,
		Severity:   severity.SeverityWarning,
		Context: map[string]any{
			"dropped":         "https://b.example.com/api",
			"kept":            "https://a.example.com/api",
			"introduced_in":   "3.2.0",
			contextFirstFile:  "first.yaml",
			contextSecondFile: "second.yaml",
		},
	}}, result.StructuredWarnings.ByCategory(WarnSelfDropped))
	assert.Equal(t, JoinWarnings{{
		Category: WarnRelativeRefsRebased,
		Path:     "$self",
		Message: "the $self of second.yaml has no meaning before OpenAPI 3.2.0, so its 2 relative references (the " +
			"first is './a.yaml#/item') now resolve against the $self 'https://a.example.com/api' the joined document " +
			"keeps from first.yaml: resolve or rebase them before joining",
		SourceFile: "second.yaml",
		Severity:   severity.SeverityWarning,
		Context: map[string]any{
			"example":         "./a.yaml#/item",
			"count":           2,
			"kept":            "https://a.example.com/api",
			contextFirstFile:  "first.yaml",
			contextSecondFile: "second.yaml",
		},
	}}, result.StructuredWarnings.ByCategory(WarnRelativeRefsRebased))
}

// The reference a rebase warning names is the first in sorted order, whatever
// order the document is read in, and the warning counts every one.
func TestJoinSelfRebasedExampleIsDeterministic(t *testing.T) {
	first := parseNamed(t, "first.yaml", `openapi: 3.2.0
$self: https://a.example.com/api
info:
  title: First
  version: 1.0.0
paths: {}
`)
	second := parseNamed(t, "second.yaml", `openapi: 3.2.0
info:
  title: Second
  version: 1.0.0
paths:
  /a:
    $ref: ./paths.yaml#/a
  /b:
    get:
      responses:
        '200':
          $ref: ./responses.yaml#/Ok
  /c:
    get:
      responses:
        '200':
          $ref: '#/components/responses/Ok'
components:
  responses:
    Ok:
      description: ok
  schemas:
    Pet:
      $ref: ./schemas.yaml#/Pet
    Tag:
      $ref: ../common/tag.yaml
    Owner:
      $ref: https://schemas.example.com/owner.yaml
`)
	want := []string{"second.yaml has no $self of its own, so its 4 relative references (the first is '../common/tag.yaml') " +
		"now resolve against the $self 'https://a.example.com/api' the joined document keeps from first.yaml: " +
		"resolve or rebase them before joining"}
	for range 20 {
		result, err := joinWith(StrategyAcceptLeft, first, second)
		require.NoError(t, err)
		require.Equal(t, want, result.StructuredWarnings.ByCategory(WarnRelativeRefsRebased).Strings())
	}
}

// The join carries only specification extensions from the root and components,
// and names each document whose other keys it leaves out.
func TestJoinKeepsOutUnrecognizedRootKeys(t *testing.T) {
	t.Run("OAS 3", func(t *testing.T) {
		first := parseNamed(t, "first.yaml", `openapi: 3.1.0
info:
  title: First
  version: 1.0.0
foo: bar
x-a: 1
paths: {}
components:
  bogus: 1
`)
		second := parseNamed(t, "second.yaml", `openapi: 3.1.0
info:
  title: Second
  version: 1.0.0
paths: {}
zeta: 1
foo: baz
components:
  other: 2
  x-b: 2
`)
		for _, strategy := range []CollisionStrategy{StrategyAcceptLeft, StrategyFailOnCollision} {
			t.Run(string(strategy), func(t *testing.T) {
				result, err := joinWith(strategy, first, second)
				require.NoError(t, err)
				joined := result.Document.(*parser.OAS3Document)
				assert.Equal(t, map[string]any{"x-a": 1}, joined.Extra)
				assert.Equal(t, map[string]any{"x-b": 2}, joined.Components.Extra)
				assert.Empty(t, extensionWarnings(result))
				assert.Zero(t, result.CollisionCount)
				dropped := result.StructuredWarnings.ByCategory(WarnUnrecognizedKeysDropped)
				assert.Equal(t, []string{
					"unrecognized key 'foo' on the document root of first.yaml is not kept: the joined document carries only specification extensions (keys beginning x-)",
					"unrecognized key 'bogus' on components of first.yaml is not kept: the joined document carries only specification extensions (keys beginning x-)",
					"unrecognized keys 'foo', 'zeta' on the document root of second.yaml are not kept: the joined document carries only specification extensions (keys beginning x-)",
					"unrecognized key 'other' on components of second.yaml is not kept: the joined document carries only specification extensions (keys beginning x-)",
				}, dropped.Strings())
				require.Len(t, dropped, 4)
				assert.Equal(t, 5, dropped[0].Line)
				assert.Equal(t, 9, dropped[1].Line)
				assert.Equal(t, 7, dropped[2].Line)
				assert.Equal(t, 9, dropped[3].Line)
				assert.Equal(t, []string{"foo", "components.bogus", "foo", "components.other"},
					[]string{dropped[0].Path, dropped[1].Path, dropped[2].Path, dropped[3].Path})
			})
		}
	})
	t.Run("only unrecognized keys leave Extra nil", func(t *testing.T) {
		first := parseNamed(t, "first.yaml", `openapi: 3.1.0
info:
  title: First
  version: 1.0.0
foo: bar
paths: {}
components:
  bogus: 1
`)
		second := parseNamed(t, "second.yaml", `openapi: 3.1.0
info:
  title: Second
  version: 1.0.0
paths: {}
`)
		result, err := joinWith(StrategyAcceptLeft, first, second)
		require.NoError(t, err)
		joined := result.Document.(*parser.OAS3Document)
		assert.Nil(t, joined.Extra)
		assert.Nil(t, joined.Components.Extra)
		assert.Len(t, result.StructuredWarnings.ByCategory(WarnUnrecognizedKeysDropped), 2)
	})
	t.Run("OAS 2", func(t *testing.T) {
		first := parseNamed(t, "first.yaml", `swagger: '2.0'
info:
  title: First
  version: 1.0.0
foo: bar
paths: {}
`)
		second := parseNamed(t, "second.yaml", `swagger: '2.0'
info:
  title: Second
  version: 1.0.0
paths: {}
bar: 1
x-k: 1
`)
		result, err := joinWith(StrategyAcceptLeft, first, second)
		require.NoError(t, err)
		assert.Equal(t, map[string]any{"x-k": 1}, result.Document.(*parser.OAS2Document).Extra)
		assert.Empty(t, extensionWarnings(result))
		assert.Equal(t, []string{
			"unrecognized key 'foo' on the document root of first.yaml is not kept: the joined document carries only specification extensions (keys beginning x-)",
			"unrecognized key 'bar' on the document root of second.yaml is not kept: the joined document carries only specification extensions (keys beginning x-)",
		}, result.StructuredWarnings.ByCategory(WarnUnrecognizedKeysDropped).Strings())
	})
}

// The same documents written in JSON and in YAML join to the same extensions.
func TestJoinExtensionsAgreeAcrossFormats(t *testing.T) {
	yamlFirst := `openapi: 3.1.0
info:
  title: First
  version: 1.0.0
foo: bar
x-a: 1
paths: {}
components:
  bogus: 1
  x-c: [1, 2]
`
	yamlSecond := `openapi: 3.1.0
info:
  title: Second
  version: 1.0.0
foo: baz
x-b: {k: v}
paths: {}
components:
  x-d: d
`
	jsonFirst := `{
  "openapi": "3.1.0",
  "info": {"title": "First", "version": "1.0.0"},
  "foo": "bar",
  "x-a": 1,
  "paths": {},
  "components": {"bogus": 1, "x-c": [1, 2]}
}`
	jsonSecond := `{
  "openapi": "3.1.0",
  "info": {"title": "Second", "version": "1.0.0"},
  "foo": "baz",
  "x-b": {"k": "v"},
  "paths": {},
  "components": {"x-d": "d"}
}`
	for _, strategy := range []CollisionStrategy{StrategyAcceptLeft, StrategyFailOnCollision} {
		t.Run(string(strategy), func(t *testing.T) {
			fromYAML, err := joinWith(strategy, parseNamed(t, "first.yaml", yamlFirst), parseNamed(t, "second.yaml", yamlSecond))
			require.NoError(t, err)
			fromJSON, err := joinWith(strategy, parseNamed(t, "first.json", jsonFirst), parseNamed(t, "second.json", jsonSecond))
			require.NoError(t, err)
			yamlDoc, jsonDoc := fromYAML.Document.(*parser.OAS3Document), fromJSON.Document.(*parser.OAS3Document)
			assert.Equal(t, []string{"x-a", "x-b"}, slices.Sorted(maps.Keys(yamlDoc.Extra)))
			assert.True(t, equalutil.JSONEqual(yamlDoc.Extra, jsonDoc.Extra), "root: YAML %v, JSON %v", yamlDoc.Extra, jsonDoc.Extra)
			assert.Equal(t, []string{"x-c", "x-d"}, slices.Sorted(maps.Keys(yamlDoc.Components.Extra)))
			assert.True(t, equalutil.JSONEqual(yamlDoc.Components.Extra, jsonDoc.Components.Extra),
				"components: YAML %v, JSON %v", yamlDoc.Components.Extra, jsonDoc.Components.Extra)
		})
	}
}

func TestJoinOAS2ExtensionCollision(t *testing.T) {
	first := `swagger: '2.0'
info:
  title: First
  version: 1.0.0
x-audience: internal
paths: {}
`
	second := `swagger: '2.0'
info:
  title: Second
  version: 1.0.0
paths: {}
x-audience: public
`
	t.Run("accept-right", func(t *testing.T) {
		result, err := joinWith(StrategyAcceptRight, parseNamed(t, "first.yaml", first), parseNamed(t, "second.yaml", second))
		require.NoError(t, err)
		assert.Equal(t, map[string]any{"x-audience": "public"}, result.Document.(*parser.OAS2Document).Extra)
		w := result.StructuredWarnings.ByCategory(WarnExtensionCollision)
		require.Len(t, w, 1)
		assert.Equal(t, "extension 'x-audience' on the document root overwritten: first.yaml -> second.yaml", w[0].Message)
		assert.Equal(t, "x-audience", w[0].Path)
		assert.Equal(t, 6, w[0].Line)
		assert.Equal(t, 1, result.CollisionCount)
	})
	t.Run("fail", func(t *testing.T) {
		_, err := joinWith(StrategyFailOnCollision, parseNamed(t, "first.yaml", first), parseNamed(t, "second.yaml", second))
		var collision *CollisionError
		require.ErrorAs(t, err, &collision)
		assert.Equal(t, "joiner: collision in document root: 'x-audience'\n"+
			"  First defined in:  first.yaml (line 5) at x-audience\n"+
			"  Also defined in:   second.yaml (line 6) at x-audience\n"+
			"  Strategy: fail (set --extension-strategy to 'accept-left' or 'accept-right' to resolve)",
			err.Error())
	})
}

// A configuration that names no strategy at all fails on a collision, as the
// package documentation says.
func TestJoinZeroConfigFailsOnCollision(t *testing.T) {
	tests := []struct {
		name   string
		first  string
		second string
		want   string
	}{
		{
			name: "schema",
			first: `openapi: 3.1.0
info:
  title: First
  version: 1.0.0
paths: {}
components:
  schemas:
    Pet:
      type: object
`,
			second: `openapi: 3.1.0
info:
  title: Second
  version: 1.0.0
paths: {}
components:
  schemas:
    Pet:
      type: string
`,
			want: "joiner: collision in components.schemas: 'Pet'\n" +
				"  First defined in:  first.yaml at components.schemas.Pet\n" +
				"  Also defined in:   second.yaml at components.schemas.Pet\n" +
				"  Strategy: fail (set --schema-strategy to 'accept-left' or 'accept-right' to resolve)",
		},
		{
			name: "path",
			first: `openapi: 3.1.0
info:
  title: First
  version: 1.0.0
paths:
  /pets:
    get:
      responses:
        '200':
          description: ok
`,
			second: `openapi: 3.1.0
info:
  title: Second
  version: 1.0.0
paths:
  /pets:
    post:
      responses:
        '201':
          description: created
`,
			want: "joiner: collision in paths: '/pets'\n" +
				"  First defined in:  first.yaml at paths./pets\n" +
				"  Also defined in:   second.yaml at paths./pets\n" +
				"  Strategy: fail (set --path-strategy to 'accept-left' or 'accept-right' to resolve)",
		},
		{
			name: "component",
			first: `openapi: 3.1.0
info:
  title: First
  version: 1.0.0
paths: {}
components:
  responses:
    NotFound:
      description: missing
`,
			second: `openapi: 3.1.0
info:
  title: Second
  version: 1.0.0
paths: {}
components:
  responses:
    NotFound:
      description: gone
`,
			want: "joiner: collision in components.responses: 'NotFound'\n" +
				"  First defined in:  first.yaml at components.responses.NotFound\n" +
				"  Also defined in:   second.yaml at components.responses.NotFound\n" +
				"  Strategy: fail (set --component-strategy to 'accept-left' or 'accept-right' to resolve)",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := New(JoinerConfig{}).JoinParsed([]parser.ParseResult{
				parseNamed(t, "first.yaml", tt.first), parseNamed(t, "second.yaml", tt.second),
			})
			var collision *CollisionError
			require.ErrorAs(t, err, &collision)
			assert.Equal(t, StrategyFailOnCollision, collision.Strategy)
			assert.Equal(t, tt.want, err.Error())
		})
	}
}

// A document built in Go carries no version of its own, so its parse result's
// says whether its $self means anything.
func TestJoinSelfDroppedFromDocumentBuiltInGo(t *testing.T) {
	first := parseNamed(t, "first.yaml", `openapi: 3.2.0
$self: https://a.example.com/api
info:
  title: First
  version: 1.0.0
paths: {}
`)
	second := parser.ParseResult{
		Document: &parser.OAS3Document{
			OpenAPI: "3.2.0",
			Self:    "https://b.example.com/api",
			Info:    &parser.Info{Title: "Second", Version: "1.0.0"},
			Paths:   parser.Paths{},
		},
		SourcePath: "second.yaml",
		Version:    "3.2.0",
		OASVersion: parser.OASVersion320,
	}
	result, err := joinWith(StrategyAcceptLeft, first, second)
	require.NoError(t, err)
	assert.Equal(t, []string{"$self 'https://b.example.com/api' of second.yaml dropped: the joined document keeps " +
		"'https://a.example.com/api' from first.yaml, and relative references in second.yaml were written against the one dropped"},
		result.StructuredWarnings.ByCategory(WarnSelfDropped).Strings())
}

// serversDropped is the warning for the root x-servers of the named documents.
func serversDropped(documents string) []string {
	return []string{"x-servers on the document root of " + documents + " is not kept: the joined document keeps x-servers " +
		"only from the documents with paths, and only when every one of them states the same list and the join leaves " +
		"where they are served as written"}
}

func TestJoinOAS2RootServersExtension(t *testing.T) {
	tests := []struct {
		name        string
		strategy    CollisionStrategy
		docs        []string
		wantExtra   map[string]any
		wantDropped []string
	}{
		{
			name: "basePath folded into the keys",
			docs: []string{`swagger: '2.0'
info:
  title: First
  version: 1.0.0
host: api.example.com
basePath: /v1
x-servers:
  - url: https://api.example.com/v1
x-other: kept
paths:
  /pets1:
    get:
      responses:
        '200':
          description: ok
`, `swagger: '2.0'
info:
  title: Second
  version: 1.0.0
host: api.example.com
basePath: /v2
x-servers:
  - url: https://api.example.com/v2
paths:
  /pets2:
    get:
      responses:
        '200':
          description: ok
`},
			wantExtra:   map[string]any{"x-other": "kept"},
			wantDropped: serversDropped("doc0.yaml, doc1.yaml"),
		},
		{
			name: "equal lists, basePath folded",
			docs: []string{`swagger: '2.0'
info:
  title: First
  version: 1.0.0
host: api.example.com
basePath: /v1
x-servers:
  - url: https://api.example.com
paths:
  /pets1:
    get:
      responses:
        '200':
          description: ok
`, `swagger: '2.0'
info:
  title: Second
  version: 1.0.0
host: api.example.com
basePath: /v2
x-servers:
  - url: https://api.example.com
paths:
  /pets2:
    get:
      responses:
        '200':
          description: ok
`},
			wantDropped: serversDropped("doc0.yaml, doc1.yaml"),
		},
		{
			name: "equal lists, schemes moved onto the operations",
			docs: []string{`swagger: '2.0'
info:
  title: First
  version: 1.0.0
host: api.example.com
schemes: [https]
x-servers:
  - url: https://api.example.com
paths:
  /pets1:
    get:
      responses:
        '200':
          description: ok
`, `swagger: '2.0'
info:
  title: Second
  version: 1.0.0
host: api.example.com
schemes: [http]
x-servers:
  - url: https://api.example.com
paths:
  /pets2:
    get:
      responses:
        '200':
          description: ok
`},
			wantDropped: serversDropped("doc0.yaml, doc1.yaml"),
		},
		{
			name: "schemes differ and a path item is a $ref to another document",
			docs: []string{`swagger: '2.0'
info:
  title: First
  version: 1.0.0
host: api.example.com
schemes: [https]
x-servers:
  - url: https://api.example.com
paths:
  /a:
    get:
      schemes: [https]
      responses:
        '200':
          description: ok
`, `swagger: '2.0'
info:
  title: Second
  version: 1.0.0
host: api.example.com
schemes: [http]
x-servers:
  - url: https://api.example.com
paths:
  /b:
    $ref: ./ops.yaml#/b
`},
			wantDropped: serversDropped("doc0.yaml, doc1.yaml"),
		},
		{
			name: "schemes differ and a path item is a $ref to a path that states its own",
			docs: []string{`swagger: '2.0'
info:
  title: First
  version: 1.0.0
host: api.example.com
schemes: [https]
x-servers:
  - url: https://api.example.com
paths:
  /a:
    get:
      schemes: [https]
      responses:
        '200':
          description: ok
`, `swagger: '2.0'
info:
  title: Second
  version: 1.0.0
host: api.example.com
schemes: [http]
x-servers:
  - url: https://api.example.com
paths:
  /b:
    get:
      schemes: [http]
      responses:
        '200':
          description: ok
  /b2:
    $ref: '#/paths/~1b'
`},
			wantExtra: map[string]any{"x-servers": []any{map[string]any{"url": "https://api.example.com"}}},
		},
		{
			name: "schemes differ but every operation states its own",
			docs: []string{`swagger: '2.0'
info:
  title: First
  version: 1.0.0
host: api.example.com
schemes: [https]
x-servers:
  - url: https://api.example.com
paths:
  /pets1:
    get:
      schemes: [https]
      responses:
        '200':
          description: ok
`, `swagger: '2.0'
info:
  title: Second
  version: 1.0.0
host: api.example.com
schemes: [http]
x-servers:
  - url: https://api.example.com
paths:
  /pets2:
    get:
      schemes: [https]
      responses:
        '200':
          description: ok
    post:
      schemes: [http, https]
      responses:
        '200':
          description: ok
`},
			wantExtra: map[string]any{"x-servers": []any{map[string]any{"url": "https://api.example.com"}}},
		},
		{
			name: "served alike and equal",
			docs: []string{`swagger: '2.0'
info:
  title: First
  version: 1.0.0
host: api.example.com
basePath: /v1
x-servers:
  - url: https://api.example.com/v1
paths:
  /pets1:
    get:
      responses:
        '200':
          description: ok
`, `swagger: '2.0'
info:
  title: Second
  version: 1.0.0
host: api.example.com
basePath: /v1
x-servers:
  - url: https://api.example.com/v1
paths:
  /pets2:
    get:
      responses:
        '200':
          description: ok
`},
			wantExtra: map[string]any{"x-servers": []any{map[string]any{"url": "https://api.example.com/v1"}}},
		},
		{
			name:     "served alike and different, under the fail strategy",
			strategy: StrategyFailOnCollision,
			docs: []string{`swagger: '2.0'
info:
  title: First
  version: 1.0.0
host: api.example.com
basePath: /v1
x-servers:
  - url: https://api.example.com/v1
  - url: https://beta.example.com/v1
paths:
  /pets1:
    get:
      responses:
        '200':
          description: ok
`, `swagger: '2.0'
info:
  title: Second
  version: 1.0.0
host: api.example.com
basePath: /v1
x-servers:
  - url: https://api.example.com/v1
paths:
  /pets2:
    get:
      responses:
        '200':
          description: ok
`},
			wantDropped: serversDropped("doc0.yaml, doc1.yaml"),
		},
		{
			name: "served alike, one document wrote none",
			docs: []string{`swagger: '2.0'
info:
  title: First
  version: 1.0.0
host: api.example.com
basePath: /v1
paths:
  /pets1:
    get:
      responses:
        '200':
          description: ok
`, `swagger: '2.0'
info:
  title: Second
  version: 1.0.0
host: api.example.com
basePath: /v1
x-servers:
  - url: https://beta.example.com/v1
paths:
  /pets2:
    get:
      responses:
        '200':
          description: ok
`},
			wantDropped: serversDropped("doc1.yaml"),
		},
		{
			name: "a document without paths is not the one served",
			docs: []string{`swagger: '2.0'
info:
  title: First
  version: 1.0.0
host: api.example.com
basePath: /v1
schemes: [https]
paths:
  /b:
    get:
      responses:
        '200':
          description: ok
`, `swagger: '2.0'
info:
  title: Definitions
  version: 1.0.0
host: other.example.com
basePath: /zzz
x-servers:
  - url: http://other.example.com/zzz
paths: {}
`},
			wantDropped: serversDropped("doc1.yaml"),
		},
		{
			name: "the only document with paths keeps its list",
			docs: []string{`swagger: '2.0'
info:
  title: Definitions
  version: 1.0.0
paths: {}
definitions:
  Pet:
    type: object
`, `swagger: '2.0'
info:
  title: Second
  version: 1.0.0
host: api.example.com
basePath: /v1
x-servers:
  - url: https://api.example.com/v1
paths:
  /pets:
    get:
      responses:
        '200':
          description: ok
`},
			wantExtra: map[string]any{"x-servers": []any{map[string]any{"url": "https://api.example.com/v1"}}},
		},
		{
			name: "kept from the documents with paths, not from an earlier one without",
			docs: []string{`swagger: '2.0'
info:
  title: Definitions
  version: 1.0.0
x-servers:
  - url: https://stale.example.com
paths: {}
`, `swagger: '2.0'
info:
  title: Second
  version: 1.0.0
host: api.example.com
x-servers:
  - url: https://api.example.com
paths:
  /pets:
    get:
      responses:
        '200':
          description: ok
`, `swagger: '2.0'
info:
  title: Third
  version: 1.0.0
host: api.example.com
x-servers:
  - url: https://api.example.com
paths:
  /stores:
    get:
      responses:
        '200':
          description: ok
`},
			wantExtra:   map[string]any{"x-servers": []any{map[string]any{"url": "https://api.example.com"}}},
			wantDropped: serversDropped("doc0.yaml"),
		},
		{
			name: "a document without paths writing the kept list",
			docs: []string{`swagger: '2.0'
info:
  title: Definitions
  version: 1.0.0
x-servers:
  - url: https://api.example.com
paths: {}
`, `swagger: '2.0'
info:
  title: Second
  version: 1.0.0
host: api.example.com
x-servers:
  - url: https://api.example.com
paths:
  /pets:
    get:
      responses:
        '200':
          description: ok
`},
			wantExtra: map[string]any{"x-servers": []any{map[string]any{"url": "https://api.example.com"}}},
		},
		{
			name: "only the later document states a basePath",
			docs: []string{`swagger: '2.0'
info:
  title: First
  version: 1.0.0
host: api.example.com
schemes: [https]
x-servers:
  - url: https://srv.example.com/api
paths:
  /pets:
    get:
      responses:
        '200':
          description: ok
`, `swagger: '2.0'
info:
  title: Second
  version: 1.0.0
host: api.example.com
schemes: [https]
basePath: /v2
x-servers:
  - url: https://srv.example.com/api
paths:
  /cats:
    get:
      responses:
        '200':
          description: ok
`},
			wantDropped: []string{"x-servers on the document root of doc0.yaml, doc1.yaml is not kept: the joined document keeps x-servers only from the documents with paths, and only when every one of them states the same list and the join leaves where they are served as written"},
		},
		{
			name: "only the later document states schemes",
			docs: []string{`swagger: '2.0'
info:
  title: First
  version: 1.0.0
host: api.example.com
basePath: /v1
x-servers:
  - url: https://srv.example.com/api
paths:
  /pets:
    get:
      responses:
        '200':
          description: ok
`, `swagger: '2.0'
info:
  title: Second
  version: 1.0.0
host: api.example.com
basePath: /v1
schemes: [http]
x-servers:
  - url: https://srv.example.com/api
paths:
  /cats:
    get:
      responses:
        '200':
          description: ok
`},
			wantDropped: []string{"x-servers on the document root of doc0.yaml, doc1.yaml is not kept: the joined document keeps x-servers only from the documents with paths, and only when every one of them states the same list and the join leaves where they are served as written"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			docs := make([]parser.ParseResult, len(tt.docs))
			for i, spec := range tt.docs {
				docs[i] = parseNamed(t, fmt.Sprintf("doc%d.yaml", i), spec)
			}
			strategy := tt.strategy
			if strategy == "" {
				strategy = StrategyAcceptLeft
			}
			result, err := joinWith(strategy, docs...)
			require.NoError(t, err)
			assert.Equal(t, tt.wantExtra, result.Document.(*parser.OAS2Document).Extra)
			assert.Equal(t, tt.wantDropped, nilIfEmpty(result.StructuredWarnings.ByCategory(WarnServersExtensionDropped).Strings()))
			assert.Empty(t, extensionWarnings(result))
		})
	}
}

// The kept x-servers is a copy of the first document with paths' list, and a
// document that wrote null still wrote the key.
func TestJoinOAS2RootServersValue(t *testing.T) {
	served := func(name, path string, servers any) parser.ParseResult {
		c := serversCase{paths: true, host: "api.example.com", basePath: "/v1", scheme: "https"}
		doc := c.document(0)
		oas2 := doc.Document.(*parser.OAS2Document)
		oas2.Paths = parser.Paths{path: oas2.Paths["/p0"]}
		oas2.Extra = map[string]any{"x-servers": servers}
		doc.SourcePath = name
		return doc
	}

	t.Run("a copy of the first document with paths", func(t *testing.T) {
		first := served("first.yaml", "/pets", []any{map[string]any{"url": "https://api.example.com/v1", "x-weight": 1}})
		second := served("second.yaml", "/stores", []any{map[string]any{"url": "https://api.example.com/v1", "x-weight": 1.0}})
		result, err := New(DefaultConfig()).JoinParsed([]parser.ParseResult{first, second})
		require.NoError(t, err)
		kept := result.Document.(*parser.OAS2Document).Extra["x-servers"]
		assert.Equal(t, []any{map[string]any{"url": "https://api.example.com/v1", "x-weight": 1}}, kept)

		kept.([]any)[0].(map[string]any)["url"] = "edited"
		assert.Equal(t, "https://api.example.com/v1", first.Document.(*parser.OAS2Document).Extra["x-servers"].([]any)[0].(map[string]any)["url"])
		assert.Empty(t, result.StructuredWarnings.ByCategory(WarnServersExtensionDropped))
	})

	t.Run("a null list is named when dropped", func(t *testing.T) {
		first := served("first.yaml", "/pets", nil)
		second := served("second.yaml", "/stores", []any{map[string]any{"url": "https://api.example.com/v1"}})
		result, err := New(DefaultConfig()).JoinParsed([]parser.ParseResult{first, second})
		require.NoError(t, err)
		assert.NotContains(t, result.Document.(*parser.OAS2Document).Extra, "x-servers")
		assert.Equal(t, serversDropped("first.yaml, second.yaml"),
			result.StructuredWarnings.ByCategory(WarnServersExtensionDropped).Strings())
	})
}

// serversCase is one document of the generated joins: where its root says its
// paths are served, and whether it has any.
type serversCase struct {
	paths    bool
	host     string
	basePath string
	scheme   string
	servers  string
}

func (c serversCase) String() string {
	return fmt.Sprintf("{paths=%v host=%s basePath=%s scheme=%s x-servers=%s}", c.paths, c.host, c.basePath, c.scheme, c.servers)
}

// serversList is the x-servers list a case writes, or nil.
func (c serversCase) serversList() []any {
	url := func(u string) []any { return []any{map[string]any{"url": u}} }
	switch c.servers {
	case "A":
		return url("https://a.example.com")
	case "B":
		return []any{map[string]any{"url": "https://a.example.com"}, map[string]any{"url": "https://b.example.com"}}
	case "own":
		return url(c.scheme + "://" + c.host + c.basePath)
	case "other":
		return url("https://elsewhere.example.com/x")
	}
	return nil
}

func (c serversCase) document(position int) parser.ParseResult {
	doc := &parser.OAS2Document{
		Swagger:    "2.0",
		Info:       &parser.Info{Title: fmt.Sprintf("doc%d", position), Version: "1.0.0"},
		Host:       c.host,
		BasePath:   c.basePath,
		Schemes:    []string{c.scheme},
		Paths:      parser.Paths{},
		OASVersion: parser.OASVersion20,
	}
	if c.paths {
		doc.Paths[fmt.Sprintf("/p%d", position)] = &parser.PathItem{Get: &parser.Operation{
			Responses: &parser.Responses{Codes: map[string]*parser.Response{"200": {Description: "ok"}}},
		}}
	}
	if list := c.serversList(); list != nil {
		doc.Extra = map[string]any{"x-servers": list}
	}
	return parser.ParseResult{Document: doc, SourcePath: fmt.Sprintf("doc%d.yaml", position), Version: "2.0", OASVersion: parser.OASVersion20}
}

// TestJoinOAS2RootServersInvariant joins every pair, and every triple of a
// smaller pool, and checks that a joined root x-servers is the list of every
// document with paths and that no path moved, so each operation is still served
// where its own document's x-servers says.
func TestJoinOAS2RootServersInvariant(t *testing.T) {
	full := make([]serversCase, 0, 80)
	var small []serversCase
	for _, paths := range []bool{true, false} {
		for _, host := range []string{"api.example.com", "other.example.com"} {
			for _, basePath := range []string{"/v1", "/v2"} {
				for _, scheme := range []string{"https", "http"} {
					for _, servers := range []string{"", "A", "B", "own", "other"} {
						c := serversCase{paths, host, basePath, scheme, servers}
						full = append(full, c)
						if host == "api.example.com" && scheme == "https" && servers != "other" {
							small = append(small, c)
						}
					}
				}
			}
		}
	}
	combinations := make([][]serversCase, 0, len(full)*len(full)+len(small)*len(small)*len(small))
	for _, a := range full {
		for _, b := range full {
			combinations = append(combinations, []serversCase{a, b})
		}
	}
	for _, a := range small {
		for _, b := range small {
			for _, c := range small {
				combinations = append(combinations, []serversCase{a, b, c})
			}
		}
	}

	joins := 0
	for _, cases := range combinations {
		name := fmt.Sprint(cases)
		docs := make([]parser.ParseResult, len(cases))
		for i, c := range cases {
			docs[i] = c.document(i)
		}
		// OAS 2.0 has one host, so documents with paths that name two cannot join.
		hostMismatch := false
		for _, c := range cases {
			if c.paths && !strings.EqualFold(c.host, cases[firstServed(cases)].host) {
				hostMismatch = true
			}
		}
		result, err := New(DefaultConfig()).JoinParsed(docs)
		if hostMismatch {
			require.ErrorContainsf(t, err, "OAS 2.0 has one host for every path", "%s", name)
			continue
		}
		require.NoErrorf(t, err, "%s", name)
		joins++
		joined := result.Document.(*parser.OAS2Document)
		kept, hasKept := joined.Extra["x-servers"]

		moved := false
		for key, item := range joined.Paths {
			written := false
			for _, doc := range docs {
				_, ok := doc.Document.(*parser.OAS2Document).Paths[key]
				written = written || ok
			}
			moved = moved || !written || item.Get.Schemes != nil
		}

		allAgree, anyServed := true, false
		var dropped []string
		for i, c := range cases {
			list := c.serversList()
			if c.paths {
				anyServed = true
				allAgree = allAgree && list != nil && equalutil.JSONEqual(list, cases[firstServed(cases)].serversList())
			}
			if list != nil && (!hasKept || !equalutil.JSONEqual(list, kept)) {
				dropped = append(dropped, fmt.Sprintf("doc%d.yaml", i))
			}
		}

		if hasKept {
			require.Falsef(t, moved, "%s: a path moved but x-servers was kept", name)
			for _, c := range cases {
				if c.paths {
					require.Truef(t, equalutil.JSONEqual(c.serversList(), kept), "%s: x-servers %v is not %s's", name, kept, c)
				}
			}
		} else {
			require.Falsef(t, anyServed && allAgree && !moved, "%s: every document with paths agreed and nothing moved, yet x-servers was dropped", name)
		}

		warnings := result.StructuredWarnings.ByCategory(WarnServersExtensionDropped).Strings()
		if len(dropped) == 0 {
			require.Emptyf(t, warnings, "%s", name)
		} else {
			require.Equalf(t, serversDropped(strings.Join(dropped, ", ")), warnings, "%s", name)
		}
	}
	t.Logf("%d combinations, %d joined", len(combinations), joins)
}

// firstServed returns the position of the first case with paths, or 0.
func firstServed(cases []serversCase) int {
	for i, c := range cases {
		if c.paths {
			return i
		}
	}
	return 0
}

func nilIfEmpty(s []string) []string {
	if len(s) == 0 {
		return nil
	}
	return s
}

// bigExtension builds a value that is costly to copy and free to compare.
func bigExtension() []any {
	big := make([]any, 2000)
	for i := range big {
		big[i] = map[string]any{"name": "entry"}
	}
	return big
}

func TestJoinExtensionPlacesOnlyTheValueItAdds(t *testing.T) {
	join := func(secondExtra map[string]any) func() {
		return func() {
			docs := []parser.ParseResult{
				{Document: &parser.OAS3Document{OpenAPI: "3.1.0", Info: &parser.Info{Title: "A", Version: "1"},
					Extra: map[string]any{"x-big": bigExtension()}, OASVersion: parser.OASVersion310},
					SourcePath: "first.yaml", Version: "3.1.0", OASVersion: parser.OASVersion310},
				{Document: &parser.OAS3Document{OpenAPI: "3.1.0", Info: &parser.Info{Title: "B", Version: "1"},
					Extra: secondExtra, OASVersion: parser.OASVersion310},
					SourcePath: "second.yaml", Version: "3.1.0", OASVersion: parser.OASVersion310},
			}
			_, err := New(DefaultConfig()).JoinParsed(docs)
			require.NoError(t, err)
		}
	}
	equal := map[string]any{"x-big": bigExtension()}
	added := map[string]any{"x-big": bigExtension(), "x-small": "one"}
	nothing := testing.AllocsPerRun(5, join(equal))
	one := testing.AllocsPerRun(5, join(added))
	assert.LessOrEqual(t, one-nothing, 10.0, "placing one small key beside an equal large one copies only that key")

	left, right := bigExtension(), bigExtension()
	compare := testing.AllocsPerRun(5, func() { equalutil.JSONEqual(left, right) })
	absent := testing.AllocsPerRun(5, join(nil))
	assert.LessOrEqual(t, nothing-absent, compare+10, "an equal key costs its comparison and is not copied")
}

// A later document with a 3.2 $self, joined onto a first document of 3.0 or 3.1,
// is dropped, since the joined document's version has no $self.
func TestJoinSelfFollowsTheJoinedVersion(t *testing.T) {
	first := parseNamed(t, "first.yaml", `openapi: 3.0.3
$self: https://a.example.com/api
info:
  title: First
  version: 1.0.0
paths: {}
`)
	t.Run("same version", func(t *testing.T) {
		second := parseNamed(t, "second.yaml", `openapi: 3.0.3
info:
  title: Second
  version: 1.0.0
paths: {}
`)
		result, err := joinWith(StrategyAcceptLeft, first, second)
		require.NoError(t, err)
		joined := result.Document.(*parser.OAS3Document)
		assert.Empty(t, joined.Self)
		assert.Nil(t, joined.Extra)
		assert.Empty(t, result.StructuredWarnings.ByCategory(WarnSelfDropped))
	})
	t.Run("3.2 later document", func(t *testing.T) {
		second := parseNamed(t, "second.yaml", `openapi: 3.2.0
$self: https://b.example.com/api
info:
  title: Second
  version: 1.0.0
paths: {}
`)
		result, err := joinWith(StrategyAcceptLeft, first, second)
		require.NoError(t, err)
		assert.Empty(t, result.Document.(*parser.OAS3Document).Self)
		assert.Equal(t, []string{"$self 'https://b.example.com/api' of second.yaml dropped: the joined document declares " +
			"OpenAPI 3.0.3, which has no $self (introduced in OpenAPI 3.2.0), and relative references in second.yaml " +
			"were written against the one dropped"},
			result.StructuredWarnings.ByCategory(WarnSelfDropped).Strings())
	})
}

func TestJoinZeroConfigFailsOnEveryCollision(t *testing.T) {
	t.Run("two paths", func(t *testing.T) {
		spec := func(title string) string {
			return `openapi: 3.1.0
info:
  title: ` + title + `
  version: 1.0.0
paths:
  /a:
    get:
      responses:
        '200':
          description: ok
  /b:
    get:
      responses:
        '200':
          description: ok
`
		}
		_, err := New(JoinerConfig{}).JoinParsed([]parser.ParseResult{
			parseNamed(t, "first.yaml", spec("First")), parseNamed(t, "second.yaml", spec("Second")),
		})
		var collisions *CollisionsError
		require.ErrorAs(t, err, &collisions)
		require.Len(t, collisions.Collisions, 2)
		assert.Equal(t, "joiner: 2 collisions in paths:\n"+
			"  '/a'\n"+
			"  '/b'\n"+
			"  First defined in:  first.yaml\n"+
			"  Also defined in:   second.yaml\n"+
			"  Strategy: fail (set --path-strategy to 'accept-left' or 'accept-right' to resolve)",
			err.Error())
	})
	tests := []struct {
		name   string
		first  string
		second string
		want   string
	}{
		{
			name: "webhook",
			first: `openapi: 3.1.0
info:
  title: First
  version: 1.0.0
webhooks:
  ping:
    post:
      responses:
        '200':
          description: ok
`,
			second: `openapi: 3.1.0
info:
  title: Second
  version: 1.0.0
webhooks:
  ping:
    post:
      responses:
        '204':
          description: none
`,
			want: "joiner: collision in webhooks: 'ping'\n" +
				"  First defined in:  first.yaml at webhooks.ping\n" +
				"  Also defined in:   second.yaml at webhooks.ping\n" +
				"  Strategy: fail (set --path-strategy to 'accept-left' or 'accept-right' to resolve)",
		},
		{
			name: "OAS 2.0 definition",
			first: `swagger: '2.0'
info:
  title: First
  version: 1.0.0
paths: {}
definitions:
  Pet:
    type: object
`,
			second: `swagger: '2.0'
info:
  title: Second
  version: 1.0.0
paths: {}
definitions:
  Pet:
    type: string
`,
			want: "joiner: collision in definitions: 'Pet'\n" +
				"  First defined in:  first.yaml at definitions.Pet\n" +
				"  Also defined in:   second.yaml at definitions.Pet\n" +
				"  Strategy: fail (set --schema-strategy to 'accept-left' or 'accept-right' to resolve)",
		},
		{
			name: "OAS 2.0 path",
			first: `swagger: '2.0'
info:
  title: First
  version: 1.0.0
paths:
  /pets:
    get:
      responses:
        '200':
          description: ok
`,
			second: `swagger: '2.0'
info:
  title: Second
  version: 1.0.0
paths:
  /pets:
    post:
      responses:
        '201':
          description: created
`,
			want: "joiner: collision in paths: '/pets'\n" +
				"  First defined in:  first.yaml at paths./pets\n" +
				"  Also defined in:   second.yaml at paths./pets\n" +
				"  Strategy: fail (set --path-strategy to 'accept-left' or 'accept-right' to resolve)",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := New(JoinerConfig{}).JoinParsed([]parser.ParseResult{
				parseNamed(t, "first.yaml", tt.first), parseNamed(t, "second.yaml", tt.second),
			})
			var collision *CollisionError
			require.ErrorAs(t, err, &collision)
			assert.Equal(t, tt.want, err.Error())
		})
	}
}

// A handler that errs falls back to the configured strategy, which a
// configuration naming none makes StrategyFailOnCollision.
func TestJoinZeroConfigHandlerSeesFail(t *testing.T) {
	spec := func(title, kind string) string {
		return `openapi: 3.1.0
info:
  title: ` + title + `
  version: 1.0.0
paths: {}
components:
  schemas:
    Pet:
      type: ` + kind + `
`
	}
	var configured []CollisionStrategy
	j := New(JoinerConfig{})
	j.collisionHandler = func(c CollisionContext) (CollisionResolution, error) {
		configured = append(configured, c.ConfiguredStrategy)
		return CollisionResolution{}, errors.New("boom")
	}
	_, err := j.JoinParsed([]parser.ParseResult{
		parseNamed(t, "first.yaml", spec("First", "object")), parseNamed(t, "second.yaml", spec("Second", "string")),
	})
	var collision *CollisionError
	require.ErrorAs(t, err, &collision)
	assert.Equal(t, []CollisionStrategy{StrategyFailOnCollision}, configured)
}
