package converter

import (
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"

	"github.com/erraggy/oastools/internal/serverurl"
	"github.com/erraggy/oastools/parser"
)

func oas2Of(t *testing.T, result *ConversionResult) *parser.OAS2Document {
	t.Helper()
	doc, ok := result.Document.(*parser.OAS2Document)
	require.True(t, ok)
	return doc
}

func oas3Of(t *testing.T, result *ConversionResult) *parser.OAS3Document {
	t.Helper()
	doc, ok := result.Document.(*parser.OAS3Document)
	require.True(t, ok)
	return doc
}

// With neither a host nor a basePath, the API is served at the root of where the
// document is. OAS 3.x says the same by leaving servers out, so nothing is made up
// that a conversion back would then keep (#833).
func TestOAS2WithoutAddressHasNoServers(t *testing.T) {
	const spec = `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /pets:
    get:
      responses: {"200": {description: ok}}
`
	for _, version := range []string{"3.0.3", "3.1.0", "3.2.0"} {
		t.Run(version, func(t *testing.T) {
			there := convertSpec(t, spec, version)
			assert.Nil(t, oas3Of(t, there).Servers)
			requireIssue(t, there, "servers", SeverityInfo, "No host specified")

			written, err := yaml.Marshal(there.Document)
			require.NoError(t, err)
			assert.NotContains(t, string(written), "servers")

			back := oas2Of(t, convertSpec(t, string(written), "2.0"))
			assert.Empty(t, back.Host)
			assert.Empty(t, back.BasePath)
			assert.Empty(t, back.Schemes)
			assert.NotContains(t, back.Extra, "x-servers")
		})
	}
}

// A basePath the document wrote is said by a server, also when it is the root.
func TestOAS2BasePathWithoutHostIsAServer(t *testing.T) {
	for _, basePath := range []string{"/", "/v1"} {
		t.Run(basePath, func(t *testing.T) {
			result := convertSpec(t, `
swagger: "2.0"
info: {title: t, version: "1"}
basePath: `+basePath+`
paths: {}
`, "3.0.3")
			servers := oas3Of(t, result).Servers
			require.Len(t, servers, 1)
			assert.Equal(t, basePath, servers[0].URL)
		})
	}
}

func TestOAS3ServersToOAS2(t *testing.T) {
	tests := []struct {
		name        string
		spec        string
		wantHost    string
		wantBase    string
		wantSchemes []string
		// wantIssues maps a path to a fragment of a message reported there.
		wantIssues map[string]string
		// quiet lists paths nothing may be reported at.
		quiet []string
	}{
		{
			name: "one server",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "https://api.example.com/v1"}]
paths: {}
`,
			wantHost:    "api.example.com",
			wantBase:    "/v1",
			wantSchemes: []string{"https"},
			quiet:       []string{"servers", "servers[0]"},
		},
		{
			name: "a variable takes its default",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers:
  - url: "https://{region}.example.com:{port}/{version}"
    variables:
      region: {default: eu, enum: [eu, us, ap]}
      port: {default: "8443"}
      version: {default: v2}
      unused: {default: x, enum: [x, y]}
paths: {}
`,
			wantHost:    "eu.example.com:8443",
			wantBase:    "/v2",
			wantSchemes: []string{"https"},
			wantIssues: map[string]string{
				"servers[0].variables.region":  "default 'eu'",
				"servers[0].variables.port":    "default '8443'",
				"servers[0].variables.version": "default 'v2'",
			},
			quiet: []string{"servers[0].variables.unused"},
		},
		{
			name: "a variable may hold the scheme",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers:
  - url: "{scheme}://api.example.com"
    variables:
      scheme: {default: https, enum: [https, http]}
paths: {}
`,
			wantHost:    "api.example.com",
			wantBase:    "/",
			wantSchemes: []string{"https"},
		},
		{
			name: "a variable with no default leaves the address out",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers:
  - url: "https://{region}.example.com/{version}"
    variables:
      version: {default: v1}
paths: {}
`,
			wantIssues: map[string]string{"servers[0]": "region"},
			quiet:      []string{"servers[0].variables.version"},
		},
		{
			name: "a server after one that gave no address is not at it",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers:
  - url: "https://{region}.example.com"
  - url: "https://api.example.com"
paths: {}
`,
			wantIssues: map[string]string{"servers": "servers[1]"},
		},
		{
			name: "no servers",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
`,
			quiet: []string{"servers"},
		},
		{
			name: "a path alone",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "/v1"}]
paths: {}
`,
			wantBase: "/v1",
		},
		{
			name: "a path relative to the document",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "v1"}]
paths: {}
`,
			wantIssues: map[string]string{"servers[0]": "relative"},
		},
		{
			name: "a scheme OAS 2.0 does not define",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "grpc://api.example.com/v1"}]
paths: {}
`,
			wantHost:   "api.example.com",
			wantBase:   "/v1",
			wantIssues: map[string]string{"servers[0]": "grpc"},
		},
		{
			name: "a scheme in capitals",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "HTTPS://api.example.com/v1"}]
paths: {}
`,
			wantHost:    "api.example.com",
			wantBase:    "/v1",
			wantSchemes: []string{"https"},
		},
		{
			name: "a URL that cannot be read",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "https://exa mple.com/v1"}]
paths: {}
`,
			wantIssues: map[string]string{"servers[0]": "cannot be read"},
		},
		{
			name: "a port and no host",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "https://:8080/v1"}]
paths: {}
`,
			wantBase:    "/v1",
			wantSchemes: []string{"https"},
			wantIssues:  map[string]string{"servers[0]": "names a port and no host"},
		},
		{
			name: "userinfo, a query and a fragment",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "https://user@api.example.com/v1?a=b#c"}]
paths: {}
`,
			wantHost:    "api.example.com",
			wantBase:    "/v1",
			wantSchemes: []string{"https"},
			wantIssues:  map[string]string{"servers[0]": "userinfo, a query or a fragment"},
		},
		{
			name: "a default that holds a query",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers:
  - url: "https://api.example.com/{v}"
    variables:
      v: {default: "v1?a=b"}
paths: {}
`,
			wantHost:    "api.example.com",
			wantBase:    "/v1",
			wantSchemes: []string{"https"},
			wantIssues:  map[string]string{"servers[0]": "userinfo, a query or a fragment"},
		},
		{
			name: "the variables of a server that adds a scheme",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers:
  - url: "https://api.example.com/v1"
  - url: "http://{name}.example.com/v1"
    variables:
      name: {default: api, enum: [api, staging]}
  - url: "https://{name}.example.com/v2"
    variables:
      name: {default: api, enum: [api, staging]}
paths: {}
`,
			wantHost:    "api.example.com",
			wantBase:    "/v1",
			wantSchemes: []string{"https", "http"},
			wantIssues:  map[string]string{"servers[1].variables.name": "default 'api'", "servers": "servers[2]"},
			quiet:       []string{"servers[2].variables.name"},
		},
		{
			name: "the path keeps its encoding",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "https://api.example.com/a%20b"}]
paths: {}
`,
			wantHost:    "api.example.com",
			wantBase:    "/a%20b",
			wantSchemes: []string{"https"},
		},
		{
			name: "servers that differ by scheme are the schemes",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers:
  - url: "https://api.example.com/v1"
  - url: "http://api.example.com/v1"
  - url: "https://api.example.com/v1"
paths: {}
`,
			wantHost:    "api.example.com",
			wantBase:    "/v1",
			wantSchemes: []string{"https", "http"},
			quiet:       []string{"servers"},
		},
		{
			name: "a server with no scheme is not one more scheme",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers:
  - url: "//api.example.com/v1"
  - url: "https://api.example.com/v1"
paths: {}
`,
			wantHost:   "api.example.com",
			wantBase:   "/v1",
			wantIssues: map[string]string{"servers": "servers[1]"},
		},
		{
			name: "two paths relative to the document",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers:
  - url: "v1"
  - url: "v2"
paths: {}
`,
			wantIssues: map[string]string{"servers[0]": "relative", "servers": "servers[1]"},
		},
		{
			name: "the same path twice",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers:
  - url: "/v1"
  - url: "/v1"
paths: {}
`,
			wantBase: "/v1",
			quiet:    []string{"servers"},
		},
		{
			name: "a server elsewhere is reported",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers:
  - url: "https://api.example.com/v1"
  - url: "http://api.example.com/v1"
  - url: "https://staging.example.com/v1"
  - url: "https://api.example.com/v2"
paths: {}
`,
			wantHost:    "api.example.com",
			wantBase:    "/v1",
			wantSchemes: []string{"https", "http"},
			wantIssues:  map[string]string{"servers": "servers[2], servers[3]"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := convertSpec(t, tt.spec, "2.0")
			doc := oas2Of(t, result)

			assert.Equal(t, tt.wantHost, doc.Host)
			assert.Equal(t, tt.wantBase, doc.BasePath)
			assert.Equal(t, tt.wantSchemes, doc.Schemes)
			_, kept := doc.Extra[extServers]
			assert.Equal(t, strings.Contains(tt.spec, "\nservers:"), kept, "the list is kept when there is one")
			for path, fragment := range tt.wantIssues {
				requireIssue(t, result, path, SeverityWarning, fragment)
			}
			for _, path := range tt.quiet {
				assert.Empty(t, issuesAt(result, path), "at %s", path)
			}
		})
	}
}

// The values a variable offered beyond its default are named, since OAS 2.0
// cannot offer them.
func TestServerVariableReportNamesTheValuesLost(t *testing.T) {
	result := convertSpec(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
servers:
  - url: "https://{region}.example.com/{version}"
    variables:
      region: {default: eu, enum: [eu, us, ap]}
      version: {default: v2}
paths: {}
`, "2.0")

	var region, version ConversionIssue
	for _, issue := range result.Issues {
		switch issue.Path {
		case "servers[0].variables.region":
			region = issue
		case "servers[0].variables.version":
			version = issue
		}
	}
	assert.Equal(t, SeverityWarning, region.Severity)
	assert.Contains(t, region.Context, "us, ap")
	assert.NotContains(t, region.Context, "eu,")
	assert.Equal(t, SeverityWarning, version.Severity)
	assert.NotEmpty(t, version.Context)
	assert.NotContains(t, version.Context, "no longer offered")
}

