package jsonpath

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// filterDoc holds an object for each way a, b and c can be true, named after
// those that are.
func filterDoc() map[string]any {
	items := map[string]any{}
	for i := range 8 {
		name, item := "", map[string]any{}
		for bit, field := range []string{"a", "b", "c"} {
			on := i&(1<<bit) != 0
			item[field] = on
			if on {
				name += field
			}
		}
		item["name"] = name
		items["item"+name] = item
	}
	return map[string]any{"items": items}
}

func selectedNames(t *testing.T, filter string, doc any) []string {
	t.Helper()
	path, err := Parse("$.items[?" + filter + "]")
	require.NoError(t, err, filter)
	matches := path.Get(doc)
	names := make([]string, 0, len(matches))
	for _, match := range matches {
		names = append(names, match.(map[string]any)["name"].(string))
	}
	return names
}

func TestFilterPrecedenceAndGrouping(t *testing.T) {
	const a, b, c = "@.a == true", "@.b == true", "@.c == true"
	aOrBC := []string{"a", "ab", "ac", "abc", "bc"}
	tests := map[string][]string{
		a + " || " + b + " && " + c:                     aOrBC,
		b + " && " + c + " || " + a:                     aOrBC,
		a + "||" + b + "&&" + c:                         aOrBC,
		a + " || (" + b + " && " + c + ")":              aOrBC,
		"(" + a + " || " + b + " && " + c + ")":         aOrBC,
		"(" + a + " || " + b + ") && " + c:              {"ac", "bc", "abc"},
		c + " && (" + a + " || " + b + ")":              {"ac", "bc", "abc"},
		" ( ( " + a + " || " + b + " ) && " + c + " ) ": {"ac", "bc", "abc"},
		"(" + a + " && " + b + ")":                      {"ab", "abc"},
		"((" + a + "))":                                 {"a", "ab", "ac", "abc"},
		a + " && " + b + " || " + b + " && " + c:        {"ab", "abc", "bc"},
	}
	for filter, want := range tests {
		assert.ElementsMatch(t, want, selectedNames(t, filter, filterDoc()), filter)
	}
}

func TestFilterParenthesesMustMatch(t *testing.T) {
	for filter, want := range map[string]string{
		"(@.a == true":                  "expected ')' at position 21 to close the '(' at position 9",
		"((@.a == true)":                "expected ')'",
		"(@.a == true || @.b == true":   "expected ')'",
		"@.a == true && (@.b == true":   "expected ')'",
		"@.a == true)":                  "expected ']'",
		"(@.a == true))":                "expected ']'",
		"()":                            "expected '@.'",
		"@.a == true &&":                "expected '@.'",
		"@.a == true || || @.b == true": "expected '@.'",
		strings.Repeat("(", 1_000_000):  "more than 100 nested '('",
		strings.Repeat("(", 101) + "@.a == 1" + strings.Repeat(")", 101): "more than 100 nested '('",
	} {
		_, err := Parse("$.items[?" + filter + "]")
		assert.ErrorContains(t, err, want, "%.60s", filter)
	}

	_, err := Parse("$.items[?" + strings.Repeat("(", 100) + "@.a == 1" + strings.Repeat(")", 100) + "]")
	assert.NoError(t, err)
}

// A member that is not there is not the value null (RFC 9535 section 2.3.5.2.2).
func TestFilterTellsAMissingMemberFromNull(t *testing.T) {
	doc := map[string]any{"items": []any{
		map[string]any{"name": "missing"},
		map[string]any{"name": "null", "x": nil},
		map[string]any{"name": "one", "x": 1},
	}}
	for filter, want := range map[string][]string{
		"@.x == null": {"null"},
		"@.x <= null": {"null"},
		"@.x >= null": {"null"},
		"@.x < null":  {},
		"@.x != null": {"missing", "one"},
		"@.x == 1":    {"one"},
		"@.x != 1":    {"missing", "null"},
		"@.x < 2":     {"one"},
	} {
		assert.ElementsMatch(t, want, selectedNames(t, filter, doc), filter)
	}

	// What is no object has no member either.
	path, err := Parse("$.items[?@.x == null]")
	require.NoError(t, err)
	assert.Empty(t, path.Get(map[string]any{"items": []any{"text", 1, []any{}}}))
}

