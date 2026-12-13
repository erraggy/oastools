package serverurl

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

func TestFromExtension(t *testing.T) {
	t.Run("a list the converter writes", func(t *testing.T) {
		servers, ok := FromExtension([]any{
			map[string]any{"url": "https://a.example.com/v1", "description": "a", "name": "A", "x-weight": 1},
			map[string]any{"url": "https://{region}.example.com", "variables": map[string]any{
				"region": map[string]any{"default": "eu", "enum": []any{"eu", "us"}, "description": "where", "x-v": true},
			}},
			map[string]any{"url": "/{v}", "variables": map[string]any{"v": map[string]any{}}},
		})
		require.True(t, ok)
		assert.Equal(t, []*parser.Server{
			{URL: "https://a.example.com/v1", Description: "a", Name: "A", Extra: map[string]any{"x-weight": 1}},
			{URL: "https://{region}.example.com", Variables: map[string]parser.ServerVariable{
				"region": {Default: "eu", Enum: []string{"eu", "us"}, Description: "where", Extra: map[string]any{"x-v": true}},
			}},
			{URL: "/{v}", Variables: map[string]parser.ServerVariable{"v": {DefaultAbsent: true}}},
		}, servers)
	})

	refused := map[string]any{
		"not a list":                          "https://a.example.com",
		"an empty list":                       []any{},
		"an entry not an object":              []any{"https://a.example.com"},
		"no url":                              []any{map[string]any{"description": "a"}},
		"a url not a string":                  []any{map[string]any{"url": 5}},
		"a description not a string":          []any{map[string]any{"url": "/", "description": 5}},
		"a name not a string":                 []any{map[string]any{"url": "/", "name": 5}},
		"variables not an object":             []any{map[string]any{"url": "/", "variables": []any{}}},
		"a variable not an object":            []any{map[string]any{"url": "/", "variables": map[string]any{"v": "x"}}},
		"a default not a string":              []any{map[string]any{"url": "/", "variables": map[string]any{"v": map[string]any{"default": 1}}}},
		"a variable description not a string": []any{map[string]any{"url": "/", "variables": map[string]any{"v": map[string]any{"description": 1}}}},
		"an enum not a list":                  []any{map[string]any{"url": "/", "variables": map[string]any{"v": map[string]any{"enum": "a"}}}},
		"an enum value not a string":          []any{map[string]any{"url": "/", "variables": map[string]any{"v": map[string]any{"enum": []any{1}}}}},
	}
	for name, value := range refused {
		t.Run(name, func(t *testing.T) {
			_, ok := FromExtension(value)
			assert.False(t, ok)
		})
	}
}
