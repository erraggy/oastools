package parser

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/oaserrors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A resolver is allowed to be used for several documents, and its node budget
// is per pass.
func TestResolveAllRefs_NodeBudgetIsPerPass(t *testing.T) {
	r := NewRefResolver(t.TempDir(), 0, 0, 0)
	r.SetMaxResolvedNodes(2)
	for i := 0; i < 3; i++ {
		require.NoError(t, r.ResolveAllRefs(map[string]any{"x": 1}), "pass %d", i)
	}
}

func TestReadConfined_SizeLimitDoesNotOverflow(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "f.yaml"), []byte("type: object\n"), 0o600))

	data, err := readConfined(dir, "f.yaml", math.MaxInt64)
	require.NoError(t, err)
	assert.Equal(t, "type: object\n", string(data), "a huge limit must not read as an empty file")

	_, err = readConfined(dir, "f.yaml", 4)
	require.Error(t, err)
}

// Continuing past a failed ref must not mean retrying the same dead URL once
// per reference: with a 30 second timeout that is hours.
func TestResolveHTTPRefs_DeadURLIsTriedOncePerPass(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		http.Error(w, "gone", http.StatusInternalServerError)
	}))
	defer srv.Close()

	var b strings.Builder
	b.WriteString("openapi: 3.0.3\ninfo: {title: t, version: \"1\"}\npaths: {}\ncomponents:\n  schemas:\n")
	for i := 0; i < 30; i++ {
		fmt.Fprintf(&b, "    S%d: {$ref: '%s/dead.yaml#/x'}\n", i, srv.URL)
	}

	p := New()
	p.ResolveRefs = true
	p.ResolveHTTPRefs = true
	res, err := p.ParseBytes([]byte(b.String()))
	require.NoError(t, err)
	require.NotEmpty(t, res.Warnings)

	assert.Equal(t, 1, int(hits.Load()), "30 refs to one dead URL")
}

func TestResolveAllRefs_ReportsEachDistinctRefAndDropsTheMemo(t *testing.T) {
	r := NewRefResolver(t.TempDir(), 0, 0, 0)
	doc := map[string]any{}
	for i := 0; i < 5; i++ {
		doc[fmt.Sprintf("s%d", i)] = map[string]any{"$ref": fmt.Sprintf("./missing.yaml#/s%d", i)}
		doc[fmt.Sprintf("again%d", i)] = map[string]any{"$ref": fmt.Sprintf("./missing.yaml#/s%d", i)}
	}
	err := r.ResolveAllRefs(doc)
	require.Error(t, err)
	assert.Len(t, joinedErrors(err), 5, "each ref reports its failure, once")

	// The memo is dropped with the pass, so a later direct call tries again.
	assert.Nil(t, r.failedLoads)
}

// fullyConnectedSchemas returns a document of n schemas that each reference
// every other one. Every schema is on a cycle with every other, so each use is
// expanded until it meets a schema already being expanded around it, and the
// resolved document grows with n factorial.
func fullyConnectedSchemas(n int) string {
	var b strings.Builder
	b.WriteString("openapi: 3.0.3\ninfo: {title: t, version: \"1\"}\npaths: {}\ncomponents:\n  schemas:\n")
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "    N%d:\n      type: object\n      properties:\n", i)
		for j := 0; j < n; j++ {
			if j != i {
				fmt.Fprintf(&b, "        p%d: {$ref: '#/components/schemas/N%d'}\n", j, j)
			}
		}
	}
	return b.String()
}

// A document whose expansion passes the node limit comes back exactly as
// written, not partly inlined.
func TestResolveRefs_NodeLimitReturnsTheDocumentAsWritten(t *testing.T) {
	spec := []byte(fullyConnectedSchemas(5))

	plain, err := ParseWithOptions(WithBytes(spec))
	require.NoError(t, err)
	want, err := json.Marshal(plain.Document)
	require.NoError(t, err)

	limited, err := ParseWithOptions(WithBytes(spec), WithResolveRefs(true), WithMaxResolvedNodes(1000))
	require.NoError(t, err)
	got, err := json.Marshal(limited.Document)
	require.NoError(t, err)

	warnings := strings.Join(limited.Warnings, "\n")
	require.Contains(t, warnings, "resolved_nodes")
	assert.NotContains(t, warnings, "Circular references detected",
		"a document left as written has no reference left in place by resolution")
	assert.True(t, string(want) == string(got), "the document must come back exactly as written")
}

