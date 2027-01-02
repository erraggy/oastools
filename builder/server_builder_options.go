package builder

import (
	"net/http"
	"time"
)

// ServerBuilderOption configures a ServerBuilder.
type ServerBuilderOption func(*serverBuilderConfig)

// WithRouter sets the routing strategy.
// Default: the stdlib router (net/http with the path matching of httpvalidator), which WithStdlibRouter selects.
func WithRouter(strategy RouterStrategy) ServerBuilderOption {
	return func(cfg *serverBuilderConfig) {
		cfg.router = strategy
	}
}

// WithStdlibRouter uses net/http with the path matching of httpvalidator for routing.
// This is the default and adds no dependencies.
func WithStdlibRouter() ServerBuilderOption {
	return func(cfg *serverBuilderConfig) {
		cfg.router = &stdlibRouter{}
	}
}

// WithoutValidation disables automatic request validation.
// Use when validation is handled elsewhere or for maximum performance.
//
// The dispatcher uses the URL-decoded keys from r.URL.Query() for QueryParams.
// For ?f%5Ba%5D=1&n=2&n=3, QueryParams["f[a]"] == "1" and QueryParams["n"]
// holds []string{"2", "3"}. HeaderParams and CookieParams are empty.
func WithoutValidation() ServerBuilderOption {
	return func(cfg *serverBuilderConfig) {
		cfg.enableValidation = false
	}
}

// WithValidationConfig sets validation middleware configuration.
func WithValidationConfig(validationCfg ValidationConfig) ServerBuilderOption {
	return func(cfg *serverBuilderConfig) {
		cfg.validationConfig = validationCfg
	}
}

// WithErrorHandler sets the error handler for handler panics and errors.
func WithErrorHandler(handler ErrorHandler) ServerBuilderOption {
	return func(cfg *serverBuilderConfig) {
		cfg.errorHandler = handler
	}
}

// WithNotFoundHandler sets the handler that serves every 404 the server
// produces, which is a request whose path the document does not have. It is called
// whether or not request validation is enabled, since routing runs first.
// Default: http.NotFound.
func WithNotFoundHandler(handler http.Handler) ServerBuilderOption {
	return func(cfg *serverBuilderConfig) {
		cfg.notFoundHandler = handler
	}
}

// WithMethodNotAllowedHandler sets the handler that serves the 405 for a
// request whose path the document has, without an operation for the method. The
// Allow header listing the path's methods is already set when the handler is
// called, and is empty for a path with no operation at all. It lists the methods
// of the first path that fits the request: another templated path that fits it
// too may have a method of its own, which the header then leaves out. It is called whether or not request validation is enabled, since
// routing runs first. Default: a plain-text "Method Not Allowed" response.
func WithMethodNotAllowedHandler(handler http.Handler) ServerBuilderOption {
	return func(cfg *serverBuilderConfig) {
		cfg.methodNotAllowed = handler
	}
}

// WithPathPrefix sets the one prefix a request path has in front of the paths of
// the document, such as "/v1", or "" for none. It is for a server behind a proxy
// or a router that adds, changes or removes the base path, as
// [net/http.StripPrefix] does. BuildServer refuses a prefix that is not empty and
// does not begin with a slash.
// Default: where the document says its paths are served. After
// AddServer("https://api.example.com/v1") the path /pets is served at /v1/pets
// and not at /pets.
func WithPathPrefix(prefix string) ServerBuilderOption {
	return func(cfg *serverBuilderConfig) {
		cfg.pathPrefix = &prefix
	}
}

// WithRecovery enables panic recovery middleware.
// Recovered panics are passed to the error handler.
func WithRecovery() ServerBuilderOption {
	return func(cfg *serverBuilderConfig) {
		cfg.enableRecovery = true
	}
}

// WithRequestLogging enables request logging middleware.
func WithRequestLogging(logger func(method, path string, status int, duration time.Duration)) ServerBuilderOption {
	return func(cfg *serverBuilderConfig) {
		cfg.requestLogger = logger
	}
}
