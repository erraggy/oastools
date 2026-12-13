package corpustest

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// userAgent identifies the downloader; api.weather.gov refuses a request with none.
const userAgent = "oastools-corpus"

// maxDocumentBytes bounds one download.
const maxDocumentBytes = 256 << 20

// fetcher downloads corpus documents into dir.
type fetcher struct {
	client  *http.Client
	rawBase string
	resolve func(ctx context.Context, repo, ref string) (string, error)
	dir     string
	out     io.Writer
}

func newFetcher(out io.Writer) *fetcher {
	return &fetcher{
		client:  &http.Client{Timeout: 5 * time.Minute},
		rawBase: rawGitHubBase,
		resolve: lsRemoteHead,
		dir:     CorpusDir(),
		out:     out,
	}
}

// Download makes every document in the manifest present locally with the
// pinned bytes, reporting progress to out. It attempts every document and
// returns every failure, joined.
func Download(ctx context.Context, out io.Writer) error {
	return newFetcher(out).download(ctx, manifest)
}

// Update moves each pin to its branch's current head, downloads every document,
// and rewrites sources.json and the vendored documents, reporting each document
// that moved to out. Nothing is written unless every document was fetched.
func Update(ctx context.Context, out io.Writer) error {
	return newFetcher(out).update(ctx, filepath.Join(packageDir(), "sources.json"))
}

func (f *fetcher) download(ctx context.Context, sources []source) error {
	var errs []error
	fetched := 0
	for _, s := range sources {
		got, err := f.ensure(ctx, s)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if got {
			fetched++
		}
	}
	_, _ = fmt.Fprintf(f.out, "%d fetched, %d already present, %d failed\n",
		fetched, len(sources)-fetched-len(errs), len(errs))
	return errors.Join(errs...)
}

// ensure makes one document present with the pinned bytes, reporting whether it
// had to fetch it.
func (f *fetcher) ensure(ctx context.Context, s source) (bool, error) {
	p := s.localPath(f.dir)
	sum, err := fileSHA256(p)
	switch {
	case err == nil && sum == s.SHA256:
		return false, nil
	case err == nil && s.Vendored:
		return false, fmt.Errorf("%s: vendored copy has sha256 %s, the manifest records %s", p, sum, s.SHA256)
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return false, fmt.Errorf("%s: %w", p, err)
	}

	u := s.downloadURL(f.rawBase)
	data, err := f.get(ctx, u)
	if err != nil {
		return false, fmt.Errorf("%s: %w", s.Name, err)
	}
	if got := hexSHA256(data); got != s.SHA256 {
		if !s.pinned() {
			return false, fmt.Errorf("%s: upstream changed: %s now serves sha256 %s (%d bytes), the manifest records %s (%d bytes); run 'make corpus-update' to re-pin",
				s.Name, u, got, len(data), s.SHA256, s.SizeBytes)
		}
		return false, fmt.Errorf("%s: %s served sha256 %s (%d bytes), the manifest records %s (%d bytes)",
			s.Name, u, got, len(data), s.SHA256, s.SizeBytes)
	}
	if err := writeAtomic(p, data); err != nil {
		return false, fmt.Errorf("%s: %w", s.Name, err)
	}
	_, _ = fmt.Fprintf(f.out, "  fetched %s (%d bytes)\n", s.Filename, len(data))
	return true, nil
}

func (f *fetcher) update(ctx context.Context, manifestPath string) error {
	raw, err := os.ReadFile(manifestPath) //nolint:gosec // the manifest beside this package
	if err != nil {
		return fmt.Errorf("corpustest: %w", err)
	}
	old, err := parseManifest(raw, false)
	if err != nil {
		return err
	}

	heads, err := f.resolveHeads(ctx, old)
	if err != nil {
		return err
	}

	next := make([]source, len(old))
	docs := make(map[string][]byte, len(old))
	var errs []error
	for i, s := range old {
		if s.pinned() {
			s.Commit = heads[s.repoRef()]
		}
		data, err := f.get(ctx, s.downloadURL(f.rawBase))
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", s.Name, err))
			continue
		}
		version, err := documentVersion(data, s.Format)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", s.Name, err))
			continue
		}
		s.SHA256 = hexSHA256(data)
		s.SizeBytes = int64(len(data))
		s.OASVersion = version
		next[i] = s
		docs[s.Name] = data
	}
	if len(errs) > 0 {
		return errors.Join(append(errs, errors.New("manifest left unchanged"))...)
	}

	slices.SortStableFunc(next, func(a, b source) int {
		return cmp.Compare(a.SizeBytes, b.SizeBytes)
	})
	if err := checkManifest(next, true); err != nil {
		return errors.Join(err, errors.New("manifest left unchanged"))
	}
	encoded, err := encodeManifest(next)
	if err != nil {
		return err
	}
	for _, s := range next {
		if err := writeAtomic(s.localPath(f.dir), docs[s.Name]); err != nil {
			return fmt.Errorf("%s: %w; manifest left unchanged", s.Name, err)
		}
	}
	if !bytes.Equal(encoded, raw) {
		if err := writeAtomic(manifestPath, encoded); err != nil {
			return err
		}
	}
	reportMoves(f.out, old, next)
	return nil
}

