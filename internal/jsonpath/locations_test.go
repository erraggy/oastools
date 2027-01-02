package jsonpath

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func locationsDoc() map[string]any {
	return map[string]any{
		"info": map[string]any{"title": "t", "it's \\ a\n\x0bkey": true},
		"paths": map[string]any{
			"/b": map[string]any{"get": map[string]any{"deprecated": true, "tags": []any{"x", "y"}}},
			"/a": map[string]any{
				"get":  map[string]any{"deprecated": false, "tags": []any{"x"}},
				"post": map[string]any{"deprecated": true},
			},
		},
		"servers": []any{map[string]any{"url": "one"}, map[string]any{"url": "two"}, map[string]any{}},
	}
}

func TestLocations(t *testing.T) {
	for expr, want := range map[string][]string{
		"$":                                 {"$"},
		"$.info.title":                      {"$['info']['title']"},
		"$.info.none":                       nil,
		"$.info['title'].x":                 nil,
		"$.servers[0]":                      {"$['servers'][0]"},
		"$.servers[-1]":                     {"$['servers'][2]"},
		"$.servers[3]":                      nil,
		"$.servers.*.url":                   {"$['servers'][0]['url']", "$['servers'][1]['url']"},
		"$.paths.*.get":                     {"$['paths']['/a']['get']", "$['paths']['/b']['get']"},
		"$.info['it\\'s \\\\ a\\n\x0bkey']": {`$['info']['it\'s \\ a\n\u000bkey']`},
		"$.paths.*[?@.deprecated == true]":  {"$['paths']['/a']['post']", "$['paths']['/b']['get']"},
		"$.servers[?@.url == 'two']":        {"$['servers'][1]"},
		"$..url":                            {"$['servers'][0]['url']", "$['servers'][1]['url']"},
		"$..tags[0]":                        {"$['paths']['/a']['get']['tags'][0]", "$['paths']['/b']['get']['tags'][0]"},
		"$..[?@.deprecated == true].tags":   {"$['paths']['/b']['get']['tags']"},
	} {
		path, err := Parse(expr)
		require.NoError(t, err, expr)
		assert.Equal(t, want, path.Locations(locationsDoc(), 10, math.MaxInt), expr)
	}
}

// Every location leads to one node, and together they lead to what Get returns.
func TestLocationsAgreeWithGet(t *testing.T) {
	doc := locationsDoc()
	delete(doc["info"].(map[string]any), "it's \\ a\n\x0bkey") // \u escapes cannot be parsed here
	for _, expr := range []string{
		"$", "$.*", "$.*.*", "$..*", "$..", "$..get", "$..tags.*", "$..get..*", "$..*..tags", "$..*..*.tags",
		"$..[?@.deprecated == true]", "$..[0]", "$.servers[-3].url",
	} {
		path, err := Parse(expr)
		require.NoError(t, err, expr)

		locations := path.Locations(doc, math.MaxInt, math.MaxInt)
		located := make([]any, 0, len(locations))
		seen := map[string]bool{}
		for _, location := range locations {
			assert.False(t, seen[location], "%s lists %s twice", expr, location)
			seen[location] = true
			at, err := Parse(location)
			require.NoError(t, err, location)
			nodes := at.Get(doc)
			require.Len(t, nodes, 1, location)
			located = append(located, nodes[0])
		}
		got := path.Get(doc)
		for _, node := range got {
			assert.Contains(t, located, node, expr)
		}
		for _, node := range located {
			assert.Contains(t, got, node, expr)
		}
	}
}

func TestLocationsStopAtTheLimit(t *testing.T) {
	path, err := Parse("$..*")
	require.NoError(t, err)
	assert.Equal(t, []string{"$['info']", "$['paths']", "$['servers']"}, path.Locations(locationsDoc(), 3, math.MaxInt))
	assert.Empty(t, path.Locations(locationsDoc(), 0, math.MaxInt))

	first := len("$['info']")
	assert.Equal(t, []string{"$['info']", "$['paths']"}, path.Locations(locationsDoc(), 3, first+1))
	assert.Equal(t, []string{"$['info']"}, path.Locations(locationsDoc(), 3, first))
	assert.Empty(t, path.Locations(locationsDoc(), 3, 0))
}

// Chained descents, and containers that a document built in Go shares, would
// otherwise be searched once per route to them.
func TestLocationsSearchAContainerOnce(t *testing.T) {
	shared := map[string]any{"x": 1}
	for range 60 {
		shared = map[string]any{"a": shared, "b": []any{shared}}
	}
	path, err := Parse("$..*..*..none")
	require.NoError(t, err)
	assert.Empty(t, path.Locations(shared, 10, math.MaxInt))
}

// A document read from a file is a tree, so one descent over it remembers nothing.
func TestLocationsRememberNoContainerOfATree(t *testing.T) {
	doc := make([]any, 20_000)
	for i := range doc {
		doc[i] = []any{i}
	}
	path, err := Parse("$..none")
	require.NoError(t, err)
	l := &locator{segments: path.segments, limit: 10, room: math.MaxInt}
	l.match(doc, 1)
	assert.Empty(t, l.descents)
}
