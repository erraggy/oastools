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
