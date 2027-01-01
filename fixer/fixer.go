package fixer

import (
	"fmt"
	"slices"

	"github.com/erraggy/oastools/internal/issuecap"
	"github.com/erraggy/oastools/parser"
)

// FixType identifies the type of fix applied
type FixType string

const (
	// FixTypeMissingPathParameter indicates a missing path parameter was added
	FixTypeMissingPathParameter FixType = "missing-path-parameter"
	// FixTypePathParameterNotRequired indicates an existing path parameter that
	// omitted required: true had it set. Distinct from
	// FixTypeMissingPathParameter, which adds a parameter the path template
	// declares but the operation never mentions.
	FixTypePathParameterNotRequired FixType = "path-parameter-not-required"
	// FixTypePrunedEmptyPath indicates an empty path item was removed
	FixTypePrunedEmptyPath FixType = "pruned-empty-path"
	// FixTypePrunedUnusedSchema indicates an orphaned schema was removed
	FixTypePrunedUnusedSchema FixType = "pruned-unused-schema"
	// FixTypeRenamedGenericSchema indicates a generic type name was simplified
	FixTypeRenamedGenericSchema FixType = "renamed-generic-schema"
	// FixTypeEnumCSVExpanded indicates a CSV enum string was expanded to individual values
	FixTypeEnumCSVExpanded FixType = "enum-csv-expanded"
	// FixTypeDuplicateOperationId indicates a duplicate operationId was renamed
	FixTypeDuplicateOperationId FixType = "duplicate-operation-id"
	// FixTypeStubMissingRef indicates a stub was created for an unresolved reference
	FixTypeStubMissingRef FixType = "stub-missing-ref"
	// FixTypeNullableReplaced indicates that nullable: true, which OAS 3.1
	// removed, was replaced by "null" in the schema's type
	FixTypeNullableReplaced FixType = "nullable-replaced"
)

// Fix represents a single fix applied to the document
type Fix struct {
	// Type identifies the category of fix
	Type FixType
	// Path is the JSON path to the fixed location (e.g., "paths./users/{id}.get.parameters")
	Path string
	// Description is a human-readable description of the fix
	Description string
	// Before is the state before the fix (nil if adding new element)
	Before any
	// After is the value that was added or changed
	After any
	// Line is the 1-based line number in the source file (0 if unknown)
	Line int
	// Column is the 1-based column number in the source file (0 if unknown)
	Column int
	// File is the source file path (empty for main document)
	File string
}

// HasLocation returns true if this fix has source location information.
func (f Fix) HasLocation() bool {
	return f.Line > 0
}

// Location returns an IDE-friendly location string.
// Returns "file:line:column" if file is set, "line:column" if only line is set,
// or the Path if location is unknown.
func (f Fix) Location() string {
	if f.Line == 0 {
		return f.Path
	}
	if f.File != "" {
		return fmt.Sprintf("%s:%d:%d", f.File, f.Line, f.Column)
	}
	return fmt.Sprintf("%d:%d", f.Line, f.Column)
}

