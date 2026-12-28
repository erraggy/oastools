package joiner

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/converter"
	"github.com/erraggy/oastools/internal/serverurl"
	"github.com/erraggy/oastools/parser"
)

// otherPrefix is a document served under /v2, which makes a join fold the
// basePath of every document into its keys.
const otherPrefix = `swagger: "2.0"
info:
  title: Two
  version: "1"
host: api.example.com
basePath: /v2
schemes: [https]
paths:
  /q:
    get:
      responses:
        "200":
          description: ok
`

// pathServersDropped returns the messages of the warnings for x-servers lists
// a fold left out.
func pathServersDropped(result *JoinResult) []string {
	return result.StructuredWarnings.ByCategory(WarnPathServersDropped).Strings()
}

// operationURLs lists, sorted, each operation of doc as its method and the
// URL it is served at under each of the servers that apply to it: its own,
// else its path item's, else the document's. A variable is read at its default.
func operationURLs(t *testing.T, doc *parser.OAS3Document) []string {
	t.Helper()
	var urls []string
	for key, item := range doc.Paths {
		for method, op := range parser.GetOperations(item, doc.OASVersion) {
			if op == nil {
				continue
			}
			servers := op.Servers
			if len(servers) == 0 {
				servers = item.Servers
			}
			if len(servers) == 0 {
				servers = doc.Servers
			}
			for _, server := range servers {
				expanded, missing := serverurl.Expand(server)
				require.Empty(t, missing)
				urls = append(urls, method+" "+strings.TrimRight(expanded, "/")+key)
			}
		}
	}
	slices.Sort(urls)
	return urls
}

// convertTo converts doc to version and returns the result as parsed.
func convertTo(t *testing.T, doc parser.ParseResult, version string) parser.ParseResult {
	t.Helper()
	converted, err := converter.New().ConvertParsed(doc, version)
	require.NoError(t, err)
	require.False(t, converted.HasCriticalIssues())
	parsed := converted.ToParseResult()
	parsed.SourcePath = doc.SourcePath
	return *parsed
}

// A 3.x document converted to OAS 2.0 keeps its path item and operation servers
// under x-servers, and a join that folds its basePath into the keys has to
// keep each of them serving the URL it served.
func TestJoinOAS2PathServersFollowTheFoldRoundTrip(t *testing.T) {
	source := parseMounted(t, "one.yaml", `openapi: 3.0.3
info:
  title: One
  version: "1"
servers:
  - url: https://api.example.com/v1
paths:
  /p:
    servers:
      - url: https://files.example.com/v1
    get:
      responses:
        "200":
          description: ok
  /o:
    get:
      servers:
        - url: https://{region}.example.com/v1
          variables:
            region:
              default: eu
      responses:
        "200":
          description: ok
  /n:
    get:
      responses:
        "200":
          description: ok
`)
	two := parseMounted(t, "two.yaml", otherPrefix)

	one := convertTo(t, source, "2.0")
	result, err := joinDefault(one, two)
	require.NoError(t, err)
	assert.Empty(t, pathServersDropped(result))
	joined := parser.ParseResult{Document: result.Document, SourcePath: "joined.yaml", Version: "2.0", OASVersion: parser.OASVersion20}
	back := convertTo(t, joined, "3.0.3")

	want := append(operationURLs(t, source.Document.(*parser.OAS3Document)),
		operationURLs(t, convertTo(t, two, "3.0.3").Document.(*parser.OAS3Document))...)
	slices.Sort(want)
	assert.Equal(t, want, operationURLs(t, back.Document.(*parser.OAS3Document)))
}

// pathServersDoc is an OAS 2.0 document under basePath whose path /p holds the
// given x-servers YAML on the path item when onItem is true, and on its get
// operation otherwise.
func pathServersDoc(basePath, servers string, onItem bool) string {
	return pathServersDocWithScheme(basePath, "https", servers, onItem)
}

