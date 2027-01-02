package fixer_test

import (
	"fmt"
	"log"

	"github.com/erraggy/oastools/fixer"
	"github.com/erraggy/oastools/parser"
)

// Example demonstrates basic usage of the fixer package.
func Example() {
	// Parse a spec with missing path parameters
	spec := `
openapi: 3.0.0
info:
  title: Test API
  version: 1.0.0
paths:
  /users/{userId}:
    get:
      operationId: getUser
      responses:
        '200':
          description: Success
`
	p := parser.New()
	parseResult, err := p.ParseBytes([]byte(spec))
	if err != nil {
		log.Fatal(err)
	}

	// Fix the specification
	f := fixer.New()
	result, err := f.FixParsed(*parseResult)
	if err != nil {
		log.Fatal(err)
	}

	fmt.Printf("Applied %d fix(es)\n", result.FixCount)
	for _, fix := range result.Fixes {
		fmt.Printf("  %s: %s\n", fix.Type, fix.Description)
	}

	// Output:
	// Applied 1 fix(es)
	//   missing-path-parameter: Added missing path parameter 'userId' (type: string)
}

// ExampleFixWithOptions demonstrates using functional options.
func ExampleFixWithOptions() {
	spec := `
openapi: 3.0.0
info:
  title: Test API
  version: 1.0.0
paths:
  /projects/{projectId}:
    get:
      operationId: getProject
      responses:
        '200':
          description: Success
`
	p := parser.New()
	parseResult, err := p.ParseBytes([]byte(spec))
	if err != nil {
		log.Fatal(err)
	}

	// Fix using functional options with type inference
	result, err := fixer.FixWithOptions(
		fixer.WithParsed(*parseResult),
		fixer.WithInferTypes(true),
	)
	if err != nil {
		log.Fatal(err)
	}

	fmt.Printf("Applied %d fix(es)\n", result.FixCount)
	for _, fix := range result.Fixes {
		fmt.Printf("  %s: %s\n", fix.Type, fix.Description)
	}

	// Output:
	// Applied 1 fix(es)
	//   missing-path-parameter: Added missing path parameter 'projectId' (type: integer)
}

// ExampleFixer_InferTypes demonstrates type inference from naming conventions.
func ExampleFixer_InferTypes() {
	spec := `
openapi: 3.0.0
info:
  title: Test API
  version: 1.0.0
paths:
  /users/{userId}/docs/{documentUuid}:
    get:
      operationId: getDocument
      responses:
        '200':
          description: Success
`
	p := parser.New()
	parseResult, err := p.ParseBytes([]byte(spec))
	if err != nil {
		log.Fatal(err)
	}

	// Create fixer with type inference enabled
	f := fixer.New()
	f.InferTypes = true

	result, err := f.FixParsed(*parseResult)
	if err != nil {
		log.Fatal(err)
	}

	fmt.Printf("Fixes:\n")
	for _, fix := range result.Fixes {
		fmt.Printf("  %s\n", fix.Description)
	}

	// Output:
	// Fixes:
	//   Added missing path parameter 'documentUuid' (type: string, format: uuid)
	//   Added missing path parameter 'userId' (type: integer)
}

// Example_swagger20 demonstrates fixing an OAS 2.0 (Swagger) specification.
func Example_swagger20() {
	spec := `
swagger: "2.0"
info:
  title: Test API
  version: 1.0.0
paths:
  /pets/{petId}:
    get:
      operationId: getPet
      responses:
        '200':
          description: Success
`
	p := parser.New()
	parseResult, err := p.ParseBytes([]byte(spec))
	if err != nil {
		log.Fatal(err)
	}

	f := fixer.New()
	result, err := f.FixParsed(*parseResult)
	if err != nil {
		log.Fatal(err)
	}

	fmt.Printf("OAS Version: %s\n", result.SourceVersion)
	fmt.Printf("Fixes: %d\n", result.FixCount)

	// Output:
	// OAS Version: 2.0
	// Fixes: 1
}

