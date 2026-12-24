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
// An update holding a null key (`~: value`), or a `!!binary` key that is not
// UTF-8 text, is refused when the file is parsed.
//
// # JSONPath Support
//
// This package includes a built-in JSONPath implementation supporting:
//   - Basic navigation: $.info, $.paths['/users']
//   - Wildcards: $.paths.*, $.paths.*.*
//   - Array indices: $.servers[0], $.servers[-1]
//   - Simple filters: $.paths[?@.x-internal==true]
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
// Given a typed parser document, an integer of it is an int in
// [ApplyResult].Document (an int64 where int is too short for it), or a uint64
// when it is above the int64 range. Any other number of the document is a
// float64, and so is an integer outside the range of those types. A whole number
// the parser holds as a float64, such as `maximum: 1000000` or `example:
// 1000000.0`, is an integer there too when it is above -2^63 and below 2^64 and
// is not negative zero, so YAML output spells it 1000000 and not 1e+06. A
// map[string]any document keeps the types it holds.
//
// The parser holds an exclusiveMaximum or exclusiveMinimum as a float64 when the
// document is JSON, or is YAML and writes it with a fraction or an exponent:
//
//	exclusiveMaximum: 1234567890123456789.0
//	# the float64 the parser holds: 1234567890123456768
//	# the integer in ApplyResult.Document: 1234567890123456800
//
// The integer has the digits JSON output writes for the float64, so where the
// two differ, as here, a conversion to OAS 3.0 that applies an overlay first
// (converter.WithPreConversionOverlay) warns that it cannot hold the bound
// exactly, which the same conversion without the overlay does not.
//
// A number in an update is read as the parser reads a YAML one: an integer from
// -2^63 to below 2^64, written with no fraction and no exponent, keeps every
// digit, and any other number is a float64, so `maximum: 1000000.0` in an update
// is spelled 1e+06 in YAML output.
//
// A filter reads an integer of a typed document from 2^53 up, or from -2^53 down,
// as the float64 nearest to it, since a parse of a JSON document holds no other
// digits. The filter then finds the number the document writes, and with it any
// other integer that has the same nearest float64:
//
//	x-tenants:
//	  - {id: 9007199254740992}
//	  - {id: 9007199254740993} # @.id == 9007199254740992 selects both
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
