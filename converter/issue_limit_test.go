package converter

import (
	"fmt"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/issuecap"
	"github.com/erraggy/oastools/internal/stringutil"
	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// limitCase is a document whose conversion reports issues of several
// severities, with a $ref past a component in some of the messages.
type limitCase struct {
	name, doc, target string
}

func limitCases() []limitCase {
	var down, up strings.Builder
	down.WriteString(`openapi: 3.1.0
info: {title: t, version: '1', summary: s}
servers: [{url: 'https://a.example/{v}', variables: {v: {default: one}}}, {url: 'https://b.example'}]
paths:
`)
	for i := range 12 {
		// The third header of each names a parameter the conversion removes, and
		// the operations of one path share a deep $ref with those of another, so
		// some lost references have one place they were written at and some have
		// several.
		fmt.Fprintf(&down, `  /p%[1]d:
    summary: dropped
    trace: {responses: {'200': {description: d}}}
    post:
      parameters:
        - {name: c, in: cookie, schema: {type: string}}
        - {name: q, in: query, schema: {$ref: 'other.yaml#/A%[1]d'}}
        - {name: r, in: query, schema: {$ref: '#/components/schemas/N', writeOnly: true}}
        - {$ref: '#/paths/~1p%[2]d/post/parameters/0'}
        - {$ref: '#/paths/~1p0/post/parameters/0'}
      responses:
        '200':
          description: d
          headers:
            A: {schema: {type: string}}
            B: {$ref: '#/paths/~1p%[1]d/post/responses/200/headers/A'}
`, i, (i+1)%12)
	}
	down.WriteString(`components:
  schemas:
    N: {type: [string, 'null'], writeOnly: true, deprecated: true, if: {type: string}}
`)

	up.WriteString(`swagger: '2.0'
info: {title: t, version: '1', termsOfService: free text here}
host: a.example
paths:
`)
	for i := range 12 {
		fmt.Fprintf(&up, `  /p%[1]d:
    get:
      consumes: [application/json]
      parameters:
        - {name: a, in: query, type: array, collectionFormat: tsv, items: {type: string}, x-deprecated: true}
        - {$ref: 'other.yaml#/P%[1]d'}
      responses: {'200': {description: d, schema: {$ref: '#/definitions/a~1b', x-nullable: true}}}
`, i)
	}
	up.WriteString(`definitions:
  a/b: {type: string, x-nullable: true, x-example: e}
  Pair: {type: array, items: [{type: string}]}
  Use: {type: object, properties: {p: {$ref: '#/definitions/Pair/items/0', x-nullable: true}}}
`)
	return []limitCase{
		{"3.1 to 2.0", down.String(), "2.0"},
		{"3.1 to 3.0", down.String(), "3.0.3"},
		{"2.0 to 3.0", up.String(), "3.0.3"},
		{"2.0 to 3.1", up.String(), "3.1.0"},
	}
}

func parseForLimit(t *testing.T, doc string) *parser.ParseResult {
	t.Helper()
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(doc)), parser.WithSourceMap(true))
	require.NoError(t, err)
	require.Empty(t, parsed.Errors)
	require.NotNil(t, parsed.SourceMap)
	return parsed
}

func convertWith(t *testing.T, parsed *parser.ParseResult, target string, opts ...Option) *ConversionResult {
	t.Helper()
	result, err := ConvertWithOptions(append([]Option{WithParsed(*parsed), WithSourceMap(parsed.SourceMap), WithTargetVersion(target)}, opts...)...)
	require.NoError(t, err)
	return result
}

func TestALimitKeepsTheFirstIssuesAndCountsTheRest(t *testing.T) {
	for _, tt := range limitCases() {
		t.Run(tt.name, func(t *testing.T) {
			parsed := parseForLimit(t, tt.doc)
			all := convertWith(t, parsed, tt.target, WithMaxIssues(-1), WithMaxIssueBytes(-1))
			total := len(all.Issues)
			require.Greater(t, total, 10)
			require.Zero(t, all.OmittedIssues)
			require.Equal(t, total, all.InfoCount+all.WarningCount+all.CriticalCount)
			require.Equal(t, all.Issues, convertWith(t, parsed, tt.target).Issues, "the default limits")

			for _, limit := range []int{1, 2, 7, total / 2, total - 1, total, total + 5} {
				// The passes range over maps, so each run finds the issues in another order.
				for run := range 20 {
					got := convertWith(t, parsed, tt.target, WithMaxIssues(limit), WithMaxIssueBytes(-1))
					kept := min(limit, total)
					require.Equal(t, all.Issues[:kept], got.Issues, "limit %d, run %d", limit, run)
					require.Equal(t, total-kept, got.OmittedIssues, "limit %d", limit)
					require.Equal(t, all.InfoCount, got.InfoCount)
					require.Equal(t, all.WarningCount, got.WarningCount)
					require.Equal(t, all.CriticalCount, got.CriticalCount)
					require.Equal(t, all.Success, got.Success)
					require.Equal(t, all.Document, got.Document)
				}
			}

			budget := 0
			for _, issue := range all.Issues[:5] {
				budget += issueSize(issue)
			}
			got := convertWith(t, parsed, tt.target, WithMaxIssues(-1), WithMaxIssueBytes(budget+1))
			require.Equal(t, all.Issues[:6], got.Issues)
			require.Equal(t, total-6, got.OmittedIssues)
		})
	}
}

