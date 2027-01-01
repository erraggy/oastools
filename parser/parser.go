package parser

//go:generate go run ../internal/codegen/deepcopy
//go:generate go run ../internal/codegen/decode

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"time"

	"github.com/erraggy/oastools"
	"go.yaml.in/yaml/v4"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/fileutil"
	"github.com/erraggy/oastools/internal/httputil"
	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/internal/yamlutil"
)

// Parser handles OpenAPI specification parsing
type Parser struct {
	// ResolveRefs determines whether to resolve $ref references
	ResolveRefs bool
	// ResolveHTTPRefs determines whether to resolve HTTP/HTTPS $ref URLs
	// This is disabled by default for security (SSRF protection)
	// Must be explicitly enabled when parsing specifications with HTTP refs
	ResolveHTTPRefs bool
	// BaseDir is the directory file $refs resolve against when parsing from
	// ParseBytes or ParseReader, and the only directory they may read from.
	// Empty (the default) refuses every file ref, because bytes carry no
	// location of their own. Parse always derives its own base: the file's
	// directory for a path, none for a URL.
	BaseDir string
	// InsecureSkipVerify disables TLS certificate verification for HTTP refs
	// Use with caution - only enable for testing or internal servers with self-signed certs
	InsecureSkipVerify bool
	// ValidateStructure determines whether to perform basic structure validation
	ValidateStructure bool
	// UserAgent is the User-Agent string used when fetching URLs
	// Defaults to "oastools" if not set
	UserAgent string
	// HTTPClient is the HTTP client used for fetching URLs.
	// If nil, a default client with 30-second timeout is created.
	// When set, InsecureSkipVerify is ignored (configure TLS on your client's transport).
	HTTPClient *http.Client
	// Logger is the structured logger for debug output
	// If nil, logging is disabled (default)
	Logger Logger

	// Resource limits (0 means use default)

	// MaxRefDepth is the maximum depth the resolved document may nest to, each
	// inlined $ref counting as a level. When exceeded, the document is returned
	// as written, with a warning. Default: 100
	MaxRefDepth int
	// MaxCachedDocuments is the maximum number of distinct external documents
	// that load, a document that fails to load not counted.
	// Default: 100
	MaxCachedDocuments int
	// MaxResolvedNodes is the maximum number of values the resolved document
	// may hold. Inlining copies a $ref's target at every use, so a small
	// document can expand exponentially. When exceeded, the document is
	// returned as written, with a warning. Zero means use the default
	// (5,000,000).
	MaxResolvedNodes int64
	// MaxFileSize is the maximum file size in bytes for external references.
	// Default: 10MB
	MaxFileSize int64
	// MaxInputSize is the maximum input size in bytes for the primary document.
	// Applies to ParseReader and ParseBytes. Default: 100 MiB
	MaxInputSize int64
	// BuildSourceMap enables source location tracking during parsing.
	// When enabled, the ParseResult.SourceMap will contain line/column
	// information for each JSON path in the document.
	// Default: false
	BuildSourceMap bool
	// PreserveOrder enables order-preserving marshaling.
	// When enabled, ParseResult stores the original yaml.Node structure,
	// allowing MarshalOrderedJSON/MarshalOrderedYAML to emit fields
	// in the same order as the source document.
	// This is useful for hash-based caching where roundtrip identity matters.
	// Default: false
	PreserveOrder bool
}

// New creates a new Parser instance with default settings
func New() *Parser {
	return &Parser{
		ResolveRefs:       false,
		ValidateStructure: true,
		UserAgent:         oastools.UserAgent(),
	}
}

// log returns the configured logger, or a no-op logger if none is set.
func (p *Parser) log() Logger {
	if p.Logger != nil {
		return p.Logger
	}
	return NopLogger{}
}

// SourceFormat represents the format of the source OpenAPI specification file
type SourceFormat string

const (
	// SourceFormatYAML indicates the source was in YAML format
	SourceFormatYAML SourceFormat = "yaml"
	// SourceFormatJSON indicates the source was in JSON format
	SourceFormatJSON SourceFormat = "json"
	// SourceFormatUnknown indicates the source format could not be determined
	SourceFormatUnknown SourceFormat = "unknown"
)

// ParseResult contains the parsed OpenAPI specification and metadata.
// This structure provides both the raw parsed data and version-specific
// typed representations of the OpenAPI document.
//
// # Immutability
//
// While Go does not enforce immutability, callers should treat ParseResult as
// read-only after parsing. Modifying the returned document may lead to unexpected
// behavior if the document is cached or shared across multiple operations.
//
// For document modification use cases:
//   - Version conversion: Use the converter package
//   - Document merging: Use the joiner package
//   - Manual modification: Create a deep copy first using Copy() method
//
// Example of safe modification:
//
//	original, _ := parser.ParseWithOptions(parser.WithFilePath("api.yaml"))
//	modified := original.Copy()  // Deep copy
//	// Now safe to modify 'modified' without affecting 'original'
type ParseResult struct {
	// SourcePath is the document's input source path that it was read from.
	// Note: if the source was not a file path, this will be set to the name of the method
	// and end in '.yaml' or '.json' based on the detected format
	SourcePath string
	// SourceFormat is the format of the source file (JSON or YAML)
	SourceFormat SourceFormat
	// Version is the detected OAS version string (e.g., "2.0", "3.0.3", "3.1.0")
	Version string
	// Data contains the raw parsed data as a map, potentially with resolved $refs.
	// It shares the values of Extra and of the fields that hold any value
	// (example, default, enum) with Document, so a change to one through the
	// document changes it here.
	Data map[string]any
	// Document contains the version-specific parsed document:
	// - *OAS2Document for OpenAPI 2.0
	// - *OAS3Document for OpenAPI 3.x
	Document any
	// Errors contains any parsing or validation errors encountered
	Errors []error
	// Warnings contains non-fatal issues such as ref resolution failures
	Warnings []string
	// OASVersion is the enumerated version of the OpenAPI specification
	OASVersion OASVersion
	// LoadTime is the time taken to load the source data (file, URL, etc.)
	LoadTime time.Duration
	// SourceSize is the size of the source data in bytes
	SourceSize int64
	// Stats contains statistical information about the document
	Stats DocumentStats
	// SourceMap contains JSON path to source location mappings.
	// Only populated when Parser.BuildSourceMap is true.
	SourceMap *SourceMap
	// sourceNode holds the original yaml.Node tree for order-preserving marshaling.
	// Only populated when Parser.PreserveOrder is true.
	// Use MarshalOrderedJSON/MarshalOrderedYAML to marshal with preserved order.
	sourceNode *yaml.Node
}

