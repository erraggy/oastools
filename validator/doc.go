// Package validator provides validation for OpenAPI Specification documents.
//
// The validator supports OAS 2.0 through OAS 3.2.1, performing structural validation,
// format checking, and semantic analysis against the specification requirements.
// It includes best practice warnings and strict mode for enhanced validation.
//
// # Quick Start
//
// Validate a file with warnings enabled using functional options:
//
//	result, err := validator.ValidateWithOptions(
//		validator.WithFilePath("openapi.yaml"),
//		validator.WithIncludeWarnings(true),
//	)
//	if err != nil {
//		log.Fatal(err)
//	}
//	if !result.Valid {
//		fmt.Printf("Found %d error(s)\n", result.ErrorCount)
//	}
//
// Or create a reusable validator instance:
//
//	v := validator.New()
//	v.StrictMode = true
//	result, _ := v.Validate("api1.yaml")
//	result, _ := v.Validate("api2.yaml")
//
// # Features
//
// The validator checks document structure, required fields, format validation
// (URLs, emails, media types), semantic constraints (operation ID uniqueness,
// parameter consistency, runtime expressions in Links and Callback keys, local
// $ref values read as JSON Pointers, and a Link's local operationRef, which has to
// lead to an operation), and JSON schemas. Path validation includes checking
// for malformed templates (unclosed braces, reserved characters, consecutive slashes)
// and REST best practices (trailing slashes generate warnings when IncludeWarnings
// is enabled). See the examples in example_test.go for more usage patterns.
//
// Schema validation reaches every position a Schema Object can occupy, not only
// those under components: request bodies, responses, parameters, headers,
// encoding headers, a media type's itemSchema, and anything inside a callback.
// That list is illustrative rather than exhaustive, and deliberately so, since
// the rule is positional independence: a Schema Object is validated wherever it
// appears, under every keyword that holds one in the document's version.
//
// A type must name a type the version has. At OAS 2.0 and from OAS 3.1 it
// may be a list of one or more names without repeats. The type an OAS 2.0 Parameter, Header or
// Items Object carries itself is one name, and is checked against the names that object allows.
//
// The rules a Parameter, Header or Response Object satisfies on its own (its
// required fields, schema or content and not both, one content entry, a style its
// location takes) also hold wherever the object appears. A component is checked
// where it is declared and not at each $ref to it, except in a document parsed
// with parser.WithResolveRefs, which holds a copy at each. Neither these rules nor
// the one for type apply to what the specification says SHALL be ignored: what
// stands beside a $ref (a schema's before OAS 3.1), and from OAS 3.0 a header
// parameter named Accept, Content-Type or Authorization, a Content-Type header of
// a response or an encoding, the headers of an encoding whose media type is not
// a multipart or, before OAS 3.2, that is not in a request body, and at OAS 3.0 the
// requestBody of a method other than POST, PUT and PATCH. Nor do they apply to what
// stands under a field the version does not have, such as webhooks at OAS 3.0, but for
// one: a path parameter of a path item under components.pathItems must have
// required: true at OAS 3.0 too.
//
// A number YAML can write and JSON cannot (.inf, -.inf or .nan) is an error wherever
// it stands in a parsed document, an example or an extension included. A document
// built in Go, whose ParseResult has no Data, is not searched for one.
//
// # Version-Specific Fields
//
// A field is reported when the document's declared version does not define it.
// A document declaring 3.0.x or 3.1.x that uses an OAS 3.2 fixed field gets an
// error, naming the field and the version that introduced it. The gate covers
// the 3.2 additions across Path Item, Operation, Response, Media Type, Encoding,
// Example, Tag, Server and Security Scheme, plus the XML and Discriminator
// Objects nested in a Schema (xml.nodeType, discriminator.defaultMapping).
//
// This is deliberately an error rather than a warning: the document declares a
// version whose consumers have no way to interpret the field, so the two
// statements in it contradict each other.
//
// Some rules also stop applying as versions advance, and those are gated the
// same way. An Operation without a responses field is an error at OAS 2.0 and
// 3.0.x, and permitted from 3.1, because 3.1 removed the requirement. A
// responses field that is present must hold at least one response (a status
// code, a range or default) in every version.
//
// The OAS 3.1 Info fields are gated too: info.summary and
// info.license.identifier are errors in a 2.0 or 3.0.x document, and
// termsOfService must be a URL from 3.0, while 2.0 leaves it free text.
//
// # Validation Output
//
// ValidationResult contains:
//   - Valid: Boolean indicating if document is valid
//   - Version: Detected OpenAPI version (e.g., "3.0.3")
//   - Errors: Validation errors with JSON path locations and optional OperationContext
//   - Warnings: Best practice warnings, enum members no instance can match, contradictory bounds, and header names the specification ignores or that differ only in case (if IncludeWarnings is true)
//   - Errors and Warnings are each sorted by path, then message, with list
//     entries in index order (parameters[2] before parameters[10])
//   - ErrorCount, WarningCount: Issue counts
//   - OmittedErrors, OmittedWarnings: Issues counted and not kept. A result keeps
//     the first 100,000 errors and the first 100,000 warnings in its order, and at
//     most about 64 MiB of text for each, since the author of a document chooses
//     how many issues it has (see WithMaxIssues and WithMaxIssueBytes). The
//     parser lists at most its first 100,000 structure errors, and about 64 MiB of
//     them. That limit is fixed: WithMaxIssues(-1) does not lift it, and the
//     errors past it are in ErrorCount and OmittedErrors only
//   - Document: The validated document for chaining with other packages
//
// Each ValidationError includes an OperationContext field that identifies the affected
// API operation (HTTP method, path, operationId). This helps pinpoint which endpoint
// contains the error. See Example_operationContext for usage.
//
// See the exported ValidationError and ValidationResult types for complete details.
//
// # Package Chaining with ToParseResult
//
// The ValidationResult.ToParseResult() method enables chaining validation with other
// oastools packages. This converts the validation result back to a ParseResult that
// can be passed to fixer, converter, joiner, or differ:
//
//	// Parse and validate, then fix any issues
//	parseResult, _ := parser.ParseWithOptions(parser.WithFilePath("api.yaml"))
//	valResult, _ := validator.ValidateWithOptions(validator.WithParsed(*parseResult))
//	if !valResult.Valid {
//	    fixResult, _ := fixer.FixWithOptions(fixer.WithParsed(*valResult.ToParseResult()))
//	    // Use fixResult...
//	}
//
// Validation errors and warnings are converted to string warnings in the ParseResult
// with severity prefixes for programmatic filtering:
//   - "[error] path: message" for validation errors
//   - "[warning] path: message" for validation warnings
//
// # Related Packages
//
// Validation typically follows parsing:
//   - [github.com/erraggy/oastools/parser] - Parse specifications before validation
//   - [github.com/erraggy/oastools/fixer] - Fix common validation errors automatically
//   - [github.com/erraggy/oastools/converter] - Convert validated specs between OAS versions
//   - [github.com/erraggy/oastools/joiner] - Join validated specs into one document
//   - [github.com/erraggy/oastools/differ] - Compare specifications and detect breaking changes
//   - [github.com/erraggy/oastools/generator] - Generate Go code from validated specifications
//   - [github.com/erraggy/oastools/builder] - Programmatically build specifications
package validator
