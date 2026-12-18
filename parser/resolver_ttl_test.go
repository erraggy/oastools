package parser

import (
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeServer serves documents by URL from a map, counting how often each is
// fetched, with no network, so a synctest bubble's clock advances while it is
// in use.
type fakeServer struct {
	docs    map[string]string
	fetches map[string]int
}

func newFakeServer(docs map[string]string) *fakeServer {
	return &fakeServer{docs: docs, fetches: make(map[string]int)}
}

func (s *fakeServer) fetch(url string) ([]byte, string, error) {
	s.fetches[url]++
	doc, ok := s.docs[url]
	if !ok {
		return nil, "", fmt.Errorf("no document at %s", url)
	}
	return []byte(doc), "application/yaml", nil
}

const fakeBase = "https://api.example.com"

// A cached document is used again until its TTL passes, and fetched again
// after, giving what the server then serves.
func TestResolveHTTPRefetchesOnceTheTTLPasses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const ttl = time.Minute
		url := fakeBase + "/pet.yaml"
		server := newFakeServer(map[string]string{url: `type: string
`})
		r := NewRefResolverWithHTTP("", fakeBase, server.fetch, 0, 0, 0)
		r.SetCacheTTL(ttl)

		first, err := r.Resolve(nil, url)
		require.NoError(t, err)
		assert.Equal(t, map[string]any{"type": "string"}, first)

		time.Sleep(ttl - time.Second)
		server.docs[url] = `type: integer
`
		cached, err := r.Resolve(nil, url)
		require.NoError(t, err)
		assert.Equal(t, map[string]any{"type": "string"}, cached, "within its TTL the document is not fetched again")
		assert.Equal(t, 1, server.fetches[url])

		time.Sleep(2 * time.Second)
		refetched, err := r.Resolve(nil, url)
		require.NoError(t, err)
		assert.Equal(t, map[string]any{"type": "integer"}, refetched)
		assert.Equal(t, 2, server.fetches[url])
	})
}

// A document fetched again once its cache entry expires is the same document,
// so it does not count a second time against MaxCachedDocuments: a pass after
// the entries expire resolves within a limit equal to the documents named.
func TestResolveHTTPRefetchIsNotANewDocument(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const ttl = time.Minute
		server := newFakeServer(map[string]string{
			fakeBase + "/a.yaml": `type: string
`,
			fakeBase + "/b.yaml": `type: integer
`,
		})
		r := NewRefResolverWithHTTP("", fakeBase, server.fetch, 0, 2, 0)
		r.SetCacheTTL(ttl)
		pass := func() map[string]any {
			schemas := map[string]any{
				"A": map[string]any{"$ref": fakeBase + "/a.yaml"},
				"B": map[string]any{"$ref": fakeBase + "/b.yaml"},
			}
			require.NoError(t, r.ResolveAllRefs(map[string]any{"components": map[string]any{"schemas": schemas}}))
			return schemas
		}
		want := map[string]any{
			"A": map[string]any{"type": "string"},
			"B": map[string]any{"type": "integer"},
		}

		assert.Equal(t, want, pass())
		time.Sleep(ttl + time.Second)
		assert.Equal(t, want, pass())
		assert.Equal(t, 2, server.fetches[fakeBase+"/a.yaml"], "the expired entry is fetched again")
		assert.Equal(t, 2, server.fetches[fakeBase+"/b.yaml"], "the expired entry is fetched again")
	})
}

// A zero TTL keeps a fetched document for the life of the resolver, and a
// negative one keeps nothing, so every resolve fetches.
func TestResolveHTTPCacheTTLZeroAndNegative(t *testing.T) {
	tests := []struct {
		name string
		ttl  time.Duration
		want int
	}{
		{name: "zero caches for good", ttl: 0, want: 1},
		{name: "negative caches nothing", ttl: -time.Second, want: 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				url := fakeBase + "/pet.yaml"
				server := newFakeServer(map[string]string{url: `type: string
`})
				r := NewRefResolverWithHTTP("", fakeBase, server.fetch, 0, 0, 0)
				r.SetCacheTTL(tt.ttl)
				for range 3 {
					got, err := r.Resolve(nil, url)
					require.NoError(t, err)
					assert.Equal(t, map[string]any{"type": "string"}, got)
					time.Sleep(24 * time.Hour)
				}
				assert.Equal(t, tt.want, server.fetches[url])
			})
		})
	}
}

