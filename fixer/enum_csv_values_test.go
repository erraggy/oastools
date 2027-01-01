package fixer

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestCSVEnumValues holds the expansion to values the type admits and both
// formats can write, read from a document as the command reads it.
func TestCSVEnumValues(t *testing.T) {
	tests := []struct {
		name, schema string
		want         []any
		skipped      string
	}{
		{"a string is one of the types", `{type: [integer, string], enum: ["1,2"]}`, []any{"1,2"}, ""},
		{"number beside integer", `{type: [integer, number], enum: ["1,2.5"]}`, []any{int64(1), 2.5}, ""},
		{"null beside number", `{type: ["null", number], enum: ["1,2.5", null]}`, []any{int64(1), 2.5, nil}, ""},
		{"integer after another type", `{type: [boolean, integer], enum: ["1,2"]}`, []any{int64(1), int64(2)}, ""},
		{"no numeric type", `{type: [boolean, array], enum: ["1,2"]}`, []any{"1,2"}, ""},
		{"not numbers in JSON", `{type: number, enum: ["1,NaN,Inf,-Infinity,2"]}`, []any{int64(1), int64(2)}, " (skipped 3 invalid: NaN, Inf, -Infinity)"},
		{"nothing but NaN", `{type: number, enum: ["NaN,nan"]}`, []any{"NaN,nan"}, ""},
		{"integer past int64", `{type: integer, enum: ["1,18446744073709551615,18446744073709551616"]}`,
			[]any{int64(1), uint64(math.MaxUint64)}, " (skipped 1 invalid: 18446744073709551616)"},
		{"integers written with a point", `{type: integer, enum: ["1.0,2e0,2.5,3"]}`, []any{int64(1), int64(2), int64(3)}, " (skipped 1 invalid: 2.5)"},
		{"integers a float64 rounds", `{type: number, enum: ["9007199254740992,9007199254740993,-9007199254740993,1000000,0.5"]}`,
			[]any{int64(9007199254740992), int64(9007199254740993), int64(-9007199254740993), int64(1_000_000), 0.5}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := "openapi: 3.1.0\ninfo: {title: t, version: \"1\"}\npaths: {}\ncomponents: {schemas: {S: " + tt.schema + "}}\n"
			parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(doc)))
			require.NoError(t, err)
			result, err := FixWithOptions(WithParsed(*parsed), WithEnabledFixes(FixTypeEnumCSVExpanded))
			require.NoError(t, err)

			fixed, ok := result.Document.(*parser.OAS3Document)
			require.True(t, ok)
			assert.Equal(t, tt.want, fixed.Components.Schemas["S"].Enum)
			if tt.skipped != "" {
				require.Len(t, result.Fixes, 1)
				assert.Equal(t, fmt.Sprintf("expanded CSV enum string to %d values%s", len(tt.want), tt.skipped), result.Fixes[0].Description)
			}
			_, err = result.ToParseResult().MarshalOrderedJSON()
			assert.NoError(t, err, "the fixed document has to have a JSON form")
		})
	}
}

// TestParseNumericValue covers what a part is read as under each type, and the
// ends of the ranges.
func TestParseNumericValue(t *testing.T) {
	tests := []struct {
		text            string
		integer, number any // nil where the text is no value of the type
	}{
		{"1000000", int64(1_000_000), int64(1_000_000)},
		{"010", int64(10), int64(10)},
		{"1.0", int64(1), 1.0},
		{"1e3", int64(1000), 1000.0},
		{"-2.0", int64(-2), -2.0},
		{"2.5", nil, 2.5},
		{"9223372036854775807", int64(math.MaxInt64), int64(math.MaxInt64)},
		{"-9223372036854775808", int64(math.MinInt64), int64(math.MinInt64)},
		{"9223372036854775808", uint64(1 << 63), uint64(1 << 63)},
		{"18446744073709551615", uint64(math.MaxUint64), uint64(math.MaxUint64)},
		{"18446744073709551616", nil, 18446744073709551616.0},
		{"9007199254740991.0", int64(maxExactInteger - 1), 9007199254740991.0},
		{"9007199254740992.0", nil, 9007199254740992.0},
		{"-9007199254740992.0", nil, -9007199254740992.0},
		// Fractions whose nearest float64 is a whole number.
		{"1.9999999999999999", nil, 2.0},
		{"-4503599627370496.5", nil, -4503599627370496.0},
		{"19999999999999999e-16", nil, 2.0},
		{"10e-1", int64(1), 1.0},
		{"-0.0", int64(0), math.Copysign(0, -1)},
		{"01.0", nil, 1.0},
		{"0x1p4", nil, 16.0},
		{"NaN", nil, nil},
		{"Inf", nil, nil},
		{"-Infinity", nil, nil},
		{"1e400", nil, nil},
		{"two", nil, nil},
		// Each is 1, and strconv.ParseFloat reads the first two as 0.
		{"0." + strings.Repeat("0", 99999) + "1e100000", nil, nil},
		{"1" + strings.Repeat("0", 99999) + "e-99999", nil, nil},
		{"1." + strings.Repeat("0", maxNumberText-1), nil, nil},
		{"1." + strings.Repeat("0", maxNumberText-2), int64(1), 1.0},
	}
	for _, tt := range tests {
		t.Run(tt.text[:min(len(tt.text), 20)], func(t *testing.T) {
			for schemaType, want := range map[string]any{"integer": tt.integer, "number": tt.number, "string": nil} {
				got, ok := parseNumericValue(tt.text, schemaType)
				assert.Equal(t, want != nil, ok, schemaType)
				if ok {
					assert.Equal(t, want, got, schemaType)
				}
			}
		})
	}
}
