package generator

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// securityFileSpecs hold oauth2 schemes whose names meet in one file name and in
// one Go name, one whose file other platforms would leave out, and two OpenID
// Connect schemes.
var securityFileSpecs = map[string]string{
	"2.0": `
swagger: "2.0"
info: {title: T, version: "1"}
paths:
  /a:
    get: {operationId: getA, tags: [arm64], security: [{my-auth: []}, {my_auth: []}], responses: {"204": {description: ok}}}
  /b:
    get: {operationId: getB, tags: [Pets], responses: {"200": {description: ok, schema: {$ref: '#/definitions/B'}}}}
  /c:
    get: {operationId: getC, tags: [pets], responses: {"204": {description: ok}}}
definitions:
  B: {type: object, properties: {v: {type: string}}}
  Unused: {type: object, properties: {v: {type: string}}}
securityDefinitions:
  my-auth: {type: oauth2, flow: accessCode, authorizationUrl: "https://one/a", tokenUrl: "https://one/t", scopes: {r: r}}
  my_auth: {type: oauth2, flow: accessCode, authorizationUrl: "https://two/a", tokenUrl: "https://two/t", scopes: {r: r}}
  windows: {type: oauth2, flow: application, tokenUrl: "http://three/t", scopes: {r: r}}
`,
	"3.0": `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /a:
    get: {operationId: getA, tags: [arm64], security: [{my-auth: []}, {my_auth: []}], responses: {"204": {description: ok}}}
  /b:
    get: {operationId: getB, tags: [Pets], responses: {"200": {description: ok, content: {application/json: {schema: {$ref: '#/components/schemas/B'}}}}}}
  /c:
    get: {operationId: getC, tags: [pets], responses: {"204": {description: ok}}}
components:
  schemas:
    B: {type: object, properties: {v: {type: string}}}
    Unused: {type: object, properties: {v: {type: string}}}
  securitySchemes:
    my-auth: {type: oauth2, flows: {authorizationCode: {authorizationUrl: "https://one/a", tokenUrl: "https://one/t", scopes: {r: r}}}}
    my_auth: {type: oauth2, flows: {authorizationCode: {authorizationUrl: "https://two/a", tokenUrl: "https://two/t", scopes: {r: r}}}}
    windows: {type: oauth2, flows: {clientCredentials: {tokenUrl: "http://three/t", scopes: {r: r}}}}
    oidc-a: {type: openIdConnect, openIdConnectUrl: "https://four"}
    oidc-b: {type: openIdConnect, openIdConnectUrl: "https://five"}
    oidc-c: {type: openIdConnect, openIdConnectUrl: "https://four"}
    no-url: {type: openIdConnect}
    zero-url: {type: openIdConnect}
`,
}

var allSecurityOptions = []Option{
	WithClient(true), WithOAuth2Flows(true), WithCredentialMgmt(true), WithSecurityEnforce(true), WithOIDCDiscovery(true),
}

// Each oauth2 scheme has a file and Go names of its own, and the package builds.
func TestOAuth2SchemesHaveTheirOwnFiles(t *testing.T) {
	for version, spec := range securityFileSpecs {
		t.Run(version, func(t *testing.T) {
			result := generateFromSpec(t, spec, allSecurityOptions...)
			files := goFiles(result)
			assert.Equal(t, []string{"oauth2_my_auth.go", "oauth2_my_auth_2.go", "oauth2_windows_2.go"}, goFileNames(result, "oauth2_"))
			assert.Regexp(t, `(?s)func NewMyAuthOAuth2Client\(.*https://one/t`, files["oauth2_my_auth.go"])
			assert.Regexp(t, `(?s)func NewMyAuth2OAuth2Client\(.*https://two/t`, files["oauth2_my_auth_2.go"])
			assert.Regexp(t, `(?s)func NewWindowsOAuth2Client\(.*http://three/t`, files["oauth2_windows_2.go"])
			for _, option := range []string{"WithMyAuthOAuth2Token", "WithMyAuth2OAuth2Token", "WithWindowsOAuth2Token"} {
				assert.Contains(t, files["security_helpers.go"], "func "+option+"(")
			}

			readme := string(result.Files[len(result.Files)-1].Content)
			assert.Contains(t, readme, "WithMyAuth2OAuth2Token(")
			assert.Contains(t, readme, "NewMyAuth2OAuth2Client(")

			if testing.Short() {
				return
			}
			dir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte(testModuleGoMod), 0o600))
			require.NoError(t, result.WriteFiles(dir))
			goInModule(t, dir, "vet", "./...")
		})
	}
}

