package validator

import (
	"cmp"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/issuecap"
	"github.com/erraggy/oastools/internal/issues"
	"github.com/erraggy/oastools/internal/paramutil"
	"github.com/erraggy/oastools/internal/severity"
	"github.com/erraggy/oastools/parser"
)

// Severity indicates the severity level of a validation issue
type Severity = severity.Severity

const (
	// SeverityError indicates a spec violation that makes the document invalid
	SeverityError = severity.SeverityError
	// SeverityWarning indicates a best practice violation or recommendation
	SeverityWarning = severity.SeverityWarning
	// SeverityInfo indicates informational messages
	SeverityInfo = severity.SeverityInfo
	// SeverityCritical indicates critical issues
	SeverityCritical = severity.SeverityCritical
)

const (
	// defaultErrorCapacity is the initial capacity for error slices
	defaultErrorCapacity = 10
	// defaultWarningCapacity is the initial capacity for warning slices
	defaultWarningCapacity = 10

	// Resource exhaustion protection
	maxSchemaNestingDepth = 100 // Maximum depth for nested schemas to prevent stack overflow
)

// Security scheme type constants.
const (
	securitySchemeTypeAPIKey = "apiKey"
	securitySchemeTypeOAuth2 = "oauth2"
)

// ValidationError represents a single validation issue
type ValidationError = issues.Issue

// ValidationResult contains the results of validating an OpenAPI specification
type ValidationResult struct {
	// Valid is true if no errors were found (warnings are allowed)
	Valid bool
	// Version is the detected OAS version string
	Version string
	// OASVersion is the enumerated OAS version
	OASVersion parser.OASVersion
	// Errors contains all validation errors, sorted by path then message
	Errors []ValidationError
	// Warnings contains all validation warnings, sorted by path then message
	Warnings []ValidationError
	// ErrorCount is the total number of errors, those not kept in Errors included
	ErrorCount int
	// WarningCount is the total number of warnings, those not kept in Warnings
	// included
	WarningCount int
	// OmittedErrors is how many errors were found and not kept in Errors, since
	// the run's limits were reached (see Validator.MaxIssues) or the parser's
	// were: a parse lists its first 100,000 structure errors, and MaxIssues does
	// not lift that (see parser.OmittedStructureErrors). But for those the parser
	// did not list, Errors is a list of every error cut short.
	OmittedErrors int `json:",omitempty" yaml:",omitempty"`
	// OmittedWarnings is the same for Warnings.
	OmittedWarnings int `json:",omitempty" yaml:",omitempty"`
	// LoadTime is the time taken to load the source data
	LoadTime time.Duration
	// SourceSize is the size of the source data in bytes
	SourceSize int64
	// Stats contains statistical information about the document
	Stats parser.DocumentStats
	// Document contains the validated document (*parser.OAS2Document or *parser.OAS3Document).
	// Added to enable ToParseResult() for package chaining.
	Document any
	// SourceFormat is the format of the source file (JSON or YAML)
	SourceFormat parser.SourceFormat
	// SourcePath is the original source path from the parsed document.
	// Used by ToParseResult() to preserve the original path for package chaining.
	SourcePath string
	// typeErrors are the source's parse errors for values of the wrong type,
	// which ToParseResult hands on.
	typeErrors []error
}

// ToParseResult converts the ValidationResult to a ParseResult for use with
// other packages like fixer, converter, joiner, and differ.
// The returned ParseResult has Document populated but Data is nil
// (consumers use Document, not Data).
// Validation errors and warnings are converted to string warnings with
// severity prefixes for programmatic filtering:
// "[error] path: message", "[warning] path: message", etc.
// Where the result left issues out, one more warning for each severity says how
// many ("[error] ✗ document: 5 more errors are not listed").
//
// The parse errors for values of the wrong type are kept in Errors (see
// parser.ErrInvalidType): Document is still the one missing those values.
func (r *ValidationResult) ToParseResult() *parser.ParseResult {
	// Convert validation errors/warnings to string warnings with severity prefix
	warnings := make([]string, 0, len(r.Errors)+len(r.Warnings)+2)
	add := func(issue ValidationError) {
		warnings = append(warnings, "["+issue.Severity.String()+"] "+issue.String())
	}
	for _, e := range r.Errors {
		add(e)
	}
	if r.OmittedErrors > 0 {
		add(ValidationError{Path: "document", Severity: SeverityError, Message: fmt.Sprintf("%d more errors are not listed", r.OmittedErrors)})
	}
	for _, w := range r.Warnings {
		add(w)
	}
	if r.OmittedWarnings > 0 {
		add(ValidationError{Path: "document", Severity: SeverityWarning, Message: fmt.Sprintf("%d more warnings are not listed", r.OmittedWarnings)})
	}

	// Use original source path, falling back to "validator" if not set
	sourcePath := r.SourcePath
	if sourcePath == "" {
		sourcePath = "validator"
	}

	return &parser.ParseResult{
		SourcePath:   sourcePath,
		SourceFormat: r.SourceFormat,
		Version:      r.Version,
		OASVersion:   r.OASVersion,
		Document:     r.Document,
		Errors:       append(make([]error, 0, len(r.typeErrors)), r.typeErrors...),
		Warnings:     warnings,
		Stats:        r.Stats,
		LoadTime:     r.LoadTime,
		SourceSize:   r.SourceSize,
	}
}

