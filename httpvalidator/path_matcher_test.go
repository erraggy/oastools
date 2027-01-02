package httpvalidator

import (
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// =============================================================================
// NewPathMatcher Tests
// =============================================================================

func TestNewPathMatcher(t *testing.T) {
	t.Run("creates matcher for simple path", func(t *testing.T) {
		pm, err := NewPathMatcher("/pets")
		require.NoError(t, err)
		assert.Equal(t, "/pets", pm.Template())
		assert.Empty(t, pm.ParamNames())
	})

	t.Run("creates matcher for path with single parameter", func(t *testing.T) {
		pm, err := NewPathMatcher("/pets/{petId}")
		require.NoError(t, err)
		assert.Equal(t, "/pets/{petId}", pm.Template())
		assert.Equal(t, []string{"petId"}, pm.ParamNames())
	})

	t.Run("creates matcher for path with multiple parameters", func(t *testing.T) {
		pm, err := NewPathMatcher("/users/{userId}/posts/{postId}")
		require.NoError(t, err)
		assert.Equal(t, []string{"userId", "postId"}, pm.ParamNames())
	})

	t.Run("errors on empty template", func(t *testing.T) {
		_, err := NewPathMatcher("")
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "cannot be empty")
	})

	t.Run("errors on unclosed brace", func(t *testing.T) {
		_, err := NewPathMatcher("/pets/{petId")
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "unclosed")
	})

	t.Run("errors on empty parameter name", func(t *testing.T) {
		_, err := NewPathMatcher("/pets/{}")
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "empty path parameter")
	})

	t.Run("errors on duplicate parameter names", func(t *testing.T) {
		_, err := NewPathMatcher("/users/{id}/posts/{id}")
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "duplicate")
	})

	t.Run("escapes regex special characters", func(t *testing.T) {
		// Test that special regex chars in paths are properly escaped
		pm, err := NewPathMatcher("/api.v1/users")
		require.NoError(t, err)

		matched, _ := pm.Match("/api.v1/users")
		assert.True(t, matched)

		// The dot should be escaped, not match any char
		matched, _ = pm.Match("/apiXv1/users")
		assert.False(t, matched)
	})

	t.Run("handles path with special chars", func(t *testing.T) {
		pm, err := NewPathMatcher("/api+beta/items")
		require.NoError(t, err)

		matched, _ := pm.Match("/api+beta/items")
		assert.True(t, matched)
	})
}

// =============================================================================
// PathMatcher.Match Tests
// =============================================================================

func TestPathMatcher_Match(t *testing.T) {
	t.Run("matches exact path", func(t *testing.T) {
		pm, _ := NewPathMatcher("/pets")
		matched, params := pm.Match("/pets")

		assert.True(t, matched)
		assert.Empty(t, params)
	})

	// OAS 3.2.1 spells this out: a template variable's value cannot contain a
	// forward slash, so /foo/{bar} cannot match /foo/alpha/beta.
	t.Run("a template variable never matches a value containing a slash", func(t *testing.T) {
		pm, _ := NewPathMatcher("/foo/{bar}")
		matched, _ := pm.Match("/foo/alpha/beta")

		assert.False(t, matched)
	})

	t.Run("extracts single parameter", func(t *testing.T) {
		pm, _ := NewPathMatcher("/pets/{petId}")
		matched, params := pm.Match("/pets/123")

		assert.True(t, matched)
		assert.Equal(t, "123", params["petId"])
	})

	t.Run("extracts multiple parameters", func(t *testing.T) {
		pm, _ := NewPathMatcher("/users/{userId}/posts/{postId}")
		matched, params := pm.Match("/users/42/posts/99")

		assert.True(t, matched)
		assert.Equal(t, "42", params["userId"])
		assert.Equal(t, "99", params["postId"])
	})

	t.Run("does not match different path", func(t *testing.T) {
		pm, _ := NewPathMatcher("/pets")
		matched, _ := pm.Match("/users")

		assert.False(t, matched)
	})

	t.Run("does not match path with extra segments", func(t *testing.T) {
		pm, _ := NewPathMatcher("/pets")
		matched, _ := pm.Match("/pets/123")

		assert.False(t, matched)
	})

	t.Run("does not match shorter path", func(t *testing.T) {
		pm, _ := NewPathMatcher("/pets/{petId}")
		matched, _ := pm.Match("/pets")

		assert.False(t, matched)
	})

	t.Run("parameters cannot contain slashes", func(t *testing.T) {
		pm, _ := NewPathMatcher("/files/{path}")
		matched, _ := pm.Match("/files/dir/file.txt")

		assert.False(t, matched, "parameter should not match slashes")
	})

	t.Run("handles URL-encoded values", func(t *testing.T) {
		pm, _ := NewPathMatcher("/search/{query}")
		matched, params := pm.Match("/search/hello%20world")

		assert.True(t, matched)
		assert.Equal(t, "hello%20world", params["query"])
	})
}