// Example_pathParameterNotRequired demonstrates setting required: true on a
// path parameter that omits it. The spec permits no other value, so this fix
// is enabled by default alongside missing path parameters.
func Example_pathParameterNotRequired() {
	// A spec whose path parameter is declared but omits required: true
	spec := `
openapi: 3.0.0
info:
  title: Test API
  version: 1.0.0
paths:
  /users/{userId}:
    get:
      operationId: getUser
      parameters:
        - name: userId
          in: path
          schema:
            type: string
      responses:
        '200':
          description: Success
`
	p := parser.New()
	parseResult, err := p.ParseBytes([]byte(spec))
	if err != nil {
		log.Fatal(err)
	}

	// No WithEnabledFixes needed: this fix is on by default
	result, err := fixer.FixWithOptions(
		fixer.WithParsed(*parseResult),
	)
	if err != nil {
		log.Fatal(err)
	}

	fmt.Printf("Applied %d fix(es)\n", result.FixCount)
	for _, fix := range result.Fixes {
		fmt.Printf("  %s: %s\n", fix.Type, fix.Description)
	}

	// Output:
	// Applied 1 fix(es)
	//   path-parameter-not-required: Set required: true on path parameter 'userId'
}

// ExampleDefaultEnabledFixes demonstrates the fix types a Fixer applies when
// the caller enables none explicitly.
func ExampleDefaultEnabledFixes() {
	// Two repair a path parameter defect with only one valid outcome, and one
	// gives nullable, which OAS 3.1 removed, its OAS 3.1 spelling. Every other
	// fix type renames, removes, expands or invents content, so it stays opt-in.
	fmt.Println("Enabled by default:")
	for _, fixType := range fixer.DefaultEnabledFixes() {
		fmt.Printf("  %s\n", fixType)
	}

	// Output:
	// Enabled by default:
	//   missing-path-parameter
	//   path-parameter-not-required
	//   nullable-replaced
}

// ExampleFixResult_HasFixes demonstrates checking if fixes were applied.
func ExampleFixResult_HasFixes() {
	// A spec with no issues needs no fixes
	spec := `
openapi: 3.0.0
info:
  title: Test API
  version: 1.0.0
paths:
  /users/{userId}:
    get:
      operationId: getUser
      parameters:
        - name: userId
          in: path
          required: true
          schema:
            type: string
      responses:
        '200':
          description: Success
`
	p := parser.New()
	parseResult, err := p.ParseBytes([]byte(spec))
	if err != nil {
		log.Fatal(err)
	}

	f := fixer.New()
	result, err := f.FixParsed(*parseResult)
	if err != nil {
		log.Fatal(err)
	}

	if result.HasFixes() {
		fmt.Printf("Applied %d fixes\n", result.FixCount)
	} else {
		fmt.Println("No fixes needed")
	}

	// Output:
	// No fixes needed
}

// ExampleFixResult_HasParseErrors demonstrates telling a document that fixing
// left in good shape from one that still has problems no fix covers. Applying a
// fix is not evidence the document came out clean: here /a/{id} declares no
// parameter for its path template, which the fixer adds, while /b is missing the
// responses object nothing fixes.
func ExampleFixResult_HasParseErrors() {
	spec := `
openapi: 3.0.3
info:
  title: Test API
  version: 1.0.0
paths:
  /a/{id}:
    get:
      operationId: getA
      responses:
        '200':
          description: Success
  /b:
    get:
      operationId: getB
`
	p := parser.New()
	parseResult, err := p.ParseBytes([]byte(spec))
	if err != nil {
		log.Fatal(err)
	}

	result, err := fixer.FixWithOptions(fixer.WithParsed(*parseResult))
	if err != nil {
		log.Fatal(err)
	}

	// The two signals are independent: fixes applied, errors remaining.
	fmt.Printf("Applied %d fix(es)\n", result.FixCount)
	fmt.Printf("Problems no fix covers: %d\n", len(result.ParseErrors))

	// ToParseResult carries those errors through, so packages that refuse a
	// document with parse errors still refuse it after fixing.
	if result.HasParseErrors() {
		fmt.Println("Not safe to convert")
	}

	// Output:
	// Applied 1 fix(es)
	// Problems no fix covers: 1
	// Not safe to convert
}