// A pass resolves its own copy of each document it uses, so the cache keeps
// every document as it was read: a later pass reads a dependency whose TTL has
// passed afresh, and a Resolve outside a pass still sees the $ref to it.
func TestResolveCacheKeepsDocumentsAsRead(t *testing.T) {
	for _, shallow := range []bool{false, true} {
		t.Run(fmt.Sprintf("ShallowCopy=%v", shallow), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				const ttl = time.Minute
				a, b := fakeBase+"/a.yaml", fakeBase+"/b.yaml"
				server := newFakeServer(map[string]string{
					a: `A:
  type: object
  properties:
    x: {$ref: './b.yaml#/B'}
`,
					b: `B: {type: string}
`,
				})
				r := NewRefResolverWithHTTP("", fakeBase, server.fetch, 0, 0, 0)
				r.ShallowCopy = shallow
				r.SetCacheTTL(ttl)
				pass := func() any {
					doc := map[string]any{"s": map[string]any{"$ref": a + "#/A"}}
					require.NoError(t, r.ResolveAllRefs(doc))
					return doc["s"]
				}

				_, err := r.Resolve(nil, b+"#/B")
				require.NoError(t, err)
				time.Sleep(30 * time.Second)
				assert.Equal(t, yamlValue(t, `{type: object, properties: {x: {type: string}}}`), pass())

				server.docs[b] = `B: {type: integer}
`
				time.Sleep(31 * time.Second)
				assert.Equal(t, yamlValue(t, `{type: object, properties: {x: {type: integer}}}`), pass(),
					"b.yaml's TTL has passed, so the pass reads it afresh")
				assert.Equal(t, 1, server.fetches[a], "a.yaml is within its TTL")
				assert.Equal(t, 2, server.fetches[b])

				written, err := r.Resolve(nil, a+"#/A")
				require.NoError(t, err)
				assert.Equal(t, yamlValue(t, `{type: object, properties: {x: {$ref: '`+b+`#/B'}}}`), written)
			})
		})
	}
}

// A negative TTL caches nothing, yet the document limit still counts the
// documents a pass uses.
func TestResolveDocumentLimitWithNoCache(t *testing.T) {
	server := newFakeServer(map[string]string{
		fakeBase + "/a.yaml": `type: string
`,
		fakeBase + "/b.yaml": `type: integer
`,
	})
	r := NewRefResolverWithHTTP("", fakeBase, server.fetch, 0, 1, 0)
	r.SetCacheTTL(-time.Second)
	schemas := map[string]any{
		"A": map[string]any{"$ref": fakeBase + "/a.yaml"},
		"B": map[string]any{"$ref": fakeBase + "/b.yaml"},
	}
	err := r.ResolveAllRefs(map[string]any{"components": map[string]any{"schemas": schemas}})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "cached_documents")
	assert.Equal(t, map[string]any{
		"A": map[string]any{"$ref": fakeBase + "/a.yaml"},
		"B": map[string]any{"$ref": fakeBase + "/b.yaml"},
	}, schemas, "the document comes back as written")
}

// One pass reads a document once whatever the TTL, so two fragments of it come
// from one body even when the server answers each fetch differently.
func TestResolvePassReadsADocumentOnce(t *testing.T) {
	fetches := 0
	fetch := func(string) ([]byte, string, error) {
		fetches++
		return fmt.Appendf(nil, `X: {type: string, x-fetch: %d}
Y: {type: string, x-fetch: %d}
`, fetches, fetches), "application/yaml", nil
	}
	r := NewRefResolverWithHTTP("", fakeBase, fetch, 0, 0, 0)
	r.SetCacheTTL(-time.Second)
	doc := map[string]any{
		"x": map[string]any{"$ref": fakeBase + "/one.yaml#/X"},
		"y": map[string]any{"$ref": fakeBase + "/one.yaml#/Y"},
	}
	require.NoError(t, r.ResolveAllRefs(doc))
	assert.Equal(t, 1, fetches)
	assert.Equal(t, map[string]any{"type": "string", "x-fetch": 1}, doc["x"])
	assert.Equal(t, map[string]any{"type": "string", "x-fetch": 1}, doc["y"])
	assert.Empty(t, r.documents, "a negative TTL keeps nothing")
}

// A fetched document's relative references resolve against its URL with the
// dot segments removed, whichever spelling of it a pass meets first:
// "x/.." names the root, so b.yaml is the one at the root.
func TestResolveAnchorsAgainstTheNormalizedURL(t *testing.T) {
	for range resolveRuns {
		server := newFakeServer(map[string]string{
			fakeBase + "/": `X: {$ref: b.yaml}
`,
			fakeBase + "/b.yaml": `type: string
`,
		})
		r := NewRefResolverWithHTTP("", fakeBase, server.fetch, 0, 0, 0)
		doc := map[string]any{
			"a": map[string]any{"$ref": fakeBase + "/x/..#/X"},
			"b": map[string]any{"$ref": fakeBase + "/#/X"},
		}
		require.NoError(t, r.ResolveAllRefs(doc))
		assert.Equal(t, map[string]any{"type": "string"}, doc["a"])
		assert.Equal(t, map[string]any{"type": "string"}, doc["b"])
		assert.Equal(t, map[string]int{fakeBase + "/": 1, fakeBase + "/b.yaml": 1}, server.fetches)
	}
}