// =============================================================================
// PathMatcher Getters Tests
// =============================================================================

func TestPathMatcher_Template(t *testing.T) {
	pm, _ := NewPathMatcher("/users/{id}/profile")
	assert.Equal(t, "/users/{id}/profile", pm.Template())
}

func TestPathMatcher_ParamNames(t *testing.T) {
	pm, _ := NewPathMatcher("/users/{userId}/posts/{postId}/comments/{commentId}")
	assert.Equal(t, []string{"userId", "postId", "commentId"}, pm.ParamNames())
}

// =============================================================================
// PathMatcherSet Tests
// =============================================================================

func TestNewPathMatcherSet(t *testing.T) {
	t.Run("creates set from templates", func(t *testing.T) {
		pms, err := NewPathMatcherSet([]string{"/pets", "/pets/{petId}"})
		require.NoError(t, err)

		templates := pms.Templates()
		assert.Len(t, templates, 2)
		assert.Contains(t, templates, "/pets")
		assert.Contains(t, templates, "/pets/{petId}")
	})

	t.Run("errors on invalid template", func(t *testing.T) {
		_, err := NewPathMatcherSet([]string{"/pets", "/pets/{unclosed"})
		assert.Error(t, err)
	})

	t.Run("handles empty set", func(t *testing.T) {
		pms, err := NewPathMatcherSet([]string{})
		require.NoError(t, err)
		assert.Empty(t, pms.Templates())
	})
}

func TestPathMatcherSet_Match(t *testing.T) {
	t.Run("matches exact path before parameterized", func(t *testing.T) {
		pms, _ := NewPathMatcherSet([]string{"/pets/{petId}", "/pets"})

		template, params, found := pms.Match("/pets")
		assert.True(t, found)
		assert.Equal(t, "/pets", template)
		assert.Empty(t, params)
	})

	t.Run("extracts parameters from parameterized path", func(t *testing.T) {
		pms, _ := NewPathMatcherSet([]string{"/pets", "/pets/{petId}"})

		template, params, found := pms.Match("/pets/123")
		assert.True(t, found)
		assert.Equal(t, "/pets/{petId}", template)
		assert.Equal(t, "123", params["petId"])
	})

	t.Run("returns not found for unknown path", func(t *testing.T) {
		pms, _ := NewPathMatcherSet([]string{"/pets"})

		template, params, found := pms.Match("/unknown")
		assert.False(t, found)
		assert.Empty(t, template)
		assert.Nil(t, params)
	})

	t.Run("prefers more specific paths", func(t *testing.T) {
		pms, _ := NewPathMatcherSet([]string{
			"/users/{id}",
			"/users/{id}/profile",
		})

		template, _, found := pms.Match("/users/123/profile")
		assert.True(t, found)
		assert.Equal(t, "/users/{id}/profile", template)
	})

	t.Run("longer exact matches win over shorter", func(t *testing.T) {
		pms, _ := NewPathMatcherSet([]string{
			"/api",
			"/api/v1",
			"/api/v1/users",
		})

		template, _, found := pms.Match("/api/v1/users")
		assert.True(t, found)
		assert.Equal(t, "/api/v1/users", template)
	})
}

func TestPathMatcherSet_Templates(t *testing.T) {
	templates := []string{"/a", "/b", "/c/{id}"}
	pms, _ := NewPathMatcherSet(templates)

	result := pms.Templates()
	assert.Len(t, result, 3)
	// All templates should be present, order may differ due to sorting
	for _, tmpl := range templates {
		assert.Contains(t, result, tmpl)
	}
}

// =============================================================================
// Specificity Tests
// =============================================================================

