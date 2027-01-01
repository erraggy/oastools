package converter

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// droppedSchemeRequirement is in the message reporting a security requirement
// that names a scheme the OAS 2.0 output does not define.
const droppedSchemeRequirement = "names a security scheme the OAS 2.0 output does not define"

// notDefined is the whole message reporting a security requirement name the
// OAS 2.0 output does not define.
func notDefined(name string) string {
	return "Security requirement " + droppedSchemeRequirement + ": " + name + "; the requirement is kept as written"
}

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
		// other holds every issue that is not critical, as severity, path
		// and message.
		other []string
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
			name: "a scheme written blank",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
security:
  - blank: []
    basic: []
paths:
  /p:
    get:
      security: [{blank: []}]
      responses: {"200": {description: ok}}
components:
  securitySchemes:
    blank:
    basic: {type: http, scheme: basic}
`,
			want:  []string{"paths./p.get.security[0].blank", "security[0].blank"},
			other: []string{"warning components.securitySchemes.blank: Blank security definition is preserved, but OAS 2.0 requires a security scheme object"},
		},
		{
			name: "a name the source declares no scheme for",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
security: [{ghost: []}, {key: []}]
paths: {}
components:
  securitySchemes:
    key: {type: apiKey, name: k, in: header}
`,
			want: []string{"security[0].ghost"},
		},
		{
			name: "a document declaring no scheme",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
security: [{ghost: []}]
paths:
  /p:
    get:
      security: [{ghost: []}, {}]
      responses: {"200": {description: ok}}
`,
			want: []string{"paths./p.get.security[0].ghost", "security[0].ghost"},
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
			var other []string
			for _, issue := range res.Issues {
				if issue.Severity != SeverityCritical {
					other = append(other, fmt.Sprintf("%s %s: %s", issue.Severity, issue.Path, issue.Message))
				}
			}
			assert.ElementsMatch(t, tt.other, other)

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
			critical: []string{"paths./a.get.security[0].#/components/securitySchemes/bearer: " + notDefined("#/components/securitySchemes/bearer")},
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
			info: []string{"security[0].#/components/securitySchemes/oauth: Security scheme URI #/components/securitySchemes/oauth written as its name oauth, which the requirement names more than once, so the scopes of each are merged under it"},
		},
		{
			name: "two URIs spelling one scheme, and a URI with no scopes",
			spec: `openapi: 3.2.0
info: {title: t, version: "1"}
security:
  - '#/components/securitySchemes/a~1b': [x, x, y]
    '#/components/securitySchemes/a%7E1b': [y, z, z]
  - '#/components/securitySchemes/a~1b':
paths: {}
components:
  securitySchemes:
    a/b:
      type: oauth2
      flows:
        implicit:
          authorizationUrl: https://example.com/auth
          scopes: {x: x, y: y, z: z}
`,
			// The first URI read is moved as written, repeats included, and
			// the second's scopes are added once each.
			root: []parser.SecurityRequirement{{"a/b": {"y", "z", "z", "x"}}, {"a/b": {}}},
			info: []string{
				"security[0].#/components/securitySchemes/a%7E1b: Security scheme URI #/components/securitySchemes/a%7E1b written as its name a/b",
				"security[0].#/components/securitySchemes/a~1b: Security scheme URI #/components/securitySchemes/a~1b written as its name a/b, which the requirement names more than once, so the scopes of each are merged under it",
				"security[1].#/components/securitySchemes/a~1b: Security scheme URI #/components/securitySchemes/a~1b written as its name a/b",
			},
		},
		{
			name: "two schemes each named more than once, in two requirements",
			spec: `openapi: 3.2.0
info: {title: t, version: "1"}
security:
  - oa: [b]
    '#/components/securitySchemes/oa': [c]
    ob: [c]
    '#/components/securitySchemes/ob': [d]
    '#/components/securitySchemes/%6fb': [a]
  - oa: [c]
    '#/components/securitySchemes/oa': [d, b]
paths: {}
components:
  securitySchemes:
    oa:
      type: oauth2
      flows:
        implicit:
          authorizationUrl: https://example.com/auth
          scopes: {a: a, b: b, c: c, d: d}
    ob:
      type: oauth2
      flows:
        implicit:
          authorizationUrl: https://example.com/auth
          scopes: {a: a, b: b, c: c, d: d}
`,
			root: []parser.SecurityRequirement{
				{"oa": {"b", "c"}, "ob": {"c", "a", "d"}},
				{"oa": {"c", "d", "b"}},
			},
			info: []string{
				"security[0].#/components/securitySchemes/%6fb: Security scheme URI #/components/securitySchemes/%6fb written as its name ob, which the requirement names more than once, so the scopes of each are merged under it",
				"security[0].#/components/securitySchemes/oa: Security scheme URI #/components/securitySchemes/oa written as its name oa, which the requirement names more than once, so the scopes of each are merged under it",
				"security[0].#/components/securitySchemes/ob: Security scheme URI #/components/securitySchemes/ob written as its name ob, which the requirement names more than once, so the scopes of each are merged under it",
				"security[1].#/components/securitySchemes/oa: Security scheme URI #/components/securitySchemes/oa written as its name oa, which the requirement names more than once, so the scopes of each are merged under it",
			},
		},
		{
			name: "URIs naming a blank scheme, a place inside a scheme and no scheme",
			spec: `openapi: 3.2.0
info: {title: t, version: "1"}
security:
  - '#/components/securitySchemes/blank': []
  - '#/components/securitySchemes/key/name': []
  - '#/components/securitySchemes/ghost': []
paths: {}
components:
  securitySchemes:
    blank:
    key: {type: apiKey, name: k, in: header}
`,
			root: []parser.SecurityRequirement{
				{"#/components/securitySchemes/blank": {}},
				{"#/components/securitySchemes/key/name": {}},
				{"#/components/securitySchemes/ghost": {}},
			},
			critical: []string{
				"security[0].#/components/securitySchemes/blank: " + notDefined("#/components/securitySchemes/blank"),
				"security[1].#/components/securitySchemes/key/name: " + notDefined("#/components/securitySchemes/key/name"),
				"security[2].#/components/securitySchemes/ghost: " + notDefined("#/components/securitySchemes/ghost"),
			},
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
			critical: []string{"security[0].https://example.com/schemes.yaml#/key: Security requirement name is a URI outside the declared schemes, which OAS 2.0 cannot refer to: https://example.com/schemes.yaml#/key; the requirement is kept as written"},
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
			root:     []parser.SecurityRequirement{{"#/components/securitySchemes/key": {}}},
			critical: []string{"security[0].#/components/securitySchemes/key: " + notDefined("#/components/securitySchemes/key")},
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
					critical = append(critical, issue.Path+": "+issue.Message)
				case SeverityInfo:
					info = append(info, issue.Path+": "+issue.Message)
					assert.Equal(t, "OAS 2.0 names a security scheme only by its securityDefinitions key", issue.Context)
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
		warning  []string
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
			name: "a 3.1 alias with no description keeps its target's",
			spec: `{
  "openapi": "3.1.0",
  "info": {"title": "t", "version": "1"},
  "paths": {},
  "components": {
    "securitySchemes": {
      "alias": {"$ref": "#/components/securitySchemes/key"},
      "key": {"type": "apiKey", "name": "k", "in": "header", "description": "the key"}
    }
  }
}`,
			want: map[string]*parser.SecurityScheme{
				"alias": {Type: "apiKey", Name: "k", In: "header", Description: "the key"},
				"key":   {Type: "apiKey", Name: "k", In: "header", Description: "the key"},
			},
			info: []string{"components.securitySchemes.alias: Security scheme $ref #/components/securitySchemes/key written as a copy of the scheme it names"},
		},
		{
			name: "an alias of a scheme written blank",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  securitySchemes:
    alias: {$ref: '#/components/securitySchemes/blank'}
    blank:
`,
			want:     map[string]*parser.SecurityScheme{"blank": nil},
			critical: []string{"components.securitySchemes.alias: Security scheme $ref #/components/securitySchemes/blank names no security scheme, so the scheme is not written"},
			warning:  []string{"components.securitySchemes.blank: Blank security definition is preserved, but OAS 2.0 requires a security scheme object"},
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
				"components.securitySchemes.alias: HTTP scheme 'bearer' cannot be converted to OAS 2.0, which defines only 'basic'",
				"components.securitySchemes.bearer: HTTP scheme 'bearer' cannot be converted to OAS 2.0, which defines only 'basic'",
				"security[0].alias: " + notDefined("alias"),
			},
		},
		{
			name: "a $ref naming nothing, a loop, a chain into a loop and a $ref outside the schemes",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
security: [{lost: []}, {loop: []}, {outside: []}]
paths: {}
components:
  securitySchemes:
    lost: {$ref: '#/components/securitySchemes/missing'}
    loop: {$ref: '#/components/securitySchemes/loop'}
    into: {$ref: '#/components/securitySchemes/loop'}
    outside: {$ref: 'other.yaml#/components/securitySchemes/key'}
`,
			want: map[string]*parser.SecurityScheme{},
			critical: []string{
				"components.securitySchemes.into: Security scheme $ref #/components/securitySchemes/loop leads into a loop of references, so the scheme is not written",
				"components.securitySchemes.lost: Security scheme $ref #/components/securitySchemes/missing names no security scheme, so the scheme is not written",
				"components.securitySchemes.loop: Security scheme $ref #/components/securitySchemes/loop leads into a loop of references, so the scheme is not written",
				"components.securitySchemes.outside: Security scheme $ref other.yaml#/components/securitySchemes/key names something outside the document's security schemes, which is not followed, so the scheme is not written",
				"security[0].lost: " + notDefined("lost"),
				"security[1].loop: " + notDefined("loop"),
				"security[2].outside: " + notDefined("outside"),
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
			var critical, warning, info []string
			for _, issue := range res.Issues {
				switch issue.Severity {
				case SeverityCritical:
					critical = append(critical, issue.Path+": "+issue.Message)
				case SeverityWarning:
					warning = append(warning, issue.Path+": "+issue.Message)
				case SeverityInfo:
					info = append(info, issue.Path+": "+issue.Message)
					assert.Equal(t, "An OAS 2.0 security definition cannot be a reference", issue.Context)
				default:
					assert.Fail(t, "unexpected issue", "%s: %s", issue.Path, issue.Message)
				}
			}
			assert.ElementsMatch(t, tt.critical, critical)
			assert.ElementsMatch(t, tt.warning, warning)
			assert.ElementsMatch(t, tt.info, info)
		})
	}
}

// TestSecurityRequirementRewriteLeavesSourceAlone checks that rewriting a
// requirement's URI as a name writes nothing to the document given.
func TestSecurityRequirementRewriteLeavesSourceAlone(t *testing.T) {
	spec := `openapi: 3.2.0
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
`
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	require.NoError(t, err)
	src, ok := parsed.OAS3Document()
	require.True(t, ok)
	res, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion("2.0"))
	require.NoError(t, err)
	out, ok := res.Document.(*parser.OAS2Document)
	require.True(t, ok)
	require.Equal(t, []parser.SecurityRequirement{{"oauth": {"write", "read"}}}, out.Security)
	assert.Equal(t, []parser.SecurityRequirement{{
		"#/components/securitySchemes/oauth": {"read"},
		"oauth":                              {"write"},
	}}, src.Security)
}

// TestSecurityRequirementConversionIsDeterministic checks that a requirement
// naming one scheme by several URIs gives the same merged scope list and the
// same issues on every run, whatever order the map of names is ranged in.
func TestSecurityRequirementConversionIsDeterministic(t *testing.T) {
	spec := `openapi: 3.2.0
info: {title: t, version: "1"}
security:
  - '#/components/securitySchemes/oauth': [a]
    '#%2Fcomponents%2FsecuritySchemes%2Foauth': [b]
    '#/components/securitySchemes/%6Fauth': [c]
    '#/components%2FsecuritySchemes/oauth': [d]
    '#%2Fcomponents/securitySchemes/oauth': [e]
    bearer: []
    ghost: []
paths: {}
components:
  securitySchemes:
    bearer: {type: http, scheme: bearer}
    oauth:
      type: oauth2
      flows:
        implicit:
          authorizationUrl: https://example.com/auth
          scopes: {a: a, b: b, c: c, d: d, e: e}
`
	outcomes := make(map[string]bool)
	for range 50 {
		parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
		require.NoError(t, err)
		res, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion("2.0"))
		require.NoError(t, err)
		out, ok := res.Document.(*parser.OAS2Document)
		require.True(t, ok)
		require.Len(t, out.Security, 1)
		var outcome strings.Builder
		fmt.Fprintln(&outcome, out.Security[0]["oauth"])
		for _, issue := range res.Issues {
			fmt.Fprintln(&outcome, issue.Path, issue.Message)
		}
		outcomes[outcome.String()] = true
	}
	assert.Len(t, outcomes, 1)
}

// TestReusedConverterForgetsDroppedSchemes checks that a Converter reused for a
// second document reads its requirements against that document's schemes alone.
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

	// A document declaring no scheme, after one that declared the scheme its
	// requirement names by URI.
	declares := `openapi: 3.2.0
info: {title: t, version: "1"}
paths: {}
components:
  securitySchemes:
    key: {type: apiKey, name: k, in: header}
`
	declaresNone := `openapi: 3.2.0
info: {title: t, version: "1"}
security:
  - '#/components/securitySchemes/key': []
  - key: []
paths: {}
`
	for _, spec := range []string{declares, declaresNone} {
		parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
		require.NoError(t, err)
		res, err := c.ConvertParsed(*parsed, "2.0")
		require.NoError(t, err)
		if spec == declares {
			continue
		}
		out, ok := res.Document.(*parser.OAS2Document)
		require.True(t, ok)
		assert.Equal(t, []parser.SecurityRequirement{{"#/components/securitySchemes/key": {}}, {"key": {}}}, out.Security)
		assert.Equal(t, []string{"security[0].#/components/securitySchemes/key", "security[1].key"}, droppedRequirementPaths(t, res))
	}
}

// TestLongSecuritySchemeRefChains checks that a long chain of security scheme
// $refs is followed to its end from every link, and that a long loop of them
// is reported at every link.
func TestLongSecuritySchemeRefChains(t *testing.T) {
	const links = 3000
	build := func(last string) string {
		var doc strings.Builder
		doc.WriteString("openapi: 3.0.3\ninfo: {title: t, version: \"1\"}\npaths: {}\ncomponents:\n  securitySchemes:\n")
		for i := range links {
			fmt.Fprintf(&doc, "    s%d: {$ref: '#/components/securitySchemes/s%d'}\n", i, i+1)
		}
		fmt.Fprintf(&doc, "    s%d: %s\n", links, last)
		return doc.String()
	}
	convert := func(t *testing.T, spec string) (*parser.OAS2Document, *ConversionResult) {
		parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
		require.NoError(t, err)
		res, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion("2.0"))
		require.NoError(t, err)
		out, ok := res.Document.(*parser.OAS2Document)
		require.True(t, ok)
		return out, res
	}

	t.Run("a chain", func(t *testing.T) {
		out, res := convert(t, build("{type: apiKey, name: k, in: header}"))
		require.Len(t, out.SecurityDefinitions, links+1)
		for name, def := range out.SecurityDefinitions {
			assert.Equal(t, &parser.SecurityScheme{Type: "apiKey", Name: "k", In: "header"}, def, name)
		}
		assert.Len(t, res.Issues, links)
	})
	t.Run("a loop", func(t *testing.T) {
		out, res := convert(t, build("{$ref: '#/components/securitySchemes/s0'}"))
		assert.Empty(t, out.SecurityDefinitions)
		require.Len(t, res.Issues, links+1)
		for _, issue := range res.Issues {
			assert.Equal(t, SeverityCritical, issue.Severity, issue.Path)
			assert.Contains(t, issue.Message, "leads into a loop of references", issue.Path)
		}
	})
}
