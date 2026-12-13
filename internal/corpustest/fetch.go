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

// userAgent names the downloader in each request it sends.
const userAgent = "oastools-corpus"

// maxDocumentBytes bounds one download.
const maxDocumentBytes = 256 << 20

// maxRedirects is net/http's default limit on requests in one redirect chain.
const maxRedirects = 10

// fetcher downloads corpus documents into dir.
type fetcher struct {
	client       *http.Client
	rawBase      string
	resolve      func(ctx context.Context, repo, ref string) (string, error)
	write        func(p string, data []byte) error
	maxBytes     int
	dir          string
	manifestPath string // sources.json, which Update rewrites
	out          io.Writer
}

// newFetcher returns a fetcher writing to this repository's corpus directory,
// refusing to run when that directory cannot be located.
func newFetcher(out io.Writer) (*fetcher, error) {
	manifestPath, err := checkedManifestPath(packageDir())
	if err != nil {
		return nil, err
	}
	return &fetcher{
		client:       &http.Client{Timeout: 5 * time.Minute, CheckRedirect: httpsOnlyRedirect},
		rawBase:      rawGitHubBase,
		resolve:      lsRemoteHead,
		write:        writeAtomic,
		maxBytes:     maxDocumentBytes,
		dir:          corpusDirFor(packageDir()),
		manifestPath: manifestPath,
		out:          out,
	}, nil
}

// httpsOnlyRedirect follows a redirect only to an https URL, within net/http's
// default limit.
func httpsOnlyRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= maxRedirects {
		return fmt.Errorf("stopped after %d redirects", maxRedirects)
	}
	if req.URL.Scheme != "https" {
		return fmt.Errorf("refusing a redirect to %s", req.URL)
	}
	return nil
}

// Download makes every document in the manifest present locally with the
// pinned bytes, reporting progress to out. It attempts every document and
// returns every failure, joined. When ctx is done, it attempts no further
// document and returns the failures before the interrupt and one error for
// the interrupt. A vendored document is fetched only when it is missing.
func Download(ctx context.Context, out io.Writer) error {
	if err := manifestReady(manifestErr); err != nil {
		return err
	}
	f, err := newFetcher(out)
	if err != nil {
		return err
	}
	return f.download(ctx, manifest)
}

// Update moves each pin to its branch's current head, downloads every document,
// and rewrites the documents and then sources.json, reporting each document that
// moved to out. It writes nothing unless every document was fetched and read.
// A failed write leaves the files written before it newer than sources.json;
// the error names them and says to run the update again. When ctx is done
// before every document is fetched, it asks for nothing further, writes
// nothing, and returns the failures before the interrupt, one error for
// the interrupt, and one saying that no file was written.
func Update(ctx context.Context, out io.Writer) error {
	f, err := newFetcher(out)
	if err != nil {
		return err
	}
	return f.update(ctx, f.manifestPath)
}

// download stops at the first document it reaches after ctx is done, and
// reports that once in place of the error of the document it interrupted.
// update and resolveHeads do the same.
func (f *fetcher) download(ctx context.Context, sources []source) error {
	var errs []error
	var fetched, present, failed, attempted int
	for _, s := range sources {
		if ctx.Err() != nil {
			break
		}
		attempted++
		got, err := f.ensure(ctx, s)
		switch {
		case err != nil && ctx.Err() != nil:
			attempted-- // the document it interrupted is not counted
		case err != nil:
			errs = append(errs, err)
			failed++
		case got:
			fetched++
		default:
			present++
		}
	}
	if err := stopped(ctx); err != nil {
		_, _ = fmt.Fprintf(f.out, "%d fetched, %d already present, %d failed, %d not attempted\n",
			fetched, present, failed, len(sources)-attempted)
		return errors.Join(append(errs, err)...)
	}
	_, _ = fmt.Fprintf(f.out, "%d fetched, %d already present, %d failed\n", fetched, present, failed)
	return errors.Join(errs...)
}

// stopped returns an error when ctx is done, so a loop over the documents
// reports an interrupt once rather than once for each document left.
func stopped(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("corpustest: stopped: %w", err)
	}
	return nil
}

