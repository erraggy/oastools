package parser

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestInvalidTypePositions(t *testing.T) {
	result, err := New().ParseBytes([]byte(`
openapi: 3.0.3
info: {title: 5, version: "1"}
paths:
  /a.b:
    get:
      parameters:
        - {name: q, in: query, content: {a/b: 5, c/d.e: 5, e/f: {schema: {title: 5}}, g/h: null}}
      responses: {"200": {description: 5}}
`))
	require.NoError(t, err)
	positions := result.InvalidTypePositions()

	const content = "paths./a.b.get.parameters[0].content"
	for _, path := range []string{
		"info.title", content + ".a/b", content + ".c/d.e", content + ".e/f.schema.title",
		"paths./a.b.get.responses.200.description",
	} {
		assert.True(t, positions.Has(path), path)
	}
	for _, path := range []string{"", "info", "info.version", content, content + ".e/f", content + ".g/h"} {
		assert.False(t, positions.Has(path), path)
	}
	assert.Equal(t, 2, positions.Entries(content))
	assert.Equal(t, 1, positions.Entries("info"))
	assert.Equal(t, 0, positions.Entries(content+".g/h"))

	assert.True(t, result.Copy().InvalidTypePositions().Has("info.title"))
}

func TestInvalidTypePositionsOfAValidDocument(t *testing.T) {
	result, err := New().ParseBytes([]byte(`{"openapi": "3.0.3", "info": {"title": "t", "version": "1"}, "paths": {}}`))
	require.NoError(t, err)
	positions := result.InvalidTypePositions()
	assert.Nil(t, positions)
	assert.False(t, positions.Has("info.title"))
	assert.Zero(t, positions.Entries("info"))
}

// A value past the number that is listed, or whose path a message shortens, has a
// position like any other, and no structure error calls its field missing.
func TestInvalidTypePositionsPastTheLimits(t *testing.T) {
	long := "/" + strings.Repeat("a", 5*maxSegmentBytes)
	var spec strings.Builder
	spec.WriteString("openapi: 3.0.3\ninfo: {title: t, version: \"1\"}\npaths:\n")
	paths := append(make([]string, 0, maxTypeFaults+201), long)
	for i := range maxTypeFaults + 200 {
		paths = append(paths, fmt.Sprintf("/p%d", i))
	}
	for _, path := range paths {
		fmt.Fprintf(&spec, "  %s:\n    get:\n      parameters: [{name: 5, in: query}]\n      responses: {\"200\": {description: ok}}\n", path)
	}

	result, err := New().ParseBytes([]byte(spec.String()))
	require.NoError(t, err)
	assert.Len(t, result.Errors, maxTypeFaults+1, "the listed ones, and the count of the rest")
	positions := result.InvalidTypePositions()
	for _, path := range paths {
		require.True(t, positions.Has("paths."+path+".get.parameters[0].name"), path)
	}
}
