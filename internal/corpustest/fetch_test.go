package corpustest

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	headA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	headB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

const liveDoc = `{"openapi": "3.1.0", "info": {"title": "Live", "version": "1"}}`

const pinnedDoc = `swagger: "2.0"
info:
  title: Pinned
  version: "1"
`

const pinnedDoc2 = `openapi: 3.2.0
info:
  title: Pinned twin
  version: "1"
`

// upstream serves documents by URL path and counts requests.
type upstream struct {
	mu        sync.Mutex
	docs      map[string]string
	redirects map[string]string
	hits      map[string]int
	srv       *httptest.Server
	heads     map[string]string
	asked     map[string]int
}

func newUpstream(t *testing.T) *upstream {
	t.Helper()
	u := &upstream{
		docs:      map[string]string{},
		redirects: map[string]string{},
		hits:      map[string]int{},
		heads:     map[string]string{"owner/repo@main": headA},
		asked:     map[string]int{},
	}
	u.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u.mu.Lock()
		defer u.mu.Unlock()
		u.hits[r.URL.Path]++
		if r.Header.Get("User-Agent") != userAgent {
			http.Error(w, "no user agent", http.StatusForbidden)
			return
		}
		if target, ok := u.redirects[r.URL.Path]; ok {
			http.Redirect(w, r, target, http.StatusFound)
			return
		}
		doc, ok := u.docs[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(doc))
	}))
	t.Cleanup(u.srv.Close)
	return u
}

func (u *upstream) set(p, doc string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.docs[p] = doc
}

func (u *upstream) totalHits() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	n := 0
	for _, h := range u.hits {
		n += h
	}
	return n
}

func (u *upstream) fetcher(dir string, out *bytes.Buffer) *fetcher {
	client := u.srv.Client()
	client.CheckRedirect = httpsOnlyRedirect
	return &fetcher{
		client:   client,
		rawBase:  u.srv.URL,
		write:    writeAtomic,
		maxBytes: maxDocumentBytes,
		resolve: func(_ context.Context, repo, ref string) (string, error) {
			u.mu.Lock()
			defer u.mu.Unlock()
			u.asked[repo+"@"+ref]++
			head, ok := u.heads[repo+"@"+ref]
			if !ok {
				return "", errors.New("no such branch")
			}
			return head, nil
		},
		dir: dir,
		out: out,
	}
}

// testSources describes one live and two pinned documents sharing a branch.
func testSources(u *upstream, commit string) []source {
	return []source{
		{
			Name: "Live", Filename: "live.json", Format: "json", OASVersion: "3.1.0",
			URL: u.srv.URL + "/live.json", SHA256: hexSHA256([]byte(liveDoc)), SizeBytes: int64(len(liveDoc)),
			Vendored: true, License: "MIT", ExpectedValid: true,
		},
		{
			Name: "Pinned", Filename: "pinned.yaml", Format: "yaml", OASVersion: "2.0",
			Repo: "owner/repo", Ref: "main", Path: "api/pinned.yaml", Commit: commit,
			SHA256: hexSHA256([]byte(pinnedDoc)), SizeBytes: int64(len(pinnedDoc)),
			License: "MIT", ExpectedValid: true,
		},
		{
			Name: "PinnedTwin", Filename: "pinned-twin.yaml", Format: "yaml", OASVersion: "3.2.0",
			Repo: "owner/repo", Ref: "main", Path: "api/twin.yaml", Commit: commit,
			SHA256: hexSHA256([]byte(pinnedDoc2)), SizeBytes: int64(len(pinnedDoc2)),
			License: "MIT", ExpectedValid: true,
		},
	}
}

func serveAll(u *upstream, commit string) {
	u.set("/live.json", liveDoc)
	u.set("/owner/repo/"+commit+"/api/pinned.yaml", pinnedDoc)
	u.set("/owner/repo/"+commit+"/api/twin.yaml", pinnedDoc2)
}

