package fixer

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/erraggy/oastools/internal/pathcosttest"
	"github.com/erraggy/oastools/oaserrors"
	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	limitOAS2Header = "swagger: '2.0'\ninfo: {title: t, version: '1'}\n"
	limitOAS3Header = "openapi: 3.2.0\ninfo: {title: t, version: '1'}\n"
	noResponses     = "responses: {'200': {description: d}}"
)

// repeatedText is a document in which a fix writes something for each use of
// what the document writes once. A larger n is a larger document, and what the
// fix adds to it grows with the square of n.
type repeatedText struct {
	name string
	fix  FixType
	doc  func(n int) string
	// opts are what the fix needs set to write that much.
	opts []Option
}

// tagsTemplate is a naming template that joins an operation's tags.
func tagsTemplate() Option {
	config := DefaultOperationIdNamingConfig()
	config.Template = "{operationId}_{tags:upper}_{n}"
	config.TagSeparator = "--"
	return WithOperationIdNamingConfig(config)
}

// repeat writes each(i) for i below n.
func repeat(n int, each func(i int) string) string {
	var b strings.Builder
	for i := range n {
		b.WriteString(each(i))
	}
	return b.String()
}

// template is a path template naming n parameters.
func template(prefix string, n int) string {
	return "/" + prefix + repeat(n, func(i int) string { return fmt.Sprintf("{p%d}", i) })
}

// csv is a CSV enum of n numbers.
func csv(n int) string {
	return "['" + strings.TrimSuffix(strings.Repeat("7,", n), ",") + "']"
}

// repeatedTexts holds a document for each place a fix writes something once for
// each use of what the document writes once.
func repeatedTexts() []repeatedText {
	return []repeatedText{
		{"a parameter per template name and operation", FixTypeMissingPathParameter, func(n int) string {
			return limitOAS3Header + "paths:\n  " + template("", n) + ":\n    additionalOperations:\n" +
				repeat(n, func(i int) string { return fmt.Sprintf("      M%d: {}\n", i) })
		}, nil},
		{"a parameter per template name and operation in OAS 2.0", FixTypeMissingPathParameter, func(n int) string {
			return limitOAS2Header + "paths:\n" + repeat(max(1, n/20), func(i int) string {
				return fmt.Sprintf("  %s: {get: {}, put: {}, post: {}, delete: {}, options: {}, head: {}, patch: {}}\n",
					template(fmt.Sprintf("%d", i), 4*n))
			})
		}, nil},
		{"an operationId per operation sharing a long one", FixTypeDuplicateOperationId, func(n int) string {
			return limitOAS3Header + "x-id: &id " + strings.Repeat("a", 250*n) + "\npaths:\n" +
				repeat(4*n, func(i int) string { return fmt.Sprintf("  /p%d: {get: {operationId: *id, %s}}\n", i, noResponses) })
		}, nil},
		{"an operationId per webhook sharing a long one", FixTypeDuplicateOperationId, func(n int) string {
			return limitOAS3Header + "x-id: &id " + strings.Repeat("a", 250*n) + "\nwebhooks:\n" +
				repeat(4*n, func(i int) string { return fmt.Sprintf("  w%d: {post: {operationId: *id, %s}}\n", i, noResponses) })
		}, nil},
		{"an operationId per callback operation sharing a long one", FixTypeDuplicateOperationId, func(n int) string {
			return limitOAS3Header + "x-id: &id " + strings.Repeat("a", 250*n) + "\npaths: {}\ncomponents:\n  callbacks:\n" +
				repeat(4*n, func(i int) string {
					return fmt.Sprintf("    c%d: {'http://h/x': {post: {operationId: *id, %s}}}\n", i, noResponses)
				})
		}, nil},
		{"an operationId per operation sharing a long one in OAS 2.0", FixTypeDuplicateOperationId, func(n int) string {
			return limitOAS2Header + "x-id: &id " + strings.Repeat("a", 250*n) + "\npaths:\n" +
				repeat(4*n, func(i int) string { return fmt.Sprintf("  /p%d: {get: {operationId: *id, %s}}\n", i, noResponses) })
		}, nil},
		{"enum values per schema sharing a CSV enum", FixTypeEnumCSVExpanded, func(n int) string {
			return limitOAS3Header + "x-enum: &enum " + csv(125*n) + "\npaths: {}\ncomponents:\n  schemas:\n" +
				repeat(n, func(i int) string { return fmt.Sprintf("    S%d: {type: integer, enum: *enum}\n", i) })
		}, nil},
		{"enum values per OAS 2.0 parameter sharing a CSV enum", FixTypeEnumCSVExpanded, func(n int) string {
			return limitOAS2Header + "x-enum: &enum " + csv(125*n) + "\npaths: {}\nparameters:\n" +
				repeat(n, func(i int) string { return fmt.Sprintf("  P%d: {name: q, in: query, type: number, enum: *enum}\n", i) })
		}, nil},
		{"enum values per listing of a CSV text in one enum", FixTypeEnumCSVExpanded, func(n int) string {
			return limitOAS3Header + "x-csv: &csv '" + strings.TrimSuffix(strings.Repeat("7,", 125*n), ",") + "'\npaths: {}\ncomponents:\n  schemas:\n" +
				"    S: {type: integer, enum: [" + strings.TrimSuffix(strings.Repeat("*csv,", 4*n), ",") + "]}\n"
		}, nil},
		{"an operationId joining a tag listed many times", FixTypeDuplicateOperationId, func(n int) string {
			return limitOAS3Header + "x-tag: &tag " + strings.Repeat("a", 250*n) + "\npaths:\n" +
				"  /a: {get: {operationId: same, " + noResponses + "}}\n" +
				"  /b: {get: {operationId: same, tags: [" + strings.TrimSuffix(strings.Repeat("*tag,", 4*n), ",") + "], " + noResponses + "}}\n"
		}, []Option{tagsTemplate()}},
	}
}