// encoding/json accepts a repeated object key and keeps the last value, so a
// JSON document can have one that YAML refuses. Restoring the document as
// written after the node limit must still work for it.
func TestResolveRefs_NodeLimitOnJSONWithARepeatedKeyReturnsTheDocumentAsWritten(t *testing.T) {
	var b strings.Builder
	b.WriteString(`{"openapi":"3.0.3","info":{"title":"t","version":"1"},"info":{"title":"t","version":"2"},"paths":{},"components":{"schemas":{"L0":{"type":"string"}`)
	for i := 1; i <= 30; i++ { // inlined, L30 would hold 2^30 leaves
		prev := fmt.Sprintf("#/components/schemas/L%d", i-1)
		fmt.Fprintf(&b, `,"L%d":{"type":"object","properties":{"a":{"$ref":%q},"b":{"$ref":%q}}}`, i, prev, prev)
	}
	b.WriteString("}}}")
	spec := []byte(b.String())

	plain, err := ParseWithOptions(WithBytes(spec))
	require.NoError(t, err)
	want, err := json.Marshal(plain.Document)
	require.NoError(t, err)

	limited, err := ParseWithOptions(WithBytes(spec), WithResolveRefs(true), WithMaxResolvedNodes(5000))
	require.NoError(t, err)
	got, err := json.Marshal(limited.Document)
	require.NoError(t, err)

	require.Contains(t, strings.Join(limited.Warnings, "\n"), "resolved_nodes")
	assert.True(t, string(want) == string(got), "the document must come back exactly as written")
}

// The document limit counts the documents one pass uses, not those earlier
// passes left in the cache.
func TestResolveDocumentLimitCountsOnePass(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"a.yaml": `type: string
`,
		"b.yaml": `type: integer
`,
	})
	r := NewRefResolver(dir, 0, 1, 0)
	first := map[string]any{"s": map[string]any{"$ref": "./a.yaml"}}
	require.NoError(t, r.ResolveAllRefs(first))
	assert.Equal(t, map[string]any{"type": "string"}, first["s"])

	second := map[string]any{"s": map[string]any{"$ref": "./b.yaml"}}
	require.NoError(t, r.ResolveAllRefs(second))
	assert.Equal(t, map[string]any{"type": "integer"}, second["s"])
}

// Two spellings of one file, relative to a relative base directory and
// absolute, are one document: it is read once and counted once, and its source
// map names it by the lesser spelling, whichever the pass met first.
func TestResolveFileSpellingsAreOneDocument(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"a.yaml": `type: string
`})
	t.Chdir(filepath.Dir(dir))
	absolute := filepath.Join(dir, "a.yaml")
	for range resolveRuns {
		r := NewRefResolver(filepath.Base(dir), 0, 1, 0)
		r.ShallowCopy = true
		r.SourceMap = NewSourceMap()
		doc := map[string]any{
			"x": map[string]any{"$ref": "./a.yaml"},
			"y": map[string]any{"$ref": absolute},
		}
		require.NoError(t, r.ResolveAllRefs(doc))
		assert.Equal(t, map[string]any{"type": "string"}, doc["x"])
		x, ok := doc["x"].(map[string]any)
		require.True(t, ok)
		y, ok := doc["y"].(map[string]any)
		require.True(t, ok)
		assert.True(t, mapID(x) == mapID(y), "both spellings resolve to the one copy the pass read")
		assert.Len(t, r.documents, 1)
		assert.Equal(t, absolute, r.SourceMap.Get("$.type").File, "the absolute spelling sorts first")
	}
}

// Two spellings of one URL, one with a dot segment, are one document: it is
// fetched once, by the spelling without the dot segment, and counted once.
func TestResolveURLSpellingsAreOneDocument(t *testing.T) {
	for range resolveRuns {
		server := newFakeServer(map[string]string{fakeBase + "/a.yaml": `X: {type: string}
`})
		r := NewRefResolverWithHTTP("", fakeBase, server.fetch, 0, 1, 0)
		doc := map[string]any{
			"a": map[string]any{"$ref": fakeBase + "/a.yaml#/X"},
			"b": map[string]any{"$ref": fakeBase + "/x/../a.yaml#/X"},
		}
		require.NoError(t, r.ResolveAllRefs(doc))
		assert.Equal(t, map[string]any{"type": "string"}, doc["a"])
		assert.Equal(t, map[string]any{"type": "string"}, doc["b"])
		assert.Equal(t, map[string]int{fakeBase + "/a.yaml": 1}, server.fetches)
	}
}

