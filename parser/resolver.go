package parser

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"github.com/erraggy/oastools/internal/fileutil"
	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/internal/yamlutil"
	"github.com/erraggy/oastools/oaserrors"
	"go.yaml.in/yaml/v4"
)

const (
	// MaxRefDepth is the maximum depth the document ResolveAllRefs resolves may
	// nest to, each inlined $ref counting as a level.
	MaxRefDepth = 100

	// MaxCachedDocuments is the maximum number of distinct external documents
	// one resolution uses; a document that fails to load is not counted. This
	// prevents memory exhaustion from documents with many external references.
	MaxCachedDocuments = 100

	// MaxFileSize is the maximum size (in bytes) allowed for external reference files
	// This prevents resource exhaustion from loading arbitrarily large files
	// Set to 10MB which should be sufficient for most OpenAPI documents
	MaxFileSize = 10 * 1024 * 1024 // 10MB

	// MaxResolvedNodes is the maximum number of values the document
	// ResolveAllRefs resolves may hold. Inlining a $ref copies its target at
	// every use, so a document of a few kilobytes can expand exponentially;
	// this bounds the work.
	MaxResolvedNodes = 5_000_000
	// maxRefErrors is how many unresolved refs ResolveAllRefs lists.
	maxRefErrors = 1000
)

// HTTPFetcher is a function type for fetching content from HTTP/HTTPS URLs
// Returns the response body, content-type header, and any error
type HTTPFetcher func(url string) ([]byte, string, error)

// cacheEntry is an external document as it was read, with its fetch time for
// TTL-based expiration.
type cacheEntry struct {
	// data is the document's bytes. A ResolveAllRefs pass decodes its own copy
	// from them, since a pass resolves the documents it uses in place.
	data []byte
	// doc is the decoded document a Resolve call outside a pass returns from. It
	// is decoded the first time such a call asks for it.
	doc       map[string]any
	fetchTime time.Time
	// mappedInto is a SourceMap that holds the locations of data, the one they
	// were last merged into, so a Resolve outside a pass merges them once into
	// each map. A body of the document with other bytes merged into that map
	// clears it (noteMerged).
	mappedInto *SourceMap
}

// passDocument is an external document a ResolveAllRefs pass uses.
type passDocument struct {
	doc  map[string]any
	data []byte
	// fetchTime is when data was read, or when the cache entry it came from was.
	fetchTime time.Time
	// name is the file path or URL the source map names the document by: the
	// least of the spellings the pass reached it by.
	name string
	// storable is set when the cache may keep the document once the pass
	// resolves its document; it is not for an HTTP document read while the TTL
	// is negative.
	storable bool
}

// RefResolver handles $ref resolution in OpenAPI documents
type RefResolver struct {
	// visited tracks visited refs to prevent circular reference loops
	visited map[string]bool
	// failedLoads remembers, for one ResolveAllRefs pass, documents that could
	// not be loaded, so many refs into one unreachable file or URL cost one
	// attempt and not one each. It is non-nil exactly while a pass runs.
	failedLoads map[string]error
	// passDocuments holds the external documents a ResolveAllRefs pass uses, by
	// the same key as documents, so every reference in a pass reads one copy of
	// each document. It is made on first use and dropped when the pass ends.
	passDocuments map[string]passDocument
	// refErrors holds, for each ref that could not be resolved during
	// ResolveAllRefs, why. A ref is written once however often it is reached.
	refErrors map[string]error
	// maxNodes bounds how many values the document ResolveAllRefs resolves may
	// hold.
	maxNodes int64
	// documents caches loaded external documents with timestamps for TTL
	// expiration, keyed by the absolute path of a file and by the normalized URL
	// of an HTTP document, so two spellings of one document share an entry.
	documents map[string]cacheEntry
	// cacheTTL is the time-to-live for cached HTTP documents.
	// Zero means cache forever (default for backward compatibility).
	// Negative values disable caching entirely.
	cacheTTL time.Duration
	// baseDir is the base directory for resolving relative file paths
	baseDir string
	// baseURL is the base URL for resolving relative HTTP references
	// When set, relative refs in HTTP-loaded documents resolve against this URL
	baseURL string
	// httpFetch is the function used to fetch HTTP/HTTPS URLs
	// If nil, HTTP references will return an error
	httpFetch HTTPFetcher
	// hasCircularRefs is set to true when circular references are detected
	// This is used to skip re-marshaling which would cause infinite loops
	hasCircularRefs bool
	// SourceMap is the accumulated source map being built during resolution
	// When non-nil, external file source maps are built and merged
	SourceMap *SourceMap
	// ExternalSourceMaps caches source maps for external documents
	ExternalSourceMaps map[string]*SourceMap
	// ShallowCopy controls whether resolved $ref content is deep-copied.
	// When true, a target is shared by every place that refers to it, which is
	// safe when the consumer creates independent struct copies (e.g.,
	// decodeDocumentFromMap); a shared value never holds a cycle, since a $ref
	// that closes one is left in place. When false (default), every resolved
	// $ref is deep-copied to prevent shared mutation.
	ShallowCopy bool
	// maxRefDepth is the maximum depth allowed for nested $ref resolution.
	// If 0, the package-level MaxRefDepth constant is used.
	maxRefDepth int
	// maxCachedDocuments is the maximum number of distinct external documents
	// one ResolveAllRefs pass uses, failures to load not counted.
	// If 0, the package-level MaxCachedDocuments constant is used.
	maxCachedDocuments int
	// maxFileSize is the maximum size (in bytes) allowed for external reference files.
	// If 0, the package-level MaxFileSize constant is used.
	maxFileSize int64
}