func parseRepeated(t testing.TB, doc string) parser.ParseResult {
	t.Helper()
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(doc)))
	require.NoError(t, err)
	return *parsed
}

// bytesAllocatedBy returns how many bytes f allocates.
func bytesAllocatedBy(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// requireRefused requires err to be the refusal of a run at limit, and returns
// what it says.
func requireRefused(t *testing.T, err error, limit int64) string {
	t.Helper()
	require.ErrorIs(t, err, oaserrors.ErrResourceLimit)
	var reached *oaserrors.ResourceLimitError
	require.ErrorAs(t, err, &reached)
	assert.Equal(t, "fixed_output", reached.ResourceType)
	assert.Equal(t, limit, reached.Limit)
	assert.True(t, strings.HasPrefix(err.Error(), "fixer: "), "%v", err)
	return reached.Message
}

// Each document is 400 KB at most and what the fix makes of it takes over
// 64 MiB, which is what a document of that size is allowed by default.
func TestARepeatedFixIsRefusedBeforeItIsKept(t *testing.T) {
	if testing.Short() {
		t.Skip("large documents: skipped in short mode, which the race detector run uses")
	}
	for _, tt := range repeatedTexts() {
		for _, dryRun := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, dry run %t", tt.name, dryRun), func(t *testing.T) {
				parsed := parseRepeated(t, tt.doc(400))
				require.Less(t, parsed.SourceSize, int64(400_000))
				var result *FixResult
				var err error
				spent := bytesAllocatedBy(func() {
					result, err = FixWithOptions(append(tt.opts, WithParsed(parsed), WithMutableInput(true), WithEnabledFixes(tt.fix), WithDryRun(dryRun))...)
				})
				reached := requireRefused(t, err, 64<<20)
				assert.Contains(t, reached, string(tt.fix))
				assert.Nil(t, result)
				// Finding a free name makes about six texts of its length, of which
				// one is kept, so that fix allocates six times what it may keep.
				assert.Less(t, spent, uint64(640<<20), "allocated %d MB", spent>>20)
			})
		}
	}
}

