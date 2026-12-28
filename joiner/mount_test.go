package joiner

import (
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unsafe"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/parser"
)

// parseMounted parses spec and names it, so a message can be checked for the
// document it blames.
func parseMounted(t *testing.T, name, spec string) parser.ParseResult {
	t.Helper()
	res, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	require.NoError(t, err)
	require.Empty(t, res.Errors)
	res.SourcePath = name
	return *res
}

// joinDefault joins with the default configuration, whose path strategy fails
// on a collision.
func joinDefault(docs ...parser.ParseResult) (*JoinResult, error) {
	return New(DefaultConfig()).JoinParsed(docs)
}

func warningsOf(result *JoinResult, category WarningCategory) []*JoinWarning {
	var found []*JoinWarning
	for _, w := range result.StructuredWarnings {
		if w.Category == category {
			found = append(found, w)
		}
	}
	return found
}

func serverURLs(servers []*parser.Server) []string {
	urls := make([]string, 0, len(servers))
	for _, server := range servers {
		urls = append(urls, server.URL)
	}
	return urls
}

const swaggerV1Pets = `swagger: "2.0"
info:
  title: First
  version: 1.0.0
host: api.example.com
basePath: /v1
schemes:
  - https
paths:
  /pets:
    get:
      operationId: listPetsV1
      responses:
        "200":
          description: ok
`

const swaggerV2Pets = `swagger: "2.0"
info:
  title: Second
  version: 1.0.0
host: api.example.com
basePath: /v2
schemes:
  - https
paths:
  /pets:
    get:
      operationId: listPetsV2
      responses:
        "200":
          description: ok
`

const swaggerRootV1Pets = `swagger: "2.0"
info:
  title: Third
  version: 1.0.0
host: api.example.com
schemes:
  - https
paths:
  /v1/pets:
    get:
      operationId: listPetsRoot
      responses:
        "200":
          description: ok
`

// Two documents served under different base paths keep every operation at the
// URL its own document gives it, in either order.
func TestJoinFoldsDifferingBasePathIntoKeys(t *testing.T) {
	for _, order := range [][2]string{{swaggerV1Pets, swaggerV2Pets}, {swaggerV2Pets, swaggerV1Pets}} {
		first, second := parseMounted(t, "first.yaml", order[0]), parseMounted(t, "second.yaml", order[1])
		before := first.Document.(*parser.OAS2Document).DeepCopy()

		result, err := joinDefault(first, second)
		require.NoError(t, err)

		joined := result.Document.(*parser.OAS2Document)
		assert.Equal(t, []string{"/v1/pets", "/v2/pets"}, maputil.SortedKeys(joined.Paths))
		assert.Equal(t, "listPetsV1", joined.Paths["/v1/pets"].Get.OperationID)
		assert.Equal(t, "listPetsV2", joined.Paths["/v2/pets"].Get.OperationID)
		assert.Contains(t, []*parser.PathItem{
			first.Document.(*parser.OAS2Document).Paths["/pets"], second.Document.(*parser.OAS2Document).Paths["/pets"],
		}, joined.Paths["/v1/pets"])
		assert.Same(t, joined.Paths["/v1/pets"], func() *parser.PathItem {
			for _, doc := range []parser.ParseResult{first, second} {
				if source := doc.Document.(*parser.OAS2Document); source.BasePath == "/v1" {
					return source.Paths["/pets"]
				}
			}
			return nil
		}(), "a path item that only takes a new key is not copied")
		assert.Empty(t, joined.BasePath)
		assert.Equal(t, "api.example.com", joined.Host)

		folded := warningsOf(result, WarnPathPrefixFolded)
		require.Len(t, folded, 2)
		assert.Equal(t, "first.yaml", folded[0].SourceFile)
		assert.Equal(t, "second.yaml", folded[1].SourceFile)

		assert.True(t, before.Equals(first.Document.(*parser.OAS2Document)), "the input is left as it was")
	}
}

func TestFoldWarningSaysWhichPrefixWentWhere(t *testing.T) {
	result, err := joinDefault(parseMounted(t, "first.yaml", swaggerV1Pets), parseMounted(t, "second.yaml", swaggerV2Pets))
	require.NoError(t, err)
	folded := warningsOf(result, WarnPathPrefixFolded)
	require.Len(t, folded, 2)
	assert.Equal(t, "second.yaml: basePath '/v2' is part of its path keys in the joined document, since the documents are served under different prefixes", folded[1].Message)
}

// A path written out in full and one reached through a base path are the same
// URL, which is a collision.
func TestJoinFindsCollisionAcrossBasePath(t *testing.T) {
	for _, order := range [][2]string{{swaggerV1Pets, swaggerRootV1Pets}, {swaggerRootV1Pets, swaggerV1Pets}} {
		_, err := joinDefault(parseMounted(t, "first.yaml", order[0]), parseMounted(t, "second.yaml", order[1]))
		var collision *CollisionError
		require.ErrorAs(t, err, &collision)
		assert.Equal(t, "/v1/pets", collision.Key)
		assert.Equal(t, "first.yaml", collision.FirstFile)
		assert.Equal(t, "second.yaml", collision.SecondFile)
	}
}

// The other strategies see the folded keys too, so accept-left keeps an
// operation that overlaps no other.
func TestAcceptLeftKeepsBothBasePaths(t *testing.T) {
	config := DefaultConfig()
	config.PathStrategy = StrategyAcceptLeft
	result, err := New(config).JoinParsed([]parser.ParseResult{
		parseMounted(t, "first.yaml", swaggerV1Pets), parseMounted(t, "second.yaml", swaggerV2Pets),
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"/v1/pets", "/v2/pets"}, maputil.SortedKeys(result.Document.(*parser.OAS2Document).Paths))
	assert.Empty(t, warningsOf(result, WarnPathCollision))
}

func TestEqualBasePathsJoinUnchanged(t *testing.T) {
	tests := []struct {
		name          string
		first, second string
		wantBasePath  string
	}{
		{name: "the same", first: "/v1", second: "/v1", wantBasePath: "/v1"},
		{name: "a trailing slash", first: "/v1", second: "/v1/", wantBasePath: "/v1"},
		{name: "root and none", first: "/", second: "", wantBasePath: "/"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			first := &parser.OAS2Document{
				Swagger: "2.0", OASVersion: parser.OASVersion20, Info: &parser.Info{Title: "a", Version: "1"},
				BasePath: tt.first,
				Paths:    parser.Paths{"/pets": &parser.PathItem{Get: &parser.Operation{OperationID: "a"}}},
			}
			second := &parser.OAS2Document{
				Swagger: "2.0", OASVersion: parser.OASVersion20, Info: &parser.Info{Title: "b", Version: "1"},
				BasePath: tt.second,
				Paths:    parser.Paths{"/cats": &parser.PathItem{Get: &parser.Operation{OperationID: "b"}}},
			}
			result, err := joinDefault(parsedAsOAS2(first, "first.yaml"), parsedAsOAS2(second, "second.yaml"))
			require.NoError(t, err)

			joined := result.Document.(*parser.OAS2Document)
			assert.Equal(t, []string{"/cats", "/pets"}, maputil.SortedKeys(joined.Paths))
			assert.Equal(t, tt.wantBasePath, joined.BasePath)
			assert.Empty(t, warningsOf(result, WarnPathPrefixFolded))
			assert.Same(t, first.Paths["/pets"], joined.Paths["/pets"], "nothing is copied when nothing moves")
		})
	}
}

func parsedAsOAS2(doc *parser.OAS2Document, sourcePath string) parser.ParseResult {
	return parser.ParseResult{
		Document:     doc,
		Version:      "2.0",
		OASVersion:   parser.OASVersion20,
		SourcePath:   sourcePath,
		SourceFormat: parser.SourceFormatYAML,
	}
}

func swaggerAt(host string, schemes []string, path, operationID string) *parser.OAS2Document {
	return &parser.OAS2Document{
		Swagger: "2.0", OASVersion: parser.OASVersion20, Info: &parser.Info{Title: operationID, Version: "1"},
		Host: host, Schemes: schemes,
		Paths: parser.Paths{path: &parser.PathItem{Get: &parser.Operation{OperationID: operationID}}},
	}
}

// OAS 2.0 names one host for the whole document, so two cannot both be kept.
func TestDifferingHostIsRefused(t *testing.T) {
	tests := []struct {
		name          string
		first, second string
		wantErr       string
	}{
		{
			name: "two hosts", first: "a.example.com", second: "b.example.com",
			wantErr: `joiner: first.yaml is served at host 'a.example.com' and second.yaml at host 'b.example.com': OAS 2.0 has one host for every path, so the two cannot be joined`,
		},
		{
			name: "one names none", first: "a.example.com", second: "",
			wantErr: `joiner: first.yaml is served at host 'a.example.com' and second.yaml names no host: OAS 2.0 has one host for every path, so the two cannot be joined`,
		},
		{
			name: "the first names none", first: "", second: "b.example.com",
			wantErr: `joiner: first.yaml names no host and second.yaml is served at host 'b.example.com': OAS 2.0 has one host for every path, so the two cannot be joined`,
		},
		{name: "case alone", first: "API.example.com", second: "api.example.com"},
		{name: "neither names one"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := joinDefault(
				parsedAsOAS2(swaggerAt(tt.first, nil, "/pets", "a"), "first.yaml"),
				parsedAsOAS2(swaggerAt(tt.second, nil, "/cats", "b"), "second.yaml"),
			)
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.EqualError(t, err, tt.wantErr)
		})
	}
}

// Schemes that differ go onto each operation, which OAS 2.0 lets state its own.
func TestDifferingSchemesGoOntoOperations(t *testing.T) {
	first := swaggerAt("api.example.com", []string{"https"}, "/pets", "a")
	second := swaggerAt("api.example.com", []string{"http", "https"}, "/cats", "b")
	second.Paths["/cats"].Post = &parser.Operation{OperationID: "own", Schemes: []string{"wss"}}
	third := swaggerAt("api.example.com", nil, "/dogs", "c")

	result, err := joinDefault(parsedAsOAS2(first, "first.yaml"), parsedAsOAS2(second, "second.yaml"), parsedAsOAS2(third, "third.yaml"))
	require.NoError(t, err)

	joined := result.Document.(*parser.OAS2Document)
	assert.Nil(t, joined.Schemes)
	assert.Equal(t, []string{"https"}, joined.Paths["/pets"].Get.Schemes)
	assert.Equal(t, []string{"http", "https"}, joined.Paths["/cats"].Get.Schemes)
	assert.Equal(t, []string{"wss"}, joined.Paths["/cats"].Post.Schemes)
	assert.Nil(t, joined.Paths["/dogs"].Get.Schemes, "a document naming no scheme is served by the one it was read over")
	assert.Len(t, warningsOf(result, WarnSchemesPerOperation), 1)

	assert.Nil(t, first.Paths["/pets"].Get.Schemes, "the input is left as it was")
	assert.Nil(t, second.Paths["/cats"].Get.Schemes, "the input is left as it was")
	joined.Paths["/cats"].Get.Schemes[0] = "changed"
	assert.Equal(t, []string{"http", "https"}, second.Schemes, "the schemes are copied, not shared")
}

func TestEqualSchemesStayAtTheRoot(t *testing.T) {
	first := swaggerAt("", []string{"https", "http"}, "/pets", "a")
	second := swaggerAt("", []string{"HTTP", "https"}, "/cats", "b")

	result, err := joinDefault(parsedAsOAS2(first, "first.yaml"), parsedAsOAS2(second, "second.yaml"))
	require.NoError(t, err)

	joined := result.Document.(*parser.OAS2Document)
	assert.Equal(t, []string{"https", "http"}, joined.Schemes)
	assert.Nil(t, joined.Paths["/cats"].Get.Schemes)
	assert.Empty(t, warningsOf(result, WarnSchemesPerOperation))
}

const swaggerWithPathRefs = `swagger: "2.0"
info:
  title: Refs
  version: 1.0.0
host: api.example.com
basePath: /v2
paths:
  /pets:
    get:
      operationId: listPets
      responses:
        "200":
          description: ok
          schema:
            type: object
  /animals:
    $ref: '#/paths/~1pets'
  /pets/{id}:
    get:
      operationId: getPet
      responses:
        "200":
          description: ok
          schema:
            $ref: '#/paths/~1pets/get/responses/200/schema'
definitions:
  Listing:
    $ref: '#/paths/~1pets/get/responses/200/schema'
  Encoded:
    $ref: '#/paths/~1pets~1%7Bid%7D/get/responses/200/schema'
`

// A reference into paths names a key, so it follows the key.
func TestReferencesIntoPathsFollowAFoldedKey(t *testing.T) {
	first := parseMounted(t, "first.yaml", swaggerV1Pets)
	second := parseMounted(t, "second.yaml", swaggerWithPathRefs)
	before := second.Document.(*parser.OAS2Document).DeepCopy()

	result, err := joinDefault(first, second)
	require.NoError(t, err)

	joined := result.Document.(*parser.OAS2Document)
	require.Contains(t, joined.Paths, "/v2/animals")
	assert.Equal(t, "#/paths/~1v2~1pets", joined.Paths["/v2/animals"].Ref)
	assert.Equal(t, "#/paths/~1v2~1pets/get/responses/200/schema", joined.Paths["/v2/pets/{id}"].Get.Responses.Codes["200"].Schema.Ref)
	assert.Equal(t, "#/paths/~1v2~1pets/get/responses/200/schema", joined.Definitions["Listing"].Ref)
	assert.Equal(t, "#/paths/~1v2~1pets~1{id}/get/responses/200/schema", joined.Definitions["Encoded"].Ref)

	assert.True(t, before.Equals(second.Document.(*parser.OAS2Document)), "the input is left as it was")
}