// itemServersTemplate and operationServersTemplate are an OAS 2.0 document
// filled with its basePath, its scheme and an x-servers value, written on the
// path item or on its get operation.
const (
	itemServersTemplate = `swagger: "2.0"
info:
  title: One
  version: "1"
host: api.example.com
basePath: %s
schemes: [%s]
paths:
  /p:
    x-servers: %s
    get:
      responses:
        "200":
          description: ok
`
	operationServersTemplate = `swagger: "2.0"
info:
  title: One
  version: "1"
host: api.example.com
basePath: %s
schemes: [%s]
paths:
  /p:
    get:
      x-servers: %s
      responses:
        "200":
          description: ok
`
)

// pathServersDocWithScheme is pathServersDoc served over scheme.
func pathServersDocWithScheme(basePath, scheme, servers string, onItem bool) string {
	if onItem {
		return fmt.Sprintf(itemServersTemplate, basePath, scheme, servers)
	}
	return fmt.Sprintf(operationServersTemplate, basePath, scheme, servers)
}

func TestJoinOAS2PathServersFollowTheFold(t *testing.T) {
	tests := []struct {
		name     string
		basePath string
		// scheme is https when empty.
		scheme  string
		servers string
		onItem  bool
		// want is the joined list, or nil when it is left out.
		want []any
		// wantKey is the joined key of /p.
		wantKey     string
		wantDropped []string
	}{
		{
			name: "path item list ending with the prefix", basePath: "/v1", onItem: true,
			servers: `[{url: "https://files.example.com/v1", description: files, x-weight: 1}]`,
			want:    []any{map[string]any{"url": "https://files.example.com", "description": "files", "x-weight": 1}},
			wantKey: "/v1/p",
		},
		{
			name: "operation list ending with the prefix", basePath: "/v1",
			servers: `[{url: "https://files.example.com/v1"}]`,
			want:    []any{map[string]any{"url": "https://files.example.com"}},
			wantKey: "/v1/p",
		},
		{
			name: "a trailing slash", basePath: "/v1", onItem: true,
			servers: `[{url: "https://files.example.com/v1/"}]`,
			want:    []any{map[string]any{"url": "https://files.example.com"}},
			wantKey: "/v1/p",
		},
		{
			name: "a basePath with a trailing slash", basePath: "/v1/", onItem: true,
			servers: `[{url: "https://files.example.com/v1"}]`,
			want:    []any{map[string]any{"url": "https://files.example.com"}},
			wantKey: "/v1/p",
		},
		{
			name: "a relative url", basePath: "/v1", onItem: true,
			servers: `[{url: "/v1"}]`,
			want:    []any{map[string]any{"url": "/"}},
			wantKey: "/v1/p",
		},
		{
			name: "the prefix as a later segment", basePath: "/v1", onItem: true,
			servers: `[{url: "https://files.example.com/api/v1"}]`,
			want:    []any{map[string]any{"url": "https://files.example.com/api"}},
			wantKey: "/v1/p",
		},
		{
			name: "a prefix of two segments", basePath: "/api/v1", onItem: true,
			servers: `[{url: "https://files.example.com/x/api/v1"}]`,
			want:    []any{map[string]any{"url": "https://files.example.com/x"}},
			wantKey: "/api/v1/p",
		},
		{
			name: "a variable in the host", basePath: "/v1",
			servers: `[{url: "https://{region}.example.com/v1", variables: {region: {default: eu, enum: [eu, us]}}}]`,
			want: []any{map[string]any{"url": "https://{region}.example.com",
				"variables": map[string]any{"region": map[string]any{"default": "eu", "enum": []any{"eu", "us"}}}}},
			wantKey: "/v1/p",
		},
		{
			name: "two urls ending with the prefix", basePath: "/v1", onItem: true,
			servers: `[{url: "https://a.example.com/v1"}, {url: "https://b.example.com/api/v1/"}]`,
			want:    []any{map[string]any{"url": "https://a.example.com"}, map[string]any{"url": "https://b.example.com/api"}},
			wantKey: "/v1/p",
		},
		{
			name: "one of two urls not ending with the prefix", basePath: "/v1", onItem: true,
			servers: `[{url: "https://a.example.com/v1"}, {url: "https://b.example.com/storage"}]`,
			wantKey: "/v1/p",
			wantDropped: []string{"x-servers on paths./p of one.yaml is not kept: /v1 is now part of the path key, " +
				"and the list cannot follow it, which takes a list of Server Objects where /v1 can be taken off the end of the path of every url"},
		},
		{
			name: "a url not ending with the prefix", basePath: "/v1",
			servers: `[{url: "https://files.example.com/storage"}]`,
			wantKey: "/v1/p",
			wantDropped: []string{"x-servers on paths./p.get of one.yaml is not kept: /v1 is now part of the path key, " +
				"and the list cannot follow it, which takes a list of Server Objects where /v1 can be taken off the end of the path of every url"},
		},
		{
			name: "a url at the root", basePath: "/v1", onItem: true,
			servers: `[{url: "https://files.example.com"}]`,
			wantKey: "/v1/p",
			wantDropped: []string{"x-servers on paths./p of one.yaml is not kept: /v1 is now part of the path key, " +
				"and the list cannot follow it, which takes a list of Server Objects where /v1 can be taken off the end of the path of every url"},
		},
		{
			name: "the prefix text not on a segment boundary", basePath: "/v1", onItem: true,
			servers: `[{url: "https://files.example.com/xv1"}]`,
			wantKey: "/v1/p",
			wantDropped: []string{"x-servers on paths./p of one.yaml is not kept: /v1 is now part of the path key, " +
				"and the list cannot follow it, which takes a list of Server Objects where /v1 can be taken off the end of the path of every url"},
		},
		{
			name: "a variable in the matching path", basePath: "/v1", onItem: true,
			servers: `[{url: "https://files.example.com/{version}", variables: {version: {default: v1}}}]`,
			wantKey: "/v1/p",
			wantDropped: []string{"x-servers on paths./p of one.yaml is not kept: /v1 is now part of the path key, " +
				"and the list cannot follow it, which takes a list of Server Objects where /v1 can be taken off the end of the path of every url"},
		},
		{
			name: "a value that is not a list", basePath: "/v1", onItem: true,
			servers: `https://files.example.com/v1`,
			wantKey: "/v1/p",
			wantDropped: []string{"x-servers on paths./p of one.yaml is not kept: /v1 is now part of the path key, " +
				"and the list cannot follow it, which takes a list of Server Objects where /v1 can be taken off the end of the path of every url"},
		},
		{
			name: "a list entry with no url", basePath: "/v1", onItem: true,
			servers: `[{description: files}]`,
			wantKey: "/v1/p",
			wantDropped: []string{"x-servers on paths./p of one.yaml is not kept: /v1 is now part of the path key, " +
				"and the list cannot follow it, which takes a list of Server Objects where /v1 can be taken off the end of the path of every url"},
		},
		{
			name: "a list of strings", basePath: "/v1", onItem: true,
			servers: `[https://files.example.com/v1]`,
			wantKey: "/v1/p",
			wantDropped: []string{"x-servers on paths./p of one.yaml is not kept: /v1 is now part of the path key, " +
				"and the list cannot follow it, which takes a list of Server Objects where /v1 can be taken off the end of the path of every url"},
		},
		{
			name: "a url with a query", basePath: "/v1", onItem: true,
			servers: `[{url: "https://files.example.com/v1?x=1"}]`,
			wantKey: "/v1/p",
			wantDropped: []string{"x-servers on paths./p of one.yaml is not kept: /v1 is now part of the path key, " +
				"and the list cannot follow it, which takes a list of Server Objects where /v1 can be taken off the end of the path of every url"},
		},
		{
			name: "a url with a fragment", basePath: "/v1", onItem: true,
			servers: `[{url: "https://files.example.com/v1#f"}]`,
			wantKey: "/v1/p",
			wantDropped: []string{"x-servers on paths./p of one.yaml is not kept: /v1 is now part of the path key, " +
				"and the list cannot follow it, which takes a list of Server Objects where /v1 can be taken off the end of the path of every url"},
		},
		{
			name: "a url with userinfo", basePath: "/v1", onItem: true,
			servers: `[{url: "https://me@files.example.com/v1"}]`,
			wantKey: "/v1/p",
			wantDropped: []string{"x-servers on paths./p of one.yaml is not kept: /v1 is now part of the path key, " +
				"and the list cannot follow it, which takes a list of Server Objects where /v1 can be taken off the end of the path of every url"},
		},
		{
			name: "a host variable with no default", basePath: "/v1", onItem: true,
			servers: `[{url: "https://{region}.example.com/v1"}]`,
			wantKey: "/v1/p",
			wantDropped: []string{"x-servers on paths./p of one.yaml is not kept: /v1 is now part of the path key, " +
				"and the list cannot follow it, which takes a list of Server Objects where /v1 can be taken off the end of the path of every url"},
		},
		{
			name: "a relative url not beginning with a slash", basePath: "/v1", onItem: true,
			servers: `[{url: "v1"}]`,
			wantKey: "/v1/p",
			wantDropped: []string{"x-servers on paths./p of one.yaml is not kept: /v1 is now part of the path key, " +
				"and the list cannot follow it, which takes a list of Server Objects where /v1 can be taken off the end of the path of every url"},
		},
		{
			name: "a relative url beginning with a dot", basePath: "/v1", onItem: true,
			servers: `[{url: "./v1"}]`,
			wantKey: "/v1/p",
			wantDropped: []string{"x-servers on paths./p of one.yaml is not kept: /v1 is now part of the path key, " +
				"and the list cannot follow it, which takes a list of Server Objects where /v1 can be taken off the end of the path of every url"},
		},
		{
			name: "a url that is not a URI", basePath: "/v1", onItem: true,
			servers: `[{url: "https://eu example.com/v1"}]`,
			wantKey: "/v1/p",
			wantDropped: []string{"x-servers on paths./p of one.yaml is not kept: /v1 is now part of the path key, " +
				"and the list cannot follow it, which takes a list of Server Objects where /v1 can be taken off the end of the path of every url"},
		},
		{
			name: "an empty list", basePath: "/v1", onItem: true,
			servers: `[]`,
			want:    []any{},
			wantKey: "/v1/p",
		},
		{
			name: "a document at the root beside one under a prefix", basePath: "/", onItem: true,
			servers: `[{url: "https://files.example.com/storage/"}]`,
			want:    []any{map[string]any{"url": "https://files.example.com/storage/"}},
			wantKey: "/p",
		},
		{
			name: "a document at the root beside one under a prefix, over another scheme", basePath: "/", scheme: "http", onItem: true,
			servers: `[{url: "https://files.example.com/storage/"}]`,
			want:    []any{map[string]any{"url": "https://files.example.com/storage/"}},
			wantKey: "/p",
		},
		{
			name: "the same basePath as the other document", basePath: "/v2", onItem: true,
			servers: `[{url: "https://files.example.com/storage"}]`,
			want:    []any{map[string]any{"url": "https://files.example.com/storage"}},
			wantKey: "/p",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			scheme := tt.scheme
			if scheme == "" {
				scheme = "https"
			}
			one := parseMounted(t, "one.yaml", pathServersDocWithScheme(tt.basePath, scheme, tt.servers, tt.onItem))
			written := one.Document.(*parser.OAS2Document).Paths["/p"]
			before := parser.DeepCopyExtensions(written.Extra)
			beforeOp := parser.DeepCopyExtensions(written.Get.Extra)

			result, err := joinDefault(one, parseMounted(t, "two.yaml", otherPrefix))
			require.NoError(t, err)
			item := result.Document.(*parser.OAS2Document).Paths[tt.wantKey]
			require.NotNil(t, item)
			extra := item.Extra
			if !tt.onItem {
				extra = item.Get.Extra
			}
			list, kept := extra[serversExtension]
			if tt.want == nil {
				assert.False(t, kept)
			} else {
				require.True(t, kept)
				assert.Equal(t, tt.want, list)
			}
			assert.Equal(t, tt.wantDropped, nilIfEmpty(pathServersDropped(result)))

			assert.Equal(t, before, written.Extra, "the input path item is unchanged")
			assert.Equal(t, beforeOp, written.Get.Extra, "the input operation is unchanged")
			if tt.wantKey == "/p" {
				// An unfolded path item is taken as it is, as every other
				// object the join does not change is.
				return
			}
			if source, ok := written.Extra[serversExtension].([]any); ok && kept && len(source) > 0 {
				assert.NotSame(t, &source[0], &list.([]any)[0], "the joined list is a copy")
			}
			if source, ok := written.Get.Extra[serversExtension].([]any); ok && kept && len(source) > 0 {
				assert.NotSame(t, &source[0], &list.([]any)[0], "the joined list is a copy")
			}
		})
	}
}

