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

// TestSecuritySchemeURIRequirementBecomesItsName checks the OAS 3.2 URI form
// of a security requirement name going to OAS 2.0: a URI naming a scheme the
// output defines is written as that scheme's name, one naming a dropped scheme
// is reported as such, and one naming anything else is reported, since OAS 2.0
// can refer to a scheme only by name.
func TestSecuritySchemeURIRequirementBecomesItsName(t *testing.T) {
	tests := []struct {
		name     string
		spec     string
		root     []parser.SecurityRequirement
		op       []parser.SecurityRequirement
		critical []string
		info     []string
	}{
		{
			name: "kept and dropped schemes",
			spec: `openapi: 3.2.0
info: {title: t, version: "1"}
security:
  - '#/components/securitySchemes/key': []
paths:
  /a:
    get:
      security:
        - '#/components/securitySchemes/bearer': []
        - '#%2Fcomponents%2FsecuritySchemes%2Fkey': []
      responses: {"200": {description: ok}}
components:
  securitySchemes:
    bearer: {type: http, scheme: bearer}
    key: {type: apiKey, name: k, in: header}
`,
			root: []parser.SecurityRequirement{{"key": {}}},
			op: []parser.SecurityRequirement{
				{"#/components/securitySchemes/bearer": {}},
				{"key": {}},
			},
			critical: []string{"paths./a.get.security[0].#/components/securitySchemes/bearer"},
			info: []string{
				"paths./a.get.security[1].#%2Fcomponents%2FsecuritySchemes%2Fkey: Security scheme URI #%2Fcomponents%2FsecuritySchemes%2Fkey written as its name key",
				"security[0].#/components/securitySchemes/key: Security scheme URI #/components/securitySchemes/key written as its name key",
			},
		},
		{
			name: "a URI beside the name it stands for",
			spec: `openapi: 3.2.0
info: {title: t, version: "1"}
security:
  - '#/components/securitySchemes/oauth': [read]
    oauth: [write]
paths: {}
components:
  securitySchemes:
    oauth:
      type: oauth2
      flows:
        implicit:
          authorizationUrl: https://example.com/auth
          scopes: {read: r, write: w}
`,
			root: []parser.SecurityRequirement{{"oauth": {"write", "read"}}},
			info: []string{"security[0].#/components/securitySchemes/oauth: Security scheme URI #/components/securitySchemes/oauth written as its name oauth, which the requirement also names, so the scopes are now [write read]"},
		},
		{
			name: "a URI outside the declared schemes",
			spec: `openapi: 3.2.0
info: {title: t, version: "1"}
security:
  - 'https://example.com/schemes.yaml#/key': []
paths: {}
`,
			root:     []parser.SecurityRequirement{{"https://example.com/schemes.yaml#/key": {}}},
			critical: []string{"security[0].https://example.com/schemes.yaml#/key"},
		},
		{
			name: "3.1 has no URI form",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
security:
  - '#/components/securitySchemes/key': []
paths: {}
components:
  securitySchemes:
    key: {type: apiKey, name: k, in: header}
`,
			root: []parser.SecurityRequirement{{"#/components/securitySchemes/key": {}}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(tt.spec)))
			require.NoError(t, err)
			res, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion("2.0"))
			require.NoError(t, err)
			out, ok := res.Document.(*parser.OAS2Document)
			require.True(t, ok)
			assert.Equal(t, tt.root, out.Security)
			if tt.op != nil {
				assert.Equal(t, tt.op, out.Paths["/a"].Get.Security)
			}
			var critical, info []string
			for _, issue := range res.Issues {
				if !strings.Contains(issue.Path, "security[") {
					continue
				}
				switch issue.Severity {
				case SeverityCritical:
					critical = append(critical, issue.Path)
				case SeverityInfo:
					info = append(info, issue.Path+": "+issue.Message)
				default:
					assert.Fail(t, "unexpected issue", "%s: %s", issue.Path, issue.Message)
				}
			}
			assert.ElementsMatch(t, tt.critical, critical)
			assert.ElementsMatch(t, tt.info, info)
		})
	}
}

// TestSecuritySchemeRefIsFollowed checks that a security scheme written as a
// $ref is written as a copy of the scheme it names, under its own name, when
// OAS 2.0 can define that scheme, and is dropped with each requirement naming
// it reported when OAS 2.0 cannot or the $ref cannot be followed.
func TestSecuritySchemeRefIsFollowed(t *testing.T) {
	tests := []struct {
		name     string
		spec     string
		want     map[string]*parser.SecurityScheme
		critical []string
		info     []string
	}{
		{
			name: "an alias of a scheme OAS 2.0 defines",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
security: [{alias: []}]
paths: {}
components:
  securitySchemes:
    alias: {$ref: '#/components/securitySchemes/key', description: the alias}
    key: {type: apiKey, name: k, in: header, description: the key}
`,
			want: map[string]*parser.SecurityScheme{
				"alias": {Type: "apiKey", Name: "k", In: "header", Description: "the alias"},
				"key":   {Type: "apiKey", Name: "k", In: "header", Description: "the key"},
			},
			info: []string{"components.securitySchemes.alias: Security scheme $ref #/components/securitySchemes/key written as a copy of the scheme it names"},
		},
		{
			// A Reference Object takes a description that overrides its
			// target's from OAS 3.1; OAS 3.0 ignores one.
			name: "a 3.0 alias's description is ignored",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  securitySchemes:
    alias: {$ref: '#/components/securitySchemes/key', description: the alias}
    key: {type: apiKey, name: k, in: header, description: the key}
`,
			want: map[string]*parser.SecurityScheme{
				"alias": {Type: "apiKey", Name: "k", In: "header", Description: "the key"},
				"key":   {Type: "apiKey", Name: "k", In: "header", Description: "the key"},
			},
			info: []string{"components.securitySchemes.alias: Security scheme $ref #/components/securitySchemes/key written as a copy of the scheme it names"},
		},
		{
			name: "an alias of a scheme OAS 2.0 cannot define",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
security: [{alias: []}]
paths: {}
components:
  securitySchemes:
    alias: {$ref: '#/components/securitySchemes/bearer'}
    bearer: {type: http, scheme: bearer}
`,
			want: map[string]*parser.SecurityScheme{},
			critical: []string{
				"components.securitySchemes.alias",
				"components.securitySchemes.bearer",
				"security[0].alias",
			},
		},
		{
			name: "a $ref naming nothing and a cycle",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
security: [{lost: []}, {loop: []}]
paths: {}
components:
  securitySchemes:
    lost: {$ref: '#/components/securitySchemes/missing'}
    loop: {$ref: '#/components/securitySchemes/loop'}
`,
			want: map[string]*parser.SecurityScheme{},
			critical: []string{
				"components.securitySchemes.lost",
				"components.securitySchemes.loop",
				"security[0].lost",
				"security[1].loop",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(tt.spec)))
			require.NoError(t, err)
			res, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion("2.0"))
			require.NoError(t, err)
			out, ok := res.Document.(*parser.OAS2Document)
			require.True(t, ok)
			assert.Equal(t, tt.want, out.SecurityDefinitions)
			var critical, info []string
			for _, issue := range res.Issues {
				switch issue.Severity {
				case SeverityCritical:
					critical = append(critical, issue.Path)
				case SeverityInfo:
					info = append(info, issue.Path+": "+issue.Message)
				}
			}
			assert.ElementsMatch(t, tt.critical, critical)
			assert.ElementsMatch(t, tt.info, info)
		})
	}
}

// TestReusedConverterForgetsDroppedSchemes checks that a Converter reused for a
// second document reports only the schemes that document's conversion dropped.
func TestReusedConverterForgetsDroppedSchemes(t *testing.T) {
	first := `openapi: 3.0.3
info: {title: t, version: "1"}
security: [{auth: []}]
paths: {}
components:
  securitySchemes:
    auth: {type: http, scheme: bearer}
`
	second := `openapi: 3.0.3
info: {title: t, version: "1"}
security: [{auth: []}]
paths: {}
components:
  securitySchemes:
    auth: {type: apiKey, name: k, in: header}
`
	c := New()
	for i, spec := range []string{first, second} {
		parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
		require.NoError(t, err)
		res, err := c.ConvertParsed(*parsed, "2.0")
		require.NoError(t, err)
		if i == 0 {
			assert.Equal(t, []string{"security[0].auth"}, droppedRequirementPaths(t, res))
			continue
		}
		assert.Empty(t, droppedRequirementPaths(t, res))
		assert.Empty(t, res.Issues)
	}
}
