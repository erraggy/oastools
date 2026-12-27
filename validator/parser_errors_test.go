package validator

import (
	"fmt"
	"strings"
	"testing"

	"github.com/erraggy/oastools/internal/issuecap"
	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const manyHeader = "openapi: 3.0.3\ninfo: {title: t, version: '1'}\npaths:\n"

// manyOperations is count paths, each with the GET operation given.
func manyOperations(count int, operation string) string {
	return manyHeader + operations(count, operation)
}

func operations(count int, operation string) string {
	var b strings.Builder
	for i := range count {
		fmt.Fprintf(&b, "  /p%05d: {get: %s}\n", i, operation)
	}
	return b.String()
}

// TestTheCountsHoldWhatTheParserLeftOut has more structure errors than the parser
// lists, some of which the validator reports itself and some of which a value of
// the wrong type explains.
func TestTheCountsHoldWhatTheParserLeftOut(t *testing.T) {
	const over = issuecap.DefaultMax + 1
	tests := []struct {
		name string
		doc  string
		// errors is how many errors the document has.
		errors int
		// contains is a message that must be listed, or empty.
		contains string
	}{
		{
			name:   "a fault the validator reports itself",
			doc:    manyOperations(over, "{responses: {}}"),
			errors: over,
		},
		{
			name: "an operationId every operation has",
			doc:  manyOperations(12_001, "{operationId: x, responses: {'200': {description: d}}}"),
			// Each repeat is reported by the parser and by the validator.
			errors: 24_000,
		},
		{
			name: "a path pattern after faults that a wrong type explains",
			doc: manyOperations(over, "{parameters: [{name: 5, in: query, schema: {type: string}}], responses: {'200': {description: d}}}") +
				"  zz: {get: {responses: {'200': {description: d}}}}\n",
			// The parser lists 1,000 wrong types and one entry for the rest, and
			// both packages report the pattern.
			errors:   1000 + 1 + 2,
			contains: "invalid path pattern 'paths.zz'",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, limit := range []int{-1, 0, 3} {
				got := validateWith(t, tt.doc, WithIncludeWarnings(false), WithMaxIssues(limit))
				assert.Equal(t, tt.errors, got.ErrorCount, "limit %d", limit)
				assert.Equal(t, got.ErrorCount, len(got.Errors)+got.OmittedErrors, "limit %d", limit)
				assert.False(t, got.Valid)
				found := false
				for _, issue := range got.Errors {
					require.NotContains(t, issue.Message, "structure errors are not listed")
					found = found || (tt.contains != "" && strings.Contains(issue.Message, tt.contains))
				}
				if limit <= 0 {
					assert.Equal(t, tt.contains != "", found, "limit %d", limit)
				}
			}
		})
	}
}

func TestToParseResultSaysWhatWasLeftOut(t *testing.T) {
	result := validateWith(t, manyIssues(), WithMaxIssues(2))
	require.Positive(t, result.OmittedErrors)
	require.Positive(t, result.OmittedWarnings)
	warnings := result.ToParseResult().Warnings
	require.Len(t, warnings, 6)
	assert.Equal(t, fmt.Sprintf("[error] ✗ document: %d more errors are not listed", result.OmittedErrors), warnings[2])
	assert.Equal(t, fmt.Sprintf("[warning] ⚠ document: %d more warnings are not listed", result.OmittedWarnings), warnings[5])

	whole := validateWith(t, manyIssues(), WithMaxIssues(-1))
	assert.Len(t, whole.ToParseResult().Warnings, len(whole.Errors)+len(whole.Warnings))
}

// TestAMessageQuotesAsMuchAsTheParserDoes has names between the length an older
// message of the validator quotes and the one both packages share.
func TestAMessageQuotesAsMuchAsTheParserDoes(t *testing.T) {
	name := strings.Repeat("n", 120)
	doc := manyHeader + operations(2, "{operationId: "+name+", responses: {'200': {description: d}}, security: [{"+name+": []}]}")
	result := validateWith(t, doc)
	parsers, own := 0, 0
	for _, issue := range result.Errors {
		assert.Contains(t, issue.Message, name)
		if issue.Path == "document" {
			parsers++
		} else {
			own++
		}
	}
	assert.Equal(t, 1, parsers)
	assert.Equal(t, 3, own)
}

func TestAMessageBuiltFromAnotherErrorQuotesInPart(t *testing.T) {
	long := strings.Repeat("a", 50_000)
	doc := manyHeader + `
  /{` + long + `}/{` + long + `}:
    get:
      responses:
        '200':
          description: d
          links:
            L: {operationId: x, parameters: {p: "{$bad` + long + `}"}}
`
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(doc)))
	require.NoError(t, err)
	result, err := ValidateWithOptions(WithParsed(*parsed))
	require.NoError(t, err)
	seen := 0
	for _, issue := range result.Errors {
		assert.Less(t, len(issue.Message), 2500, "%.100s", issue.Message)
		if strings.Contains(issue.Message, "duplicate parameter name") || strings.Contains(issue.Message, "embedded expression") {
			seen++
		}
	}
	assert.Equal(t, 2, seen)
}
