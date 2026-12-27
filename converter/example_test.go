package converter_test

import (
	"fmt"
	"log"

	"github.com/erraggy/oastools/converter"
	"github.com/erraggy/oastools/parser"
)

// Example demonstrates basic conversion using functional options
func Example() {
	// Convert an OAS 2.0 specification to OAS 3.0.3
	result, err := converter.ConvertWithOptions(
		converter.WithFilePath("../testdata/petstore-2.0.yaml"),
		converter.WithTargetVersion("3.0.3"),
	)
	if err != nil {
		fmt.Println("conversion failed:", err)
		return
	}

	// Check for critical issues
	if result.HasCriticalIssues() {
		fmt.Printf("Conversion completed with %d critical issue(s)\n", result.CriticalCount)
		return
	}

	fmt.Printf("Successfully converted from %s to %s\n", result.SourceVersion, result.TargetVersion)
	fmt.Printf("Issues: %d info, %d warnings, %d critical\n",
		result.InfoCount, result.WarningCount, result.CriticalCount)

	// Output:
	// Successfully converted from 2.0 to 3.0.3
	// Issues: 0 info, 0 warnings, 0 critical
}

// Example_handleConversionIssues demonstrates processing conversion issues
func Example_handleConversionIssues() {
	result, err := converter.ConvertWithOptions(
		converter.WithFilePath("openapi.yaml"),
		converter.WithTargetVersion("2.0"),
	)
	// Check the error before reading the result. ConvertWithOptions returns a
	// nil result alongside it, so skipping this check dereferences nil on any
	// failure, a missing file included.
	if err != nil {
		fmt.Println("conversion failed:", err)
		return
	}

	// Categorize issues by severity
	for _, issue := range result.Issues {
		switch issue.Severity {
		case converter.SeverityCritical:
			fmt.Printf("CRITICAL [%s]: %s\n", issue.Path, issue.Message)
			if issue.Context != "" {
				fmt.Printf("  Context: %s\n", issue.Context)
			}
		case converter.SeverityError:
			fmt.Printf("ERROR [%s]: %s\n", issue.Path, issue.Message)
		case converter.SeverityWarning:
			fmt.Printf("WARNING [%s]: %s\n", issue.Path, issue.Message)
		case converter.SeverityInfo:
			fmt.Printf("INFO [%s]: %s\n", issue.Path, issue.Message)
		}
	}

	// Summary
	fmt.Printf("\nSummary: %d critical, %d warnings, %d info\n",
		result.CriticalCount, result.WarningCount, result.InfoCount)
}

// Example_toParseResult demonstrates using ToParseResult() to chain converter
// output with other packages like validator, fixer, or differ.
func Example_toParseResult() {
	// Convert an OAS 2.0 specification to OAS 3.0.3
	convResult, err := converter.ConvertWithOptions(
		converter.WithFilePath("../testdata/petstore-2.0.yaml"),
		converter.WithTargetVersion("3.0.3"),
	)
	if err != nil {
		log.Fatal(err)
	}

	// Convert to ParseResult for use with validator, fixer, differ, etc.
	parseResult := convResult.ToParseResult()

	// The ParseResult can now be used with other packages:
	// - validator.ValidateParsed(*parseResult)
	// - fixer.FixParsed(*parseResult)
	// - differ.DiffParsed(*baseResult, *parseResult)

	fmt.Printf("Source: %s\n", parseResult.SourcePath)
	fmt.Printf("Version: %s\n", parseResult.Version)
	fmt.Printf("Has document: %v\n", parseResult.Document != nil)
	// Output:
	// Source: converter
	// Version: 3.0.3
	// Has document: true
}

// Example_convertParsed demonstrates converting an already-parsed document.
// This is useful when you need to parse once and convert multiple times,
// or when integrating with other oastools packages in a pipeline.
func Example_convertParsed() {
	// First, parse the document using the parser package
	parsed, err := parser.ParseWithOptions(parser.WithFilePath("../testdata/petstore-2.0.yaml"))
	if err != nil {
		log.Fatal(err)
	}

	// Convert using the parsed result (no re-parsing needed)
	result, err := converter.ConvertWithOptions(
		converter.WithParsed(*parsed),
		converter.WithTargetVersion("3.0.3"),
	)
	if err != nil {
		log.Fatal(err)
	}

	fmt.Printf("Converted from %s to %s\n", result.SourceVersion, result.TargetVersion)
	fmt.Printf("Success: %v\n", result.Success)
	// Output:
	// Converted from 2.0 to 3.0.3
	// Success: true
}

