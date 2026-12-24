package parser

import (
	"fmt"
	"hash/fnv"
	"strings"
	"testing"
	"time"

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

	assert.True(t, positions.Has("info", "title"))
	assert.True(t, positions.Has(content, "e/f", "schema", "title"))
	assert.False(t, positions.Has("info", "version"))
	assert.False(t, positions.Has("info.", "title"))
	assert.Equal(t, 2, positions.Entries("paths./a.b.get.parameters[0]", "content"))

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

// How the document and the caller divide a path into pieces, and how long it is,
// does not change which position it names.
func TestInvalidTypePositionsOfAnyLength(t *testing.T) {
	for length := range 300 {
		key := "/" + strings.Repeat("a", length)
		result, err := New().ParseBytes([]byte(`{"openapi": "3.0.3", "tags": 5, "info": {"title": "t", "version": "1"},
			"paths": {"` + key + `": {"parameters": [{"name": 5, "in": 5}], "summary": 5}}}`))
		require.NoError(t, err)
		positions := result.InvalidTypePositions()

		param := "paths." + key + ".parameters[0]"
		require.True(t, positions.Has("tags"), length)
		require.Equal(t, 1, positions.Entries(""), length)
		require.True(t, positions.Has("paths."+key+".summary"), length)
		require.True(t, positions.Has("paths", key, "summary"), length)
		require.True(t, positions.Has(param+".name"), length)
		require.True(t, positions.Has(param, "in"), length)
		require.False(t, positions.Has(param, "style"), length)
		require.False(t, positions.Has(param), length)
		require.Equal(t, 2, positions.Entries(param), length)
		require.Equal(t, 1, positions.Entries("paths."+key), length)
	}
}

// The path of the document itself is empty, and a field leads on from it as from
// any other object.
func TestInvalidTypePositionsFromTheRoot(t *testing.T) {
	result, err := New().ParseBytes([]byte(`{
  "openapi": "3.0.3",
  "tags": 5,
  "info": {"title": 5, "version": "1"},
  "paths": {"/a": 5}
}`))
	require.NoError(t, err)
	positions := result.InvalidTypePositions()

	assert.True(t, positions.Has("", "tags"))
	assert.True(t, positions.Has("", "info", "title"))
	assert.True(t, positions.Has("", "paths", "/a"))
	assert.False(t, positions.Has("", "info"))
	assert.False(t, positions.Has(""))
	assert.Equal(t, 1, positions.Entries(""))
	assert.Equal(t, 1, positions.Entries("", "info"))
	assert.Equal(t, 1, positions.Entries("", "paths"))
}

// Changing the key after the first fault under it shows that the second does not
// read it again: an author chooses how long a key is and how many faults are under
// it.
func TestFaultsUnderOneKeyReadItOnce(t *testing.T) {
	var f faults
	f.push("paths")
	f.push("/long")
	f.push("parameters")
	f.pushIndex(0)
	f.wrongAt("name", "string", 5)
	for i := range f.segs {
		f.segs[i].key = "read again"
	}
	f.wrongAt("in", "string", 5)
	f.pop()
	f.pushIndex(1)
	f.wrongAt("name", "string", 5)

	assert.True(t, f.positions.Has("paths./long.parameters[0].in"))
	assert.True(t, f.positions.Has("paths./long.parameters[1].name"))
	assert.Equal(t, 2, f.positions.Entries("paths./long.parameters[0]"))
}

// The validator asks about several fields of every object, so asking takes far less
// than reading the path a byte at a time does, and allocates nothing.
func TestAskingAboutALongPathIsCheap(t *testing.T) {
	result, err := New().ParseBytes([]byte(`{"openapi": "3.0.3", "info": {"title": 5, "version": "1"}, "paths": {}}`))
	require.NoError(t, err)
	positions := result.InvalidTypePositions()
	path := strings.Repeat("a", 4<<20)

	assert.Zero(t, testing.AllocsPerRun(5, func() {
		positions.Has(path, "$ref")
		positions.Entries(path, "content")
	}))

	fastest := func(f func()) time.Duration {
		best := time.Hour
		for range 10 {
			start := time.Now()
			f()
			best = min(best, time.Since(start))
		}
		return best
	}
	bytewise := fnv.New64a()
	perByte := fastest(func() { _, _ = bytewise.Write([]byte(path)) })
	asked := fastest(func() { positions.Has(path, "$ref") })
	t.Logf("a byte at a time: %s, asked: %s", perByte, asked)
	assert.Less(t, 3*asked, perByte)
}