func TestDownload_FetchesMissingThenNothing(t *testing.T) {
	u := newUpstream(t)
	serveAll(u, headA)
	dir := t.TempDir()
	var out bytes.Buffer
	f := u.fetcher(dir, &out)
	sources := testSources(u, headA)

	require.NoError(t, f.download(context.Background(), sources))
	assert.Equal(t, 3, u.totalHits())
	assertFile(t, filepath.Join(dir, "vendored", "live.json"), liveDoc)
	assertFile(t, filepath.Join(dir, "pinned.yaml"), pinnedDoc)
	assertFile(t, filepath.Join(dir, "pinned-twin.yaml"), pinnedDoc2)
	assert.Contains(t, out.String(), "3 fetched, 0 already present, 0 failed")

	out.Reset()
	require.NoError(t, f.download(context.Background(), sources))
	assert.Equal(t, 3, u.totalHits(), "a second download fetches nothing")
	assert.Contains(t, out.String(), "0 fetched, 3 already present, 0 failed")
	assertNoTempFiles(t, dir)
}

func TestDownload_ReplacesStaleCache(t *testing.T) {
	u := newUpstream(t)
	serveAll(u, headA)
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "pinned.yaml"), []byte("stale"), 0o600))

	var out bytes.Buffer
	require.NoError(t, u.fetcher(dir, &out).download(context.Background(), testSources(u, headA)[1:2]))
	assertFile(t, filepath.Join(dir, "pinned.yaml"), pinnedDoc)
}

func TestDownload_ReportsEveryFailure(t *testing.T) {
	u := newUpstream(t)
	u.set("/live.json", `{"openapi": "3.1.1"}`)
	u.set("/owner/repo/"+headA+"/api/twin.yaml", pinnedDoc2)
	dir := t.TempDir()
	var out bytes.Buffer

	err := u.fetcher(dir, &out).download(context.Background(), testSources(u, headA))
	require.Error(t, err)
	msg := err.Error()
	assert.Contains(t, msg, "Live: upstream changed: "+u.srv.URL+"/live.json now serves sha256")
	assert.Contains(t, msg, "run 'make corpus-update' to re-pin")
	assert.Contains(t, msg, "Pinned: GET "+u.srv.URL+"/owner/repo/"+headA+"/api/pinned.yaml: 404")
	assert.Contains(t, out.String(), "1 fetched, 0 already present, 2 failed")

	assertFile(t, filepath.Join(dir, "pinned-twin.yaml"), pinnedDoc2)
	assert.NoFileExists(t, filepath.Join(dir, "vendored", "live.json"))
	assert.NoFileExists(t, filepath.Join(dir, "pinned.yaml"))
}

func TestDownload_PinnedChecksumMismatch(t *testing.T) {
	u := newUpstream(t)
	u.set("/owner/repo/"+headA+"/api/pinned.yaml", `swagger: "2.0"
`)
	var out bytes.Buffer

	err := u.fetcher(t.TempDir(), &out).download(context.Background(), testSources(u, headA)[1:2])
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Pinned: "+u.srv.URL+"/owner/repo/"+headA+"/api/pinned.yaml served sha256")
	assert.NotContains(t, err.Error(), "upstream changed")
}

func TestDownload_VendoredIsVerifiedNotReplaced(t *testing.T) {
	u := newUpstream(t)
	serveAll(u, headA)
	dir := t.TempDir()
	p := filepath.Join(dir, "vendored", "live.json")
	require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o750))
	require.NoError(t, os.WriteFile(p, []byte("edited"), 0o600))
	var out bytes.Buffer

	err := u.fetcher(dir, &out).download(context.Background(), testSources(u, headA)[:1])
	require.Error(t, err)
	assert.Contains(t, err.Error(), "vendored copy has sha256")
	assert.Contains(t, err.Error(), "restore it with 'git checkout -- "+p+"', or run 'make corpus-update' if upstream moved on purpose")
	assert.Equal(t, 0, u.totalHits())
	assertFile(t, p, "edited")
}

