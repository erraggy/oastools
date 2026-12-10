package parser

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// info.version is metadata no part of a specification acts on, so an unquoted
// one is read as the text written and warned about, not refused.
func TestUnquotedInfoVersionIsReadAsTextWithAWarning(t *testing.T) {
	yaml := func(info string) string { return "openapi: 3.0.3\ninfo: " + info + "\npaths: {}\n" }
	for name, tc := range map[string]struct{ spec, want string }{
		"yaml float":         {yaml(`{title: t, version: 1.0}`), "1.0"},
		"yaml trailing zero": {yaml(`{title: t, version: 1.10}`), "1.10"},
		"yaml integer":       {yaml(`{title: t, version: 2}`), "2"},
		"yaml boolean":       {yaml(`{title: t, version: true}`), "true"},
		"yaml alias":         {"x-v: &v 1.10\n" + yaml(`{title: t, version: *v}`), "1.10"},
		"yaml merge":         {"x-i: &i {version: 1.10}\n" + yaml(`{<<: *i, title: t}`), "1.10"},
		"yaml 2.0":           {"swagger: \"2.0\"\ninfo: {title: t, version: 1.10}\npaths: {}\n", "1.10"},
		"json float":         {`{"openapi":"3.0.3","info":{"title":"t","version":1.10},"paths":{}}`, "1.10"},
		"json integer":       {`{"openapi":"3.0.3","info":{"title":"t","version":2},"paths":{}}`, "2"},
		"json boolean":       {`{"openapi":"3.0.3","info":{"title":"t","version":false},"paths":{}}`, "false"},
	} {
		for mode, opts := range map[string][]Option{"plain": nil, "resolved": {WithResolveRefs(true)}} {
			t.Run(name+"/"+mode, func(t *testing.T) {
				result, err := ParseWithOptions(append([]Option{WithBytes([]byte(tc.spec))}, opts...)...)
				require.NoError(t, err)

				assert.Empty(t, result.Errors)
				info := result.AsAccessor().GetInfo()
				require.NotNil(t, info)
				assert.Equal(t, tc.want, info.Version)
				assert.Equal(t, "t", info.Title)
				warnings := strings.Join(result.Warnings, "\n")
				assert.Contains(t, warnings, "info.version")
				assert.Contains(t, warnings, `"`+tc.want+`"`)
			})
		}
	}
}

func TestInfoVersionThatIsNotAScalarIsStillAFault(t *testing.T) {
	for name, value := range map[string]string{"object": `{major: 1}`, "array": `[1]`} {
		t.Run(name, func(t *testing.T) {
			result, err := ParseWithOptions(WithBytes([]byte("openapi: 3.0.3\ninfo: {title: t, version: " + value + "}\npaths: {}\n")))
			require.NoError(t, err)
			require.ErrorIs(t, result.InvalidTypeError(), ErrInvalidType)
		})
	}
}

// Only info.version is read this way.
func TestOtherNumbersWhereAStringBelongsAreStillFaults(t *testing.T) {
	result, err := ParseWithOptions(WithBytes([]byte("openapi: 3.0.3\ninfo: {title: 1.0, version: \"1\"}\npaths: {}\n")))
	require.NoError(t, err)
	require.ErrorIs(t, result.InvalidTypeError(), ErrInvalidType)
}

// A circular reference makes resolution fall back to reading the original bytes
// again, which has to read info.version as the first read did and change
// nothing else.
func TestInfoVersionWhenResolutionReadsTheBytesAgain(t *testing.T) {
	node := `
components:
  schemas:
    Node:
      type: object
      maxProperties: *v
      properties:
        next: {$ref: '#/components/schemas/Node'}
`
	for name, tc := range map[string]struct {
		spec, want string
		limit      bool
	}{
		"yaml":                   {"x-v: &v 2\nopenapi: 3.0.3\ninfo: {title: t, version: 1.10}\npaths: {}\n" + node, "1.10", true},
		"yaml sharing an anchor": {"openapi: 3.0.3\ninfo: {title: t, version: &v 2}\npaths: {}\n" + node, "2", true},
		// YAML refuses a repeated key, so this is read again as JSON.
		"json yaml cannot read": {`{"openapi":"3.0.3","info":{"title":"t","title":"t","version":1.10},"paths":{},` +
			`"components":{"schemas":{"Node":{"type":"object","properties":{"next":{"$ref":"#/components/schemas/Node"}}}}}}`, "1.10", false},
	} {
		t.Run(name, func(t *testing.T) {
			result, err := ParseWithOptions(WithBytes([]byte(tc.spec)), WithResolveRefs(true))
			require.NoError(t, err)

			assert.Empty(t, result.Errors)
			doc, ok := result.OAS3Document()
			require.True(t, ok)
			assert.Equal(t, tc.want, doc.Info.Version)
			if tc.limit {
				require.NotNil(t, doc.Components.Schemas["Node"].MaxProperties)
				assert.Equal(t, 2, *doc.Components.Schemas["Node"].MaxProperties)
			}
		})
	}
}

// A date elsewhere makes the document be read a second time, which has to read
// info.version as text again. A key written as an alias is the key it names.
func TestInfoVersionBesideDatesAndAliasKeys(t *testing.T) {
	cycle := "components:\n  schemas:\n    Node: {type: object, properties: {next: {$ref: '#/components/schemas/Node'}}}\n"
	date := "openapi: 3.0.3\ninfo: {title: t, version: 1.10, description: 2024-01-01}\npaths: {}\n"
	for name, tc := range map[string]struct{ spec, version, description string }{
		"a date beside it":            {date, "1.10", "2024-01-01"},
		"a date beside it, reread":    {date + cycle, "1.10", "2024-01-01"},
		"alias key":                   {"x-k: &k version\nopenapi: 3.0.3\ninfo: {title: t, *k : 1.10}\npaths: {}\n", "1.10", ""},
		"alias key over a merged one": {"x-k: &k version\nx-d: &d {version: 2.0}\nopenapi: 3.0.3\ninfo: {<<: *d, title: t, *k : 1.10}\npaths: {}\n", "1.10", ""},
		"alias key before a date":     {"x-k: &k description\nopenapi: 3.0.3\ninfo: {title: t, version: \"1\", *k : 2024-01-01}\npaths: {}\n", "1", "2024-01-01"},
	} {
		for mode, opts := range map[string][]Option{"plain": nil, "resolved": {WithResolveRefs(true)}} {
			t.Run(name+"/"+mode, func(t *testing.T) {
				result, err := ParseWithOptions(append([]Option{WithBytes([]byte(tc.spec))}, opts...)...)
				require.NoError(t, err)

				assert.Empty(t, result.Errors)
				info := result.AsAccessor().GetInfo()
				require.NotNil(t, info)
				assert.Equal(t, tc.version, info.Version)
				assert.Equal(t, tc.description, info.Description)
			})
		}
	}
}
