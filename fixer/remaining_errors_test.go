package fixer

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/erraggy/oastools/internal/parseerrors"
	"github.com/erraggy/oastools/joiner"
	"github.com/erraggy/oastools/parser"
	"github.com/erraggy/oastools/validator"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// errorTexts returns the message of each error, in order.
func errorTexts(errs []error) []string {
	texts := make([]string, 0, len(errs))
	for _, err := range errs {
		texts = append(texts, err.Error())
	}
	return texts
}

// remainingCases are documents the parser reports structure errors for, with a
// fix that resolves some or all of them.
var remainingCases = []struct {
	name string
	doc  string
	fix  FixType
	// remaining is a part of each error left after the fix, in order.
	remaining []string
}{
	{
		name: "duplicate operationId renamed",
		doc: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get: {operationId: dup, responses: {"200": {description: d}}}
  /b:
    get: {operationId: dup, responses: {"200": {description: d}}}
`,
		fix: FixTypeDuplicateOperationId,
	},
	{
		name: "duplicate operationId renamed in OAS 2.0",
		doc: `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    get: {operationId: dup, responses: {"200": {description: d}}}
  /b:
    get: {operationId: dup, responses: {"200": {description: d}}}
`,
		fix: FixTypeDuplicateOperationId,
	},
	{
		name: "path parameter made required",
		doc: `openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a/{id}:
    get:
      parameters: [{name: id, in: path, schema: {type: string}}]
      responses: {"200": {description: d}}
`,
		fix: FixTypePathParameterNotRequired,
	},
	{
		name: "empty path with a bad pattern pruned",
		doc: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  noslash: {}
  /b:
    get: {responses: {"200": {description: d}}}
`,
		fix: FixTypePrunedEmptyPath,
	},
	{
		name: "what no fix covers stays, in the parser's order",
		doc: `openapi: 3.0.3
info: {version: "1"}
paths:
  /a:
    get: {operationId: dup, responses: {"200": {description: d}}}
  /b:
    get: {operationId: dup}
  /c:
    get: {operationId: dup, responses: {}}
`,
		fix:       FixTypeDuplicateOperationId,
		remaining: []string{"info.title", "paths./b.get.responses", "paths./c.get.responses"},
	},
}

// TestAResolvedParseErrorIsNotCarried covers #708: what the result carries is
// what a parse of the fixed document reports.
func TestAResolvedParseErrorIsNotCarried(t *testing.T) {
	for _, tc := range remainingCases {
		for _, mutable := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/mutable=%t", tc.name, mutable), func(t *testing.T) {
				source := parseText(t, tc.doc)
				before := errorTexts(source.Errors)
				require.Greater(t, len(before), len(tc.remaining), "the fix must have an error to resolve")

				result, err := FixWithOptions(WithParsed(source), WithEnabledFixes(tc.fix), WithMutableInput(mutable))
				require.NoError(t, err)
				require.True(t, result.HasFixes())

				left := errorTexts(result.ParseErrors)
				require.Len(t, left, len(tc.remaining))
				for i, part := range tc.remaining {
					assert.Contains(t, left[i], part)
				}
				assert.Equal(t, len(tc.remaining) > 0, result.HasParseErrors())

				chained := result.ToParseResult()
				assert.Equal(t, left, errorTexts(chained.Errors))
				written, err := chained.MarshalOrderedYAML()
				require.NoError(t, err)
				assert.Equal(t, errorTexts(parseText(t, string(written)).Errors), left, "as a parse of the written document")
				assert.Equal(t, before, errorTexts(source.Errors), "the caller's list is theirs")

				validated, err := validator.ValidateWithOptions(validator.WithParsed(*chained))
				require.NoError(t, err)
				assert.Equal(t, len(tc.remaining) == 0, validated.Valid)
			})
		}
	}
}

// A dry run says which errors the fixes would leave, and hands on the document
// as given, which still has all of them.
func TestADryRunSaysWhatWouldRemain(t *testing.T) {
	for _, tc := range remainingCases {
		t.Run(tc.name, func(t *testing.T) {
			source := parseText(t, tc.doc)
			result, err := FixWithOptions(WithParsed(source), WithEnabledFixes(tc.fix), WithDryRun(true))
			require.NoError(t, err)

			assert.Len(t, result.ParseErrors, len(tc.remaining))
			assert.Equal(t, errorTexts(source.Errors), errorTexts(result.ToParseResult().Errors))
		})
	}
}

