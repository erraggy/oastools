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
	"github.com/erraggy/oastools/internal/parseerrors"
	"github.com/erraggy/oastools/joiner"
	"github.com/erraggy/oastools/overlay"
	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// overTheLimit is a document of half a megabyte with faults structure errors,
// which has to be over a hundred for a parse to leave some out: each error holds
// its long path twice, so they reach the size limit long before the count.
func overTheLimit(faults int) string {
	return "openapi: 3.0.3\ninfo: {title: t, version: '1'}\npaths:\n  /" + strings.Repeat("a", 500_000) +
		":\n    get:\n      responses: {'200': {description: d}}\n      parameters: [" +
		strings.TrimSuffix(strings.Repeat("{in: query},", faults), ",") + "]\n"
}

func parseOf(t *testing.T, doc string) *parser.ParseResult {
	t.Helper()
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(doc)))
	require.NoError(t, err)
	return parsed
}

// requireOmission requires that the parse listed only some of its errors.
func requireOmission(t *testing.T, errs []error) {
	t.Helper()
	require.NotEmpty(t, errs)
	var omitted *parser.OmittedStructureErrors
	require.ErrorAs(t, errs[len(errs)-1], &omitted)
}

func TestCount(t *testing.T) {
	assert.Zero(t, parseerrors.Count(nil))

	one := parseOf(t, "openapi: 3.0.3\ninfo: {title: t, version: '1'}\npaths: {/a: {get: {}}}\n")
	assert.Equal(t, 1, parseerrors.Count(one.Errors))

	const faults = 137
	many := parseOf(t, overTheLimit(faults))
	requireOmission(t, many.Errors)
	assert.Equal(t, faults, parseerrors.Count(many.Errors))
}

func TestARefusalNamesEveryError(t *testing.T) {
	const faults = 137
	doc := overTheLimit(faults)
	path := filepath.Join(t.TempDir(), "many.yaml")
	require.NoError(t, os.WriteFile(path, []byte(doc), 0o600))
	parsed := parseOf(t, doc)
	requireOmission(t, parsed.Errors)
	clean := parseOf(t, "openapi: 3.0.3\ninfo: {title: t, version: '1'}\npaths: {}\n")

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
