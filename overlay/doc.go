// Package overlay provides support for OpenAPI Overlay Specification v1.0.0.
//
// The OpenAPI Overlay Specification provides a standardized mechanism for augmenting
// OpenAPI documents through targeted transformations. Overlays use JSONPath expressions
// to select specific locations in an OpenAPI document and apply updates or removals.
//
// # Quick Start
//
// Apply an overlay using functional options (recommended):
//
//	result, err := overlay.ApplyWithOptions(
//	    overlay.WithSpecFilePath("openapi.yaml"),
//	    overlay.WithOverlayFilePath("changes.yaml"),
//	)
//	if err != nil {
//	    log.Fatal(err)
//	}
//	fmt.Printf("Applied %d changes\n", result.ActionsApplied)
//
// Or use a reusable Applier instance:
//
//	a := overlay.NewApplier()
//	a.StrictTargets = true
//	result, err := a.Apply("openapi.yaml", "changes.yaml")
//
// # Overlay Document Structure
//
// An overlay document contains:
//   - overlay: The specification version (must be "1.0.0")
//   - info: Metadata with title and version
//   - extends: Optional URI of the target document
//   - actions: Ordered list of transformation actions
//
// Example overlay document:
//
//	overlay: 1.0.0
//	info:
//	  title: Production Customizations
//	  version: 1.0.0
//	actions:
//	  - target: $.info
//	    update:
//	      title: Production API
//	      x-environment: production
//	  - target: $.paths[?@.x-internal==true]
//	    remove: true
//
// # Action Types
//
// Update actions merge content into matched nodes:
//   - For objects: Properties are recursively merged
//   - For arrays: The update value is appended
//   - Same-name properties are replaced, new properties are added
//   - A null leaves an object or a list as it is, with a warning
//
// A key written with no value is a null. The Structured Overlay example of the
// Overlay 1.0.0 text ends with two, so applying it to a document that has
// components and tags keeps both and reports each:
//
//	update:
//	  components:
//	  tags:
//
// A null that meets any other value replaces it, and one for a key the target
// lacks is added.
//
// Remove actions delete matched nodes from their parent container.
// When both update and remove are specified, remove takes precedence.
//
// The keys of an object in an update are read as the text the overlay file
// wrote, as the parser reads the keys of an OpenAPI document, so these two
// updates are the same and each merges into the responses it targets:
//
//	update: {404: {description: Not found}}
//	update: {"404": {description: Not found}}
//
// An update holding a null key with no spelling (`!!null "": value`), or a
// `!!binary` key that is not UTF-8 text, is refused when the file is parsed.
//
// # JSONPath Support
//
// This package includes a built-in JSONPath implementation supporting:
//   - Basic navigation: $.info, $.paths['/users']
//   - Wildcards: $.paths.*, $.paths.*.*
//   - Array indices: $.servers[0], $.servers[-1]
//   - Simple filters: $.paths[?@.x-internal==true]
//   - Whether a member is there: $.paths.*[?@.requestBody], $.paths.*[?!@.operationId]
//   - Compound filters: $.paths[?@.deprecated==true && @.x-internal==false]
//   - Recursive descent: $..description (find all descriptions at any depth)
//
// # Dry-Run Preview
//
// Preview overlay changes without modifying the document:
//
//	result, _ := overlay.DryRunWithOptions(
//	    overlay.WithSpecFilePath("openapi.yaml"),
//	    overlay.WithOverlayFilePath("changes.yaml"),
//	)
//	for _, change := range result.Changes {
//	    fmt.Printf("Would %s %d nodes at %s\n",
//	        change.Operation, change.MatchCount, change.Target)
//	}
//
// # Validation
//
// Overlays can be validated before application:
//
//	o, _ := overlay.ParseOverlayFile("changes.yaml")
//	if errs := overlay.Validate(o); len(errs) > 0 {
//	    for _, err := range errs {
//	        fmt.Println(err)
//	    }
//	}
//
// # Structured Warnings
//
// The overlay package provides structured warnings through the [ApplyWarning] type, which
// includes detailed context about non-fatal issues encountered during overlay application.
// Each warning has a category, action index, and target JSONPath for programmatic handling.
//
// Access structured warnings from the result:
//
//	result, _ := overlay.ApplyWithOptions(
//	    overlay.WithSpecFilePath("openapi.yaml"),
//	    overlay.WithOverlayFilePath("changes.yaml"),
//	)
//	for _, w := range result.StructuredWarnings {
//	    fmt.Printf("[%s] %s\n", w.Category, w.Message)
//	    if w.HasLocation() {
//	        fmt.Printf("  at %s\n", w.Location())
//	    }
//	}
//
// Filter warnings by category:
//
//	noMatches := result.StructuredWarnings.ByCategory(overlay.WarnNoMatch)
//
// Warning categories include:
//   - WarnNoMatch: Action target matched no nodes in the document
//   - WarnActionError: Error executing an action (with cause)
//   - WarnNullKeepsTarget: A null in an update met an object or a list, which
//     was left as it is. The action is still applied, also under strict targets
//
// For backward compatibility, warnings are also available as []string via result.Warnings.
//
// # Package Chaining with ToParseResult
//
// The overlay package supports chaining with other oastools packages through
// the [ApplyResult.ToParseResult] method. This enables workflows like:
//
//	// Parse → Apply Overlay → Validate
//	parsed, _ := parser.ParseWithOptions(parser.WithFilePath("openapi.yaml"))
//	result, _ := overlay.ApplyWithOptions(
//	    overlay.WithSpecParsed(*parsed),
//	    overlay.WithOverlayFilePath("changes.yaml"),
//	)
//	issues, _ := validator.ValidateWithOptions(validator.WithParsed(*result.ToParseResult()))
//
// Note that when the overlay is applied to a raw map[string]any document (rather than
// a typed *parser.OAS3Document or *parser.OAS2Document), the version information in
// the resulting ParseResult will be empty. For full version tracking, ensure the input
// document is a typed document obtained from parsing.
//
// # Numbers
//
// An integer the overlay does not change keeps every digit the parser read:
//
//	components:
//	  schemas:
//	    Reading: {type: integer, maxLength: 12345678, example: 9007199254740993}
//
// Given a typed parser document, an integer the parser holds as one is an int in
// [ApplyResult].Document (an int64 where int is too short for it), or a uint64
// when it is above the int64 range. So is a whole number between -2^53 and 2^53
// that the parser holds as a float64, such as `maximum: 1000000` or `example:
// 1000000.0`, unless it is negative zero, and YAML output spells it 1000000 and
// not 1e+06. Any other number of the document stays the float64 the parser holds.
// In a document built in Go, an integer of 2^53 or more held by a type declared
// outside the parser package is a float64 when JSON writes a float64 with the same
// digits. A map[string]any document keeps the types it holds.
//
// A number in an update is read as the parser reads a YAML one: an integer from
// -2^63 to below 2^64, written with no fraction and no exponent, keeps every
// digit, and any other number is a float64, so `maximum: 1000000.0` in an update
// is spelled 1e+06 in YAML output.
//
// A filter naming an integer compares an integer of the document exactly, and a
// float64 with the one nearest to the integer named. The parser holds a maximum,
// minimum or multipleOf as a float64, and in a JSON document also an integer in an
// extension or in a value such as example, default or enum, so a filter there finds
// the number the document writes, and with it any other integer that has the same
// nearest float64:
//
//	"x-tenants": [
//	  {"id": 9007199254740992},
//	  {"id": 9007199254740993}
//	]
//
// The filter @.id == 9007199254740992 selects both entries here, and only the
// first one in a YAML document.
//
// An integer in a filter has to be from -2^63 to below 2^63: any other, such
// as 18446744073709551615, is refused as an invalid number. A number written with
// a fraction is compared as a float64 in every document, so the filter
// @.id == 9007199254740993.0 selects both entries in YAML too.
//
// # Values JSON Cannot Hold
//
// The actions are applied to the JSON form of a typed document, so one holding
// a number JSON has no spelling for is refused with an error, by [Applier.ApplyParsed]
// and [Applier.DryRun] alike:
//
//	components:
//	  schemas:
//	    Reading: {type: number, example: .nan} # .inf and -.inf likewise
//
// A typed document built in Go that holds a value of a type JSON has no form
// for is refused the same way.
//
// # Related Packages
//
// The overlay package integrates with other oastools packages:
//   - [github.com/erraggy/oastools/parser] - Parse OpenAPI specifications
//   - [github.com/erraggy/oastools/validator] - Validate specifications
//   - [github.com/erraggy/oastools/joiner] - Join multiple specifications
//   - [github.com/erraggy/oastools/converter] - Convert between OAS versions
package overlay
