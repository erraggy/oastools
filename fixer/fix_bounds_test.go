package fixer

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"math/rand/v2"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/erraggy/oastools/internal/issuecap"
	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func parseText(t testing.TB, doc string) parser.ParseResult {
	t.Helper()
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(doc)))
	require.NoError(t, err)
	return *parsed
}

func fixWith(t testing.TB, doc string, opts ...Option) *FixResult {
	t.Helper()
	result, err := FixWithOptions(append([]Option{WithParsed(parseText(t, doc))}, opts...)...)
	require.NoError(t, err)
	return result
}

// everyKindOfFix needs several fixes of every type, so that each pass adds to
// the record, and so do the places a map is walked.
const everyKindOfFix = `openapi: 3.0.3
info: {title: t, version: '1'}
paths:
  /empty1: {}
  /empty2: {}
  /empty3: {}
  /empty4: {}
  /a/{x}/{y}: {get: {operationId: same, responses: {'200': {$ref: '#/components/responses/R1'}}}}
  /b/{z}: {get: {operationId: same, responses: {'200': {$ref: '#/components/responses/R2'}}}}
  /c/{w}:
    put:
      operationId: same
      parameters: [{name: w, in: path, schema: {type: integer, enum: ['1,2,q', '3']}}]
      responses:
        '200': {description: d, content: {a: {schema: {$ref: '#/components/schemas/Gone1'}}}}
        '201': {description: d, content: {a: {schema: {$ref: '#/components/schemas/Gone2'}}}}
components:
  schemas:
    Unused1: {type: string}
    Unused2: {type: string}
    'R[a]': {type: integer, enum: ['1,2']}
    'R[b]': {type: integer, enum: ['3,4']}
`

func TestTheOrderOfFixesDoesNotDependOnMapOrder(t *testing.T) {
	first := fixWith(t, everyKindOfFix, WithEnabledFixes())
	seen := map[FixType]int{}
	for _, fix := range first.Fixes {
		seen[fix.Type]++
	}
	require.Len(t, seen, 8, "the document needs every type of fix: %v", seen)
	for run := range 50 {
		again := fixWith(t, everyKindOfFix, WithEnabledFixes())
		require.Equal(t, first, again, "run %d", run)
	}
}

// sharedOperationID is count operations that all have one operationId.
func sharedOperationID(count int) string {
	var b strings.Builder
	b.WriteString("openapi: 3.0.3\ninfo: {title: t, version: '1'}\npaths:\n")
	for i := range count {
		fmt.Fprintf(&b, "  /p%d: {get: {operationId: x, responses: {'200': {description: d}}}}\n", i)
	}
	return b.String()
}

// sameWhenCleaned is count schemas whose names all reduce to one.
func sameWhenCleaned(count int) string {
	var b strings.Builder
	b.WriteString("openapi: 3.0.3\ninfo: {title: t, version: '1'}\npaths: {}\ncomponents:\n  schemas:\n")
	for i := range count {
		fmt.Fprintf(&b, "    'S%c': {type: string}\n", rune(0x4e00+i))
	}
	return b.String()
}

func TestFindingAFreeNameDoesNotStartOver(t *testing.T) {
	for name, tt := range map[string]struct {
		doc     func(count int) string
		fixType FixType
	}{
		"operationId": {sharedOperationID, FixTypeDuplicateOperationId},
		"schema name": {sameWhenCleaned, FixTypeRenamedGenericSchema},
	} {
		t.Run(name, func(t *testing.T) {
			allocs := func(count int) float64 {
				parsed := parseText(t, tt.doc(count))
				return testing.AllocsPerRun(1, func() {
					_, err := FixWithOptions(WithParsed(parsed), WithEnabledFixes(tt.fixType))
					require.NoError(t, err)
				})
			}
			// Trying every name from the first one again for each item costs
			// sixteen times as much for four times the items.
			small, large := allocs(500), allocs(2000)
			assert.Less(t, large, 6*small, "%v allocations for 500 and %v for 2000", small, large)
		})
	}
}

