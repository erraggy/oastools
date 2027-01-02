package differ

import (
	"strings"
	"testing"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/internal/equalutil"
	"github.com/erraggy/oastools/parser"
)

// diffTexts returns the type, path and message of each change between two
// documents.
func diffTexts(t *testing.T, source, target string) []string {
	t.Helper()
	parse := func(text string) parser.ParseResult {
		result, err := parser.ParseWithOptions(parser.WithBytes([]byte(text)))
		require.NoError(t, err)
		require.Empty(t, result.Errors)
		return *result
	}
	result, err := New().DiffParsed(parse(source), parse(target))
	require.NoError(t, err)
	texts := make([]string, 0, len(result.Changes))
	for _, change := range result.Changes {
		texts = append(texts, string(change.Type)+" "+change.Path+": "+change.Message)
	}
	return texts
}

// A number read from YAML and from JSON is one number, in an extension and in an
// enum.
func TestDiffReadsNumbersByValue(t *testing.T) {
	const fromYAML = `
openapi: 3.0.3
info: {title: t, version: "1", x-n: 1000000}
paths: {}
components:
  schemas:
    S: {enum: [1, 1000000, [1000000], {n: 1000000}], x-n: {list: [1000000]}}
`
	const fromJSON = `{
  "openapi": "3.0.3",
  "info": {"title": "t", "version": "1", "x-n": 1000000},
  "paths": {},
  "components": {"schemas": {"S": {
    "enum": [1, 1000000, [1000000], {"n": 1000000}],
    "x-n": {"list": [1000000]}
  }}}
}`
	const changed = `{
  "openapi": "3.0.3",
  "info": {"title": "t", "version": "1", "x-n": 1000001},
  "paths": {},
  "components": {"schemas": {"S": {
    "enum": [1, 1000000, [1000000], {"n": 1000000}, 2, 2.0],
    "x-n": {"list": [1000000]}
  }}}
}`
	assert.Empty(t, diffTexts(t, fromYAML, fromJSON))
	assert.Empty(t, diffTexts(t, fromJSON, fromYAML))
	assert.Equal(t, []string{
		`added document.components.schemas.S.enum: enum value "2" added`,
		`modified document.info.x-n: extension "x-n" modified`,
	}, diffTexts(t, fromYAML, changed))
}

// An extension that turns from a string into the number it spells has changed.
func TestDiffExtensionTellsAStringFromANumber(t *testing.T) {
	const text = `
openapi: 3.0.3
info: {title: t, version: "1", x-n: "1"}
paths: {}
`
	const number = `
openapi: 3.0.3
info: {title: t, version: "1", x-n: 1}
paths: {}
`
	want := []string{`modified document.info.x-n: extension "x-n" modified`}
	assert.Equal(t, want, diffTexts(t, text, number))
	assert.Equal(t, want, diffTexts(t, number, text))
}

// Most enums are the same on both sides, and comparing those costs nothing.
func TestDiffEqualEnumsDoesNotAllocate(t *testing.T) {
	fromYAML, fromJSON := []any{"a", "b", 1, 1000000}, []any{"a", "b", 1.0, 1000000.0}
	d, result := New(), &DiffResult{}
	assert.Zero(t, testing.AllocsPerRun(100, func() { d.diffEnumUnified(fromYAML, fromJSON, docpath.RouteOf("e"), result) }))
	assert.Empty(t, result.Changes)
}

// Neither the order of an enum nor a repeated member is a change.
func TestDiffEnumIgnoresOrderAndRepeats(t *testing.T) {
	result := &DiffResult{}
	New().diffEnumUnified([]any{"a", 1, "b"}, []any{"b", "a", 1.0, "a"}, docpath.RouteOf("e"), result)
	assert.Empty(t, result.Changes)
}

// The enum members "1" and 1 allow different values, and are written differently.
func TestDiffEnumTellsAStringFromANumber(t *testing.T) {
	const strings = `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    S: {enum: ["1", "true", "1"]}
`
	const others = `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    S: {enum: [1, "true"]}
`
	assert.Equal(t, []string{
		`added document.components.schemas.S.enum: enum value 1 added`,
		`removed document.components.schemas.S.enum: enum value "1" removed`,
	}, diffTexts(t, strings, others))
	assert.Equal(t, []string{
		`added document.components.schemas.S.enum: enum value "1" added`,
		`removed document.components.schemas.S.enum: enum value 1 removed`,
	}, diffTexts(t, others, strings))
}

// An enum member with no key, as a date in YAML is, is compared with each other
// such member.
func TestDiffEnumOfUnkeyedValues(t *testing.T) {
	type pair struct{ a, b int }
	result := &DiffResult{}
	New().diffEnumUnified([]any{pair{1, 2}, pair{1, 2}, pair{3, 4}}, []any{pair{3, 4}}, docpath.RouteOf("e"), result)
	require.Len(t, result.Changes, 1)
	assert.Equal(t, pair{1, 2}, result.Changes[0].OldValue)
}

