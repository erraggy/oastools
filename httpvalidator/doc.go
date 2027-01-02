// Package httpvalidator validates HTTP requests and responses against OpenAPI specifications.
//
// This package enables runtime validation of HTTP traffic in API gateways, middleware,
// and testing scenarios. It supports both OAS 2.0 (Swagger) and OAS 3.x specifications.
//
// # Features
//
//   - Request validation: path, query, header, cookie parameters and request body
//   - Response validation: status codes, headers, and response body
//   - Parameter deserialization: all OAS serialization styles (simple, form, matrix, label, etc.)
//   - Schema validation: type checking, constraints, enum, composition (allOf/anyOf/oneOf)
//   - Middleware-friendly: works with standard net/http patterns
//   - Strict mode: reject unknown parameters and undocumented responses
//
// # Basic Usage
//
// Create a validator from a parsed OpenAPI specification:
//
//	parsed, _ := parser.ParseWithOptions(parser.WithFilePath("openapi.yaml"))
//	v, err := httpvalidator.New(parsed)
//	if err != nil {
//	    log.Fatal(err)
//	}
//
//	// Validate incoming request
//	result, err := v.ValidateRequest(req)
//	if !result.Valid {
//	    for _, e := range result.Errors {
//	        log.Printf("Validation error: %s: %s", e.Path, e.Message)
//	    }
//	}
//
//	// Access validated and deserialized parameters
//	userID := result.PathParams["userId"]
//	page := result.QueryParams["page"]
//
// # Middleware Pattern
//
// The validator integrates naturally with HTTP middleware:
//
//	func ValidateMiddleware(v *httpvalidator.Validator) func(http.Handler) http.Handler {
//	    return func(next http.Handler) http.Handler {
//	        return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
//	            result, _ := v.ValidateRequest(r)
//	            if !result.Valid {
//	                http.Error(w, "Invalid request", http.StatusBadRequest)
//	                return
//	            }
//	            next.ServeHTTP(w, r)
//	        })
//	    }
//	}
//
// For response validation in middleware, use ValidateResponseData which accepts
// captured response parts instead of *http.Response:
//
//	result, _ := v.ValidateResponseData(req, recorder.Code, recorder.Header(), recorder.Body.Bytes())
//
// # Functional Options
//
// For one-off validations, use the functional options API:
//
//	result, err := httpvalidator.ValidateRequestWithOptions(
//	    req,
//	    httpvalidator.WithFilePath("openapi.yaml"),
//	    httpvalidator.WithStrictMode(true),
//	)
//
// # Strict Mode
//
// Enable strict mode for stricter validation:
//
//	v.StrictMode = true
//
// In strict mode:
//   - Unknown query parameters cause validation errors
//   - Unknown headers (except standard HTTP headers) cause errors
//   - Unknown cookies cause errors
//   - Undocumented response status codes cause errors
//
// # Limits
//
// Whoever sends a request chooses how many values in it are wrong and how long
// each one is. A result keeps the first errors, and the first warnings, in its
// order: 10,000 of each or about 16 MiB of text, whichever comes first (see
// [Validator.MaxIssues], [Validator.MaxIssueBytes], [WithMaxIssues] and
// [WithMaxIssueBytes]). OmittedErrors and OmittedWarnings count the rest, and
// Valid speaks of every error found. A message quotes a long value in part. The
// default is lower than the 100,000 and 64 MiB the other packages keep for a
// document, on purpose: a result here is made for each request. For
// a server that answers with the errors, set a much lower limit:
//
//	v.MaxIssues = 20
//
// # Parameter Deserialization
//
// The validator automatically deserializes parameters according to their OAS style:
//
//   - path: simple (default), label, matrix
//   - query: form (default), spaceDelimited, pipeDelimited, deepObject
//   - header: simple (default)
//   - cookie: form (default)
//
// Deserialized values are available in the result:
//
//	result.PathParams["id"]      // Deserialized path parameter
//	result.QueryParams["page"]   // Deserialized query parameter
//	result.HeaderParams["X-API"] // Deserialized header parameter
//	result.CookieParams["token"] // Deserialized cookie parameter
//
// OAS 2.0 non-body parameters and response headers declare type, items and
// collectionFormat on the object itself, and are read that way.
//
// # Path Matching
//
// [PathMatcher] matches incoming request paths against OAS path templates,
// extracting path parameters. [PathMatcherSet] manages multiple matchers
// for efficient routing:
//
//	matcher, _ := httpvalidator.NewPathMatcher("/users/{userId}/posts/{postId}")
//	ok, params := matcher.Match("/users/42/posts/101")
//	// ok: true, params: {"userId": "42", "postId": "101"}
//
//	templates := []string{"/users", "/users/{userId}", "/users/{userId}/posts/{postId}"}
//	set, _ := httpvalidator.NewPathMatcherSet(templates)
//	template, params, found := set.Match("/users/42")
//	// template: "/users/{userId}", params: {"userId": "42"}, found: true
//
// # Base Path
//
// The paths of a document are appended to the path of a server url, or to the
// OAS 2.0 basePath, and a request has to name the whole path. Under "/v1":
//
//	GET /v1/pets    matches /pets
//	GET /pets       matches nothing
//
// The servers of a path item or an operation replace the document's. A variable
// is read at its default and at each value of its enum.
//
// Set the prefix of the paths the Validator sees when it is not the one the
// document declares, as behind a proxy or an [net/http.StripPrefix] that removes
// the base path. It is used in place of the document's:
//
//	v.PathPrefix = new("")      // /pets
//	v.PathPrefix = new("/edge") // /edge/pets
//
// A document with several servers can give one request two readings: served both
// at the root and under "/v1", a document with /pets and /{version}/pets has two
// paths for /v1/pets. Such a request is refused until PathPrefix settles it.
//
// A [RequestMatcher] does the same matching alone, for a router.
//
// A [Validator] matches the decoded path. It reports a request as invalid when
// its percent-encoded path, read as it was sent or one segment at a time, leads
// to an operation of another template, since a router may run that one. So is a
// request that routers split differently in a segment that mixes text and a
// parameter: with both /files/{name}.json and /files/{name}, chi runs the second
// for /files/a.b.json, and for /p/{a}-{b} it reads other values from /p/x-y-z
// than a Validator does. Validate before any middleware that changes the path of
// the URL.
//
// # Response Validation
//
// For middleware scenarios where you've already captured the response,
// use [Validator.ValidateResponseData] instead of ValidateResponse:
//
//	result, _ := v.ValidateResponseData(req, statusCode, headers, body)
//
// This avoids needing a full *http.Response and works naturally with
// httptest.ResponseRecorder patterns.
//
// # Schema Validation
//
// The validator performs JSON Schema validation on request/response bodies including:
//
//   - Type checking (string, number, integer, boolean, array, object, null)
//   - String constraints (minLength, maxLength, pattern, format, enum)
//   - Number constraints (minimum, maximum, exclusiveMin/Max in both the boolean
//     and numeric forms, multipleOf)
//   - Array constraints (minItems, maxItems, uniqueItems)
//   - Object constraints (required, properties, additionalProperties)
//   - readOnly and writeOnly, as the document's version has them: in OAS 2.0 and
//     3.0 a request need not hold a required readOnly property, and in 3.0 a
//     response need not hold a required writeOnly one
//   - Composition (allOf, anyOf, oneOf)
//   - Nullable fields (OAS 2.0 x-nullable, OAS 3.0 nullable, OAS 3.1 type arrays)
//
// A number is compared with its bounds and divided by multipleOf without
// rounding. A JSON body is decoded with float64 numbers, though, so an integer
// past 2^53 in a body is rounded before it is checked, and a bound within that
// rounding cannot tell the two apart, while an integer parameter is read from
// its text exactly:
//
//	schema:  {type: integer, minimum: 9007199254740996}
//	body:    9007199254740995      accepted, read as 9007199254740996
//	query:   ?v=9007199254740995   refused, less than the minimum
package httpvalidator