// ExampleFixWithOptions_genericNaming demonstrates fixing schemas with invalid names
// like generic type parameters (e.g., Response[User]).
func ExampleFixWithOptions_genericNaming() {
	// A spec with generic-style schema names that need fixing
	spec := `
openapi: 3.0.0
info:
  title: Test API
  version: 1.0.0
paths:
  /users:
    get:
      operationId: listUsers
      responses:
        '200':
          description: Success
          content:
            application/json:
              schema:
                $ref: '#/components/schemas/Response[User]'
components:
  schemas:
    Response[User]:
      type: object
      properties:
        data:
          $ref: '#/components/schemas/User'
    User:
      type: object
      properties:
        id:
          type: integer
`
	p := parser.New()
	parseResult, err := p.ParseBytes([]byte(spec))
	if err != nil {
		log.Fatal(err)
	}

	// Fix using the "Of" naming strategy: Response[User] -> ResponseOfUser
	result, err := fixer.FixWithOptions(
		fixer.WithParsed(*parseResult),
		fixer.WithEnabledFixes(fixer.FixTypeRenamedGenericSchema),
		fixer.WithGenericNaming(fixer.GenericNamingOf),
	)
	if err != nil {
		log.Fatal(err)
	}

	fmt.Printf("Applied %d fix(es)\n", result.FixCount)
	for _, fix := range result.Fixes {
		if fix.Type == fixer.FixTypeRenamedGenericSchema {
			fmt.Printf("  %s -> %s\n", fix.Before, fix.After)
		}
	}

	// Output:
	// Applied 1 fix(es)
	//   Response[User] -> ResponseOfUser
}

// ExampleWithGenericNamingConfig demonstrates fine-grained control over
// generic type name transformations.
func ExampleWithGenericNamingConfig() {
	spec := `
openapi: 3.0.0
info:
  title: Test API
  version: 1.0.0
paths:
  /items:
    get:
      operationId: listItems
      responses:
        '200':
          description: Success
          content:
            application/json:
              schema:
                $ref: '#/components/schemas/Map[string,Item]'
components:
  schemas:
    Map[string,Item]:
      type: object
    Item:
      type: object
`
	p := parser.New()
	parseResult, err := p.ParseBytes([]byte(spec))
	if err != nil {
		log.Fatal(err)
	}

	// Configure custom naming with underscore strategy
	config := fixer.GenericNamingConfig{
		Strategy:       fixer.GenericNamingUnderscore,
		Separator:      "_",
		ParamSeparator: "_",
		PreserveCasing: false, // Convert to PascalCase
	}

	result, err := fixer.FixWithOptions(
		fixer.WithParsed(*parseResult),
		fixer.WithEnabledFixes(fixer.FixTypeRenamedGenericSchema),
		fixer.WithGenericNamingConfig(config),
	)
	if err != nil {
		log.Fatal(err)
	}

	for _, fix := range result.Fixes {
		if fix.Type == fixer.FixTypeRenamedGenericSchema {
			fmt.Printf("Renamed: %s -> %s\n", fix.Before, fix.After)
		}
	}

	// Output:
	// Renamed: Map[string,Item] -> Map_String_Item_
}

// ExampleWithEnabledFixes demonstrates selectively enabling specific fix types.
func ExampleWithEnabledFixes() {
	// A spec with both missing parameters and invalid schema names
	spec := `
openapi: 3.0.0
info:
  title: Test API
  version: 1.0.0
paths:
  /users/{userId}:
    get:
      operationId: getUser
      responses:
        '200':
          description: Success
          content:
            application/json:
              schema:
                $ref: '#/components/schemas/Response[User]'
components:
  schemas:
    Response[User]:
      type: object
    User:
      type: object
`
	p := parser.New()
	parseResult, err := p.ParseBytes([]byte(spec))
	if err != nil {
		log.Fatal(err)
	}

	// Only fix missing path parameters, ignore invalid schema names
	result, err := fixer.FixWithOptions(
		fixer.WithParsed(*parseResult),
		fixer.WithEnabledFixes(fixer.FixTypeMissingPathParameter),
	)
	if err != nil {
		log.Fatal(err)
	}

	fmt.Printf("Applied %d fix(es)\n", result.FixCount)
	for _, fix := range result.Fixes {
		fmt.Printf("  Type: %s\n", fix.Type)
	}

	// Output:
	// Applied 1 fix(es)
	//   Type: missing-path-parameter
}