func TestUpdate_MovesPinsAndRewrites(t *testing.T) {
	u := newUpstream(t)
	serveAll(u, headA)
	dir := t.TempDir()
	manifestPath := filepath.Join(dir, "sources.json")

	// The manifest as first written: no pins, and listed largest first.
	unpinned := testSources(u, "")
	for i := range unpinned {
		unpinned[i].SHA256 = ""
		unpinned[i].SizeBytes = 0
		unpinned[i].OASVersion = ""
	}
	unpinned[0], unpinned[2] = unpinned[2], unpinned[0]
	writeManifest(t, manifestPath, unpinned)

	var out bytes.Buffer
	f := u.fetcher(dir, &out)
	require.NoError(t, f.update(context.Background(), manifestPath))
	assert.Equal(t, 1, u.asked["owner/repo@main"], "each branch is resolved once")

	got := readManifest(t, manifestPath)
	require.Len(t, got, 3)
	want := testSources(u, headA)
	assert.ElementsMatch(t, want, got)
	for i := 1; i < len(got); i++ {
		assert.LessOrEqual(t, got[i-1].SizeBytes, got[i].SizeBytes)
	}
	assertFile(t, filepath.Join(dir, "vendored", "live.json"), liveDoc)
	assertFile(t, filepath.Join(dir, "pinned.yaml"), pinnedDoc)
	assert.Contains(t, out.String(), fmt.Sprintf("  Pinned: commit (none) -> aaaaaaaaaaaa, size 0 -> %d\n", len(pinnedDoc)))
	assert.Contains(t, out.String(), "3 of 3 documents moved")

	// Unchanged upstream: no diff and nothing reported.
	before, err := os.ReadFile(manifestPath)
	require.NoError(t, err)
	out.Reset()
	require.NoError(t, f.update(context.Background(), manifestPath))
	after, err := os.ReadFile(manifestPath)
	require.NoError(t, err)
	assert.Equal(t, string(before), string(after))
	assert.Equal(t, "0 of 3 documents moved\n", out.String())

	// The branch moves: both entries on it move together.
	u.heads["owner/repo@main"] = headB
	serveAll(u, headB)
	u.set("/owner/repo/"+headB+"/api/twin.yaml", pinnedDoc2+"# changed\n")
	out.Reset()
	require.NoError(t, f.update(context.Background(), manifestPath))
	got = readManifest(t, manifestPath)
	for _, s := range got {
		if s.pinned() {
			assert.Equal(t, headB, s.Commit, s.Name)
		}
	}
	assert.Contains(t, out.String(), fmt.Sprintf("  Pinned: commit aaaaaaaaaaaa -> bbbbbbbbbbbb, size %d -> %d\n", len(pinnedDoc), len(pinnedDoc)))
	assert.Contains(t, out.String(), fmt.Sprintf("  PinnedTwin: commit aaaaaaaaaaaa -> bbbbbbbbbbbb, size %d -> %d\n", len(pinnedDoc2), len(pinnedDoc2)+10))
	assert.NotContains(t, out.String(), "Live:")
	assertNoTempFiles(t, dir)
}

func TestUpdate_ReportsLiveChange(t *testing.T) {
	u := newUpstream(t)
	serveAll(u, headA)
	dir := t.TempDir()
	manifestPath := filepath.Join(dir, "sources.json")
	writeManifest(t, manifestPath, testSources(u, headA))
	u.set("/live.json", liveDoc+"\n")

	var out bytes.Buffer
	require.NoError(t, u.fetcher(dir, &out).update(context.Background(), manifestPath))
	assert.Contains(t, out.String(), "  Live: sha256 "+hexSHA256([]byte(liveDoc))[:12]+" -> "+hexSHA256([]byte(liveDoc + "\n"))[:12]+fmt.Sprintf(", size %d -> %d\n", len(liveDoc), len(liveDoc)+1))
	assertFile(t, filepath.Join(dir, "vendored", "live.json"), liveDoc+"\n")
}

func TestUpdate_FailsClosed(t *testing.T) {
	tests := []struct {
		name  string
		setup func(u *upstream)
		want  string
	}{
		{
			name:  "unfetchable document",
			setup: func(u *upstream) { delete(u.docs, "/owner/repo/"+headB+"/api/pinned.yaml") },
			want:  "Pinned: GET",
		},
		{
			name:  "unresolvable branch",
			setup: func(u *upstream) { delete(u.heads, "owner/repo@main") },
			want:  "Pinned: resolving owner/repo@main: no such branch",
		},
		{
			name:  "no version",
			setup: func(u *upstream) { u.docs["/live.json"] = `{"info": {}}` },
			want:  "Live: document has no openapi or swagger key",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u := newUpstream(t)
			u.heads["owner/repo@main"] = headB
			serveAll(u, headB)
			u.set("/live.json", liveDoc+" ")
			tt.setup(u)
			dir := t.TempDir()
			manifestPath := filepath.Join(dir, "sources.json")
			writeManifest(t, manifestPath, testSources(u, headA))
			before, err := os.ReadFile(manifestPath)
			require.NoError(t, err)

			var out bytes.Buffer
			err = u.fetcher(dir, &out).update(context.Background(), manifestPath)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.want)
			assert.Contains(t, err.Error(), "corpustest: no file was written")

			after, err := os.ReadFile(manifestPath)
			require.NoError(t, err)
			assert.Equal(t, string(before), string(after))
			entries, err := os.ReadDir(dir)
			require.NoError(t, err)
			assert.Len(t, entries, 1, "no document is written")
		})
	}
}

