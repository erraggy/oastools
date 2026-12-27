package validator

import (
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/erraggy/oastools/internal/issuecap"
	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// manyIssues is a document with several errors and a warning for each of
// 40 operations. How many there are is read from a run with no limit.
func manyIssues() string {
	const count = 40
	var b strings.Builder
	b.WriteString("openapi: 3.0.3\ninfo: {title: t, version: '1'}\npaths:\n")
	for i := range count {
		fmt.Fprintf(&b, "  /p%d/{id}: {get: {parameters: [{name: q, in: nowhere}]}}\n", i)
	}
	return b.String()
}

func validateWith(t *testing.T, doc string, opts ...Option) *ValidationResult {
	t.Helper()
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(doc)))
	require.NoError(t, err)
	result, err := ValidateWithOptions(append([]Option{WithParsed(*parsed)}, opts...)...)
	require.NoError(t, err)
	return result
}

func TestALimitKeepsTheFirstIssuesAndCountsTheRest(t *testing.T) {
	doc := manyIssues()
	all := validateWith(t, doc, WithMaxIssues(-1), WithMaxIssueBytes(-1))
	require.Greater(t, len(all.Errors), 40)
	require.GreaterOrEqual(t, len(all.Warnings), 40)
	require.Equal(t, len(all.Errors), all.ErrorCount)
	require.Zero(t, all.OmittedErrors)
	require.Zero(t, all.OmittedWarnings)

	for _, limit := range []int{1, 7, 40, len(all.Errors), len(all.Errors) + 5} {
		// The rules range over maps, so each run finds the issues in another order.
		for run := range 20 {
			got := validateWith(t, doc, WithMaxIssues(limit), WithMaxIssueBytes(-1))
			wantErrors := min(limit, len(all.Errors))
			wantWarnings := min(limit, len(all.Warnings))
			require.Equal(t, all.Errors[:wantErrors], got.Errors, "limit %d, run %d", limit, run)
			require.Equal(t, all.Warnings[:wantWarnings], got.Warnings, "limit %d, run %d", limit, run)
			require.Equal(t, len(all.Errors)-wantErrors, got.OmittedErrors, "limit %d", limit)
			require.Equal(t, len(all.Warnings)-wantWarnings, got.OmittedWarnings, "limit %d", limit)
			// The counts stay the totals, so a caller reading only them is told
			// the same as before.
			require.Equal(t, len(all.Errors), got.ErrorCount)
			require.Equal(t, len(all.Warnings), got.WarningCount)
			require.False(t, got.Valid)
		}
	}
}

func TestALimitOnSizeKeepsTheIssueThatReachesIt(t *testing.T) {
	doc := manyIssues()
	all := validateWith(t, doc, WithMaxIssues(-1), WithMaxIssueBytes(-1))
	size := func(e ValidationError) int { return issueSize(e) }
	budget := size(all.Errors[0]) + size(all.Errors[1]) + 1

	got := validateWith(t, doc, WithMaxIssues(-1), WithMaxIssueBytes(budget))
	require.Equal(t, all.Errors[:3], got.Errors)
	assert.Equal(t, len(all.Errors)-3, got.OmittedErrors)
	assert.Equal(t, len(all.Errors), got.ErrorCount)
}

func TestTheDefaultLimitsAreTheSharedOnes(t *testing.T) {
	// A document with more errors than the default keeps, of the parser and of
	// the validator alike.
	var b strings.Builder
	b.WriteString("openapi: 3.0.3\ninfo: {title: t, version: '1'}\npaths:\n")
	for i := range issuecap.DefaultMax + 50 {
		fmt.Fprintf(&b, "  /p%d: {get: {security: [{none: []}]}}\n", i)
	}
	got := validateWith(t, b.String(), WithIncludeWarnings(false))
	assert.Len(t, got.Errors, issuecap.DefaultMax)
	assert.Equal(t, got.ErrorCount-issuecap.DefaultMax, got.OmittedErrors)
	assert.Positive(t, got.OmittedErrors)

	// The struct's zero values mean the defaults too, and a negative one no limit.
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(b.String())))
	require.NoError(t, err)
	v := New()
	byStruct, err := v.ValidateParsed(*parsed)
	require.NoError(t, err)
	assert.Len(t, byStruct.Errors, issuecap.DefaultMax)
	v.MaxIssues, v.MaxIssueBytes = -1, -1
	unlimited, err := v.ValidateParsed(*parsed)
	require.NoError(t, err)
	assert.Greater(t, len(unlimited.Errors), issuecap.DefaultMax)
	// What the parser did not list stays counted: its limit is its own.
	assert.Equal(t, 50, unlimited.OmittedErrors)
	assert.Equal(t, got.ErrorCount, unlimited.ErrorCount)
}

