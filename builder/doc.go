// Package builder provides programmatic construction of OpenAPI Specification documents.
//
// The builder package enables users to construct OAS documents in Go using a fluent API
// with automatic reflection-based schema generation. Go types are passed directly to the
// API, and the builder automatically generates OpenAPI-compatible JSON schemas.
//
// # Supported Versions
//
// The builder supports both OAS 2.0 (Swagger) and OAS 3.x (3.0.0 through 3.2.1).
// Use New() with the desired OAS version and the corresponding Build method:
//
//   - New(parser.OASVersion20) + BuildOAS2() → *parser.OAS2Document with schemas in "definitions"
//   - New(parser.OASVersion3xx) + BuildOAS3() → *parser.OAS3Document with schemas in "components/schemas"
//
// The $ref paths are automatically adjusted based on the OAS version:
//   - OAS 2.0: "#/definitions/", "#/parameters/", "#/responses/"
//   - OAS 3.x: "#/components/schemas/", "#/components/parameters/", "#/components/responses/"
//
// # Validation
//
// The builder does not perform full OAS specification validation. It does check
// the info object: every Build* method returns an error listing each problem if:
//   - there is no info object, or its title or version is empty
//   - a license is set without a name
//   - contact.url or license.url is not a URI reference, termsOfService is not
//     one (OAS 3.0 and later), or contact.email is not an email address
//   - the version is before 3.1 and summary or license.identifier is set
//   - license.identifier and license.url are both set
//   - license.identifier is not an SPDX license expression
//
// Use the validator package to validate the rest of a built document:
//
//	result, _ := spec.BuildResult()
//	valResult, _ := validator.ValidateWithOptions(validator.WithParsed(*result))
//
// # Quick Start
//
// Build an OAS 3.x API specification:
//
//	spec := builder.New(parser.OASVersion320).
//		SetTitle("My API").
//		SetVersion("1.0.0")
//
//	spec.AddOperation(http.MethodGet, "/users",
//		builder.WithOperationID("listUsers"),
//		builder.WithResponse(http.StatusOK, []User{}),
//	)
//
//	doc, err := spec.BuildOAS3()
//	if err != nil {
//		log.Fatal(err)
//	}
//	// doc is *parser.OAS3Document - no type assertion needed
//
// Build an OAS 2.0 (Swagger) API specification:
//
//	spec := builder.New(parser.OASVersion20).
//		SetTitle("My API").
//		SetVersion("1.0.0")
//
//	spec.AddOperation(http.MethodGet, "/users",
//		builder.WithOperationID("listUsers"),
//		builder.WithResponse(http.StatusOK, []User{}),
//	)
//
//	doc, err := spec.BuildOAS2()
//	if err != nil {
//		log.Fatal(err)
//	}
//	// doc is *parser.OAS2Document - no type assertion needed
//
// # Modifying Existing Documents
//
// Use FromDocument or FromOAS2Document to create a builder from an existing
// document. A build writes every field of that document back, with what the
// builder added merged in. A few are derived: openapi is kept as written when
// it is a 3.x version with no prerelease suffix and is the builder's version
// otherwise (swagger is always "2.0"), a 3.0 document with no paths gets an
// empty Paths Object (and an OAS 2.0 document always has paths), and
// OASVersion is the builder's version. An empty map inside components (such
// as `schemas: {}`) or an empty OAS 2.0 definitions, parameters, responses or
// securityDefinitions map stays in the built document but the writers leave it
// out, as for a parsed document:
//
//	// For OAS 3.x documents
//	b := builder.FromDocument(existingOAS3Doc)
//	b.AddOperation(http.MethodPost, "/users", ...)
//	newDoc, _ := b.BuildOAS3()
//
//	// For OAS 2.0 documents
//	b := builder.FromOAS2Document(existingSwaggerDoc)
//	b.AddOperation(http.MethodPost, "/users", ...)
//	newDoc, _ := b.BuildOAS2()
//
// The builder works on a deep copy of the document, so the document given is
// left as it was. A caller that will not use the document again can skip the
// copy, which is most of what FromDocument costs, with WithOwnedDocument(true).
// The builder then works on the document itself: an operation added at a path
// the document holds goes into its Path Item, and a built document shares its
// objects. A change to an object the document shares with another document
// reaches that one too, and a built document shares the maps and objects of
// the builder that built it. Read the result from the built document;
// WithOwnedDocument says which of the builder's writes reach the given
// document:
//
//	b := builder.FromDocument(parsedDoc, builder.WithOwnedDocument(true))
//
// # Webhooks (OAS 3.1+)
//
// For OAS 3.1+ specifications, webhooks can be added using AddWebhook. A build
// fails if AddWebhook was called on a builder whose version is earlier than
// 3.1:
//
//	spec := builder.New(parser.OASVersion310).
//		SetTitle("Webhook API").
//		SetVersion("1.0.0").
//		AddWebhook("userCreated", http.MethodPost,
//			builder.WithRequestBody("application/json", UserEvent{}),
//			builder.WithResponse(http.StatusOK, struct{}{}),
//		)
//
// # External Documentation
//
// Add document-level external documentation using SetExternalDocs:
//
//	spec := builder.New(parser.OASVersion320).
//		SetTitle("My API").
//		SetVersion("1.0.0").
//		SetExternalDocs(&parser.ExternalDocs{
//			URL:         "https://docs.example.com",
//			Description: "API documentation",
//		})
//
// # Reflection-Based Schema Generation
//
// The core feature is automatic schema generation from Go types via reflection.
// When you pass a Go type to WithResponse, WithRequestBody, or parameter options,
// the builder inspects the type structure and generates an OpenAPI-compatible schema.
//
// Type mappings:
//   - string → string
//   - int, int32 → integer (format: int32)
//   - int64 → integer (format: int64)
//   - float32 → number (format: float)
//   - float64 → number (format: double)
//   - bool → boolean
//   - []T → array (items from T)
//   - map[string]T → object (additionalProperties from T)
//   - struct → object (properties from fields)
//   - *T → schema of T, also admitting null (see Spelling by Version)
//   - time.Time → string (format: date-time)
//
// # Schema Naming
//
// Schemas are named using the Go convention of "package.TypeName" (e.g., "models.User").
// This ensures uniqueness and matches Go developers' expectations for type identification.
// If multiple packages have the same base name (e.g., github.com/foo/models and
// github.com/bar/models), the full package path is used to disambiguate
// (e.g., "github.com_foo_models_User"). Two types that still share a name fail
// the build.
// An anonymous struct is written inline where it is used, unless
// WithSchemaTypeNameFunc names it.
//
// # Extensible Schema Naming
//
// The default schema naming uses "package.TypeName" format. For custom naming,
// use options when creating a Builder:
//
// Built-in strategies:
//
//	// PascalCase: ModelsUser
//	spec := builder.New(parser.OASVersion320,
//	    builder.WithSchemaNaming(builder.SchemaNamingPascalCase),
//	)
//
//	// Type only (no package prefix): User
//	spec := builder.New(parser.OASVersion320,
//	    builder.WithSchemaNaming(builder.SchemaNamingTypeOnly),
//	)
//
// Available strategies:
//   - SchemaNamingDefault: "package.TypeName" (e.g., models.User)
//   - SchemaNamingPascalCase: "PackageTypeName" (e.g., ModelsUser)
//   - SchemaNamingCamelCase: "packageTypeName" (e.g., modelsUser)
//   - SchemaNamingSnakeCase: "package_type_name" (e.g., models_user)
//   - SchemaNamingKebabCase: "package-type-name" (e.g., models-user)
//   - SchemaNamingTypeOnly: "TypeName" (e.g., User) - may cause conflicts
//   - SchemaNamingFullPath: "full_path_TypeName" (e.g., github.com_org_models_User)
//
// Custom templates using Go text/template:
//
//	// Custom format: models+User
//	spec := builder.New(parser.OASVersion320,
//	    builder.WithSchemaNameTemplate(`{{.Package}}+{{.Type}}`),
//	)
//
// Available template functions: pascal, camel, snake, kebab, upper, lower,
// title, sanitize, trimPrefix, trimSuffix, replace, join.
//
// Custom naming function for maximum flexibility:
//
//	spec := builder.New(parser.OASVersion320,
//	    builder.WithSchemaNameFunc(func(ctx builder.SchemaNameContext) string {
//	        return strings.ToUpper(ctx.Type)
//	    }),
//	)
//
// Naming a type from the reflect.Type itself, which can also name anonymous
// structs:
//
//	spec := builder.New(parser.OASVersion320,
//	    builder.WithSchemaTypeNameFunc(func(t reflect.Type) (string, bool) {
//	        if t.Name() != "" {
//	            return "", false // use the strategy, template or function
//	        }
//	        return fmt.Sprintf("Anonymous_%08x", crc32.ChecksumIEEE([]byte(t.String()))), true
//	    }),
//	)
//
// Precedence, highest first: the name given to RegisterTypeAs, the type name
// function, the name function, the template, the strategy.
//
// # Generic Types
//
// Go 1.18+ generic types are fully supported. The type parameters are included in the
// schema name without their import paths, and the characters a schema name
// cannot hold, such as brackets, are written as underscores:
//
//	Response[User] → "builder.Response_User_"
//	Map[string,int] → "builder.Map_string_int_"
//	Response[List[User]] → "builder.Response_List_User_"
//	Response[*User] → "builder.Response__User_"
//	Response[[]User] → "builder.Response___User_"
//
// This ensures $ref URIs are valid and compatible with all OpenAPI tools, which may
// not handle square brackets properly in schema references.
//
// Each such character is one underscore, and the underscores at the end of a
// type parameter are dropped. Type parameters that differ only in which of
// these characters they hold, such as []User and **User, derive the same name.
// The PascalCase and camelCase strategies and a name template remove the
// underscores or collapse a run of them, so under those []User and *User
// derive the same name too.
// The build fails for a type it cannot name apart from another (see the name
// conflict rules); WithSchemaTypeNameFunc or RegisterTypeAs gives such types
// names of their own.
//
// Generic type naming strategies control how generic types are formatted:
//
//	// "Of" separator: Response[User] → ResponseOfUser
//	spec := builder.New(parser.OASVersion320,
//	    builder.WithGenericNaming(builder.GenericNamingOf),
//	)
//
// Available generic strategies:
//   - GenericNamingUnderscore: "Response_User_" (default)
//   - GenericNamingOf: "ResponseOfUser"
//   - GenericNamingFor: "ResponseForUser"
//   - GenericNamingAngleBrackets: "Response<User>" (URI-encoded in $ref)
//   - GenericNamingFlattened: "ResponseUser"
//
// For fine-grained control over generic naming:
//
//	spec := builder.New(parser.OASVersion320,
//	    builder.WithGenericNamingConfig(builder.GenericNamingConfig{
//	        Strategy:        builder.GenericNamingOf,
//	        ParamSeparator:  "And",
//	        ApplyBaseCasing: true,
//	    }),
//	)
//
// # Struct Tags
//
// Customize schema generation with struct tags:
//
//	type User struct {
//		ID    int64  `json:"id" oas:"description=Unique identifier"`
//		Name  string `json:"name" oas:"minLength=1,maxLength=100"`
//		Email string `json:"email" oas:"format=email"`
//		Role  string `json:"role" oas:"enum=admin|user|guest"`
//	}
//
// Supported oas tag options:
//   - description=<text> - Field description
//   - format=<format> - Override format (email, uri, uuid, date, date-time, etc.)
//   - enum=<val1>|<val2>|... - Enumeration values
//   - minimum=<n>, maximum=<n> - Numeric constraints
//   - minLength=<n>, maxLength=<n> - String length constraints
//   - pattern=<regex> - String pattern
//   - minItems=<n>, maxItems=<n> - Array constraints
//   - readOnly=true, writeOnly=true - Access modifiers
//   - nullable=true - Also admit null (nullable=false removes the null a pointer adds)
//   - deprecated=true - Mark as deprecated
//   - title=<text>, example=<value>, default=<value> - Title, example and default
//   - required=true, required=false - List the field in required, or leave it out
//
// enum members, example and default take the field's type, so on an integer,
// number or boolean field they are written as one:
//
//	Count int `json:"count" oas:"enum=1|2|3,example=2"` // enum: [1, 2, 3], example: 2
//
// A time.Duration field is an integer of nanoseconds, and also takes a value in
// time.ParseDuration's form:
//
//	Wait time.Duration `json:"wait" oas:"example=1s"` // example: 1000000000
//
// A value that is not what its key takes fails the build. That covers enum,
// example and default on an integer, number or boolean field, the bounds and
// counts, and the keys that take true or false:
//
//	On   bool    `json:"on" oas:"default=yes"`     // "yes" is not true or false
//	Rate float64 `json:"rate" oas:"minimum=low"`   // "low" is not a number
//	Max  float64 `json:"max" oas:"example=NaN"`    // NaN has no JSON form
//	Name string  `json:"name" oas:"minLength=-1"`  // "-1" is not an integer of 0 or more
//	Note *string `json:"note" oas:"nullable=yes"`  // "yes" is not true or false
//
// # Spelling by Version
//
// Null, exclusive bounds and some tag keywords are written as the builder's OAS
// version spells them. A pointer (such as a field, element, map value, body or
// parameter type) and oas:"nullable=true" admit null:
//
//	Tag *string `json:"tag"`
//	// OAS 3.1 and 3.2: type: [string, "null"]
//	// OAS 3.0:         type: string, nullable: true
//	// OAS 2.0:         type: string, x-nullable: true
//
// A type that admits anything, such as *any, is written as {} at every version.
// It has no type to widen, so a type given to it afterwards (WithParamType) is
// that type alone: use a pointer to the type to keep null.
//
// A pointer to a named struct is a bare $ref and is not marked as admitting
// null. Tag it to admit null:
//
//	Owner *Owner `json:"owner"`                       // $ref: '#/components/schemas/models.Owner'
//	Pet   Pet    `json:"pet" oas:"nullable=true"`
//	// OAS 3.1 and 3.2: anyOf: [{$ref: ...}, {type: "null"}]
//	// OAS 3.0:         anyOf: [{$ref: ...}, {enum: [null]}]
//	// OAS 2.0:         allOf: [{$ref: ...}], x-nullable: true
//
// OAS 2.0 and 3.0 ignore a keyword beside a $ref, so there a keyword that a tag,
// a parameter option or a field processor adds to a struct's schema goes beside
// an allOf holding the $ref:
//
//	Owner Owner `json:"owner" oas:"description=Who owns it"`
//	// OAS 3.1 and 3.2: $ref: ..., description: Who owns it
//	// OAS 2.0 and 3.0: allOf: [{$ref: ...}], description: Who owns it
//
// OAS 2.0 has no writeOnly or deprecated in a schema, so the tag writes an
// extension:
//
//	Secret string `json:"secret" oas:"writeOnly=true,deprecated=true"`
//	// OAS 2.0: x-write-only: true, x-deprecated: true
//
// An OAS 2.0 parameter has no deprecated or example either:
//
//	builder.WithQueryParam("q", "",
//	    builder.WithParamDeprecated(true), builder.WithParamExample("cats"))
//	// OAS 2.0: x-deprecated: true, x-example: cats
//
// An enum is left as written, so a pointer with an enum tag still rejects null:
//
//	Size *string `json:"size" oas:"enum=S|M|L"` // null is none of S, M, L
//
// From OAS 3.1 an exclusive bound is the number itself:
//
//	builder.WithQueryParam("limit", 0,
//	    builder.WithParamMinimum(0), builder.WithParamExclusiveMinimum(true))
//	// OAS 3.1 and 3.2: exclusiveMinimum: 0
//	// OAS 2.0 and 3.0: minimum: 0, exclusiveMinimum: true
//
// With no bound to make exclusive, the flag writes nothing at any version.
//
// An OAS 2.0 parameter outside the body has no schema, so a pointer type there
// is written as its type alone.
//
// # Custom Field Processors
//
// For libraries that need to support custom struct tag conventions alongside
// the standard oas:"..." tags, use WithSchemaFieldProcessor:
//
//	spec := builder.New(parser.OASVersion320,
//	    builder.WithSchemaFieldProcessor(func(schema *parser.Schema, field reflect.StructField) *parser.Schema {
//	        if desc := field.Tag.Get("description"); desc != "" {
//	            schema.Description = desc
//	        }
//	        return schema
//	    }),
//	)
//
// The processor is called for each struct field after the base schema is generated
// and after any oas:"..." tags are applied. This enables:
//
//   - Migration support from other OpenAPI libraries with different tag formats
//   - Custom validation tag integration (e.g., reading from validator tags)
//   - Documentation generators pulling from godoc-style comments
//   - Framework integration with existing struct tag conventions
//
// Multiple processors can be composed using ComposeSchemaFieldProcessors:
//
//	composed := builder.ComposeSchemaFieldProcessors(descProcessor, enumProcessor)
//	spec := builder.New(parser.OASVersion320, builder.WithSchemaFieldProcessor(composed))
//
// # Required Fields
//
// Required fields are determined by:
//   - Non-pointer fields without omitempty are required
//   - Fields with oas:"required=true" are explicitly required
//   - Fields with oas:"required=false" are explicitly optional
//
// # Operation Responses
//
// Note: OpenAPI requires at least one response per operation. If no responses
// are defined, the resulting spec will fail OAS validation. Always use
// WithResponse() or WithDefaultResponse() to add responses to operations.
//
// # Parameter Constraints
//
// Add validation constraints to parameters using WithParam* options:
//
//	spec.AddOperation(http.MethodGet, "/pets",
//		builder.WithQueryParam("limit", int32(0),
//			builder.WithParamDescription("Maximum number of pets to return"),
//			builder.WithParamMinimum(1),
//			builder.WithParamMaximum(100),
//			builder.WithParamDefault(20),
//		),
//		builder.WithQueryParam("status", string(""),
//			builder.WithParamEnum("available", "pending", "sold"),
//		),
//		builder.WithQueryParam("name", string(""),
//			builder.WithParamMinLength(1),
//			builder.WithParamMaxLength(50),
//			builder.WithParamPattern("^[a-zA-Z]+$"),
//		),
//	)
//
// Supported parameter constraint options:
//   - WithParamMinimum(min float64) - Minimum value for numeric parameters
//   - WithParamMaximum(max float64) - Maximum value for numeric parameters
//   - WithParamExclusiveMinimum(exclusive bool) - Whether minimum is exclusive (see Spelling by Version)
//   - WithParamExclusiveMaximum(exclusive bool) - Whether maximum is exclusive (see Spelling by Version)
//   - WithParamMultipleOf(value float64) - Value must be a multiple of this (must be > 0)
//   - WithParamMinLength(min int) - Minimum length for string parameters (must be >= 0)
//   - WithParamMaxLength(max int) - Maximum length for string parameters (must be >= 0)
//   - WithParamPattern(pattern string) - Regex pattern for string parameters (validated at build time)
//   - WithParamMinItems(min int) - Minimum items for array parameters (must be >= 0)
//   - WithParamMaxItems(max int) - Maximum items for array parameters (must be >= 0)
//   - WithParamUniqueItems(unique bool) - Whether array items must be unique
//   - WithParamEnum(values ...any) - Allowed enumeration values
//   - WithParamDefault(value any) - Default value for the parameter
//
// # Explicit Type and Format Overrides
//
// Override the inferred OpenAPI type or format when the Go type doesn't map directly
// to your desired schema:
//
//	spec.AddOperation(http.MethodGet, "/users/{user_id}",
//		builder.WithPathParam("user_id", "",
//			builder.WithParamFormat("uuid"),
//		),
//		builder.WithQueryParam("version", 0,
//			builder.WithParamType("integer"),
//			builder.WithParamFormat("int64"),
//		),
//	)
//
// Available type/format override options:
//   - WithParamType(typeName string) - Override inferred type (string, integer, number, boolean, array, object)
//   - WithParamFormat(format string) - Override inferred format (uuid, email, date-time, byte, binary, etc.)
//   - WithParamSchema(schema *parser.Schema) - Full schema override (highest precedence)
//
// Precedence rules:
//   - WithParamSchema takes highest precedence (complete replacement)
//   - WithParamType replaces the inferred type
//   - WithParamFormat replaces the inferred format
//
// Constraint validation is performed when building the document. The following rules are enforced:
//   - minimum must be <= maximum (if both are set)
//   - minLength must be <= maxLength (if both are set)
//   - minItems must be <= maxItems (if both are set)
//   - minLength, maxLength, minItems, maxItems must be non-negative
//   - multipleOf must be greater than 0
//   - pattern must be a valid regex
//   - an OAS 2.0 non-body parameter must have an inline form (see below)
//
// # Form Parameters
//
// Form parameters are handled differently across OAS versions. The builder provides a unified
// WithFormParam method that automatically adapts to the target OAS version:
//
//	spec.AddOperation(http.MethodPost, "/login",
//		builder.WithFormParam("username", string(""),
//			builder.WithParamRequired(true),
//			builder.WithParamMinLength(3),
//		),
//		builder.WithFormParam("password", string(""),
//			builder.WithParamRequired(true),
//			builder.WithParamMinLength(8),
//		),
//		builder.WithResponse(http.StatusOK, LoginResponse{}),
//	)
//
// OAS 2.0: Form parameters are created as parameters with in="formData":
//
//	parameters:
//	  - name: username
//	    in: formData
//	    type: string
//	    required: true
//	    minLength: 3
//
// OAS 3.x: Form parameters are added to the request body with application/x-www-form-urlencoded:
//
//	requestBody:
//	  content:
//	    application/x-www-form-urlencoded:
//	      schema:
//	        type: object
//	        properties:
//	          username:
//	            type: string
//	            minLength: 3
//	        required:
//	          - username
//
// All parameter constraints and options work with form parameters. If a request body already
// exists (e.g., for multipart/form-data), form parameters are merged into it with the
// application/x-www-form-urlencoded content type.
//
// # OAS Version Differences for Constraints
//
// The builder handles constraint placement automatically based on the OAS version:
//
// OAS 3.x (3.0.0+): Constraints are applied to the parameter's Schema field.
// The OAS 3.x specification separates the parameter metadata (name, location, required)
// from the value schema (type, format, constraints). This is the modern approach:
//
//	parameters:
//	  - name: limit
//	    in: query
//	    schema:
//	      type: integer
//	      minimum: 1        # Constraint on schema
//	      maximum: 100      # Constraint on schema
//
// OAS 2.0 (Swagger): Constraints are applied directly to the Parameter object.
// In OAS 2.0, non-body parameters have type and constraints as top-level fields:
//
//	parameters:
//	  - name: limit
//	    in: query
//	    type: integer
//	    minimum: 1          # Constraint on parameter
//	    maximum: 100        # Constraint on parameter
//
// A body parameter keeps its schema. A construct that OAS 2.0 cannot hold inline
// (allOf, anyOf, oneOf, not, if, const, self-referencing items, a NaN or inexact
// integer exclusive bound) is a build error.
//
// The builder abstracts this difference, allowing you to use the same WithParam*
// options regardless of target OAS version.
//
// # Custom Content Types
//
// Use WithResponseContentType to specify content types other than the default "application/json":
//
//	spec.AddOperation(http.MethodGet, "/users",
//		builder.WithResponse(http.StatusOK, []User{},
//			builder.WithResponseContentType("application/xml"),
//		),
//	)
//
// For multiple content types, use WithRequestBodyContentTypes or WithResponseContentTypes:
//
//	spec.AddOperation(http.MethodPost, "/users",
//		builder.WithRequestBodyContentTypes(
//			[]string{"application/json", "application/xml"},
//			User{},
//		),
//		builder.WithResponseContentTypes(http.StatusOK,
//			[]string{"application/json", "application/xml"},
//			User{},
//		),
//	)
//
// # Vendor Extensions
//
// Add vendor extensions (x-* fields) to operations, parameters, responses, and request bodies:
//
//	spec.AddOperation(http.MethodGet, "/users",
//		builder.WithOperationExtension("x-rate-limit", 100),
//		builder.WithQueryParam("limit", int32(0),
//			builder.WithParamExtension("x-ui-widget", "slider"),
//		),
//		builder.WithResponse(http.StatusOK, []User{},
//			builder.WithResponseExtension("x-cache-ttl", 3600),
//		),
//	)
//
//	spec.AddOperation(http.MethodPost, "/users",
//		builder.WithRequestBody("application/json", User{},
//			builder.WithRequestBodyExtension("x-codegen-request-body-name", "user"),
//		),
//	)
//
// # OAS 2.0 Specific Options
//
// For OAS 2.0 specifications, additional options are available:
//
//	spec.AddOperation(http.MethodPost, "/users",
//		builder.WithConsumes("application/json", "application/xml"),
//		builder.WithProduces("application/json"),
//		builder.WithQueryParam("tags", []string{},
//			builder.WithParamCollectionFormat("csv"),  // csv, ssv, tsv, pipes, multi
//			builder.WithParamAllowEmptyValue(true),
//		),
//	)
//
// See the examples in example_test.go for more patterns.
//
// # Semantic Schema Deduplication
//
// The builder can automatically identify and consolidate structurally identical schemas,
// reducing document size when multiple types converge to the same structure.
//
// Enable via option:
//
//	spec := builder.New(parser.OASVersion320,
//	    builder.WithSemanticDeduplication(true),
//	)
//
//	// Add schemas that happen to be structurally identical
//	spec.AddOperation(http.MethodGet, "/addresses",
//	    builder.WithResponse(http.StatusOK, []Address{}),
//	)
//	spec.AddOperation(http.MethodGet, "/locations",
//	    builder.WithResponse(http.StatusOK, []Location{}), // Same structure as Address
//	)
//
//	doc, _ := spec.BuildOAS3()
//	// Only one schema exists; all $refs point to the canonical (alphabetically first) name
//
// Or call manually before building:
//
//	spec.DeduplicateSchemas()
//	doc, _ := spec.BuildOAS3()
//
// Deduplication compares schemas structurally, and counts the documentation and advisory
// fields as part of that comparison, so two schemas differing only in title or description
// are kept apart. When duplicates are found, the alphabetically first name becomes canonical
// and all references are automatically rewritten. The builder never invents a name, so the
// rename-priority rule joiner applies to collisions does not arise here.
//
// Schema names that one schema tree references are held apart, because a schema referencing
// two of them tells them apart by name alone: a Shipment carrying both an OriginAddress and
// a DestinationAddress keeps both. See the "Semantic Deduplication" section of
// joiner/deep_dive.md for the full rule.
//
// # Server Builder
//
// The ServerBuilder extends Builder to produce runnable HTTP servers directly from the fluent API.
// This enables a "code-first" development workflow where developers define API operations and their
// implementations in a single fluent API.
//
// Create a server builder:
//
//	srv := builder.NewServerBuilder(parser.OASVersion320).
//		SetTitle("Pet Store API").
//		SetVersion("1.0.0")
//
//	srv.AddOperation(http.MethodGet, "/pets",
//		builder.WithHandler(listPetsHandler),  // Inline handler registration
//		builder.WithResponse(http.StatusOK, []Pet{}),
//	)
//
//	result, err := srv.BuildServer()
//	if err != nil {
//		log.Fatal(err)
//	}
//	http.ListenAndServe(":8080", result.Handler)
//
// The ServerBuilder provides:
//   - Automatic request validation using the httpvalidator package
//   - Type-safe response construction with response helpers (JSON, NoContent, Error, Redirect, Stream)
//   - Middleware support via the Use method
//   - Flexible routing using the stdlib net/http router
//   - Recovery middleware for panic handling
//   - Request logging middleware
//
// # Handler Registration
//
// Register handlers inline using WithHandler in AddOperation:
//
//	srv.AddOperation(http.MethodGet, "/pets",
//		builder.WithHandler(func(ctx context.Context, req *builder.Request) builder.Response {
//			// req.PathParams, req.QueryParams contain validated parameters
//			// req.Body contains the unmarshaled request body
//			return builder.JSON(http.StatusOK, pets)
//		}),
//		builder.WithResponse(http.StatusOK, []Pet{}),
//	)
//
// Or register handlers dynamically using Handle or HandleFunc:
//
//	// Using the typed handler signature with method and path
//	srv.Handle(http.MethodGet, "/pets", listPetsHandler)
//
//	// Using standard http.HandlerFunc for simpler operations
//	srv.HandleFunc(http.MethodGet, "/health", func(w http.ResponseWriter, r *http.Request) {
//		w.WriteHeader(http.StatusOK)
//		w.Write([]byte("OK"))
//	})
//
// Operations without registered handlers return 501 Not Implemented at runtime.
//
// A method is given in lowercase or uppercase ("get" or "GET"). From OAS 3.2,
// AddOperation also takes a custom method such as "PURGE", which the document
// holds under additionalOperations and the server matches with exactly that
// capitalization.
//
// A handler can read the request body from r.Body or r.FormValue, or from
// Request.RawBody for a typed handler. RawBody is nil for a multipart body (read
// it with r.FormFile), for a body over 10 MiB, and for a body that failed to
// read; r.Body still yields the whole body in those cases, or the read error
// after the bytes that arrived. Request validation runs first and refuses a
// body over its own 10 MiB limit when the operation declares a schema for the
// request's Content-Type (a multipart body excepted, which validation does not
// read), so a handler sees such a body only where validation is off, has no
// schema to apply, or the body is multipart.
//
// # Response Helpers
//
// The builder provides convenient response constructors:
//
//	// JSON response
//	return builder.JSON(http.StatusOK, data)
//
//	// No content response
//	return builder.NoContent()
//
//	// Error response
//	return builder.Error(http.StatusNotFound, "not found")
//
//	// Redirect response
//	return builder.Redirect(http.StatusMovedPermanently, "/new-location")
//
//	// Streaming response
//	return builder.Stream(http.StatusOK, "application/octet-stream", reader)
//
//	// Fluent response builder
//	return builder.NewResponse(http.StatusOK).
//		Header("X-Custom", "value").
//		JSON(data)
//
// # Server Configuration
//
// Configure the server builder with options:
//
//	srv := builder.NewServerBuilder(parser.OASVersion320,
//		builder.WithoutValidation(),                    // Disable request validation
//		builder.WithRecovery(),                         // Enable panic recovery
//		builder.WithRequestLogging(loggingFunc),        // Enable request logging
//		builder.WithErrorHandler(customErrorHandler),   // Custom error handler
//		builder.WithNotFoundHandler(custom404Handler),  // Custom 404 handler
//		builder.WithMethodNotAllowedHandler(custom405), // Custom 405 handler
//		builder.WithPathPrefix(""),                     // Requests arrive without the base path
//	)
//
// A path is served where the document says it is: after
// AddServer("https://api.example.com/v1") the path /pets is served at /v1/pets
// and not at /pets. WithPathPrefix sets another prefix, or none, for a server
// behind a proxy or an [net/http.StripPrefix] that changes the path.
//
// Routing runs before request validation, so a path the document does not have
// gets 404 and a known path with an unsupported method gets 405 (with the
// Allow header set), whether or not validation is enabled. A literal path comes
// before a templated one, even when it has no operation for the method. Of
// several templated paths that fit a request, the first with an operation for
// its method runs. Validation runs
// only for a request that matched an operation. The handler passed to
// WithMethodNotAllowedHandler is called with the Allow header already set.
// The server validates requests only; it does not validate responses.
//
// # Middleware
//
// Add middleware to the server. Middleware is applied in order: first added = outermost.
//
//	srv.Use(corsMiddleware, authMiddleware, loggingMiddleware)
//
// # Testing
//
// The package provides testing utilities:
//
//	result := srv.MustBuildServer()
//	test := builder.NewServerTest(result)
//
//	// Execute requests
//	rec := test.Execute(builder.NewTestRequest(http.MethodGet, "/pets"))
//
//	// JSON helpers
//	var pets []Pet
//	rec, err := test.GetJSON("/pets", &pets)
//	rec, err := test.PostJSON("/pets", newPet, &created)
//
//	// Stub handlers for testing
//	srv.Handle(http.MethodGet, "/pets", builder.StubHandler(builder.JSON(http.StatusOK, mockPets)))
//
// # Related Packages
//
// The builder integrates with other oastools packages:
//   - [github.com/erraggy/oastools/parser] - Builder generates parser-compatible documents
//   - [github.com/erraggy/oastools/validator] - Validate built specifications
//   - [github.com/erraggy/oastools/fixer] - Fix common validation errors in built specifications
//   - [github.com/erraggy/oastools/converter] - Convert built specs between OAS versions
//   - [github.com/erraggy/oastools/joiner] - Join built specs with existing documents
//   - [github.com/erraggy/oastools/differ] - Compare built specs with other specifications
//   - [github.com/erraggy/oastools/generator] - Generate code from built specifications
//   - [github.com/erraggy/oastools/httpvalidator] - Runtime request/response validation
package builder
