// Package fixer provides automatic fixes for common OpenAPI Specification validation errors.
//
// The fixer analyzes OAS documents and applies fixes for issues that would cause
// validation failures. It supports both OAS 2.0 and OAS 3.x documents. The fixer
// preserves the input file format (JSON or YAML) in the FixResult.SourceFormat
// field, allowing tools to maintain format consistency when writing output.
//
// # Quick Start
//
// Fix a file using functional options:
//
//	result, err := fixer.FixWithOptions(
//		fixer.WithFilePath("openapi.yaml"),
//	)
//	if err != nil {
//		log.Fatal(err)
//	}
//	fmt.Printf("Applied %d fixes\n", result.FixCount)
//
// Or use a reusable Fixer instance:
//
//	f := fixer.New()
//	f.InferTypes = true // Infer parameter types from naming conventions
//	result1, _ := f.Fix("api1.yaml")
//	result2, _ := f.Fix("api2.yaml")
//
// # Supported Fixes
//
// The fixer currently supports the following automatic fixes:
//
//   - Missing path parameters (FixTypeMissingPathParameter): Adds Parameter objects
//     for path template variables that are not declared in the operation's parameters
//     list. For example, if a path is "/users/{userId}" but the operation doesn't
//     declare a "userId" path parameter, the fixer adds one with type "string" (or
//     inferred type if enabled). Nothing is added for a variable written in the
//     syntax of another template language, such as "{+name}", beside a declared
//     "name" that the template has no other place for: the validator reports it,
//     and the author decides.
//
//   - Path parameters missing required (FixTypePathParameterNotRequired): Sets
//     required: true on parameters with "in": "path" that omit it. Every OAS version
//     requires the field and permits no value other than true, so the repair is
//     mechanical. Applies to reusable parameter definitions (root-level "parameters"
//     in OAS 2.0, "components.parameters" in 3.x) as well as those declared on path
//     items and operations, in "paths", "webhooks", "components.pathItems" and
//     callbacks alike. Parameters that are a $ref are left alone: the defect
//     belongs to the definition they name, which is fixed there instead.
//
//   - Nullable in OAS 3.1 and later (FixTypeNullableReplaced): Writes the
//     "nullable: true" of a schema as "null" in its type, so {type: string, nullable:
//     true} becomes {type: [string, "null"]}. OAS 3.1 removed the keyword, so there it
//     admits nothing. An enum or const that leaves null out still refuses it, and the
//     fix says so. Two are left as written, and the validator goes on warning about
//     them: a nullable with no type beside it, which had no effect in OAS 3.0 either,
//     and one that could make a oneOf, a not or an if that accepts null refuse it, as
//     beside {type: "null"} in a oneOf.
//
//   - Invalid schema names (FixTypeRenamedGenericSchema): Renames schemas whose names
//     are illegal for the document's OAS version, then rewrites every $ref and
//     discriminator mapping value that pointed to the old name. OAS 3.x constrains
//     Components keys to an allowlist ("^[a-zA-Z0-9._-]+$"), so names like
//     "Response[User]", "pkg/Pet", or "Pét" are all invalid; OAS 2.0 places no charset
//     constraint on definitions keys, so the fixer only renames names containing
//     characters that would require URL encoding in $ref values (e.g. "Response[User]").
//     Path-like qualifiers are folded rather than discarded ("pkg/Pet" becomes
//     "pkg.Pet"), and the fixer transforms names using configurable naming strategies.
//
//   - Unused schemas (FixTypePrunedUnusedSchema): Removes schema definitions that are
//     not referenced anywhere in the document. Useful for cleaning up orphaned schemas.
//     A schema that inherits through allOf from a used one with a discriminator is kept,
//     since a payload selects it by name.
//
//   - Empty paths (FixTypePrunedEmptyPath): Removes path items that have no HTTP
//     operations defined (e.g., paths with only parameters but no get/post/etc).
//
//   - CSV enum expansion (FixTypeEnumCSVExpanded): Expands CSV-formatted enum strings
//     to properly-typed arrays. This handles a common pattern from go-restful-openapi
//     where enum values for integer/number types are stored as comma-separated strings
//     (e.g., "1,2,3" instead of [1, 2, 3]). This fix is opt-in and must be explicitly
//     enabled.
//
//     The enum need not be in a schema. In OAS 2.0 a non-body parameter, a response
//     header, and either one's items chain declare type and enum on the object itself,
//     and those are expanded alongside the ones a schema holds. Expansion applies only
//     where the type is integer or number, including an OAS 3.1 type array such as
//     ["integer", "null"]; a comma inside a string enum value is legitimate, so an enum
//     whose type is or includes string is left as the document wrote it. The CLI flag
//     is --expand-csv-enums.
//
//   - Duplicate operationIds (FixTypeDuplicateOperationId): Renames duplicate
//     operationId values within a document. When multiple operations share the same
//     operationId, subsequent occurrences are renamed using a configurable template.
//     The operations of "paths" come first, then those of "webhooks", of
//     "components.pathItems" and of callbacks, so a callback never takes the name of
//     an operation the API serves.
//     The default template "{operationId}{n}" produces names like getUser, getUser2,
//     getUser3. Supports placeholders ({operationId}, {method}, {path}, {tag}, {tags},
//     {n}) and modifiers (:pascal, :camel, :snake, :kebab, :upper, :lower). Every
//     duplicate gets a name of its own, however many there are. A document built
//     in Go may hold one operation or path item at several places: each place
//     after the first is given one of its own, which shares everything below it,
//     and is renamed. The exception is a path item that a callback holds and
//     another place holds too: it stays one path item, whose operations keep one
//     name, in a run with [WithMutableInput] and for a document that holds itself.
//     This fix is opt-in and must be explicitly enabled.
//
//   - Stub missing references (FixTypeStubMissingRef): Creates stub definitions for
//     unresolved local $ref pointers. When a specification references a component
//     that doesn't exist (e.g., "$ref": "#/definitions/MissingType"), this
//     fix creates an empty stub definition to make the document structurally valid.
//     Schemas are stubbed with {} (any value allowed), responses are stubbed with
//     {"description": "<configurable>"}, and "Stub Missing References" below lists
//     the other kinds. Only processes local refs (#/...), not
//     external file refs. A pointer that leads nowhere inside a component the
//     document defines gets no stub. This fix is opt-in and must be explicitly enabled.
//
// # Default Behavior
//
// The path parameter fixes, FixTypeMissingPathParameter and
// FixTypePathParameterNotRequired, and the nullable fix, FixTypeNullableReplaced,
// are enabled by default, and DefaultEnabledFixes returns them. The first two repair
// a defect the spec leaves no room to interpret, the third gives a keyword OAS 3.1
// removed the spelling OAS 3.1 has for it. The schema renaming and pruning fixes involve expensive
// operations (walking all references, computing unused schemas) that can
// significantly slow down processing of large specifications, so they are opt-in.
//
// To enable additional fixes:
//
//	// Enable specific fixes via CLI flags
//	oastools fix --prune-schemas api.yaml
//	oastools fix --fix-schema-names --prune-schemas api.yaml
//
//	// Enable specific fixes programmatically
//	result, err := fixer.FixWithOptions(
//		fixer.WithFilePath("api.yaml"),
//		fixer.WithEnabledFixes(
//			fixer.FixTypeMissingPathParameter,
//			fixer.FixTypeRenamedGenericSchema,
//			fixer.FixTypePrunedUnusedSchema,
//		),
//	)
//
//	// Enable ALL fixes (backward compatible with pre-v1.28.1)
//	f := fixer.New()
//	f.EnabledFixes = []fixer.FixType{} // empty slice enables all
//	result, _ := f.Fix("api.yaml")
//
// # Generic Naming Strategies
//
// When fixing invalid schema names, the following strategies are available:
//
//   - GenericNamingUnderscore: Response[User] → Response_User_
//   - GenericNamingOf: Response[User] → ResponseOfUser
//   - GenericNamingFor: Response[User] → ResponseForUser
//   - GenericNamingFlattened: Response[User] → ResponseUser
//   - GenericNamingDot: Response[User] → Response.User
//
// Configure using WithGenericNaming() or WithGenericNamingConfig() options.
//
// # Stub Missing References
//
// When FixTypeStubMissingRef is enabled, the fixer creates empty definitions for
// local $ref pointers to a component the document does not define. This is useful
// when working with incomplete specifications or when references point to
// definitions that haven't been created yet.
//
// Enable via CLI:
//
//	oastools fix --stub-missing-refs api.yaml
//	oastools fix --stub-missing-refs --stub-response-desc "TODO: implement" api.yaml
//
// Enable programmatically:
//
//	result, err := fixer.FixWithOptions(
//		fixer.WithFilePath("api.yaml"),
//		fixer.WithEnabledFixes(fixer.FixTypeStubMissingRef),
//		fixer.WithStubResponseDescription("Stub response - needs implementation"),
//	)
//
// Supported stub types:
//   - Schemas: Created as {} (empty object, allows any value)
//   - Responses: Created with {"description": "<configurable>"} (description is required by spec)
//   - Request bodies (OAS 3.x): Created with {"content": {"*/*": {}}} (content is required, any body)
//   - Headers (OAS 3.x): Created with {"schema": {}} (any value)
//   - Examples and callbacks (OAS 3.x): Created as {}
//   - Path items (OAS 3.1 and later): Created as {} (no operations)
//
// A missing parameter, link or security scheme gets no stub, because the fixer
// would have to make up what only the author knows: the parameter's name and
// place, the operation the link leads to, the scheme's type. Nor does a request
// body, header, example, callback or path item whose name OAS 3.x does not allow
// for a component. The validator still reports these references.
//
// Configure using WithStubConfig() or WithStubResponseDescription() options.
//
// # Limits
//
// The author of a document chooses how many fixes it needs, so a result lists the
// first 100,000 of them, and at most about 64 MiB, in the order they were made.
// [FixResult.OmittedFixes] counts the others. The limits are on the list alone: a
// fix that is not listed is still applied to the document, and
// [FixResult.FixCount] counts every fix. See [WithMaxFixes] and [WithMaxFixBytes].
//
// The fixed document has a limit of its own. Three fixes write something for each
// use of what the document writes once: a parameter for each name of a path
// template in each operation, a new operationId for each operation that shares
// one, and a value for each part of a CSV enum wherever the enum is used. A run
// counts the size of the source and what these add, and one that comes to more
// than the larger of 64 MiB and 32 times the size of the source is refused before
// it keeps that much. The error matches [oaserrors.ErrResourceLimit].
// [WithMaxOutputBytes] sets another limit, and a negative number is none.
//
// # Type Inference
//
// When InferTypes is enabled (--infer flag in CLI), the fixer uses naming conventions
// to determine parameter types:
//
//   - Names ending in "id", "Id", or "ID" -> integer
//   - Names containing "uuid" or "guid" -> string with format "uuid"
//   - All other names -> string
//
// # Pipeline Usage
//
// The fixer is designed to work in a pipeline with other oastools commands:
//
//	# Fix and validate
//	oastools fix api.yaml | oastools validate -q -
//
//	# Fix and save
//	oastools fix -o fixed.yaml api.yaml
//
// # Mutable Input
//
// By default, the fixer deep-copies the parsed document before applying fixes to
// avoid mutating the caller's data. When the caller owns the input document and
// does not need it afterward, use [WithMutableInput](true) to skip the defensive
// copy and fix in place. This is especially useful when chaining multiple fixer
// passes, since each intermediate [FixResult.ToParseResult] produces a fresh
// document the caller already owns. A dry run ([WithDryRun]) never changes the
// input, with or without this option, and its result holds the input itself,
// not a fresh document.
//
//	result, err := fixer.FixWithOptions(
//	    fixer.WithParsed(*parseResult),
//	    fixer.WithMutableInput(true), // skip copy — caller owns input
//	)
//
// # Chaining with Other Packages
//
// Use [FixResult.ToParseResult] to convert the fix result for use with other packages:
//
//	// Fix a specification
//	fixResult, _ := fixer.FixWithOptions(
//	    fixer.WithFilePath("api.yaml"),
//	)
//
//	// Validate the fixed result
//	v := validator.New()
//	validationResult, _ := v.ValidateParsed(*fixResult.ToParseResult())
//
//	// Or convert to a different version
//	c := converter.New()
//	convResult, err := c.ConvertParsed(*fixResult.ToParseResult(), "3.1.0")
//
//	// Or diff against another document
//	diffResult, _ := differ.DiffWithOptions(
//	    differ.WithSourceParsed(*fixResult.ToParseResult()),
//	    differ.WithTargetFilePath("production.yaml"),
//	)
//
// The returned [parser.ParseResult] uses the source version (the version of the
// fixed document). Errors carries [FixResult.ParseErrors] through, which are the
// parse errors the fixes did not resolve, so a document with problems no fix
// covers reaches these packages as the document it is.
// After a dry run it carries every parse error of the source, since the document
// handed on is the source as given.
// Warnings is empty unless Document is nil.
//
// That makes the conversion above a reachable failure rather than a theoretical
// one: [converter.Converter.ConvertParsed] refuses such a document, and joiner
// refuses it too. Check [FixResult.HasParseErrors] first when using the fixer as
// a gate:
//
//	if fixResult.HasParseErrors() {
//	    return errors.New("fixer: the document has errors no fix covers")
//	}
//
// # Related Packages
//
// The fixer integrates with other oastools packages:
//   - [github.com/erraggy/oastools/parser] - Parse specifications before fixing
//   - [github.com/erraggy/oastools/validator] - Validate specifications (use to see errors)
//   - [github.com/erraggy/oastools/converter] - Convert between OAS versions
//   - [github.com/erraggy/oastools/joiner] - Join multiple specifications
//   - [github.com/erraggy/oastools/differ] - Compare specifications
//   - [github.com/erraggy/oastools/generator] - Generate code from specifications
//   - [github.com/erraggy/oastools/builder] - Programmatically build specifications
package fixer