// Example_convertParsedWithParseErrors demonstrates the refusal of a source
// document the parser reported errors for. Converting it would describe a
// source the converter could not read in full, so every entry point refuses it,
// including a ParseResult handed over from another package.
func Example_convertParsedWithParseErrors() {
	// An OAS 3.0 operation must have a responses object; this one has none
	spec := `
openapi: 3.0.3
info:
  title: Test API
  version: 1.0.0
paths:
  /a:
    get:
      operationId: getA
`
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	if err != nil {
		log.Fatal(err)
	}

	fmt.Printf("Parse errors: %d\n", len(parsed.Errors))

	_, err = converter.ConvertWithOptions(
		converter.WithParsed(*parsed),
		converter.WithTargetVersion("3.1.0"),
	)
	fmt.Println("Convert:", err)
	// Output:
	// Parse errors: 1
	// Convert: converter: source document has 1 parse error(s), cannot convert
}

// Example_upgradeOAS3 demonstrates upgrading from OAS 3.0 to OAS 3.1.
// This is useful for modernizing specifications to take advantage of newer
// features like webhooks, JSON Schema compatibility, and type arrays.
func Example_upgradeOAS3() {
	// Convert OAS 3.0 specification to OAS 3.1
	result, err := converter.ConvertWithOptions(
		converter.WithFilePath("../testdata/petstore-3.0.yaml"),
		converter.WithTargetVersion("3.1.0"),
	)
	if err != nil {
		log.Fatal(err)
	}

	fmt.Printf("Upgraded from %s to %s\n", result.SourceVersion, result.TargetVersion)
	fmt.Printf("Success: %v\n", result.Success)
	fmt.Printf("Critical issues: %d\n", result.CriticalCount)
	// Output:
	// Upgraded from 3.0.3 to 3.1.0
	// Success: true
	// Critical issues: 0
}

// Example_complexConversion demonstrates converting a complex OAS 2.0 document
// with OAuth2 flows, custom security schemes, and polymorphic schemas to OAS 3.0.
func Example_complexConversion() {
	// Convert a complex OAS 2.0 document with strict mode disabled
	// to allow for lossy conversions (e.g., a "tsv" collectionFormat has no OAS 3.x style)
	result, err := converter.ConvertWithOptions(
		converter.WithFilePath("../testdata/petstore-2.0.yaml"),
		converter.WithTargetVersion("3.0.3"),
		converter.WithStrictMode(false), // Allow lossy conversions
		converter.WithIncludeInfo(true), // Include informational messages
	)

	if err != nil {
		fmt.Println("conversion failed:", err)
		return
	}

	// Review conversion issues to understand the changes
	fmt.Printf("Conversion from %s to %s:\n", result.SourceVersion, result.TargetVersion)
	fmt.Printf("- Critical issues: %d\n", result.CriticalCount)
	fmt.Printf("- Warnings: %d\n", result.WarningCount)
	fmt.Printf("- Info messages: %d\n", result.InfoCount)

	// Important conversions in OAS 2.0 → 3.0:
	// - OAuth2 flows are restructured under components.securitySchemes
	// - `host`, `basePath`, `schemes` → `servers` array with URL templates
	// - `definitions` → `components.schemas`
	// - `consumes`/`produces` → requestBody.content / responses.*.content
	// - Body parameters → requestBody objects

	// Check if conversion was successful despite issues
	if !result.HasCriticalIssues() {
		fmt.Println("\nConversion completed successfully")
	}

	// Output:
	// Conversion from 2.0 to 3.0.3:
	// - Critical issues: 0
	// - Warnings: 0
	// - Info messages: 0
	//
	// Conversion completed successfully
}