// Every list a document's fold leaves out is named in one warning, path items
// before their operations and keys in sorted order, on every run.
func TestJoinOAS2PathServersDroppedWarningIsDeterministic(t *testing.T) {
	one := parseMounted(t, "one.yaml", `swagger: "2.0"
info:
  title: One
  version: "1"
host: api.example.com
basePath: /v1
schemes: [https]
paths:
  /b:
    x-servers: [{url: "https://files.example.com/storage"}]
    put:
      x-servers: [{url: "https://files.example.com/storage"}]
      responses:
        "200":
          description: ok
    get:
      x-servers: [{url: "https://files.example.com/storage"}]
      responses:
        "200":
          description: ok
  /a:
    post:
      x-servers: [{url: "https://files.example.com/storage"}]
      responses:
        "200":
          description: ok
  /c:
    get:
      x-servers: [{url: "https://files.example.com/v1"}]
      responses:
        "200":
          description: ok
`)
	want := []string{"x-servers on paths./a.post, paths./b, paths./b.get, paths./b.put of one.yaml are not kept: " +
		"/v1 is now part of the path keys, and the lists cannot follow it, which takes a list of Server Objects where /v1 can be taken off the end of the path of every url"}
	for range 20 {
		result, err := joinDefault(one, parseMounted(t, "two.yaml", otherPrefix))
		require.NoError(t, err)
		require.Equal(t, want, pathServersDropped(result))
		warnings := result.StructuredWarnings.ByCategory(WarnPathServersDropped)
		require.Len(t, warnings, 1)
		assert.Equal(t, "paths./a.post", warnings[0].Path)
	}
}