func TestUpdate_RejectsMalformedManifest(t *testing.T) {
	dir := t.TempDir()
	manifestPath := filepath.Join(dir, "sources.json")
	require.NoError(t, os.WriteFile(manifestPath, []byte(`[{"name": "x"}]`), 0o600))
	var out bytes.Buffer
	f := &fetcher{dir: dir, out: &out, write: writeAtomic}
	assert.Error(t, f.update(context.Background(), manifestPath))
	assert.Error(t, f.update(context.Background(), filepath.Join(dir, "missing.json")))
}

func TestCheckPath(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		p := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(p, []byte(content), 0o600))
		return p
	}
	good := write("good.json", liveDoc)
	stale := write("stale.json", "stale")

	tests := []struct {
		name     string
		path     string
		vendored bool
		size     int64
		skip     string
		err      string
	}{
		{name: "present", path: good},
		{name: "missing cache", path: filepath.Join(dir, "missing.json"), skip: "run 'make corpus-download' to fetch"},
		{name: "missing vendored", path: filepath.Join(dir, "missing-vendored.json"), vendored: true, err: "vendored corpus document"},
		{name: "stale", path: stale, err: "corpustest: corpus document " + stale + " has sha256 " + hexSHA256([]byte("stale")) + ", the manifest records " + hexSHA256([]byte(liveDoc)) + ": run 'make corpus-download'"},
		{name: "stale vendored", path: stale, vendored: true, err: "corpustest: vendored corpus document " + stale + " has sha256 " + hexSHA256([]byte("stale")) + ", the manifest records " + hexSHA256([]byte(liveDoc)) + ": restore it with 'git checkout -- " + stale + "', or run 'make corpus-update' if upstream moved on purpose"},
		{name: "wrong size", path: good, size: int64(len(liveDoc)) + 1, err: fmt.Sprintf("corpustest: corpus document %s has %d bytes, the manifest records %d", good, len(liveDoc), len(liveDoc)+1)},
		{name: "relative cache path", path: "github.com/erraggy/oastools/testdata/corpus/doc.json", err: "cannot locate the repository: the corpus path \"github.com/erraggy/oastools/testdata/corpus/doc.json\" is not absolute, as when the tests are built with -trimpath"},
		{name: "relative vendored path", path: "github.com/erraggy/oastools/testdata/corpus/vendored/doc.json", vendored: true, err: "built with -trimpath"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			size := tt.size
			if size == 0 {
				size = int64(len(liveDoc))
			}
			skip, err := checkPath(tt.path, SpecInfo{
				Filename:  filepath.Base(tt.path),
				SHA256:    hexSHA256([]byte(liveDoc)),
				SizeBytes: size,
				Vendored:  tt.vendored,
			})
			if tt.err != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.err)
				return
			}
			require.NoError(t, err)
			if tt.skip == "" {
				assert.Empty(t, skip)
			} else {
				assert.Contains(t, skip, tt.skip)
			}
		})
	}
}

func TestFileDigestOnce_Memoizes(t *testing.T) {
	p := filepath.Join(t.TempDir(), "doc.json")
	require.NoError(t, os.WriteFile(p, []byte("one"), 0o600))
	first, err := fileDigestOnce(p)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(p, []byte("three"), 0o600))
	second, err := fileDigestOnce(p)
	require.NoError(t, err)
	assert.Equal(t, first, second)
	assert.Equal(t, digest{sha256: hexSHA256([]byte("one")), size: 3}, second)
}

func TestSkipIfNotCached_Vendored(t *testing.T) {
	for _, spec := range Corpus {
		if spec.Vendored {
			t.Run(spec.Name, func(t *testing.T) {
				SkipIfNotCached(t, spec)
			})
		}
	}
}