// OAS2Document returns the parsed document as an OAS2Document if the specification
// is version 2.0 (Swagger), and a boolean indicating whether the type assertion succeeded.
// This is a convenience method that provides a safe type assertion pattern.
//
// Example:
//
//	result, _ := parser.ParseWithOptions(parser.WithFilePath("swagger.yaml"))
//	if doc, ok := result.OAS2Document(); ok {
//	    fmt.Println("API Title:", doc.Info.Title)
//	}
func (pr *ParseResult) OAS2Document() (*OAS2Document, bool) {
	doc, ok := pr.Document.(*OAS2Document)
	return doc, ok
}

// OAS3Document returns the parsed document as an OAS3Document if the specification
// is version 3.x, and a boolean indicating whether the type assertion succeeded.
// This is a convenience method that provides a safe type assertion pattern.
//
// Example:
//
//	result, _ := parser.ParseWithOptions(parser.WithFilePath("api.yaml"))
//	if doc, ok := result.OAS3Document(); ok {
//	    fmt.Println("API Title:", doc.Info.Title)
//	}
func (pr *ParseResult) OAS3Document() (*OAS3Document, bool) {
	doc, ok := pr.Document.(*OAS3Document)
	return doc, ok
}

// IsOAS2 returns true if the parsed document is an OpenAPI 2.0 (Swagger) specification.
// This is a convenience method for checking the document version without type assertions.
func (pr *ParseResult) IsOAS2() bool {
	return pr.OASVersion == OASVersion20
}

// IsOAS3 returns true if the parsed document is an OpenAPI 3.x specification
// (including 3.0.x, 3.1.x, and 3.2.x).
// This is a convenience method for checking the document version without type assertions.
func (pr *ParseResult) IsOAS3() bool {
	switch pr.OASVersion {
	case OASVersion300, OASVersion301, OASVersion302, OASVersion303, OASVersion304,
		OASVersion310, OASVersion311, OASVersion312, OASVersion320, OASVersion321:
		return true
	default:
		return false
	}
}

// StructureErrors runs the parser's structure check on Document as it is now and
// returns what it finds: the errors a parse of that document adds to Errors, in
// the same order and within the same limits (see [OmittedStructureErrors]). It
// reads nothing but the document, its version and the values of the wrong type
// Errors names, and changes nothing.
//
// Errors describes the document a parse read. Use this after changing Document,
// to tell which of those errors are still true. A value of the wrong type is known
// by its path in the document the parse read, so for a document that has one
// (see InvalidTypeError) and whose lists or map keys have changed since, an
// error at that path can be left out.
func (pr *ParseResult) StructureErrors() []error {
	return New().validateStructure(pr, pr.InvalidTypePositions())
}

// Copy creates a deep copy of the ParseResult, including all nested documents and data.
// This is useful when you need to modify a parsed document without affecting the original.
//
// The document is copied with the generated DeepCopy methods, so the copy keeps
// what a JSON round trip would lose: the Go type of a value such as a schema's
// type, and every field excluded from JSON.
//
// Example:
//
//	original, _ := parser.ParseWithOptions(parser.WithFilePath("api.yaml"))
//	modified := original.Copy()
//	// Modify the copy without affecting the original
//	if doc, ok := modified.Document.(*parser.OAS3Document); ok {
//	    doc.Info.Title = "Modified API"
//	}
func (pr *ParseResult) Copy() *ParseResult {
	if pr == nil {
		return nil
	}

	// Create a shallow copy of the result
	result := &ParseResult{
		SourcePath:   pr.SourcePath,
		SourceFormat: pr.SourceFormat,
		Version:      pr.Version,
		OASVersion:   pr.OASVersion,
		LoadTime:     pr.LoadTime,
		SourceSize:   pr.SourceSize,
		Stats:        pr.Stats, // DocumentStats is a value type, copied by value
	}

	// Deep copy the Document using generated DeepCopy methods
	switch doc := pr.Document.(type) {
	case *OAS2Document:
		result.Document = doc.DeepCopy()
	case *OAS3Document:
		result.Document = doc.DeepCopy()
	default:
		// Unknown document type, leave as nil
		result.Document = nil
	}

	// Deep copy the Data map
	if pr.Data != nil {
		result.Data = deepCopyExtensions(pr.Data)
	}

	// Deep copy errors slice
	if pr.Errors != nil {
		result.Errors = make([]error, len(pr.Errors))
		copy(result.Errors, pr.Errors)
	}

	// Deep copy warnings slice
	if pr.Warnings != nil {
		result.Warnings = make([]string, len(pr.Warnings))
		copy(result.Warnings, pr.Warnings)
	}

	// Deep copy the SourceMap
	if pr.SourceMap != nil {
		result.SourceMap = pr.SourceMap.Copy()
	}

	// Deep copy the source node tree so the copy keeps the source key order
	result.sourceNode = cloneYAMLNode(pr.sourceNode)

	return result
}