func TestAJoinTakesADocumentWhoseErrorsAreFixed(t *testing.T) {
	fixed, err := FixWithOptions(WithParsed(parseText(t, remainingCases[0].doc)), WithEnabledFixes(FixTypeDuplicateOperationId))
	require.NoError(t, err)
	other := parseText(t, `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /other:
    get: {responses: {"200": {description: d}}}
`)
	_, err = joiner.New(joiner.DefaultConfig()).JoinParsed([]parser.ParseResult{*fixed.ToParseResult(), other})
	require.NoError(t, err)
}

// An error the structure check did not find is the caller's, and no fix is known
// to resolve it.
func TestAnErrorOfTheCallersStays(t *testing.T) {
	mine := errors.New("mine")

	source := parseText(t, remainingCases[0].doc)
	source.Errors = append(source.Errors, mine)
	result, err := FixWithOptions(WithParsed(source), WithEnabledFixes(FixTypeDuplicateOperationId))
	require.NoError(t, err)
	assert.Equal(t, []error{mine}, result.ParseErrors)

	// A document parsed without the structure check is not checked here either.
	unchecked, err := parser.ParseWithOptions(
		parser.WithBytes([]byte(remainingCases[len(remainingCases)-1].doc)), parser.WithValidateStructure(false))
	require.NoError(t, err)
	require.Empty(t, unchecked.Errors)
	unchecked.Errors = []error{mine}
	result, err = FixWithOptions(WithParsed(*unchecked), WithEnabledFixes(FixTypeDuplicateOperationId))
	require.NoError(t, err)
	require.True(t, result.HasFixes())
	assert.Equal(t, []error{mine}, result.ParseErrors)
}

// A parse lists some of the errors of a document with a great many and counts
// the rest, and a fix can resolve errors of both.
func TestErrorsAParseOnlyCountedAreResolvedToo(t *testing.T) {
	// Each error holds its long path twice, so few of them reach the size limit.
	const operations = 137
	var doc strings.Builder
	doc.WriteString("openapi: 3.0.3\ninfo: {title: t, version: '1'}\npaths:\n")
	long := strings.Repeat("a", 500_000)
	for i := range operations {
		fmt.Fprintf(&doc, "  /%d%s:\n    get: {operationId: dup, responses: {'200': {description: d}}}\n", i, long)
	}
	source := parseText(t, doc.String())
	require.Equal(t, operations-1, parseerrors.Count(source.Errors))
	require.Less(t, len(source.Errors), operations-1, "the parse must leave some errors out")

	result, err := FixWithOptions(WithParsed(source), WithEnabledFixes(FixTypeDuplicateOperationId))
	require.NoError(t, err)
	assert.Zero(t, parseerrors.Count(result.ParseErrors))
}

// OAS 3.1 and later require one of paths, components and webhooks, so pruning a
// document that has only components keeps that field when nothing is left in it.
func TestPruningKeepsTheOnlyRootFieldADocumentHas(t *testing.T) {
	const components = `components:
  schemas:
    A: {type: string}
`
	const head = "openapi: 3.1.0\ninfo: {title: t, version: '1'}\n"
	for _, tc := range []struct {
		name string
		doc  string
		kept bool
	}{
		{"components alone", head + components, true},
		{"beside paths", head + "paths: {}\n" + components, false},
		{"beside webhooks", head + "webhooks: {}\n" + components, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, err := FixWithOptions(WithParsed(parseText(t, tc.doc)), WithEnabledFixes(FixTypePrunedUnusedSchema))
			require.NoError(t, err)
			require.Equal(t, 1, result.FixCount)

			written, err := result.ToParseResult().MarshalOrderedYAML()
			require.NoError(t, err)
			again := parseText(t, string(written))
			assert.Empty(t, again.Errors)
			fixed, ok := again.OAS3Document()
			require.True(t, ok)
			assert.Equal(t, tc.kept, fixed.Components != nil)
		})
	}
}

// A run that fixes nothing has resolved nothing, so it hands the errors on as
// they came, whatever the document says by then.
func TestARunWithNoFixHandsTheErrorsOn(t *testing.T) {
	source := parseText(t, remainingCases[0].doc)
	document, ok := source.OAS3Document()
	require.True(t, ok)
	document.Paths["/b"].Get.OperationID = "other"

	result, err := FixWithOptions(WithParsed(source), WithEnabledFixes(FixTypeDuplicateOperationId))
	require.NoError(t, err)
	require.False(t, result.HasFixes())
	assert.Equal(t, source.Errors, result.ParseErrors)
}