// Example_downgradeDropsInfoFields demonstrates inspecting the issues a
// downgrade reports. OAS 3.0 defines neither info.summary nor
// license.identifier, so converting a 3.1 document to 3.0 drops both and
// reports a warning for each, leaving the source document unchanged.
func Example_downgradeDropsInfoFields() {
	spec := `
openapi: 3.1.0
info:
  title: Pet API
  summary: Manage pets
  version: 1.0.0
  license:
    name: Apache 2.0
    identifier: Apache-2.0
paths: {}
`
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	if err != nil {
		log.Fatal(err)
	}

	result, err := converter.ConvertWithOptions(
		converter.WithParsed(*parsed),
		converter.WithTargetVersion("3.0.3"),
	)
	if err != nil {
		log.Fatal(err)
	}

	for _, issue := range result.Issues {
		if issue.Severity == converter.SeverityWarning {
			fmt.Printf("WARNING [%s]: %s\n", issue.Path, issue.Message)
		}
	}

	doc := result.Document.(*parser.OAS3Document)
	fmt.Printf("Converted summary: %q\n", doc.Info.Summary)
	fmt.Printf("Source summary: %q\n", parsed.Document.(*parser.OAS3Document).Info.Summary)
	// Output:
	// WARNING [info.license.identifier]: 'identifier' is OAS 3.1+ only and has no equivalent in OAS 3.0.3; dropped
	// WARNING [info.summary]: 'summary' is OAS 3.1+ only and has no equivalent in OAS 3.0.3; dropped
	// Converted summary: ""
	// Source summary: "Manage pets"
}

// Example_renameIllegalComponentNames demonstrates the rename of an OAS 2.0
// definition whose name OAS 3.x forbids. OAS 2.0 puts no charset constraint on
// definitions keys, while OAS 3.x component names must match
// ^[a-zA-Z0-9._-]+$, so the conversion renames the schema, rewrites every
// $ref to it, and reports a warning for each rename.
func Example_renameIllegalComponentNames() {
	spec := `
swagger: "2.0"
info:
  title: Pet API
  version: 1.0.0
paths: {}
definitions:
  "*Pet":
    type: object
  Owner:
    type: object
    properties:
      pet:
        $ref: "#/definitions/*Pet"
`
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	if err != nil {
		log.Fatal(err)
	}

	result, err := converter.ConvertWithOptions(
		converter.WithParsed(*parsed),
		converter.WithTargetVersion("3.0.3"),
	)
	if err != nil {
		log.Fatal(err)
	}

	for _, issue := range result.Issues {
		if issue.Severity == converter.SeverityWarning {
			fmt.Printf("WARNING [%s]: %s\n", issue.Path, issue.Message)
		}
	}

	doc := result.Document.(*parser.OAS3Document)
	fmt.Println("Owner.pet $ref:", doc.Components.Schemas["Owner"].Properties["pet"].Ref)
	// Output:
	// WARNING [definitions.*Pet]: schema name "*Pet" is not a valid OAS 3.x component name; renamed to "Pet"
	// Owner.pet $ref: #/components/schemas/Pet
}

// Example_upgradeRewritesNullable demonstrates what an OAS 3.0 to 3.1 upgrade
// does with nullable. OAS 3.1 has no nullable keyword, so a schema declaring
// type: string with nullable: true is given type: ["string", "null"], and each
// rewrite is reported at Info severity.
func Example_upgradeRewritesNullable() {
	spec := `
openapi: 3.0.3
info:
  title: Pet API
  version: 1.0.0
paths: {}
components:
  schemas:
    Pet:
      type: object
      properties:
        nickname:
          type: string
          nullable: true
`
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	if err != nil {
		log.Fatal(err)
	}

	result, err := converter.ConvertWithOptions(
		converter.WithParsed(*parsed),
		converter.WithTargetVersion("3.1.0"),
		converter.WithIncludeInfo(true),
	)
	if err != nil {
		log.Fatal(err)
	}

	for _, issue := range result.Issues {
		if issue.Path == "components.schemas.Pet.properties.nickname" {
			fmt.Printf("INFO [%s]: %s\n", issue.Path, issue.Message)
		}
	}

	nickname := result.Document.(*parser.OAS3Document).Components.Schemas["Pet"].Properties["nickname"]
	fmt.Printf("type: %v, nullable: %v\n", nickname.Type, nickname.Nullable)
	// Output:
	// INFO [components.schemas.Pet.properties.nickname]: 'nullable: true' replaced by 'null' in 'type'
	// type: [string null], nullable: false
}