func writeManifest(t *testing.T, p string, sources []source) {
	t.Helper()
	data, err := encodeManifest(sources)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(p, data, 0o600))
}

func readManifest(t *testing.T, p string) []source {
	t.Helper()
	data, err := os.ReadFile(p)
	require.NoError(t, err)
	sources, err := parseManifest(data, true)
	require.NoError(t, err)
	return sources
}

func assertFile(t *testing.T, p, want string) {
	t.Helper()
	got, err := os.ReadFile(p)
	require.NoError(t, err)
	assert.Equal(t, want, string(got))
}

func assertNoTempFiles(t *testing.T, dir string) {
	t.Helper()
	require.NoError(t, filepath.WalkDir(dir, func(p string, _ os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		assert.False(t, strings.HasPrefix(filepath.Base(p), "."), "temporary file left behind: %s", p)
		return nil
	}))
}

func TestLsRemoteHead_RefusesOptionLikeArguments(t *testing.T) {
	for _, tt := range []struct{ repo, ref string }{
		{"-x/repo", "main"},
		{"owner/repo", "--upload-pack=x"},
		{"owner", "main"},
	} {
		_, err := lsRemoteHead(context.Background(), tt.repo, tt.ref)
		assert.ErrorContains(t, err, "refusing")
	}
}

func TestWriteAtomic_Writes(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "sub", "doc.json")
	require.NoError(t, writeAtomic(p, []byte("first")))
	require.NoError(t, writeAtomic(p, []byte("second")))
	assertFile(t, p, "second")
	if runtime.GOOS != "windows" {
		info, err := os.Stat(p)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o644), info.Mode().Perm())
	}
	assertNoTempFiles(t, dir)
}

func TestWriteAtomic_Errors(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	require.NoError(t, os.WriteFile(file, []byte("x"), 0o600))
	assert.Error(t, writeAtomic(filepath.Join(file, "child", "doc.json"), []byte("y")))

	target := filepath.Join(dir, "target")
	require.NoError(t, os.Mkdir(target, 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(target, "keep"), []byte("x"), 0o600))
	assert.Error(t, writeAtomic(target, []byte("y")), "renaming over a non-empty directory fails")
	assertNoTempFiles(t, dir)
}

func TestUpdate_WriteFailure(t *testing.T) {
	tests := []struct {
		name    string
		failing string
		written []string
	}{
		{name: "a document", failing: "pinned.yaml", written: []string{"pinned-twin.yaml", "vendored/live.json"}},
		{name: "the manifest", failing: "sources.json", written: []string{"pinned-twin.yaml", "vendored/live.json", "pinned.yaml"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u := newUpstream(t)
			serveAll(u, headA)
			// As in the repository, sources.json lies outside the corpus
			// directory, so it is named by its file name alone.
			root := t.TempDir()
			dir := filepath.Join(root, "testdata", "corpus")
			manifestPath := filepath.Join(root, "internal", "corpustest", "sources.json")
			require.NoError(t, os.MkdirAll(filepath.Dir(manifestPath), 0o750))
			old := testSources(u, headA)
			writeManifest(t, manifestPath, old)
			var out bytes.Buffer
			f := u.fetcher(dir, &out)
			require.NoError(t, f.download(context.Background(), old))
			before, err := os.ReadFile(manifestPath)
			require.NoError(t, err)

			// Upstream moves on: every document has new bytes.
			u.heads["owner/repo@main"] = headB
			u.set("/live.json", liveDoc+"\n\n\n")
			u.set("/owner/repo/"+headB+"/api/pinned.yaml", pinnedDoc+"# moved on upstream, padded\n")
			u.set("/owner/repo/"+headB+"/api/twin.yaml", pinnedDoc2+"\n")
			f.write = func(p string, data []byte) error {
				if filepath.Base(p) == tt.failing {
					return errors.New("disk full")
				}
				return writeAtomic(p, data)
			}

			err = f.update(context.Background(), manifestPath)
			require.Error(t, err)
			msg := err.Error()
			assert.Contains(t, msg, "corpustest: writing "+tt.failing+": disk full")
			assert.Contains(t, msg, "written before the failure (relative to testdata/corpus): "+strings.Join(tt.written, ", "))
			assert.Contains(t, msg, "run 'make corpus-update' again, once the write can succeed, to complete the update")
			assert.NotContains(t, msg, "restore")
			after, err := os.ReadFile(manifestPath)
			require.NoError(t, err)
			assert.Equal(t, string(before), string(after), "sources.json keeps the earlier pins")

			// The recovery the error names: a second update completes, and
			// the documents then match sources.json.
			f.write = writeAtomic
			require.NoError(t, f.update(context.Background(), manifestPath))
			raw, err := os.ReadFile(manifestPath)
			require.NoError(t, err)
			next, err := parseManifest(raw, false)
			require.NoError(t, err)
			out.Reset()
			require.NoError(t, f.download(context.Background(), next))
			assert.Contains(t, out.String(), "0 fetched, 3 already present, 0 failed")
			assertNoTempFiles(t, dir)
		})
	}
}