// FixResult contains the results of a fix operation
type FixResult struct {
	// Document contains the fixed document (*parser.OAS2Document or
	// *parser.OAS3Document). After a dry run it is the document the run was
	// given, unchanged, and not a copy of it.
	Document any
	// SourceVersion is the detected source OAS version string
	SourceVersion string
	// SourceOASVersion is the enumerated source OAS version
	SourceOASVersion parser.OASVersion
	// SourceFormat is the format of the source file (JSON or YAML)
	SourceFormat parser.SourceFormat
	// SourcePath is the path to the source file
	SourcePath string
	// Fixes contains the fixes applied, in the order they were made: one type
	// of fix after another, and each in the order of the document's sorted keys.
	// Under the run's limits it is that list cut short (see OmittedFixes)
	Fixes []Fix
	// FixCount is the total number of fixes applied, those not kept in Fixes
	// included
	FixCount int
	// OmittedFixes is how many fixes were applied and not kept in Fixes, since
	// the run's limits were reached (see Fixer.MaxFixes). The limits are on the
	// record alone: a fix that is not listed is applied like any other.
	OmittedFixes int `json:",omitempty" yaml:",omitempty"`
	// Success is true if fixing completed without errors
	Success bool
	// Stats contains statistical information about the document
	Stats parser.DocumentStats
	// ParseErrors are the errors the parser reported for the source document
	// that the run did not resolve, so a caller can tell a document that fixing
	// left in good shape from one that still has problems no fix covers. A dry
	// run lists the ones its fixes would leave. An error the parser did not make
	// is kept, and a source parsed without the structure check, or that another
	// package's ToParseResult made, has none of its errors here.
	ParseErrors []error

	// keeper keeps Fixes within the limits during a run. Outside one it keeps
	// everything. It is here and not in the Fixer so that runs of one Fixer do
	// not share it.
	keeper issuecap.Keeper[Fix]
	// output counts what the run writes, for MaxOutputBytes. It is here for the
	// reason keeper is.
	output outputBudget
	// sourceErrors are the errors of the document as given, after a dry run
	// whose ParseErrors leaves some of them out. Nil otherwise.
	sourceErrors []error
}

// HasFixes returns true if any fixes were applied
func (r *FixResult) HasFixes() bool {
	return r.FixCount > 0
}

// HasParseErrors reports whether parse errors remain that the run did not
// resolve. A caller that treats fixing as a gate should fail on this: converter
// and joiner both refuse such a document outright.
func (r *FixResult) HasParseErrors() bool {
	return len(r.ParseErrors) > 0
}

// ToParseResult converts the FixResult to a ParseResult for use with
// other packages like validator, converter, joiner, and differ.
// The returned ParseResult has Document populated but Data is nil
// (consumers use Document, not Data). After a dry run that Document is the one
// the run was given, so handing it on with [WithMutableInput] changes the
// caller's own document.
//
// Errors carries ParseErrors through, so a document with problems no fix
// covers reaches those packages as the document it is. Without that, passing a
// FixResult to converter.ConvertParsed would convert a document the same
// converter refuses when given the file. After a dry run Errors holds every error
// of the source, since none of the fixes is in the Document.
func (r *FixResult) ToParseResult() *parser.ParseResult {
	sourcePath := r.SourcePath
	if sourcePath == "" {
		sourcePath = "fixer"
	}
	warnings := make([]string, 0)
	if r.Document == nil {
		warnings = append(warnings, "fixer: ToParseResult: Document is nil, downstream operations may fail")
	}
	carried := r.ParseErrors
	if r.sourceErrors != nil {
		carried = r.sourceErrors
	}
	errs := make([]error, 0, len(carried))
	errs = append(errs, carried...)
	return &parser.ParseResult{
		SourcePath:   sourcePath,
		SourceFormat: r.SourceFormat,
		Version:      r.SourceVersion,
		OASVersion:   r.SourceOASVersion,
		Document:     r.Document,
		Errors:       errs,
		Warnings:     warnings,
		Stats:        r.Stats,
	}
}

