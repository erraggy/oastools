package parser_test

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/erraggy/oastools/validator"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// mixedFaults is a document whose operations have faults of every kind the
// structure check knows, values of the wrong type that explain some of them, and
// faults that only the validator reports.
func mixedFaults(r *rand.Rand, version string) string {
	parts := []string{
		"responses: {'200': {description: d}}",
		"responses: {}",
		"responses: {'999': {description: d}, '200': 5}",
		"responses: {'200': 5}",
		"responses: 5",
		"summary: none",
	}
	more := []string{
		"",
		", operationId: same",
		", operationId: 5",
		", parameters: [{name: 5, in: query}, {in: query}, {name: q, in: nowhere}, {name: q, in: [q]}]",
		", parameters: [{name: q, in: path}, {name: q, in: path, required: 5}, {$ref: 5}]",
		", requestBody: {}",
		", requestBody: {content: 5}",
		", requestBody: {content: {a/b: 5}}",
		", requestBody: {$ref: 5}",
		", security: [{none: []}]",
	}
	var b strings.Builder
	b.WriteString(version + "\ninfo: {title: t}\npaths:\n")
	for i := range 5 + r.IntN(25) {
		slash := "/"
		if r.IntN(6) == 0 {
			slash = ""
		}
		fmt.Fprintf(&b, "  %sp%d%s: {get: {%s%s%s}}\n", slash, i, strings.Repeat("a", r.IntN(2)*r.IntN(900)),
			parts[r.IntN(len(parts))], more[r.IntN(len(more))], []string{"", ", tags: 5"}[r.IntN(2)])
	}
	return b.String()
}

func parseMixed(t *testing.T, r *rand.Rand, run int) *parser.ParseResult {
	t.Helper()
	version := []string{"openapi: 3.0.3", "openapi: 3.1.0", "swagger: '2.0'"}[run%3]
	result, err := parser.ParseWithOptions(parser.WithBytes([]byte(mixedFaults(r, version))))
	require.NoError(t, err)
	return result
}

func kindOf(err error) parser.StructureErrorKind {
	if structure, ok := errors.AsType[*parser.StructureError](err); ok {
		return structure.Kind
	}
	return ""
}

func texts(errs []error) []string {
	out := make([]string, len(errs))
	for i, err := range errs {
		out[i] = err.Error()
	}
	return out
}

// TestLimitedStructureErrorsAreTheFirstOfAll holds the list cut at any limit to
// the start of the list of every error, and its last entry to the rest of it.
func TestLimitedStructureErrorsAreTheFirstOfAll(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	cut := 0
	for run := range 150 {
		result := parseMixed(t, r, run)
		all := parser.ErrorsWithin(result, 0, 0)
		require.Equal(t, texts(result.Errors), texts(all), "run %d", run)
		faults := 0
		for _, err := range all {
			if errors.Is(err, parser.ErrInvalidType) {
				faults++
			}
		}
		found := all[faults:]
		for _, limits := range [][2]int{{1, 0}, {4, 0}, {13, 0}, {len(found), 0}, {len(found) + 1, 0}, {0, 1}, {0, 2000}, {6, 5000}} {
			got := parser.ErrorsWithin(result, limits[0], limits[1])[faults:]
			listed := got
			total, kinds := 0, map[parser.StructureErrorKind]int{}
			if len(got) > 0 {
				if omitted, ok := errors.AsType[*parser.OmittedStructureErrors](got[len(got)-1]); ok {
					listed, total = got[:len(got)-1], omitted.Total
					kinds = omitted.Kinds
					cut++
				}
			}
			if limits[1] == 0 {
				require.Len(t, listed, min(limits[0], len(found)), "run %d, limits %v", run, limits)
			}
			require.Equal(t, texts(found[:len(listed)]), texts(listed), "run %d, limits %v", run, limits)
			require.Equal(t, len(found)-len(listed), total, "run %d, limits %v", run, limits)
			want := map[parser.StructureErrorKind]int{}
			for _, err := range found[len(listed):] {
				if kind := kindOf(err); kind != "" {
					want[kind]++
				}
			}
			require.Equal(t, want, kinds, "run %d, limits %v", run, limits)
		}
	}
	assert.Greater(t, cut, 300, "the limits are meant to be reached")
}

// TestTheValidatorCountsWhatTheParserLeftOut validates one document as parsed
// with several limits, under several limits of the validator's own.
func TestTheValidatorCountsWhatTheParserLeftOut(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 8))
	for run := range 90 {
		result := parseMixed(t, r, run)
		all, err := validator.ValidateWithOptions(validator.WithParsed(*result), validator.WithMaxIssues(-1), validator.WithMaxIssueBytes(-1))
		require.NoError(t, err)
		require.Zero(t, all.OmittedErrors)
		require.Len(t, all.Errors, all.ErrorCount)
		for _, parserLimit := range []int{1, 3, 11, 0} {
			parsed := *result
			parsed.Errors = parser.ErrorsWithin(result, parserLimit, 0)
			for _, limit := range []int{-1, 1, 9, 0} {
				got, err := validator.ValidateWithOptions(validator.WithParsed(parsed), validator.WithMaxIssues(limit))
				require.NoError(t, err)
				require.Equal(t, all.ErrorCount, got.ErrorCount, "run %d, limits %d and %d", run, parserLimit, limit)
				require.Equal(t, all.WarningCount, got.WarningCount, "run %d, limits %d and %d", run, parserLimit, limit)
				require.Equal(t, got.ErrorCount, len(got.Errors)+got.OmittedErrors, "run %d, limits %d and %d", run, parserLimit, limit)
				require.Equal(t, all.Valid, got.Valid)
				if parserLimit == 0 {
					require.Equal(t, all.Errors[:len(got.Errors)], got.Errors, "run %d, limit %d", run, limit)
				}
			}
		}
	}
}

// manyOperations is count paths, each with the GET operation given.
func manyOperations(count int, operation string) string {
	var b strings.Builder
	b.WriteString("openapi: 3.0.3\ninfo: {title: t, version: '1'}\npaths:\n")
	for i := range count {
		fmt.Fprintf(&b, "  /p%05d: {get: %s}\n", i, operation)
	}
	return b.String()
}

// TestTheCountsHoldWhatTheParserLeftOut has more structure errors than the parser
// lists, some of which the validator reports itself and some of which a value of
// the wrong type explains.
func TestTheCountsHoldWhatTheParserLeftOut(t *testing.T) {
	const listed, over = 10, 11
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
			doc:  manyOperations(13, "{operationId: x, responses: {'200': {description: d}}}"),
			// Each repeat is reported by the parser and by the validator.
			errors: 24,
		},
		{
			name: "a path pattern after faults that a wrong type explains",
			doc: manyOperations(1100, "{parameters: [{name: 5, in: query, schema: {type: string}}], responses: {'200': {description: d}}}") +
				"  zz: {get: {responses: {'200': {description: d}}}}\n",
			// The parser lists 1,000 wrong types and one entry for the rest, and
			// both packages report the pattern.
			errors:   1000 + 1 + 2,
			contains: "invalid path pattern 'paths.zz'",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(tt.doc)))
			require.NoError(t, err)
			parsed.Errors = parser.ErrorsWithin(parsed, listed, 0)
			for _, limit := range []int{-1, 0, 3} {
				got, err := validator.ValidateWithOptions(validator.WithParsed(*parsed), validator.WithIncludeWarnings(false), validator.WithMaxIssues(limit))
				require.NoError(t, err)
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