// A Resolve outside a pass and a pass each decode a document of their own, so
// what the pass resolves in place leaves the document a Resolve returns as
// written, both the one it returned before the pass and the one after.
func TestResolveOutsideAPassKeepsTheDocumentAsWritten(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"a.yaml": `A: {type: object, properties: {x: {$ref: './b.yaml#/B'}}}
`,
		"b.yaml": `B: {type: string}
`,
	})
	server := newFakeServer(map[string]string{
		fakeBase + "/a.yaml": `A: {type: object, properties: {x: {$ref: './b.yaml#/B'}}}
`,
		fakeBase + "/b.yaml": `B: {type: string}
`,
	})
	tests := []struct {
		name     string
		resolver *RefResolver
		ref      string
		// written is a.yaml's A as a Resolve returns it.
		written string
	}{
		{
			name:     "file",
			resolver: NewRefResolver(dir, 0, 0, 0),
			ref:      "./a.yaml#/A",
			written:  `{type: object, properties: {x: {$ref: './b.yaml#/B'}}}`,
		},
		{
			name:     "HTTP",
			resolver: NewRefResolverWithHTTP("", fakeBase, server.fetch, 0, 0, 0),
			ref:      fakeBase + "/a.yaml#/A",
			written:  `{type: object, properties: {x: {$ref: '` + fakeBase + `/b.yaml#/B'}}}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := tt.resolver
			r.ShallowCopy = true
			want := yamlValue(t, tt.written)
			before, err := r.Resolve(nil, tt.ref)
			require.NoError(t, err)
			require.Equal(t, want, before)

			doc := map[string]any{"s": map[string]any{"$ref": tt.ref}}
			require.NoError(t, r.ResolveAllRefs(doc))
			assert.Equal(t, yamlValue(t, `{type: object, properties: {x: {type: string}}}`), doc["s"])

			after, err := r.Resolve(nil, tt.ref)
			require.NoError(t, err)
			assert.Equal(t, want, after)
			assert.Equal(t, want, before, "the document a Resolve returned is left as written")
			beforeMap, ok := before.(map[string]any)
			require.True(t, ok)
			afterMap, ok := after.(map[string]any)
			require.True(t, ok)
			assert.True(t, mapID(beforeMap) == mapID(afterMap), "a Resolve outside a pass keeps the document it decoded")
		})
	}
}

// Outside a pass, the document limit counts what the cache holds: a document
// already cached is read again freely, and a new one past the limit is refused.
// The source map of a document read is merged at once.
func TestResolveOutsideAPassCountsTheCache(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"a.yaml": `type: string
`,
		"b.yaml": `type: integer
`,
	})
	r := NewRefResolver(dir, 0, 1, 0)
	r.SourceMap = NewSourceMap()
	for range 2 {
		got, err := r.Resolve(nil, "./a.yaml")
		require.NoError(t, err)
		assert.Equal(t, map[string]any{"type": "string"}, got)
	}
	assert.Equal(t, 1, r.SourceMap.Get("$.type").Line)

	_, err := r.Resolve(nil, "./b.yaml")
	var limit *oaserrors.ResourceLimitError
	require.ErrorAs(t, err, &limit)
	assert.Equal(t, "cached_documents", limit.ResourceType)
}

// Many references into one file that fails to load cost one read in a pass,
// however many there are: allocation stays near what one read of the file
// costs, where a read per reference would cost the file's size each time.
func TestResolveReadsAFileThatFailsOnceInAPass(t *testing.T) {
	const refs = 200
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		// An unclosed quote: the decoder reads to the end before it fails.
		"bad.yaml": `x: "` + strings.Repeat("a", 64<<10) + "\n",
	})
	doc := make(map[string]any, refs)
	for i := range refs {
		doc[fmt.Sprintf("s%d", i)] = map[string]any{"$ref": fmt.Sprintf("./bad.yaml#/s%d", i)}
	}
	r := NewRefResolver(dir, 0, 0, 0)

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	err := r.ResolveAllRefs(doc)
	runtime.ReadMemStats(&after)

	require.Error(t, err)
	assert.Len(t, joinedErrors(err), refs, "each ref reports the failure")
	assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(4<<20))
}

