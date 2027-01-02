package httpvalidator

import (
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/erraggy/oastools/internal/httputil"
	"github.com/erraggy/oastools/internal/paramutil"
	"github.com/erraggy/oastools/internal/stringutil"
	"github.com/erraggy/oastools/parser"
)

// Validator validates HTTP requests and responses against an OpenAPI specification.
// It supports both OAS 2.0 (Swagger) and OAS 3.x specifications.
//
// Create a Validator using the New function:
//
//	parsed, _ := parser.ParseWithOptions(parser.WithFilePath("openapi.yaml"))
//	v, err := httpvalidator.New(parsed)
//	if err != nil {
//	    log.Fatal(err)
//	}
//
//	result, err := v.ValidateRequest(req)
//	if !result.Valid {
//	    // Handle validation errors
//	}
type Validator struct {
	// parsed holds the parsed OpenAPI specification
	parsed *parser.ParseResult

	// params follows parameter references
	params paramutil.Resolver

	// operationParams holds the parameters each operation of the document takes,
	// resolved once by New. It is read-only afterwards. It is nil in a Validator
	// made for one request, which is never shared: that one records here the
	// operation its request reaches, when the operation takes parameters.
	operationParams map[operationKey]*operationParameters

	// matcher finds the path a request names
	matcher *RequestMatcher

	// schemaValidator handles JSON Schema validation of data
	schemaValidator *SchemaValidator

	// sensitiveSchemaValidator handles validation of potentially sensitive data
	// (headers, cookies) with value redaction in error messages
	sensitiveSchemaValidator *SchemaValidator

	// PathPrefix is the one prefix a request path has in front of the paths of
	// the document, as req.URL.Path spells it: "/v1", or "" for none. It is for a
	// deployment whose proxy or router adds, changes or removes the base path
	// before the request arrives. A path without the prefix matches nothing, and
	// neither does any path when the prefix is not empty and does not begin with
	// a slash.
	//
	// Nil, the default, reads the document: a path is served under the path of a
	// server url, or the OAS 2.0 basePath (see [RequestMatcher]).
	PathPrefix *string

	// IncludeWarnings determines whether to include best practice warnings
	// in validation results. Default is true.
	IncludeWarnings bool

	// StrictMode enables stricter validation behavior:
	// - Rejects requests with unknown query parameters
	// - Rejects requests with unknown headers
	// - Rejects responses with undocumented status codes
	StrictMode bool

	// MaxIssues is the most errors, and the most warnings, a result keeps. The
	// sender of a request chooses how many values in it are wrong, so a list of
	// every error is as large as the sender likes. A run finds every error and
	// keeps the first ones in the order of the result, and counts the rest
	// (OmittedErrors and OmittedWarnings of the result). Zero is the default,
	// 10,000, and a negative number is no limit. The default is lower than that
	// of the packages that read a document, since a remote party chooses a
	// request.
	MaxIssues int

	// MaxIssueBytes is about how much text the errors, and the warnings, a result
	// keeps may hold: the path and the message of each, and 64 bytes for the
	// issue itself. The issue that reaches it is the last one kept, so a result
	// always keeps one. Zero is the default, 16 MiB, lower for the same reason,
	// and a negative number is no limit.
	MaxIssueBytes int

	// maxBodySize is the maximum body size in bytes. 0 means default (10 MiB).
	maxBodySize int64
}

// defaultMaxBodySize is the default max body size (10 MiB).
const defaultMaxBodySize int64 = 10 * 1024 * 1024

// validationFlags holds snapshotted copies of mutable Validator fields.
// By copying StrictMode and IncludeWarnings at the start of each public
// validation method, we ensure consistent behavior throughout a single
// call even if another goroutine mutates the Validator concurrently.
type validationFlags struct {
	strictMode      bool
	includeWarnings bool
}

// New creates a new HTTP Validator from a parsed OpenAPI specification.
// It refuses a specification holding a value of the wrong type, since it could not
// enforce what that value says.
//
// Treat the document as fixed once New returns, and create a new Validator to
// validate against an edited one. New compiles a matcher for each path and
// resolves each operation's parameters (the path item's merged with the
// operation's own, each $ref followed), so a later edit to the paths, to a
// path item or to a parameter list reaches the Validator partly or not at all.
// One Validator may validate requests and responses from many goroutines at
// once.
//
// Returns an error if the parsed result is nil or contains invalid path templates.
func New(parsed *parser.ParseResult) (*Validator, error) {
	return newValidator(parsed, true)
}

