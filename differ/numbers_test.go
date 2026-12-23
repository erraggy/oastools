package differ

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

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

// The enum members "1" and 1 allow different values.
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
		`added document.components.schemas.S.enum: enum value "1" added`,
		`removed document.components.schemas.S.enum: enum value "1" removed`,
	}, diffTexts(t, strings, others))
}

// An enum member no parsed document holds has no key, and is compared by itself.
func TestDiffEnumOfUnkeyedValues(t *testing.T) {
	type pair struct{ a, b int }
	result := &DiffResult{}
	New().diffEnumUnified([]any{pair{1, 2}, pair{1, 2}, pair{3, 4}}, []any{pair{3, 4}}, "e", result)
	require.Len(t, result.Changes, 1)
	assert.Equal(t, pair{1, 2}, result.Changes[0].OldValue)
}
