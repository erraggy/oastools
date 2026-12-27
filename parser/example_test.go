package parser_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/erraggy/oastools/parser"
)

// Example demonstrates basic usage of the parser to parse an OpenAPI specification file.
func Example() {
	p := parser.New()
	result, err := p.Parse("../testdata/petstore-3.0.yaml")
	if err != nil {
		log.Fatalf("failed to parse: %v", err)
	}
	fmt.Printf("Version: %s\n", result.Version)
	fmt.Printf("Has errors: %v\n", len(result.Errors) > 0)
	// Output:
	// Version: 3.0.3
	// Has errors: false
}

// Example_functionalOptions demonstrates parsing using functional options.
func Example_functionalOptions() {
	result, err := parser.ParseWithOptions(
		parser.WithFilePath("../testdata/petstore-3.0.yaml"),
		parser.WithValidateStructure(true),
		parser.WithResolveRefs(false),
	)
	if err != nil {
		log.Fatalf("failed to parse: %v", err)
	}
	fmt.Printf("Version: %s\n", result.Version)
	fmt.Printf("Format: %s\n", result.SourceFormat)
	// Output:
	// Version: 3.0.3
	// Format: yaml
}

// Example_parseWithRefs demonstrates parsing with external reference resolution enabled.
func Example_parseWithRefs() {
	p := parser.New()
	p.ResolveRefs = true
	result, err := p.Parse("../testdata/with-external-refs.yaml")
	if err != nil {
		log.Fatalf("failed to parse: %v", err)
	}
	fmt.Printf("Version: %s\n", result.Version)
	fmt.Printf("Has warnings: %v\n", len(result.Warnings) > 0)
	// Output:
	// Version: 3.0.3
	// Has warnings: false
}

// Example_parseWithHTTPRefs demonstrates parsing with HTTP/HTTPS $ref resolution.
// This is useful for specifications that reference external schemas via URLs.
// HTTP resolution is opt-in for security (prevents SSRF attacks).
func Example_parseWithHTTPRefs() {
	// Enable HTTP reference resolution (opt-in for security)
	result, err := parser.ParseWithOptions(
		parser.WithFilePath("spec-with-http-refs.yaml"),
		parser.WithResolveRefs(true),
		parser.WithResolveHTTPRefs(true), // Enable HTTP $ref resolution
		// parser.WithInsecureSkipVerify(true), // For self-signed certs (dev only)
	)
	if err != nil {
		log.Fatalf("failed to parse: %v", err)
	}

	fmt.Printf("Version: %s\n", result.Version)
	fmt.Printf("Errors: %d\n", len(result.Errors))

	// HTTP responses are cached, size-limited, and protected against circular refs
}

// Example_parseFromURL demonstrates parsing a specification directly from a URL.
func Example_parseFromURL() {
	result, err := parser.ParseWithOptions(
		parser.WithFilePath("https://petstore.swagger.io/v2/swagger.json"),
		parser.WithValidateStructure(true),
	)
	if err != nil {
		log.Fatalf("failed to parse: %v", err)
	}

	fmt.Printf("Version: %s\n", result.Version)
	fmt.Printf("Format: %s\n", result.SourceFormat)
}

// Example_reusableParser demonstrates creating a reusable parser instance
// for processing multiple files with the same configuration.
func Example_reusableParser() {
	// Configure parser once
	p := parser.New()
	p.ResolveRefs = true
	p.ValidateStructure = true
	p.ResolveHTTPRefs = false // Keep HTTP refs disabled for security

	// Parse multiple files with same config
	files := []string{
		"../testdata/petstore-3.0.yaml",
		"../testdata/petstore-2.0.yaml",
	}

	for _, file := range files {
		result, err := p.Parse(file)
		if err != nil {
			log.Printf("Error parsing %s: %v", file, err)
			continue
		}
		fmt.Printf("%s: version=%s, errors=%d\n",
			file, result.Version, len(result.Errors))
	}
}