// A caller can hand over errors it wrapped or added around the parser's, and a
// parse result without a version.
func TestErrorsOfAParseResultBuiltInGo(t *testing.T) {
	const doc = `openapi: 3.0.3
info: {version: "1"}
paths:
  /a:
    get: {operationId: dup, responses: {"200": {description: d}}}
  /b:
    get: {operationId: dup}
`
	parsed := parseText(t, doc)
	require.Len(t, parsed.Errors, 3)
	noTitle, duplicate, noResponses := parsed.Errors[0], parsed.Errors[1], parsed.Errors[2]
	title, missing := noTitle.Error(), noResponses.Error()
	first, last := errors.New("first"), errors.New("last")
	wrapped := fmt.Errorf("api.yaml: %w", duplicate)

	for _, tc := range []struct {
		name string
		errs []error
		want []string
	}{
		{"around", []error{first, noTitle, duplicate, noResponses, last}, []string{"first", title, missing, "last"}},
		{"wrapped", []error{noTitle, wrapped, noResponses}, []string{title, wrapped.Error(), missing}},
		{"the text of a structure error", []error{noTitle, duplicate, noResponses, errors.New(missing)}, []string{title, missing, missing}},
		{"the text of a root error", []error{noTitle, duplicate, noResponses, errors.New(title)}, []string{title, missing, title}},
		{"the text of a root error, before it", []error{errors.New(title), noTitle, duplicate, noResponses}, []string{title, title, missing}},
		{"without the root error", []error{duplicate, noResponses}, []string{missing}},
		{"joined", []error{errors.Join(first, duplicate)}, []string{errors.Join(first, duplicate).Error()}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := parser.ParseResult{Document: parsed.Document, Version: parsed.Version, Errors: tc.errs}
			result, err := FixWithOptions(WithParsed(source), WithEnabledFixes(FixTypeDuplicateOperationId))
			require.NoError(t, err)
			require.True(t, result.HasFixes())
			assert.Equal(t, tc.want, errorTexts(result.ParseErrors))

			// An error the fixes do not decide about is the very one handed over,
			// not another with its text.
			for _, given := range tc.errs {
				if !isStructureError(given) {
					assert.True(t, slices.ContainsFunc(result.ParseErrors, func(err error) bool {
						return any(err) == any(given)
					}), "%v", given)
				}
			}
		})
	}

	// With no version, or one an OAS 3 document cannot have, there are no rules
	// to check by.
	document, ok := parsed.OAS3Document()
	require.True(t, ok)
	for _, version := range []parser.OASVersion{parser.Unknown, parser.OASVersion20} {
		odd := *document
		odd.OASVersion = version
		source := parser.ParseResult{Document: &odd, Errors: parsed.Errors}
		result, err := FixWithOptions(WithParsed(source), WithEnabledFixes(FixTypeDuplicateOperationId))
		require.NoError(t, err)
		require.True(t, result.HasFixes())
		assert.Equal(t, parsed.Errors, result.ParseErrors)
	}
}

// An error about the document as a whole can be among those the source only
// counted. It is listed once the fixes have made room for it.
func TestARootErrorTheSourceOnlyCountedIsListed(t *testing.T) {
	const paths = 100_000
	doc := &parser.OAS3Document{
		OpenAPI:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Info:       &parser.Info{Version: "1"},
		Paths:      make(parser.Paths, paths),
		Webhooks:   map[string]*parser.PathItem{},
	}
	for i := range paths {
		// A path with no slash in front is an error, and one with no operation
		// is pruned.
		doc.Paths["p"+strconv.Itoa(i)] = &parser.PathItem{}
	}
	source := parser.ParseResult{Document: doc, Version: "3.0.3", OASVersion: parser.OASVersion303}
	source.Errors = source.StructureErrors()
	require.Len(t, source.Errors, paths+1)
	require.True(t, omitsErrors(source.Errors))

	result, err := FixWithOptions(WithParsed(source), WithEnabledFixes(FixTypePrunedEmptyPath))
	require.NoError(t, err)
	require.Len(t, result.ParseErrors, 2)
	assert.ErrorContains(t, result.ParseErrors[0], "missing required field 'info.title'")
	assert.ErrorContains(t, result.ParseErrors[1], "'webhooks' field is only supported in OAS 3.1.0 and later")
}