// A $ref into the document's paths makes the join fold a copy, and the list
// follows the fold in that copy as well.
func TestJoinOAS2PathServersFollowTheFoldThroughAReference(t *testing.T) {
	one := parseMounted(t, "one.yaml", `swagger: "2.0"
info:
  title: One
  version: "1"
host: api.example.com
basePath: /v1
schemes: [https]
paths:
  /p:
    x-servers: [{url: "https://files.example.com/v1"}]
    get:
      x-servers: [{url: "https://files.example.com/storage"}]
      responses:
        "200":
          description: ok
  /alias:
    $ref: '#/paths/~1p'
`)
	result, err := joinDefault(one, parseMounted(t, "two.yaml", otherPrefix))
	require.NoError(t, err)
	joined := result.Document.(*parser.OAS2Document)
	assert.Equal(t, "#/paths/~1v1~1p", joined.Paths["/v1/alias"].Ref)
	assert.Equal(t, []any{map[string]any{"url": "https://files.example.com"}}, joined.Paths["/v1/p"].Extra[serversExtension])
	assert.NotContains(t, joined.Paths["/v1/p"].Get.Extra, serversExtension)
	assert.Equal(t, []string{"x-servers on paths./p.get of one.yaml is not kept: /v1 is now part of the path key, " +
		"and the list cannot follow it, which takes a list of Server Objects where /v1 can be taken off the end of the path of every url"}, pathServersDropped(result))
	assert.Equal(t, []any{map[string]any{"url": "https://files.example.com/v1"}},
		one.Document.(*parser.OAS2Document).Paths["/p"].Extra[serversExtension])
}

