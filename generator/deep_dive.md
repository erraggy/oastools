<a id="top"></a>

# Generator Package Deep Dive

## Table of Contents

- [Overview](#overview)
- [Generation Modes](#generation-modes)
- [Server Extensions](#server-extensions)
- [Key Features](#key-features)
- [API Styles](#api-styles)
- [Practical Examples](#practical-examples)
- [Source Map Integration](#source-map-integration)
- [Configuration Reference](#configuration-reference)
- [GenerateResult Structure](#generateresult-structure)
- [Best Practices](#best-practices)

---

The [`generator`](https://pkg.go.dev/github.com/erraggy/oastools/generator) package creates idiomatic Go code from OpenAPI Specification documents. It produces type-safe API clients, server interface stubs, and model types with comprehensive support for authentication, file splitting for large APIs, and extensible code generation.

## Overview

Code generation transforms your OpenAPI specification into production-ready Go code. Rather than hand-writing HTTP clients or server handlers, the generator produces type-safe code that matches your API contract exactly. The generated code emphasizes Go idioms, proper error handling, and clean interfaces that integrate naturally with existing Go projects.

The generator supports OAS 2.0 through OAS 3.2.1, automatically adapting its output to handle version-specific features like requestBody (OAS 3.x) versus body parameters (OAS 2.0).

[↑ Back to top](#top)

## Generation Modes

The generator supports three complementary modes that can be combined:

**Client Mode** generates an HTTP client with methods for each API operation. Each method has strongly-typed parameters and return types, handles request/response serialization, and supports authentication via ClientOptions.

A method whose operation has no JSON response schema (a `text/plain` or binary response, or only a `204`) returns the `*http.Response`, and its caller closes the body:

```go
resp, err := client.GetNote(ctx, "1")
if err != nil {
    return err // the client has closed the body of an error response
}
defer resp.Body.Close()
text, err := io.ReadAll(resp.Body)
```

**Server Mode** generates interface definitions that your server code must implement. This provides a clean contract between your API specification and your implementation, ensuring type safety at compile time.

**Types Mode** generates Go structs from your schema definitions. This mode is automatically enabled when generating clients or servers, but can be used standalone when you only need the model types.

[↑ Back to top](#top)

## Server Extensions

When generating server code (`--server` or `WithServer(true)`), additional extensions provide a complete server framework with runtime validation, request binding, routing, and testing support.

### Available Server Extensions

| Flag / Option | Generated File | Description |
|---------------|----------------|-------------|
| `--server-responses` / `WithServerResponses(true)` | `server_responses.go` | Typed response writers and error helpers |
| `--server-binder` / `WithServerBinder(true)` | `server_binder.go` | Type-safe parameter binding from HTTP requests |
| `--server-middleware` / `WithServerMiddleware(true)` | `server_middleware.go` | Validation middleware using httpvalidator |
| `--server-router` / `WithServerRouter("stdlib")` | `server_router.go` | HTTP router with path matching and handler dispatch |
| `--server-stubs` / `WithServerStubs(true)` | `server_stubs.go` | Configurable stub implementations for testing |
| `--server-all` / `WithServerAll()` | All above | Enable all server extensions |

The binder and the router also generate `param_values.go`, which converts parameter values to field types. A router generated without the response helpers declares `WriteJSON` and `WriteError` itself.

### Response Helpers (`server_responses.go`)

Response helpers provide type-safe response writing with per-operation response types:

```go
// Generated for each operation
type ListPetsResponse struct {
    statusCode int
    body       any
}

func (ListPetsResponse) Status200(pets []Pet) ListPetsResponse { ... }
func (ListPetsResponse) StatusDefault(err Error) ListPetsResponse { ... }
func (r ListPetsResponse) WriteTo(w http.ResponseWriter) error { ... }

// Common helpers
func WriteJSON(w http.ResponseWriter, statusCode int, body any) error { ... }
func WriteError(w http.ResponseWriter, statusCode int, message string) error { ... }
func WriteNoContent(w http.ResponseWriter) { ... }
```

**Usage:**

A `ServerInterface` method returns the body type of its success response (`ListPets` returns `([]Pet, error)`), which the router writes as JSON with status 200. A response type is for a handler that writes the response itself:

```go
http.HandleFunc("/pets", func(w http.ResponseWriter, r *http.Request) {
    pets, err := db.GetPets()
    if err != nil {
        _ = ListPetsResponse{}.StatusDefault(Error{Message: err.Error()}).WriteTo(w)
        return
    }
    _ = ListPetsResponse{}.Status200(pets).WriteTo(w)
})
```

### Request Binder (`server_binder.go`)

The request binder extracts and validates parameters from HTTP requests, converting them to typed request structs:

```go
type RequestBinder struct {
    validator *httpvalidator.Validator
}

func NewRequestBinder(parsed *parser.ParseResult) (*RequestBinder, error) { ... }
func NewRequestBinderFromValidator(v *httpvalidator.Validator) *RequestBinder { ... }

// Per-operation binding methods
func (b *RequestBinder) BindListPetsRequest(r *http.Request) (*ListPetsRequest, error) { ... }
func (b *RequestBinder) BindCreatePetRequest(r *http.Request) (*CreatePetRequest, error) { ... }
```

**Usage:**

```go
binder, _ := NewRequestBinder(parsed)

http.HandleFunc("/pets", func(w http.ResponseWriter, r *http.Request) {
    req, bindErr := binder.BindListPetsRequest(r)
    if bindErr != nil {
        WriteError(w, 400, bindErr.Error())
        return
    }
    // req is now a typed *ListPetsRequest with validated parameters
})
```

Each value is converted to its field's Go type: numbers and booleans (including named types), `date-time` as RFC 3339 into `time.Time`, `byte` from base64, `binary` as the text itself, and arrays item by item. An object or union is decoded as `encoding/json` decodes it into the generated type: a `binary` property is read from base64, and a union without a discriminator or a map-like object type, whose contents JSON cannot fill, arrives empty. A request that does not validate, or holds a scalar or list its field cannot, returns a `*BindingError`. A field is left unset instead where the failure is not the request's: an object or union written in a style the binder cannot read, and a parameter whose field type cannot hold every value it admits (a list of types, or nested OAS 2.0 arrays).

The router converts path parameters the same way, splitting an array's items at commas, and answers 400 for one it cannot convert or an empty one, except where the field is left unset as above. It reads the `simple` style only.

### Validation Middleware (`server_middleware.go`)

Validation middleware integrates with `httpvalidator` for request/response validation:

```go
type ValidationConfig struct {
    IncludeRequestValidation  bool
    IncludeResponseValidation bool
    StrictMode                bool
    PathPrefix                *string // nil reads the base path from the document
    OnValidationError         func(w http.ResponseWriter, r *http.Request, result *httpvalidator.RequestValidationResult)
}

func DefaultValidationConfig() ValidationConfig { ... }
func ValidationMiddleware(parsed *parser.ParseResult) (func(http.Handler) http.Handler, error) { ... }
func ValidationMiddlewareWithConfig(parsed *parser.ParseResult, cfg ValidationConfig) (func(http.Handler) http.Handler, error) { ... }
```

**Usage:**

```go
parsed, _ := parser.ParseWithOptions(parser.WithFilePath("openapi.yaml"))

// Wrap your handler with validation
validate, err := ValidationMiddleware(parsed)
if err != nil {
    log.Fatal(err)
}
handler := validate(myHandler)

// Or with custom configuration
cfg := DefaultValidationConfig()
cfg.StrictMode = true
cfg.OnValidationError = func(w http.ResponseWriter, r *http.Request, result *httpvalidator.RequestValidationResult) {
    // result.Errors contains detailed validation errors
    WriteError(w, 422, "validation failed")
}
validate, err = ValidationMiddlewareWithConfig(parsed, cfg)
if err != nil {
    log.Fatal(err)
}
handler = validate(myHandler)
```

### Router (`server_router.go`)

The router dispatches HTTP requests to your `ServerInterface` implementation:

```go
type ServerRouter struct {
    server       ServerInterface
    pathMatcher  *httpvalidator.RequestMatcher
    middleware   []func(http.Handler) http.Handler
    errorHandler func(r *http.Request, err error)
}

func NewServerRouter(server ServerInterface, parsed *parser.ParseResult, opts ...RouterOption) (*ServerRouter, error) { ... }
func (r *ServerRouter) Handler() http.Handler { ... }
func (r *ServerRouter) ServeHTTP(w http.ResponseWriter, req *http.Request) { ... }

// Router options
func WithMiddleware(mw ...func(http.Handler) http.Handler) RouterOption { ... }
func WithErrorHandler(handler func(r *http.Request, err error)) RouterOption { ... }
func WithPathPrefix(prefix string) RouterOption { ... }

// Path parameter helper
func PathParam(r *http.Request, name string) string { ... }
```

**Usage:**

```go
server := NewMyPetStoreServer()
parsed, _ := parser.ParseWithOptions(parser.WithFilePath("openapi.yaml"))

validate, err := ValidationMiddleware(parsed)
if err != nil {
    log.Fatal(err)
}

router, err := NewServerRouter(server, parsed,
    WithMiddleware(loggingMiddleware),
    WithMiddleware(validate),
    WithErrorHandler(func(r *http.Request, err error) {
        // Log errors server-side without exposing to clients
        log.Printf("Handler error: %s %s: %v", r.Method, r.URL.Path, err)
    }),
)
if err != nil {
    log.Fatal(err)
}

http.ListenAndServe(":8080", router)
```

**Error Handling:** The router returns a generic "internal server error" message to clients to prevent information disclosure. Use `WithErrorHandler` to log the actual error for debugging.

### Chi Router (`server_router.go`)

For projects using [chi](https://github.com/go-chi/chi), enable the chi router with `--server-router chi`:

```bash
oastools generate --server --server-router chi -o petstore openapi.yaml
```

```go
import (
    "github.com/go-chi/chi/v5"
    "github.com/go-chi/chi/v5/middleware"
)

server := NewMyPetStoreServer()

// Create chi router with built-in path parameter extraction
router := NewChiRouter(server,
    WithMiddleware(middleware.Logger),
    WithMiddleware(middleware.Recoverer),
    WithErrorHandler(func(r *http.Request, err error) {
        log.Printf("Handler error: %s %s: %v", r.Method, r.URL.Path, err)
    }),
)

http.ListenAndServe(":8080", router)
```

**Key differences from stdlib router:**

- Chi handles path parameter extraction natively via `chi.URLParam()`
- No need for the `PathParam()` helper function
- Compatible with chi's ecosystem of middleware
- `NewChiRouter()` returns `chi.Router` directly (no error return)

`--server-all` and `WithServerAll()` select the stdlib router, so name the other extensions one by one (`--server-responses`, `--server-binder`, `--server-middleware`, `--server-stubs`) when generating the chi router.

### Base Path

A generated server serves each path where the document says it is. Under `servers: [{url: "https://api.example.com/v1"}]`, or an OAS 2.0 `basePath: /v1`, the path `/pets` is served at `/v1/pets`, and `/pets` gets 404 from the router, or 400 from the validation middleware where that runs in front of it. The `servers` of a path item or an operation replace the document's, and a server variable is read at its `default` and each value of its `enum`. The stdlib router reads this from the document it is given, and the chi router has it written into its routes when it is generated. Chi keeps one handler for a method and a route, so where two operations come to one route (`/pets` under `/v1` beside a path `/v1/pets` served at the root) generation reports both with a warning and `NewChiRouter` answers that route with not found. That covers one route written two ways, and not a request that fits two different paths under two base paths: served at the root and under `/v1`, a document with `/pets` and `/{group}/pets` has two readings of `/v1/pets`, which the stdlib router and the validation middleware refuse, while chi by itself runs `/pets`, the literal one. Chi also reads some text in a path as its own syntax and has no way to write it as text: a `*` outside a parameter is a wildcard, and the text after a `:` in a parameter is a pattern. Generation of the chi router fails for a document with such a path (`/files/*`, `/{id:[0-9]+}`), or with a `{` inside a parameter or a parameter that is not closed, and names the paths. The stdlib router serves a `*` and a `:` as the text they are. The binder and the validation middleware read the base path the same way; see [Base Path](https://pkg.go.dev/github.com/erraggy/oastools/httpvalidator#hdr-Base_Path) in the `httpvalidator` documentation.

When something in front of the server removes or changes the base path, say what the server sees. Here `http.StripPrefix` has removed it:

```go
// stdlib router and validation middleware
cfg := DefaultValidationConfig()
cfg.PathPrefix = new("")
validate, err := ValidationMiddlewareWithConfig(parsed, cfg)
if err != nil {
    log.Fatal(err)
}
router, err := NewServerRouter(server, parsed, WithPathPrefix(""), WithMiddleware(validate))
if err != nil {
    log.Fatal(err)
}
http.Handle("/v1/", http.StripPrefix("/v1", router))

// binder
v, err := httpvalidator.New(parsed)
if err != nil {
    log.Fatal(err)
}
v.PathPrefix = new("")
binder := NewRequestBinderFromValidator(v)

// chi router, mounted in another one
parent.Mount("/v1", NewChiRouterAt(server, ""))
```

A chi parent's `Mount` does not change the path a middleware reads, so validation middleware and a binder inside a mounted chi router read the mount path in front of each path. `NewChiRouterAt` serves every operation under the mount, one with `servers` of its own too, so set their `PathPrefix` to the whole mount path (`"/v1"` above, or `"/api/v1"` when that parent is itself mounted at `/api`). It can stay unset where the mount path is the only base path the document gives, and every operation has it.

**Upgrading.** Code generated by v1.78.1 or earlier serves `/pets` where the document says `/v1/pets`. Its router keeps doing so until you generate it again, but its binder and validation middleware use the `httpvalidator` of the oastools version you build with, which now requires the base path. So generate the server again when you upgrade, and then remove a `StripPrefix` or `Mount` that made up for the missing base path, or keep it and set the prefix as above, for the router and for the binder and validation middleware.

### Stub Server (`server_stubs.go`)

The stub server is a configurable mock implementation for testing:

```go
type StubServer struct {
    ListPetsFunc    func(ctx context.Context, req *ListPetsRequest) (*ListPetsResponse, error)
    CreatePetFunc   func(ctx context.Context, req *CreatePetRequest) (*CreatePetResponse, error)
    ShowPetByIdFunc func(ctx context.Context, req *ShowPetByIdRequest) (*ShowPetByIdResponse, error)
}

func NewStubServer() *StubServer { ... }
func NewStubServerWithOptions(opts ...StubServerOption) *StubServer { ... }
func (s *StubServer) Reset() { ... }

// Per-operation options
func WithListPets(fn func(ctx context.Context, req *ListPetsRequest) (*ListPetsResponse, error)) StubServerOption { ... }
```

A stub method returns a pointer to the operation's response type when the response helpers are generated too, and `any` otherwise, while a `ServerInterface` method returns the success body type. A `*StubServer` therefore does not satisfy `ServerInterface` and cannot be handed to `NewServerRouter`; call its methods directly.

**Usage in tests:**

```go
func TestPetAPI(t *testing.T) {
    stub := NewStubServerWithOptions(
        WithListPets(func(ctx context.Context, req *ListPetsRequest) (*ListPetsResponse, error) {
            resp := ListPetsResponse{}.Status200([]Pet{{Id: 1, Name: "Fluffy"}})
            return &resp, nil
        }),
    )

    resp, err := stub.ListPets(context.Background(), &ListPetsRequest{})

    assert.NoError(t, err)
    assert.Equal(t, 200, resp.StatusCode())
}
```

### Full Server Generation Example

Generate a complete server with all extensions:

```go
result, err := generator.GenerateWithOptions(
    generator.WithFilePath("petstore.yaml"),
    generator.WithPackageName("petstore"),
    generator.WithServer(true),
    generator.WithServerAll(),  // Enable all extensions
)
if err != nil {
    log.Fatal(err)
}

// Generated files:
// - types.go           (schema types)
// - server.go          (ServerInterface, request types, UnimplementedServer)
// - server_responses.go (response types and helpers)
// - server_binder.go   (request binding)
// - param_values.go    (parameter value conversion)
// - server_middleware.go (validation middleware)
// - server_router.go   (HTTP routing)
// - server_stubs.go    (test stubs)

if err := result.WriteFiles("./generated/petstore"); err != nil {
    log.Fatal(err)
}
```

**CLI equivalent:**

```bash
oastools generate --server --server-all -o ./generated/petstore -p petstore petstore.yaml
```

[↑ Back to top](#top)

## Key Features

### Security Helpers

See also: [Security helpers example](https://pkg.go.dev/github.com/erraggy/oastools/generator#example-package-WithSecurityHelpers) on pkg.go.dev

The generator automatically creates authentication helpers based on your security schemes. These helpers are generated as `ClientOption` functions that configure the client for specific authentication methods.

**Supported Security Types:**

| Security Type | Generated Helper |
|--------------|------------------|
| API Key (header) | `With{Name}APIKey(key string)` |
| API Key (query) | `With{Name}APIKeyQuery(key string)` |
| API Key (cookie) | `With{Name}APIKeyCookie(key string)` |
| HTTP Basic | `With{Name}BasicAuth(username, password string)` |
| HTTP Bearer | `With{Name}BearerToken(token string)` |
| OAuth2 | `With{Name}OAuth2Token(token string)` |
| OpenID Connect | `With{Name}Token(token string)` |

### Tuple Form Arrays (OAS 2.0)

OAS 2.0 Schema Objects are a subset of JSON Schema draft 4, and draft 4 lets `items` hold an array of schemas: one per array position, rather than one for every element. The tuple form is part of the 2.0 subset, and it is the only OAS version that allows it. OAS 3.0 requires `items` to be an object, and OAS 3.1 spells a tuple as `prefixItems`.

```yaml
definitions:
  Pair:
    type: array
    items:
      - $ref: "#/definitions/FirstType"
      - type: integer
    additionalItems:
      type: string
```

Go has no tuple type, so this generates a struct that marshals as the JSON array its schema describes:

```go
type Pair struct {
    Item0 *FirstType
    Item1 *int64
    Rest  []string // the positions past the end of the tuple
}

func (t Pair) MarshalJSON() ([]byte, error)
func (t *Pair) UnmarshalJSON(data []byte) error
```

| Schema | Generated |
|--------|-----------|
| Tuple position | `Item<N>`, always nilable, since an array shorter than the tuple is valid |
| A `null` position | `any`, because the position is unconstrained |
| `additionalItems` as a schema | `Rest []T` |
| `additionalItems` absent or `true` | `Rest []any` |
| `additionalItems: false` | no `Rest` field; decoding a longer array returns an error |
| `items: []` with `additionalItems` as a schema | `[]T`, since no position is named |
| `items: []` otherwise | `[]any` |

`MarshalJSON` writes the positions that carry something, so a shorter array round-trips unchanged, while a gap before a set position is written as `null`. Decoding records how many positions the array held, so a position that was present and `null` is written back rather than dropped as absent. A value built in Go carries no such count and writes positions up to the last one that is set.

> **`additionalItems` and `items: []` are draft 4, not OAS 2.0.** The published [Swagger 2.0 JSON Schema](https://github.com/OAI/OpenAPI-Specification/blob/main/_archive_/schemas/v2.0/schema.json) does not list `additionalItems` among a Schema Object's properties and sets `additionalProperties: false`, and it requires the tuple form of `items` to hold at least one schema. The parser accepts both, so the generator handles them rather than producing broken output, but a document using either is not valid OAS 2.0.

OAS 3.0 forbids an array-valued `items`, so a tuple there still generates as `[]any`. OAS 3.1 spells a tuple as `prefixItems`, which the generator does not yet read.

### Unions (`oneOf` and `anyOf`)

A component schema made of `oneOf` or `anyOf` becomes a struct with one pointer per variant, named after the variant's schema. Set one of them:

```yaml
components:
  schemas:
    Pet:
      oneOf: [{$ref: '#/components/schemas/Cat'}, {$ref: '#/components/schemas/Dog'}]
      discriminator: {propertyName: kind, mapping: {c: '#/components/schemas/Cat'}}
```

```go
meow := true
data, err := json.Marshal(api.Pet{Cat: &api.Cat{Meow: &meow}}) // {"kind":"c","meow":true}

var pet api.Pet
err = json.Unmarshal([]byte(`{"kind":"Dog","bark":true}`), &pet) // pet.Kind is "Dog" and pet.Dog is set
```

**Writing** gives the JSON of the variant that is set. The discriminator is the value of the union's own field, else the one the variant holds, else the one that names the variant's schema: its `mapping` value, else the one value its own `enum` or `const` lists, else its schema name (but no schema name for the variant of a `defaultMapping`, which is read without one). With no variant set, the discriminator is written alone, or `null` when it is empty too. It is an error when two variants are set, when the union and its variant hold two different values, when the value names another variant or none, and when there is no value for a variant that several values name. A variant that no value names (an inline one that lists none) and the variant of a `defaultMapping` are written with whatever value is set, or with none. A variant that the empty value names is written with it.

**Reading** sets the variant the discriminator names: by `mapping`, else by schema name, else by `defaultMapping` (OAS 3.2). Without a `defaultMapping`, a value left over names the one variant that lists it in the `enum` or `const` of that property. That rule goes beyond the specification, for the many documents that have neither a `mapping` nor schemas named after the values. A missing discriminator is read as the empty value. Without a `defaultMapping`, a value that names no variant is an error. With a `defaultMapping`, it is read as that variant. `null` changes nothing.

- A union with no `discriminator` is written the same way, but reading sets none of its fields, since nothing says which variant the JSON holds. An info message names each such union.
- With a `type`, `properties`, `items` or `enum` beside the `oneOf` or `anyOf`, the type is made from those and has no variants, and with an `allOf` beside it, from the `allOf`. A `oneOf` or `anyOf` written inline in an `allOf` is left out. A schema with both `oneOf` and `anyOf` has the variants of `oneOf`.
- The discriminator is a string. A property of type `integer` or `boolean` cannot be read as one, nor written once it is set, which is an error at run time.
- A variant written inline is a field `Variant<index>` of type `any`. It is read only by a value that its `enum` or `const` lists, since it has no schema name.
- An `allOf` type that embeds a union reads and writes the union together with its other fields. A property that two of its schemas have is read into each, except as the next point says, and written from the last that writes one other than null, so an optional field cleared in Go is written from another schema that still holds it. The same goes for the discriminator, but an empty one never replaces a value: when two schemas hold different values for it, the last is written, and the value may then read back as another variant. An `allOf` of one schema and nothing else is written as that schema is, which need not be an object, and as `{}` when that is a union with nothing set. Where the union lists that type as a variant, directly or through other schemas, only the union's discriminator is read and written for the embedded part, so the data of its other variants is not kept there.
- When an `allOf` type and a union it embeds have a property of one name that can hold the type again, the value is read into the type's own field and not into the variant's too. Reading both would double the work at each level of nested data. Of two embedded types one has it, which a warning says: the first that always has the property, else the first that has it in a variant. In that last case the property is lost when the JSON holds another variant.
- A value built in Go that holds itself (`l.Next = l`) cannot be written: `json.Marshal` does not see the loop through these methods, and the process ends with a stack overflow.
- With `WithPointers(false)`, an optional property with such a type is left out when it is not set, by the `omitzero` tag option (Go 1.24 or later).
- A value that two variants list, and no `mapping`, schema name or `defaultMapping` settles, is reported as a warning. Reading it is an error, and a variant that holds it is still written.
- A `mapping` or `defaultMapping` to a schema that is not one of the variants, and a variant that leads back to its own union with no property between them, are reported as warnings. A value that names one counts as a value that names no variant.

### Parameters and their Go names

An operation takes its Path Item's parameters, overridden by its own of the same `name` and `in`, and each `$ref` to a shared parameter is followed. The client method and request struct are generated from that list. Inherited path parameters come first in the method signature, then the operation's own in the order written. A `$ref` that cannot be followed (to another file, or to anything but an existing entry of the document's reusable parameters) is reported as a warning and left out.

When two names would collide in Go, one gets a suffix and the name on the wire does not change. A client argument gives way to a name the method itself uses, and a later path argument to an earlier one. A request struct field goes to the path parameter first, then query, header and cookie, whatever order they are written in.

- A client argument that matches a name the method itself uses, such as `path` or `ctx`, becomes `pathParam` or `ctxParam`.
- A request struct holding `id` in both the path and the query has the fields `Id` and `IdQuery`.

A path parameter is never a pointer, even when its schema is `nullable`, since a path segment cannot be absent. A client sends a pointer query field as the value it points to, and leaves it out when it is nil.

A client writes each query parameter as its `style` and `explode` say (OAS 3.x; `form` and exploded when neither is written) or as its `collectionFormat` says (OAS 2.0; `csv` when none is written):

| Value | Sent as |
|-------|---------|
| text, number, boolean, under any style | `name=value` |
| `date-time` | `name=2024-01-02T03:04:05Z` (RFC 3339, with the zone and any fraction of a second the value has) |
| `byte` | base64; `binary` is sent as the bytes themselves |
| list, exploded (`form` default, `multi`) | `name=a&name=b` |
| list, not exploded (`form`, `csv`) | `name=a,b` |
| list, `spaceDelimited` / `ssv`, `pipeDelimited` / `pipes`, `tsv` | `name=a%20b`, `name=a%7Cb`, `name=a%09b` |
| object, `form` exploded | `property=value` for each property |
| object, `form` not exploded | `name=property,value,property,value` |
| object, `deepObject` | `name%5Bproperty%5D=value` for each property |

Every name and value is percent-encoded, so a value stays the value of its own parameter; only the comma that joins a `form` or `csv` list is written as it is. A `style` a query does not take is read as `form`. A `date` is a string and is sent as given. A nil pointer, an empty list and an empty object are not sent, and neither is a property that is null; an empty text is sent as `name=`. The pairs are sent in the order of their names, and those of one name in the order of the list. An exploded `form` object is sent under its property names alone, as the style says, so those names share the query with the other parameters: give such a parameter only names you chose. A value the styles give no form, such as a list or an object inside an object, a list inside a list, a list under `deepObject`, a number that is NaN or infinite, or a value that holds itself, makes the method return an error before anything is sent.

Not read yet: `allowReserved` (a value is always fully encoded, which a server decodes to the same value), the `in: querystring` parameter of OAS 3.2, the `content` of a parameter that has one in place of a `schema` (its value is written as a `form` one, not as that media type), and the `items` type and `collectionFormat` of an OAS 2.0 array parameter's items, whose field is a `[]string`.

A client percent-encodes each path value, so that whatever it holds is sent as the value of that one parameter and cannot change the rest of the request. Every character except ASCII letters, digits, `-`, `.`, `_` and `~` is encoded, as the default `simple` style requires (RFC 6570). Pass the value itself: one that is already encoded is encoded again.

```go
client.GetFile(ctx, "a/b?c")   // GET /files/a%2Fb%3Fc
client.GetFile(ctx, "a%2Fb")   // GET /files/a%252Fb
client.GetFile(ctx, "")        // error, nothing is sent
client.GetFile(ctx, "..")      // error, nothing is sent
```

The method returns an error for an empty value, and for one that leaves `.` or `..` as a whole segment of the path (`..` in `/files/{name}`, not in `/files/{name}.txt`), because percent-encoding cannot express either.

A server receives a value that holds a `/` only if it matches the path before decoding it. The routers oastools generates, `ServerBuilder` and `httpvalidator` match the decoded path: they read `/files/a%2Fb` as `/files/a/b`, which `/files/{name}` does not match.

The value is written as text the way `fmt.Sprint` writes it, before it is encoded. For a type that is no plain text or number, that is not the format the specification defines: an array is `[a b]` and not in the parameter's `style`, a `date-time` is `2024-01-02 03:04:05 +0000 UTC` and not RFC 3339, and a `byte` value is a list of numbers and not base64.

### Schemas with one Go type name

Two schemas whose names become one Go type name share one type. The first name in sorted order (uppercase letters come before lowercase ones) has it, whatever order the document writes them in, and each other one is skipped with a warning. A `$ref` to a skipped schema is typed as the one that was generated:

```yaml
components:
  schemas:
    pet: {type: object, properties: {id: {type: integer}}}    # skipped: duplicate type name Pet - skipping
    Pet: {type: object, properties: {name: {type: string}}}   # type Pet, also for a $ref to pet
```

Rename one of the schemas to have both.

A percent-encoded `$ref` is the exception, for a schema that has its type too: `#/definitions/order%20item` is typed as `Order20item`, which nothing declares, and the package does not build.

When the schema that has the type is an alias of a skipped one, or holds it by value, the type refers to itself and the package does not build, which a second warning says:

```yaml
components:
  schemas:
    pet: {type: object, properties: {id: {type: integer}}}   # skipped
    Pet: {$ref: '#/components/schemas/pet'}                  # type Pet = Pet
    # type Pet refers to itself through the skipped schema "pet": the generated package will not build; rename one of the two schemas
```

A property typed as the struct that holds it does not cause this. It is a pointer, required or not, also in an `allOf` member:

```yaml
components:
  schemas:
    pet: {allOf: [{type: object, required: [parent], properties: {parent: {$ref: '#/components/schemas/pet'}}}]}   # Parent *Pet
```

Of three or more such schemas that refer to each other in turn, the message names only those that a generated type refers to. Another one can take the place of the schema you rename, so run `generate` again after renaming.

The second warning is left out for a reference that is typed as `Pet` only because it ends in `pet`. The package does not build with any of these either:

```yaml
components:
  schemas:
    pet: {type: object, properties: {pet: {type: object}}}
    Pet: {$ref: '#/components/schemas/pet/properties/pet'}   # a place inside a schema
    # Pet: {$ref: '#/compon%65nts/schemas/pet'}              # a percent-encoded pointer
    # Pet: {$ref: 'other.yaml#/components/schemas/pet'}      # another document
```

It is also left out when `pet:` is written with no value. That schema gets no type and no warning, and `Pet: {$ref: '#/components/schemas/pet'}` still refers to itself.

### Names the generator refuses

A property name, a query parameter name (when a client is generated) or a discriminator property name becomes the name in a `json` struct tag. `encoding/json` only honors a tag name made of letters, digits, spaces and ``! # $ % & ( ) * + - . / : ; < = > ? @ [ ] ^ _ { | } ~``; for any other name it sends the field under its Go field name instead. Rather than generate a type that silently uses a different wire name than your spec, the generator refuses the document with an error that names each offender and its path. A backtick is the case that matters most for safety: it cannot appear in a raw string tag at all.

The generator also refuses a parameter list that repeats a parameter, which the specification forbids. A parameter is identified by `name` and `in`, with a header name compared ignoring case (`X-Id` and `x-id` are one header). Each list stands alone, so an operation parameter overriding a path item one is allowed. A repeat would become two struct fields of one name. The error lists up to five repeats: `generator: a parameter may appear once in a list, and a header name is compared ignoring case: duplicate parameter "x-id" in header at paths./a.get.parameters[1] (first at parameters[0])`.

Other text from the spec (descriptions, enum values, paths, header names) is escaped wherever it reaches generated source, so it cannot change the meaning of the generated code. That is about the text of the document. For the values a program passes to a generated client, see [Parameters and their Go names](#parameters-and-their-go-names).

### How much code a document may come to

A text a document writes once can be in the generated code thousands of times: a property name is in the struct tag of every type that has the property, and a summary shared through a YAML alias is above the method of every operation. `gofmt` also pads each field of a struct to the longest name in it. A 310 KB document with one long discriminator name came to 404 MB of `types.go` this way.

The names cannot be shortened without changing the API, so the generator stops at a limit and returns an error that matches `oaserrors.ErrResourceLimit`, with no files. `MaxOutputBytes` (`WithMaxOutputBytes`) is the most bytes the generated files, alignment included, and the text of the issues may come to together. By default it is 64 MiB, or 32 times the size of the source when that is more. A parse result with no `SourceSize`, such as one built in Go, is allowed 512 MiB. A negative number is no limit. With every option on, the code of the public API documents of over 1 MB that oastools is tested with is one to four times their size, so none of them comes near it.

The size of the source is that of the document itself. Files that its `$ref`s name are not counted, so a small document resolved (`parser.WithResolveRefs(true)`) from tens of megabytes of files can be refused at 64 MiB although the same content in one file is not. Set `WithMaxOutputBytes` for such a document.

The limit is on the output and not on memory. Generating takes several times the size of the output while a file is formatted: about 5 times where the size is long names, and 20 times or more for ordinary code, so output just under 64 MiB can take over 1 GB. The `generate` command and the MCP server's `generate` tool use the default and have no setting to lower it. Where memory is scarcer than that, call the package with a lower limit, or run them under a memory limit of the operating system.

A program that generates code from documents it does not trust can set a lower limit:

```go
result, err := generator.GenerateWithOptions(
    generator.WithParsed(*parsed),
    generator.WithClient(true),
    generator.WithMaxOutputBytes(8<<20),
)
if errors.Is(err, oaserrors.ErrResourceLimit) {
    // The document comes to over 8 MiB of code.
}
```

A message of an issue or an error quotes a name of over 128 bytes, or a path, a `$ref` or a URL of over 512 bytes, in part. The `Path` of an issue is always whole.

### File Splitting for Large APIs

See also: [File splitting example](https://pkg.go.dev/github.com/erraggy/oastools/generator#example-package-WithFileSplitting) on pkg.go.dev

Large API specifications like Microsoft Graph or Stripe can produce thousands of lines of generated code. The generator automatically splits output across multiple files based on configurable thresholds and grouping strategies.

The limits are compared with the whole document: its operations, its schemas, and its lines, estimated at 30 for each operation and 15 for each schema. A document over one of them is split by the first of these that gives more than one group:

1. The first tag of each operation. An operation with no tag is in the group `default`.
2. The first path segment. A path that starts with a parameter is in the group `default`.
3. Chunks of at most `MaxOperationsPerFile` operations (100 when it is 0), in the order of their operationIds. A chunk is named after the first letters of its first and last operationId, or after the operationId when it holds one operation.

A group of the first two kinds is one file, even over the limits. The group's name, in lowercase with only letters, digits and underscores, ends the names of its files: `client_{group}.go`, `server_{group}.go`, `types_{group}.go` and `security_enforce_{group}.go`. A name with none of those characters left is `misc`. A name that is already taken gets the first free number from 2. With `WithMaxOperationsPerFile(2)`:

```yaml
paths:
  /v1/apples:   {get: {operationId: getApples}}    # client_g.go
  /v1/bananas:  {get: {operationId: getBananas}}   # client_g.go
  /v1/cherries: {get: {operationId: getCherries}}  # client_g_2.go
  /v1/dates:    {get: {operationId: getDates}}     # client_g_2.go
  /v1/figs:     {get: {operationId: getFigs}}      # client_getfigs.go
```

Tags are numbered the same way: `Pets` and `pets` give `client_pets.go` and `client_pets_2.go`. So are two kinds of group whose own name would not work:

| Group | Files | Why |
|-------|-------|-----|
| `router`, with `WithServerRouter` | `server_router_2.go`, `client_router_2.go`, `types_router_2.go`, `security_enforce_router_2.go` | `server_router.go` is the router, and a group has one name for all its files. The same holds for `middleware`, `binder`, `responses` and `stubs` with their options |
| `test`, `windows`, `arm64` | `client_test_2.go`, `client_windows_2.go`, `client_arm64_2.go`, and the same for the other kinds of file | `go build` leaves out a file ending in `_test.go`, and one ending in the name of another operating system or architecture |

The `oauth2_{scheme}.go` files are named the same way, from the names of the security schemes: `my-auth`, `my_auth` and `windows` give `oauth2_my_auth.go`, `oauth2_my_auth_2.go` and `oauth2_windows_2.go`. The Go names of the second scheme get a number too: its client is `MyAuth2OAuth2Client`.

The generator writes its files and deletes none. A file that has another name than it had in an earlier run leaves the earlier one behind, and the package may stop building because both declare the same methods. Before regenerating into a directory after an upgrade, or after changing tags, paths, operationIds, security schemes or split settings, delete the old files:

```bash
# client_linux.go of an earlier version declares what client_linux_2.go does now
find ./client -maxdepth 1 -type f \( -name 'client_*.go' -o -name 'server_*.go' -o -name 'types_*.go' \
  -o -name 'oauth2_*.go' -o -name 'security_enforce_*.go' \) -delete
oastools generate --client --max-ops-per-file 2 -o ./client -p api openapi.yaml
```

### Which Operations Get Code

A client and a server have a method for every operation under `paths` whose method the document's OAS version defines, however the output is split. The ones that get none are reported as warnings, so `WithStrictMode(true)` and `--strict` fail on them:

| Left out | Reported at |
|----------|-------------|
| An entry of `additionalOperations` (OAS 3.2) | `paths./a.additionalOperations.PURGE` |
| An operation written under a path whose `operationId` comes to the Go method name of an earlier one that is (`get_pet` and `getPet`) | `paths./b.get` |
| What is behind a path item `$ref` that names another document, no path item under `paths` or `components.pathItems`, or one more than ten path items away | `paths./c` |
| In a path item a `$ref` names, an operation for a method that is also written beside the `$ref` | `paths./d` |

Generation fails if the client or the split server files hold fewer operations for any other reason. `GeneratedOperations` counts an operation once, also when both a client and a server are generated.

A path item `$ref` to `#/components/pathItems/{name}` or `#/paths/{path}` is followed, through a chain of up to ten, and the operations beside it are kept. The parameters beside it and those of the path item it names are one list, for the operations on both sides. A parameter in both, by `name` and `in`, is taken from beside the `$ref`. In OAS 2.0, a body parameter beside the `$ref` also replaces one of another name behind it, since an operation has one body. A warning says that there are two lists:

```yaml
paths:
  /items/{id}:
    $ref: '#/components/pathItems/Item'
    parameters:
      - {name: limit, in: query, schema: {type: integer}}
components:
  pathItems:
    Item:
      parameters:
        - {name: id, in: path, required: true, schema: {type: integer}}
        - {name: limit, in: query, schema: {type: string}}
      get: {operationId: getItem}   # takes id, and limit as an integer
```

An operation behind a `$ref` never takes the method name of one written under `paths`. Where another operation has the name its `operationId` comes to, also when that is the same path item reached from an earlier path, it is named after its path, which an info message says:

```yaml
paths:
  /a: {$ref: '#/components/pathItems/Item'}    # client.GetItem
  /b: {$ref: '#/components/pathItems/Item'}    # client.GetB
  /c: {$ref: '#/components/pathItems/Other'}   # client.GetC
  /d: {get: {operationId: getOther}}           # client.GetOther
components:
  pathItems:
    Item:
      get: {operationId: getItem}
    Other:
      get: {operationId: get_other}
```

The generated binder, validation middleware and stdlib router read the document they are given when the server runs, and `httpvalidator` does not follow a path item `$ref`. Parse that document with `parser.WithResolveRefs(true)`. Resolving puts the path item in place of the `$ref` and of what is written beside it, so the binder and the middleware check `limit` above as a string, leave a parameter written only beside the `$ref` unset, and refuse a request for an operation written there. Resolving also writes the path item at every path that names it, so for one named twice, as `Item` is above, `ParseResult.Errors` holds a `duplicate operationId` error. `NewRequestBinder` accepts such a result, but the generator refuses it: give the generator the document parsed without that option.

An operation with no `operationId` is named after its method and path. When another operation has that name, it gets a number, which an info message says:

```yaml
paths:
  /a-b: {get: {}}                      # client.GetAB2
  /a_b: {get: {}}                      # client.GetAB3
  /z:   {get: {operationId: getAB}}    # client.GetAB
```

Nothing is generated from the operations under `webhooks` or in an operation's `callbacks`, and no warning says so: they are requests the API sends, not ones it receives.

A document built in Go may leave its `OASVersion` empty. It is then read as the version of the `ParseResult` that holds it, and as 3.0 when that has none either, which decides whether its `QUERY` operations get code.

### Advanced Security Features

See also: [OAuth2 flows example](https://pkg.go.dev/github.com/erraggy/oastools/generator#example-package-WithOAuth2Flows) on pkg.go.dev

Beyond basic authentication helpers, the generator supports advanced security scenarios:

**OAuth2 Token Flows** generates helpers for token acquisition, refresh, and authorization code exchange.

**Credential Management** generates a `CredentialProvider` interface with built-in implementations for memory storage, environment variables, and credential chains.

**Security Enforcement** generates a `SecurityValidator` that checks that a scheme an operation lists is among those a server configures, with the scopes the operation needs. `OperationSecurity` holds each operation that has a generated method and a security requirement, `QUERY` operations (OAS 3.2) included.

**OpenID Connect Discovery** generates clients for OIDC `.well-known` endpoint discovery and auto-configuration. `DefaultOIDCDiscoveryURL` is the URL of the first `openIdConnect` scheme by name. A warning names each other scheme with another URL, which is passed to `NewOIDCDiscoveryClient` instead.

[↑ Back to top](#top)

## API Styles

### Functional Options API

Best for one-off generation with inline configuration:

```go
result, err := generator.GenerateWithOptions(
    generator.WithFilePath("openapi.yaml"),
    generator.WithPackageName("petstore"),
    generator.WithClient(true),
    generator.WithServer(true),
)
```

### Struct-Based API

Best for multiple generation operations with consistent configuration:

```go
g := generator.New()
g.PackageName = "api"
g.GenerateClient = true
g.GenerateServer = true
g.UsePointers = true
g.IncludeValidation = true

result1, _ := g.Generate("users-api.yaml")
result2, _ := g.Generate("orders-api.yaml")
```

[↑ Back to top](#top)

## Practical Examples

See also: [Basic example](https://pkg.go.dev/github.com/erraggy/oastools/generator#example-package), [Client and server](https://pkg.go.dev/github.com/erraggy/oastools/generator#example-package-ClientAndServer) on pkg.go.dev

### Generating a Basic Client

The simplest use case generates a client library from an OpenAPI specification:

```go
package main

import (
    "fmt"
    "log"
    
    "github.com/erraggy/oastools/generator"
)

func main() {
    result, err := generator.GenerateWithOptions(
        generator.WithFilePath("petstore.yaml"),
        generator.WithPackageName("petstore"),
        generator.WithClient(true),
    )
    if err != nil {
        log.Fatal(err)
    }
    
    // Write generated files to directory
    if err := result.WriteFiles("./generated/petstore"); err != nil {
        log.Fatal(err)
    }
    
    fmt.Printf("Generated %d files\n", len(result.Files))
    for _, file := range result.Files {
        fmt.Printf("  %s (%d bytes)\n", file.Name, len(file.Content))
    }
}
```

**Example Input (petstore.yaml):**

```yaml
openapi: 3.0.3
info:
  title: Pet Store API
  version: 1.0.0
servers:
  - url: https://api.petstore.example.com/v1
paths:
  /pets:
    get:
      operationId: listPets
      parameters:
        - name: limit
          in: query
          schema:
            type: integer
      responses:
        '200':
          description: Success
          content:
            application/json:
              schema:
                type: array
                items:
                  $ref: '#/components/schemas/Pet'
    post:
      operationId: createPet
      requestBody:
        required: true
        content:
          application/json:
            schema:
              $ref: '#/components/schemas/NewPet'
      responses:
        '201':
          description: Created
          content:
            application/json:
              schema:
                $ref: '#/components/schemas/Pet'
  /pets/{petId}:
    get:
      operationId: getPet
      parameters:
        - name: petId
          in: path
          required: true
          schema:
            type: integer
            format: int64
      responses:
        '200':
          description: Success
          content:
            application/json:
              schema:
                $ref: '#/components/schemas/Pet'
components:
  schemas:
    Pet:
      type: object
      required:
        - id
        - name
      properties:
        id:
          type: integer
          format: int64
        name:
          type: string
        tag:
          type: string
    NewPet:
      type: object
      required:
        - name
      properties:
        name:
          type: string
        tag:
          type: string
```

**Generated Output Structure:**

```
generated/petstore/
├── client.go          # HTTP client implementation
├── types.go           # Pet, NewPet structs
├── security_helpers.go # Authentication helpers (if security schemes exist)
└── README.md          # Usage documentation
```

**Generated Client Usage:**

```go
package main

import (
    "context"
    "fmt"
    "log"

    "myproject/generated/petstore"
)

func main() {
    // Create client with base URL
    client, err := petstore.NewClient("https://api.petstore.example.com/v1")
    if err != nil {
        log.Fatal(err)
    }

    // List pets with optional limit
    limit := int64(10)
    pets, err := client.ListPets(context.Background(), &petstore.ListPetsParams{Limit: &limit})
    if err != nil {
        log.Fatal(err)
    }

    for _, pet := range pets {
        fmt.Printf("Pet: %s (ID: %d)\n", pet.Name, pet.Id)
    }

    // Create a new pet
    newPet := petstore.NewPet{
        Name: "Fluffy",
        Tag:  stringPtr("cat"),
    }

    created, err := client.CreatePet(context.Background(), newPet)
    if err != nil {
        log.Fatal(err)
    }

    fmt.Printf("Created pet with ID: %d\n", created.Id)

    // Get specific pet
    pet, err := client.GetPet(context.Background(), created.Id)
    if err != nil {
        log.Fatal(err)
    }

    fmt.Printf("Retrieved: %s\n", pet.Name)
}

func stringPtr(s string) *string { return &s }
```

### Generating Server Interface

Generate server interfaces for framework-agnostic implementation:

```go
package main

import (
    "log"
    
    "github.com/erraggy/oastools/generator"
)

func main() {
    result, err := generator.GenerateWithOptions(
        generator.WithFilePath("petstore.yaml"),
        generator.WithPackageName("petstore"),
        generator.WithServer(true),
    )
    if err != nil {
        log.Fatal(err)
    }
    
    if err := result.WriteFiles("./generated/petstore"); err != nil {
        log.Fatal(err)
    }
}
```

**Generated Server Interface:**

```go
// Code generated by oastools. DO NOT EDIT.

package petstore

import (
    "context"
    "net/http"
)

// ServerInterface represents the server API.
type ServerInterface interface {
    ListPets(ctx context.Context, req *ListPetsRequest) ([]Pet, error)
    CreatePet(ctx context.Context, req *CreatePetRequest) (*Pet, error)
    GetPet(ctx context.Context, req *GetPetRequest) (*Pet, error)
}

// ListPetsRequest contains the request data for ListPets.
type ListPetsRequest struct {
    Limit       *int64
    HTTPRequest *http.Request
}

// CreatePetRequest contains the request data for CreatePet.
type CreatePetRequest struct {
    Body        NewPet
    HTTPRequest *http.Request
}

// GetPetRequest contains the request data for GetPet.
type GetPetRequest struct {
    PetId       int64
    HTTPRequest *http.Request
}

// UnimplementedServer provides default implementations that return errors.
type UnimplementedServer struct{}
```

**Implementing the Server:**

```go
package main

import (
    "context"
    "errors"
    "sync"

    "myproject/generated/petstore"
)

var ErrNotFound = errors.New("pet not found")

// PetStoreImpl implements the petstore.ServerInterface interface.
type PetStoreImpl struct {
    mu     sync.RWMutex
    pets   map[int64]*petstore.Pet
    nextID int64
}

func NewPetStoreImpl() *PetStoreImpl {
    return &PetStoreImpl{
        pets: make(map[int64]*petstore.Pet),
    }
}

func (s *PetStoreImpl) ListPets(ctx context.Context, req *petstore.ListPetsRequest) ([]petstore.Pet, error) {
    s.mu.RLock()
    defer s.mu.RUnlock()

    pets := make([]petstore.Pet, 0, len(s.pets))
    for _, pet := range s.pets {
        pets = append(pets, *pet)
        if req.Limit != nil && int64(len(pets)) >= *req.Limit {
            break
        }
    }

    return pets, nil
}

func (s *PetStoreImpl) CreatePet(ctx context.Context, req *petstore.CreatePetRequest) (*petstore.Pet, error) {
    s.mu.Lock()
    defer s.mu.Unlock()

    s.nextID++
    pet := &petstore.Pet{
        Id:   s.nextID,
        Name: req.Body.Name,
        Tag:  req.Body.Tag,
    }
    s.pets[pet.Id] = pet

    return pet, nil
}

func (s *PetStoreImpl) GetPet(ctx context.Context, req *petstore.GetPetRequest) (*petstore.Pet, error) {
    s.mu.RLock()
    defer s.mu.RUnlock()

    pet, ok := s.pets[req.PetId]
    if !ok {
        return nil, ErrNotFound
    }

    return pet, nil
}
```

### Client with Security Helpers

Generate a client with authentication support:

```go
package main

import (
    "log"
    
    "github.com/erraggy/oastools/generator"
)

func main() {
    result, err := generator.GenerateWithOptions(
        generator.WithFilePath("secure-api.yaml"),
        generator.WithPackageName("api"),
        generator.WithClient(true),
        generator.WithSecurity(true),  // Enable security helpers
    )
    if err != nil {
        log.Fatal(err)
    }
    
    if err := result.WriteFiles("./generated/api"); err != nil {
        log.Fatal(err)
    }
}
```

**Example Spec with Security:**

```yaml
openapi: 3.0.3
info:
  title: Secure API
  version: 1.0.0
components:
  securitySchemes:
    apiKeyHeader:
      type: apiKey
      in: header
      name: X-API-Key
    bearerAuth:
      type: http
      scheme: bearer
    oauth2:
      type: oauth2
      flows:
        clientCredentials:
          tokenUrl: https://auth.example.com/oauth/token
          scopes:
            read: Read access
            write: Write access
```

**Generated Security Helpers:**

```go
// Code generated by oastools. DO NOT EDIT.

package api

import (
    "context"
    "net/http"
)

// WithApiKeyHeaderAPIKey sets the X-API-Key header for API key authentication.
func WithApiKeyHeaderAPIKey(key string) ClientOption {
    return func(c *Client) error {
        c.RequestEditors = append(c.RequestEditors, func(ctx context.Context, req *http.Request) error {
            req.Header.Set("X-API-Key", key)
            return nil
        })
        return nil
    }
}

// WithBearerAuthBearerToken sets the Bearer token for authentication.
func WithBearerAuthBearerToken(token string) ClientOption {
    return func(c *Client) error {
        c.RequestEditors = append(c.RequestEditors, func(ctx context.Context, req *http.Request) error {
            req.Header.Set("Authorization", "Bearer "+token)
            return nil
        })
        return nil
    }
}

// WithOauth2OAuth2Token sets the OAuth2 bearer token for authentication.
func WithOauth2OAuth2Token(token string) ClientOption {
    return func(c *Client) error {
        c.RequestEditors = append(c.RequestEditors, func(ctx context.Context, req *http.Request) error {
            req.Header.Set("Authorization", "Bearer "+token)
            return nil
        })
        return nil
    }
}
```

**Using Security Helpers:**

```go
package main

import (
    "context"
    "log"

    "myproject/generated/api"
)

func main() {
    // Create client with API key authentication
    client, err := api.NewClient(
        "https://api.example.com",
        api.WithApiKeyHeaderAPIKey("your-api-key-here"),
    )
    if err != nil {
        log.Fatal(err)
    }

    // Or use Bearer token
    client, err = api.NewClient(
        "https://api.example.com",
        api.WithBearerAuthBearerToken("your-jwt-token"),
    )
    if err != nil {
        log.Fatal(err)
    }

    // Or use OAuth2 token
    client, err = api.NewClient(
        "https://api.example.com",
        api.WithOauth2OAuth2Token("your-oauth-token"),
    )
    if err != nil {
        log.Fatal(err)
    }

    // Make authenticated requests
    result, err := client.GetProtectedResource(context.Background())
    if err != nil {
        log.Fatal(err)
    }

    log.Printf("Result: %+v", result)
}
```

### Advanced Security: OAuth2 Flows

Generate OAuth2 token flow helpers for complete authentication workflows:

```go
package main

import (
    "log"
    
    "github.com/erraggy/oastools/generator"
)

func main() {
    result, err := generator.GenerateWithOptions(
        generator.WithFilePath("oauth-api.yaml"),
        generator.WithPackageName("api"),
        generator.WithClient(true),
        generator.WithOAuth2Flows(true),  // Generate token flow helpers
    )
    if err != nil {
        log.Fatal(err)
    }
    
    if err := result.WriteFiles("./generated/api"); err != nil {
        log.Fatal(err)
    }
}
```

**Generated OAuth2 Flow Helpers:**

```go
// One config, client and auto-refresh option are generated per OAuth2 scheme,
// named after it (here the scheme is "oauth2"), in oauth2_<scheme>.go.

// Oauth2OAuth2Config holds OAuth2 configuration.
type Oauth2OAuth2Config struct {
    ClientID     string
    ClientSecret string
    RedirectURL  string
    Scopes       []string
}

// OAuth2Token represents an OAuth2 token response.
type OAuth2Token struct {
    AccessToken  string    `json:"access_token"`
    TokenType    string    `json:"token_type"`
    ExpiresIn    int       `json:"expires_in"`
    RefreshToken string    `json:"refresh_token,omitempty"`
    Scope        string    `json:"scope,omitempty"`
    ExpiresAt    time.Time `json:"-"`
}

// Oauth2OAuth2Client handles OAuth2 token operations.
// NewOauth2OAuth2Client fills the URLs from the document's flows.
type Oauth2OAuth2Client struct {
    Config           Oauth2OAuth2Config
    AuthorizationURL string
    TokenURL         string
    HTTPClient       *http.Client
}

func NewOauth2OAuth2Client(cfg Oauth2OAuth2Config) *Oauth2OAuth2Client

// GetClientCredentialsToken obtains a token using client credentials.
// Generated for a scheme with a clientCredentials flow.
func (c *Oauth2OAuth2Client) GetClientCredentialsToken(ctx context.Context) (*OAuth2Token, error)

// RefreshToken refreshes an access token using a refresh token.
func (c *Oauth2OAuth2Client) RefreshToken(ctx context.Context, refreshToken string) (*OAuth2Token, error)

// WithOauth2OAuth2AutoRefresh sends the token and refreshes it once it is
// expired or within the grace period, when it carries a refresh token.
func WithOauth2OAuth2AutoRefresh(oauth2Client *Oauth2OAuth2Client, token *OAuth2Token, gracePeriod time.Duration) ClientOption
```

**Using OAuth2 Flows:**

```go
package main

import (
    "context"
    "log"
    "time"

    "myproject/generated/api"
)

func main() {
    // Create OAuth2 client
    oauth := api.NewOauth2OAuth2Client(api.Oauth2OAuth2Config{
        ClientID:     "your-client-id",
        ClientSecret: "your-client-secret",
        Scopes:       []string{"read", "write"},
    })

    // Get initial token
    token, err := oauth.GetClientCredentialsToken(context.Background())
    if err != nil {
        log.Fatal(err)
    }

    // Create API client with token
    client, err := api.NewClient(
        "https://api.example.com",
        api.WithOauth2OAuth2Token(token.AccessToken),
    )
    if err != nil {
        log.Fatal(err)
    }

    // Or use auto-refresh for long-running applications
    client, err = api.NewClient(
        "https://api.example.com",
        api.WithOauth2OAuth2AutoRefresh(oauth, token, 30*time.Second),
    )
    if err != nil {
        log.Fatal(err)
    }
    _ = client
}
```

### Credential Management

Generate credential provider interfaces for flexible authentication:

```go
package main

import (
    "log"
    
    "github.com/erraggy/oastools/generator"
)

func main() {
    result, err := generator.GenerateWithOptions(
        generator.WithFilePath("api.yaml"),
        generator.WithPackageName("api"),
        generator.WithClient(true),
        generator.WithCredentialMgmt(true),  // Generate credential management
    )
    if err != nil {
        log.Fatal(err)
    }
    
    if err := result.WriteFiles("./generated/api"); err != nil {
        log.Fatal(err)
    }
}
```

**Generated Credential Management:**

```go
// CredentialProvider provides credentials for authentication.
type CredentialProvider interface {
    GetCredential(ctx context.Context, name string) (string, error)
}

// MemoryCredentialProvider stores credentials in memory.
// Useful for testing and simple applications.
func NewMemoryCredentialProvider() *MemoryCredentialProvider
func (p *MemoryCredentialProvider) Set(name, value string)
func (p *MemoryCredentialProvider) Delete(name string)

// EnvCredentialProvider reads credentials from environment variables.
// With the prefix "MYAPP_", the credential "api_key" is read from MYAPP_API_KEY.
func NewEnvCredentialProvider(prefix string) *EnvCredentialProvider

// CredentialChain tries multiple providers in order.
func NewCredentialChain(providers ...CredentialProvider) *CredentialChain

// WithCredentialProvider fetches the named credential before each request and
// sends it as a Bearer token.
func WithCredentialProvider(provider CredentialProvider, credentialName string) ClientOption

// WithCredentialProviderHeader sends it in the named header instead.
func WithCredentialProviderHeader(provider CredentialProvider, credentialName, headerName string) ClientOption
```

**Using Credential Providers:**

```go
package main

import (
    "context"
    "log"

    "myproject/generated/api"
)

func main() {
    // Use environment variables for credentials: "api_key" is read from MYAPP_API_KEY
    envProvider := api.NewEnvCredentialProvider("MYAPP_")

    // Or create a chain for fallback
    memProvider := api.NewMemoryCredentialProvider()
    memProvider.Set("api_key", "fallback-key")
    chain := api.NewCredentialChain(envProvider, memProvider)

    client, err := api.NewClient(
        "https://api.example.com",
        api.WithCredentialProviderHeader(chain, "api_key", "X-API-Key"),
    )
    if err != nil {
        log.Fatal(err)
    }

    // The credential is fetched before each request
    result, err := client.GetResource(context.Background())
    if err != nil {
        log.Fatal(err)
    }

    log.Printf("Result: %+v", result)
}
```

### File Splitting for Large APIs

Configure file splitting when generating from large specifications:

```go
package main

import (
    "fmt"
    "log"
    
    "github.com/erraggy/oastools/generator"
)

func main() {
    result, err := generator.GenerateWithOptions(
        generator.WithFilePath("large-api.yaml"),  // 1000+ operations
        generator.WithPackageName("api"),
        generator.WithClient(true),
        
        // File splitting configuration
        generator.WithMaxLinesPerFile(2000),      // Split over 2000 estimated lines
        generator.WithMaxTypesPerFile(200),       // Split over 200 schemas
        generator.WithMaxOperationsPerFile(100),  // Split over 100 operations
        generator.WithSplitByTag(true),           // Group by operation tags
        generator.WithSplitByPathPrefix(true),    // Fallback: group by path prefix
    )
    if err != nil {
        log.Fatal(err)
    }
    
    if err := result.WriteFiles("./generated/api"); err != nil {
        log.Fatal(err)
    }
    
    fmt.Printf("Generated %d files:\n", len(result.Files))
    for _, file := range result.Files {
        fmt.Printf("  %s (%d bytes)\n", file.Name, len(file.Content))
    }
}
```

**Example Output Structure for Large API:**

```
generated/api/
├── client.go                 # Core client type and helpers
├── client_admin.go           # Operations tagged "admin"
├── client_orders.go          # Operations tagged "orders"
├── client_products.go        # Operations tagged "products"
├── client_users.go           # Operations tagged "users"
├── types.go                  # Shared types
├── types_orders.go           # Types for orders operations
├── types_users.go            # Types for users operations
├── security_helpers.go       # Authentication helpers
└── README.md                 # Usage documentation
```

### Server-Side Security Enforcement

Generate the operations' security requirements and a `SecurityValidator`. The file is written only when a client is generated too:

```go
package main

import (
    "log"
    
    "github.com/erraggy/oastools/generator"
)

func main() {
    result, err := generator.GenerateWithOptions(
        generator.WithFilePath("api.yaml"),
        generator.WithPackageName("api"),
        generator.WithClient(true),
        generator.WithServer(true),
        generator.WithSecurityEnforce(true),  // Generate SecurityValidator
    )
    if err != nil {
        log.Fatal(err)
    }
    
    if err := result.WriteFiles("./generated/api"); err != nil {
        log.Fatal(err)
    }
}
```

**Generated Security Enforcement:**

```go
// SecurityRequirement describes a security requirement for an operation.
type SecurityRequirement struct {
    Scheme string
    Scopes []string
}

// OperationSecurity maps the name of each operation's Go method to its security
// requirements.
var OperationSecurity = map[string][]SecurityRequirement{
    "AdminAction": {{Scheme: "bearerAuth", Scopes: []string{"admin"}}},
    "CreateUser":  {{Scheme: "bearerAuth", Scopes: []string{"write"}}},
    "ListUsers":   {{Scheme: "bearerAuth", Scopes: []string{"read"}}},
}

// ConfigureScheme says that a scheme is available, with these scopes.
func (v *SecurityValidator) ConfigureScheme(scheme string, scopes ...string)

// ValidateOperation returns an error when none of the schemes listed for an
// operation is configured with the scopes it needs. It returns nil for a name
// that is not a key of OperationSecurity.
func (v *SecurityValidator) ValidateOperation(methodName string) error
```

One scheme configured with its scopes is enough for `ValidateOperation`, also where the document requires two together:

```yaml
security:
  - apiKey: []      # both are required, and ValidateOperation accepts either
    clientId: []
```

### High-Performance Generation with Pre-Parsed Documents

For workflows that combine parsing, validation, and generation:

```go
package main

import (
    "fmt"
    "log"
    "time"
    
    "github.com/erraggy/oastools/generator"
    "github.com/erraggy/oastools/parser"
    "github.com/erraggy/oastools/validator"
)

func main() {
    // Parse once
    parseResult, err := parser.ParseWithOptions(
        parser.WithFilePath("api.yaml"),
        parser.WithValidateStructure(true),
    )
    if err != nil {
        log.Fatal(err)
    }
    
    // Validate
    valResult, err := validator.ValidateWithOptions(
        validator.WithParsed(*parseResult),
    )
    if err != nil {
        log.Fatal(err)
    }
    if !valResult.Valid {
        log.Fatal("Specification has validation errors")
    }
    
    // Generate from pre-parsed document
    start := time.Now()
    genResult, err := generator.GenerateWithOptions(
        generator.WithParsed(*parseResult),
        generator.WithPackageName("api"),
        generator.WithClient(true),
        generator.WithServer(true),
    )
    elapsed := time.Since(start)
    
    if err != nil {
        log.Fatal(err)
    }
    
    fmt.Printf("Generation completed in %v\n", elapsed)
    fmt.Printf("Files generated: %d\n", len(genResult.Files))
    
    if err := genResult.WriteFiles("./generated/api"); err != nil {
        log.Fatal(err)
    }
}
```

[↑ Back to top](#top)

## Source Map Integration

Source maps enable **precise issue locations** by tracking line and column numbers from your YAML/JSON source. Without source maps, generation issues only show JSON paths. With source maps, issues include file:line:column positions that IDEs can click to jump directly to the problematic schema or operation.

**Without source maps:**

```
warning: components.schemas.Order: schema has no properties defined
```

**With source maps:**

```
openapi.yaml:142:5: warning: schema has no properties defined
```

To enable source map tracking:

```go
parseResult, _ := parser.ParseWithOptions(
    parser.WithFilePath("openapi.yaml"),
    parser.WithSourceMap(true),  // Enable line tracking during parse
)

result, _ := generator.GenerateWithOptions(
    generator.WithParsed(*parseResult),
    generator.WithSourceMap(parseResult.SourceMap),  // Pass to generator
    generator.WithPackageName("api"),
    generator.WithClient(true),
)

// Issues now include line/column/file info
for _, issue := range result.Issues {
    if issue.HasLocation() {
        // IDE-friendly format: file:line:column
        fmt.Printf("%s: %s: %s\n", issue.Location(), issue.Severity, issue.Message)
    } else {
        // Fallback to JSON path
        fmt.Printf("%s: %s: %s\n", issue.Path, issue.Severity, issue.Message)
    }
}
```

The `Location()` method returns the IDE-friendly `file:line:column` format. The `HasLocation()` method checks if line info is available (returns `true` when `Line > 0`).

[Back to top](#top)

## Configuration Reference

### Generator Fields

```go
type Generator struct {
    // Package name for generated code (default: "api")
    PackageName string
    
    // Generation modes
    GenerateClient bool
    GenerateServer bool
    GenerateTypes  bool  // Auto-enabled with client or server
    
    // Type options
    UsePointers       bool  // Pointer types for optional fields (default: true)
    IncludeValidation bool  // Validation tags on structs (default: true)
    
    // Behavior
    StrictMode  bool  // Fail on any issues
    IncludeInfo bool  // Include informational messages
    
    // File splitting
    MaxLinesPerFile      int   // Default: 2000, 0 = no limit
    MaxTypesPerFile      int   // Default: 200
    MaxOperationsPerFile int   // Default: 100
    SplitByTag           bool  // Default: true
    SplitByPathPrefix    bool  // Default: true

    // Refuse a document whose output is over this many bytes
    MaxOutputBytes int  // Default: 0 (64 MiB, or 32 times the source), negative = no limit
    
    // Security options
    GenerateSecurity        bool  // Default: true when GenerateClient
    GenerateOAuth2Flows     bool
    GenerateCredentialMgmt  bool
    GenerateSecurityEnforce bool
    GenerateOIDCDiscovery   bool
    GenerateReadme          bool  // Default: true
}
```

### Available Options

| Option | Description |
|--------|-------------|
| `WithFilePath(string)` | Input specification path or URL |
| `WithParsed(ParseResult)` | Pre-parsed specification |
| `WithPackageName(string)` | Go package name |
| `WithClient(bool)` | Enable client generation |
| `WithServer(bool)` | Enable server generation |
| `WithTypes(bool)` | Enable types-only generation |
| `WithSecurity(bool)` | Enable security helpers |
| `WithOAuth2Flows(bool)` | Enable OAuth2 flow helpers |
| `WithCredentialMgmt(bool)` | Enable credential management |
| `WithSecurityEnforce(bool)` | Enable security enforcement |
| `WithOIDCDiscovery(bool)` | Enable OIDC discovery client |
| `WithMaxLinesPerFile(int)` | Estimated lines over which the output is split |
| `WithMaxOutputBytes(int)` | Refuse a document whose output is over this many bytes |
| `WithSplitByTag(bool)` | Group operations by tag |
| `WithReadme(bool)` | Generate README.md |
| `WithServerResponses(bool)` | Generate typed response writers |
| `WithServerBinder(bool)` | Generate request parameter binding |
| `WithServerMiddleware(bool)` | Generate validation middleware |
| `WithServerRouter(string)` | Generate HTTP router ("stdlib", "chi") |
| `WithServerStubs(bool)` | Generate stub server for testing |
| `WithServerEmbedSpec(bool)` | Embed the OpenAPI spec in generated code |
| `WithServerAll()` | Enable all server extensions |

[↑ Back to top](#top)

## GenerateResult Structure

```go
type GenerateResult struct {
    // Files contains all generated files
    Files []GeneratedFile

    // Version info
    SourceVersion    string
    SourceOASVersion parser.OASVersion
    SourceFormat     parser.SourceFormat
    PackageName      string

    // Statistics
    GeneratedTypes      int
    GeneratedOperations int

    // Timing and size
    LoadTime      time.Duration
    GenerateTime  time.Duration
    SourceSize    int64
    Stats         parser.DocumentStats
    Success       bool

    // Issues encountered
    Issues        []GenerateIssue
    InfoCount     int
    WarningCount  int
    CriticalCount int
}

type GeneratedFile struct {
    Name    string
    Content []byte
}
```

[↑ Back to top](#top)

## Best Practices

**Always validate before generating** to ensure your specification is correct. Generation from invalid specs may produce incorrect or incomplete code.

**Use meaningful operation IDs** in your OpenAPI spec. These become method names in the generated client and server interfaces.

**Choose pointer usage based on your needs.** Pointers for optional fields (`UsePointers: true`) allows distinguishing between "not set" and "set to zero value", but requires nil checks. Value types are simpler but lose this distinction.

**Enable security helpers when generating clients** to get type-safe authentication configuration rather than manually setting headers.

**Use file splitting for large APIs** to improve compilation times and code organization. The default thresholds work well for most cases.

**Keep generated code in a separate package** from your hand-written code. This makes regeneration safe and keeps the boundary clear.

**Commit generated code to version control** so that consumers don't need the generator installed. Tag generated files with `// Code generated by oastools. DO NOT EDIT.`

**Use the README generation feature** to provide usage documentation alongside the generated code.

---

## Learn More

For additional examples and complete API documentation:

- 📦 [API Reference on pkg.go.dev](https://pkg.go.dev/github.com/erraggy/oastools/generator) - Complete API documentation with all examples
- 🖥️ [Server extensions example](https://pkg.go.dev/github.com/erraggy/oastools/generator#example-package-WithServerExtensions) - Full server framework generation
- 🔀 [Server router example](https://pkg.go.dev/github.com/erraggy/oastools/generator#example-package-WithServerRouter) - HTTP routing generation
- 🦊 [Chi router example](https://pkg.go.dev/github.com/erraggy/oastools/generator#example-package-WithChiRouter) - Chi framework support
- 🧪 [Server stubs example](https://pkg.go.dev/github.com/erraggy/oastools/generator#example-package-WithServerStubs) - Test stub generation

### Full Working Examples

The [`examples/`](https://github.com/erraggy/oastools/tree/main/examples) directory contains complete, generated modules you can browse:

- **[examples/petstore/](https://github.com/erraggy/oastools/tree/main/examples/petstore)** - Full client/server with OAuth2 flows, OIDC discovery, credential management, security enforcement, and all server extensions generated from the [Swagger Petstore API](https://petstore.swagger.io/)