// newValidator is New. A Validator made to validate a single request or
// response leaves resolveAll false, so only the operation that request
// reaches has its parameters resolved, when it reaches it.
func newValidator(parsed *parser.ParseResult, resolveAll bool) (*Validator, error) {
	if parsed == nil {
		return nil, fmt.Errorf("httpvalidator: parsed result cannot be nil")
	}
	if err := parsed.InvalidTypeError(); err != nil {
		return nil, fmt.Errorf("httpvalidator: the specification holds a value of the wrong type, whose constraint would not be enforced: %w", err)
	}

	v := &Validator{
		parsed:                   parsed,
		params:                   parameterResolver(parsed),
		schemaValidator:          NewSchemaValidator(),
		sensitiveSchemaValidator: NewRedactingSchemaValidator(),
		IncludeWarnings:          true,
		StrictMode:               false,
	}

	v.schemaValidator.access = accessRuleFor(parsed.OASVersion)
	v.sensitiveSchemaValidator.access = v.schemaValidator.access
	if parsed.OASVersion == parser.OASVersion20 {
		// Not for headers and cookies, which the redacting validator reads: neither
		// can be null.
		v.schemaValidator.xNullable = true
	}

	// Compiles a matcher for every path
	matcher, err := NewRequestMatcher(parsed)
	if err != nil {
		return nil, err
	}
	v.matcher = matcher

	if resolveAll {
		v.initOperationParams()
	}

	return v, nil
}

// operationKey names one operation under one path template: an operation is
// given the parameters of the path item it is reached through.
type operationKey struct {
	path string
	op   *parser.Operation
}

// operationParameters is what an operation takes: every parameter, and the
// same parameters by location, each in the order getParameters returns them.
type operationParameters struct {
	all                                         []*parser.Parameter
	path, query, header, cookie, formData, body []*parser.Parameter
}

// noParameters is what an operation that takes no parameters is given.
var noParameters = &operationParameters{}

// newOperationParameters groups params by location.
func newOperationParameters(params []*parser.Parameter) *operationParameters {
	if len(params) == 0 {
		return noParameters
	}
	op := &operationParameters{all: params}
	for _, p := range params {
		if list := op.at(p.In); list != nil {
			*list = append(*list, p)
		}
	}
	return op
}

// at returns the list holding the parameters at location, or nil for a
// location no version of the specification has.
func (op *operationParameters) at(location string) *[]*parser.Parameter {
	switch location {
	case parser.ParamInPath:
		return &op.path
	case parser.ParamInQuery:
		return &op.query
	case parser.ParamInHeader:
		return &op.header
	case parser.ParamInCookie:
		return &op.cookie
	case parser.ParamInFormData:
		return &op.formData
	case parser.ParamInBody:
		return &op.body
	}
	return nil
}

// initOperationParams resolves the parameters of every operation in the
// document, so a request reads them instead of merging and following $refs.
func (v *Validator) initOperationParams() {
	paths := pathsOf(v.parsed)
	v.operationParams = make(map[operationKey]*operationParameters)
	for template, item := range paths {
		if item == nil {
			continue
		}
		// Every operation getOperation can return, whatever the version: it
		// decides which ones a request reaches.
		for _, op := range parser.GetOperations(item, parser.OASVersion320) {
			if op == nil {
				continue
			}
			key := operationKey{path: template, op: op}
			if _, done := v.operationParams[key]; !done {
				v.operationParams[key] = newOperationParameters(v.resolveParameters(item, op))
			}
		}
	}
}

// truncateForError truncates a string to maxLen and adds "..." if truncated.
// This prevents user-supplied data from bloating error messages or being used
// for log injection attacks.
func truncateForError(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}

// maxErrorValueLen is the maximum length of a user-supplied value in error messages.
const maxErrorValueLen = 200

// maxBodySizeOrDefault returns the configured max body size, or the default (10 MiB).
func (v *Validator) maxBodySizeOrDefault() int64 {
	if v.maxBodySize > 0 {
		return v.maxBodySize
	}
	return defaultMaxBodySize
}

// getPathItem returns the PathItem for the given path template.
func (v *Validator) getPathItem(pathTemplate string) *parser.PathItem {
	return pathsOf(v.parsed)[pathTemplate]
}

// getOperation returns the Operation for the given path and HTTP method.
func (v *Validator) getOperation(pathTemplate, method string) *parser.Operation {
	return operationOf(v.parsed, pathTemplate, method)
}

