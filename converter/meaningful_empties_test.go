package converter

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"

	"github.com/erraggy/oastools/parser"
)

// emptyValueAt writes doc in both formats and asserts the value at path is
// present and empty in each, read back as generic data.
func emptyValueAt(t *testing.T, doc any, path ...string) {
	t.Helper()
	yamlOut, err := yaml.Marshal(doc)
	require.NoError(t, err)
	jsonOut, err := json.Marshal(doc)
	require.NoError(t, err)

	for format, written := range map[string][]byte{"yaml": yamlOut, "json": jsonOut} {
		var node any
		require.NoError(t, yaml.Unmarshal(written, &node))
		for _, key := range path {
			m, ok := node.(map[string]any)
			require.True(t, ok, "%s: no mapping above %q:\n%s", format, key, written)
			node, ok = m[key]
			require.True(t, ok, "%s: %q missing:\n%s", format, key, written)
		}
		assert.NotNil(t, node, "%s: written as null:\n%s", format, written)
		assert.Empty(t, node, "%s: written non-empty:\n%s", format, written)
	}
}

// An empty value that means something its absence does not is kept in the
// converted document (#725, #519, #700).
func TestConvertKeepsMeaningfulEmpties(t *testing.T) {
	tests := []struct {
		name   string
		spec   string
		target string
		paths  [][]string
	}{
		{
			name: "2.0 to 3.0 empty paths",
			spec: `swagger: "2.0"
info:
  title: T
  version: "1"
security:
  - key: []
securityDefinitions:
  key:
    type: apiKey
    name: k
    in: header
paths: {}
`,
			target: "3.0.3",
			paths:  [][]string{{"paths"}},
		},
		{
			name: "2.0 to 3.0 operation security",
			spec: `swagger: "2.0"
info:
  title: T
  version: "1"
security:
  - key: []
securityDefinitions:
  key:
    type: apiKey
    name: k
    in: header
paths:
  /a:
    get:
      security: []
      responses:
        "200":
          description: ok
`,
			target: "3.0.3",
			paths:  [][]string{{"paths", "/a", "get", "security"}},
		},
		{
			name: "3.0 to 2.0 operation security and empty scopes",
			spec: `openapi: 3.0.3
info:
  title: T
  version: "1"
security:
  - oauth: []
paths:
  /a:
    get:
      security: []
      responses:
        "200":
          description: ok
components:
  securitySchemes:
    oauth:
      type: oauth2
      flows:
        implicit:
          authorizationUrl: https://example.com/auth
          scopes: {}
`,
			target: "2.0",
			paths: [][]string{
				{"paths", "/a", "get", "security"},
				{"securityDefinitions", "oauth", "scopes"},
			},
		},
		{
			name: "3.0 to 3.1 operation security",
			spec: `openapi: 3.0.3
info:
  title: T
  version: "1"
security:
  - key: []
paths:
  /a:
    get:
      security: []
      responses:
        "200":
          description: ok
components:
  securitySchemes:
    key:
      type: apiKey
      name: k
      in: header
`,
			target: "3.1.0",
			paths:  [][]string{{"paths", "/a", "get", "security"}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pr, err := parser.ParseWithOptions(parser.WithBytes([]byte(tt.spec)))
			require.NoError(t, err)
			require.Empty(t, pr.Errors)

			result, err := ConvertWithOptions(WithParsed(*pr), WithTargetVersion(tt.target))
			require.NoError(t, err)
			for _, path := range tt.paths {
				emptyValueAt(t, result.Document, path...)
			}
		})
	}
}

// A 3.1 document may leave `paths` out; a 3.0 one may not.
func TestConvertAddsRequiredPaths(t *testing.T) {
	tests := []struct {
		name      string
		spec      string
		target    string
		wantPaths bool
	}{
		{
			name: "3.1 without paths to 3.0",
			spec: `openapi: 3.1.0
info:
  title: T
  version: "1"
components:
  schemas:
    Pet:
      type: object
`,
			target:    "3.0.3",
			wantPaths: true,
		},
		{
			name: "3.1.1 without paths to 3.1.0",
			spec: `openapi: 3.1.1
info:
  title: T
  version: "1"
components:
  schemas:
    Pet:
      type: object
`,
			target: "3.1.0",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pr, err := parser.ParseWithOptions(parser.WithBytes([]byte(tt.spec)))
			require.NoError(t, err)
			require.Empty(t, pr.Errors)

			result, err := ConvertWithOptions(WithParsed(*pr), WithTargetVersion(tt.target))
			require.NoError(t, err)

			var added []ConversionIssue
			for _, issue := range result.Issues {
				if issue.Path == "paths" {
					added = append(added, issue)
				}
			}
			if tt.wantPaths {
				emptyValueAt(t, result.Document, "paths")
				require.Len(t, added, 1)
				assert.Equal(t, SeverityInfo, added[0].Severity)
				assert.Equal(t, "Added an empty paths object", added[0].Message)
				return
			}
			assert.Empty(t, added)
			out, err := yaml.Marshal(result.Document)
			require.NoError(t, err)
			var root map[string]any
			require.NoError(t, yaml.Unmarshal(out, &root))
			assert.NotContains(t, root, "paths")
		})
	}
}