// cloneYAMLNode returns a deep copy of a YAML node tree, keeping alias
// targets inside the copy.
func cloneYAMLNode(n *yaml.Node) *yaml.Node {
	if n == nil {
		return nil
	}
	seen := map[*yaml.Node]*yaml.Node{}
	var clone func(*yaml.Node) *yaml.Node
	clone = func(n *yaml.Node) *yaml.Node {
		if n == nil {
			return nil
		}
		if c, ok := seen[n]; ok {
			return c
		}
		c := *n
		seen[n] = &c
		if n.Content != nil {
			c.Content = make([]*yaml.Node, len(n.Content))
			for i, child := range n.Content {
				c.Content[i] = clone(child)
			}
		}
		c.Alias = clone(n.Alias)
		return &c
	}
	return clone(n)
}

// Parse parses an OpenAPI specification file or URL
// For URLs (http:// or https://), the content is fetched and parsed
// For local files, the file is read and parsed
func (p *Parser) Parse(specPath string) (*ParseResult, error) {
	var data []byte
	var err error
	var format SourceFormat
	var baseDir string
	var baseURL string
	var loadStart time.Time
	var loadTime time.Duration

	// Check if specPath is a URL
	if isURL(specPath) {
		// Fetch content from URL
		var contentType string
		loadStart = time.Now()
		data, contentType, err = p.fetchURL(specPath)
		loadTime = time.Since(loadStart)
		if err != nil {
			return nil, err
		}

		// A document fetched from a URL never resolves file refs: its
		// relative refs belong to the remote origin, not to this machine.
		// The URL is kept for resolving relative HTTP refs.
		baseDir = ""
		baseURL = specPath

		// Try to detect format from URL path and Content-Type header
		format = detectFormatFromURL(specPath, contentType)
	} else {
		// Read from file
		loadStart = time.Now()
		data, err = fileutil.Read(specPath, p.maxInputSizeOrDefault())
		loadTime = time.Since(loadStart)
		if err != nil {
			return nil, fmt.Errorf("parser: failed to read file: %w", err)
		}

		// Get the directory of the spec file for resolving relative refs
		baseDir = filepath.Dir(specPath)
		// No base URL for local files
		baseURL = ""

		// Detect format from file extension
		format = detectFormatFromPath(specPath)
	}

	// Parse the data
	res, err := p.parseBytesWithBaseDirAndURL(data, baseDir, baseURL)
	if err != nil {
		return nil, err
	}

	// Set source path and format
	res.SourcePath = specPath
	res.LoadTime = loadTime
	res.SourceSize = int64(len(data))

	// If format was detected from path/URL, use it; otherwise use content-based detection
	if format != SourceFormatUnknown {
		res.SourceFormat = format
	} else if res.SourceFormat == SourceFormatUnknown {
		// Fallback to content-based detection if not already set
		res.SourceFormat = detectFormatFromContent(data)
	}

	// Update source map file paths
	updateSourceMapFilePath(res.SourceMap, specPath)

	return res, nil
}

// defaultMaxInputSize is the default maximum input size (100 MiB) applied to
// every input when MaxInputSize is not configured.
const defaultMaxInputSize = fileutil.DefaultMaxReadSize

// maxInputSizeOrDefault returns the configured MaxInputSize, or defaultMaxInputSize if unset.
func (p *Parser) maxInputSizeOrDefault() int64 {
	if p.MaxInputSize > 0 {
		return p.MaxInputSize
	}
	return defaultMaxInputSize
}

// ParseReader parses an OpenAPI specification from an io.Reader
// Note: since there is no actual ParseResult.SourcePath, it will be set to: ParseReader.yaml or ParseReader.json
func (p *Parser) ParseReader(r io.Reader) (*ParseResult, error) {
	maxSize := p.maxInputSizeOrDefault()
	loadStart := time.Now()
	// Use maxSize+1 to detect oversized input, but cap to avoid int64 overflow.
	readLimit := maxSize + 1
	if readLimit <= 0 { // overflow: maxSize == math.MaxInt64
		readLimit = maxSize
	}
	data, err := io.ReadAll(io.LimitReader(r, readLimit))
	loadTime := time.Since(loadStart)
	if err != nil {
		return nil, fmt.Errorf("parser: failed to read data: %w", err)
	}
	if int64(len(data)) > maxSize {
		return nil, fmt.Errorf("parser: input size %d bytes exceeds maximum %d bytes", len(data), maxSize)
	}
	res, err := p.ParseBytes(data)
	if err != nil {
		return nil, err
	}
	// Update timing and size info
	res.LoadTime = loadTime
	res.SourceSize = int64(len(data))
	// Update SourcePath to match detected format
	if res.SourceFormat == SourceFormatJSON {
		res.SourcePath = "ParseReader.json"
	} else {
		res.SourcePath = "ParseReader.yaml"
	}
	// Update source map file paths
	updateSourceMapFilePath(res.SourceMap, res.SourcePath)
	return res, nil
}

// ParseBytes parses an OpenAPI specification from a byte slice
// For external references to work, use Parse() with a file path instead
// Note: since there is no actual ParseResult.SourcePath, it will be set to: ParseBytes.yaml or ParseBytes.json
func (p *Parser) ParseBytes(data []byte) (*ParseResult, error) {
	maxSize := p.maxInputSizeOrDefault()
	if int64(len(data)) > maxSize {
		return nil, fmt.Errorf("parser: input size %d bytes exceeds maximum %d bytes", len(data), maxSize)
	}
	res, err := p.parseBytesWithBaseDir(data, p.BaseDir)
	if err != nil {
		return nil, err
	}
	// Detect format from content
	res.SourceFormat = detectFormatFromContent(data)
	// Set size (no load time since data is already in memory)
	res.SourceSize = int64(len(data))
	// Update SourcePath to match detected format
	if res.SourceFormat == SourceFormatJSON {
		res.SourcePath = "ParseBytes.json"
	} else {
		res.SourcePath = "ParseBytes.yaml"
	}
	// Update source map file paths
	updateSourceMapFilePath(res.SourceMap, res.SourcePath)
	return res, nil
}

