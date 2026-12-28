package converter

import (
	"fmt"
	"hash/maphash"
	"slices"
	"time"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/httputil"
	"github.com/erraggy/oastools/internal/issuecap"
	"github.com/erraggy/oastools/internal/issues"
	"github.com/erraggy/oastools/internal/options"
	"github.com/erraggy/oastools/internal/paramutil"
	"github.com/erraggy/oastools/internal/parseerrors"
	"github.com/erraggy/oastools/internal/severity"
	"github.com/erraggy/oastools/overlay"
	"github.com/erraggy/oastools/parser"
)

// Severity indicates the severity level of a conversion issue
type Severity = severity.Severity

const (
	// SeverityInfo indicates informational messages about conversion choices
	SeverityInfo = severity.SeverityInfo
	// SeverityWarning indicates lossy conversions or best-effort transformations
	SeverityWarning = severity.SeverityWarning
	// SeverityError indicates validation errors
	SeverityError = severity.SeverityError
	// SeverityCritical indicates features that cannot be converted (data loss)
	SeverityCritical = severity.SeverityCritical
)

const (
	mediaTypeJSON   = httputil.MediaTypeJSON
	schemeHTTPS     = "https"
	paramInFormData = "formData"
	// typeFile is the OAS 2.0 type of a file, sent by a formData parameter or
	// returned by a response.
	typeFile = "file"
	// formatBinary is the format OAS 3.0 gives a binary file.
	formatBinary    = "binary"
	schemaTypeArray = "array"
	// The two media types OAS 2.0 describes with formData parameters.
	mediaTypeURLEncoded    = "application/x-www-form-urlencoded"
	mediaTypeMultipartForm = "multipart/form-data"
	securityTypeOAuth2     = "oauth2"
	securityTypeHTTP       = "http"
	securityTypeAPIKey     = "apiKey"
	securityTypeMutualTLS  = "mutualTLS"
)

// OAuth flow names. The two versions agree on implicit and password and rename
// the other two, which is the mapping convertSecuritySchemes implements.
// https://spec.openapis.org/oas/v3.2.0.html#oauth-flows-object
const (
	// Spelled the same in both versions.
	oauthFlowImplicit = "implicit"
	oauthFlowPassword = "password"

	// OAS 2.0 spellings of the remaining two.
	oas2FlowApplication = "application"
	oas2FlowAccessCode  = "accessCode"

	// OAS 3.x spellings of the same two, plus the flow 3.2 added.
	oas3FlowClientCredentials   = "clientCredentials"
	oas3FlowAuthorizationCode   = "authorizationCode"
	oas3FlowDeviceAuthorization = "deviceAuthorization"
)

// ConversionIssue represents a single conversion issue or limitation
type ConversionIssue = issues.Issue

// ConversionResult contains the results of converting an OpenAPI specification
type ConversionResult struct {
	// Document contains the converted document (*parser.OAS2Document or *parser.OAS3Document)
	Document any
	// SourceVersion is the detected source OAS version string
	SourceVersion string
	// SourceOASVersion is the enumerated source OAS version
	SourceOASVersion parser.OASVersion
	// SourceFormat is the format of the source file (JSON or YAML)
	SourceFormat parser.SourceFormat
	// TargetVersion is the target OAS version string
	TargetVersion string
	// TargetOASVersion is the enumerated target OAS version
	TargetOASVersion parser.OASVersion
	// Issues contains the conversion issues, sorted by path and then message,
	// with list entries in index order. It holds the first ones in that order
	// within the run's limits, except that info messages IncludeInfo did not ask
	// for give way to the others (see Converter.MaxIssues)
	Issues []ConversionIssue
	// OmittedIssues is how many issues were found and not kept in Issues, since
	// the run's limits were reached. The counts below include them
	OmittedIssues int `json:",omitempty" yaml:",omitempty"`
	// InfoCount is the total number of info messages found, listed or not
	InfoCount int
	// WarningCount is the total number of warnings found, listed or not
	WarningCount int
	// CriticalCount is the total number of critical issues found, listed or not
	CriticalCount int
	// Success is true if conversion completed without critical issues, listed or
	// not
	Success bool
	// LoadTime is the time taken to load the source data
	LoadTime time.Duration
	// SourceSize is the size of the source data in bytes
	SourceSize int64
	// Stats contains statistical information about the source document
	Stats parser.DocumentStats
}