func TestEveryDuplicateGetsAnIDOfItsOwn(t *testing.T) {
	// More of them than the 10,000 names the search used to try before it gave
	// the same name to all the rest.
	const count = 10_050
	result := fixWith(t, sharedOperationID(count), WithEnabledFixes(FixTypeDuplicateOperationId), WithMutableInput(true))
	ids := make(map[string]bool, count)
	for _, item := range result.Document.(*parser.OAS3Document).Paths {
		ids[item.Get.OperationID] = true
	}
	assert.Len(t, ids, count)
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

func TestALongPathIsNotKeptForEachFixUnderIt(t *testing.T) {
	// One path of 100 KB with 5,000 enums to expand under it: each fix is at a
	// path of its own, which without a limit is 500 MB of fixes.
	const count = 5000
	doc := "openapi: 3.0.3\ninfo: {title: t, version: '1'}\npaths:\n  /" + strings.Repeat("a", 100_000) +
		": {get: {parameters: [{name: q, in: query, schema: {anyOf: [" +
		strings.Repeat("{type: integer, enum: ['1,2']},", count) + "{type: string}]}}], responses: {'200': {description: d}}}}\n"
	parsed := parseText(t, doc)
	held, kept := heapAfter(func() any {
		result, err := FixWithOptions(WithParsed(parsed), WithEnabledFixes(FixTypeEnumCSVExpanded))
		require.NoError(t, err)
		return result
	})
	assert.Equal(t, count, kept.(*FixResult).FixCount)
	// The default size, with room for what else the run holds.
	assert.Less(t, held, uint64(2*issuecap.DefaultMaxBytes), "the result holds %d MB", held>>20)
	runtime.KeepAlive(kept)
	runtime.KeepAlive(parsed)
}

func TestADryRunDoesNotKeepEveryExpandedEnum(t *testing.T) {
	// One text of 20,000 numbers used by 500 enums. A dry run writes the
	// expanded lists to a copy it lets go of, so afterwards only the fixes hold
	// them. The limit on the document is lifted: it refuses this one, in a dry
	// run as well.
	var b strings.Builder
	b.WriteString("openapi: 3.0.3\ninfo: {title: t, version: '1'}\npaths: {}\nx-v: &v '" + strings.Repeat("1,", 20_000) + "1'\ncomponents:\n  schemas:\n")
	for i := range 500 {
		fmt.Fprintf(&b, "    s%d: {type: integer, enum: [*v]}\n", i)
	}
	parsed := parseText(t, b.String())
	held, kept := heapAfter(func() any {
		result, err := FixWithOptions(WithParsed(parsed), WithDryRun(true), WithEnabledFixes(FixTypeEnumCSVExpanded), WithMaxOutputBytes(-1))
		require.NoError(t, err)
		return result
	})
	assert.Equal(t, 500, kept.(*FixResult).FixCount)
	// The default size, with room for what else the run holds.
	assert.Less(t, held, uint64(2*issuecap.DefaultMaxBytes), "the result holds %d MB", held>>20)
	runtime.KeepAlive(kept)
	runtime.KeepAlive(parsed)
}

func TestADescriptionQuotesALongNameInPart(t *testing.T) {
	long := strings.Repeat("a", 50_000)
	doc := `openapi: 3.2.0
info: {title: t, version: '1'}
x-long: &long ` + long + `
paths:
  /empty/` + long + `: {}
  /` + long + `/{` + long + `}:
    get: &op
      operationId: *long
      responses:
        '200': {$ref: '#/components/responses/` + long + `'}
        '201': {description: d, content: {a: {schema: {$ref: '#/components/schemas/gone` + long + `'}}}}
    additionalOperations: {*long : *op}
  /0:
    additionalOperations: {*long : *op}
  /z/{q}:
    get: *op
    parameters: [{name: *long, in: path, schema: {type: integer, enum: ['1,` + long + `', '` + strings.Repeat("x,", 25_000) + `1']}}]
components:
  schemas:
    unused` + long + `: {type: string}
    ? "bad name ` + long + `"
    : {type: string}
`
	result := fixWith(t, doc, WithEnabledFixes())
	assert.Contains(t, descriptions(result), `aaa2" (first occurrence at `, "both ends of a new name are quoted")
	seen := map[FixType]bool{}
	for _, fix := range result.Fixes {
		seen[fix.Type] = true
		assert.Less(t, len(fix.Description), 2000, "%s: %.200s", fix.Type, fix.Description)
	}
	require.Len(t, seen, 8, "the document needs every type of fix: %v", seen)

	old := fixWith(t, `swagger: '2.0'
info: {title: t, version: '1'}
x-long: &long `+long+`
paths:
  /`+long+`:
    get: &op
      operationId: *long
      responses:
        '200': {$ref: '#/responses/`+long+`'}
        '201': {description: d, schema: {$ref: '#/definitions/`+long+`'}}
    put: *op
`, WithEnabledFixes(FixTypeStubMissingRef, FixTypeDuplicateOperationId))
	require.Len(t, old.Fixes, 3)
	assert.Less(t, len(descriptions(old)), 3000)

	// The path stays whole, since a fix is matched by it.
	paths := make([]string, 0, len(result.Fixes))
	for _, fix := range result.Fixes {
		paths = append(paths, fix.Path)
	}
	assert.Contains(t, paths, "paths./empty/"+long)
}

func descriptions(result *FixResult) string {
	var b strings.Builder
	for _, fix := range result.Fixes {
		b.WriteString(fix.Description + "\n")
	}
	return b.String()
}

func TestTheRefCollectorOfAPassHoldsNoPaths(t *testing.T) {
	// 2,500 references under one path of 100 KB: a list of where each one is
	// written is 250 MB, and neither pass asks where.
	var b strings.Builder
	b.WriteString("openapi: 3.0.3\ninfo: {title: t, version: '1'}\npaths:\n  /" + strings.Repeat("a", 100_000) +
		": {get: {responses: {'200': {description: d, content: {a: {schema: {anyOf: [")
	for i := range 2500 {
		fmt.Fprintf(&b, "{$ref: '#/components/schemas/s%d'},", i)
	}
	b.WriteString("{type: string}]}}}}}}}\ncomponents: {schemas: {s0: {type: string}}}\n")
	doc := parseText(t, b.String()).Document.(*parser.OAS3Document)
	held, kept := heapAfter(func() any {
		c := newPassCollector(doc.OASVersion)
		c.CollectOAS3(doc)
		return c
	})
	assert.Less(t, held, uint64(10<<20), "the collector holds %d MB", held>>20)
	assert.Len(t, kept.(*RefCollector).RefsByType[RefTypeSchema], 2500)
	runtime.KeepAlive(doc)
}

func TestALimitListsTheFirstFixesAndAppliesThemAll(t *testing.T) {
	all := fixWith(t, everyKindOfFix, WithEnabledFixes(), WithMaxFixes(-1), WithMaxFixBytes(-1))
	count := len(all.Fixes)
	require.Greater(t, count, 12)
	require.Equal(t, count, all.FixCount)
	require.Zero(t, all.OmittedFixes)

	for _, limit := range []int{1, 2, 7, count - 1, count, count + 5} {
		got := fixWith(t, everyKindOfFix, WithEnabledFixes(), WithMaxFixes(limit), WithMaxFixBytes(-1))
		listed := min(limit, count)
		require.Equal(t, all.Fixes[:listed], got.Fixes, "limit %d", limit)
		require.Equal(t, count-listed, got.OmittedFixes, "limit %d", limit)
		// The count and the document are those of the run with no limit.
		require.Equal(t, count, got.FixCount, "limit %d", limit)
		require.True(t, got.HasFixes())
		require.Equal(t, all.Document, got.Document, "limit %d", limit)
		require.Equal(t, all.ToParseResult(), got.ToParseResult(), "limit %d", limit)
	}
}

func TestALimitOnSizeListsTheFixThatReachesIt(t *testing.T) {
	all := fixWith(t, everyKindOfFix, WithEnabledFixes(), WithMaxFixBytes(-1))
	budget := fixSize(all.Fixes[0]) + fixSize(all.Fixes[1]) + 1
	got := fixWith(t, everyKindOfFix, WithEnabledFixes(), WithMaxFixes(-1), WithMaxFixBytes(budget))
	require.Equal(t, all.Fixes[:3], got.Fixes)
	assert.Equal(t, len(all.Fixes)-3, got.OmittedFixes)
	assert.Equal(t, len(all.Fixes), got.FixCount)
}

func TestTheSizeOfAFixCountsWhatIsMadeForIt(t *testing.T) {
	assert.Equal(t, fixOverhead, fixSize(Fix{}))
	assert.Equal(t, fixOverhead+3+5, fixSize(Fix{Path: "abc", Description: "abcde"}))
	assert.Equal(t, fixOverhead+11+7, fixSize(Fix{Before: "a long name", After: "newName"}))
	// 24 for a number that was made, 8 around a value and 3 of text.
	assert.Equal(t, fixOverhead+8+3+2*24, fixSize(Fix{Before: []any{"1,2"}, After: []any{int64(1), int64(2)}}))
	// A value the document's own list held is kept in the new one.
	assert.Equal(t, fixOverhead+2*(8+8+2+1+4)+16, fixSize(Fix{
		Before: []any{map[string]any{"k": "text"}}, After: []any{map[string]any{"k": "text"}},
	}))
	assert.Equal(t, fixOverhead, fixSize(Fix{Before: &parser.PathItem{}, After: &parser.Schema{}}))
}

func TestTheTextOfTheListedFixesIsLimited(t *testing.T) {
	// One text of 200 KB that 500 enums share by an alias. The fixes cost next to
	// nothing to hold, but JSON writes the text again for each one.
	const count, limit = 500, 8 << 20
	long := strings.Repeat("a", 200_000)
	for name, tt := range map[string]struct{ value, enum string }{
		"a CSV text":           {"'1," + long + "'", "[*v]"},
		"another text":         {long, "['1,2', *v]"},
		"a text in an object":  {"{k: [" + long + "]}", "['1,2', *v]"},
		"a key of an object":   {"{? " + long + " : 1}", "['1,2', *v]"},
		"a text in both lists": {"[" + long + "]", "['1,2', *v]"},
	} {
		t.Run(name, func(t *testing.T) {
			var b strings.Builder
			b.WriteString("openapi: 3.0.3\ninfo: {title: t, version: '1'}\npaths: {}\nx-v: &v " + tt.value + "\ncomponents:\n  schemas:\n")
			for i := range count {
				fmt.Fprintf(&b, "    s%d: {type: integer, enum: %s}\n", i, tt.enum)
			}
			for _, dryRun := range []bool{false, true} {
				result := fixWith(t, b.String(), WithEnabledFixes(FixTypeEnumCSVExpanded), WithDryRun(dryRun), WithMaxFixBytes(limit))
				require.Equal(t, count, result.FixCount)
				require.Greater(t, len(result.Fixes), 10)
				encoded, err := json.Marshal(result.Fixes)
				require.NoError(t, err)
				assert.Less(t, len(encoded), 2*limit, "JSON of %d MB", len(encoded)>>20)
			}
		})
	}
}

func TestTheDefaultFixLimitsAreTheSharedOnes(t *testing.T) {
	// One schema with more enums to expand than the default lists.
	const extra = 50
	parsed := parseText(t, "openapi: 3.0.3\ninfo: {title: t, version: '1'}\npaths: {}\ncomponents: {schemas: {s: {anyOf: ["+
		strings.Repeat("{type: integer, enum: ['1,2']},", issuecap.DefaultMax+extra)+"{type: string}]}}}\n")
	f := New()
	f.EnabledFixes = []FixType{FixTypeEnumCSVExpanded}
	byDefault, err := f.FixParsed(parsed)
	require.NoError(t, err)
	assert.Len(t, byDefault.Fixes, issuecap.DefaultMax)
	assert.Equal(t, extra, byDefault.OmittedFixes)
	assert.Equal(t, issuecap.DefaultMax+extra, byDefault.FixCount)

	// The struct's fields do as the options do, and a run leaves nothing behind
	// for the next one.
	f.MaxFixes = -1
	unlimited, err := f.FixParsed(parsed)
	require.NoError(t, err)
	assert.Len(t, unlimited.Fixes, issuecap.DefaultMax+extra)
	assert.Zero(t, unlimited.OmittedFixes)
	f.MaxFixBytes = 1
	bySize, err := f.FixParsed(parsed)
	require.NoError(t, err)
	assert.Len(t, bySize.Fixes, 1)
	assert.Equal(t, issuecap.DefaultMax+extra-1, bySize.OmittedFixes)
}

func TestADryRunListsWhatTheRealRunDoes(t *testing.T) {
	doc := `openapi: 3.0.3
info: {title: t, version: '1'}
paths:
  /a: {get: {operationId: same, responses: {'200': {description: d}}}}
  /b: {get: {operationId: same, responses: {'200': {description: d}}}}
  /c: {get: {operationId: same, responses: {'200': {description: d}}}}
components:
  schemas:
    A: {type: integer, enum: ['1,2,3,4,5,6,7,8']}
    B: {type: integer, enum: ['1,2,3,4,5,6,7,8']}
    C: {type: integer, enum: ['1,2,3,4,5,6,7,8']}
`
	for _, size := range []int{100, 300, 500, 700, 900, -1} {
		enabled := WithEnabledFixes(FixTypeDuplicateOperationId, FixTypeEnumCSVExpanded)
		wet := fixWith(t, doc, enabled, WithMaxFixBytes(size))
		dry := fixWith(t, doc, enabled, WithMaxFixBytes(size), WithDryRun(true))
		require.Equal(t, 5, wet.FixCount)
		assert.Equal(t, wet.Fixes, dry.Fixes, "size %d", size)
		assert.Equal(t, wet.OmittedFixes, dry.OmittedFixes, "size %d", size)
	}
}

func TestAListedFixStillHasItsLocation(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(everyKindOfFix)), parser.WithSourceMap(true))
	require.NoError(t, err)
	opts := []Option{WithParsed(*parsed), WithSourceMap(parsed.SourceMap), WithEnabledFixes(FixTypePrunedEmptyPath)}
	result, err := FixWithOptions(append(opts, WithMaxFixes(2))...)
	require.NoError(t, err)
	require.Len(t, result.Fixes, 2)
	assert.Equal(t, 2, result.OmittedFixes)
	assert.Equal(t, 4, result.Fixes[0].Line)
	assert.Equal(t, 5, result.Fixes[1].Line)
}