func openAPIAt(servers []*parser.Server, path, operationID string) *parser.OAS3Document {
	return &parser.OAS3Document{
		OpenAPI: "3.0.3", OASVersion: parser.OASVersion303, Info: &parser.Info{Title: operationID, Version: "1"},
		Servers: servers,
		Paths:   parser.Paths{path: &parser.PathItem{Get: &parser.Operation{OperationID: operationID}}},
	}
}

func servers(urls ...string) []*parser.Server {
	list := make([]*parser.Server, 0, len(urls))
	for _, url := range urls {
		list = append(list, &parser.Server{URL: url})
	}
	return list
}

func joinOAS3(t *testing.T, config JoinerConfig, docs ...*parser.OAS3Document) (*parser.OAS3Document, *JoinResult) {
	t.Helper()
	parsed := make([]parser.ParseResult, 0, len(docs))
	names := []string{"first.yaml", "second.yaml", "third.yaml"}
	for i, doc := range docs {
		parsed = append(parsed, parsedAs(doc, names[i]))
	}
	result, err := New(config).JoinParsed(parsed)
	require.NoError(t, err)
	return result.Document.(*parser.OAS3Document), result
}

// Documents served under different prefixes keep each operation at its URL: the
// path part joins the key and the rest of the server stays on the path item.
func TestJoinFoldsDifferingServerPathIntoKeys(t *testing.T) {
	for _, mergeArrays := range []bool{true, false} {
		first := openAPIAt(servers("https://a.example.com/v1", "https://staging.a.example.com/v1/"), "/pets", "a")
		second := openAPIAt(servers("https://b.example.com/v2"), "/pets", "b")
		before := first.DeepCopy()

		config := DefaultConfig()
		config.MergeArrays = mergeArrays
		joined, result := joinOAS3(t, config, first, second)

		assert.Equal(t, []string{"/v1/pets", "/v2/pets"}, maputil.SortedKeys(joined.Paths))
		assert.Nil(t, joined.Servers)
		assert.Equal(t, []string{"https://a.example.com", "https://staging.a.example.com"}, serverURLs(joined.Paths["/v1/pets"].Servers))
		assert.Equal(t, []string{"https://b.example.com"}, serverURLs(joined.Paths["/v2/pets"].Servers))
		assert.Equal(t, "a", joined.Paths["/v1/pets"].Get.OperationID)

		assert.Len(t, warningsOf(result, WarnPathPrefixFolded), 2)
		assert.Len(t, warningsOf(result, WarnServersPerPath), 1)
		assert.True(t, before.Equals(first), "the input is left as it was")
		assert.Nil(t, first.Paths["/pets"].Servers, "the input is left as it was")
	}
}

func TestServersPerPathWarningText(t *testing.T) {
	_, result := joinOAS3(t, DefaultConfig(),
		openAPIAt(servers("https://a.example.com/v1"), "/pets", "a"),
		openAPIAt(servers("https://b.example.com/v2"), "/pets", "b"),
	)
	moved := warningsOf(result, WarnServersPerPath)
	require.Len(t, moved, 1)
	assert.Equal(t, "the documents name different servers, so each document's servers are stated on its own path items and the joined document has none of its own", moved[0].Message)
	folded := warningsOf(result, WarnPathPrefixFolded)
	require.Len(t, folded, 2)
	assert.Equal(t, "second.yaml: server path '/v2' is part of its path keys in the joined document, since the documents are served under different prefixes", folded[1].Message)
}

// Hosts that differ under one prefix need no new keys: the servers alone say it.
func TestSamePrefixOnDifferentHostsKeepsKeys(t *testing.T) {
	joined, result := joinOAS3(t, DefaultConfig(),
		openAPIAt(servers("https://a.example.com/v1"), "/pets", "a"),
		openAPIAt(servers("https://b.example.com/v1"), "/cats", "b"),
	)
	assert.Equal(t, []string{"/cats", "/pets"}, maputil.SortedKeys(joined.Paths))
	assert.Nil(t, joined.Servers)
	assert.Equal(t, []string{"https://a.example.com/v1"}, serverURLs(joined.Paths["/pets"].Servers))
	assert.Equal(t, []string{"https://b.example.com/v1"}, serverURLs(joined.Paths["/cats"].Servers))
	assert.Empty(t, warningsOf(result, WarnPathPrefixFolded))
}

// Equal server lists are one list, stated once at the root.
func TestEqualServersStayAtTheRoot(t *testing.T) {
	first := openAPIAt(servers("https://a.example.com/v1", "https://a.example.com/beta"), "/pets", "a")
	second := openAPIAt(servers("https://a.example.com/v1", "https://a.example.com/beta"), "/cats", "b")

	joined, result := joinOAS3(t, DefaultConfig(), first, second)

	assert.Equal(t, []string{"/cats", "/pets"}, maputil.SortedKeys(joined.Paths))
	assert.Equal(t, []string{"https://a.example.com/v1", "https://a.example.com/beta"}, serverURLs(joined.Servers))
	assert.Same(t, first.Paths["/pets"], joined.Paths["/pets"], "nothing is copied when nothing moves")
	assert.Empty(t, warningsOf(result, WarnServersPerPath))
}

func TestAbsentAndEmptyServersAreEqual(t *testing.T) {
	joined, result := joinOAS3(t, DefaultConfig(),
		openAPIAt(nil, "/pets", "a"),
		openAPIAt([]*parser.Server{}, "/cats", "b"),
	)
	assert.Empty(t, joined.Servers)
	assert.Nil(t, joined.Paths["/cats"].Servers)
	assert.Empty(t, warningsOf(result, WarnServersPerPath))
}

// A document with no single fixed prefix keeps its keys and its servers whole.
func TestUnfoldableServersKeepKeysAndServers(t *testing.T) {
	versioned := &parser.Server{
		URL:       "https://c.example.com/{version}",
		Variables: map[string]parser.ServerVariable{"version": {Default: "v1", Enum: []string{"v1", "v2"}}},
	}
	tests := []struct {
		name    string
		servers []*parser.Server
	}{
		{name: "several path parts", servers: servers("https://c.example.com/v1", "https://c.example.com/beta")},
		{name: "a variable in the path", servers: []*parser.Server{versioned}},
		{name: "relative to the document", servers: servers("v1")},
		{name: "a query", servers: servers("https://c.example.com/v1?tenant=a")},
		{name: "unreadable", servers: servers("https://c.example.com:port/v1")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			joined, result := joinOAS3(t, DefaultConfig(),
				openAPIAt(servers("https://a.example.com/v1"), "/pets", "a"),
				openAPIAt(tt.servers, "/orders", "c"),
			)
			assert.Equal(t, []string{"/orders", "/v1/pets"}, maputil.SortedKeys(joined.Paths))
			assert.Equal(t, tt.servers, joined.Paths["/orders"].Servers)
			assert.NotSame(t, tt.servers[0], joined.Paths["/orders"].Servers[0], "a server is copied, not shared")
			assert.Equal(t, []string{"https://a.example.com"}, serverURLs(joined.Paths["/v1/pets"].Servers))
			require.Len(t, warningsOf(result, WarnPathPrefixFolded), 1)
		})
	}
}

// A variable outside the path part leaves the prefix fixed, and stays with the
// server.
func TestVariableInHostStillFolds(t *testing.T) {
	regional := &parser.Server{
		URL:       "https://{region}.b.example.com/v2/",
		Variables: map[string]parser.ServerVariable{"region": {Default: "eu"}},
	}
	joined, _ := joinOAS3(t, DefaultConfig(),
		openAPIAt(servers("https://a.example.com/v1"), "/pets", "a"),
		openAPIAt([]*parser.Server{regional}, "/pets", "b"),
	)
	require.Contains(t, joined.Paths, "/v2/pets")
	kept := joined.Paths["/v2/pets"].Servers
	require.Len(t, kept, 1)
	assert.Equal(t, "https://{region}.b.example.com", kept[0].URL)
	assert.Equal(t, regional.Variables, kept[0].Variables)
}

func TestRelativeServerPathFolds(t *testing.T) {
	second := openAPIAt(nil, "/pets", "b")
	joined, result := joinOAS3(t, DefaultConfig(), openAPIAt(servers("/v1"), "/pets", "a"), second)
	assert.Equal(t, []string{"/pets", "/v1/pets"}, maputil.SortedKeys(joined.Paths))
	assert.Equal(t, []string{"/"}, serverURLs(joined.Paths["/v1/pets"].Servers))
	assert.Nil(t, joined.Paths["/pets"].Servers)
	assert.Same(t, second.Paths["/pets"], joined.Paths["/pets"], "an item with no servers to state is not copied")
	folded := warningsOf(result, WarnPathPrefixFolded)
	require.Len(t, folded, 1, "a document served at the root has nothing folded")
	assert.Equal(t, "first.yaml", folded[0].SourceFile)
}

// A path item that names its own servers is not served under the document's, so
// neither its key nor its servers change. One that holds an operation naming
// its own keeps its key and states the document's servers whole.
func TestPathItemWithOwnServersIsLeftAlone(t *testing.T) {
	first := openAPIAt(servers("https://a.example.com/v1"), "/pets", "a")
	first.Paths["/files"] = &parser.PathItem{
		Servers: servers("https://files.example.com"),
		Get:     &parser.Operation{OperationID: "files"},
	}
	first.Paths["/mixed"] = &parser.PathItem{
		Get:  &parser.Operation{OperationID: "plain"},
		Post: &parser.Operation{OperationID: "own", Servers: servers("https://upload.example.com")},
	}
	first.Paths["/custom"] = &parser.PathItem{
		AdditionalOperations: map[string]*parser.Operation{"PURGE": {Servers: servers("https://purge.example.com")}},
	}

	joined, _ := joinOAS3(t, DefaultConfig(), first, openAPIAt(servers("https://b.example.com/v2"), "/pets", "b"))

	assert.Equal(t, []string{"/custom", "/files", "/mixed", "/v1/pets", "/v2/pets"}, maputil.SortedKeys(joined.Paths))
	assert.Same(t, first.Paths["/files"], joined.Paths["/files"])
	assert.Equal(t, []string{"https://a.example.com/v1"}, serverURLs(joined.Paths["/mixed"].Servers),
		"the operation with no servers of its own is still served under the document's")
	assert.Equal(t, []string{"https://upload.example.com"}, serverURLs(joined.Paths["/mixed"].Post.Servers))
	assert.Equal(t, []string{"https://a.example.com/v1"}, serverURLs(joined.Paths["/custom"].Servers))
	assert.Nil(t, first.Paths["/mixed"].Servers, "the input is left as it was")
}

// A key that could not be folded can still meet another document's key. One key
// cannot hold both, so the strategy decides, and the error says why they differ.
func TestCollisionOfPathsServedAtDifferentURLs(t *testing.T) {
	first := parsedAs(openAPIAt(servers("https://a.example.com/v1", "https://a.example.com/beta"), "/pets", "a"), "first.yaml")
	second := parsedAs(openAPIAt(servers("https://b.example.com/v1", "https://b.example.com/beta"), "/pets", "b"), "second.yaml")

	_, err := joinDefault(first, second)

	var collision *CollisionError
	require.ErrorAs(t, err, &collision)
	assert.Equal(t, "/pets", collision.Key)
	assert.EqualError(t, err, "joiner: collision in paths: '/pets'\n"+
		"  First defined in:  first.yaml at paths./pets\n"+
		"  Also defined in:   second.yaml at paths./pets\n"+
		"  The two are served at different URLs, which one path key cannot say\n"+
		"  Strategy: fail (set --path-strategy to 'accept-left' or 'accept-right' to resolve)")
}

// A path item written as a $ref takes its servers beside the $ref, unless the
// item it names states its own.
func TestReferencedPathItemTakesServersBesideTheRef(t *testing.T) {
	first := openAPIAt(servers("https://a.example.com/v1"), "/pets", "a")
	first.OpenAPI, first.OASVersion = "3.1.0", parser.OASVersion310
	first.Paths["/shared"] = &parser.PathItem{Ref: "#/components/pathItems/Shared"}
	first.Paths["/elsewhere"] = &parser.PathItem{Ref: "#/components/pathItems/Elsewhere"}
	first.Components = &parser.Components{PathItems: map[string]*parser.PathItem{
		"Shared":    {Get: &parser.Operation{OperationID: "shared"}},
		"Elsewhere": {Servers: servers("https://else.example.com"), Get: &parser.Operation{OperationID: "else"}},
	}}
	first.Paths["/own"] = &parser.PathItem{Servers: servers("https://own.example.com"), Get: &parser.Operation{OperationID: "own"}}
	first.Paths["/alias"] = &parser.PathItem{Ref: "#/paths/~1own"}
	second := openAPIAt(servers("https://b.example.com/v2"), "/pets", "b")
	second.OpenAPI, second.OASVersion = "3.1.0", parser.OASVersion310

	parsed := []parser.ParseResult{parsedAs(first, "first.yaml"), parsedAs(second, "second.yaml")}
	for i := range parsed {
		parsed[i].Version, parsed[i].OASVersion = "3.1.0", parser.OASVersion310
	}
	result, err := New(DefaultConfig()).JoinParsed(parsed)
	require.NoError(t, err)
	joined := result.Document.(*parser.OAS3Document)

	require.Contains(t, joined.Paths, "/v1/shared")
	assert.Equal(t, "#/components/pathItems/Shared", joined.Paths["/v1/shared"].Ref)
	assert.Equal(t, []string{"https://a.example.com"}, serverURLs(joined.Paths["/v1/shared"].Servers))
	require.Contains(t, joined.Paths, "/elsewhere")
	assert.Same(t, first.Paths["/elsewhere"], joined.Paths["/elsewhere"])
	require.Contains(t, joined.Paths, "/alias", "a path item naming another path's is read the same way")
	assert.Same(t, first.Paths["/alias"], joined.Paths["/alias"])
}

