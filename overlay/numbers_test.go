package overlay

import (
	"encoding/json"
	"math"
	"math/big"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"

	"github.com/erraggy/oastools/parser"
)

// describeInfo is an overlay that changes no number.
func describeInfo() *Overlay {
	return &Overlay{
		Version: "1.0.0",
		Info:    Info{Title: "describe", Version: "1"},
		Actions: []Action{{Target: "$.info", Update: map[string]any{"description": "d"}}},
	}
}

func parseText(t *testing.T, document string) *parser.ParseResult {
	t.Helper()
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(document)))
	require.NoError(t, err)
	require.Empty(t, parsed.Errors)
	return parsed
}

// writtenReading returns the scalars of the Reading schema of a document
// written as YAML, or as JSON when asJSON is set, each as the text written, with
// quotes around one written as a string.
func writtenReading(t *testing.T, document any, asJSON bool) map[string]string {
	t.Helper()
	var data []byte
	var err error
	if asJSON {
		data, err = json.Marshal(document)
	} else {
		data, err = yaml.Marshal(document)
	}
	require.NoError(t, err)
	var written struct {
		Components struct {
			Schemas map[string]map[string]yaml.Node `yaml:"schemas"`
		} `yaml:"components"`
	}
	require.NoError(t, yaml.Unmarshal(data, &written))
	texts := make(map[string]string)
	for key, node := range written.Components.Schemas["Reading"] {
		value := node
		for value.Kind == yaml.SequenceNode {
			value = *value.Content[0]
		}
		texts[key] = value.Value
		if value.ShortTag() == "!!str" {
			texts[key] = strconv.Quote(value.Value)
		}
	}
	return texts
}

