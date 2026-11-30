package fixer

import (
	"testing"

	"github.com/erraggy/oastools/converter"
	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// missingResponsesSpec has one problem no fix covers: an OAS 3.0 operation must
// have a responses object. The parser reports it, converter refuses the document
// over it, and validator rejects it.
const missingResponsesSpec = `openapi: 3.0.3
info:
  title: T
  version: "1.0.0"
paths:
  /a:
    get:
      operationId: a
`

// mixedSpec pairs a fixable problem with an unfixable one: /a/{id} declares no
// parameter for its path template, which the fixer adds, while /b is missing the
// responses object nothing fixes.
const mixedSpec = `openapi: 3.0.3
info:
  title: T
  version: "1.0.0"
paths:
  /a/{id}:
    get:
      operationId: a
      responses:
        "200":
          description: OK
  /b:
    get:
      operationId: b
`

// cleanSpec has nothing wrong with it.
const cleanSpec = `openapi: 3.0.3
info:
  title: T
  version: "1.0.0"
paths:
  /a:
    get:
      operationId: a
      responses:
        "200":
          description: OK
`

// TestFixRecordsParseErrors covers #470. The fixer used to ignore
// ParseResult.Errors entirely, so a caller had no way to tell a document fixing
// left in good shape from one converter and validator both refuse.
func TestFixRecordsParseErrors(t *testing.T) {
	parseResult, err := parser.ParseWithOptions(parser.WithBytes([]byte(missingResponsesSpec)))
	require.NoError(t, err)
	require.NotEmpty(t, parseResult.Errors, "the fixture must produce a parse error to be worth testing")

	result, err := New().FixParsed(*parseResult)
	require.NoError(t, err)

	assert.True(t, result.HasParseErrors(), "the source document's errors should be reported")
	assert.Len(t, result.ParseErrors, len(parseResult.Errors))
	assert.False(t, result.HasFixes(), "no fix covers a missing responses object")
}

// TestFixRecordsParseErrorsAlongsideFixes keeps the two independent: applying a
// fix is not evidence the document came out clean, which is the reading the old
// exit code invited.
func TestFixRecordsParseErrorsAlongsideFixes(t *testing.T) {
	parseResult, err := parser.ParseWithOptions(parser.WithBytes([]byte(mixedSpec)))
	require.NoError(t, err)

	f := New()
	f.EnabledFixes = []FixType{FixTypeMissingPathParameter}

	result, err := f.FixParsed(*parseResult)
	require.NoError(t, err)

	assert.True(t, result.HasFixes(), "the missing path parameter is fixable")
	assert.True(t, result.HasParseErrors(), "the missing responses object is not")
}

// fixableOnlySpec has the missing path parameter and nothing else, so fixing it
// leaves a document with no errors.
const fixableOnlySpec = `openapi: 3.0.3
info:
  title: T
  version: "1.0.0"
paths:
  /a/{id}:
    get:
      operationId: a
      responses:
        "200":
          description: OK
`

// TestFixAppliesFixesWithoutParseErrors is the case that separates the two
// signals. Applying a fix must not imply errors remain, or every fixed document
// would exit non-zero.
func TestFixAppliesFixesWithoutParseErrors(t *testing.T) {
	parseResult, err := parser.ParseWithOptions(parser.WithBytes([]byte(fixableOnlySpec)))
	require.NoError(t, err)

	f := New()
	f.EnabledFixes = []FixType{FixTypeMissingPathParameter}

	result, err := f.FixParsed(*parseResult)
	require.NoError(t, err)

	assert.True(t, result.HasFixes(), "the missing path parameter is fixable")
	assert.False(t, result.HasParseErrors(), "and nothing else is wrong with it")

	// The converter is the check that matters: it accepts what fixing produced.
	_, convErr := converter.New().ConvertParsed(*result.ToParseResult(), "3.1.0")
	assert.NoError(t, convErr)
}

// TestFixReportsNoParseErrorsForCleanDocument is the half that must not regress:
// a good document still exits 0.
func TestFixReportsNoParseErrorsForCleanDocument(t *testing.T) {
	parseResult, err := parser.ParseWithOptions(parser.WithBytes([]byte(cleanSpec)))
	require.NoError(t, err)
	require.Empty(t, parseResult.Errors)

	result, err := New().FixParsed(*parseResult)
	require.NoError(t, err)

	assert.False(t, result.HasParseErrors())
	assert.Empty(t, result.ParseErrors)
}

// TestFixParseErrorsMatchConverterRefusal ties the two packages together: the
// fixer reports on exactly the documents the converter refuses, which is the
// agreement #470 asked for. Both sides are exercised for real, since asserting
// the fixer against the same field it was populated from would prove nothing.
func TestFixParseErrorsMatchConverterRefusal(t *testing.T) {
	for _, tc := range []struct {
		name        string
		spec        string
		wantRefusal bool
	}{
		{"document converter refuses", missingResponsesSpec, true},
		{"document converter accepts", cleanSpec, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parseResult, err := parser.ParseWithOptions(parser.WithBytes([]byte(tc.spec)))
			require.NoError(t, err)

			result, err := New().FixParsed(*parseResult)
			require.NoError(t, err)
			assert.Equal(t, tc.wantRefusal, result.HasParseErrors(), "fixer")

			_, convErr := converter.New().ConvertParsed(*parseResult, "3.1.0")
			if tc.wantRefusal {
				require.Error(t, convErr, "converter should refuse this document")
				assert.Contains(t, convErr.Error(), "parse error",
					"and refuse it over the same errors the fixer reports")
			} else {
				assert.NoError(t, convErr, "converter should accept this document")
			}
		})
	}
}

// TestToParseResultCarriesParseErrors closes the route around the converter's
// refusal. Handing a FixResult to converter.ConvertParsed must not convert a
// document the same converter refuses when given the file.
func TestToParseResultCarriesParseErrors(t *testing.T) {
	parseResult, err := parser.ParseWithOptions(parser.WithBytes([]byte(missingResponsesSpec)))
	require.NoError(t, err)

	result, err := New().FixParsed(*parseResult)
	require.NoError(t, err)
	require.True(t, result.HasParseErrors())

	converted := result.ToParseResult()
	assert.Len(t, converted.Errors, len(result.ParseErrors))

	_, convErr := converter.New().ConvertParsed(*converted, "3.1.0")
	require.Error(t, convErr, "the fixed document still has the errors no fix covered")
	assert.Contains(t, convErr.Error(), "parse error")
}

// A Responses Object that is present and empty is a structure error, so fix lists
// it among the problems no fix covers instead of reading as a clean document.
func TestFixReportsEmptyResponses(t *testing.T) {
	const spec = `openapi: 3.0.3
info:
  title: T
  version: "1.0.0"
paths:
  /a:
    get:
      description: d
      responses: {}
`
	parseResult, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	require.NoError(t, err)

	result, err := New().FixParsed(*parseResult)
	require.NoError(t, err)

	require.True(t, result.HasParseErrors())
	assert.Contains(t, result.ParseErrors[0].Error(), "at least one response")
}
