package parser

import (
	"fmt"
	"strings"
	"testing"

	"github.com/erraggy/oastools/internal/issuecap"
	"github.com/erraggy/oastools/internal/stringutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func structureErrorsOf(t *testing.T, doc string) []error {
	t.Helper()
	result, err := ParseWithOptions(WithBytes([]byte(doc)))
	require.NoError(t, err)
	return result.Errors
}

func textOf(errs []error) int {
	total := 0
	for _, err := range errs {
		total += len(err.Error())
	}
	return total
}

func TestAStructureMessageQuotesALongValueInPart(t *testing.T) {
	long := strings.Repeat("a", 100_000)
	tests := []struct {
		name string
		doc  string
		// errors is how many structure errors the document has.
		errors int
	}{
		{
			name: "a parameter location, written once and used by alias",
			doc: "openapi: 3.0.3\ninfo: {title: t, version: '1'}\nx-n: &n " + long +
				"\npaths:\n  /p:\n    get:\n      responses: {'200': {description: d}}\n      parameters: [" +
				strings.TrimSuffix(strings.Repeat("{name: q, in: *n},", 500), ",") + "]\n",
			errors: 500,
		},
		{
			name: "a status code",
			doc: "openapi: 3.0.3\ninfo: {title: t, version: '1'}\nx-n: &n " + long + "\npaths:\n" +
				manyPaths(500, "{get: {responses: {*n : {description: d}}}}"),
			errors: 500,
		},
		{
			name: "the first place of a repeated operationId",
			doc: "openapi: 3.0.3\ninfo: {title: t, version: '1'}\npaths:\n  /" + long + ": {get: {operationId: x, responses: {'200': {description: d}}}}\n" +
				manyPaths(500, "{get: {operationId: x, responses: {'200': {description: d}}}}"),
			errors: 500,
		},
		{
			name: "a repeated operationId itself",
			doc: "openapi: 3.0.3\ninfo: {title: t, version: '1'}\nx-n: &n " + long + "\npaths:\n" +
				manyPaths(501, "{get: {operationId: *n, responses: {'200': {description: d}}}}"),
			errors: 500,
		},
		{
			name: "an OAS 2.0 status code",
			doc: "swagger: '2.0'\ninfo: {title: t, version: '1'}\nx-n: &n " + long + "\npaths:\n" +
				manyPaths(500, "{get: {responses: {*n : {description: d}}}}"),
			errors: 500,
		},
		{
			name: "a version",
			doc: "openapi: 3.0.3-" + long + "\ninfo: {title: t, version: '1'}\npaths:\n" +
				manyPaths(500, "{get: {}}"),
			errors: 500,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			errs := structureErrorsOf(t, tt.doc)
			require.Len(t, errs, tt.errors)
			// Each message is a sentence and at most three quoted paths.
			for _, err := range errs {
				require.Less(t, len(err.Error()), 3*stringutil.MaxQuotedPath+600, "%.300s", err.Error())
			}
			assert.Contains(t, errs[0].Error(), "aaaaaaaa...")
		})
	}
}

func manyPaths(count int, item string) string {
	var b strings.Builder
	for i := range count {
		fmt.Fprintf(&b, "  /b%d: %s\n", i, item)
	}
	return b.String()
}

func TestAStructureMessageKeepsBothEndsOfALongPath(t *testing.T) {
	long := strings.Repeat("a", 2000)
	errs := structureErrorsOf(t, "openapi: 3.0.3\ninfo: {title: t, version: '1'}\npaths:\n  /"+long+"/tail: {get: {}}\n")
	require.Len(t, errs, 1)
	message := errs[0].Error()
	assert.Contains(t, message, "'paths./aaaa")
	assert.Contains(t, message, "aaaa/tail.get.responses'")
	assert.Less(t, len(message), 1000)

	// The path the error is matched by is whole.
	var field *fieldError
	require.ErrorAs(t, errs[0], &field)
	assert.Equal(t, "paths./"+long+"/tail.get.responses", field.field)
}