// A number no action touches is written as the document is written with no
// overlay. The exception is a whole number the document holds as a float64: it is
// the same number, and in YAML an integer below 2^64 is spelled without an exponent.
// want is what both are, and is empty where the parse does not keep every digit.
func TestOverlayWritesAnUntouchedNumberAsTheDocumentDoes(t *testing.T) {
	tests := []struct {
		name     string
		document string
		key      string
		want     string
		// inFull is set where only the overlay spells the number with no exponent.
		inFull bool
	}{
		{
			name: "an integer field, YAML source",
			document: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Reading: {maxLength: 12345678}
`,
			key: "maxLength", want: "12345678",
		},
		{
			name: "an integer field, JSON source",
			document: `{
  "openapi": "3.0.3",
  "info": {"title": "t", "version": "1"},
  "paths": {},
  "components": {"schemas": {"Reading": {"maxLength": 12345678}}}
}`,
			key: "maxLength", want: "12345678",
		},
		{
			name: "an integer field above 2^53, YAML source",
			document: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Reading: {maxLength: 9007199254740993}
`,
			key: "maxLength", want: "9007199254740993",
		},
		{
			name: "an integer field above 2^53, JSON source",
			document: `{
  "openapi": "3.0.3",
  "info": {"title": "t", "version": "1"},
  "paths": {},
  "components": {"schemas": {"Reading": {"maxLength": 9007199254740993}}}
}`,
			key: "maxLength", want: "9007199254740993",
		},
		{
			name: "an example above 2^53",
			document: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Reading: {example: 9007199254740993}
`,
			key: "example", want: "9007199254740993",
		},
		{
			name: "an enum member",
			document: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Reading: {enum: [9007199254740993]}
`,
			key: "enum", want: "9007199254740993",
		},
		{
			name: "a nested list in an extension",
			document: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Reading: {x-limits: [[9007199254740993]]}
`,
			key: "x-limits", want: "9007199254740993",
		},
		{
			name: "the least int64 as a default",
			document: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Reading: {default: -9223372036854775808}
`,
			key: "default", want: "-9223372036854775808",
		},
		{
			name: "the greatest uint64",
			document: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Reading: {x-limit: 18446744073709551615}
`,
			key: "x-limit", want: "18446744073709551615",
		},
		{
			name: "an integer beyond uint64",
			document: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Reading: {x-limit: 18446744073709551616}
`,
			key: "x-limit",
		},
		{
			name: "an integer below int64",
			document: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Reading: {x-limit: -9223372036854775809}
`,
			key: "x-limit",
		},
		{
			name: "a whole number written with a fraction",
			document: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Reading: {example: 1.0}
`,
			key: "example", want: "1",
		},
		{
			name: "a thousand written with an exponent",
			document: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Reading: {example: 1e3}
`,
			key: "example", want: "1000",
		},
		{
			name: "an exponent above uint64",
			document: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Reading: {example: 1e21}
`,
			key: "example", want: "1e+21",
		},
		{
			name: "a fraction",
			document: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Reading: {multipleOf: 0.1}
`,
			key: "multipleOf", want: "0.1",
		},
		{
			name: "a small fraction",
			document: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Reading: {example: 0.0000001}
`,
			key: "example",
		},
		{
			name: "a fraction with more digits than a float64 holds",
			document: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Reading: {example: 0.1234567890123456789012}
`,
			key: "example",
		},
		{
			name: "negative zero",
			document: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Reading: {example: -0.0}
`,
			key: "example", want: "-0",
		},
		{
			name: "a whole float64 field of a million",
			document: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Reading: {maximum: 1000000}
`,
			key: "maximum", want: "1000000", inFull: true,
		},
		{
			name: "an example above 2^53, JSON source",
			document: `{
  "openapi": "3.0.3",
  "info": {"title": "t", "version": "1"},
  "paths": {},
  "components": {"schemas": {"Reading": {"example": 1234567890123456789}}}
}`,
			key: "example", inFull: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parsed := parseText(t, tt.document)
			applied, err := NewApplier().ApplyParsed(parsed, describeInfo())
			require.NoError(t, err)
			reparsed, err := ReparseDocument(parsed, applied.Document)
			require.NoError(t, err)

			for _, asJSON := range []bool{false, true} {
				plain := writtenReading(t, parsed.Document, asJSON)[tt.key]
				overlaid := writtenReading(t, applied.Document, asJSON)[tt.key]
				again := writtenReading(t, reparsed.Document, asJSON)[tt.key]
				t.Logf("asJSON=%t: plain %s, overlaid %s, reparsed %s", asJSON, plain, overlaid, again)
				if tt.want != "" {
					assert.Equal(t, tt.want, overlaid, "asJSON=%t", asJSON)
				}
				if tt.inFull {
					assert.NotContains(t, overlaid, "e", "asJSON=%t", asJSON)
				} else {
					assert.Equal(t, plain, overlaid, "asJSON=%t", asJSON)
				}
				for _, text := range []string{overlaid, again} {
					assert.Zero(t, exactNumber(t, plain).Cmp(exactNumber(t, text)), "asJSON=%t: %s is not the number %s", asJSON, text, plain)
				}
			}
		})
	}
}

func exactNumber(t *testing.T, text string) *big.Rat {
	t.Helper()
	number, ok := new(big.Rat).SetString(text)
	require.True(t, ok, "%q is not a number", text)
	return number
}

// A number in an update is written with the digits the overlay file has, from a
// YAML and a JSON overlay.
func TestOverlayWritesTheNumbersOfAnUpdateAsWritten(t *testing.T) {
	const document = `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Reading: {type: integer, maxLength: 1, x-count: 1, enum: []}
`
	overlays := []struct{ name, text string }{
		{"YAML", `
overlay: 1.0.0
info: {title: o, version: "1"}
actions:
  - target: $.components.schemas.Reading
    update: {maxLength: 12345678, example: 9007199254740993, x-limit: 18446744073709551615, x-step: 0.5}
  - target: $.components.schemas.Reading.x-count
    update: -9007199254740993
  - target: $.components.schemas.Reading.enum
    update: 9007199254740993
`},
		{"JSON", `{
  "overlay": "1.0.0",
  "info": {"title": "o", "version": "1"},
  "actions": [
    {
      "target": "$.components.schemas.Reading",
      "update": {"maxLength": 12345678, "example": 9007199254740993, "x-limit": 18446744073709551615, "x-step": 0.5}
    },
    {"target": "$.components.schemas.Reading.x-count", "update": -9007199254740993},
    {"target": "$.components.schemas.Reading.enum", "update": 9007199254740993}
  ]
}`},
	}
	for _, tt := range overlays {
		t.Run(tt.name, func(t *testing.T) {
			o, err := ParseOverlay([]byte(tt.text))
			require.NoError(t, err)
			parsed := parseText(t, document)
			applied, err := NewApplier().ApplyParsed(parsed, o)
			require.NoError(t, err)
			reparsed, err := ReparseDocument(parsed, applied.Document)
			require.NoError(t, err)

			want := map[string]string{
				"type":      `"integer"`,
				"maxLength": "12345678",
				"example":   "9007199254740993",
				"x-limit":   "18446744073709551615",
				"x-step":    "0.5",
				"x-count":   "-9007199254740993",
				"enum":      "9007199254740993",
			}
			for _, asJSON := range []bool{false, true} {
				assert.Equal(t, want, writtenReading(t, applied.Document, asJSON), "asJSON=%t", asJSON)
				assert.Equal(t, want, writtenReading(t, reparsed.Document, asJSON), "reparsed, asJSON=%t", asJSON)
			}
		})
	}
}

// A filter compares an integer of the document by its value, whatever Go type
// holds it.
func TestOverlayFiltersCompareDocumentNumbers(t *testing.T) {
	const document = `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Small: {maxLength: 5, x-ratio: 2.0, x-step: 0.5}
    Large: {maxLength: 12345678, x-ratio: 3, x-step: 1.5}
    Huge: {maxLength: 9007199254740993, x-ratio: -4, x-limit: 18446744073709551615}
`
	tests := []struct {
		target string
		want   []string
	}{
		{"$..[?(@.maxLength > 5)]", []string{"Huge", "Large"}},
		{"$..[?(@.maxLength >= 5)]", []string{"Huge", "Large", "Small"}},
		{"$..[?(@.maxLength < 12345678)]", []string{"Small"}},
		{"$..[?(@.maxLength == 5)]", []string{"Small"}},
		{"$..[?(@.maxLength == 5.0)]", []string{"Small"}},
		{"$..[?(@.maxLength == 12345678)]", []string{"Large"}},
		{"$..[?(@.maxLength == 9007199254740993)]", []string{"Huge"}},
		{"$.components.schemas[?(@.maxLength != 5)]", []string{"Huge", "Large"}},
		{"$..[?(@.x-ratio == 2)]", []string{"Small"}},
		{"$..[?(@.x-ratio == 3.0)]", []string{"Large"}},
		{"$..[?(@.x-ratio < 0)]", []string{"Huge"}},
		{"$..[?(@.x-step == 0.5)]", []string{"Small"}},
		{"$..[?(@.x-limit > 9223372036854775807)]", []string{"Huge"}},
	}
	for _, tt := range tests {
		t.Run(tt.target, func(t *testing.T) {
			o := describeInfo()
			o.Actions = []Action{{Target: tt.target, Update: map[string]any{"x-hit": true}}}
			applied, err := NewApplier().ApplyParsed(parseText(t, document), o)
			require.NoError(t, err)
			schemas := requireMember(t, requireMember(t, applied.Document, "components"), "schemas")
			var hit []string
			for _, name := range []string{"Huge", "Large", "Small"} {
				if schema, ok := requireMember(t, schemas, name).(map[string]any); ok && schema["x-hit"] == true {
					hit = append(hit, name)
				}
			}
			assert.Equal(t, tt.want, hit)
		})
	}
}

// Each number has the Go type a parse of the digits gives it.
func TestOverlayDocumentHoldsParserNumberTypes(t *testing.T) {
	parsed := parseText(t, `
openapi: 3.0.3
info:
  title: t
  version: "1"
  x-values: [1, -9007199254740993, 9223372036854775807, 9223372036854775808, 0.5, 1e30]
paths: {}
`)
	applied, err := NewApplier().ApplyParsed(parsed, describeInfo())
	require.NoError(t, err)
	assert.Equal(t,
		[]any{1, -9007199254740993, math.MaxInt64, uint64(9223372036854775808), 0.5, 1e30},
		requireMember(t, requireMember(t, applied.Document, "info"), "x-values"))
}

// A document holding numbers no float64 can hold is refused, and the refusal
// names the first one written on every run.
func TestOverlayRefusesANumberTooLargeForAFloat(t *testing.T) {
	number := func(digits string) map[string]any { return map[string]any{"limit": json.Number(digits)} }
	tests := []struct {
		name  string
		extra map[string]any
		want  string
	}{
		{"in an object", map[string]any{"x-b": number("2e400"), "x-a": number("1e400"), "x-c": number("3e400")}, "1e400"},
		{"in a list", map[string]any{"x-b": []any{json.Number("2e400")}, "x-a": []any{1, []any{json.Number("1e400")}}}, "1e400"},
		{"in a list alone", map[string]any{"x-a": []any{1, []any{json.Number("1e400")}}}, "1e400"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			spec := &parser.ParseResult{
				Document: &parser.OAS3Document{
					OpenAPI: "3.0.3",
					Info:    &parser.Info{Title: "t", Version: "1", Extra: tt.extra},
					Paths:   parser.Paths{},
				},
				SourceFormat: parser.SourceFormatJSON,
			}
			messages := make(map[string]struct{})
			for range 50 {
				_, err := NewApplier().ApplyParsed(spec, describeInfo())
				require.Error(t, err)
				messages[err.Error()] = struct{}{}
			}
			assert.Equal(t, map[string]struct{}{
				"overlay: cannot apply: the document cannot be written as JSON, the form the actions are applied to: " +
					"its JSON form cannot be read back: json: cannot unmarshal number " + tt.want + " into Go value of type float64": {},
			}, messages)
		})
	}
}

// The same document and overlay give the same bytes on every run.
func TestOverlayNumbersAreWrittenTheSameEveryRun(t *testing.T) {
	parsed := parseText(t, `
openapi: 3.0.3
info: {title: t, version: "1", x-a: 9007199254740993, x-b: 1e21, x-c: 18446744073709551615, x-d: 0.5}
paths: {}
components:
  schemas:
    A: {type: integer, maxLength: 12345678, enum: [1, 9007199254740993, 2.5]}
    B: {type: integer, minimum: 1000000, default: -9007199254740993}
`)
	outputs := make(map[string]struct{})
	for range 50 {
		applied, err := NewApplier().ApplyParsed(parsed, describeInfo())
		require.NoError(t, err)
		asYAML, err := yaml.Marshal(applied.Document)
		require.NoError(t, err)
		asJSON, err := json.Marshal(applied.Document)
		require.NoError(t, err)
		outputs[string(asYAML)+string(asJSON)] = struct{}{}
	}
	assert.Len(t, outputs, 1)
}