// HasCriticalIssues returns true if there are any critical issues
func (r *ConversionResult) HasCriticalIssues() bool {
	return r.CriticalCount > 0
}

// HasWarnings returns true if there are any warnings
func (r *ConversionResult) HasWarnings() bool {
	return r.WarningCount > 0
}

// ToParseResult converts the ConversionResult to a ParseResult for use with
// other packages like validator, fixer, and differ.
// Uses the target version (post-conversion) for version fields.
// The returned ParseResult has Document populated but Data is nil
// (consumers use Document, not Data).
// Conversion issues are formatted with severity prefix for filtering:
// "[critical] ✗ path: message", "[warning] ⚠ path: message", etc.
// Issues that were counted and not kept (see OmittedIssues) are described by one
// more warning after them, prefixed with the highest severity among them.
func (r *ConversionResult) ToParseResult() *parser.ParseResult {
	// Convert issues to warnings with severity prefix for filtering
	warnings := make([]string, 0, len(r.Issues)+min(r.OmittedIssues, 1))
	for _, issue := range r.Issues {
		// Prepend severity label for programmatic filtering (e.g., grep for "[critical]")
		warnings = append(warnings, "["+issue.Severity.String()+"] "+issue.String())
	}
	if r.OmittedIssues > 0 {
		warnings = append(warnings, r.omittedSummary())
	}

	return &parser.ParseResult{
		SourcePath:   "converter",
		SourceFormat: r.SourceFormat,
		Version:      r.TargetVersion,
		OASVersion:   r.TargetOASVersion,
		Document:     r.Document,
		Errors:       make([]error, 0),
		Warnings:     warnings,
		LoadTime:     r.LoadTime,
		SourceSize:   r.SourceSize,
		Stats:        r.Stats,
	}
}

// Converter handles OpenAPI specification version conversion.
//
// A Converter keeps state for the conversion in progress, so one value must not
// run conversions from several goroutines at once.
type Converter struct {
	// StrictMode causes conversion to fail on any issues (even warnings)
	StrictMode bool
	// IncludeInfo determines whether to include informational messages
	IncludeInfo bool
	// UserAgent is the User-Agent string used when fetching URLs
	// Defaults to "oastools" if not set
	UserAgent string
	// SourceMap provides source location lookup for conversion issues.
	// When set, issues will include Line, Column, and File information.
	SourceMap *parser.SourceMap
	// ApplyExtensionsBesideRef reads x-nullable, x-write-only and x-deprecated
	// written beside a $ref in an OAS 2.0 document as applying, as go-swagger
	// writes and reads them, so they are converted as they are anywhere else.
	// OAS 2.0 ignores every keyword beside a $ref, so by default (false) they are
	// left as written, with a warning. Beside a $ref with none of the three true,
	// the setting changes nothing. The form the builder writes,
	// `allOf: [{$ref}]` beside the extension, converts either way.
	ApplyExtensionsBesideRef bool
	// MaxIssues is the most issues a result keeps. The author of a document
	// chooses how many issues it has, so a result keeps the first ones in its
	// order and counts the rest (ConversionResult.OmittedIssues). Zero is the
	// default, issuecap.DefaultMax (100,000), and a negative number is no limit.
	//
	// A failed strict conversion returns its info messages though IncludeInfo is
	// false. There they take only the room the warnings and critical issues leave,
	// so an info message is listed only where every one of those is.
	MaxIssues int
	// MaxIssueBytes is about how much text (paths, messages and contexts) the
	// issues of a result may hold, since the document's author also chooses how
	// long a path is. The issue that reaches it is the last one kept, whatever
	// MaxIssues. Zero is the default, issuecap.DefaultMaxBytes (64 MiB), and a
	// negative number is no limit. The limit counts the text as held, not as an
	// encoder escapes it: JSON can write one byte of it as six.
	MaxIssueBytes int

	// MaxOutputBytes is about how large a converted document may be. Where the
	// target version has no way to refer to something, such as a component header
	// in OAS 2.0, each use of it is written out, so the author of a document
	// chooses how many times the output holds it. A conversion counts the size of
	// the source, when the parse result gives it, and what each copy writes: its
	// text, and the memory its objects, lists and maps take, which is over 800
	// bytes for a schema however little it says. One that comes to more is refused
	// with an [oaserrors.ResourceLimitError], and so is a source over the limit
	// that is of the target version already and would be returned as it is. Zero is the default, the largest of
	// 64 MiB, 32 times the size of the source, and 8 times the size of the document
	// as it is held, which resolving $refs makes larger than its source. The last
	// is at most 768 times the size of the source, so it adds nothing where the
	// parse result does not give that. A negative number is no limit.
	//
	// It limits the conversion, not a post-conversion overlay, which is applied to
	// the converted document afterwards and may add any amount to it.
	MaxOutputBytes int

	conversion
}