// What is counted has to be near what the fix keeps: a place that is not counted
// leaves a document many times the limit it is held to.
func TestWhatIsCountedCoversWhatAFixKeeps(t *testing.T) {
	pathcosttest.SkipInRaceBuild(t)
	for _, tt := range repeatedTexts() {
		t.Run(tt.name, func(t *testing.T) {
			doc := tt.doc(60)
			fix := func(limit int, dryRun bool) (*FixResult, error) {
				return FixWithOptions(append(tt.opts, WithParsed(parseRepeated(t, doc)), WithMutableInput(true),
					WithEnabledFixes(tt.fix), WithMaxOutputBytes(limit), WithDryRun(dryRun))...)
			}
			// What the fix keeps is what the heap grows by, with one fix listed.
			// Writing the document does not show it: JSON repeats what a source
			// says through an alias, fixed or not.
			parsed := parseRepeated(t, doc)
			grown, fixed := heapAfter(func() any {
				result, err := FixWithOptions(append(tt.opts, WithParsed(parsed), WithMutableInput(true),
					WithEnabledFixes(tt.fix), WithMaxOutputBytes(-1), WithMaxFixes(1))...)
				require.NoError(t, err)
				return result
			})
			runtime.KeepAlive(fixed)
			runtime.KeepAlive(parsed)
			kept := int(grown)
			require.Greater(t, kept, 3*len(doc)/2, "the fix repeats nothing")

			// The refusal is the same on every run, and a dry run has it too.
			low := kept / 2
			for i := range 20 {
				_, err := fix(low, i%2 == 1)
				requireRefused(t, err, int64(low))
			}
			for _, dryRun := range []bool{false, true} {
				want, err := fix(-1, dryRun)
				require.NoError(t, err)
				got, err := fix(len(doc)+2*kept, dryRun)
				require.NoError(t, err, "what is counted is over twice what is kept")
				assert.Equal(t, want, got)
			}
		})
	}
}

func TestTheSourceCountsOnceForAFix(t *testing.T) {
	const doc = limitOAS3Header + "paths:\n  /a/{id}: {get: {" + noResponses + "}}\n"
	parsed := parseRepeated(t, doc)
	size := int(parsed.SourceSize)
	require.Equal(t, len(doc), size)
	added := int(parameterBytes + schemaBytes + int64(len("id")))

	_, err := FixWithOptions(WithParsed(parsed), WithMaxOutputBytes(size+added))
	require.NoError(t, err, "the source and what the fix adds are the limit")

	_, err = FixWithOptions(WithParsed(parsed), WithMaxOutputBytes(size+added-1))
	reached := requireRefused(t, err, int64(size+added-1))
	assert.Contains(t, reached, "missing-path-parameter fix")

	// A source over the limit is refused though nothing would be added to it.
	for _, mutable := range []bool{false, true} {
		_, err = FixWithOptions(WithParsed(parsed), WithMaxOutputBytes(size-1), WithEnabledFixes(FixTypePrunedEmptyPath), WithMutableInput(mutable))
		reached = requireRefused(t, err, int64(size-1))
		assert.Contains(t, reached, "source document alone")
	}
	_, err = FixWithOptions(WithParsed(parsed), WithMaxOutputBytes(size), WithEnabledFixes(FixTypePrunedEmptyPath))
	require.NoError(t, err)

	// A document that does not say how large its source was counts what is added.
	parsed.SourceSize = 0
	_, err = FixWithOptions(WithParsed(parsed), WithMaxOutputBytes(added))
	require.NoError(t, err)
	_, err = FixWithOptions(WithParsed(parsed), WithMaxOutputBytes(added-1))
	requireRefused(t, err, int64(added-1))
}

// A source over the limit is refused before it is copied, which takes far more
// than its text: each of these schemas is over 800 bytes.
func TestASourceOverTheLimitIsNotCopied(t *testing.T) {
	pathcosttest.SkipInRaceBuild(t)
	parsed := parseRepeated(t, limitOAS3Header+"paths: {}\ncomponents:\n  schemas:\n"+
		repeat(200, func(i int) string { return fmt.Sprintf("    S%d: {}\n", i) }))
	var err error
	copied := bytesAllocatedBy(func() {
		_, err = FixWithOptions(WithParsed(parsed), WithMaxOutputBytes(-1))
	})
	require.NoError(t, err)
	require.Greater(t, copied, uint64(200*800))
	spent := bytesAllocatedBy(func() {
		_, err = FixWithOptions(WithParsed(parsed), WithMaxOutputBytes(int(parsed.SourceSize)-1))
	})
	requireRefused(t, err, parsed.SourceSize-1)
	assert.Less(t, spent, copied/20, "allocated %d bytes, and a copy takes %d", spent, copied)
}