// Two documents may each write null for a path, which is still a collision.
func TestNullPathItemsCollideWithoutServers(t *testing.T) {
	doc := func(id string) parser.ParseResult {
		d := openAPIAt(nil, "/pets", id)
		d.Paths["/nothing"] = nil
		d.Paths["/pets"] = nil
		return parsedAs(d, id+".yaml")
	}
	_, err := joinDefault(doc("first"), doc("second"))
	require.EqualError(t, err, "joiner: 2 collisions in paths:\n"+
		"  '/nothing'\n"+
		"  '/pets'\n"+
		"  First defined in:  first.yaml\n"+
		"  Also defined in:   second.yaml\n"+
		"  Strategy: fail (set --path-strategy to 'accept-left' or 'accept-right' to resolve)")
}

const openAPIWithPathRefs = `openapi: 3.0.3
info:
  title: Refs
  version: 1.0.0
servers:
  - url: https://b.example.com/v2
paths:
  /pets:
    get:
      operationId: listPets
      parameters:
        - name: limit
          in: query
          schema:
            type: integer
      responses:
        "200":
          description: ok
          links:
            next:
              operationRef: '#/paths/~1pets~1{id}/get'
            byId:
              operationId: getPet
            elsewhere:
              operationRef: 'https://other.example.com/openapi.yaml#/paths/~1pets/get'
  /pets/{id}:
    get:
      operationId: getPet
      parameters:
        - $ref: '#/paths/~1pets/get/parameters/0'
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema:
                $ref: '#/components/schemas/Pet'
components:
  schemas:
    Pet:
      type: object
  links:
    First:
      operationRef: '#/paths/~1pets/get'
`

func TestOperationRefAndReferencesFollowAFoldedKeyOAS3(t *testing.T) {
	first := parsedAs(openAPIAt(servers("https://a.example.com/v1"), "/pets", "a"), "first.yaml")
	second := parseMounted(t, "second.yaml", openAPIWithPathRefs)
	before := second.Document.(*parser.OAS3Document).DeepCopy()

	result, err := joinDefault(first, second)
	require.NoError(t, err)
	joined := result.Document.(*parser.OAS3Document)

	links := joined.Paths["/v2/pets"].Get.Responses.Codes["200"].Links
	assert.Equal(t, "#/paths/~1v2~1pets~1{id}/get", links["next"].OperationRef)
	assert.Empty(t, links["byId"].OperationRef)
	assert.Equal(t, "https://other.example.com/openapi.yaml#/paths/~1pets/get", links["elsewhere"].OperationRef,
		"a reference into another document names that document's keys")
	assert.Equal(t, "#/paths/~1v2~1pets/get/parameters/0", joined.Paths["/v2/pets/{id}"].Get.Parameters[0].Ref)
	assert.Equal(t, "#/components/schemas/Pet",
		joined.Paths["/v2/pets/{id}"].Get.Responses.Codes["200"].Content["application/json"].Schema.Ref)
	assert.Equal(t, "#/paths/~1v2~1pets/get", joined.Components.Links["First"].OperationRef)

	assert.True(t, before.Equals(second.Document.(*parser.OAS3Document)), "the input is left as it was")
}

// A join that collides on several paths says so for all of them, in order, the
// same way on every run.
func TestEveryCollidingPathIsReported(t *testing.T) {
	doc := func(operationSuffix string) *parser.OAS3Document {
		d := openAPIAt(nil, "/b", "b"+operationSuffix)
		for _, path := range []string{"/a", "/c", "/d", "/e", "/f", "/g", "/h"} {
			d.Paths[path] = &parser.PathItem{Get: &parser.Operation{OperationID: path + operationSuffix}}
		}
		return d
	}
	const want = "joiner: 8 collisions in paths:\n" +
		"  '/a'\n  '/b'\n  '/c'\n  '/d'\n  '/e'\n  '/f'\n  '/g'\n  '/h'\n" +
		"  First defined in:  first.yaml\n" +
		"  Also defined in:   second.yaml\n" +
		"  Strategy: fail (set --path-strategy to 'accept-left' or 'accept-right' to resolve)"

	for range 20 {
		_, err := joinDefault(parsedAs(doc("1"), "first.yaml"), parsedAs(doc("2"), "second.yaml"))
		require.EqualError(t, err, want)

		var collisions *CollisionsError
		require.ErrorAs(t, err, &collisions)
		assert.Len(t, collisions.Collisions, 8)
		var first *CollisionError
		require.ErrorAs(t, err, &first)
		assert.Equal(t, "/a", first.Key)
	}
}

// Paths first defined by different documents are grouped by the pair that
// collides.
func TestCollidingPathsNameTheDocumentEachCameFrom(t *testing.T) {
	_, err := joinDefault(
		parsedAs(openAPIAt(nil, "/a", "a1"), "first.yaml"),
		parsedAs(openAPIAt(nil, "/b", "b1"), "second.yaml"),
		parsedAs(func() *parser.OAS3Document {
			d := openAPIAt(nil, "/a", "a3")
			d.Paths["/b"] = &parser.PathItem{Get: &parser.Operation{OperationID: "b3"}}
			return d
		}(), "third.yaml"),
	)
	require.EqualError(t, err, "joiner: 2 collisions in paths:\n"+
		"  '/a'\n"+
		"  First defined in:  first.yaml\n"+
		"  Also defined in:   third.yaml\n"+
		"  '/b'\n"+
		"  First defined in:  second.yaml\n"+
		"  Also defined in:   third.yaml\n"+
		"  Strategy: fail (set --path-strategy to 'accept-left' or 'accept-right' to resolve)")
}

func TestOneCollidingPathKeepsItsMessage(t *testing.T) {
	_, err := joinDefault(
		parsedAs(openAPIAt(nil, "/a", "a1"), "first.yaml"),
		parsedAs(openAPIAt(nil, "/a", "a2"), "second.yaml"),
	)
	require.EqualError(t, err, "joiner: collision in paths: '/a'\n"+
		"  First defined in:  first.yaml at paths./a\n"+
		"  Also defined in:   second.yaml at paths./a\n"+
		"  Strategy: fail (set --path-strategy to 'accept-left' or 'accept-right' to resolve)")
	var collisions *CollisionsError
	assert.False(t, errors.As(err, &collisions), "one collision is reported as itself")
}

// The webhook named by a collision is the first by name on every run.
func TestWebhookCollisionNamesTheFirstByName(t *testing.T) {
	doc := func() *parser.OAS3Document {
		d := openAPIAt(nil, "/a", "a")
		d.OpenAPI, d.OASVersion = "3.1.0", parser.OASVersion310
		d.Paths = nil
		d.Webhooks = map[string]*parser.PathItem{}
		for _, name := range []string{"h", "g", "f", "e", "d", "c", "b", "a"} {
			d.Webhooks[name] = &parser.PathItem{Post: &parser.Operation{}}
		}
		return d
	}
	parsed31 := func(sourcePath string) parser.ParseResult {
		pr := parsedAs(doc(), sourcePath)
		pr.Version, pr.OASVersion = "3.1.0", parser.OASVersion310
		return pr
	}
	for range 20 {
		_, err := joinDefault(parsed31("first.yaml"), parsed31("second.yaml"))
		var collision *CollisionError
		require.ErrorAs(t, err, &collision)
		assert.Equal(t, "a", collision.Key)
	}
}

// A document with no paths serves nothing, so what it says about where paths are
// served takes no part in the comparison.
func TestDocumentWithoutPathsIsNotCompared(t *testing.T) {
	components := func(serverURLs ...string) *parser.OAS3Document {
		return &parser.OAS3Document{
			OpenAPI: "3.0.3", OASVersion: parser.OASVersion303, Info: &parser.Info{Title: "shared", Version: "1"},
			Servers:    servers(serverURLs...),
			Components: &parser.Components{Schemas: map[string]*parser.Schema{"Shared": {Type: "object"}}},
		}
	}

	t.Run("between documents that agree", func(t *testing.T) {
		joined, result := joinOAS3(t, DefaultConfig(),
			openAPIAt(servers("https://a.example.com/v1"), "/pets", "a"),
			components("https://other.example.com"),
			openAPIAt(servers("https://a.example.com/v1"), "/cats", "b"),
		)
		assert.Equal(t, []string{"https://a.example.com/v1"}, serverURLs(joined.Servers))
		assert.Equal(t, []string{"/cats", "/pets"}, maputil.SortedKeys(joined.Paths))
		assert.Nil(t, joined.Paths["/pets"].Servers)
		assert.Empty(t, result.StructuredWarnings)
	})

	t.Run("first, naming servers the others do not", func(t *testing.T) {
		joined, result := joinOAS3(t, DefaultConfig(),
			components("https://base.example.com/v1"),
			openAPIAt(nil, "/pets", "a"),
			openAPIAt(nil, "/cats", "b"),
		)
		assert.Empty(t, joined.Servers, "a document naming no servers is served at the root of where it is read")
		assert.Equal(t, []string{"/cats", "/pets"}, maputil.SortedKeys(joined.Paths))
		overridden := warningsOf(result, WarnMetadataOverride)
		require.Len(t, overridden, 1)
		assert.Equal(t, "first.yaml has no paths, so what it says about where paths are served is not kept (servers): the joined document is served where the documents with paths are", overridden[0].Message)
	})

	t.Run("first, naming none", func(t *testing.T) {
		joined, result := joinOAS3(t, DefaultConfig(),
			components(),
			openAPIAt(servers("https://a.example.com/v1"), "/pets", "a"),
			openAPIAt(servers("https://a.example.com/v1"), "/cats", "b"),
		)
		assert.Equal(t, []string{"https://a.example.com/v1"}, serverURLs(joined.Servers))
		assert.Empty(t, result.StructuredWarnings)
	})

	t.Run("first, when the others differ", func(t *testing.T) {
		joined, _ := joinOAS3(t, DefaultConfig(),
			components("https://base.example.com/v1"),
			openAPIAt(servers("https://a.example.com/v1"), "/pets", "a"),
			openAPIAt(servers("https://b.example.com/v2"), "/pets", "b"),
		)
		assert.Empty(t, joined.Servers)
		assert.Equal(t, []string{"/v1/pets", "/v2/pets"}, maputil.SortedKeys(joined.Paths))
	})

	t.Run("no document has paths", func(t *testing.T) {
		joined, result := joinOAS3(t, DefaultConfig(), components("https://base.example.com/v1"), components("https://other.example.com"))
		assert.Equal(t, []string{"https://base.example.com/v1"}, serverURLs(joined.Servers))
		assert.Empty(t, warningsOf(result, WarnMetadataOverride))
		assert.Empty(t, warningsOf(result, WarnServersPerPath))
	})
}

func TestDocumentWithoutPathsIsNotComparedOAS2(t *testing.T) {
	definitions := func(host, basePath string, schemes []string) *parser.OAS2Document {
		return &parser.OAS2Document{
			Swagger: "2.0", OASVersion: parser.OASVersion20, Info: &parser.Info{Title: "shared", Version: "1"},
			Host: host, BasePath: basePath, Schemes: schemes,
			Definitions: map[string]*parser.Schema{"Shared": {Type: "object"}},
		}
	}
	served := func(path, operationID string) *parser.OAS2Document {
		doc := swaggerAt("api.example.com", []string{"https"}, path, operationID)
		doc.BasePath = "/v1"
		return doc
	}

	t.Run("a host it alone names is no refusal", func(t *testing.T) {
		result, err := joinDefault(
			parsedAsOAS2(served("/pets", "a"), "first.yaml"),
			parsedAsOAS2(definitions("other.example.com", "/v9", []string{"http"}), "second.yaml"),
			parsedAsOAS2(served("/cats", "b"), "third.yaml"),
		)
		require.NoError(t, err)
		joined := result.Document.(*parser.OAS2Document)
		assert.Equal(t, "api.example.com", joined.Host)
		assert.Equal(t, "/v1", joined.BasePath)
		assert.Equal(t, []string{"https"}, joined.Schemes)
		assert.Equal(t, []string{"/cats", "/pets"}, maputil.SortedKeys(joined.Paths))
		assert.Empty(t, result.StructuredWarnings)
	})

	t.Run("first, naming what the others do not", func(t *testing.T) {
		result, err := joinDefault(
			parsedAsOAS2(definitions("base.example.com", "/v9", []string{"http"}), "first.yaml"),
			parsedAsOAS2(served("/pets", "a"), "second.yaml"),
		)
		require.NoError(t, err)
		joined := result.Document.(*parser.OAS2Document)
		assert.Equal(t, "api.example.com", joined.Host)
		assert.Equal(t, "/v1", joined.BasePath)
		assert.Equal(t, []string{"https"}, joined.Schemes)
		overridden := warningsOf(result, WarnMetadataOverride)
		require.Len(t, overridden, 1)
		assert.Equal(t, "first.yaml has no paths, so what it says about where paths are served is not kept (host, basePath, schemes): the joined document is served where the documents with paths are", overridden[0].Message)
	})

	t.Run("first, naming nothing", func(t *testing.T) {
		result, err := joinDefault(
			parsedAsOAS2(definitions("", "", nil), "first.yaml"),
			parsedAsOAS2(served("/pets", "a"), "second.yaml"),
		)
		require.NoError(t, err)
		joined := result.Document.(*parser.OAS2Document)
		assert.Equal(t, "api.example.com", joined.Host)
		assert.Equal(t, "/v1", joined.BasePath)
		assert.Empty(t, result.StructuredWarnings)
	})

	t.Run("no document has paths", func(t *testing.T) {
		result, err := joinDefault(
			parsedAsOAS2(definitions("base.example.com", "/v9", nil), "first.yaml"),
			parsedAsOAS2(definitions("other.example.com", "", nil), "second.yaml"),
		)
		require.NoError(t, err)
		assert.Equal(t, "base.example.com", result.Document.(*parser.OAS2Document).Host)
	})
}