// TestJoinOAS2PathServersInvariant joins a path item list for each pair of a
// folded prefix and a url, and checks that a list the join keeps serves the
// path at the URL it served before, and that a list it leaves out is warned of.
func TestJoinOAS2PathServersInvariant(t *testing.T) {
	prefixes := []string{"/v1", "/api/v1", "/v1/x"}
	bases := []string{"https://files.example.com", "https://{region}.example.com", ""}
	paths := []string{"", "/", "/v1", "/v1/", "/api/v1", "/api/v1/", "/xv1", "/v1/x", "/x/v1/x", "/api", "/{seg}/v1", "/v1/{seg}"}

	kept, dropped := 0, 0
	for _, prefix := range prefixes {
		for _, base := range bases {
			for _, path := range paths {
				url := base + path
				if url == "" {
					continue
				}
				name := fmt.Sprintf("prefix=%s url=%s", prefix, url)
				servers := fmt.Sprintf(`[{url: "%s", variables: {region: {default: eu}, seg: {default: v1}}}]`, url)
				one := parseMounted(t, "one.yaml", pathServersDoc(prefix, servers, true))
				result, err := joinDefault(one, parseMounted(t, "two.yaml", otherPrefix))
				require.NoErrorf(t, err, "%s", name)

				item := result.Document.(*parser.OAS2Document).Paths[prefix+"/p"]
				require.NotNilf(t, item, "%s", name)
				list, isKept := item.Extra[serversExtension]
				if !isKept {
					dropped++
					require.Lenf(t, pathServersDropped(result), 1, "%s", name)
					continue
				}
				kept++
				require.Emptyf(t, pathServersDropped(result), "%s", name)
				rewritten := list.([]any)[0].(map[string]any)["url"].(string)
				assert.Equalf(t, strings.TrimRight(url, "/")+"/p", strings.TrimRight(rewritten, "/")+prefix+"/p", "%s", name)
			}
		}
	}
	assert.Positive(t, kept)
	assert.Positive(t, dropped)
	t.Logf("%d kept, %d dropped", kept, dropped)
}

