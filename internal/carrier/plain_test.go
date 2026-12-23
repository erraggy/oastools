package carrier

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"

	"github.com/erraggy/oastools/internal/decodehook"
	oas "github.com/erraggy/oastools/parser"
)

// A value is written as the maps a parse of its YAML text holds.
func TestPlainIsWhatAParseOfTheTextHolds(t *testing.T) {
	for _, text := range []string{`
itemSchema:
  title: ""
  type: [object, "null"]
  enum: [1, 1.5, 1e+21, "1", true, null, 2020-01-02, {a: [b]}]
  default: null
  example: {}
  maxLength: 9007199254740993
  minimum: 1.5
  maximum: 3
  additionalProperties: false
  unevaluatedItems: {type: string}
  items: [{type: string}, {}]
  properties: {a: true, b: false, c: {}, d: null}
  dependentRequired: {a: [b], c: [d]}
  $vocabulary: {"https://example.com": true}
  externalDocs: {url: https://example.com, x-own: {a: null}}
  xml: {name: n, x-own: 1}
  discriminator: {propertyName: k, mapping: {a: b}, x-own: []}
  x-own: null
  unknown: [null]
`, `
itemEncoding:
  contentType: ""
  explode: false
  headers:
    A: {$ref: '#/a'}
    B:
      required: true
      explode: true
      content: {a/b: {schema: {}, examples: {e: {summary: s, value: null, externalValue: v}}}}
    C: null
    D: {deprecated: true, schema: true, example: 0}
  prefixEncoding: [null, {}]
`} {
		var mt oas.MediaType
		require.NoError(t, decodehook.Object(&mt, plainText(t, text)))
		written, err := yaml.Marshal(&mt)
		require.NoError(t, err)
		got, err := plain(&mt)
		require.NoError(t, err)
		again, err := yaml.Marshal(got)
		require.NoError(t, err)
		assert.Equal(t, plainText(t, string(written)), plainText(t, string(again)))
	}
}

// What a document built in Go can hold and a parse does not produce.
func TestPlainOfValuesBuiltInGo(t *testing.T) {
	type own struct {
		Named   string `yaml:"named"`
		Default int
		Skipped string `yaml:"-"`
		private int
	}
	for _, tt := range []struct {
		name     string
		in, want any
	}{
		{"a typed list", []string{"a"}, []any{"a"}},
		{"a typed map", map[string]string{"a": "b"}, map[string]any{"a": "b"}},
		{"nil pointers", []*oas.Encoding{nil}, []any{nil}},
		{"an empty map and an empty list", &oas.Schema{Required: []string{}, Properties: map[string]*oas.Schema{}},
			map[string]any{"required": []any{}, "properties": map[string]any{}}},
		{"nil in a field that is always written", &oas.OAuthFlow{}, map[string]any{"scopes": map[string]any{}}},
		{"a struct in an extension", &oas.Encoding{Extra: map[string]any{"x-own": own{Named: "a", private: 1}}},
			map[string]any{"x-own": map[string]any{"named": "a", "default": 0}}},
		{"a string discriminator", &oas.Discriminator{PropertyName: "k", StringForm: true}, "k"},
		{"a security scheme with no scopes", &oas.SecurityScheme{Type: "oauth2", Scopes: map[string]string{}},
			map[string]any{"type": "oauth2", "scopes": map[string]any{}}},
	} {
		got, err := plain(tt.in)
		require.NoError(t, err, tt.name)
		assert.Equal(t, tt.want, got, tt.name)
	}

	for name, in := range map[string]any{
		"in a list":       []*oas.Encoding{{Extra: map[string]any{"style": 1}}},
		"in a map":        map[string]*oas.Encoding{"a": {Extra: map[string]any{"style": 1}}},
		"in an extension": &oas.Encoding{Extra: map[string]any{"x-own": &oas.Encoding{Extra: map[string]any{"style": 1}}}},
		"in a field":      &oas.Encoding{ItemEncoding: &oas.Encoding{Extra: map[string]any{"style": 1}}},
	} {
		_, err := plain(in)
		assert.EqualError(t, err, `the key "style" in Extra is the name of a field`, name)
	}
}