// NewRefResolver creates a new reference resolver for local and file-based refs.
// The maxRefDepth, maxCachedDocs, and maxFileSize parameters configure resource limits.
// A value of 0 for any parameter means the corresponding package-level constant is used as the default.
func NewRefResolver(baseDir string, maxRefDepth, maxCachedDocs int, maxFileSize int64) *RefResolver {
	r := &RefResolver{
		visited:   make(map[string]bool),
		documents: make(map[string]cacheEntry),
		baseDir:   baseDir,
	}
	r.applyLimitDefaults(maxRefDepth, maxCachedDocs, maxFileSize)
	return r
}

// NewRefResolverWithHTTP creates a reference resolver with HTTP/HTTPS support.
// The baseURL is used for resolving relative refs when the source is an HTTP URL.
// The fetcher function is called to retrieve content from HTTP/HTTPS URLs.
// The maxRefDepth, maxCachedDocs, and maxFileSize parameters configure resource limits.
// A value of 0 for any parameter means the corresponding package-level constant is used as the default.
func NewRefResolverWithHTTP(baseDir, baseURL string, fetcher HTTPFetcher, maxRefDepth, maxCachedDocs int, maxFileSize int64) *RefResolver {
	r := &RefResolver{
		visited:   make(map[string]bool),
		documents: make(map[string]cacheEntry),
		baseDir:   baseDir,
		baseURL:   baseURL,
		httpFetch: fetcher,
	}
	r.applyLimitDefaults(maxRefDepth, maxCachedDocs, maxFileSize)
	return r
}

// applyLimitDefaults sets resource limit fields, falling back to package-level
// constants when the caller passes zero (the zero value).
func (r *RefResolver) applyLimitDefaults(maxRefDepth, maxCachedDocs int, maxFileSize int64) {
	r.maxRefDepth = maxRefDepth
	if r.maxRefDepth == 0 {
		r.maxRefDepth = MaxRefDepth
	}
	r.maxCachedDocuments = maxCachedDocs
	if r.maxCachedDocuments == 0 {
		r.maxCachedDocuments = MaxCachedDocuments
	}
	r.maxFileSize = maxFileSize
	if r.maxFileSize == 0 {
		r.maxFileSize = MaxFileSize
	}
	r.maxNodes = MaxResolvedNodes
}

// SetMaxResolvedNodes sets the most values the document ResolveAllRefs resolves
// may hold; past it, ResolveAllRefs leaves the document as written and fails
// with a resource limit error. A value of 0 or less restores the default.
// A value of math.MaxInt64 is read as math.MaxInt64-1, so a count that stops at
// math.MaxInt64 rather than wrapping still passes the limit.
func (r *RefResolver) SetMaxResolvedNodes(n int64) {
	if n <= 0 {
		n = MaxResolvedNodes
	}
	r.maxNodes = min(n, math.MaxInt64-1)
}

// SetCacheTTL sets the time-to-live for cached HTTP documents.
// A positive duration enables TTL-based cache expiration.
// Zero (default) caches forever for backward compatibility.
// A negative duration disables caching entirely.
// Whatever the TTL, one ResolveAllRefs pass reads each document once, so every
// reference in the pass sees one body of it.
func (r *RefResolver) SetCacheTTL(ttl time.Duration) {
	r.cacheTTL = ttl
}

