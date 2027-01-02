package overlay

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

func TestDryRunListsTheMatchedPaths(t *testing.T) {
	spec := "openapi: 3.0.3\ninfo: {title: t, version: '1'}\npaths:\n"
	for i := range 12 {
		spec += fmt.Sprintf("  /p%02d: {get: {responses: {'200': {description: ok}}}}\n", i)
	}
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	require.NoError(t, err)
	o, err := ParseOverlay([]byte(`
overlay: 1.0.0
info: {title: t, version: "1"}
actions:
  - {target: $.info, update: {x-a: 1}}
  - {target: $.paths.*.get, update: {x-a: 1}}
  - {target: "$.paths['/p11'].get.responses", remove: true}
  - {target: $.paths.*.put, remove: true}
`))
	require.NoError(t, err)

	result, err := DryRunWithOptions(WithSpecParsed(*parsed), WithOverlayParsed(o))
	require.NoError(t, err)
	require.Len(t, result.Changes, 3)
	assert.Equal(t, []string{"$['info']"}, result.Changes[0].MatchedPaths)
	assert.Equal(t, []string{"$['paths']['/p11']['get']['responses']"}, result.Changes[2].MatchedPaths)

	every := result.Changes[1]
	assert.Equal(t, 12, every.MatchCount)
	require.Len(t, every.MatchedPaths, 10)
	for i, path := range every.MatchedPaths {
		assert.Equal(t, fmt.Sprintf("$['paths']['/p%02d']['get']", i), path)
	}
}

// Each location repeats the document's keys, and the overlay says how many
// actions there are, so the text is limited over all of them.
func TestDryRunLimitsTheTextOfTheMatchedPaths(t *testing.T) {
	long := "/" + strings.Repeat("a", 1<<20)
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(
		"openapi: 3.0.3\ninfo: {title: t, version: '1'}\npaths:\n  ? " + long +
			"\n  : {get: {responses: {'200': {description: ok}}}, put: {responses: {'200': {description: ok}}}}\n")))
	require.NoError(t, err)
	const actions = 100
	o, err := ParseOverlay([]byte("overlay: 1.0.0\ninfo: {title: t, version: '1'}\nactions:\n" +
		strings.Repeat("  - {target: '$.paths.*.*', update: {x-a: 1}}\n", actions)))
	require.NoError(t, err)

	result, err := DryRunWithOptions(WithSpecParsed(*parsed), WithOverlayParsed(o))
	require.NoError(t, err)
	require.Len(t, result.Changes, actions)
	size := 0
	for _, change := range result.Changes {
		assert.Equal(t, 2, change.MatchCount)
		for _, path := range change.MatchedPaths {
			size += len(path)
		}
	}
	assert.Len(t, result.Changes[0].MatchedPaths, 2)
	assert.Empty(t, result.Changes[actions-1].MatchedPaths)
	assert.GreaterOrEqual(t, size, maxMatchedPathBytes)
	assert.Less(t, size, maxMatchedPathBytes+2*len(long))
}