// The cache holds at most as many documents as the limit allows, however many
// passes a resolver runs: each pass counts its own documents, and a document
// the full cache cannot keep is read again when next used. A Resolve outside a
// pass refuses a document new to a full cache.
func TestResolveCacheHoldsAtMostTheLimit(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"a.yaml": `type: string
`,
		"later.yaml": `type: boolean
`,
		"b.yaml": `type: integer
`,
		"c.yaml": `type: number
`,
	})
	r := NewRefResolver(dir, 0, 1, 0)
	both := map[string]any{
		"p": map[string]any{"$ref": "./a.yaml"},
		"q": map[string]any{"$ref": "./later.yaml"},
	}
	var limit *oaserrors.ResourceLimitError
	require.ErrorAs(t, r.ResolveAllRefs(both), &limit)
	assert.Equal(t, "cached_documents", limit.ResourceType)
	assert.LessOrEqual(t, len(r.documents), 1)

	for _, tt := range []struct{ file, want string }{
		{"later.yaml", "boolean"},
		{"b.yaml", "integer"},
		{"c.yaml", "number"},
		{"a.yaml", "string"},
	} {
		doc := map[string]any{"s": map[string]any{"$ref": "./" + tt.file}}
		require.NoError(t, r.ResolveAllRefs(doc), tt.file)
		assert.Equal(t, map[string]any{"type": tt.want}, doc["s"], tt.file)
		assert.LessOrEqual(t, len(r.documents), 1, tt.file)
	}

	_, err := r.Resolve(nil, "./c.yaml")
	require.ErrorAs(t, err, &limit)
	assert.Equal(t, "cached_documents", limit.ResourceType)
	assert.Equal(t, int64(2), limit.Actual)
	assert.LessOrEqual(t, len(r.documents), 1)
}

// A Resolve outside a pass merges the source map of a document whose map no
// pass merged, as when a pass stopped at a limit, and does so once: a later
// Resolve of the document builds no map again.
func TestResolveOutsideAPassMergesAnUnmergedSourceMapOnce(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"a.yaml": `x-a: 1
type: string
`})
	name := filepath.Join(dir, "a.yaml")
	r := NewRefResolver(dir, 0, 0, 0)
	r.SourceMap = NewSourceMap()
	r.SetMaxResolvedNodes(1)
	var limit *oaserrors.ResourceLimitError
	require.ErrorAs(t, r.ResolveAllRefs(map[string]any{"s": map[string]any{"$ref": "./a.yaml"}}), &limit)
	require.False(t, r.SourceMap.Get("$.type").IsKnown(), "a pass stopped by a limit merges nothing")

	_, err := r.Resolve(nil, "./a.yaml")
	require.NoError(t, err)
	assert.Equal(t, 2, r.SourceMap.Get("$.type").Line)
	built := r.ExternalSourceMaps[name]
	require.NotNil(t, built)

	_, err = r.Resolve(nil, "./a.yaml")
	require.NoError(t, err)
	assert.Same(t, built, r.ExternalSourceMaps[name], "the map is built once")

	r.SetMaxResolvedNodes(0)
	require.NoError(t, r.ResolveAllRefs(map[string]any{"s": map[string]any{"$ref": "./a.yaml"}}))
	built = r.ExternalSourceMaps[name]
	_, err = r.Resolve(nil, "./a.yaml")
	require.NoError(t, err)
	assert.Same(t, built, r.ExternalSourceMaps[name], "a map a pass merged is not built again")
}