// ExampleWithDryRun demonstrates previewing fixes without applying them.
func ExampleWithDryRun() {
	spec := `
openapi: 3.0.0
info:
  title: Test API
  version: 1.0.0
paths:
  /users/{userId}:
    get:
      operationId: getUser
      responses:
        '200':
          description: Success
`
	p := parser.New()
	parseResult, err := p.ParseBytes([]byte(spec))
	if err != nil {
		log.Fatal(err)
	}

	// Preview what fixes would be applied
	result, err := fixer.FixWithOptions(
		fixer.WithParsed(*parseResult),
		fixer.WithDryRun(true),
	)
	if err != nil {
		log.Fatal(err)
	}

	fmt.Printf("Would apply %d fix(es):\n", result.FixCount)
	for _, fix := range result.Fixes {
		fmt.Printf("  %s: %s\n", fix.Type, fix.Description)
	}

	// Output:
	// Would apply 1 fix(es):
	//   missing-path-parameter: Added missing path parameter 'userId' (type: string)
}

// Example_pruneUnusedSchemas demonstrates removing schemas that are not referenced.
func Example_pruneUnusedSchemas() {
	// A spec with an orphaned schema (UnusedModel is never referenced)
	spec := `
openapi: 3.0.0
info:
  title: Test API
  version: 1.0.0
paths:
  /users:
    get:
      operationId: listUsers
      responses:
        '200':
          description: Success
          content:
            application/json:
              schema:
                $ref: '#/components/schemas/User'
components:
  schemas:
    User:
      type: object
      properties:
        id:
          type: integer
    UnusedModel:
      type: object
      properties:
        name:
          type: string
`
	p := parser.New()
	parseResult, err := p.ParseBytes([]byte(spec))
	if err != nil {
		log.Fatal(err)
	}

	// Enable only the pruning fix
	result, err := fixer.FixWithOptions(
		fixer.WithParsed(*parseResult),
		fixer.WithEnabledFixes(fixer.FixTypePrunedUnusedSchema),
	)
	if err != nil {
		log.Fatal(err)
	}

	fmt.Printf("Pruned %d unused schema(s)\n", result.FixCount)
	for _, fix := range result.Fixes {
		fmt.Printf("  Removed: %s\n", fix.Before)
	}

	// Output:
	// Pruned 1 unused schema(s)
	//   Removed: UnusedModel
}

// Example_pruneEmptyPaths demonstrates removing path items with no operations.
func Example_pruneEmptyPaths() {
	// A spec with an empty path item (no HTTP methods defined)
	spec := `
openapi: 3.0.0
info:
  title: Test API
  version: 1.0.0
paths:
  /users:
    get:
      operationId: listUsers
      responses:
        '200':
          description: Success
  /empty:
    parameters:
      - name: version
        in: query
        schema:
          type: string
`
	p := parser.New()
	parseResult, err := p.ParseBytes([]byte(spec))
	if err != nil {
		log.Fatal(err)
	}

	// Enable only empty path pruning
	result, err := fixer.FixWithOptions(
		fixer.WithParsed(*parseResult),
		fixer.WithEnabledFixes(fixer.FixTypePrunedEmptyPath),
	)
	if err != nil {
		log.Fatal(err)
	}

	fmt.Printf("Pruned %d empty path(s)\n", result.FixCount)
	for _, fix := range result.Fixes {
		fmt.Printf("  Removed: %s\n", fix.Path)
	}

	// Output:
	// Pruned 1 empty path(s)
	//   Removed: paths./empty
}

// ExampleParseGenericNamingStrategy demonstrates parsing strategy names from strings.
func ExampleParseGenericNamingStrategy() {
	strategies := []string{"of", "for", "underscore", "flattened", "dot"}

	for _, s := range strategies {
		strategy, err := fixer.ParseGenericNamingStrategy(s)
		if err != nil {
			log.Fatal(err)
		}
		fmt.Printf("%s -> %s\n", s, strategy)
	}

	// Output:
	// of -> of
	// for -> for
	// underscore -> underscore
	// flattened -> flattened
	// dot -> dot
}

// ExampleGenericNamingStrategy demonstrates the available naming strategies.
func ExampleGenericNamingStrategy() {
	// Show all available strategies
	strategies := []fixer.GenericNamingStrategy{
		fixer.GenericNamingUnderscore,
		fixer.GenericNamingOf,
		fixer.GenericNamingFor,
		fixer.GenericNamingFlattened,
		fixer.GenericNamingDot,
	}

	fmt.Println("Available strategies:")
	for _, s := range strategies {
		fmt.Printf("  %s\n", s)
	}

	// Output:
	// Available strategies:
	//   underscore
	//   of
	//   for
	//   flattened
	//   dot
}

