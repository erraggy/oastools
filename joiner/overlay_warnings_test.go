package joiner

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/erraggy/oastools/internal/severity"
	"github.com/erraggy/oastools/overlay"
	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// overlayWarningDocs writes two documents with no components, the second
// with a tag the first lacks, and returns their paths.
func overlayWarningDocs(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	first := filepath.Join(dir, "first.yaml")
	second := filepath.Join(dir, "second.yaml")
	require.NoError(t, os.WriteFile(first, []byte(`openapi: 3.1.0
info:
  title: First
  version: "1"
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
`), 0o600))
	require.NoError(t, os.WriteFile(second, []byte(`openapi: 3.1.0
info:
  title: Second
  version: "1"
tags:
  - name: orders
paths:
  /b:
    get:
      responses:
        "200":
          description: ok
`), 0o600))
	return first, second
}

func overlayWith(target string, update map[string]any) *overlay.Overlay {
	return &overlay.Overlay{
		Version: "1.0.0",
		Info:    overlay.Info{Title: "Test", Version: "1"},
		Actions: []overlay.Action{{Target: target, Update: update}},
	}
}

func TestJoinReportsAPostJoinOverlayTargetThatMatchesNothing(t *testing.T) {
	first, second := overlayWarningDocs(t)

	result, err := JoinWithOptions(
		WithFilePaths(first, second),
		WithPostJoinOverlay(overlayWith("$.components", map[string]any{
			"schemas": map[string]any{"Added": map[string]any{"type": "string"}},
		})),
	)
	require.NoError(t, err)

	warnings := result.StructuredWarnings.ByCategory(WarnOverlayAction)
	require.Len(t, warnings, 1)
	assert.Equal(t, `post-join overlay: action[0] target "$.components": target matched no nodes`, warnings[0].Message)
	assert.Equal(t, "$.components", warnings[0].Path)
	assert.Equal(t, severity.SeverityWarning, warnings[0].Severity)
	assert.Empty(t, warnings[0].SourceFile)
	assert.Equal(t, map[string]any{
		"action_index": 0,
		"target":       "$.components",
		"category":     "no_match",
	}, warnings[0].Context)
	assert.Contains(t, result.Warnings, warnings[0].Message)
}

func TestJoinReportsAPreJoinOverlayOnTheDocumentItMissed(t *testing.T) {
	first, second := overlayWarningDocs(t)

	result, err := JoinWithOptions(
		WithFilePaths(first, second),
		WithPreJoinOverlay(overlayWith("$.tags[*]", map[string]any{"description": "added"})),
	)
	require.NoError(t, err)

	warnings := result.StructuredWarnings.ByCategory(WarnOverlayAction)
	require.Len(t, warnings, 1)
	assert.Equal(t, `pre-join overlay[0] on `+first+`: action[0] target "$.tags[*]": target matched no nodes`, warnings[0].Message)
	assert.Equal(t, first, warnings[0].SourceFile)

	doc, ok := result.Document.(*parser.OAS3Document)
	require.True(t, ok)
	require.Len(t, doc.Tags, 1)
	assert.Equal(t, "added", doc.Tags[0].Description)
}

func TestJoinReportsAnOverlayForOneDocument(t *testing.T) {
	first, second := overlayWarningDocs(t)

	result, err := JoinWithOptions(
		WithFilePaths(first, second),
		WithSpecOverlay(second, overlayWith("$.servers", map[string]any{"x-seen": true})),
	)
	require.NoError(t, err)

	warnings := result.StructuredWarnings.ByCategory(WarnOverlayAction)
	require.Len(t, warnings, 1)
	assert.Equal(t, `overlay for `+second+`: action[0] target "$.servers": target matched no nodes`, warnings[0].Message)
	assert.Equal(t, second, warnings[0].SourceFile)
}

func TestJoinNamesAParsedDocumentByItsPositionInAnOverlayWarning(t *testing.T) {
	parse := func(title string) parser.ParseResult {
		res, err := parser.ParseWithOptions(parser.WithBytes([]byte(`openapi: 3.1.0
info:
  title: ` + title + `
  version: "1"
paths: {}
`)))
		require.NoError(t, err)
		res.SourcePath = ""
		return *res
	}

	result, err := JoinWithOptions(
		WithParsed(parse("First"), parse("Second")),
		WithPreJoinOverlay(overlayWith("$.tags[*]", map[string]any{"description": "added"})),
	)
	require.NoError(t, err)

	warnings := result.StructuredWarnings.ByCategory(WarnOverlayAction)
	require.Len(t, warnings, 2)
	assert.Equal(t, `pre-join overlay[0] on document 0: action[0] target "$.tags[*]": target matched no nodes`, warnings[0].Message)
	assert.Equal(t, `pre-join overlay[0] on document 1: action[0] target "$.tags[*]": target matched no nodes`, warnings[1].Message)
}

func TestJoinGivesNoOverlayWarningWhenEveryActionApplies(t *testing.T) {
	first, second := overlayWarningDocs(t)

	result, err := JoinWithOptions(
		WithFilePaths(first, second),
		WithPreJoinOverlay(overlayWith("$.info", map[string]any{"x-pre": true})),
		WithPostJoinOverlay(overlayWith("$.info", map[string]any{"x-post": true})),
	)
	require.NoError(t, err)
	assert.Empty(t, result.StructuredWarnings.ByCategory(WarnOverlayAction))
}

// A pre-join overlay is named by its place in the order they are applied:
// the ones given as values, then the ones given as files.
func TestJoinNumbersPreJoinOverlaysInTheOrderApplied(t *testing.T) {
	first, second := overlayWarningDocs(t)
	file := filepath.Join(t.TempDir(), "pre.yaml")
	require.NoError(t, os.WriteFile(file, []byte(`overlay: 1.0.0
info:
  title: From a file
  version: "1"
actions:
  - target: $.externalDocs
    update:
      description: added
`), 0o600))

	result, err := JoinWithOptions(
		WithFilePaths(first, second),
		WithPreJoinOverlayFile(file),
		WithPreJoinOverlay(overlayWith("$.security", map[string]any{"x-seen": true})),
	)
	require.NoError(t, err)

	assert.Equal(t, []string{
		`pre-join overlay[0] on ` + first + `: action[0] target "$.security": target matched no nodes`,
		`pre-join overlay[1] on ` + first + `: action[0] target "$.externalDocs": target matched no nodes`,
		`pre-join overlay[0] on ` + second + `: action[0] target "$.security": target matched no nodes`,
		`pre-join overlay[1] on ` + second + `: action[0] target "$.externalDocs": target matched no nodes`,
	}, result.StructuredWarnings.ByCategory(WarnOverlayAction).Strings())
}

// An action that fails is reported with the overlay package's own text.
func TestJoinReportsAnOverlayActionThatFailed(t *testing.T) {
	first, second := overlayWarningDocs(t)
	remove := &overlay.Overlay{
		Version: "1.0.0",
		Info:    overlay.Info{Title: "Test", Version: "1"},
		Actions: []overlay.Action{{Target: "$", Remove: true}},
	}

	result, err := JoinWithOptions(WithFilePaths(first, second), WithPostJoinOverlay(remove))
	require.NoError(t, err)

	warnings := result.StructuredWarnings.ByCategory(WarnOverlayAction)
	require.Len(t, warnings, 1)
	assert.Equal(t, `post-join overlay: action[0] target "$": overlay: action[0] target="$": jsonpath: cannot remove root`, warnings[0].Message)
	assert.Equal(t, "action_error", warnings[0].Context["category"])
}
