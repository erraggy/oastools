package builder

import (
	"context"
	"net/http"
	"time"

	"github.com/erraggy/oastools/httpvalidator"
	"github.com/erraggy/oastools/parser"
)

// HandlerFunc is the signature for operation handlers.
// The Request contains validated parameters and the raw http.Request.
// The Response interface allows type-safe response construction.
type HandlerFunc func(ctx context.Context, req *Request) Response

// Request contains validated request data passed to operation handlers.
type Request struct {
	// HTTPRequest is the original HTTP request. Its Body is left readable from
	// the start, whatever the server read of it: the whole body, or the bytes
	// that arrived and then the read error when the read failed. Closing it
	// closes the original body.
	HTTPRequest *http.Request

	// PathParams contains the extracted and validated path parameters.
	// Keys are parameter names, values are deserialized values.
	PathParams map[string]any

	// QueryParams contains the extracted and validated query parameters.
	// With validation disabled, the dispatcher uses the URL-decoded keys from
	// r.URL.Query(). For ?f%5Ba%5D=1&n=2&n=3, QueryParams["f[a]"] == "1"
	// and QueryParams["n"] holds []string{"2", "3"}.
	QueryParams map[string]any

	// HeaderParams contains the extracted and validated header parameters.
	// With validation disabled, this map is empty. Handlers can read
	// headers directly from req.HTTPRequest.Header.
	HeaderParams map[string]any

	// CookieParams contains the extracted and validated cookie parameters.
	// With validation disabled, this map is empty. Handlers can read
	// cookies directly from req.HTTPRequest.Cookie(name).
	CookieParams map[string]any

	// Body is the unmarshaled request body (typically a map or struct).
	Body any

	// RawBody is the raw request body bytes. It is nil for a multipart body
	// (read it with HTTPRequest.FormFile), for a body over 10 MiB, and for a
	// body that failed to read. HTTPRequest.Body reads it in each case (for a
	// failed read, the bytes that arrived and then the error).
	RawBody []byte

	// OperationID is the operation ID for this request.
	OperationID string

	// MatchedPath is the OpenAPI path template that matched (e.g., "/pets/{petId}").
	MatchedPath string
}

// Response is implemented by response types.
// All response helpers return types that implement this interface.
type Response interface {
	// StatusCode returns the HTTP status code.
	StatusCode() int

	// Headers returns the HTTP headers to include in the response.
	Headers() http.Header

	// Body returns the response body (may be nil for no-content responses).
	Body() any

	// WriteTo writes the response to the ResponseWriter.
	WriteTo(w http.ResponseWriter) error
}

// ServerResult contains the built server and related artifacts.
type ServerResult struct {
	// Handler is the HTTP handler ready to serve requests.
	Handler http.Handler

	// Spec is the built OAS document (*parser.OAS3Document or *parser.OAS2Document).
	Spec any

	// ParseResult is the parse result for compatibility with other packages.
	ParseResult *parser.ParseResult

	// Validator is the httpvalidator instance (nil if validation is disabled).
	Validator *httpvalidator.Validator
}

// Middleware wraps handlers with additional behavior.
type Middleware func(http.Handler) http.Handler

// RouterStrategy defines how paths are matched to handlers.
// The stdlib router, which WithStdlibRouter selects, is its only implementation:
// Build takes an unexported route type, so packages outside builder cannot
// implement it.
type RouterStrategy interface {
	// Build creates an http.Handler that routes requests to the dispatcher.
	// Returns an error if the routes cannot be configured (e.g., invalid path patterns).
	Build(routes []operationRoute, dispatcher http.Handler) (http.Handler, error)

	// PathParam extracts a path parameter from the request context.
	PathParam(r *http.Request, name string) string
}

// ErrorHandler handles errors during request processing.
type ErrorHandler func(w http.ResponseWriter, r *http.Request, err error)

// operationRoute represents a registered route.
type operationRoute struct {
	Method      string // empty for a path that has no operation
	Path        string
	OperationID string
	Handler     HandlerFunc
}

// ValidationConfig configures request validation.
type ValidationConfig struct {
	// IncludeRequestValidation enables request validation (default: true).
	IncludeRequestValidation bool

	// IncludeResponseValidation requests response validation, which the
	// server does not perform.
	//
	// Deprecated: IncludeResponseValidation has no effect: the server does not validate responses. It will be removed in a future release.
	IncludeResponseValidation bool

	// StrictMode treats warnings as errors (default: false).
	StrictMode bool

	// OnValidationError is called when validation fails for a request that
	// matched an operation. An unmatched path or method never reaches
	// validation; it gets the 404 or 405 response instead.
	// If nil, a default JSON error response is returned. It lists the errors the
	// result kept, and counts any others as omitted_errors.
	OnValidationError ValidationErrorHandler
}

// ValidationErrorHandler handles validation failures.
type ValidationErrorHandler func(w http.ResponseWriter, r *http.Request, result *httpvalidator.RequestValidationResult)

// DefaultValidationConfig returns sensible defaults for validation.
func DefaultValidationConfig() ValidationConfig {
	return ValidationConfig{
		IncludeRequestValidation: true,
		StrictMode:               false,
		OnValidationError:        nil,
	}
}

// serverBuilderConfig holds configuration for the ServerBuilder.
type serverBuilderConfig struct {
	router           RouterStrategy
	errorHandler     ErrorHandler
	enableValidation bool
	validationConfig ValidationConfig
	notFoundHandler  http.Handler
	methodNotAllowed http.Handler
	enableRecovery   bool
	pathPrefix       *string
	requestLogger    func(method, path string, status int, duration time.Duration)
}

// defaultServerBuilderConfig returns default server builder configuration.
func defaultServerBuilderConfig() serverBuilderConfig {
	return serverBuilderConfig{
		router:           &stdlibRouter{},
		errorHandler:     defaultErrorHandler,
		enableValidation: true,
		validationConfig: DefaultValidationConfig(),
	}
}

// defaultErrorHandler is the default error handler for the server.
// Note: This handler intentionally does not expose internal error details to clients.
// For debugging purposes, configure a custom error handler via WithErrorHandler that
// logs the error internally while returning a safe message to clients.
func defaultErrorHandler(w http.ResponseWriter, _ *http.Request, _ error) {
	http.Error(w, "internal server error", http.StatusInternalServerError)
}
