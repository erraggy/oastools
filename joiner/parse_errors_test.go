package joiner

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestARefusalOfManyErrorsIsWrittenOnce has a file with many errors, which the
// refusal lists. Adding each to the text of those before it copied that text once
// for every error: 1.3 GB for these 5,000.
func TestARefusalOfManyErrorsIsWrittenOnce(t *testing.T) {
	const faults = 5000
	doc := "openapi: 3.0.3\ninfo: {title: t, version: '1'}\npaths:\n  /a:\n    get:\n      responses: {'200': {description: d}}\n      parameters: [" +
		strings.TrimSuffix(strings.Repeat("{in: query},", faults), ",") + "]\n"
	path := filepath.Join(t.TempDir(), "many.yaml")
	require.NoError(t, os.WriteFile(path, []byte(doc), 0o600))

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := New(DefaultConfig()).Join([]string{path, path})
	runtime.ReadMemStats(&after)
	require.Error(t, err)

	lines := strings.Split(err.Error(), "\n")
	require.Len(t, lines, faults+1)
	assert.Equal(t, "joiner: validation errors (5000 error(s)) in "+path+" (1 of 2):", lines[0])
	assert.True(t, strings.HasPrefix(lines[1], "  1. oas 3.0.3: "), lines[1])
	assert.True(t, strings.HasPrefix(lines[faults], "  5000. oas 3.0.3: "), lines[faults])
	assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(100<<20), "bytes allocated for %d errors", faults)
}