func TestTheLimitCasesHoldWhatALimitCouldGetWrong(t *testing.T) {
	down := limitCases()[0]
	all := convertWith(t, parseForLimit(t, down.doc), down.target, WithMaxIssues(-1), WithMaxIssueBytes(-1))
	assert.Positive(t, all.InfoCount)
	assert.Positive(t, all.WarningCount)
	assert.Positive(t, all.CriticalCount)
	var located, quoted int
	for _, issue := range all.Issues {
		assert.NotContains(t, issue.Message+issue.Context, "x-oastools")
		if issue.HasLocation() {
			located++
		}
		if strings.Contains(issue.Message, "#/paths/~1p") {
			quoted++
		}
	}
	assert.Positive(t, located)
	assert.Less(t, located, len(all.Issues))
	assert.Greater(t, quoted, 12)
}

func TestACriticalIssueThatIsNotListedStillFailsTheConversion(t *testing.T) {
	doc := `openapi: 3.1.0
info: {title: t, version: '1', summary: s}
paths: {}
webhooks: {w: {post: {responses: {'200': {description: d}}}}}
`
	parsed := parseForLimit(t, doc)
	got := convertWith(t, parsed, "2.0", WithMaxIssues(1))
	require.Len(t, got.Issues, 1)
	require.Equal(t, SeverityWarning, got.Issues[0].Severity)
	assert.Equal(t, 1, got.OmittedIssues)
	assert.Equal(t, 1, got.CriticalCount)
	assert.True(t, got.HasCriticalIssues())
	assert.False(t, got.Success)

	// The result handed on says so too.
	warnings := got.ToParseResult().Warnings
	require.Len(t, warnings, 2)
	assert.Equal(t, "[critical] 1 more conversion issue(s) are not listed (1 critical, 0 warning(s), 0 info)", warnings[1])

	c := New()
	c.StrictMode, c.MaxIssues = true, 1
	result, err := c.ConvertParsed(*parsed, "2.0")
	require.ErrorContains(t, err, "1 critical issue(s), 1 warning(s)")
	assert.Equal(t, 1, result.OmittedIssues)
}

func TestWhatToParseResultSaysOfIssuesNotListed(t *testing.T) {
	last := func(r ConversionResult) string {
		warnings := r.ToParseResult().Warnings
		return warnings[len(warnings)-1]
	}
	listed := []ConversionIssue{{Path: "p", Message: "m", Severity: SeverityWarning}, {Path: "p", Message: "n", Severity: SeverityInfo}}
	assert.Equal(t, "[warning] 3 more conversion issue(s) are not listed (0 critical, 1 warning(s), 2 info)",
		last(ConversionResult{Issues: listed, OmittedIssues: 3, WarningCount: 2, InfoCount: 3}))
	assert.Equal(t, "[info] 2 more conversion issue(s) are not listed (0 critical, 0 warning(s), 2 info)",
		last(ConversionResult{Issues: listed, OmittedIssues: 2, WarningCount: 1, InfoCount: 3}))
	listed = append(listed, ConversionIssue{Path: "q", Message: "m", Severity: SeverityCritical})
	assert.Equal(t, "[critical] 1 more conversion issue(s) are not listed (1 critical, 0 warning(s), 0 info)",
		last(ConversionResult{Issues: listed, OmittedIssues: 1, CriticalCount: 2, WarningCount: 1, InfoCount: 1}))
	listed = listed[:2]
	assert.Len(t, (&ConversionResult{Issues: listed, WarningCount: 1, InfoCount: 1}).ToParseResult().Warnings, 2)
}

func TestInfoMessagesLeftOutTakeNoneOfTheLimit(t *testing.T) {
	down := limitCases()[0]
	parsed := parseForLimit(t, down.doc)
	unlimited := []Option{WithIncludeInfo(false), WithMaxIssues(-1), WithMaxIssueBytes(-1)}
	all := convertWith(t, parsed, "2.0", unlimited...)
	require.Greater(t, len(all.Issues), 20)
	for _, issue := range all.Issues {
		require.NotEqual(t, SeverityInfo, issue.Severity)
	}
	for _, limit := range []int{1, 20, len(all.Issues)} {
		got := convertWith(t, parsed, "2.0", WithIncludeInfo(false), WithMaxIssues(limit))
		require.Equal(t, all.Issues[:limit], got.Issues)
		require.Equal(t, len(all.Issues)-limit, got.OmittedIssues)
		require.Zero(t, got.InfoCount)
		require.Equal(t, all.WarningCount, got.WarningCount)
		require.Equal(t, all.CriticalCount, got.CriticalCount)
	}
}