// ensure makes one document present with the pinned bytes, reporting whether it
// had to fetch it.
func (f *fetcher) ensure(ctx context.Context, s source) (bool, error) {
	p := s.localPath(f.dir)
	local, err := fileDigest(p)
	switch {
	case err == nil && local.mismatch(s.SHA256, s.SizeBytes) == "":
		return false, nil
	case err == nil && s.Vendored:
		return false, fmt.Errorf("corpustest: %s: vendored copy %s: restore it with 'git checkout -- %s', or run 'make corpus-update' if upstream moved on purpose",
			p, local.mismatch(s.SHA256, s.SizeBytes), p)
	case err == nil:
		// A stale cached copy is replaced below.
	case !errors.Is(err, fs.ErrNotExist):
		return false, fmt.Errorf("corpustest: %s: %w", p, err)
	}

	u := s.downloadURL(f.rawBase)
	data, err := f.get(ctx, u)
	if err != nil {
		return false, fmt.Errorf("corpustest: %s: %w", s.Name, err)
	}
	if got := hexSHA256(data); got != s.SHA256 {
		switch {
		case s.pinned():
			return false, fmt.Errorf("corpustest: %s: %s served sha256 %s (%d bytes), the manifest records %s (%d bytes)",
				s.Name, u, got, len(data), s.SHA256, s.SizeBytes)
		case s.Vendored:
			return false, fmt.Errorf("corpustest: %s: upstream changed: %s now serves sha256 %s (%d bytes), the manifest records %s (%d bytes); restore the committed copy with 'git checkout -- %s', or run 'make corpus-update' to re-pin",
				s.Name, u, got, len(data), s.SHA256, s.SizeBytes, p)
		default:
			return false, fmt.Errorf("corpustest: %s: upstream changed: %s now serves sha256 %s (%d bytes), the manifest records %s (%d bytes); run 'make corpus-update' to re-pin",
				s.Name, u, got, len(data), s.SHA256, s.SizeBytes)
		}
	}
	if int64(len(data)) != s.SizeBytes {
		return false, fmt.Errorf("corpustest: %s: %s served %d bytes, the manifest records %d", s.Name, u, len(data), s.SizeBytes)
	}
	if err := f.write(p, data); err != nil {
		return false, fmt.Errorf("corpustest: %s: %w", s.Name, err)
	}
	_, _ = fmt.Fprintf(f.out, "  fetched %s (%d bytes)\n", s.Filename, len(data))
	return true, nil
}

func (f *fetcher) update(ctx context.Context, manifestPath string) error {
	raw, err := os.ReadFile(manifestPath)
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
		if ctx.Err() != nil {
			break
		}
		if s.pinned() {
			s.Commit = heads[s.repoRefKey()]
		}
		data, err := f.get(ctx, s.downloadURL(f.rawBase))
		switch {
		case err != nil && ctx.Err() != nil:
			continue // the interrupt is reported once, below
		case err != nil:
			errs = append(errs, fmt.Errorf("corpustest: %s: %w", s.Name, err))
			continue
		}
		version, err := documentVersion(data, s.Format)
		if err != nil {
			errs = append(errs, fmt.Errorf("corpustest: %s: %w", s.Name, err))
			continue
		}
		s.SHA256 = hexSHA256(data)
		s.SizeBytes = int64(len(data))
		s.OASVersion = version
		next[i] = s
		docs[s.Name] = data
	}
	if err := stopped(ctx); err != nil {
		errs = append(errs, err)
	}
	if len(errs) > 0 {
		return errors.Join(append(errs, errNothingWritten)...)
	}

	slices.SortStableFunc(next, func(a, b source) int {
		return cmp.Compare(a.SizeBytes, b.SizeBytes)
	})
	encoded, err := encodeManifest(next)
	if err != nil {
		return err
	}
	written := make([]string, 0, len(next))
	for _, s := range next {
		p := s.localPath(f.dir)
		if err := f.write(p, docs[s.Name]); err != nil {
			return f.writeFailure(p, err, written)
		}
		written = append(written, f.relative(p))
	}
	if !bytes.Equal(encoded, raw) {
		if err := f.write(manifestPath, encoded); err != nil {
			return f.writeFailure(manifestPath, err, written)
		}
	}
	reportMoves(f.out, old, next)
	return nil
}

// errNothingWritten ends an update error raised before any file was written.
var errNothingWritten = errors.New("corpustest: no file was written")

// writeFailure reports a write that failed part way through an update.
func (f *fetcher) writeFailure(p string, err error, written []string) error {
	done := "none"
	if len(written) > 0 {
		done = strings.Join(written, ", ")
	}
	return fmt.Errorf("corpustest: writing %s: %w; written before the failure (relative to testdata/corpus): %s; sources.json still records the earlier pins: run 'make corpus-update' again, once the write can succeed, to complete the update",
		f.relative(p), err, done)
}

