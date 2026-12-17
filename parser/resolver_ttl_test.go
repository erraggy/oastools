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