func TestUpdate_RejectsMalformedHead(t *testing.T) {
	u := newUpstream(t)
	serveAll(u, headA)
	u.heads["owner/repo@main"] = "main"
	dir := t.TempDir()
	manifestPath := filepath.Join(dir, "sources.json")
	writeManifest(t, manifestPath, testSources(u, headA))
	var out bytes.Buffer

	err := u.fetcher(dir, &out).update(context.Background(), manifestPath)
	require.Error(t, err)
	assert.Contains(t, err.Error(), `corpustest: Pinned: resolving owner/repo@main gave "main", not a commit`)
}

func TestDownload_SizeMismatch(t *testing.T) {
	u := newUpstream(t)
	serveAll(u, headA)
	dir := t.TempDir()
	var out bytes.Buffer
	f := u.fetcher(dir, &out)
	sources := testSources(u, headA)[1:2]
	sources[0].SizeBytes++

	err := f.download(context.Background(), sources)
	require.Error(t, err)
	assert.Contains(t, err.Error(), fmt.Sprintf("served %d bytes, the manifest records %d", len(pinnedDoc), len(pinnedDoc)+1))
	assert.NoFileExists(t, filepath.Join(dir, "pinned.yaml"))

	// A vendored copy of the wrong size is refused rather than replaced.
	vendored := testSources(u, headA)[:1]
	vendored[0].SizeBytes++
	p := filepath.Join(dir, "vendored", "live.json")
	require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o750))
	require.NoError(t, os.WriteFile(p, []byte(liveDoc), 0o600))
	err = f.download(context.Background(), vendored)
	require.Error(t, err)
	assert.Contains(t, err.Error(), fmt.Sprintf("vendored copy has %d bytes, the manifest records %d", len(liveDoc), len(liveDoc)+1))
}

func TestDownload_VendoredUpstreamChanged(t *testing.T) {
	u := newUpstream(t)
	u.set("/live.json", liveDoc+" ")
	dir := t.TempDir()
	var out bytes.Buffer

	err := u.fetcher(dir, &out).download(context.Background(), testSources(u, headA)[:1])
	require.Error(t, err)
	p := filepath.Join(dir, "vendored", "live.json")
	assert.Contains(t, err.Error(), "corpustest: Live: upstream changed")
	assert.Contains(t, err.Error(), "restore the committed copy with 'git checkout -- "+p+"', or run 'make corpus-update' to re-pin")
}

func TestGet_Redirects(t *testing.T) {
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(liveDoc))
	}))
	t.Cleanup(plain.Close)
	u := newUpstream(t)
	u.set("/doc.json", liveDoc)
	u.redirects["/to-https"] = u.srv.URL + "/doc.json"
	u.redirects["/to-http"] = plain.URL + "/doc.json"
	u.redirects["/loop"] = u.srv.URL + "/loop"
	var out bytes.Buffer
	f := u.fetcher(t.TempDir(), &out)

	data, err := f.get(context.Background(), u.srv.URL+"/to-https")
	require.NoError(t, err)
	assert.Equal(t, liveDoc, string(data))

	_, err = f.get(context.Background(), u.srv.URL+"/to-http")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "refusing a redirect to "+plain.URL+"/doc.json")

	_, err = f.get(context.Background(), u.srv.URL+"/loop")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "stopped after 10 redirects")
	assert.Equal(t, 10, u.hits["/loop"], "the default limit: ten requests in a chain")
}

