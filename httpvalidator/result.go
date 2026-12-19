package httpvalidator

import (
	"cmp"
	"slices"
	"strings"

	"github.com/erraggy/oastools/internal/issues"
	"github.com/erraggy/oastools/internal/severity"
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

	// Errors contains all validation errors found, ordered by path (an array
	// index by its number), then message.
	Errors []ValidationError

	// Warnings contains best-practice warnings (if IncludeWarnings is enabled),
	// in the same order.
	Warnings []ValidationError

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
}

// ResponseValidationResult contains the results of validating an HTTP response
// against an OpenAPI specification.
type ResponseValidationResult struct {
	// Valid is true if the response passes all validation checks.
	Valid bool

	// Errors contains all validation errors found, ordered by path (an array
	// index by its number), then message.
	Errors []ValidationError

	// Warnings contains best-practice warnings (if IncludeWarnings is enabled),
	// in the same order.
	Warnings []ValidationError

	// StatusCode is the HTTP status code of the response.
	StatusCode int

	// ContentType is the Content-Type of the response.
	ContentType string

	// MatchedPath is the OpenAPI path template that matched the original request.
	MatchedPath string

	// MatchedMethod is the HTTP method of the original request.
	MatchedMethod string
}

// newRequestResult creates a new RequestValidationResult with initialized maps.
func newRequestResult() *RequestValidationResult {
	return &RequestValidationResult{
		Valid:        true,
		PathParams:   make(map[string]any),
		QueryParams:  make(map[string]any),
		HeaderParams: make(map[string]any),
		CookieParams: make(map[string]any),
	}
}

// newResponseResult creates a new ResponseValidationResult.
func newResponseResult() *ResponseValidationResult {
	return &ResponseValidationResult{
		Valid: true,
	}
}

// addError adds an error to the request result and marks it as invalid.
func (r *RequestValidationResult) addError(path, message string, sev Severity) {
	r.Valid = false
	r.Errors = append(r.Errors, ValidationError{
		Path:     path,
		Message:  message,
		Severity: sev,
	})
}

// addWarning adds a warning to the request result.
func (r *RequestValidationResult) addWarning(path, message string) {
	r.Warnings = append(r.Warnings, ValidationError{
		Path:     path,
		Message:  message,
		Severity: SeverityWarning,
	})
}

// addError adds an error to the response result and marks it as invalid.
func (r *ResponseValidationResult) addError(path, message string, sev Severity) {
	r.Valid = false
	r.Errors = append(r.Errors, ValidationError{
		Path:     path,
		Message:  message,
		Severity: sev,
	})
}

// addWarning adds a warning to the response result.
func (r *ResponseValidationResult) addWarning(path, message string) {
	r.Warnings = append(r.Warnings, ValidationError{
		Path:     path,
		Message:  message,
		Severity: SeverityWarning,
	})
}

// sortIssues puts issues in the order every result returns them in: by path,
// then message, then severity. Paths and messages compare through
// comparePaths, so array items come in index order, as do two "allOf[i]
// validation failed" messages at one path. A path begins with where in the message the
// issue lies (path, query, header, cookie, requestBody, response), so issues
// are grouped by location, and the order does not depend on the order any map
// was ranged in. An "allOf[i] validation failed" message is reported at the
// path of the value, so it sorts before the errors found below that path.
func sortIssues(issues []ValidationError) {
	slices.SortStableFunc(issues, func(a, b ValidationError) int {
		return cmp.Or(comparePaths(a.Path, b.Path), comparePaths(a.Message, b.Message),
			cmp.Compare(a.Severity, b.Severity))
	})
}

// comparePaths orders two paths so that array items come in index order:
// requestBody[2] before requestBody[11]. It compares the paths one element at a
// time, where an element is an index (a run of ASCII digits that follows [ and
// is closed by ]) or else a single byte. Two indexes compare by number, and
// equal numbers by their digits, so [01] comes before [1]. An index comes
// before any byte except one below '0', and two bytes compare as bytes, so two
// paths with no index compare as plain text. A path that runs out first comes
// first. Comparing element by element, rather than reading an index wherever
// one path has it, keeps the order transitive.
func comparePaths(a, b string) int {
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		endA, indexA := pathElement(a, i)
		endB, indexB := pathElement(b, j)
		switch {
		case indexA && indexB:
			if c := cmp.Or(compareIndexes(a[i:endA], b[j:endB]), strings.Compare(a[i:endA], b[j:endB])); c != 0 {
				return c
			}
		case indexA:
			if b[j] < '0' {
				return 1
			}
			return -1
		case indexB:
			if a[i] < '0' {
				return -1
			}
			return 1
		case a[i] != b[j]:
			return cmp.Compare(a[i], b[j])
		}
		i, j = endA, endB
	}
	return cmp.Compare(len(a)-i, len(b)-j)
}

// pathElement returns where the element of path starting at i ends, and
// whether it is an index: a run of ASCII digits that follows [ and is closed
// by ].
func pathElement(path string, i int) (end int, index bool) {
	if i > 0 && path[i-1] == '[' && isASCIIDigit(path[i]) {
		end = i + 1
		for end < len(path) && isASCIIDigit(path[end]) {
			end++
		}
		if end < len(path) && path[end] == ']' {
			return end, true
		}
	}
	return i + 1, false
}

// compareIndexes compares two runs of ASCII digits by the numbers they write.
func compareIndexes(a, b string) int {
	a, b = strings.TrimLeft(a, "0"), strings.TrimLeft(b, "0")
	return cmp.Or(cmp.Compare(len(a), len(b)), strings.Compare(a, b))
}

func isASCIIDigit(c byte) bool {
	return '0' <= c && c <= '9'
}

// sortIssues orders the result's errors and warnings.
func (r *RequestValidationResult) sortIssues() {
	sortIssues(r.Errors)
	sortIssues(r.Warnings)
}

// sortIssues orders the result's errors and warnings.
func (r *ResponseValidationResult) sortIssues() {
	sortIssues(r.Errors)
	sortIssues(r.Warnings)
}