// Example_deepCopy demonstrates using DeepCopy to create independent copies
// of parsed documents. This is useful when you need to modify a document
// without affecting the original (e.g., in fixers or converters).
func Example_deepCopy() {
	result, err := parser.ParseWithOptions(
		parser.WithFilePath("../testdata/petstore-3.0.yaml"),
	)
	if err != nil {
		log.Fatal(err)
	}

	// Type assert to get the OAS3 document
	original, ok := result.Document.(*parser.OAS3Document)
	if !ok {
		log.Fatal("expected OAS3 document")
	}

	// Create a deep copy of the document
	docCopy := original.DeepCopy()

	// Modify the copy without affecting the original
	docCopy.Info.Title = "Modified Petstore API"

	fmt.Printf("Original title: %s\n", original.Info.Title)
	fmt.Printf("Copy title: %s\n", docCopy.Info.Title)
	// Output:
	// Original title: Petstore API
	// Copy title: Modified Petstore API
}

// ExampleDeepCopyExtensions demonstrates copying the Extra map when building an
// object field by field from an existing one. Assigning the map directly leaves
// both objects sharing it, so a later edit to one shows up in the other.
func ExampleDeepCopyExtensions() {
	original := &parser.Schema{
		Type: "object",
		Extra: map[string]any{
			"x-owner": "platform-team",
		},
	}

	derived := &parser.Schema{
		Type:  original.Type,
		Extra: parser.DeepCopyExtensions(original.Extra),
	}
	derived.Extra["x-owner"] = "billing-team"

	// The plain fields are carried across as themselves: only the map needs
	// copying, because only the map would be shared
	fmt.Printf("Derived type: %v\n", derived.Type)
	fmt.Printf("Original owner: %v\n", original.Extra["x-owner"])
	fmt.Printf("Derived owner: %v\n", derived.Extra["x-owner"])

	// A nil map copies to nil, so an object with no extensions does not gain
	// an empty one
	fmt.Printf("Nil stays nil: %v\n", parser.DeepCopyExtensions(nil) == nil)
	// Output:
	// Derived type: object
	// Original owner: platform-team
	// Derived owner: billing-team
	// Nil stays nil: true
}

// ExampleDeepCopyExtensionValue demonstrates copying one value of an Extra map
// into another object, leaving the rest of the map behind.
func ExampleDeepCopyExtensionValue() {
	original := &parser.Schema{
		Extra: map[string]any{
			"x-owner": map[string]any{"team": "platform"},
			"x-large": []any{"not", "needed"},
		},
	}

	derived := &parser.Schema{Extra: map[string]any{
		"x-owner": parser.DeepCopyExtensionValue(original.Extra["x-owner"]),
	}}
	derived.Extra["x-owner"].(map[string]any)["team"] = "billing"

	fmt.Printf("Original team: %v\n", original.Extra["x-owner"].(map[string]any)["team"])
	fmt.Printf("Derived team: %v\n", derived.Extra["x-owner"].(map[string]any)["team"])
	fmt.Printf("Derived keys: %d\n", len(derived.Extra))
	// Output:
	// Original team: platform
	// Derived team: billing
	// Derived keys: 1
}

// Example_documentAccessor demonstrates using the DocumentAccessor interface
// for version-agnostic access to OpenAPI documents. This allows writing code
// that works identically for both OAS 2.0 and OAS 3.x without type switches.
func Example_documentAccessor() {
	result, err := parser.ParseWithOptions(
		parser.WithFilePath("../testdata/petstore-3.0.yaml"),
	)
	if err != nil {
		log.Fatal(err)
	}

	// Get version-agnostic accessor
	accessor := result.AsAccessor()
	if accessor == nil {
		log.Fatal("unsupported document type")
	}

	// Works identically for both OAS 2.0 and OAS 3.x
	fmt.Printf("API: %s\n", accessor.GetInfo().Title)
	fmt.Printf("Paths: %d\n", len(accessor.GetPaths()))
	fmt.Printf("Schemas: %d\n", len(accessor.GetSchemas()))
	fmt.Printf("Schema ref prefix: %s\n", accessor.SchemaRefPrefix())
	// Output:
	// API: Petstore API
	// Paths: 2
	// Schemas: 4
	// Schema ref prefix: #/components/schemas/
}