func TestPathMatcherSet_Specificity(t *testing.T) {
	t.Run("prefers exact over parameterized", func(t *testing.T) {
		pms, _ := NewPathMatcherSet([]string{
			"/{a}/{b}",
			"/users/{id}",
			"/users/admin",
		})

		template, _, found := pms.Match("/users/admin")
		assert.True(t, found)
		assert.Equal(t, "/users/admin", template, "exact path should match over parameterized")
	})

	t.Run("prefers less parameters", func(t *testing.T) {
		pms, _ := NewPathMatcherSet([]string{
			"/{a}/{b}/{c}",
			"/users/{id}/{action}",
			"/users/me/profile",
		})

		template, _, found := pms.Match("/users/me/profile")
		assert.True(t, found)
		assert.Equal(t, "/users/me/profile", template)
	})

	// The order of a router that searches a tree, such as chi, which is what runs
	// the operation.
	for _, tt := range []struct {
		path, first, second string
	}{
		{"/books/settings", "/books/{id}", "/{entity}/settings"},
		{"/a/b/a-long-literal", "/a/{x}/{y}", "/{x}/b/a-long-literal"},
		{"/v1/books/settings", "/v1/books/{id}", "/v1/{entity}/settings"},
		{"/a/b/c", "/{x}/b/{z}", "/{x}/{y}/c"},
		{"/jobs/7:stop", "/jobs/{id}:stop", "/jobs/{id}"},
		{"/jobs/job-7.json", "/jobs/job-{id}", "/jobs/{id}.json"},
		{"/a-b", "/{x}-b", "/{x}-{y}"},
		{"/ab", "/a{x}", "/{x}{y}"},
		{"/a.b-c", "/{x}-{y}", "/{x}.{y}"},
		{"/a.b-c/d", "/{x}-{y}/{z}", "/{x}.{y}/d"},
		{"/pets/1", "/pets/{a}", "/pets/{b}"},
		{"/files/a.txt", "/files/{name}.{ext}", "/files/{name}"},
		{"/reports/2024-05-06", "/reports/{year}-{month}-{day}", "/reports/{id}"},
	} {
		t.Run(tt.first+" before "+tt.second, func(t *testing.T) {
			for _, templates := range [][]string{{tt.first, tt.second}, {tt.second, tt.first}} {
				pms, err := NewPathMatcherSet(templates)
				require.NoError(t, err)
				for _, matcher := range pms.matchers {
					matched, _ := matcher.Match(tt.path)
					require.True(t, matched, "both fit the path")
				}
				template, _, found := pms.Match(tt.path)
				assert.True(t, found)
				assert.Equal(t, tt.first, template)
			}
		})
	}

	t.Run("alphabetical tiebreaker", func(t *testing.T) {
		pms, _ := NewPathMatcherSet([]string{
			"/pets/{a}",
			"/pets/{b}",
		})

		template, _, found := pms.Match("/pets/123")
		assert.True(t, found)
		// Should match one consistently (alphabetically first)
		assert.Equal(t, "/pets/{a}", template)
	})
}

// =============================================================================
// Edge Cases
// =============================================================================

func TestPathMatcher_EdgeCases(t *testing.T) {
	t.Run("root path", func(t *testing.T) {
		pm, err := NewPathMatcher("/")
		require.NoError(t, err)

		matched, _ := pm.Match("/")
		assert.True(t, matched)

		matched, _ = pm.Match("/anything")
		assert.False(t, matched)
	})

	t.Run("trailing slash matters", func(t *testing.T) {
		pm, err := NewPathMatcher("/pets/")
		require.NoError(t, err)

		matched, _ := pm.Match("/pets/")
		assert.True(t, matched)

		matched, _ = pm.Match("/pets")
		assert.False(t, matched)
	})

	t.Run("parameter at start", func(t *testing.T) {
		pm, err := NewPathMatcher("/{version}/api")
		require.NoError(t, err)

		matched, params := pm.Match("/v1/api")
		assert.True(t, matched)
		assert.Equal(t, "v1", params["version"])
	})

	t.Run("parameter at end", func(t *testing.T) {
		pm, err := NewPathMatcher("/files/{filename}")
		require.NoError(t, err)

		matched, params := pm.Match("/files/document.pdf")
		assert.True(t, matched)
		assert.Equal(t, "document.pdf", params["filename"])
	})

	t.Run("consecutive parameters", func(t *testing.T) {
		// This is unusual but valid OAS
		pm, err := NewPathMatcher("/a/{x}/{y}")
		require.NoError(t, err)

		matched, params := pm.Match("/a/1/2")
		assert.True(t, matched)
		assert.Equal(t, "1", params["x"])
		assert.Equal(t, "2", params["y"])
	})
}