// Fixer handles automatic fixing of OAS validation issues
type Fixer struct {
	// InferTypes enables type inference for path parameters based on naming conventions.
	// When true, parameter names ending in "id"/"Id"/"ID" become integer type,
	// names containing "uuid"/"guid" become string with format uuid,
	// and all others become string type.
	InferTypes bool
	// EnabledFixes specifies which fix types to apply.
	// Defaults to [DefaultEnabledFixes]: the path parameter fixes and the
	// nullable fix, which are mechanical and remove nothing a reader acts on.
	// Set to include other FixType values to enable additional fixes.
	// Set to empty slice ([]FixType{}) or nil to enable all fix types
	// (for backward compatibility with pre-v1.28.1 behavior).
	EnabledFixes []FixType
	// UserAgent is the User-Agent string used when fetching URLs.
	// Defaults to "oastools" if not set.
	UserAgent string
	// SourceMap provides source location lookup for fix issues.
	// When set, fixes will include Line, Column, and File information.
	SourceMap *parser.SourceMap
	// GenericNamingConfig configures how generic type names are transformed
	// when fixing invalid schema names (e.g., Response[User] → ResponseOfUser).
	GenericNamingConfig GenericNamingConfig
	// OperationIdNamingConfig configures how duplicate operationId values are renamed.
	// Uses template-based naming with placeholders like {operationId}, {method}, {path}, {n}.
	OperationIdNamingConfig OperationIdNamingConfig
	// DryRun when true, collects fixes without modifying the document.
	// Useful for previewing what would be changed. The fixes are those a real
	// run makes, since the passes run in full on a copy the fixer keeps to
	// itself, whatever MutableInput says: a later pass reads what an earlier
	// one wrote. FixResult.Document is then the document as given.
	//
	// The copy is a tree, as it is without MutableInput. So for a document
	// built in Go that holds one object at several places, a dry run lists a
	// fix at each, where a real run with MutableInput fixes the object once.
	// A document built in Go that holds itself is copied as it is shaped: the
	// copy holds itself as it does, and an object it holds at several places
	// is one object in the copy. A pass that keeps no memory of what it has
	// visited still follows such a document without end, on a copy or not.
	// The CSV enum pass keeps none. The schema rename and the passes that
	// collect references (stubs, the schema prune) keep it for a schema, and
	// not for everything else that can hold itself, such as a path item
	// reached again through its own callback. No parsed document holds itself.
	DryRun bool
	// StubConfig configures how missing reference stubs are created.
	StubConfig StubConfig
	// MutableInput when true, indicates the caller is transferring ownership
	// of the input document and the fixer may mutate it directly instead of
	// copying. Default is false (defensive copy for safety). A dry run copies
	// the document all the same, and changes nothing the caller holds.
	MutableInput bool
	// MaxFixes is the most fixes a result lists. The author of a document
	// chooses how many fixes it needs, so a list of every one is as large as the
	// author likes. A result lists the first ones made and counts the rest
	// (FixResult.OmittedFixes). It does not limit what is fixed: a fix that is
	// not listed is still applied to the document. Zero is the default,
	// issuecap.DefaultMax (100,000), and a negative number is no limit.
	MaxFixes int
	// MaxFixBytes is about how much the listed fixes may hold: their paths and
	// descriptions, and the names and enum values in Before and After. The fix
	// that reaches the size is listed, and the rest are counted as for MaxFixes.
	// Zero is the default, issuecap.DefaultMaxBytes (64 MiB), and a negative
	// number is no limit.
	//
	// A Before or After of one of the parser's types (a removed path item, an
	// added parameter, a stub) is not counted. It is part of the document and
	// costs nothing more to hold, but the serialized form of Fixes holds each one
	// in full, so that can be larger than this limit. MaxFixes still limits how
	// many there are.
	MaxFixBytes int
	// MaxOutputBytes is about how large a fixed document may be. Three fixes
	// write something for each use of what the document writes once, so its
	// author chooses how much they add: a parameter for each name of a path
	// template in each operation of the path item, a new operationId for each
	// operation that shares one, and a value for each part of a CSV enum
	// wherever the enum is used. A run counts the size of the source, when the
	// parse result gives it, and what each of those adds: its text, and the
	// memory its objects and lists take, which on a 64-bit system is over 800 bytes for an added
	// parameter's schema. One that comes to more is refused with an
	// [oaserrors.ResourceLimitError], and so is a source over the limit that
	// needs no fix. A dry run of a parsed document counts as the real run does
	// (one of a document built in Go that holds an object at several places
	// counts it at each, where the real run fixes it once). An enum that lists
	// a CSV text many times, and the tags a naming template joins with {tags},
	// are held to what is left before they are put together. The tags are
	// measured as written, so a modifier that takes characters out, as
	// {tags:pascal} does, is not allowed for. Zero is the default,
	// the larger of 64 MiB and 32 times the size of the source. A negative
	// number is no limit.
	//
	// A refused run returns no result. With MutableInput it has changed the
	// document up to where it stopped, unless it was a dry run.
	MaxOutputBytes int
}