func TestWarningsLeftOutAreNotCounted(t *testing.T) {
	got := validateWith(t, manyIssues(), WithIncludeWarnings(false), WithMaxIssues(3))
	assert.Nil(t, got.Warnings)
	assert.Zero(t, got.WarningCount)
	assert.Zero(t, got.OmittedWarnings)
}

func TestAKeptIssueStillHasItsLocationAndOperation(t *testing.T) {
	doc := manyIssues()
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(doc)), parser.WithSourceMap(true))
	require.NoError(t, err)
	all, err := ValidateWithOptions(WithParsed(*parsed), WithSourceMap(parsed.SourceMap), WithMaxIssues(-1))
	require.NoError(t, err)
	// The limit is set just past the first error that has both.
	limit := 0
	for i, e := range all.Errors {
		if e.Line > 0 && e.OperationContext != nil {
			limit = i + 1
			break
		}
	}
	require.Positive(t, limit, "no error of the unlimited run has a line and an operation")
	require.Less(t, limit, len(all.Errors))
	got, err := ValidateWithOptions(WithParsed(*parsed), WithSourceMap(parsed.SourceMap), WithMaxIssues(limit))
	require.NoError(t, err)
	require.Equal(t, all.Errors[:limit], got.Errors)
	assert.Equal(t, len(all.Errors)-limit, got.OmittedErrors)
}

// heapAfter is the heap in use once f has run and what it returned is still held.
func heapAfter(f func() any) (uint64, any) {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	held := f()
	runtime.GC()
	runtime.ReadMemStats(&after)
	if after.HeapAlloc < before.HeapAlloc {
		return 0, held
	}
	return after.HeapAlloc - before.HeapAlloc, held
}

func TestALongPathUnderManyIssuesIsNotKeptForEachOfThem(t *testing.T) {
	// One path of 100 KB with 2,000 wrong enum members under it: every issue
	// holds the path, which without a limit is 200 MB of issues from 120 KB.
	long := strings.Repeat("a", 100_000)
	doc := "openapi: 3.0.3\ninfo: {title: t, version: '1'}\npaths:\n  /" + long +
		": {get: {parameters: [{name: q, in: query, schema: {type: integer, enum: [" + strings.Repeat("a,", 2000) + "1]}}], responses: {'200': {description: d}}}}\n"
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(doc)))
	require.NoError(t, err)

	held, kept := heapAfter(func() any {
		result, err := ValidateWithOptions(WithParsed(*parsed))
		require.NoError(t, err)
		return result
	})
	result := kept.(*ValidationResult)
	require.Greater(t, result.WarningCount, 2000)
	assert.Positive(t, result.OmittedWarnings)
	assert.NotEmpty(t, result.Warnings)
	// Twice the default size, with room for what else the run holds.
	assert.Less(t, held, uint64(3*issuecap.DefaultMaxBytes), "the result holds %d MB", held>>20)
	runtime.KeepAlive(kept)
}

func TestAMessageQuotesALongNameInPart(t *testing.T) {
	long := strings.Repeat("a", 50_000)
	doc := `openapi: 3.2.0
info: {title: t, version: '1'}
x-long: &long ` + long + `
jsonSchemaDialect: "` + long + ` x"
security: [{*long : []}]
paths:
  /` + long + `/{id}:
    get:
      operationId: *long
      parameters:
        - {name: *long, in: path, required: true, schema: {type: string}}
        - {name: h, in: header, schema: {type: string}}
        - {name: H, in: header, schema: {type: string}}
        - {$ref: '#/components/parameters/` + long + `'}
      requestBody: {content: {*long : {}}}
      responses:
        *long : {description: d}
        '200':
          description: d
          headers: {*long : {schema: {type: string}}}
          content: {application/json: {schema: {$ref: '#/components/schemas/` + long + `'}}}
  /` + long + `/{other}:
    get:
      operationId: *long
      responses: {'200': {description: d}}
components:
  schemas:
    ? "bad name ` + long + `"
    : {type: object, discriminator: {propertyName: *long}, xml: {nodeType: *long}}
  securitySchemes:
    O: {type: oauth2, flows: {implicit: {authorizationUrl: "` + long + ` x", scopes: {}}}}
`
	result := validateWith(t, doc, WithStrictMode(true))
	require.Greater(t, len(result.Errors), 8, "the document is meant to break many rules")
	for _, issue := range append(result.Errors, result.Warnings...) {
		assert.Less(t, len(issue.Message), 2500, "%s: %.200s", issue.Path[:min(60, len(issue.Path))], issue.Message)
	}
}
