package parser

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

// A root `security: []` is a value the author wrote, so both writers keep it, in
// its place among the other keys. #819.
func TestEmptyRootSecurityIsWritten(t *testing.T) {
	tests := []struct {
		name, yaml, json string
	}{
		{
			"2.0", `swagger: "2.0"
info:
    title: t
    version: "1"
paths: {}
securityDefinitions:
    key:
        type: apiKey
        name: k
        in: header
security: []
tags:
    - name: a
`, `{"swagger":"2.0","info":{"title":"t","version":"1"},"paths":{},"securityDefinitions":{"key":{"type":"apiKey","name":"k","in":"header"}},"security":[],"tags":[{"name":"a"}]}`,
		},
		{
			"2.0 with an extension", `swagger: "2.0"
info:
    title: t
    version: "1"
paths: {}
security: []
x-a: 1
`, `{"info":{"title":"t","version":"1"},"paths":{},"security":[],"swagger":"2.0","x-a":1}`,
		},
		{
			"3.1", `openapi: 3.1.0
info:
    title: t
    version: "1"
paths: {}
webhooks: {}
components: {}
security: []
tags:
    - name: a
`, `{"openapi":"3.1.0","info":{"title":"t","version":"1"},"paths":{},"webhooks":{},"components":{},"security":[],"tags":[{"name":"a"}]}`,
		},
		{
			"3.0 with an extension", `openapi: 3.0.3
info:
    title: t
    version: "1"
paths: {}
security: []
x-a: 1
`, `{"info":{"title":"t","version":"1"},"openapi":"3.0.3","paths":{},"security":[],"x-a":1}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for source, text := range map[string]string{"yaml": tt.yaml, "json": tt.json} {
				parsed, err := ParseWithOptions(WithBytes([]byte(text)))
				require.NoError(t, err)

				asYAML, err := yaml.Marshal(parsed.Document)
				require.NoError(t, err)
				assert.Equal(t, tt.yaml, string(asYAML), "read from %s", source)

				asJSON, err := json.Marshal(parsed.Document)
				require.NoError(t, err)
				assert.Equal(t, tt.json, string(asJSON), "read from %s", source)
			}
		})
	}
}

// A document that says nothing of security gains no key.
func TestNilRootSecurityIsNotWritten(t *testing.T) {
	for _, extra := range []map[string]any{nil, {"x-a": 1}} {
		for _, doc := range []any{
			&OAS2Document{Swagger: "2.0", Info: &Info{Title: "t", Version: "1"}, Paths: Paths{}, Extra: extra},
			&OAS3Document{OpenAPI: "3.1.0", Info: &Info{Title: "t", Version: "1"}, Paths: Paths{}, Extra: extra},
		} {
			for name, write := range map[string]func(any) ([]byte, error){"yaml": yaml.Marshal, "json": json.Marshal} {
				out, err := write(doc)
				require.NoError(t, err)
				assert.NotContains(t, string(out), "security", "%T as %s", doc, name)
			}
		}
	}
}
