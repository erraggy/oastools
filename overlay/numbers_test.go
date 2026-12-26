package overlay

import (
	"encoding/json"
	"errors"
	"math/big"
	"os"
	"os/exec"
	"runtime"
	"runtime/debug"
	"strconv"
	"testing"
	"time"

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
// overlay. The exception is a whole number between -2^53 and 2^53 that the
// document holds as a float64: it is the same number, written with no exponent.
func TestOverlayWritesAnUntouchedNumberAsTheDocumentDoes(t *testing.T) {
	tests := []struct {
		name     string
		document string
		key      string
		// want is the text the overlay output holds. It is empty where the output
		// does not have the digits of the source with or without an overlay, and
		// the two outputs are compared with each other alone.
		want string
		// inFull is set where the document's own YAML has an exponent and the
		// overlay's has none.
		inFull bool
	}{
		{
			name: "an integer field",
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
			key: "example",
		},
		{
			name: "a float64 field above 2^53",
			document: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Reading: {maximum: 9223372036854775807}
`,
			key: "maximum",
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

// A filter compares a number of the document by its value, whatever Go type
// holds it.
func TestOverlayFiltersCompareDocumentNumbers(t *testing.T) {
	const document = `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Small: {maxLength: 5, x-ratio: 2.0}
    Large: {maxLength: 12345678, x-ratio: 2.5}
`
	tests := []struct {
		target string
		want   []string
	}{
		{"$..[?(@.maxLength > 5)]", []string{"Large"}},
		{"$..[?(@.maxLength == 5.0)]", []string{"Small"}},
		{"$..[?(@.x-ratio == 2)]", []string{"Small"}},
	}
	for _, tt := range tests {
		t.Run(tt.target, func(t *testing.T) {
			o := describeInfo()
			o.Actions = []Action{{Target: tt.target, Update: map[string]any{"x-hit": true}}}
			applied, err := NewApplier().ApplyParsed(parseText(t, document), o)
			require.NoError(t, err)
			schemas := requireMember(t, requireMember(t, applied.Document, "components"), "schemas")
			var hit []string
			for _, name := range []string{"Large", "Small"} {
				if schema, ok := requireMember(t, schemas, name).(map[string]any); ok && schema["x-hit"] == true {
					hit = append(hit, name)
				}
			}
			assert.Equal(t, tt.want, hit)
		})
	}
}

// An integer the parser holds as an integer keeps its Go type, which depends on
// the size of an int, and a number with a fraction or above 2^64 is a float64, as
// the parser holds it.
func TestOverlayDocumentHoldsParserNumberTypes(t *testing.T) {
	parsed := parseText(t, `
openapi: 3.0.3
info:
  title: t
  version: "1"
  x-values: [1, -9007199254740993, 9223372036854775807, 9223372036854775808, 0.5, 1e30]
paths: {}
`)
	document, ok := parsed.Document.(*parser.OAS3Document)
	require.True(t, ok)
	require.Len(t, document.Info.Extra["x-values"], 6)
	applied, err := NewApplier().ApplyParsed(parsed, describeInfo())
	require.NoError(t, err)
	assert.Equal(t, document.Info.Extra["x-values"],
		requireMember(t, requireMember(t, applied.Document, "info"), "x-values"))
}

// A float64 and an integer that JSON writes with the same digits are told apart,
// wherever in the document each one is.
func TestOverlayTellsAFloatFromAnIntegerOfTheSameDigits(t *testing.T) {
	const integer = 1234567890123456800
	const float = float64(1234567890123456800)
	parsed := parseText(t, `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters:
        - name: p
          in: query
          type: array
          maximum: 1234567890123456800
          default: 1234567890123456800
          items: {type: integer, maximum: 1234567890123456800, default: 1234567890123456800}
      responses:
        "200":
          description: ok
          headers:
            H: {type: integer, minimum: 1234567890123456800, default: 1234567890123456800}
          schema:
            type: integer
            multipleOf: 1234567890123456800
            enum: [1234567890123456800, 1234567890123456800.0]
            x-nested: [{a: [1234567890123456800, 1234567890123456800.0]}]
        x-r: 1234567890123456800.0
      x-op: 1234567890123456800
`)
	before := parsed.Document.(*parser.OAS2Document).DeepCopy()
	want := map[string]any{
		"parameters": []any{map[string]any{
			"name": "p", "in": "query", "type": "array", "maximum": float, "default": numberOfSize(integer),
			"items": map[string]any{"type": "integer", "maximum": float, "default": numberOfSize(integer)},
		}},
		"responses": map[string]any{
			"200": map[string]any{
				"description": "ok",
				"headers": map[string]any{
					"H": map[string]any{"type": "integer", "minimum": float, "default": numberOfSize(integer)},
				},
				"schema": map[string]any{
					"type": "integer", "multipleOf": float,
					"enum":     []any{numberOfSize(integer), float},
					"x-nested": []any{map[string]any{"a": []any{numberOfSize(integer), float}}},
				},
			},
			"x-r": float,
		},
		"x-op": numberOfSize(integer),
	}
	for range 50 {
		applied, err := NewApplier().ApplyParsed(parsed, describeInfo())
		require.NoError(t, err)
		paths := requireMember(t, applied.Document, "paths")
		require.Equal(t, want, requireMember(t, requireMember(t, paths, "/a"), "get"))
	}
	assert.Equal(t, before, parsed.Document, "the document given is changed")
}

// A document built in Go may hold types no parse gives.
func TestOverlayReadsLargeFloatsOfADocumentBuiltInGo(t *testing.T) {
	const float = float64(1234567890123456800)
	floats := []float64{float}
	spec := &parser.ParseResult{Document: &parser.OAS3Document{
		OpenAPI: "3.0.3",
		Info: &parser.Info{Title: "t", Version: "1", Extra: map[string]any{
			"x-floats":  floats,
			"x-array":   [1]float64{float},
			"x-pointer": &floats[0],
			"x-null":    map[string]any{"a": nil, "b": []any(nil), "c": (*float64)(nil)},
		}},
		Paths: parser.Paths{},
	}}
	applied, err := NewApplier().ApplyParsed(spec, describeInfo())
	require.NoError(t, err)
	info := requireMember(t, applied.Document, "info")
	assert.Equal(t, []any{float}, requireMember(t, info, "x-floats"))
	assert.Equal(t, []any{float}, requireMember(t, info, "x-array"))
	assert.Equal(t, float, requireMember(t, info, "x-pointer"))
	assert.Equal(t, map[string]any{"a": nil, "b": nil, "c": nil}, requireMember(t, info, "x-null"))
	assert.Equal(t, []float64{float}, floats)
}

// price and amount are types a caller may put into a document.
type (
	price struct {
		Limit float64 `json:"limit"`
	}
	amount float64
)

// A number held by a type declared outside the parser package stays a float64
// where JSON writes the same digits for a float64, so the filter of a second
// overlay finds it.
func TestOverlayKeepsALargeFloatOfACallerTypeAFloat(t *testing.T) {
	const float = float64(1234567890123456789)
	type embedded struct{ Limit float64 }
	tests := []struct {
		name   string
		value  any
		filter string
		want   any
	}{
		{"a struct", price{float}, "$.info[?(@.limit == 1234567890123456789)]", map[string]any{"limit": float}},
		{"a pointer to a struct", &price{float}, "$.info[?(@.limit == 1234567890123456789)]", map[string]any{"limit": float}},
		{"a float", map[string]any{"limit": amount(float)}, "$.info[?(@.limit == 1234567890123456789)]", map[string]any{"limit": float}},
		{
			"an anonymous struct with an unexported field",
			struct {
				Limit float64
				inner int
			}{float, 1},
			"$.info[?(@.Limit == 1234567890123456789)]", map[string]any{"Limit": float},
		},
		{
			"an anonymous struct embedding an unexported one",
			struct{ embedded }{embedded{float}},
			"$.info[?(@.Limit == 1234567890123456789)]", map[string]any{"Limit": float},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			applied, err := NewApplier().ApplyParsed(&parser.ParseResult{Document: &parser.OAS3Document{
				OpenAPI: "3.0.3",
				Info:    &parser.Info{Title: "t", Version: "1", Extra: map[string]any{"x-value": tt.value}},
				Paths:   parser.Paths{},
			}}, describeInfo())
			require.NoError(t, err)
			assert.Equal(t, tt.want, requireMember(t, requireMember(t, applied.Document, "info"), "x-value"))

			second := describeInfo()
			second.Actions = []Action{{Target: tt.filter, Remove: true}}
			filtered, err := NewApplier().ApplyParsed(applied.ToParseResult(), second)
			require.NoError(t, err)
			assert.NotContains(t, requireMember(t, filtered.Document, "info"), "x-value")
		})
	}
}

// An integer held by a type declared outside the parser package keeps every digit
// where JSON writes other digits for the float64 nearest to it.
func TestOverlayKeepsTheDigitsOfAnIntegerOfACallerType(t *testing.T) {
	const integer = 9007199254740993
	type (
		tenant struct {
			ID int64 `json:"id"`
		}
		count  int64
		serial uint64
	)
	tests := []struct {
		name        string
		value, want any
	}{
		{"a struct", tenant{integer}, map[string]any{"id": numberOfSize(integer)}},
		{"a pointer to a struct", &tenant{-integer}, map[string]any{"id": numberOfSize(-integer)}},
		{"an integer", count(integer), numberOfSize(integer)},
		{"an unsigned integer", serial(18446744073709551615), uint64(18446744073709551615)},
		{"a json.Number", json.Number("9007199254740993"), numberOfSize(integer)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			applied, err := NewApplier().ApplyParsed(&parser.ParseResult{Document: &parser.OAS3Document{
				OpenAPI: "3.0.3",
				Info:    &parser.Info{Title: "t", Version: "1", Extra: map[string]any{"x-value": tt.value}},
				Paths:   parser.Paths{},
			}}, describeInfo())
			require.NoError(t, err)
			assert.Equal(t, tt.want, requireMember(t, requireMember(t, applied.Document, "info"), "x-value"))
		})
	}
}

// Every Go integer type of a document built in Go is read as the integer it is.
func TestOverlayReadsLargeIntegersOfADocumentBuiltInGo(t *testing.T) {
	const integer = 1234567890123456800
	integers := []int64{integer, -integer, 1 << 53, -1 << 53}
	unsigned := uint64(12345678901234567000)
	array := [1]int64{integer}
	applied, err := NewApplier().ApplyParsed(&parser.ParseResult{Document: &parser.OAS3Document{
		OpenAPI: "3.0.3",
		Info: &parser.Info{Title: "t", Version: "1", Extra: map[string]any{
			"x-shared": []any{integers[:1], integers, &integers[0], &unsigned, &unsigned, &array, &array[0]},
		}},
		Paths: parser.Paths{},
	}}, describeInfo())
	require.NoError(t, err)
	info := requireMember(t, applied.Document, "info")
	want := []any{numberOfSize(integer), numberOfSize(-integer), numberOfSize(1 << 53), numberOfSize(-1 << 53)}
	assert.Equal(t, []any{want[:1], want, want[0], unsigned, unsigned, want[:1], want[0]}, requireMember(t, info, "x-shared"))
	assert.Equal(t, []int64{integer, -integer, 1 << 53, -1 << 53}, integers, "the document given is changed")
	assert.Equal(t, uint64(12345678901234567000), unsigned, "the document given is changed")
}

// shrinking writes a shorter list each time it is written.
type shrinking struct{ writes int }

func (s *shrinking) MarshalJSON() ([]byte, error) {
	s.writes++
	if s.writes > 1 {
		return []byte("[]"), nil
	}
	return []byte("[1234567890123456800]"), nil
}

// A type that writes something else the second time does not end the call.
func TestOverlayOnAValueWrittenDifferentlyTheSecondTime(t *testing.T) {
	value := &shrinking{}
	applied, err := NewApplier().ApplyParsed(&parser.ParseResult{Document: &parser.OAS3Document{
		OpenAPI: "3.0.3",
		Info:    &parser.Info{Title: "t", Version: "1", Extra: map[string]any{"x-value": value}},
		Paths:   parser.Paths{},
	}}, describeInfo())
	require.NoError(t, err)
	assert.Equal(t, 2, value.writes)
	assert.Equal(t, []any{float64(1234567890123456800)},
		requireMember(t, requireMember(t, applied.Document, "info"), "x-value"))
}

// failing writes its number once and fails every time after.
type failing struct{ writes int }

func (f *failing) MarshalJSON() ([]byte, error) {
	f.writes++
	if f.writes > 1 {
		return nil, errors.New("written once already")
	}
	return []byte("1234567890123456800"), nil
}

// A document that cannot be written the second time keeps what the first write
// held, with the number left over a float64.
func TestOverlayOnAValueThatFailsTheSecondTime(t *testing.T) {
	document := func(value any) *parser.OAS3Document {
		return &parser.OAS3Document{
			OpenAPI: "3.0.3",
			Info:    &parser.Info{Title: "t", Version: "1", Extra: map[string]any{"x-value": value}},
			Paths:   parser.Paths{},
		}
	}

	t.Run("the document", func(t *testing.T) {
		value := &failing{}
		applied, err := NewApplier().ApplyParsed(&parser.ParseResult{Document: document(value)}, describeInfo())
		require.NoError(t, err)
		assert.Equal(t, 2, value.writes)
		assert.Equal(t, float64(1234567890123456800),
			requireMember(t, requireMember(t, applied.Document, "info"), "x-value"))
	})

	t.Run("a document in an update value", func(t *testing.T) {
		value := &failing{}
		applied, err := NewApplier().ApplyParsed(&parser.ParseResult{Document: document("unchanged")}, &Overlay{
			Version: "1.0.0",
			Info:    Info{Title: "o", Version: "1"},
			Actions: []Action{{Target: "$.info", Update: map[string]any{"x-nested": document(value)}}},
		})
		require.NoError(t, err)
		assert.Equal(t, 2, value.writes)
		nested := requireMember(t, requireMember(t, applied.Document, "info"), "x-nested")
		assert.Equal(t, "3.0.3", requireMember(t, nested, "openapi"))
		assert.Equal(t, float64(1234567890123456800), requireMember(t, requireMember(t, nested, "info"), "x-value"))
	})
}

// limited writes its number a set number of times and fails every time after.
type limited struct{ writes, limit int }

func (l *limited) MarshalJSON() ([]byte, error) {
	l.writes++
	if l.writes > l.limit {
		return nil, errors.New("written too often")
	}
	return []byte("1234567890123456800"), nil
}

// A typed document in an update value is turned into its JSON form once for the
// action, however many nodes the action matches, so every match is given the
// same value. A document holding a large number is written twice for that.
func TestTypedDocumentInUpdateIsWrittenOnceForEveryMatch(t *testing.T) {
	nested := func(value any) *parser.OAS3Document {
		return &parser.OAS3Document{
			OpenAPI: "3.0.3",
			Info:    &parser.Info{Title: "n", Version: "1", Extra: map[string]any{"x-value": value}},
			Paths:   parser.Paths{},
		}
	}
	document := func(slots []any) *parser.ParseResult {
		return &parser.ParseResult{Document: &parser.OAS3Document{
			OpenAPI: "3.0.3",
			Info:    &parser.Info{Title: "t", Version: "1", Extra: map[string]any{"x-slots": slots}},
			Paths:   parser.Paths{},
		}}
	}
	apply := func(t *testing.T, slots []any, update any) []any {
		t.Helper()
		applied, err := NewApplier().ApplyParsed(document(slots), &Overlay{
			Version: "1.0.0",
			Info:    Info{Title: "o", Version: "1"},
			Actions: []Action{{Target: "$.info.x-slots[*]", Update: update}},
		})
		require.NoError(t, err)
		got, isList := requireMember(t, requireMember(t, applied.Document, "info"), "x-slots").([]any)
		require.True(t, isList)
		require.Len(t, got, 3)
		return got
	}
	wantNested := map[string]any{
		"openapi": "3.0.3",
		"info":    map[string]any{"title": "n", "version": "1", "x-value": float64(1234567890123456800)},
		"paths":   map[string]any{},
	}

	t.Run("merged into each object", func(t *testing.T) {
		value := &limited{limit: 3}
		got := apply(t, []any{map[string]any{}, map[string]any{}, map[string]any{}},
			map[string]any{"x-nested": nested(value)})
		for i, slot := range got {
			assert.Equal(t, map[string]any{"x-nested": wantNested}, slot, "match %d", i)
		}
		assert.Equal(t, 2, value.writes)
	})

	t.Run("replacing each scalar", func(t *testing.T) {
		value := &limited{limit: 3}
		got := apply(t, []any{"a", "b", "c"}, nested(value))
		for i, slot := range got {
			assert.Equal(t, wantNested, slot, "match %d", i)
		}
		assert.Equal(t, 2, value.writes)
	})

	t.Run("in a list replacing each scalar", func(t *testing.T) {
		value := &limited{limit: 3}
		got := apply(t, []any{"a", "b", "c"}, []any{nested(value)})
		for i, slot := range got {
			assert.Equal(t, []any{wantNested}, slot, "match %d", i)
		}
		assert.Equal(t, 2, value.writes)
	})

	t.Run("each match holds a copy of its own", func(t *testing.T) {
		got := apply(t, []any{"a", "b", "c"}, nested(float64(1.5)))
		first, isMap := got[0].(map[string]any)
		require.True(t, isMap)
		first["openapi"] = "changed"
		assert.Equal(t, "3.0.3", requireMember(t, got[1], "openapi"))
	})
}

// A typed document in an update value replaces an object it is put on, as any
// value that is not a map does, and the dry run names the same operation.
func TestTypedDocumentInUpdateReplacesItsTarget(t *testing.T) {
	nested := &parser.OAS3Document{
		OpenAPI: "3.0.3",
		Info:    &parser.Info{Title: "n", Version: "1"},
		Paths:   parser.Paths{},
	}
	wantNested := map[string]any{
		"openapi": "3.0.3",
		"info":    map[string]any{"title": "n", "version": "1"},
		"paths":   map[string]any{},
	}
	unwritable := &parser.OAS3Document{
		OpenAPI: "3.0.3",
		Info:    &parser.Info{Title: "n", Version: "1", Extra: map[string]any{"x-value": &limited{}}},
		Paths:   parser.Paths{},
	}
	tests := []struct {
		name          string
		slot          func() map[string]any
		update, want  any
		wantOperation string
	}{
		{
			name:          "the document on an object",
			slot:          func() map[string]any { return map[string]any{"keep": "kept"} },
			update:        nested,
			want:          wantNested,
			wantOperation: "replace",
		},
		{
			name:          "the document under a key that holds an object",
			slot:          func() map[string]any { return map[string]any{"k": map[string]any{"keep": "kept"}} },
			update:        map[string]any{"k": nested},
			want:          map[string]any{"k": wantNested},
			wantOperation: "update",
		},
		{
			name:          "a document with no JSON form on an object",
			slot:          func() map[string]any { return map[string]any{"keep": "kept"} },
			update:        unwritable,
			want:          map[string]any{},
			wantOperation: "replace",
		},
		{
			name:          "a nil document on an object",
			slot:          func() map[string]any { return map[string]any{"keep": "kept"} },
			update:        (*parser.OAS3Document)(nil),
			want:          map[string]any(nil),
			wantOperation: "replace",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			document := func() *parser.ParseResult {
				return &parser.ParseResult{Document: &parser.OAS3Document{
					OpenAPI: "3.0.3",
					Info:    &parser.Info{Title: "t", Version: "1", Extra: map[string]any{"x-slot": tt.slot()}},
					Paths:   parser.Paths{},
				}}
			}
			overlay := &Overlay{
				Version: "1.0.0",
				Info:    Info{Title: "o", Version: "1"},
				Actions: []Action{{Target: "$.info.x-slot", Update: tt.update}},
			}
			applied, err := NewApplier().ApplyParsed(document(), overlay)
			require.NoError(t, err)
			assert.Equal(t, tt.want, requireMember(t, requireMember(t, applied.Document, "info"), "x-slot"))
			require.Len(t, applied.Changes, 1)
			assert.Equal(t, tt.wantOperation, applied.Changes[0].Operation)

			preview, err := NewApplier().DryRun(document(), overlay)
			require.NoError(t, err)
			require.Len(t, preview.Changes, 1)
			assert.Equal(t, tt.wantOperation, preview.Changes[0].Operation)
		})
	}
}

// written writes its own JSON from a field it does not export.
type written struct{ number float64 }

func (w written) MarshalJSON() ([]byte, error) { return json.Marshal(w.number) }

// A struct of no package is copied with the fields it does not export, which the
// JSON it writes for itself may be read from.
func TestOverlayKeepsTheUnexportedFieldsOfAStructOfNoPackage(t *testing.T) {
	const number = 1234567890123456800
	value := struct{ *written }{&written{number}}
	applied, err := NewApplier().ApplyParsed(&parser.ParseResult{Document: &parser.OAS3Document{
		OpenAPI: "3.0.3",
		Info:    &parser.Info{Title: "t", Version: "1", Extra: map[string]any{"x-value": value}},
		Paths:   parser.Paths{},
	}}, describeInfo())
	require.NoError(t, err)
	assert.Equal(t, float64(number), requireMember(t, requireMember(t, applied.Document, "info"), "x-value"))
	assert.Equal(t, float64(number), value.number, "the document given is changed")
}

// linked reaches itself by a field JSON leaves out.
type linked struct {
	Limit float64 `json:"limit"`
	Self  *linked `json:"-"`
}

const unwrittenCycleEnv = "OASTOOLS_TEST_UNWRITTEN_CYCLE"

// A value that reaches itself where JSON does not look is written, so it is
// applied to as well. Each case runs in its own process, since passing the stack
// limit ends the process.
func TestOverlayOnAnUnwrittenCycleEnds(t *testing.T) {
	written := true
	booleanForm := func(hold func(s *parser.Schema)) map[string]*parser.Schema {
		s := &parser.Schema{BoolForm: &written}
		hold(s)
		return map[string]*parser.Schema{"A": s}
	}
	openAPI := func(schemas map[string]*parser.Schema, extra map[string]any) any {
		return &parser.OAS3Document{
			OpenAPI:    "3.1.0",
			Info:       &parser.Info{Title: "t", Version: "1", Extra: extra},
			Paths:      parser.Paths{},
			Components: &parser.Components{Schemas: schemas},
		}
	}
	number := map[string]any{"x-n": float64(1234567890123456800)}
	tests := []struct {
		name     string
		document func() any
	}{
		{"a type of another package", func() any {
			loop := &linked{Limit: 1234567890123456800}
			loop.Self = loop
			return openAPI(nil, map[string]any{"x-linked": loop})
		}},
		{"a boolean schema by a pointer", func() any {
			return openAPI(booleanForm(func(s *parser.Schema) { s.Not = s }), number)
		}},
		{"a boolean schema by a list", func() any {
			return openAPI(booleanForm(func(s *parser.Schema) {
				list := []any{nil}
				list[0] = list
				s.Enum = list
			}), number)
		}},
		{"a boolean schema by a map", func() any {
			return openAPI(booleanForm(func(s *parser.Schema) {
				s.Properties = map[string]*parser.Schema{"self": s}
			}), number)
		}},
		{"a discriminator written as a string", func() any {
			loop := map[string]any{}
			loop["self"] = loop
			return &parser.OAS2Document{
				Swagger: "2.0",
				Info:    &parser.Info{Title: "t", Version: "1", Extra: number},
				Paths:   parser.Paths{},
				Definitions: map[string]*parser.Schema{
					"A": {Discriminator: &parser.Discriminator{PropertyName: "k", StringForm: true, Extra: loop}},
				},
			}
		}},
		{"boolean schemas shared at every level", func() any {
			shared := &parser.Schema{}
			for range 60 {
				shared = &parser.Schema{AllOf: []*parser.Schema{shared, shared}}
			}
			return openAPI(booleanForm(func(s *parser.Schema) { s.Not = shared }), number)
		}},
	}

	if name := os.Getenv(unwrittenCycleEnv); name != "" {
		debug.SetMaxStack(1 << 20)
		go func() {
			for range time.Tick(10 * time.Millisecond) {
				var stats runtime.MemStats
				if runtime.ReadMemStats(&stats); stats.HeapAlloc > 256<<20 {
					panic("the heap passed 256 MB")
				}
			}
		}()
		for _, tt := range tests {
			if tt.name == name {
				_, err := NewApplier().ApplyParsed(&parser.ParseResult{Document: tt.document()}, describeInfo())
				require.NoError(t, err)
				t.Log("applied: " + name)
			}
		}
		return
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			self, err := os.Executable()
			require.NoError(t, err)
			cmd := exec.Command(self, "-test.run=^TestOverlayOnAnUnwrittenCycleEnds$", "-test.v", "-test.timeout=30s")
			cmd.Env = append(os.Environ(), unwrittenCycleEnv+"="+tt.name)
			out, err := cmd.CombinedOutput()
			require.NoError(t, err, "%.2000s", out)
			assert.Contains(t, string(out), "applied: "+tt.name)
		})
	}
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
		{"in a list", map[string]any{"x-a": []any{1, []any{json.Number("1e400")}}}, "1e400"},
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