// Two values the differ tells apart are never written the same, and a number or
// a bool keeps its quotes where no string reads like it.
func TestDiffEnumTextTellsValuesApart(t *testing.T) {
	for _, tc := range []struct {
		name           string
		source, target []any
		want           []string
	}{
		{"numbers alone", []any{1, 2.5, 1e-7}, []any{1000000.0}, []string{
			`enum value "1" removed`, `enum value "2.5" removed`, `enum value "0.0000001" removed`, `enum value "1000000" added`}},
		{"a string unlike the numbers", []any{"a"}, []any{1, true}, []string{
			`enum value "a" removed`, `enum value "1" added`, `enum value "true" added`}},
		{"a number and its text", []any{1000000.0, 2}, []any{"1000000", 2}, []string{
			`enum value 1000000 removed`, `enum value "1000000" added`}},
		{"a string on the side that keeps it", []any{"1"}, []any{"1", 1}, []string{`enum value 1 added`}},
		{"a bool and its text", []any{true}, []any{"true"}, []string{
			`enum value true removed`, `enum value "true" added`}},
		{"null and its text", []any{nil}, []any{"null"}, []string{
			`enum value null removed`, `enum value "null" added`}},
		{"null with no string beside it", []any{nil, 1}, []any{1}, []string{`enum value null removed`}},
		{"lists", []any{[]any{1, true}}, []any{[]any{"1", "true"}, []any{"1, true"}}, []string{
			`enum value [1, true] removed`, `enum value ["1", "true"] added`, `enum value ["1, true"] added`}},
		{"objects", []any{map[string]any{"b": 1000000.0, "a": nil}}, []any{map[string]any{"b": "1000000", "a": "null"}}, []string{
			`enum value {"a": null, "b": 1000000} removed`, `enum value {"a": "null", "b": "1000000"} added`}},
		{"large numbers", []any{float64(1 << 63)}, []any{uint64(9223372036854776000)}, []string{
			`enum value "9223372036854775808" removed`, `enum value "9223372036854776000" added`}},
		{"past every integer", []any{1e20}, []any{1e21}, []string{
			`enum value "100000000000000000000" removed`, `enum value "1000000000000000000000" added`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := &DiffResult{}
			New().diffEnumUnified(tc.source, tc.target, docpath.RouteOf("e"), result)
			messages := make([]string, len(result.Changes))
			for i, change := range result.Changes {
				messages[i] = change.Message
			}
			assert.Equal(t, tc.want, messages)
		})
	}
}

// A const is written by the same function as an enum member.
func TestDiffConstText(t *testing.T) {
	result := &DiffResult{}
	New().diffSchemaValuesUnified(&parser.Schema{Const: []any{1000000.0}}, &parser.Schema{Const: []any{"1000000"}}, docpath.RouteOf("s"), result)
	require.Len(t, result.Changes, 1)
	assert.Equal(t, `const changed from [1000000] to ["1000000"]`, result.Changes[0].Message)

	// These are two values, so they are written as two.
	result = &DiffResult{}
	New().diffSchemaValuesUnified(&parser.Schema{Const: float32(0.1)}, &parser.Schema{Const: 0.1}, docpath.RouteOf("s"), result)
	require.Len(t, result.Changes, 1)
	assert.Equal(t, `const changed from 0.10000000149011612 to 0.1`, result.Changes[0].Message)
}

// Whatever two members an enum holds, one text never stands for both.
func TestDiffEnumTextOfEveryPair(t *testing.T) {
	type named string
	values := []any{
		nil, true, false, 0, 1, 1.5, 1000000.0, int64(1<<53 + 1), float64(1 << 53), 1e21, 1e-7,
		"", "null", "true", "0", "1", "1.5", "1000000", `"1"`, "[1]", `{"a": 1}`, named("0"),
		[]any{}, []any{1}, []any{"1"}, []any{1, 1}, []any{"1, 1"}, []any{[]any{1}}, []any{nil},
		map[string]any{}, map[string]any{"a": 1}, map[string]any{"a": "1"}, map[string]any{"a": []any{1}},
	}
	for _, a := range values {
		for _, b := range values {
			result := &DiffResult{}
			New().diffEnumUnified([]any{a}, []any{b}, docpath.RouteOf("e"), result)
			if len(result.Changes) == 0 {
				assert.True(t, equalutil.JSONEqual(a, b), "%#v and %#v", a, b)
				continue
			}
			require.Len(t, result.Changes, 2)
			removed := strings.TrimSuffix(result.Changes[0].Message, " removed")
			added := strings.TrimSuffix(result.Changes[1].Message, " added")
			assert.NotEqual(t, removed, added, "%#v and %#v", a, b)
		}
	}
}
