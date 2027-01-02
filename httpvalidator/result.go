package httpvalidator

import (
	"cmp"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/issues"
	"github.com/erraggy/oastools/internal/severity"
	"github.com/erraggy/oastools/parser"
)

// ValidationError represents a single HTTP validation issue.
// This is an alias to issues.Issue for consistency with other oastools packages.
type ValidationError = issues.Issue

// Severity levels for validation errors.
type Severity = severity.Severity

// Severity constants re-exported for convenience.
const (
	SeverityError    = severity.SeverityError
	SeverityWarning  = severity.SeverityWarning
	SeverityInfo     = severity.SeverityInfo
	SeverityCritical = severity.SeverityCritical
)

// ValidationLocation indicates where in the HTTP message the error occurred.
type ValidationLocation string

// Validation location constants.
const (
	LocationPath        ValidationLocation = "path"
	LocationQuery       ValidationLocation = "query"
	LocationHeader      ValidationLocation = "header"
	LocationCookie      ValidationLocation = "cookie"
	LocationRequestBody ValidationLocation = "requestBody"
	LocationResponse    ValidationLocation = "response"
)

// RequestValidationResult contains the results of validating an HTTP request
// against an OpenAPI specification.
type RequestValidationResult struct {
	// Valid is true if the request passes all validation checks.
	Valid bool

	// Errors contains the validation errors found, ordered by path (an array
	// index by its number), then message. It holds the first of them, within the
	// limits of the run (see Validator.MaxIssues). Valid speaks of every error.
	Errors []ValidationError

	// Warnings contains best-practice warnings (if IncludeWarnings is enabled),
	// in the same order and within the same limits.
	Warnings []ValidationError

	// OmittedErrors is how many errors were found and not kept in Errors, since
	// the limits were reached: len(Errors)+OmittedErrors were found in all.
	OmittedErrors int `json:",omitempty" yaml:",omitempty"`
	// OmittedWarnings is the same for Warnings.
	OmittedWarnings int `json:",omitempty" yaml:",omitempty"`

	// MatchedPath is the OpenAPI path template that matched the request
	// (e.g., "/pets/{petId}"). Empty if no path matched.
	MatchedPath string

	// MatchedMethod is the HTTP method of the request (e.g., "GET", "POST").
	MatchedMethod string

	// PathParams contains the extracted and validated path parameters.
	// Keys are parameter names, values are the deserialized values.
	PathParams map[string]any

	// QueryParams contains the extracted and validated query parameters.
	QueryParams map[string]any

	// HeaderParams contains the extracted and validated header parameters.
	HeaderParams map[string]any

	// CookieParams contains the extracted and validated cookie parameters.
	CookieParams map[string]any

	// errs and warns decide what Errors and Warnings keep, until finish.
	errs, warns keptIssues
	// schemaWarnings is whether validating against a schema may add warnings.
	schemaWarnings bool
}

// ResponseValidationResult contains the results of validating an HTTP response
// against an OpenAPI specification.
type ResponseValidationResult struct {
	// Valid is true if the response passes all validation checks.
	Valid bool

	// Errors contains the validation errors found, ordered by path (an array
	// index by its number), then message. It holds the first of them, within the
	// limits of the run (see Validator.MaxIssues). Valid speaks of every error.
	Errors []ValidationError

	// Warnings contains best-practice warnings (if IncludeWarnings is enabled),
	// in the same order and within the same limits.
	Warnings []ValidationError

	// OmittedErrors is how many errors were found and not kept in Errors, since
	// the limits were reached: len(Errors)+OmittedErrors were found in all.
	OmittedErrors int `json:",omitempty" yaml:",omitempty"`
	// OmittedWarnings is the same for Warnings.
	OmittedWarnings int `json:",omitempty" yaml:",omitempty"`

	// StatusCode is the HTTP status code of the response.
	StatusCode int

	// ContentType is the Content-Type of the response.
	ContentType string

	// MatchedPath is the OpenAPI path template that matched the original request.
	MatchedPath string

	// MatchedMethod is the HTTP method of the original request.
	MatchedMethod string

	// errs and warns decide what Errors and Warnings keep, until finish.
	errs, warns keptIssues
	// schemaWarnings is whether validating against a schema may add warnings.
	schemaWarnings bool
}