// Example_withSourceName demonstrates setting a meaningful source name when parsing
// from bytes or io.Reader. This is important when later joining documents, as the
// source name appears in collision reports and warnings.
func Example_withSourceName() {
	// When parsing from bytes (e.g., fetched from HTTP), the default source name
	// is "ParseBytes.yaml" which isn't helpful for collision reports.
	specData := []byte(`openapi: "3.0.0"
info:
  title: Users API
  version: "1.0"
paths:
  /users:
    get:
      summary: List users
      responses:
        '200':
          description: OK
`)

	// Use WithSourceName to set a meaningful identifier
	result, err := parser.ParseWithOptions(
		parser.WithBytes(specData),
		parser.WithSourceName("users-api"),
	)
	if err != nil {
		log.Fatal(err)
	}

	// The source name is now "users-api" instead of "ParseBytes.yaml"
	fmt.Printf("Source: %s\n", result.SourcePath)
	fmt.Printf("Version: %s\n", result.Version)
	// Output:
	// Source: users-api
	// Version: 3.0.0
}

// Example_documentTypeHelpers demonstrates using the type assertion helper methods
// to safely extract version-specific documents and check document versions.
func Example_documentTypeHelpers() {
	// Parse an OAS 3.x document
	result, err := parser.ParseWithOptions(
		parser.WithFilePath("../testdata/petstore-3.0.yaml"),
	)
	if err != nil {
		log.Fatal(err)
	}

	// Use IsOAS2/IsOAS3 for version checking without type assertions
	fmt.Printf("Is OAS 2.0: %v\n", result.IsOAS2())
	fmt.Printf("Is OAS 3.x: %v\n", result.IsOAS3())

	// Use OAS3Document for safe type assertion
	if doc, ok := result.OAS3Document(); ok {
		fmt.Printf("API Title: %s\n", doc.Info.Title)
	}
	// Output:
	// Is OAS 2.0: false
	// Is OAS 3.x: true
	// API Title: Petstore API
}

// ExampleParseResult_Equals demonstrates comparing two ParseResults for semantic equality.
// This is useful for testing, caching, or detecting specification changes.
func ExampleParseResult_Equals() {
	// Parse the same specification twice
	result1, err := parser.ParseWithOptions(
		parser.WithFilePath("../testdata/petstore-3.0.yaml"),
	)
	if err != nil {
		log.Fatal(err)
	}

	result2, err := parser.ParseWithOptions(
		parser.WithFilePath("../testdata/petstore-3.0.yaml"),
	)
	if err != nil {
		log.Fatal(err)
	}

	// Compare for semantic equality (ignores metadata like LoadTime, SourcePath)
	fmt.Printf("Same content: %v\n", result1.Equals(result2))

	// Parse a different specification
	result3, err := parser.ParseWithOptions(
		parser.WithFilePath("../testdata/petstore-2.0.yaml"),
	)
	if err != nil {
		log.Fatal(err)
	}

	fmt.Printf("Different specs: %v\n", result1.Equals(result3))
	// Output:
	// Same content: true
	// Different specs: false
}

// ExampleParseResult_DocumentEquals demonstrates comparing documents ignoring version metadata.
// This is useful when comparing specifications that may have been converted between versions.
func ExampleParseResult_DocumentEquals() {
	result1, err := parser.ParseWithOptions(
		parser.WithFilePath("../testdata/petstore-3.0.yaml"),
	)
	if err != nil {
		log.Fatal(err)
	}

	// Create a copy with the same document
	result2, err := parser.ParseWithOptions(
		parser.WithFilePath("../testdata/petstore-3.0.yaml"),
	)
	if err != nil {
		log.Fatal(err)
	}

	// DocumentEquals compares only the document content
	fmt.Printf("Documents equal: %v\n", result1.DocumentEquals(result2))
	// Output:
	// Documents equal: true
}

