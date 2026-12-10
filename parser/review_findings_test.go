package parser

import (
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func parseOAS3(t *testing.T, spec string, opts ...Option) (*ParseResult, *OAS3Document) {
	t.Helper()
	result, err := ParseWithOptions(append([]Option{WithBytes([]byte(spec))}, opts...)...)
	require.NoError(t, err)
	doc, ok := result.OAS3Document()
	require.True(t, ok)
	return result, doc
}

// An entry left out for being the wrong type keeps its place, so what follows is
// reported at the index it was written at.
func TestStructureErrorsKeepTheWrittenIndex(t *testing.T) {
	result, _ := parseOAS3(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters: [17, {name: 7, in: query}, {in: query}]
      responses: {"200": {description: ok}}
`)

	messages := make([]string, 0, len(result.Errors))
	for _, err := range result.Errors {
		messages = append(messages, err.Error())
	}
	assert.Contains(t, strings.Join(messages, "\n"), "parameters[2].name")
}

// A quote in a key does not make one fault account for another field's error,
// wherever the quote falls.
func TestFaultUnderAQuotedKeyHidesNothingElse(t *testing.T) {
	for name, tc := range map[string]struct{ paths, kept string }{
		"the faulted key":         {`{a: {}, "a'b": 7}`, "paths.a'"},
		"the other key":           {`{a: 7, "a':b": {}}`, "paths.a':b'"},
		"the other key and space": {`{a: 7, "a' b": {}}`, "paths.a' b'"},
	} {
		t.Run(name, func(t *testing.T) {
			result, _ := parseOAS3(t, "openapi: 3.0.3\ninfo: {title: t, version: \"1\"}\npaths: "+tc.paths+"\n")

			var other []string
			for _, err := range result.Errors {
				if !errors.Is(err, ErrInvalidType) {
					other = append(other, err.Error())
				}
			}
			assert.Contains(t, strings.Join(other, "\n"), "invalid path pattern '"+tc.kept)
		})
	}
}

// Accepting a numeric info.version must not round a sibling integer.
func TestNumericVersionKeepsLargeJSONIntegersExact(t *testing.T) {
	if strconv.IntSize == 32 {
		t.Skip("the integer does not fit this platform's int")
	}
	_, doc := parseOAS3(t, `{"openapi":"3.0.3","info":{"title":"t","version":1},"paths":{},`+
		`"components":{"schemas":{"A":{"maxLength":9007199254740993}}}}`)

	assert.Equal(t, "1", doc.Info.Version)
	require.NotNil(t, doc.Components.Schemas["A"].MaxLength)
	assert.EqualValues(t, int64(9007199254740993), *doc.Components.Schemas["A"].MaxLength)
}

// A number that only rounds to an integer is not one.
func TestFractionThatRoundsIsNotAnInteger(t *testing.T) {
	_, err := ParseWithOptions(WithBytes([]byte(`{"openapi":"3.0.3","info":{"title":"t","version":"1"},"paths":{},` +
		`"components":{"schemas":{"A":{"maxLength":3.00000000000000001}}}}`)))

	require.Error(t, err)
}

// Reading a key as text leaves the value an alias of it names alone.
func TestKeyReadAsTextDoesNotChangeItsAnchor(t *testing.T) {
	result, doc := parseOAS3(t, `
openapi: 3.0.3
x-k: {&b true: x}
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    A: {type: string, nullable: *b}
`)

	assert.Empty(t, result.Errors)
	assert.True(t, doc.Components.Schemas["A"].Nullable)
}

// A date read as text where a string belongs stays a date wherever else its
// anchor is used.
func TestDateReadAsTextDoesNotChangeItsOtherUses(t *testing.T) {
	spec := `
openapi: 3.0.3
info: {title: &d 2024-01-01, version: "1"}
paths: {}
components:
  schemas:
    A: {type: string, example: *d}
`
	merged := `
openapi: 3.0.3
x-base: &base {title: 2024-01-01, version: "1"}
info: *base
paths: {}
`
	for mode, opts := range map[string][]Option{"plain": nil, "resolved": {WithResolveRefs(true)}} {
		t.Run(mode, func(t *testing.T) {
			result, doc := parseOAS3(t, spec, opts...)
			assert.Empty(t, result.Errors)
			assert.Equal(t, "2024-01-01", doc.Info.Title)
			assert.IsType(t, time.Time{}, doc.Components.Schemas["A"].Example)

			result, doc = parseOAS3(t, merged, opts...)
			assert.Empty(t, result.Errors)
			assert.Equal(t, "2024-01-01", doc.Info.Title)
			assert.IsType(t, time.Time{}, result.Data["x-base"].(map[string]any)["title"])
		})
	}
}

func TestInvalidTypeErrorIgnoresOtherErrors(t *testing.T) {
	structural := errors.New("oas 3.x: missing required field")
	first := errors.Join(ErrInvalidType, errors.New("first"))

	assert.NoError(t, (&ParseResult{}).InvalidTypeError())
	assert.NoError(t, (&ParseResult{Errors: []error{structural}}).InvalidTypeError())
	assert.Same(t, first, (&ParseResult{Errors: []error{structural, first, ErrInvalidType}}).InvalidTypeError())
}

// Whether a literal is an integer is read from its text, whatever its length.
func TestIsIntegralLiteral(t *testing.T) {
	for literal, want := range map[string]bool{
		"3": true, "-3.0": true, "1e1": true, "1.5e1": true, "100e-2": true, "0.000": true, "0e-9": true,
		"3.5": false, "1e-1": false, "1.25e1": false, "101e-2": false,
		"3." + strings.Repeat("0", 70) + "1": false,
		"3." + strings.Repeat("0", 70):       true,
		"1e99999999999999999999":             false,
	} {
		assert.Equal(t, want, isIntegralLiteral(literal), literal)
	}
}

// Only a number or boolean version is quoted for the struct decoder, and a
// document it still cannot read is read from the generic map.
func TestNumericVersionBesideAnotherSpelling(t *testing.T) {
	for name, info := range map[string]string{
		"repeated with an object": `"title":"t","version":{"a":1},"version":1`,
		"another case":            `"title":"t","version":1,"Version":2`,
	} {
		t.Run(name, func(t *testing.T) {
			_, doc := parseOAS3(t, `{"openapi":"3.0.3","info":{`+info+`},"paths":{}}`)
			assert.Equal(t, "t", doc.Info.Title)
			assert.Equal(t, "1", doc.Info.Version)
		})
	}
}

// An integral float elsewhere is warned about whether or not info.version is
// quoted, and an exponent at the int limit does not wrap round.
func TestNumericVersionKeepsTheIntegralNumberWarning(t *testing.T) {
	result, doc := parseOAS3(t, `{"openapi":"3.0.3","info":{"title":"t","version":1},"paths":{},`+
		`"components":{"schemas":{"A":{"minLength":3.0}}}}`)

	assert.Equal(t, "1", doc.Info.Version)
	assert.Contains(t, strings.Join(result.Warnings, "\n"), "struct decode failed")
	assert.False(t, isIntegralLiteral("1e-9223372036854775808"))
	assert.True(t, isIntegralLiteral("0e99999999999999999999"))
}

// A long key is cut down in a message, which can spell another key of the
// document. A fault under it still accounts for nothing but its own field.
func TestFaultUnderAShortenedPathHidesNothingElse(t *testing.T) {
	prefix := strings.Repeat("a", maxSegmentBytes)
	result, _ := parseOAS3(t, "openapi: 3.0.3\ninfo: {title: t, version: \"1\"}\npaths: {"+
		prefix+"...: {}, "+prefix+"b: 7}\n")

	var other []string
	for _, err := range result.Errors {
		if !errors.Is(err, ErrInvalidType) {
			other = append(other, err.Error())
		}
	}
	assert.Contains(t, strings.Join(other, "\n"), "invalid path pattern 'paths."+prefix+"...'")
}

// An error about a value, which may be spelled like a path, is accounted for by
// no fault.
func TestFaultHidesNoDuplicateOperationID(t *testing.T) {
	result, _ := parseOAS3(t, `
openapi: 3.0.3
info: {title: 7, version: "1"}
paths:
  /a: {get: {operationId: "info.title'x", responses: {"200": {description: ok}}}}
  /b: {get: {operationId: "info.title'x", responses: {"200": {description: ok}}}}
`)

	messages := make([]string, 0, len(result.Errors))
	for _, err := range result.Errors {
		messages = append(messages, err.Error())
	}
	joined := strings.Join(messages, "\n")
	assert.Contains(t, joined, "duplicate operationId")
	assert.NotContains(t, joined, "missing required field 'info.title'", "the fault still accounts for the field it emptied")
}