// operationOf returns the Operation a parsed document has for a path template and
// an HTTP method, or nil.
//
// A fixed-field method matches whatever its capitalization, in a document whose
// version has the field: TRACE from OAS 3.0 and QUERY from 3.2. The custom
// methods of additionalOperations exist from 3.2 too, and one matches only the
// key spelled exactly as sent, which is what the specification says the key is.
// A method naming a fixed field never reaches additionalOperations, so an entry
// keyed GET or get answers no request.
func operationOf(parsed *parser.ParseResult, pathTemplate, method string) *parser.Operation {
	pathItem := pathsOf(parsed)[pathTemplate]
	if pathItem == nil {
		return nil
	}

	switch strings.ToUpper(method) {
	case http.MethodGet:
		return pathItem.Get
	case http.MethodPost:
		return pathItem.Post
	case http.MethodPut:
		return pathItem.Put
	case http.MethodDelete:
		return pathItem.Delete
	case http.MethodPatch:
		return pathItem.Patch
	case http.MethodHead:
		return pathItem.Head
	case http.MethodOptions:
		return pathItem.Options
	case http.MethodTrace:
		if !admits(parsed.OASVersion, parser.OASVersion300) {
			return nil
		}
		return pathItem.Trace
	case methodQuery:
		if !admits(parsed.OASVersion, parser.OASVersion320) {
			return nil
		}
		return pathItem.Query
	default:
		if !admits(parsed.OASVersion, parser.OASVersion320) {
			return nil
		}
		return pathItem.AdditionalOperations[method]
	}
}

// methodQuery is the QUERY method, which net/http names no constant for.
const methodQuery = "QUERY"

// admits reports whether a document's version is at least since, the version
// that introduced a field. A document that names no version, as one built in
// Go may, has every field it holds.
func admits(version, since parser.OASVersion) bool {
	return version == parser.Unknown || version >= since
}

// operationPath names the operation a request asked for, where the path has
// none for its method: the fixed field's name, or a custom method as sent.
func operationPath(matchedPath, method string) string {
	if fixed, ok := httputil.FixedFieldMethod(method); ok {
		method = fixed
	}
	return matchedPath + "." + method
}

// findMatchedOperation finds the matching path and operation for a request.
// It updates the result with matched path/method and adds errors if not found.
// Returns the operation or nil if not found.
func (v *Validator) findMatchedOperation(req *http.Request, result *ResponseValidationResult) *parser.Operation {
	matchedPath, under, pathParams, err := v.matcher.match(v.PathPrefix, req.Method, req.URL.Path)
	if err != nil {
		result.addError("request.path", err.Error(), SeverityError)
		return nil
	}
	if err := v.matcher.conflict(v.PathPrefix, req, matchedPath, under, pathParams); err != nil {
		result.addError("request.path", err.Error(), SeverityError)
		return nil
	}
	result.MatchedPath = matchedPath
	result.MatchedMethod = req.Method

	operation := v.getOperation(matchedPath, req.Method)
	if operation == nil {
		result.addError(
			operationPath(matchedPath, req.Method),
			fmt.Sprintf("no operation found for %s %s", stringutil.Quoted(req.Method), stringutil.QuotedPath(matchedPath)),
			SeverityError,
		)
		return nil
	}
	return operation
}

// getParameters returns the parameters an operation takes: the path item's, with
// the operation's own overriding the one of the same name and location. A $ref
// that cannot be followed has neither, so it is left out.
// The result is shared, so a caller must not change it.
func (v *Validator) getParameters(pathTemplate string, operation *parser.Operation) []*parser.Parameter {
	return v.parametersOf(pathTemplate, operation).all
}

// getParametersByLocation returns parameters filtered by location (path, query,
// header, cookie). The result is shared, so a caller must not change it.
func (v *Validator) getParametersByLocation(pathTemplate string, operation *parser.Operation, location string) []*parser.Parameter {
	if list := v.parametersOf(pathTemplate, operation).at(location); list != nil {
		return *list
	}
	return nil
}

// parametersOf returns what New resolved for the operation, or resolves it now
// for an operation New did not see. A Validator made for one request resolves
// the operation that request reaches once, and reads it from then on.
func (v *Validator) parametersOf(pathTemplate string, operation *parser.Operation) *operationParameters {
	key := operationKey{path: pathTemplate, op: operation}
	if params, ok := v.operationParams[key]; ok {
		return params
	}
	params := newOperationParameters(v.resolveParameters(v.getPathItem(pathTemplate), operation))
	if v.operationParams == nil && params != noParameters {
		v.operationParams = map[operationKey]*operationParameters{key: params}
	}
	return params
}