// Validator handles OpenAPI specification validation
type Validator struct {
	// IncludeWarnings determines whether to include best practice warnings
	IncludeWarnings bool
	// StrictMode enables stricter validation beyond the spec requirements
	StrictMode bool
	// ValidateStructure controls whether the parser performs basic structure validation.
	// When true (default), the parser validates required fields and correct types.
	// When false, parsing is more lenient and skips structure validation.
	ValidateStructure bool
	// UserAgent is the User-Agent string used when fetching URLs
	// Defaults to "oastools" if not set
	UserAgent string
	// SourceMap provides source location lookup for validation errors.
	// When set, validation errors will include Line, Column, and File fields.
	SourceMap *parser.SourceMap
	// MaxIssues is the most errors, and the most warnings, a result keeps. The
	// author of a document chooses how many issues it has, so a list of every
	// one is as large as the author likes. A result holds the first ones in its
	// order and counts the rest (ValidationResult.OmittedErrors and
	// OmittedWarnings). Zero is the default, issuecap.DefaultMax (100,000), and a
	// negative number is no limit. The parser has a limit of its own on the
	// structure errors it lists, 100,000, which no value here lifts: those past it
	// are counted in OmittedErrors with no limit set too.
	MaxIssues int
	// MaxIssueBytes is about how much text the errors, and the warnings, a result
	// keeps may hold, counted as output writes it: the path, the message, the
	// value and the operation of each issue, though many issues share the text of
	// the last two. A value counts for at most 64 MiB.
	// The issue that reaches the size is kept, and the rest are counted as for
	// MaxIssues. Zero is the default, issuecap.DefaultMaxBytes (64 MiB), and a
	// negative number is no limit. The parser's own limit, about 64 MiB of
	// structure errors, stays as for MaxIssues.
	MaxIssueBytes int
	// errs and warns keep result.Errors and result.Warnings within the limits
	// during a run. Outside one they keep everything.
	errs, warns issuecap.Keeper[ValidationError]
	// refTracker tracks which operations reference which components, for
	// populating OperationContext on issues. Made by ValidateParsed.
	refTracker *refTracker
	// oasVersion is the detected OAS version for the document under validation.
	// Set during ValidateParsed so version-sensitive checks (e.g., type "null"
	// being illegal in OAS 3.0.x) can consult it without plumbing through every call.
	oasVersion parser.OASVersion
	// securitySchemes holds the names of the security schemes the document under
	// validation declares, which every Security Requirement is checked against.
	// Built once per run, since an Operation can appear in several places.
	securitySchemes map[string]bool
	// paramResolver follows a parameter $ref to its definition in the document
	// under validation. Built once per run, since every parameter list consults it.
	paramResolver paramutil.Resolver
	// refs answers whether a local $ref resolves. Built once per run, so the
	// document is written out at most once however many checks ask.
	refs *refIndex
	// components holds the reusable objects a `$ref` can lead to whose runtime
	// expressions read the request of the operation using them. Nil for OAS 2.0.
	components *parser.Components
	// typeFaults holds the position of each value the parser found to have the
	// wrong type and left out of the document. Nil when there is none.
	typeFaults *parser.InvalidTypePositions
	// faultPlace is the place hasTypeFault or faultEntries asks about.
	faultPlace faultPlace
	// ignored is set while the walk is inside what the specification says SHALL be
	// ignored, or in a field the version does not have. See ignored.go.
	ignored bool
	// skipIgnored is set while the walk is in a place where no rule for a schema or
	// a header reads what is ignored. See withIgnoredSkipped.
	skipIgnored bool
	// propNames is the buffer validateNestedSchemas sorts property names in.
	propNames []string
}

