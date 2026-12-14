package parser

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/erraggy/oastools/internal/fileutil"
	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/internal/yamlutil"
	"github.com/erraggy/oastools/oaserrors"
	"go.yaml.in/yaml/v4"
)

const (
	// MaxRefDepth is the maximum depth allowed for nested $ref resolution
	// This prevents stack overflow from deeply nested (but non-circular) references
	MaxRefDepth = 100

	// MaxCachedDocuments is the maximum number of external documents to cache
	// This prevents memory exhaustion from documents with many external references
	MaxCachedDocuments = 100

	// MaxFileSize is the maximum size (in bytes) allowed for external reference files
	// This prevents resource exhaustion from loading arbitrarily large files
	// Set to 10MB which should be sufficient for most OpenAPI documents
	MaxFileSize = 10 * 1024 * 1024 // 10MB

	// MaxResolvedNodes is the maximum number of values ResolveAllRefs may walk.
	// Inlining a $ref copies its target at every use, so a document of a few
	// kilobytes can expand exponentially; this bounds the work.
	MaxResolvedNodes = 5_000_000
	// maxRefErrors is how many unresolved refs ResolveAllRefs lists.
	maxRefErrors = 1000
)

// HTTPFetcher is a function type for fetching content from HTTP/HTTPS URLs
// Returns the response body, content-type header, and any error
type HTTPFetcher func(url string) ([]byte, string, error)

// cacheEntry stores a cached document with its fetch timestamp for TTL-based expiration.
type cacheEntry struct {
	doc       map[string]any
	fetchTime time.Time
}

// RefResolver handles $ref resolution in OpenAPI documents
type RefResolver struct {
	// visited tracks visited refs to prevent circular reference loops
	visited map[string]bool
	// resolving tracks refs currently being resolved in the recursion stack
	resolving map[string]bool
	// failedLoads remembers, for one ResolveAllRefs pass, documents that could
	// not be loaded, so many refs into one unreachable file or URL cost one
	// attempt and not one each.
	failedLoads map[string]error
	// refErrors holds, for each ref that could not be resolved during
	// ResolveAllRefs, why. A ref is written once however often it is reached.
	refErrors map[string]error
	// nodesVisited counts values walked by ResolveAllRefs, and maxNodes bounds it.
	nodesVisited int64
	maxNodes     int64
	// documents caches loaded external documents with timestamps for TTL expiration
	documents map[string]*cacheEntry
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
	// When true, resolved content shares references with the original map,
	// which is safe when the consumer creates independent struct copies
	// (e.g., decodeDocumentFromMap). When false (default), every resolved
	// $ref is deep-copied to prevent shared mutation.
	ShallowCopy bool
	// maxRefDepth is the maximum depth allowed for nested $ref resolution.
	// If 0, the package-level MaxRefDepth constant is used.
	maxRefDepth int
	// maxCachedDocuments is the maximum number of external documents to cache.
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
		resolving: make(map[string]bool),
		documents: make(map[string]*cacheEntry),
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
		resolving: make(map[string]bool),
		documents: make(map[string]*cacheEntry),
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

// SetMaxResolvedNodes sets the most values ResolveAllRefs may walk before it
// fails with a resource limit error. A value of 0 or less restores the default.
func (r *RefResolver) SetMaxResolvedNodes(n int64) {
	if n <= 0 {
		n = MaxResolvedNodes
	}
	r.maxNodes = n
}

// SetCacheTTL sets the time-to-live for cached HTTP documents.
// A positive duration enables TTL-based cache expiration.
// Zero (default) caches forever for backward compatibility.
// A negative duration disables caching entirely.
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
	if err != nil || strings.HasPrefix(relPath, "..") {
		return nil, &oaserrors.ReferenceError{
			Ref:             ref,
			RefType:         refTypeFile,
			IsPathTraversal: true,
		}
	}

	// Check if document is already loaded (file refs are always cached - no TTL)
	var doc map[string]any
	if entry, ok := r.documents[filePath]; ok {
		doc = entry.doc
	} else {
		// Enforce cache size limit to prevent memory exhaustion
		if len(r.documents) >= r.maxCachedDocuments {
			return nil, &oaserrors.ResourceLimitError{
				ResourceType: "cached_documents",
				Limit:        int64(r.maxCachedDocuments),
				Actual:       int64(len(r.documents)),
				Message:      "too many external references",
			}
		}

		// Load the external document and check size after reading
		// (combines stat + read into a single ReadFile syscall)
		if failed, ok := r.failedLoads[filePath]; ok {
			return nil, failed
		}
		data, err := readConfined(absBase, relPath, r.maxFileSize)
		if err != nil {
			return nil, r.failLoad(filePath, fmt.Errorf("failed to read external file %s: %w", filePath, err))
		}

		// Parse the external document
		var extDoc map[string]any
		if err := yamlutil.Unmarshal(data, &extDoc); err != nil {
			return nil, r.failLoad(filePath, fmt.Errorf("failed to parse external file %s: %w", filePath, err))
		}

		// Build source map for external document if enabled
		r.buildExternalSourceMap(filePath, data)

		// File refs don't expire - use zero time to indicate permanent cache
		r.documents[filePath] = &cacheEntry{doc: extDoc, fetchTime: time.Time{}}
		doc = extDoc
	}

	// If there's no internal path, return the whole document
	if internalPath == "" {
		return doc, nil
	}

	// Resolve the internal reference
	return r.ResolveLocal(doc, "#"+internalPath)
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

	// Check if document is already cached and not expired
	var doc map[string]any
	entry, ok := r.documents[urlStr]
	cacheValid := ok && (r.cacheTTL == 0 || time.Since(entry.fetchTime) < r.cacheTTL)
	if r.cacheTTL < 0 {
		// Negative TTL: caching disabled entirely
		cacheValid = false
	}

	if !cacheValid {
		// Enforce cache size limit to prevent memory exhaustion
		if len(r.documents) >= r.maxCachedDocuments {
			return nil, &oaserrors.ResourceLimitError{
				ResourceType: "cached_documents",
				Limit:        int64(r.maxCachedDocuments),
				Actual:       int64(len(r.documents)),
				Message:      "too many external references",
			}
		}

		if failed, ok := r.failedLoads[urlStr]; ok {
			return nil, failed
		}

		// Fetch the URL content
		data, _, err := r.httpFetch(urlStr)
		if err != nil {
			return nil, r.failLoad(urlStr, fmt.Errorf("failed to fetch HTTP reference %s: %w", urlStr, err))
		}

		// Enforce file size limit
		if int64(len(data)) > r.maxFileSize {
			return nil, r.failLoad(urlStr, fmt.Errorf("HTTP response from %s exceeds maximum size limit (%d bytes): response is %d bytes",
				urlStr, r.maxFileSize, len(data)))
		}

		// Parse the document (YAML parser handles both YAML and JSON)
		var extDoc map[string]any
		if err := yamlutil.Unmarshal(data, &extDoc); err != nil {
			return nil, r.failLoad(urlStr, fmt.Errorf("failed to parse HTTP reference %s: %w", urlStr, err))
		}

		anchorRefs(extDoc, urlStr)

		// Build source map for HTTP document if enabled
		r.buildExternalSourceMap(urlStr, data)

		// Store in cache with timestamp (unless caching disabled)
		if r.cacheTTL >= 0 {
			r.documents[urlStr] = &cacheEntry{doc: extDoc, fetchTime: time.Now()}
		}
		doc = extDoc
	} else {
		// Use cached document
		doc = entry.doc
	}

	// If there's no internal path, return the whole document
	if internalPath == "" {
		return doc, nil
	}

	// Resolve the internal reference
	return r.ResolveLocal(doc, "#"+internalPath)
}