// ResolveLocal resolves local references within a document
// Local refs are in the format: #/path/to/component
func (r *RefResolver) ResolveLocal(doc map[string]any, ref string) (any, error) {
	// Check for circular references
	if r.visited[ref] {
		return nil, &oaserrors.ReferenceError{
			Ref:        ref,
			RefType:    "local",
			IsCircular: true,
		}
	}
	r.visited[ref] = true
	// Pass ref as a parameter to capture by value - ref is modified below and closures capture by reference
	defer func(rf string) { r.visited[rf] = false }(ref)

	// A local pointer is resolved by the one reader the validator shares, so the
	// two cannot disagree about a document. It also reads a percent-encoded
	// pointer. The walk below runs only to say why a pointer failed.
	if pathutil.IsLocalPointerRef(ref) {
		if target, ok := pathutil.ResolvePointer(doc, ref); ok {
			return target, nil
		}
	}

	// Remove the leading # if present
	ref = strings.TrimPrefix(ref, "#")
	if ref == "" {
		return doc, nil
	}

	// Split the reference path
	parts := strings.Split(strings.TrimPrefix(ref, "/"), "/")

	// Traverse the document
	current := any(doc)
	for i, part := range parts {
		// Unescape JSON Pointer tokens
		part = unescapeJSONPointer(part)

		switch v := current.(type) {
		case map[string]any:
			next, ok := v[part]
			if !ok {
				return nil, fmt.Errorf("reference not found: #/%s (missing key: %s)", strings.Join(parts[:i+1], "/"), part)
			}
			current = next

		case []any:
			// Handle array indexing per RFC 6901 (JSON Pointer)
			index, err := strconv.Atoi(part)
			if err != nil {
				return nil, fmt.Errorf("invalid array index '%s' in reference: #/%s (must be a non-negative integer)", part, strings.Join(parts[:i+1], "/"))
			}
			if index < 0 || index >= len(v) {
				return nil, fmt.Errorf("array index %d out of bounds (length %d) in reference: #/%s", index, len(v), strings.Join(parts[:i+1], "/"))
			}
			current = v[index]

		default:
			return nil, fmt.Errorf("cannot traverse into type %T at #/%s", v, strings.Join(parts[:i], "/"))
		}
	}

	// The shared reader refused a pointer this walk would follow, so the walk is
	// more lenient than RFC 6901 (a signed or zero-padded array index).
	return nil, fmt.Errorf("reference not found: #%s (not a valid JSON Pointer)", ref)
}

// ResolveExternal resolves external file references
// External refs are in the format: ./file.yaml#/path/to/component or file.yaml#/path/to/component
func (r *RefResolver) ResolveExternal(ref string) (any, error) {
	// Check for circular references
	if r.visited[ref] {
		return nil, &oaserrors.ReferenceError{
			Ref:        ref,
			RefType:    refTypeFile,
			IsCircular: true,
		}
	}
	r.visited[ref] = true
	defer func() { r.visited[ref] = false }()

	// Split the reference into file path and internal path
	parts := strings.SplitN(ref, "#", 2)
	filePath := parts[0]
	internalPath := ""
	if len(parts) > 1 {
		internalPath = parts[1]
	}

	// No base directory means the document has no location on disk to resolve
	// against (URL, bytes or reader input), so file refs are refused.
	if r.baseDir == "" {
		return nil, &oaserrors.ReferenceError{
			Ref:     ref,
			RefType: refTypeFile,
			Message: "file references are not resolved for input without a base directory",
		}
	}

	// Resolve the file path relative to baseDir
	if !filepath.IsAbs(filePath) {
		filePath = filepath.Clean(filepath.Join(r.baseDir, filePath))
	}

	// Ensure the resolved path is within allowed directory
	absBase, err := filepath.Abs(r.baseDir)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve base directory: %w", err)
	}
	absPath, err := filepath.Abs(filePath)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve file path: %w", err)
	}

	// Use filepath.Rel to detect path traversal attempts
	// This properly handles all cases including different volumes on Windows
	// (filepath.Rel returns an error when paths are on different drives)
	relPath, err := filepath.Rel(absBase, absPath)
	if err != nil || isOutsideBase(relPath) {
		return nil, &oaserrors.ReferenceError{
			Ref:             ref,
			RefType:         refTypeFile,
			IsPathTraversal: true,
		}
	}

	// A document is known by its absolute path, so "./a.yaml" and the absolute
	// path of the same file are one document; the source map names it as
	// written.
	key := absPath
	if doc, ok := r.usedDocument(key, filePath); ok {
		return r.within(doc, internalPath)
	}
	// A file is cached for the life of the resolver, with no TTL.
	entry, cached := r.documents[key]
	if cached && entry.doc != nil && r.failedLoads == nil {
		if r.mergeOnce(filePath, &entry) {
			r.documents[key] = entry
		}
		return r.within(entry.doc, internalPath)
	}
	var data []byte
	if cached {
		data = entry.data
	} else {
		if failed, ok := r.failedLoads[key]; ok {
			return nil, failed
		}
		if err := r.refuseNew(key); err != nil {
			return nil, err
		}
		// The size is checked as the file is read.
		data, err = readConfined(absBase, relPath, r.maxFileSize)
		if err != nil {
			if isConfinedPathEscape(err) {
				return nil, r.failLoad(key, &oaserrors.ReferenceError{
					Ref:             ref,
					RefType:         refTypeFile,
					IsPathTraversal: true,
					Cause:           err,
				})
			}
			return nil, r.failLoad(key, fmt.Errorf("failed to read external file %s: %w", key, err))
		}
	}

	var doc map[string]any
	if err := yamlutil.Unmarshal(data, &doc); err != nil {
		return nil, r.failLoad(key, fmt.Errorf("failed to parse external file %s: %w", key, err))
	}
	if !cached {
		entry = cacheEntry{data: data}
	}
	if err := r.admit(key, filePath, entry, doc, true); err != nil {
		return nil, err
	}
	r.keep(key, filePath, entry, doc)
	return r.within(doc, internalPath)
}