func TestNewPathMatcherReadsALongSegmentOnce(t *testing.T) {
	cost := func(size int) uint64 {
		template := "/" + strings.Repeat("a", size)
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, err := NewPathMatcher(template)
		runtime.ReadMemStats(&after)
		require.NoError(t, err)
		return after.TotalAlloc - before.TotalAlloc
	}
	small, large := cost(20_000), cost(80_000)
	assert.Less(t, large, 6*small, "four times the text is about four times the memory, and sixteen times when each byte copies the segment")
}

func TestFitsInTree(t *testing.T) {
	for _, tt := range []struct {
		template, path string
		want           bool
		values         []string
	}{
		{"/files/{n}.json", "/files/a.json", true, []string{"a"}},
		{"/files/{n}.json", "/files/a.b.json", false, nil},
		{"/files/{n}.json", "/files/a", false, nil},
		{"/files/{n}.json", "/files/a/b.json", false, nil},
		{"/files/{n}:go", "/files/:go", true, []string{""}},
		{"/files/f-{n}", "/files/f-", false, nil},
		{"/files/f-{n}", "/files/f-1", true, []string{"1"}},
		{"/files/{n}", "/files/", false, nil},
		{"/{a}/b", "//b", true, []string{""}},
		{"/{a}/b", "/a/c", false, nil},
		{"/{a}/b", "/a/b/c", false, nil},
		{"/a/b", "/a", false, nil},
		{"/{a}.{b}", "/x.y.z", true, []string{"x", "y.z"}},
		{"/{a}-{b}/k", "/x-/k", true, []string{"x", ""}},
		{"/{a}-{b}", "/x-", false, nil},
		{"/{a}{b}", "/xyz", true, []string{"", "xyz"}},
		{"/{a}{b}", "/x{y", true, []string{"x", "{y"}},
		{"/{a}{b}.json", "/xyz.json", true, []string{"", "xyz"}},
	} {
		var values []string
		assert.Equal(t, tt.want, fitsInTree(tt.template, tt.path, &values), "%s %s", tt.template, tt.path)
		assert.Equal(t, tt.want, fitsInTree(tt.template, tt.path, nil), "%s %s", tt.template, tt.path)
		if tt.want {
			assert.Equal(t, tt.values, values, "%s %s", tt.template, tt.path)
		}
	}
}

func TestFirstInTree(t *testing.T) {
	for _, tt := range []struct {
		a, b           routeText
		aFirst, bFirst bool
	}{
		{routeText{"", "/files/a.json"}, routeText{"", "/files/{n}.json"}, true, false},
		{routeText{"", "/files/{n}.json"}, routeText{"", "/files/{n}"}, true, false},
		{routeText{"", "/files/{n}.json/x"}, routeText{"", "/files/{m}/x"}, true, false},
		{routeText{"", "/files/{n}.json"}, routeText{"", "/files/{m}.{ext}"}, true, false},
		{routeText{"", "/{a}/b"}, routeText{"", "/{b}/{c}"}, true, false},
		{routeText{"", "/{x}.json"}, routeText{"", "/{x}-{y}"}, false, false}, // the one added first
		{routeText{"", "/{x}"}, routeText{"", "/{y}"}, true, true},
		{routeText{"/v1", "/{x}"}, routeText{"", "/{v}/{x}"}, true, false},
		{routeText{"/v1", "/{x}"}, routeText{"", "/v1/{x}.json"}, false, true},
		// A base path is literal text whatever it holds.
		{routeText{"/a{b", "/{x}.json"}, routeText{"/a{b", "/{x}"}, true, false},
		{routeText{"/{b}", "/x"}, routeText{"", "/{b}/x"}, true, false},
	} {
		assert.Equal(t, tt.aFirst, firstInTree(tt.a, tt.b), "%v %v", tt.a, tt.b)
		assert.Equal(t, tt.bFirst, firstInTree(tt.b, tt.a), "%v %v", tt.b, tt.a)
	}
}