// conversion is what a Converter holds of the conversion in progress. It is empty
// between conversions: convertParsed starts one with the zero value and leaves it
// behind however the conversion ends, so nothing of one document is there for the
// next, and a field added here needs no reset of its own.
type conversion struct {
	// output counts what the conversion in progress writes against its limit.
	output outputBudget
	// refRewriter is what oas2RefRewriter or oas3RefRewriter returned for the
	// conversion in progress.
	refRewriter refRewriter
	// texts holds what oneText made of each long text in the conversion in
	// progress.
	texts map[madeText]string
	// issues keeps the issues of the conversion in progress within its limits.
	issues issuecap.Keeper[ConversionIssue]
	// leaveOutInfo is whether an info message of the conversion in progress is
	// neither kept nor counted.
	leaveOutInfo bool
	// unreported holds, while the schema of an inline declaration is walked, the
	// flags met reading it that no issue has reported yet, nil for none.
	unreported *unreportedFlags
	// made holds the schemas made for the inline declaration in conversion.
	made madeSchemas
	// declared copies the inline declarations of the conversion in progress.
	declared declaredCopier
	// captured is given each issue added while it is set, in place of the result.
	captured func(docpath.Route, ConversionIssue)
	// held holds the issues of a pass that goes backwards, nil outside one.
	held *heldIssues
	// latestAt and latestPath are the place of the latest issue whose path was
	// written, and that path.
	latestAt   docpath.Route
	latestPath string
	// sourceHeaders holds OAS 3.x component headers during 3.0-to-2.0 conversion
	sourceHeaders map[string]*parser.Header

	// sourceSchemas holds the OAS 3.x component schemas during a conversion from
	// OAS 3.x, for the declarations that OAS 2.0 needs written inline and for what a
	// $ref says about null.
	sourceSchemas map[string]*parser.Schema
	// schemaEnds is where each chain of $refs through sourceSchemas followed so
	// far ends.
	schemaEnds chainEnds[parser.Schema]
	// refusesNull is what componentRefusesNull answered for each of sourceSchemas
	// asked about so far.
	refusesNull map[*parser.Schema]bool
	// documentDialect is the jsonSchemaDialect of the document in conversion, ""
	// where it names none.
	documentDialect string
	// source is the document in conversion, with its deep $refs marked.
	source any
	// refNaming is whether every $ref of source is one whose target the
	// converter knows, once everyRefKnown has been asked.
	refNaming refNaming
	// renames holds the component renames of the OAS 2.0 to 3.x conversion in
	// progress, nil outside one.
	renames *componentRenames
	// rootConsumesUsed records that an operation of the OAS 2.0 conversion in
	// progress took the document's consumes list for a request body.
	rootConsumesUsed bool
	// rootBodyTypes is the mediaTypeSet of that list, and rootFormTypes the media
	// types a form takes from it, each nil until an operation asks.
	rootBodyTypes, rootFormTypes []string
	// schemeTexts holds what schemeServers wrote for each scheme of the OAS 2.0
	// conversion in progress, which has one host and one basePath.
	schemeTexts map[string]serverText
	// rootConsumes and rootProduces gather what the document written by the OAS
	// 3.x to 2.0 conversion in progress lists as its consumes and produces.
	rootConsumes, rootProduces mediaTypeNames
	// moved is the deep $refs of the conversion in progress, nil when it has
	// none.
	moved *movedRefs
	// reportedMedia holds the request body media types whose OAS 3.2 fields the
	// conversion to OAS 2.0 in progress has reported as dropped, each with the
	// places it was reported at. The place, since one built in Go may be shared
	// with a site whose fields are not reported that way; the object, since a
	// written path does not mark where each key ends, so two media types at
	// different places can be written the same.
	reportedMedia map[*parser.MediaType]reportedPlaces
	// deep reads what the deep $refs of the conversion in progress name, nil when
	// it has none.
	deep *deepTargets
	// refs2 follows the parameter references of the OAS 2.0 to 3.x conversion
	// in progress.
	refs2 oas2Refs
	// params3, paramEnds, sourceRequestBodies and bodyDefs follow the parameter
	// and request body references of the OAS 3.x to 2.0 conversion in progress.
	// bodyDefs is keyed by the components.requestBodies name.
	params3             paramutil.Resolver
	paramEnds           chainEnds[parser.Parameter]
	sourceRequestBodies map[string]*parser.RequestBody
	bodyDefs            map[string]requestBodyDef
	// securityDefinitions holds the security definitions the OAS 3.x to 2.0
	// conversion in progress wrote, which each security requirement is read
	// against.
	securityDefinitions map[string]*parser.SecurityScheme
	// sourceSecuritySchemes holds the OAS 3.x component security schemes during
	// the 3.x to 2.0 conversion, which a security requirement name written as
	// a URI is looked up in.
	sourceSecuritySchemes map[string]*parser.SecurityScheme
}