func TestRunsOfOneFixerDoNotShareALimit(t *testing.T) {
	parsed := parseText(t, sharedOperationID(200))
	f := New()
	f.EnabledFixes = []FixType{FixTypeDuplicateOperationId}
	f.MaxFixes = 150
	results := make([]*FixResult, 8)
	var wg sync.WaitGroup
	for i := range results {
		wg.Go(func() { results[i], _ = f.FixParsed(parsed) })
	}
	wg.Wait()
	for _, result := range results {
		require.NotNil(t, result)
		assert.Len(t, result.Fixes, 150)
		assert.Equal(t, 49, result.OmittedFixes)
	}
}

// slowName is the plain search for a free name: every number from 2 on, each
// time.
func slowName(ctx OperationContext, config OperationIdNamingConfig, assigned map[string]bool) string {
	for n := 2; ; n++ {
		number := strconv.Itoa(n)
		numbered := false
		name := placeholderRegex.ReplaceAllStringFunc(config.Template, func(match string) string {
			found := placeholderRegex.FindStringSubmatch(match)
			numbered = numbered || found[1] == "n"
			value := map[string]string{
				"operationId": ctx.OperationId,
				"method":      ctx.Method,
				"path":        sanitizePath(ctx.Path, config.PathSeparator),
				"tag":         append(slices.Clone(ctx.Tags), "")[0],
				"tags":        strings.Join(ctx.Tags, config.TagSeparator),
				"n":           number,
			}[found[1]]
			return applyModifier(value, found[2])
		})
		if n > 2 && !numbered {
			name += number
		}
		if !assigned[name] {
			return name
		}
	}
}