// The operations after the one that reached the limit are not read: each would
// have its own list made of the names it is missing.
func TestNoOperationIsReadAfterTheRefusal(t *testing.T) {
	pathcosttest.SkipInRaceBuild(t)
	tt := repeatedTexts()[0]
	parsed := parseRepeated(t, tt.doc(300))
	var err error
	spent := bytesAllocatedBy(func() {
		_, err = FixWithOptions(WithParsed(parsed), WithMutableInput(true), WithMaxOutputBytes(int(parsed.SourceSize)+1))
	})
	requireRefused(t, err, parsed.SourceSize+1)
	// One list of 300 names is 5 KB, and there are 300 operations.
	assert.Less(t, spent, uint64(300<<10), "allocated %d KB", spent>>10)
}

func TestTheDefaultOutputLimit(t *testing.T) {
	const mib = 1 << 20
	assert.Equal(t, int64(64*mib), maxOutput(0, 0))
	assert.Equal(t, int64(64*mib), maxOutput(0, 2*mib))
	assert.Equal(t, int64(64*mib+32), maxOutput(0, 2*mib+1))
	assert.Equal(t, int64(320*mib), maxOutput(0, 10*mib))
	assert.Equal(t, int64(math.MaxInt64), maxOutput(0, math.MaxInt64/32+1))
	assert.Equal(t, int64(math.MaxInt64/32*32), maxOutput(0, math.MaxInt64/32))
	assert.Equal(t, int64(5), maxOutput(5, 10*mib))
	assert.Zero(t, maxOutput(-1, 10*mib))

	// A Fixer and the options read the limit alike, and it is on every way in.
	doc := repeatedTexts()[0].doc(8)
	parsed := parseRepeated(t, doc)
	limit := int(parsed.SourceSize) + 1000
	f := New()
	f.MaxOutputBytes = limit
	_, err := f.FixParsed(parsed)
	requireRefused(t, err, int64(limit))
	path := filepath.Join(t.TempDir(), "doc.yaml")
	require.NoError(t, os.WriteFile(path, []byte(doc), 0o600))
	_, err = f.Fix(path)
	requireRefused(t, err, int64(limit))
	_, err = FixWithOptions(WithFilePath(path), WithMaxOutputBytes(limit))
	requireRefused(t, err, int64(limit))
	f.MaxOutputBytes = -1
	result, err := f.Fix(path)
	require.NoError(t, err)
	assert.Equal(t, 64, result.FixCount)
}

// A run that reaches the limit stops there: the passes after it do not run, and
// with MutableInput the document holds what was fixed before.
func TestARefusedRunStopsAtThePassThatReachedTheLimit(t *testing.T) {
	const doc = limitOAS3Header + `paths:
  /a/{id}: {get: {operationId: same, responses: {'200': {description: d}}}}
  /b/{id}: {get: {operationId: same, responses: {'200': {description: d}}}}
  /c/{id}: {get: {operationId: same, responses: {'200': {description: d}}}}
  /empty: {}
`
	parsed := parseRepeated(t, doc)
	each := int(parameterBytes + schemaBytes + int64(len("id")))
	name := len("same2") + int(stringBytes)
	fix := func(limit int) (*parser.OAS3Document, error) {
		parsed := parseRepeated(t, doc)
		_, err := FixWithOptions(WithParsed(parsed), WithMutableInput(true), WithMaxOutputBytes(len(doc)+limit),
			WithEnabledFixes(FixTypeMissingPathParameter, FixTypeDuplicateOperationId, FixTypePrunedEmptyPath))
		return parsed.Document.(*parser.OAS3Document), err
	}
	require.Equal(t, len(doc), int(parsed.SourceSize))

	fixed, err := fix(3*each + 2*name)
	require.NoError(t, err)
	assert.NotContains(t, fixed.Paths, "/empty")
	assert.Equal(t, "same3", fixed.Paths["/c/{id}"].Get.OperationID)

	// The second parameter is one too many: the first is kept and no other.
	fixed, err = fix(2*each - 1)
	reached := requireRefused(t, err, int64(len(doc)+2*each-1))
	assert.Contains(t, reached, "missing-path-parameter fix")
	assert.Len(t, fixed.Paths["/a/{id}"].Get.Parameters, 1)
	assert.Empty(t, fixed.Paths["/b/{id}"].Get.Parameters)
	assert.Empty(t, fixed.Paths["/c/{id}"].Get.Parameters)
	assert.Equal(t, "same", fixed.Paths["/b/{id}"].Get.OperationID)
	assert.Contains(t, fixed.Paths, "/empty")

	// The second name is one too many.
	fixed, err = fix(3*each + 2*name - 1)
	reached = requireRefused(t, err, int64(len(doc)+3*each+2*name-1))
	assert.Contains(t, reached, "duplicate-operation-id fix")
	assert.Equal(t, "same2", fixed.Paths["/b/{id}"].Get.OperationID)
	assert.Equal(t, "same", fixed.Paths["/c/{id}"].Get.OperationID)
	assert.Contains(t, fixed.Paths, "/empty")
}