// New creates a new Converter instance with default settings
func New() *Converter {
	return &Converter{
		StrictMode:  false,
		IncludeInfo: true,
	}
}

// Option is a function that configures a conversion operation
type Option func(*convertConfig) error

// convertConfig holds configuration for a conversion operation
type convertConfig struct {
	// Input source (exactly one must be set)
	filePath *string
	parsed   *parser.ParseResult

	// Target version (required)
	targetVersion string

	// Configuration options
	strictMode               bool
	includeInfo              bool
	userAgent                string
	applyExtensionsBesideRef bool
	maxIssues                int
	maxIssueBytes            int
	maxOutputBytes           int

	// Source map for line/column tracking
	sourceMap *parser.SourceMap

	// Overlay integration options
	preConversionOverlay      *overlay.Overlay // Applied before conversion
	preConversionOverlayFile  *string          // File path for pre-conversion overlay
	postConversionOverlay     *overlay.Overlay // Applied after conversion
	postConversionOverlayFile *string          // File path for post-conversion overlay
}

// ConvertWithOptions converts an OpenAPI specification using functional options.
// This provides a flexible, extensible API that combines input source selection
// and configuration in a single function call.
//
// When overlay options are provided, the conversion process follows these steps:
//  1. Parse the source specification
//  2. Apply pre-conversion overlay (if specified)
//  3. Perform the version conversion
//  4. Apply post-conversion overlay (if specified)
//
// Example:
//
//	result, err := converter.ConvertWithOptions(
//	    converter.WithFilePath("swagger.yaml"),
//	    converter.WithTargetVersion("3.0.3"),
//	    converter.WithStrictMode(true),
//	    converter.WithPostConversionOverlayFile("enhance-v3.yaml"),
//	)
func ConvertWithOptions(opts ...Option) (*ConversionResult, error) {
	cfg, err := applyOptions(opts...)
	if err != nil {
		return nil, fmt.Errorf("converter: invalid options: %w", err)
	}

	c := &Converter{
		StrictMode:  cfg.strictMode,
		IncludeInfo: cfg.includeInfo,
		UserAgent:   cfg.userAgent,
		SourceMap:   cfg.sourceMap,

		ApplyExtensionsBesideRef: cfg.applyExtensionsBesideRef,

		MaxIssues:     cfg.maxIssues,
		MaxIssueBytes: cfg.maxIssueBytes,

		MaxOutputBytes: cfg.maxOutputBytes,
	}

	// Check if any overlays are configured
	hasOverlays := cfg.preConversionOverlay != nil ||
		cfg.preConversionOverlayFile != nil ||
		cfg.postConversionOverlay != nil ||
		cfg.postConversionOverlayFile != nil

	// Fast path: no overlays configured, use original logic
	// Parsed input is checked first as it's the preferred high-performance path
	if !hasOverlays {
		if cfg.parsed != nil {
			return c.ConvertParsed(*cfg.parsed, cfg.targetVersion)
		}
		return c.Convert(*cfg.filePath, cfg.targetVersion)
	}

	// Slow path: overlays require us to parse, transform, convert, transform
	return convertWithOverlays(c, cfg)
}

