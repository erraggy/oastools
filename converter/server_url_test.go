package converter

import (
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"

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

func TestOAS3ServersToOAS2(t *testing.T) {
	tests := []struct {
		name        string
		servers     string
		wantHost    string
		wantBase    string
		wantSchemes []string
		// wantIssues maps a path to a fragment of a message reported there.
		wantIssues map[string]string
		// quiet lists paths nothing may be reported at.
		quiet []string
	}{
		{
			name:        "one server",
			servers:     `servers: [{url: "https://api.example.com/v1"}]`,
			wantHost:    "api.example.com",
			wantBase:    "/v1",
			wantSchemes: []string{"https"},
			quiet:       []string{"servers", "servers[0]"},
		},
		{
			name: "a variable takes its default",
			servers: `
servers:
  - url: "https://{region}.example.com:{port}/{version}"
    variables:
      region: {default: eu, enum: [eu, us, ap]}
      port: {default: "8443"}
      version: {default: v2}
      unused: {default: x, enum: [x, y]}`,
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
			servers: `
servers:
  - url: "{scheme}://api.example.com"
    variables:
      scheme: {default: https, enum: [https, http]}`,
			wantHost:    "api.example.com",
			wantBase:    "/",
			wantSchemes: []string{"https"},
		},
		{
			name: "a variable with no default leaves the address out",
			servers: `
servers:
  - url: "https://{region}.example.com/{version}"
    variables:
      version: {default: v1}`,
			wantIssues: map[string]string{"servers[0]": "region"},
			quiet:      []string{"servers[0].variables.version"},
		},
		{
			name: "a server after one that gave no address is not at it",
			servers: `
servers:
  - url: "https://{region}.example.com"
  - url: "https://api.example.com"`,
			wantIssues: map[string]string{"servers": "servers[1]"},
		},
		{
			name:    "no servers",
			servers: ``,
			quiet:   []string{"servers"},
		},
		{
			name:     "a path alone",
			servers:  `servers: [{url: "/v1"}]`,
			wantBase: "/v1",
		},
		{
			name:       "a path relative to the document",
			servers:    `servers: [{url: "v1"}]`,
			wantIssues: map[string]string{"servers[0]": "relative"},
		},
		{
			name:       "a scheme OAS 2.0 does not define",
			servers:    `servers: [{url: "grpc://api.example.com/v1"}]`,
			wantHost:   "api.example.com",
			wantBase:   "/v1",
			wantIssues: map[string]string{"servers[0]": "grpc"},
		},
		{
			name:        "a scheme in capitals",
			servers:     `servers: [{url: "HTTPS://api.example.com/v1"}]`,
			wantHost:    "api.example.com",
			wantBase:    "/v1",
			wantSchemes: []string{"https"},
		},
		{
			name:       "a URL that cannot be read",
			servers:    `servers: [{url: "https://exa mple.com/v1"}]`,
			wantIssues: map[string]string{"servers[0]": "cannot be read"},
		},
		{
			name:        "the path keeps its encoding",
			servers:     `servers: [{url: "https://api.example.com/a%20b"}]`,
			wantHost:    "api.example.com",
			wantBase:    "/a%20b",
			wantSchemes: []string{"https"},
		},
		{
			name: "servers that differ by scheme are the schemes",
			servers: `
servers:
  - url: "https://api.example.com/v1"
  - url: "http://api.example.com/v1"
  - url: "https://api.example.com/v1"`,
			wantHost:    "api.example.com",
			wantBase:    "/v1",
			wantSchemes: []string{"https", "http"},
			quiet:       []string{"servers"},
		},
		{
			name: "a server with no scheme is not one more scheme",
			servers: `
servers:
  - url: "//api.example.com/v1"
  - url: "https://api.example.com/v1"`,
			wantHost:   "api.example.com",
			wantBase:   "/v1",
			wantIssues: map[string]string{"servers": "servers[1]"},
		},
		{
			name: "two paths relative to the document",
			servers: `
servers:
  - url: "v1"
  - url: "v2"`,
			wantIssues: map[string]string{"servers[0]": "relative", "servers": "servers[1]"},
		},
		{
			name: "the same path twice",
			servers: `
servers:
  - url: "/v1"
  - url: "/v1"`,
			wantBase: "/v1",
			quiet:    []string{"servers"},
		},
		{
			name: "a server elsewhere is reported",
			servers: `
servers:
  - url: "https://api.example.com/v1"
  - url: "http://api.example.com/v1"
  - url: "https://staging.example.com/v1"
  - url: "https://api.example.com/v2"`,
			wantHost:    "api.example.com",
			wantBase:    "/v1",
			wantSchemes: []string{"https", "http"},
			wantIssues:  map[string]string{"servers": "servers[2], servers[3]"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := convertSpec(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
`+strings.TrimPrefix(tt.servers, "\n")+`
paths: {}
`, "2.0")
			doc := oas2Of(t, result)

			assert.Equal(t, tt.wantHost, doc.Host)
			assert.Equal(t, tt.wantBase, doc.BasePath)
			assert.Equal(t, tt.wantSchemes, doc.Schemes)
			for path, fragment := range tt.wantIssues {
				assert.Contains(t, strings.Join(messagesAt(result, path), "\n"), fragment, "at %s", path)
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
	restored, ok := serversFromExtension(extra[extServers])

	require.True(t, ok)
	assert.Equal(t, []*parser.Server{server}, restored)
}

func TestServersAreNotRestoredFromSomethingElse(t *testing.T) {
	for name, value := range map[string]string{
		"not a list":             `{url: "https://a.example.com"}`,
		"an empty list":          `[]`,
		"an entry not an object": `["https://a.example.com"]`,
		"no url":                 `[{description: d}]`,
		"a url not a string":     `[{url: 5}]`,
		"a wrong description":    `[{url: "https://a.example.com", description: [d]}]`,
		"a wrong name":           `[{url: "https://a.example.com", name: 5}]`,
		"a wrong variable text":  `[{url: "https://a.example.com", variables: {a: {default: b, description: 5}}}]`,
		"an enum not a list":     `[{url: "https://a.example.com", variables: {a: {default: b, enum: c}}}]`,
		"wrong variables":        `[{url: "https://a.example.com", variables: [a]}]`,
		"a wrong variable":       `[{url: "https://a.example.com", variables: {a: b}}]`,
		"a wrong enum":           `[{url: "https://a.example.com", variables: {a: {default: b, enum: [1]}}}]`,
		"a wrong default":        `[{url: "https://a.example.com", variables: {a: {default: 1}}}]`,
	} {
		t.Run(name, func(t *testing.T) {
			result := convertSpec(t, `
swagger: "2.0"
info: {title: t, version: "1"}
host: api.example.com
basePath: /v1
schemes: [https]
x-servers: `+value+`
paths: {}
`, "3.0.3")
			doc := oas3Of(t, result)

			require.Len(t, doc.Servers, 1)
			assert.Equal(t, "https://api.example.com/v1", doc.Servers[0].URL)
			assert.Contains(t, doc.Extra, "x-servers", "what was not read stays where it was")
			if name == "an empty list" {
				assert.Empty(t, issuesAt(result, "x-servers"))
			} else {
				assert.Contains(t, strings.Join(messagesAt(result, "x-servers"), "\n"), "not a list of Server Objects")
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

// A document whose host was edited after its servers were kept says two things,
// and the report names both.
func TestKeptServersThatDisagreeWithTheHostAreReported(t *testing.T) {
	const kept = `x-servers: [{url: "https://api.example.com/v1"}, {url: "http://api.example.com/v1"}]`
	const rooted = `x-servers: [{url: "https://api.example.com"}, {url: "http://api.example.com"}]`
	tests := []struct {
		name     string
		address  string
		kept     string
		severity Severity
	}{
		{"the same address", "host: api.example.com\nbasePath: /v1\nschemes: [https, http]", kept, SeverityInfo},
		{"an absent basePath is the root", "host: api.example.com\nschemes: [https, http]", rooted, SeverityInfo},
		{"another host", "host: other.example.com\nbasePath: /v1\nschemes: [https, http]", kept, SeverityWarning},
		{"another basePath", "host: api.example.com\nbasePath: /v2\nschemes: [https, http]", kept, SeverityWarning},
		{"other schemes", "host: api.example.com\nbasePath: /v1\nschemes: [https]", kept, SeverityWarning},
		{"no address", "", kept, SeverityWarning},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := convertSpec(t, `
swagger: "2.0"
info: {title: t, version: "1"}
`+tt.address+`
`+tt.kept+`
paths: {}
`, "3.0.3")

			servers := oas3Of(t, result).Servers
			require.Len(t, servers, 2)
			assert.True(t, strings.HasPrefix(servers[0].URL, "https://api.example.com"))

			var found []Severity
			for _, issue := range issuesAt(result, "x-servers") {
				found = append(found, issue.Severity)
			}
			assert.Equal(t, []Severity{tt.severity}, found)
		})
	}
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
// its servers are written there only when they say nothing else.
func TestOperationServersBecomeSchemesOnlyWhenThatIsAllOfIt(t *testing.T) {
	const root = `servers: [{url: "https://api.example.com"}]`
	tests := []struct {
		name        string
		root        string
		servers     string
		wantSchemes []string
	}{
		{"another scheme", root, `[{url: "http://api.example.com"}]`, []string{"http"}},
		{"two schemes", root, `[{url: "wss://api.example.com/"}, {url: "ws://api.example.com"}]`, []string{"wss", "ws"}},
		{"another host", root, `[{url: "http://other.example.com"}]`, nil},
		{"another path", root, `[{url: "http://api.example.com/v2"}]`, nil},
		{"one of them elsewhere", root, `[{url: "http://api.example.com"}, {url: "http://other.example.com"}]`, nil},
		{"a scheme OAS 2.0 lacks", root, `[{url: "grpc://api.example.com"}]`, nil},
		{"no address, beside a document with none", ``, `[{url: "https://{region}.example.com"}]`, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := convertSpec(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
`+tt.root+`
paths:
  /a:
    get:
      servers: `+tt.servers+`
      responses: {"200": {description: ok}}
`, "2.0")
			op := oas2Of(t, result).Paths["/a"].Get

			assert.Equal(t, tt.wantSchemes, op.Schemes)
			assert.Contains(t, op.Extra, "x-servers")
			if tt.wantSchemes == nil {
				assert.Len(t, issuesAt(result, "paths./a.get.servers"), 1)
			} else {
				assert.Empty(t, issuesAt(result, "paths./a.get.servers"))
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
		assert.Contains(t, extra, "x-servers")
	}
	assert.Empty(t, issuesAt(result, "paths./a.post.servers"))
	assert.NotContains(t, doc.Paths["/a"].Post.Extra, "x-servers")
	assert.Equal(t, "api.example.com", doc.Host)
}

func TestOAS2AddressToServers(t *testing.T) {
	tests := []struct {
		name     string
		address  string
		wantURLs []string
		// wantIssue is a fragment of a message reported at "servers".
		wantIssue string
	}{
		{
			name:     "a basePath with no host",
			address:  "basePath: /v1",
			wantURLs: []string{"/v1"},
		},
		{
			name:      "schemes with no host",
			address:   "basePath: /v1\nschemes: [https]",
			wantURLs:  []string{"/v1"},
			wantIssue: "schemes",
		},
		{
			name:     "nothing",
			address:  "",
			wantURLs: []string{"/"},
		},
		{
			name:     "one server for each scheme",
			address:  "host: api.example.com\nbasePath: /v1\nschemes: [https, http]",
			wantURLs: []string{"https://api.example.com/v1", "http://api.example.com/v1"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := convertSpec(t, `
swagger: "2.0"
info: {title: t, version: "1"}
`+tt.address+`
paths: {}
`, "3.0.3")

			servers := oas3Of(t, result).Servers
			urls := make([]string, 0, len(servers))
			for _, server := range servers {
				urls = append(urls, server.URL)
			}
			assert.Equal(t, tt.wantURLs, urls)
			if tt.wantIssue != "" {
				assert.Contains(t, strings.Join(messagesAt(result, "servers"), "\n"), tt.wantIssue)
			} else {
				assert.NotContains(t, strings.Join(messagesAt(result, "servers"), "\n"), "schemes")
			}
		})
	}
}

// An OAS 2.0 operation may name schemes of its own, which OAS 3.x says with the
// operation's servers.
func TestOAS2OperationSchemesBecomeItsServers(t *testing.T) {
	const paths = `
paths:
  /a:
    get:
      schemes: [wss, ws]
      responses: {"200": {description: ok}}
    post:
      responses: {"200": {description: ok}}
`
	t.Run("with a host", func(t *testing.T) {
		result := convertSpec(t, `
swagger: "2.0"
info: {title: t, version: "1"}
host: api.example.com
basePath: /v1
schemes: [https]`+paths, "3.0.3")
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
basePath: /v1`+paths, "3.0.3")

		assert.Empty(t, oas3Of(t, result).Paths["/a"].Get.Servers)
		assert.Contains(t, strings.Join(messagesAt(result, "paths./a.get.schemes"), "\n"), "host")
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

// OAS 2.0 defines basic as its one HTTP scheme. Any other sends its credentials
// in the Authorization header, which is what the definition written for it says.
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

	assert.Equal(t, &parser.SecurityScheme{
		Type: "apiKey", Name: "Authorization", In: "header", Description: "d",
		Extra: map[string]any{"x-kept": true},
	}, definitions["bearer"])
	bearer := issuesAt(result, "components.securitySchemes.bearer")
	require.Len(t, bearer, 1)
	assert.Equal(t, SeverityWarning, bearer[0].Severity)
	assert.Contains(t, bearer[0].Message, "apiKey")
	assert.Contains(t, bearer[0].Context, "bearerFormat")

	assert.Equal(t, &parser.SecurityScheme{Type: "apiKey", Name: "Authorization", In: "header"}, definitions["digest"])
	digest := issuesAt(result, "components.securitySchemes.digest")
	require.Len(t, digest, 1)
	assert.Contains(t, digest[0].Context, "'Digest'")
	assert.NotContains(t, digest[0].Context, "bearerFormat")

	assert.Equal(t, &parser.SecurityScheme{Type: "apiKey", Name: "X-Key", In: "query"}, definitions["key"])

	for _, name := range []string{"mtls", "oidc"} {
		assert.NotContains(t, definitions, name)
		requireIssue(t, result, "components.securitySchemes."+name, SeverityCritical, "cannot be converted to OAS 2.0")
	}
}