// A failed strict conversion returns its info messages whatever IncludeInfo
// says, and one that passes returns none of them.
func TestStrictModeWithoutInfoMessages(t *testing.T) {
	down := limitCases()[0]
	parsed := parseForLimit(t, down.doc)
	c := &Converter{StrictMode: true, MaxIssues: -1, MaxIssueBytes: -1}
	all, err := c.ConvertParsed(*parsed, "2.0")
	require.Error(t, err)
	require.Positive(t, all.InfoCount)
	require.Equal(t, convertWith(t, parsed, "2.0", WithSourceMap(nil), WithMaxIssues(-1), WithMaxIssueBytes(-1)).Issues, all.Issues, "in the one order")

	// Info messages are not what the caller asked to see, so they are listed only
	// where every warning and critical issue is.
	var asked, info []ConversionIssue
	for _, issue := range all.Issues {
		if issue.Severity == SeverityInfo {
			info = append(info, issue)
		} else {
			asked = append(asked, issue)
		}
	}
	total := len(all.Issues)
	require.NotEqual(t, asked, all.Issues[:len(asked)], "an info message sorts among the others")
	check := func(got *ConversionResult, limit int) {
		var gotAsked, gotInfo []ConversionIssue
		for _, issue := range got.Issues {
			if issue.Severity == SeverityInfo {
				gotInfo = append(gotInfo, issue)
			} else {
				gotAsked = append(gotAsked, issue)
			}
		}
		require.Equal(t, asked[:min(limit, len(asked))], gotAsked, "limit %d", limit)
		require.Len(t, gotInfo, min(limit, total)-len(gotAsked), "limit %d", limit)
		if len(gotInfo) > 0 {
			require.Equal(t, info[:len(gotInfo)], gotInfo, "limit %d", limit)
		}
		require.Equal(t, total-min(limit, total), got.OmittedIssues)
		require.Equal(t, all.InfoCount, got.InfoCount)
		require.Equal(t, all.WarningCount, got.WarningCount)
		require.Equal(t, all.CriticalCount, got.CriticalCount)
	}
	for _, limit := range []int{1, 3, len(asked) - 1, len(asked), len(asked) + 4, total - 1, total, total + 1} {
		for range 20 {
			c.MaxIssues = limit
			got, err := c.ConvertParsed(*parsed, "2.0")
			require.Error(t, err)
			check(got, limit)
		}
	}
	c.MaxIssues = total
	got, err := c.ConvertParsed(*parsed, "2.0")
	require.Error(t, err)
	assert.Equal(t, all.Issues, got.Issues, "the issues kept are listed in the one order")
	c.MaxIssues, c.MaxIssueBytes = -1, 0
	for _, issue := range asked[:3] {
		c.MaxIssueBytes += issueSize(issue)
	}
	got, err = c.ConvertParsed(*parsed, "2.0")
	require.Error(t, err)
	check(got, 3)
	c.MaxIssueBytes = -1

	// With IncludeInfo they count as any other, since the caller asked for them.
	c.IncludeInfo, c.MaxIssues = true, len(asked)
	got, err = c.ConvertParsed(*parsed, "2.0")
	require.Error(t, err)
	assert.Equal(t, all.Issues[:len(asked)], got.Issues)
	c.IncludeInfo = false

	clean := parseForLimit(t, `openapi: 3.0.3
info: {title: t, version: '1'}
paths: {}
document: {}
components: {schemas: {A: {type: string, nullable: true}, B: {type: string, nullable: true}}}
`)
	c.MaxIssues = 1
	passed, err := c.ConvertParsed(*clean, "3.1.0")
	require.NoError(t, err)
	assert.True(t, passed.Success)
	assert.Empty(t, passed.Issues)
	assert.NotNil(t, passed.Issues)
	assert.Zero(t, passed.InfoCount)
	assert.Zero(t, passed.OmittedIssues)

	// Not converting says so whatever is asked for, and leaves nothing behind
	// for the next run.
	c = &Converter{SourceMap: clean.SourceMap, StrictMode: true}
	_, err = c.ConvertParsed(*parsed, "2.0")
	require.Error(t, err)
	c.StrictMode = false
	quiet, err := c.ConvertParsed(*clean, "3.1.0")
	require.NoError(t, err)
	assert.Empty(t, quiet.Issues)
	same, err := c.ConvertParsed(*clean, "3.0.3")
	require.NoError(t, err)
	require.Len(t, same.Issues, 1)
	assert.Equal(t, 4, same.Issues[0].Line, "the issue is at 'document', which this source has a key of")
	assert.Equal(t, 1, same.InfoCount)
}

func TestTheDefaultLimitsAreTheSharedOnes(t *testing.T) {
	// One operation with more cookie parameters than the default keeps issues.
	const over = issuecap.DefaultMax + 50
	doc := "openapi: 3.0.3\ninfo: {title: t, version: '1'}\npaths:\n  /a:\n    get:\n      responses: {'200': {description: d}}\n      parameters: [" +
		strings.TrimSuffix(strings.Repeat("{name: c, in: cookie, schema: {type: string}},", over), ",") + "]\n"
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(doc)))
	require.NoError(t, err)
	c := New()
	// A second run of one Converter starts from nothing.
	for range 2 {
		got, err := c.ConvertParsed(*parsed, "2.0")
		require.NoError(t, err)
		assert.Len(t, got.Issues, issuecap.DefaultMax)
		assert.Equal(t, 50, got.OmittedIssues)
		assert.Equal(t, over, got.CriticalCount)
	}
	c.MaxIssues, c.MaxIssueBytes = -1, -1
	unlimited, err := c.ConvertParsed(*parsed, "2.0")
	require.NoError(t, err)
	assert.Len(t, unlimited.Issues, over)
	assert.Zero(t, unlimited.OmittedIssues)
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
	// One path of 100 KB with 5,000 cookie parameters under it: every issue
	// holds the path, which without a limit is 500 MB of issues from 330 KB.
	doc := "openapi: 3.0.3\ninfo: {title: t, version: '1'}\npaths:\n  /" + strings.Repeat("a", 100_000) +
		": {get: {parameters: [" + strings.Repeat("{name: c, in: cookie, schema: {type: string}},", 5000) +
		"{name: q, in: query, schema: {type: string}}], responses: {'200': {description: d}}}}\n"
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(doc)))
	require.NoError(t, err)
	held, kept := heapAfter(func() any {
		result, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion("2.0"))
		require.NoError(t, err)
		return result
	})
	result := kept.(*ConversionResult)
	assert.GreaterOrEqual(t, result.CriticalCount, 5000)
	assert.Positive(t, result.OmittedIssues)
	assert.NotEmpty(t, result.Issues)
	// The default size, with room for what else the run holds.
	t.Logf("the result holds %.1f MiB", float64(held)/(1<<20))
	assert.Less(t, held, uint64(2*issuecap.DefaultMaxBytes), "the result holds %d MB", held>>20)
	// Or the source would be freed during the run, and hide as much of the result.
	runtime.KeepAlive(parsed)
	runtime.KeepAlive(kept)
}