// Three documents, two of which agree: every one that names a prefix has it
// folded, since a key says nothing about which document it came from.
func TestFoldAppliesToEveryDocumentOnceAnyDiffers(t *testing.T) {
	doc := func(basePath, path, id string) parser.ParseResult {
		d := swaggerAt("api.example.com", nil, path, id)
		d.BasePath = basePath
		return parsedAsOAS2(d, id+".yaml")
	}
	result, err := joinDefault(doc("/v1", "/pets", "a"), doc("/v1", "/cats", "b"), doc("", "/dogs", "c"))
	require.NoError(t, err)
	joined := result.Document.(*parser.OAS2Document)
	assert.Equal(t, []string{"/dogs", "/v1/cats", "/v1/pets"}, maputil.SortedKeys(joined.Paths))
	assert.Empty(t, joined.BasePath)
	assert.Len(t, warningsOf(result, WarnPathPrefixFolded), 2)
}

// A basePath written without its slash is still a prefix of the key.
func TestBasePathWithoutLeadingSlashFolds(t *testing.T) {
	first := swaggerAt("", nil, "/pets", "a")
	first.BasePath = "v1/"
	result, err := joinDefault(parsedAsOAS2(first, "first.yaml"), parsedAsOAS2(swaggerAt("", nil, "/pets", "b"), "second.yaml"))
	require.NoError(t, err)
	assert.Equal(t, []string{"/pets", "/v1/pets"}, maputil.SortedKeys(result.Document.(*parser.OAS2Document).Paths))
}

// An operation that wrote an empty schemes list wrote it, and keeps it.
func TestOperationWithWrittenSchemesKeepsThem(t *testing.T) {
	first := swaggerAt("", []string{"https"}, "/pets", "a")
	first.Paths["/pets"].Get.Schemes = []string{}
	first.Paths["/nothing"] = nil
	result, err := joinDefault(parsedAsOAS2(first, "first.yaml"), parsedAsOAS2(swaggerAt("", []string{"http"}, "/cats", "b"), "second.yaml"))
	require.NoError(t, err)
	joined := result.Document.(*parser.OAS2Document)
	assert.Equal(t, []string{}, joined.Paths["/pets"].Get.Schemes)
	assert.Same(t, first.Paths["/pets"], joined.Paths["/pets"], "an item with nothing to state is not copied")
	assert.Nil(t, joined.Paths["/nothing"])
}

func TestNilEntriesSurviveMounting(t *testing.T) {
	first := openAPIAt(servers("https://a.example.com/v1"), "/pets", "a")
	first.Paths["/nothing"] = nil
	first.Paths["/empty"] = &parser.PathItem{AdditionalOperations: map[string]*parser.Operation{"PURGE": nil}}
	second := openAPIAt([]*parser.Server{nil}, "/pets", "b")

	joined, _ := joinOAS3(t, DefaultConfig(), first, second)

	assert.Equal(t, []string{"/pets", "/v1/empty", "/v1/nothing", "/v1/pets"}, maputil.SortedKeys(joined.Paths))
	assert.Nil(t, joined.Paths["/v1/nothing"])
}

const swaggerLocated = `swagger: "2.0"
info:
  title: Located
  version: 1.0.0
host: api.example.com
basePath: %s
paths:
%s  %s:
    get:
      responses:
        "200":
          description: ok
`

// A folded path is looked up in its document under the key written there, so a
// collision still says where each side is. A location is the line the path
// item's value begins on.
func TestFoldedCollisionKeepsItsLocations(t *testing.T) {
	parse := func(name, basePath, pad, key string) parser.ParseResult {
		res, err := parser.ParseWithOptions(
			parser.WithBytes(fmt.Appendf(nil, swaggerLocated, basePath, pad, key)),
			parser.WithSourceMap(true),
		)
		require.NoError(t, err)
		res.SourcePath = name
		return *res
	}
	first := parse("first.yaml", "/v1", "", "/pets")
	second := parse("second.yaml", "/", `  /other: {}
`, "/v1/pets")

	var seen CollisionContext
	for _, withHandler := range []bool{false, true} {
		options := []Option{
			WithParsed(first, second),
			WithSourceMaps(map[string]*parser.SourceMap{"first.yaml": first.SourceMap, "second.yaml": second.SourceMap}),
		}
		if withHandler {
			options = append(options, WithCollisionHandlerFor(func(collision CollisionContext) (CollisionResolution, error) {
				seen = collision
				return ContinueWithStrategy(), nil
			}, CollisionTypePath))
		}
		_, err := JoinWithOptions(options...)

		require.EqualError(t, err, "joiner: collision in paths: '/v1/pets'\n"+
			"  First defined in:  first.yaml (line 9) at paths./pets\n"+
			"  Also defined in:   second.yaml (line 10) at paths./v1/pets\n"+
			"  Strategy: fail (set --path-strategy to 'accept-left' or 'accept-right' to resolve)")
	}
	assert.Equal(t, "/v1/pets", seen.Name)
	require.NotNil(t, seen.LeftLocation)
	assert.Equal(t, 9, seen.LeftLocation.Line)
	require.NotNil(t, seen.RightLocation)
	assert.Equal(t, 10, seen.RightLocation.Line)
}

func TestSeveralCollisionsSayWhichAreServedApart(t *testing.T) {
	doc := func(host string) *parser.OAS3Document {
		d := openAPIAt(nil, "/a", "a")
		d.Paths["/b"] = &parser.PathItem{Servers: servers(host), Get: &parser.Operation{}}
		return d
	}
	_, err := joinDefault(parsedAs(doc("https://a.example.com"), "first.yaml"), parsedAs(doc("https://b.example.com"), "second.yaml"))
	require.EqualError(t, err, "joiner: 2 collisions in paths:\n"+
		"  '/a'\n"+
		"  '/b' (served at different URLs)\n"+
		"  First defined in:  first.yaml\n"+
		"  Also defined in:   second.yaml\n"+
		"  Strategy: fail (set --path-strategy to 'accept-left' or 'accept-right' to resolve)")
}

// accept-right replaces a path with the later document's, under the folded key.
func TestAcceptRightOnAFoldedKey(t *testing.T) {
	config := DefaultConfig()
	config.PathStrategy = StrategyAcceptRight
	result, err := New(config).JoinParsed([]parser.ParseResult{
		parseMounted(t, "first.yaml", swaggerV1Pets), parseMounted(t, "second.yaml", swaggerRootV1Pets),
	})
	require.NoError(t, err)
	joined := result.Document.(*parser.OAS2Document)
	assert.Equal(t, []string{"/v1/pets"}, maputil.SortedKeys(joined.Paths))
	assert.Equal(t, "listPetsRoot", joined.Paths["/v1/pets"].Get.OperationID)
	require.Len(t, warningsOf(result, WarnPathCollision), 1)
}

// A path collision that is resolved, by the strategy or by a handler, reports
// the line of the later document's path.
func TestResolvedPathCollisionReportsItsLine(t *testing.T) {
	parse := func(name string) parser.ParseResult {
		res, err := parser.ParseWithOptions(
			parser.WithBytes(fmt.Appendf(nil, swaggerLocated, "/v1", "", "/pets")),
			parser.WithSourceMap(true),
		)
		require.NoError(t, err)
		res.SourcePath = name
		return *res
	}
	first, second := parse("first.yaml"), parse("second.yaml")
	sourceMaps := WithSourceMaps(map[string]*parser.SourceMap{"first.yaml": first.SourceMap, "second.yaml": second.SourceMap})

	for _, strategy := range []CollisionStrategy{StrategyAcceptLeft, StrategyAcceptRight} {
		result, err := JoinWithOptions(WithParsed(first, second), sourceMaps, WithPathStrategy(strategy))
		require.NoError(t, err)
		collided := warningsOf(result, WarnPathCollision)
		require.Len(t, collided, 1)
		assert.Equal(t, 9, collided[0].Line, "strategy %s", strategy)
	}

	for name, resolution := range map[string]CollisionResolution{
		"left": AcceptLeftWithMessage("mine"), "right": AcceptRightWithMessage("mine"), "continue": ContinueWithStrategyWithMessage("mine"),
	} {
		result, err := JoinWithOptions(WithParsed(first, second), sourceMaps, WithPathStrategy(StrategyAcceptLeft),
			WithCollisionHandlerFor(func(CollisionContext) (CollisionResolution, error) { return resolution, nil }, CollisionTypePath))
		require.NoError(t, err)
		collided := warningsOf(result, WarnPathCollision)
		require.Len(t, collided, 1, name)
		assert.Equal(t, "second.yaml", collided[0].SourceFile, name)
		assert.Equal(t, 9, collided[0].Line, name)
		handled := warningsOf(result, WarnHandlerResolution)
		require.Len(t, handled, 1, name)
		assert.Equal(t, "second.yaml", handled[0].SourceFile, name)
		assert.Equal(t, 9, handled[0].Line, name)
	}

	failing := func(CollisionContext) (CollisionResolution, error) { return CollisionResolution{}, errors.New("no") }
	result, err := JoinWithOptions(WithParsed(first, second), sourceMaps, WithPathStrategy(StrategyAcceptLeft),
		WithCollisionHandlerFor(failing, CollisionTypePath))
	require.NoError(t, err)
	failed := warningsOf(result, WarnHandlerError)
	require.Len(t, failed, 1)
	assert.Equal(t, 9, failed[0].Line)
}

// A document served at the root has no prefix to fold, whatever else it states.
func TestRootDocumentIsNotReportedAsFolded(t *testing.T) {
	first := swaggerAt("api.example.com", []string{"https"}, "/pets", "a")
	first.BasePath = "/v1"
	second := swaggerAt("api.example.com", []string{"http"}, "/pets", "b")

	result, err := joinDefault(parsedAsOAS2(first, "first.yaml"), parsedAsOAS2(second, "second.yaml"))
	require.NoError(t, err)
	joined := result.Document.(*parser.OAS2Document)
	assert.Equal(t, []string{"/pets", "/v1/pets"}, maputil.SortedKeys(joined.Paths))
	assert.Equal(t, []string{"http"}, joined.Paths["/pets"].Get.Schemes)
	assert.Equal(t, []string{"https"}, joined.Paths["/v1/pets"].Get.Schemes)
	folded := warningsOf(result, WarnPathPrefixFolded)
	require.Len(t, folded, 1)
	assert.Equal(t, "first.yaml", folded[0].SourceFile)
}