// within returns what internalPath, a JSON pointer without its "#", names in
// doc: doc itself when it is empty.
func (r *RefResolver) within(doc map[string]any, internalPath string) (any, error) {
	if internalPath == "" {
		return doc, nil
	}
	return r.ResolveLocal(doc, "#"+internalPath)
}

// usedDocument returns the external document key names when the running pass
// already uses it, reached this time by the spelling name.
func (r *RefResolver) usedDocument(key, name string) (map[string]any, bool) {
	d, ok := r.passDocuments[key]
	if !ok {
		return nil, false
	}
	if name < d.name {
		d.name = name
		r.passDocuments[key] = d
	}
	return d.doc, true
}

// refuseNew refuses, outside a pass and before it is read, the external
// document key names when it is new to a cache that holds as many documents as
// the limit allows. A document read again once its cache entry expires is not a
// new one, and a pass counts its own documents in admit.
func (r *RefResolver) refuseNew(key string) error {
	if r.failedLoads != nil {
		return nil
	}
	if _, known := r.documents[key]; known {
		return nil
	}
	return r.checkDocumentLimit(len(r.documents))
}

// admit takes doc, the external document key names, just decoded from the
// bytes entry holds and reached by the spelling name. During a pass the
// document joins the pass's documents once the limit allows another; its
// source map is merged, and when storable it is cached, once the pass resolves
// its document.
func (r *RefResolver) admit(key, name string, entry cacheEntry, doc map[string]any, storable bool) error {
	if r.failedLoads == nil {
		return nil
	}
	if err := r.checkDocumentLimit(len(r.passDocuments)); err != nil {
		return err
	}
	if r.passDocuments == nil {
		r.passDocuments = make(map[string]passDocument)
	}
	r.passDocuments[key] = passDocument{
		doc:       doc,
		data:      entry.data,
		fetchTime: entry.fetchTime,
		name:      name,
		storable:  storable,
	}
	return nil
}

// keep records entry, holding the bytes doc was decoded from, as what the cache
// holds for key, outside a pass: doc becomes the document a Resolve returns from
// then on, and its source map is merged unless it has been already. A pass
// keeps nothing until it has resolved its document (storePassDocuments).
func (r *RefResolver) keep(key, name string, entry cacheEntry, doc map[string]any) {
	if r.failedLoads != nil {
		return
	}
	entry.doc = doc
	r.mergeOnce(name, &entry)
	r.store(key, entry)
}

// store puts entry in the cache under key, replacing what it holds there, while
// the cache holds fewer documents than the limit. A document not stored is read
// again the next time it is used.
func (r *RefResolver) store(key string, entry cacheEntry) {
	if _, known := r.documents[key]; known || len(r.documents) < r.maxCachedDocuments {
		r.documents[key] = entry
	}
}

// mergeOnce merges the source map of the document entry holds, which name
// names, into r.SourceMap unless it has been merged into that map already, and
// reports whether it merged it.
func (r *RefResolver) mergeOnce(name string, entry *cacheEntry) bool {
	if r.SourceMap == nil || entry.mappedInto == r.SourceMap {
		return false
	}
	r.buildExternalSourceMap(name, entry.data)
	entry.mappedInto = r.SourceMap
	return true
}

