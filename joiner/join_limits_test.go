package joiner

import (
	"fmt"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"unsafe"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/internal/issuecap"
	"github.com/erraggy/oastools/oaserrors"
	"github.com/erraggy/oastools/parser"
)

const (
	limitsHead3 = "openapi: 3.0.3\ninfo: {title: t, version: '1'}\n"
	limitsHead2 = "swagger: '2.0'\ninfo: {title: t, version: '1'}\n"
	// limitsOther3 and limitsOther2 are served elsewhere than any other
	// document here, so that each document states where its paths are served.
	limitsOther3 = limitsHead3 + "servers: [{url: /elsewhere}]\npaths: {/z: {get: {responses: {}}}}\n"
	limitsOther2 = limitsHead2 + "basePath: /elsewhere\nschemes: [wss]\npaths: {/z: {get: {responses: {}}}}\n"
)

// numbered returns format once for each number below count.
func numbered(count int, format string) string {
	var b strings.Builder
	for i := range count {
		fmt.Fprintf(&b, format, i)
	}
	return b.String()
}

func limitsParse(t *testing.T, docs ...string) []parser.ParseResult {
	t.Helper()
	parsed := make([]parser.ParseResult, len(docs))
	for i, doc := range docs {
		result, err := parser.ParseWithOptions(parser.WithBytes([]byte(doc)), parser.WithValidateStructure(false))
		require.NoError(t, err)
		result.SourcePath = fmt.Sprintf("doc%d.yaml", i)
		parsed[i] = *result
	}
	return parsed
}