// ExampleSchema_Equals demonstrates comparing two Schema objects for structural equality.
// This is useful for detecting schema changes or deduplicating identical schemas.
func ExampleSchema_Equals() {
	// Create two identical schemas
	schema1 := &parser.Schema{
		Type:        "object",
		Description: "A pet in the store",
		Properties: map[string]*parser.Schema{
			"id":   {Type: "integer", Format: "int64"},
			"name": {Type: "string"},
		},
		Required: []string{"id", "name"},
	}

	schema2 := &parser.Schema{
		Type:        "object",
		Description: "A pet in the store",
		Properties: map[string]*parser.Schema{
			"id":   {Type: "integer", Format: "int64"},
			"name": {Type: "string"},
		},
		Required: []string{"id", "name"},
	}

	fmt.Printf("Schemas equal: %v\n", schema1.Equals(schema2))

	// Modify one schema
	schema2.Description = "A different description"
	fmt.Printf("After modification: %v\n", schema1.Equals(schema2))
	// Output:
	// Schemas equal: true
	// After modification: false
}

// ExampleDiscriminator_stringForm demonstrates how the two discriminator dialects
// are decoded and written back. OAS 2.0 spells a discriminator as a bare string
// naming the property, while OAS 3.0+ uses an object with propertyName. Both decode
// into a Discriminator; StringForm records which spelling the document used so it
// round-trips unchanged.
func ExampleDiscriminator_stringForm() {
	// OAS 2.0 uses the bare-string form: `discriminator: petType`
	spec := []byte(`swagger: "2.0"
info:
  title: Pet Store
  version: "1.0"
paths: {}
definitions:
  Pet:
    type: object
    discriminator: petType
    required:
      - petType
    properties:
      petType:
        type: string
`)

	result, err := parser.ParseWithOptions(parser.WithBytes(spec))
	if err != nil {
		log.Fatal(err)
	}

	doc, ok := result.OAS2Document()
	if !ok {
		log.Fatal("expected OAS2 document")
	}

	discriminator := doc.Definitions["Pet"].Discriminator
	fmt.Printf("PropertyName: %s\n", discriminator.PropertyName)
	fmt.Printf("StringForm: %v\n", discriminator.StringForm)

	// Marshaling reproduces the form the document used
	stringForm, err := json.Marshal(discriminator)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("OAS 2.0 output: %s\n", stringForm)

	// Targeting OAS 3.0+ means clearing the flag, which selects the object form.
	// The converter package does this for you in both directions.
	discriminator.StringForm = false
	objectForm, err := json.Marshal(discriminator)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("OAS 3.x output: %s\n", objectForm)
	// Output:
	// PropertyName: petType
	// StringForm: true
	// OAS 2.0 output: "petType"
	// OAS 3.x output: {"propertyName":"petType"}
}

// ExampleSchema_items demonstrates reading Schema's any-typed fields. Items,
// AdditionalProperties, AdditionalItems, UnevaluatedItems and UnevaluatedProperties
// hold either a *Schema or a bool per JSON Schema, so consumers type-assert. The
// decoded types are the same whether the source was YAML or JSON.
func ExampleSchema_items() {
	spec := []byte(`openapi: 3.0.3
info:
  title: Inventory API
  version: "1.0"
paths: {}
components:
  schemas:
    Tags:
      type: array
      items:
        type: string
    Counters:
      type: object
      additionalProperties:
        type: integer
    Strict:
      type: object
      additionalProperties: false
`)

	result, err := parser.ParseWithOptions(parser.WithBytes(spec))
	if err != nil {
		log.Fatal(err)
	}

	doc, ok := result.OAS3Document()
	if !ok {
		log.Fatal("expected OAS3 document")
	}

	// Items is a *parser.Schema when present
	items, ok := doc.Components.Schemas["Tags"].Items.(*parser.Schema)
	if !ok {
		log.Fatal("expected Items to be a schema")
	}
	fmt.Printf("Tags items: %v\n", items.Type)

	// AdditionalProperties is either a *parser.Schema or a bool
	for _, name := range []string{"Counters", "Strict"} {
		switch additional := doc.Components.Schemas[name].AdditionalProperties.(type) {
		case *parser.Schema:
			fmt.Printf("%s additionalProperties: schema of %v\n", name, additional.Type)
		case bool:
			fmt.Printf("%s additionalProperties: %v\n", name, additional)
		default:
			fmt.Printf("%s additionalProperties: not set\n", name)
		}
	}
	// Output:
	// Tags items: string
	// Counters additionalProperties: schema of integer
	// Strict additionalProperties: false
}

