package joiner

import (
	"encoding/json"
	"fmt"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/parser"
)

// anyValueFields builds a schema holding a value in each field whose value may
// be of any type, or a number.
var anyValueFields = []struct {
	name    string
	build   func(any) *parser.Schema
	shallow bool // read by EquivalenceModeShallow
}{
	{"enum", func(v any) *parser.Schema { return &parser.Schema{Enum: []any{v}} }, true},
	{"example", func(v any) *parser.Schema { return &parser.Schema{Type: "x", Example: v} }, true},
	{"examples", func(v any) *parser.Schema { return &parser.Schema{Type: "x", Examples: []any{v}} }, true},
	{"externalDocs", func(v any) *parser.Schema {
		return &parser.Schema{Type: "x", ExternalDocs: &parser.ExternalDocs{Extra: map[string]any{"x-n": v}}}
	}, true},
	{"default", func(v any) *parser.Schema { return &parser.Schema{Type: "x", Default: v} }, false},
	{"const", func(v any) *parser.Schema { return &parser.Schema{Type: "x", Const: v} }, false},
	{"exclusiveMinimum", func(v any) *parser.Schema { return &parser.Schema{Type: "x", ExclusiveMinimum: v} }, false},
	{"exclusiveMaximum", func(v any) *parser.Schema { return &parser.Schema{Type: "x", ExclusiveMaximum: v} }, false},
	{"extensions", func(v any) *parser.Schema {
		return &parser.Schema{Type: "x", Extra: map[string]any{"x-n": v}}
	}, false},
}

func TestCompareSchemasReadsNumbersByValue(t *testing.T) {
	for _, field := range anyValueFields {
		t.Run(field.name, func(t *testing.T) {
			for _, tc := range []struct {
				a, b any
				want bool
			}{
				{1000000, 1000000.0, true},
				{int64(1), uint64(1), true},
				{uint64(1 << 63), float64(1 << 63), true},
				{0, math.Copysign(0, -1), true},
				{json.Number("7"), 7, true},
				{[]any{1, map[string]any{"a": 2}}, []any{1.0, map[string]any{"a": 2.0}}, true},
				{int64(1<<53 + 1), float64(1 << 53), false},
				{uint64(math.MaxUint64), float64(1 << 64), false},
				{1, 1.5, false},
				{1, "1", false},
				{1, true, false},
				{[]any(nil), []any{}, false},
				{map[string]any(nil), map[string]any{}, false},
			} {
				name := fmt.Sprintf("%#v and %#v", tc.a, tc.b)
				for _, pair := range [][2]any{{tc.a, tc.b}, {tc.b, tc.a}} {
					left, right := field.build(pair[0]), field.build(pair[1])
					deep := CompareSchemas(left, right, EquivalenceModeDeep)
					assert.Equal(t, tc.want, deep.Equivalent, "%s: %s", name, deep)
					if !tc.want {
						require.Len(t, deep.Differences, 1, name)
						assert.Equal(t, field.name, deep.Differences[0].Path)
					}
					shallow := CompareSchemas(left, right, EquivalenceModeShallow)
					assert.Equal(t, tc.want || !field.shallow, shallow.Equivalent, "%s, shallow", name)
				}
			}
		})
	}
}

// A field left out is not one holding a nil slice, which is written as null.
func TestCompareSchemasFieldLeftOut(t *testing.T) {
	for _, field := range anyValueFields {
		if field.name == "enum" || field.name == "examples" || field.name == "externalDocs" || field.name == "extensions" {
			continue // the value is a member, not the field
		}
		result := CompareSchemas(field.build(nil), field.build([]any(nil)), EquivalenceModeDeep)
		assert.False(t, result.Equivalent, field.name)
	}
	for _, field := range []struct{ left, right *parser.Schema }{
		{&parser.Schema{Type: "x"}, &parser.Schema{Type: "x", Enum: []any{}}},
		{&parser.Schema{Type: "x"}, &parser.Schema{Type: "x", Examples: []any{}}},
	} {
		assert.False(t, CompareSchemas(field.left, field.right, EquivalenceModeDeep).Equivalent)
	}
}