func TestSecuritySchemeIssues(t *testing.T) {
	want := map[string][]string{
		"2.0": {"warning securityDefinitions.windows: OAuth2 token URL uses insecure scheme: http://three/t"},
		"3.0": {
			"warning components.securitySchemes.windows: OAuth2 token URL uses insecure scheme: http://three/t",
			`warning components.securitySchemes.oidc-b: DefaultOIDCDiscoveryURL is the discovery URL of "oidc-a": pass this scheme's, https://five, to NewOIDCDiscoveryClient`,
		},
	}
	for version, spec := range securityFileSpecs {
		t.Run(version, func(t *testing.T) {
			result := generateFromSpec(t, spec, allSecurityOptions...)
			assert.Equal(t, want[version], issueLines(result))
			if version == "3.0" {
				assert.Contains(t, goFiles(result)["oidc_discovery.go"], `DefaultOIDCDiscoveryURL = "https://four"`)
			}
		})
	}

	t.Run("insecure discovery URL", func(t *testing.T) {
		result := generateFromSpec(t, `
openapi: 3.0.3
info: {title: T, version: "1"}
paths: {}
components:
  securitySchemes:
    login: {type: openIdConnect, openIdConnectUrl: "http://four"}
`, allSecurityOptions...)
		assert.Equal(t, []string{"warning components.securitySchemes.login: OpenID Connect discovery URL uses insecure scheme: http://four"}, issueLines(result))
	})
}

func TestSecurityFilesAreTheSameOnEveryRun(t *testing.T) {
	for version, spec := range securityFileSpecs {
		t.Run(version, func(t *testing.T) {
			parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
			require.NoError(t, err)
			outcomes := make(map[string]int)
			for range 50 {
				result, err := GenerateWithOptions(append([]Option{WithParsed(*parsed), WithTypes(false), WithReadme(false), WithMaxOperationsPerFile(0)}, allSecurityOptions...)...)
				require.NoError(t, err)
				var all strings.Builder
				for _, file := range result.Files {
					fmt.Fprintf(&all, "%s\n%s\n", file.Name, file.Content)
				}
				fmt.Fprintf(&all, "%v", result.Issues)
				outcomes[all.String()]++
			}
			assert.Len(t, outcomes, 1)
		})
	}
}

// Two schemes share a Go name only where they declare no ClientOption twice.
func TestSchemeGoNames(t *testing.T) {
	key := func(in string) *parser.SecurityScheme { return &parser.SecurityScheme{Type: "apiKey", In: in} }
	auth := func(scheme string) *parser.SecurityScheme {
		return &parser.SecurityScheme{Type: "http", Scheme: scheme}
	}
	tests := []struct {
		name    string
		schemes map[string]*parser.SecurityScheme
		want    map[string]string
	}{
		{"options that differ", map[string]*parser.SecurityScheme{
			"a.b": key("header"), "a-b": key("query"), "a_b": key("cookie"), "a b": auth("basic"), "aB": auth("Bearer"),
			"AB": auth("digest"), "A-B": {Type: "oauth2"}, "A_B": {Type: "openIdConnect"},
		}, map[string]string{
			"a.b": "AB", "a-b": "AB", "a_b": "AB", "a b": "AB", "aB": "AB", "AB": "AB", "A-B": "AB", "A_B": "AB",
		}},
		{"options that meet", map[string]*parser.SecurityScheme{
			"a-b": key("header"), "a_b": key("header"), "aB2": key("header"), "AB": key("header"),
		}, map[string]string{"AB": "AB", "a-b": "AB3", "aB2": "AB2", "a_b": "AB4"}},
		{"basic in both spellings", map[string]*parser.SecurityScheme{"a": auth("BASIC"), "A": {Type: "basic"}},
			map[string]string{"A": "A", "a": "A2"}},
		{"a name ending in what follows another", map[string]*parser.SecurityScheme{
			"x": {Type: "oauth2"}, "xOAuth2": {Type: "openIdConnect"},
		}, map[string]string{"x": "X", "xOAuth2": "XOAuth22"}},
		{"a numbered name another scheme would come to", map[string]*parser.SecurityScheme{
			"a": key("header"), "a-": key("header"), "a_": key("header"), "a.": key("header"), "a ": key("header"),
			"-a": key("header"), "_a": key("header"), ".a": key("header"), " a": key("header"), "-a-": key("header"),
			"_a_": key("header"), ".a.": key("header"), "a1": key("header"), "a-1": key("header"),
		}, map[string]string{
			" a": "A", "-a": "A2", "-a-": "A3", ".a": "A4", ".a.": "A5", "_a": "A6", "_a_": "A7", "a": "A8", "a ": "A9",
			"a-": "A10", "a-1": "A1", "a.": "A11", "a1": "A12", "a_": "A13",
		}},
		{"schemes with no option", map[string]*parser.SecurityScheme{
			"My-Token": {Type: "mutualTLS"}, "MyToken": {Type: "mutualTLS"}, "my": {Type: "openIdConnect"},
			"a-key": key(""), "a_key": key("header"), "A-Key": key("body"),
		}, map[string]string{"My-Token": "MyToken", "MyToken": "MyToken", "my": "My", "a-key": "AKey", "a_key": "AKey", "A-Key": "AKey"}},
		{"no scheme", map[string]*parser.SecurityScheme{"a": nil}, map[string]string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, schemeGoNames(tt.schemes))
		})
	}
}