// What OAS 2.0 cannot say about a servers list survives a conversion there and
// back, at each of the three places a list may be written.
func TestServersSurviveARoundTripThroughOAS2(t *testing.T) {
	const spec = `
openapi: 3.0.3
info: {title: t, version: "1"}
servers:
  - url: "https://{region}.example.com/{version}"
    description: Production
    x-internal: false
    variables:
      region:
        default: eu
        enum: [eu, us]
        description: Where the data lives
        x-rank: first
      version: {default: v2, enum: []}
  - url: "https://staging.example.com"
paths:
  /files:
    servers: [{url: "https://files.example.com/v3", description: Files}]
    get:
      servers: [{url: "https://other.example.com/v2"}, {url: "/local"}]
      responses: {"200": {description: ok}}
    put:
      servers: [{url: "http://eu.example.com/v2", description: Plain}]
      responses: {"200": {description: ok}}
`
	source := convertSpec(t, spec, "3.0.3")
	there := convertSpec(t, spec, "2.0")

	written, err := yaml.Marshal(there.Document)
	require.NoError(t, err)
	assert.Contains(t, string(written), "x-servers:")
	back := convertSpec(t, string(written), "3.0.3")

	want, got := oas3Of(t, source), oas3Of(t, back)
	assert.Equal(t, want.Servers, got.Servers)
	assert.Equal(t, want.Paths["/files"].Servers, got.Paths["/files"].Servers)
	assert.Equal(t, want.Paths["/files"].Get.Servers, got.Paths["/files"].Get.Servers)
	// Its schemes say all of this one, and the list kept beside them is still what
	// is read.
	assert.Equal(t, []string{"http"}, oas2Of(t, there).Paths["/files"].Put.Schemes)
	assert.Equal(t, want.Paths["/files"].Put.Servers, got.Paths["/files"].Put.Servers)

	assert.NotContains(t, got.Extra, "x-servers")
	assert.NotContains(t, got.Paths["/files"].Extra, "x-servers")
	assert.NotContains(t, got.Paths["/files"].Get.Extra, "x-servers")

	// The same holds without writing the document out in between.
	parsed := parser.ParseResult{Document: there.Document, Version: "2.0", OASVersion: parser.OASVersion20}
	direct, err := New().ConvertParsed(parsed, "3.0.3")
	require.NoError(t, err)
	assert.Equal(t, want.Servers, oas3Of(t, direct).Servers)
}

// The list kept in the OAS 2.0 document is a copy, so changing the converted
// document leaves the source alone.
func TestKeptServersShareNothingWithTheSource(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`
openapi: 3.0.3
info: {title: t, version: "1"}
servers:
  - url: "https://api.example.com/{v}"
    x-tags: [a, b]
    variables:
      v: {default: a, x-notes: [c, d]}
paths: {}
`)))
	require.NoError(t, err)
	result, err := New().ConvertParsed(*parsed, "2.0")
	require.NoError(t, err)

	kept := oas2Of(t, result).Extra["x-servers"].([]any)[0].(map[string]any)
	kept["x-tags"].([]any)[0] = "changed"
	kept["variables"].(map[string]any)["v"].(map[string]any)["x-notes"].([]any)[0] = "changed"

	source, _ := parsed.OAS3Document()
	assert.Equal(t, []any{"a", "b"}, source.Servers[0].Extra["x-tags"])
	assert.Equal(t, []any{"c", "d"}, source.Servers[0].Variables["v"].Extra["x-notes"])
}

// A variable the source wrote no default for is kept without one, so reading the
// list back does not give it an empty default.
func TestKeptVariableWithoutDefaultHasNone(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`
openapi: 3.0.3
info: {title: t, version: "1"}
servers:
  - url: "https://api.example.com"
    variables:
      unused: {enum: [a]}
paths: {}
`)))
	require.NoError(t, err)
	result, err := New().ConvertParsed(*parsed, "2.0")
	require.NoError(t, err)

	kept := oas2Of(t, result).Extra["x-servers"].([]any)[0].(map[string]any)
	assert.Equal(t, map[string]any{"enum": []any{"a"}}, kept["variables"].(map[string]any)["unused"])
}

// Every field of a Server Object and of a Server Variable Object is kept under
// x-servers and read back. A field added to either type fails here until both
// directions carry it.
func TestKeptServersCarryEveryField(t *testing.T) {
	fill := func(v reflect.Value) {
		for i := range v.NumField() {
			field, tag := v.Field(i), v.Type().Field(i).Tag.Get("json")
			if tag == "-" {
				continue
			}
			switch field.Kind() {
			case reflect.String:
				field.SetString("value of " + v.Type().Field(i).Name)
			case reflect.Slice:
				field.Set(reflect.ValueOf([]string{"value of " + v.Type().Field(i).Name}))
			case reflect.Map:
				// Variables, filled by the caller.
			default:
				require.Fail(t, "a field this test cannot fill", v.Type().Field(i).Name)
			}
		}
	}
	var variable parser.ServerVariable
	fill(reflect.ValueOf(&variable).Elem())
	variable.Extra = map[string]any{"x-v": "kept"}
	server := &parser.Server{}
	fill(reflect.ValueOf(server).Elem())
	server.Variables = map[string]parser.ServerVariable{"v": variable}
	server.Extra = map[string]any{"x-s": "kept"}

	extra := map[string]any{}
	keepServers(&extra, []*parser.Server{nil, server})
	restored, ok := serverurl.FromExtension(extra[extServers])

	require.True(t, ok)
	assert.Equal(t, []*parser.Server{server}, restored)
}