// resolveHeads resolves each repository and branch once, so entries sharing
// both share one commit.
func (f *fetcher) resolveHeads(ctx context.Context, sources []source) (map[string]string, error) {
	heads := make(map[string]string)
	var errs []error
	for _, s := range sources {
		if !s.pinned() {
			continue
		}
		if _, done := heads[s.repoRef()]; done {
			continue
		}
		head, err := f.resolve(ctx, s.Repo, s.Ref)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: resolving %s: %w", s.Name, s.repoRef(), err))
			head = ""
		}
		heads[s.repoRef()] = head
	}
	if len(errs) > 0 {
		return nil, errors.Join(append(errs, errors.New("manifest left unchanged"))...)
	}
	return heads, nil
}

// reportMoves prints one line per document whose pin, bytes or size changed.
func reportMoves(out io.Writer, old, next []source) {
	before := make(map[string]source, len(old))
	for _, s := range old {
		before[s.Name] = s
	}
	moved := 0
	for _, s := range next {
		o := before[s.Name]
		if o.Commit == s.Commit && o.SHA256 == s.SHA256 && o.SizeBytes == s.SizeBytes {
			continue
		}
		moved++
		if s.pinned() {
			_, _ = fmt.Fprintf(out, "  %s: commit %s -> %s, size %d -> %d\n",
				s.Name, short(o.Commit), short(s.Commit), o.SizeBytes, s.SizeBytes)
		} else {
			_, _ = fmt.Fprintf(out, "  %s: sha256 %s -> %s, size %d -> %d\n",
				s.Name, short(o.SHA256), short(s.SHA256), o.SizeBytes, s.SizeBytes)
		}
	}
	_, _ = fmt.Fprintf(out, "%d of %d documents moved\n", moved, len(next))
}

func short(s string) string {
	if s == "" {
		return "(none)"
	}
	return s[:min(len(s), 12)]
}

// get fetches u, refusing anything but a 200 response.
func (f *fetcher) get(ctx context.Context, u string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := f.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", u, resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxDocumentBytes+1))
	if err != nil {
		return nil, fmt.Errorf("GET %s: %w", u, err)
	}
	if len(data) > maxDocumentBytes {
		return nil, fmt.Errorf("GET %s: larger than %d bytes", u, maxDocumentBytes)
	}
	return data, nil
}

// lsRemoteHead returns the commit at the head of ref in the GitHub repository.
func lsRemoteHead(ctx context.Context, repo, ref string) (string, error) {
	if !repoPattern.MatchString(repo) || !refPattern.MatchString(ref) {
		return "", fmt.Errorf("refusing repository %q and ref %q", repo, ref)
	}
	cmd := exec.CommandContext(ctx, "git", "ls-remote", "https://github.com/"+repo, "refs/heads/"+ref) //nolint:gosec // repo and ref match repoPattern and refPattern
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git ls-remote: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return parseLsRemote(out, "refs/heads/"+ref)
}

// parseLsRemote picks the commit git ls-remote printed for exactly ref.
func parseLsRemote(out []byte, ref string) (string, error) {
	var found []string
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		commit, name, ok := strings.Cut(sc.Text(), "\t")
		if ok && name == ref {
			found = append(found, commit)
		}
	}
	if len(found) != 1 {
		return "", fmt.Errorf("git ls-remote printed %d heads for %s, want 1", len(found), ref)
	}
	if !commitPattern.MatchString(found[0]) {
		return "", fmt.Errorf("git ls-remote printed %q for %s, not a commit", found[0], ref)
	}
	return found[0], nil
}

// documentVersion reads the document's own top-level openapi or swagger value.
func documentVersion(data []byte, format string) (string, error) {
	if format == "json" {
		return jsonDocumentVersion(data)
	}
	return yamlDocumentVersion(data)
}

func jsonDocumentVersion(data []byte) (string, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return "", errors.New("document is not a JSON object")
	}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return "", fmt.Errorf("reading document: %w", err)
		}
		key, _ := tok.(string)
		if key == "openapi" || key == "swagger" {
			var version string
			if err := dec.Decode(&version); err != nil {
				return "", fmt.Errorf("%s is not a string: %w", key, err)
			}
			return version, nil
		}
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			return "", fmt.Errorf("reading document: %w", err)
		}
	}
	return "", errors.New("document has no openapi or swagger key")
}

// yamlDocumentVersion finds the openapi or swagger key at column zero of a
// block-style YAML document.
func yamlDocumentVersion(data []byte) (string, error) {
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64<<10), maxDocumentBytes)
	for sc.Scan() {
		line := strings.TrimPrefix(sc.Text(), "\uFEFF")
		for _, key := range []string{"openapi", "swagger"} {
			for _, spelled := range []string{key, `"` + key + `"`, `'` + key + `'`} {
				rest, ok := strings.CutPrefix(line, spelled+":")
				if !ok {
					continue
				}
				if i := strings.Index(rest, " #"); i >= 0 {
					rest = rest[:i]
				}
				value := strings.TrimSpace(rest)
				if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0] {
					value = value[1 : len(value)-1]
				}
				if value == "" {
					return "", fmt.Errorf("%s has no inline value", key)
				}
				return value, nil
			}
		}
	}
	if err := sc.Err(); err != nil {
		return "", fmt.Errorf("reading document: %w", err)
	}
	return "", errors.New("document has no top-level openapi or swagger key")
}

func hexSHA256(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// writeAtomic writes data to p through a temporary file in the same directory,
// so a reader never sees a partial file.
func writeAtomic(p string, data []byte) error {
	dir := filepath.Dir(p)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(p)+".*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Chmod(name, 0o644); err != nil { //nolint:gosec // a document committed or cached for tests
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, p); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}