// fixedFileNames are the names that do not come from the document.
var fixedFileNames = []string{
	"README.md", "client.go", "credentials.go", "oidc_discovery.go", "param_values.go", "security_enforce.go",
	"security_helpers.go", "server.go", "server_binder.go", "server_middleware.go", "server_responses.go",
	"server_router.go", "server_stubs.go", "types.go",
}

// With every option on, a file has either a fixed name or a name that starts
// with one of the prefixes assignFileNames is used for, and no two are the same.
func TestEveryFileNameHasOneSource(t *testing.T) {
	fromDocument := regexp.MustCompile(`^(client|server|types|security_enforce|oauth2)_[a-z0-9_]+\.go$`)
	for version, spec := range securityFileSpecs {
		for _, limit := range []int{0, 1} {
			t.Run(fmt.Sprintf("%s limit %d", version, limit), func(t *testing.T) {
				result := generateFromSpec(t, spec, append([]Option{WithServerAll(), WithServerEmbedSpec(true), WithMaxOperationsPerFile(limit)}, allSecurityOptions...)...)
				require.NoError(t, checkFileNames(result.Files))
				var fixed []string
				prefixes := make(map[string]bool)
				for _, file := range result.Files {
					if slices.Contains(fixedFileNames, file.Name) {
						fixed = append(fixed, file.Name)
						continue
					}
					if match := fromDocument.FindStringSubmatch(file.Name); assert.NotNil(t, match, file.Name) {
						prefixes[match[1]] = true
					}
					assert.True(t, buildsEverywhere(strings.TrimSuffix(file.Name, ".go")), file.Name)
				}
				slices.Sort(fixed)
				assert.Equal(t, fixedFileNames, fixed)
				if limit > 0 {
					assert.Len(t, prefixes, 5, "a kind of file is not generated")
				}
			})
		}
	}
}

// lateFile adds a file after every other one.
type lateFile struct {
	codeGenerator
	result *GenerateResult
	name   string
}

func (l lateFile) generateSecurityHelpers() {
	l.codeGenerator.generateSecurityHelpers()
	l.result.Files = append(l.result.Files, GeneratedFile{Name: l.name})
}

// A name used twice is an error whichever file is added last.
func TestGeneratedFileNamesAreCheckedLast(t *testing.T) {
	for version, spec := range securityFileSpecs {
		t.Run(version, func(t *testing.T) {
			parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
			require.NoError(t, err)
			g := New()
			g.GenerateClient, g.GenerateOAuth2Flows = true, true
			run := func(name string) error {
				result := &GenerateResult{PackageName: "api"}
				var cg codeGenerator
				if doc, ok := parsed.OAS2Document(); ok {
					cg = newOAS2CodeGenerator(g, doc, nil, result)
				} else if doc, ok := parsed.OAS3Document(); ok {
					cg = newOAS3CodeGenerator(g, doc, nil, result)
				}
				return g.generateFiles(lateFile{cg, result, name}, result)
			}
			require.NoError(t, run("late.go"))
			require.EqualError(t, run("oauth2_My_auth.go"),
				"generator: two generated files would be written as one: oauth2_my_auth.go and oauth2_My_auth.go")
		})
	}
}
