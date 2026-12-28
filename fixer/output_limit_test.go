package fixer

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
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
		}},
		{"a parameter per template name and operation in OAS 2.0", FixTypeMissingPathParameter, func(n int) string {
			return limitOAS2Header + "paths:\n" + repeat(max(1, n/20), func(i int) string {
				return fmt.Sprintf("  %s: {get: {}, put: {}, post: {}, delete: {}, options: {}, head: {}, patch: {}}\n",
					template(fmt.Sprintf("%d", i), 4*n))
			})
		}},
		{"an operationId per operation sharing a long one", FixTypeDuplicateOperationId, func(n int) string {
			return limitOAS3Header + "x-id: &id " + strings.Repeat("a", 250*n) + "\npaths:\n" +
				repeat(4*n, func(i int) string { return fmt.Sprintf("  /p%d: {get: {operationId: *id, %s}}\n", i, noResponses) })
		}},
		{"an operationId per webhook sharing a long one", FixTypeDuplicateOperationId, func(n int) string {
			return limitOAS3Header + "x-id: &id " + strings.Repeat("a", 250*n) + "\nwebhooks:\n" +
				repeat(4*n, func(i int) string { return fmt.Sprintf("  w%d: {post: {operationId: *id, %s}}\n", i, noResponses) })
		}},
		{"an operationId per operation sharing a long one in OAS 2.0", FixTypeDuplicateOperationId, func(n int) string {
			return limitOAS2Header + "x-id: &id " + strings.Repeat("a", 250*n) + "\npaths:\n" +
				repeat(4*n, func(i int) string { return fmt.Sprintf("  /p%d: {get: {operationId: *id, %s}}\n", i, noResponses) })
		}},
		{"enum values per schema sharing a CSV enum", FixTypeEnumCSVExpanded, func(n int) string {
			return limitOAS3Header + "x-enum: &enum " + csv(125*n) + "\npaths: {}\ncomponents:\n  schemas:\n" +
				repeat(n, func(i int) string { return fmt.Sprintf("    S%d: {type: integer, enum: *enum}\n", i) })
		}},
		{"enum values per OAS 2.0 parameter sharing a CSV enum", FixTypeEnumCSVExpanded, func(n int) string {
			return limitOAS2Header + "x-enum: &enum " + csv(125*n) + "\npaths: {}\nparameters:\n" +
				repeat(n, func(i int) string { return fmt.Sprintf("  P%d: {name: q, in: query, type: number, enum: *enum}\n", i) })
		}},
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
					result, err = FixWithOptions(WithParsed(parsed), WithMutableInput(true), WithEnabledFixes(tt.fix), WithDryRun(dryRun))
				})
				reached := requireRefused(t, err, 64<<20)
				assert.Contains(t, reached, string(tt.fix))
				assert.Nil(t, result)
				// Finding a free name makes about six texts of its length, of which
				// one is kept, so that fix allocates six times what it may keep.
				assert.Less(t, spent, uint64(500<<20), "allocated %d MB", spent>>20)
			})
		}
	}
}

// What is counted has to be near what is written: a place that is not counted
// leaves a document many times the limit it is held to.
func TestWhatIsCountedCoversWhatAFixWrites(t *testing.T) {
	for _, tt := range repeatedTexts() {
		t.Run(tt.name, func(t *testing.T) {
			parsed := parseRepeated(t, tt.doc(60))
			fix := func(limit int, dryRun bool) (*FixResult, error) {
				return FixWithOptions(WithParsed(parsed), WithEnabledFixes(tt.fix), WithMaxOutputBytes(limit), WithDryRun(dryRun))
			}
			free, err := fix(-1, false)
			require.NoError(t, err)
			data, err := json.Marshal(free.Document)
			require.NoError(t, err)
			written := len(data)
			require.Greater(t, written, 3*int(parsed.SourceSize)/2, "the fix repeats nothing")
			// A copy shares its texts, which writing it repeats.
			held := int(bytesAllocatedBy(func() { deepCopied(t, free.Document) }))

			// The refusal is the same on every run, and a dry run has it too.
			low := max(written, held) * 2 / 3
			for i := range 20 {
				_, err = fix(low, i%2 == 1)
				requireRefused(t, err, int64(low))
			}
			for _, dryRun := range []bool{false, true} {
				want, err := fix(-1, dryRun)
				require.NoError(t, err)
				got, err := fix(2*(written+held), dryRun)
				require.NoError(t, err, "what is counted is over twice what is written and held")
				assert.Equal(t, want, got)
			}
		})
	}
}

// deepCopied returns a copy of a fixed document.
func deepCopied(t testing.TB, doc any) any {
	t.Helper()
	switch doc := doc.(type) {
	case *parser.OAS2Document:
		return doc.DeepCopy()
	case *parser.OAS3Document:
		return doc.DeepCopy()
	}
	require.Failf(t, "not a document", "%T", doc)
	return nil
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

	full := newOutputBudget(math.MaxInt64, 1)
	assert.False(t, full.add(FixTypeEnumCSVExpanded, math.MaxInt64))
}
