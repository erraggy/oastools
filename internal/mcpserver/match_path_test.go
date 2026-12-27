package mcpserver

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// matchByDefinition states what the two wildcards mean, trying every split.
func matchByDefinition(path, pattern []string) bool {
	switch {
	case len(pattern) == 0:
		return len(path) == 0
	case pattern[0] == "**":
		return matchByDefinition(path, pattern[1:]) || len(path) > 0 && matchByDefinition(path[1:], pattern)
	case len(path) == 0:
		return false
	default:
		return (pattern[0] == "*" || pattern[0] == path[0]) && matchByDefinition(path[1:], pattern[1:])
	}
}

// sequences returns every sequence over alphabet of length at most n.
func sequences(alphabet []string, n int) [][]string {
	all := [][]string{nil}
	if n == 0 {
		return all
	}
	for _, shorter := range sequences(alphabet, n-1) {
		for _, a := range alphabet {
			all = append(all, append([]string{a}, shorter...))
		}
	}
	return all
}

func TestMatchPathPartsAgreesWithTheDefinition(t *testing.T) {
	paths := sequences([]string{"a", "b"}, 5)
	for _, pattern := range sequences([]string{"a", "b", "*", "**"}, 5) {
		for _, path := range paths {
			require.Equal(t, matchByDefinition(path, pattern), matchPathParts(path, pattern),
				"path %q pattern %q", strings.Join(path, "/"), strings.Join(pattern, "/"))
		}
	}
}

// Trying every split of this pattern would not finish.
func TestMatchPathPartsRepeatedDoubleStar(t *testing.T) {
	path := slices.Repeat([]string{"a"}, 200)
	pattern := append(slices.Repeat([]string{"**", "a"}, 100), "nope")
	assert.False(t, matchPathParts(path, pattern))
	assert.True(t, matchPathParts(path, pattern[:len(pattern)-1]))
}

// matchWalkPath asks a new walkPathMatcher about one path template.
func matchWalkPath(pathTemplate, pattern string) bool {
	return walkPathMatcher(pattern)(pathTemplate)
}

func TestWalkPathMatcherSegments(t *testing.T) {
	tests := []struct {
		path, pattern string
		want          bool
	}{
		{"/pets/", "/pets/*", true},
		{"/pets", "/pets/*", false},
		{"/pets/", "/pets", false},
		{"/pets", "/pets/", false},
		{"/pets/", "/pets/", true},
		{"/pets/", "/pets/**", true},
		{"/a//b", "/a/*/b", true},
		{"/a//b", "/*/b", false},
		{"/a//b", "/a//b", true},
		{"/a//b", "/a/**/b", true},
		{"/a/b", "/a//b", false},
		{"/a/b/c", "*/a/b/c", true},
		{"/a/b/c", "/*/b/c", true},
		{"/a/b/c", "/a/*/c", true},
		{"/a/b/c", "/a/b/*", true},
		{"/a/b/c", "*/*/*/*", true},
		{"/a/b/c", "*/*/*", false},
		{"/a/b/c", "/*/x/c", false},
		{"/pets", "/p*", false},
		{"newPet", "*", true},
		{"/pets", "*", false},
		{"", "*", true},
		{"", "**", true},
		{"", "/*", false},
		{"", "", true},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, matchWalkPath(tt.path, tt.pattern), "path %q pattern %q", tt.path, tt.pattern)
	}
}