// convertWithOverlays handles conversion with overlay processing
func convertWithOverlays(c *Converter, cfg *convertConfig) (*ConversionResult, error) {
	// Step 1: Parse overlay files if specified
	preOverlay, err := overlay.ParseOverlaySingle(cfg.preConversionOverlay, cfg.preConversionOverlayFile)
	if err != nil {
		return nil, fmt.Errorf("converter: pre-conversion overlay: %w", err)
	}

	postOverlay, err := overlay.ParseOverlaySingle(cfg.postConversionOverlay, cfg.postConversionOverlayFile)
	if err != nil {
		return nil, fmt.Errorf("converter: post-conversion overlay: %w", err)
	}

	// Step 2: Parse the source specification
	var parsed *parser.ParseResult
	if cfg.filePath != nil {
		p := parser.New()
		p.UserAgent = c.UserAgent
		parsed, err = p.Parse(*cfg.filePath)
		if err != nil {
			return nil, fmt.Errorf("converter: failed to parse source: %w", err)
		}
	} else {
		parsed = cfg.parsed
	}

	// Step 3: Apply pre-conversion overlay
	if preOverlay != nil {
		applier := overlay.NewApplier()
		result, err := applier.ApplyParsed(parsed, preOverlay)
		if err != nil {
			return nil, fmt.Errorf("converter: applying pre-conversion overlay: %w", err)
		}
		// Re-parse to restore typed document
		reparsed, err := overlay.ReparseDocument(parsed, result.Document)
		if err != nil {
			return nil, err
		}
		parsed = reparsed
	}

	// Step 4: Perform the conversion
	convResult, err := c.ConvertParsed(*parsed, cfg.targetVersion)
	if err != nil {
		return nil, err
	}

	// Step 5: Apply post-conversion overlay
	if postOverlay != nil {
		applier := overlay.NewApplier()
		postResult, err := applier.ApplyParsed(&parser.ParseResult{
			Document:     convResult.Document,
			SourceFormat: convResult.SourceFormat,
		}, postOverlay)
		if err != nil {
			return nil, fmt.Errorf("converter: applying post-conversion overlay: %w", err)
		}
		convResult.Document = postResult.Document
	}

	return convResult, nil
}

// applyOptions applies option functions and validates configuration
func applyOptions(opts ...Option) (*convertConfig, error) {
	cfg := &convertConfig{
		// Set defaults to match existing behavior
		strictMode:  false,
		includeInfo: true,
		userAgent:   "",
	}

	for _, opt := range opts {
		if err := opt(cfg); err != nil {
			return nil, err
		}
	}

	// Validate exactly one input source is specified
	if err := options.ValidateSingleInputSource(
		"must specify an input source (use WithFilePath or WithParsed)",
		"must specify exactly one input source",
		cfg.filePath != nil, cfg.parsed != nil,
	); err != nil {
		return nil, err
	}

	// Validate target version is specified
	if cfg.targetVersion == "" {
		return nil, fmt.Errorf("must specify a target version (use WithTargetVersion)")
	}

	return cfg, nil
}

// WithFilePath specifies a file path or URL as the input source
func WithFilePath(path string) Option {
	return func(cfg *convertConfig) error {
		cfg.filePath = &path
		return nil
	}
}

// WithParsed specifies a parsed ParseResult as the input source
func WithParsed(result parser.ParseResult) Option {
	return func(cfg *convertConfig) error {
		cfg.parsed = &result
		return nil
	}
}

// WithTargetVersion specifies the target OAS version for conversion
// Required option - must be one of: "2.0", "3.0.0", "3.0.1", "3.0.2", "3.0.3", "3.1.0", etc.
func WithTargetVersion(version string) Option {
	return func(cfg *convertConfig) error {
		if version == "" {
			return fmt.Errorf("target version cannot be empty")
		}
		cfg.targetVersion = version
		return nil
	}
}

// WithStrictMode enables or disables strict mode (fail on any issues)
// Default: false
func WithStrictMode(enabled bool) Option {
	return func(cfg *convertConfig) error {
		cfg.strictMode = enabled
		return nil
	}
}

// WithIncludeInfo enables or disables informational messages
// Default: true
func WithIncludeInfo(enabled bool) Option {
	return func(cfg *convertConfig) error {
		cfg.includeInfo = enabled
		return nil
	}
}

// WithApplyExtensionsBesideRef reads x-nullable, x-write-only and x-deprecated
// written beside a $ref in an OAS 2.0 document as applying, as go-swagger does.
// See [Converter.ApplyExtensionsBesideRef].
// Default: false
func WithApplyExtensionsBesideRef(enabled bool) Option {
	return func(cfg *convertConfig) error {
		cfg.applyExtensionsBesideRef = enabled
		return nil
	}
}