func TestALongRefUsedManyTimesIsQuotedInPart(t *testing.T) {
	var b strings.Builder
	b.WriteString("openapi: 3.1.0\ninfo: {title: t, version: '1'}\npaths:\n")
	for i := range 1000 {
		fmt.Fprintf(&b, "  /b%d: {get: {parameters: [{name: q, in: query, schema: {$ref: '#/components/schemas/default'}}], responses: {'200': {description: d}}}}\n", i)
	}
	b.WriteString("components: {schemas: {default: {$ref: 'other.yaml#/" + strings.Repeat("a", 100_000) + "'}}}\n")
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(b.String())))
	require.NoError(t, err)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	result, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion("2.0"))
	runtime.ReadMemStats(&after)
	require.NoError(t, err)
	assert.Len(t, result.Issues, 2000)
	assert.Zero(t, result.OmittedIssues)
	allocated := after.TotalAlloc - before.TotalAlloc
	assert.Less(t, allocated, uint64(30<<20), "the conversion allocated %d MB", allocated>>20)
}

// allocatedBy is how much converting doc allocates, and the result.
func allocatedBy(t *testing.T, doc, target string) (uint64, *ConversionResult) {
	t.Helper()
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(doc)))
	require.NoError(t, err)
	require.Empty(t, parsed.Errors)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	result, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion(target))
	runtime.ReadMemStats(&after)
	require.NoError(t, err)
	return after.TotalAlloc - before.TotalAlloc, result
}

// The document's consumes and produces name every media type an operation does,
// and each was added to a new list holding those before it.
func TestManyMediaTypesAreGatheredOnce(t *testing.T) {
	const count = 3000
	names := func(prefix string) []string {
		out := make([]string, count)
		for i := range out {
			out[i] = fmt.Sprintf("%s/m%04d", prefix, i)
		}
		return out
	}
	var ops, codes strings.Builder
	for i := range count {
		// Backwards, so that the order they are found in is not the one written.
		n := count - 1 - i
		fmt.Fprintf(&ops, "  /p%04[1]d: {post: {requestBody: {content: {z/z: {}, a/m%04[2]d: {}}}, responses: {'200': {description: d, content: {b/m%04[2]d: {}}}, default: {description: d, content: {c/c: {}}}}}}\n", i, n)
	}
	allocated, result := allocatedBy(t, "openapi: 3.0.3\ninfo: {title: t, version: '1'}\npaths:\n"+ops.String(), "2.0")
	doc := result.Document.(*parser.OAS2Document)
	assert.Equal(t, append(names("a"), "z/z"), doc.Consumes)
	assert.Equal(t, append(names("b"), "c/c"), doc.Produces)
	assert.Equal(t, []string{"a/m2999", "z/z"}, doc.Paths["/p0000"].Post.Consumes)
	assert.Equal(t, []string{"b/m2999", "c/c"}, doc.Paths["/p0000"].Post.Produces)
	assert.Less(t, allocated, uint64(60<<20), "the operations allocated %d MB", allocated>>20)

	// The same media types under the responses of one operation, and under the
	// responses of the components.
	for i := range count {
		fmt.Fprintf(&codes, "x%[1]d: {description: d, content: {b/m%04[1]d: {}}}, ", count-1-i)
	}
	allocated, result = allocatedBy(t, "openapi: 3.0.3\ninfo: {title: t, version: '1'}\npaths: {}\ncomponents: {responses: {"+codes.String()+"}}\n", "2.0")
	assert.Equal(t, names("b"), result.Document.(*parser.OAS2Document).Produces)
	assert.Less(t, allocated, uint64(60<<20), "the components allocated %d MB", allocated>>20)

	responses := &parser.Responses{Codes: make(map[string]*parser.Response, count)}
	for i, name := range names("b") {
		responses.Codes[fmt.Sprintf("x%d", i)] = &parser.Response{Description: "d", Content: map[string]*parser.MediaType{name: {}}}
	}
	source := &parser.OAS3Document{
		OpenAPI: "3.0.3", OASVersion: parser.OASVersion303, Info: &parser.Info{Title: "t", Version: "1"},
		Paths: parser.Paths{"/p": {Get: &parser.Operation{Responses: responses}}},
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	result, err := New().ConvertParsed(parser.ParseResult{Document: source, Version: "3.0.3", OASVersion: parser.OASVersion303}, "2.0")
	runtime.ReadMemStats(&after)
	require.NoError(t, err)
	assert.Equal(t, names("b"), result.Document.(*parser.OAS2Document).Paths["/p"].Get.Produces)
	allocated = after.TotalAlloc - before.TotalAlloc
	assert.Less(t, allocated, uint64(60<<20), "one operation allocated %d MB", allocated>>20)
}

func TestMediaTypeNamesHoldsEachOnce(t *testing.T) {
	var none mediaTypeNames
	assert.Nil(t, none.sorted())
	none.add(nil)
	assert.Equal(t, []string{}, none.sorted(), "a list was added, with nothing in it")

	// Either side of the length at which the names are indexed.
	want := make([]string, 0, 3*maxScannedNames)
	for i := range 3 * maxScannedNames {
		want = append(want, fmt.Sprintf("m%03d", i))
		var m mediaTypeNames
		for _, name := range slices.Backward(want) {
			m.add([]string{name, want[0], name})
		}
		m.add(want)
		assert.Equal(t, want, m.sorted())
	}
}

// A second run of one Converter starts with no media types and no servers of the
// first.
func TestAConverterCarriesNothingIntoTheNextRun(t *testing.T) {
	down := `openapi: 3.0.3
info: {title: t, version: '1'}
paths: {/p: {post: {requestBody: {content: {TYPE: {}}}, responses: {'200': {description: d, content: {TYPE: {}}}}}}}
`
	up := `swagger: '2.0'
info: {title: t, version: '1'}
host: HOST
paths: {/p: {get: {schemes: [https], responses: {'200': {description: d}}}}}
`
	c := New()
	for _, name := range []string{"a/b", "c/d"} {
		parsed := parseForLimit(t, strings.ReplaceAll(down, "TYPE", name))
		result, err := c.ConvertParsed(*parsed, "2.0")
		require.NoError(t, err)
		doc := result.Document.(*parser.OAS2Document)
		assert.Equal(t, []string{name}, doc.Consumes)
		assert.Equal(t, []string{name}, doc.Produces)

		host := strings.ReplaceAll(name, "/", ".")
		parsed = parseForLimit(t, strings.ReplaceAll(up, "HOST", host))
		result, err = c.ConvertParsed(*parsed, "3.0.3")
		require.NoError(t, err)
		servers := result.Document.(*parser.OAS3Document).Paths["/p"].Get.Servers
		require.Len(t, servers, 1)
		assert.Equal(t, "https://"+host+"/", servers[0].URL)
	}
}

func TestALongHostIsWrittenOncePerScheme(t *testing.T) {
	const ops = 1000
	host := strings.Repeat("h", 50_000)
	var b strings.Builder
	b.WriteString("swagger: '2.0'\ninfo: {title: t, version: '1'}\nhost: " + host + "\nbasePath: /b\nschemes: [https]\npaths:\n")
	for i := range ops {
		fmt.Fprintf(&b, "  /p%d: {get: {schemes: [https, wss, https], responses: {'200': {description: d}}}}\n", i)
	}
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(b.String())))
	require.NoError(t, err)
	held, kept := heapAfter(func() any {
		result, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion("3.0.3"), WithMaxOutputBytes(-1))
		require.NoError(t, err)
		return result
	})
	doc := kept.(*ConversionResult).Document.(*parser.OAS3Document)
	https := parser.Server{URL: "https://" + host + "/b", Description: "Server with https scheme"}
	wss := parser.Server{URL: "wss://" + host + "/b", Description: "Server with wss scheme"}
	require.Equal(t, []*parser.Server{&https}, doc.Servers)
	first, last := doc.Paths["/p0"].Get.Servers, doc.Paths["/p999"].Get.Servers
	for _, servers := range [][]*parser.Server{first, last} {
		require.Equal(t, []*parser.Server{&https, &wss, &https}, servers)
	}
	// Each place has a server of its own, though the texts are shared.
	first[0].Description = "changed"
	assert.Equal(t, &https, first[2])
	assert.Equal(t, &https, last[0])
	assert.Equal(t, &https, doc.Servers[0])
	assert.Less(t, held, uint64(10<<20), "the result holds %d MB", held>>20)
	runtime.KeepAlive(kept)
}

