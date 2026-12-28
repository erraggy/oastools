package validator

import (
	"fmt"
	"strings"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const manyHeader = "openapi: 3.0.3\ninfo: {title: t, version: '1'}\npaths:\n"

// operations is count paths, each with the GET operation given.
func operations(count int, operation string) string {
	var b strings.Builder
	for i := range count {
		fmt.Fprintf(&b, "  /p%05d: {get: %s}\n", i, operation)
	}
	return b.String()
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