// WithMaxIssues sets the most issues the result keeps (see
// [Converter.MaxIssues]). The rest are counted in the result's OmittedIssues.
// Default: 0, which is 100,000. A negative number is no limit.
func WithMaxIssues(count int) Option {
	return func(cfg *convertConfig) error {
		cfg.maxIssues = count
		return nil
	}
}

// WithMaxIssueBytes sets about how much text the issues the result keeps may
// hold (see [Converter.MaxIssueBytes]).
// Default: 0, which is 64 MiB. A negative number is no limit.
func WithMaxIssueBytes(bytes int) Option {
	return func(cfg *convertConfig) error {
		cfg.maxIssueBytes = bytes
		return nil
	}
}

// WithMaxOutputBytes sets about how large the converted document may be (see
// [Converter.MaxOutputBytes]). A conversion that comes to more is refused with an
// error that matches [oaserrors.ErrResourceLimit].
// Default: 0, which is the largest of 64 MiB, 32 times the size of the source,
// and 8 times the size of the document as it is held, the last being at most 768
// times the size of the source. A negative number is no limit.
//
// What a post-conversion overlay adds is not held to it.
func WithMaxOutputBytes(bytes int) Option {
	return func(cfg *convertConfig) error {
		cfg.maxOutputBytes = bytes
		return nil
	}
}

// WithUserAgent sets the User-Agent string for HTTP requests
// Default: "" (uses parser default)
func WithUserAgent(ua string) Option {
	return func(cfg *convertConfig) error {
		cfg.userAgent = ua
		return nil
	}
}

// WithSourceMap provides a SourceMap for populating line/column information
// in conversion issues. When set, issues will include source location details
// that enable IDE-friendly error reporting.
func WithSourceMap(sm *parser.SourceMap) Option {
	return func(cfg *convertConfig) error {
		cfg.sourceMap = sm
		return nil
	}
}

// Convert converts an OpenAPI specification file to a target version
func (c *Converter) Convert(specPath string, targetVersion string) (*ConversionResult, error) {
	// Create parser and set UserAgent if specified
	p := parser.New()
	if c.UserAgent != "" {
		p.UserAgent = c.UserAgent
	}

	// Parse the source document
	parseResult, err := p.Parse(specPath)
	if err != nil {
		return nil, fmt.Errorf("converter: failed to parse specification: %w", err)
	}

	return c.ConvertParsed(*parseResult, targetVersion)
}

// ConvertParsed converts an already-parsed OpenAPI specification to a target version.
//
// A document the parser reported errors for is refused, since converting it
// would describe a source the converter could not read in full. So is one built
// with a cycle, or with path items shared without bound, which could not be
// copied, and one whose conversion would write more than MaxOutputBytes. Every
// entry point reaches these checks, including Convert.
func (c *Converter) ConvertParsed(parseResult parser.ParseResult, targetVersionStr string) (*ConversionResult, error) {
	return c.convertParsed(&parseResult, targetVersionStr)
}