// Two issues can agree in everything but whether their path is one the source
// has. The one with no location comes first, as it does where the source map
// knows the other's line.
func TestAnIssueWithNoSourcePathComesBeforeOneWithIt(t *testing.T) {
	parsed := parseForLimit(t, "openapi: 3.0.3\ninfo: {title: t, version: '1'}\npaths: {}\n")
	for _, locatedFirst := range []bool{true, false} {
		for _, limit := range []int{1, 2} {
			c := &Converter{SourceMap: parsed.SourceMap, MaxIssues: limit}
			c.issues = c.newKeeper()
			result := &ConversionResult{}
			add := []func(){
				func() { c.addIssue(result, docpath.RouteOf("info"), "m", SeverityCritical) },
				func() {
					c.addIssueAt(result, docpath.RouteOf("info"), ConversionIssue{Message: "m", Severity: SeverityCritical}, false)
				},
			}
			if !locatedFirst {
				add[0], add[1] = add[1], add[0]
			}
			add[0]()
			add[1]()
			c.finishIssues(result)
			require.Len(t, result.Issues, limit)
			assert.Equal(t, ConversionIssue{Path: "info", Message: "m", Severity: SeverityCritical}, result.Issues[0])
			if limit == 2 {
				assert.Equal(t, 2, result.Issues[1].Line)
			}
			assert.Equal(t, 2, result.CriticalCount)
			assert.Equal(t, 2-limit, result.OmittedIssues)
		}
	}
}

