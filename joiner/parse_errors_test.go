package joiner

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/erraggy/oastools/overlay"
	"github.com/erraggy/oastools/parser"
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

// A refusal names the document and its first fault, and wraps every fault, here
// a value of the wrong type after a fault of another kind.
func TestARefusalNamesTheDocumentAndItsFaults(t *testing.T) {
	write := func(name, doc string) string {
		path := filepath.Join(t.TempDir(), name)
		require.NoError(t, os.WriteFile(path, []byte(doc), 0o600))
		return path
	}
	parse := func(opt parser.Option) parser.ParseResult {
		parsed, err := parser.ParseWithOptions(opt)
		require.NoError(t, err)
		return *parsed
	}
	good := write("good.yaml", "openapi: 3.0.3\ninfo: {title: t, version: '1'}\npaths: {}\n")
	bad := write("bad.yaml", "openapi: 3.0.3\ninfo: {title: 5, version: '1'}\npaths: {}\n")
	parsed := parse(parser.WithFilePath(bad))
	require.NotEmpty(t, parsed.Errors)
	require.ErrorIs(t, parsed.Errors[0], parser.ErrInvalidType)
	first := parsed.Errors[0].Error()

	later := parsed
	later.Errors = append([]error{fmt.Errorf("another fault")}, parsed.Errors...)
	unnamed := parsed
	unnamed.SourcePath = ""

	tests := map[string]struct {
		join func() error
		want []string
	}{
		"parsed": {func() error {
			_, err := JoinWithOptions(WithParsed(parse(parser.WithFilePath(good)), parsed))
			return err
		}, []string{bad, first}},
		"parsed, no source path": {func() error {
			_, err := JoinWithOptions(WithParsed(parse(parser.WithFilePath(good)), unnamed))
			return err
		}, []string{"document 1", first}},
		"parsed, a later fault": {func() error {
			_, err := New(DefaultConfig()).JoinParsed([]parser.ParseResult{parse(parser.WithFilePath(good)), later})
			return err
		}, []string{bad, "another fault"}},
		"files": {func() error {
			_, err := JoinWithOptions(WithFilePaths(good, bad))
			return err
		}, []string{bad, first}},
		"files with an overlay": {func() error {
			_, err := JoinWithOptions(WithFilePaths(good, bad), WithPreJoinOverlay(&overlay.Overlay{
				Version: "1.0.0",
				Info:    overlay.Info{Title: "o", Version: "1"},
				Actions: []overlay.Action{{Target: "$.info", Update: map[string]any{"x-a": 1}}},
			}))
			return err
		}, []string{bad, first}},
		"Join": {func() error {
			_, err := New(DefaultConfig()).Join([]string{good, bad})
			return err
		}, []string{bad, first}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			err := tt.join()
			require.ErrorIs(t, err, parser.ErrInvalidType)
			for _, want := range tt.want {
				assert.ErrorContains(t, err, want)
			}
		})
	}
}