// An enum that is refused is not put into the document, and no enum after it is
// expanded.
func TestARefusedEnumIsNotExpanded(t *testing.T) {
	const doc = limitOAS3Header + `paths: {}
components:
  schemas:
    A: {type: integer, enum: ['1,2,3']}
    B: {type: integer, enum: ['1,2,3,4']}
    C: {type: integer, enum: ['1']}
    D: {type: integer, enum: ['1,2']}
`
	fix := func(limit int, dryRun bool) (*parser.OAS3Document, error) {
		parsed := parseRepeated(t, doc)
		_, err := FixWithOptions(WithParsed(parsed), WithMutableInput(true), WithMaxOutputBytes(len(doc)+limit),
			WithEnabledFixes(FixTypeEnumCSVExpanded), WithDryRun(dryRun))
		return parsed.Document.(*parser.OAS3Document), err
	}
	fixed, err := fix(9*enumValueBytes, false)
	require.NoError(t, err)
	assert.Len(t, fixed.Components.Schemas["D"].Enum, 2)

	for _, dryRun := range []bool{false, true} {
		fixed, err = fix(7*enumValueBytes-1, dryRun)
		reached := requireRefused(t, err, int64(len(doc)+7*enumValueBytes-1))
		assert.Contains(t, reached, "enum-csv-expanded fix")
		assert.Len(t, fixed.Components.Schemas["A"].Enum, map[bool]int{false: 3, true: 1}[dryRun])
		assert.Len(t, fixed.Components.Schemas["B"].Enum, 1)
		// D would fit in what B left, and comes after the refusal.
		assert.Len(t, fixed.Components.Schemas["D"].Enum, 1)
	}
}

// The sizes that are counted are those of the types, so a field added to a
// parameter or a schema is counted without a change here.
func TestAnAddedParameterIsCountedAtItsSize(t *testing.T) {
	assert.Greater(t, schemaBytes, int64(800))
	assert.Greater(t, parameterBytes, int64(200))
	assert.Equal(t, 2*parameterBytes+int64(len("ab")+len("c")), addedParametersSize([]string{"ab", "c"}, true))
	assert.Equal(t, 2*(parameterBytes+schemaBytes)+int64(len("ab")+len("c")), addedParametersSize([]string{"ab", "c"}, false))
	assert.Zero(t, addedParametersSize(nil, false))
}