// A name by itself asks whether the member is there, whatever its value (RFC
// 9535 section 2.3.5.2.1).
func TestFilterTestsWhetherAMemberIsThere(t *testing.T) {
	doc := map[string]any{"items": []any{
		map[string]any{"name": "missing"},
		map[string]any{"name": "null", "x-a": nil},
		map[string]any{"name": "false", "x-a": false, "b": 1},
		map[string]any{"name": "empty", "x-a": ""},
		map[string]any{"name": "object", "x-a": map[string]any{}, "b": 2},
	}}
	there := []string{"null", "false", "empty", "object"}
	for filter, want := range map[string][]string{
		"@.x-a":                         there,
		" @.x-a ":                       there,
		"(@.x-a)":                       there,
		"( @.x-a )":                     there,
		"!@.x-a":                        {"missing"},
		"! @.x-a":                       {"missing"},
		"(!@.x-a)":                      {"missing"},
		"@.x-a && @.x-a != null":        {"false", "empty", "object"},
		"@.x-a&&@.b":                    {"false", "object"},
		"@.x-a && !@.b":                 {"null", "empty"},
		"!@.x-a || @.b == 2":            {"missing", "object"},
		"@.b||!@.x-a":                   {"missing", "false", "object"},
		"(@.b || !@.x-a) && @.b":        {"false", "object"},
		"@.b == 1 || @.x-a && !@.b":     {"null", "false", "empty"},
		"@.none":                        {},
		"!@.none && @.x-a == null":      {"null"},
		"!@.x-a && (!@.b || @.b == 12)": {"missing"},
	} {
		assert.ElementsMatch(t, want, selectedNames(t, filter, doc), filter)
	}
}

// What is no object has no member.
func TestFilterExistenceOfAMemberOfAScalar(t *testing.T) {
	doc := map[string]any{"items": []any{"text", 1, nil, []any{"x"}}}
	for filter, want := range map[string]int{"@.x": 0, "!@.x": 4} {
		path, err := Parse("$.items[?" + filter + "]")
		require.NoError(t, err, filter)
		assert.Len(t, path.Get(doc), want, filter)
	}
}

// What follows a name has to be a comparison or the end of the condition, so
// that a mistyped comparison is never taken for an existence test.
func TestFilterExistenceRefusesAMistypedComparison(t *testing.T) {
	for filter, want := range map[string]string{
		"@.x = 1":         "expected operator in filter at position 13",
		"@.x 1":           "expected operator",
		"@.x.y":           "expected operator",
		"@.x & @.y":       "expected operator",
		"@.x | @.y":       "expected operator",
		"@.x ! @.y":       "expected operator",
		"@.x ==":          "unexpected character",
		".x":              "expected '@.' in filter expression at position 9",
		"!.x":             "expected '@.'",
		"!":               "expected '@.'",
		"!@.x == 1":       "'!' at position 9 applies to a name alone, not to a comparison",
		"!@.x=1":          "expected operator",
		"!!@.x":           "expected '@.'",
		"!(@.x)":          "'!' at position 9 is not supported before '('",
		"@.a && ! (@.x)":  "'!' at position 16 is not supported before '('",
		"!@.":             "expected field name",
		"(@.x":            "expected ')'",
		"@.x)":            "expected ']'",
		"@.x && ":         "expected '@.'",
		"@.x @.y":         "expected operator",
		"!@.x != null":    "applies to a name alone",
		"!@.x && !@.y< 1": "'!' at position 17 applies to a name alone",
	} {
		_, err := Parse("$.items[?" + filter + "]")
		assert.ErrorContains(t, err, want, filter)
	}

	for _, unclosed := range []string{"$.items[?@.x", "$.items[?!@.x", "$.items[?@.x "} {
		_, err := Parse(unclosed)
		assert.ErrorContains(t, err, "expected ']'", unclosed)
	}
}