func TestNewOperationIDsAreTheOnesASearchFromTheStartFinds(t *testing.T) {
	templates := []string{
		"{operationId}{n}", "{operationId}", "{operationId}_{method}", "{n}{operationId}{n}", "{operationId}{n}2{n}",
		"{operationId:pascal}{n:snake}", "{operationId}{n:kebab}{n}", "{n:pascal}{n:camel}", "{tag}{tags:upper}{n:lower}", "{path}{n:upper}", "same", "{n}", "{operationId}{n}{tag}",
	}
	for _, template := range templates {
		r := rand.New(rand.NewPCG(5, 6))
		config := OperationIdNamingConfig{Template: template, PathSeparator: "_", TagSeparator: "-"}
		require.NoError(t, ParseOperationIdNamingTemplate(template))
		assigned := map[string]bool{}
		// Names some of the searches run into.
		for _, id := range []string{"a", "a3", "a4", "a22", "a222", "2a2", "3a3", "a_get", "a_get3", "same", "3", "5", "33"} {
			assigned[id] = true
		}
		slow := maps.Clone(assigned)
		f := New()
		f.OperationIdNamingConfig = config
		names := f.newOperationIdNamer(assigned)
		for i := range 400 {
			ctx := OperationContext{
				OperationId: []string{"a", "a2", "a22", "", "a_b", "2", "ax"}[r.IntN(7)],
				Method:      []string{"get", "put"}[r.IntN(2)],
				Path:        []string{"/a", "/a/{b}", "/a2"}[r.IntN(3)],
				Tags:        [][]string{nil, {"x"}, {"x", "y"}, {"xx"}}[r.IntN(4)],
			}
			want := slowName(ctx, config, slow)
			slow[want] = true
			require.Equal(t, want, names.next(ctx), "template %q, name %d", template, i)
		}
	}
}