// Example_arraySerialization demonstrates how an OAS 2.0 collectionFormat
// becomes an OAS 3.x style and explode. OAS 2.0 joins a query array with commas
// by default, while OAS 3.x sends one value per element by default, so the
// converter writes the fields that keep the joining the source had. "tsv" has
// no OAS 3.x equivalent and is reported.
func Example_arraySerialization() {
	spec := `
swagger: "2.0"
info:
  title: Pet API
  version: 1.0.0
paths:
  /pets:
    get:
      parameters:
        - name: tags
          in: query
          type: array
          items:
            type: string
        - name: ids
          in: query
          type: array
          collectionFormat: pipes
          items:
            type: integer
        - name: colors
          in: query
          type: array
          collectionFormat: multi
          items:
            type: string
        - name: sizes
          in: query
          type: array
          collectionFormat: tsv
          items:
            type: string
      responses:
        "200":
          description: OK
`
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	if err != nil {
		log.Fatal(err)
	}

	result, err := converter.ConvertWithOptions(
		converter.WithParsed(*parsed),
		converter.WithTargetVersion("3.0.3"),
	)
	if err != nil {
		log.Fatal(err)
	}

	for _, issue := range result.Issues {
		if issue.Severity == converter.SeverityWarning {
			fmt.Printf("WARNING [%s]: %s\n", issue.Path, issue.Message)
		}
	}

	doc := result.Document.(*parser.OAS3Document)
	for _, p := range doc.Paths["/pets"].Get.Parameters {
		explode := "unset"
		if p.Explode != nil {
			explode = fmt.Sprint(*p.Explode)
		}
		fmt.Printf("%s: style=%q explode=%s\n", p.Name, p.Style, explode)
	}
	// Output:
	// WARNING [paths./pets.get.parameters[3]]: Parameter uses collectionFormat 'tsv', which OAS 3.x cannot express here
	// tags: style="form" explode=false
	// ids: style="pipeDelimited" explode=false
	// colors: style="" explode=unset
	// sizes: style="form" explode=false
}

// Example_downgradeInlinesParameterSchema demonstrates converting a
// parameter schema to OAS 2.0, where a parameter outside the body declares its
// type inline and cannot hold a $ref. The converter follows the $ref to the
// component schema and writes its keywords onto the parameter.
func Example_downgradeInlinesParameterSchema() {
	spec := `
openapi: 3.0.3
info:
  title: Pet API
  version: 1.0.0
paths:
  /pets:
    get:
      parameters:
        - name: status
          in: query
          schema:
            $ref: "#/components/schemas/Status"
      responses:
        "200":
          description: OK
components:
  schemas:
    Status:
      type: string
      enum: [available, sold]
`
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	if err != nil {
		log.Fatal(err)
	}

	result, err := converter.ConvertWithOptions(
		converter.WithParsed(*parsed),
		converter.WithTargetVersion("2.0"),
	)
	if err != nil {
		log.Fatal(err)
	}

	status := result.Document.(*parser.OAS2Document).Paths["/pets"].Get.Parameters[0]
	fmt.Printf("type: %s, enum: %v, has schema: %v\n", status.Type, status.Enum, status.Schema != nil)
	fmt.Println("critical issues:", result.CriticalCount)
	// Output:
	// type: string, enum: [available sold], has schema: false
	// critical issues: 0
}

// ExampleWithApplyExtensionsBesideRef demonstrates converting an x-nullable that
// an OAS 2.0 document writes beside a $ref, as go-swagger does. OAS 2.0 ignores
// every keyword beside a $ref, so by default the extension is left as written,
// with a warning. With the option it applies, and null is admitted in OAS 3.1.
func ExampleWithApplyExtensionsBesideRef() {
	spec := `
swagger: "2.0"
info:
  title: Pet API
  version: 1.0.0
paths: {}
definitions:
  Owner:
    type: object
  Pet:
    type: object
    properties:
      owner:
        $ref: '#/definitions/Owner'
        x-nullable: true
`
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	if err != nil {
		log.Fatal(err)
	}

	for _, apply := range []bool{false, true} {
		result, err := converter.ConvertWithOptions(
			converter.WithParsed(*parsed),
			converter.WithTargetVersion("3.1.0"),
			converter.WithApplyExtensionsBesideRef(apply),
		)
		if err != nil {
			log.Fatal(err)
		}

		owner := result.Document.(*parser.OAS3Document).Components.Schemas["Pet"].Properties["owner"]
		out, err := (&parser.ParseResult{Document: owner}).MarshalOrderedYAML()
		if err != nil {
			log.Fatal(err)
		}
		fmt.Printf("apply: %v, warnings: %d\n%s", apply, result.WarningCount, out)
	}
	// Output:
	// apply: false, warnings: 1
	// $ref: '#/components/schemas/Owner'
	// x-nullable: true
	// apply: true, warnings: 0
	// anyOf:
	//     - $ref: '#/components/schemas/Owner'
	//     - type: "null"
}
