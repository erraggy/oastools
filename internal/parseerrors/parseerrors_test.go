package parseerrors_test

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/erraggy/oastools/converter"
	"github.com/erraggy/oastools/differ"
	"github.com/erraggy/oastools/generator"
	"github.com/erraggy/oastools/internal/issuecap"
	"github.com/erraggy/oastools/internal/parseerrors"
	"github.com/erraggy/oastools/joiner"
	"github.com/erraggy/oastools/overlay"
	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCount(t *testing.T) {
	assert.Zero(t, parseerrors.Count(nil))

	for _, faults := range []int{1, issuecap.DefaultMax, issuecap.DefaultMax + 7} {
		doc := "openapi: 3.0.3\ninfo: {title: t, version: '1'}\npaths:\n  /a:\n    get:\n      responses: {'200': {description: d}}\n      parameters: [" +
			strings.TrimSuffix(strings.Repeat("{in: query},", faults), ",") + "]\n"
		parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(doc)))
		require.NoError(t, err)
		assert.Equal(t, faults, parseerrors.Count(parsed.Errors))
	}
}

func TestARefusalNamesEveryError(t *testing.T) {
	const faults = issuecap.DefaultMax + 7
	doc := "openapi: 3.0.3\ninfo: {title: t, version: '1'}\npaths:\n  /a:\n    get:\n      responses: {'200': {description: d}}\n      parameters: [" +
		strings.TrimSuffix(strings.Repeat("{in: query},", faults), ",") + "]\n"
	path := filepath.Join(t.TempDir(), "many.yaml")
	require.NoError(t, os.WriteFile(path, []byte(doc), 0o600))
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(doc)))
	require.NoError(t, err)
	clean, err := parser.ParseWithOptions(parser.WithBytes([]byte("openapi: 3.0.3\ninfo: {title: t, version: '1'}\npaths: {}\n")))
	require.NoError(t, err)

	refusals := map[string]func() error{
		"converter": func() error {
			_, err := converter.ConvertWithOptions(converter.WithParsed(*parsed), converter.WithTargetVersion("3.1.0"))
			return err
		},
		"generator": func() error {
			_, err := generator.New().GenerateParsed(*parsed)
			return err
		},
		"differ, source": func() error {
			_, err := differ.DiffWithOptions(differ.WithSourceFilePath(path), differ.WithTargetParsed(*clean))
			return err
		},
		"differ, target": func() error {
			_, err := differ.DiffWithOptions(differ.WithSourceParsed(*clean), differ.WithTargetFilePath(path))
			return err
		},
		"differ struct, source": func() error {
			_, err := differ.New().Diff(path, path)
			return err
		},
		"joiner, parsed": func() error {
			_, err := joiner.New(joiner.DefaultConfig()).JoinParsed([]parser.ParseResult{*parsed, *clean})
			return err
		},
		"joiner, a file beside a parsed document": func() error {
			_, err := joiner.JoinWithOptions(joiner.WithParsed(*clean), joiner.WithFilePaths(path))
			return err
		},
		"joiner, files under an overlay": func() error {
			_, err := joiner.JoinWithOptions(joiner.WithFilePaths(path, path), joiner.WithPreJoinOverlay(&overlay.Overlay{
				Version: "1.0.0",
				Info:    overlay.Info{Title: "t", Version: "1"},
				Actions: []overlay.Action{{Target: "$.info", Update: map[string]any{"title": "u"}}},
			}))
			return err
		},
		"joiner, files": func() error {
			_, err := joiner.JoinWithOptions(joiner.WithFilePaths(path, path))
			return err
		},
	}
	for name, refusal := range refusals {
		t.Run(name, func(t *testing.T) {
			err := refusal()
			require.Error(t, err)
			assert.Contains(t, err.Error()[:min(len(err.Error()), 300)], strconv.Itoa(faults))
		})
	}
}