func TestANumberWithAModifierIsWrittenOnce(t *testing.T) {
	for template, want := range map[string][]string{
		"{operationId}{n:upper}":    {"x", "x2", "x3", "x4"},
		"{n:lower}_{operationId}":   {"x", "2_x", "3_x", "4_x"},
		"{operationId}{n:upper}{n}": {"x", "x22", "x33", "x44"},
		"{operationId}_copy":        {"x", "x_copy", "x_copy3", "x_copy4"},
	} {
		t.Run(template, func(t *testing.T) {
			result := fixWith(t, sharedOperationID(4), WithEnabledFixes(FixTypeDuplicateOperationId),
				WithOperationIdNamingConfig(OperationIdNamingConfig{Template: template}))
			paths := result.Document.(*parser.OAS3Document).Paths
			var ids []string
			for i := range want {
				ids = append(ids, paths[fmt.Sprintf("/p%d", i)].Get.OperationID)
			}
			assert.Equal(t, want, ids)
		})
	}
}

func TestSchemasThatReduceToOneNameAreNumberedInOrder(t *testing.T) {
	result := fixWith(t, `openapi: 3.0.3
info: {title: t, version: '1'}
paths: {}
components:
  schemas:
    S3: {type: string}
    T: {type: string}
    'S!': {type: string}
    'S#': {type: string}
    'S$': {type: string}
    'S%': {type: string}
    'T!': {type: string}
    'T#': {type: string}
`, WithEnabledFixes(FixTypeRenamedGenericSchema))
	names := map[any]any{}
	for _, fix := range result.Fixes {
		names[fix.Before] = fix.After
	}
	assert.Equal(t, map[any]any{"S!": "S", "S#": "S2", "S$": "S4", "S%": "S5", "T!": "T2", "T#": "T3"}, names)
}