// convertParsed is ConvertParsed, for a parse result it may change. It takes a
// pointer because it recovers: beside a recover, a large struct passed by value
// whose address is taken can make the garbage collector end the process.
func (c *Converter) convertParsed(parseResult *parser.ParseResult, targetVersionStr string) (converted *ConversionResult, err error) {
	// Parse target version
	targetVersion, ok := parser.ParseVersion(targetVersionStr)
	if !ok {
		return nil, fmt.Errorf("converter: invalid target version: %s", targetVersionStr)
	}

	if len(parseResult.Errors) > 0 {
		return nil, fmt.Errorf("converter: source document has %d parse error(s), cannot convert", parseerrors.Count(parseResult.Errors))
	}

	// Initialize result
	result := &ConversionResult{
		SourceVersion:    parseResult.Version,
		SourceOASVersion: parseResult.OASVersion,
		SourceFormat:     parseResult.SourceFormat,
		TargetVersion:    targetVersionStr,
		TargetOASVersion: targetVersion,
		Issues:           make([]ConversionIssue, 0),
		LoadTime:         parseResult.LoadTime,
		SourceSize:       parseResult.SourceSize,
		Stats:            parseResult.Stats,
	}

	c.conversion = conversion{issues: c.newKeeper()}
	c.output = outputBudget{max: maxOutput(c.MaxOutputBytes, parseResult.SourceSize), source: parseResult.SourceSize}
	defer func() {
		c.conversion = conversion{}
		if reached := recover(); reached != nil {
			converted, err = nil, outputRefusal(reached)
		}
	}()
	// Whatever the versions, so that a document is held to the limit alike.
	c.output.addSource()

	// Check if conversion is needed
	if parseResult.OASVersion == targetVersion {
		// No conversion needed, just copy the document
		result.Document = parseResult.Document
		result.Success = true
		c.addIssue(result, atDocument, fmt.Sprintf("Source and target versions are the same (%s), no conversion needed", targetVersionStr), SeverityInfo)
		c.finishIssues(result)
		return result, nil
	}

	// A failed strict conversion returns its info messages whatever IncludeInfo
	// says, so in strict mode they are left out once it has passed.
	c.leaveOutInfo = !c.IncludeInfo && !c.StrictMode

	moved, endless := markDeepRefs(parseResult, targetVersion)
	if endless {
		// A conversion copies what it keeps, which would not end.
		return nil, fmt.Errorf("converter: source document holds a cycle, or shares path items without bound, cannot convert")
	}
	c.moved = moved
	c.source = parseResult.Document
	if c.MaxOutputBytes == 0 {
		c.output.held = parseResult.Document
	}

	if doc, ok := parseResult.OAS3Document(); ok {
		c.documentDialect = doc.JSONSchemaDialect
	}

	// Determine conversion direction
	sourceIsOAS2 := parseResult.OASVersion == parser.OASVersion20
	targetIsOAS2 := targetVersion == parser.OASVersion20

	switch {
	case sourceIsOAS2 && !targetIsOAS2:
		// OAS 2.0 → OAS 3.x
		err = c.convertOAS2ToOAS3(parseResult, targetVersion, result)
	case !sourceIsOAS2 && targetIsOAS2:
		// OAS 3.x → OAS 2.0
		err = c.convertOAS3ToOAS2(parseResult, result)
	default:
		// OAS 3.x → OAS 3.y (version update)
		// Note: all other cases handled above (OAS 2.0↔3.x, same version handled earlier)
		err = c.convertOAS3ToOAS3(parseResult, targetVersion, result)
	}

	if err != nil {
		return nil, err
	}

	if c.moved != nil {
		c.restoreDeepRefs(c.moved, result)
	}
	if sourceIsOAS2 != targetIsOAS2 {
		c.checkLocalPathItemRefs(result)
	}
	c.finishIssues(result)
	result.Success = result.CriticalCount == 0

	// In strict mode, fail on any issues
	if c.StrictMode && (result.CriticalCount > 0 || result.WarningCount > 0) {
		return result, fmt.Errorf("conversion failed in strict mode: %d critical issue(s), %d warning(s)",
			result.CriticalCount, result.WarningCount)
	}

	if c.StrictMode && !c.IncludeInfo {
		// Info messages are all a strict conversion that passed has.
		result.Issues, result.OmittedIssues, result.InfoCount = make([]ConversionIssue, 0), 0, 0
	}

	return result, nil
}

// atDocument is where a conversion to the version of the source reports, and
// atOpenAPI where every other one between OAS 3.x versions does.
var (
	atDocument = docpath.RouteOf("document")
	atOpenAPI  = docpath.RouteOf("openapi")
)