func TestNewFetcher_RefusesPlainRedirects(t *testing.T) {
	f, err := newFetcher(&bytes.Buffer{})
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodGet, "http://example.com/doc.json", nil)
	require.NotNil(t, f.client.CheckRedirect)
	assert.Error(t, f.client.CheckRedirect(req, nil))
	assert.Equal(t, CorpusDir(), f.dir)
	assert.Equal(t, filepath.Join(packageDir(), "sources.json"), f.manifestPath)
	assert.Equal(t, maxDocumentBytes, f.maxBytes)
}

func TestGet_SizeCap(t *testing.T) {
	u := newUpstream(t)
	u.set("/doc.json", liveDoc)
	var out bytes.Buffer
	f := u.fetcher(t.TempDir(), &out)

	f.maxBytes = len(liveDoc)
	_, err := f.get(context.Background(), u.srv.URL+"/doc.json")
	require.NoError(t, err)

	f.maxBytes = len(liveDoc) - 1
	_, err = f.get(context.Background(), u.srv.URL+"/doc.json")
	require.Error(t, err)
	assert.Contains(t, err.Error(), fmt.Sprintf("larger than %d bytes", len(liveDoc)-1))
}

func TestCheckedManifestPath(t *testing.T) {
	_, err := checkedManifestPath("github.com/erraggy/oastools/internal/corpustest")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "is not an absolute path")

	_, err = checkedManifestPath(t.TempDir())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "sources.json not found")

	p, err := checkedManifestPath(packageDir())
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(packageDir(), "sources.json"), p)
}

func TestDownload_StopsOnceWhenInterrupted(t *testing.T) {
	t.Run("before the first document", func(t *testing.T) {
		u := newUpstream(t)
		serveAll(u, headA)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		var out bytes.Buffer

		err := u.fetcher(t.TempDir(), &out).download(ctx, testSources(u, headA))
		require.Error(t, err)
		assert.Equal(t, "corpustest: stopped: context canceled", err.Error())
		assert.Equal(t, 0, u.totalHits())
		assert.Equal(t, "0 fetched, 0 already present, 0 failed, 3 not attempted\n", out.String())
	})

	t.Run("after the first document", func(t *testing.T) {
		u := newUpstream(t)
		serveAll(u, headA)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		// The documents after the first are present, and still not checked.
		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, "pinned.yaml"), []byte(pinnedDoc), 0o600))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "pinned-twin.yaml"), []byte(pinnedDoc2), 0o600))
		var out bytes.Buffer
		f := u.fetcher(dir, &out)
		f.write = func(p string, data []byte) error {
			cancel()
			return writeAtomic(p, data)
		}

		err := f.download(ctx, testSources(u, headA))
		require.Error(t, err)
		assert.Equal(t, "corpustest: stopped: context canceled", err.Error())
		assert.Equal(t, 1, u.totalHits())
		assert.Contains(t, out.String(), "1 fetched, 0 already present, 0 failed, 2 not attempted\n")
	})

	t.Run("during a request", func(t *testing.T) {
		u := newUpstream(t)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		var out bytes.Buffer
		f := u.fetcher(t.TempDir(), &out)
		f.client.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
			cancel()
			return nil, context.Canceled
		})

		err := f.download(ctx, testSources(u, headA))
		require.Error(t, err)
		assert.Equal(t, "corpustest: stopped: context canceled", err.Error())
		assert.Equal(t, "0 fetched, 0 already present, 0 failed, 3 not attempted\n", out.String())
	})
}

// otherSource is pinned to a second branch, so resolveHeads asks twice.
func otherSource(commit string) source {
	return source{
		Name: "Other", Filename: "other.yaml", Format: "yaml", OASVersion: "2.0",
		Repo: "owner/other", Ref: "main", Path: "other.yaml", Commit: commit,
		SHA256: hexSHA256([]byte(pinnedDoc)), SizeBytes: int64(len(pinnedDoc)),
		License: "MIT", ExpectedValid: true,
	}
}