// The tags a name joins are asked for as they are written, before a modifier,
// and only where the template joins them.
func TestTheTagsANameJoinsAreAskedForFirst(t *testing.T) {
	assert.True(t, templateJoinsTags("{operationId}{tags}"))
	assert.True(t, templateJoinsTags("{tags:upper}_{n}"))
	assert.False(t, templateJoinsTags("{operationId}_{tag}_{n}"))
	assert.False(t, templateJoinsTags("tags"))
	assert.Zero(t, joinedSize(nil, "--"))
	assert.Equal(t, int64(2), joinedSize([]string{"ab"}, "--"))
	assert.Equal(t, int64(len("ab--c--def")), joinedSize([]string{"ab", "c", "def"}, "--"))
	assert.Equal(t, int64(len("ab_c")), joinedSize([]string{"ab", "c"}, ""))

	const doc = limitOAS3Header + `paths:
  /a: {get: {operationId: same, responses: {'200': {description: d}}}}
  /b: {get: {operationId: same, tags: [a-long-tag-of-the-first, a-long-tag-of-the-second], responses: {'200': {description: d}}}}
`
	const joined = "A-LONG-TAG-OF-THE-FIRST--A-LONG-TAG-OF-THE-SECOND"
	name := len("same_"+joined+"_2") + int(stringBytes)
	fix := func(limit int, opts ...Option) (*parser.OAS3Document, error) {
		parsed := parseRepeated(t, doc)
		_, err := FixWithOptions(append(opts, WithParsed(parsed), WithMutableInput(true), WithMaxOutputBytes(len(doc)+limit),
			WithEnabledFixes(FixTypeDuplicateOperationId))...)
		return parsed.Document.(*parser.OAS3Document), err
	}
	fixed, err := fix(name, tagsTemplate())
	require.NoError(t, err)
	assert.Equal(t, "same_"+joined+"_2", fixed.Paths["/b"].Get.OperationID)
	_, err = fix(name-1, tagsTemplate())
	requireRefused(t, err, int64(len(doc)+name-1))

	// The joined tags alone are over this limit, which the default template,
	// joining none, is within.
	short := len("same2") + int(stringBytes)
	require.Less(t, short, len(joined))
	fixed, err = fix(short)
	require.NoError(t, err)
	assert.Equal(t, "same2", fixed.Paths["/b"].Get.OperationID)
	fixed, err = fix(len(joined)-1, tagsTemplate())
	assert.Contains(t, requireRefused(t, err, int64(len(doc)+len(joined)-1)), "duplicate-operation-id fix")
	assert.Equal(t, "same", fixed.Paths["/b"].Get.OperationID)
}

// The parts of a CSV text that are no number are counted, and only the first
// are kept to be named: one enum can list such a text any number of times.
func TestSkippedPartsAreCountedAndTheFirstKept(t *testing.T) {
	var skipped skippedParts
	for i := range maxSkippedNamed + 5 {
		skipped.add(fmt.Sprintf("x%d", i))
	}
	assert.Equal(t, maxSkippedNamed+5, skipped.count)
	require.Len(t, skipped.first, maxSkippedNamed)
	assert.Equal(t, fmt.Sprintf("x%d", maxSkippedNamed-1), skipped.first[maxSkippedNamed-1])

	assert.Equal(t, "a, b, ... and 3 more", quotedList([]string{"a", "b"}, 5))
	assert.Equal(t, "a, b", quotedList([]string{"a", "b"}, 2))
	assert.Empty(t, quotedList(nil, 0))
	// The first 52 of these reach the length a description quotes.
	assert.True(t, strings.HasSuffix(quotedList(slices.Repeat([]string{"abcdefgh"}, 100), 1000), "abcdefgh, ... and 948 more"))

	pathcosttest.SkipInRaceBuild(t)
	const parts, listed = 2000, 500
	parsed := parseRepeated(t, limitOAS3Header+"x-csv: &csv '1,"+strings.TrimSuffix(strings.Repeat("x,", parts), ",")+
		"'\npaths: {}\ncomponents:\n  schemas:\n    S: {type: integer, enum: ["+strings.TrimSuffix(strings.Repeat("*csv,", listed), ",")+"]}\n")
	var result *FixResult
	var err error
	spent := bytesAllocatedBy(func() {
		result, err = FixWithOptions(WithParsed(parsed), WithMutableInput(true), WithEnabledFixes(FixTypeEnumCSVExpanded))
	})
	require.NoError(t, err)
	require.Len(t, result.Fixes, 1)
	assert.Contains(t, result.Fixes[0].Description, fmt.Sprintf("expanded CSV enum string to %d values (skipped %d invalid: x, x, ", listed, parts*listed))
	assert.True(t, strings.HasSuffix(result.Fixes[0].Description, " more)"), result.Fixes[0].Description)
	// What reading a part that is no number allocates is the standard library's
	// own, about 80 bytes; a list of them all and an error for each were 200.
	assert.Less(t, spent, uint64(parts*listed*120), "allocated %d MB", spent>>20)
}