// New creates a new Validator instance with default settings
func New() *Validator {
	return &Validator{
		IncludeWarnings:   true,
		StrictMode:        false,
		ValidateStructure: true,
	}
}

// ValidateWithOptions validates an OpenAPI specification using functional options.
// This provides a flexible, extensible API that combines input source selection
// and configuration in a single function call.
//
// Example:
//
//	result, err := validator.ValidateWithOptions(
//	    validator.WithFilePath("openapi.yaml"),
//	    validator.WithStrictMode(true),
//	)
func ValidateWithOptions(opts ...Option) (*ValidationResult, error) {
	cfg, err := applyOptions(opts...)
	if err != nil {
		return nil, fmt.Errorf("validator: invalid options: %w", err)
	}

	v := &Validator{
		IncludeWarnings:   cfg.includeWarnings,
		StrictMode:        cfg.strictMode,
		ValidateStructure: cfg.validateStructure,
		UserAgent:         cfg.userAgent,
		SourceMap:         cfg.sourceMap,
		MaxIssues:         cfg.maxIssues,
		MaxIssueBytes:     cfg.maxIssueBytes,
	}

	// Route to appropriate validation method based on input source
	// Parsed input is checked first as it's the preferred high-performance path
	if cfg.parsed != nil {
		return v.ValidateParsed(*cfg.parsed)
	}
	// cfg.filePath must be non-nil here (validated by applyOptions)
	return v.Validate(*cfg.filePath)
}

// populateIssueLocation looks up the source location for an issue's path
// and populates the Line, Column, and File fields if found.
func (v *Validator) populateIssueLocation(issue *ValidationError) {
	if v.SourceMap == nil {
		return
	}
	loc := v.SourceMap.GetPath(issue.Path)
	if loc.IsKnown() {
		issue.Line = loc.Line
		issue.Column = loc.Column
		issue.File = loc.File
	}
}

// populateOperationContext attaches operation context to an issue if applicable.
func (v *Validator) populateOperationContext(issue *ValidationError, doc any) {
	if v.refTracker == nil {
		return
	}
	issue.OperationContext = v.refTracker.getOperationContext(issue.Path, doc)
}

// reportedByValidator reports whether the validator has a rule of its own for a
// kind of structure error, one that reaches every position the parser checks.
func reportedByValidator(kind parser.StructureErrorKind) bool {
	switch kind {
	case parser.StructureEmptyResponses, parser.StructureParameterName,
		parser.StructureParameterIn, parser.StructureParameterRequired:
		return true
	}
	return false
}

// omittedByParser is how many of the structure errors the parser did not list
// would have been errors of the result: those the validator does not report
// itself.
func omittedByParser(omitted *parser.OmittedStructureErrors) int {
	count := omitted.Total
	for kind, n := range omitted.Kinds {
		if reportedByValidator(kind) {
			count -= n
		}
	}
	return count
}

// addError adds a validation error to the result, with its source location and
// its operation, unless the run's limits already rule it out (see MaxIssues),
// in which case it is only counted and neither is looked up.
func (v *Validator) addError(result *ValidationResult, path docpath.Route, message string, opts ...func(*ValidationError)) {
	v.addIssue(&v.errs, &result.Errors, result.Document, path, ValidationError{Message: message, Severity: SeverityError}, opts)
}

// addWarning adds a validation warning to the run's, as addError does an error.
// It does nothing when the result will carry no warnings.
func (v *Validator) addWarning(result *ValidationResult, path docpath.Route, message string, opts ...func(*ValidationError)) {
	if !v.IncludeWarnings {
		return
	}
	v.addIssue(&v.warns, &result.Warnings, result.Document, path, ValidationError{Message: message, Severity: SeverityWarning}, opts)
}

