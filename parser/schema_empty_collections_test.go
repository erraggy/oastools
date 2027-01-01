package parser

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

// Keep explicitly written empty collections, including an enum that allows no
// values, without inventing any fields when the author omitted them (#973).
func TestSchemaEmptyCollectionsRoundTrip(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{"absent", `{"type":"object"}`},
		{"empty", `{"type":"object","enum":[],"prefixItems":[],"properties":{},"patternProperties":{},"required":[],"dependentRequired":{},"dependentSchemas":{},"allOf":[],"anyOf":[],"oneOf":[],"$vocabulary":{},"$defs":{}}`},
		{"populated", `{"type":"object","enum":["x"],"properties":{"child":{"type":"string","enum":[]}},"patternProperties":{"^x":{"type":"string"}},"required":["child"],"prefixItems":[{"type":"string"}],"dependentRequired":{"child":["other"]},"dependentSchemas":{"child":{"type":"object"}},"allOf":[{"type":"object"}],"anyOf":[{"type":"object"}],"oneOf":[{"type":"object"}],"$vocabulary":{"https://example.com/v":true},"$defs":{"A":{"type":"string"}}}`},
	}
	for _, tc := range cases {
		for _, extended := range []bool{false, true} {
			name := tc.name + "/plain"
			input := tc.body
			if extended {
				name = tc.name + "/extension"
				input = strings.TrimSuffix(input, "}") + `,"x-stability":"beta"}`
			}
			t.Run(name, func(t *testing.T) {
				var expected map[string]any
				require.NoError(t, json.Unmarshal([]byte(input), &expected))
				yamlInput, err := yaml.Marshal(expected)
				require.NoError(t, err)
				for _, source := range []struct {
					name      string
					data      []byte
					unmarshal func([]byte, any) error
				}{{"JSON", []byte(input), json.Unmarshal}, {"YAML", yamlInput, yaml.Unmarshal}} {
					t.Run(source.name, func(t *testing.T) {
						var schema Schema
						require.NoError(t, source.unmarshal(source.data, &schema))
						assertEmptyCollectionWriters(t, &schema, expected)
						// A document parsed through the generated map decoder must
						// preserve the same typed schema as direct unmarshalling.
						var document []byte
						if source.name == "JSON" {
							document = []byte(`{"openapi":"3.1.0","info":{"title":"T","version":"1"},"paths":{},"components":{"schemas":{"Pet":` + input + `}}}`)
						} else {
							document, err = yaml.Marshal(map[string]any{"openapi": "3.1.0", "info": map[string]any{"title": "T", "version": "1"}, "paths": map[string]any{}, "components": map[string]any{"schemas": map[string]any{"Pet": expected}}})
							require.NoError(t, err)
						}
						pr, err := ParseWithOptions(WithBytes(document))
						require.NoError(t, err)
						parsed := pr.Document.(*OAS3Document).Components.Schemas["Pet"]
						require.NotNil(t, parsed)
						assertEmptyCollectionWriters(t, parsed, expected)
					})
				}
			})
		}
	}
}

func assertEmptyCollectionWriters(t *testing.T, value any, expected map[string]any) {
	t.Helper()
	j, err := json.Marshal(value)
	require.NoError(t, err)
	var jo any
	require.NoError(t, json.Unmarshal(j, &jo))
	assert.Equal(t, expected, jo, "JSON output: %s", j)
	y, err := yaml.Marshal(value)
	require.NoError(t, err)
	var yo any
	require.NoError(t, yaml.Unmarshal(y, &yo))
	assert.Equal(t, expected, normalizeGeneric(t, yo), "YAML output: %s", y)
}

func TestSchemaEmptyCollectionsYAMLOrder(t *testing.T) {
	out, err := yaml.Marshal(&Schema{Enum: []any{}, Type: "object", Properties: map[string]*Schema{}, Required: []string{}, AllOf: []*Schema{}, Extra: map[string]any{"x-a": true}})
	require.NoError(t, err)
	assert.Equal(t, "type: object\nenum: []\nproperties: {}\nrequired: []\nallOf: []\nx-a: true\n", string(out))
	for _, schema := range []*Schema{{}, {Enum: []any{"x"}, Properties: map[string]*Schema{"a": {Type: "string"}}}} {
		value, err := schema.MarshalYAML()
		require.NoError(t, err)
		_, node := value.(*yaml.Node)
		assert.False(t, node, "a schema without empty collections uses the existing fast path")
	}
}

func TestParameterEmptyEnumRoundTrip(t *testing.T) {
	for _, input := range []string{`{"name":"q","in":"query","type":"string"}`, `{"name":"q","in":"query","type":"string","enum":[]}`, `{"name":"q","in":"query","type":"string","enum":[],"x-stability":"beta"}`, `{"name":"q","in":"query","type":"string","enum":["x"]}`} {
		t.Run(input, func(t *testing.T) {
			var expected map[string]any
			require.NoError(t, json.Unmarshal([]byte(input), &expected))
			var p Parameter
			require.NoError(t, json.Unmarshal([]byte(input), &p))
			assertEmptyCollectionWriters(t, &p, expected)
			y, err := yaml.Marshal(expected)
			require.NoError(t, err)
			var fromYAML Parameter
			require.NoError(t, yaml.Unmarshal(y, &fromYAML))
			assertEmptyCollectionWriters(t, &fromYAML, expected)
		})
	}
}
