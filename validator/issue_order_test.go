package validator

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// listPositions returns the index each issue gives after field, in the order
// the issues are listed, leaving out an issue that names no such index. An
// issue from the parser's structure check names its place in the message.
func listPositions(t *testing.T, issues []ValidationError, field string) []int {
	t.Helper()
	index := regexp.MustCompile(regexp.QuoteMeta(field) + `\[(\d+)\]`)
	var positions []int
	for _, issue := range issues {
		m := index.FindStringSubmatch(issue.Path + " " + issue.Message)
		if m == nil {
			continue
		}
		n, err := strconv.Atoi(m[1])
		require.NoError(t, err)
		positions = append(positions, n)
	}
	return positions
}

// TestIssuesInAListComeInIndexOrder covers a list of more than ten entries with
// an issue in each (#844): compared as text, parameters[10] came before
// parameters[2].
func TestIssuesInAListComeInIndexOrder(t *testing.T) {
	var spec strings.Builder
	spec.WriteString(`
openapi: 3.0.3
info: {title: t, version: "1"}
security:
`)
	for i := range 12 {
		// A requirement naming no declared scheme is an error at security[i].
		fmt.Fprintf(&spec, "  - {missing%d: []}\n", i)
	}
	spec.WriteString(`
paths:
  /a:
    get:
      description: d
      parameters:
`)
	for i := range 12 {
		// An unknown location is an error at parameters[i].
		fmt.Fprintf(&spec, "        - {name: p%d, in: bogus, schema: {type: string}}\n", i)
	}
	spec.WriteString(`
      responses:
        "200": {description: ok}
components:
  schemas:
    S:
      type: string
      allOf:
`)
	for range 12 {
		// An enum member of another type is a warning at allOf[i].
		spec.WriteString("        - {type: string, enum: [a, 1]}\n")
	}

	parsed, err := parser.New().ParseBytes([]byte(spec.String()))
	require.NoError(t, err)

	want := []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11}
	for range 30 {
		result, err := New().ValidateParsed(*parsed)
		require.NoError(t, err)

		assert.Equal(t, want, listPositions(t, result.Errors, "parameters"), "errors under parameters")
		assert.Equal(t, want, listPositions(t, result.Errors, "security"), "errors under security")
		assert.Equal(t, want, listPositions(t, result.Warnings, "allOf"), "warnings under allOf")
	}
}

// TestSortIssuesReadsAnIndexAsANumber holds the order to the one the converter
// and httpvalidator give: by path, then message, each with a list index read as
// a number, and the remaining fields as text.
func TestSortIssuesReadsAnIndexAsANumber(t *testing.T) {
	issue := func(path, message string) ValidationError {
		return ValidationError{Path: path, Message: message}
	}
	want := []ValidationError{
		issue("paths./a.get", "m"),
		issue("paths./a.get.parameters[2]", "m"),
		issue("paths./a.get.parameters[2].schema.allOf[9]", "m"),
		issue("paths./a.get.parameters[2].schema.allOf[10]", "m"),
		issue("paths./a.get.parameters[10]", "conflicts with parameters[3]"),
		issue("paths./a.get.parameters[10]", "conflicts with parameters[20]"),
		issue("paths./a.get.parameters[10]", "m"),
		issue("paths./a.get.responses.200", "m"),
		issue("paths./a10.get", "m"),
		issue("paths./a2.get", "m"),
	}

	for _, order := range [][]int{{0, 1, 2, 3, 4, 5, 6, 7, 8, 9}, {9, 8, 7, 6, 5, 4, 3, 2, 1, 0}, {4, 9, 1, 6, 3, 0, 8, 5, 2, 7}} {
		got := make([]ValidationError, 0, len(want))
		for _, i := range order {
			got = append(got, want[i])
		}
		slices.SortStableFunc(got, compareIssues)
		assert.Equal(t, want, got, "input order %v", order)
	}
}