// ExampleOperationPathSegment demonstrates building a document path from the
// operations GetOperations returns. GetOperations keys an OAS 3.2 custom method
// by its own name beside the standard ones, while the document holds it under
// additionalOperations; OperationPathSegment gives the segment the document uses.
func ExampleOperationPathSegment() {
	spec := []byte(`openapi: 3.2.0
info:
  title: Cache API
  version: "1.0"
paths:
  /items:
    get:
      responses:
        "200":
          description: OK
    additionalOperations:
      PURGE:
        responses:
          "204":
            description: Purged
`)

	result, err := parser.ParseWithOptions(parser.WithBytes(spec))
	if err != nil {
		log.Fatal(err)
	}

	doc, ok := result.OAS3Document()
	if !ok {
		log.Fatal("expected OAS3 document")
	}

	pathItem := doc.Paths["/items"]
	ops := parser.GetOperations(pathItem, result.OASVersion)
	for _, method := range []string{"get", "PURGE"} {
		segment := parser.OperationPathSegment(pathItem, method, ops[method])
		fmt.Printf("paths./items.%s\n", segment)
	}
	// Output:
	// paths./items.get
	// paths./items.additionalOperations.PURGE
}

// ExampleServerVariable_HasDefault demonstrates telling an empty default apart
// from a missing one. The specification requires a server variable's default,
// and "" is a valid value for it, so Default alone cannot say whether the
// document wrote one.
func ExampleServerVariable_HasDefault() {
	spec := []byte(`openapi: 3.0.3
info:
  title: Regional API
  version: "1.0"
servers:
  - url: https://{region}api.example.com/{version}
    variables:
      region:
        default: ""
      version:
        enum:
          - v1
          - v2
paths: {}
`)

	result, err := parser.ParseWithOptions(parser.WithBytes(spec))
	if err != nil {
		log.Fatal(err)
	}

	doc, ok := result.OAS3Document()
	if !ok {
		log.Fatal("expected OAS3 document")
	}

	variables := doc.Servers[0].Variables
	for _, name := range []string{"region", "version"} {
		variable := variables[name]
		fmt.Printf("%s: default %q, has default: %v\n", name, variable.Default, variable.HasDefault())
	}

	// A ServerVariable built in Go has a default, even an empty one
	built := parser.ServerVariable{}
	fmt.Printf("built: has default: %v\n", built.HasDefault())
	// Output:
	// region: default "", has default: true
	// version: default "", has default: false
	// built: has default: true
}

// ExampleOperation_security demonstrates that an empty Security list is written
// while a nil one is not. An empty list opts the operation out of the document's
// security requirements, and a nil list inherits them.
func ExampleOperation_security() {
	public := &parser.Operation{Summary: "Health check", Security: []parser.SecurityRequirement{}}
	inherited := &parser.Operation{Summary: "List pets"}

	for _, op := range []*parser.Operation{public, inherited} {
		out, err := (&parser.ParseResult{Document: op}).MarshalOrderedYAML()
		if err != nil {
			log.Fatal(err)
		}
		fmt.Print(string(out))
	}
	// Output:
	// summary: Health check
	// security: []
	// summary: List pets
}

// ExampleSourceMap_GetPath shows how to find the line and column of a node from
// the dot-joined path that the validator and other packages report. A key holding
// a dot, such as "/v1.0/pets", is still read as one key.
func ExampleSourceMap_GetPath() {
	spec := []byte(`openapi: 3.0.3
info:
  title: Pet API
  version: "1.0"
paths:
  /v1.0/pets:
    get:
      responses:
        "200":
          description: A list of pets
`)

	result, err := parser.ParseWithOptions(
		parser.WithBytes(spec),
		parser.WithSourceMap(true),
	)
	if err != nil {
		log.Fatal(err)
	}

	for _, path := range []string{
		"info.title",
		"paths./v1.0/pets.get.responses.200",
		"$.paths./v1.0/pets.get",
		"paths./v1.0/pets.post",
	} {
		loc := result.SourceMap.GetPath(path)
		fmt.Printf("%s: line %d, column %d, known: %v\n", path, loc.Line, loc.Column, loc.IsKnown())
	}
	// Output:
	// info.title: line 3, column 10, known: true
	// paths./v1.0/pets.get.responses.200: line 10, column 11, known: true
	// $.paths./v1.0/pets.get: line 8, column 7, known: true
	// paths./v1.0/pets.post: line 0, column 0, known: false
}