func TestStructureErrorsPastTheLimitAreCounted(t *testing.T) {
	doc := "openapi: 3.0.3\ninfo: {title: t, version: '1'}\npaths:\n" + "  /a:\n    get:\n      responses: {'200': {description: d}}\n      parameters: [" +
		strings.TrimSuffix(strings.Repeat("{in: query},", issuecap.DefaultMax+50), ",") + "]\n"
	errs := structureErrorsOf(t, doc)
	require.Len(t, errs, issuecap.DefaultMax+1)
	assert.EqualError(t, errs[len(errs)-1], "parser: 50 more structure errors are not listed")
	// The check visits a list in order, so the first are the ones listed.
	assert.Contains(t, errs[0].Error(), "'paths./a.get.parameters[0].name'")
	assert.Contains(t, errs[1].Error(), "'paths./a.get.parameters[1].name'")
}

func TestStructureErrorsUnderALongPathAreLimitedBySize(t *testing.T) {
	// 8 operations with 3 faults under each of 20 paths of 200 KB. An error keeps
	// its whole path to be matched by, twice for a parameter's: 160 MB in all.
	const length, errorCount = 200_000, 20 * 8 * 3
	long := strings.Repeat("a", length)
	const operation = "{parameters: [{in: query}, {in: query}]}"
	var b strings.Builder
	b.WriteString("openapi: 3.0.3\ninfo: {title: t, version: '1'}\npaths:\n")
	for i := range 20 {
		fmt.Fprintf(&b, "  /%d%s: {", i, long)
		for _, method := range []string{"get", "put", "post", "delete", "options", "head", "patch", "trace"} {
			fmt.Fprintf(&b, "%s: %s, ", method, operation)
		}
		b.WriteString("}\n")
	}
	errs := structureErrorsOf(t, b.String())
	require.NotEmpty(t, errs)
	last := errs[len(errs)-1].Error()
	require.Contains(t, last, "more structure errors are not listed")
	var omitted int
	_, err := fmt.Sscanf(last, "parser: %d more", &omitted)
	require.NoError(t, err)
	assert.Equal(t, errorCount, len(errs)-1+omitted)

	held := 0
	for _, e := range errs {
		held += structureErrorSize(e)
	}
	// The error that reaches the size is kept, so the list is over by one at most.
	assert.Less(t, held, issuecap.DefaultMaxBytes+2*length+5000)
	assert.Greater(t, held, issuecap.DefaultMaxBytes/2)
	assert.Less(t, textOf(errs), errorCount*2000)
}

func TestADocumentWithoutStructureErrorsHasAnEmptyList(t *testing.T) {
	result, err := ParseWithOptions(WithBytes([]byte("openapi: 3.0.3\ninfo: {title: t, version: '1'}\npaths: {}\n")))
	require.NoError(t, err)
	assert.Empty(t, result.Errors)
}

// TestNoStructureMessageHoldsALongTextWhole breaks every rule of the structure
// check that quotes the document, with one long text in each place.
func TestNoStructureMessageHoldsALongTextWhole(t *testing.T) {
	long := strings.Repeat("a", 5000)
	operations := `
  ` + long + `:
    get: {operationId: ` + long + `, responses: {}}
  /` + long + `:
    get:
      operationId: ` + long + `
      parameters: [{in: query}, {name: q}, {name: q, in: ` + long + `}, {name: q, in: path}]
      requestBody: {}
      responses: {'` + long + `': {description: d}, 9XX: {description: d}}
    put: {}
`
	for _, tt := range []struct {
		name, doc string
		errors    int
	}{
		{"3.0", "openapi: 3.0.3-" + long + "\ninfo: {}\nwebhooks: {}\npaths:" + operations, 14},
		{"3.1", "openapi: 3.1.1-" + long + "\ninfo: {}\npaths: {}\nwebhooks:" + operations, 11},
		{"no info", "openapi: 3.0.3-" + long + "\n", 2},
		{"2.0", "swagger: 2.0.0-" + long + "\ninfo: {}\npaths:" + operations, 12},
	} {
		t.Run(tt.name, func(t *testing.T) {
			errs := structureErrorsOf(t, tt.doc)
			assert.Equal(t, tt.errors, len(errs))
			for _, err := range errs {
				assert.Less(t, len(err.Error()), 3*stringutil.MaxQuotedPath+600, "%.300s", err.Error())
			}
		})
	}
}