// An expansion stops at the first value past the room there is.
func TestAnExpansionStopsPastItsRoom(t *testing.T) {
	enum := []any{"1,2,3", 4, "5", "6,7"}
	all, _, expandedAny := expandCSVEnumValues("integer", enum, math.MaxInt)
	assert.True(t, expandedAny)
	assert.Len(t, all, 7)
	for most, want := range map[int]int{0: 1, 1: 2, 2: 3, 3: 4, 4: 5, 5: 6, 6: 7, 7: 7} {
		got, _, _ := expandCSVEnumValues("integer", enum, most)
		assert.Len(t, got, want, "room for %d", most)
	}

	// Members that are no CSV text count toward the room too, and an expansion
	// that stopped among them is still one: the enum is refused, not left as it is.
	plain := []any{1, 2, "3,4"}
	for most, want := range map[int]int{0: 1, 1: 2, 2: 3, 3: 4, 4: 4} {
		got, _, expandedAny := expandCSVEnumValues("integer", plain, most)
		assert.Len(t, got, want, "room for %d", most)
		assert.True(t, expandedAny, "room for %d", most)
	}
	const doc = limitOAS3Header + "paths: {}\ncomponents:\n  schemas:\n    S: {type: integer, enum: [1, 2, '3,4']}\n"
	for _, dryRun := range []bool{false, true} {
		for room := range 4 * enumValueBytes {
			_, err := FixWithOptions(WithParsed(parseRepeated(t, doc)), WithEnabledFixes(FixTypeEnumCSVExpanded),
				WithMaxOutputBytes(len(doc)+room), WithDryRun(dryRun))
			requireRefused(t, err, int64(len(doc)+room))
		}
		result, err := FixWithOptions(WithParsed(parseRepeated(t, doc)), WithEnabledFixes(FixTypeEnumCSVExpanded),
			WithMaxOutputBytes(len(doc)+4*enumValueBytes), WithDryRun(dryRun))
		require.NoError(t, err)
		assert.Equal(t, 1, result.FixCount)
	}

	b := newOutputBudget(100, 4)
	assert.Equal(t, 4, b.room(24))
	assert.Equal(t, 96, b.room(1))
	assert.True(t, b.fits(FixTypeEnumCSVExpanded, 96))
	assert.Zero(t, b.used-4, "asking counts nothing")
	assert.False(t, b.fits(FixTypeEnumCSVExpanded, 97))
	assert.ErrorContains(t, b.refusal(), "enum-csv-expanded fix")
	assert.False(t, b.fits(FixTypeDuplicateOperationId, 1), "a run that was refused stays refused")
	assert.ErrorContains(t, b.refusal(), "enum-csv-expanded fix")
	assert.Zero(t, b.room(1))

	none := newOutputBudget(-1, 4)
	assert.Equal(t, math.MaxInt, none.room(24))
	assert.True(t, none.fits(FixTypeEnumCSVExpanded, math.MaxInt64))
}

func TestOutputBudget(t *testing.T) {
	b := newOutputBudget(10, 4)
	assert.True(t, b.add(FixTypeEnumCSVExpanded, 6))
	assert.NoError(t, b.refusal())
	assert.True(t, b.add(FixTypeEnumCSVExpanded, 0))
	assert.True(t, b.add(FixTypeEnumCSVExpanded, -3), "a size that is not positive counts nothing")
	assert.False(t, b.add(FixTypeEnumCSVExpanded, 1))
	assert.False(t, b.add(FixTypeDuplicateOperationId, 0), "a run that was refused stays refused")
	assert.ErrorContains(t, b.refusal(), "enum-csv-expanded fix")
	assert.Equal(t, int64(10), b.used)

	none := newOutputBudget(-1, 4)
	assert.True(t, none.add(FixTypeEnumCSVExpanded, math.MaxInt64))
	assert.True(t, none.add(FixTypeEnumCSVExpanded, math.MaxInt64))
	assert.NoError(t, none.refusal())

	full := outputBudget{max: math.MaxInt64, used: 1}
	assert.False(t, full.add(FixTypeEnumCSVExpanded, math.MaxInt64))
}