// ExampleOAS3Document_Equals demonstrates comparing two OAS 3.x documents for equality.
func ExampleOAS3Document_Equals() {
	result, err := parser.ParseWithOptions(
		parser.WithFilePath("../testdata/petstore-3.0.yaml"),
	)
	if err != nil {
		log.Fatal(err)
	}

	doc, ok := result.OAS3Document()
	if !ok {
		log.Fatal("expected OAS3 document")
	}

	// DeepCopy creates an identical document
	docCopy := doc.DeepCopy()
	fmt.Printf("Copy equals original: %v\n", doc.Equals(docCopy))

	// Modify the copy
	docCopy.Info.Title = "Modified API"
	fmt.Printf("After modification: %v\n", doc.Equals(docCopy))
	// Output:
	// Copy equals original: true
	// After modification: false
}

// ExampleOAS2Document_Equals demonstrates comparing two OAS 2.0 (Swagger) documents for equality.
func ExampleOAS2Document_Equals() {
	result, err := parser.ParseWithOptions(
		parser.WithFilePath("../testdata/petstore-2.0.yaml"),
	)
	if err != nil {
		log.Fatal(err)
	}

	doc, ok := result.OAS2Document()
	if !ok {
		log.Fatal("expected OAS2 document")
	}

	// DeepCopy creates an identical document
	docCopy := doc.DeepCopy()
	fmt.Printf("Copy equals original: %v\n", doc.Equals(docCopy))

	// Modify the copy
	docCopy.Info.Title = "Modified Swagger API"
	fmt.Printf("After modification: %v\n", doc.Equals(docCopy))
	// Output:
	// Copy equals original: true
	// After modification: false
}

// Example_preserveOrder demonstrates order-preserving marshaling.
// When WithPreserveOrder is enabled, the output maintains the original
// field order from the source document.
func Example_preserveOrder() {
	// A simple spec with fields in a specific order
	spec := `{"openapi":"3.1.0","info":{"title":"Test","version":"1.0"},"paths":{}}`

	result, err := parser.ParseWithOptions(
		parser.WithBytes([]byte(spec)),
		parser.WithPreserveOrder(true),
	)
	if err != nil {
		fmt.Println("Error:", err)
		return
	}

	// Check if order was preserved
	fmt.Printf("Order preserved: %v\n", result.HasPreservedOrder())

	// Marshal back to JSON - order is maintained
	output, err := result.MarshalOrderedJSON()
	if err != nil {
		fmt.Println("Error:", err)
		return
	}
	fmt.Println(string(output))
	// Output:
	// Order preserved: true
	// {"openapi":"3.1.0","info":{"title":"Test","version":"1.0"},"paths":{}}
}

// ExampleWithHTTPClient demonstrates using a custom HTTP client with a longer timeout.
func ExampleWithHTTPClient() {
	// Create a custom HTTP client with longer timeout for slow networks
	client := &http.Client{
		Timeout: 60 * time.Second,
	}

	result, err := parser.ParseWithOptions(
		parser.WithFilePath("../testdata/petstore-3.0.yaml"),
		parser.WithHTTPClient(client),
	)
	if err != nil {
		log.Fatalf("failed to parse: %v", err)
	}

	fmt.Printf("Version: %s\n", result.Version)
	// Output:
	// Version: 3.0.3
}

// ExampleWithHTTPClient_proxy demonstrates configuring a proxy for corporate environments.
func ExampleWithHTTPClient_proxy() {
	// This example shows the configuration pattern for corporate proxies.
	// In a real scenario, you would use an actual proxy URL.

	// For this example, we use a direct client
	client := &http.Client{Timeout: 30 * time.Second}

	result, err := parser.ParseWithOptions(
		parser.WithFilePath("../testdata/petstore-3.0.yaml"),
		parser.WithHTTPClient(client),
	)
	if err != nil {
		log.Fatalf("failed to parse: %v", err)
	}

	fmt.Printf("Parsed: %s\n", result.Version)
	// Output:
	// Parsed: 3.0.3
}