// Example_csvEnumExpansion demonstrates fixing CSV-formatted enum values.
// Some tools incorrectly represent integer/number enums as comma-separated strings
// (e.g., "1,2,3" instead of [1, 2, 3]). This fix expands them to proper arrays.
func Example_csvEnumExpansion() {
	// A spec with CSV enum values (common mistake in generated specs)
	spec := `
openapi: 3.0.0
info:
  title: Test API
  version: 1.0.0
paths:
  /items:
    get:
      operationId: getItems
      parameters:
        - name: status
          in: query
          schema:
            type: integer
            enum:
              - "1,2,3"
      responses:
        '200':
          description: Success
`
	p := parser.New()
	parseResult, err := p.ParseBytes([]byte(spec))
	if err != nil {
		log.Fatal(err)
	}

	// Enable the CSV enum expansion fix (not enabled by default)
	result, err := fixer.FixWithOptions(
		fixer.WithParsed(*parseResult),
		fixer.WithEnabledFixes(fixer.FixTypeEnumCSVExpanded),
	)
	if err != nil {
		log.Fatal(err)
	}

	fmt.Printf("Applied %d fix(es)\n", result.FixCount)
	for _, fix := range result.Fixes {
		fmt.Printf("  %s: %s\n", fix.Type, fix.Description)
	}

	// Output:
	// Applied 1 fix(es)
	//   enum-csv-expanded: expanded CSV enum string to 3 individual values
}

// Example_duplicateOperationId demonstrates fixing duplicate operationId values.
// When multiple operations share the same operationId, subsequent occurrences
// are renamed using a configurable template.
func Example_duplicateOperationId() {
	// A spec with duplicate operationIds
	spec := `
openapi: 3.0.0
info:
  title: Test API
  version: 1.0.0
paths:
  /users:
    get:
      operationId: getResource
      responses:
        '200':
          description: Success
  /posts:
    get:
      operationId: getResource
      responses:
        '200':
          description: Success
  /comments:
    get:
      operationId: getResource
      responses:
        '200':
          description: Success
`
	p := parser.New()
	parseResult, err := p.ParseBytes([]byte(spec))
	if err != nil {
		log.Fatal(err)
	}

	// Enable duplicate operationId fixing (not enabled by default)
	result, err := fixer.FixWithOptions(
		fixer.WithParsed(*parseResult),
		fixer.WithEnabledFixes(fixer.FixTypeDuplicateOperationId),
	)
	if err != nil {
		log.Fatal(err)
	}

	fmt.Printf("Applied %d fix(es)\n", result.FixCount)
	for _, fix := range result.Fixes {
		fmt.Printf("  %s -> %s\n", fix.Before, fix.After)
	}

	// Output:
	// Applied 2 fix(es)
	//   getResource -> getResource2
	//   getResource -> getResource3
}

// Example_duplicateOperationIdCustomTemplate demonstrates using a custom
// template for renaming duplicate operationId values.
func Example_duplicateOperationIdCustomTemplate() {
	// A spec with duplicate operationIds
	spec := `
openapi: 3.0.0
info:
  title: Test API
  version: 1.0.0
paths:
  /posts:
    get:
      operationId: list
      tags:
        - posts
      responses:
        '200':
          description: Success
  /users:
    get:
      operationId: list
      tags:
        - users
      responses:
        '200':
          description: Success
`
	p := parser.New()
	parseResult, err := p.ParseBytes([]byte(spec))
	if err != nil {
		log.Fatal(err)
	}

	// Use a custom template that incorporates the tag name
	// Template placeholders: {operationId}, {method}, {path}, {tag}, {tags}, {n}
	// Modifiers: :pascal, :camel, :snake, :kebab, :upper, :lower
	result, err := fixer.FixWithOptions(
		fixer.WithParsed(*parseResult),
		fixer.WithEnabledFixes(fixer.FixTypeDuplicateOperationId),
		fixer.WithOperationIdNamingConfig(fixer.OperationIdNamingConfig{
			Template: "{tag:pascal}{operationId:pascal}",
		}),
	)
	if err != nil {
		log.Fatal(err)
	}

	fmt.Printf("Applied %d fix(es)\n", result.FixCount)
	for _, fix := range result.Fixes {
		fmt.Printf("  %s -> %s\n", fix.Before, fix.After)
	}

	// Output:
	// Applied 1 fix(es)
	//   list -> UsersList
}

