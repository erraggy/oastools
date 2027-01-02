// Package parser provides parsing for OpenAPI Specification documents.
//
// The parser supports OAS 2.0 through OAS 3.2.1 in YAML and JSON formats. It can
// resolve external references ($ref), validate structure, and preserve unknown
// fields for forward compatibility and extension properties. The parser can load
// specifications from local files or remote URLs (http:// or https://).
//
// # Quick Start
//
// Parse a file using functional options:
//
//	result, err := parser.ParseWithOptions(
//		parser.WithFilePath("openapi.yaml"),
//		parser.WithValidateStructure(true),
//	)
//	if err != nil {
//		log.Fatal(err)
//	}
//	if len(result.Errors) > 0 {
//		fmt.Printf("Parse errors: %d\n", len(result.Errors))
//	}
//
// Parse from a URL:
//
//	result, err := parser.ParseWithOptions(
//		parser.WithFilePath("https://example.com/api/openapi.yaml"),
//		parser.WithValidateStructure(true),
//	)
//	if err != nil {
//		log.Fatal(err)
//	}
//
// Or create a reusable Parser instance:
//
//	p := parser.New()
//	p.ResolveRefs = false
//	result1, _ := p.Parse("api1.yaml")
//	result2, _ := p.Parse("https://example.com/api2.yaml")
//
// # Features and Security
//
// The parser validates operation IDs, status codes, and HTTP status codes. A
// file $ref is read only inside the directory the caller named (see Where File
// References Resolve). Reference resolution loads at most 100 external
// documents by default to prevent memory exhaustion.
//
// # Where a problem is reported
//
// A returned error means no document was produced: the input could not be read
// (a missing file, a failed fetch, a size limit) or could not be decoded
// (malformed YAML or JSON, an unsupported version, or both "swagger" and
// "openapi" at the root). A document that decodes but breaks a rule of the
// specification is returned, with the problem in ParseResult.Errors:
//
//	result, err := p.Parse("api.yaml")
//	if err != nil {
//		// the bytes could not be read as an OAS document
//	}
//	if len(result.Errors) > 0 {
//		// the document was read and something in it is wrong
//	}
//
// Check both. Treating a nil error as "this document is valid" misses every
// structural fault, and an invalid response status code is one of them.
//
// A value of the wrong type for its field is one of those problems. The document
// is returned without the value, so check ParseResult.InvalidTypeError before
// writing the document out or enforcing what it says. These errors match
// ErrInvalidType.
//
// info.version is the exception: a number or boolean written there without quotes
// is read as the text written, with a warning in ParseResult.Warnings.
//
// A YAML mapping key is read as the text written: an unquoted 200 is the key
// "200", and a key written null, Null, NULL or ~ is that word or that tilde. A
// key with no text at all (!!null "") is an error returned by the parse, which
// names its line and column. This is what a parse does: yaml.Unmarshal straight
// into a type of this package leaves the YAML library to read the keys, and the
// library drops an entry whose key it resolves to null. It also leaves out an
// unquoted << written as a value of any type, which a parse reads as that text.
// Schema and the other types with an UnmarshalYAML method put it back, except in
// an object whose keys do not say what each value is, such as one with a .nan
// key, and in a field or an extension that a merge has a null for. Types without
// one, such as Parameter, do not.
//
// With WithResolveRefs, the keys of a file or URL a $ref names are read the same
// way. One that has a key with no text is not used: the $ref stays as written,
// with a warning.
//
// An unquoted YAML date, such as 2024-01-01, is read as the text written and not
// as a time, since the tags OpenAPI allows a document have none for a date. This
// too is what a parse does: yaml.Unmarshal straight into a type of this package
// reads a time.Time where a field holds any value.
//
// Only the document being parsed is checked. A value of the wrong type that $ref
// resolution brings in from another file or URL is left out with no error.
//
// A number is checked as a float64 holds it, so for an integer field a JSON or
// YAML fraction too small to survive that (3.00000000000000001) can be read as
// the integer beside it.
//
// The other entries in ParseResult.Errors come from structure validation, which
// WithValidateStructure(false) turns off; type errors are reported either way. A
// caller that disables it and wants the structural findings should run the
// validator package, which reports them independently.
//
// The author of a document chooses how many structure errors it has, so the first
// 100,000 are listed, and at most about 64 MiB of them. When there are more, the
// last entry is an [OmittedStructureErrors] with the number of the others, in all
// and of each kind, so len(result.Errors) is then not the number of errors:
//
//	var omitted *parser.OmittedStructureErrors
//	if n := len(result.Errors); n > 0 && errors.As(result.Errors[n-1], &omitted) {
//		fmt.Printf("%d errors listed, %d more\n", n-1, omitted.Total)
//	}
//
// The limit is fixed.
//
// HTTP/HTTPS $ref resolution is available via WithResolveHTTPRefs (opt-in for
// security). Use WithInsecureSkipVerify for self-signed certificates. HTTP
// responses are cached, size-limited, and protected against circular references.
// See the examples in example_test.go for more details.
//
// # HTTP Client Configuration
//
// By default, the parser creates an HTTP client with a 30-second timeout for
// fetching remote specifications. For advanced use cases, provide a custom
// HTTP client:
//
//	// Custom timeout for slow networks
//	client := &http.Client{Timeout: 60 * time.Second}
//	result, err := parser.ParseWithOptions(
//	    parser.WithFilePath("https://api.example.com/openapi.yaml"),
//	    parser.WithHTTPClient(client),
//	)
//
//	// Corporate proxy
//	proxyURL, _ := url.Parse("http://proxy.corp.internal:8080")
//	client := &http.Client{
//	    Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)},
//	}
//	result, err := parser.ParseWithOptions(
//	    parser.WithFilePath("https://internal-api.corp/spec.yaml"),
//	    parser.WithHTTPClient(client),
//	)
//
// When a custom client is provided, the InsecureSkipVerify option is ignored.
// Configure TLS settings directly on your client's transport instead.
//
// # Where File References Resolve
//
// A file $ref resolves against the directory of the file being parsed, and may
// not leave it: the read goes through a root opened on that directory, so a
// symlink cannot lead out either. A document fetched from a URL never resolves
// file references. Bytes and readers have no location of their own, so their
// file references are refused unless the caller names a directory with
// [WithBaseDir] or [Parser.BaseDir].
//
// # What a Reference Resolves To
//
// What a document resolves to depends on the document alone, never on the order
// a map is ranged in, so every parse of it gives the same result. Each $ref is
// replaced by its target as written, itself resolved by the same rule, and the
// keys written beside the $ref are dropped. Given:
//
//	paths:
//	  /node:
//	    get:
//	      responses:
//	        "200":
//	          description: ok
//	          content:
//	            application/json:
//	              schema: {$ref: '#/components/schemas/Node'}
//	components:
//	  schemas:
//	    Node:
//	      type: object
//	      properties:
//	        next: {$ref: '#/components/schemas/Node', description: the next node}
//	    Chain: {$ref: '#/components/schemas/Name'}
//	    Name: {type: string}
//
// resolution gives, case by case:
//
//   - A self-reference: a $ref met while its target is already being expanded
//     around it closes a cycle and is left exactly as written, siblings
//     included. The response schema becomes Node with next left as
//     {$ref: '#/components/schemas/Node', description: the next node}.
//   - Where a schema is declared is not inside its own expansion, so
//     components.schemas.Node gets Node inlined once at next, and the $ref is
//     left one level further down.
//   - A cycle through several schemas (A to B to C to A) is unrolled from
//     wherever it is entered until it returns to a schema already on the way.
//   - A chain: Chain becomes {type: string}, the end of the chain. Each link
//     of a chain is on the way as well, so given X: {$ref: Y} and
//     Y: {properties: {back: {$ref: X}}}, a use of X becomes Y with back left
//     as {$ref: X}.
//   - Keys beside a $ref that is replaced, such as a description, are dropped,
//     whatever the OAS version. In OAS 3.1 they carry meaning (a Reference
//     Object's summary and description override the target's, and a Schema
//     Object's other keywords apply beside its $ref), so
//     {$ref: '#/components/schemas/Name', description: a name} resolves to
//     {type: string}, losing the description.
//   - A schema used in many places resolves to the same value at each.
//   - A schema that leads to a cycle without being on one is inlined at each
//     use, holding the cycle unrolled as above.
//   - "#" (the whole document) is never inlined.
//   - A $ref that names nothing, or names a value that is not an object, is
//     left exactly as written, with a warning naming it.
//   - A Path Item $ref puts a copy of each operation where the $ref was, and
//     [Operation.ResolvedFrom] says where it was copied from.
//
// A $ref left in place because it closes a cycle, or because it is "#", adds a
// warning that circular references were found.
//
// A resolved document shares values between the places that use one target.
// In result.Data, a target that is neither on a cycle nor leads to one is one
// value at every use. In the typed Document each use has its own Schema, but
// they share the values the Schema holds as written: the Enum slice, the
// Example and Default values, and the values in Extra. A caller that changes a
// resolved document in place, through any of those, should take
// [OAS3Document.DeepCopy] or [OAS2Document.DeepCopy] first, or the change
// shows at every use. The fixer, converter, joiner and overlay packages never
// write through a shared value, but two of their results hand the shared values
// on: converting to the same version returns the source's own Document, and a
// joined document's schemas are the sources' own, enum, example, default and
// extension values included. A caller editing either result in place should
// take DeepCopy first as well.
//
// # Bounded Resolution
//
// Inlining copies a $ref's target at every use, so a small document can expand
// exponentially. When the resolved document would hold more than
// [MaxResolvedNodes] values (see [WithMaxResolvedNodes]), would nest deeper than
// the reference depth limit (see [WithMaxRefDepth]), or would use more external
// documents than the document limit allows (see [WithMaxCachedDocuments]), the
// document is returned exactly as written, with a warning in result.Warnings
// naming the limit. It is never returned partly inlined.
//
// The values are counted before anything is copied, as the resolved document
// would hold them. A $ref left in place is copied at each use with the keys
// written beside it, so it counts as one value with every value beside it, and
// those values are held to the depth limit like any other. In
//
//	X:
//	  $ref: '#'
//	  x-note: {a: 1, b: 2}
//
// X counts four values (X, x-note, a and b) where it is declared and at each
// use. The count follows the document only as deep as the depth limit, and a
// value past it counts as one, so a document past both limits reports the node
// limit when the values within the depth limit pass it, and the depth limit
// otherwise. Either way the count stops at the node limit, and it reads one
// value for each value it counts, except that a chain of references (a $ref to
// a $ref) that leads to a cycle through a schema holding no $ref is followed one
// link at a time at each use, so a use of one costs up to the depth limit in
// links. Any other chain, a ring of references included, is read once, whether
// it ends in a schema, in a $ref left as written, or past the depth limit.
//
// The external document limit counts the distinct documents the references
// name that load; one that fails to load is reported and not counted. A
// document holding {$ref: './a.yaml'}, {$ref: './b.yaml'} and
// {$ref: './missing.yaml'}, where only missing.yaml is absent, loads two: a
// limit of one returns it as written, and a limit of two resolves a.yaml and
// b.yaml and reports that missing.yaml could not be read.
//
// # Circular Reference Handling
//
// The parser resolves non-circular references normally even when circular
// references exist in the document. Only the $ref nodes that close a cycle
// remain unresolved (as written, "$ref" key included); all other references
// are fully inlined, and a warning is added to result.Warnings.
//
// To check for circular reference warnings after parsing:
//
//	result, err := parser.ParseWithOptions(
//		parser.WithFilePath("openapi.yaml"),
//		parser.WithResolveRefs(true),
//	)
//	if err != nil {
//		log.Fatal(err)
//	}
//	for _, warning := range result.Warnings {
//		if strings.Contains(warning, "Circular references") {
//			fmt.Println("Document contains circular references")
//		}
//	}
//
// # Resource Limits
//
// The parser enforces configurable resource limits to prevent denial-of-service:
//
//   - MaxRefDepth: Maximum depth for nested $ref resolution (default: 100)
//   - MaxCachedDocuments: Maximum distinct external documents that load, a
//     failed one not counted (default: 100)
//   - MaxFileSize: Maximum file size for external references (default: 10 MiB)
//   - MaxResolvedNodes: Maximum nodes a resolved document may hold (default:
//     5,000,000); past it the document is returned as written, with a warning
//   - MaxInputSize: Maximum size of the document being parsed (default: 100 MiB)
//
// Configure limits using functional options:
//
//	result, err := parser.ParseWithOptions(
//		parser.WithFilePath("openapi.yaml"),
//		parser.WithResolveRefs(true),         // Limits apply only when resolving
//		parser.WithMaxRefDepth(50),           // Reduce max depth
//		parser.WithMaxCachedDocuments(200),   // Allow more external documents
//		parser.WithMaxFileSize(20*1024*1024), // 20MB limit
//	)
//
// # Order-Preserving Marshaling
//
// The parser can preserve the original field ordering from source documents,
// enabling deterministic output for hash-based caching and diff-friendly
// serialization.
//
// Enable order preservation during parsing:
//
//	result, err := parser.ParseWithOptions(
//		parser.WithFilePath("openapi.yaml"),
//		parser.WithPreserveOrder(true),
//	)
//
// Then use the ordered marshal methods:
//
//	jsonBytes, _ := result.MarshalOrderedJSON()
//	yamlBytes, _ := result.MarshalOrderedYAML()
//
// For indented JSON output:
//
//	indentedJSON, _ := result.MarshalOrderedJSONIndent("", "  ")
//
// Use cases for order-preserving marshaling:
//   - Hash-based caching where roundtrip identity matters
//   - Minimizing diffs when editing and re-serializing specs
//   - Maintaining human-friendly key ordering
//   - CI pipelines that compare serialized output
//
// With PreserveOrder these methods write ParseResult.Data, not
// ParseResult.Document, so a field set in Document is not in the output. A
// change made inside a map or a list that the two share (in an extension,
// example, default or enum) is. To write a changed document, or one held on its
// own, as YAML:
//
//	yamlBytes, _ := (&parser.ParseResult{Document: doc}).MarshalOrderedYAML()
//
// When PreserveOrder is not enabled, the ordered marshal methods fall back
// to standard marshaling, which sorts map keys alphabetically for determinism.
//
// Check if order was preserved after parsing:
//
//	if result.HasPreservedOrder() {
//		// Order information is available
//	}
//
// # Source Naming for Pre-Parsed Documents
//
// When parsing from bytes or io.Reader (common when fetching specs from HTTP
// or databases), the default SourcePath is generic ("ParseBytes.yaml" or
// "ParseReader.yaml"). Use WithSourceName to set a meaningful identifier:
//
//	result, err := parser.ParseWithOptions(
//		parser.WithBytes(specData),
//		parser.WithSourceName("users-api"),
//	)
//
// This is especially important when joining multiple pre-parsed documents, as
// the joiner uses SourcePath in collision reports. Without meaningful names,
// collision reports show unhelpful text like "ParseBytes.yaml vs ParseBytes.yaml".
// The joiner will emit info-level warnings for documents with generic source names.
//
// Alternatively, you can set SourcePath directly on the ParseResult after parsing:
//
//	result, err := parser.ParseWithOptions(parser.WithBytes(specData))
//	result.SourcePath = "users-api"
//
// # OAS 3.2.0 Features
//
// The parser models the full set of fixed fields OAS 3.2.0 added over 3.1.1:
//
//   - OpenAPI Object: $self (OAS3Document.Self)
//   - Components Object: mediaTypes (Components.MediaTypes)
//   - Path Item Object: query, additionalOperations (OperationPathSegment names the segment a GetOperations entry lives under)
//   - Tag Object: summary, parent, kind
//   - Server Object: name
//   - Response Object: summary
//   - Media Type Object: itemSchema, itemEncoding, prefixEncoding
//   - Encoding Object: encoding, itemEncoding, prefixEncoding
//   - Example Object: dataValue, serializedValue
//   - Security Scheme Object: deprecated, oauth2MetadataUrl
//   - OAuth Flows Object: deviceAuthorization
//   - OAuth Flow Object: deviceAuthorizationUrl
//   - Discriminator Object: defaultMapping
//   - XML Object: nodeType
//   - Parameter Object: in: "querystring" (ParamInQueryString)
//
// https://spec.openapis.org/oas/v3.2.0.html
//
// # JSON Schema 2020-12 Keywords
//
// The parser supports JSON Schema Draft 2020-12 keywords for OAS 3.1+:
//   - unevaluatedProperties/unevaluatedItems: Strict validation (parsed as bool,
//     *Schema, or []*Schema for the OAS 2.0 tuple form)
//   - contentEncoding/contentMediaType/contentSchema: Encoded content validation
//   - prefixItems, contains, propertyNames, dependentSchemas, $defs: Advanced schema features
//
// # Array Index References
//
// JSON Pointer references support array indices per RFC 6901:
//
//	$ref: '#/paths/~1users/get/parameters/0/schema'
//
// # ParseResult Fields
//
// ParseResult includes the detected Version, OASVersion, SourceFormat (JSON or YAML),
// and any parsing Errors or Warnings. The Document field contains the parsed OAS2Document
// or OAS3Document. The SourceFormat field can be used by conversion and joining tools to
// preserve the original file format. See the exported ParseResult and document type fields
// for complete details.
//
// # Document Type Helpers
//
// ParseResult provides convenient methods for version checking and type assertion:
//
//	result, _ := parser.ParseWithOptions(parser.WithFilePath("api.yaml"))
//
//	// Version checking
//	if result.IsOAS2() {
//		fmt.Println("This is a Swagger 2.0 document")
//	}
//	if result.IsOAS3() {
//		fmt.Println("This is an OAS 3.x document")
//	}
//
//	// Safe type assertion
//	if doc, ok := result.OAS3Document(); ok {
//		fmt.Printf("API: %s v%s\n", doc.Info.Title, doc.Info.Version)
//	}
//	if doc, ok := result.OAS2Document(); ok {
//		fmt.Printf("Swagger: %s v%s\n", doc.Info.Title, doc.Info.Version)
//	}
//
// These helpers eliminate the need for manual type switches on the Document field.
//
// # Version-Agnostic Access
//
// For code that needs to work uniformly across OAS 2.0 and 3.x documents without
// version-specific type switches, use the [DocumentAccessor] interface:
//
//	result, _ := parser.ParseWithOptions(parser.WithFilePath("api.yaml"))
//	if accessor := result.AsAccessor(); accessor != nil {
//	    // Unified access to paths, schemas, etc.
//	    for path := range accessor.GetPaths() {
//	        fmt.Println("Path:", path)
//	    }
//	    for name := range accessor.GetSchemas() {
//	        // Returns Definitions (2.0) or Components.Schemas (3.x)
//	        fmt.Println("Schema:", name)
//	    }
//	    // Get the schema $ref prefix for this version
//	    fmt.Println("Prefix:", accessor.SchemaRefPrefix())
//	}
//
// DocumentAccessor provides methods like GetPaths, GetSchemas, GetSecuritySchemes,
// GetParameters, and GetResponses that automatically map to the correct location
// for each OAS version.
//
// # Related Packages
//
// After parsing, use these packages for additional operations:
//   - [github.com/erraggy/oastools/validator] - Validate specifications against OAS rules
//   - [github.com/erraggy/oastools/fixer] - Fix common validation errors automatically
//   - [github.com/erraggy/oastools/converter] - Convert between OAS versions (2.0 ↔ 3.x)
//   - [github.com/erraggy/oastools/joiner] - Join multiple specifications into one
//   - [github.com/erraggy/oastools/differ] - Compare specifications and detect breaking changes
//   - [github.com/erraggy/oastools/generator] - Generate Go code from specifications
//   - [github.com/erraggy/oastools/builder] - Programmatically build specifications
//   - [github.com/erraggy/oastools/overlay] - Apply overlay transformations
package parser