// A document that already says what the joined document says is used as it is.
func TestMountLeavesASettledDocumentAlone(t *testing.T) {
	t.Run("the documents agree", func(t *testing.T) {
		first := swaggerAt("api.example.com", []string{"https"}, "/pets", "a")
		second := swaggerAt("api.example.com", []string{"https"}, "/cats", "b")
		sources := []*parser.OAS2Document{first, second}
		docs := []parser.ParseResult{parsedAsOAS2(first, "first.yaml"), parsedAsOAS2(second, "second.yaml")}
		moved, err := New(DefaultConfig()).mountOAS2(sources, docs, &JoinResult{})
		require.NoError(t, err)
		assert.False(t, moved)
		assert.Same(t, first, sources[0])
		assert.Same(t, second, sources[1])
	})

	t.Run("schemes differ but every operation states its own", func(t *testing.T) {
		first := swaggerAt("api.example.com", []string{"https"}, "/pets", "a")
		first.Paths["/pets"].Get.Schemes = []string{"https"}
		second := swaggerAt("api.example.com", []string{"http"}, "/cats", "b")
		second.Paths["/cats"].Get.Schemes = []string{"https"}
		sources := []*parser.OAS2Document{first, second}
		docs := []parser.ParseResult{parsedAsOAS2(first, "first.yaml"), parsedAsOAS2(second, "second.yaml")}
		result := &JoinResult{}
		moved, err := New(DefaultConfig()).mountOAS2(sources, docs, result)
		require.NoError(t, err)
		assert.False(t, moved)
		assert.Same(t, first.Paths["/pets"], sources[0].Paths["/pets"])
		assert.Same(t, second.Paths["/cats"], sources[1].Paths["/cats"])
		assert.Len(t, result.StructuredWarnings.ByCategory(WarnSchemesPerOperation), 1)
	})

	t.Run("schemes differ and path items are $refs to another document", func(t *testing.T) {
		first := swaggerAt("api.example.com", []string{"https"}, "/pets", "a")
		first.Paths["/pets"].Get.Schemes = []string{"https"}
		second := swaggerAt("api.example.com", []string{"http"}, "/cats", "b")
		second.Paths = parser.Paths{
			"/dogs":  {Ref: "./ops.yaml#/dogs"},
			"/cats":  {Ref: "./ops.yaml#/cats"},
			"/ants":  {Ref: "./ops.yaml#/ants"},
			"/eels":  {Ref: "./ops.yaml#/eels"},
			"/bees":  {Ref: "#/definitions/Bees"},
			"/local": {Ref: "#/paths/~1birds"},
			"/birds": {Get: &parser.Operation{OperationID: "birds", Schemes: []string{"http"}}},
			"/loop1": {Ref: "#/paths/~1loop2"},
			"/loop2": {Ref: "#/paths/~1loop1"},
		}
		sources := []*parser.OAS2Document{first, second}
		docs := []parser.ParseResult{parsedAsOAS2(first, "first.yaml"), parsedAsOAS2(second, "second.yaml")}
		result := &JoinResult{}
		moved, err := New(DefaultConfig()).mountOAS2(sources, docs, result)
		require.NoError(t, err)
		assert.True(t, moved)
		assert.Equal(t, []string{
			"the schemes of second.yaml (http) are not stated on the operations of paths '/ants', '/bees', '/cats', '/dogs', '/eels', since each is a $ref to " +
				"a path item outside the document's paths: those operations are served over the scheme the joined document is fetched with",
			"the documents name different schemes, so each document's schemes are stated on its own operations and the joined document has none of its own",
		}, result.StructuredWarnings.ByCategory(WarnSchemesPerOperation).Strings())
	})

	t.Run("a $ref path item under a basePath that differs, with the same schemes", func(t *testing.T) {
		first := swaggerAt("api.example.com", []string{"https"}, "/pets", "a")
		first.BasePath = "/v1"
		second := swaggerAt("api.example.com", []string{"https"}, "/cats", "b")
		second.BasePath = "/v2"
		second.Paths["/dogs"] = &parser.PathItem{Ref: "./ops.yaml#/dogs"}
		sources := []*parser.OAS2Document{first, second}
		docs := []parser.ParseResult{parsedAsOAS2(first, "first.yaml"), parsedAsOAS2(second, "second.yaml")}
		result := &JoinResult{}
		moved, err := New(DefaultConfig()).mountOAS2(sources, docs, result)
		require.NoError(t, err)
		assert.True(t, moved)
		assert.Empty(t, result.StructuredWarnings.ByCategory(WarnSchemesPerOperation))
	})

	t.Run("schemes differ and one operation takes its document's", func(t *testing.T) {
		first := swaggerAt("api.example.com", []string{"https"}, "/pets", "a")
		first.Paths["/pets"].Get.Schemes = []string{"https"}
		second := swaggerAt("api.example.com", []string{"http"}, "/cats", "b")
		sources := []*parser.OAS2Document{first, second}
		docs := []parser.ParseResult{parsedAsOAS2(first, "first.yaml"), parsedAsOAS2(second, "second.yaml")}
		moved, err := New(DefaultConfig()).mountOAS2(sources, docs, &JoinResult{})
		require.NoError(t, err)
		assert.True(t, moved)
		assert.Equal(t, []string{"http"}, sources[1].Paths["/cats"].Get.Schemes)
	})

	t.Run("a document at the root beside one under a prefix", func(t *testing.T) {
		first := swaggerAt("api.example.com", nil, "/pets", "a")
		first.BasePath = "/v1"
		second := swaggerAt("api.example.com", nil, "/pets", "b")
		sources := []*parser.OAS2Document{first, second}
		docs := []parser.ParseResult{parsedAsOAS2(first, "first.yaml"), parsedAsOAS2(second, "second.yaml")}
		moved, err := New(DefaultConfig()).mountOAS2(sources, docs, &JoinResult{})
		require.NoError(t, err)
		assert.True(t, moved)
		assert.NotSame(t, first, sources[0])
		assert.Same(t, second, sources[1])
	})
}

// A folded key that is already a key the document keeps would replace it, so
// the item stays under its own key with its servers whole.
func TestFoldedKeyDoesNotReplaceAKeptKey(t *testing.T) {
	build := func() *parser.OAS3Document {
		first := openAPIAt(servers("https://x.example.com/v1"), "/pets", "plain")
		first.Paths["/v1/pets"] = &parser.PathItem{Servers: servers("https://other.example.com"), Get: &parser.Operation{OperationID: "own"}}
		first.Paths["/cats"] = &parser.PathItem{Get: &parser.Operation{OperationID: "cats"}}
		// Each of these would land on the one after it, and the last stays.
		first.Paths["/a"] = &parser.PathItem{Get: &parser.Operation{OperationID: "a"}}
		first.Paths["/v1/a"] = &parser.PathItem{Get: &parser.Operation{OperationID: "v1a"}}
		first.Paths["/v1/v1/a"] = &parser.PathItem{Get: &parser.Operation{OperationID: "kept", Servers: servers("https://op.example.com")}}
		first.Paths["/v1/nothing"] = &parser.PathItem{Servers: servers("https://other.example.com")}
		first.Paths["/nothing"] = nil
		return first
	}
	for range 20 {
		joined, _ := joinOAS3(t, DefaultConfig(), build(), openAPIAt(servers("https://y.example.com/v2"), "/dogs", "dogs"))

		assert.Equal(t, []string{"/a", "/nothing", "/pets", "/v1/a", "/v1/cats", "/v1/nothing", "/v1/pets", "/v1/v1/a", "/v2/dogs"},
			maputil.SortedKeys(joined.Paths))
		assert.Equal(t, "plain", joined.Paths["/pets"].Get.OperationID)
		assert.Equal(t, []string{"https://x.example.com/v1"}, serverURLs(joined.Paths["/pets"].Servers))
		assert.Equal(t, "own", joined.Paths["/v1/pets"].Get.OperationID)
		assert.Equal(t, []string{"https://other.example.com"}, serverURLs(joined.Paths["/v1/pets"].Servers))
		assert.Equal(t, []string{"https://x.example.com"}, serverURLs(joined.Paths["/v1/cats"].Servers))
		assert.Equal(t, "a", joined.Paths["/a"].Get.OperationID)
		assert.Equal(t, "v1a", joined.Paths["/v1/a"].Get.OperationID)
		assert.Equal(t, []string{"https://x.example.com/v1"}, serverURLs(joined.Paths["/v1/a"].Servers))
		assert.Nil(t, joined.Paths["/nothing"])
	}
}

// Servers are the same when they locate the same places: a description, the
// order and a trailing slash locate nothing.
func TestServersThatLocateTheSamePlacesAreEqual(t *testing.T) {
	described := servers("https://x.example.com/v1/", "https://y.example.com")
	described[0].Description = "production"
	joined, result := joinOAS3(t, DefaultConfig(),
		openAPIAt(described, "/pets", "a"),
		openAPIAt(servers("https://y.example.com", "https://x.example.com/v1"), "/cats", "b"),
		openAPIAt(servers("https://y.example.com/", "https://x.example.com/v1"), "/dogs", "c"),
	)
	assert.Equal(t, []string{"https://x.example.com/v1/", "https://y.example.com"}, serverURLs(joined.Servers))
	assert.Equal(t, []string{"/cats", "/dogs", "/pets"}, maputil.SortedKeys(joined.Paths))
	assert.Nil(t, joined.Paths["/cats"].Servers)
	assert.Empty(t, warningsOf(result, WarnServersPerPath))

	t.Run("a root server and no servers", func(t *testing.T) {
		joined, result := joinOAS3(t, DefaultConfig(), openAPIAt(servers("/"), "/pets", "a"), openAPIAt(nil, "/cats", "b"))
		assert.Equal(t, []string{"/"}, serverURLs(joined.Servers))
		assert.Empty(t, warningsOf(result, WarnServersPerPath))
	})

	t.Run("a variable with another default is another place", func(t *testing.T) {
		at := func(region string) []*parser.Server {
			return []*parser.Server{{URL: "https://{region}.example.com", Variables: map[string]parser.ServerVariable{"region": {Default: region}}}}
		}
		_, result := joinOAS3(t, DefaultConfig(), openAPIAt(at("eu"), "/pets", "a"), openAPIAt(at("us"), "/cats", "b"))
		assert.Len(t, warningsOf(result, WarnServersPerPath), 1)
	})

	t.Run("one server more is another list", func(t *testing.T) {
		_, result := joinOAS3(t, DefaultConfig(),
			openAPIAt(servers("https://x.example.com"), "/pets", "a"),
			openAPIAt(servers("https://x.example.com", "https://y.example.com"), "/cats", "b"))
		assert.Len(t, warningsOf(result, WarnServersPerPath), 1)

		_, result = joinOAS3(t, DefaultConfig(),
			openAPIAt(servers("https://x.example.com", "https://y.example.com"), "/pets", "a"),
			openAPIAt(servers("https://x.example.com"), "/cats", "b"))
		assert.Len(t, warningsOf(result, WarnServersPerPath), 1)
	})
}

// A strategy or a handler that resolves a collision between two URLs under one
// key drops an operation no other serves, and the warning says so.
func TestResolvedCollisionSaysTheURLsDiffer(t *testing.T) {
	const note = " (the two are served at different URLs, which one path key cannot say)"
	docs := func() []parser.ParseResult {
		return []parser.ParseResult{
			parsedAs(openAPIAt(servers("https://x.example.com/v1"), "/pets", "a"), "first.yaml"),
			parsedAs(openAPIAt(servers("https://y.example.com/v1"), "/pets", "b"), "second.yaml"),
		}
	}
	same := func() []parser.ParseResult {
		return []parser.ParseResult{
			parsedAs(openAPIAt(servers("https://x.example.com/v1"), "/pets", "a"), "first.yaml"),
			parsedAs(openAPIAt(servers("https://x.example.com/v1"), "/pets", "b"), "second.yaml"),
		}
	}
	messages := func(result *JoinResult) []string {
		collided := warningsOf(result, WarnPathCollision)
		found := make([]string, 0, len(collided))
		for _, w := range collided {
			found = append(found, w.Message)
		}
		return found
	}

	for strategy, resolution := range map[CollisionStrategy]string{StrategyAcceptLeft: "kept existing value", StrategyAcceptRight: "overwritten"} {
		result, err := JoinWithOptions(WithParsed(docs()...), WithPathStrategy(strategy))
		require.NoError(t, err)
		assert.Equal(t, []string{"path '/pets' " + resolution + ": first.yaml -> second.yaml" + note}, messages(result))

		result, err = JoinWithOptions(WithParsed(same()...), WithPathStrategy(strategy))
		require.NoError(t, err)
		assert.Equal(t, []string{"path '/pets' " + resolution + ": first.yaml -> second.yaml"}, messages(result))
	}

	for resolution, text := range map[string]string{"left": "kept existing value", "right": "overwritten", "deduplicate": "deduplicated (kept existing value)"} {
		handler := func(CollisionContext) (CollisionResolution, error) {
			switch resolution {
			case "left":
				return AcceptLeft(), nil
			case "right":
				return AcceptRight(), nil
			default:
				return CollisionResolution{Action: ResolutionDeduplicate}, nil
			}
		}
		result, err := JoinWithOptions(WithParsed(docs()...), WithCollisionHandlerFor(handler, CollisionTypePath))
		require.NoError(t, err)
		assert.Equal(t, []string{"path '/pets' " + text + ": first.yaml -> second.yaml" + note}, messages(result), resolution)
	}
}

// OAS 2.0 says a scheme per operation, so two documents under one key and one
// host may still be two URLs.
func TestSchemesApartAreDifferentURLs(t *testing.T) {
	join := func(first, second *parser.OAS2Document) error {
		_, err := joinDefault(parsedAsOAS2(first, "first.yaml"), parsedAsOAS2(second, "second.yaml"))
		return err
	}
	const note = "The two are served at different URLs"

	err := join(swaggerAt("x.example.com", []string{"https"}, "/pets", "a"), swaggerAt("x.example.com", []string{"http"}, "/pets", "b"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), note)

	err = join(swaggerAt("x.example.com", []string{"https"}, "/pets", "a"), swaggerAt("x.example.com", []string{"HTTPS"}, "/pets", "b"))
	require.Error(t, err)
	assert.NotContains(t, err.Error(), note)

	t.Run("one shared method at one scheme is one URL", func(t *testing.T) {
		first := swaggerAt("x.example.com", []string{"https"}, "/pets", "a")
		first.Paths["/pets"].Post = &parser.Operation{OperationID: "post", Schemes: []string{"http"}}
		second := swaggerAt("x.example.com", []string{"http"}, "/pets", "b")
		second.Paths["/pets"].Post = &parser.Operation{OperationID: "post2"}
		err := join(first, second)
		require.Error(t, err)
		assert.NotContains(t, err.Error(), note)
	})

	t.Run("an operation naming none takes the schemes the documents share", func(t *testing.T) {
		first := swaggerAt("x.example.com", []string{"https"}, "/pets", "a")
		second := swaggerAt("x.example.com", []string{"https"}, "/pets", "b")
		second.Paths["/pets"].Get.Schemes = []string{"http"}
		err := join(first, second)
		require.Error(t, err)
		assert.Contains(t, err.Error(), note)

		second.Paths["/pets"].Get.Schemes = []string{"https"}
		err = join(first, second)
		require.Error(t, err)
		assert.NotContains(t, err.Error(), note)
	})

	t.Run("documents naming no schemes are read with one nobody wrote", func(t *testing.T) {
		first := swaggerAt("x.example.com", nil, "/pets", "a")
		second := swaggerAt("x.example.com", nil, "/pets", "b")
		second.Paths["/pets"].Get.Schemes = []string{"http"}
		err := join(first, second)
		require.Error(t, err)
		assert.NotContains(t, err.Error(), note)
	})

	t.Run("no shared method is no claim", func(t *testing.T) {
		first := swaggerAt("x.example.com", []string{"https"}, "/pets", "a")
		second := swaggerAt("x.example.com", []string{"http"}, "/pets", "b")
		second.Paths["/pets"].Post, second.Paths["/pets"].Get = second.Paths["/pets"].Get, nil
		err := join(first, second)
		require.Error(t, err)
		assert.NotContains(t, err.Error(), note)
	})
}

