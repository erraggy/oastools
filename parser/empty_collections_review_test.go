package parser

import (
	"encoding/json"
	"fmt"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

func TestOAS2EmptyEnumSiblingsRoundTrip(t *testing.T) {
	for _, tc := range []struct{ name, input string }{
		{"absent", `{"type":"string"}`},
		{"empty", `{"type":"string","enum":[]}`},
		{"empty with extension", `{"type":"string","enum":[],"x-stability":"beta"}`},
		{"populated", `{"type":"string","enum":["x"]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var expected map[string]any
			require.NoError(t, json.Unmarshal([]byte(tc.input), &expected))
			y, err := yaml.Marshal(expected)
			require.NoError(t, err)
			for _, value := range []any{new(Items), new(Header)} {
				require.NoError(t, json.Unmarshal([]byte(tc.input), value))
				assertEmptyCollectionWriters(t, value, expected)
			}
			for _, value := range []any{new(Items), new(Header)} {
				require.NoError(t, yaml.Unmarshal(y, value))
				assertEmptyCollectionWriters(t, value, expected)
			}
		})
	}
}

func nestedEmptyEnumSchema(depth int) *Schema {
	s := &Schema{Enum: []any{}, Extra: map[string]any{"x-leaf": "kept"}}
	for range depth - 1 {
		s = &Schema{Enum: []any{}, Not: s}
	}
	return s
}

func TestEmptyCollectionsNestedYAMLConcurrent(t *testing.T) {
	s := nestedEmptyEnumSchema(24)
	want, err := json.Marshal(s)
	require.NoError(t, err)
	var expected map[string]any
	require.NoError(t, json.Unmarshal(want, &expected))
	// One shared immutable schema must marshal safely in independent encoders.
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			y, err := yaml.Marshal(s)
			if !assert.NoError(t, err) {
				return
			}
			var actual map[string]any
			if !assert.NoError(t, yaml.Unmarshal(y, &actual)) {
				return
			}
			assert.Equal(t, expected, actual)
		})
	}
	wg.Wait()
}

func BenchmarkNestedEmptyEnumYAML(b *testing.B) {
	for _, depth := range []int{40, 80, 160, 320} {
		b.Run(fmt.Sprintf("depth-%d", depth), func(b *testing.B) {
			schema := nestedEmptyEnumSchema(depth)
			b.ReportAllocs()
			for b.Loop() {
				if _, err := yaml.Marshal(schema); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func TestOAS2EmptyEnumInDocument(t *testing.T) {
	input := []byte(`{"swagger":"2.0","info":{"title":"Test","version":"1"},"paths":{},"parameters":{"q":{"name":"q","in":"query","type":"array","enum":[],"items":{"type":"array","enum":[],"items":{"type":"string","enum":[]}}}},"responses":{"Ok":{"description":"OK","headers":{"tag":{"type":"string","enum":[],"x-stability":"beta"}}}}}`)
	var expected map[string]any
	require.NoError(t, json.Unmarshal(input, &expected))
	y, err := yaml.Marshal(expected)
	require.NoError(t, err)
	for _, data := range [][]byte{input, y} {
		result, err := ParseWithOptions(WithBytes(data))
		require.NoError(t, err)
		doc := result.Document.(*OAS2Document)
		require.NotNil(t, doc.Parameters["q"].Items.Items)
		require.NotNil(t, doc.Responses["Ok"].Headers["tag"])
		assertEmptyCollectionWriters(t, doc, expected)
	}
}

func TestOmitZeroYAMLReceiversAndOrder(t *testing.T) {
	for _, nilReceiver := range []interface{ MarshalYAML() (any, error) }{
		(*Schema)(nil), (*Parameter)(nil), (*Items)(nil), (*Header)(nil),
	} {
		value, err := nilReceiver.MarshalYAML()
		require.NoError(t, err)
		require.Nil(t, value)
	}
	for _, tc := range []struct {
		name  string
		value any
		want  string
	}{
		{"ordinary schema", &Schema{Type: "string", Enum: []any{"x"}, Extra: map[string]any{"x-a": true}}, "type: string\nenum:\n    - x\nx-a: true\n"},
		{"ordinary parameter", &Parameter{Name: "q", In: "query", Type: "string"}, "name: q\nin: query\ntype: string\n"},
		{"items empty", &Items{Type: "string", Enum: []any{}, Extra: map[string]any{"x-a": true}}, "type: string\nenum: []\nx-a: true\n"},
		{"header empty", &Header{Type: "string", Enum: []any{}, Extra: map[string]any{"x-a": true}}, "type: string\nenum: []\nx-a: true\n"},
		{"zero scalar", &Schema{Enum: []any{}, MaxLength: new(int), ExclusiveMaximum: false, Default: 0}, "default: 0\nenum: []\nexclusiveMaximum: false\nmaxLength: 0\n"},
		{"boolean schema", &Schema{BoolForm: new(bool), Enum: []any{}}, "false\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := yaml.Marshal(tc.value)
			require.NoError(t, err)
			assert.Equal(t, tc.want, string(got))
		})
	}
}
