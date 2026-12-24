package overlay

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// A filter naming an integer compares one the parser holds exactly, and one it
// holds as a float64, as every integer of an extension in a JSON document is, with
// the float64 nearest to the integer named. A filter naming a number with a
// fraction compares every number as a float64. An entry the filter leaves is
// written with the digits the parser holds.
func TestFilterSelectsAndKeepsLargeIntegers(t *testing.T) {
	const fromYAML = `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
x-tenants:
  - {id: 9007199254740991}
  - {id: 9007199254740992}
  - {id: 9007199254740993}
  - {id: 1234567890123456789}
  - {id: -1234567890123456789}
  - {id: 18446744073709551615}
  - {id: -9007199254740992}
`
	const fromJSON = `{
  "openapi": "3.0.3",
  "info": {"title": "t", "version": "1"},
  "paths": {},
  "x-tenants": [
    {"id": 9007199254740991},
    {"id": 9007199254740992},
    {"id": 9007199254740993},
    {"id": 1234567890123456789},
    {"id": -1234567890123456789},
    {"id": 18446744073709551615},
    {"id": -9007199254740992}
  ]
}`
	yamlDigits := []string{"9007199254740991", "9007199254740992", "9007199254740993",
		"1234567890123456789", "-1234567890123456789", "18446744073709551615", "-9007199254740992"}
	// JSON writes these for the float64 values the parser reads from fromJSON.
	jsonDigits := []string{"9007199254740991", "9007199254740992", "9007199254740992",
		"1234567890123456800", "-1234567890123456800", "18446744073709552000", "-9007199254740992"}

	for _, tt := range []struct {
		filter   string
		fromYAML []int // the positions kept
		fromJSON []int
	}{
		{"@.id == 1234567890123456789", []int{0, 1, 2, 4, 5, 6}, []int{0, 1, 2, 4, 5, 6}},
		{"@.id != 1234567890123456789", []int{3}, []int{3}},
		{"@.id == -1234567890123456789", []int{0, 1, 2, 3, 5, 6}, []int{0, 1, 2, 3, 5, 6}},
		{"@.id > 1234567890123456789", []int{0, 1, 2, 3, 4, 6}, []int{0, 1, 2, 3, 4, 6}},
		{"@.id >= 1234567890123456789", []int{0, 1, 2, 4, 6}, []int{0, 1, 2, 4, 6}},
		{"@.id < 9007199254740993", []int{2, 3, 5}, []int{1, 2, 3, 5}},
		{"@.id <= 9007199254740993", []int{3, 5}, []int{3, 5}},
		{"@.id == 9007199254740993", []int{0, 1, 3, 4, 5, 6}, []int{0, 3, 4, 5, 6}},
		{"@.id == 9007199254740991", []int{1, 2, 3, 4, 5, 6}, []int{1, 2, 3, 4, 5, 6}},
		{"@.id > -9007199254740993", []int{4}, []int{4, 6}},
		{"@.id == 9007199254740993.0", []int{0, 3, 4, 5, 6}, []int{0, 3, 4, 5, 6}},
		{"@.id == 18446744073709551615.0", []int{0, 1, 2, 3, 4, 6}, []int{0, 1, 2, 3, 4, 6}},
	} {
		for _, source := range []struct {
			format, document string
			digits           []string
			kept             []int
		}{
			{"YAML", fromYAML, yamlDigits, tt.fromYAML},
			{"JSON", fromJSON, jsonDigits, tt.fromJSON},
		} {
			t.Run(tt.filter+", "+source.format, func(t *testing.T) {
				o := describeInfo()
				o.Actions = []Action{{Target: "$.x-tenants[?(" + tt.filter + ")]", Remove: true}}
				parsed := parseText(t, source.document)
				applied, err := NewApplier().ApplyParsed(parsed, o)
				require.NoError(t, err)

				data, err := json.Marshal(requireMember(t, applied.Document, "x-tenants"))
				require.NoError(t, err)
				var written []struct{ ID json.Number }
				require.NoError(t, json.Unmarshal(data, &written))
				want := make([]string, len(source.kept))
				for i, position := range source.kept {
					want[i] = source.digits[position]
				}
				got := make([]string, len(written))
				for i, tenant := range written {
					got[i] = tenant.ID.String()
				}
				assert.Equal(t, want, got)

				preview, err := NewApplier().DryRun(parsed, o)
				require.NoError(t, err)
				require.Len(t, preview.Changes, 1)
				assert.Equal(t, len(source.digits)-len(source.kept), preview.Changes[0].MatchCount)
			})
		}
	}
}

// A typed document an update places holds plain Go numbers in the result, as the
// document itself does.
func TestTypedDocumentInUpdateHoldsPlainNumbers(t *testing.T) {
	const large = 1<<62 + 1
	inner := &parser.OAS3Document{
		OpenAPI: "3.0.3",
		Info:    &parser.Info{Title: "inner", Version: "1", Extra: map[string]any{"x-ids": []any{int64(large)}}},
		Paths:   parser.Paths{},
	}
	for name, spec := range map[string]*parser.ParseResult{
		"typed document": {Document: inner},
		"map document":   {Document: map[string]any{"info": map[string]any{}}},
	} {
		t.Run(name, func(t *testing.T) {
			o := describeInfo()
			o.Actions = []Action{{Target: "$.info", Update: map[string]any{"x-inner": inner}}}
			applied, err := NewApplier().ApplyParsed(spec, o)
			require.NoError(t, err)
			placed := requireMember(t, requireMember(t, applied.Document, "info"), "x-inner")
			ids := requireMember(t, requireMember(t, placed, "info"), "x-ids")
			data, err := json.Marshal(ids)
			require.NoError(t, err)
			assert.JSONEq(t, `[4611686018427387905]`, string(data))
			assert.Equal(t, []any{numberOfSize(large)}, ids)
		})
	}
}

// numberOfSize returns n as an int, or as an int64 where an int is too short.
func numberOfSize(n int64) any {
	if int64(int(n)) == n {
		return int(n)
	}
	return n
}