// Resolve resolves a $ref reference (local, file, or HTTP)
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

// ResolveAllRefs walks through the entire document and resolves all $ref references.
//
// The error joins one error for each distinct ref that could not be resolved, in
// ref order and at most 1000 of them, with a count of any others, and then the
// error that stopped resolution, if one did.
func (r *RefResolver) ResolveAllRefs(doc map[string]any) error {
	// Reset circular ref flag for each resolution pass
	r.hasCircularRefs = false
	r.refErrors = nil
	r.nodesVisited = 0
	r.failedLoads = make(map[string]error)
	defer func() { r.failedLoads = nil }()
	err := r.resolveRefsRecursive(doc, doc, 0)
	return errors.Join(append(r.listRefErrors(), err)...)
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

// failLoad records err as the outcome of loading key for the rest of the pass.
func (r *RefResolver) failLoad(key string, err error) error {
	if r.failedLoads != nil {
		r.failedLoads[key] = err
	}
	return err
}

// recordRefError notes why ref could not be resolved, the first time it fails,
// and reports whether resolution can go on. A resource limit stops it:
// continuing would repeat the same failure for every remaining ref. describe is
// called only for an error that is kept.
func (r *RefResolver) recordRefError(ref string, cause error, describe func() error) error {
	var limit *oaserrors.ResourceLimitError
	if errors.As(cause, &limit) {
		return describe()
	}
	if _, seen := r.refErrors[ref]; !seen {
		if r.refErrors == nil {
			r.refErrors = make(map[string]error)
		}
		r.refErrors[ref] = describe()
	}
	return nil
}

// resolveRefsRecursive recursively walks through the document structure and resolves $ref
func (r *RefResolver) resolveRefsRecursive(root, current any, depth int) error {
	// Prevent stack overflow from deeply nested structures
	if depth > r.maxRefDepth {
		return &oaserrors.ResourceLimitError{
			ResourceType: "ref_depth",
			Limit:        int64(r.maxRefDepth),
			Actual:       int64(depth),
			Message:      "structure too deeply nested",
		}
	}
	r.nodesVisited++
	if r.nodesVisited > r.maxNodes {
		return &oaserrors.ResourceLimitError{
			ResourceType: "resolved_nodes",
			Limit:        r.maxNodes,
			Actual:       r.nodesVisited,
			Message:      "$ref expansion is too large",
		}
	}
	rootMap, ok := root.(map[string]any)
	if !ok {
		return fmt.Errorf("invalid root type: expected map[string]any, got %T", root)
	}
	switch v := current.(type) {
	case map[string]any:
		// Check if this object has a $ref field
		if ref, ok := v[jsonKeyRef].(string); ok {
			// Check for $ref pointing to document root (always circular). "#/" is
			// the member named "" rather than the root, and resolves as any pointer.
			if ref == "#" {
				// Leave the $ref in place - resolving it would create infinite recursion
				r.hasCircularRefs = true
				return nil
			}

			// Check if we're already resolving this reference (circular dependency)
			if r.resolving[ref] {
				// Leave the $ref in place rather than trying to expand it infinitely
				// This allows circular references to exist in the document
				r.hasCircularRefs = true
				return nil
			}

			// Mark this ref as being resolved.
			// IMPORTANT: We must keep this ref marked as "resolving" until AFTER we've
			// finished recursively processing the resolved content. This prevents infinite
			// loops when a schema references itself (e.g., Node.next -> Node).
			r.resolving[ref] = true

			// Resolve the reference
			resolved, err := r.Resolve(rootMap, ref)
			if err != nil {
				delete(r.resolving, ref)
				return r.recordRefError(ref, err, func() error {
					return fmt.Errorf("failed to resolve $ref %s: %w", ref, err)
				})
			}
			resolvedMap, ok := resolved.(map[string]any)
			if !ok {
				delete(r.resolving, ref)
				return r.recordRefError(ref, nil, func() error {
					return fmt.Errorf("resolved $ref %s is not an object (got %T)", ref, resolved)
				})
			}

			// An object that is its own target has nothing to copy over itself, and
			// clearing its siblings first would lose them. It is a loop, left as
			// written.
			if reflect.ValueOf(resolvedMap).UnsafePointer() == reflect.ValueOf(v).UnsafePointer() {
				r.hasCircularRefs = true
				delete(r.resolving, ref)
				return nil
			}

			// Replace the current object with the resolved content. The source $ref
			// stays through the copy, since the target may contain this very
			// object (a schema that refers to itself) and has to see it as written.
			// Whether the target is itself a reference is read first, because the
			// copy overwrites the key: a target that is a reference keeps its own
			// $ref, which the recursion below follows to the end of the chain, and
			// deleting it would leave an empty object whenever the target had not
			// been expanded yet (the order is the map's), with a loop through
			// references going unnoticed.
			// Note: This modifies the map in place
			_, targetIsReference := resolvedMap[jsonKeyRef]
			for k := range v {
				if k != jsonKeyRef {
					delete(v, k)
				}
			}
			// Copy resolved content into the target map.
			// When ShallowCopy is true, references are shared — this is safe when
			// the consumer (decodeDocumentFromMap) creates independent struct copies
			// from the map data. When false, deep copy prevents shared mutation and
			// circular Go pointer chains that would cause yaml.Marshal to loop.
			for k, val := range resolvedMap {
				if r.ShallowCopy {
					v[k] = val
				} else {
					v[k] = deepCopyJSONValue(val)
				}
			}
			if !targetIsReference {
				delete(v, jsonKeyRef)
			}

			// Continue resolving in the newly resolved content
			// Keep ref in resolving map during this recursive call to detect self-references
			err = r.resolveRefsRecursive(root, v, depth+1)
			delete(r.resolving, ref)
			return err
		}

		// Recursively process all values in the map
		for _, val := range v {
			if err := r.resolveRefsRecursive(root, val, depth+1); err != nil {
				return err
			}
		}

	case []any:
		// Recursively process all items in the array
		for _, item := range v {
			if err := r.resolveRefsRecursive(root, item, depth+1); err != nil {
				return err
			}
		}
	}

	return nil
}

// isNodeLimitError reports whether err is the MaxResolvedNodes limit.
func isNodeLimitError(err error) bool {
	var lim *oaserrors.ResourceLimitError
	return errors.As(err, &lim) && lim.ResourceType == "resolved_nodes"
}

// HasCircularRefs returns whether the last call to ResolveAllRefs detected circular references.
// When true, the resolver left circular $ref strings in place (unresolved) while
// resolving all non-circular references normally. The resolved data does NOT contain
// Go pointer cycles and can be safely serialized.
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

// buildExternalSourceMap builds a source map for an external document.
// Only called when r.SourceMap is non-nil.
func (r *RefResolver) buildExternalSourceMap(path string, data []byte) {
	if r.SourceMap == nil {
		return
	}

	var node yaml.Node
	if err := yaml.Unmarshal(data, &node); err != nil {
		// Skip source map building for this document - don't fail resolution.
		// This can happen with valid JSON that doesn't parse as YAML nodes,
		// or with encoding issues. Source maps are optional for debugging.
		// If source map issues are suspected, the document can still be
		// validated - only source location information will be missing.
		return
	}

	extMap := buildSourceMap(&node, path)
	if r.ExternalSourceMaps == nil {
		r.ExternalSourceMaps = make(map[string]*SourceMap)
	}
	r.ExternalSourceMaps[path] = extMap
	r.SourceMap.Merge(extMap)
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