// Only a list of Server Objects is read as the servers. Anything else under the
// name is left where it is and reported, but for an empty list, which says
// nothing to report.
func TestServersAreNotRestoredFromSomethingElse(t *testing.T) {
	tests := []struct {
		name  string
		spec  string
		quiet bool
	}{
		{
			name: "not a list",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
host: api.example.com
basePath: /v1
schemes: [https]
x-servers: {url: "https://a.example.com"}
paths: {}
`,
		},
		{
			name: "an empty list",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
host: api.example.com
basePath: /v1
schemes: [https]
x-servers: []
paths: {}
`,
			quiet: true,
		},
		{
			name: "an entry not an object",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
host: api.example.com
basePath: /v1
schemes: [https]
x-servers: ["https://a.example.com"]
paths: {}
`,
		},
		{
			name: "no url",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
host: api.example.com
basePath: /v1
schemes: [https]
x-servers: [{description: d}]
paths: {}
`,
		},
		{
			name: "a url not a string",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
host: api.example.com
basePath: /v1
schemes: [https]
x-servers: [{url: 5}]
paths: {}
`,
		},
		{
			name: "a wrong description",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
host: api.example.com
basePath: /v1
schemes: [https]
x-servers: [{url: "https://a.example.com", description: [d]}]
paths: {}
`,
		},
		{
			name: "a wrong name",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
host: api.example.com
basePath: /v1
schemes: [https]
x-servers: [{url: "https://a.example.com", name: 5}]
paths: {}
`,
		},
		{
			name: "wrong variables",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
host: api.example.com
basePath: /v1
schemes: [https]
x-servers: [{url: "https://a.example.com", variables: [a]}]
paths: {}
`,
		},
		{
			name: "a wrong variable",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
host: api.example.com
basePath: /v1
schemes: [https]
x-servers: [{url: "https://a.example.com", variables: {a: b}}]
paths: {}
`,
		},
		{
			name: "a wrong variable text",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
host: api.example.com
basePath: /v1
schemes: [https]
x-servers: [{url: "https://a.example.com", variables: {a: {default: b, description: 5}}}]
paths: {}
`,
		},
		{
			name: "a wrong enum",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
host: api.example.com
basePath: /v1
schemes: [https]
x-servers: [{url: "https://a.example.com", variables: {a: {default: b, enum: [1]}}}]
paths: {}
`,
		},
		{
			name: "an enum not a list",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
host: api.example.com
basePath: /v1
schemes: [https]
x-servers: [{url: "https://a.example.com", variables: {a: {default: b, enum: c}}}]
paths: {}
`,
		},
		{
			name: "a wrong default",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
host: api.example.com
basePath: /v1
schemes: [https]
x-servers: [{url: "https://a.example.com", variables: {a: {default: 1}}}]
paths: {}
`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := convertSpec(t, tt.spec, "3.0.3")
			doc := oas3Of(t, result)

			require.Len(t, doc.Servers, 1)
			assert.Equal(t, "https://api.example.com/v1", doc.Servers[0].URL)
			assert.Contains(t, doc.Extra, "x-servers", "what was not read stays where it was")
			if tt.quiet {
				assert.Empty(t, issuesAt(result, "x-servers"))
			} else {
				requireIssue(t, result, "x-servers", SeverityWarning, "not a list of Server Objects")
			}
		})
	}
}

// A variable the kept list wrote no default for is read back as having none.
func TestRestoredVariableWithoutDefaultHasNone(t *testing.T) {
	result := convertSpec(t, `
swagger: "2.0"
info: {title: t, version: "1"}
x-servers: [{url: "https://{a}.example.com", variables: {a: {enum: [b]}}}]
paths: {}
`, "3.0.3")

	servers := oas3Of(t, result).Servers
	require.Len(t, servers, 1)
	assert.False(t, servers[0].Variables["a"].HasDefault())
}

// A document whose host was edited after its servers were kept says two things.
// The list is what is read, and the report says so with a severity that tells
// the two cases apart.
func TestKeptServersThatDisagreeWithTheHostAreReported(t *testing.T) {
	tests := []struct {
		name     string
		spec     string
		severity Severity
	}{
		{
			name: "the same address",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
host: api.example.com
basePath: /v1
schemes: [https, http]
x-servers: [{url: "https://api.example.com/v1"}, {url: "http://api.example.com/v1"}]
paths: {}
`,
			severity: SeverityInfo,
		},
		{
			name: "an absent basePath is the root",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
host: api.example.com
schemes: [https, http]
x-servers: [{url: "https://api.example.com"}, {url: "http://api.example.com"}]
paths: {}
`,
			severity: SeverityInfo,
		},
		{
			name: "another host",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
host: other.example.com
basePath: /v1
schemes: [https, http]
x-servers: [{url: "https://api.example.com/v1"}, {url: "http://api.example.com/v1"}]
paths: {}
`,
			severity: SeverityWarning,
		},
		{
			name: "another basePath",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
host: api.example.com
basePath: /v2
schemes: [https, http]
x-servers: [{url: "https://api.example.com/v1"}, {url: "http://api.example.com/v1"}]
paths: {}
`,
			severity: SeverityWarning,
		},
		{
			name: "other schemes",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
host: api.example.com
basePath: /v1
schemes: [https]
x-servers: [{url: "https://api.example.com/v1"}, {url: "http://api.example.com/v1"}]
paths: {}
`,
			severity: SeverityWarning,
		},
		{
			name: "no address",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
x-servers: [{url: "https://api.example.com/v1"}, {url: "http://api.example.com/v1"}]
paths: {}
`,
			severity: SeverityWarning,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := convertSpec(t, tt.spec, "3.0.3")

			servers := oas3Of(t, result).Servers
			require.Len(t, servers, 2)
			assert.True(t, strings.HasPrefix(servers[0].URL, "https://api.example.com"))

			found := make([]Severity, 0, 1)
			for _, issue := range issuesAt(result, "x-servers") {
				found = append(found, issue.Severity)
			}
			assert.Equal(t, []Severity{tt.severity}, found)
		})
	}
}

// The report of a disagreement names what the list amounts to and what the
// document says, each as what it is.
func TestKeptServersDisagreementNamesBothSides(t *testing.T) {
	result := convertSpec(t, `
swagger: "2.0"
info: {title: t, version: "1"}
host: document.example.com
basePath: /written
schemes: [http]
x-servers: [{url: "wss://list.example.com/kept"}]
paths: {}
`, "3.0.3")

	issues := issuesAt(result, "x-servers")
	require.Len(t, issues, 1)
	assert.Equal(t, "Servers are read from x-servers, which differ from the address host, basePath and schemes give", issues[0].Message)
	assert.Contains(t, issues[0].Context, `amounts to host "list.example.com", basePath "/kept" and schemes [wss]`)
	assert.Contains(t, issues[0].Context, `says host "document.example.com", basePath "/written" and schemes [http]`)
}

// A list at another host is reported even when it names the document's
// schemes, since the address differs all the same.
func TestKeptServersAtAnotherHostWithTheSameSchemes(t *testing.T) {
	result := convertSpec(t, `
swagger: "2.0"
info: {title: t, version: "1"}
host: api.example.com
basePath: /v1
schemes: [https]
x-servers: [{url: "https://eu.example.com/v1"}]
paths: {}
`, "3.0.3")

	assert.Equal(t, []string{"Servers are read from x-servers, which differ from the address host, basePath and schemes give"},
		messagesAt(result, "x-servers"))
}

// A server name is an OAS 3.2 field, so a list read into an earlier version
// loses it.
func TestRestoredServerNameNeedsOAS32(t *testing.T) {
	const spec = `
swagger: "2.0"
info: {title: t, version: "1"}
host: api.example.com
x-servers: [{url: "https://api.example.com/", name: production}]
paths: {}
`
	earlier := convertSpec(t, spec, "3.1.0")
	assert.Empty(t, oas3Of(t, earlier).Servers[0].Name)
	assert.Contains(t, strings.Join(messagesAt(earlier, "x-servers[0].name"), "\n"), "3.2")

	later := convertSpec(t, spec, "3.2.0")
	assert.Equal(t, "production", oas3Of(t, later).Servers[0].Name)
	assert.Empty(t, issuesAt(later, "x-servers[0].name"))
}

// An extension of the source's own named x-servers gives way to its servers.
func TestSourceXServersExtensionIsReplaced(t *testing.T) {
	result := convertSpec(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "https://api.example.com"}]
x-servers: something else
paths: {}
`, "2.0")

	assert.Equal(t, []any{map[string]any{"url": "https://api.example.com"}}, oas2Of(t, result).Extra["x-servers"])
	assert.Contains(t, strings.Join(messagesAt(result, "x-servers"), "\n"), "replaced")

	below := convertSpec(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    x-servers: something else
    servers: [{url: "https://a.example.com"}]
    get:
      x-servers: something else
      servers: [{url: "https://b.example.com"}]
      responses: {"200": {description: ok}}
`, "2.0")
	for _, path := range []string{"paths./a.x-servers", "paths./a.get.x-servers"} {
		assert.Contains(t, strings.Join(messagesAt(below, path), "\n"), "replaced", "at %s", path)
	}
}

// An operation's schemes are the one part of the address OAS 2.0 lets it set, so
// its servers are written there only when they say nothing else, and reported
// otherwise. Servers that say what the document's do need neither.
func TestOperationServersBecomeSchemesOnlyWhenThatIsAllOfIt(t *testing.T) {
	tests := []struct {
		name        string
		spec        string
		wantSchemes []string
		wantIssues  int
	}{
		{
			name: "another scheme",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "https://api.example.com"}]
paths:
  /a:
    get:
      servers: [{url: "http://api.example.com"}]
      responses: {"200": {description: ok}}
`,
			wantSchemes: []string{"http"},
			wantIssues:  0,
		},
		{
			name: "two schemes",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "https://api.example.com"}]
paths:
  /a:
    get:
      servers: [{url: "wss://api.example.com/"}, {url: "ws://api.example.com"}]
      responses: {"200": {description: ok}}
`,
			wantSchemes: []string{"wss", "ws"},
			wantIssues:  0,
		},
		{
			name: "the document's own address",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "https://api.example.com"}]
paths:
  /a:
    get:
      servers: [{url: "https://api.example.com"}]
      responses: {"200": {description: ok}}
`,
			wantSchemes: nil,
			wantIssues:  0,
		},
		{
			name: "no scheme, beside a document with one",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "https://api.example.com"}]
paths:
  /a:
    get:
      servers: [{url: "//api.example.com"}]
      responses: {"200": {description: ok}}
`,
			wantSchemes: nil,
			wantIssues:  1,
		},
		{
			name: "a scheme, beside a document with none",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "//api.example.com"}]
paths:
  /a:
    get:
      servers: [{url: "https://api.example.com"}]
      responses: {"200": {description: ok}}
`,
			wantSchemes: []string{"https"},
			wantIssues:  0,
		},
		{
			name: "another host",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "https://api.example.com"}]
paths:
  /a:
    get:
      servers: [{url: "http://other.example.com"}]
      responses: {"200": {description: ok}}