// Example_toParseResult demonstrates using ToParseResult() to chain fixer
// output with other packages like validator, converter, or differ.
func Example_toParseResult() {
	// Fix a spec with missing path parameters
	spec := `
openapi: 3.0.0
info:
  title: Test API
  version: 1.0.0
paths:
  /users/{userId}:
    get:
      operationId: getUser
      responses:
        '200':
          description: Success
`
	parseResult, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	if err != nil {
		log.Fatal(err)
	}

	fixResult, err := fixer.FixWithOptions(
		fixer.WithParsed(*parseResult),
	)
	if err != nil {
		log.Fatal(err)
	}

	// Convert to ParseResult for use with validator, converter, differ, etc.
	result := fixResult.ToParseResult()

	// The ParseResult can now be used with other packages:
	// - validator.ValidateParsed(*result)
	// - converter.ConvertParsed(*result, "3.1.0")
	// - differ.DiffParsed(*baseResult, *result)

	// SourcePath comes from the original parse (defaults to "ParseBytes.yaml" for bytes)
	fmt.Printf("Has source: %v\n", result.SourcePath != "")
	fmt.Printf("Version: %s\n", result.Version)
	fmt.Printf("Has document: %v\n", result.Document != nil)
	fmt.Printf("Fixes applied: %d\n", fixResult.FixCount)
	// Output:
	// Has source: true
	// Version: 3.0.0
	// Has document: true
	// Fixes applied: 1
}

// Example_stubMissingRefs demonstrates creating stub definitions for
// unresolved local $ref pointers. This is useful when tools generate
// refs to schemas that don't exist (e.g., from Go any types).
func Example_stubMissingRefs() {
	// A spec with references to schemas that don't exist
	spec := `
openapi: 3.0.0
info:
  title: Test API
  version: 1.0.0
paths:
  /items:
    get:
      operationId: listItems
      responses:
        '200':
          description: Success
          content:
            application/json:
              schema:
                $ref: '#/components/schemas/ItemList'
        '404':
          $ref: '#/components/responses/NotFound'
components:
  schemas: {}
`
	p := parser.New()
	parseResult, err := p.ParseBytes([]byte(spec))
	if err != nil {
		log.Fatal(err)
	}

	// Enable the stub-missing-refs fixer
	result, err := fixer.FixWithOptions(
		fixer.WithParsed(*parseResult),
		fixer.WithEnabledFixes(fixer.FixTypeStubMissingRef),
	)
	if err != nil {
		log.Fatal(err)
	}

	fmt.Printf("Created %d stub(s)\n", result.FixCount)
	for _, fix := range result.Fixes {
		fmt.Printf("  %s: %s\n", fix.Path, fix.Description)
	}

	// Output:
	// Created 2 stub(s)
	//   components.schemas.ItemList: Created stub schema for missing reference #/components/schemas/ItemList
	//   components.responses.NotFound: Created stub response for missing reference #/components/responses/NotFound
}

// Example_stubMissingRefsCustomDescription demonstrates customizing the
// description for stub responses created by the stub-missing-refs fixer.
func Example_stubMissingRefsCustomDescription() {
	// A spec with a missing response reference
	spec := `
openapi: 3.0.0
info:
  title: Test API
  version: 1.0.0
paths:
  /items:
    get:
      operationId: listItems
      responses:
        '500':
          $ref: '#/components/responses/InternalError'
`
	p := parser.New()
	parseResult, err := p.ParseBytes([]byte(spec))
	if err != nil {
		log.Fatal(err)
	}

	// Use a custom description for stub responses
	result, err := fixer.FixWithOptions(
		fixer.WithParsed(*parseResult),
		fixer.WithEnabledFixes(fixer.FixTypeStubMissingRef),
		fixer.WithStubResponseDescription("TODO: Define this response"),
	)
	if err != nil {
		log.Fatal(err)
	}

	fmt.Printf("Created %d stub(s)\n", result.FixCount)

	// Output:
	// Created 1 stub(s)
}

