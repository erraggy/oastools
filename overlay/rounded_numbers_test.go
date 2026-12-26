package overlay_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/converter"
	"github.com/erraggy/oastools/httpvalidator"
	"github.com/erraggy/oastools/joiner"
	"github.com/erraggy/oastools/overlay"
	"github.com/erraggy/oastools/parser"
)

// roundedNumbers holds integers whose nearest float64 is written by JSON with
// other digits than the document has.
const roundedNumbers = `{
  "openapi": "3.1.0",
  "info": {"title": "t", "version": "1"},
  "paths": {"PATH": {"get": {"responses": {"200": {"description": "ok"}}}}},
  "components": {"schemas": {
    "R": {
      "type": "integer",
      "enum": [7, 9223372036854775807, 1234567890123456789],
      "example": 1234567890123456789,
      "x-id": 1234567890123456789
    },
    "Bound": {"type": "integer", "exclusiveMaximum": 1234567890123456789},
    "Limit": {"type": "integer", "maximum": 1234567890123456789}
  }}
}`

func parseRounded(t *testing.T, path string) *parser.ParseResult {
	t.Helper()
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(strings.Replace(roundedNumbers, "PATH", path, 1))))
	require.NoError(t, err)
	require.Empty(t, parsed.Errors)
	parsed.SourcePath = strings.TrimPrefix(path, "/") + ".json"
	return parsed
}

func overlayOf(actions ...overlay.Action) *overlay.Overlay {
	return &overlay.Overlay{
		Version: "1.0.0",
		Info:    overlay.Info{Title: "o", Version: "1"},
		Actions: actions,
	}
}

func describe() *overlay.Overlay {
	return overlayOf(overlay.Action{Target: "$.info", Update: map[string]any{"description": "d"}})
}

// The number a document writes is found by the filter of a second overlay, in
// each place the parser may hold it as a float64.
func TestSecondOverlayFindsALargeIntegerOfAJSONDocument(t *testing.T) {
	for _, tt := range []struct{ filter, schema string }{
		{"@.x-id == 1234567890123456789", "R"},
		{"@.example == 1234567890123456789", "R"},
		{"@.exclusiveMaximum == 1234567890123456789", "Bound"},
		{"@.maximum == 1234567890123456789", "Limit"},
	} {
		t.Run(tt.filter, func(t *testing.T) {
			mark := overlayOf(overlay.Action{
				Target: "$.components.schemas[?(" + tt.filter + ")]",
				Update: map[string]any{"description": "found"},
			})

			first, err := overlay.NewApplier().ApplyParsed(parseRounded(t, "/a"), describe())
			require.NoError(t, err)
			second, err := overlay.NewApplier().ApplyParsed(first.ToParseResult(), mark)
			require.NoError(t, err)
			require.Len(t, second.Changes, 1)
			assert.Equal(t, 1, second.Changes[0].MatchCount)

			for name, option := range map[string]joiner.Option{
				"pre-join overlay": joiner.WithPreJoinOverlay(mark),
				"spec overlay":     joiner.WithSpecOverlay("0", mark),
			} {
				joined, err := joiner.JoinWithOptions(
					joiner.WithParsed(*parseRounded(t, "/a"), *parseRounded(t, "/b")),
					joiner.WithSchemaStrategy(joiner.StrategyAcceptLeft),
					joiner.WithPreJoinOverlay(describe()),
					option,
				)
				require.NoError(t, err, name)
				document, ok := joined.Document.(*parser.OAS3Document)
				require.True(t, ok)
				assert.Equal(t, "found", document.Components.Schemas[tt.schema].Description, name)
			}
		})
	}
}

// A document an overlay went over holds a request to the same numbers.
func TestOverlaidJSONDocumentValidatesTheSameNumbers(t *testing.T) {
	parsed := parseRounded(t, "/a")
	applied, err := overlay.NewApplier().ApplyParsed(parsed, describe())
	require.NoError(t, err)
	reparsed, err := overlay.ReparseDocument(parsed, applied.Document)
	require.NoError(t, err)

	for name, result := range map[string]*parser.ParseResult{"parsed": parsed, "overlaid": reparsed} {
		document, ok := result.Document.(*parser.OAS3Document)
		require.True(t, ok)
		schemas := document.Components.Schemas
		validate := httpvalidator.NewSchemaValidator().Validate
		assert.Empty(t, validate(float64(9223372036854775807), schemas["R"], "body"), name)
		assert.Empty(t, validate(float64(1234567890123456789), schemas["R"], "body"), name)
		assert.NotEmpty(t, validate(float64(1234567890123456789), schemas["Bound"], "body"), name)
		assert.Empty(t, validate(float64(1234567890123456789), schemas["Limit"], "body"), name)
	}
}

// Equal schemas stay equal when an overlay went over one of the documents only.
func TestJoinAfterAnOverlayOnOneDocument(t *testing.T) {
	for _, strategy := range []joiner.CollisionStrategy{
		joiner.StrategyDeduplicateEquivalent, joiner.StrategyDeduplicateOrRename,
	} {
		t.Run(string(strategy), func(t *testing.T) {
			joined, err := joiner.JoinWithOptions(
				joiner.WithParsed(*parseRounded(t, "/a"), *parseRounded(t, "/b")),
				joiner.WithSchemaStrategy(strategy),
				joiner.WithEquivalenceMode("deep"),
				joiner.WithSpecOverlay("0", describe()),
			)
			require.NoError(t, err)
			document, ok := joined.Document.(*parser.OAS3Document)
			require.True(t, ok)
			assert.Len(t, document.Components.Schemas, 3)
		})
	}
}

// A conversion reports the same about a bound with an overlay before it.
func TestConversionAfterAnOverlayReportsTheSame(t *testing.T) {
	plain, err := converter.ConvertWithOptions(
		converter.WithParsed(*parseRounded(t, "/a")), converter.WithTargetVersion("3.0.3"))
	require.NoError(t, err)
	overlaid, err := converter.ConvertWithOptions(
		converter.WithParsed(*parseRounded(t, "/a")), converter.WithTargetVersion("3.0.3"),
		converter.WithPreConversionOverlay(describe()))
	require.NoError(t, err)
	assert.Equal(t, plain.Issues, overlaid.Issues)
}