// isOutsideBase reports whether rel, as returned by filepath.Rel, points
// outside the base directory. ".." is the parent directory; a name such as
// "..dots.yaml" is a file inside the base.
func isOutsideBase(rel string) bool {
	return rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// isConfinedPathEscape reports whether err was returned by os.Root because the
// requested name resolves outside the root, for example through a symlink.
// The os package exports no error for that, so its text is all there is to
// match, and it is matched on the error inside the *fs.PathError alone: the
// whole message holds the file's name, which a document chooses.
func isConfinedPathEscape(err error) bool {
	var pathErr *fs.PathError
	return errors.As(err, &pathErr) && pathErr.Err != nil && pathErr.Err.Error() == "path escapes from parent"
}

// ResolveHTTP resolves HTTP/HTTPS URL references
// HTTP refs are in the format: https://example.com/api.yaml#/components/schemas/Pet
func (r *RefResolver) ResolveHTTP(ref string) (any, error) {
	// Check for circular references
	if r.visited[ref] {
		return nil, &oaserrors.ReferenceError{
			Ref:        ref,
			RefType:    refTypeHTTP,
			IsCircular: true,
		}
	}
	r.visited[ref] = true
	defer func() { r.visited[ref] = false }()

	// Split the reference into URL and fragment (internal path)
	parts := strings.SplitN(ref, "#", 2)
	urlStr := parts[0]
	internalPath := ""
	if len(parts) > 1 {
		internalPath = parts[1]
	}

	// A document is known, and fetched, by its URL with the dot segments
	// removed; the source map names it as written.
	key := documentURL(urlStr)
	if doc, ok := r.usedDocument(key, urlStr); ok {
		return r.within(doc, internalPath)
	}
	// A negative TTL caches nothing, and a positive one keeps an entry until it
	// expires.
	entry, cached := r.documents[key]
	cached = cached && r.cacheTTL >= 0 && (r.cacheTTL == 0 || time.Since(entry.fetchTime) < r.cacheTTL)
	if cached && entry.doc != nil && r.failedLoads == nil {
		if r.mergeOnce(urlStr, &entry) {
			r.documents[key] = entry
		}
		return r.within(entry.doc, internalPath)
	}
	var data []byte
	if cached {
		data = entry.data
	} else {
		if failed, ok := r.failedLoads[key]; ok {
			return nil, failed
		}
		if err := r.refuseNew(key); err != nil {
			return nil, err
		}
		var err error
		data, _, err = r.httpFetch(key)
		if err != nil {
			return nil, r.failLoad(key, fmt.Errorf("failed to fetch HTTP reference %s: %w", key, err))
		}
		if int64(len(data)) > r.maxFileSize {
			return nil, r.failLoad(key, fmt.Errorf("HTTP response from %s exceeds maximum size limit (%d bytes): response is %d bytes",
				key, r.maxFileSize, len(data)))
		}
	}

	// The YAML decoder reads JSON as well.
	var doc map[string]any
	if err := yamlutil.Unmarshal(data, &doc); err != nil {
		return nil, r.failLoad(key, fmt.Errorf("failed to parse HTTP reference %s: %w", key, err))
	}
	anchorRefs(doc, key)
	if !cached {
		entry = cacheEntry{data: data, fetchTime: time.Now()}
	}
	if err := r.admit(key, urlStr, entry, doc, r.cacheTTL >= 0); err != nil {
		return nil, err
	}
	if r.cacheTTL >= 0 {
		r.keep(key, urlStr, entry, doc)
	} else if r.failedLoads == nil {
		// Nothing is cached, so each read merges the source map it read.
		r.buildExternalSourceMap(urlStr, data)
		r.noteMerged(key, data)
	}
	return r.within(doc, internalPath)
}

// Resolve resolves a $ref reference (local, file, or HTTP).
//
// Outside a ResolveAllRefs pass, an external document is decoded once and the
// same map is returned on every later call. That map is the caller's own value:
// placed into a document handed to ResolveAllRefs, it is resolved in place like
// the rest of that document.
func (r *RefResolver) Resolve(doc map[string]any, ref string) (any, error) {
	// Check if it's a local reference (starts with #)
	if strings.HasPrefix(ref, "#") {
		return r.ResolveLocal(doc, ref)
	}

	// Check if it's an HTTP(S) URL
	if strings.HasPrefix(ref, "http://") || strings.HasPrefix(ref, "https://") {
		if r.httpFetch == nil {
			return nil, fmt.Errorf("HTTP references require HTTP fetcher to be configured: %s", ref)
		}
		return r.ResolveHTTP(ref)
	}

	if written, ok := strings.CutPrefix(ref, refusedRefPrefix); ok {
		return nil, fmt.Errorf("a document fetched over HTTP cannot refer to %s", written)
	}

	// Check if we have a base URL and this is a relative reference
	// (not starting with # and not an absolute URL)
	if r.baseURL != "" {
		// Resolve relative path against base URL
		resolved, err := r.resolveRelativeURL(ref)
		if err != nil {
			return nil, fmt.Errorf("failed to resolve relative URL %s: %w", ref, err)
		}
		return r.ResolveHTTP(resolved)
	}

	// Otherwise, treat it as an external file reference
	return r.ResolveExternal(ref)
}

// refusedRefPrefix marks a ref, written in a document fetched over HTTP, that
// names no URL it may reach. The mark travels with the ref wherever resolution
// copies it, so it is never read as a file path.
const refusedRefPrefix = "refused-remote-ref:"

// anchorRefs rewrites each $ref in a document fetched from docURL that is
// relative to that document, so that it names its target wherever resolution
// copies it. A document reached over HTTP has no location on disk, so a ref that
// names no HTTP URL it may reach is marked as refused. A ref within the document
// ("#...") is left as written.
func anchorRefs(node any, docURL string) {
	switch v := node.(type) {
	case map[string]any:
		if ref, ok := v[jsonKeyRef].(string); ok && !strings.HasPrefix(ref, "#") {
			v[jsonKeyRef] = anchorRef(docURL, ref)
		}
		for _, child := range v {
			anchorRefs(child, docURL)
		}
	case []any:
		for _, child := range v {
			anchorRefs(child, docURL)
		}
	}
}

// anchorRef returns the absolute HTTP URL that ref, written in the document at
// docURL, names, keeping the fragment as written. A ref that names none comes
// back marked with refusedRefPrefix.
func anchorRef(docURL, ref string) string {
	target, fragment, hasFragment := strings.Cut(ref, "#")
	u, err := url.Parse(target)
	switch {
	case err != nil:
		return refusedRefPrefix + ref
	case u.Scheme == "":
		if target, err = resolveSameOrigin(docURL, target); err != nil {
			return refusedRefPrefix + ref
		}
	case (u.Scheme == "http" || u.Scheme == "https") && u.Host != "":
		target = u.String()
	default:
		return refusedRefPrefix + ref
	}
	if hasFragment {
		target += "#" + fragment
	}
	return target
}

// documentURL returns rawURL, an absolute URL, resolved by RFC 3986 with its
// dot segments removed, so "https://h.example/x/../a.yaml" and
// "https://h.example/a.yaml" name one document. A URL that does not parse comes
// back as written, for the fetch to refuse.
func documentURL(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	return new(url.URL).ResolveReference(u).String()
}

// resolveRelativeURL resolves a relative reference against the baseURL.
func (r *RefResolver) resolveRelativeURL(ref string) (string, error) {
	return resolveSameOrigin(r.baseURL, ref)
}

// resolveSameOrigin resolves a relative reference against baseURL
// using the standard RFC 3986 resolution algorithm via url.URL.ResolveReference.
func resolveSameOrigin(baseURL, ref string) (string, error) {
	base, err := url.Parse(baseURL)
	if err != nil {
		return "", fmt.Errorf("invalid base URL: %w", err)
	}

	refURL, err := url.Parse(ref)
	if err != nil {
		return "", fmt.Errorf("invalid $ref URL: %w", err)
	}

	resolved := base.ResolveReference(refURL)

	// Same-origin enforcement: reject if the resolved URL changes host
	if resolved.Host != base.Host {
		return "", fmt.Errorf("cross-origin $ref blocked: resolved to %s (base: %s)",
			resolved.Host, base.Host)
	}

	return resolved.String(), nil
}

// unescapeJSONPointer unescapes JSON Pointer tokens
// Per RFC 6901, ~1 represents / and ~0 represents ~
func unescapeJSONPointer(token string) string {
	token = strings.ReplaceAll(token, "~1", "/")
	token = strings.ReplaceAll(token, "~0", "~")
	return token
}

// ResolveAllRefs replaces each $ref in doc with what it refers to, in place.
//
// What doc resolves to depends on the document alone, never on the order a map
// is ranged in. A $ref is replaced by its target as written, itself resolved by
// the same rule, and any keys beside the $ref are dropped. A $ref to a target
// that is itself a $ref follows the chain. A $ref met while its target is
// already being expanded around it closes a cycle and is left exactly as
// written, as is "#" (the whole document); HasCircularRefs then reports true.
// Expanding a component where the document declares it is not expanding it, so
// a schema that refers to itself is inlined once there.
//
// When the resolved document would hold more values than the node limit, nest
// deeper than the depth limit, or use more external documents than the document
// limit allows, doc is left exactly as written, and the source maps of the
// external documents are not merged. The values are counted before anything is
// copied, a $ref left in place counting as one value with every value written
// beside it, since those are copied at each use, and followed only as deep as
// the depth limit, a value past it counting as one; a document past both limits
// reports the node limit when that count passes it. The document limit counts
// the distinct documents the references name that load, whether read afresh or
// taken from the cache.
//
// A pass reads each external document once and resolves its own copy of it, so
// every reference into one document sees one body of it. The cache is left as
// it was while the pass runs. Once the pass has resolved its document, the
// cache keeps each document the pass read as it was read, in the order of the
// documents' absolute paths and normalized URLs, as many as the document limit
// allows; one it cannot keep is read again when next used. A pass that leaves
// its document as written caches nothing.
//
// The error joins one error for each distinct ref that could not be resolved, in
// ref order and at most 1000 of them, with a count of any others, and then the
// limit that stopped resolution, if one did. The document limit is reported
// alone, since which refs were read before it is a matter of order.
func (r *RefResolver) ResolveAllRefs(doc map[string]any) error {
	r.hasCircularRefs = false
	r.refErrors = nil
	r.failedLoads = make(map[string]error)
	defer func() {
		r.failedLoads = nil
		r.passDocuments = nil
	}()

	p := &resolvePass{
		r:       r,
		root:    doc,
		targets: make(map[string]map[string]any),
		info:    make(map[unsafe.Pointer]int),
	}
	if err := p.search(doc); err != nil {
		return err
	}

	// Count first, building nothing. The node limit is reported when the count
	// passes it, and the depth limit otherwise: the count stops at the node
	// limit, and at the depth limit counts each value past it as one, so which
	// limit a document passes does not depend on where the walk was.
	_, err := p.resolveRoot(doc)
	switch {
	case err != nil:
		return errors.Join(append(r.listRefErrors(), err)...)
	case p.tooDeep:
		return errors.Join(append(r.listRefErrors(), &oaserrors.ResourceLimitError{
			ResourceType: "ref_depth",
			Limit:        int64(r.maxRefDepth),
			Actual:       int64(r.maxRefDepth) + 1,
			Message:      "structure too deeply nested",
		})...)
	}

	p.building = true
	p.circular = false
	p.replacements = make([]replacement, 0, p.rootRefs)
	rootVal, err := p.resolveRoot(doc)
	if err != nil {
		return errors.Join(append(r.listRefErrors(), err)...)
	}
	p.apply(!r.ShallowCopy)
	if m, ok := rootVal.(map[string]any); ok && !sameNode(m, doc) {
		if !r.ShallowCopy {
			m, _ = deepCopyJSONValue(m).(map[string]any)
		}
		clear(doc)
		maps.Copy(doc, m)
	}
	r.hasCircularRefs = p.circular
	r.storePassDocuments()
	r.mergePassSourceMaps()
	return errors.Join(r.listRefErrors()...)
}

// storePassDocuments caches the documents a pass read, in key order, as far as
// the document limit allows. It is called only once the pass has resolved its
// document, so which documents a full cache keeps never depends on the order
// the pass read them in. A document the cache already holds with the same
// bytes keeps its entry, with the later fetch time.
func (r *RefResolver) storePassDocuments() {
	for _, key := range maputil.SortedKeys(r.passDocuments) {
		d := r.passDocuments[key]
		if !d.storable {
			continue
		}
		if entry, ok := r.documents[key]; ok && bytes.Equal(entry.data, d.data) {
			if d.fetchTime.After(entry.fetchTime) {
				entry.fetchTime = d.fetchTime
				r.documents[key] = entry
			}
			continue
		}
		r.store(key, cacheEntry{data: d.data, fetchTime: d.fetchTime})
	}
}

// mergePassSourceMaps merges the source maps of the external documents a pass
// used, in the order of their names, so a location two of them share comes out
// the same on every run. It is called only once the pass has resolved its
// document: one left as written holds nothing from them.
func (r *RefResolver) mergePassSourceMaps() {
	if r.SourceMap == nil || len(r.passDocuments) == 0 {
		return
	}
	keys := make([]string, 0, len(r.passDocuments))
	for key := range r.passDocuments {
		keys = append(keys, key)
	}
	slices.SortFunc(keys, func(a, b string) int {
		return strings.Compare(r.passDocuments[a].name, r.passDocuments[b].name)
	})
	for _, key := range keys {
		d := r.passDocuments[key]
		r.SourceMap.Merge(r.externalSourceMap(d.name, d.data))
		r.noteMerged(key, d.data)
	}
}

// noteMerged records that r.SourceMap now holds the locations of data, a body
// of the document key names. The cache entry for key is marked as merged into
// r.SourceMap only when it holds those bytes; an entry holding other bytes
// loses a mark naming r.SourceMap, so a Resolve returning it merges its own
// locations again.
func (r *RefResolver) noteMerged(key string, data []byte) {
	entry, ok := r.documents[key]
	if !ok || r.SourceMap == nil {
		return
	}
	switch {
	case bytes.Equal(entry.data, data):
		entry.mappedInto = r.SourceMap
	case entry.mappedInto == r.SourceMap:
		entry.mappedInto = nil
	default:
		return
	}
	r.documents[key] = entry
}

// listRefErrors returns the recorded errors as ResolveAllRefs describes them.
func (r *RefResolver) listRefErrors() []error {
	if len(r.refErrors) == 0 {
		return nil
	}
	refs := maputil.SortedKeys(r.refErrors)
	listed := min(len(refs), maxRefErrors)
	list := make([]error, 0, listed+1)
	for _, ref := range refs[:listed] {
		list = append(list, r.refErrors[ref])
	}
	if more := len(refs) - listed; more > 0 {
		list = append(list, fmt.Errorf("%d more unresolved references are not listed", more))
	}
	return list
}

// checkDocumentLimit refuses an external document once loaded documents, as
// many as the limit allows, are in use. A document that fails to load is not
// counted, so whether the limit is met depends only on how many distinct
// documents the references name load, never on the order they are read in.
func (r *RefResolver) checkDocumentLimit(loaded int) error {
	if loaded >= r.maxCachedDocuments {
		return &oaserrors.ResourceLimitError{
			ResourceType: "cached_documents",
			Limit:        int64(r.maxCachedDocuments),
			Actual:       int64(loaded) + 1,
			Message:      "too many external references",
		}
	}
	return nil
}

// failLoad records err as the outcome of loading key for the rest of the pass.
// err names the document by key, never by the spelling of the reference that
// reached it first, so every reference to the document reads one error.
func (r *RefResolver) failLoad(key string, err error) error {
	if r.failedLoads != nil {
		r.failedLoads[key] = err
	}
	return err
}

// recordRefError notes why ref could not be resolved, the first time it fails.
// describe is called only for an error that is kept.
func (r *RefResolver) recordRefError(ref string, describe func() error) {
	if _, seen := r.refErrors[ref]; !seen {
		if r.refErrors == nil {
			r.refErrors = make(map[string]error)
		}
		r.refErrors[ref] = describe()
	}
}

// HasCircularRefs returns whether the last call to ResolveAllRefs left a $ref in
// place because it closes a cycle (or is "#"), while resolving all other
// references normally. The resolved data does NOT contain Go pointer cycles and
// can be safely serialized. It is false when a limit left the document as
// written.
func (r *RefResolver) HasCircularRefs() bool {
	return r.hasCircularRefs
}

// convertRefToJSONPath converts a $ref string to a JSON path.
// Only handles local references (starting with "#/").
// Example: "#/components/schemas/Pet" -> "$.components.schemas.Pet"
// Returns empty string for external refs or invalid formats.
func convertRefToJSONPath(ref string) string {
	if !strings.HasPrefix(ref, "#/") {
		return "" // Only handle local refs
	}

	// "#/" is the member named "" (RFC 6901), so it has one empty token.
	trimmed := strings.TrimPrefix(ref, "#/")

	parts := strings.Split(trimmed, "/")
	jsonPath := "$"
	for _, part := range parts {
		// URL-decode the part (handles %2F -> / etc)
		decoded, err := url.PathUnescape(part)
		if err != nil {
			decoded = part // Use original if decoding fails
		}
		// Unescape JSON Pointer tokens (~0 -> ~, ~1 -> /)
		decoded = unescapeJSONPointer(decoded)
		jsonPath = SourceMapChildPath(jsonPath, decoded)
	}
	return jsonPath
}

// buildExternalSourceMap builds the source map of an external document and
// merges it into r.SourceMap, when there is one.
func (r *RefResolver) buildExternalSourceMap(path string, data []byte) {
	if r.SourceMap == nil {
		return
	}
	r.SourceMap.Merge(r.externalSourceMap(path, data))
}

// externalSourceMap builds the source map of the external document path names,
// from data, and keeps it in ExternalSourceMaps. It returns nil for data that
// does not read as YAML nodes, since a source map is optional and its absence
// must not fail resolution.
func (r *RefResolver) externalSourceMap(path string, data []byte) *SourceMap {
	var node yaml.Node
	if err := yamlutil.ReadNode(data, &node); err != nil {
		return nil
	}
	extMap := buildSourceMap(&node, path)
	if r.ExternalSourceMaps == nil {
		r.ExternalSourceMaps = make(map[string]*SourceMap)
	}
	r.ExternalSourceMaps[path] = extMap
	return extMap
}

// updateAllRefTargets updates Target locations for all refs in the source map.
// This is called after reference resolution is complete to populate
// target locations for all tracked $ref occurrences.
func (r *RefResolver) updateAllRefTargets() {
	if r.SourceMap == nil || r.SourceMap.refs == nil {
		return
	}

	for refPath, refLoc := range r.SourceMap.refs {
		// Skip if target is already set or no target ref
		if refLoc.Target.IsKnown() || refLoc.TargetRef == "" {
			continue
		}

		// Convert the $ref to a JSON path
		targetPath := convertRefToJSONPath(refLoc.TargetRef)
		if targetPath == "" {
			continue // External ref or invalid format
		}

		// Look up the target location
		targetLoc := r.SourceMap.Get(targetPath)
		if targetLoc.IsKnown() {
			refLoc.Target = targetLoc
			r.SourceMap.refs[refPath] = refLoc
		}
	}
}

// readConfined reads rel from within dir, refusing any path whose resolution
// (including through symlinks) leaves dir, anything but a regular file, and any
// file over maxSize.
func readConfined(dir, rel string, maxSize int64) ([]byte, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()

	return fileutil.ReadRegularIn(root, rel, maxSize)
}