func allocatedBy(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// Where a document's paths are served is stated once for each path, so one long
// text in it would be written thousands of times.
func TestStatingWherePathsAreServedIsLimited(t *testing.T) {
	long := strings.Repeat("a", 200_000)
	paths := "paths:\n" + numbered(1000, "  /p%d: {get: {responses: {}}}\n")
	for name, docs := range map[string][]string{
		"server path":        {limitsHead3 + "servers: [{url: /" + long + "}]\n" + paths, limitsOther3},
		"basePath":           {limitsHead2 + "schemes: [wss]\nbasePath: /" + long + "\n" + paths, limitsOther2},
		"server description": {limitsHead3 + "servers: [{url: 'https://h.example', description: " + long + "}]\n" + paths, limitsOther3},
		"server extension":   {limitsHead3 + "servers: [{url: 'https://h.example', x-a: [{b: " + long + "}]}]\n" + paths, limitsOther3},
		"server variable": {limitsHead3 + "servers: [{url: 'https://{h}.example', variables: {h: {default: " + long + "}}}]\n" + paths,
			limitsOther3},
		"many servers": {limitsHead3 + "servers:\n" + numbered(2000, "  - {url: 'https://h%d.example'}\n") + paths, limitsOther3},
		"many schemes": {limitsHead2 + "basePath: /elsewhere\nschemes: [" + strings.Repeat("https, ", 5000) + "]\n" + paths, limitsOther2},
		"references": {limitsHead3 + "servers: [{url: /" + long + "}]\npaths: {/p: {get: {responses: {}}}}\n" +
			"components: {schemas: {S: {allOf: [&r {$ref: '#/paths/~1p/get'}" + strings.Repeat(", *r", 1000) + "]}}}\n", limitsOther3},
		"x-servers of each path": {limitsHead2 + "basePath: /v1\nx-shared: &x [{url: 'https://h.example/" + long + "/v1'}]\npaths:\n" +
			numbered(1000, "  /p%d: {x-servers: *x, get: {responses: {}}}\n"), limitsOther2},
		"x-servers of each operation": {limitsHead2 + "basePath: /v1\nx-shared: &x [{url: 'https://h.example/" + long + "/v1'}]\npaths:\n" +
			numbered(1000, "  /p%d: {get: {x-servers: *x, responses: {}}}\n"), limitsOther2},
		"a later document": {limitsOther3, limitsHead3 + "servers: [{url: /" + long + "}]\n" + paths},
	} {
		t.Run(name, func(t *testing.T) {
			parsed := limitsParse(t, docs...)
			var result *JoinResult
			var err error
			allocated := allocatedBy(func() { result, err = New(DefaultConfig()).JoinParsed(parsed) })
			require.ErrorIs(t, err, oaserrors.ErrResourceLimit)
			assert.Nil(t, result)
			assert.Less(t, len(err.Error()), 1024)
			// What is under the limit is made before the limit is met.
			assert.Less(t, allocated, uint64(80<<20), "allocated %d MB", allocated>>20)
		})
	}
}

// The documents of a join share one limit, since the joined document holds what
// is stated for each of them.
func TestTheMountedLimitIsOfTheJoin(t *testing.T) {
	const documents, paths = 5, 1000
	prefix := strings.Repeat("a", minMountedBytes/paths*2/5)
	for version, head := range map[string]string{"2.0": limitsHead2 + "basePath: ", "3.x": limitsHead3 + "servers: [{url: "} {
		t.Run(version, func(t *testing.T) {
			end := "\n"
			if version == "3.x" {
				end = "}]\n"
			}
			docs := make([]string, 0, documents)
			for i := range documents {
				docs = append(docs, head+fmt.Sprintf("/v%d", i)+prefix+end+"paths:\n"+numbered(paths, "  /p%d: {get: {responses: {}}}\n"))
			}
			join := func(count int, sourceSize int64) (allocated uint64, err error) {
				parsed := limitsParse(t, docs[:count]...)
				for i := range parsed {
					parsed[i].SourceSize = sourceSize
				}
				allocated = allocatedBy(func() { _, err = New(DefaultConfig()).JoinParsed(parsed) })
				return allocated, err
			}
			// Two fifths of the limit each: the third document is over it.
			_, err := join(2, 1)
			require.NoError(t, err)
			allocated, err := join(documents, 1)
			require.ErrorIs(t, err, oaserrors.ErrResourceLimit)
			assert.ErrorContains(t, err, "doc2.yaml")
			assert.Less(t, allocated, uint64(100<<20), "allocated %d MB", allocated>>20)
			// Placing a document again for a $ref takes back its own count alone.
			reference := "components: {schemas: {S: {$ref: '#/paths/~1p0/get'}}}\n"
			if version == "2.0" {
				reference = "definitions: {S: {$ref: '#/paths/~1p0/get'}}\n"
			}
			docs[1] += reference
			_, err = join(3, 1)
			require.ErrorIs(t, err, oaserrors.ErrResourceLimit)
			// The limit follows the sources taken together.
			_, err = join(documents, 1<<20)
			require.NoError(t, err)
			// Sources of no known size are not taken for small ones.
			_, err = join(documents, 0)
			require.NoError(t, err)
		})
	}
}

// A long prefix that few paths take is no reason to refuse a document, and each
// key is made once, though the keys are placed twice when a $ref follows one.
func TestAFoldedKeyIsMadeOnce(t *testing.T) {
	const prefix, count = 20_000, 1000
	long := strings.Repeat("a", prefix)
	paths := "paths:\n" + numbered(count, "  /p%d: {get: {responses: {}}}\n")
	reference := "components: {schemas: {S: {$ref: '#/paths/~1p0/get'}}}\n"
	for name, docs := range map[string][]string{
		"server path":               {limitsHead3 + "servers: [{url: /" + long + "}]\n" + paths, limitsOther3},
		"server path and reference": {limitsHead3 + "servers: [{url: /" + long + "}]\n" + paths + reference, limitsOther3},
		"basePath":                  {limitsHead2 + "basePath: /" + long + "\n" + paths, limitsOther2},
		"basePath and reference":    {limitsHead2 + "basePath: /" + long + "\n" + paths + "definitions: {S: {$ref: '#/paths/~1p0/get'}}\n", limitsOther2},
	} {
		t.Run(name, func(t *testing.T) {
			parsed := limitsParse(t, docs...)
			var result *JoinResult
			var err error
			allocated := allocatedBy(func() { result, err = New(DefaultConfig()).JoinParsed(parsed) })
			require.NoError(t, err)
			require.Equal(t, count+1, result.Stats.PathCount)
			assert.Less(t, allocated, uint64(prefix*count*3/2), "allocated %d times the keys", allocated/(prefix*count))
		})
	}
}

// A message quotes a long text in part. The path of a warning stays whole.
func TestAJoinMessageQuotesALongTextInPart(t *testing.T) {
	long := strings.Repeat("a", 50_000)
	paths := "paths: {/p: {get: {responses: {}}}}\n"
	acceptLeft := func(c *JoinerConfig) { c.PathStrategy = StrategyAcceptLeft }
	for name, tt := range map[string]struct {
		docs     []string
		config   func(*JoinerConfig)
		category WarningCategory
		path     string
	}{
		"folded server path": {docs: []string{limitsHead3 + "servers: [{url: /" + long + "}]\n" + paths, limitsOther3}, category: WarnPathPrefixFolded, path: "paths"},
		"folded basePath":    {docs: []string{limitsHead2 + "basePath: /" + long + "\n" + paths, limitsOther2}, category: WarnPathPrefixFolded, path: "paths"},
		"path": {docs: []string{limitsHead3 + "paths: {/" + long + ": {}}\n", limitsHead3 + "paths: {/" + long + ": {}}\n"},
			config: acceptLeft, category: WarnPathCollision, path: "paths./" + long},
		"webhook": {docs: []string{"openapi: 3.1.0\npaths: {}\nwebhooks: {" + long + ": {}}\n", "openapi: 3.1.0\npaths: {}\nwebhooks: {" + long + ": {}}\n"},
			config: acceptLeft, category: WarnWebhookCollision, path: "webhooks." + long},
		"schema": {docs: []string{limitsHead3 + "paths: {}\ncomponents: {schemas: {" + long + ": {type: string}}}\n", limitsHead3 + "paths: {}\ncomponents: {schemas: {" + long + ": {type: integer}}}\n"},
			category: WarnSchemaCollision, path: "components.schemas." + long},
		"renamed schema": {docs: []string{limitsHead3 + "paths: {}\ncomponents: {schemas: {" + long + ": {type: string}}}\n", limitsHead3 + "paths: {}\ncomponents: {schemas: {" + long + ": {type: integer}}}\n"},
			config: func(c *JoinerConfig) { c.SchemaStrategy = StrategyRenameRight }, category: WarnSchemaRenamed, path: "schema." + long},
		"deduplicated schema": {docs: []string{limitsHead3 + "paths: {}\ncomponents: {schemas: {" + long + ": {type: string}}}\n", limitsHead3 + "paths: {}\ncomponents: {schemas: {" + long + ": {type: string}}}\n"},
			config: func(c *JoinerConfig) {
				c.SchemaStrategy, c.EquivalenceMode = StrategyDeduplicateEquivalent, "deep"
			}, category: WarnSchemaDeduplicated, path: "schema." + long},
		"extension": {docs: []string{limitsHead3 + "paths: {}\nx-" + long + ": 1\n", limitsHead3 + "paths: {}\nx-" + long + ": 2\n"},
			category: WarnExtensionCollision, path: "x-" + long},
		"unrecognized key": {docs: []string{limitsHead3 + "paths: {}\n" + long + ": 1\n", limitsHead3 + "paths: {}\n"},
			category: WarnUnrecognizedKeysDropped, path: long},
		"webhook not in version": {docs: []string{limitsHead3 + "paths: {}\n", "openapi: 3.1.0\npaths: {}\nwebhooks: {" + long + ": {}}\n"},
			category: WarnFieldNotInVersion, path: "webhooks"},
		"dropped x-servers": {docs: []string{limitsHead2 + "basePath: /" + long + "\npaths: {/" + long + ": {x-servers: 1}}\n", limitsOther2},
			category: WarnPathServersDropped, path: "paths./" + long},
		"$self": {docs: []string{"openapi: 3.2.0\n$self: https://a.example/" + long + "\npaths: {}\n", "openapi: 3.2.0\n$self: https://b.example/" + long + "\npaths: {}\n"},
			category: WarnSelfDropped, path: "$self"},
		"$self not in version": {docs: []string{"openapi: 3.1.0\npaths: {}\n", "openapi: 3.2.0\n$self: https://b.example/" + long + "\npaths: {}\n"},
			category: WarnSelfDropped, path: "$self"},
		"$self below its version": {docs: []string{"openapi: 3.2.0\n$self: https://a.example/" + long + "\npaths: {}\n",
			"openapi: 3.1.0\n$self: https://b.example/" + long + "\npaths: {}\ncomponents: {schemas: {S: {$ref: '" + long + ".yaml'}}}\n"},
			category: WarnSelfDropped, path: "$self"},
		"relative reference beside a $self below its version": {docs: []string{"openapi: 3.2.0\n$self: https://a.example/" + long + "\npaths: {}\n",
			"openapi: 3.1.0\n$self: https://b.example/" + long + "\npaths: {}\ncomponents: {schemas: {S: {$ref: '" + long + ".yaml'}}}\n"},
			category: WarnRelativeRefsRebased, path: "$self"},
		"same relative $self": {docs: []string{"openapi: 3.2.0\n$self: " + long + "\npaths: {}\n",
			"openapi: 3.2.0\n$self: " + long + "\npaths: {}\ncomponents: {schemas: {S: {$ref: 'a.yaml'}}}\n"},
			category: WarnRelativeRefsRebased, path: "$self"},
		"reference to a dropped webhook": {docs: []string{limitsHead3 + "paths: {}\n", "openapi: 3.1.0\npaths: {}\nwebhooks: {" + long + ": {}}\n" +
			"components: {schemas: {S: {$ref: '#/webhooks/" + long + "/post'}}}\n"},
			category: WarnFieldNotInVersion, path: "webhooks"},
		"references to a dropped webhook": {docs: []string{limitsHead3 + "paths: {}\n", "openapi: 3.1.0\npaths: {}\nwebhooks: {" + long + ": {}}\n" +
			"components: {schemas: {S: {$ref: '#/webhooks/" + long + "/post'}, T: {$ref: '#/webhooks/" + long + "/get'}}}\n"},
			category: WarnFieldNotInVersion, path: "webhooks"},
		"dialect": {docs: []string{"openapi: 3.1.0\njsonSchemaDialect: https://a.example/" + long + "\npaths: {}\n",
			"openapi: 3.1.0\njsonSchemaDialect: https://b.example/" + long + "\npaths: {}\ncomponents: {schemas: {S: {}}}\n"},
			category: WarnDialectChanged, path: "jsonSchemaDialect"},
		"dialect applied": {docs: []string{"openapi: 3.1.0\njsonSchemaDialect: https://a.example/" + long + "\npaths: {}\n",
			"openapi: 3.1.0\npaths: {}\ncomponents: {schemas: {S: {}}}\n"},
			category: WarnDialectChanged, path: "jsonSchemaDialect"},
		"relative reference": {docs: []string{"openapi: 3.2.0\n$self: https://a.example/" + long + "\npaths: {}\n",
			"openapi: 3.2.0\npaths: {}\ncomponents: {schemas: {S: {$ref: '" + long + ".yaml'}}}\n"},
			category: WarnRelativeRefsRebased, path: "$self"},
		"schemes not stated": {docs: []string{limitsHead2 + "schemes: [" + long + "]\npaths: {/" + long + ": {$ref: '#/x-items/a'}}\n",
			limitsHead2 + "schemes: [wss]\npaths: {/z: {get: {responses: {}}}}\n"},
			category: WarnSchemesPerOperation, path: "schemes"},
		"prefixed schema": {docs: []string{limitsHead3 + "paths: {}\ncomponents: {schemas: {" + long + ": {type: string}}}\n", limitsHead3 + "paths: {}\n"},
			config: func(c *JoinerConfig) {
				c.AlwaysApplyPrefix, c.NamespacePrefix = true, map[string]string{"doc0.yaml": "A"}
			}, category: WarnNamespacePrefixed, path: "schema." + long},
	} {
		t.Run(name, func(t *testing.T) {
			config := DefaultConfig()
			if tt.config != nil {
				tt.config(&config)
			}
			result, err := New(config).JoinParsed(limitsParse(t, tt.docs...))
			require.NoError(t, err)
			found := result.StructuredWarnings.ByCategory(tt.category)
			require.NotEmpty(t, found)
			assert.Equal(t, tt.path, found[0].Path)
			for _, warning := range result.Warnings {
				assert.Less(t, len(warning), 2048, "%s", warning[:min(len(warning), 200)])
			}
		})
	}
}

func TestARefusalQuotesALongTextInPart(t *testing.T) {
	long := strings.Repeat("a", 50_000)
	collide := func(paths, server string) []parser.ParseResult {
		doc := limitsHead3 + "servers: [{url: /" + server + "}]\n" + paths
		return limitsParse(t, doc, doc, limitsOther3)
	}
	hosts := func(host string) string {
		return limitsHead2 + "host: " + host + "\npaths: {/p: {}}\n"
	}
	for name, docs := range map[string][]parser.ParseResult{
		"one path":        collide("paths: {/"+long+": {}}\n", "v1"),
		"one folded path": collide("paths: {/p: {}}\n", long),
		"paths":           collide("paths: {/p: {}, /"+long+": {}}\n", "v1"),
		"folded paths":    collide("paths: {/p: {}, /q: {}}\n", long),
		"hosts":           limitsParse(t, hosts("a"+long), hosts("b"+long)),
		"extension":       limitsParse(t, limitsHead3+"paths: {}\nx-"+long+": 1\n", limitsHead3+"paths: {}\nx-"+long+": 2\n"),
	} {
		t.Run(name, func(t *testing.T) {
			config := DefaultConfig()
			config.ExtensionStrategy = StrategyFailOnCollision
			_, err := New(config).JoinParsed(docs)
			require.Error(t, err)
			assert.Less(t, len(err.Error()), 6000)
			var collision *CollisionError
			if name != "hosts" {
				require.ErrorAs(t, err, &collision)
			}
			if strings.HasPrefix(name, "one") {
				assert.Greater(t, len(collision.Key), len(long), "the key stays whole in the error's field")
			}
		})
	}
}

// The limit is on what the paths come to, so a document is refused exactly when
// that is over it, and a larger document may come to more.
func TestTheMountedLimitIsOnWhatIsAdded(t *testing.T) {
	const paths = 1000
	// The path item states the server "/", counted with its list and its fields.
	stated := sizeOf(&[]*parser.Server{{URL: "/"}})
	fits := minMountedBytes/paths - stated
	doc := func(prefix int) string {
		return limitsHead3 + "servers: [{url: /" + strings.Repeat("a", prefix-1) + "}]\npaths:\n" + numbered(paths, "  /p%d: {get: {responses: {}}}\n")
	}
	joined := func(sourceSize int64, first string) error {
		parsed := limitsParse(t, first, limitsOther3)
		parsed[0].SourceSize, parsed[1].SourceSize = sourceSize, 1
		_, err := New(DefaultConfig()).JoinParsed(parsed)
		return err
	}
	require.NoError(t, joined(1, doc(fits)))
	// The paths are placed again when a $ref follows one, and count once.
	reference := "components: {schemas: {S: {$ref: '#/paths/~1p0/get'}}}\n"
	require.NoError(t, joined(1, doc(fits-100)+reference))
	require.ErrorIs(t, joined(1, doc(fits)+reference), oaserrors.ErrResourceLimit, "the reference takes the prefix too")
	require.ErrorIs(t, joined(1, doc(fits+1)), oaserrors.ErrResourceLimit)
	require.ErrorIs(t, joined(minMountedBytes/mountedRatio, doc(fits+1)), oaserrors.ErrResourceLimit)
	require.NoError(t, joined(minMountedBytes/mountedRatio+1<<10, doc(fits+1)))

	// The document at fault is named, and the message says what to look at.
	err := joined(1, doc(2*fits))
	assert.ErrorContains(t, err, "joiner: doc0.yaml: ")
	assert.ErrorContains(t, err, "limit: 67108864")
	assert.ErrorContains(t, err, "server path")
}

// A folded path states each server without its path and that path without its
// trailing slashes, so neither is counted for the slashes.
func TestTheMountedLimitDoesNotCountWhatAFoldLeavesOut(t *testing.T) {
	slashes := strings.Repeat("/", 200_000)
	doc := limitsHead3 + "servers: [{url: 'https://h.example/v1" + slashes + "'}, {url: '/v1" + slashes + "'}]\npaths:\n" +
		numbered(1000, "  /p%d: {get: {responses: {}}}\n")
	result, err := New(DefaultConfig()).JoinParsed(limitsParse(t, doc, limitsOther3))
	require.NoError(t, err)
	item := result.Document.(*parser.OAS3Document).Paths["/v1/p0"]
	require.NotNil(t, item)
	require.Len(t, item.Servers, 2)
	assert.Equal(t, "https://h.example", item.Servers[0].URL)
	assert.Equal(t, "/", item.Servers[1].URL)
}

// A path item that keeps its key states each server whole, and is counted so.
func TestTheMountedLimitCountsAServerStatedWhole(t *testing.T) {
	doc := limitsHead3 + "servers: [{url: /" + strings.Repeat("a", 100_000) + "}]\npaths:\n" +
		numbered(1000, "  /p%d: {get: {servers: [{url: /own}], responses: {}}}\n")
	_, err := New(DefaultConfig()).JoinParsed(limitsParse(t, doc, limitsOther3))
	require.ErrorIs(t, err, oaserrors.ErrResourceLimit)
}

// A document that does not say how large its source was, such as one built in Go
// or an overlay's result, raises the limit of the join and does not multiply it.
func TestTheMountedLimitWithoutASourceSize(t *testing.T) {
	for name, tt := range map[string]struct {
		sizes []int64
		limit int64
	}{
		"small sources":             {[]int64{1, 2 << 19}, 64 << 20},
		"large sources":             {[]int64{10 << 20, 20 << 20}, 32 * (30 << 20)},
		"no sizes":                  {[]int64{0, 0, 0}, 512 << 20},
		"one without a size":        {[]int64{1, 0, 1}, 512 << 20},
		"one without, large source": {[]int64{0, 30 << 20}, 32 * (30 << 20)},
		"a negative size":           {[]int64{-1, 30 << 20}, 32 * (30 << 20)},
	} {
		t.Run(name, func(t *testing.T) {
			docs := make([]parser.ParseResult, len(tt.sizes))
			for i, size := range tt.sizes {
				docs[i].SourceSize = size
			}
			assert.Equal(t, tt.limit, newMountSize(docs).max)
		})
	}
}

func TestTheMountedLimitOfABasePath(t *testing.T) {
	const paths = 1000
	joined := func(sourceSize int64, prefix int, more string) error {
		parsed := limitsParse(t, limitsHead2+"schemes: [wss]\nbasePath: /"+strings.Repeat("a", prefix-1)+"\npaths:\n"+
			numbered(paths, "  /p%d: {get: {responses: {}}}\n")+more, limitsOther2)
		parsed[0].SourceSize, parsed[1].SourceSize = sourceSize, 1
		_, err := New(DefaultConfig()).JoinParsed(parsed)
		return err
	}
	const fits = minMountedBytes / paths
	const reference = "definitions: {S: {$ref: '#/paths/~1p0/get'}}\n"
	require.NoError(t, joined(1, fits, ""))
	require.NoError(t, joined(1, fits-100, reference))
	require.ErrorIs(t, joined(1, fits, reference), oaserrors.ErrResourceLimit)
	require.ErrorIs(t, joined(1, fits+1, ""), oaserrors.ErrResourceLimit)
	require.NoError(t, joined(minMountedBytes/mountedRatio+1<<10, fits+1, ""))
}

func TestTheMountedLimitOfFoldedXServers(t *testing.T) {
	const paths = 1000
	// What a path takes besides the text of the url: the prefix and the list.
	stated := len("/v1") + sizeOf([]any{map[string]any{"url": ""}})
	fits := minMountedBytes/paths - stated
	joined := func(url int, more string) error {
		_, err := New(DefaultConfig()).JoinParsed(limitsParse(t, limitsHead2+"basePath: /v1\nx-shared: &x [{url: '/"+strings.Repeat("a", url-1)+"/v1'}]\npaths:\n"+
			numbered(paths, "  /p%d: {x-servers: *x, get: {responses: {}}}\n")+more, limitsOther2))
		return err
	}
	require.NoError(t, joined(fits, ""))
	require.NoError(t, joined(fits-10, "definitions: {S: {$ref: '#/paths/~1p0/get'}}\n"), "placed twice, counted once")
	require.ErrorIs(t, joined(fits+1, ""), oaserrors.ErrResourceLimit)
	// A list that cannot follow the prefix is left out, so it adds nothing.
	_, err := New(DefaultConfig()).JoinParsed(limitsParse(t, limitsHead2+"basePath: /v1\nx-shared: &x [{url: '/"+strings.Repeat("a", 2*fits)+"'}]\npaths:\n"+
		numbered(paths, "  /p%d: {x-servers: *x, get: {responses: {}}}\n"), limitsOther2))
	require.NoError(t, err)
}

// A folded url is the start of the one the document wrote, so the text is held
// once however many paths state it.
func TestFoldedXServersShareTheirText(t *testing.T) {
	const paths = 300
	url := "https://h.example/" + strings.Repeat("a", 200_000)
	parsed := limitsParse(t, limitsHead2+"basePath: /v1\nx-shared: &x [{url: '"+url+"/v1'}]\npaths:\n"+
		numbered(paths, "  /p%d: {x-servers: *x, get: {responses: {}}}\n"), limitsOther2)
	var result *JoinResult
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	result, err := New(DefaultConfig()).JoinParsed(parsed)
	require.NoError(t, err)
	runtime.GC()
	runtime.ReadMemStats(&after)
	assert.Less(t, int64(after.HeapAlloc)-int64(before.HeapAlloc), int64(4<<20))
	doc, ok := result.Document.(*parser.OAS2Document)
	require.True(t, ok)
	assert.Equal(t, []any{map[string]any{"url": url}}, doc.Paths["/v1/p7"].Extra[serversExtension])
	runtime.KeepAlive(parsed)
}

func TestMountSize(t *testing.T) {
	size := &mountSize{max: 100}
	assert.True(t, size.add(10, 10))
	assert.False(t, size.over())
	assert.True(t, size.add(5, 0))
	assert.True(t, size.add(0, 5))
	assert.False(t, size.add(1, 1))
	assert.True(t, size.over())
	assert.False(t, size.add(0, 0), "nothing more is made once the limit was reached")
	size.restart()
	assert.False(t, size.over())
	assert.True(t, size.add(1, 100))

	size.restart()
	require.True(t, size.add(1, 60))
	size.next()
	assert.False(t, size.add(1, 41), "the documents share the limit")
	size.restart()
	assert.Equal(t, int64(60), size.added, "only what this document added is forgotten")
	size = &mountSize{max: 100}

	const huge = 1 << 40
	assert.False(t, size.add(huge, huge), "the product is more than an int64 holds")
	assert.True(t, size.over())

	var none *mountSize
	none.restart()
	assert.True(t, none.add(huge, huge))
	assert.False(t, none.over())
}

func TestSizeOfCountsAllTextOfAServer(t *testing.T) {
	const text = 10_000
	long := strings.Repeat("a", text)
	short := sizeOf(&parser.Server{})
	for name, server := range map[string]*parser.Server{
		"url":                  {URL: long},
		"description":          {Description: long},
		"name":                 {Name: long},
		"extension":            {Extra: map[string]any{"x-a": []any{map[string]any{"b": long}}}},
		"extension key":        {Extra: map[string]any{long: 1}},
		"variable name":        {Variables: map[string]parser.ServerVariable{long: {}}},
		"variable default":     {Variables: map[string]parser.ServerVariable{"v": {Default: long}}},
		"variable enum":        {Variables: map[string]parser.ServerVariable{"v": {Enum: []string{long}}}},
		"variable description": {Variables: map[string]parser.ServerVariable{"v": {Description: long}}},
	} {
		size := sizeOf(server)
		assert.GreaterOrEqual(t, size, short+text, name)
		assert.Less(t, size, short+text+2000, name)
	}
	assert.Greater(t, sizeOf(&parser.Server{Variables: map[string]parser.ServerVariable{"v": {}}}), mapSlots*int(reflect.TypeFor[parser.ServerVariable]().Size()),
		"a map takes the room of several entries for one")
	extension := []any{map[string]any{"url": "/v1", "n": 1, "none": nil, "list": []any{"a", 1.5, true, []string{"b"}}}, nil, "text", []any{}}
	assert.Equal(t, reflectedSize(reflect.ValueOf(extension)), sizeOf(extension))
	var plain any = []any{map[string]any{"url": "/v1", "list": []any{"a"}}}
	assert.Zero(t, testing.AllocsPerRun(10, func() { sizeOf(plain) }))
	assert.Equal(t, []int{valueBytes, valueBytes}, []int{sizeOf(map[string]any{}), sizeOf(map[string]string{})})
	assert.Zero(t, sizeOf(nil))
	assert.Zero(t, sizeOf([]*parser.Server(nil)[:0:0])-valueBytes)
	assert.Equal(t, 3*valueBytes, sizeOf([]*parser.Server{nil})+valueBytes)
}

// The servers list an operation is given with its document's schemes is counted
// with them, for the operations withSchemes copies it onto and no other.
func TestSchemesAddedCountsWhatEachOperationTakes(t *testing.T) {
	const copied = int(unsafe.Sizeof(parser.Operation{}))
	const extra = int(unsafe.Sizeof("")+unsafe.Sizeof(any(nil))) * mapSlots
	list := []any{map[string]any{"url": strings.Repeat("a", 1000)}}
	schemes := []string{"wss"}
	for name, tt := range map[string]struct {
		extra             map[string]any
		operations, lists int
	}{
		"no list":        {nil, 3, 0},
		"a list":         {map[string]any{serversExtension: list}, 3, 2},
		"an empty list":  {map[string]any{serversExtension: []any{}}, 3, 0},
		"no list at all": {map[string]any{serversExtension: strings.Repeat("a", 1000)}, 3, 0},
		"a null":         {map[string]any{serversExtension: nil}, 3, 0},
	} {
		t.Run(name, func(t *testing.T) {
			item := &parser.PathItem{
				Get: &parser.Operation{}, Put: &parser.Operation{},
				Post:   &parser.Operation{Schemes: []string{"http"}},
				Delete: &parser.Operation{Extra: map[string]any{serversExtension: []any{}}},
				Extra:  tt.extra,
			}
			inherited := inheritedServers(item)
			size := &mountSize{max: minMountedBytes}
			require.True(t, size.addSchemes(item, sizeOf(schemes), inherited))
			assert.Equal(t, int64(tt.operations*(sizeOf(schemes)+copied)+tt.lists*(extra+sizeOf(list))), size.added)

			// What was counted is what is made.
			stated := withSchemes(item, schemes, inherited)
			operations, lists := 0, 0
			for i, field := range operationFields(stated) {
				before := *operationFields(item)[i]
				if *field == before {
					continue
				}
				operations++
				if _, had := before.Extra[serversExtension]; !had && (*field).Extra[serversExtension] != nil {
					lists++
				}
			}
			assert.Equal(t, []int{tt.operations, tt.lists}, []int{operations, lists})
		})
	}
}

// The path item's servers list is counted for each operation that is given it,
// and not for one with a list of its own or where the list is not one that is
// read, since none is copied there.
func TestTheMountedLimitCountsTheServersListsThatAreCopied(t *testing.T) {
	const paths = 1000
	long := strings.Repeat("a", 2*minMountedBytes/paths)
	list := "[{url: 'https://h.example/" + long + "'}]"
	const own = "{x-servers: [], responses: {}}"
	for name, tt := range map[string]struct {
		list, get, put string
		refused        bool
	}{
		"copied onto each operation":        {list, "{responses: {}}", "{responses: {}}", true},
		"copied onto one operation":         {list, own, "{responses: {}}", true},
		"each operation has its own":        {list, own, own, false},
		"an operation with its own schemes": {list, own, "{schemes: [http], responses: {}}", false},
		"a list that is not read":           {"[{description: " + long + "}]", "{responses: {}}", "{responses: {}}", false},
	} {
		t.Run(name, func(t *testing.T) {
			parsed := limitsParse(t, limitsHead2+"basePath: /elsewhere\nschemes: [https]\nx-shared: &x "+tt.list+"\npaths:\n"+
				numbered(paths, "  /p%d: {x-servers: *x, get: "+tt.get+", put: "+tt.put+"}\n"), limitsOther2)
			parsed[0].SourceSize, parsed[1].SourceSize = 1, 1
			_, err := New(DefaultConfig()).JoinParsed(parsed)
			if tt.refused {
				require.ErrorIs(t, err, oaserrors.ErrResourceLimit)
				return
			}
			require.NoError(t, err)
		})
	}
}

// The copies one path item's operations would take are counted before any of
// them is made.
func TestServersListsAreCountedBeforeTheyAreCopied(t *testing.T) {
	operations := ""
	for _, method := range operationNames[:7] {
		operations += ", " + method + ": {responses: {}}"
	}
	parsed := limitsParse(t, limitsHead2+"basePath: /elsewhere\nschemes: [https]\npaths:\n  /p: {x-servers: ["+
		strings.Repeat("{url: /a}, ", 40_000)+"]"+operations+"}\n", limitsOther2)
	parsed[0].SourceSize, parsed[1].SourceSize = 1, 1
	var err error
	allocated := allocatedBy(func() { _, err = New(DefaultConfig()).JoinParsed(parsed) })
	require.ErrorIs(t, err, oaserrors.ErrResourceLimit)
	assert.Less(t, allocated, uint64(40<<20), "allocated %d MB", allocated>>20)
}

// warningDocs join with warnings of several kinds: two before the merge, those
// of the mount, and one for each path and schema both documents hold.
func warningDocs(t *testing.T) []parser.ParseResult {
	t.Helper()
	body := "paths:\n" + numbered(30, "  /p%d: {get: {responses: {}}}\n") + "components:\n  schemas:\n"
	docs := limitsParse(t,
		"openapi: 3.0.3\ninfo: {title: t, version: '1'}\nservers: [{url: /v1}]\n"+body+numbered(30, "    S%d: {type: string}\n"),
		"openapi: 3.1.0\ninfo: {title: t, version: '1'}\nservers: [{url: /v1}]\n"+body+numbered(30, "    S%d: {type: integer}\n"),
		limitsOther3)
	docs[2].SourcePath = ""
	return docs
}

// A result with a limit holds the first warnings of the one without, in both of
// its lists, and counts the others.
func TestALimitedJoinKeepsTheFirstWarnings(t *testing.T) {
	docs := warningDocs(t)
	join := func(options ...Option) *JoinResult {
		result, err := JoinWithOptions(append([]Option{WithParsed(docs...), WithPathStrategy(StrategyAcceptLeft)}, options...)...)
		require.NoError(t, err)
		return result
	}
	all := join(WithMaxWarnings(-1), WithMaxWarningBytes(-1))
	require.Greater(t, len(all.Warnings), 60)
	require.Zero(t, all.OmittedWarnings)
	require.Equal(t, WarnGenericSourceName, all.StructuredWarnings[0].Category)
	require.Equal(t, WarnVersionMismatch, all.StructuredWarnings[1].Category)

	check := func(result *JoinResult, kept int) {
		t.Helper()
		assert.Equal(t, all.Warnings[:kept], result.Warnings)
		assert.Equal(t, all.StructuredWarnings[:kept], result.StructuredWarnings)
		assert.Equal(t, len(all.Warnings)-kept, result.OmittedWarnings)
		assert.Equal(t, all.CollisionCount, result.CollisionCount)
		assert.Equal(t, all.Document, result.Document)
		listed := result.ToParseResult().Warnings
		if result.OmittedWarnings == 0 {
			assert.Equal(t, all.Warnings, listed)
			return
		}
		assert.Equal(t, append(append([]string{}, all.Warnings[:kept]...), fmt.Sprintf("%d more warnings are not listed", len(all.Warnings)-kept)), listed)
	}
	// The default limits are far over an ordinary join.
	check(join(), len(all.Warnings))
	for range 50 {
		for _, count := range []int{1, 2, 3, 10, 40, len(all.Warnings) - 1, len(all.Warnings), len(all.Warnings) + 1} {
			check(join(WithMaxWarnings(count), WithMaxWarningBytes(-1)), min(count, len(all.Warnings)))
		}
		for _, size := range []int{1, 500, 3000, 1 << 20} {
			kept, bytes := 0, 0
			for kept < len(all.Warnings) && bytes < size {
				bytes += len(all.StructuredWarnings[kept].Path) + len(all.Warnings[kept])
				kept++
			}
			check(join(WithMaxWarnings(-1), WithMaxWarningBytes(size)), kept)
		}
	}
	config := DefaultConfig()
	config.PathStrategy, config.MaxWarnings, config.MaxWarningBytes = StrategyAcceptLeft, 7, 1<<20
	check(join(WithConfig(config)), 7)
	config.MaxWarnings, config.MaxWarningBytes = 1<<20, 1
	check(join(WithConfig(config)), 1)
}

// A join whose configuration sets no limit has the shared ones, of the number of
// warnings and of their size.
func TestTheDefaultWarningLimits(t *testing.T) {
	docs := limitsParse(t, limitsOther3)
	const over = issuecap.DefaultMax + 50
	many := make(JoinWarnings, over)
	for i := range many {
		many[i] = &JoinWarning{Message: "m"}
	}
	result := New(DefaultConfig()).newResult(docs, many)
	assert.Len(t, result.Warnings, issuecap.DefaultMax)
	assert.Len(t, result.StructuredWarnings, issuecap.DefaultMax)
	assert.Equal(t, 50, result.OmittedWarnings)

	// Each warning is one MiB, all of them the same text.
	const size = 1 << 20
	text := strings.Repeat("a", size)
	long := make(JoinWarnings, issuecap.DefaultMaxBytes/size+5)
	for i := range long {
		long[i] = &JoinWarning{Path: text}
	}
	result = New(DefaultConfig()).newResult(docs, long)
	assert.Len(t, result.Warnings, issuecap.DefaultMaxBytes/size)
	assert.Equal(t, 5, result.OmittedWarnings)

	// A result that is not a join's has no limit.
	result = &JoinResult{}
	for _, warning := range many {
		result.AddWarning(warning)
	}
	assert.Len(t, result.Warnings, over)
	assert.Zero(t, result.OmittedWarnings)
}

// The path of a warning is whole, so what holds a list of long ones is its size.
func TestLongPathsOfWarningsAreHeldToASize(t *testing.T) {
	long := strings.Repeat("a", 30_000)
	doc := limitsHead3 + "servers: [{url: /" + long + "}]\npaths:\n" + numbered(1000, "  /p%d: {get: {responses: {}}}\n")
	config := DefaultConfig()
	config.PathStrategy, config.MaxWarningBytes = StrategyAcceptLeft, 4<<20
	result, err := New(config).JoinParsed(limitsParse(t, doc, doc, limitsOther3))
	require.NoError(t, err)
	size := 0
	for _, warning := range result.StructuredWarnings {
		size += len(warning.Path) + len(warning.Message)
	}
	assert.GreaterOrEqual(t, size, config.MaxWarningBytes)
	assert.Less(t, size, config.MaxWarningBytes+len(long)+1000)
	assert.Equal(t, 1000+4, len(result.Warnings)+result.OmittedWarnings)
	assert.Equal(t, 1000, result.CollisionCount)
	collision := result.StructuredWarnings.ByCategory(WarnPathCollision)[0]
	assert.Equal(t, "paths./"+long+"/p0", collision.Path)
}

// An error that lists collisions says how many it does not list.
func TestTheTextOfManyCollisionsIsLimited(t *testing.T) {
	var refused CollisionsError
	for i := range 40 {
		first := "a.yaml"
		if i >= 20 {
			first = "b.yaml"
		}
		at := fmt.Sprintf("/p%d", i)
		refused.Collisions = append(refused.Collisions, &CollisionError{Section: "paths", Key: at, FirstFile: first, FirstPath: "paths." + at,
			SecondFile: "c.yaml", SecondPath: "paths." + at, Strategy: StrategyFailOnCollision})
	}
	all := refused.Error()
	assert.NotContains(t, all, " more\n")
	assert.Equal(t, 2, strings.Count(all, "First defined in:"))
	assert.Equal(t, all, refused.text(len(all)))
	assert.Equal(t, all, refused.text(strings.Index(all, "  '/p39'")+1), "the last one is listed, so none is left to count")

	const strategy = "  Strategy: fail (set --path-strategy to 'accept-left' or 'accept-right' to resolve)"
	assert.Equal(t, "joiner: 40 collisions in paths:\n  '/p0'\n  First defined in:  a.yaml\n  Also defined in:   c.yaml\n  and 39 more\n"+strategy, refused.text(1))
	limited := refused.text(strings.Index(all, "  '/p21'"))
	assert.Contains(t, limited, "  '/p20'\n  First defined in:  b.yaml\n  Also defined in:   c.yaml\n  and 19 more\n"+strategy)
}

// The names of the documents are written whole, so long ones reach the default
// limit with few collisions.
func TestTheTextOfCollisionsHasTheDefaultLimit(t *testing.T) {
	const size = 1 << 20
	files := []string{strings.Repeat("a", size), strings.Repeat("b", size)}
	refused := CollisionsError{Collisions: make([]*CollisionError, 2*issuecap.DefaultMaxBytes/size)}
	for i := range refused.Collisions {
		refused.Collisions[i] = &CollisionError{Section: "paths", Key: "/p", FirstFile: files[i%2], SecondFile: "c.yaml", Strategy: StrategyFailOnCollision}
	}
	text := refused.Error()
	assert.GreaterOrEqual(t, len(text), issuecap.DefaultMaxBytes)
	assert.Less(t, len(text), issuecap.DefaultMaxBytes+2*size)
	assert.Regexp(t, `\n  and \d+ more\n  Strategy: `, text[len(text)-200:])
}

// Names of over 128 bytes are found in ordinary documents (Stripe's has schema
// names of up to 136), and two can differ in their last bytes alone, so a
// message quotes a name of up to 512 bytes whole.
func TestAJoinMessageQuotesAnOrdinaryLongNameWhole(t *testing.T) {
	const name = "payment_flows_private_payment_methods_billie_payment_method_options_resource_company_details_resource_company_details_registered_address"
	require.Greater(t, len(name), 128)
	schema3 := func(schemaType string) string {
		return limitsHead3 + "paths: {}\ncomponents: {schemas: {" + name + ": {type: " + schemaType + "}}}\n"
	}
	schemas := []string{schema3("string"), schema3("integer")}
	webhook := "openapi: 3.1.0\npaths: {}\nwebhooks: {" + name + ": {}}\n"
	for label, tt := range map[string]struct {
		docs   []string
		config func(*JoinerConfig)
		want   string
	}{
		"schema": {docs: schemas,
			want: "components.schemas '" + name + "' kept existing value: source doc1.yaml"},
		"renamed schema": {docs: schemas, config: func(c *JoinerConfig) { c.SchemaStrategy = StrategyRenameRight },
			want: "schema '" + name + "' from doc1.yaml renamed to '" + name + "_doc1'"},
		"deduplicated schema": {docs: []string{schemas[0], schemas[0]},
			config: func(c *JoinerConfig) {
				c.SchemaStrategy, c.EquivalenceMode = StrategyDeduplicateEquivalent, "deep"
			},
			want: "schema '" + name + "' deduplicated (structurally equivalent): doc1.yaml"},
		"prefixed schema": {docs: []string{schemas[0], limitsHead3 + "paths: {}\n"},
			config: func(c *JoinerConfig) {
				c.AlwaysApplyPrefix, c.NamespacePrefix = true, map[string]string{"doc0.yaml": "A"}
			},
			want: "schema '" + name + "' prefixed to 'A_" + name + "' (namespace prefix from doc0.yaml)"},
		"webhook": {docs: []string{webhook, webhook}, config: func(c *JoinerConfig) { c.PathStrategy = StrategyAcceptLeft },
			want: "webhook '" + name + "' kept existing value: doc0.yaml -> doc1.yaml"},
		"extension": {docs: []string{limitsHead3 + "paths: {}\nx-" + name + ": 1\n", limitsHead3 + "paths: {}\nx-" + name + ": 2\n"},
			want: "extension 'x-" + name + "' on the document root kept existing value: doc0.yaml -> doc1.yaml"},
		"scheme": {docs: []string{limitsHead2 + "schemes: [" + name + "]\npaths: {/p: {$ref: '#/x-items/a'}}\n", limitsOther2},
			want: "the schemes of doc0.yaml (" + name + ") are not stated on the operations of path '/p', since it is a $ref to a path item " +
				"outside the document's paths: those operations are served over the scheme the joined document is fetched with"},
	} {
		t.Run(label, func(t *testing.T) {
			config := DefaultConfig()
			if tt.config != nil {
				tt.config(&config)
			}
			result, err := New(config).JoinParsed(limitsParse(t, tt.docs...))
			require.NoError(t, err)
			assert.Contains(t, result.Warnings, tt.want)
		})
	}
}