// parseBytesWithBaseDir parses data with a specified base directory for ref resolution
func (p *Parser) parseBytesWithBaseDir(data []byte, baseDir string) (*ParseResult, error) {
	return p.parseBytesWithBaseDirAndURL(data, baseDir, "")
}

// parseBytesWithBaseDirAndURL parses data with base directory and optional base URL for HTTP refs
func (p *Parser) parseBytesWithBaseDirAndURL(data []byte, baseDir, baseURL string) (*ParseResult, error) {
	result := &ParseResult{
		Errors:   make([]error, 0),
		Warnings: make([]string, 0),
	}

	// Detect format early for potential JSON fast-path
	format := detectFormatFromContent(data)

	// JSON path: skip the YAML node tree when:
	// - Input is detected as JSON
	// - BuildSourceMap is disabled (source maps require YAML node tracking)
	// - PreserveOrder is disabled (order preservation requires YAML node tracking)
	if format == SourceFormatJSON && !p.BuildSourceMap && !p.PreserveOrder {
		return p.parseJSONFastPath(data, baseDir, baseURL, result)
	}

	// Build source map and/or preserve order if enabled (both require parsing to yaml.Node first)
	if p.BuildSourceMap || p.PreserveOrder {
		var rootNode yaml.Node
		if err := yamlutil.ReadNode(data, &rootNode); err != nil {
			// Don't fail parsing, just add a warning
			result.Warnings = append(result.Warnings, fmt.Sprintf("yaml node parsing: failed to parse YAML nodes: %v", err))
		} else {
			// Build the source map with empty source path (will be updated later)
			if p.BuildSourceMap {
				result.SourceMap = buildSourceMap(&rootNode, "")
			}
			// Store node tree for order-preserving marshaling
			if p.PreserveOrder {
				result.sourceNode = &rootNode
			}
		}
	}

	// Decode to the generic map, which the version, the type check and the
	// typed document are all read from.
	rawData, rootNode, err := decodeYAMLMap(data)
	if err != nil {
		return nil, fmt.Errorf("parser: failed to parse YAML/JSON: %w", err)
	}

	// Detect semver
	version, err := p.detectVersion(rawData)
	if err != nil {
		return nil, fmt.Errorf("parser: failed to detect OAS version: %w", err)
	}

	// Check the types before references are resolved: resolution inlines a shared
	// subtree at every place it is used, and a fault in one would be reported at
	// each of them.
	tc := checkDocumentTypes(rawData, version, rootNode, data)
	rawData = tc.data

	// Resolve references if enabled (before semver-specific parsing)
	var hasCircularRefs bool
	if p.ResolveRefs {
		hasCircularRefs = p.resolveRefsInMap(rawData, baseDir, baseURL, result)
	}

	result.Data = rawData
	result.Version = version

	if hasCircularRefs {
		result.Warnings = append(result.Warnings, "Warning: Circular references detected. Non-circular references resolved normally. Circular references remain as $ref pointers.")
	}

	// Build the version-specific structure from the map, which is the one
	// decoder every parse uses (#810).
	result.Errors = append(result.Errors, tc.faults...)
	result.Warnings = append(result.Warnings, tc.warnings...)
	doc, oasVersion, err := decodeDocumentFromMap(rawData, version)
	if err != nil {
		return nil, err
	}
	result.Document = doc
	result.OASVersion = oasVersion

	// Validate structure if enabled
	if p.ValidateStructure {
		validationErrors := p.validateStructure(result, positionsOf(tc.faults))
		result.Errors = append(result.Errors, validationErrors...)
	}

	// Calculate document statistics
	result.Stats = GetDocumentStats(result.Document)

	return result, nil
}

// resolveRefsInMap resolves the $ref references in rawData, in place, and
// reports whether any were left in place because they close a cycle. Each error
// the resolver reports becomes a warning. When a limit stopped resolution,
// rawData is left as written.
func (p *Parser) resolveRefsInMap(rawData map[string]any, baseDir, baseURL string, result *ParseResult) bool {
	resolver := p.newRefResolver(baseDir, baseURL)

	// If building source maps, pass the source map to the resolver
	if p.BuildSourceMap && result.SourceMap != nil {
		resolver.SourceMap = result.SourceMap
	}

	// The typed document is built from the map, so a target need not be copied
	// at each place that refers to it.
	resolver.ShallowCopy = true

	if err := resolver.ResolveAllRefs(rawData); err != nil {
		for _, e := range joinedErrors(err) {
			result.Warnings = append(result.Warnings, fmt.Sprintf("ref resolution warning: %v", e))
		}
	}
	if p.BuildSourceMap && result.SourceMap != nil {
		resolver.updateAllRefTargets()
	}
	return resolver.HasCircularRefs()
}

// newRefResolver creates a RefResolver configured for this parser's settings.
func (p *Parser) newRefResolver(baseDir, baseURL string) *RefResolver {
	if p.ResolveHTTPRefs {
		refLimit := p.MaxFileSize
		if refLimit == 0 {
			refLimit = MaxFileSize
		}
		fetch := func(u string) ([]byte, string, error) { return p.fetchURLLimit(u, refLimit) }
		r := NewRefResolverWithHTTP(baseDir, baseURL, fetch, p.MaxRefDepth, p.MaxCachedDocuments, p.MaxFileSize)
		r.SetMaxResolvedNodes(p.MaxResolvedNodes)
		return r
	}
	r := NewRefResolver(baseDir, p.MaxRefDepth, p.MaxCachedDocuments, p.MaxFileSize)
	r.SetMaxResolvedNodes(p.MaxResolvedNodes)
	return r
}