// The servers of a first document with no paths are dropped with a warning
// when the documents with paths name different servers.
func TestUnservedFirstDocumentIsReportedWhenTheOthersDiffer(t *testing.T) {
	first := &parser.OAS3Document{OpenAPI: "3.0.3", OASVersion: parser.OASVersion303, Info: &parser.Info{Title: "base", Version: "1"},
		Servers: servers("https://base.example.com")}
	joined, result := joinOAS3(t, DefaultConfig(), first,
		openAPIAt(servers("https://a.example.com/v1"), "/pets", "a"),
		openAPIAt(servers("https://b.example.com/v2"), "/pets", "b"))
	assert.Nil(t, joined.Servers)
	overridden := warningsOf(result, WarnMetadataOverride)
	require.Len(t, overridden, 1)
	assert.Equal(t, "first.yaml", overridden[0].SourceFile)
	assert.Equal(t, []string{"servers"}, overridden[0].Context["fields"])
}

// A path item whose $ref names nothing in the document is placed as any other.
func TestDanglingPathItemRefIsPlaced(t *testing.T) {
	first := openAPIAt(servers("https://a.example.com/v1"), "/pets", "a")
	first.Paths["/gone"] = &parser.PathItem{Ref: "#/components/pathItems/Gone"}
	first.Paths["/elsewhere"] = &parser.PathItem{Ref: "other.yaml#/paths/~1x"}
	joined, _ := joinOAS3(t, DefaultConfig(), first, openAPIAt(servers("https://b.example.com/v2"), "/pets", "b"))
	assert.Equal(t, []string{"/v1/elsewhere", "/v1/gone", "/v1/pets", "/v2/pets"}, maputil.SortedKeys(joined.Paths))
	assert.Equal(t, []string{"https://a.example.com"}, serverURLs(joined.Paths["/v1/gone"].Servers))
}

func TestCollisionsErrorWithNothingToSay(t *testing.T) {
	assert.Equal(t, "joiner: collisions", (&CollisionsError{}).Error())
	assert.Empty(t, (&CollisionsError{}).Unwrap())
}

// Servers written beside a path item's $ref are the item's own.
func TestServersBesideARefAreTheItemsOwn(t *testing.T) {
	first := openAPIAt(servers("https://a.example.com/v1"), "/pets", "a")
	first.Paths["/files"] = &parser.PathItem{Ref: "#/components/pathItems/Files", Servers: servers("https://files.example.com")}
	first.Paths["/copy"] = &parser.PathItem{Ref: "#/paths/~1pets", Servers: servers("https://files.example.com")}
	first.Components = &parser.Components{PathItems: map[string]*parser.PathItem{"Files": {Get: &parser.Operation{OperationID: "files"}}}}

	joined, _ := joinOAS3(t, DefaultConfig(), first, openAPIAt(servers("https://b.example.com/v2"), "/pets", "b"))

	assert.Equal(t, []string{"/copy", "/files", "/v1/pets", "/v2/pets"}, maputil.SortedKeys(joined.Paths))
	assert.Equal(t, []string{"https://files.example.com"}, serverURLs(joined.Paths["/files"].Servers))
	assert.Equal(t, []string{"https://files.example.com"}, serverURLs(joined.Paths["/copy"].Servers))
	assert.Equal(t, "#/paths/~1v1~1pets", joined.Paths["/copy"].Ref)
	assert.Equal(t, "#/paths/~1pets", first.Paths["/copy"].Ref, "the input is left as it was")
}

// A path item is served as the end of its chain of references is.
func TestChainOfPathItemRefsIsFollowed(t *testing.T) {
	first := openAPIAt(servers("https://a.example.com/v1"), "/pets", "a")
	first.Paths["/files"] = &parser.PathItem{Ref: "#/components/pathItems/Files"}
	first.Paths["/alias"] = &parser.PathItem{Ref: "#/paths/~1files"}
	first.Paths["/again"] = &parser.PathItem{Ref: "#/paths/~1alias"}
	first.Paths["/ops"] = &parser.PathItem{Ref: "#/components/pathItems/Indirect"}
	first.Paths["/plain"] = &parser.PathItem{Ref: "#/paths/~1pets"}
	first.Paths["/loop"] = &parser.PathItem{Ref: "#/paths/~1pool"}
	first.Paths["/pool"] = &parser.PathItem{Ref: "#/paths/~1loop"}
	first.Paths["/self"] = &parser.PathItem{Ref: "#/components/pathItems/Self"}
	first.Components = &parser.Components{PathItems: map[string]*parser.PathItem{
		"Files":    {Servers: servers("https://files.example.com"), Get: &parser.Operation{OperationID: "files"}},
		"Indirect": {Ref: "#/components/pathItems/Ops"},
		"Ops":      {Get: &parser.Operation{OperationID: "ops", Servers: servers("https://ops.example.com")}},
		"Self":     {Ref: "#/components/pathItems/Self"},
	}}

	joined, _ := joinOAS3(t, DefaultConfig(), first, openAPIAt(servers("https://b.example.com/v2"), "/pets", "b"))

	assert.Equal(t, []string{"/again", "/alias", "/files", "/loop", "/ops", "/pool", "/v1/pets", "/v1/plain", "/v1/self", "/v2/pets"},
		maputil.SortedKeys(joined.Paths))
	for _, key := range []string{"/files", "/alias", "/again"} {
		assert.Equal(t, first.Paths[key], joined.Paths[key], key)
	}
	assert.Equal(t, []string{"https://a.example.com/v1"}, serverURLs(joined.Paths["/ops"].Servers))
	assert.Equal(t, "#/paths/~1v1~1pets", joined.Paths["/v1/plain"].Ref)
	assert.Equal(t, []string{"https://a.example.com"}, serverURLs(joined.Paths["/v1/plain"].Servers), "as the path it references states")
	assert.Equal(t, []string{"https://a.example.com"}, serverURLs(joined.Paths["/v1/pets"].Servers))
	assert.Equal(t, []string{"https://a.example.com"}, serverURLs(joined.Paths["/v1/self"].Servers))
}

// A path item that references a path whose key stays keeps its own key too.
func TestAliasOfAKeptKeyIsKept(t *testing.T) {
	first := openAPIAt(servers("https://a.example.com/v1"), "/pets", "a")
	first.Paths["/v1/pets"] = &parser.PathItem{Servers: servers("https://c.example.com"), Post: &parser.Operation{OperationID: "post"}}
	first.Paths["/cats"] = &parser.PathItem{Ref: "#/paths/~1pets"}

	joined, _ := joinOAS3(t, DefaultConfig(), first, openAPIAt(servers("https://b.example.com/v2"), "/dogs", "b"))

	assert.Equal(t, []string{"/cats", "/pets", "/v1/pets", "/v2/dogs"}, maputil.SortedKeys(joined.Paths))
	assert.Equal(t, []string{"https://a.example.com/v1"}, serverURLs(joined.Paths["/pets"].Servers))
	assert.Equal(t, "#/paths/~1pets", joined.Paths["/cats"].Ref)
	assert.Equal(t, []string{"https://a.example.com/v1"}, serverURLs(joined.Paths["/cats"].Servers))
}

// What a variable says about itself locates nothing; its default and the
// values it may take do.
func TestServerVariablesCompareByWhatTheyLocate(t *testing.T) {
	at := func(variable parser.ServerVariable) []*parser.Server {
		return []*parser.Server{{URL: "https://{region}.example.com", Variables: map[string]parser.ServerVariable{"region": variable}}}
	}
	differ := func(a, b []*parser.Server) bool {
		_, result := joinOAS3(t, DefaultConfig(), openAPIAt(a, "/pets", "a"), openAPIAt(b, "/cats", "b"))
		return len(warningsOf(result, WarnServersPerPath)) == 1
	}
	base := parser.ServerVariable{Default: "eu", Enum: []string{"eu", "us"}}
	described := base
	described.Description, described.Extra = "the region", map[string]any{"x-note": true}

	assert.False(t, differ(at(base), at(described)))
	assert.True(t, differ(at(base), at(parser.ServerVariable{Default: "eu", Enum: []string{"eu"}})))
	assert.True(t, differ(at(parser.ServerVariable{Enum: []string{"eu"}}), at(parser.ServerVariable{Enum: []string{"eu"}, DefaultAbsent: true})),
		"an empty default is a default")
	assert.True(t, differ(at(base), servers("https://{region}.example.com")))
	other := at(base)
	other[0].Variables = map[string]parser.ServerVariable{"zone": base}
	assert.True(t, differ(at(base), other))
	more := at(base)
	more[0].Variables["zone"] = base
	assert.True(t, differ(at(base), more))
	named := func(name string) []*parser.Server {
		return []*parser.Server{{URL: "https://{region}.example.com", Variables: map[string]parser.ServerVariable{name: {}}}}
	}
	assert.True(t, differ(named("region"), named("zone")), "another name is another variable")
	assert.False(t, differ(servers("https://a.example.com"), []*parser.Server{{URL: "https://a.example.com", Variables: map[string]parser.ServerVariable{}}}))
}

// The servers a path item states are its own copy, extensions included.
func TestStatedServersShareNothingWithTheSource(t *testing.T) {
	first := openAPIAt(servers("https://a.example.com/v1"), "/pets", "a")
	first.Servers[0].Extra = map[string]any{"x-a": 1}
	joined, _ := joinOAS3(t, DefaultConfig(), first, openAPIAt(servers("https://b.example.com/v2"), "/pets", "b"))

	joined.Paths["/v1/pets"].Servers[0].Extra["x-a"] = 2
	assert.Equal(t, 1, first.Servers[0].Extra["x-a"])
}

// A key that folds away leaves its place free for the key that folds onto it.
func TestFoldedKeyMayTakeAKeyThatFoldsAway(t *testing.T) {
	first := openAPIAt(servers("https://a.example.com/v1"), "/pets", "outer")
	first.Paths["/v1/pets"] = &parser.PathItem{Get: &parser.Operation{OperationID: "inner"}}

	joined, _ := joinOAS3(t, DefaultConfig(), first, openAPIAt(servers("https://b.example.com/v2"), "/pets", "b"))

	assert.Equal(t, []string{"/v1/pets", "/v1/v1/pets", "/v2/pets"}, maputil.SortedKeys(joined.Paths))
	assert.Equal(t, "outer", joined.Paths["/v1/pets"].Get.OperationID)
	assert.Equal(t, "inner", joined.Paths["/v1/v1/pets"].Get.OperationID)
}

// An operation written beside a $ref that names its own servers keeps the
// item's key, whatever the referenced item asks for.
func TestOperationBesideARefKeepsTheKey(t *testing.T) {
	first := openAPIAt(servers("https://a.example.com/v1"), "/pets", "a")
	first.Paths["/mixed"] = &parser.PathItem{
		Ref:  "#/components/pathItems/Plain",
		Post: &parser.Operation{OperationID: "post", Servers: servers("https://ops.example.com")},
	}
	first.Components = &parser.Components{PathItems: map[string]*parser.PathItem{"Plain": {Get: &parser.Operation{OperationID: "plain"}}}}

	joined, _ := joinOAS3(t, DefaultConfig(), first, openAPIAt(servers("https://b.example.com/v2"), "/pets", "b"))

	assert.Equal(t, []string{"/mixed", "/v1/pets", "/v2/pets"}, maputil.SortedKeys(joined.Paths))
	assert.Equal(t, []string{"https://a.example.com/v1"}, serverURLs(joined.Paths["/mixed"].Servers))
}