`,
			wantSchemes: nil,
			wantIssues:  1,
		},
		{
			name: "another path",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "https://api.example.com"}]
paths:
  /a:
    get:
      servers: [{url: "http://api.example.com/v2"}]
      responses: {"200": {description: ok}}
`,
			wantSchemes: nil,
			wantIssues:  1,
		},
		{
			name: "one of them elsewhere",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "https://api.example.com"}]
paths:
  /a:
    get:
      servers: [{url: "http://api.example.com"}, {url: "http://other.example.com"}]
      responses: {"200": {description: ok}}
`,
			wantSchemes: nil,
			wantIssues:  1,
		},
		{
			name: "a scheme OAS 2.0 lacks",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "https://api.example.com"}]
paths:
  /a:
    get:
      servers: [{url: "grpc://api.example.com"}]
      responses: {"200": {description: ok}}
`,
			wantSchemes: nil,
			wantIssues:  1,
		},
		{
			name: "no address, beside a document with none",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      servers: [{url: "https://{region}.example.com"}]
      responses: {"200": {description: ok}}
`,
			wantSchemes: nil,
			wantIssues:  1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := convertSpec(t, tt.spec, "2.0")
			op := oas2Of(t, result).Paths["/a"].Get

			assert.Equal(t, tt.wantSchemes, op.Schemes)
			assert.Contains(t, op.Extra, "x-servers")
			issues := issuesAt(result, "paths./a.get.servers")
			require.Len(t, issues, tt.wantIssues)
			for _, issue := range issues {
				assert.Equal(t, SeverityWarning, issue.Severity)
				assert.Contains(t, issue.Message, "Operation servers")
				assert.Contains(t, issue.Context, "the operation is described")
			}
		})
	}
}

// OAS 2.0 names one address for the whole document, so servers written on a
// path item or an operation are reported and kept.
func TestPathItemAndOperationServersAreReportedAndKept(t *testing.T) {
	result := convertSpec(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "https://api.example.com"}]
paths:
  /a:
    servers: [{url: "https://pathitem.example.com"}]
    get:
      servers: [{url: "https://other.example.com/v2"}]
      responses: {"200": {description: ok}}
    post:
      responses: {"200": {description: ok}}
`, "2.0")
	doc := oas2Of(t, result)

	for path, extra := range map[string]map[string]any{
		"paths./a.servers":     doc.Paths["/a"].Extra,
		"paths./a.get.servers": doc.Paths["/a"].Get.Extra,
	} {
		issues := issuesAt(result, path)
		require.Len(t, issues, 1, "at %s", path)
		assert.Contains(t, issues[0].Message, "x-servers")
		assert.Equal(t, SeverityWarning, issues[0].Severity)
		assert.Contains(t, extra, "x-servers")
	}
	assert.Contains(t, issuesAt(result, "paths./a.servers")[0].Message, "Path item servers")
	assert.Contains(t, issuesAt(result, "paths./a.servers")[0].Context, "the path item is described")
	assert.Empty(t, issuesAt(result, "paths./a.post.servers"))
	assert.NotContains(t, doc.Paths["/a"].Post.Extra, "x-servers")
	assert.Equal(t, "api.example.com", doc.Host)
}

func TestOAS2AddressToServers(t *testing.T) {
	tests := []struct {
		name     string
		spec     string
		wantURLs []string
		// wantIssue is a fragment of a warning reported at "servers".
		wantIssue string
	}{
		{
			name: "a basePath with no host",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
basePath: /v1
paths: {}
`,
			wantURLs: []string{"/v1"},
		},
		{
			name: "schemes with no host",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
basePath: /v1
schemes: [https]
paths: {}
`,
			wantURLs:  []string{"/v1"},
			wantIssue: "schemes",
		},
		{
			name: "nothing",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
`,
			wantURLs: []string{},
		},
		{
			name: "one server for each scheme",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
host: api.example.com
basePath: /v1
schemes: [https, http]
paths: {}
`,
			wantURLs: []string{"https://api.example.com/v1", "http://api.example.com/v1"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := convertSpec(t, tt.spec, "3.0.3")

			servers := oas3Of(t, result).Servers
			urls := make([]string, 0, len(servers))
			for _, server := range servers {
				urls = append(urls, server.URL)
			}
			assert.Equal(t, tt.wantURLs, urls)
			if tt.wantIssue != "" {
				requireIssue(t, result, "servers", SeverityWarning, tt.wantIssue)
			} else {
				assert.NotContains(t, strings.Join(messagesAt(result, "servers"), "\n"), "schemes")
			}
		})
	}
}

// An OAS 2.0 operation may name schemes of its own, which OAS 3.x says with the
// operation's servers.
func TestOAS2OperationSchemesBecomeItsServers(t *testing.T) {
	t.Run("with a host", func(t *testing.T) {
		result := convertSpec(t, `
swagger: "2.0"
info: {title: t, version: "1"}
host: api.example.com
basePath: /v1
schemes: [https]
paths:
  /a:
    get:
      schemes: [wss, ws]
      responses: {"200": {description: ok}}
    post:
      responses: {"200": {description: ok}}
`, "3.0.3")
		item := oas3Of(t, result).Paths["/a"]

		urls := make([]string, 0, len(item.Get.Servers))
		for _, server := range item.Get.Servers {
			urls = append(urls, server.URL)
		}
		assert.Equal(t, []string{"wss://api.example.com/v1", "ws://api.example.com/v1"}, urls)
		assert.Nil(t, item.Post.Servers)
	})

	t.Run("without a host", func(t *testing.T) {
		result := convertSpec(t, `
swagger: "2.0"
info: {title: t, version: "1"}
basePath: /v1
paths:
  /a:
    get:
      schemes: [wss, ws]
      responses: {"200": {description: ok}}
`, "3.0.3")

		assert.Empty(t, oas3Of(t, result).Paths["/a"].Get.Servers)
		requireIssue(t, result, "paths./a.get.schemes", SeverityWarning, "host")
	})
}

// Operation schemes written from servers that differ from the document's only
// by scheme come back as those servers.
func TestOperationSchemesRoundTrip(t *testing.T) {
	const spec = `
swagger: "2.0"
info: {title: t, version: "1"}
host: api.example.com
basePath: /v1
schemes: [https]
paths:
  /a:
    get:
      schemes: [wss]
      responses: {"200": {description: ok}}
`
	there := convertSpec(t, spec, "3.0.3")
	written, err := yaml.Marshal(there.Document)
	require.NoError(t, err)
	back := convertSpec(t, string(written), "2.0")

	assert.Equal(t, []string{"wss"}, oas2Of(t, back).Paths["/a"].Get.Schemes)
	assert.Empty(t, issuesAt(back, "paths./a.get.servers"), "the schemes say all of it")
}

// OAS 2.0 defines basic as its one HTTP scheme, so any other has no definition
// that says what it is, and is reported as one that cannot be converted.
func TestHTTPSecuritySchemesToOAS2(t *testing.T) {
	result := convertSpec(t, `
openapi: 3.1.0
info: {title: t, version: "1"}
security: [{bearer: []}]
paths: {}
components:
  securitySchemes:
    basic: {type: http, scheme: Basic, description: b}
    bearer: {type: http, scheme: bearer, bearerFormat: JWT, description: d, x-kept: true}
    digest: {type: http, scheme: Digest}
    key: {type: apiKey, name: X-Key, in: query}
    mtls: {type: mutualTLS}
    oidc: {type: openIdConnect, openIdConnectUrl: "https://a.example.com/.well-known/openid-configuration"}
`, "2.0")
	definitions := oas2Of(t, result).SecurityDefinitions

	assert.Equal(t, &parser.SecurityScheme{Type: "basic", Description: "b"}, definitions["basic"])
	assert.Empty(t, issuesAt(result, "components.securitySchemes.basic"))
	assert.Equal(t, &parser.SecurityScheme{Type: "apiKey", Name: "X-Key", In: "query"}, definitions["key"])
	assert.Empty(t, issuesAt(result, "components.securitySchemes.key"))

	for _, name := range []string{"bearer", "digest", "mtls", "oidc"} {
		assert.NotContains(t, definitions, name)
		issues := issuesAt(result, "components.securitySchemes."+name)
		require.Len(t, issues, 1, "for %s", name)
		assert.Equal(t, SeverityCritical, issues[0].Severity)
		assert.Contains(t, issues[0].Message, "cannot be converted to OAS 2.0")
	}
	assert.Contains(t, issuesAt(result, "components.securitySchemes.bearer")[0].Message, "'bearer'")
	assert.Contains(t, issuesAt(result, "components.securitySchemes.digest")[0].Message, "'Digest'")
}

// Servers that say what the document's own say lose nothing, on a path item as
// on an operation, so nothing is reported and no schemes are written.
func TestOverridingServersThatSayWhatTheDocumentSays(t *testing.T) {
	result := convertSpec(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "https://api.example.com/v1"}, {url: "http://api.example.com/v1"}]