// parseJSONFastPath parses JSON input with encoding/json, without building the
// YAML node tree, which costs several times the decode and which only a source
// map and order preservation need. It is called when the input is detected as
// JSON and neither BuildSourceMap nor PreserveOrder is set.
func (p *Parser) parseJSONFastPath(data []byte, baseDir, baseURL string, result *ParseResult) (*ParseResult, error) {
	// Decode to the generic map, which the version, the type check and the
	// typed document are all read from.
	var rawData map[string]any
	if err := json.Unmarshal(data, &rawData); err != nil {
		return nil, fmt.Errorf("parser: failed to parse JSON: %w", err)
	}

	// Detect version
	version, err := p.detectVersion(rawData)
	if err != nil {
		return nil, fmt.Errorf("parser: failed to detect OAS version: %w", err)
	}

	// Check the types before references are resolved, so a fault in a shared
	// subtree is reported once, not at each place resolution inlines it.
	tc := checkDocumentTypes(rawData, version, nil, data)
	rawData = tc.data

	// Resolve references if enabled (before version-specific parsing)
	var hasCircularRefs bool
	if p.ResolveRefs {
		hasCircularRefs = p.resolveRefsInMap(rawData, baseDir, baseURL, result)
	}

	result.Data = rawData
	result.SourceFormat = SourceFormatJSON

	result.Version = version

	if hasCircularRefs {
		result.Warnings = append(result.Warnings, "Warning: Circular references detected. Non-circular references resolved normally. Circular references remain as $ref pointers.")
	}

	// Build the version-specific structure from the map, which is the one
	// decoder every parse uses (#810).
	result.Errors = append(result.Errors, tc.faults...)
	result.Warnings = append(result.Warnings, tc.warnings...)
	doc, oasVersion, err := decodeDocumentFromMap(rawData, version)
	if err != nil {
		return nil, err
	}
	result.Document = doc
	result.OASVersion = oasVersion

	// Validate structure if enabled
	if p.ValidateStructure {
		validationErrors := p.validateStructure(result, positionsOf(tc.faults))
		result.Errors = append(result.Errors, validationErrors...)
	}

	// Calculate document statistics
	result.Stats = GetDocumentStats(result.Document)

	return result, nil
}

// detectVersion determines the OAS semver from the raw data
func (p *Parser) detectVersion(data map[string]any) (string, error) {
	swagger, hasSwagger := data["swagger"]
	openapi, hasOpenAPI := data["openapi"]
	if hasSwagger && hasOpenAPI {
		return "", fmt.Errorf("document must not contain both 'swagger' and 'openapi' at the root level")
	}

	if v, ok := swagger.(string); ok {
		return v, nil
	}
	if v, ok := openapi.(string); ok {
		return v, nil
	}

	return "", fmt.Errorf("parser: unable to detect OpenAPI version: document must contain either 'swagger: \"2.0\"' (for OAS 2.0) or 'openapi: \"3.x.x\"' (for OAS 3.x) at the root level")
}

// parseSemVer parses a semver string into a semantic version
func parseSemVer(v string) (*version, error) {
	return parseVersion(v)
}

// versionInRangeExclusive checks if a semver string is within the specified range: minVersion <= v < maxVersion
// If maxVersion is empty string, no upper bound is enforced (v >= minVersion)
func versionInRangeExclusive(v, minVersion, maxVersion string) bool {
	ver, err := parseSemVer(v)
	if err != nil {
		return false
	}

	minVer, err := parseSemVer(minVersion)
	if err != nil {
		return false
	}

	// Check lower bound
	if !ver.greaterThanOrEqual(minVer) {
		return false
	}

	// If maxVersion is empty, no upper bound
	if maxVersion == "" {
		return true
	}

	maxVer, err := parseSemVer(maxVersion)
	if err != nil {
		return false
	}
	return ver.lessThan(maxVer)
}

// validateStructure performs basic structure validation. faulted says which
// values had the wrong type, which are reported already: an error one of them
// explains is left out. It returns the first errors it finds, within the limits
// of structureErrorList, with an [OmittedStructureErrors] counting the rest.
func (p *Parser) validateStructure(result *ParseResult, faulted *InvalidTypePositions) []error {
	errs := newStructureErrorList(faulted)
	p.checkStructure(errs, result)
	return errs.listed()
}

// checkStructure adds the structure errors of a document to errs.
func (p *Parser) checkStructure(errs *structureErrorList, result *ParseResult) {

	// Validate required fields based on semver
	switch {
	case result.OASVersion == OASVersion20:
		doc, ok := result.Document.(*OAS2Document)
		if !ok {
			errs.add(fmt.Errorf("parser: internal error: document type mismatch for OAS 2.0 (expected *OAS2Document, got %T)", result.Document))
			return
		}
		p.validateOAS2(errs, doc)

	case result.OASVersion.IsValid():
		doc, ok := result.Document.(*OAS3Document)
		if !ok {
			errs.add(fmt.Errorf("parser: internal error: document type mismatch for OAS 3.x (expected *OAS3Document, got %T)", result.Document))
			return
		}
		p.validateOAS3(errs, doc)

	default:
		errs.add(fmt.Errorf("parser: unsupported OpenAPI version: %s (only versions 2.0 and 3.x are supported)", qv(result.Version)))
	}
}