// Whether two colliding paths are different URLs is asked of each method both
// define, at the servers that method is served at.
func TestServedApartReadsWhereEachOperationIsServed(t *testing.T) {
	const note = "The two are served at different URLs"
	collide := func(first, second *parser.OAS3Document) string {
		_, err := joinDefault(parsedAs(first, "first.yaml"), parsedAs(second, "second.yaml"))
		require.Error(t, err)
		return err.Error()
	}
	at := func(root, operation []*parser.Server) *parser.OAS3Document {
		doc := openAPIAt(root, "/x", "get")
		doc.Paths["/x"].Get.Servers = operation
		return doc
	}

	t.Run("operations naming different servers", func(t *testing.T) {
		assert.Contains(t, collide(at(servers("https://a.example.com"), servers("https://one.example.com")),
			at(servers("https://a.example.com"), servers("https://two.example.com"))), note)
	})

	t.Run("operations naming the same servers under different documents", func(t *testing.T) {
		assert.NotContains(t, collide(at(servers("https://a.example.com"), servers("https://ops.example.com")),
			at(servers("https://b.example.com"), servers("https://ops.example.com"))), note)
	})

	t.Run("a path item that restates its document's servers", func(t *testing.T) {
		restated := at(servers("https://a.example.com"), nil)
		restated.Paths["/x"].Servers = servers("https://a.example.com")
		assert.NotContains(t, collide(restated, at(servers("https://a.example.com"), nil)), note)
		assert.NotContains(t, collide(at(servers("https://a.example.com"), nil), restated), note)
	})

	t.Run("schemes mean nothing in OAS 3", func(t *testing.T) {
		first, second := at(nil, nil), at(nil, nil)
		first.Paths["/x"].Get.Schemes, second.Paths["/x"].Get.Schemes = []string{"https"}, []string{"http"}
		assert.NotContains(t, collide(first, second), note)
	})

	t.Run("one method at one URL is a collision of one URL", func(t *testing.T) {
		first := at(servers("https://a.example.com"), nil)
		first.Paths["/x"].Post = &parser.Operation{OperationID: "post", Servers: servers("https://one.example.com")}
		second := at(servers("https://a.example.com"), nil)
		second.Paths["/x"].Post = &parser.Operation{OperationID: "post2", Servers: servers("https://two.example.com")}
		assert.NotContains(t, collide(first, second), note)
	})

	t.Run("a method of OAS 3.2 written by name", func(t *testing.T) {
		custom := func(url string) *parser.OAS3Document {
			doc := &parser.OAS3Document{OpenAPI: "3.2.0", OASVersion: parser.OASVersion320, Info: &parser.Info{Title: "t", Version: "1"},
				Servers: servers("https://a.example.com"),
				Paths: parser.Paths{"/x": &parser.PathItem{AdditionalOperations: map[string]*parser.Operation{
					"PURGE": {OperationID: "purge", Servers: servers(url)}, "NOTHING": nil,
				}}}}
			return doc
		}
		join := func(a, b *parser.OAS3Document) string {
			first, second := parsedAs(a, "first.yaml"), parsedAs(b, "second.yaml")
			for _, doc := range []*parser.ParseResult{&first, &second} {
				doc.Version, doc.OASVersion = "3.2.0", parser.OASVersion320
			}
			_, err := joinDefault(first, second)
			require.Error(t, err)
			return err.Error()
		}
		assert.Contains(t, join(custom("https://one.example.com"), custom("https://two.example.com")), note)
		assert.NotContains(t, join(custom("https://one.example.com"), custom("https://one.example.com")), note)
	})

	t.Run("nothing is said of a path item written as a $ref", func(t *testing.T) {
		referencing := func() *parser.OAS3Document {
			doc := at(servers("https://one.example.com"), nil)
			doc.Paths["/x"] = &parser.PathItem{Ref: "#/components/pathItems/X"}
			doc.Components = &parser.Components{PathItems: map[string]*parser.PathItem{
				"X": {Servers: servers("https://two.example.com"), Get: &parser.Operation{OperationID: "x"}},
			}}
			return doc
		}
		assert.NotContains(t, collide(referencing(), at(servers("https://two.example.com"), nil)), note)
		assert.NotContains(t, collide(at(servers("https://two.example.com"), nil), referencing()), note)
	})

	t.Run("no method in common", func(t *testing.T) {
		posts := func(root []*parser.Server) *parser.OAS3Document {
			doc := at(root, nil)
			doc.Paths["/x"].Post, doc.Paths["/x"].Get = doc.Paths["/x"].Get, nil
			return doc
		}
		assert.Contains(t, collide(at(servers("https://a.example.com/v1"), nil), posts(servers("https://b.example.com/v1"))), note)
		assert.NotContains(t, collide(at(servers("https://a.example.com"), nil), posts(servers("https://a.example.com"))), note)
	})
}

// Several collisions each say where the two sides are written: the line when it
// is known, and the key a document wrote when the joined key is another.
func TestSeveralCollisionsKeepTheirLocations(t *testing.T) {
	parse := func(name, basePath, pad, key string) parser.ParseResult {
		res, err := parser.ParseWithOptions(
			parser.WithBytes(fmt.Appendf(nil, swaggerLocated, basePath, pad, key)),
			parser.WithSourceMap(true),
		)
		require.NoError(t, err)
		res.SourcePath = name
		return *res
	}
	first := parse("first.yaml", "/v1", `  /cats: {}
`, "/pets")
	second := parse("second.yaml", "/", `  /v1/cats: {}
`, "/v1/pets")
	const strategy = "  Strategy: fail (set --path-strategy to 'accept-left' or 'accept-right' to resolve)"

	_, err := JoinWithOptions(
		WithParsed(first, second),
		WithSourceMaps(map[string]*parser.SourceMap{"first.yaml": first.SourceMap, "second.yaml": second.SourceMap}),
	)
	require.EqualError(t, err, "joiner: 2 collisions in paths:\n"+
		"  '/v1/cats': first at paths./cats (line 8), also at paths./v1/cats (line 8)\n"+
		"  '/v1/pets': first at paths./pets (line 10), also at paths./v1/pets (line 10)\n"+
		"  First defined in:  first.yaml\n"+
		"  Also defined in:   second.yaml\n"+strategy)

	_, err = JoinWithOptions(WithParsed(first, second))
	require.EqualError(t, err, "joiner: 2 collisions in paths:\n"+
		"  '/v1/cats': first at paths./cats, also at paths./v1/cats\n"+
		"  '/v1/pets': first at paths./pets, also at paths./v1/pets\n"+
		"  First defined in:  first.yaml\n"+
		"  Also defined in:   second.yaml\n"+strategy)

	_, err = JoinWithOptions(WithParsed(second, first))
	require.EqualError(t, err, "joiner: 2 collisions in paths:\n"+
		"  '/v1/cats': first at paths./v1/cats, also at paths./cats\n"+
		"  '/v1/pets': first at paths./v1/pets, also at paths./pets\n"+
		"  First defined in:  second.yaml\n"+
		"  Also defined in:   first.yaml\n"+strategy)

	third := parse("third.yaml", "/v1", `  /cats: {}
`, "/pets")
	_, err = JoinWithOptions(
		WithParsed(first, third),
		WithSourceMaps(map[string]*parser.SourceMap{"first.yaml": first.SourceMap, "third.yaml": third.SourceMap}),
	)
	require.EqualError(t, err, "joiner: 2 collisions in paths:\n"+
		"  '/cats': first at paths./cats (line 8), also at paths./cats (line 8)\n"+
		"  '/pets': first at paths./pets (line 10), also at paths./pets (line 10)\n"+
		"  First defined in:  first.yaml\n"+
		"  Also defined in:   third.yaml\n"+strategy)
}

// A refused schema collision names the same schema on every run.
func TestRefusedSchemaCollisionNamesTheFirstByName(t *testing.T) {
	names := []string{"Zebra", "Mango", "Alpha", "Quince", "Delta", "Kiwi", "Banana", "Yam"}
	oas3 := func(id string) parser.ParseResult {
		doc := openAPIAt(nil, "/"+id, id)
		doc.OpenAPI, doc.OASVersion = "3.1.0", parser.OASVersion310
		doc.Components = &parser.Components{Schemas: map[string]*parser.Schema{}, PathItems: map[string]*parser.PathItem{}}
		for _, name := range names {
			doc.Components.Schemas[name] = &parser.Schema{Type: "string", Description: id}
			doc.Components.PathItems[name] = &parser.PathItem{Description: id}
		}
		pr := parsedAs(doc, id+".yaml")
		pr.Version, pr.OASVersion = "3.1.0", parser.OASVersion310
		return pr
	}
	oas2 := func(id string) parser.ParseResult {
		doc := swaggerAt("api.example.com", nil, "/"+id, id)
		doc.Definitions = map[string]*parser.Schema{}
		for _, name := range names {
			doc.Definitions[name] = &parser.Schema{Type: "string", Description: id}
		}
		return parsedAsOAS2(doc, id+".yaml")
	}
	for range 20 {
		_, err := JoinWithOptions(WithParsed(oas3("a"), oas3("b")), WithSchemaStrategy(StrategyFailOnCollision))
		require.ErrorContains(t, err, "collision in components.schemas: 'Alpha'")

		_, err = JoinWithOptions(WithParsed(oas2("a"), oas2("b")), WithSchemaStrategy(StrategyFailOnCollision))
		require.ErrorContains(t, err, "collision in definitions: 'Alpha'")

		_, err = JoinWithOptions(WithParsed(oas3("a"), oas3("b")), WithSchemaStrategy(StrategyAcceptLeft), WithComponentStrategy(StrategyFailOnCollision))
		require.ErrorContains(t, err, "collision in components.pathItems: 'Alpha'")
	}
}

// A strategy that cannot decide a path collision is reported as what it is.
func TestPathCollisionUnderAnUnknownStrategy(t *testing.T) {
	config := DefaultConfig()
	config.PathStrategy = CollisionStrategy("no-such-strategy")
	_, err := New(config).JoinParsed([]parser.ParseResult{
		parsedAs(openAPIAt(nil, "/pets", "a"), "first.yaml"),
		parsedAs(openAPIAt(nil, "/pets", "b"), "second.yaml"),
	})
	require.ErrorContains(t, err, "no-such-strategy")
	var collision *CollisionError
	assert.NotErrorAs(t, err, &collision)
}

// A path refused in a later document is reported with the ones refused before
// it, so one run of the join names them all.
func TestRefusedCollisionsAreCollectedAcrossDocuments(t *testing.T) {
	const want = "joiner: 2 collisions in paths:\n" +
		"  '/a'\n" +
		"  First defined in:  first.yaml\n" +
		"  Also defined in:   second.yaml\n" +
		"  '/b'\n" +
		"  First defined in:  first.yaml\n" +
		"  Also defined in:   third.yaml\n" +
		"  Strategy: fail (set --path-strategy to 'accept-left' or 'accept-right' to resolve)"

	t.Run("OAS 3", func(t *testing.T) {
		first := openAPIAt(nil, "/a", "a1")
		first.Paths["/b"] = &parser.PathItem{Get: &parser.Operation{OperationID: "b1"}}
		third := openAPIAt(nil, "/b", "b3")
		// A schema the third document shares with the first is not what the
		// join failed on.
		first.Components = &parser.Components{Schemas: map[string]*parser.Schema{"S": {Type: "string"}}}
		third.Components = &parser.Components{Schemas: map[string]*parser.Schema{"S": {Type: "integer"}}}

		_, err := JoinWithOptions(WithParsed(parsedAs(first, "first.yaml"), parsedAs(openAPIAt(nil, "/a", "a2"), "second.yaml"),
			parsedAs(third, "third.yaml")), WithSchemaStrategy(StrategyFailOnCollision))
		require.EqualError(t, err, want)
		var all *CollisionsError
		require.ErrorAs(t, err, &all)
		assert.Len(t, all.Collisions, 2)
	})

	t.Run("OAS 2", func(t *testing.T) {
		first := swaggerAt("api.example.com", nil, "/a", "a1")
		first.Paths["/b"] = &parser.PathItem{Get: &parser.Operation{OperationID: "b1"}}
		third := swaggerAt("api.example.com", nil, "/b", "b3")
		first.Definitions = map[string]*parser.Schema{"S": {Type: "string"}}
		third.Definitions = map[string]*parser.Schema{"S": {Type: "integer"}}

		_, err := JoinWithOptions(WithParsed(parsedAsOAS2(first, "first.yaml"),
			parsedAsOAS2(swaggerAt("api.example.com", nil, "/a", "a2"), "second.yaml"),
			parsedAsOAS2(third, "third.yaml")), WithSchemaStrategy(StrategyFailOnCollision))
		require.EqualError(t, err, want)
	})

	t.Run("one collision in a later document is still one", func(t *testing.T) {
		_, err := joinDefault(parsedAs(openAPIAt(nil, "/a", "a1"), "first.yaml"), parsedAs(openAPIAt(nil, "/c", "c"), "second.yaml"),
			parsedAs(openAPIAt(nil, "/a", "a3"), "third.yaml"))
		var one *CollisionError
		require.ErrorAs(t, err, &one)
		var all *CollisionsError
		assert.NotErrorAs(t, err, &all)
		assert.Equal(t, "third.yaml", one.SecondFile)
	})
}

// The collision report places a handler's resolution where each document wrote
// the path, which for a folded key is not the joined key.
func TestCollisionReportPlacesAFoldedPath(t *testing.T) {
	parse := func(name, basePath, pad, key string) parser.ParseResult {
		res, err := parser.ParseWithOptions(
			parser.WithBytes(fmt.Appendf(nil, swaggerLocated, basePath, pad, key)),
			parser.WithSourceMap(true),
		)
		require.NoError(t, err)
		res.SourcePath = name
		return *res
	}
	first := parse("first.yaml", "/v1", "", "/pets")
	second := parse("second.yaml", "/", `  /other: {}
`, "/v1/pets")

	for name, resolution := range map[string]CollisionResolution{
		"left": AcceptLeft(), "right": AcceptRight(), "deduplicate": Deduplicate(),
		"custom": UseCustomValue(&parser.PathItem{}),
	} {
		result, err := JoinWithOptions(
			WithParsed(first, second),
			WithSourceMaps(map[string]*parser.SourceMap{"first.yaml": first.SourceMap, "second.yaml": second.SourceMap}),
			WithCollisionReport(true),
			WithCollisionHandlerFor(func(CollisionContext) (CollisionResolution, error) { return resolution, nil }, CollisionTypePath),
		)
		require.NoError(t, err, name)
		require.NotNil(t, result.CollisionDetails, name)
		require.Len(t, result.CollisionDetails.Events, 1, name)
		event := result.CollisionDetails.Events[0]
		assert.Equal(t, "/v1/pets", event.SchemaName, name)
		assert.Equal(t, 9, event.LeftLine, name)
		assert.Equal(t, 10, event.RightLine, name)
	}
}