paths:
  /a:
    servers: [{url: "https://api.example.com/v1"}, {url: "http://api.example.com/v1"}]
    get:
      servers: [{url: "https://api.example.com/v1"}, {url: "http://api.example.com/v1"}]
      responses: {"200": {description: ok}}
  /b:
    servers: [{url: "http://api.example.com/v1"}]
    get:
      responses: {"200": {description: ok}}
`, "2.0")
	doc := oas2Of(t, result)

	assert.Empty(t, issuesAt(result, "paths./a.servers"))
	assert.Empty(t, issuesAt(result, "paths./a.get.servers"))
	assert.Nil(t, doc.Paths["/a"].Get.Schemes)
	assert.Contains(t, doc.Paths["/a"].Extra, "x-servers")
	assert.Contains(t, doc.Paths["/a"].Get.Extra, "x-servers")
	// A path item has no schemes to say a narrower list with.
	assert.Len(t, issuesAt(result, "paths./b.servers"), 1)
}

// An operation's variables are written at their defaults like the document's.
func TestOperationServerVariablesAreReported(t *testing.T) {
	result := convertSpec(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "https://api.example.com"}]
paths:
  /a:
    get:
      servers:
        - url: "http://{name}.example.com"
          variables:
            name: {default: api, enum: [api, staging]}
      responses: {"200": {description: ok}}
`, "2.0")

	assert.Equal(t, []string{"http"}, oas2Of(t, result).Paths["/a"].Get.Schemes)
	requireIssue(t, result, "paths./a.get.servers[0].variables.name", SeverityWarning, "default 'api'")
}

// A first server that gives no address is not said to be where one was taken from.
func TestServersAfterOneWithNoAddress(t *testing.T) {
	result := convertSpec(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "https://{region}.example.com"}, {url: "https://api.example.com"}]
paths: {}
`, "2.0")

	issues := issuesAt(result, "servers")
	require.Len(t, issues, 1)
	assert.Contains(t, issues[0].Context, "gives none")

	written := convertSpec(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "https://api.example.com"}, {url: "https://other.example.com"}]
paths: {}
`, "2.0")
	issues = issuesAt(written, "servers")
	require.Len(t, issues, 1)
	assert.NotContains(t, issues[0].Context, "gives none")
}

// An x-servers extension on an object with no servers is carried like any other,
// and since a conversion back reads it as the servers, that is reported.
func TestOwnXServersWithNoServersIsReported(t *testing.T) {
	result := convertSpec(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
x-servers: [{url: "https://mine.example.com"}]
paths:
  /a:
    x-servers: [{url: "https://mine.example.com"}]
    get:
      x-servers: [{url: "https://mine.example.com"}]
      responses: {"200": {description: ok}}
    post:
      x-other: true
      responses: {"200": {description: ok}}
`, "2.0")

	for _, path := range []string{"x-servers", "paths./a.x-servers", "paths./a.get.x-servers"} {
		requireIssue(t, result, path, SeverityWarning, "reads it as the servers")
	}
	assert.Empty(t, issuesAt(result, "paths./a.post.x-servers"))
	assert.Contains(t, oas2Of(t, result).Extra, "x-servers")
}

// An operation's schemes and the list kept beside them are written together, so
// schemes that say something else were edited, and the report says so.
func TestOperationSchemesThatDisagreeWithKeptServers(t *testing.T) {
	tests := []struct {
		name      string
		spec      string
		wantURL   string
		wantIssue bool
	}{
		{
			name: "the same",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
host: api.example.com
basePath: /v1
schemes: [https]
paths:
  /a:
    get:
      x-servers: [{url: "http://api.example.com/v1"}]
      schemes: [http]
      responses: {"200": {description: ok}}
`,
			wantURL:   "http://api.example.com/v1",
			wantIssue: false,
		},
		{
			name: "another scheme",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
host: api.example.com
basePath: /v1
schemes: [https]
paths:
  /a:
    get:
      x-servers: [{url: "https://api.example.com/v1"}]
      schemes: [http]
      responses: {"200": {description: ok}}
`,
			wantURL:   "https://api.example.com/v1",
			wantIssue: true,
		},
		{
			name: "another host",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
host: api.example.com
basePath: /v1
schemes: [https]
paths:
  /a:
    get:
      x-servers: [{url: "http://other.example.com/v1"}]
      schemes: [http]
      responses: {"200": {description: ok}}
`,
			wantURL:   "http://other.example.com/v1",
			wantIssue: true,
		},
		{
			name: "the same schemes at another host",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
host: api.example.com
basePath: /v1
schemes: [https]
paths:
  /a:
    get:
      x-servers: [{url: "http://eu.example.com/v1"}]
      schemes: [http]
      responses: {"200": {description: ok}}
`,
			wantURL:   "http://eu.example.com/v1",
			wantIssue: true,
		},
		{
			name: "no schemes",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
host: api.example.com
basePath: /v1
schemes: [https]
paths:
  /a:
    get:
      x-servers: [{url: "http://other.example.com/v1"}]
      responses: {"200": {description: ok}}
`,
			wantURL:   "http://other.example.com/v1",
			wantIssue: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := convertSpec(t, tt.spec, "3.0.3")
			op := oas3Of(t, result).Paths["/a"].Get

			require.Len(t, op.Servers, 1)
			assert.Equal(t, tt.wantURL, op.Servers[0].URL)
			if tt.wantIssue {
				assert.Equal(t, []string{"Servers are read from x-servers, which differ from the address the operation's " +
					"schemes give at the document's host and basePath"}, messagesAt(result, "paths./a.get.x-servers"))
			} else {
				assert.Empty(t, issuesAt(result, "paths./a.get.x-servers"))
			}
		})
	}
}

// A server name is kept in x-servers, where it is as valid as any extension
// value, so a conversion to OAS 2.0 does not report it as invalid output.
func TestServerNameIsNotReportedForOAS2(t *testing.T) {
	const spec = `
openapi: 3.2.0
info: {title: t, version: "1"}
servers: [{url: "https://api.example.com", name: production}]
paths: {}
`
	assert.Empty(t, issuesAt(convertSpec(t, spec, "2.0"), "servers[0]"))
	assert.NotEmpty(t, issuesAt(convertSpec(t, spec, "3.1.0"), "servers[0]"))
}

// The security schemes are converted in the order of their names, so the issues
// they report come in the same order on every run.
func TestSecuritySchemeIssuesAreInNameOrder(t *testing.T) {
	result := convertSpec(t, `
openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  securitySchemes:
    e: {type: http, scheme: bearer}
    d: {type: mutualTLS}
    c: {type: apiKey, name: sid, in: cookie}
    b: {type: http, scheme: digest}
    a: {type: openIdConnect, openIdConnectUrl: "https://a.example.com/.well-known/openid-configuration"}
`, "2.0")

	var paths []string
	for _, issue := range result.Issues {
		if strings.HasPrefix(issue.Path, "components.securitySchemes.") {
			paths = append(paths, strings.TrimPrefix(issue.Path, "components.securitySchemes."))
		}
	}
	assert.Equal(t, []string{"a", "b", "c", "d", "e"}, paths)
}

// OAS 2.0 sends an apiKey in a query parameter or a header only.
func TestCookieAPIKeyCannotBeConvertedToOAS2(t *testing.T) {
	result := convertSpec(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  securitySchemes:
    cookie: {type: apiKey, name: sid, in: cookie}
    header: {type: apiKey, name: X-Key, in: header}
    basic: {type: http, scheme: basic, in: cookie}
`, "2.0")
	definitions := oas2Of(t, result).SecurityDefinitions

	// Only an apiKey has an 'in' to read.
	assert.Contains(t, definitions, "basic")

	assert.NotContains(t, definitions, "cookie")
	requireIssue(t, result, "components.securitySchemes.cookie", SeverityCritical, "cannot be converted to OAS 2.0")
	assert.Contains(t, definitions, "header")
	assert.Empty(t, issuesAt(result, "components.securitySchemes.header"))
}

// What a kept list reports on a path item or an operation is reported there.
func TestKeptServersBelowTheDocumentReportWhereTheyAre(t *testing.T) {
	result := convertSpec(t, `
swagger: "2.0"
info: {title: t, version: "1"}
host: api.example.com
schemes: [https]
paths:
  /a:
    x-servers: not a list
    get:
      x-servers: [{url: "https://a.example.com", name: production}]
      responses: {"200": {description: ok}}
    put:
      x-servers: not a list
      schemes: [http]
      responses: {"200": {description: ok}}
`, "3.1.0")
	item := oas3Of(t, result).Paths["/a"]

	requireIssue(t, result, "paths./a.x-servers", SeverityWarning, "not a list of Server Objects")
	assert.Nil(t, item.Servers)

	names := issuesAt(result, "paths./a.get.x-servers[0].name")
	require.Len(t, names, 1)
	assert.Equal(t, SeverityWarning, names[0].Severity)
	assert.Contains(t, names[0].Context, "OAS 3.1.0 does not define it")
	assert.Empty(t, item.Get.Servers[0].Name)

	// A list that cannot be read leaves the operation's schemes to say it.
	requireIssue(t, result, "paths./a.put.x-servers", SeverityWarning, "not a list of Server Objects")
	require.Len(t, item.Put.Servers, 1)
	assert.Equal(t, "http://api.example.com/", item.Put.Servers[0].URL)
}

// A first server that loses something is not at an address a later one can share.
func TestNothingSharesTheAddressOfAServerThatLostSomething(t *testing.T) {
	result := convertSpec(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "grpc://api.example.com/v1"}, {url: "//api.example.com/v1"}]
paths: {}
`, "2.0")

	requireIssue(t, result, "servers", SeverityWarning, "servers[1]")
}

