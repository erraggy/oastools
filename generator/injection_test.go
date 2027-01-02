package generator

import (
	"encoding/json"
	"go/ast"
	goparser "go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// hostile is planted in one spec string at a time. It carries a backtick (ends
// a raw string tag), a double quote and a `+ call +` (ends an interpreted
// literal), and a newline followed by a declaration (ends a // comment).
// Wherever the generator mishandles it, a Pwned identifier shows up as code.
func hostile(site string) string {
	return "a`\"+Pwned" + site + "()+\"\nfunc Pwned" + site + "() {}\n//"
}

// hostileWithoutBraces is hostile with a declaration that has no braces, for a
// path parameter's name under the chi router, which is refused with a "{" in it.
func hostileWithoutBraces(site string) string {
	return "a`\"+Pwned" + site + "()+\"\nvar Pwned" + site + " = 0\n//"
}

type injectionSites struct {
	at string
	// value makes the hostile value of a site.
	value func(site string) string
}

func (s injectionSites) v(site, benign string) string {
	if s.at == site {
		h := s.value(strings.NewReplacer(".", "", "-", "").Replace(site))
		if strings.HasPrefix(benign, "/") {
			// A path must start with a slash or the whole document is refused
			// and the site is never reached.
			return "/" + h
		}
		return h
	}
	return benign
}

// injectionSpec returns an OpenAPI document touching every string a generator
// could copy into output, with the hostile value at site only.
func injectionSpec(site string) map[string]any {
	return injectionSpecWith(site, hostile)
}

// injectionSpecWith is injectionSpec with the hostile value that value makes.
func injectionSpecWith(site string, value func(site string) string) map[string]any {
	s := injectionSites{at: site, value: value}
	v := s.v
	petRef := map[string]any{"$ref": "#/components/schemas/" + v("schema.name", "Pet")}
	pathParam := v("param.path.name", "id")
	// Typed parameters take different branches in the router and binder, each
	// with its own generated error message.
	intName, numName, boolName := v("param.path.int.name", "pi"), v("param.path.num.name", "pn"), v("param.path.bool.name", "pb")
	typed := func(name, in, typ string) map[string]any {
		p := map[string]any{"name": name, "in": in, "schema": map[string]any{"type": typ}}
		if in == "path" {
			p["required"] = true
		}
		return p
	}
	pathParams := func() []any {
		return []any{
			map[string]any{"name": pathParam, "in": "path", "required": true, "description": v("param.path.desc", "d"), "schema": map[string]any{"type": "string"}},
			typed(intName, "path", "integer"), typed(numName, "path", "number"), typed(boolName, "path", "boolean"),
		}
	}
	secName := v("sec.name", "ApiKey")
	return map[string]any{
		"openapi": "3.0.3",
		"info": map[string]any{
			"title": v("info.title", "T"), "description": v("info.description", "d"), "version": v("info.version", "1"),
			"termsOfService": v("info.tos", "https://example.com/tos"),
			"contact":        map[string]any{"name": v("info.contact.name", "n"), "url": v("info.contact.url", "https://e.com"), "email": v("info.contact.email", "a@b.c")},
			"license":        map[string]any{"name": v("info.license.name", "MIT"), "url": v("info.license.url", "https://e.com/l")},
		},
		"servers": []any{map[string]any{
			"url": v("server.url", "https://{env}.example.com"), "description": v("server.desc", "d"),
			"variables": map[string]any{"env": map[string]any{"default": v("server.var.default", "prod"), enumKey: []any{v("server.var.enum", "prod")}, "description": v("server.var.desc", "d")}},
		}},
		"tags": []any{map[string]any{"name": v("tag.name", "pets"), "description": v("tag.desc", "d")}},
		"paths": map[string]any{
			v("path.literal", "/pets") + "/{" + pathParam + "}/{" + intName + "}/{" + numName + "}/{" + boolName + "}": map[string]any{
				// A path item's parameters, inline and referenced, reach the code of
				// every operation under it.
				"parameters": []any{
					typed(v("param.item.header.name", "X-Item"), "header", "integer"),
					map[string]any{"$ref": "#/components/parameters/Query"},
					map[string]any{"$ref": "#/components/parameters/Header"},
				},
				"get": map[string]any{
					"operationId": v("op.id", "getPet"), "summary": v("op.summary", "s"), "description": v("op.desc", "d"),
					"tags": []any{v("tag.name", "pets")},
					"parameters": append(pathParams(),
						typed(v("param.query.int.name", "qi"), "query", "integer"),
						typed(v("param.header.int.name", "X-Int"), "header", "integer"),
						typed(v("param.cookie.int.name", "ci"), "cookie", "integer"),
						map[string]any{"name": v("param.query.name", "limit"), "in": "query", "description": v("param.query.desc", "d"), "schema": map[string]any{"type": "string", enumKey: []any{v("param.query.enum", "a"), "b"}, "default": v("param.query.default", "a")}},
						map[string]any{"name": v("param.header.name", "X-Trace"), "in": "header", "schema": map[string]any{"type": "string"}},
						map[string]any{"name": v("param.cookie.name", "sid"), "in": "cookie", "schema": map[string]any{"type": "string"}},
					),
					"security": []any{map[string]any{secName: []any{v("sec.req.scope", "read")}}},
					"responses": map[string]any{
						"200": map[string]any{
							"description": v("resp.desc", "ok"),
							"headers":     map[string]any{v("resp.header.name", "X-Rate"): map[string]any{"description": v("resp.header.desc", "d"), "schema": map[string]any{"type": "string"}}},
							"content":     map[string]any{v("resp.media", "application/json"): map[string]any{"schema": petRef}},
						},
						"default": map[string]any{"description": v("resp.default.desc", "err")},
					},
				},
				"put": map[string]any{
					"operationId": "putPet",
					"parameters":  pathParams(),
					"requestBody": map[string]any{"description": v("req.desc", "d"), "required": true, "content": map[string]any{v("req.media", "application/json"): map[string]any{"schema": petRef}}},
					"responses":   map[string]any{"204": map[string]any{"description": "none"}},
				},
			},
		},
		"components": map[string]any{
			"parameters": map[string]any{
				"Query":  map[string]any{"name": v("param.component.query.name", "shared"), "in": "query", "description": v("param.component.query.desc", "d"), "schema": map[string]any{"type": "string"}},
				"Header": map[string]any{"name": v("param.component.header.name", "X-Shared"), "in": "header", "schema": map[string]any{"type": "string"}},
			},
			"schemas": map[string]any{
				v("schema.name", "Pet"): map[string]any{
					"type": "object", "description": v("schema.desc", "d"), "title": v("schema.title", "t"),
					"required": []any{v("prop.name", "name")},
					"properties": map[string]any{
						v("prop.name", "name"): map[string]any{"type": "string", "description": v("prop.desc", "d"), "pattern": v("prop.pattern", "^a$"), "format": v("prop.format", "uuid"), "default": v("prop.default", "a"), "example": v("prop.example", "a"), enumKey: []any{v("prop.enum", "a"), "b"}},
						"tags":                 map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
						"extra":                map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}},
					},
					v("ext.name", "x-foo"): v("ext.value", "bar"),
				},
				v("enum.schema.name", "Status"): map[string]any{"type": "string", enumKey: []any{v("enum.value", "active"), "gone"}, "description": v("enum.desc", "d")},
				"Cat":                           map[string]any{"type": "object", "properties": map[string]any{v("disc.prop", "kind"): map[string]any{"type": "string"}}},
				"Dog":                           map[string]any{"type": "object", "properties": map[string]any{v("disc.prop", "kind"): map[string]any{"type": "string"}}},
				"Animal": map[string]any{
					"oneOf":         []any{map[string]any{"$ref": "#/components/schemas/Cat"}, map[string]any{"$ref": "#/components/schemas/Dog"}},
					"discriminator": map[string]any{"propertyName": v("disc.prop", "kind"), "mapping": map[string]any{v("disc.map.key", "cat"): "#/components/schemas/Cat", "dog": "#/components/schemas/Dog"}},
				},
				// Values a discriminating property lists name the variant: one of a
				// component, one of an inline variant, and one two variants share.
				"Ant": map[string]any{"type": "object", "properties": map[string]any{"kind": map[string]any{"type": "string", enumKey: []any{v("disc.enum", "ant"), v("disc.shared", "both")}}}},
				"Bee": map[string]any{"type": "object", "properties": map[string]any{"kind": map[string]any{"type": "string", enumKey: []any{"bee", v("disc.shared", "both")}}}},
				"Bug": map[string]any{
					"oneOf": []any{
						map[string]any{"$ref": "#/components/schemas/Ant"}, map[string]any{"$ref": "#/components/schemas/Bee"},
						map[string]any{"type": "object", "properties": map[string]any{"kind": map[string]any{"type": "string", enumKey: []any{v("disc.inline.enum", "fly")}}}},
					},
					"discriminator": map[string]any{"propertyName": "kind"},
				},
				"Both": map[string]any{"allOf": []any{map[string]any{"$ref": "#/components/schemas/Cat"}, map[string]any{"type": "object", "properties": map[string]any{"z": map[string]any{"type": "string"}}}}},
			},
			"securitySchemes": map[string]any{
				secName:  map[string]any{"type": "apiKey", "in": "header", "name": v("sec.apikey.name", "X-API-Key"), "description": v("sec.desc", "d")},
				"Bearer": map[string]any{"type": "http", "scheme": "bearer", "bearerFormat": v("sec.bearer.format", "JWT")},
				"OAuth": map[string]any{"type": "oauth2", "flows": map[string]any{"authorizationCode": map[string]any{
					"authorizationUrl": v("sec.authurl", "https://a.example/auth"), "tokenUrl": v("sec.tokenurl", "https://a.example/token"), "refreshUrl": v("sec.refreshurl", "https://a.example/refresh"),
					"scopes": map[string]any{v("sec.scope", "read"): v("sec.scope.desc", "d")},
				}}},
				"Oidc": map[string]any{"type": "openIdConnect", "openIdConnectUrl": v("sec.oidc.url", "https://a.example/.well-known/openid-configuration")},
			},
		},
	}
}