func TestTheRefCollectorKeepsTheFirstWarnings(t *testing.T) {
	assert.Equal(t, issuecap.DefaultMax, NewRefCollector().warnings.Max)

	// More warnings than the collector gathers before it first drops some.
	const limit, count = 100, 2*100 + 50
	// Maps nested past the depth limit, which only a document built in Go holds.
	many := map[string]any{}
	for i := range count {
		many[fmt.Sprintf("p%05d", i)] = map[string]any{}
	}
	nested := map[string]any{"properties": many}
	for range maxRefCollectionDepth {
		nested = map[string]any{"items": nested}
	}
	long := strings.Repeat("a", 5000)
	doc := &parser.OAS3Document{Components: &parser.Components{Schemas: map[string]*parser.Schema{long: {Items: nested}}}}

	var first []string
	for run := range 50 {
		c := NewRefCollector()
		c.warnings.Max = limit
		c.CollectOAS3(doc)
		require.Len(t, c.Warnings, limit)
		require.Equal(t, count-limit, c.OmittedWarnings)
		assert.Contains(t, c.Warnings[0], ".properties.p00000)")
		assert.Less(t, len(c.Warnings[0]), 1000)
		if run == 0 {
			first = c.Warnings
		}
		require.Equal(t, first, c.Warnings, "run %d", run)
	}
}

func TestALongListOfSkippedValuesIsQuotedInPart(t *testing.T) {
	assert.Equal(t, "a, b, c", quotedList([]string{"a", "b", "c"}, 3))
	long := quotedList(slices.Repeat([]string{"abcdefgh"}, 1000), 1000)
	assert.Less(t, len(long), 600)
	assert.True(t, strings.HasSuffix(long, "abcdefgh, ... and 948 more"), long)
}

func TestWarningsLeftOutAreLoggedAsACount(t *testing.T) {
	var logged bytes.Buffer
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, nil)))
	defer slog.SetDefault(before)

	(&RefCollector{Warnings: []string{"one"}}).logWarnings()
	assert.Contains(t, logged.String(), "detail=one")
	assert.NotContains(t, logged.String(), "count=")
	(&RefCollector{OmittedWarnings: 7}).logWarnings()
	assert.Contains(t, logged.String(), "count=7")
}