func TestUpdate_StopsOnceWhenInterrupted(t *testing.T) {
	tests := []struct {
		name string
		// setup arranges the interrupt and counts the resolves or requests
		// made in calls.
		setup     func(f *fetcher, cancel context.CancelFunc, calls *int)
		wantCalls int
	}{
		{name: "before resolving", setup: func(f *fetcher, cancel context.CancelFunc, calls *int) {
			resolve := f.resolve
			f.resolve = func(ctx context.Context, repo, ref string) (string, error) {
				*calls++
				return resolve(ctx, repo, ref)
			}
			cancel()
		}},
		{name: "while resolving", wantCalls: 1, setup: func(f *fetcher, cancel context.CancelFunc, calls *int) {
			f.resolve = func(context.Context, string, string) (string, error) {
				*calls++
				cancel()
				return "", context.Canceled
			}
		}},
		{name: "while fetching", wantCalls: 1, setup: func(f *fetcher, cancel context.CancelFunc, calls *int) {
			f.client.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
				*calls++
				cancel()
				return nil, context.Canceled
			})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u := newUpstream(t)
			serveAll(u, headA)
			u.heads["owner/other@main"] = headB
			dir := t.TempDir()
			manifestPath := filepath.Join(dir, "sources.json")
			writeManifest(t, manifestPath, append(testSources(u, headA), otherSource(headB)))
			before, err := os.ReadFile(manifestPath)
			require.NoError(t, err)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var out bytes.Buffer
			f := u.fetcher(dir, &out)
			calls := 0
			tt.setup(f, cancel, &calls)

			err = f.update(ctx, manifestPath)
			require.Error(t, err)
			assert.Equal(t, "corpustest: stopped: context canceled\ncorpustest: no file was written", err.Error())
			assert.Equal(t, tt.wantCalls, calls, "nothing is asked after the interrupt")
			after, err := os.ReadFile(manifestPath)
			require.NoError(t, err)
			assert.Equal(t, string(before), string(after))
		})
	}
}

// TestInterruptKeepsEarlierFailures checks that download and update both
// return the failures before an interrupt, then one error for the interrupt.
func TestInterruptKeepsEarlierFailures(t *testing.T) {
	// failThenCancel answers the first request with a 404 and cancels on the
	// second.
	failThenCancel := func(cancel context.CancelFunc) http.RoundTripper {
		n := 0
		return roundTripFunc(func(r *http.Request) (*http.Response, error) {
			n++
			if n == 1 {
				return &http.Response{
					StatusCode: http.StatusNotFound, Status: "404 Not Found",
					Body: http.NoBody, Request: r,
				}, nil
			}
			cancel()
			return nil, context.Canceled
		})
	}

	t.Run("download", func(t *testing.T) {
		u := newUpstream(t)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		var out bytes.Buffer
		f := u.fetcher(t.TempDir(), &out)
		f.client.Transport = failThenCancel(cancel)

		err := f.download(ctx, testSources(u, headA))
		require.Error(t, err)
		assert.Equal(t, "corpustest: Live: GET "+u.srv.URL+"/live.json: 404 Not Found\ncorpustest: stopped: context canceled", err.Error())
		assert.ErrorIs(t, err, context.Canceled)
	})

	t.Run("update while fetching", func(t *testing.T) {
		u := newUpstream(t)
		dir := t.TempDir()
		manifestPath := filepath.Join(dir, "sources.json")
		writeManifest(t, manifestPath, testSources(u, headA))
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		var out bytes.Buffer
		f := u.fetcher(dir, &out)
		f.client.Transport = failThenCancel(cancel)

		err := f.update(ctx, manifestPath)
		require.Error(t, err)
		assert.Equal(t, "corpustest: Live: GET "+u.srv.URL+"/live.json: 404 Not Found\ncorpustest: stopped: context canceled\ncorpustest: no file was written", err.Error())
		assert.ErrorIs(t, err, context.Canceled)
	})

	t.Run("update while resolving", func(t *testing.T) {
		u := newUpstream(t)
		dir := t.TempDir()
		manifestPath := filepath.Join(dir, "sources.json")
		writeManifest(t, manifestPath, append(testSources(u, headA), otherSource(headA)))
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		var out bytes.Buffer
		f := u.fetcher(dir, &out)
		n := 0
		f.resolve = func(context.Context, string, string) (string, error) {
			n++
			if n == 1 {
				return "", errors.New("no such branch")
			}
			cancel()
			return "", context.Canceled
		}

		err := f.update(ctx, manifestPath)
		require.Error(t, err)
		assert.Equal(t, "corpustest: Pinned: resolving owner/repo@main: no such branch\ncorpustest: stopped: context canceled\ncorpustest: no file was written", err.Error())
		assert.ErrorIs(t, err, context.Canceled)
	})
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