// longTextCases are documents that write a text of 50,000 characters wherever a
// message quotes something from the document.
func longTextCases() []limitCase {
	long := strings.Repeat("a", 50_000)
	fill := strings.NewReplacer("LONG", long)
	from3 := fill.Replace(`openapi: 3.2.0-LONG
info: {title: t, version: '1'}
x-long: &long LONG
basePath: /b
servers:
  - url: 'https://LONG.example/{LONG}'
    variables: {LONG: {default: LONG, enum: [LONG, b, LONGc]}}
  - {url: 'LONG://h/'}
security: [{'https://LONG': []}, {'#/components/securitySchemes/LONG': []}, {LONGnone: []}]
paths:
  /missing: {servers: [{url: 'https://h/{LONG}'}, {url: 'LONG://h'}, {url: 'LONGb://h'}], get: {responses: {'200': {description: d}}}}
  /external: {$ref: 'https://e.example/LONG'}
  /nowhere: {$ref: '#/components/pathItems/LONG'}
  /reached: {$ref: '#/components/pathItems/Shared'}
  /again: {$ref: '#/components/pathItems/Shared'}
  /LONG: {get: {parameters: [{name: c, in: cookie, schema: {type: string}}], responses: {'200': {description: d}}}}
  /body: {post: {requestBody: {$ref: '#/paths/~1p/put/requestBody'}, responses: {'200': {description: d}}}}
  /p:
    additionalOperations: {LONG: {responses: {'200': {description: d}}}}
    post:
      requestBody: {$ref: '#/components/requestBodies/LONGnone'}
      parameters:
        - {name: a, in: query, x-LONG: 1, schema: {type: string, x-LONG: 2}}
        - {name: b, in: query, style: *long, schema: {type: *long}}
        - {name: c, in: query, schema: {$ref: 'o.yaml#/LONG'}}
        - {name: d, in: query, schema: {$schema: 'https://d.example/LONG', $ref: '#/components/schemas/S', maxLength: 5}}
        - {name: e, in: query, schema: {type: string}, examples: {LONG: {value: 1}}}
        - {$ref: 'o.yaml#/LONG'}
        - {$ref: '#/components/parameters/LONGcookie'}
        - {$ref: '#/components/parameters/LONGloop'}
        - {$ref: '#/paths/~1LONG/get/parameters/0'}
      responses:
        '200':
          description: d
          headers:
            A: {$ref: 'o.yaml#/LONG'}
            B: {schema: {type: string}, style: *long}
            C: {$ref: '#/components/headers/LONG'}
            D: {$ref: '#/components/headers/LONGnone'}
            E: {$ref: '#/components/headers/LONGblank'}
          content:
            'a/LONG': {schema: {type: string}}
            'b/LONG': {schema: {type: string}}
    put:
      requestBody: {name: n, content: {'a/LONG': {schema: {type: string}}, 'b/LONG': {schema: {type: string}}}}
      responses: {'200': {description: d}}
components:
  headers: {LONG: {schema: {type: string}}, LONGblank: }
  requestBodies:
    Unused: {content: {'c/LONG': {schema: {type: string}}}}
    LONG: {content: {'a/LONG': {schema: {type: string}}, 'b/LONG': {}}}
  parameters:
    LONG: {name: q, in: query, schema: {type: string}}
    LONGcookie: {name: q, in: cookie, schema: {type: string}}
    LONGloop: {$ref: '#/components/parameters/LONGloop'}
    LONGext: {$ref: 'o.yaml#/LONG'}
  pathItems:
    Shared: {get: {operationId: *long, responses: {'200': {description: d}}}}
  securitySchemes:
    LONG: {type: http, scheme: basic}
    H: {type: http, scheme: *long}
    R: {$ref: '#/components/securitySchemes/LONG'}
    N: {$ref: '#/components/securitySchemes/LONGnone'}
    X: {$ref: 'https://e.example/LONG'}
    L: {$ref: '#/components/securitySchemes/LONGloop'}
    LONGloop: {$ref: '#/components/securitySchemes/L'}
  schemas:
    S: {type: string}
    RW: {type: string, readOnly: true, writeOnly: true}
    CN: {type: [string, 'null'], const: a}
    NR: {$ref: '#/components/schemas/S', nullable: true}
    I: {$ref: '#/components/schemas/LONG', maxLength: 5}
    J: {$schema: 'https://d.example/LONG', $ref: '#/components/schemas/S', maxLength: 5}
    K: {$ref: '#/components/schemas/LONG', nullable: true}
    D: {type: object, required: [LONG], discriminator: {propertyName: LONG, defaultMapping: *long, x-LONG: 1, x-LONGb: 2}}
    U: {$schema: 'https://d.example/LONG', $ref: '#/components/schemas/S', title: t, nullable: true}
    V: {$schema: 'https://d.example/LONG', anyOf: [{type: string}, {type: 'null'}], const: 1}
    LONG: {type: object, properties: {p: {type: string}}}
    W: {$ref: '#/components/schemas/LONG', title: t}
    Y: {$ref: '#/components/schemas/LONG/properties/p', title: t}
`)
	from2 := fill.Replace(`swagger: '2.0'
info: {title: t, version: '1'}
x-long: &long LONG
host: LONG.example
basePath: /LONG
schemes: [*long, http]
x-LONG: {a: b}
x-servers: [{url: 'https://LONG.example/LONG'}]
paths:
  /nowhere: {$ref: '#/x-LONGnone'}
  /odd: {$ref: '#/x-LONG'}
  /p:
    parameters: [{$ref: 'o.yaml#/LONG'}]
    get:
      schemes: [*long]
      x-servers: [{url: 'https://LONG.example/LONG'}]
      parameters:
        - {name: a, in: query, type: array, items: {type: string}, collectionFormat: *long}
        - {name: n, in: query, type: array, items: {type: array, items: {type: string}, collectionFormat: *long}}
        - {name: x, in: query, type: string, x-deprecated: *long}
      responses: {'200': {description: d, schema: {type: file, format: *long}}}
    post:
      consumes: [application/json, 'a/LONG']
      parameters: [{$ref: '#/parameters/LONG'}]
      responses: {'200': {description: d}}
    put:
      consumes: ['a/LONG', 'b/LONG', 'application/x-www-form-urlencoded; a=LONG', 'application/x-www-form-urlencoded; b=LONG', 'multipart/form-data; a=LONG']
      parameters:
        - {name: a, in: formData, type: array, items: {type: string}, collectionFormat: multi}
        - {name: b, in: formData, type: array, items: {type: string}, collectionFormat: *long}
      responses: {'200': {description: d}}
parameters:
  LONG: {name: b, in: body, schema: {type: string}}
securityDefinitions:
  O: {type: oauth2, flow: *long, scopes: {}}
definitions:
  a/LONG: {type: string}
  U: {$ref: '#/definitions/LONG', x-nullable: true, x-deprecated: *long}
  LONG: {type: string, properties: {p: {type: string}}}
  S: {$schema: 'https://d.example/LONG', $ref: '#/definitions/LONG', x-deprecated: true}
  T: {$ref: '#/definitions/LONG/properties/p', x-nullable: true}
  R: {$ref: '#/definitions/LONG', x-deprecated: true}
  E: {$ref: '#/definitions/LONG/properties/p', x-write-only: true}
`)
	// No text here is long, and the lists are.
	var servers strings.Builder
	for i := range 500 {
		fmt.Fprintf(&servers, "{url: '//h%d/{v%d}'},", i, i)
	}
	list := "servers: [" + servers.String() + "{url: 'https://h/'}]"
	manyServers := "openapi: 3.0.3\ninfo: {title: t, version: '1'}\n" + list + "\npaths: {/p: {" + list + ", get: {responses: {'200': {description: d}}}}}\n"
	return []limitCase{
		{"3.2 to 2.0", from3, "2.0"},
		{"3.2 to 3.0", from3, "3.0.3"},
		{"2.0 to 3.0", from2, "3.0.3"},
		{"2.0 to 3.1", from2, "3.1.0"},
		{"3.0 to 2.0", strings.Replace(from3, "openapi: 3.2.0", "openapi: 3.0.3", 1), "2.0"},
		{"servers to 2.0", manyServers, "2.0"},
		{"3.0 to 3.1", strings.Replace(from3, "openapi: 3.2.0", "openapi: 3.0.3", 1), "3.1.0"},
		{"2.0 with no host to 3.0", strings.Replace(strings.NewReplacer("host: ", "x-host: ", "x-servers", "x-other").Replace(from2), "schemes: [*long, http]", "schemes: [*long]", 1), "3.0.3"},
	}
}

