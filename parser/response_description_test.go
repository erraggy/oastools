package parser

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

// TestResponseKeepsAnEmptyDescription reads a Response Object with each decoder,
// writes it in both formats, and reads it back.
func TestResponseKeepsAnEmptyDescription(t *testing.T) {
	tests := []struct {
		name, json string
		want       bool
		wantYAML   string
	}{
		{"text", `{"description":"ok"}`, true, "description: ok\n"},
		{"empty", `{"description":""}`, true, "description: \"\"\n"},
		{"empty beside a header", `{"description":"","headers":{"X":{"schema":true}}}`, true,
			"description: \"\"\nheaders:\n    X:\n        schema: true\n"},
		{"empty beside an extension", `{"description":"","x-a":1}`, true, "description: \"\"\nx-a: 1\n"},
		{"empty beside a reference", `{"$ref":"#/components/responses/R","description":""}`, true,
			"$ref: '#/components/responses/R'\ndescription: \"\"\n"},
		{"missing", `{}`, false, "{}\n"},
		{"null", `{"description":null}`, false, "{}\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var generic map[string]any
			require.NoError(t, json.Unmarshal([]byte(tt.json), &generic))
			var fromMap, fromJSON, fromYAML Response
			fromMap.decodeFromMap(generic)
			require.NoError(t, json.Unmarshal([]byte(tt.json), &fromJSON))
			require.NoError(t, yaml.Unmarshal([]byte(tt.json), &fromYAML))

			for _, r := range []*Response{&fromMap, &fromJSON, &fromYAML} {
				assert.Equal(t, tt.want, r.HasDescription())

				asYAML, err := yaml.Marshal(r)
				require.NoError(t, err)
				assert.Equal(t, tt.wantYAML, string(asYAML))

				asJSON, err := json.Marshal(r)
				require.NoError(t, err)
				if tt.name == "null" {
					assert.JSONEq(t, `{}`, string(asJSON))
				} else {
					assert.JSONEq(t, tt.json, string(asJSON))
				}
				assert.Equal(t, tt.want, r.DeepCopy().HasDescription())
			}
		})
	}

	t.Run("decoding again forgets the earlier description", func(t *testing.T) {
		r := Response{EmptyDescription: true}
		require.NoError(t, json.Unmarshal([]byte(`{}`), &r))
		assert.False(t, r.HasDescription())

		r = Response{EmptyDescription: true}
		require.NoError(t, json.Unmarshal([]byte(`{"description": "d"}`), &r))
		assert.False(t, r.EmptyDescription)
	})
	t.Run("an empty description is not a missing one", func(t *testing.T) {
		assert.False(t, equalResponse(&Response{EmptyDescription: true}, &Response{}))
		assert.True(t, equalResponse(&Response{Description: "d", EmptyDescription: true}, &Response{Description: "d"}))
	})
}

// TestParameterStructureErrorKinds checks the kind and path of each fault the
// parser finds in an operation's parameter.
func TestParameterStructureErrorKinds(t *testing.T) {
	for _, header := range []string{`"swagger":"2.0"`, `"openapi":"3.0.3"`} {
		result, err := New().ParseBytes([]byte(`{` + header + `,"info":{"title":"t","version":"1"},"paths":{"/a":{"get":{
			"parameters":[{"in":"query"},{"name":"q"},{"name":"q","in":"nowhere"},{"name":"q","in":"path"}],
			"responses":{"200":{"description":"ok"}}}}}}`))
		require.NoError(t, err)

		got := map[string]StructureErrorKind{}
		for _, e := range result.Errors {
			var structure *StructureError
			if assert.ErrorAs(t, e, &structure) {
				got[structure.Path] = structure.Kind
			}
		}
		want := map[string]StructureErrorKind{
			"paths./a.get.parameters[0]": StructureParameterName,
			"paths./a.get.parameters[1]": StructureParameterIn,
			"paths./a.get.parameters[2]": StructureParameterIn,
		}
		if header == `"openapi":"3.0.3"` {
			want["paths./a.get.parameters[3]"] = StructureParameterRequired
		}
		assert.Equal(t, want, got)
	}
}

func TestInvalidTypePath(t *testing.T) {
	result, err := New().ParseBytes([]byte(`
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses: {"200": {description: 5}}
`))
	require.NoError(t, err)
	path, ok := InvalidTypePath(result.InvalidTypeError())
	assert.True(t, ok)
	assert.Equal(t, "paths./a.get.responses.200.description", path)

	_, ok = InvalidTypePath(ErrInvalidType)
	assert.False(t, ok)
	_, ok = InvalidTypePath(&typeFault{path: "a...b", shortened: true})
	assert.False(t, ok)
}
