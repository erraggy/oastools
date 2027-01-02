// Package generator provides Go code generation from OpenAPI Specification documents.
//
// The generator creates idiomatic Go code for API clients and server stubs from
// OAS 2.0 and OAS 3.x specifications. Generated code emphasizes type safety,
// proper error handling, and clean interfaces.
//
// # Quick Start
//
// Generate a client using functional options:
//
//	result, err := generator.GenerateWithOptions(
//		generator.WithFilePath("openapi.yaml"),
//		generator.WithPackageName("petstore"),
//		generator.WithClient(true),
//	)
//	if err != nil {
//		log.Fatal(err)
//	}
//	if err := result.WriteFiles("./generated"); err != nil {
//		log.Fatal(err)
//	}
//
// Or use a reusable Generator instance:
//
//	g := generator.New()
//	g.PackageName = "petstore"
//	g.GenerateClient = true
//	g.GenerateServer = true
//	result, _ := g.Generate("openapi.yaml")
//	result.WriteFiles("./generated")
//
// # Generation Modes
//
// The generator supports three modes:
//   - Client: HTTP client with methods for each operation
//   - Server: Interface definitions and request/response types
//   - Types: Schema-only generation (models)
//
// # Security Generation
//
// When generating clients, the generator automatically creates security helper
// functions based on the security schemes defined in the OpenAPI specification.
// These helpers are generated as ClientOption functions that configure authentication.
//
// Security scheme types and generated helpers:
//   - apiKey (header): With{Name}APIKey(key string) ClientOption
//   - apiKey (query): With{Name}APIKeyQuery(key string) ClientOption
//   - apiKey (cookie): With{Name}APIKeyCookie(key string) ClientOption
//   - http/basic: With{Name}BasicAuth(username, password string) ClientOption
//   - http/bearer: With{Name}BearerToken(token string) ClientOption
//   - oauth2: With{Name}OAuth2Token(token string) ClientOption
//   - openIdConnect: With{Name}Token(token string) ClientOption
//
// Enable security generation with WithSecurity(true) or WithGenerateSecurity(true).
//
// # OAuth2 Flow Generation
//
// For APIs using OAuth2, the generator can create full OAuth2 client implementations
// with support for all standard flows:
//
//	result, err := generator.GenerateWithOptions(
//		generator.WithFilePath("openapi.yaml"),
//		generator.WithPackageName("api"),
//		generator.WithClient(true),
//		generator.WithOAuth2Flows(true),
//	)
//
// Generated OAuth2 code includes:
//   - OAuth2Config struct for client configuration
//   - OAuth2Token struct with access/refresh tokens
//   - OAuth2Client with flow-specific methods
//   - GetAuthorizationURL() for authorization code flow
//   - ExchangeCode() to exchange auth codes for tokens
//   - GeneratePKCEChallenge() for PKCE challenge generation (RFC 7636)
//   - GetAuthorizationURLWithPKCE() for secure authorization with PKCE
//   - ExchangeCodeWithPKCE() to exchange auth codes with code verifier
//   - GetClientCredentialsToken() for client credentials flow
//   - GetPasswordToken() for password flow (with warnings)
//   - GetImplicitAuthorizationURL() for implicit flow (deprecated)
//   - RefreshToken() for token refresh
//   - WithOAuth2AutoRefresh() ClientOption for automatic token refresh
//
// # Credential Management
//
// The generator can create credential provider interfaces for flexible authentication:
//
//	result, err := generator.GenerateWithOptions(
//		generator.WithFilePath("openapi.yaml"),
//		generator.WithPackageName("api"),
//		generator.WithClient(true),
//		generator.WithCredentialMgmt(true),
//	)
//
// Generated credential code includes:
//   - CredentialProvider interface
//   - MemoryCredentialProvider for testing
//   - EnvCredentialProvider for environment variables
//   - CredentialChain for fallback providers
//   - WithCredentialProvider() ClientOption
//
// # Security Enforcement
//
// Generate the operations' security requirements and a validator for them. The
// file is written only when a client is generated too:
//
//	result, err := generator.GenerateWithOptions(
//		generator.WithFilePath("openapi.yaml"),
//		generator.WithPackageName("api"),
//		generator.WithClient(true),
//		generator.WithServer(true),
//		generator.WithSecurityEnforce(true),
//	)
//
// Generated enforcement code includes:
//   - SecurityRequirement struct
//   - OperationSecurity map, keyed by the name of the operation's Go method
//   - SecurityValidator, whose ValidateOperation says whether a scheme the
//     operation lists is configured with the scopes it needs
//
// # OpenID Connect Discovery
//
// For APIs using OpenID Connect, generate automatic discovery and configuration:
//
//	result, err := generator.GenerateWithOptions(
//		generator.WithFilePath("openapi.yaml"),
//		generator.WithPackageName("api"),
//		generator.WithClient(true),
//		generator.WithOIDCDiscovery(true),
//	)
//
// Generated OIDC code includes:
//   - OIDCConfiguration struct
//   - OIDCDiscoveryClient for .well-known discovery
//   - GetOAuth2ConfigFromOIDC() helper
//
// # File Splitting for Large APIs
//
// For large APIs (like Microsoft Graph), the generator can split output across
// multiple files based on operation tags or path prefixes:
//
//	result, err := generator.GenerateWithOptions(
//		generator.WithFilePath("large-api.yaml"),
//		generator.WithPackageName("api"),
//		generator.WithClient(true),
//		generator.WithMaxLinesPerFile(2000),
//		generator.WithSplitByTag(true),
//	)
//
// File splitting options:
//   - WithMaxLinesPerFile(n): Split over this many estimated lines (default: 2000)
//   - WithMaxTypesPerFile(n): Split over this many schemas (default: 200)
//   - WithMaxOperationsPerFile(n): Split over this many operations (default: 100)
//   - WithSplitByTag(bool): Split by operation tags (default: true)
//   - WithSplitByPathPrefix(bool): Split by path prefix (default: true)
//
// The limits are for the whole document and decide whether it is split. The files
// of a tag or a path prefix hold all of its operations, however many.
//
// When neither tags nor path prefixes give more than one group, the operations
// are split into chunks ordered by operationId, each named after the first
// letters of its first and last operationId. A group whose file name is taken
// gets a number: two chunks from g to g are client_g.go and client_g_2.go.
//
// Files of an earlier run are not deleted. Delete them before regenerating
// when their names may have changed, since both would declare the same methods.
//
// # Operations
//
// A client and a server have a method for each operation under paths whose HTTP
// method the document's OAS version defines, including those behind a local path
// item $ref. One of these that gets none is reported as a warning, which strict
// mode fails on. Nothing is generated from the operations under webhooks or in an
// operation's callbacks, or for a method the version does not define, such as
// query in a 3.1 document, with no warning.
//
// # Output Limit
//
// A document can name one long text thousands of times, so its code can be many
// times its size. A document whose output is over MaxOutputBytes
// (WithMaxOutputBytes) is refused with an error that matches
// oaserrors.ErrResourceLimit. The default is 64 MiB, or 32 times the size of the
// source when that is more, and 512 MiB for a parse result with no SourceSize.
//
// # README Generation
//
// Generate a README.md file documenting the generated code:
//
//	result, err := generator.GenerateWithOptions(
//		generator.WithFilePath("openapi.yaml"),
//		generator.WithPackageName("api"),
//		generator.WithClient(true),
//		generator.WithReadme(true),
//	)
//
// The generated README includes:
//   - API overview and version info
//   - Generated file descriptions
//   - Security configuration examples
//   - Regeneration command
//
// # Server Extensions
//
// When generating server code, additional extensions provide a complete server
// framework with runtime validation, request binding, routing, and testing support:
//
//	result, err := generator.GenerateWithOptions(
//		generator.WithFilePath("openapi.yaml"),
//		generator.WithPackageName("api"),
//		generator.WithServer(true),
//		generator.WithServerAll(), // Enable all server extensions
//	)
//
// Server extension options:
//   - WithServerResponses(bool): Typed response writers with Status*() methods
//   - WithServerBinder(bool): Request parameter binding using httpvalidator
//   - WithServerMiddleware(bool): Validation middleware for request/response validation
//   - WithServerRouter(string): HTTP router generation ("stdlib", "chi")
//   - WithServerStubs(bool): Configurable stub implementations for testing
//   - WithServerAll(): Enable all server extensions at once
//
// Generated server extension files:
//   - server_responses.go: Per-operation response types with WriteTo() methods
//   - server_binder.go: RequestBinder with Bind{Operation}Request() methods
//   - server_middleware.go: ValidationMiddleware with configurable error handling
//   - server_router.go: ServerRouter implementing http.Handler, which serves
//     a path under the base path of the document's servers or basePath
//   - server_stubs.go: StubServer with configurable function fields for testing
//
// Example router setup with error logging:
//
//	router, _ := NewServerRouter(server, parsed,
//		WithMiddleware(ValidationMiddleware(parsed)),
//		WithErrorHandler(func(r *http.Request, err error) {
//			log.Printf("Error: %s %s: %v", r.Method, r.URL.Path, err)
//		}),
//	)
//	http.ListenAndServe(":8080", router)
//
// # Type Mapping
//
// OpenAPI types are mapped to Go types as follows:
//   - string → string (with format handling: date-time→time.Time, uuid→string, etc.)
//   - integer → int64 (int32 for format: int32)
//   - number → float64 (float32 for format: float)
//   - boolean → bool
//   - array → []T, except the OAS 2.0 tuple form of items, which types each
//     position separately and generates a struct with one field per position
//     plus JSON methods that keep it an array on the wire
//   - object → struct or map[string]T
//
// Optional fields use pointers, and nullable fields in OAS 3.1+ are handled
// with pointer types or generic Option[T] types (configurable).
//
// # Generated Files
//
// The generator produces the following files:
//   - types.go: Model structs from components/schemas
//   - client.go: HTTP client (when GenerateClient is true)
//   - server.go: Server interface (when GenerateServer is true)
//   - security_helpers.go: Security ClientOption functions (when GenerateSecurity is true)
//   - oauth2_{name}.go: OAuth2 client for each OAuth2 scheme (when GenerateOAuth2Flows is true)
//   - credentials.go: Credential provider interfaces (when GenerateCredentialMgmt is true)
//   - security_enforce.go: Security validation (when GenerateSecurityEnforce is true)
//   - oidc_discovery.go: OIDC discovery client (when GenerateOIDCDiscovery is true)
//   - README.md: Documentation (when GenerateReadme and GenerateClient are true)
//   - server_responses.go: Response types (when ServerResponses or ServerAll is set)
//   - server_binder.go: Request binding (when ServerBinder or ServerAll is set)
//   - server_middleware.go: Validation middleware (when ServerMiddleware or ServerAll is set)
//   - server_router.go: HTTP router (when ServerRouter or ServerAll is set)
//   - server_stubs.go: Test stubs (when ServerStubs or ServerAll is set)
//
// See the exported GenerateResult and GenerateIssue types for complete details.
//
// # Related Packages
//
// The generator integrates with other oastools packages:
//   - [github.com/erraggy/oastools/parser] - Parse specifications before code generation
//   - [github.com/erraggy/oastools/validator] - Validate specifications before generation
//   - [github.com/erraggy/oastools/fixer] - Fix common validation errors before generation
//   - [github.com/erraggy/oastools/converter] - Convert OAS versions before generation
//   - [github.com/erraggy/oastools/joiner] - Join specifications before generation
//   - [github.com/erraggy/oastools/differ] - Compare specifications to understand changes
//   - [github.com/erraggy/oastools/builder] - Programmatically build specifications
package generator