// A path item with no x-servers on it or its operations is placed as it is,
// at no cost.
func TestWithServersFoldedLeavesAnItemWithoutServersAlone(t *testing.T) {
	item := &parser.PathItem{
		Extra: map[string]any{"x-other": 1},
		Get:   &parser.Operation{Extra: map[string]any{"x-other": 1}},
		Put:   &parser.Operation{},
	}
	placed, unfollowed := withServersFolded(item, "/p", "/v1", nil, nil)
	assert.Same(t, item, placed)
	assert.Empty(t, unfollowed)
	assert.Zero(t, testing.AllocsPerRun(10, func() { withServersFolded(item, "/p", "/v1", nil, nil) }))
}

// A path written with no value holds no path item, and a fold moves its key all
// the same.
func TestJoinOAS2FoldsANullPathItem(t *testing.T) {
	one := parseMounted(t, "one.yaml", `swagger: "2.0"
info:
  title: One
  version: "1"
host: api.example.com
basePath: /v1
schemes: [https]
paths:
  /p:
`)
	require.Contains(t, one.Document.(*parser.OAS2Document).Paths, "/p")
	require.Nil(t, one.Document.(*parser.OAS2Document).Paths["/p"])
	result, err := joinDefault(one, parseMounted(t, "two.yaml", otherPrefix))
	require.NoError(t, err)
	joined := result.Document.(*parser.OAS2Document)
	require.Contains(t, joined.Paths, "/v1/p")
	assert.Nil(t, joined.Paths["/v1/p"])
	assert.Empty(t, pathServersDropped(result))
}