// validateOAS2 validates an OAS 2.0 document
func (p *Parser) validateOAS2(errs *structureErrorList, doc *OAS2Document) {

	// Validate swagger version field
	if doc.Swagger == "" {
		errs.add(atField("swagger", fmt.Errorf("oas 2.0: missing required root field 'swagger': must be set to \"2.0\"")))
	} else if doc.Swagger != "2.0" {
		errs.add(atField("swagger", fmt.Errorf("oas 2.0: invalid 'swagger' field value: expected \"2.0\", got \"%s\"", qv(doc.Swagger))))
	}

	// Validate info object
	p.validateOAS2Info(errs, doc.Info)

	// Validate paths object
	if doc.Paths == nil {
		errs.add(atField("paths", fmt.Errorf("oas 2.0: missing required root field 'paths': Paths object is required per spec (https://spec.openapis.org/oas/v2.0.html#pathsObject)")))
	} else {
		p.validateOAS2Paths(errs, doc.Paths)
	}
}

func (p *Parser) validateOAS2Info(errs *structureErrorList, info *Info) {
	if info == nil {
		errs.add(atField("info", fmt.Errorf("oas 2.0: missing required root field 'info': Info object is required per spec (https://spec.openapis.org/oas/v2.0.html#infoObject)")))
	} else {
		if info.Title == "" {
			errs.add(atField("info.title", fmt.Errorf("oas 2.0: missing required field 'info.title': Info object must have a title per spec")))
		}
		if info.Version == "" {
			errs.add(atField("info.version", fmt.Errorf("oas 2.0: missing required field 'info.version': Info object must have a version string per spec")))
		}
	}
}

func (p *Parser) validateOAS2Paths(errs *structureErrorList, paths map[string]*PathItem) {
	operationIDs := make(map[string]docpath.Route)

	// Sorted, so the error list and the operation a duplicate operationId names as
	// the first are the same on every run.
	for _, pathPattern := range maputil.SortedKeys(paths) {
		pathItem := paths[pathPattern]
		if pathItem == nil {
			continue
		}

		// Validate path pattern
		at := docpath.Route{}.Child("paths", pathPattern)
		if pathPattern != "" && pathPattern[0] != '/' {
			errs.addAt(fieldFault(StructurePathPattern, at), "oas 2.0: invalid path pattern 'paths.%s': path must begin with '/'", qp(pathPattern))
		}

		// Check all operations in this path
		p.validateOAS2PathItem(errs, pathItem, at, operationIDs)
	}
}

func (p *Parser) validateOAS2PathItem(errs *structureErrorList, pathItem *PathItem, at docpath.Route, operationIDs map[string]docpath.Route) {
	operations := GetOperations(pathItem, OASVersion20)

	for _, method := range maputil.SortedKeys(operations) {
		op := operations[method]
		if op == nil {
			continue
		}

		p.validateOAS2Operation(errs, op, at.Key(method), operationIDs)
	}
}

func (p *Parser) validateOAS2Operation(errs *structureErrorList, op *Operation, opPath docpath.Route, operationIDs map[string]docpath.Route) {

	// Validate operationId uniqueness
	if op.OperationID != "" {
		if existingPath, exists := operationIDs[op.OperationID]; exists {
			errs.addAt(objectFault(StructureDuplicateOperationID, opPath), "oas 2.0: duplicate operationId '%s' at '%s': previously defined at '%s'",
				qv(op.OperationID), opPath.Quoted(), existingPath.Quoted())
		} else {
			operationIDs[op.OperationID] = opPath
		}
	}

	// Validate responses object exists
	if op.Responses == nil {
		errs.addAt(fieldFault(StructureMissingResponses, opPath.Field("responses")), "oas 2.0: missing required field '%s.responses': Operation must have a responses object", opPath.Quoted())
	} else {
		if op.Responses.IsEmpty() {
			errs.addAt(objectFault(StructureEmptyResponses, opPath.Field("responses")), "oas 2.0: invalid '%s.responses': Responses Object must contain at least one response code (a status code or default)", opPath.Quoted())
		}
		// Validate status codes in responses. Every decode path keeps a key it
		// cannot use rather than refusing the document (#449), so this loop is
		// what reports one whichever decoder ran.
		//
		// Wildcard ranges are not among them: OAS 3.0 introduced those, and 2.0
		// admits one property per HTTP status code (#467).
		for _, code := range maputil.SortedKeys(op.Responses.Codes) {
			if httputil.IsNumericStatusCode(code) {
				continue
			}
			if httputil.IsWildcardStatusCode(code) {
				errs.addAt(objectFault(StructureStatusCode, opPath.Field("responses")), "oas 2.0: invalid status code '%s' in '%s.responses': wildcard ranges were introduced in OAS 3.0, and OAS 2.0 defines one property per HTTP status code (e.g., \"200\", \"404\")", qv(code), opPath.Quoted())
				continue
			}
			errs.addAt(objectFault(StructureStatusCode, opPath.Field("responses")), "oas 2.0: invalid status code '%s' in '%s.responses': must be a valid HTTP status code (e.g., \"200\", \"404\")", qv(code), opPath.Quoted())
		}
	}

	// Validate parameters
	for i, param := range op.Parameters {
		if param == nil {
			continue
		}
		p.validateOAS2Parameter(errs, param, opPath, i)
	}
}

func (p *Parser) validateOAS2Parameter(errs *structureErrorList, param *Parameter, opPath docpath.Route, index int) {
	paramPath := opPath.At("parameters", index)

	// Skip validation for $ref parameters - they reference definitions elsewhere
	if param.Ref != "" {
		return
	}

	if param.Name == "" {
		errs.addAt(fieldOf(StructureParameterName, paramPath, "name"), "oas 2.0: missing required field '%s.name': Parameter must have a name", paramPath.Quoted())
	}
	if param.In == "" {
		errs.addAt(fieldOf(StructureParameterIn, paramPath, "in"), "oas 2.0: missing required field '%s.in': Parameter must specify location (query, header, path, formData, body)", paramPath.Quoted())
	} else {
		validLocations := map[string]bool{
			ParamInQuery:    true,
			ParamInHeader:   true,
			ParamInPath:     true,
			ParamInFormData: true,
			ParamInBody:     true,
		}
		if !validLocations[param.In] {
			errs.addAt(fieldOf(StructureParameterIn, paramPath, "in"), "oas 2.0: invalid value for '%s.in': \"%s\" is not a valid parameter location (must be query, header, path, formData, or body)", paramPath.Quoted(), qv(param.In))
		}
	}
}