// convertOAS3ToOAS3 handles version updates within OAS 3.x (e.g., 3.0.3 → 3.1.0)
func (c *Converter) convertOAS3ToOAS3(parseResult *parser.ParseResult, targetVersion parser.OASVersion, result *ConversionResult) error {
	// For OAS 3.x to 3.y conversions, we primarily just update the version string
	doc, ok := parseResult.OAS3Document()
	if !ok {
		return fmt.Errorf("converter: source document is not an OAS3Document")
	}

	// Create a deep copy of the document
	converted := doc.DeepCopy()

	// Update the version string
	converted.OpenAPI = result.TargetVersion
	converted.OASVersion = targetVersion

	result.Document = converted

	// Add informational message about version update
	c.addInfoWithContext(result, atOpenAPI, fmt.Sprintf("Updated version from %s to %s", quoted(parseResult.Version), result.TargetVersion), "OAS 3.x versions are generally compatible, but verify features are supported")

	c.dropOAS31InfoFields(converted.Info, targetVersion, result)

	// OAS 3.0 requires `paths`, which 3.1 made optional, so a source that
	// leaves it out gains an empty Paths Object (#519).
	if targetVersion < parser.OASVersion310 && converted.Paths == nil {
		converted.Paths = parser.Paths{}
		c.addInfoWithContext(result, docpath.RouteOf("paths"), "Added an empty paths object", "OAS 3.0 requires the paths field, which the source leaves out")
	}

	// OAS 3.0 has no webhooks field. An empty one holds nothing, so it is cleared
	// without an issue; a populated one is carried across (#565).
	if targetVersion < parser.OASVersion310 && len(converted.Webhooks) == 0 {
		converted.Webhooks = nil
	}

	if lacksRequiredResponses(parseResult.OASVersion, targetVersion) {
		c.addMissingResponses(converted, result)
	}

	// Report the 3.2 fixed fields when the target predates them. Gated on the
	// target rather than on the source being 3.2, because a document may carry a
	// 3.2 field whatever version string it declares.
	if targetVersion < parser.OASVersion320 {
		c.detectOAS32Features(converted, result)
	}

	// 3.2.1 narrowed a rule that every earlier version accepts, so only a source
	// below it can arrive holding a document the target refuses.
	if targetVersion >= parser.OASVersion321 && parseResult.OASVersion < parser.OASVersion321 {
		c.detectOAS321Constraints(converted, result)
	}

	if doc.Components != nil {
		c.sourceSchemas, c.schemaEnds, c.refusesNull = doc.Components.Schemas, chainEnds[parser.Schema]{}, map[*parser.Schema]bool{}
	}

	// Last: the detections above read the document as the caller wrote it, and a
	// pass that clears a field would take the value out from under them.
	forEachOAS3Schema(converted, func(schema *parser.Schema, path docpath.Route) {
		c.applyOAS3SchemaPasses(schema, targetVersion, result, path)
	})

	return nil
}

// isOAS30 returns true if the version is OAS 3.0.x
func (c *Converter) isOAS30(v parser.OASVersion) bool {
	return v >= parser.OASVersion300 && v <= parser.OASVersion304
}

// isOAS31OrLater returns true if the version is OAS 3.1.x or later
func (c *Converter) isOAS31OrLater(v parser.OASVersion) bool {
	return v >= parser.OASVersion310
}

// reportedMediaAt is where a media type is reported: the path of the request
// body holding it, which all of that body's media types share, and its name.
type reportedMediaAt struct{ body, mediaType string }

const contentSegment = ".content."

// writtenAt reports whether path is written as at is.
func (at reportedMediaAt) writtenAt(path docpath.Route) bool {
	return path.Is(at.body, contentSegment, at.mediaType)
}

// hash is the hash of the path at is written as, which it does not write.
func (at reportedMediaAt) hash() uint64 {
	var h maphash.Hash
	h.SetSeed(placeSeed)
	for _, part := range [...]string{at.body, contentSegment, at.mediaType} {
		_, _ = h.WriteString(part) // never fails
	}
	return h.Sum64()
}

var placeSeed = maphash.MakeSeed()

// maxScannedPlaces is how many places reportedPlaces reads through. Most media
// types are at one, and only a document built in Go has one at more.
const maxScannedPlaces = 16

// reportedPlaces is the places one media type was reported at.
type reportedPlaces struct {
	few []reportedMediaAt
	// many holds the places by hash once they are more than maxScannedPlaces.
	many map[uint64][]reportedMediaAt
}

func (p *reportedPlaces) add(at reportedMediaAt) {
	if p.many == nil && len(p.few) < maxScannedPlaces {
		p.few = append(p.few, at)
		return
	}
	if p.many == nil {
		p.many = make(map[uint64][]reportedMediaAt, 2*maxScannedPlaces)
	}
	hash := at.hash()
	p.many[hash] = append(p.many[hash], at)
}

func (p *reportedPlaces) holds(path docpath.Route) bool {
	writtenAt := func(at reportedMediaAt) bool { return at.writtenAt(path) }
	if slices.ContainsFunc(p.few, writtenAt) {
		return true
	}
	if p.many == nil {
		return false
	}
	var h maphash.Hash
	h.SetSeed(placeSeed)
	path.WriteHash(&h)
	return slices.ContainsFunc(p.many[h.Sum64()], writtenAt)
}

// wasReported reports whether the fields of media were reported where at stands.
func (c *Converter) wasReported(media *parser.MediaType, at *docpath.Path) bool {
	// The place is made only for a media type that was reported somewhere.
	places, reported := c.reportedMedia[media]
	return reported && places.holds(at.RouteUnder(docpath.Route{}))
}