// TestALongPathCanBeToldFromAnother has two paths whose messages are the same,
// since they differ only in what a message leaves out.
func TestALongPathCanBeToldFromAnother(t *testing.T) {
	half := strings.Repeat("a", 1000)
	one, two := half+"1"+half, half+"2"+half
	item := func(key string) string {
		return "\n  /" + key + ": {get: {operationId: x, responses: {'999': {description: d}}}, put: {}, post: {requestBody: {}, responses: {'200': {description: d}}}}" +
			"\n  " + key + ": {get: {responses: {'200': {description: d}}}}"
	}
	for _, version := range []string{"openapi: 3.0.3", "swagger: '2.0'"} {
		errs := structureErrorsOf(t, version+"\ninfo: {title: t, version: '1'}\npaths:\n  /0: {get: {operationId: x, responses: {'200': {description: d}}}}"+item(one)+item(two)+"\n")
		require.NotEmpty(t, errs)
		messages, places := map[string]int{}, map[string]bool{}
		for _, err := range errs {
			messages[err.Error()]++
			var structure *StructureError
			if assert.ErrorAs(t, err, &structure, "%.80s", err) {
				places[string(structure.Kind)+structure.Path] = true
			}
		}
		assert.Less(t, len(messages), len(errs), "the messages are meant to be the same")
		assert.Len(t, places, len(errs))
	}
}

func TestTheSizeOfAStructureErrorIsWhatItHolds(t *testing.T) {
	errs := structureErrorsOf(t, `openapi: 3.0.3
info: {version: '1'}
paths:
  /a:
    get: {requestBody: {}, parameters: [{in: query}]}
`)
	const overhead = 64
	want := map[string]int{
		// A plain error, matched by its field.
		"info.title": len("info.title"),
		// The path of the error and the field it is matched by are one string.
		"paths./a.get.responses": len("paths./a.get.responses"),
		// A field of the object the error names, so two strings.
		"paths./a.get.parameters[0].name": len("paths./a.get.parameters[0]") + len("paths./a.get.parameters[0].name"),
		// The object the empty map is in as well.
		"paths./a.get.requestBody.content": len("paths./a.get.requestBody") + len("paths./a.get.requestBody.content"),
	}
	require.Len(t, errs, len(want))
	for _, err := range errs {
		var field *fieldError
		require.ErrorAs(t, err, &field)
		assert.Equal(t, want[field.field]+len(err.Error())+overhead, structureErrorSize(err), field.field)
	}
}

// TestAWrongTypeElsewhereDoesNotHideAnError has a wrong type beside a fault it
// does not explain, at the place that would explain one about the whole object.
func TestAWrongTypeElsewhereDoesNotHideAnError(t *testing.T) {
	errs := structureErrorsOf(t, `openapi: 3.0.3
info: {title: t, version: '1'}
paths:
  zz: {$ref: 5}
`)
	require.Len(t, errs, 2)
	require.ErrorIs(t, errs[0], ErrInvalidType)
	assert.EqualError(t, errs[1], "oas 3.0.3: invalid path pattern 'paths.zz': path must begin with '/'")
}

// StructureErrors reads the document as it is when asked, and reports what a
// parse of it would.
func TestStructureErrorsOfADocumentAsItIsNow(t *testing.T) {
	const doc = `openapi: 3.0.3
info: {title: 5, version: "1"}
paths:
  /a:
    get: {operationId: a}
  /b:
    get: {operationId: a, responses: {"200": {description: d}}}
`
	parsed, err := ParseWithOptions(WithBytes([]byte(doc)))
	require.NoError(t, err)

	texts := func(errs []error) (all []string) {
		for _, err := range errs {
			all = append(all, err.Error())
		}
		return all
	}
	require.Len(t, parsed.Errors, 3, "the wrong type, the missing responses and the duplicate")
	assert.Equal(t, texts(parsed.Errors[1:]), texts(parsed.StructureErrors()), "a title of the wrong type is not also a missing one")

	document, ok := parsed.OAS3Document()
	require.True(t, ok)
	document.Paths["/b"].Get.OperationID = "b"
	assert.Equal(t, texts(parsed.Errors[1:2]), texts(parsed.StructureErrors()))
	assert.Len(t, parsed.Errors, 3, "the list of the parse is left alone")
}