// newRequestResult creates a new RequestValidationResult with initialized maps,
// which keeps every issue.
func newRequestResult() *RequestValidationResult {
	return &RequestValidationResult{
		Valid:        true,
		PathParams:   make(map[string]any),
		QueryParams:  make(map[string]any),
		HeaderParams: make(map[string]any),
		CookieParams: make(map[string]any),
	}
}

// newResponseResult creates a new ResponseValidationResult, which keeps every
// issue.
func newResponseResult() *ResponseValidationResult {
	return &ResponseValidationResult{
		Valid: true,
	}
}

// addError adds an error to the request result and marks it as invalid.
func (r *RequestValidationResult) addError(path, message string, sev Severity) {
	r.Valid = false
	r.errs.offer(&r.Errors, ValidationError{
		Path:     path,
		Message:  message,
		Severity: sev,
	})
}

// addWarning adds a warning to the request result.
func (r *RequestValidationResult) addWarning(path, message string) {
	r.warns.offer(&r.Warnings, ValidationError{
		Path:     path,
		Message:  message,
		Severity: SeverityWarning,
	})
}

// addError adds an error to the response result and marks it as invalid.
func (r *ResponseValidationResult) addError(path, message string, sev Severity) {
	r.Valid = false
	r.errs.offer(&r.Errors, ValidationError{
		Path:     path,
		Message:  message,
		Severity: sev,
	})
}

// addWarning adds a warning to the response result.
func (r *ResponseValidationResult) addWarning(path, message string) {
	r.warns.offer(&r.Warnings, ValidationError{
		Path:     path,
		Message:  message,
		Severity: SeverityWarning,
	})
}

// addSchemaErrors adds what is wrong with data under schema, and marks the
// request as invalid if anything is.
func (r *RequestValidationResult) addSchemaErrors(v *SchemaValidator, data any, schema *parser.Schema, path string) {
	to := schemaIssues{in: inRequest, kept: &r.errs, list: &r.Errors}
	if r.schemaWarnings {
		to.warns, to.warnings = &r.warns, &r.Warnings
	}
	if !v.check(data, schema, path, to) {
		r.Valid = false
	}
}

// addSchemaErrors adds what is wrong with data under schema, and marks the
// response as invalid if anything is.
func (r *ResponseValidationResult) addSchemaErrors(v *SchemaValidator, data any, schema *parser.Schema, path string) {
	to := schemaIssues{in: inResponse, kept: &r.errs, list: &r.Errors}
	if r.schemaWarnings {
		to.warns, to.warnings = &r.warns, &r.Warnings
	}
	if !v.check(data, schema, path, to) {
		r.Valid = false
	}
}

// compareIssues gives the order every result returns issues in: by path, then
// message, then severity. Paths and messages compare through docpath.Compare, so
// array items come in index order, as do two "allOf[i] validation failed"
// messages at one path. A path begins with where in the message the issue lies
// (path, query, header, cookie, requestBody, response), so issues are grouped by
// location, and the order does not depend on the order any map was ranged in. An
// "allOf[i] validation failed" message is reported at the path of the value, so
// it sorts before the errors found below that path.
func compareIssues(a, b ValidationError) int {
	return cmp.Or(docpath.Compare(a.Path, b.Path), docpath.Compare(a.Message, b.Message),
		cmp.Compare(a.Severity, b.Severity))
}

// finish leaves in the result the issues it keeps, in order, and counts the
// others.
func (r *RequestValidationResult) finish() {
	r.OmittedErrors = r.errs.finish(&r.Errors)
	r.OmittedWarnings = r.warns.finish(&r.Warnings)
}

// finish leaves in the result the issues it keeps, in order, and counts the
// others.
func (r *ResponseValidationResult) finish() {
	r.OmittedErrors = r.errs.finish(&r.Errors)
	r.OmittedWarnings = r.warns.finish(&r.Warnings)
}