// DefaultEnabledFixes returns the fix types enabled when a caller names none.
//
// Two repair a path parameter defect that the spec leaves no room to interpret:
// one adds a parameter the path template declares, the other sets required: true,
// which is the only value the spec permits. The third writes nullable: true in an
// OAS 3.1 or later document, where the keyword says nothing, as "null" in the
// type beside it, which is what it meant in OAS 3.0. The remaining fix types
// rename, remove, expand or invent content and stay opt-in.
//
// A fresh slice per call: callers own the value and may append to it.
func DefaultEnabledFixes() []FixType {
	return []FixType{FixTypeMissingPathParameter, FixTypePathParameterNotRequired, FixTypeNullableReplaced}
}

// New creates a new Fixer instance with default settings
func New() *Fixer {
	return &Fixer{
		InferTypes:              false,
		EnabledFixes:            DefaultEnabledFixes(),
		GenericNamingConfig:     DefaultGenericNamingConfig(),
		OperationIdNamingConfig: DefaultOperationIdNamingConfig(),
		DryRun:                  false,
		StubConfig:              DefaultStubConfig(),
	}
}

// Option is a function that configures a fix operation
type Option func(*fixConfig) error

// fixConfig holds configuration for a fix operation
type fixConfig struct {
	// Input source (exactly one must be set)
	filePath *string
	parsed   *parser.ParseResult

	// Configuration options
	inferTypes              bool
	enabledFixes            []FixType
	userAgent               string
	genericNamingConfig     GenericNamingConfig
	operationIdNamingConfig OperationIdNamingConfig
	dryRun                  bool
	stubConfig              StubConfig
	mutableInput            bool
	maxFixes                int
	maxFixBytes             int
	maxOutputBytes          int

	// Source map for line/column tracking
	sourceMap *parser.SourceMap
}

// FixWithOptions fixes an OpenAPI specification using functional options.
// This provides a flexible, extensible API that combines input source selection
// and configuration in a single function call.
//
// Example:
//
//	result, err := fixer.FixWithOptions(
//	    fixer.WithFilePath("openapi.yaml"),
//	    fixer.WithInferTypes(true),
//	)
func FixWithOptions(opts ...Option) (*FixResult, error) {
	cfg, err := applyOptions(opts...)
	if err != nil {
		return nil, fmt.Errorf("fixer: invalid options: %w", err)
	}

	f := &Fixer{
		InferTypes:              cfg.inferTypes,
		EnabledFixes:            cfg.enabledFixes,
		UserAgent:               cfg.userAgent,
		SourceMap:               cfg.sourceMap,
		GenericNamingConfig:     cfg.genericNamingConfig,
		OperationIdNamingConfig: cfg.operationIdNamingConfig,
		DryRun:                  cfg.dryRun,
		StubConfig:              cfg.stubConfig,
		MutableInput:            cfg.mutableInput,
		MaxFixes:                cfg.maxFixes,
		MaxFixBytes:             cfg.maxFixBytes,
		MaxOutputBytes:          cfg.maxOutputBytes,
	}

	// Route to appropriate fix method based on input source
	// Parsed input is checked first as it's the preferred high-performance path
	if cfg.parsed != nil {
		return f.FixParsed(*cfg.parsed)
	}
	if cfg.filePath != nil {
		return f.Fix(*cfg.filePath)
	}

	// Should never reach here due to validation in applyOptions
	return nil, fmt.Errorf("fixer: no input source specified")
}

