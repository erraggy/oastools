package validator

import (
	"encoding/json"
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/erraggy/oastools/internal/issuecap"
	"github.com/erraggy/oastools/internal/issues"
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
	// One operation with more errors, and more warnings, than the default keeps:
	// a security scheme nobody declared and an enum member of the wrong type.
	const over = issuecap.DefaultMax + 50
	doc := manyHeader + "  /a:\n    get:\n      responses: {'200': {description: d}}\n      security: [" +
		strings.Repeat("{none: []},", over) + "]\n      parameters: [{name: q, in: query, schema: {type: integer, enum: [" +
		strings.Repeat("a,", over) + "1]}}]\n"
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(doc)))
	require.NoError(t, err)
	// No option is set, so the struct's zero values are what is read.
	got, err := ValidateWithOptions(WithParsed(*parsed))
	require.NoError(t, err)
	assert.Equal(t, over, got.ErrorCount)
	assert.Len(t, got.Errors, issuecap.DefaultMax)
	assert.Equal(t, 50, got.OmittedErrors)
	assert.GreaterOrEqual(t, got.WarningCount, over)
	assert.Len(t, got.Warnings, issuecap.DefaultMax)
	assert.Equal(t, got.WarningCount-issuecap.DefaultMax, got.OmittedWarnings)

	// A negative number is no limit.
	v := New()
	v.MaxIssues, v.MaxIssueBytes = -1, -1
	unlimited, err := v.ValidateParsed(*parsed)
	require.NoError(t, err)
	assert.Len(t, unlimited.Errors, over)
	assert.Zero(t, unlimited.OmittedErrors)
	assert.Zero(t, unlimited.OmittedWarnings)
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
	// One path of 100 KB with 5,000 wrong enum members under it: every issue
	// holds the path, which without a limit is 500 MB of issues from 120 KB.
	long := strings.Repeat("a", 100_000)
	doc := "openapi: 3.0.3\ninfo: {title: t, version: '1'}\npaths:\n  /" + long +
		": {get: {parameters: [{name: q, in: query, schema: {type: integer, enum: [" + strings.Repeat("a,", 5000) + "1]}}], responses: {'200': {description: d}}}}\n"
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(doc)))
	require.NoError(t, err)

	held, kept := heapAfter(func() any {
		result, err := ValidateWithOptions(WithParsed(*parsed))
		require.NoError(t, err)
		return result
	})
	result := kept.(*ValidationResult)
	require.Greater(t, result.WarningCount, 5000)
	assert.Positive(t, result.OmittedWarnings)
	assert.NotEmpty(t, result.Warnings)
	// The default size, with room for what else the run holds.
	assert.Less(t, held, uint64(2*issuecap.DefaultMaxBytes), "the result holds %d MB", held>>20)
	runtime.KeepAlive(kept)
}

// TestALongTextWrittenWithManyIssuesIsLimited has one long text that is short to
// repeat, and that output writes again for each issue: a result is as large as
// what is written from it, not as what it shares with the document.
func TestALongTextWrittenWithManyIssuesIsLimited(t *testing.T) {
	const count = 1000
	long := strings.Repeat("a", 100_000)
	properties := func(schema string) string {
		var b strings.Builder
		for i := range count {
			fmt.Fprintf(&b, "        p%d: %s\n", i, schema)
		}
		return b.String()
	}
	usedBy := func(path, operationID string) string {
		return "openapi: 3.0.3\ninfo: {title: t, version: '1'}\nx-long: &long " + long + "\nx-ref: &ref '#/components/schemas/" + long + "'\npaths:\n  /" + path +
			":\n    get:\n      operationId: " + operationID + `
      responses: {'200': {description: d, content: {application/json: {schema: {$ref: '#/components/schemas/Big'}}}}}
components:
  schemas:
    Big:
      type: object
      properties:
`
	}
	for _, tt := range []struct{ name, doc string }{
		{"operationId", usedBy("a", long) + properties("{type: bogus}")},
		{"path of the operation", usedBy(long, "''") + properties("{type: bogus}")},
		{"$ref", usedBy("a", "a") + properties("{$ref: *ref }")},
		{"enum member", usedBy("a", "a") + properties("{type: integer, enum: [1, *long ]}")},
		{"text in a list", usedBy("a", "a") + properties("{type: integer, enum: [1, [*long ]]}")},
		{"text in an object", usedBy("a", "a") + properties("{type: integer, enum: [1, {k: *long }]}")},
		{"key of an object", usedBy("a", "a") + properties("{type: integer, enum: [1, {*long : 1}]}")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			// Without a limit each document writes 100 MB.
			const limit = 4 << 20
			result := validateWith(t, tt.doc, WithMaxIssueBytes(limit))
			require.GreaterOrEqual(t, result.ErrorCount+result.WarningCount, count)
			assert.NotEmpty(t, append(result.Errors, result.Warnings...))

			const most = 3 * limit
			written := 0
			for _, list := range [][]ValidationError{result.Errors, result.Warnings} {
				encoded, err := json.MarshalIndent(list, "", "  ")
				require.NoError(t, err)
				written += len(encoded)
			}
			assert.Less(t, written, most, "JSON of %d MB", written>>20)

			text := 0
			for _, line := range result.ToParseResult().Warnings {
				text += len(line)
			}
			assert.Less(t, text, most, "text of %d MB", text>>20)
		})
	}
}

func TestTheSizeOfAnIssueIsWhatOutputWritesOfIt(t *testing.T) {
	base := ValidationError{Path: "abc", Message: "de"}
	require.Equal(t, 5+issueOverhead, issueSize(base))
	for _, tt := range []struct {
		name  string
		value any
		ctx   *issues.OperationContext
		more  int
	}{
		{"a string", "12345", nil, 5},
		{"a number", 7, nil, 0},
		{"a list", []any{"123", 4}, nil, 3 + 2*valueOverhead},
		{"an object", map[string]any{"key": "1234", "k": nil}, nil, 3 + 4 + 1 + 2*valueOverhead},
		// Each level is indented by two more.
		{"a list in a list", []any{[]any{"1"}}, nil, 1 + 2*valueOverhead + 2},
		{"objects in an object", map[string]any{"k": map[string]any{"l": map[string]any{"m": "1"}}}, nil, 4 + 3*valueOverhead + 2 + 4},
		{"an operation", nil, &issues.OperationContext{Method: "GET", Path: "/abcd", OperationID: "id"}, 3 + 5 + 2},
	} {
		t.Run(tt.name, func(t *testing.T) {
			issue := base
			issue.Value, issue.OperationContext = tt.value, tt.ctx
			assert.Equal(t, 5+issueOverhead+tt.more, issueSize(issue))
		})
	}
}

// TestTheSizeOfAValueHasAnEnd covers a document built in Go, where a value can
// hold itself or share its parts many times over. The size is one number
// whatever order an object is read in, since it decides which issues are kept.
func TestTheSizeOfAValueHasAnEnd(t *testing.T) {
	list := []any{"a", nil}
	list[1] = list
	object := map[string]any{}
	object["again"] = object
	shared := []any{"a"}
	for range 60 {
		shared = []any{shared, shared}
	}
	large := strings.Repeat("a", maxValueSize/2)
	unequal := map[string]any{"a": large, "b": large, "c": large + large, "d": "x", "e": large[:maxValueSize/3]}
	for _, value := range []any{list, object, shared, unequal} {
		for range 50 {
			require.Equal(t, maxValueSize+issueOverhead, issueSize(ValidationError{Value: value}))
		}
	}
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