// Schemas are compared only when their hashes agree, so two that compare
// equivalent must hash alike.
func TestEquivalentSchemasHashAlike(t *testing.T) {
	values := []any{
		0, 0.0, math.Copysign(0, -1), 1, 1.0, int8(1), int64(1), uint64(1), float32(1), json.Number("1"), "1", true,
		1.5, float32(1.5), 1000000, 1000000.0, int64(1 << 53), float64(1 << 53), int64(1<<53 + 1), uint64(1<<53 + 1),
		uint64(1 << 63), float64(1 << 63), uint64(math.MaxUint64), float64(1 << 64), math.NaN(), math.Inf(1),
		[]any{1}, []any{1.0}, []int{1}, []any{}, []any(nil), []any{nil},
		map[string]any{"b": 1, "a": 2}, map[string]any{"b": 1.0, "a": 2.0}, map[any]any{true: 1}, map[any]any{true: 1.0},
		new(1), new(1),
	}
	hasher := schemautil.NewSchemaHasher()
	for _, field := range anyValueFields {
		equivalent := 0
		for _, a := range values {
			for _, b := range values {
				left, right := field.build(a), field.build(b)
				if !CompareSchemas(left, right, EquivalenceModeDeep).Equivalent {
					continue
				}
				equivalent++
				assert.Equal(t, hasher.Hash(left), hasher.Hash(right), "%s: %#v and %#v", field.name, a, b)
			}
		}
		assert.Greater(t, equivalent, len(values), field.name)
	}

	zero, negativeZero := 0.0, math.Copysign(0, -1)
	for _, pair := range [][2]*parser.Schema{
		{{Minimum: &zero}, {Minimum: &negativeZero}},
		{{Maximum: &zero}, {Maximum: &negativeZero}},
		{{MultipleOf: &zero}, {MultipleOf: &negativeZero}},
	} {
		assert.True(t, CompareSchemas(pair[0], pair[1], EquivalenceModeDeep).Equivalent)
		assert.Equal(t, hasher.Hash(pair[0]), hasher.Hash(pair[1]))
	}
}

// The same schema written in YAML and in JSON is one schema to every way of
// merging schemas (#734).
func TestJoinMergesASchemaReadFromYAMLAndJSON(t *testing.T) {
	const fromYAML = `
openapi: 3.1.0
info: {title: a, version: "1"}
paths: {}
components:
  schemas:
    Level:
      type: integer
      enum: [1, 1000000]
      default: 1
      example: 1000000
      examples: [1]
      exclusiveMaximum: 1000001
      x-n: {list: [1000000]}
`
	const fromJSON = `{
  "openapi": "3.1.0",
  "info": {"title": "b", "version": "1"},
  "paths": {},
  "components": {"schemas": {"%s": {
    "type": "integer",
    "enum": [1, 1000000],
    "default": 1,
    "example": 1000000,
    "examples": [1],
    "exclusiveMaximum": 1000001,
    "x-n": {"list": [1000000]}
  }}}
}`
	parse := func(text string) parser.ParseResult {
		result, err := parser.ParseWithOptions(parser.WithBytes([]byte(text)))
		require.NoError(t, err)
		require.Empty(t, result.Errors)
		return *result
	}
	for _, tc := range []struct {
		name      string
		rightName string
		configure func(*JoinerConfig)
	}{
		{"deduplicate, deep", "Level", func(c *JoinerConfig) {
			c.SchemaStrategy, c.EquivalenceMode = StrategyDeduplicateEquivalent, "deep"
		}},
		{"deduplicate, shallow", "Level", func(c *JoinerConfig) {
			c.SchemaStrategy, c.EquivalenceMode = StrategyDeduplicateEquivalent, "shallow"
		}},
		{"deduplicate-or-rename, deep", "Level", func(c *JoinerConfig) {
			c.SchemaStrategy, c.EquivalenceMode = StrategyDeduplicateOrRename, "deep"
		}},
		{"deduplicate-or-rename, shallow", "Level", func(c *JoinerConfig) {
			c.SchemaStrategy, c.EquivalenceMode = StrategyDeduplicateOrRename, "shallow"
		}},
		{"semantic deduplication", "Other", func(c *JoinerConfig) { c.SemanticDeduplication = true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config := DefaultConfig()
			tc.configure(&config)
			result, err := New(config).JoinParsed([]parser.ParseResult{
				parse(fromYAML), parse(fmt.Sprintf(fromJSON, tc.rightName)),
			})
			require.NoError(t, err)
			doc, ok := result.Document.(*parser.OAS3Document)
			require.True(t, ok)
			assert.Len(t, doc.Components.Schemas, 1)
			assert.Contains(t, doc.Components.Schemas, "Level")
		})
	}
}