// A Resolve outside a pass builds and merges a document's source map at most
// once into each SourceMap: a pass that merged it leaves nothing for a Resolve
// outside a pass to merge into the same map, a Resolve made before the resolver
// had a SourceMap merges it on the first Resolve after, and a SourceMap set in
// place of one it was merged into is merged into by the next Resolve.
func TestResolveMergesASourceMapOncePerDocument(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"a.yaml": `x-a: 1
type: string
`})
	server := newFakeServer(map[string]string{fakeBase + "/a.yaml": `x-a: 1
type: string
`})
	tests := []struct {
		name     string
		resolver func() *RefResolver
		ref      string
		// mapName is the name ExternalSourceMaps keeps the document's map by.
		mapName string
	}{
		{
			name:     "file",
			resolver: func() *RefResolver { return NewRefResolver(dir, 0, 0, 0) },
			ref:      "./a.yaml",
			mapName:  filepath.Join(dir, "a.yaml"),
		},
		{
			name:     "HTTP",
			resolver: func() *RefResolver { return NewRefResolverWithHTTP("", fakeBase, server.fetch, 0, 0, 0) },
			ref:      fakeBase + "/a.yaml",
			mapName:  fakeBase + "/a.yaml",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name+" after a pass", func(t *testing.T) {
			r := tt.resolver()
			r.SourceMap = NewSourceMap()
			require.NoError(t, r.ResolveAllRefs(map[string]any{"s": map[string]any{"$ref": tt.ref}}))
			built := r.ExternalSourceMaps[tt.mapName]
			require.NotNil(t, built)
			for range 2 {
				_, err := r.Resolve(nil, tt.ref)
				require.NoError(t, err)
				assert.Same(t, built, r.ExternalSourceMaps[tt.mapName])
			}
		})
		t.Run(tt.name+" with a SourceMap set later", func(t *testing.T) {
			r := tt.resolver()
			_, err := r.Resolve(nil, tt.ref)
			require.NoError(t, err)
			r.SourceMap = NewSourceMap()
			_, err = r.Resolve(nil, tt.ref)
			require.NoError(t, err)
			assert.Equal(t, 2, r.SourceMap.Get("$.type").Line)
			built := r.ExternalSourceMaps[tt.mapName]
			require.NotNil(t, built)
			_, err = r.Resolve(nil, tt.ref)
			require.NoError(t, err)
			assert.Same(t, built, r.ExternalSourceMaps[tt.mapName])
		})
		t.Run(tt.name+" with a SourceMap replaced", func(t *testing.T) {
			r := tt.resolver()
			r.SourceMap = NewSourceMap()
			_, err := r.Resolve(nil, tt.ref)
			require.NoError(t, err)
			r.SourceMap = NewSourceMap()
			_, err = r.Resolve(nil, tt.ref)
			require.NoError(t, err)
			assert.Equal(t, 2, r.SourceMap.Get("$.type").Line)
			built := r.ExternalSourceMaps[tt.mapName]
			_, err = r.Resolve(nil, tt.ref)
			require.NoError(t, err)
			assert.Same(t, built, r.ExternalSourceMaps[tt.mapName])
		})
		t.Run(tt.name+" with a SourceMap replaced before a pass", func(t *testing.T) {
			r := tt.resolver()
			r.SourceMap = NewSourceMap()
			_, err := r.Resolve(nil, tt.ref)
			require.NoError(t, err)
			r.SourceMap = NewSourceMap()
			require.NoError(t, r.ResolveAllRefs(map[string]any{"s": map[string]any{"$ref": tt.ref}}))
			built := r.ExternalSourceMaps[tt.mapName]
			_, err = r.Resolve(nil, tt.ref)
			require.NoError(t, err)
			assert.Same(t, built, r.ExternalSourceMaps[tt.mapName], "a map a pass merged is not built again")
		})
		t.Run(tt.name+" with a SourceMap replaced after a pass", func(t *testing.T) {
			r := tt.resolver()
			r.SourceMap = NewSourceMap()
			require.NoError(t, r.ResolveAllRefs(map[string]any{"s": map[string]any{"$ref": tt.ref}}))
			r.SourceMap = NewSourceMap()
			_, err := r.Resolve(nil, tt.ref)
			require.NoError(t, err)
			assert.Equal(t, 2, r.SourceMap.Get("$.type").Line)
		})
	}
}

// A Resolve outside a pass refuses a document new to a full cache before
// reading it, so the refused document is never fetched.
func TestResolveRefusesANewDocumentBeforeReadingIt(t *testing.T) {
	a, b := fakeBase+"/a.yaml", fakeBase+"/b.yaml"
	server := newFakeServer(map[string]string{
		a: `type: string
`,
		b: `type: integer
`,
	})
	r := NewRefResolverWithHTTP("", fakeBase, server.fetch, 0, 1, 0)
	_, err := r.Resolve(nil, a)
	require.NoError(t, err)
	_, err = r.Resolve(nil, b)
	var limit *oaserrors.ResourceLimitError
	require.ErrorAs(t, err, &limit)
	assert.Equal(t, "cached_documents", limit.ResourceType)
	assert.Equal(t, map[string]int{a: 1}, server.fetches)
}

// httpTestFetcher fetches a URL from an httptest server, failing on any status
// but 200.
func httpTestFetcher(u string) ([]byte, string, error) {
	resp, err := http.Get(u)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(resp.Body)
	return data, resp.Header.Get("Content-Type"), err
}