var injectionSiteNames = []string{
	"info.title", "info.description", "info.version", "info.tos", "info.contact.name", "info.contact.url", "info.contact.email", "info.license.name", "info.license.url",
	"server.url", "server.desc", "server.var.default", "server.var.enum", "server.var.desc", "tag.name", "tag.desc",
	"path.literal", "param.path.name", "param.path.desc", "op.id", "op.summary", "op.desc",
	"param.path.int.name", "param.path.num.name", "param.path.bool.name", "param.query.int.name", "param.header.int.name", "param.cookie.int.name",
	"param.query.name", "param.query.desc", "param.query.enum", "param.query.default", "param.header.name", "param.cookie.name",
	"param.item.header.name", "param.component.query.name", "param.component.query.desc", "param.component.header.name",
	"sec.req.scope", "resp.desc", "resp.header.name", "resp.header.desc", "resp.media", "resp.default.desc", "req.desc", "req.media",
	"schema.name", "schema.desc", "schema.title", "prop.name", "prop.desc", "prop.pattern", "prop.format", "prop.default", "prop.example", "prop.enum",
	"ext.name", "ext.value", "enum.schema.name", "enum.value", "enum.desc", "disc.prop", "disc.map.key", "disc.enum", "disc.shared", "disc.inline.enum",
	"sec.name", "sec.apikey.name", "sec.desc", "sec.bearer.format", "sec.authurl", "sec.tokenurl", "sec.refreshurl", "sec.scope", "sec.scope.desc", "sec.oidc.url",
}