// A variable the URL names is named in the report as the URL writes it.
func TestMissingVariablesAreNamedAsWritten(t *testing.T) {
	result := convertSpec(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "https://{region}.example.com/{}"}]
paths: {}
`, "2.0")

	requireIssue(t, result, "servers[0]", SeverityWarning, "({region}, {})")
}

// A server none of whose parts can be written is not where an address was taken
// from, and its variables are not said to be written.
func TestServerThatWritesNothingIsNotSaidToBeWritten(t *testing.T) {
	relative := convertSpec(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "v1"}, {url: "https://b.example.com"}]
paths: {}
`, "2.0")
	issues := issuesAt(relative, "servers")
	require.Len(t, issues, 1)
	assert.Contains(t, issues[0].Context, "gives none")

	variable := convertSpec(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
servers:
  - url: "{base}"
    variables:
      base: {default: v1, enum: [v1, v2]}
paths: {}
`, "2.0")
	assert.Empty(t, issuesAt(variable, "servers[0].variables.base"))
	assert.Len(t, issuesAt(variable, "servers[0]"), 1)
}

// A server that keeps one part is where the address was taken from.
func TestServerThatWritesOnePartIsWritten(t *testing.T) {
	tests := []struct {
		name string
		spec string
		want oas2Address
	}{
		{
			name: "only the scheme",
			want: oas2Address{schemes: []string{"https"}},
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "https:v1"}, {url: "https://b.example.com"}]
paths: {}
`,
		},
		{
			name: "the host and basePath",
			want: oas2Address{host: "a.example.com", basePath: "/v1"},
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "grpc://a.example.com/v1?x=1"}, {url: "https://b.example.com"}]
paths: {}
`,
		},
		{
			name: "only the basePath",
			want: oas2Address{basePath: "/v1"},
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "//:8080/v1"}, {url: "https://b.example.com"}]
paths: {}
`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := convertSpec(t, tt.spec, "2.0")
			issues := issuesAt(result, "servers")
			require.Len(t, issues, 1)
			assert.Contains(t, issues[0].Context, "taken from servers[0]")
			doc := oas2Of(t, result)
			assert.Equal(t, tt.want, oas2Address{host: doc.Host, basePath: doc.BasePath, schemes: doc.Schemes})
		})
	}
}

// A variable in a part that is not written is not said to be written.
func TestVariableOfADroppedPartIsNotSaidToBeWritten(t *testing.T) {
	result := convertSpec(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
servers:
  - url: "https://{h}:{p}/v1"
    variables:
      h: {default: ""}
      p: {default: "8080"}
paths: {}
`, "2.0")

	assert.Empty(t, oas2Of(t, result).Host)
	issues := issuesAt(result, "servers[0].variables.p")
	require.Len(t, issues, 1)
	assert.Contains(t, issues[0].Message, "replaced by its default '8080'")
	assert.NotContains(t, issues[0].Message, "written")
	issues = issuesAt(result, "servers[0].variables.h")
	require.Len(t, issues, 1)
	assert.Contains(t, issues[0].Message, "replaced by its default ''")
}

// The report for servers below the document says what about them cannot be said.
func TestOverridingServersReportSaysWhy(t *testing.T) {
	tests := []struct {
		name    string
		spec    string
		path    string
		context string
		absent  string
		// whole is the reason in full, for a case that checks how it is put together.
		whole string
	}{
		{
			name: "path item at the document's address under another scheme",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "https://a.example.com/v1"}]
paths:
  /p:
    servers: [{url: "http://a.example.com/v1"}]
    get:
      responses: {"200": {description: ok}}
`,
			path:    "paths./p.servers",
			context: "a path item has no schemes of its own",
			absent:  "another host or basePath",
		},
		{
			name: "operation naming no scheme",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "https://a.example.com/v1"}]
paths:
  /p:
    get:
      servers: [{url: "//a.example.com/v1"}]
      responses: {"200": {description: ok}}
`,
			path:    "paths./p.get.servers",
			context: "name no scheme",
			absent:  "another host or basePath",
		},
		{
			name: "operation whose server loses a part",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "https://a.example.com/v1"}]
paths:
  /p:
    get:
      servers: [{url: "https://a.example.com/v1?x=1"}]
      responses: {"200": {description: ok}}
`,
			path:    "paths./p.get.servers",
			context: "holds userinfo, a query or a fragment",
			absent:  "another host or basePath",
		},
		{
			name: "operation whose server loses two parts",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "https://a.example.com/v1"}]
paths:
  /p:
    get:
      servers: [{url: "grpc://a.example.com/v1?x=1"}]
      responses: {"200": {description: ok}}
`,
			path:    "paths./p.get.servers",
			context: "a query or a fragment; Server URL uses the scheme 'grpc'",
			absent:  "name no scheme",
			whole:   `servers[0]: Server URL holds userinfo, a query or a fragment; Server URL uses the scheme 'grpc', which OAS 2.0 does not define`,
		},
		{
			name: "operation at several addresses",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "https://a.example.com/v1"}]
paths:
  /p:
    get:
      servers: [{url: "https://a.example.com/v1"}, {url: "https://b.example.com/v1"}]
      responses: {"200": {description: ok}}
`,
			path:    "paths./p.get.servers",
			context: "more than one address",
			absent:  "another host or basePath",
		},
		{
			name: "operation whose second server loses a part at the first's address",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "https://a.example.com/v1"}]
paths:
  /p:
    get:
      servers: [{url: "https://a.example.com/v1"}, {url: "https://a.example.com/v1?k=1"}]
      responses: {"200": {description: ok}}
`,
			path:    "paths./p.get.servers",
			context: "servers[1]: Server URL holds userinfo, a query or a fragment",
			absent:  "more than one address",
		},
		{
			name: "operation whose second server names no scheme at the first's address",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "https://a.example.com/v1"}]
paths:
  /p:
    get:
      servers: [{url: "https://a.example.com/v1"}, {url: "//A.example.com/v1"}]
      responses: {"200": {description: ok}}
`,
			path:    "paths./p.get.servers",
			context: "a scheme in one entry and none in another",
			absent:  "more than one address",
		},
		{
			name: "operation at the document's host under a basePath in another case",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "https://a.example.com/v1"}]
paths:
  /p:
    get:
      servers: [{url: "https://a.example.com/V1"}]
      responses: {"200": {description: ok}}
`,
			path:    "paths./p.get.servers",
			context: "another host or basePath",
			absent:  "scheme",
		},
		{
			name: "operation whose later servers are elsewhere for several reasons",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "https://a.example.com/v1"}]
paths:
  /p:
    get:
      servers:
        - url: "https://a.example.com/v1"
        - null
        - url: "//a.example.com/v1"
        - url: "https://b.example.com/v1"
        - url: "https://a.example.com/v1?q=1"
        - url: "https://c.example.com/v1"
      responses: {"200": {description: ok}}
`,
			path:    "paths./p.get.servers",
			context: "servers[4]",
			absent:  "servers[3]",
			whole:   `The servers name a scheme in one entry and none in another, which a list of schemes cannot say; The servers name more than one address; servers[4]: Server URL holds userinfo, a query or a fragment`,
		},
		{
			name: "operation whose later server is at another host and names no scheme",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "https://a.example.com/v1"}]
paths:
  /p:
    get:
      servers: [{url: "https://a.example.com/v1"}, {url: "//b.example.com/v1"}]
      responses: {"200": {description: ok}}
`,
			path:    "paths./p.get.servers",
			context: "more than one address",
			absent:  "servers[1]",
			whole:   `The servers name more than one address; The servers name a scheme in one entry and none in another, which a list of schemes cannot say`,
		},
		{
			name: "operation whose first server loses a part and whose later ones are elsewhere",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "https://a.example.com/v1"}]
paths:
  /p:
    get:
      servers:
        - url: "grpc://a.example.com/v1"
        - url: "https://b.example.com/v1"
        - url: "https://a.example.com/v1"
        - url: "ftp://a.example.com/v1"
      responses: {"200": {description: ok}}
`,
			path:    "paths./p.get.servers",
			context: "servers[0]",
			absent:  "none in another",
			whole:   `servers[0]: Server URL uses the scheme 'grpc', which OAS 2.0 does not define; The servers name more than one address; servers[3]: Server URL uses the scheme 'ftp', which OAS 2.0 does not define`,
		},
		{
			name: "operation whose first server follows a null and whose later one loses a part at another host",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "https://a.example.com/v1"}]