// Two spellings of one document that fails to load report one cause, naming
// the document as the resolver knows it, whichever spelling the pass reached
// first: the error reads the same on every run. A file is spelt relative to a
// relative base directory and absolute, a URL with and without a dot segment.
func TestResolveFailedDocumentIsNamedByItsKey(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"bad.yaml": `a: [
`})
	t.Chdir(filepath.Dir(dir))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/bad.yaml":
			_, _ = io.WriteString(w, `a: [
`)
			return
		case "/big.yaml":
			_, _ = io.WriteString(w, `A: {type: string, description: longer than the limit}
`)
			return
		}
		http.NotFound(w, req)
	}))
	t.Cleanup(server.Close)
	fileResolver := func() *RefResolver { return NewRefResolver(filepath.Base(dir), 0, 0, 0) }
	httpResolver := func() *RefResolver {
		return NewRefResolverWithHTTP("", server.URL, httpTestFetcher, 0, 0, 0)
	}
	smallHTTPResolver := func() *RefResolver {
		return NewRefResolverWithHTTP("", server.URL, httpTestFetcher, 0, 0, 16)
	}

	tests := []struct {
		name     string
		resolver func() *RefResolver
		// a and b spell one document; names is the text naming it, by its key,
		// in each ref's error.
		a, b, names string
	}{
		{
			name:     "missing file",
			resolver: fileResolver,
			a:        "./missing.yaml",
			b:        filepath.Join(dir, "missing.yaml"),
			names:    " " + filepath.Join(dir, "missing.yaml") + ":",
		},
		{
			name:     "undecodable file",
			resolver: fileResolver,
			a:        "./bad.yaml",
			b:        filepath.Join(dir, "bad.yaml"),
			names:    " " + filepath.Join(dir, "bad.yaml") + ":",
		},
		{
			name:     "missing URL",
			resolver: httpResolver,
			a:        server.URL + "/missing.yaml",
			b:        server.URL + "/x/../missing.yaml",
			names:    " " + server.URL + "/missing.yaml:",
		},
		{
			name:     "undecodable URL",
			resolver: httpResolver,
			a:        server.URL + "/bad.yaml",
			b:        server.URL + "/x/../bad.yaml",
			names:    " " + server.URL + "/bad.yaml:",
		},
		{
			name:     "oversized URL",
			resolver: smallHTTPResolver,
			a:        server.URL + "/big.yaml",
			b:        server.URL + "/x/../big.yaml",
			names:    "HTTP response from " + server.URL + "/big.yaml exceeds",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			texts := make(map[string]bool)
			for range 20 {
				doc := map[string]any{
					"a": map[string]any{"$ref": tt.a + "#/A"},
					"b": map[string]any{"$ref": tt.b + "#/A"},
				}
				err := tt.resolver().ResolveAllRefs(doc)
				require.Error(t, err)
				texts[err.Error()] = true
			}
			require.Len(t, texts, 1, "the error reads the same on every run")
			for text := range texts {
				assert.Equal(t, 2, strings.Count(text, tt.names), "each ref's error names the document by its key: %s", text)
			}
		})
	}
}

// A pass caches nothing while it runs. One a limit refuses leaves the cache as
// it was, so a later Resolve finds room for a document, and one that resolves
// its document caches what it read in key order, so which documents a full
// cache keeps is the same on every run.
func TestResolvePassCachesInKeyOrderOnceItResolves(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"a.yaml": `type: string
`,
		"b.yaml": `type: integer
`,
		"c.yaml": `type: boolean
`,
	})
	pass := func() map[string]any {
		return map[string]any{
			"a": map[string]any{"$ref": "./a.yaml"},
			"b": map[string]any{"$ref": "./b.yaml"},
		}
	}

	t.Run("refused", func(t *testing.T) {
		for range 50 {
			r := NewRefResolver(dir, 0, 1, 0)
			var limit *oaserrors.ResourceLimitError
			require.ErrorAs(t, r.ResolveAllRefs(pass()), &limit)
			assert.Equal(t, "cached_documents", limit.ResourceType)
			assert.Empty(t, r.documents)

			got, err := r.Resolve(nil, "./a.yaml")
			require.NoError(t, err)
			assert.Equal(t, map[string]any{"type": "string"}, got)
		}
	})

	t.Run("fills the cache", func(t *testing.T) {
		want := []string{filepath.Join(dir, "a.yaml"), filepath.Join(dir, "c.yaml")}
		for range 50 {
			r := NewRefResolver(dir, 0, 2, 0)
			_, err := r.Resolve(nil, "./c.yaml")
			require.NoError(t, err)
			doc := pass()
			require.NoError(t, r.ResolveAllRefs(doc))
			assert.Equal(t, map[string]any{"type": "integer"}, doc["b"])
			assert.Equal(t, want, maputil.SortedKeys(r.documents))
		}
	})
}

