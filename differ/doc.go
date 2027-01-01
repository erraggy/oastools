/*
Package differ provides OpenAPI specification comparison and breaking change detection.

# Overview

The differ package enables comparison of OpenAPI specifications to identify differences,
categorize changes, and detect breaking API changes. It supports both OAS 2.0 and OAS 3.x documents.

# Usage

The package provides two API styles:

 1. Package-level convenience functions for simple, one-off operations
 2. Struct-based API for reusable instances with custom configuration

# Diff Modes

The differ supports two operational modes:

  - ModeSimple: Lists differences without judging severity (the Severity field is left at its zero value)
  - ModeBreaking: Categorizes changes by severity and identifies breaking changes

# Change Categories

Changes are categorized by the part of the specification that changed:

  - CategoryEndpoint: Path/endpoint changes
  - CategoryOperation: HTTP operation changes
  - CategoryParameter: Parameter changes
  - CategoryRequestBody: Request body changes
  - CategoryResponse: Response changes
  - CategorySchema: Schema/definition changes
  - CategorySecurity: Security scheme changes
  - CategoryServer: Server/host changes
  - CategoryInfo: Metadata changes
  - CategoryExtension: Specification extension (x-*) changes

# Severity Levels

In ModeBreaking, changes are assigned severity levels:

  - SeverityCritical: Critical breaking changes, such as a removed endpoint
  - SeverityError: Breaking changes, such as a removed operation, a removed parameter, a new required
    parameter or a new enum value in a response
  - SeverityWarning: Potentially problematic changes, such as a deprecated operation or an added
    error response
  - SeverityInfo: Non-breaking changes, such as an added endpoint or optional parameter

# Example (Simple Diff)

	package main

	import (
		"fmt"
		"log"

		"github.com/erraggy/oastools/differ"
	)

	func main() {
		// Simple diff using functional options
		result, err := differ.DiffWithOptions(
			differ.WithSourceFilePath("api-v1.yaml"),
			differ.WithTargetFilePath("api-v2.yaml"),
		)
		if err != nil {
			log.Fatal(err)
		}

		fmt.Printf("Found %d changes\n", len(result.Changes))
		for _, change := range result.Changes {
			fmt.Println(change.String())
		}
	}

# Example (Breaking Change Detection)

	package main

	import (
		"fmt"
		"log"

		"github.com/erraggy/oastools/differ"
	)

	func main() {
		// Diff with breaking mode using functional options
		result, err := differ.DiffWithOptions(
			differ.WithSourceFilePath("api-v1.yaml"),
			differ.WithTargetFilePath("api-v2.yaml"),
			differ.WithMode(differ.ModeBreaking),
			differ.WithIncludeInfo(true),
		)
		if err != nil {
			log.Fatal(err)
		}

		if result.HasBreakingChanges {
			fmt.Printf("⚠️  Found %d breaking change(s)!\n", result.BreakingCount)
		}

		fmt.Printf("Summary: %d breaking, %d warnings, %d info\n",
			result.BreakingCount, result.WarningCount, result.InfoCount)

		// Print changes grouped by severity
		for _, change := range result.Changes {
			fmt.Println(change.String())
		}
	}

# Example (Reusable Differ Instance)

	package main

	import (
		"fmt"
		"log"

		"github.com/erraggy/oastools/differ"
	)

	func main() {
		// Create a reusable differ instance
		d := differ.New()
		d.Mode = differ.ModeBreaking
		d.IncludeInfo = false // Skip informational changes

		// Compare multiple spec pairs with same configuration
		pairs := []struct{ old, new string }{
			{"api-v1.yaml", "api-v2.yaml"},
			{"api-v2.yaml", "api-v3.yaml"},
			{"api-v3.yaml", "api-v4.yaml"},
		}

		for _, pair := range pairs {
			result, err := d.Diff(pair.old, pair.new)
			if err != nil {
				log.Printf("Error comparing %s to %s: %v", pair.old, pair.new, err)
				continue
			}

			fmt.Printf("\n%s → %s:\n", pair.old, pair.new)
			if result.HasBreakingChanges {
				fmt.Printf("  ⚠️  %d breaking changes\n", result.BreakingCount)
			} else {
				fmt.Println("  ✓ No breaking changes")
			}
		}
	}

# Working with Parsed Documents

For efficiency when documents are already parsed, use WithSourceParsed and WithTargetParsed:

	package main

	import (
		"fmt"
		"log"

		"github.com/erraggy/oastools/differ"
		"github.com/erraggy/oastools/parser"
	)

	func main() {
		// Parse documents once
		source, err := parser.ParseWithOptions(
			parser.WithFilePath("api-v1.yaml"),
			parser.WithValidateStructure(true),
		)
		if err != nil {
			log.Fatal(err)
		}

		target, err := parser.ParseWithOptions(
			parser.WithFilePath("api-v2.yaml"),
			parser.WithValidateStructure(true),
		)
		if err != nil {
			log.Fatal(err)
		}

		// Compare parsed documents
		result, err := differ.DiffWithOptions(
			differ.WithSourceParsed(*source),
			differ.WithTargetParsed(*target),
		)
		if err != nil {
			log.Fatal(err)
		}

		fmt.Printf("Found %d changes\n", len(result.Changes))
	}

# Change Analysis

The Change struct provides detailed information about each difference:

	for _, change := range result.Changes {
		fmt.Printf("Path: %s\n", change.Path)
		fmt.Printf("Type: %s\n", change.Type)
		fmt.Printf("Category: %s\n", change.Category)
		fmt.Printf("Severity: %s\n", change.Severity)
		fmt.Printf("Message: %s\n", change.Message)

		if change.OldValue != nil {
			fmt.Printf("Old value: %v\n", change.OldValue)
		}
		if change.NewValue != nil {
			fmt.Printf("New value: %v\n", change.NewValue)
		}
	}

# Pipeline Workflows with ToParseResult

The DiffResult.ToParseResult() method enables pipeline workflows where the target
(newer) document continues through the processing chain. In a diff comparison,
the "right" side is the target document - the one being compared against the
baseline. ToParseResult returns this target document as a ParseResult.

This design supports workflows like: diff(v1, v2) → validate(v2) → publish

	package main

	import (
		"fmt"
		"log"

		"github.com/erraggy/oastools/differ"
		"github.com/erraggy/oastools/parser"
		"github.com/erraggy/oastools/validator"
	)

	func main() {
		// Parse both versions
		v1, _ := parser.ParseWithOptions(parser.WithFilePath("api-v1.yaml"))
		v2, _ := parser.ParseWithOptions(parser.WithFilePath("api-v2.yaml"))

		// Compare and detect breaking changes
		diffResult, _ := differ.DiffWithOptions(
			differ.WithSourceParsed(*v1),
			differ.WithTargetParsed(*v2),
			differ.WithMode(differ.ModeBreaking),
		)

		if diffResult.HasBreakingChanges {
			fmt.Printf("WARNING: %d breaking changes detected\n", diffResult.BreakingCount)
		}

		// Continue pipeline with the target (v2) document
		parseResult := diffResult.ToParseResult()

		// Validate the new version before publishing
		validationResult, err := validator.ValidateWithOptions(
			validator.WithParsed(*parseResult),
		)
		if err != nil {
			log.Fatal(err)
		}
		if !validationResult.Valid {
			log.Fatal("v2 has validation errors")
		}

		// Changes from diff are included as warnings for visibility
		fmt.Printf("Diff detected %d changes (now in warnings)\n", len(parseResult.Warnings))
	}

Key points about ToParseResult:
  - Returns the TARGET document (the newer version in a comparison)
  - Changes are converted to warnings with severity prefixes for filtering
  - Falls back to "differ" as SourcePath if target had no path
  - Preserves all target document metadata (version, stats, format)

# Breaking Change Examples

Common breaking changes detected in ModeBreaking:

  - Removed endpoints (SeverityCritical)
  - Removed operations (SeverityError)
  - Removed parameters, required or optional: a client that sent one gets another
    result (SeverityError). A header parameter that OAS 3 says is ignored (Accept,
    Content-Type, Authorization) is SeverityWarning, and no other change written in
    one is breaking. A component such a header names by $ref is graded as one any
    other header or body may use
  - Added required parameters or request bodies (SeverityError)
  - Changed parameter types, except an OAS 2.0 parameter widening from integer to number (SeverityError)
  - Removed request bodies, required or optional (SeverityError)
  - Removed response headers, required or optional (SeverityError). A Content-Type
    entry, which OAS 3 says is ignored, is SeverityWarning, and no other change
    written in one is breaking (a component it names by $ref is graded as one any
    other header may use)
  - Made optional parameters required (SeverityError)
  - Schemas that accept less in a request, such as a removed enum value (SeverityError)
  - Schemas that accept more in a response, such as an added enum value (SeverityError)
  - Another media type in the content of a parameter or a response header (SeverityError)
  - Removed success response codes, or any response code of a webhook (SeverityError)
  - Listed response codes that the default response or a range such as 4XX described
    in another way, or stopped listing them (SeverityError)
  - Removed schemas (SeverityError)
  - Removed security schemes or changed scheme types (SeverityError)

# References

A $ref is a way of writing, so it is not reported for its own sake. What is
reported is the difference between what stands at a place in each document.

  - Where both documents name one component, the component is compared once,
    where it is declared.
  - Where the names differ, what the two stand for is compared. Where a $ref
    stands on one side only, what it stands for is compared with what is written
    on the other. The differences are listed once for requests and once for
    responses, at the first such place the documents hold in path order (or else
    the first found inside another pair), and every such place gets a "<place>.$ref" change carrying the gravest
    severity found. Alike, nothing is reported.
  - Schemas, responses, request bodies, headers, links, path items and OAS 3.2
    media types are read this way. A parameter $ref is read through for each
    operation. Within one version, a parameter declared under one name in both
    documents is compared only where it is declared.
  - Where both sides are references, what is written beside each is compared as
    written, apart from the targets. Beside a schema's $ref in OAS 2.0 and 3.0 a
    change breaks nothing and is SeverityInfo, since it is ignored there.
  - From OAS 3.1 a constraint beside a schema's $ref applies along with its
    target. Against a schema written in place that cannot be compared, so the
    change says so and is graded ERROR, even when the two mean the same. The same
    holds for the fields beside a Path Item $ref, which the specification leaves
    undefined. A title, description or extension beside a schema's $ref is carried
    over to its target. Before 3.1 a $ref read through takes nothing from the
    keywords beside it.
  - The order of allOf, anyOf and oneOf means nothing, so entries naming one
    component are compared with each other wherever they stand, and the rest in
    the order they come.
  - Only a $ref to a component of the same document is followed. Another document,
    a pointer into a component, an anchor and a name nothing defines are compared
    as strings: a changed one is an ERROR, or a WARNING for a link.
  - Pairs are followed 32 deep. Once comparing them has added about 100,000
    changes and places, no further pair is started, though one already started is
    compared in full. A place past either bound gets an ERROR saying it was not
    compared.
  - Between OAS 2.0 and 3.x, the schemas both documents declare under one name
    are compared, and one declared on a single side is not reported. Shared
    responses are written too differently to be compared.
  - A Media Type $ref is followed only in a document read as YAML: the parser does
    not keep one read from JSON.

Two references spelled alike are taken to name the same component without being
looked up.

# Non-Breaking Change Examples

Common non-breaking changes in ModeBreaking:

  - Added endpoints or operations (SeverityInfo)
  - Added optional parameters (SeverityInfo)
  - Made required parameters optional (SeverityInfo)
  - Added enum values in a request, removed ones in a response (SeverityInfo)
  - Added success response codes that no default response or range covered (SeverityInfo)
  - Documentation updates (SeverityInfo)

# Version Compatibility

The differ works with:

  - OAS 2.0 (Swagger) documents
  - OAS 3.0.x documents
  - OAS 3.1.x documents
  - OAS 3.2.x documents
  - Cross-version comparisons (with limitations)

When comparing documents of different OAS versions (e.g., 2.0 vs 3.0),
the diff is limited to common elements present in both versions.

# Coverage Details

The differ provides comprehensive comparison of OpenAPI specification elements:

# Response Comparison

Response comparison includes:
  - Headers: description, required, type and schema (deprecated and style in ModeSimple only)
  - Content/MediaTypes: Media type objects and their schemas
  - Links: Link objects (operationRef, operationId, description)
  - Examples: OAS 2.0 response example keys (not values); 3.x media type examples are not compared
  - Extensions: All x-* fields on Response objects

Header comparison includes:
  - Description changes
  - Required flag changes
  - Type modifications (deprecation status and style in ModeSimple only)
  - Schema changes (delegates to schema comparison)
  - Content changes, as those of a parameter's content: the schema of its media type is
    compared, and another media type is a removal and an addition
  - Extensions on Header objects
  - Header names compared ignoring case, and media type keys compared as HTTP
    compares them, so a respelled name is not a removal and an addition

MediaType comparison includes:
  - Schema changes (delegates to comprehensive schema comparison)
  - Extensions on MediaType objects

Link comparison includes:
  - Operation references (operationRef, operationId)
  - Description changes
  - Extensions on Link objects

# Schema Comparison

Schema comparison covers the fields below and the subschemas under them. Among
those it does not compare are the exclusive bounds, minContains, maxContains,
dependentRequired and discriminator.

Metadata:
  - title, description

Type information:
  - type, format
  - enum and const (const is an enum of one value; a const of null is not read),
    whose values are compared as JSON values: 1 equals 1.0 and not "1"
  - the boolean schemas: false accepts nothing, and rewriting true as the empty
    schema or back reports nothing

Subschemas by name:
  - patternProperties, $defs

Identifiers:
  - $id, $anchor, $dynamicAnchor and $dynamicRef, as strings (what a changed one
    reaches is not followed, so it is an ERROR unless it is a new $anchor)

Numeric constraints:
  - multipleOf, maximum, minimum

String constraints:
  - maxLength, minLength, pattern

Array constraints:
  - maxItems, minItems, uniqueItems

Object constraints:
  - maxProperties, minProperties
  - entries of the required list

OAS-specific fields:
  - nullable, readOnly, writeOnly, deprecated

In ModeBreaking a schema change is graded by the way its values travel. Where
the client sends them (parameters and request bodies) a schema that accepts less
breaks it. Where it receives them (response bodies and headers) a schema that
accepts more does. In a callback or a webhook the API makes the request, so the
two are the other way round.

  - An enum value or a type added, a limit relaxed, a required entry removed:
    ERROR in a response, and INFO or WARNING in a request
  - An enum value or a type removed, a limit tightened, a required entry added:
    ERROR in a request, and INFO or WARNING in a response
  - A property or a tuple position added: ERROR in a request where the source
    wrote a keyword for what it did not name (additionalProperties: true, items:
    true) that took a value the definition refuses. Removed: ERROR in a response
    where the target writes one that takes more. Where no such keyword is written
    the author said nothing of other properties, and an addition is INFO. The
    first positions an array is given are the exception: where no schema applied
    to every such array defined any, a prefixItems entry that asks something of an
    element is an ERROR in a request, as a new items is
  - A changed pattern, and any other change where it is not worked out which side
    accepts more: ERROR

A reusable schema is graded by every use the operations of both documents make of
it, through any number of $refs. One used both ways, or not at all, gets the
stricter grade. A writeOnly property counts as only sent, and in OAS 2.0 and 3.0 a
readOnly one as only received. From OAS 3.1 readOnly is an annotation, so such a
property counts as sent too and its required entry holds for a request, also where
only the version of the document changed. A readOnly property that a request could hold
and should not hold any more is an ERROR, whether its schema or only the version changed:

	openapi: 3.0.3 # was 3.1.0
	...
	properties:
	  id: {type: string, readOnly: true} # ERROR in a request

Raising the version is an ERROR in a request too, for the required entry of a readOnly
property, which a request could leave out before, and for a readOnly in items,
additionalItems or additionalProperties, or on the schema of a whole body, parameter or
header, which OAS 2.0 and 3.0 give no meaning:

	openapi: 3.1.0 # was 3.0.3
	...
	type: array
	items: {type: string, readOnly: true} # ERROR in a request

A readOnly removed is an ERROR in a request where the source is OAS 2.0 or 3.0, since the
required entry holds for a request from then on. Where the source is 3.1 or later the
server accepts no less than before, so it is a WARNING. A readOnly property that comes
where additionalProperties of such a source called it readOnly already is INFO:

	additionalProperties: {type: string, readOnly: true}
	properties:
	  id: {type: string, readOnly: true} # added

A property that leaves such an object is an ERROR in a request where it was not readOnly
itself, since that keyword governs it from then on.

What is written beside a $ref applies from OAS 3.1 only. Raising the version is graded as
adding it, and lowering the version as removing it:

	openapi: 3.1.0 # was 3.0.3
	...
	properties:
	  note: {$ref: "#/components/schemas/Text", maxLength: 3} # ERROR in a request

Where Text says maxLength: 3 itself, that is no change. Between two documents that both
ignore it, adding, changing or removing it is INFO.

The readOnly can stand in any schema applied to the same object, and one that a $ref
not followed may hold counts too. So can a writeOnly, which takes the required entry of a
property out of effect for a response at every version:

	required: [secret] # ERROR in a response
	properties:
	  secret: {type: string}
	allOf:
	  - properties:
	      secret: {type: string, writeOnly: true} # added

A property that is both counts as neither, whichever schemas say so.

An OAS 2.0 tuple and the prefixItems that take its place are compared position by position,
and additionalItems beside the one with items beside the other.

Under not, a schema that accepts more makes the whole accept less, and is graded so. An unevaluatedProperties or unevaluatedItems is read for what the schemas it stands
around leave to it, and the entries of oneOf for whether they can share a value.
The deep dive lists every rule.

Note: Recursive schema properties (properties, items, allOf, oneOf, anyOf, not) are
compared separately to avoid cyclic comparison issues.

# Extension (x-*) Field Coverage

The OpenAPI Specification allows custom extension fields (starting with "x-")
at many levels of the document. The differ reports a change to any key an object
holds that the specification does not define, an extension or otherwise, at these
locations:

Extensions ARE diffed for these types:
  - Document level (OAS2Document, OAS3Document)
  - Info object
  - Server objects
  - PathItem objects
  - Operation objects
  - Parameter objects, as each operation takes them: the path item's parameters with the
    operation's own overriding the one of the same name and location, each $ref read through
    the document's reusable parameters (a shared one where it is declared)
  - RequestBody objects
  - Responses and Response objects
  - Header objects (response headers)
  - Link objects (response links)
  - MediaType objects (content types)
  - Schema objects
  - SecurityScheme objects
  - Tag objects
  - Components object, with each reusable definition other than examples and callbacks
    compared where it is declared
  - Webhooks

Extensions are NOT currently diffed for these less commonly-used types:
  - Paths object
  - Contact, License, ExternalDocs (nested within Info)
  - ServerVariable (nested within Server)
  - Reference objects
  - Items (OAS 2.0 array item definitions)
  - Example, Encoding (response-related nested objects)
  - Discriminator, XML (schema-related nested objects)
  - OAuthFlows, OAuthFlow (security-related nested objects)

The rationale for this selective coverage is that extensions are most commonly
placed at document, path, operation, parameter, response, and schema levels where
they provide cross-cutting metadata. Extensions in deeply nested objects like
ServerVariable, Discriminator, or Example are rare in practice.

If your use case requires extension diffing for the uncovered types, please
open an issue at https://github.com/erraggy/oastools/issues

All extension changes are reported with CategoryExtension and are assigned
SeverityInfo in breaking mode, as specification extensions are non-normative
and optional according to the OpenAPI Specification.

# Related Packages

The differ integrates with other oastools packages:
  - [github.com/erraggy/oastools/parser] - Parse specifications before diffing
  - [github.com/erraggy/oastools/validator] - Validate specifications before comparison
  - [github.com/erraggy/oastools/fixer] - Fix common validation errors in specifications
  - [github.com/erraggy/oastools/converter] - Convert versions before comparing different OAS versions
  - [github.com/erraggy/oastools/joiner] - Join specifications before comparison
  - [github.com/erraggy/oastools/generator] - Generate code from compared specifications
  - [github.com/erraggy/oastools/builder] - Programmatically build specifications to compare
*/
package differ