func TestAMessageQuotesALongTextInPart(t *testing.T) {
	for _, tt := range longTextCases() {
		t.Run(tt.name, func(t *testing.T) {
			parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(tt.doc)))
			require.NoError(t, err)
			require.Empty(t, parsed.Errors)
			result, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion(tt.target), WithApplyExtensionsBesideRef(true), WithMaxIssueBytes(-1))
			require.NoError(t, err)
			assert.Greater(t, len(result.Issues), 2)
			for _, issue := range result.Issues {
				assert.Less(t, len(issue.Message), 5000, "%s: %.150s", issue.Path[:min(60, len(issue.Path))], issue.Message)
				assert.Less(t, len(issue.Context), 5000, "%.150s: %.150s", issue.Message, issue.Context)
			}
		})
	}
}

// A name is quoted from both ends, so that a name the converter wrote by adding
// to the end of another, and two names of the document that begin alike, still
// read differently. NAME stands for the name in each document and message.
func TestAMessageTellsNamesThatBeginAlikeApart(t *testing.T) {
	const paths = "paths: {}\n"
	tests := []struct {
		name, doc, target string
		// message has each name to be quoted between « and ».
		message string
	}{
		{"request body beside a parameter", `openapi: 3.0.3
info: {title: t, version: '1'}
paths: {}
components:
  parameters: {NAME: {name: q, in: query, schema: {type: string}}, NAME_body: {name: r, in: query, schema: {type: string}}}
  requestBodies: {NAME: {content: {application/json: {schema: {type: string}}}}}
`, "2.0", `Written as parameter definition "«NAME_body_2»", since a parameter is named "«NAME»"`},
		{"request body written inline", `swagger: '2.0'
info: {title: t, version: '1'}
paths: {/p: {post: {consumes: [text/plain], parameters: [{$ref: '#/parameters/NAME'}], responses: {'200': {description: d}}}}}
parameters: {NAME: {name: b, in: body, schema: {type: string}}}
`, "3.0.3", `Request body "«NAME»" is written inline: the operation consumes other media types than the component`},
		{"custom method", `openapi: 3.2.0
info: {title: t, version: '1'}
paths: {/p: {additionalOperations: {NAME: {responses: {'200': {description: d}}}}}}
`, "2.0", `Custom HTTP method «NAME» is OAS 3.2+ only and cannot be converted to OAS 2.0`},
		{"security scheme named by a URI", `openapi: 3.2.0
info: {title: t, version: '1'}
security: [{'#/components/securitySchemes/NAME': []}]
` + paths + `components: {securitySchemes: {NAME: {type: http, scheme: basic}}}
`, "2.0", `Security scheme URI «#/components/securitySchemes/NAME» written as its name «NAME»`},
		{"undefined security scheme", `openapi: 3.0.3
info: {title: t, version: '1'}
security: [{NAME: []}]
` + paths, "2.0", `Security requirement names a security scheme the OAS 2.0 output does not define: «NAME»; the requirement is kept as written`},
		{"operationId", `openapi: 3.1.0
info: {title: t, version: '1'}
paths: {/a: {$ref: '#/components/pathItems/S'}, /b: {$ref: '#/components/pathItems/S'}}
components: {pathItems: {S: {get: {operationId: 'NAME', responses: {'200': {description: d}}}}}}
`, "2.0", `operationId "«NAME»" is dropped: another path already holds a copy of this operation`},
		{"extension of a schema", `openapi: 3.0.3
info: {title: t, version: '1'}
paths: {/p: {get: {parameters: [{name: a, in: query, x-NAME: 1, schema: {type: string, x-NAME: 2}}], responses: {'200': {description: d}}}}}
`, "2.0", `Schema extension '«x-NAME»' left out: the parameter holds another value for it`},
		{"named example", `openapi: 3.0.3
info: {title: t, version: '1'}
paths: {/p: {get: {parameters: [{name: a, in: query, schema: {type: string}, examples: {NAME: {value: 1}}}], responses: {'200': {description: d}}}}}
`, "2.0", `The one named example '«NAME»' written as 'x-example'`},
		{"server variable", `openapi: 3.0.3
info: {title: t, version: '1'}
servers: [{url: 'https://h/{NAME}', variables: {NAME: {default: v}}}]
` + paths, "2.0", `Server variable '«NAME»' is replaced by its default 'v'`},
		{"server variables with no default", `openapi: 3.0.3
info: {title: t, version: '1'}
servers: [{url: 'https://h/{NAME1}/{NAME2}'}]
` + paths, "2.0", `Server URL names a variable with no default ({«NAME1»}, {«NAME2»})`},
		{"extensions of a discriminator", `openapi: 3.1.0
info: {title: t, version: '1'}
` + paths + `components: {schemas: {D: {type: object, required: [k], discriminator: {propertyName: k, x-NAME1: 1, x-NAME2: 2}}}}
`, "2.0", `Schema discriminator carries extensions («x-NAME1», «x-NAME2») which have no OAS 2.0 equivalent; extensions dropped`},
		{"renamed component", `swagger: '2.0'
info: {title: t, version: '1'}
` + paths + `definitions: {NAME+x: {type: string}, NAME_x: {type: string}}
`, "3.0.3", `schema name "«NAME+x»" is not a valid OAS 3.x component name; renamed to "«NAME_x_2»"`},
	}
	quote := regexp.MustCompile(`«([^»]*)»`)
	for _, tt := range tests {
		for _, length := range []int{3, 124, 128, 200, 505, 20_000} {
			t.Run(fmt.Sprintf("%s of %d", tt.name, length), func(t *testing.T) {
				name := strings.Repeat("n", length)
				parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(strings.ReplaceAll(tt.doc, "NAME", name))))
				require.NoError(t, err)
				require.Empty(t, parsed.Errors)
				result, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion(tt.target))
				require.NoError(t, err)

				seen := map[string]bool{}
				want := quote.ReplaceAllStringFunc(tt.message, func(quoted string) string {
					whole := strings.ReplaceAll(strings.Trim(quoted, "«»"), "NAME", name)
					text := whole
					if len(whole) > stringutil.MaxQuotedPath {
						half := stringutil.MaxQuotedPath / 2
						text = whole[:half] + "..." + whole[len(whole)-half:]
					}
					require.False(t, seen[text], "two names of the message read the same")
					seen[text] = true
					return text
				})
				var messages []string
				for _, issue := range result.Issues {
					messages = append(messages, issue.Message)
				}
				require.Contains(t, messages, want)
			})
		}
	}
}