// applyOptions applies option functions and validates configuration
func applyOptions(opts ...Option) (*fixConfig, error) {
	cfg := &fixConfig{
		// Set defaults
		inferTypes:              false,
		enabledFixes:            DefaultEnabledFixes(),
		userAgent:               "",
		genericNamingConfig:     DefaultGenericNamingConfig(),
		operationIdNamingConfig: DefaultOperationIdNamingConfig(),
		dryRun:                  false,
		stubConfig:              DefaultStubConfig(),
	}

	for _, opt := range opts {
		if err := opt(cfg); err != nil {
			return nil, err
		}
	}

	// Validate that exactly one input source is specified
	sources := 0
	if cfg.filePath != nil {
		sources++
	}
	if cfg.parsed != nil {
		sources++
	}

	if sources == 0 {
		return nil, fmt.Errorf("fixer: no input source specified: use WithFilePath or WithParsed")
	}
	if sources > 1 {
		return nil, fmt.Errorf("fixer: multiple input sources specified: use only one of WithFilePath or WithParsed")
	}

	return cfg, nil
}

// WithFilePath specifies the file path (local file or URL) to fix
func WithFilePath(path string) Option {
	return func(cfg *fixConfig) error {
		if path == "" {
			return fmt.Errorf("fixer: file path cannot be empty")
		}
		cfg.filePath = &path
		return nil
	}
}

// WithParsed specifies an already-parsed specification to fix
func WithParsed(result parser.ParseResult) Option {
	return func(cfg *fixConfig) error {
		cfg.parsed = &result
		return nil
	}
}

// WithInferTypes enables type inference for path parameters
func WithInferTypes(infer bool) Option {
	return func(cfg *fixConfig) error {
		cfg.inferTypes = infer
		return nil
	}
}

// WithEnabledFixes specifies which fix types to apply
func WithEnabledFixes(fixes ...FixType) Option {
	return func(cfg *fixConfig) error {
		cfg.enabledFixes = fixes
		return nil
	}
}

// WithUserAgent sets the User-Agent string for HTTP requests
func WithUserAgent(userAgent string) Option {
	return func(cfg *fixConfig) error {
		cfg.userAgent = userAgent
		return nil
	}
}

// WithSourceMap provides a SourceMap for populating line/column information
// in fix records. When set, fixes will include source location details
// that enable IDE-friendly error reporting.
func WithSourceMap(sm *parser.SourceMap) Option {
	return func(cfg *fixConfig) error {
		cfg.sourceMap = sm
		return nil
	}
}

// WithGenericNaming sets the naming strategy for fixing invalid schema names.
// This applies to schemas with names like "Response[User]" that contain
// characters requiring URL encoding in $ref values.
func WithGenericNaming(strategy GenericNamingStrategy) Option {
	return func(cfg *fixConfig) error {
		cfg.genericNamingConfig.Strategy = strategy
		return nil
	}
}

// WithGenericNamingConfig sets the full generic naming configuration.
func WithGenericNamingConfig(config GenericNamingConfig) Option {
	return func(cfg *fixConfig) error {
		cfg.genericNamingConfig = config
		return nil
	}
}

// WithOperationIdNamingConfig sets the configuration for renaming duplicate operationIds.
// The config includes a template with placeholders: {operationId}, {method}, {path}, {tag}, {tags}, {n}.
func WithOperationIdNamingConfig(config OperationIdNamingConfig) Option {
	return func(cfg *fixConfig) error {
		if err := ParseOperationIdNamingTemplate(config.Template); err != nil {
			return err
		}
		cfg.operationIdNamingConfig = config
		return nil
	}
}

// WithDryRun enables dry-run mode, which collects the fixes a real run makes
// without modifying the document, with [WithMutableInput] too. Useful for
// previewing changes. The result's Document is the document as given.
func WithDryRun(dryRun bool) Option {
	return func(cfg *fixConfig) error {
		cfg.dryRun = dryRun
		return nil
	}
}