// OAS 3.0 has no webhooks field, so an empty Webhooks is cleared when the target
// is below 3.1 and kept otherwise. Nothing is lost, so nothing is reported.
func TestConvertEmptyWebhooksForTarget(t *testing.T) {
	tests := []struct {
		name   string
		spec   string
		target string
		// want is the webhooks written, or nil when none is.
		want map[string]any
	}{
		{
			name: "3.1 with paths to 3.0",
			spec: `openapi: 3.1.0
info:
  title: T
  version: "1"
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
webhooks: {}
`,
			target: "3.0.3",
		},
		{
			name: "3.1 with only webhooks to 3.0",
			spec: `openapi: 3.1.0
info:
  title: T
  version: "1"
webhooks: {}
`,
			target: "3.0.3",
		},
		{
			name: "3.2 to 3.0",
			spec: `openapi: 3.2.0
info:
  title: T
  version: "1"
paths: {}
webhooks: {}
`,
			target: "3.0.0",
		},
		{
			name: "3.1 to 3.2",
			spec: `openapi: 3.1.0
info:
  title: T
  version: "1"
webhooks: {}
`,
			target: "3.2.0",
			want:   map[string]any{},
		},
		{
			name: "3.2 to 3.1",
			spec: `openapi: 3.2.0
info:
  title: T
  version: "1"
webhooks: {}
`,
			target: "3.1.0",
			want:   map[string]any{},
		},
		{
			name: "3.0 to 3.1 gains none",
			spec: `openapi: 3.0.3
info:
  title: T
  version: "1"
paths: {}
`,
			target: "3.1.0",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pr, err := parser.ParseWithOptions(parser.WithBytes([]byte(tt.spec)))
			require.NoError(t, err)
			require.Empty(t, pr.Errors)

			result, err := ConvertWithOptions(WithParsed(*pr), WithTargetVersion(tt.target))
			require.NoError(t, err)
			assert.True(t, result.Success)
			for _, issue := range result.Issues {
				assert.NotEqual(t, "webhooks", issue.Path, "unexpected issue: %s", issue.Message)
			}
			doc, ok := result.Document.(*parser.OAS3Document)
			require.True(t, ok, "document is %T", result.Document)
			if tt.want == nil {
				assert.Nil(t, doc.Webhooks)
			} else {
				assert.NotNil(t, doc.Webhooks)
				assert.Empty(t, doc.Webhooks)
			}

			yamlOut, err := yaml.Marshal(result.Document)
			require.NoError(t, err)
			jsonOut, err := json.Marshal(result.Document)
			require.NoError(t, err)
			for format, written := range map[string][]byte{"yaml": yamlOut, "json": jsonOut} {
				var root map[string]any
				require.NoError(t, yaml.Unmarshal(written, &root))
				webhooks, ok := root["webhooks"]
				require.Equal(t, tt.want != nil, ok, "%s: webhooks presence:\n%s", format, written)
				if ok {
					assert.Equal(t, tt.want, webhooks, "%s:\n%s", format, written)
				}

				again, err := parser.ParseWithOptions(parser.WithBytes(written))
				require.NoError(t, err)
				assert.Empty(t, again.Errors, "%s:\n%s", format, written)
			}
		})
	}
}

// OAS 2.0 has no webhooks field, so an empty one is not written to a 2.0
// target, and is not reported as lost.
func TestConvertEmptyWebhooksToOAS2(t *testing.T) {
	pr, err := parser.ParseWithOptions(parser.WithBytes([]byte(`openapi: 3.1.0
info:
  title: T
  version: "1"
paths: {}
webhooks: {}
`)))
	require.NoError(t, err)
	require.Empty(t, pr.Errors)

	result, err := ConvertWithOptions(WithParsed(*pr), WithTargetVersion("2.0"))
	require.NoError(t, err)
	assert.Zero(t, result.CriticalCount)
	for _, issue := range result.Issues {
		assert.NotEqual(t, "webhooks", issue.Path, "unexpected issue: %s", issue.Message)
	}
	yamlOut, err := yaml.Marshal(result.Document)
	require.NoError(t, err)
	assert.NotContains(t, string(yamlOut), "webhooks")
	jsonOut, err := json.Marshal(result.Document)
	require.NoError(t, err)
	assert.NotContains(t, string(jsonOut), "webhooks")
}