// validateOAS3 validates an OAS 3.x document
func (p *Parser) validateOAS3(errs *structureErrorList, doc *OAS3Document) {
	version := doc.OpenAPI

	// Validate openapi version field
	if doc.OpenAPI == "" {
		errs.add(atField("openapi", fmt.Errorf("oas 3.x: missing required root field 'openapi': must be set to a valid 3.x version (e.g., \"3.0.3\", \"3.1.0\")")))
	} else if !versionInRangeExclusive(doc.OpenAPI, oas300, "4.0.0") {
		errs.add(atField("openapi", fmt.Errorf("oas %s: invalid 'openapi' field value: \"%s\" is not a valid 3.x version", qv(version), qv(doc.OpenAPI))))
	}

	// Validate info object
	p.validateOAS3Info(errs, doc.Info, version)

	// Validate paths object - required in 3.0.x, optional in 3.1+
	p.validateOAS3PathsRequirement(errs, doc, version)

	// Validate paths if present
	if doc.Paths != nil {
		p.validateOAS3Paths(errs, doc.Paths, version)
	}

	// Validate webhooks if present (OAS 3.1+)
	if doc.Webhooks != nil {
		if versionInRangeExclusive(doc.OpenAPI, "0.0.0", oas310) {
			errs.add(atField("webhooks", fmt.Errorf("oas %s: 'webhooks' field is only supported in OAS 3.1.0 and later, not in version %s", qv(version), qv(doc.OpenAPI))))
		} else {
			// Validate webhook structure (webhooks are PathItems like paths)
			p.validateOAS3Webhooks(errs, doc.Webhooks, version)
		}
	}
}

func (p *Parser) validateOAS3Info(errs *structureErrorList, info *Info, version string) {
	if info == nil {
		errs.add(atField("info", fmt.Errorf("oas %s: missing required root field 'info': Info object is required per spec (https://spec.openapis.org/oas/v3.0.0.html#info-object)", qv(version))))
	} else {
		if info.Title == "" {
			errs.add(atField("info.title", fmt.Errorf("oas %s: missing required field 'info.title': Info object must have a title per spec", qv(version))))
		}
		if info.Version == "" {
			errs.add(atField("info.version", fmt.Errorf("oas %s: missing required field 'info.version': Info object must have a version string per spec", qv(version))))
		}
	}
}

func (p *Parser) validateOAS3PathsRequirement(errs *structureErrorList, doc *OAS3Document, version string) {
	if versionInRangeExclusive(doc.OpenAPI, oas300, oas310) {
		if doc.Paths == nil {
			errs.add(atField("paths", fmt.Errorf("oas %s: missing required root field 'paths': Paths object is required in OAS 3.0.x (https://spec.openapis.org/oas/v3.0.0.html#paths-object)", qv(version))))
		}
	} else if versionInRangeExclusive(doc.OpenAPI, oas310, "") {
		// OAS 3.1+ relaxed the 3.0 requirement into a three-way choice. The
		// root `anyOf` lists `paths`, `components` and `webhooks` — identical
		// in 3.1, 3.2 and 3.3 — so a document carrying only reusable
		// components and no operations at all is valid.
		//
		// The test is presence, not content: `anyOf: [required: webhooks]` is
		// satisfied by `webhooks: {}`, so an empty-but-present map counts.
		// The parser preserves that distinction — an absent field decodes to a
		// nil map, a `{}` one to a non-nil empty map — so compare against nil,
		// never len().
		if doc.Paths == nil && doc.Webhooks == nil && doc.Components == nil {
			errs.add(fmt.Errorf("oas %s: document must have at least one of 'paths', 'components' or 'webhooks' (https://spec.openapis.org/oas/v3.1.0.html#openapi-object)", qv(version)))
		}
	}
}

func (p *Parser) validateOAS3Paths(errs *structureErrorList, paths map[string]*PathItem, version string) {
	operationIDs := make(map[string]docpath.Route)

	for _, pathPattern := range maputil.SortedKeys(paths) {
		pathItem := paths[pathPattern]
		if pathItem == nil {
			continue
		}

		// Validate path pattern
		at := docpath.Route{}.Child("paths", pathPattern)
		if pathPattern != "" && pathPattern[0] != '/' {
			errs.addAt(fieldFault(StructurePathPattern, at), "oas %s: invalid path pattern 'paths.%s': path must begin with '/'", qv(version), qp(pathPattern))
		}

		// Check all operations in this path
		p.validateOAS3PathItem(errs, pathItem, at, operationIDs, version)
	}
}

// validateOAS3PathItem checks the operations of one path item. prefix is where
// the path item sits in the document, "paths./pets" or "webhooks.hook".
func (p *Parser) validateOAS3PathItem(errs *structureErrorList, pathItem *PathItem, prefix docpath.Route, operationIDs map[string]docpath.Route, version string) {
	oasVersion, _ := ParseVersion(version)
	operations := GetOperations(pathItem, oasVersion)

	for _, method := range maputil.SortedKeys(operations) {
		op := operations[method]
		if op == nil {
			continue
		}

		p.validateOAS3Operation(errs, op, docpath.OperationAt(prefix, pathItem.AdditionalOperations, method, op), operationIDs, version)
	}
}

