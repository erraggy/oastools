package generator

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// A requirement naming several schemes is a map, and the output must not follow
// its iteration order.
func TestSecurityEnforceOutputIsStable(t *testing.T) {
	schemes := map[string]any{}
	requirement := map[string]any{}
	for _, name := range []string{"a", "b", "c", "d", "e", "f", "g", "h"} {
		schemes[name] = map[string]any{"type": "apiKey", "in": "header", "name": "X-" + name}
		requirement[name] = []any{}
	}
	op := func(id string) map[string]any {
		return map[string]any{"get": map[string]any{
			"operationId": id, "tags": []any{id},
			"security":  []any{requirement},
			"responses": map[string]any{"200": map[string]any{"description": "ok"}},
		}}
	}
	parsed := parseDoc(t, map[string]any{
		"openapi":    "3.0.3",
		"info":       map[string]any{"title": "t", "version": "1"},
		"security":   []any{requirement},
		"paths":      map[string]any{"/a": op("a"), "/b": op("b")},
		"components": map[string]any{"securitySchemes": schemes},
	})
	require.Empty(t, parsed.Errors)

	for _, split := range []bool{false, true} {
		var first map[string]string
		for range 10 {
			opts := []Option{WithParsed(*parsed), WithPackageName("api"), WithClient(true), WithSecurityEnforce(true)}
			if split {
				opts = append(opts, WithMaxOperationsPerFile(1), WithSplitByTag(true))
			}
			result, err := GenerateWithOptions(opts...)
			require.NoError(t, err)
			got := map[string]string{}
			for _, f := range result.Files {
				if strings.HasPrefix(f.Name, "security_enforce") {
					got[f.Name] = string(f.Content)
				}
			}
			require.NotEmpty(t, got)
			if first == nil {
				first = got
				continue
			}
			require.Equal(t, first, got, "split=%v", split)
		}
	}
}