// operationFields and operationNames list the operations in one order: each
// field holds the operation parser.GetOperations names as operationNames does.
func TestOperationNamesFollowOperationFields(t *testing.T) {
	item := &parser.PathItem{}
	for i, field := range operationFields(item) {
		*field = &parser.Operation{OperationID: fmt.Sprint(i)}
	}
	operations := parser.GetOperations(item, parser.OASVersion320)
	for i, field := range operationFields(item) {
		require.Containsf(t, operations, operationNames[i], "field %d", i)
		assert.Samef(t, *field, operations[operationNames[i]], "field %d is %s", i, operationNames[i])
	}
}

// inheritSource is a 3.x document whose path item names its own server and
// whose root server is over http, so a join with documents over https gives
// each operation its document's schemes.
const inheritSource = `openapi: 3.0.3
info:
  title: One
  version: "1"
servers:
  - url: http://api.example.com/v1
paths:
  /p:
    servers:
      - url: https://eu.example.com/v1
    get:
      responses:
        "200":
          description: ok
  /plain:
    get:
      responses:
        "200":
          description: ok
`

// A path item's servers kept under x-servers still serve its operations after
// a join states the document's schemes on them, with or without a fold.
func TestJoinOAS2PathServersSurviveStatedSchemesRoundTrip(t *testing.T) {
	others := map[string]string{
		"a fold":  otherPrefix,
		"no fold": strings.Replace(otherPrefix, "basePath: /v2", "basePath: /v1", 1),
	}
	for name, other := range others {
		t.Run(name, func(t *testing.T) {
			source := parseMounted(t, "one.yaml", inheritSource)
			two := parseMounted(t, "two.yaml", other)
			result, err := joinDefault(convertTo(t, source, "2.0"), two)
			require.NoError(t, err)
			require.NotEmpty(t, result.StructuredWarnings.ByCategory(WarnSchemesPerOperation))
			joined := parser.ParseResult{Document: result.Document, SourcePath: "joined.yaml", Version: "2.0", OASVersion: parser.OASVersion20}
			back := convertTo(t, joined, "3.0.3")

			want := append(operationURLs(t, source.Document.(*parser.OAS3Document)),
				operationURLs(t, convertTo(t, two, "3.0.3").Document.(*parser.OAS3Document))...)
			slices.Sort(want)
			assert.Equal(t, want, operationURLs(t, back.Document.(*parser.OAS3Document)))
		})
	}
}

// inheritTemplate is an OAS 2.0 document over http under basePath, whose path
// /p holds the given x-servers YAML on the path item, a get operation stating
// no schemes, and a put operation filled in by the last argument.
const inheritTemplate = `swagger: "2.0"
info:
  title: One
  version: "1"
host: api.example.com
basePath: %s
schemes: [http]
paths:
  /p:
    x-servers: %s
    get:
      responses:
        "200":
          description: ok
    put:
%s      responses:
        "200":
          description: ok
`

