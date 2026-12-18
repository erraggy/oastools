package converter

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// droppedSchemeRequirement is in the message reporting a security requirement
// that names a scheme the OAS 2.0 output does not define.
const droppedSchemeRequirement = "names a security scheme the OAS 2.0 output does not define"

// droppedRequirementPaths returns the path of each issue reporting a security
// requirement naming a dropped scheme, failing on one that is not critical.
func droppedRequirementPaths(t *testing.T, res *ConversionResult) []string {
	t.Helper()
	var paths []string
	for _, issue := range res.Issues {
		if strings.Contains(issue.Message, droppedSchemeRequirement) {
			assert.Equal(t, SeverityCritical, issue.Severity, issue.Path)
			paths = append(paths, issue.Path)
		}
	}
	return paths
}

// TestRequirementNamingDroppedSchemeIsReported checks that each security
// requirement naming a scheme OAS 2.0 cannot define is kept as written and
// reported at its own path, at the root and on each operation (#778).
func TestRequirementNamingDroppedSchemeIsReported(t *testing.T) {
	tests := []struct {
		name string
		spec string
		want []string
	}{
		{
			name: "the issue's example",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
security: [{bearer: []}]
paths:
  /p:
    get:
      security: [{bearer: []}]
      responses: {"200": {description: ok}}
components:
  securitySchemes:
    bearer: {type: http, scheme: bearer}
`,
			want: []string{"paths./p.get.security[0].bearer", "security[0].bearer"},
		},
		{
			name: "every kind OAS 2.0 cannot define",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
security:
  - key: []
  - digest: []
    key: []
paths:
  /p:
    get:
      security:
        - oidc: []
        - {}
        - cookie: []
          mtls: []
      responses: {"200": {description: ok}}
    post:
      responses: {"200": {description: ok}}
components:
  securitySchemes:
    key: {type: apiKey, name: k, in: header}
    digest: {type: http, scheme: digest}
    oidc: {type: openIdConnect, openIdConnectUrl: "https://example.com/.well-known/openid-configuration"}
    cookie: {type: apiKey, name: c, in: cookie}
    mtls: {type: mutualTLS}
`,
			want: []string{
				"paths./p.get.security[0].oidc",
				"paths./p.get.security[2].cookie",
				"paths./p.get.security[2].mtls",
				"security[1].digest",
			},
		},
		{
			name: "operations reached through a path item $ref",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a: {$ref: "#/components/pathItems/Shared"}
  /b: {$ref: "#/components/pathItems/Shared"}
components:
  pathItems:
    Shared:
      put:
        security: [{bearer: []}]
        responses: {"200": {description: ok}}
  securitySchemes:
    bearer: {type: http, scheme: bearer}
`,
			want: []string{"paths./a.put.security[0].bearer", "paths./b.put.security[0].bearer"},
		},
		{
			name: "every scheme converted",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
security: [{basic: []}]
paths:
  /p:
    get:
      security: [{key: []}]
      responses: {"200": {description: ok}}
components:
  securitySchemes:
    basic: {type: http, scheme: Basic}
    key: {type: apiKey, name: k, in: query}
`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(tt.spec)))
			require.NoError(t, err)
			src, ok := parsed.OAS3Document()
			require.True(t, ok)
			res, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion("2.0"))
			require.NoError(t, err)
			assert.ElementsMatch(t, tt.want, droppedRequirementPaths(t, res))

			// Every requirement is kept as written.
			out, ok := res.Document.(*parser.OAS2Document)
			require.True(t, ok)
			assert.Equal(t, src.Security, out.Security)
			for path, item := range out.Paths {
				srcItem := src.Paths[path]
				if srcItem.Ref != "" {
					srcItem = src.Components.PathItems["Shared"]
				}
				for method, op := range parser.GetOperations(item, parser.OASVersion20) {
					if op == nil {
						continue
					}
					assert.Equal(t, parser.GetOperations(srcItem, parsed.OASVersion)[method].Security, op.Security, path+" "+method)
				}
			}
		})
	}
}