// relative spells p from the corpus directory when it lies inside it.
func (f *fetcher) relative(p string) string {
	if rel, err := filepath.Rel(f.dir, p); err == nil && !strings.HasPrefix(rel, "..") {
		return filepath.ToSlash(rel)
	}
	return filepath.Base(p)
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
		if _, done := heads[s.repoRefKey()]; done {
			continue
		}
		if ctx.Err() != nil {
			break
		}
		head, err := f.resolve(ctx, s.Repo, s.Ref)
		switch {
		case err != nil && ctx.Err() != nil:
			continue // the interrupt is reported once, below
		case err != nil:
			errs = append(errs, fmt.Errorf("corpustest: %s: resolving %s: %w", s.Name, s.repoRef(), err))
		case !commitPattern.MatchString(head):
			errs = append(errs, fmt.Errorf("corpustest: %s: resolving %s gave %q, not a commit", s.Name, s.repoRef(), head))
		}
		heads[s.repoRefKey()] = head
	}
	if err := stopped(ctx); err != nil {
		errs = append(errs, err)
	}
	if len(errs) > 0 {
		return nil, errors.Join(append(errs, errNothingWritten)...)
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
	data, err := io.ReadAll(io.LimitReader(resp.Body, int64(f.maxBytes)+1))
	if err != nil {
		return nil, fmt.Errorf("GET %s: %w", u, err)
	}
	if len(data) > f.maxBytes {
		return nil, fmt.Errorf("GET %s: larger than %d bytes", u, f.maxBytes)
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
	if err := sc.Err(); err != nil {
		return "", fmt.Errorf("reading what git ls-remote printed for %s: %w", ref, err)
	}
	if len(found) != 1 {
		return "", fmt.Errorf("git ls-remote printed %d heads for %s, want 1", len(found), ref)
	}
	if !commitPattern.MatchString(found[0]) {
		return "", fmt.Errorf("git ls-remote printed %q for %s, not a commit", found[0], ref)
	}
	return found[0], nil
}

// documentVersion reads the document's own top-level openapi or swagger value,
// refusing one that is empty or does not match oasVersionPattern.
func documentVersion(data []byte, format string) (string, error) {
	read := yamlDocumentVersion
	if format == "json" {
		read = jsonDocumentVersion
	}
	version, err := read(data)
	if err != nil {
		return "", err
	}
	if err := checkOASVersion("openapi or swagger", version); err != nil {
		return "", err
	}
	return version, nil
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
// block-style YAML document and reads its value on the same line: a single- or
// double-quoted value followed by nothing but whitespace or a comment, or else
// a plain value, which ends at a # that follows a space or tab. It does not
// find a key followed by a space before its colon, and it does not decode an
// escape inside a quoted value. A tag, anchor, block scalar indicator, flow
// collection, ~ or null after the colon is returned as written, and
// documentVersion refuses it as not an OAS version; the corpus documents write
// the version as a plain or quoted value on the key's own line.
func yamlDocumentVersion(data []byte) (string, error) {
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64<<10), maxDocumentBytes)
	for sc.Scan() {
		line := strings.TrimPrefix(sc.Text(), "\uFEFF")
		for _, key := range []string{"openapi", "swagger"} {
			for _, spelled := range []string{key, `"` + key + `"`, `'` + key + `'`} {
				rest, ok := strings.CutPrefix(line, spelled+":")
				// A mapping key's colon is followed by a space or the line's end.
				if !ok || (rest != "" && rest[0] != ' ' && rest[0] != '\t') {
					continue
				}
				value, err := yamlInlineValue(rest)
				if err != nil {
					return "", fmt.Errorf("%s: %w", key, err)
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

// yamlInlineValue reads the value after a mapping key's colon, as
// yamlDocumentVersion describes.
func yamlInlineValue(rest string) (string, error) {
	value := strings.TrimLeft(rest, " \t")
	if value != "" && (value[0] == '"' || value[0] == '\'') {
		end := strings.IndexByte(value[1:], value[0])
		if end < 0 {
			return "", fmt.Errorf("quoted value %s is not closed", value)
		}
		tail := value[end+2:]
		after := strings.TrimLeft(tail, " \t")
		if after != "" && (after[0] != '#' || len(after) == len(tail)) {
			return "", fmt.Errorf("quoted value %s is followed by more than a comment", value)
		}
		return value[1 : end+1], nil
	}
	// A comment starts at a # that follows a space or a tab.
	for i := 1; i < len(rest); i++ {
		if rest[i] == '#' && (rest[i-1] == ' ' || rest[i-1] == '\t') {
			rest = rest[:i]
			break
		}
	}
	return strings.TrimSpace(rest), nil
}

func hexSHA256(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// writeAtomic writes data to p through a temporary file in the same directory,
// so a reader never sees a partial file. The file is readable by all (0644),
// and the temporary file is removed when a step after its creation fails.
func writeAtomic(p string, data []byte) (err error) {
	dir := filepath.Dir(p)
	if err := os.MkdirAll(dir, 0o750); err != nil { //nolint:gosec // p is sources.json or a corpus path built from a checked manifest filename
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(p)+".*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tmp.Close()           // it may be closed already; that error is ignored
			_ = os.Remove(tmp.Name()) //nolint:gosec // the temporary file created above
		}
	}()
	if _, err = tmp.Write(data); err != nil {
		return err
	}
	if err = tmp.Chmod(0o644); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), p) //nolint:gosec // p is sources.json or a corpus path built from a checked manifest filename
}