// refusedSites are the sites whose hostile value is a name the generator
// refuses outright (see rejectUnrepresentableNames). Every other site must
// generate, so that its output is actually checked.
var refusedSites = map[string]bool{
	"prop.name": true, "disc.prop": true, "param.query.name": true, "param.query.int.name": true,
	"param.component.query.name": true,
}

// refusedChiSites are the sites whose hostile value the chi router refuses,
// since it puts a "{" into a parameter of a path (see rejectChiRoutes). Each is
// generated with hostileWithoutBraces instead, so that its output is checked.
var refusedChiSites = map[string]bool{
	"param.path.name": true, "param.path.int.name": true, "param.path.num.name": true, "param.path.bool.name": true,
}

var pwnedIdent = regexp.MustCompile(`^Pwned`)

// assertNoInjection parses every generated Go file and fails if the output
// does not parse or contains an identifier the hostile value could only have
// introduced as code.
func assertNoInjection(t *testing.T, result *GenerateResult) {
	t.Helper()
	fset := token.NewFileSet()
	for _, f := range result.Files {
		if !strings.HasSuffix(f.Name, ".go") {
			continue
		}
		af, err := goparser.ParseFile(fset, f.Name, f.Content, goparser.ParseComments)
		if !assert.NoError(t, err, "%s does not parse", f.Name) {
			continue
		}
		ast.Inspect(af, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok && pwnedIdent.MatchString(id.Name) {
				assert.Fail(t, "injected code", "%s: identifier %s at %s", f.Name, id.Name, fset.Position(id.Pos()))
			}
			return true
		})
	}
}