// A document fetched again once its TTL passes replaces its cache entry even
// when the cache is full, so it is not fetched again until the new entry's TTL
// passes, whether a pass or a Resolve outside one fetches it.
func TestResolveRefetchReplacesTheEntryInAFullCache(t *testing.T) {
	const ttl = time.Minute
	url := fakeBase + "/a.yaml"
	resolve := map[string]func(t *testing.T, r *RefResolver) any{
		"pass": func(t *testing.T, r *RefResolver) any {
			doc := map[string]any{"s": map[string]any{"$ref": url}}
			require.NoError(t, r.ResolveAllRefs(doc))
			return doc["s"]
		},
		"outside a pass": func(t *testing.T, r *RefResolver) any {
			got, err := r.Resolve(nil, url)
			require.NoError(t, err)
			return got
		},
	}
	for name, resolve := range resolve {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				server := newFakeServer(map[string]string{url: `type: string
`})
				r := NewRefResolverWithHTTP("", fakeBase, server.fetch, 0, 1, 0)
				r.SetCacheTTL(ttl)
				resolve(t, r)
				server.docs[url] = `type: integer
`
				time.Sleep(ttl + time.Second)
				assert.Equal(t, map[string]any{"type": "integer"}, resolve(t, r))
				assert.Len(t, r.documents, 1)
				time.Sleep(time.Second)
				resolve(t, r)
				assert.Equal(t, 2, server.fetches[url])
			})
		})
	}
}

// A pass that fetches an expired document again and reads other bytes replaces
// its cache entry: the entry holds the new bytes, fetched now, and not the
// document decoded from the old ones, so a Resolve within the new TTL returns
// the new body without fetching it.
func TestResolvePassReplacesAnExpiredEntryWithOtherBytes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const ttl = time.Minute
		url := fakeBase + "/a.yaml"
		server := newFakeServer(map[string]string{url: `A: {type: string}
`})
		r := NewRefResolverWithHTTP("", fakeBase, server.fetch, 0, 0, 0)
		r.SetCacheTTL(ttl)
		_, err := r.Resolve(nil, url)
		require.NoError(t, err)
		require.NotNil(t, r.documents[url].doc)

		const changed = `A: {type: integer}
`
		server.docs[url] = changed
		time.Sleep(ttl + time.Second)
		doc := map[string]any{"s": map[string]any{"$ref": url + "#/A"}}
		require.NoError(t, r.ResolveAllRefs(doc))
		assert.Equal(t, map[string]any{"type": "integer"}, doc["s"])
		entry := r.documents[url]
		assert.Equal(t, changed, string(entry.data))
		assert.Nil(t, entry.doc, "the document decoded from the old bytes is dropped")
		assert.WithinDuration(t, time.Now(), entry.fetchTime, 0)

		got, err := r.Resolve(nil, url)
		require.NoError(t, err)
		assert.Equal(t, map[string]any{"A": map[string]any{"type": "integer"}}, got)
		assert.Equal(t, 2, server.fetches[url])
	})
}

// A pass that fetches an expired document again and reads the same bytes keeps
// its cache entry, with the document decoded from them and the source map they
// were merged into, and gives it the later fetch time, so the next pass within
// the TTL does not fetch it again.
func TestResolvePassRenewsAnExpiredEntryWithTheSameBytes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const ttl = time.Minute
		url := fakeBase + "/a.yaml"
		server := newFakeServer(map[string]string{url: `A: {type: string}
`})
		r := NewRefResolverWithHTTP("", fakeBase, server.fetch, 0, 0, 0)
		r.SetCacheTTL(ttl)
		r.SourceMap = NewSourceMap()
		_, err := r.Resolve(nil, url)
		require.NoError(t, err)
		decoded := r.documents[url].doc
		require.NotNil(t, decoded)
		require.Same(t, r.SourceMap, r.documents[url].mappedInto)
		pass := func() any {
			doc := map[string]any{"s": map[string]any{"$ref": url + "#/A"}}
			require.NoError(t, r.ResolveAllRefs(doc))
			return doc["s"]
		}

		time.Sleep(ttl + time.Second)
		assert.Equal(t, map[string]any{"type": "string"}, pass())
		assert.Equal(t, 2, server.fetches[url], "the expired entry is fetched again")
		entry := r.documents[url]
		assert.WithinDuration(t, time.Now(), entry.fetchTime, 0)
		assert.True(t, mapID(entry.doc) == mapID(decoded), "the decoded document is kept")
		assert.Same(t, r.SourceMap, entry.mappedInto)

		time.Sleep(ttl - time.Second)
		assert.Equal(t, map[string]any{"type": "string"}, pass())
		assert.Equal(t, 2, server.fetches[url], "within the TTL of the later fetch the entry is used")
	})
}

// With a negative TTL nothing is cached, so a Resolve outside a pass merges the
// source map of the document it fetched each time.
func TestResolveWithNoCacheMergesTheSourceMap(t *testing.T) {
	url := fakeBase + "/a.yaml"
	server := newFakeServer(map[string]string{url: `x-a: 1
type: string
`})
	r := NewRefResolverWithHTTP("", fakeBase, server.fetch, 0, 0, 0)
	r.SetCacheTTL(-time.Second)
	r.SourceMap = NewSourceMap()
	_, err := r.Resolve(nil, url)
	require.NoError(t, err)
	assert.Equal(t, 2, r.SourceMap.Get("$.type").Line)
}