func TestTheSizeOfAnIssueIsAllItsText(t *testing.T) {
	assert.Equal(t, 7+issueOverhead, issueSize(ConversionIssue{Path: "path", Message: "ms", Context: "c"}))
	assert.Positive(t, issueOverhead)
}

// A $ref past a component stands as a placeholder while the document is
// converted, and an issue quotes the one written, in its message and context.
func TestAnIssueQuotesTheRefAPlaceholderStandsFor(t *testing.T) {
	long := "#/" + strings.Repeat("a", 1000)
	moved := &movedRefs{placeholderPrefix: "#/p/", placeholders: map[string]int{}}
	for i := range 11 {
		moved.placeholders[fmt.Sprintf("#/p/%d", i)] = i
		moved.originals = append(moved.originals, fmt.Sprintf("#/original/%c", 'a'+i))
	}
	moved.originals[2] = long
	c := &Converter{conversion: conversion{moved: moved}}
	result := &ConversionResult{}
	c.addIssueWithContext(result, docpath.RouteOf("p"), "one #/p/1, ten #/p/10", "two #/p/2")
	require.Len(t, result.Issues, 1)
	assert.Equal(t, "one #/original/b, ten #/original/k", result.Issues[0].Message)
	assert.Equal(t, "two "+quotedRef(long), result.Issues[0].Context)
	assert.Less(t, len(result.Issues[0].Context), 600)
}

func TestAListIsQuotedUpToASize(t *testing.T) {
	whole := func(text string) string { return text }
	assert.Empty(t, quotedList(nil, ", "))
	assert.Equal(t, "a, b", quotedList([]string{"a", "b"}, ", "))

	// A list an ordinary document might have is whole.
	ordinary := slices.Repeat([]string{"application/vnd.example.v1+json"}, 60)
	assert.Equal(t, strings.Join(ordinary, ", "), quotedList(ordinary, ", "))

	long := strings.Repeat("n", 500)
	names := []string{"a", long, "b", long}
	short := strings.Repeat("n", 128) + "..."
	assert.Equal(t, "a|"+short+"|b|"+short, quotedList(names, "|"))
	assert.Equal(t, []string{"a", long, "b", long}, names, "the caller's list is left as it was")

	// A list of names has each by both its ends, and is cut at the same size.
	assert.Equal(t, "a|"+long+"|b", quotedNames([]string{"a", long, "b"}, "|"))
	assert.Equal(t, quotedRef(strings.Repeat(long, 2))+"|b", quotedNames([]string{strings.Repeat(long, 2), "b"}, "|"))
	assert.Equal(t, strings.Repeat(long+", ", 5)+"... (cut from a list of 9)", quotedNames(slices.Repeat([]string{long}, 9), ", "))

	// A list of one is whole however long it is, since cutList cuts no part.
	assert.Equal(t, strings.Repeat(long, 9), cutList([]string{strings.Repeat(long, 9)}, whole, ", "))

	// The separators count: 2,048 bytes are 682 names of one letter with ", ".
	assert.Equal(t, strings.Repeat("a, ", 683)+"... (cut from a list of 2000)", cutList(slices.Repeat([]string{"a"}, 2000), whole, ", "))

	hundred := strings.Repeat("m", 98)
	many := slices.Repeat([]string{hundred}, 1000)
	cut := cutList(many, whole, ", ")
	assert.Equal(t, strings.Repeat(hundred+", ", 21)+"... (cut from a list of 1000)", cut)
	assert.Equal(t, strings.Join(many[:21], ", "), cutList(many[:21], whole, ", "), "the part that passes the size is the last one")
}