func (p *Parser) validateOAS3Operation(errs *structureErrorList, op *Operation, opPath docpath.Route, operationIDs map[string]docpath.Route, version string) {

	// Validate operationId uniqueness
	if op.OperationID != "" {
		if existingPath, exists := operationIDs[op.OperationID]; exists {
			errs.addAt(objectFault(StructureDuplicateOperationID, opPath), "oas %s: duplicate operationId '%s' at '%s': previously defined at '%s' (operationIds must be unique across all operations)",
				qv(version), qv(op.OperationID), opPath.Quoted(), existingPath.Quoted())
		} else {
			operationIDs[op.OperationID] = opPath
		}
	}

	// `responses` is REQUIRED on an Operation in OAS 2.0 and 3.0, and was
	// relaxed to optional in 3.1. The 3.1+ `$defs.operation` carries no
	// `required:` clause, and the prose drops the **REQUIRED** marker from the
	// field's row — which, per its own preamble, means OPTIONAL.
	if op.Responses == nil {
		if versionInRangeExclusive(version, oas300, oas310) {
			errs.addAt(fieldFault(StructureMissingResponses, opPath.Field("responses")), "oas %s: missing required field '%s.responses': Operation must have a responses object (https://spec.openapis.org/oas/v3.0.0.html#operation-object)", qv(version), opPath.Quoted())
		}
	} else {
		if op.Responses.IsEmpty() {
			errs.addAt(objectFault(StructureEmptyResponses, opPath.Field("responses")), "oas %s: invalid '%s.responses': Responses Object must contain at least one response code (a status code, a range such as 2XX, or default)", qv(version), opPath.Quoted())
		}
		// Validate status codes in responses. Every decode path keeps a key it
		// cannot use rather than refusing the document (#449), so this loop is
		// what reports one whichever decoder ran. Every 3.x version defines the
		// wildcard ranges, so both forms are accepted here.
		for _, code := range maputil.SortedKeys(op.Responses.Codes) {
			if !httputil.IsStatusCode(code) {
				errs.addAt(objectFault(StructureStatusCode, opPath.Field("responses")), "oas %s: invalid status code '%s' in '%s.responses': must be a valid HTTP status code (e.g., \"200\", \"404\") or wildcard pattern (e.g., \"2XX\")", qv(version), qv(code), opPath.Quoted())
			}
		}
	}

	// Validate parameters
	for i, param := range op.Parameters {
		if param == nil {
			continue
		}
		p.validateOAS3Parameter(errs, param, opPath, i, version)
	}

	// Validate requestBody if present (skip if it's a $ref)
	if op.RequestBody != nil && op.RequestBody.Ref == "" {
		if len(op.RequestBody.Content) == 0 {
			rbPath := opPath.Field("requestBody")
			errs.addAt(emptyFieldOf(StructureRequestBodyContent, rbPath, "content"), "oas %s: missing required field '%s.content': RequestBody must have at least one media type", qv(version), rbPath.Quoted())
		}
	}
}

func (p *Parser) validateOAS3Parameter(errs *structureErrorList, param *Parameter, opPath docpath.Route, index int, version string) {
	paramPath := opPath.At("parameters", index)

	// Skip validation for $ref parameters - they reference definitions elsewhere
	if param.Ref != "" {
		return
	}

	if param.Name == "" {
		errs.addAt(fieldOf(StructureParameterName, paramPath, "name"), "oas %s: missing required field '%s.name': Parameter must have a name", qv(version), paramPath.Quoted())
	}
	if param.In == "" {
		errs.addAt(fieldOf(StructureParameterIn, paramPath, "in"), "oas %s: missing required field '%s.in': Parameter must specify location (query, header, path, cookie)", qv(version), paramPath.Quoted())
	} else {
		validLocations := map[string]bool{
			ParamInQuery:  true,
			ParamInHeader: true,
			ParamInPath:   true,
			ParamInCookie: true,
		}
		// "querystring" is OAS 3.2+ only. Gated here rather than accepted
		// unconditionally so a 3.0 or 3.1 document using it is still rejected;
		// the constraints that come with it (content required, at most one, no
		// sibling in: query) are the validator's, not the parser's.
		locations := "query, header, path, or cookie"
		if v, ok := ParseVersion(version); ok && v >= OASVersion320 {
			validLocations[ParamInQueryString] = true
			locations = "query, querystring, header, path, or cookie"
		}
		if !validLocations[param.In] {
			errs.addAt(fieldOf(StructureParameterIn, paramPath, "in"), "oas %s: invalid value for '%s.in': \"%s\" is not a valid parameter location (must be %s)", qv(version), paramPath.Quoted(), qv(param.In), locations)
		}
	}

	// Path parameters must be required
	if param.In == ParamInPath && !param.Required {
		errs.addAt(fieldOf(StructureParameterRequired, paramPath, "required"), "oas %s: invalid parameter '%s': path parameters must have 'required: true' per spec", qv(version), paramPath.Quoted())
	}
}

// validateOAS3Webhooks validates webhooks structure (OAS 3.1+)
// Webhooks are similar to paths - they map webhook names to PathItems
func (p *Parser) validateOAS3Webhooks(errs *structureErrorList, webhooks map[string]*PathItem, version string) {
	operationIDs := make(map[string]docpath.Route)

	for _, webhookName := range maputil.SortedKeys(webhooks) {
		pathItem := webhooks[webhookName]
		if pathItem == nil {
			continue
		}

		// Validate each webhook's operations
		// Note: webhook names don't have the same path pattern requirements as paths
		// (they don't need to start with '/')
		p.validateOAS3PathItem(errs, pathItem, docpath.Route{}.Child("webhooks", webhookName), operationIDs, version)
	}
}

// joinedErrors returns the errors err was built from by errors.Join, or err
// itself when it is a single error.
func joinedErrors(err error) []error {
	if multi, ok := err.(interface{ Unwrap() []error }); ok {
		return multi.Unwrap()
	}
	return []error{err}
}