// ExampleWithMutableInput demonstrates skipping the defensive copy when
// the caller owns the input document. This is useful for chaining multiple
// fixer passes or when memory efficiency is critical.
func ExampleWithMutableInput() {
	// A spec with missing path parameters
	spec := `
openapi: 3.0.0
info:
  title: Test API
  version: 1.0.0
paths:
  /users/{userId}:
    get:
      operationId: getUser
      responses:
        '200':
          description: Success
`
	p := parser.New()
	parseResult, err := p.ParseBytes([]byte(spec))
	if err != nil {
		log.Fatal(err)
	}

	// When you own the document and want to avoid the defensive copy:
	// - You've already copied the document for your own mutations
	// - You're chaining multiple fixer passes
	// - Memory efficiency is critical for large specs
	//
	// WARNING: The original document will be mutated!
	result, err := fixer.FixWithOptions(
		fixer.WithParsed(*parseResult),
		fixer.WithMutableInput(true), // Skip internal copy
	)
	if err != nil {
		log.Fatal(err)
	}

	fmt.Printf("Applied %d fix(es)\n", result.FixCount)

	// Output:
	// Applied 1 fix(es)
}

// Example_chainingFixerPasses demonstrates chaining multiple fixer passes
// efficiently using WithMutableInput.
func Example_chainingFixerPasses() {
	// A spec with both missing parameters and unused schemas
	spec := `
openapi: 3.0.0
info:
  title: Test API
  version: 1.0.0
paths:
  /users/{userId}:
    get:
      operationId: getUser
      responses:
        '200':
          description: Success
          content:
            application/json:
              schema:
                $ref: '#/components/schemas/User'
components:
  schemas:
    User:
      type: object
      properties:
        id:
          type: integer
    UnusedSchema:
      type: object
`
	p := parser.New()
	parseResult, err := p.ParseBytes([]byte(spec))
	if err != nil {
		log.Fatal(err)
	}

	// First pass: add missing path parameters
	pass1, err := fixer.FixWithOptions(
		fixer.WithParsed(*parseResult),
		fixer.WithEnabledFixes(fixer.FixTypeMissingPathParameter),
	)
	if err != nil {
		log.Fatal(err)
	}

	// Second pass: prune unused schemas
	// pass1 is already a fresh copy we own, so use MutableInput to skip another copy
	pass2, err := fixer.FixWithOptions(
		fixer.WithParsed(*pass1.ToParseResult()),
		fixer.WithMutableInput(true), // Skip copy - we own pass1's document
		fixer.WithEnabledFixes(fixer.FixTypePrunedUnusedSchema),
	)
	if err != nil {
		log.Fatal(err)
	}

	fmt.Printf("Pass 1: %d fix(es), Pass 2: %d fix(es)\n", pass1.FixCount, pass2.FixCount)

	// Output:
	// Pass 1: 1 fix(es), Pass 2: 1 fix(es)
}

// ExampleWithDryRun_document demonstrates what a dry run leaves alone. It lists
// the fixes a real run makes, missing reference stubs included, and the document
// it was given stays as it was, with WithMutableInput as well.
func ExampleWithDryRun_document() {
	// The path parameter is not declared, and no schema is named Pet.
	spec := `
openapi: 3.0.3
info:
  title: Pet API
  version: 1.0.0
paths:
  /pets/{petId}:
    get:
      operationId: getPet
      responses:
        '200':
          description: Success
          content:
            application/json:
              schema:
                $ref: '#/components/schemas/Pet'
`
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	if err != nil {
		log.Fatal(err)
	}
	doc, ok := parsed.OAS3Document()
	if !ok {
		log.Fatal("expected OAS3 document")
	}

	for _, dryRun := range []bool{true, false} {
		result, err := fixer.FixWithOptions(
			fixer.WithParsed(*parsed),
			fixer.WithEnabledFixes(
				fixer.FixTypeStubMissingRef,
				fixer.FixTypeMissingPathParameter,
			),
			fixer.WithMutableInput(true),
			fixer.WithDryRun(dryRun),
		)
		if err != nil {
			log.Fatal(err)
		}
		fmt.Printf("dry run %t: %d fixes\n", dryRun, result.FixCount)
		for _, fix := range result.Fixes {
			fmt.Printf("  %s\n", fix.Type)
		}
		fmt.Printf("  result holds the input: %t\n", result.Document == doc)
		fmt.Printf("  parameters in the input: %d\n", len(doc.Paths["/pets/{petId}"].Get.Parameters))
	}

	// Output:
	// dry run true: 2 fixes
	//   stub-missing-ref
	//   missing-path-parameter
	//   result holds the input: true
	//   parameters in the input: 0
	// dry run false: 2 fixes
	//   stub-missing-ref
	//   missing-path-parameter
	//   result holds the input: true
	//   parameters in the input: 1
}