// A body of a document read while the TTL is negative, and merged into the
// source map, is not the body the cache holds, so a Resolve that returns the
// cached body merges its locations again: the source map always describes the
// body returned last. The cached body has type on line 1, the one served
// later on line 2.
func TestResolveSourceMapFollowsTheBodyReturned(t *testing.T) {
	var body atomic.Value
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, body.Load().(string))
	}))
	t.Cleanup(server.Close)
	url := server.URL + "/a.yaml"
	const cached = `type: string
`
	const later = `x-a: 1
type: integer
`
	resolve := func(t *testing.T, r *RefResolver) any {
		got, err := r.Resolve(nil, url)
		require.NoError(t, err)
		return got
	}
	pass := func(t *testing.T, r *RefResolver) any {
		doc := map[string]any{"s": map[string]any{"$ref": url}}
		require.NoError(t, r.ResolveAllRefs(doc))
		return doc["s"]
	}

	tests := []struct {
		name string
		// cache reads the body that is cached, and reread reads the later one
		// while the TTL is negative.
		cache, reread func(t *testing.T, r *RefResolver) any
	}{
		{name: "cached by a Resolve, read again by a pass", cache: resolve, reread: pass},
		{name: "cached by a pass, read again by a pass", cache: pass, reread: pass},
		{name: "cached by a Resolve, read again by a Resolve", cache: resolve, reread: resolve},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body.Store(cached)
			r := NewRefResolverWithHTTP("", server.URL, httpTestFetcher, 0, 0, 0)
			r.SourceMap = NewSourceMap()
			assert.Equal(t, map[string]any{"type": "string"}, tt.cache(t, r))
			assert.Equal(t, 1, r.SourceMap.Get("$.type").Line)

			body.Store(later)
			r.SetCacheTTL(-1)
			assert.Equal(t, map[string]any{"x-a": 1, "type": "integer"}, tt.reread(t, r))
			assert.Equal(t, 2, r.SourceMap.Get("$.type").Line)

			r.SetCacheTTL(0)
			assert.Equal(t, map[string]any{"type": "string"}, resolve(t, r), "the cached body is returned")
			assert.Equal(t, 1, r.SourceMap.Get("$.type").Line, "the source map describes the body returned")
		})
	}
}

// doublingSchemas returns n schemas that each refer twice to the next, the last
// one a string, so the first describes about 2^n values.
func doublingSchemas(n int) map[string]any {
	schemas := make(map[string]any, n+1)
	for i := range n {
		next := map[string]any{"$ref": fmt.Sprintf("#/components/schemas/S%d", i+1)}
		schemas[fmt.Sprintf("S%d", i)] = map[string]any{
			"a": next,
			"b": maps.Clone(next),
		}
	}
	schemas[fmt.Sprintf("S%d", n)] = map[string]any{"type": "string"}
	return map[string]any{"components": map[string]any{"schemas": schemas}}
}

// A count past math.MaxInt64 stops there rather than wrapping, and the largest
// node limit is one below it, so even a document describing more values than
// an int64 holds is refused, and left as written, at the largest limit.
func TestResolveNodeLimitAtMaxInt64RefusesASaturatedCount(t *testing.T) {
	doc := doublingSchemas(63)
	want := deepCopyJSONValue(doc)
	r := NewRefResolver("", 1000, 0, 0)
	// Shared targets keep a build cheap, so a count that passed would fail
	// below rather than hang.
	r.ShallowCopy = true
	r.SetMaxResolvedNodes(math.MaxInt64)

	err := r.ResolveAllRefs(doc)
	var limit *oaserrors.ResourceLimitError
	require.ErrorAs(t, err, &limit)
	assert.Equal(t, "resolved_nodes", limit.ResourceType)
	assert.Equal(t, int64(math.MaxInt64-1), limit.Limit)
	assert.Equal(t, int64(math.MaxInt64), limit.Actual)
	assert.Equal(t, want, doc)
}