// WithStubConfig sets the configuration for missing reference stubs.
func WithStubConfig(config StubConfig) Option {
	return func(cfg *fixConfig) error {
		cfg.stubConfig = config
		return nil
	}
}

// WithStubResponseDescription sets the description for stub responses.
func WithStubResponseDescription(desc string) Option {
	return func(cfg *fixConfig) error {
		cfg.stubConfig.ResponseDescription = desc
		return nil
	}
}

// WithMutableInput indicates the caller is transferring ownership of the input
// document and the fixer may mutate it directly instead of copying.
// Default is false (defensive copy for safety).
//
// Use this when:
//   - You've already copied the document for your own use
//   - You're chaining multiple fixer passes
//   - Memory efficiency is critical
//
// WARNING: When true, the input document will be mutated. Do not use the
// original document after calling FixWithOptions. A dry run ([WithDryRun]) is
// the exception: it works on a copy of its own and leaves the input alone.
func WithMutableInput(mutable bool) Option {
	return func(cfg *fixConfig) error {
		cfg.mutableInput = mutable
		return nil
	}
}

// WithMaxFixes sets the most fixes the result lists. The rest are still applied
// to the document, and are counted in FixResult.OmittedFixes. Zero is the
// default (100,000) and a negative number is no limit. See Fixer.MaxFixes.
func WithMaxFixes(n int) Option {
	return func(cfg *fixConfig) error {
		cfg.maxFixes = n
		return nil
	}
}

// WithMaxFixBytes sets about how much the listed fixes may hold. The rest are
// still applied to the document, and are counted in FixResult.OmittedFixes. Zero
// is the default (64 MiB) and a negative number is no limit. See
// Fixer.MaxFixBytes, also for what the size leaves out.
func WithMaxFixBytes(n int) Option {
	return func(cfg *fixConfig) error {
		cfg.maxFixBytes = n
		return nil
	}
}

// WithMaxOutputBytes sets about how large the fixed document may be (see
// [Fixer.MaxOutputBytes]). A run that comes to more is refused with an error
// that matches [oaserrors.ErrResourceLimit]. Zero is the default, the larger of
// 64 MiB and 32 times the size of the source, and a negative number is no limit.
func WithMaxOutputBytes(n int) Option {
	return func(cfg *fixConfig) error {
		cfg.maxOutputBytes = n
		return nil
	}
}

// Fix fixes an OpenAPI specification file and returns the result
func (f *Fixer) Fix(specPath string) (*FixResult, error) {
	// Parse the specification
	p := parser.New()
	if f.UserAgent != "" {
		p.UserAgent = f.UserAgent
	}

	parseResult, err := p.Parse(specPath)
	if err != nil {
		return nil, fmt.Errorf("fixer: failed to parse specification: %w", err)
	}

	// Fix() owns the parsed document, so mutate in place (a dry run copies all the same).
	origMutable := f.MutableInput
	f.MutableInput = true
	defer func() { f.MutableInput = origMutable }()
	return f.FixParsed(*parseResult)
}