func generateAll(t *testing.T, doc map[string]any, router string) *GenerateResult {
	t.Helper()
	result, err := generateAllErr(t, doc, router)
	require.NoError(t, err)
	return result
}

// generateAllErr is generateAll that hands back the generator's refusal.
func generateAllErr(t *testing.T, doc map[string]any, router string) (*GenerateResult, error) {
	t.Helper()
	data, err := json.Marshal(doc)
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "spec.json")
	require.NoError(t, os.WriteFile(path, data, 0o600))

	return GenerateWithOptions(
		WithFilePath(path), WithPackageName("api"),
		WithTypes(true), WithClient(true), WithServer(true), WithServerAll(), WithServerRouter(router),
		WithSecurity(true), WithOAuth2Flows(true), WithCredentialMgmt(true), WithSecurityEnforce(true), WithOIDCDiscovery(true),
		WithReadme(true), WithServerEmbedSpec(true),
	)
}

func TestGeneratedCodeCannotBeInjected(t *testing.T) {
	for _, router := range []string{"stdlib", "chi"} {
		for _, site := range injectionSiteNames {
			t.Run(router+"/"+site, func(t *testing.T) {
				result, err := generateAllErr(t, injectionSpec(site), router)
				if refusedSites[site] {
					require.Error(t, err, "the generator must refuse this name")
					assert.Contains(t, err.Error(), "struct tag")
					return
				}
				if router == "chi" && refusedChiSites[site] {
					require.Error(t, err, "the chi router must refuse this path")
					assert.Contains(t, err.Error(), "a chi router reads a path otherwise than the document does")
					result, err = generateAllErr(t, injectionSpecWith(site, hostileWithoutBraces), router)
				}
				// Any other refusal is a failure: a site the generator refuses
				// is a site this test never reaches, which is how a gap hid.
				require.NoError(t, err, "an unexpected refusal means this site is not being tested")
				assertNoInjection(t, result)
			})
		}
	}
}

// The unmodified document must generate cleanly, so a failure above is the
// payload and not the harness.
func TestInjectionSpecBaselineGenerates(t *testing.T) {
	result := generateAll(t, injectionSpec(""), "stdlib")
	require.NotNil(t, result)
	require.NotEmpty(t, result.Files)
	assertNoInjection(t, result)
}