// resolveParameters merges a path item's parameters with an operation's own
// through the resolver. A $ref that cannot be followed is left out.
func (v *Validator) resolveParameters(pathItem *parser.PathItem, operation *parser.Operation) []*parser.Parameter {
	var pathLevel, own []*parser.Parameter
	if pathItem != nil {
		pathLevel = pathItem.Parameters
	}
	if operation != nil {
		own = operation.Parameters
	}
	return slices.DeleteFunc(v.params.Effective(pathLevel, own), func(p *parser.Parameter) bool {
		return p.Ref != ""
	})
}

// keptIssues returns what keeps the errors, or the warnings, of one result
// within the Validator's limits.
func (v *Validator) keptIssues() keptIssues {
	return newKeptIssues(v.MaxIssues, v.MaxIssueBytes)
}

// ValidateRequest validates an HTTP request against the OpenAPI specification.
// It checks path parameters, query parameters, headers, cookies, and request body.
//
// Returns a RequestValidationResult containing validation errors and extracted parameters.
// The error return is reserved for internal errors. Validation errors, and a body
// that cannot be read, are reported in the result. The body is left readable:
// whatever validation read is put back in front of it.
func (v *Validator) ValidateRequest(req *http.Request) (*RequestValidationResult, error) {
	// Snapshot mutable fields so concurrent mutations cannot cause
	// inconsistent behavior within a single validation call.
	flags := validationFlags{
		strictMode:      v.StrictMode,
		includeWarnings: v.IncludeWarnings,
	}

	result := newRequestResult()
	result.errs, result.warns = v.keptIssues(), v.keptIssues()
	result.schemaWarnings = flags.includeWarnings
	defer result.finish()

	// 1. Find matching path
	matchedPath, under, pathParams, err := v.matcher.match(v.PathPrefix, req.Method, req.URL.Path)
	if err != nil {
		result.addError("request.path", err.Error(), SeverityError)
		return result, nil
	}
	if err := v.matcher.conflict(v.PathPrefix, req, matchedPath, under, pathParams); err != nil {
		result.addError("request.path", err.Error(), SeverityError)
		return result, nil
	}
	result.MatchedPath = matchedPath
	result.MatchedMethod = req.Method

	// 2. Get operation for method
	operation := v.getOperation(matchedPath, req.Method)
	if operation == nil {
		result.addError(
			operationPath(matchedPath, req.Method),
			fmt.Sprintf("method %s not allowed for path %s", stringutil.Quoted(req.Method), stringutil.QuotedPath(matchedPath)),
			SeverityError,
		)
		return result, nil
	}

	// 3. Validate path parameters
	v.validatePathParams(pathParams, matchedPath, operation, result)

	// 4. Validate query parameters
	v.validateQueryParams(req, matchedPath, operation, result, flags)

	// 5. Validate header parameters
	v.validateHeaderParams(req, matchedPath, operation, result, flags)

	// 6. Validate cookie parameters
	v.validateCookieParams(req, matchedPath, operation, result, flags)

	// 7. Validate request body
	v.validateRequestBody(req, matchedPath, operation, result, flags)

	return result, nil
}

// ValidateResponse validates an HTTP response against the OpenAPI specification.
// It checks the status code, response headers, and response body.
//
// The original request is needed to determine which operation's response to validate against.
//
// Returns a ResponseValidationResult containing validation errors.
// The error return is reserved for internal errors. Validation errors, and a body
// that cannot be read, are reported in the result. The body is left readable:
// whatever validation read is put back in front of it.
func (v *Validator) ValidateResponse(req *http.Request, resp *http.Response) (*ResponseValidationResult, error) {
	// Snapshot mutable fields so concurrent mutations cannot cause
	// inconsistent behavior within a single validation call.
	flags := validationFlags{
		strictMode:      v.StrictMode,
		includeWarnings: v.IncludeWarnings,
	}

	result := newResponseResult()
	result.errs, result.warns = v.keptIssues(), v.keptIssues()
	result.schemaWarnings = flags.includeWarnings
	defer result.finish()
	result.StatusCode = resp.StatusCode
	result.ContentType = resp.Header.Get("Content-Type")

	// Find matching path and operation from the original request
	operation := v.findMatchedOperation(req, result)
	if operation == nil {
		return result, nil
	}

	// Validate response
	v.validateResponse(resp, result.MatchedPath, operation, result, flags)

	return result, nil
}

// IsOAS3 returns true if the specification is OAS 3.x.
func (v *Validator) IsOAS3() bool {
	return v.parsed.IsOAS3()
}

// IsOAS2 returns true if the specification is OAS 2.0.
func (v *Validator) IsOAS2() bool {
	return v.parsed.IsOAS2()
}