paths:
  /p:
    get:
      servers:
        - null
        - url: "grpc://a.example.com/v1"
        - url: "ftp://b.example.com/v2"
      responses: {"200": {description: ok}}
`,
			path:    "paths./p.get.servers",
			context: "servers[1]",
			absent:  "none in another",
			whole:   `servers[1]: Server URL uses the scheme 'grpc', which OAS 2.0 does not define; servers[2]: Server URL uses the scheme 'ftp', which OAS 2.0 does not define; The servers name more than one address`,
		},
		{
			name: "operation whose later server loses a part at another host",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "https://a.example.com/v1"}]
paths:
  /p:
    get:
      servers: [{url: "https://a.example.com/v1"}, {url: "ftp://b.example.com/v2"}]
      responses: {"200": {description: ok}}
`,
			path:    "paths./p.get.servers",
			context: "servers[1]",
			absent:  "none in another",
			whole:   `servers[1]: Server URL uses the scheme 'ftp', which OAS 2.0 does not define; The servers name more than one address`,
		},
		{
			name: "path item whose first server names a port and no host, beside one at the default port",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /p:
    servers: [{url: "//:8080/v1"}, {url: "/v1"}]
    get:
      responses: {"200": {description: ok}}
`,
			path:    "paths./p.servers",
			context: "servers[0]",
			absent:  "none in another",
			whole:   `servers[0]: Server URL names a port and no host; The servers name more than one address`,
		},
		{
			name: "operation whose first server loses a query and names a scheme the second does not",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "https://a.example.com/v1"}]
paths:
  /p:
    get:
      servers: [{url: "https://a.example.com/v1?x=1"}, {url: "//a.example.com"}, {url: "https://{h}/v1"}]
      responses: {"200": {description: ok}}
`,
			path:    "paths./p.get.servers",
			context: "servers[0]",
			absent:  "servers[1]",
			whole:   `servers[0]: Server URL holds userinfo, a query or a fragment; The servers name more than one address; The servers name a scheme in one entry and none in another, which a list of schemes cannot say; servers[2]: Server URL names a variable with no default ({h})`,
		},
		{
			name: "operation whose servers spell the root basePath two ways",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "https://a.example.com"}]
paths:
  /p:
    get:
      servers: [{url: "https://a.example.com?x=1"}, {url: "https://a.example.com/"}]
      responses: {"200": {description: ok}}
`,
			path:    "paths./p.get.servers",
			context: "servers[0]",
			absent:  "more than one address",
			whole:   `servers[0]: Server URL holds userinfo, a query or a fragment`,
		},
		{
			name: "operation whose later server cannot be read",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "https://a.example.com/v1"}]
paths:
  /p:
    get:
      servers: [{url: "https://a.example.com/v1"}, {url: "https://exa mple.com/v1"}]
      responses: {"200": {description: ok}}
`,
			path:    "paths./p.get.servers",
			context: "servers[1]",
			absent:  "more than one address",
			whole:   `servers[1]: Server URL cannot be read: its host is not valid`,
		},
		{
			name: "path item whose first server names a variable with no default",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "https://a.example.com/v1"}]
paths:
  /p:
    servers: [{url: "https://{h}/v1"}, {url: "//a.example.com/v1"}]
    get:
      responses: {"200": {description: ok}}
`,
			path:    "paths./p.servers",
			context: "servers[0]",
			absent:  "more than one address",
			whole:   `servers[0]: Server URL names a variable with no default ({h})`,
		},
		{
			name: "path item whose first server cannot be read and whose later ones differ",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "https://a.example.com/v1"}]
paths:
  /p:
    servers: [{url: "https://a^.example.com/v1"}, {url: "https://b.example.com/v2"}, {url: "https://b.example.com/v2"}, {url: "https://c.example.com/v3"}]
    get:
      responses: {"200": {description: ok}}
`,
			path:    "paths./p.servers",
			context: "servers[0]",
			absent:  "none in another",
			whole:   `servers[0]: Server URL cannot be read: its host is not valid; The servers name more than one address`,
		},
		{
			name: "operation at one host under two basePaths",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "https://a.example.com/v1"}]
paths:
  /p:
    get:
      servers: [{url: "https://a.example.com/v1"}, {url: "https://a.example.com/v2"}]
      responses: {"200": {description: ok}}
`,
			path:    "paths./p.get.servers",
			context: "more than one address",
			absent:  "none in another",
		},
		{
			name: "operation at another host",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "https://a.example.com/v1"}]
paths:
  /p:
    get:
      servers: [{url: "https://b.example.com/v1"}]
      responses: {"200": {description: ok}}
`,
			path:    "paths./p.get.servers",
			context: "another host or basePath",
			absent:  "scheme",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			issues := issuesAt(convertSpec(t, tt.spec, "2.0"), tt.path)
			require.Len(t, issues, 1)
			reason, _, _ := strings.Cut(issues[0].Context, ". OAS 2.0")
			assert.Contains(t, reason, tt.context)
			assert.NotContains(t, reason, tt.absent)
			if tt.whole != "" {
				assert.Equal(t, tt.whole, reason)
			}
		})
	}
}

// An x-servers extension a conversion back would not read is an extension like
// any other, so nothing is said about it.
func TestOwnXServersThatIsNoListIsNotReported(t *testing.T) {
	result := convertSpec(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
x-servers: []
paths:
  /a:
    x-servers: hello
    get:
      x-servers: [{description: no url}]
      responses: {"200": {description: ok}}
`, "2.0")

	for _, path := range []string{"x-servers", "paths./a.x-servers", "paths./a.get.x-servers"} {
		assert.Empty(t, issuesAt(result, path), "at %s", path)
	}
}

// A host name means the same in any case, so two spellings of one are one host.
func TestHostNamesAreComparedIgnoringCase(t *testing.T) {
	result := convertSpec(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "https://a.example.com/v1"}, {url: "http://A.EXAMPLE.COM/v1"}]
paths:
  /p:
    get:
      servers: [{url: "http://A.Example.Com/v1"}]
      responses: {"200": {description: ok}}
`, "2.0")
	doc := oas2Of(t, result)

	assert.Equal(t, "a.example.com", doc.Host)
	assert.Equal(t, []string{"https", "http"}, doc.Schemes)
	assert.Empty(t, issuesAt(result, "servers"))
	assert.Equal(t, []string{"http"}, doc.Paths["/p"].Get.Schemes)
	assert.Empty(t, issuesAt(result, "paths./p.get.servers"))
}

// What a URL holds beyond the three parts is named as what is not written.
func TestUserinfoQueryAndFragmentAreNamedAsUnwritten(t *testing.T) {
	result := convertSpec(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "https://a.example.com/v1?x=1"}]
paths: {}
`, "2.0")

	issues := issuesAt(result, "servers[0]")
	require.Len(t, issues, 1)
	assert.Contains(t, issues[0].Message, "a query or a fragment")
	assert.Contains(t, issues[0].Context, "the userinfo, query and fragment are not written")
	assert.Equal(t, "a.example.com", oas2Of(t, result).Host)
}

// OAS 2.0 with no schemes is served under whichever the document was fetched
// with, so the one a server URL is given is reported.
func TestOAS2HostWithNoSchemesReportsTheOneChosen(t *testing.T) {
	result := convertSpec(t, `
swagger: "2.0"
info: {title: t, version: "1"}
host: a.example.com
paths: {}
`, "3.0.3")

	requireIssue(t, result, "servers", SeverityInfo, "https")

	named := convertSpec(t, `
swagger: "2.0"
info: {title: t, version: "1"}
host: a.example.com
schemes: [https]
paths: {}
`, "3.0.3")
	assert.Empty(t, issuesAt(named, "servers"))
}

// A list of schemes says which are offered, not an order, so two lists naming
// the same schemes say the same.
func TestSchemesAreComparedAsASet(t *testing.T) {
	down := convertSpec(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "https://a.example.com"}, {url: "http://a.example.com"}]
paths:
  /p:
    servers: [{url: "http://a.example.com"}, {url: "https://a.example.com"}]
    get:
      servers: [{url: "http://a.example.com"}, {url: "https://a.example.com"}]
      responses: {"200": {description: ok}}
  /q:
    get:
      servers: [{url: "http://a.example.com"}]
      responses: {"200": {description: ok}}
`, "2.0")
	doc := oas2Of(t, down)
	assert.Empty(t, issuesAt(down, "paths./p.servers"))
	assert.Empty(t, issuesAt(down, "paths./p.get.servers"))
	assert.Nil(t, doc.Paths["/p"].Get.Schemes)
	assert.Equal(t, []string{"http"}, doc.Paths["/q"].Get.Schemes, "a narrower list is still written")

	up := convertSpec(t, `
swagger: "2.0"
info: {title: t, version: "1"}
host: A.example.com
schemes: [http, https]
x-servers: [{url: "https://a.example.com"}, {url: "http://a.example.com"}]
paths:
  /p:
    get:
      schemes: [http, https]
      x-servers: [{url: "https://a.example.com"}, {url: "http://a.example.com"}]
      responses: {"200": {description: ok}}
  /q:
    get:
      schemes: [http]
      x-servers: [{url: "https://a.example.com"}, {url: "http://a.example.com"}]
      responses: {"200": {description: ok}}
  /r:
    get:
      schemes: [http, https, ws]
      x-servers: [{url: "https://a.example.com"}, {url: "http://a.example.com"}]
      responses: {"200": {description: ok}}
`, "3.0.3")
	requireIssue(t, up, "x-servers", SeverityInfo, "Servers are read from x-servers")
	assert.Empty(t, issuesAt(up, "paths./p.get.x-servers"))
	requireIssue(t, up, "paths./q.get.x-servers", SeverityWarning, "differ from the address")
	requireIssue(t, up, "paths./r.get.x-servers", SeverityWarning, "differ from the address")
}