// addIssue adds issue, found at path, to a list and its keeper. The text of the
// path, which is as long as every name above the place, is written only where
// the path does not rule the issue out: compareIssues orders by path first, so
// one that sorts after the last issue kept cannot be among the first.
func (v *Validator) addIssue(keeper *issuecap.Keeper[ValidationError], list *[]ValidationError, doc any, path docpath.Route, issue ValidationError, opts []func(*ValidationError)) {
	order := -1
	last, cut := keeper.Last()
	if cut {
		order = path.Compare(last.Path)
	}
	switch {
	case order > 0:
		keeper.Omit()
		return
	case order == 0:
		issue.Path = last.Path // the same text, and what comes after it decides
	default:
		issue.Path = path.String()
	}
	for _, opt := range opts {
		opt(&issue)
	}
	if !keeper.Wants(issue) {
		return
	}
	v.populateIssueLocation(&issue)
	v.populateOperationContext(&issue, doc)
	keeper.Add(list, issue)
}

// withField sets the Field on a ValidationError.
func withField(field string) func(*ValidationError) {
	return func(e *ValidationError) { e.Field = field }
}

// withValue sets the Value on a ValidationError.
func withValue(value any) func(*ValidationError) {
	return func(e *ValidationError) { e.Value = value }
}

// withSpecRef sets the SpecRef on a ValidationError.
func withSpecRef(ref string) func(*ValidationError) {
	return func(e *ValidationError) { e.SpecRef = ref }
}

// ValidateParsed validates an already parsed OpenAPI specification
func (v *Validator) ValidateParsed(parseResult parser.ParseResult) (*ValidationResult, error) {
	result := &ValidationResult{
		Version:      parseResult.Version,
		OASVersion:   parseResult.OASVersion,
		Errors:       make([]ValidationError, 0, defaultErrorCapacity),
		Warnings:     make([]ValidationError, 0, defaultWarningCapacity),
		LoadTime:     parseResult.LoadTime,
		SourceSize:   parseResult.SourceSize,
		Stats:        parseResult.Stats,
		Document:     parseResult.Document,
		SourceFormat: parseResult.SourceFormat,
		SourcePath:   parseResult.SourcePath,
	}
	v.errs, v.warns = v.newKeeper(), v.newKeeper()
	// Nothing of the run outlives it in the Validator.
	defer func() {
		v.errs, v.warns = issuecap.Keeper[ValidationError]{}, issuecap.Keeper[ValidationError]{}
	}()
	v.typeFaults = parseResult.InvalidTypePositions()
	for _, parseErr := range parseResult.Errors {
		if errors.Is(parseErr, parser.ErrInvalidType) {
			result.typeErrors = append(result.typeErrors, parseErr)
		}
	}

	// Record the OAS version for version-sensitive checks (e.g., type "null"
	// being illegal in OAS 3.0.x but valid in OAS 3.1+).
	v.oasVersion = parseResult.OASVersion

	// A document built in Go may carry a different version or none at all.
	// Give the rules the parse result's version on a shallow copy, leaving
	// the caller's document and the one returned in result.Document intact.
	if doc, ok := parseResult.OAS3Document(); ok && doc.OASVersion != parseResult.OASVersion {
		validationDoc := *doc
		validationDoc.OASVersion = parseResult.OASVersion
		parseResult.Document = &validationDoc
	}

	// The reference tracker reads the document on the first lookup that needs it.
	switch doc := parseResult.Document.(type) {
	case *parser.OAS3Document:
		if doc.Components != nil {
			v.securitySchemes = declaredSecuritySchemes(doc.Components.SecuritySchemes)
		} else {
			v.securitySchemes = nil
		}
		v.paramResolver = paramutil.NewOAS3Resolver(doc)
		v.refs = buildOAS3ValidRefs(doc)
		v.components = doc.Components
		v.refTracker = newRefTrackerOAS3(doc)
		v.refTracker.exact = v.refs.components
	case *parser.OAS2Document:
		v.securitySchemes = declaredSecuritySchemes(doc.SecurityDefinitions)
		v.paramResolver = paramutil.NewOAS2Resolver(doc)
		v.refs = buildOAS2ValidRefs(doc)
		v.components = nil
		v.refTracker = newRefTrackerOAS2(doc)
		v.refTracker.exact = v.refs.components
	}

	// Add parser errors to validation result
	notListed := 0
	for _, parseErr := range parseResult.Errors {
		if omitted, ok := errors.AsType[*parser.OmittedStructureErrors](parseErr); ok {
			// Counted among the errors, and not one itself.
			notListed += omittedByParser(omitted)
			continue
		}
		// A fault the validator's own rules report, at the object and with its
		// specification link, leaves the parser's copy out.
		if se, ok := errors.AsType[*parser.StructureError](parseErr); ok && reportedByValidator(se.Kind) {
			continue
		}
		v.errs.Offer(&result.Errors, ValidationError{
			Path:     "document",
			Message:  parseErr.Error(),
			Severity: SeverityError,
		})
	}

	// Add parser warnings to validation result
	for _, warning := range parseResult.Warnings {
		v.warns.Offer(&result.Warnings, ValidationError{
			Path:     "document",
			Message:  warning,
			Severity: SeverityWarning,
		})
	}

	// Perform additional validation based on OAS version
	// Check both version and document type to ensure consistency
	if parseResult.IsOAS2() {
		if doc, ok := parseResult.OAS2Document(); ok {
			v.validateOAS2(doc, result)
		} else {
			return nil, fmt.Errorf("validator: failed to cast document to OAS2Document")
		}
	} else if parseResult.IsOAS3() {
		if doc, ok := parseResult.OAS3Document(); ok {
			v.validateOAS3(doc, result)
		} else {
			return nil, fmt.Errorf("validator: failed to cast document to OAS3Document")
		}
	} else {
		// in reality this should never happen, since the parser's `Parse` would have errored as well
		return nil, fmt.Errorf("validator: unsupported OAS version: %s", parseResult.OASVersion)
	}

	v.validateNumbersAreFinite(parseResult.Data, result)

	// The rules walk Go maps, so the order the issues were found in changes from
	// run to run. Ordering them makes the same document give the same result,
	// and the issues kept under a limit are the first in that order.
	result.OmittedErrors = v.errs.Finish(&result.Errors) + notListed
	result.ErrorCount = len(result.Errors) + result.OmittedErrors
	result.Valid = result.ErrorCount == 0

	// Filter warnings if not included
	if v.IncludeWarnings {
		result.OmittedWarnings = v.warns.Finish(&result.Warnings)
		result.WarningCount = len(result.Warnings) + result.OmittedWarnings
	} else {
		result.Warnings = nil
	}

	return result, nil
}