// FixParsed fixes an already-parsed OpenAPI specification.
// The fixer operates on the parsed document structure and does not require
// a valid specification - it will attempt to fix issues even if validation
// errors exist (since that's often the reason for using the fixer).
//
// Those the run does not resolve are recorded in FixResult.ParseErrors and not
// refused, so fixing still helps a document that has problems no fix covers. The
// exception is a value of the wrong type (see parser.ErrInvalidType), which the
// document does not hold: that is refused, since the output would be written
// without it. A caller using the fixer as a gate should consult HasParseErrors,
// since the returned document can still be one converter will not accept, and
// then validate it, since validator has rules the parser does not check.
func (f *Fixer) FixParsed(parseResult parser.ParseResult) (*FixResult, error) {
	result := &FixResult{
		SourceVersion:    parseResult.Version,
		SourceOASVersion: parseResult.OASVersion,
		SourceFormat:     parseResult.SourceFormat,
		SourcePath:       parseResult.SourcePath,
		Stats:            parseResult.Stats,
		Fixes:            make([]Fix, 0),
		Success:          true,
		ParseErrors:      parseResult.Errors,
		keeper: issuecap.Keeper[Fix]{
			Max:      issuecap.Limit(f.MaxFixes, issuecap.DefaultMax),
			MaxBytes: issuecap.Limit(f.MaxFixBytes, issuecap.DefaultMaxBytes),
			Size:     fixSize,
		},
		output: newOutputBudget(f.MaxOutputBytes, parseResult.SourceSize),
	}

	// Only fail if the document couldn't be parsed at all
	if parseResult.Document == nil {
		return nil, fmt.Errorf("fixer: specification could not be parsed (nil document)")
	}
	if err := parseResult.InvalidTypeError(); err != nil {
		return nil, fmt.Errorf("fixer: cannot fix: the output would leave out a value of the wrong type: %w", err)
	}

	// Before the document is copied, which a source over the limit is not.
	if err := result.output.refusal(); err != nil {
		return nil, err
	}

	// Route based on OAS version
	if parseResult.OASVersion == parser.OASVersion20 {
		return f.fixOAS2(parseResult, result)
	}
	return f.fixOAS3(parseResult, result)
}

// isFixEnabled checks if a fix type is enabled.
// The fixType parameter is used for extensibility when more fix types are added.
//
//nolint:unparam // fixType is parameterized for future extensibility
func (f *Fixer) isFixEnabled(fixType FixType) bool {
	if len(f.EnabledFixes) == 0 {
		return true // if explicitly set to empty/nil, enable all fixes
	}
	return slices.Contains(f.EnabledFixes, fixType)
}

// addFix records a fix that was applied, or that a dry run would apply. Every
// pass records through it. Past the run's limits (see MaxFixes) the fix is only
// counted: it is not written, which costs its whole path, and its place in the
// source is not looked up. A pass changes the document itself, not in write.
func (f *Fixer) addFix(result *FixResult, write func() Fix) {
	result.FixCount++
	// The result lists the first fixes in the order made, so once it has left one
	// out it keeps no other.
	if _, full := result.keeper.Last(); full {
		result.keeper.Omit()
		return
	}
	fix := write()
	f.populateFixLocation(&fix)
	result.keeper.Add(&result.Fixes, fix)
}

const (
	// fixOverhead stands for what a fix holds beside its text, so that fixes
	// with next to no text are limited by size as well.
	fixOverhead = 64
	// enumValueSize is about how much memory one value of an expanded enum takes
	// beyond the overhead [issuecap.ValueSize] counts for it: the place in the
	// list and the number itself are 24 bytes.
	enumValueSize = 24 - issuecap.ValueOverhead
)

// fixSize is about how much a fix holds, and how much text output writes for it:
// its path, its description, and the strings, lists and objects of Before and
// After. Many fixes can share one of those, an aliased enum for one, which JSON
// writes again for each fix. An expanded enum is made for the fix. It goes into
// the document as well, which in a dry run is the copy the run works on.
//
// A value of one of the parser's types, such as a removed path item or an added
// parameter, is not counted: it is the document's own, and how much it writes is
// known only by writing it.
func fixSize(fix Fix) int {
	size := len(fix.Path) + len(fix.Description) + fixOverhead + issuecap.ValueSize(fix.Before) + issuecap.ValueSize(fix.After)
	if expanded, ok := fix.After.([]any); ok {
		size += len(expanded) * enumValueSize
	}
	return size
}

// populateFixLocation fills in Line/Column/File from the SourceMap if available.
// The path parameter is the JSON path in the source document.
func (f *Fixer) populateFixLocation(fix *Fix) {
	if f.SourceMap == nil {
		return
	}

	loc := f.SourceMap.GetPath(fix.Path)
	if loc.IsKnown() {
		fix.Line = loc.Line
		fix.Column = loc.Column
		fix.File = loc.File
	}
}