// Each path item a mount places states servers of its own: a change to one
// path item's servers, or to its list, reaches no other path item and no source.
func TestMountedServersAreEachPathItemsOwn(t *testing.T) {
	tests := []struct {
		name          string
		first, second string
		// servers holds the urls each path's servers are stated at.
		servers map[string][]string
	}{
		{
			name: "folded under the servers' path",
			first: `openapi: 3.0.3
info:
  title: First
  version: "1"
servers:
  - url: https://{region}.a.example.com/v1
    x-team: pets
    variables:
      region:
        default: eu
        enum: [eu, us]
  - url: https://a.example.com/v1
paths:
  /pets:
    get:
      responses:
        "200":
          description: ok
  /cats:
    get:
      responses:
        "200":
          description: ok
  /dogs:
    get:
      responses:
        "200":
          description: ok
`,
			second: `openapi: 3.0.3
info:
  title: Second
  version: "1"
servers:
  - url: https://b.example.com/v2
paths:
  /birds:
    get:
      responses:
        "200":
          description: ok
`,
			servers: map[string][]string{
				"/v1/pets":  {"https://{region}.a.example.com", "https://a.example.com"},
				"/v1/cats":  {"https://{region}.a.example.com", "https://a.example.com"},
				"/v1/dogs":  {"https://{region}.a.example.com", "https://a.example.com"},
				"/v2/birds": {"https://b.example.com"},
			},
		},
		{
			name: "whole, under one prefix on different hosts",
			first: `openapi: 3.0.3
info:
  title: First
  version: "1"
servers:
  - url: https://{region}.a.example.com/v1
    x-team: pets
    variables:
      region:
        default: eu
        enum: [eu, us]
  - url: https://a.example.com/v1
paths:
  /pets:
    get:
      responses:
        "200":
          description: ok
  /cats:
    get:
      responses:
        "200":
          description: ok
  /dogs:
    get:
      responses:
        "200":
          description: ok
`,
			second: `openapi: 3.0.3
info:
  title: Second
  version: "1"
servers:
  - url: https://b.example.com/v1
paths:
  /birds:
    get:
      responses:
        "200":
          description: ok
`,
			servers: map[string][]string{
				"/pets":  {"https://{region}.a.example.com/v1", "https://a.example.com/v1"},
				"/cats":  {"https://{region}.a.example.com/v1", "https://a.example.com/v1"},
				"/dogs":  {"https://{region}.a.example.com/v1", "https://a.example.com/v1"},
				"/birds": {"https://b.example.com/v1"},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			first := parseMounted(t, "first.yaml", tt.first)
			second := parseMounted(t, "second.yaml", tt.second)
			firstBefore := first.Document.(*parser.OAS3Document).DeepCopy()
			secondBefore := second.Document.(*parser.OAS3Document).DeepCopy()

			result, err := joinDefault(first, second)
			require.NoError(t, err)
			joined := result.Document.(*parser.OAS3Document)
			require.Len(t, joined.Paths, 4)
			stated := map[string][]string{}
			for key, item := range joined.Paths {
				for _, server := range item.Servers {
					stated[key] = append(stated[key], server.URL)
				}
			}
			require.Equal(t, tt.servers, stated, "the servers each path is served at")

			// No two path items, and no path item and source, share a server.
			owners := map[*parser.Server]string{}
			for _, source := range []*parser.OAS3Document{first.Document.(*parser.OAS3Document), second.Document.(*parser.OAS3Document)} {
				for _, server := range source.Servers {
					owners[server] = "a source"
				}
			}
			for _, key := range maputil.SortedKeys(joined.Paths) {
				for _, server := range joined.Paths[key].Servers {
					owner, shared := owners[server]
					require.False(t, shared, "%s shares a server with %s", key, owner)
					owners[server] = key
				}
			}

			want := map[string][]*parser.Server{}
			for key, item := range joined.Paths {
				want[key] = copyServers(item.Servers)
			}
			for _, key := range maputil.SortedKeys(joined.Paths) {
				item := joined.Paths[key]
				changed := copyServers(item.Servers)
				for _, server := range item.Servers {
					server.URL += "/changed"
					server.Description = "changed"
					if server.Variables != nil {
						server.Variables["region"] = parser.ServerVariable{Default: "changed"}
					}
					if server.Extra != nil {
						server.Extra["x-team"] = "changed"
					}
				}
				item.Servers = append(item.Servers, &parser.Server{URL: "https://appended.example.com"})
				for other, servers := range want {
					if other != key {
						assert.Equal(t, servers, joined.Paths[other].Servers, "changing %s changed %s", key, other)
					}
				}
				item.Servers = changed
			}
			assert.True(t, firstBefore.Equals(first.Document.(*parser.OAS3Document)), "the first source is left as it was")
			assert.True(t, secondBefore.Equals(second.Document.(*parser.OAS3Document)), "the second source is left as it was")
		})
	}
}

// Copies made after the arrays that hold them have grown share nothing with
// the earlier ones, which stay as they were, or with what they copy.
func TestMountCopiesStayApartWhenTheirArraysGrow(t *testing.T) {
	const count = 12
	// Servers are cut to their bases only when every one of them has a url, so
	// the list with a nil entry is only ever stated whole.
	cut := []*parser.Server{
		{URL: "https://a.example.com/v1", Variables: map[string]parser.ServerVariable{"v": {Default: "x"}}},
		{URL: "https://b.example.com/v1"},
	}
	whole := []*parser.Server{cut[0], nil, cut[1]}
	bases := []string{"https://a.example.com", "https://b.example.com"}
	copies := newMountCopies(1, 1)

	items := make([]*parser.PathItem, count)
	lists := make([][]*parser.Server, count)
	for i := range count {
		items[i] = copies.pathItem(&parser.PathItem{Summary: strconv.Itoa(i)})
		if i%2 == 0 {
			lists[i] = copies.serverList(cut, bases)
		} else {
			lists[i] = copies.serverList(whole, nil)
		}
	}

	urls := func(servers []*parser.Server) []string {
		var urls []string
		for _, server := range servers {
			if server == nil {
				urls = append(urls, "")
				continue
			}
			urls = append(urls, server.URL)
		}
		return urls
	}
	wantCut := []string{"https://a.example.com", "https://b.example.com"}
	wantWhole := []string{"https://a.example.com/v1", "", "https://b.example.com/v1"}
	check := func(i int) {
		assert.Equal(t, strconv.Itoa(i), items[i].Summary)
		assert.Equal(t, len(lists[i]), cap(lists[i]), "an append to the list cannot write past it")
		if i%2 == 0 {
			assert.Equal(t, wantCut, urls(lists[i]))
		} else {
			assert.Equal(t, wantWhole, urls(lists[i]))
		}
		assert.Equal(t, "x", lists[i][0].Variables["v"].Default)
	}
	for i := range count {
		check(i)
		assert.NotSame(t, cut[0], lists[i][0])
		for j := range i {
			assert.NotSame(t, items[j], items[i])
			assert.NotSame(t, lists[j][0], lists[i][0])
		}
	}

	// Changing every copy but the last two, one of each kind, leaves those and
	// the source alone.
	for i := range count - 2 {
		items[i].Summary = "changed"
		lists[i][0].URL = "changed"
		lists[i][0].Variables["v"] = parser.ServerVariable{Default: "changed"}
		lists[i] = append(lists[i], &parser.Server{URL: "appended"})
	}
	check(count - 2)
	check(count - 1)
	assert.Equal(t, wantWhole, urls(whole))
	assert.Equal(t, "x", cut[0].Variables["v"].Default)
}

// The copies for the path items of one document are allocated together, so what
// a mount allocates does not grow with each path item. The copies are kept, as
// a join keeps them, so none can stay on the stack.
func TestPlacingUnderServersAllocatesPerDocument(t *testing.T) {
	const pathCount = 64
	doc := &parser.OAS3Document{
		Servers: []*parser.Server{{URL: "https://a.example.com/v1"}, {URL: "https://b.example.com/v1"}},
		Paths:   make(parser.Paths, pathCount),
	}
	for i := range pathCount {
		doc.Paths["/p"+strconv.Itoa(i)] = &parser.PathItem{Get: &parser.Operation{}}
	}
	bases := []string{"https://a.example.com", "https://b.example.com"}
	kept := make([]*parser.PathItem, 0, pathCount)

	allocs := testing.AllocsPerRun(10, func() {
		kept = kept[:0]
		place := placeUnderServers(doc, "/v1", bases, nil)
		for key, item := range doc.Paths {
			if placed, folded := place(key, item); folded {
				kept = append(kept, placed)
			}
		}
	})
	require.Len(t, kept, pathCount)
	for _, placed := range kept {
		assert.Len(t, placed.Servers, 2)
	}
	assert.LessOrEqual(t, allocs, 8.0, "the arrays are made once, at the size the document needs")
}

// A placement does not depend on the order the keys are asked in, so deciding
// every key at once, as sizing the copies does, places each as asking one key
// at a time does. Generated documents mix references between paths and through
// components, cycles among them, folded keys the document already holds, and
// servers at either level; each is placed in 50 orders.
func TestPlacementsDoNotDependOnTheOrderAsked(t *testing.T) {
	keys := []string{"/a", "/b", "/v1/a", "/v1/b", "/v1/v1/a", "/c"}
	components := []string{"C1", "C2"}
	rng := rand.New(rand.NewPCG(1, 2))
	ref := func() string {
		switch r := rng.IntN(len(keys) + len(components) + 2); {
		case r < len(keys):
			return "#/paths/" + strings.ReplaceAll(keys[r], "/", "~1")
		case r < len(keys)+len(components):
			return "#/components/pathItems/" + components[r-len(keys)]
		default:
			return ""
		}
	}
	item := func() *parser.PathItem {
		if rng.IntN(8) == 0 {
			return nil
		}
		made := &parser.PathItem{Get: &parser.Operation{}, Ref: ref()}
		switch rng.IntN(5) {
		case 0:
			made.Servers = []*parser.Server{{URL: "https://own.example.com"}}
		case 1:
			made.Get.Servers = []*parser.Server{{URL: "https://op.example.com"}}
		}
		return made
	}

	for range 500 {
		doc := &parser.OAS3Document{Paths: parser.Paths{}, Components: &parser.Components{PathItems: map[string]*parser.PathItem{}}}
		var present []string
		for _, key := range keys {
			if rng.IntN(4) != 0 {
				doc.Paths[key] = item()
				present = append(present, key)
			}
		}
		for _, name := range components {
			doc.Components.PathItems[name] = item()
		}

		outcomes := map[string]bool{}
		for range 50 {
			order := slices.Clone(present)
			rng.Shuffle(len(order), func(i, j int) { order[i], order[j] = order[j], order[i] })
			decide := newPlacements(doc, "/v1")
			for _, key := range order {
				decide.of(key)
			}
			var outcome strings.Builder
			for _, key := range present {
				fmt.Fprintf(&outcome, "%s=%d ", key, decide.decided[key])
			}
			outcomes[outcome.String()] = true
		}
		require.Len(t, outcomes, 1, "placements of %v", present)
	}
}

// The copies are sized for the path items that take one: a path item stating
// its own servers takes none, and neither does a path with no item, so a
// document where one path item of many inherits its servers reserves room for
// that one alone.
func TestPlacingUnderServersReservesOnlyWhatIsCopied(t *testing.T) {
	const pathCount, serverCount = 2000, 50
	servers := make([]*parser.Server, serverCount)
	bases := make([]string, serverCount)
	for i := range serverCount {
		servers[i] = &parser.Server{URL: "https://h" + strconv.Itoa(i) + ".example.com/v1"}
		bases[i] = "https://h" + strconv.Itoa(i) + ".example.com"
	}
	document := func(inheriting bool) *parser.OAS3Document {
		doc := &parser.OAS3Document{Servers: servers, Paths: make(parser.Paths, pathCount)}
		for i := range pathCount {
			key := "/p" + strconv.Itoa(i)
			if i%2 == 1 {
				// A path written with no value takes no copy either.
				doc.Paths[key] = nil
				continue
			}
			item := &parser.PathItem{Get: &parser.Operation{}}
			if i > 0 || !inheriting {
				item.Servers = []*parser.Server{{URL: "https://own.example.com/v1"}}
			}
			doc.Paths[key] = item
		}
		return doc
	}
	// placed returns the fewest bytes one placement of every path of doc
	// allocated over a few runs.
	placed := func(doc *parser.OAS3Document) uint64 {
		fewest := uint64(math.MaxUint64)
		for range 3 {
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			place := placeUnderServers(doc, "/v1", bases, nil)
			for key, item := range doc.Paths {
				place(key, item)
			}
			runtime.ReadMemStats(&after)
			fewest = min(fewest, after.TotalAlloc-before.TotalAlloc)
		}
		return fewest
	}

	copied := int64(placed(document(true))) - int64(placed(document(false)))
	oneCopy := int64(unsafe.Sizeof(parser.PathItem{})) + serverCount*int64(unsafe.Sizeof(parser.Server{})+unsafe.Sizeof(&parser.Server{}))
	// Twice one copy leaves room for the size classes an allocation is rounded to.
	assert.LessOrEqual(t, copied, 2*oneCopy, "the copies for one path item that inherits its servers")
}

// TestMountKeepsBlankEntries covers a document whose path keys are folded
// under its basePath while a $ref names one of them, which the mount rewrites
// in a copy: the copy keeps each key written with no value.
func TestMountKeepsBlankEntries(t *testing.T) {
	first := parseNamed(t, "first.yaml", `swagger: "2.0"
info:
  title: a
  version: "1"
basePath: /v1
paths:
  /p:
    get:
      responses:
        "200":
          description: ok
  /q:
    $ref: '#/paths/~1p'
definitions:
  Blank:
parameters:
  Param:
`)
	second := parseNamed(t, "second.yaml", `swagger: "2.0"
info:
  title: b
  version: "1"
basePath: /v2
paths:
  /r:
    get:
      responses:
        "200":
          description: ok
`)
	result, err := joinWith(StrategyAcceptLeft, first, second)
	require.NoError(t, err)
	joined := result.Document.(*parser.OAS2Document)
	assert.Equal(t, "#/paths/~1v1~1p", joined.Paths["/v1/q"].Ref)
	require.Contains(t, joined.Definitions, "Blank")
	assert.Nil(t, joined.Definitions["Blank"])
	require.Contains(t, joined.Parameters, "Param")
	assert.Nil(t, joined.Parameters["Param"])
}