// When the join states a document's schemes on an operation, the operation
// is also given the servers list its path item holds, which it inherited.
func TestJoinOAS2OperationTakesThePathItemServers(t *testing.T) {
	eu := []any{map[string]any{"url": "https://eu.example.com", "description": "eu"}}
	euWritten := []any{map[string]any{"url": "https://eu.example.com/v1", "description": "eu"}}
	tests := []struct {
		name     string
		basePath string
		other    string
		servers  string
		put      string
		wantKey  string
		wantItem any
		// wantGet and wantPut are each operation's x-servers, nil for none.
		wantGet any
		wantPut any
		// wantPutSchemes is the put operation's schemes.
		wantPutSchemes []string
		// wantPutNote is the put operation's x-note, nil for none.
		wantPutNote any
		wantDropped []string
	}{
		{
			name: "a fold", basePath: "/v1", other: otherPrefix,
			servers: `[{url: "https://eu.example.com/v1", description: eu}]`,
			wantKey: "/v1/p", wantItem: eu, wantGet: eu, wantPut: eu, wantPutSchemes: []string{"http"},
		},
		{
			name: "no fold", basePath: "/v2", other: otherPrefix,
			servers: `[{url: "https://eu.example.com/v1", description: eu}]`,
			wantKey: "/p", wantItem: euWritten, wantGet: euWritten, wantPut: euWritten, wantPutSchemes: []string{"http"},
		},
		{
			name: "an operation with a list of its own keeps it", basePath: "/v1", other: otherPrefix,
			servers: `[{url: "https://eu.example.com/v1", description: eu}]`,
			put: `      x-servers: [{url: "https://own.example.com/v1"}]
`,
			wantKey: "/v1/p", wantItem: eu, wantGet: eu,
			wantPut: []any{map[string]any{"url": "https://own.example.com"}}, wantPutSchemes: []string{"http"},
		},
		{
			name: "an operation stating its own schemes is given neither", basePath: "/v1", other: otherPrefix,
			servers: `[{url: "https://eu.example.com/v1", description: eu}]`,
			put: `      schemes: [https]
`,
			wantKey: "/v1/p", wantItem: eu, wantGet: eu, wantPutSchemes: []string{"https"},
		},
		{
			name: "a list left out by the fold gives nothing", basePath: "/v1", other: otherPrefix,
			servers: `[{url: "https://eu.example.com/storage"}]`,
			wantKey: "/v1/p", wantPutSchemes: []string{"http"},
			wantDropped: []string{"x-servers on paths./p of one.yaml is not kept: /v1 is now part of the path key, " +
				"and the list cannot follow it, which takes a list of Server Objects where /v1 can be taken off the end of the path of every url"},
		},
		{
			name: "an operation with other extensions keeps them", basePath: "/v1", other: otherPrefix,
			servers: `[{url: "https://eu.example.com/v1", description: eu}]`,
			put: `      x-note: kept
`,
			wantKey: "/v1/p", wantItem: eu, wantGet: eu, wantPut: eu, wantPutSchemes: []string{"http"},
			wantPutNote: "kept",
		},
		{
			name: "an empty list gives nothing", basePath: "/v1", other: otherPrefix,
			servers: `[]`,
			wantKey: "/v1/p", wantItem: []any{}, wantPutSchemes: []string{"http"},
		},
		{
			name: "a value that is not a servers list gives nothing", basePath: "/v2", other: otherPrefix,
			servers: `https://eu.example.com/v1`,
			wantKey: "/p", wantItem: "https://eu.example.com/v1", wantPutSchemes: []string{"http"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			one := parseMounted(t, "one.yaml", fmt.Sprintf(inheritTemplate, tt.basePath, tt.servers, tt.put))
			written := one.Document.(*parser.OAS2Document).Paths["/p"]
			before := written.DeepCopy()

			result, err := joinDefault(one, parseMounted(t, "two.yaml", tt.other))
			require.NoError(t, err)
			item := result.Document.(*parser.OAS2Document).Paths[tt.wantKey]
			require.NotNil(t, item)

			got := func(extra map[string]any) any { return extra[serversExtension] }
			assert.Equal(t, tt.wantItem, got(item.Extra))
			assert.Equal(t, tt.wantGet, got(item.Get.Extra))
			assert.Equal(t, tt.wantPut, got(item.Put.Extra))
			assert.Equal(t, []string{"http"}, item.Get.Schemes)
			assert.Equal(t, tt.wantPutSchemes, item.Put.Schemes)
			assert.Equal(t, tt.wantPutNote, item.Put.Extra["x-note"])
			assert.Equal(t, tt.wantDropped, nilIfEmpty(pathServersDropped(result)))
			assert.Equal(t, before, written, "the input path item is unchanged")

			if list, ok := got(item.Get.Extra).([]any); ok && len(list) > 0 {
				itemList := got(item.Extra).([]any)
				assert.NotSame(t, &itemList[0], &list[0], "the operation's list is its own")
				list[0].(map[string]any)["url"] = "edited"
				assert.NotEqual(t, "edited", itemList[0].(map[string]any)["url"])
			}
		})
	}
}
