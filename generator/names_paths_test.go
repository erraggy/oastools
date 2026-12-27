package generator

import (
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// The check of names writes a path only for a name it refuses, so a long path
// template is not written for every schema under it.
func TestCheckingNamesWritesNoPathForANameItAccepts(t *testing.T) {
	const length, schemas = 100_000, 500
	document := func(last string) *parser.ParseResult {
		result, err := parser.ParseWithOptions(parser.WithBytes([]byte(`openapi: 3.0.3
info: {title: t, version: '1'}
paths:
  /` + strings.Repeat("a", length) + `:
    get:
      responses:
        '200': {description: d, content: {a: {schema: {anyOf: [` + strings.Repeat("{type: object, properties: {id: {type: string}}},", schemas) + last + `]}}}}
`)))
		require.NoError(t, err)
		return result
	}

	accepted := document("{type: string}")
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	err := rejectUnrepresentableNames(accepted, true)
	runtime.ReadMemStats(&after)
	require.NoError(t, err)
	// The text of the paths alone would be 100 MB.
	assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(1_000_000))

	err = rejectUnrepresentableNames(document("{type: object, properties: {'a,b': {type: string}}}"), true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "'].get.responses['200'].content['a'].schema.anyOf[500]")
}

// Only the parameters a webhook's own path item declares are left unchecked,
// since no code is generated from them.
func TestCheckingNamesOfPathItemParameters(t *testing.T) {
	const params = "parameters: [{name: 'a,b', in: query, schema: {type: string}}]"
	tests := []struct {
		name, body, at string
	}{
		{"path", "paths: {/p: {" + params + "}}", "$.paths['/p'].parameters[0]"},
		{"webhook", "webhooks: {w: {" + params + "}}", ""},
		{
			"callback in a webhook",
			"webhooks: {w: {post: {responses: {'200': {description: d}}, callbacks: {c: {'{$request.body#/u}': {" + params + "}}}}}}",
			"$.webhooks['w'].post.callbacks['c']['{$request.body#/u}'].parameters[0]",
		},
		{
			"component path item after a webhook",
			"webhooks: {w: {summary: s}}\ncomponents: {pathItems: {p: {" + params + "}}}",
			"$.components.pathItems['p'].parameters[0]",
		},
		{
			"component path item a webhook refers to",
			"webhooks: {w: {$ref: '#/components/pathItems/p'}}\ncomponents: {pathItems: {p: {" + params + "}}}",
			"$.components.pathItems['p'].parameters[0]",
		},
		{
			"component callback after a webhook",
			"webhooks: {w: {summary: s}}\ncomponents: {callbacks: {c: {'{$url}': {" + params + "}}}}",
			"$.components.callbacks['c']['{$url}'].parameters[0]",
		},
		{
			"component callback named as a webhook is written",
			"components: {callbacks: {'$.webhooks[': {'$.webhooks[': {" + params + "}}}}",
			"$.components.callbacks['$.webhooks[']['$.webhooks['].parameters[0]",
		},
		{
			"component callback an operation refers to",
			"paths: {/p: {post: {responses: {'200': {description: d}}, callbacks: {c: {$ref: '#/components/callbacks/c'}}}}}\n" +
				"components: {callbacks: {c: {'{$url}': {" + params + "}}}}",
			"$.components.callbacks['c']['{$url}'].parameters[0]",
		},
		{"path named as a webhook is written", "paths: {'/$.webhooks[': {" + params + "}}", "$.paths['/$.webhooks['].parameters[0]"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := parser.ParseWithOptions(parser.WithBytes([]byte("openapi: 3.1.0\ninfo: {title: t, version: '1'}\n" + tt.body + "\n")))
			require.NoError(t, err)
			err = rejectUnrepresentableNames(result, true)
			if tt.at == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), `query parameter "a,b" at `+tt.at)
		})
	}
}
