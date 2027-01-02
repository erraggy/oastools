<a id="top"></a>

# HTTP Validator Package Deep Dive

## Table of Contents

- [Overview](#overview)
- [Key Concepts](#key-concepts)
- [API Styles](#api-styles)
- [Practical Examples](#practical-examples)
- [Parameter Deserialization](#parameter-deserialization)
- [Schema Validation](#schema-validation)
- [Middleware Integration](#middleware-integration)
- [Validation Result Structure](#validation-result-structure)
- [Configuration Reference](#configuration-reference)
- [Best Practices](#best-practices)

---

The [`httpvalidator`](https://pkg.go.dev/github.com/erraggy/oastools/httpvalidator) package validates HTTP requests and responses against OpenAPI Specification documents at runtime. It enables API gateways, middleware, and testing frameworks to enforce API contracts, ensuring that HTTP traffic conforms to the declared specification.

## Overview

Runtime HTTP validation catches contract violations before they reach application logic. The httpvalidator package supports both request validation (incoming traffic) and response validation (outgoing traffic), with comprehensive parameter deserialization and JSON Schema validation.

The validator supports OAS 2.0 (Swagger) through OAS 3.2, automatically adapting its behavior to match the specification version. It handles all OAS parameter serialization styles (simple, form, matrix, label, deepObject, spaceDelimited, pipeDelimited) and performs schema validation for request and response bodies.

Key features include:

- **Request validation**: Path parameters, query parameters, headers, cookies, request body
- **Response validation**: Status codes, headers, response body
- **Parameter deserialization**: Automatic type conversion according to OAS style and schema
- **Schema validation**: Type checking, constraints (min/max, pattern, enum), composition (allOf/anyOf/oneOf)
- **Middleware-friendly API**: Designed for use with standard `net/http` patterns
- **Strict mode**: Optionally reject unknown parameters and undocumented responses

[↑ Back to top](#top)

## Key Concepts

### Request vs Response Validation

**Request validation** examines incoming HTTP requests against the specification's path and operation definitions. It verifies that:

- The request path matches a defined path template
- The HTTP method is supported for that path: the fixed-field methods in any capitalization (`TRACE` from OAS 3.0, `QUERY` from 3.2), and from OAS 3.2 the custom methods of `additionalOperations`, each matched by its key exactly as written
- All required path, query, header, and cookie parameters are present
- Parameter values match their declared types and constraints
- A required request body (or an OAS 2.0 required `formData` field) is present, and an empty body counts as missing
- The request body (if present) matches the declared schema
- Parameters, request bodies, responses and headers given by `$ref` are followed

**Response validation** checks outgoing HTTP responses against the operation's response definitions. It ensures that:

- The response status code is documented in the operation
- Response headers match declared headers
- The response body conforms to the declared schema for that status code

A status code matches its exact key first, then its class range, then `default`. Only the uppercase ranges `1XX` to `5XX` exist, so `2xx` or `20x` documents nothing. A media type is matched as HTTP compares it (case-insensitive type and subtype, parameters ignored), and the most specific key wins: the exact type, then `type/*`, then `*/*`. A `Content-Type` header longer than 1 KiB is reported as invalid. A header parameter named `Accept`, `Content-Type` or `Authorization`, and a response header named `Content-Type`, are ignored, as the specification requires.

### Validation vs Deserialization

The validator performs two distinct operations:

**Deserialization** converts raw parameter strings into typed values according to the OAS parameter style and schema. For example, a query parameter `?tags=foo,bar,baz` with style `form` and `explode: false` deserializes to `[]string{"foo", "bar", "baz"}`.

**Validation** then checks the deserialized values against the parameter's schema constraints (type, format, minimum, maximum, pattern, enum, etc.).

Deserialized values are available in the validation result for use by your application, eliminating the need for manual parameter parsing.

### Strict Mode

By default, the validator is permissive: it validates declared parameters but allows undeclared parameters to pass through. This accommodates real-world scenarios where clients send extra headers or where responses include additional status codes not documented in the specification.

**Strict mode** changes this behavior:

- **Unknown query parameters**: Rejected (error)
- **Unknown headers**: Rejected (error), except for standard HTTP headers like `Content-Type`, `Content-Length`, `User-Agent`
- **Unknown cookies**: Rejected (error)
- **Undocumented response status codes**: Rejected (error)

Use strict mode when you need exact contract enforcement, such as in testing scenarios or strict API gateway policies.

### Path Matching Specificity

See also: [PathMatcher example](https://pkg.go.dev/github.com/erraggy/oastools/httpvalidator#example-PathMatcher), [PathMatcherSet example](https://pkg.go.dev/github.com/erraggy/oastools/httpvalidator#example-PathMatcherSet) on pkg.go.dev

When several path templates match a request, as `/users/{id}` and `/users/new` match `/users/new`, the one whose text is literal where they first differ is used:

1. A path with no parameters comes before every other.
2. Otherwise the first segment in which two templates differ decides. There, literal text comes before a parameter, so `/books/{id}` takes `/books/settings` from `/{entity}/settings`.
3. In a segment that holds both, the one with more literal text before its first parameter comes first, then the one with more literal text: `/jobs/{id}:stop` before `/jobs/{id}`.

Of several paths with parameters, the first that defines the request's method and is served under its base path is the one meant. Where none does, the first that is served there answers, and the method is not allowed. A path without parameters gives way to no other: a request that fits it and has a method it lacks is not allowed, and one under a base path where it is not served names no path. Neither does a path item that is a `$ref` the parse did not resolve.

The specification leaves the order of two paths with parameters to tools. This is the order of routers that search a tree, such as chi.

Routers do not agree on a segment that mixes text and a parameter. chi ends the parameter of `{name}.json` at the first `.`, so for `/files/a.b.json` it runs `/files/{name}` where the document has both paths, while others run `/files/{name}.json`. Such a request is reported as invalid at `request.path`, since checking one operation while the other runs would skip what the other requires. With only one of the two paths in the document it is checked as usual.

The same goes for the values of one path. For `/p/{a}-{b}` and `/p/x-y-z` the validator reads `x-y` for `a`, and chi hands its handler `x`, so the request is reported as invalid. A request that can be split in one way only, such as `/p/x-y`, is checked as usual. Two parameters with nothing between them, as in `{a}{b}`, are split differently for nearly every value.

This ensures that `/users/new` (static) matches before `/users/{id}` (parameterized).

The validator matches the decoded path. Some routers match the path as it was sent, or decode it one segment at a time, so they can choose another operation for a path that is percent-encoded: with both `/files/{name}` and `/files/{dir}/{name}` in the document, `/files/a%2Fb` can mean either. When another reading leads to an operation of another path template, or to the same one under another base path and so with other values, the validator reports the request as invalid at `request.path`, and a response to it too, because checking it against one operation says nothing about the other.

This needs the path as the client sent it. Validate before any middleware that changes `URL.Path` or `URL.RawPath`, or change them with `http.StripPrefix`, which keeps the two in step. A path template that holds a percent escape itself (`/tags/a%20b`) is compared as written, while `net/http` decodes it, so for such a document the two can still differ.

### Base Path

The paths of a document are appended to the path of a server `url` (OAS 3.x) or to `basePath` (OAS 2.0), and a request has to name the whole path. With `servers: [{url: "https://api.example.com/v1"}]`:

| Request | Matched path |
|---------|--------------|
| `/v1/pets` | `/pets` |
| `/pets` | none |
| `/v1beta/pets`, `/v2/pets` | none |

- The `servers` of a path item or an operation replace the document's.
- A server variable is read at its `default` and at each value of its `enum`. Any other value of a variable without an `enum` is not known, so a request that uses one does not match. The values of several variables multiply, so at most 1,000 combinations beyond the first of each server, and 16 MiB of text, are read for a document. A `url` or a value longer than 8 KiB is left out.
- A server `url` with no leading slash (`v1`) is relative to where the document is served, which the validator does not know. It is left out, and a document with no other server is matched at the root.

**When the validator sees another prefix.** A proxy or `http.StripPrefix` may remove the base path before the validator runs, and a deployment may use a prefix the document does not declare. Set `PathPrefix`, which is used in place of what the document says:

```go
v.PathPrefix = new("")      // requests arrive as /pets
v.PathPrefix = new("/edge") // requests arrive as /edge/pets
```

`WithPathPrefix` does this for a one-off validation.

**Upgrading.** Versions up to v1.78.1 ignored the base path: they accepted `/pets`, which the document above does not define, and refused `/v1/pets`, which it does. If your server strips the base path before validation, either remove the stripping or set `PathPrefix` to `""`.

**Several servers.** When the servers have different paths, a request can name two paths of the document. Served both at the root and under `/v1`, a document with `/pets` and `/{version}/pets` has two readings of `/v1/pets`. The request is refused with an error at `request.path` that names both, until `PathPrefix` says which is meant.

**Routers.** `RequestMatcher` does the same matching alone, and is what the servers of the `builder` package and the generated stdlib router use, so a request is routed to the path it is validated against. The generated chi router leaves the matching to chi: the order of overlapping paths above is chi's, a request chi could read another way is refused with an error at `request.path`, and generation refuses a path chi reads otherwise than the document does (a `*` outside a parameter, a `:` or a `{` in one). The matcher is used like this:

```go
matcher, err := httpvalidator.NewRequestMatcher(parsed)
if err != nil {
    log.Fatal(err)
}
template, params, err := matcher.Match(req.Method, req.URL.Path)
```

[↑ Back to top](#top)

## API Styles

### Functional Options API

Best for one-off validations with inline configuration:

```go
result, err := httpvalidator.ValidateRequestWithOptions(
    req,
    httpvalidator.WithFilePath("openapi.yaml"),
    httpvalidator.WithStrictMode(true),
)
```

### Struct-Based API

See also: [New validator example](https://pkg.go.dev/github.com/erraggy/oastools/httpvalidator#example-New) on pkg.go.dev

Best for reusable validators in middleware or long-running services:

```go
// Parse specification once at startup
parsed, _ := parser.ParseWithOptions(
    parser.WithFilePath("openapi.yaml"),
)

// Create validator instance
v, _ := httpvalidator.New(parsed)
v.StrictMode = true

// Reuse for all requests
result1, _ := v.ValidateRequest(req1)
result2, _ := v.ValidateRequest(req2)
```

[↑ Back to top](#top)

## Practical Examples

See also: [Request validation example](https://pkg.go.dev/github.com/erraggy/oastools/httpvalidator#example-Validator_ValidateRequest), [Invalid request example](https://pkg.go.dev/github.com/erraggy/oastools/httpvalidator#example-Validator_ValidateRequest_invalid), [Response validation example](https://pkg.go.dev/github.com/erraggy/oastools/httpvalidator#example-Validator_ValidateResponseData) on pkg.go.dev

### Basic Request Validation

Validate an incoming HTTP request against the specification:

```go
package main

import (
    "fmt"
    "log"
    "net/http"

    "github.com/erraggy/oastools/httpvalidator"
    "github.com/erraggy/oastools/parser"
)

func main() {
    // Parse specification
    parsed, err := parser.ParseWithOptions(
        parser.WithFilePath("openapi.yaml"),
    )
    if err != nil {
        log.Fatal(err)
    }

    // Create validator
    v, err := httpvalidator.New(parsed)
    if err != nil {
        log.Fatal(err)
    }

    // Create sample request
    req, _ := http.NewRequest("GET", "/users/123?page=1&limit=10", nil)

    // Validate request
    result, err := v.ValidateRequest(req)
    if err != nil {
        log.Fatalf("Validation failed: %v", err)
    }

    if result.Valid {
        fmt.Println("✓ Request is valid")
        fmt.Printf("  Path params: %v\n", result.PathParams)
        fmt.Printf("  Query params: %v\n", result.QueryParams)
    } else {
        fmt.Println("✗ Request validation failed:")
        for _, e := range result.Errors {
            fmt.Printf("  [%s] %s: %s\n", e.Severity, e.Path, e.Message)
        }
    }
}
```

### Response Validation in Middleware

Validate responses using captured response data:

```go
package main

import (
    "bytes"
    "log"
    "net/http"

    "github.com/erraggy/oastools/httpvalidator"
)

// ResponseRecorder captures response data for validation
type ResponseRecorder struct {
    http.ResponseWriter
    StatusCode int
    Body       *bytes.Buffer
}

func (r *ResponseRecorder) WriteHeader(code int) {
    r.StatusCode = code
    r.ResponseWriter.WriteHeader(code)
}

func (r *ResponseRecorder) Write(b []byte) (int, error) {
    r.Body.Write(b)
    return r.ResponseWriter.Write(b)
}

// ValidationMiddleware validates both requests and responses
func ValidationMiddleware(v *httpvalidator.Validator) func(http.Handler) http.Handler {
    return func(next http.Handler) http.Handler {
        return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
            // Validate request
            reqResult, _ := v.ValidateRequest(r)
            if !reqResult.Valid {
                http.Error(w, "Invalid request", http.StatusBadRequest)
                return
            }

            // Record response for validation
            recorder := &ResponseRecorder{
                ResponseWriter: w,
                StatusCode:     http.StatusOK,
                Body:           new(bytes.Buffer),
            }

            // Call next handler
            next.ServeHTTP(recorder, r)

            // Validate response
            respResult, _ := v.ValidateResponseData(
                r,
                recorder.StatusCode,
                recorder.Header(),
                recorder.Body.Bytes(),
            )

            if !respResult.Valid {
                // Log validation failures
                for _, e := range respResult.Errors {
                    log.Printf("Response validation error: %s", e.Message)
                }
            }
        })
    }
}
```

### Request Body Validation

Validate JSON request bodies against schemas:

```go
package main

import (
    "bytes"
    "fmt"
    "log"
    "net/http"

    "github.com/erraggy/oastools/httpvalidator"
    "github.com/erraggy/oastools/parser"
)

func main() {
    parsed, _ := parser.ParseWithOptions(
        parser.WithFilePath("openapi.yaml"),
    )
    v, _ := httpvalidator.New(parsed)

    // Create request with JSON body
    body := bytes.NewBufferString(`{
        "name": "John Doe",
        "email": "john@example.com",
        "age": 30
    }`)

    req, _ := http.NewRequest("POST", "/users", body)
    req.Header.Set("Content-Type", "application/json")

    // Validate request (including body schema)
    result, err := v.ValidateRequest(req)
    if err != nil {
        log.Fatal(err)
    }

    if result.Valid {
        fmt.Println("✓ Request body is valid")
    } else {
        fmt.Println("✗ Request body validation failed:")
        for _, e := range result.Errors {
            fmt.Printf("  %s: %s\n", e.Path, e.Message)
        }
    }
}
```

**Example OpenAPI Specification:**

```yaml
openapi: 3.0.3
info:
  title: User API
  version: 1.0.0
paths:
  /users:
    post:
      requestBody:
        required: true
        content:
          application/json:
            schema:
              type: object
              required: [name, email]
              properties:
                name:
                  type: string
                  minLength: 1
                email:
                  type: string
                  format: email
                age:
                  type: integer
                  minimum: 0
                  maximum: 150
```

### Parameter Validation with Type Conversion

Access deserialized and validated parameters:

```go
package main

import (
    "fmt"
    "log"
    "net/http"

    "github.com/erraggy/oastools/httpvalidator"
    "github.com/erraggy/oastools/parser"
)

func main() {
    parsed, _ := parser.ParseWithOptions(
        parser.WithFilePath("openapi.yaml"),
    )
    v, _ := httpvalidator.New(parsed)

    // Request with various parameter types
    req, _ := http.NewRequest(
        "GET",
        "/users/123/posts?published=true&limit=10&tags=golang,api",
        nil,
    )
    req.Header.Set("X-API-Version", "v1")

    result, err := v.ValidateRequest(req)
    if err != nil {
        log.Fatal(err)
    }

    if result.Valid {
        // Access typed, deserialized parameters
        userID := result.PathParams["userId"]       // "123" (string)
        published := result.QueryParams["published"] // true (bool)
        limit := result.QueryParams["limit"]        // 10 (int64)
        tags := result.QueryParams["tags"]          // []any{"golang", "api"}
        apiVersion := result.HeaderParams["X-API-Version"] // "v1" (string)

        fmt.Printf("User ID: %v (%T)\n", userID, userID)
        fmt.Printf("Published: %v (%T)\n", published, published)
        fmt.Printf("Limit: %v (%T)\n", limit, limit)
        fmt.Printf("Tags: %v (%T)\n", tags, tags)
        fmt.Printf("API Version: %v (%T)\n", apiVersion, apiVersion)
    }
}
```

### Strict Mode for Contract Enforcement

Reject requests with undeclared parameters:

```go
package main

import (
    "fmt"
    "net/http"

    "github.com/erraggy/oastools/httpvalidator"
    "github.com/erraggy/oastools/parser"
)

func main() {
    parsed, _ := parser.ParseWithOptions(
        parser.WithFilePath("openapi.yaml"),
    )

    v, _ := httpvalidator.New(parsed)
    v.StrictMode = true  // Enable strict validation

    // Request with an undeclared query parameter
    req, _ := http.NewRequest(
        "GET",
        "/users?page=1&undeclared=value",
        nil,
    )

    result, _ := v.ValidateRequest(req)

    if !result.Valid {
        fmt.Println("✗ Validation failed (strict mode):")
        for _, e := range result.Errors {
            fmt.Printf("  %s: %s\n", e.Path, e.Message)
        }
        // Output:
        // ✗ Validation failed (strict mode):
        //   query.undeclared: unknown query parameter 'undeclared'
    }
}
```

### Functional Options for One-Off Validation

See also: [Functional options example](https://pkg.go.dev/github.com/erraggy/oastools/httpvalidator#example-ValidateRequestWithOptions) on pkg.go.dev

Use functional options when you don't need a reusable validator:

```go
package main

import (
    "fmt"
    "net/http"

    "github.com/erraggy/oastools/httpvalidator"
)

func main() {
    req, _ := http.NewRequest("GET", "/users/123", nil)

    // Validate without creating a validator instance
    result, err := httpvalidator.ValidateRequestWithOptions(
        req,
        httpvalidator.WithFilePath("openapi.yaml"),
        httpvalidator.WithStrictMode(true),
        httpvalidator.WithIncludeWarnings(true),
    )

    if err != nil {
        panic(err)
    }

    fmt.Printf("Valid: %v\n", result.Valid)
}
```

### Integration with Testing

Use httpvalidator in API tests to verify request/response conformance:

```go
package main

import (
    "net/http"
    "net/http/httptest"
    "testing"

    "github.com/erraggy/oastools/httpvalidator"
    "github.com/erraggy/oastools/parser"
)

func TestAPIConformance(t *testing.T) {
    // Parse specification once for all tests
    parsed, _ := parser.ParseWithOptions(
        parser.WithFilePath("openapi.yaml"),
    )
    v, _ := httpvalidator.New(parsed)
    v.StrictMode = true

    // Test request validation
    req := httptest.NewRequest("GET", "/users/123", nil)
    result, err := v.ValidateRequest(req)
    if err != nil {
        t.Fatalf("Validation error: %v", err)
    }
    if !result.Valid {
        t.Errorf("Request validation failed: %v", result.Errors)
    }

    // Test response validation
    recorder := httptest.NewRecorder()
    recorder.WriteHeader(http.StatusOK)
    recorder.Write([]byte(`{"id": "123", "name": "John"}`))
    recorder.Header().Set("Content-Type", "application/json")

    respResult, _ := v.ValidateResponseData(
        req,
        recorder.Code,
        recorder.Header(),
        recorder.Body.Bytes(),
    )

    if !respResult.Valid {
        t.Errorf("Response validation failed: %v", respResult.Errors)
    }
}
```

[↑ Back to top](#top)

## Parameter Deserialization

The validator automatically deserializes parameters according to their OpenAPI style and schema definition. Understanding the deserialization rules helps you configure your specification correctly and interpret validation results.

### Style Reference

| Location | Default Style | Supported Styles |
|----------|---------------|------------------|
| path | simple | simple, label, matrix |
| query | form | form, spaceDelimited, pipeDelimited, deepObject |
| header | simple | simple |
| cookie | form | form |

An OAS 2.0 non-body parameter has no schema: its `type`, `items`, `collectionFormat` (`csv` by default, `ssv`, `tsv`, `pipes`, `multi`) and constraints are read from the parameter itself. A response header is read the same way.

### Simple Style

**Simple style** (default for path and header parameters) serializes values without prefixes or delimiters.

**Primitive values:**

```
param=value          → "value"
```

**Array with explode=false:**

```
param=red,green,blue → []string{"red", "green", "blue"}
```

**Array with explode=true:**

```
param=red&param=green&param=blue → []string{"red", "green", "blue"}
```

**Object with explode=false:**

```
param=role,admin,enabled,true → map[string]interface{}{"role": "admin", "enabled": "true"}
```

**Object with explode=true:**

```
role=admin&enabled=true → map[string]interface{}{"role": "admin", "enabled": "true"}
```

### Form Style

**Form style** (default for query and cookie parameters) uses ampersand-separated key-value pairs.

**Primitive values:**

```
param=value → "value"
```

**Array with explode=false:**

```
param=red,green,blue → []string{"red", "green", "blue"}
```

**Array with explode=true:**

```
param=red&param=green&param=blue → []string{"red", "green", "blue"}
```

**Object with explode=true:**

```
role=admin&enabled=true → map[string]interface{}{"role": "admin", "enabled": "true"}
```

### Matrix Style

**Matrix style** (path parameters only) uses semicolon-prefixed parameters.

**Primitive values:**

```
;param=value → "value"
```

**Array with explode=false:**

```
;param=red,green,blue → []string{"red", "green", "blue"}
```

**Array with explode=true:**

```
;param=red;param=green;param=blue → []string{"red", "green", "blue"}
```

### Label Style

**Label style** (path parameters only) uses dot-prefixed parameters.

**Primitive values:**

```
.value → "value"
```

**Array with explode=false:**

```
.red.green.blue → []string{"red", "green", "blue"}
```

**Array with explode=true:**

```
.red.green.blue → []string{"red", "green", "blue"}
```

### DeepObject Style

**DeepObject style** (query parameters only) uses bracket notation for nested objects.

**Nested object:**

```
filter[name]=John&filter[age]=30 → map[string]interface{}{"name": "John", "age": "30"}
```

A key names a property only when it is exactly `name[prop]`. Any other key is not read, and in strict mode it is an unknown query parameter:

```
?filter[a]=5      read as filter.a = 5
?filter[a]x=5     not read
?filter[a][b]=5   not read
```

### SpaceDelimited and PipeDelimited Styles

**SpaceDelimited** and **PipeDelimited** (query parameters only) use space or pipe as array delimiters.

**SpaceDelimited:**

```
tags=red%20green%20blue → []string{"red", "green", "blue"}
```

**PipeDelimited:**

```
tags=red|green|blue → []string{"red", "green", "blue"}
```

### Type Coercion

After deserialization, the validator performs type coercion based on the parameter's schema:

- **string**: No conversion (raw string value)
- **integer**: Parsed with `strconv.ParseInt` into an `int64`, or with `strconv.ParseUint` into a `uint64` above the `int64` range
- **number**: Parsed with `strconv.ParseFloat` into a `float64` (`NaN` and `Inf` stay strings, since JSON has no such numbers)
- **boolean**: Parsed with `strconv.ParseBool` (accepts "true", "false", "1", "0")
- **array**: Elements are recursively type-coerced based on the array item schema
- **object**: Properties are recursively type-coerced based on their schemas

With a type list, the first listed type that reads the value wins.

If type coercion fails (e.g., "abc" cannot be parsed as an integer), a validation error is added.

[↑ Back to top](#top)

## Schema Validation

The validator includes a minimal JSON Schema implementation that validates request and response bodies against their declared schemas. This implementation focuses on the JSON Schema features commonly used in OpenAPI specifications.

### Supported Schema Features

**Type Validation:**

- Primitive types: `string`, `number`, `integer`, `boolean`, `null`
- Structured types: `array`, `object`
- OAS 3.1 type arrays: `type: ["string", "null"]`
- OAS 3.0 nullable: `nullable: true`
- OAS 2.0 nullable: `x-nullable: true`, which admits null whatever else the schema says, unless an `enum` leaves null out

**String Constraints:**

- `minLength`, `maxLength` (counted in characters, not bytes)
- `pattern` (regex validation)
- `format` (email, uri, uuid, date-time, date, etc.)
- `enum` (allowed values)

**Number Constraints:**

- `minimum`, `maximum`
- `exclusiveMinimum`, `exclusiveMaximum` (the OAS 3.0 boolean or the 3.1 number)
- `multipleOf` (reads a float as the decimal it spells, so 0.3 is a multiple of 0.1)

**Array Constraints:**

- `minItems`, `maxItems`
- `uniqueItems` (compared by JSON value, so 1 and 1.0 are duplicates)
- `items` (schema for array elements, or the OAS 2.0 tuple form: one schema per position)
- `additionalItems` (constrains the positions past the end of a tuple)

An OAS 2.0 `items` may hold an array of schemas, which types each array position
separately rather than every element the same way:

```yaml
definitions:
  Pair:
    type: array
    items:
      - type: string
      - type: integer
    additionalItems: false
```

Each position is checked against the schema at its own index, and the error path
names the position, so a mistyped second element reports `body[1]`. An array
shorter than the tuple is valid, since draft 4 requires no position to be
present. Positions past the end of the tuple are governed by `additionalItems`:
a schema checks them, `false` caps the array at the tuple's length, and absent
or `true` leaves them unconstrained.

**Object Constraints:**

- `required` (required property names)
- `properties` (property schemas)
- `additionalProperties` (schema for undeclared properties, or boolean to allow/disallow)
- `minProperties`, `maxProperties`
- `readOnly`, `writeOnly` (see below)

What `readOnly` and `writeOnly` do depends on the version the document declares:

| Version | A property in `required` | A property sent the wrong way |
|---------|--------------------------|-------------------------------|
| 2.0 | A request may leave out a `readOnly` one (there is no `writeOnly`) | A `readOnly` property in a request is an error |
| 3.0 | A request may leave out a `readOnly` one, and a response a `writeOnly` one | A `readOnly` property in a request, or a `writeOnly` one in a response, is a warning |
| 3.1, 3.2 | Required in both directions | Accepted |

The warnings are in the result's `Warnings`, and are left out when `IncludeWarnings`
is false (it is true by default).

OAS 3.1 and 3.2 call both keywords annotations and say that this differs from 3.0,
so a document moved from 3.0 to 3.1 can start to have its requests rejected for a
server-assigned `id`. Leave the property out of `required`, or give requests and
responses a schema each.

The keyword may be on the property or on a schema its `allOf` names, and the
property may be marked in one `allOf` member and required in another. OAS 2.0 and
3.0 ignore what is written beside a `$ref`, so a `readOnly` there has no effect.
Put the `$ref` in an `allOf` and the keyword beside the `allOf`, or mark the schema
the `$ref` names, which is read when the document is parsed with
`parser.WithResolveRefs(true)`. At most 1,024 schemas are read to find the keyword
for a missing property, and past that the property counts as required.

The marks are read for the properties of one value: where two `allOf` members each
define a property `owner`, and one marks `owner.id` while the other requires it, a
request without it is still refused. There, mark `owner.id` in the member that
requires it, under `properties.id`. In an `anyOf` or `oneOf` member, the keyword
changes only what that member requires, and gives no warning. A `SchemaValidator`
used by itself knows neither the version nor the direction, so it applies
`required` as written.

**Composition:**

- `allOf` (must match all schemas)
- `anyOf` (must match at least one schema)
- `oneOf` (must match exactly one schema)

**References:**

- `$ref` on a parameter, request body, response or response header is followed within the document, and one that does not resolve is skipped
- A schema `$ref` is checked only when the document is parsed with `parser.WithResolveRefs(true)` (#591)

### Validation Behavior

**Type checking** validates that the data type matches the declared type. For OAS 3.1, type can be an array (e.g., `["string", "null"]`), allowing multiple types.

**Constraint checking** validates that values meet their declared constraints. For example, a string with `minLength: 5` must have at least 5 characters.

**Format validation** performs limited format checking for common formats:

- `email`: Basic email pattern
- `uri`: URL format check
- `uuid`: UUID v4 pattern
- `date-time`, `date`, `time`: ISO 8601 format

**Composition** applies all composition rules:

- `allOf`: Value must validate against every schema in the array
- `anyOf`: Value must validate against at least one schema in the array
- `oneOf`: Value must validate against exactly one schema (not zero, not multiple)

**Recursion** handles nested schemas for objects and arrays. The validator recursively descends into properties and array items to validate nested structures.

### Schema Validation Example

```yaml
openapi: 3.0.3
paths:
  /products:
    post:
      requestBody:
        content:
          application/json:
            schema:
              type: object
              required: [name, price]
              properties:
                name:
                  type: string
                  minLength: 3
                  maxLength: 100
                price:
                  type: number
                  minimum: 0
                  exclusiveMinimum: true
                tags:
                  type: array
                  items:
                    type: string
                  minItems: 1
                  uniqueItems: true
```

**Valid request body:**

```json
{
  "name": "Widget",
  "price": 19.99,
  "tags": ["electronics", "gadgets"]
}
```

**Invalid request body (multiple violations):**

```json
{
  "name": "AB",           // Too short (minLength: 3)
  "price": 0,             // Not greater than 0 (exclusiveMinimum: true)
  "tags": []              // Too few items (minItems: 1)
}
```

[↑ Back to top](#top)

## Middleware Integration

The httpvalidator package is designed for seamless integration with standard Go middleware patterns. This section demonstrates common middleware scenarios.

### Request Validation Middleware

Validate all incoming requests before they reach handlers. `ValidateRequest` puts back the body bytes it read, so the next handler reads the whole body, and a form already parsed into `r.PostForm` is validated from there.

```go
func RequestValidationMiddleware(v *httpvalidator.Validator) func(http.Handler) http.Handler {
    return func(next http.Handler) http.Handler {
        return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
            result, err := v.ValidateRequest(r)
            if err != nil {
                http.Error(w, "Internal validation error", http.StatusInternalServerError)
                return
            }

            if !result.Valid {
                // Return 400 Bad Request with validation errors
                w.Header().Set("Content-Type", "application/json")
                w.WriteHeader(http.StatusBadRequest)
                json.NewEncoder(w).Encode(map[string]interface{}{
                    "error": "Validation failed",
                    "details": result.Errors,
                })
                return
            }

            next.ServeHTTP(w, r)
        })
    }
}
```

### Response Validation Middleware

Validate responses before sending them to clients:

```go
type ResponseRecorder struct {
    http.ResponseWriter
    StatusCode int
    Body       *bytes.Buffer
    Headers    http.Header
}

func NewResponseRecorder(w http.ResponseWriter) *ResponseRecorder {
    return &ResponseRecorder{
        ResponseWriter: w,
        StatusCode:     http.StatusOK,
        Body:           new(bytes.Buffer),
        Headers:        make(http.Header),
    }
}

func (r *ResponseRecorder) WriteHeader(code int) {
    r.StatusCode = code
    for k, v := range r.ResponseWriter.Header() {
        r.Headers[k] = v
    }
    r.ResponseWriter.WriteHeader(code)
}

func (r *ResponseRecorder) Write(b []byte) (int, error) {
    r.Body.Write(b)
    return r.ResponseWriter.Write(b)
}

func ResponseValidationMiddleware(v *httpvalidator.Validator) func(http.Handler) http.Handler {
    return func(next http.Handler) http.Handler {
        return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
            recorder := NewResponseRecorder(w)

            next.ServeHTTP(recorder, r)

            // Validate response after handler completes
            result, err := v.ValidateResponseData(
                r,
                recorder.StatusCode,
                recorder.Headers,
                recorder.Body.Bytes(),
            )

            if err != nil || !result.Valid {
                log.Printf("Response validation failed for %s %s: %v",
                    r.Method, r.URL.Path, result.Errors)
            }
        })
    }
}
```

### Combined Request and Response Validation

Validate both directions in a single middleware:

```go
func ValidationMiddleware(v *httpvalidator.Validator) func(http.Handler) http.Handler {
    return func(next http.Handler) http.Handler {
        return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
            // Validate request
            reqResult, err := v.ValidateRequest(r)
            if err != nil || !reqResult.Valid {
                w.WriteHeader(http.StatusBadRequest)
                json.NewEncoder(w).Encode(map[string]interface{}{
                    "error": "Invalid request",
                    "details": reqResult.Errors,
                })
                return
            }

            // Record response
            recorder := NewResponseRecorder(w)
            next.ServeHTTP(recorder, r)

            // Validate response
            respResult, _ := v.ValidateResponseData(
                r,
                recorder.StatusCode,
                recorder.Headers,
                recorder.Body.Bytes(),
            )

            if !respResult.Valid {
                log.Printf("Response validation failed: %v", respResult.Errors)
            }
        })
    }
}
```

### Passing Validated Parameters to Handlers

Store validated and deserialized parameters in the request context:

```go
type contextKey string

const validatedParamsKey contextKey = "validatedParams"

type ValidatedParams struct {
    PathParams   map[string]interface{}
    QueryParams  map[string]interface{}
    HeaderParams map[string]interface{}
    CookieParams map[string]interface{}
}

func ValidationMiddleware(v *httpvalidator.Validator) func(http.Handler) http.Handler {
    return func(next http.Handler) http.Handler {
        return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
            result, err := v.ValidateRequest(r)
            if err != nil || !result.Valid {
                http.Error(w, "Invalid request", http.StatusBadRequest)
                return
            }

            // Store validated params in context
            params := &ValidatedParams{
                PathParams:   result.PathParams,
                QueryParams:  result.QueryParams,
                HeaderParams: result.HeaderParams,
                CookieParams: result.CookieParams,
            }

            ctx := context.WithValue(r.Context(), validatedParamsKey, params)
            next.ServeHTTP(w, r.WithContext(ctx))
        })
    }
}

// In your handler
func GetUserHandler(w http.ResponseWriter, r *http.Request) {
    params := r.Context().Value(validatedParamsKey).(*ValidatedParams)
    userID := params.PathParams["userId"].(string)

    // Use the validated, typed parameter
    user, _ := getUserByID(userID)
    json.NewEncoder(w).Encode(user)
}
```

[↑ Back to top](#top)

## Validation Result Structure

Request and response validation return separate result types, each tailored to their context.

### RequestValidationResult

```go
// RequestValidationResult contains the results of validating an HTTP request
// against an OpenAPI specification.
type RequestValidationResult struct {
    // Valid is true if the request passes all validation checks.
    Valid bool

    // Errors contains the validation errors found, ordered by path
    // (an array index by its number), then message. It holds the first
    // of them, within the limits of the run. Valid speaks of every error.
    Errors []ValidationError

    // Warnings contains best-practice warnings (if IncludeWarnings is enabled),
    // in the same order and within the same limits.
    Warnings []ValidationError

    // OmittedErrors is how many errors were found and not kept in Errors.
    OmittedErrors int

    // OmittedWarnings is the same for Warnings.
    OmittedWarnings int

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
```

### ResponseValidationResult

```go
// ResponseValidationResult contains the results of validating an HTTP response
// against an OpenAPI specification.
type ResponseValidationResult struct {
    // Valid is true if the response passes all validation checks.
    Valid bool

    // Errors contains the validation errors found, ordered by path
    // (an array index by its number), then message. It holds the first
    // of them, within the limits of the run. Valid speaks of every error.
    Errors []ValidationError

    // Warnings contains best-practice warnings (if IncludeWarnings is enabled),
    // in the same order and within the same limits.
    Warnings []ValidationError

    // OmittedErrors is how many errors were found and not kept in Errors.
    OmittedErrors int

    // OmittedWarnings is the same for Warnings.
    OmittedWarnings int

    // StatusCode is the HTTP status code of the response.
    StatusCode int

    // ContentType is the Content-Type of the response.
    ContentType string

    // MatchedPath is the OpenAPI path template that matched the original request.
    MatchedPath string

    // MatchedMethod is the HTTP method of the original request.
    MatchedMethod string
}
```

### Limits on Issues

Whoever sends a request chooses how many values in it are wrong, so a result
keeps the first 10,000 errors, and the first 10,000 warnings, in its order, or
about 16 MiB of text of each, and counts the rest:

```go
result, _ := v.ValidateRequest(req)

fmt.Println(len(result.Errors))   // at most 10,000
fmt.Println(result.OmittedErrors) // errors found and not listed
```

These defaults are lower than those of the packages that read a document (100,000
and 64 MiB in `validator`), because a remote party chooses the request while your
server runs, and no request sent in good faith has this many errors.

`Valid` speaks of every error found, and `len(result.Errors)+result.OmittedErrors`
is how many there are. `MaxIssues` and `MaxIssueBytes`, or `WithMaxIssues` and
`WithMaxIssueBytes`, set other limits. Zero is the default and a negative number
is no limit, for requests you trust. A server that answers with the errors may
want far fewer: `v.MaxIssues = 20`.

The size of an issue is its path, its message and 64 bytes. The issue that
reaches `MaxIssueBytes` is the last one kept, so a result with errors always
lists one.

A message quotes at most the first 128 bytes of a value or a name, followed by
`...`. The `Path` of an error is always whole, so it can hold a long property
name in full.

A `SchemaValidator` has the same two fields. `Validate` returns the errors kept,
and `ValidateCounted` also returns how many more there were.

### ValidationError

`ValidationError` is a type alias for `issues.Issue`, providing a unified issue type across oastools packages:

```go
// ValidationError is an alias to issues.Issue.
type ValidationError = issues.Issue

// The underlying issues.Issue struct has the following fields:
//   Path     string             // JSON path to the problematic field
//   Message  string             // Human-readable description
//   Severity severity.Severity  // Severity level (not a string)
//   Field    string             // Specific field name
//   Value    any                // Problematic value (optional)
//   SpecRef  string             // URL to OAS specification section (optional)
//   Context  string             // Additional context (optional)
//   Line     int                // 1-based line number (0 if unknown)
//   Column   int                // 1-based column number (0 if unknown)
//   File     string             // Source file path (empty for main document)
```

Note that `Severity` is of type `severity.Severity`, not `string`. The httpvalidator package re-exports severity constants for convenience:

```go
const (
    SeverityError    = severity.SeverityError
    SeverityWarning  = severity.SeverityWarning
    SeverityInfo     = severity.SeverityInfo
    SeverityCritical = severity.SeverityCritical
)
```

[↑ Back to top](#top)

## Configuration Reference

### Validator Fields

```go
type Validator struct {
    // IncludeWarnings determines whether to include best practice warnings
    // in validation results. Default is true.
    IncludeWarnings bool

    // StrictMode enables stricter validation behavior:
    // - Rejects requests with unknown query parameters
    // - Rejects requests with unknown headers
    // - Rejects responses with undocumented status codes
    // Default is false.
    StrictMode bool

    // PathPrefix is the one prefix a request path has in front of the paths
    // of the document ("" for none). Nil, the default, reads the base paths
    // the document declares.
    PathPrefix *string

    // MaxIssues is the most errors, and the most warnings, a result keeps.
    // Zero is the default (10,000) and a negative number is no limit.
    MaxIssues int

    // MaxIssueBytes is about how much text the errors, and the warnings,
    // a result keeps may hold. Zero is the default (16 MiB) and a negative
    // number is no limit.
    MaxIssueBytes int
}
```

### Available Options

| Option | Description |
|--------|-------------|
| `WithFilePath(string)` | Load specification from file path |
| `WithParsed(*ParseResult)` | Use pre-parsed specification |
| `WithStrictMode(bool)` | Enable/disable strict validation |
| `WithIncludeWarnings(bool)` | Include/exclude best practice warnings |
| `WithSkipBodyValidation(bool)` | Skip request/response body validation |
| `WithSkipQueryValidation(bool)` | Skip query parameter validation |
| `WithSkipHeaderValidation(bool)` | Skip header parameter validation |
| `WithSkipCookieValidation(bool)` | Skip cookie parameter validation |
| `WithPathPrefix(string)` | The one prefix request paths have, `""` for none (default: the base paths the document declares); see [Base Path](#base-path) |
| `WithMaxBodySize(int64)` | Maximum body size to validate (in bytes) |
| `WithMaxIssues(int)` | The most errors, and the most warnings, the result keeps (default: 10,000; negative for no limit) |
| `WithMaxIssueBytes(int)` | About how much text the kept errors, and the kept warnings, may hold (default: 16 MiB; negative for no limit) |

### Usage Examples

```go
// Functional options API
result, err := httpvalidator.ValidateRequestWithOptions(
    req,
    httpvalidator.WithFilePath("openapi.yaml"),
    httpvalidator.WithStrictMode(true),
)

// Struct-based API
parsed, _ := parser.ParseWithOptions(parser.WithFilePath("openapi.yaml"))
v, _ := httpvalidator.New(parsed)
v.StrictMode = true
v.IncludeWarnings = true
result, _ := v.ValidateRequest(req)
```

[↑ Back to top](#top)

## Best Practices

**Parse specifications once at startup.** In production services, parse the OpenAPI specification during initialization and create a single Validator instance for reuse. Parsing on every request is inefficient.

**Use strict mode in testing, permissive mode in production.** Strict mode catches contract violations during development and testing. In production, permissive mode accommodates real-world variance (extra headers, additional response codes) without breaking clients.

**Log response validation failures.** Unlike request validation failures (which should return 400 Bad Request), response validation failures indicate bugs in your service. Log these failures for monitoring and debugging.

**Store validated parameters in request context.** The validator deserializes and type-converts parameters for you. Pass these validated values through the request context to avoid duplicate parsing in handlers.

**Validate responses in integration tests.** Use httpvalidator in your test suite to ensure your API implementation matches its specification. This catches discrepancies early.

**Handle validation errors gracefully.** Return structured error responses that help API consumers understand what went wrong. Include the validation error paths and messages in your response body.

**Be aware of schema validation limitations.** The built-in schema validator handles common JSON Schema features but is not a complete implementation. For advanced schema validation (JSON Schema 2020-12 with all keywords), consider integrating a full-featured JSON Schema library.

**Consider performance for high-throughput services.** Path matching and schema validation add latency to request processing. Profile your service under load and consider:

- Validating requests but not responses in production (response validation in tests only)
- Selective validation (validate only critical paths or methods)
- Asynchronous response validation (log failures without blocking the response)

**Update validators when specifications change.** If your specification is updated at runtime (dynamic API configurations), recreate the Validator with the new specification. A Validator compiles its paths and resolves its operations' parameters when it is created, so treat the specification as fixed from then on.

[↑ Back to top](#top)

---

## Learn More

For additional examples and complete API documentation:

- 📦 [API Reference on pkg.go.dev](https://pkg.go.dev/github.com/erraggy/oastools/httpvalidator) - Complete API documentation with all examples
- ✅ [Request validation example](https://pkg.go.dev/github.com/erraggy/oastools/httpvalidator#example-Validator_ValidateRequest) - Validate incoming requests
- ❌ [Invalid request example](https://pkg.go.dev/github.com/erraggy/oastools/httpvalidator#example-Validator_ValidateRequest_invalid) - Handle validation errors
- 📤 [Response validation example](https://pkg.go.dev/github.com/erraggy/oastools/httpvalidator#example-Validator_ValidateResponseData) - Validate outgoing responses
- 🔀 [Path matching examples](https://pkg.go.dev/github.com/erraggy/oastools/httpvalidator#example-PathMatcherSet) - Path template matching