// A scheme means the same in any case, as a server URL's does.
func TestOAS2SchemesAreComparedIgnoringCase(t *testing.T) {
	result := convertSpec(t, `
swagger: "2.0"
info: {title: t, version: "1"}
host: a.example.com
schemes: [HTTP]
x-servers: [{url: "http://a.example.com"}]
paths:
  /p:
    get:
      schemes: [HTTPS]
      x-servers: [{url: "HTTPS://a.example.com"}]
      responses: {"200": {description: ok}}
`, "3.0.3")

	requireIssue(t, result, "x-servers", SeverityInfo, "Servers are read from x-servers")
	assert.Empty(t, issuesAt(result, "paths./p.get.x-servers"))
}

// A server URL may hold a credential, in its userinfo or its query, so no report
// repeats the URL.
func TestServerReportsDoNotRepeatTheURL(t *testing.T) {
	result := convertSpec(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "https://user:secret@a.example.com/v1?token=secret"}]
paths:
  /a:
    servers: [{url: "https://user:secret@:8080/v1"}]
    get:
      servers: [{url: "v1?token=secret"}]
      responses: {"200": {description: ok}}
    put:
      servers: [{url: "https://a.example.com/v1"}, {url: "https://user:secret@a.example.com/v1"}]
      responses: {"200": {description: ok}}
  /b:
    servers: [{url: "my_user:secret@a.example.com/v1"}]
    get:
      servers: [{url: "https://apikey:secret"}]
      responses: {"200": {description: ok}}
`, "2.0")
	requireIssue(t, result, "paths./b.servers", SeverityWarning, "kept under x-servers")
	assert.Contains(t, issuesAt(result, "paths./b.servers")[0].Context, "its path is not valid")
	assert.Contains(t, issuesAt(result, "paths./b.get.servers")[0].Context, "its port is not valid")

	require.Len(t, issuesAt(result, "servers[0]"), 1)
	for _, path := range []string{"paths./a.servers", "paths./a.get.servers", "paths./a.put.servers"} {
		require.Len(t, issuesAt(result, path), 1, "at %s", path)
	}
	for _, issue := range result.Issues {
		assert.NotContains(t, issue.Message, "secret", "at %s", issue.Path)
		assert.NotContains(t, issue.Context, "secret", "at %s", issue.Path)
	}
}

// A character outside ASCII in a server URL is written as its percent-encoding,
// which is the same path.
func TestServerURLOutsideASCIIKeepsItsAddress(t *testing.T) {
	result := convertSpec(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "https://api.example.com/café"}]
paths: {}
`, "2.0")
	doc := oas2Of(t, result)

	assert.Equal(t, "api.example.com", doc.Host)
	assert.Equal(t, "/caf%C3%A9", doc.BasePath)
	assert.Equal(t, []string{"https"}, doc.Schemes)
	assert.Empty(t, issuesAt(result, "servers[0]"))
}

// A reference that begins with two slashes names a host, so a basePath that
// does is written after a dot segment, which leaves it the path it was.
func TestHostlessBasePathIsNotReadAsAHost(t *testing.T) {
	tests := []struct {
		name     string
		spec     string
		want     string
		wantHost string
	}{
		{
			name: "two leading slashes",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
basePath: //v1/api
paths: {}
`,
			want: "/.//v1/api",
		},
		{
			name: "one leading slash",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
basePath: /v1/api
paths: {}
`,
			want: "/v1/api",
		},
		{
			name: "two leading slashes after a host",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
host: a.example.com
schemes: [https]
basePath: //v1/api
paths: {}
`,
			want:     "https://a.example.com//v1/api",
			wantHost: "a.example.com",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			servers := oas3Of(t, convertSpec(t, tt.spec, "3.0.3")).Servers
			require.Len(t, servers, 1)
			assert.Equal(t, tt.want, servers[0].URL)
			prefix, err := serverurl.Split(servers[0].URL)
			require.NoError(t, err)
			assert.Equal(t, tt.wantHost, prefix.Host)
		})
	}
}

// A variable may supply the userinfo or the query, so its values are not
// repeated for a URL holding either.
func TestVariableValuesAreNotRepeatedBesideUserinfoOrAQuery(t *testing.T) {
	result := convertSpec(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
servers:
  - url: "https://{auth}a.example.com/{v}{q}"
    variables:
      auth: {default: "user:secret@", enum: ["user:secret@", "other:secret@"]}
      v: {default: v1}
      q: {default: "?token=secret"}
paths: {}
`, "2.0")

	for _, name := range []string{"auth", "v", "q"} {
		issues := issuesAt(result, "servers[0].variables."+name)
		require.Len(t, issues, 1, "for %s", name)
		assert.Equal(t, "Server variable '"+name+"' is replaced by its default", issues[0].Message)
	}
	assert.Contains(t, issuesAt(result, "servers[0].variables.auth")[0].Context, "other values are no longer offered")
	assert.NotContains(t, issuesAt(result, "servers[0].variables.v")[0].Context, "other values")
	for _, issue := range result.Issues {
		assert.NotContains(t, issue.Message, "secret", "at %s", issue.Path)
		assert.NotContains(t, issue.Context, "secret", "at %s", issue.Path)
	}

	// A URL holding neither still says which values.
	plainResult := convertSpec(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
servers:
  - url: "https://a.example.com/{v}/{w}"
    variables:
      v: {default: v1, enum: [v1, v2]}
      w: {default: x}
paths: {}
`, "2.0")
	only := issuesAt(plainResult, "servers[0].variables.w")
	require.Len(t, only, 1)
	assert.Equal(t, "OAS 2.0 has no server variables, so no other value can be chosen", only[0].Context)
	plain := issuesAt(plainResult, "servers[0].variables.v")
	require.Len(t, plain, 1)
	assert.Contains(t, plain[0].Message, "default 'v1'")
	assert.Contains(t, plain[0].Context, "v2")
}

// The dot segment that keeps a hostless path from reading as a host is not part
// of the path, so it is not written into basePath.
func TestDotSegmentBeforeADoubleSlashIsNotInTheBasePath(t *testing.T) {
	tests := []struct {
		name string
		spec string
		want oas2Address
	}{
		{
			name: "hostless path after a dot segment",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "/.//v1/api"}]
paths: {}
`,
			want: oas2Address{basePath: "//v1/api"},
		},
		{
			name: "dot segment before one slash",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "/./v1/api"}]
paths: {}
`,
			want: oas2Address{basePath: "/./v1/api"},
		},
		{
			name: "dot segment after a host",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "https://a.example.com/.//v1/api"}]
paths: {}
`,
			want: oas2Address{host: "a.example.com", basePath: "/.//v1/api", schemes: []string{"https"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := convertSpec(t, tt.spec, "2.0")
			doc := oas2Of(t, result)
			assert.Equal(t, tt.want, oas2Address{host: doc.Host, basePath: doc.BasePath, schemes: doc.Schemes})
			assert.Empty(t, issuesAt(result, "servers[0]"))
		})
	}
}

// A value a variable offers may hold a credential where its default does not,
// so values that would supply userinfo, a query or a fragment are not repeated.
func TestVariableValuesThatCouldHoldACredentialAreNotRepeated(t *testing.T) {
	tests := []struct {
		name string
		spec string
	}{
		{
			name: "query",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers:
  - url: "https://a.example.com/v1{p}"
    variables:
      p: {default: "", enum: ["", "?key=secret"]}
paths: {}
`,
		},
		{
			name: "userinfo",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers:
  - url: "https://{p}a.example.com/v1"
    variables:
      p: {default: "", enum: ["", "user:secret@"]}
paths: {}
`,
		},
		{
			name: "fragment",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers:
  - url: "https://a.example.com/v1{p}"
    variables:
      p: {default: "", enum: ["", "#secret"]}
paths: {}
`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			issues := issuesAt(convertSpec(t, tt.spec, "2.0"), "servers[0].variables.p")
			require.Len(t, issues, 1)
			assert.Equal(t, "Server variable 'p' is replaced by its default ''", issues[0].Message)
			assert.Equal(t, "OAS 2.0 has no server variables, so the other values are no longer offered", issues[0].Context)
		})
	}
}
