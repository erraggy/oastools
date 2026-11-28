package generator

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPathFormat(t *testing.T) {
	params := []pathParam{{name: "id", varName: "id"}, {name: "owner-name", varName: "ownerName"}}

	format, args := pathFormat("/pets/{id}", params)
	assert.Equal(t, "/pets/%v", format)
	assert.Equal(t, []string{"id"}, args)

	// Arguments follow the order the parameters occur in the path, whatever
	// order they were declared in.
	format, args = pathFormat("/o/{owner-name}/p/{id}", params)
	assert.Equal(t, "/o/%v/p/%v", format)
	assert.Equal(t, []string{"ownerName", "id"}, args)

	// A literal percent sign is not a format verb.
	format, _ = pathFormat("/a%20b/{id}", params)
	assert.Equal(t, "/a%%20b/%v", format)

	// A brace group that is not a declared parameter stays as written.
	format, args = pathFormat("/x/{unknown}", params)
	assert.Equal(t, "/x/{unknown}", format)
	assert.Empty(t, args)
}

func TestWriteURLBuildingQuotesTheTemplate(t *testing.T) {
	var buf bytes.Buffer
	writeURLBuilding(&buf, "/p/{id}/\"q\"\nx", []pathParam{{name: "id", varName: "id"}})
	assert.Equal(t, "\tpath := fmt.Sprintf(\"/p/%v/\\\"q\\\"\\nx\", id)\n", buf.String())

	buf.Reset()
	writeURLBuilding(&buf, "/plain", nil)
	assert.Equal(t, "\tpath := \"/plain\"\n", buf.String())
}

// A path with many "{" and no matching "}" must not make formatting quadratic:
// the spec controls the path.
func TestPathFormatIsLinearOnUnmatchedBraces(t *testing.T) {
	path := "/" + strings.Repeat("{", 3_000_000) + "x"
	params := []pathParam{{name: "id", varName: "id"}}

	done := make(chan struct{})
	go func() { pathFormat(path, params); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		require.Fail(t, "too slow", "formatting a 3,000,000 brace path took over 2s")
	}
}