// ExampleWithBaseDir shows how file references are handled for bytes and reader
// input. Bytes carry no location of their own, so file $refs are refused unless
// the caller names the directory they resolve against and stay inside.
func ExampleWithBaseDir() {
	dir, err := os.MkdirTemp("", "refs")
	if err != nil {
		log.Fatal(err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	pet := []byte("type: object\ndescription: A pet\n")
	if err := os.WriteFile(filepath.Join(dir, "pet.yaml"), pet, 0o600); err != nil {
		log.Fatal(err)
	}

	spec := []byte(`openapi: 3.0.3
info: {title: Example, version: "1"}
paths: {}
components:
  schemas:
    Pet:
      $ref: ./pet.yaml
`)
	pets := func(opts ...parser.Option) *parser.Schema {
		opts = append([]parser.Option{parser.WithBytes(spec), parser.WithResolveRefs(true)}, opts...)
		result, err := parser.ParseWithOptions(opts...)
		if err != nil {
			log.Fatal(err)
		}
		return result.Document.(*parser.OAS3Document).Components.Schemas["Pet"]
	}

	fmt.Println("no base directory, ref left as written:", pets().Ref)
	fmt.Println("with a base directory:", pets(parser.WithBaseDir(dir)).Description)
	// Output:
	// no base directory, ref left as written: ./pet.yaml
	// with a base directory: A pet
}

// ExampleWithMaxResolvedNodes shows the bound on reference resolution. Inlining
// copies a $ref's target at every use, so a small document can expand
// exponentially. Past the limit the document is returned with its references
// unresolved, and a warning says so.
func ExampleWithMaxResolvedNodes() {
	var b strings.Builder
	b.WriteString("openapi: 3.0.3\ninfo: {title: Example, version: \"1\"}\npaths: {}\ncomponents:\n  schemas:\n    L0: {type: string}\n")
	for i := 1; i <= 20; i++ { // fully inlined, L20 would hold 2^20 leaves
		prev := "#/components/schemas/L" + strconv.Itoa(i-1)
		b.WriteString("    L" + strconv.Itoa(i) + ":\n      type: object\n      properties:\n")
		b.WriteString("        a: {$ref: '" + prev + "'}\n        b: {$ref: '" + prev + "'}\n")
	}

	result, err := parser.ParseWithOptions(
		parser.WithBytes([]byte(b.String())),
		parser.WithResolveRefs(true),
		parser.WithMaxResolvedNodes(10_000),
	)
	if err != nil {
		log.Fatal(err)
	}
	l20 := result.Document.(*parser.OAS3Document).Components.Schemas["L20"]
	fmt.Println("warnings:", len(result.Warnings))
	fmt.Println("L20.a left as a reference:", l20.Properties["a"].Ref)
	// Output:
	// warnings: 1
	// L20.a left as a reference: #/components/schemas/L19
}

// ExampleResponse_HasDescription demonstrates telling an empty description apart
// from a missing one. A response's description is required before OAS 3.2, and ""
// is a valid value for it, so Description alone cannot say whether the document
// wrote one.
func ExampleResponse_HasDescription() {
	spec := []byte(`openapi: 3.0.3
info:
  title: Pet API
  version: "1.0"
paths:
  /pets:
    get:
      responses:
        "200":
          description: ""
        "404": {}
`)

	result, err := parser.ParseWithOptions(parser.WithBytes(spec))
	if err != nil {
		log.Fatal(err)
	}

	doc, ok := result.OAS3Document()
	if !ok {
		log.Fatal("expected OAS3 document")
	}

	responses := doc.Paths["/pets"].Get.Responses.Codes
	for _, code := range []string{"200", "404"} {
		response := responses[code]
		fmt.Printf("%s: description %q, has description: %v\n", code, response.Description, response.HasDescription())
	}

	// A Response built in Go sets EmptyDescription to have "" written
	built := &parser.Response{EmptyDescription: true}
	out, err := (&parser.ParseResult{Document: built}).MarshalOrderedYAML()
	if err != nil {
		log.Fatal(err)
	}
	fmt.Print(string(out))
	// Output:
	// 200: description "", has description: true
	// 404: description "", has description: false
	// description: ""
}

// ExampleEncoding_HasAllowReserved demonstrates telling allowReserved: false
// apart from a missing allowReserved. From OAS 3.2 a value written there, false
// included, means that contentType is ignored in a form.
func ExampleEncoding_HasAllowReserved() {
	spec := []byte(`openapi: 3.2.0
info:
  title: Search API
  version: "1.0"
paths:
  /search:
    post:
      requestBody:
        content:
          application/x-www-form-urlencoded:
            schema:
              type: object
            encoding:
              filter:
                allowReserved: false
              query:
                contentType: text/plain
      responses:
        "200":
          description: Results
`)

	result, err := parser.ParseWithOptions(parser.WithBytes(spec))
	if err != nil {
		log.Fatal(err)
	}

	doc, ok := result.OAS3Document()
	if !ok {
		log.Fatal("expected OAS3 document")
	}

	form := doc.Paths["/search"].Post.RequestBody.Content["application/x-www-form-urlencoded"]
	for _, name := range []string{"filter", "query"} {
		encoding := form.Encoding[name]
		fmt.Printf("%s: allowReserved %v, has allowReserved: %v\n", name, encoding.AllowReserved, encoding.HasAllowReserved())
	}
	// Output:
	// filter: allowReserved false, has allowReserved: true
	// query: allowReserved false, has allowReserved: false
}

// ExampleParseResult_InvalidTypePositions demonstrates telling a field written
// with the wrong type apart from a missing one. The document is returned without
// a value of the wrong type, so both fields are empty in it.
func ExampleParseResult_InvalidTypePositions() {
	spec := []byte(`openapi: 3.0.3
info:
  title: Pet API
  version: "1.0"
paths:
  /pets:
    get:
      operationId: [listPets]
      tags: [pets, 7]
      responses:
        "200":
          description: OK
`)

	result, err := parser.ParseWithOptions(parser.WithBytes(spec))
	if err != nil {
		log.Fatal(err)
	}

	doc, ok := result.OAS3Document()
	if !ok {
		log.Fatal("expected OAS3 document")
	}

	op := doc.Paths["/pets"].Get
	fmt.Printf("operationId: %q, summary: %q\n", op.OperationID, op.Summary)

	positions := result.InvalidTypePositions()
	fmt.Println("operationId has the wrong type:", positions.Has("paths./pets.get.operationId"))
	fmt.Println("summary has the wrong type:", positions.Has("paths./pets.get", "summary"))
	fmt.Println("tags of the wrong type:", positions.Entries("paths./pets.get.tags"))
	// Output:
	// operationId: "", summary: ""
	// operationId has the wrong type: true
	// summary has the wrong type: false
	// tags of the wrong type: 1
}

// ExampleStructureError demonstrates finding the structure errors that name the
// object they concern. Kind says what is wrong without reading the message. The
// other structure errors in ParseResult.Errors are plain errors.
func ExampleStructureError() {
	spec := []byte(`openapi: 3.0.3
info:
  title: Pet API
  version: "1.0"
paths:
  /pets/{petId}:
    get:
      parameters:
        - in: query
          schema:
            type: string
        - name: limit
          in: body
          schema:
            type: integer
        - name: petId
          in: path
          schema:
            type: string
      responses:
        "200":
          description: OK
`)

	result, err := parser.ParseWithOptions(parser.WithBytes(spec))
	if err != nil {
		log.Fatal(err)
	}

	for _, parseErr := range result.Errors {
		var structureErr *parser.StructureError
		if !errors.As(parseErr, &structureErr) {
			continue
		}
		switch structureErr.Kind {
		case parser.StructureParameterName:
			fmt.Printf("%s: no name\n", structureErr.Path)
		case parser.StructureParameterIn:
			fmt.Printf("%s: no valid location\n", structureErr.Path)
		case parser.StructureParameterRequired:
			fmt.Printf("%s: path parameter without required: true\n", structureErr.Path)
		}
	}
	// Output:
	// paths./pets/{petId}.get.parameters[0]: no name
	// paths./pets/{petId}.get.parameters[1]: no valid location
	// paths./pets/{petId}.get.parameters[2]: path parameter without required: true
}
