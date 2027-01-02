// Package joiner provides joining for multiple OpenAPI Specification documents.
//
// The joiner merges multiple OAS documents of the same major version into a single
// document. It supports OAS 2.0 documents with other 2.0 documents, and all OAS 3.x
// versions together (3.0.x, 3.1.x, 3.2.x). It uses the version and format (JSON or YAML)
// from the first document as the result version and format, ensuring format consistency
// when writing output with WriteResult.
//
// # Configuration
//
// Always use [DefaultConfig] to create a [JoinerConfig] instance. Direct struct
// instantiation (e.g., JoinerConfig{}) is not recommended as it leaves required
// fields at their zero values, which may cause unexpected behavior:
//
//   - NamespacePrefix will be nil (causes nil map panics if accessed)
//   - RenameTemplate will be empty (falls back to default, but unclear intent)
//   - All strategies default to empty string. An empty path, schema or
//     component strategy is DefaultStrategy, and StrategyFailOnCollision when
//     that is empty too. An empty ExtensionStrategy is DefaultStrategy when that
//     is StrategyAcceptLeft, StrategyAcceptRight or StrategyFailOnCollision, and
//     StrategyAcceptLeft otherwise, so with everything empty it is
//     StrategyAcceptLeft
//
// Correct usage:
//
//	config := joiner.DefaultConfig()           // Always start with defaults
//	config.PathStrategy = joiner.StrategyAcceptLeft  // Then customize as needed
//
// Incorrect usage:
//
//	config := joiner.JoinerConfig{}            // Zero values - avoid this!
//	config.PathStrategy = joiner.StrategyAcceptLeft
//
// # Quick Start
//
// Join files using functional options:
//
//	result, err := joiner.JoinWithOptions(
//		joiner.WithFilePaths("base.yaml", "ext.yaml"),
//		joiner.WithPathStrategy(joiner.StrategyAcceptLeft),
//	)
//	if err != nil {
//		log.Fatal(err)
//	}
//	_ = joiner.WriteResult(result, "merged.yaml")
//
// Or use a full config with options:
//
//	config := joiner.DefaultConfig()
//	config.PathStrategy = joiner.StrategyAcceptLeft
//	result, err := joiner.JoinWithOptions(
//		joiner.WithFilePaths("base.yaml", "ext.yaml"),
//		joiner.WithConfig(config),
//	)
//
// Or create a reusable Joiner instance:
//
//	j := joiner.New(joiner.DefaultConfig())
//	result1, _ := j.Join([]string{"api1-base.yaml", "api1-ext.yaml"})
//	result2, _ := j.Join([]string{"api2-base.yaml", "api2-ext.yaml"})
//	j.WriteResult(result1, "merged1.yaml")
//	j.WriteResult(result2, "merged2.yaml")
//
// # Collision Strategies
//
// Control how collisions between documents are handled:
//   - StrategyFailOnCollision: Fail on any collision (default)
//   - StrategyAcceptLeft: Keep value from first document
//   - StrategyAcceptRight: Keep value from last document
//   - StrategyFailOnPaths: Fail only on path collisions, allow schema merging
//   - StrategyRenameLeft: Rename left schema, keep right under original name
//   - StrategyRenameRight: Rename right schema, keep left under original name
//   - StrategyDeduplicateEquivalent: Merge structurally identical schemas
//   - StrategyDeduplicateOrRename: Merge interchangeable schemas, rename the rest
//
// Set strategies globally (DefaultStrategy) or per component type (PathStrategy,
// SchemaStrategy, ComponentStrategy, ExtensionStrategy). The rename and
// deduplicate strategies provide advanced collision handling with automatic
// reference rewriting.
//
// # Extensions on the Root and Components
//
// The join builds the document root and components itself, so it merges the
// specification extensions written on those two objects, key by key, in
// document order. ExtensionStrategy covers the document root and components
// only; no other node. An extension on any other object (info, a tag, a path
// item, a schema) travels with that object, and is lost with it when the join
// keeps another document's: a later document's info, or a tag that tag
// deduplication drops because an earlier document has one of that name. A key
// the specification does not define and that does not begin with "x-", written
// on the root or on components, is not carried, and a
// WarnUnrecognizedKeysDropped warning names it.
//
//	# first.yaml                  # second.yaml
//	x-audience: internal          x-audience: public
//	x-logo: {url: logo.png}       x-logo: {url: logo.png}
//	components:                   components:
//	  x-owner: platform             x-team: payments
//
// x-audience differs, so it is a collision: StrategyAcceptLeft keeps
// "internal" and adds a WarnExtensionCollision warning, StrategyAcceptRight
// keeps "public" and warns, and StrategyFailOnCollision fails the join.
// StrategyAcceptLeft is the default of DefaultConfig, JoinWithOptions and the
// CLI. x-logo has equal values, so it is kept once with no warning under every
// strategy. Two NaN values (.nan) never compare equal, so the same key holding
// NaN in two documents is a collision. components ends up with both x-owner and
// x-team, since a later document adds the keys the earlier ones lack. No other
// strategy is accepted, and the collision handler is not consulted for
// extensions.
//
// An OAS 2.0 document converted from OAS 3.x keeps its servers in a root
// x-servers list, which a conversion back to OAS 3.x reads. The joined root
// keeps it, or drops it, as one decision for the whole join, and
// ExtensionStrategy does not apply to it:
//
//	# first.yaml                  # second.yaml
//	basePath: /v1                 basePath: /v1
//	x-servers:                    x-servers:
//	  - url: https://a.com/v1       - url: https://a.com/v1
//	paths: {/pets: ...}           paths: {/stores: ...}
//
// Every document with paths states the same list and the join leaves where they
// are served as written, so the joined document keeps the list. Had the lists
// differed, had one document written none, or had second.yaml's basePath been
// /v2 (which makes each basePath part of the path keys), no document's list
// would be kept, and one WarnServersExtensionDropped warning would name every
// document that wrote one. A document without paths serves nothing, so its list
// is neither kept nor compared, and the warning names it unless its list is the
// one kept.
//
// An OAS 3.2 $self is taken from the first document when the joined document
// is OAS 3.2 or later, and otherwise the joined document has none. A later
// document whose $self differs from the joined one adds a WarnSelfDropped
// warning, since relative references in that document were written against the
// $self the join drops. In a join declaring OAS 3.2 or later a document before
// OAS 3.2 gets that warning for its $self too, worded to say that no reference
// in it was written against a $self its version does not define (below OAS 3.2
// each one written is reported, as "Documents of Different Versions"
// describes). A later document with no $self of its own resolved its relative
// references against its own location. When the joined document keeps a $self
// they resolve against that one, so a document holding a $ref or operationRef
// that is neither "#..." nor absolute gets a WarnRelativeRefsRebased warning,
// which names one and counts them. A join that keeps no $self gives no such
// warning. A later document of OAS 3.2 or later stating the same relative
// $self as the first gets that warning too when it holds such a reference,
// saying its references may resolve elsewhere, since a relative $self names a
// base only with where each document was fetched from. A document of OAS 3.2
// or later is given one of the two warnings at most. One before OAS 3.2 whose
// $self is dropped is given both when it holds such a reference and the joined
// document keeps a $self, since its references were written against its own
// location as well. One before OAS 3.2 that wrote the kept $self and holds
// such a reference is given the WarnRelativeRefsRebased warning alone, for the
// same reason.
//
// A jsonSchemaDialect is taken from the first document the same way, from OAS
// 3.1 on, and written only when the first document wrote one. Dialects are
// compared as they take effect. A document stating none is read against the
// default its own version's text names: for 3.1.0 through 3.2.0,
// https://spec.openapis.org/oas/3.1/dialect/base, and for 3.2.1, a URI of the
// form https://spec.openapis.org/oas/3.2/dialect/YYYY-MM-DD, every id of which
// counts as that default (only the form of the date is checked). Ids are
// compared alone: a 3.1.x and a 3.2.0 document that each state none agree, a
// 3.2.0 and a 3.2.1 document that each state none do not, and a document
// stating none agrees with one stating its version's default id. Any other two
// ids are compared exactly. A later document whose dialect differs adds a
// WarnDialectChanged warning when the joined document holds a schema of that
// document that declares no $schema, which the joined document's dialect now
// governs: its jsonSchemaDialect is dropped, or when it states none, its
// schemas are read against another dialect than its version's default, and
// the warning is placed at its openapi field, which decides that default. A
// schema a collision strategy discarded is not counted, and a schema a
// collision handler supplied with ResolutionCustom counts as the document
// being merged when the collision arose, the right-hand one. A document
// before OAS 3.1 has no jsonSchemaDialect, and counts as stating none in a
// document of the joined document's version, so its schemas are read against
// that version's default dialect.
//
// Below OAS 3.1 the joined document keeps no jsonSchemaDialect and gives no
// WarnDialectChanged warning. A document that wrote a jsonSchemaDialect gets
// the WarnFieldNotInVersion warning, and a later document that states none
// gets no warning about its dialect:
//
//	# first.yaml: openapi: 3.0.3          # later.yaml: openapi: 3.1.0
//	paths: {}                             components: {schemas: {Pet: {type: [string, "null"]}}}
//
// Pet, written against the default dialect of OAS 3.1, is carried into the
// OAS 3.0.3 document as written, and only the WarnVersionMismatch warning
// says the two documents' versions differ.
//
// # Advanced Collision Handling
//
// The rename strategies preserve both colliding schemas by renaming one and
// automatically updating all references throughout the merged document:
//
//	config := joiner.DefaultConfig()
//	config.SchemaStrategy = joiner.StrategyRenameRight
//	config.RenameTemplate = "{{.Name}}_{{.Source}}"
//	result, err := joiner.JoinWithOptions(
//		joiner.WithFilePaths("users-api.yaml", "billing-api.yaml"),
//		joiner.WithConfig(config),
//	)
//
// The deduplicate strategy uses semantic equivalence detection to merge
// structurally identical schemas while failing on true structural conflicts:
//
//	config := joiner.DefaultConfig()
//	config.SchemaStrategy = joiner.StrategyDeduplicateEquivalent
//	config.EquivalenceMode = "deep"
//	result, err := joiner.JoinWithOptions(
//		joiner.WithFilePaths("base.yaml", "ext.yaml"),
//		joiner.WithConfig(config),
//	)
//
// The deduplicate-or-rename strategy is for joining many documents that mostly
// agree. A collision never fails, and a schema is only renamed when it
// genuinely differs, so documents that agree keep the one name they all wrote:
//
//	config := joiner.DefaultConfig()
//	config.SchemaStrategy = joiner.StrategyDeduplicateOrRename
//	result, err := joiner.JoinWithOptions(
//		joiner.WithFilePaths(servicePaths...),
//		joiner.WithConfig(config),
//	)
//
// It decides once, after every document's renames are known and before any of
// them is applied, comparing each side through its own document's pending
// renames. That reaches what StrategyRenameRight followed by
// SemanticDeduplication reaches, without renaming and rewriting twice. Schemas
// that only become interchangeable once the schemas they reference have been
// merged need SemanticDeduplication enabled as well, unless they are only a $ref;
// see the package deep dive.
//
// See the examples in example_test.go for more configuration patterns.
//
// # What "Equivalent" Compares
//
// A schema's type is compared as the names it holds, in any order, so
// `type: string` equals `type: [string]`.
//
// Values (enum, default, const, example, extensions and the like) are compared as
// JSON values, so a number equals the same number whether it was read from YAML or
// from JSON, and `1` equals `1.0`. No number equals a string: `1` is not `"1"`.
// An integer above 2^53 compares as the parse holds it, which from JSON is
// rounded (https://github.com/erraggy/oastools/issues/612):
//
//	default: 9007199254740993      # YAML, kept as written
//	"default": 9007199254740993    // JSON, read as 9007199254740992: not equal
//
// An unquoted YAML date is not equal to the same date as a string
// (https://github.com/erraggy/oastools/issues/613):
//
//	example: 2020-01-01            # YAML, read as a date
//	"example": "2020-01-01"        // JSON, a string: not equal
//
// Deep comparison reads every field of parser.Schema. It once read 38 of 65,
// which made schemas differing only in an unread field look equivalent, so
// StrategyDeduplicateEquivalent merged them and SemanticDeduplication collapsed
// them. The fields that were invisible include:
//
//   - nullable, and the 3.1 type arrays that express the same thing
//   - discriminator, so two unions differing in which property selects the
//     variant compared equal
//   - the OAS 2.0 array serialization fields, collectionFormat among them
//   - x- extensions, which in OAS 2.0 can say what a keyword says later
//     (x-nullable)
//
// Two schemas differing only in those are kept apart now. If a join that used
// to collapse two schemas into one stops doing so, this is why, and the schemas
// were never interchangeable.
//
// # Operation-Aware Renaming
//
// When renaming schemas to resolve collisions, you can enable operation context
// to trace schemas back to their originating operations. This provides rich context
// (Path, Method, OperationID, Tags, UsageType) for generating meaningful names.
//
// Enable via option:
//
//	result, err := joiner.JoinWithOptions(
//	    joiner.WithFilePaths("users-api.yaml", "billing-api.yaml"),
//	    joiner.WithSchemaStrategy(joiner.StrategyRenameRight),
//	    joiner.WithRenameTemplate("{{.Name}}_{{.OperationID}}"),
//	    joiner.WithOperationContext(true),
//	)
//
// Or via config:
//
//	config := joiner.DefaultConfig()
//	config.SchemaStrategy = joiner.StrategyRenameRight
//	config.OperationContext = true
//	config.RenameTemplate = "{{.Name}}_{{pathResource .Path | pascalCase}}"
//
// # RenameContext Fields
//
// The [RenameContext] struct provides comprehensive context for rename templates.
//
// Core fields (always available):
//
//	Name    string  // Original schema name
//	Source  string  // Source file name (sanitized, no extension)
//	Index   int     // Document index (0-based)
//
// Operation context (requires WithOperationContext(true)):
//
//	Path        string    // API path: "/users/{id}"
//	Method      string    // HTTP method: "get", "post"
//	OperationID string    // Operation ID if defined
//	Tags        []string  // Tags from primary operation
//	UsageType   string    // "request", "response", "parameter", "header", "callback"
//	StatusCode  string    // Response status code (for response usage)
//	ParamName   string    // Parameter name (for parameter usage)
//	MediaType   string    // Media type: "application/json"
//
// Aggregate context (for schemas referenced by multiple operations):
//
//	AllPaths        []string  // All referencing paths
//	AllMethods      []string  // All methods (deduplicated)
//	AllOperationIDs []string  // All operation IDs (non-empty only)
//	AllTags         []string  // All tags (deduplicated)
//	RefCount        int       // Total operation references
//	PrimaryResource string    // Extracted resource name from path
//	IsShared        bool      // True if referenced by multiple operations
//
// # Template Functions
//
// The following template functions are available in rename templates.
//
// Path functions:
//
//	pathSegment(path, index)  // Extract nth segment (negative = from end)
//	pathResource(path)        // First non-parameter segment
//	pathLast(path)            // Last non-parameter segment
//	pathClean(path)           // Sanitize for naming: "/users/{id}" -> "users_id"
//
// Tag functions:
//
//	firstTag(tags)            // First tag or empty string
//	joinTags(tags, sep)       // Join tags with separator
//	hasTag(tags, tag)         // Check if tag is present
//
// Case transformation functions:
//
//	pascalCase(s)             // "user_name" -> "UserName"
//	camelCase(s)              // "user_name" -> "userName"
//	snakeCase(s)              // "UserName" -> "user_name"
//	kebabCase(s)              // "UserName" -> "user-name"
//
// Conditional helpers:
//
//	default(value, fallback)  // Return fallback if value is empty
//	coalesce(values...)       // Return first non-empty value
//
// Example templates:
//
//	// Use operation ID or fall back to source file
//	"{{.Name}}_{{coalesce .OperationID .Source}}"
//
//	// Use primary resource in PascalCase
//	"{{.Name}}_{{pathResource .Path | pascalCase}}"
//
//	// Include first tag if available
//	"{{.Name}}_{{default (firstTag .Tags) .Source}}"
//
//	// Clean path for naming
//	"{{.Name}}_{{pathClean .Path}}"
//
// # Collision Handlers
//
// For fine-grained control over collision resolution, register a collision handler
// callback. The handler is invoked for each collision with full context about both
// colliding values, allowing custom decisions or observation.
//
// Register a handler via option:
//
//	result, err := joiner.JoinWithOptions(
//	    joiner.WithFilePaths("users-api.yaml", "billing-api.yaml"),
//	    joiner.WithCollisionHandler(func(c joiner.CollisionContext) (joiner.CollisionResolution, error) {
//	        fmt.Printf("Collision: %s %q\n", c.Type, c.Name)
//	        return joiner.ContinueWithStrategy(), nil  // Defer to configured strategy
//	    }),
//	)
//
// Or handle only specific collision types:
//
//	result, err := joiner.JoinWithOptions(
//	    joiner.WithFilePaths("users-api.yaml", "billing-api.yaml"),
//	    joiner.WithCollisionHandlerFor(joiner.CollisionTypeSchema, func(c joiner.CollisionContext) (joiner.CollisionResolution, error) {
//	        if c.Name == "Error" {
//	            return joiner.AcceptLeft(), nil  // Always keep left Error schema
//	        }
//	        return joiner.ContinueWithStrategy(), nil
//	    }),
//	)
//
// Available resolution actions:
//   - [ContinueWithStrategy]: Defer to the configured collision strategy
//   - [AcceptLeft]: Keep the value from the left (earlier) document
//   - [AcceptRight]: Keep the value from the right (later) document
//   - [Rename]: Rename the right value using the configured template
//   - [Deduplicate]: Merge if structurally equivalent, fail otherwise
//   - [Fail]: Fail the join operation with an error
//   - [UseCustomValue]: Use a custom-provided value
//
// The [CollisionContext] provides full details:
//   - Type, Name, JSONPath: What collided and where
//   - LeftSource, RightSource: Source file names
//   - LeftValue, RightValue: The actual colliding values
//   - LeftHash, RightHash: Semantic hashes for quick equivalence checks
//   - AreEquivalent: True if values are structurally identical
//
// Example with custom merge logic:
//
//	handler := func(c joiner.CollisionContext) (joiner.CollisionResolution, error) {
//	    if c.AreEquivalent {
//	        return joiner.Deduplicate(), nil
//	    }
//	    // Custom merge: combine descriptions from both schemas
//	    merged := mergeSchemas(c.LeftValue, c.RightValue)
//	    return joiner.UseCustomValue(merged), nil
//	}
//
// # Primary Operation Policy
//
// When a schema is referenced by multiple operations, the policy determines
// which operation provides the primary context values (Path, Method, etc.).
//
//	config := joiner.DefaultConfig()
//	config.PrimaryOperationPolicy = joiner.PolicyMostSpecific
//
// Or via option:
//
//	joiner.WithPrimaryOperationPolicy(joiner.PolicyMostSpecific)
//
// Available policies:
//   - PolicyFirstEncountered: Use the first operation found during traversal (default)
//   - PolicyMostSpecific: Prefer operations with operationId, then those with tags
//   - PolicyAlphabetical: Sort by path+method and use alphabetically first
//
// # Overlay Integration
//
// Apply overlays during the join process for pre-processing inputs or post-processing results:
//
//	result, err := joiner.JoinWithOptions(
//	    joiner.WithFilePaths("base.yaml", "ext.yaml"),
//	    joiner.WithPreJoinOverlayFile("normalize.yaml"),   // Applied to each input
//	    joiner.WithPostJoinOverlayFile("enhance.yaml"),    // Applied to merged result
//	)
//
// Pre-join overlays are applied to each input document before merging.
// Post-join overlays are applied to the final merged result.
// An action that is skipped, because its target matched no node or it failed,
// is reported as a WarnOverlayAction warning naming the overlay, the document
// it was applied to and the action. So is a null in an update that left an
// object or a list of the document as it was. A pre-join overlay is named by its
// position in the order they are applied, "pre-join overlay[0]": the ones
// given as values first, then the ones given as files. Any other action that
// matches and leaves the document as it was is not reported. A post-join overlay sees
// the joined document as it is written, so $.components matches nothing when
// no source wrote one; target $ to add it.
//
// # Semantic Schema Deduplication
//
// After merging, the joiner can automatically identify and consolidate structurally
// identical schemas across all input documents. This reduces document size when multiple
// APIs happen to define equivalent types with different names.
//
// Enable via option:
//
//	result, err := joiner.JoinWithOptions(
//	    joiner.WithFilePaths("users-api.yaml", "orders-api.yaml"),
//	    joiner.WithSemanticDeduplication(true),
//	)
//
// Or via config:
//
//	config := joiner.DefaultConfig()
//	config.SemanticDeduplication = true
//	j := joiner.New(config)
//	result, _ := j.Join([]string{"api1.yaml", "api2.yaml"})
//
// When schemas from different documents are structurally equivalent (same type, properties,
// constraints), they are consolidated into a single canonical schema, keeping a name your
// documents declared over one a collision rename invented. By default the other names are
// removed and every $ref to them throughout the merged document is rewritten.
// WithDeduplicationMode changes that. See the "Which Name Survives" section of
// joiner/deep_dive.md for the full rule.
//
// WithDeduplicationScope narrows which names may be folded into that survivor:
//
//	joiner.WithDeduplicationScope(joiner.DeduplicationScopeGeneratedOnly)
//
// Under "generated-only" a name a document declared is never folded away, while
// the names a collision rename generated still fold into it. That suits a
// caller publishing the joined document to consumers that refer to its schema
// names, where removing a declared name is a breaking change and removing a
// generated alias is invisible (#543). WithDeduplicationReport records the names
// each consolidation folded, whether a rename generated each, and whether the
// document kept it, so the impact can be measured before a scope or a mode is
// chosen.
//
// WithDeduplicationMode chooses what becomes of those folded names:
//
//	joiner.WithDeduplicationMode(joiner.DeduplicationModePointer)
//
// The default, "remove", deletes them and repoints their references. Under
// "pointer" each one keeps an entry of its own, a bare $ref to the survivor, so
// every name still resolves (#553). See [WithDeduplicationMode], which compares
// the two, gives the survivor rule each uses, and names the one thing "pointer"
// costs.
//
// One important exception: schema names that one schema tree references are held apart.
// If a Shipment requires both an OriginAddress and a DestinationAddress, both names persist
// even when the two schemas are structurally identical, because consolidating them would
// leave the Shipment saying that its origin is its destination. The unit is the schema tree,
// a schema with no schema above it, so an equivalent name sharing a tree with neither still
// consolidates with one of them.
//
// Names a discriminator chooses between are held apart the same way: those its mapping gives,
// as a reference or a bare name, and those of the schemas that extend its holder with allOf,
// since each such name is a value of the payload.
//
// Empty schemas (those with no structural constraints like type, properties, format, or
// validation rules) are automatically excluded from deduplication. Empty schemas serve
// different semantic purposes depending on context -- as placeholders, "any type" markers,
// or context-specific wildcards -- and should remain distinct even when structurally
// identical. isEmptySchema tests structural constraints only and reads no
// documentation field at all, so a schema carrying nothing but documentation is
// still treated as empty and excluded before equivalence is ever consulted.
//
// Where equivalence does apply, it counts the documentation and advisory fields by
// default -- title, description, example, examples, $comment, externalDocs and
// deprecated -- so schemas differing only in those are kept apart. Use
// WithEquivalenceDocs("ignore") to opt in to legacy behavior that treats those
// differences as inconsequential.
//
// This differs from the StrategyDeduplicateEquivalent collision strategy which only
// handles same-named collisions. Semantic deduplication works across all schemas
// regardless of their original names.
//
// # Features and Limitations
//
// The joiner validates all input documents, prevents output file overwrites with
// restrictive 0600 permissions, deduplicates tags, and optionally merges arrays
// (security, and the consumes and produces of OAS 2.0). It uses the info object
// from the first document; subsequent info sections are ignored.
//
// The joined document writes paths, webhooks and components only when a
// document wrote one, even empty: a join of documents that have no components
// writes none, and a document's `components: {}` is kept.
//
// # Documents of Different Versions
//
// The joined document declares the first document's version, and what that
// version does not define is not written, whichever document wrote it, the
// first included: webhooks, jsonSchemaDialect, info.summary and a license's
// identifier below OAS 3.1, and a server's name and a tag's summary, parent
// and kind below OAS 3.2 (OAS 2.0 has none of them). A server's name is left
// out of the root servers and of the servers the join states on a document's
// path items. $self is never written below OAS 3.2 either, the first
// document's included: a document that wrote one is reported by a
// WarnFieldNotInVersion warning, except a later OAS 3.2 document, whose $self
// gets the WarnSelfDropped warning described under "Extensions on the Root and
// Components" instead, worded to say the declared version has no $self.
// What a document has left out is reported in one WarnFieldNotInVersion
// warning per field. A warning names each value once, the first ten in
// bytewise order and a count of the rest, and its Context holds every name:
//
//	# first.yaml: openapi: 3.0.3          # hooks.yaml: openapi: 3.1.0
//	paths:                                webhooks:
//	  /pets: {get: ...}                     ping: {post: ...}
//
// The joined document is OAS 3.0.3 with /pets and no webhooks, and the warning
// says "webhooks 'ping' of hooks.yaml is not kept: the joined document declares
// OpenAPI 3.0.3, which has no webhooks (introduced in OpenAPI 3.1.0)". A tag
// field of an OAS 3.2 document is reported the same way, "kind on tags 'a',
// 'b' of tags.yaml is not kept: ...", once for each field.
//
// Webhooks the join leaves out are not compared with one another. Two later
// documents that each write a webhook named ping are each reported, and no
// collision strategy is applied to the two, the default that stops the join
// included: a join that has to stop on such a pair takes documents of OAS 3.1
// or later first.
//
// A reference into webhooks the join leaves out is not rewritten, so it names
// nothing in the joined document. Joined after a 3.0.3 document,
//
//	# links.yaml: openapi: 3.1.0
//	paths:
//	  /l:
//	    get:
//	      responses:
//	        "200":
//	          description: ok
//	          links:
//	            toHook: {operationRef: '#/webhooks/hook/post'}
//	webhooks:
//	  hook: {post: {responses: {"200": {description: ok}}}}
//
// gives a document whose operationRef names no operation, which validate does
// not report. The join reports it, in a second WarnFieldNotInVersion warning
// that counts the references into the document's webhooks in the paths and
// components the joined document keeps of it, and names the first in bytewise
// order: "reference '#/webhooks/hook/post' in links.yaml names nothing in the
// joined document: ...". A reference in a path item or component a collision
// strategy discarded is not counted. A path item or schema a collision handler
// supplied with ResolutionCustom counts as the document being merged when the
// collision arose, the right-hand one.
//
// components.pathItems (OAS 3.1) and components.mediaTypes (OAS 3.2) are
// carried as written whatever version the joined document declares, since a
// path item or media type that is a $ref to an entry of either would resolve
// to nothing were the map left out. A WarnFieldBeyondVersion warning names the
// entries the joined document keeps in each map its version lacks, and
// validate reports the map where it checks for it.
//
// Inside a path item, an operation and a schema, values are carried as the
// later document wrote them, whatever version they need: an OAS 3.2 query
// operation or additionalOperations, a 3.1 schema's type list, the name of a
// server a path item or operation states itself. So are the fields inside a
// components entry: a security scheme, example, response, parameter, header,
// request body, link, callback, path item or media type keeps every field it
// was written with:
//
//	# later.yaml: openapi: 3.2.0          # joined with a 3.0.3 document: openapi: 3.0.3
//	components:                           components:
//	  securitySchemes:                      securitySchemes:
//	    k: {type: apiKey, name: k,            k: {type: apiKey, name: k,
//	        in: header, deprecated: true}         in: header, deprecated: true}
//	  examples:                             examples:
//	    e: {dataValue: {id: 1}}               e: {dataValue: {id: 1}}
//
// deprecated on a security scheme and dataValue on an example came with OAS
// 3.2, so the joined document uses them at a version that does not define
// them. Join documents of one version, or convert them to it first, when the
// joined document has to validate at its declared version.
//
// # Where Paths Are Served
//
// A path key is the end of a URL. The start is the host, basePath and schemes of
// an OAS 2.0 document, and the servers of an OAS 3.x one. A join keeps every
// operation at the URL its own document serves it at, and decides a path
// collision on that URL and not on the key alone. Only documents that have paths
// are compared: a document without any serves nothing.
//
// While the documents agree, the joined document states what they state and no
// key changes. Where they differ:
//
//   - OAS 2.0 basePath: each document's basePath becomes part of its path keys
//     ("/pets" under "/v1" is joined as "/v1/pets") and the joined document has
//     none. A document with no basePath is served at the root, as OAS 2.0 says.
//   - OAS 2.0 host: the join is refused, since OAS 2.0 has one host for every
//     path. A document naming no host is served wherever it was read from, which
//     is no host another document names.
//   - OAS 2.0 schemes: each operation that names none takes its document's, and
//     the joined document has none.
//   - OAS 3.x servers: each path item states its own document's servers, and the
//     joined document has none. A document whose servers share one fixed path
//     has that path folded into its keys when the documents differ in it, and
//     its path items keep the rest of each server url. A document whose servers
//     have several paths, a variable in the path, or a url that cannot be read
//     as a location keeps its keys and its servers whole. A document with no
//     servers is served at "/", as OAS 3.x says.
//
// Three kinds of path item keep the key they were written under:
//
//   - one that names its own servers, or holds an operation that does, since it
//     is not served under its document's servers alone
//   - one whose folded key the document already keeps for another path
//   - one written as a $ref to an item that keeps its key: a path item is
//     placed as the end of its chain of references is
//
// A $ref into "#/paths" and a Link's operationRef follow a key that was folded.
//
// A server url with no host ("/v1", "./v1") is read against wherever a document
// is retrieved from, which a join is not told. It is compared and kept as
// written, so in the joined document it is read against wherever that document
// is retrieved from.
//
// Each change is reported: WarnPathPrefixFolded for a document whose keys
// changed, WarnServersPerPath and WarnSchemesPerOperation once per join.
//
// What a document states once is then stated on each of its paths. A join is
// refused, with an error that matches oaserrors.ErrResourceLimit, when that
// would add more than 64 MiB for all of its documents together, or 32 times the
// size of their sources when that is more. When a document has no SourceSize, as
// one built in Go or an overlay's result has none, the 64 MiB are 512 MiB, still
// for the whole join.
//
// # Path Collisions
//
// Two paths under one key after this collide, and the path strategy decides.
// With a strategy that fails, every path the strategy refuses, in every
// document, is reported in one [CollisionsError], document by document and in
// path order within each; a single one is a [CollisionError]. A collision
// handler that refuses a path (a Fail resolution, or one a path cannot take)
// ends the join with its own error, which is not gathered into the
// CollisionsError. A handler that returns an error adds a WarnHandlerError
// warning, and the strategy decides.
//
// Two paths can share a key and still be different URLs, when one of them kept
// its key. They collide, since one key cannot hold both, and the error (in
// [CollisionError.Note]) or the warning says that the URLs differ. That is said
// when every method both paths define is served at different servers, or for
// OAS 2.0 under different schemes, and never of a path item written as a $ref.
//
// # What a Join Does Not Handle
//
// Each of these needs unusual input.
//
// One URL under two keys is not found when a path keeps its key:
//
//	# a.yaml                                  # b.yaml
//	paths:                                    servers: [{url: https://api.example.com}]
//	  /pets:                                  paths:
//	    servers:                                /v1/pets: {get: ...}
//	      - url: https://api.example.com/v1
//	    get: ...
//
// Both are GET https://api.example.com/v1/pets. "/pets" has its own servers, so
// its key is left alone, and the joined document keeps "/pets" and "/v1/pets"
// with no collision reported.
//
// A $ref to a sibling path whose own key cannot move:
//
//	servers: [{url: https://a.example.com/v1}]
//	paths:
//	  /pets: {get: ...}
//	  /copy: {$ref: '#/paths/~1pets'}
//	  /v1/copy: {servers: [...], get: ...}   # holds the key /copy would move to
//
// Joined with a document under another prefix, "/pets" moves to "/v1/pets" and
// "/copy" has to stay:
//
//	/copy:
//	  $ref: '#/paths/~1v1~1pets'
//	  servers: [{url: https://a.example.com/v1}]   # right for /copy
//	/v1/pets:
//	  servers: [{url: https://a.example.com}]      # right for /v1/pets
//
// The two sides of the $ref state different servers, and the specification
// does not say which a reader takes.
//
// A $ref to a path that does not exist can start to resolve:
//
//	servers: [{url: https://a.example.com/v1}]
//	paths:
//	  /pets: {get: ...}
//	  /alias: {$ref: '#/paths/~1v1~1pets'}   # no /v1/pets here
//
// The $ref is left as written. Once "/pets" moves to "/v1/pets", it names that.
//
// The "x-servers" list an OAS 2.0 path item or operation holds (where a
// conversion from OAS 3.x keeps its servers) follows a basePath folded into
// its key. With basePath /v1 folded:
//
//	/p:                                        # joined as /v1/p
//	  x-servers:
//	    - url: https://f.example.com/v1        # becomes https://f.example.com
//	  get:
//	    x-servers:
//	      - url: https://f.example.com/storage # left out, with a warning
//
// A list of Server Objects follows when the prefix can be taken off the end of
// the path of every url (a trailing slash on a url is the same place), so each
// url followed by the folded key names the URL it did before. A list that
// cannot follow is left out, and one WarnPathServersDropped warning per
// document names each object that held one. Such a list is, for example, one
// with a url whose path does not end with the prefix, a url with userinfo, a
// query or a fragment, a variable in the path or one with no default, or a
// relative url with no leading slash, or a value that is not a list of Server
// Objects. An empty list names no server
// and is kept as it is.
//
// An operation the join gives its document's schemes (when the documents
// differ in them) that has no x-servers of its own is also given a copy of its
// path item's list, as the list reads after any fold, when that is a list the
// converter reads with at least one server, since a conversion back to OAS 3.x
// reads an operation's schemes as servers that would hide its path item's. A
// conversion back then reports that the operation's list and its schemes name
// different addresses. With the schemes differing and no fold:
//
//	/p:
//	  x-servers: [{url: https://eu.example.com/v1}]
//	  get: {}  # joined: schemes [http], x-servers [{url: https://eu.example.com/v1}]
//
// An operation that writes its own x-servers as an empty list keeps it and is
// not given the path item's:
//
//	/p:
//	  x-servers: [{url: https://eu.example.com/v1}]
//	  get: {x-servers: []}  # joined: schemes [http], x-servers []
//
// A conversion back reads that as no list, so the stated schemes serve the
// operation and the path item's list does not. The same holds for a value that
// is not a list of servers, while its path key stays as written. Under a folded
// key such a value cannot follow the fold, so it is left out with the warning
// above, and the operation, then holding none of its own, is given the path
// item's list.
//
// Every other specification extension inside a path item or an operation is
// left as written when a path key moves, since nothing says which of its values
// names a path. The root "x-servers" of an OAS 2.0 document is kept only when
// every document with paths states the same list, no path key moves and no
// schemes move onto the operations; see "Extensions on the Root and
// Components".
//
// # External References
//
// The joiner preserves external $ref values but does NOT resolve or merge them.
// This is intentional to avoid ambiguity and maintain document structure.
//
// If your documents contain external references, you have two options:
//
//  1. Resolve references before joining:
//     Use parser.ParseWithOptions(parser.WithResolveRefs(true)) before joining
//
//  2. Keep external references and resolve after joining:
//     Join the documents, then parse the result with WithResolveRefs(true)
//
// Example with external references:
//
//	// Document 1: base.yaml
//	// paths:
//	//   /users:
//	//     get:
//	//       responses:
//	//         200:
//	//           schema:
//	//             $ref: "./schemas/user.yaml#/User"
//	//
//	// Document 2: extension.yaml
//	// paths:
//	//   /posts:
//	//     get:
//	//       responses:
//	//         200:
//	//           schema:
//	//             $ref: "./schemas/post.yaml#/Post"
//	//
//	// After joining, both $ref values are preserved in the merged document.
//	// Use parser.WithResolveRefs(true) to resolve them if needed.
//
// # Structured Warnings
//
// The joiner provides structured warnings through the [JoinWarning] type, which includes
// detailed context about non-fatal issues encountered during document joining. Each warning
// has a category, source location, and optional context data for programmatic handling.
//
// Access structured warnings from the result:
//
//	result, _ := joiner.JoinWithOptions(
//	    joiner.WithFilePaths("base.yaml", "ext.yaml"),
//	)
//	for _, w := range result.StructuredWarnings {
//	    fmt.Printf("[%s] %s\n", w.Category, w.Message)
//	    if w.HasLocation() {
//	        fmt.Printf("  at %s\n", w.Location())
//	    }
//	}
//
// Filter warnings by category or severity:
//
//	pathCollisions := result.StructuredWarnings.ByCategory(joiner.WarnPathCollision)
//	criticalWarnings := result.StructuredWarnings.BySeverity(severity.SeverityWarning)
//
// Warning categories include:
//   - WarnVersionMismatch: Documents have different minor versions
//   - WarnPathCollision: Path collision was resolved by strategy
//   - WarnSchemaCollision: Schema/definition collision was resolved
//   - WarnComponentCollision: Collision in another map of components was resolved
//   - WarnWebhookCollision: Webhook collision was resolved
//   - WarnSchemaRenamed: Schema was renamed due to collision
//   - WarnSchemaDeduplicated: Schema was deduplicated (structurally equivalent)
//   - WarnNamespacePrefixed: Namespace prefix was applied
//   - WarnMetadataOverride: The first document has no paths, and what it says
//     about where paths are served was replaced
//   - WarnPathPrefixFolded: A basePath or server path became part of the path keys
//   - WarnServersPerPath: Each path item states its own document's servers
//   - WarnSchemesPerOperation: Each operation states its own document's schemes
//   - WarnExtensionCollision: Documents gave an extension on the document root
//     or on components different values
//   - WarnSelfDropped: A later document's $self differs from the joined one
//   - WarnRelativeRefsRebased: A later document with no $self of its own, or
//     with one its version does not define, holds relative references, which
//     now resolve against the joined $self
//   - WarnUnrecognizedKeysDropped: A document's root or components held keys
//     that are neither defined by the specification nor extensions, which the
//     joined document does not carry
//   - WarnPathServersDropped: An x-servers list on an OAS 2.0 path item or
//     operation was left out, since it could not follow a basePath folded into
//     the path key
//   - WarnServersExtensionDropped: The root x-servers of an OAS 2.0 document was
//     not kept, since the documents with paths did not all state it alike or
//     the join moved where they are served
//   - WarnFieldNotInVersion: A document wrote a field the joined document's
//     version does not define, which the joined document does not carry, or
//     holds references into webhooks the joined document does not carry
//   - WarnFieldBeyondVersion: The joined document carries entries of
//     components.pathItems or components.mediaTypes, which its version does
//     not define
//   - WarnDialectChanged: A later document's schemas are read against another
//     jsonSchemaDialect than their own
//   - WarnOverlayAction: An action of an overlay applied with the join was
//     skipped, since its target matched no node or it failed, or a null in
//     its update left an object or a list as it was
//   - WarnGenericSourceName: Document has a generic source name (e.g., "ParseBytes.yaml")
//
// For backward compatibility, warnings are also available as []string via result.Warnings.
//
// A result keeps the first 100,000 warnings, or about 64 MiB of them, and counts
// the rest in JoinResult.OmittedWarnings, so a count of the warnings is
// len(result.Warnings) + result.OmittedWarnings. WithMaxWarnings and
// WithMaxWarningBytes set other limits. A message quotes a name or path of over
// 512 bytes from a document in part, and JoinWarning.Path holds it whole.
//
// # Pre-Parsed Documents and Source Names
//
// When using [Joiner.JoinParsed] with pre-parsed documents (the recommended path
// for high performance), ensure each document has a meaningful SourcePath set.
// The joiner uses SourcePath in collision reports and warnings. Without meaningful
// names, collision reports show unhelpful text like "ParseBytes.yaml vs ParseBytes.yaml".
//
// Set meaningful source names before joining:
//
//	// Fetch and parse specs from your services
//	specs := make([]parser.ParseResult, 0, len(services))
//	for name, data := range serviceSpecs {
//	    result, _ := parser.ParseWithOptions(parser.WithBytes(data))
//	    result.SourcePath = name  // Set meaningful name for collision reports
//	    specs = append(specs, *result)
//	}
//
//	// Collision reports now show "users-api vs billing-api"
//	joined, _ := joiner.JoinParsed(specs)
//
// Alternatively, use parser.WithSourceName when parsing:
//
//	result, _ := parser.ParseWithOptions(
//	    parser.WithBytes(data),
//	    parser.WithSourceName("users-api"),
//	)
//
// The joiner emits an info-level [WarnGenericSourceName] warning when documents have
// generic source names (empty, "ParseBytes.*", "ParseReader.*") to help identify this issue.
// These warnings are:
//   - Emitted for each affected document at the start of joining
//   - Info-level (non-blocking) - joining proceeds normally
//   - Available via result.StructuredWarnings.ByCategory(WarnGenericSourceName)
//   - Also included in result.Warnings string slice for backward compatibility
//
// # Chaining with Other Packages
//
// Use [JoinResult.ToParseResult] to convert the join result for use with other packages:
//
//	// Join documents
//	joinResult, _ := joiner.JoinWithOptions(
//	    joiner.WithFilePaths("users-api.yaml", "orders-api.yaml"),
//	)
//
//	// Validate the joined result
//	v := validator.New()
//	validationResult, _ := v.ValidateParsed(*joinResult.ToParseResult())
//
//	// Or convert to a different version
//	c := converter.New()
//	convResult, _ := c.ConvertParsed(*joinResult.ToParseResult(), "3.1.0")
//
//	// Or diff against another document
//	diffResult, _ := differ.DiffWithOptions(
//	    differ.WithSourceParsed(*joinResult.ToParseResult()),
//	    differ.WithTargetFilePath("production.yaml"),
//	)
//
// The returned [parser.ParseResult] has Document populated (the typed OAS document)
// and all metadata fields (Version, OASVersion, SourceFormat, Stats, Warnings).
// The Data field is nil as downstream consumers use Document, not Data.
//
// # Related Packages
//
// The joiner integrates with other oastools packages:
//   - [github.com/erraggy/oastools/parser] - Parse specifications before joining
//   - [github.com/erraggy/oastools/validator] - Validate documents before joining (required)
//   - [github.com/erraggy/oastools/fixer] - Fix common validation errors before joining
//   - [github.com/erraggy/oastools/converter] - Convert between OAS versions before joining
//   - [github.com/erraggy/oastools/differ] - Compare joined results with original documents
//   - [github.com/erraggy/oastools/generator] - Generate code from joined specifications
//   - [github.com/erraggy/oastools/builder] - Programmatically build specifications to join
//   - [github.com/erraggy/oastools/overlay] - Apply overlay transformations during join
package joiner