// Validate validates an OpenAPI specification file
func (v *Validator) Validate(specPath string) (*ValidationResult, error) {
	// Create parser and configure it
	p := parser.New()
	p.ValidateStructure = v.ValidateStructure
	if v.UserAgent != "" {
		p.UserAgent = v.UserAgent
	}

	// Parse the document
	parseResult, err := p.Parse(specPath)
	if err != nil {
		return nil, fmt.Errorf("validator: failed to parse specification: %w", err)
	}

	return v.ValidateParsed(*parseResult)
}

// compareIssues is the order of a result's issues, which its keepers put them in:
// by path, then message, then the fields that remain (field, spec reference,
// value), so that two issues differing only in those keep the same order
// whichever order they were found in. Paths and messages compare through
// docpath.Compare, so list entries come in index order (parameters[2] before
// parameters[10]), in a message as well, which is where an issue from the
// parser's structure check names its place (#844). The value is compared last, by
// its printed form, and only when everything before it matches.
func compareIssues(a, b ValidationError) int {
	if c := cmp.Or(docpath.Compare(a.Path, b.Path), docpath.Compare(a.Message, b.Message),
		strings.Compare(a.Field, b.Field), strings.Compare(a.SpecRef, b.SpecRef)); c != 0 {
		return c
	}
	return strings.Compare(fmt.Sprint(a.Value), fmt.Sprint(b.Value))
}

// issueOverhead stands for what an issue holds beside its text, so that issues
// with next to no text are limited by size as well.
const issueOverhead = 64

// issueSize is about how much text output writes for an issue. The value and the
// operation are the document's own strings, which many issues share and which
// cost nothing to hold, but String, ToParseResult and the JSON of a result write
// them again for each issue. The other texts are constants.
func issueSize(issue ValidationError) int {
	size := len(issue.Path) + len(issue.Message) + issueOverhead + issuecap.ValueSize(issue.Value)
	if op := issue.OperationContext; op != nil {
		size += len(op.Method) + len(op.Path) + len(op.OperationID)
	}
	return size
}

// newKeeper returns what keeps the errors, or the warnings, of one run within
// its limits.
func (v *Validator) newKeeper() issuecap.Keeper[ValidationError] {
	return issuecap.Keeper[ValidationError]{
		Max:      issuecap.Limit(v.MaxIssues, issuecap.DefaultMax),
		MaxBytes: issuecap.Limit(v.MaxIssueBytes, issuecap.DefaultMaxBytes),
		Size:     issueSize,
		Compare:  compareIssues,
	}
}
