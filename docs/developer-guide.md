# Developer Guide

This guide provides comprehensive documentation for developers using oastools as both a library and a command-line tool.

## Table of Contents

- [Installation](#installation)
- [CLI Usage](#cli-usage)
  - [Quick Reference](#quick-reference)
  - [Pipeline Support](#pipeline-support)
- [Library Usage](#library-usage)
  - [Parser Package](#parser-package)
  - [Validator Package](#validator-package)
  - [Fixer Package](#fixer-package)
  - [HTTP Validator Package](#http-validator-package)
  - [Converter Package](#converter-package)
  - [Joiner Package](#joiner-package)
  - [Differ Package](#differ-package)
  - [Generator Package](#generator-package)
  - [Builder Package](#builder-package)
  - [Overlay Package](#overlay-package)
  - [Walker Package](#walker-package)
- [Advanced Patterns](#advanced-patterns)
  - [Parse-Once Pattern](#parse-once-pattern)
  - [Package Chaining](#package-chaining)
  - [Error Handling](#error-handling)
  - [Working with Different OAS Versions](#working-with-different-oas-versions)
  - [HTTP Client Configuration](#http-client-configuration)
- [Troubleshooting](#troubleshooting)

## Installation

### CLI Tool

```bash
# Homebrew (macOS and Linux)
brew install erraggy/oastools/oastools

# Go install
go install github.com/erraggy/oastools/cmd/oastools@latest

# From source
git clone https://github.com/erraggy/oastools.git
cd oastools
make install
```

### Library

```bash
go get github.com/erraggy/oastools@latest
```

Requires Go 1.26+.

## CLI Usage

This section provides quick examples of common CLI operations. For complete documentation including all flags, options, and output formats, see the **[CLI Reference](cli-reference.md)**.

### Quick Reference

```bash
# Validate
oastools validate openapi.yaml
oastools validate --strict --format json openapi.yaml

# Fix common errors
oastools fix -o fixed.yaml openapi.yaml
oastools fix --infer -o fixed.yaml openapi.yaml  # Type inference

# Parse and inspect
oastools parse openapi.yaml
oastools parse --resolve-refs openapi.yaml

# Convert between versions
oastools convert -t 3.0.3 -o openapi.yaml swagger.yaml
oastools convert -t 2.0 -o swagger.yaml openapi.yaml

# Join multiple specs
oastools join -o merged.yaml base.yaml ext.yaml
oastools join --path-strategy accept-left -o merged.yaml base.yaml ext.yaml

# Compare specs (breaking change detection)
oastools diff api-v1.yaml api-v2.yaml
oastools diff --breaking api-v1.yaml api-v2.yaml

# Generate Go code
oastools generate --client -o ./client -p petstore openapi.yaml
oastools generate --server -o ./server -p petstore openapi.yaml

# Apply overlay transformations
oastools overlay apply -s openapi.yaml -o result.yaml changes.yaml
oastools overlay validate overlay.yaml
oastools overlay apply --dry-run -s openapi.yaml changes.yaml
```

### Pipeline Support

The commands that read one document (`validate`, `fix`, `parse`, `convert`, `generate`) take `-` in place of the file to read it from stdin, and `overlay apply` takes `-s -` for the specification. Quiet mode (`-q`) is available on all of these except `generate`, and on `join`. `diff` and `join` read only files or URLs, and `diff` has no quiet mode.

```bash
# Fix then validate
oastools fix api.yaml | oastools validate -q -

# Convert via pipeline
cat swagger.yaml | oastools convert -q -t 3.0.3 - > openapi.yaml

# Chain operations
curl -s https://example.com/swagger.yaml | oastools convert -q -t 3.0.3 - | oastools validate -q -
```

For detailed documentation on each command including all flags, output formats, exit codes, and examples, see the **[CLI Reference](cli-reference.md)**.

## Library Usage

### Parser Package

The parser package provides parsing for OpenAPI Specification documents.

**Basic Parsing:**

```go
import "github.com/erraggy/oastools/parser"

// Using functional options (recommended for simple cases)
result, err := parser.ParseWithOptions(
    parser.WithFilePath("openapi.yaml"),
    parser.WithValidateStructure(true),
)
if err != nil {
    log.Fatal(err)
}

// Access parsed document (version-specific)
switch doc := result.Document.(type) {
case *parser.OAS2Document:
    fmt.Printf("Swagger %s: %s\n", doc.Swagger, doc.Info.Title)
case *parser.OAS3Document:
    fmt.Printf("OpenAPI %s: %s\n", doc.OpenAPI, doc.Info.Title)
}

// Or use version-agnostic access with DocumentAccessor
if accessor := result.AsAccessor(); accessor != nil {
    fmt.Printf("API: %s\n", accessor.GetInfo().Title)
    fmt.Printf("Schemas: %d\n", len(accessor.GetSchemas()))
}
```

**Reusable Parser Instance:**

```go
// Create a reusable parser for processing multiple files
p := parser.New()
p.ResolveRefs = false
p.ValidateStructure = true

// Process multiple files with same configuration
result1, _ := p.Parse("api1.yaml")
result2, _ := p.Parse("api2.yaml")
result3, _ := p.Parse("api3.yaml")
```

**Parsing from Different Sources:**

```go
// From file
result, err := parser.ParseWithOptions(
    parser.WithFilePath("openapi.yaml"),
)

// From URL
result, err := parser.ParseWithOptions(
    parser.WithFilePath("https://example.com/openapi.yaml"),
)

// From bytes
yamlContent := []byte(`openapi: "3.0.0"
info:
  title: My API
  version: "1.0"
paths: {}`)
result, err := parser.ParseWithOptions(
    parser.WithBytes(yamlContent),
)

// From io.Reader
file, _ := os.Open("openapi.yaml")
result, err := parser.ParseWithOptions(
    parser.WithReader(file),
)
```

**Working with External References:**

```go
// Enable reference resolution
result, err := parser.ParseWithOptions(
    parser.WithFilePath("openapi.yaml"),
    parser.WithResolveRefs(true),
)

// Security: file references resolve only inside the parsed file's directory.
// HTTP(S) references need parser.WithResolveHTTPRefs(true).
```

**Order-Preserving Marshaling:**

```go
// Enable order preservation for deterministic output
result, err := parser.ParseWithOptions(
    parser.WithFilePath("openapi.yaml"),
    parser.WithPreserveOrder(true),
)

// Marshal with original field order preserved
jsonBytes, _ := result.MarshalOrderedJSON()
yamlBytes, _ := result.MarshalOrderedYAML()
```

This is useful for hash-based caching, minimizing diffs, and CI pipelines that compare serialized output. With order preserved, these methods write `result.Data`, which does not have every change made to `result.Document`: to write a document you have changed, call `(&parser.ParseResult{Document: doc}).MarshalOrderedYAML()`.

**OAS 3.2.0 and JSON Schema 2020-12 Features:**

```go
// Access OAS 3.2.0 specific fields
if doc, ok := result.OAS3Document(); ok {
    // Document identity ($self)
    if doc.Self != "" {
        fmt.Printf("Document identity: %s\n", doc.Self)
    }

    // QUERY method and custom HTTP methods
    for path, pathItem := range doc.Paths {
        if pathItem == nil { // a path written with no value
            continue
        }
        if pathItem.Query != nil {
            fmt.Printf("QUERY at %s\n", path)
        }
        for method := range pathItem.AdditionalOperations {
            fmt.Printf("Custom %s at %s\n", method, path)
        }

        // GetOperations returns a custom method under its bare name, but the
        // document holds it under additionalOperations: build a path from the
        // owner, not from the key.
        for method, op := range parser.GetOperations(pathItem, result.OASVersion) {
            if op == nil {
                continue // GetOperations also holds a key for each method the item does not define
            }
            fmt.Printf("paths.%s.%s\n", path, parser.OperationPathSegment(pathItem, method, op))
        }

        // The whole query string described as one parameter, which 3.2 adds
        // as a parameter location rather than a field
        for _, param := range pathItem.Parameters {
            if param.In == parser.ParamInQueryString {
                fmt.Printf("querystring parameter at %s\n", path)
            }
        }
    }

    // Tag hierarchy and kind
    for _, tag := range doc.Tags {
        if tag.Parent != "" {
            fmt.Printf("Tag %s is nested under %s\n", tag.Name, tag.Parent)
        }
        if tag.Kind != "" {
            fmt.Printf("Tag %s is a %s\n", tag.Name, tag.Kind)
        }
    }

    // Named servers
    for _, server := range doc.Servers {
        if server.Name != "" {
            fmt.Printf("Server %s at %s\n", server.Name, server.URL)
        }
    }

    // JSON Schema 2020-12 keywords (polymorphic types)
    if doc.Components != nil && doc.Components.Schemas != nil {
        if schema, ok := doc.Components.Schemas["Example"]; ok {
            switch v := schema.UnevaluatedProperties.(type) {
            case *parser.Schema:
                fmt.Println("Unevaluated props must match schema")
            case []*parser.Schema:
                // OAS 2.0 tuple form: one schema per position
                fmt.Printf("Unevaluated props tuple of %d schemas\n", len(v))
            case bool:
                fmt.Printf("Unevaluated props allowed: %v\n", v)
            }
        }
    }
}
```

For comprehensive coverage of these features, see [Parser Deep Dive](packages/parser.md).

### Validator Package

The validator package provides validation for OpenAPI Specification documents.

**Basic Validation:**

```go
import "github.com/erraggy/oastools/validator"

// Validate with functional options
result, err := validator.ValidateWithOptions(
    validator.WithFilePath("openapi.yaml"),
    validator.WithIncludeWarnings(true),
)
if err != nil {
    log.Fatal(err)
}

if !result.Valid {
    fmt.Printf("Validation failed with %d errors\n", result.ErrorCount)
    for _, err := range result.Errors {
        fmt.Printf("  %s: %s\n", err.Path, err.Message)
    }
}
```

**Strict Mode:**

```go
// Strict mode adds checks beyond the specification (non-standard status codes, no successful response)
result, err := validator.ValidateWithOptions(
    validator.WithFilePath("openapi.yaml"),
    validator.WithIncludeWarnings(true),
    validator.WithStrictMode(true),
)
```

**Validating Pre-Parsed Documents:**

```go
// Parse once, validate multiple times (25x faster)
parseResult, err := parser.ParseWithOptions(
    parser.WithFilePath("openapi.yaml"),
    parser.WithValidateStructure(true),
)

result, err := validator.ValidateWithOptions(
    validator.WithParsed(*parseResult),
    validator.WithIncludeWarnings(true),
)
```

**Processing Validation Errors:**

```go
for _, err := range result.Errors {
    fmt.Printf("Path: %s\n", err.Path)
    fmt.Printf("Message: %s\n", err.Message)
    fmt.Printf("Severity: %s\n", err.Severity)
    if err.SpecRef != "" {
        fmt.Printf("Spec Reference: %s\n", err.SpecRef)
    }
}
```

**Accessing Operation Context:**

```go
// Each validation error includes operation context when applicable
for _, err := range result.Errors {
    if err.OperationContext != nil {
        fmt.Printf("Operation: %s %s\n", err.OperationContext.Method, err.OperationContext.Path)
        if err.OperationContext.OperationID != "" {
            fmt.Printf("OperationId: %s\n", err.OperationContext.OperationID)
        }
    }
    fmt.Printf("Error: %s\n", err.Message)
}

// The String() method automatically includes operation context
fmt.Println(err.String()) // "✗ paths./users/{id}.get.parameters[0] (operationId: getUser): ..."
```

> 📚 **Deep Dive:** For comprehensive examples and advanced patterns, see the [Validator Deep Dive](packages/validator.md).

### Fixer Package

The fixer package automatically corrects common validation errors in OpenAPI Specification documents.

**Basic Fixing:**

```go
import "github.com/erraggy/oastools/fixer"

// Fix with functional options
result, err := fixer.FixWithOptions(
    fixer.WithFilePath("openapi.yaml"),
    fixer.WithInferTypes(true),
)
if err != nil {
    log.Fatal(err)
}

if result.HasFixes() {
    fmt.Printf("Applied %d fixes\n", result.FixCount)
    for _, fix := range result.Fixes {
        fmt.Printf("  %s: %s\n", fix.Type, fix.Description)
    }
}
```

**Reusable Fixer Instance:**

```go
// Create a reusable fixer for processing multiple files
f := fixer.New()
f.InferTypes = true

// Process multiple files with same configuration
result1, _ := f.Fix("api1.yaml")
result2, _ := f.Fix("api2.yaml")
result3, _ := f.Fix("api3.yaml")
```

**Fixing Pre-Parsed Documents:**

```go
// Parse once, fix multiple times
parseResult, err := parser.ParseWithOptions(
    parser.WithFilePath("openapi.yaml"),
    parser.WithValidateStructure(true),
)

result, err := fixer.FixWithOptions(
    fixer.WithParsed(*parseResult),
    fixer.WithInferTypes(true),
)
```

**Processing Fix Results:**

```go
result, _ := fixer.FixWithOptions(
    fixer.WithFilePath("openapi.yaml"),
)

for _, fix := range result.Fixes {
    fmt.Printf("Type: %s\n", fix.Type)
    fmt.Printf("Path: %s\n", fix.Path)
    fmt.Printf("Description: %s\n", fix.Description)
}

// Access the fixed document
switch doc := result.Document.(type) {
case *parser.OAS2Document:
    // Work with fixed OAS 2.0 document
case *parser.OAS3Document:
    // Work with fixed OAS 3.x document
}
```

**Fixing Invalid Schema Names:**

> **Note:** Schema renaming is not enabled by default. You must use `WithEnabledFixes()` to opt-in.

Detection is version-aware: OAS 3.x Components keys must match `^[a-zA-Z0-9._-]+$`, so names like `Response[User]`, `pkg/Pet`, or `Pét` are all invalid; OAS 2.0 has no charset constraint on `definitions` keys, so only names containing characters that would require URL encoding in `$ref` values get renamed. Every `$ref` and discriminator mapping value pointing to a renamed schema is rewritten to match.

```go
// Fix schemas with invalid names (e.g., Response[User])
result, err := fixer.FixWithOptions(
    fixer.WithFilePath("openapi.yaml"),
    fixer.WithEnabledFixes(fixer.FixTypeRenamedGenericSchema), // Enable schema renaming
    fixer.WithGenericNaming(fixer.GenericNamingOf),            // Response[User] → ResponseOfUser
)

// Available naming strategies:
// - fixer.GenericNamingUnderscore: Response[User] → Response_User_
// - fixer.GenericNamingOf:         Response[User] → ResponseOfUser
// - fixer.GenericNamingFor:        Response[User] → ResponseForUser
// - fixer.GenericNamingFlattened:  Response[User] → ResponseUser
// - fixer.GenericNamingDot:        Response[User] → Response.User
```

**Pruning Unused Schemas:**

```go
// Remove unreferenced schemas
result, err := fixer.FixWithOptions(
    fixer.WithFilePath("openapi.yaml"),
    fixer.WithEnabledFixes(fixer.FixTypePrunedUnusedSchema),
)

for _, fix := range result.Fixes {
    fmt.Printf("Removed unused schema: %s\n", fix.Before)
}
```

**Fixing Duplicate OperationIds:**

```go
// Fix duplicate operationId values with default template
result, err := fixer.FixWithOptions(
    fixer.WithFilePath("openapi.yaml"),
    fixer.WithEnabledFixes(fixer.FixTypeDuplicateOperationId),
)

// With custom naming template
result, err := fixer.FixWithOptions(
    fixer.WithFilePath("openapi.yaml"),
    fixer.WithEnabledFixes(fixer.FixTypeDuplicateOperationId),
    fixer.WithOperationIdNamingConfig(fixer.OperationIdNamingConfig{
        Template: "{method:pascal}{path:pascal}",
    }),
)

// Template placeholders: {operationId}, {method}, {path}, {tag}, {tags}, {n}
// Modifiers: :pascal, :camel, :snake, :kebab, :upper, :lower
// Default template: {operationId}{n} produces getUser, getUser2, getUser3, etc.
```

**Stubbing Missing References:**

```go
// Create stubs for unresolved local $ref pointers
result, err := fixer.FixWithOptions(
    fixer.WithFilePath("openapi.yaml"),
    fixer.WithEnabledFixes(fixer.FixTypeStubMissingRef),
)

// With custom response description
result, err := fixer.FixWithOptions(
    fixer.WithFilePath("openapi.yaml"),
    fixer.WithEnabledFixes(fixer.FixTypeStubMissingRef),
    fixer.WithStubResponseDescription("TODO: implement"),
)

// Missing schema references get empty {} stubs
// Missing response references get stub responses with configurable descriptions
// Missing request bodies, headers, examples, callbacks and (from OAS 3.1) path items get empty stubs
// Missing parameters, links and security schemes get none: they need the author
```

**Expanding CSV Enums (`FixTypeEnumCSVExpanded`):**

Some generators write a numeric enum as one comma joined string, which declares a single allowed value no caller can satisfy. This fix is opt-in:

```go
result, err := fixer.FixWithOptions(
    fixer.WithFilePath("swagger.yaml"),
    fixer.WithEnabledFixes(fixer.FixTypeEnumCSVExpanded),
)
```

Given an OAS 2.0 query parameter, which declares `type` and `enum` on the parameter object rather than in a schema:

```yaml
parameters:
  - name: litterSize
    in: query
    type: integer
    enum: ["1,2,3"]
```

the enum becomes `[1, 2, 3]`, reported at `paths./pets.get.parameters[0]`. On the command line the fix is `oastools fix --expand-csv-enums`.

Expansion applies only where the type is `integer` or `number`, and not also `string`. An OAS 3.1 type array such as `["integer", "null"]` counts. A comma inside a `string` enum value is legitimate and is left alone. See the [fixer deep dive](packages/fixer.md) for every location the pass reaches.

**Dry-Run Mode:**

```go
// Preview changes without applying
result, err := fixer.FixWithOptions(
    fixer.WithFilePath("openapi.yaml"),
    fixer.WithDryRun(true),
)

fmt.Printf("Would apply %d fix(es)\n", result.FixCount)
for _, fix := range result.Fixes {
    fmt.Printf("  %s: %s\n", fix.Type, fix.Description)
}
```

A dry run lists the fixes a real run with the same options makes, missing reference stubs included. The document passed in is not changed, with `WithMutableInput(true)` either, and `result.Document` is that document, not a fixed copy.

**Mutable Input (Skip Defensive Copy):**

By default, `FixWithOptions` deep-copies the parsed document to avoid mutating the caller's data. When you own the input and don't need it afterward, use `WithMutableInput(true)` to skip the copy and fix in place:

```go
// Caller owns the document and doesn't need the original
result, err := fixer.FixWithOptions(
    fixer.WithParsed(*parseResult),
    fixer.WithMutableInput(true), // Skip defensive copy
)
```

This is especially useful when chaining fixer passes, since each intermediate result is a fresh document you already own:

```go
// First pass produces a new document
pass1, _ := fixer.FixWithOptions(
    fixer.WithFilePath("openapi.yaml"),
    fixer.WithEnabledFixes(fixer.FixTypeMissingPathParameter),
)

// Second pass can mutate pass1's document directly
pass2, _ := fixer.FixWithOptions(
    fixer.WithParsed(*pass1.ToParseResult()),
    fixer.WithMutableInput(true), // Safe - we own pass1's document
    fixer.WithEnabledFixes(fixer.FixTypeRenamedGenericSchema),
)
```

**Limiting the Fixed Document:**

Three fixes write something for each use of what the document writes once: a missing path parameter, a new operationId, and the values of a CSV enum. A run that comes to more than the larger of 64 MiB and 32 times the size of the source is refused, and a dry run is refused where the real run would be. `WithMaxOutputBytes` sets another limit, and a negative number is none:

```go
result, err := fixer.FixWithOptions(
    fixer.WithFilePath("openapi.yaml"),
    fixer.WithMaxOutputBytes(256<<20), // 256 MiB
)
if errors.Is(err, oaserrors.ErrResourceLimit) {
    // Nothing was returned: the fixed document would be larger than that.
}
```

### HTTP Validator Package

The httpvalidator package validates HTTP requests and responses against OpenAPI specifications at runtime, enabling API gateways, middleware, and testing frameworks to enforce API contracts.

**Basic Request Validation:**

```go
import (
    "net/http"
    "github.com/erraggy/oastools/httpvalidator"
    "github.com/erraggy/oastools/parser"
)

// Parse specification once at startup
parsed, _ := parser.ParseWithOptions(
    parser.WithFilePath("openapi.yaml"),
)

// Create validator instance
v, _ := httpvalidator.New(parsed)

// Validate incoming request
req, _ := http.NewRequest("GET", "/users/123?page=1", nil)
result, err := v.ValidateRequest(req)

if result.Valid {
    // Access deserialized parameters
    userID := result.PathParams["userId"]   // "123"
    page := result.QueryParams["page"]      // 1 (int64)
}
```

**Response Validation (for middleware):**

```go
// Validate response using captured response data
result, _ := v.ValidateResponseData(
    req,
    statusCode,
    responseHeaders,
    responseBody,
)

if !result.Valid {
    log.Printf("Response validation failed: %v", result.Errors)
}
```

**Strict Mode:**

```go
// Enable strict validation
v.StrictMode = true  // Reject unknown parameters and undocumented responses

result, _ := v.ValidateRequest(req)
// Unknown query parameters will cause validation errors
```

**Functional Options API:**

```go
// One-off validation without creating a validator instance
result, err := httpvalidator.ValidateRequestWithOptions(
    req,
    httpvalidator.WithFilePath("openapi.yaml"),
    httpvalidator.WithStrictMode(true),
)
```

For comprehensive httpvalidator usage patterns, see the [HTTP Validator Deep Dive](packages/httpvalidator.md).

### Converter Package

The converter package provides version conversion for OpenAPI Specification documents.

**Basic Conversion:**

```go
import "github.com/erraggy/oastools/converter"

// Convert OAS 2.0 to 3.0.3
result, err := converter.ConvertWithOptions(
    converter.WithFilePath("swagger.yaml"),
    converter.WithTargetVersion("3.0.3"),
)
if err != nil {
    log.Fatal(err)
}

// Check for critical issues
if result.HasCriticalIssues() {
    fmt.Printf("Conversion had %d critical issues\n", result.CriticalCount)
    for _, issue := range result.Issues {
        if issue.Severity == converter.SeverityCritical {
            fmt.Printf("  [CRITICAL] %s: %s\n", issue.Path, issue.Message)
        }
    }
}
```

**Handling Conversion Issues:**

```go
result, err := converter.ConvertWithOptions(
    converter.WithFilePath("swagger.yaml"),
    converter.WithTargetVersion("3.0.3"),
    converter.WithIncludeInfo(true), // Include informational messages
)

// Process issues by severity
for _, issue := range result.Issues {
    switch issue.Severity {
    case converter.SeverityCritical:
        fmt.Printf("CRITICAL: %s - %s\n", issue.Path, issue.Message)
        if issue.Context != "" {
            fmt.Printf("  Context: %s\n", issue.Context)
        }
    case converter.SeverityWarning:
        fmt.Printf("WARNING: %s - %s\n", issue.Path, issue.Message)
    case converter.SeverityInfo:
        fmt.Printf("INFO: %s - %s\n", issue.Path, issue.Message)
    }
}
```

**Writing Converted Output:**

```go
import (
    "encoding/json"
    "log"
    "os"

    "github.com/erraggy/oastools/converter"
    "github.com/erraggy/oastools/parser"
)

result, err := converter.ConvertWithOptions(
    converter.WithFilePath("swagger.yaml"),
    converter.WithTargetVersion("3.0.3"),
)
if err != nil {
    log.Fatal(err)
}

// Write in the format of the input
var output []byte
if result.SourceFormat == parser.SourceFormatJSON {
    output, _ = json.MarshalIndent(result.Document, "", "  ")
} else {
    output, _ = result.ToParseResult().MarshalOrderedYAML()
}

os.WriteFile("openapi.yaml", output, 0600)
```

Converting OAS 2.0 to 3.x renames any component name OAS 3.x forbids (for example `*Pet` becomes `Pet`) and rewrites its references; each rename is a warning naming the old and new name.

### Joiner Package

The joiner package provides joining for multiple OpenAPI Specification documents.

**Basic Joining:**

```go
import "github.com/erraggy/oastools/joiner"

// Join with default configuration
result, err := joiner.JoinWithOptions(
    joiner.WithFilePaths("base.yaml", "extension.yaml"),
)
if err != nil {
    log.Fatal(err)
}

// Write result to file
j := joiner.New(joiner.DefaultConfig())
j.WriteResult(result, "merged.yaml")
```

**Custom Collision Strategies:**

```go
// Different strategies for different component types.
// Always start from DefaultConfig: a bare JoinerConfig{} leaves required
// fields at their zero values, which joiner/doc.go calls out explicitly.
config := joiner.DefaultConfig()
config.DefaultStrategy = joiner.StrategyFailOnCollision
config.PathStrategy = joiner.StrategyFailOnPaths      // Fail on path collisions
config.SchemaStrategy = joiner.StrategyAcceptLeft     // Keep first schema
config.ComponentStrategy = joiner.StrategyAcceptRight // Keep last component
config.ExtensionStrategy = joiner.StrategyAcceptLeft  // Keep first x- value on the root and components
// Or, for joining many documents that mostly agree: merge schemas that are
// interchangeable and rename the rest, never failing on a collision.
// config.SchemaStrategy = joiner.StrategyDeduplicateOrRename
config.DeduplicateTags = true
config.MergeArrays = true

result, err := joiner.JoinWithOptions(
    joiner.WithFilePaths("base.yaml", "ext.yaml"),
    joiner.WithConfig(config),
)
```

**Joining Pre-Parsed Documents (54x faster):**

```go
// Parse documents once
docs := make([]parser.ParseResult, 0)
for _, path := range []string{"api1.yaml", "api2.yaml", "api3.yaml"} {
    result, err := parser.ParseWithOptions(
        parser.WithFilePath(path),
        parser.WithValidateStructure(true),
    )
    if err != nil {
        log.Fatal(err)
    }
    docs = append(docs, *result)
}

// Join parsed documents
config := joiner.DefaultConfig()
j := joiner.New(config)
result, err := j.JoinParsed(docs)
```

**Processing Join Warnings:**

```go
result, err := joiner.JoinWithOptions(
    joiner.WithFilePaths("base.yaml", "ext.yaml"),
    joiner.WithConfig(joiner.DefaultConfig()),
)

if len(result.Warnings) > 0 {
    fmt.Printf("Join completed with %d warnings:\n", len(result.Warnings)+result.OmittedWarnings)
    for _, warning := range result.Warnings {
        fmt.Printf("  - %s\n", warning)
    }
}

if result.CollisionCount > 0 {
    fmt.Printf("Resolved %d collisions\n", result.CollisionCount)
}
```

**Semantic Deduplication:**

Semantic deduplication identifies structurally identical schemas across documents and consolidates them to reduce duplication:

```go
// Enable semantic deduplication to consolidate identical schemas
config := joiner.DefaultConfig()
config.DefaultStrategy = joiner.StrategyAcceptLeft
config.SemanticDeduplication = true   // Enable schema deduplication
config.EquivalenceMode = "deep"       // Use deep structural comparison
config.DeduplicateTags = true
config.MergeArrays = true

j := joiner.New(config)
result, err := j.Join([]string{"api1.yaml", "api2.yaml", "api3.yaml"})
if err != nil {
    log.Fatal(err)
}

// Semantic deduplication consolidates identical schemas:
// - Schemas with identical structure are detected via FNV-1a hashing
// - Equivalent names that one schema tree references are kept apart, so a
//   Shipment requiring both an OriginAddress and a DestinationAddress keeps
//   both names (see "Semantic Deduplication" in the joiner deep dive)
// - Under the default "remove" mode the alphabetically-first name is canonical,
//   unless a rename invented it and a name a document declared is available
//   (see "Which Name Survives" in the joiner deep dive), and all $ref
//   references are automatically rewritten
// - Warnings indicate how many duplicates were consolidated
// - DeduplicationScope decides which names may fold into that canonical name:
//   "all" (default) folds any equivalent name, "generated-only" folds only the
//   names a collision rename generated and leaves every declared name alone
// - DeduplicationMode decides what becomes of a folded name: "remove" (default)
//   removes it, "pointer" keeps it as a $ref to the survivor. See
//   joiner.WithDeduplicationMode, which documents the survivor rule each uses
```

**Sizing a Deduplication Before Enabling It:**

```go
config := joiner.DefaultConfig()
config.SemanticDeduplication = true
config.DeduplicationReport = true

j := joiner.New(config)
result, err := j.Join([]string{"api1.yaml", "api2.yaml"})
if err != nil {
    log.Fatal(err)
}

// Each consolidation names its survivor and what folded into it. Generated
// reports whether a collision rename produced the name, which is what a diff
// against the inputs cannot tell you.
for _, consolidation := range result.Consolidations {
    fmt.Printf("%s (generated: %t)\n", consolidation.Survivor, consolidation.SurvivorGenerated)
    for _, folded := range consolidation.Folded {
        fmt.Printf("  folded %s (generated: %t)\n", folded.Name, folded.Generated)
    }
}
```

**Operation-Aware Schema Renaming:**

When joining programmatically generated specs (e.g., from frameworks like Huma), schemas often have generic names like "Response" or "Request". Operation-aware renaming uses API structure context to generate meaningful names:

```go
// Enable operation context for rich rename templates
config := joiner.DefaultConfig()
config.SchemaStrategy = joiner.StrategyRenameRight
config.OperationContext = true  // Build reference graph
config.RenameTemplate = "{{.OperationID | pascalCase}}{{.Name}}"

j := joiner.New(config)
result, err := j.Join([]string{"users-api.yaml", "orders-api.yaml"})

// Colliding "Response" schemas become:
// - Response (from users-api, kept)
// - CreateOrderResponse (from orders-api, renamed using operationId)
```

Template functions available:

- **Path extraction**: `pathResource` (first non-parameter segment), `pathLast` (last non-parameter segment)
- **Case conversion**: `pascalCase`, `camelCase`, `snakeCase`, `kebabCase`
- **Conditionals**: `default` (fallback value), `coalesce` (first non-empty)

Example template using path context:

```go
config.RenameTemplate = "{{.Path | pathResource | pascalCase}}{{.Name}}"
// /orders/{id} + "Response" → OrdersResponse
```

**Collision Handler Callbacks:**

For fine-grained control over collision resolution, register a collision handler callback. The handler is invoked for each collision with full context, allowing custom decisions or observation:

```go
// Observe-only handler: log collisions but use configured strategy
result, err := joiner.JoinWithOptions(
    joiner.WithFilePaths("users-api.yaml", "billing-api.yaml"),
    joiner.WithCollisionHandler(func(c joiner.CollisionContext) (joiner.CollisionResolution, error) {
        log.Printf("Collision detected: %s %q (%s vs %s)\n",
            c.Type, c.Name, c.LeftSource, c.RightSource)
        return joiner.ContinueWithStrategy(), nil  // Defer to configured strategy
    }),
)
```

Handle only specific collision types:

```go
// Only handle schema collisions, let others use configured strategy
result, err := joiner.JoinWithOptions(
    joiner.WithFilePaths("users-api.yaml", "billing-api.yaml"),
    joiner.WithCollisionHandlerFor(func(c joiner.CollisionContext) (joiner.CollisionResolution, error) {
        if c.Name == "Error" {
            return joiner.AcceptLeft(), nil  // Always keep left Error schema
        }
        return joiner.ContinueWithStrategy(), nil
    }, joiner.CollisionTypeSchema),
)
```

Resolution actions available:

- `ContinueWithStrategy()` - Defer to the configured collision strategy
- `AcceptLeft()` - Keep the value from the left (earlier) document
- `AcceptRight()` - Keep the value from the right (later) document
- `Rename()` - Rename the right value using the configured template (schema collisions only)
- `Deduplicate()` - Treat the two values as equivalent: keep the left one and discard the right, with no comparison
- `Fail()` - Fail the join operation with an error
- `UseCustomValue(value)` - Use a custom-provided value (schema and path collisions only)

The `CollisionContext` provides: Type, Name, JSONPath, LeftSource/RightSource, LeftLocation/RightLocation, LeftValue/RightValue, RenameInfo (the operation context, when enabled), and ConfiguredStrategy (the strategy that applies if the handler defers).

> 📚 **Deep Dive:** For comprehensive examples and advanced patterns, see the [Joiner Deep Dive](packages/joiner.md).

### Differ Package

The differ package provides OpenAPI specification comparison and breaking change detection.

**Basic Diff:**

```go
import "github.com/erraggy/oastools/differ"

// Simple diff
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
```

**Breaking Change Detection:**

```go
// Enable breaking change detection
result, err := differ.DiffWithOptions(
    differ.WithSourceFilePath("api-v1.yaml"),
    differ.WithTargetFilePath("api-v2.yaml"),
    differ.WithMode(differ.ModeBreaking),
    differ.WithIncludeInfo(true),
)

if result.HasBreakingChanges {
    fmt.Printf("⚠️  Found %d breaking changes!\n", result.BreakingCount)
}

fmt.Printf("Summary: %d breaking, %d warnings, %d info\n",
    result.BreakingCount, result.WarningCount, result.InfoCount)
```

**Diffing Pre-Parsed Documents (28x faster):**

```go
// Parse documents once
source, _ := parser.ParseWithOptions(
    parser.WithFilePath("api-v1.yaml"),
    parser.WithValidateStructure(true),
)
target, _ := parser.ParseWithOptions(
    parser.WithFilePath("api-v2.yaml"),
    parser.WithValidateStructure(true),
)

// Compare parsed documents
result, err := differ.DiffWithOptions(
    differ.WithSourceParsed(*source),
    differ.WithTargetParsed(*target),
    differ.WithMode(differ.ModeBreaking),
)
```

**Grouping Changes by Category:**

```go
result, _ := differ.DiffWithOptions(
    differ.WithSourceFilePath("api-v1.yaml"),
    differ.WithTargetFilePath("api-v2.yaml"),
    differ.WithMode(differ.ModeBreaking),
)

// Group changes by category
categories := make(map[differ.ChangeCategory][]differ.Change)
for _, change := range result.Changes {
    categories[change.Category] = append(categories[change.Category], change)
}

// Process each category
categoryOrder := []differ.ChangeCategory{
    differ.CategoryEndpoint,
    differ.CategoryOperation,
    differ.CategoryParameter,
    differ.CategoryRequestBody,
    differ.CategoryResponse,
    differ.CategorySchema,
    differ.CategorySecurity,
    differ.CategoryServer,
    differ.CategoryInfo,
    differ.CategoryExtension,
}

for _, category := range categoryOrder {
    changes := categories[category]
    if len(changes) > 0 {
        fmt.Printf("\n%s Changes (%d):\n", category, len(changes))
        for _, change := range changes {
            fmt.Printf("  %s\n", change.String())
        }
    }
}
```

**Configurable Breaking Change Rules:**

```go
// Customize which changes are considered breaking
rules := &differ.BreakingRulesConfig{
    Operation: &differ.OperationRules{
        // Downgrade operationId changes from warning to info
        OperationIDModified: &differ.BreakingChangeRule{
            Severity: differ.SeverityPtr(differ.SeverityInfo),
        },
    },
    Server: &differ.ServerRules{
        // Ignore removed servers entirely
        Removed: &differ.BreakingChangeRule{
            Ignore: true,
        },
    },
}

result, err := differ.DiffWithOptions(
    differ.WithSourceFilePath("v1.yaml"),
    differ.WithTargetFilePath("v2.yaml"),
    differ.WithMode(differ.ModeBreaking), // rules apply only in breaking mode
    differ.WithBreakingRules(rules),
)

// Not every rule takes effect yet; see the Differ Deep Dive.
// Or use preset configurations:
// - differ.DefaultRules() - built-in defaults
// - differ.StrictRules() - elevates warnings to errors
// - differ.LenientRules() - downgrades some errors to warnings
```

> 📚 **Deep Dive:** For comprehensive examples and advanced patterns, see the [Differ Deep Dive](packages/differ.md).

### Generator Package

The generator package creates idiomatic Go code for API clients and server stubs from OpenAPI specifications.

**Basic Code Generation:**

```go
import "github.com/erraggy/oastools/generator"

// Generate client and server code
result, err := generator.GenerateWithOptions(
    generator.WithFilePath("openapi.yaml"),
    generator.WithPackageName("petstore"),
    generator.WithClient(true),
    generator.WithServer(true),
)
if err != nil {
    log.Fatal(err)
}

// Write generated files to output directory
if err := result.WriteFiles("./generated"); err != nil {
    log.Fatal(err)
}

fmt.Printf("Generated %d files\n", len(result.Files))
fmt.Printf("Types: %d, Operations: %d\n", result.GeneratedTypes, result.GeneratedOperations)
```

**Types-Only Generation:**

```go
// Generate only type definitions from schemas
result, err := generator.GenerateWithOptions(
    generator.WithFilePath("openapi.yaml"),
    generator.WithPackageName("models"),
    generator.WithTypes(true),
    generator.WithClient(false),
    generator.WithServer(false),
)
```

**Configuration Options:**

```go
g := generator.New()
g.PackageName = "api"
g.GenerateClient = true
g.GenerateServer = true
g.GenerateTypes = true      // Always true when client or server enabled
g.UsePointers = true        // Use pointers for optional fields
g.IncludeValidation = true  // Add validation tags
g.StrictMode = false        // Fail on generation issues
g.IncludeInfo = true        // Include info messages

result, err := g.Generate("openapi.yaml")
if err != nil {
    log.Fatal(err)
}

// Access generated files
for _, file := range result.Files {
    fmt.Printf("%s: %d bytes\n", file.Name, len(file.Content))
}

// Check for critical issues
if result.HasCriticalIssues() {
    fmt.Printf("Warning: %d critical issue(s)\n", result.CriticalCount)
}
```

**Handling Generation Issues:**

```go
result, err := generator.GenerateWithOptions(
    generator.WithFilePath("openapi.yaml"),
    generator.WithPackageName("api"),
    generator.WithClient(true),
)

if err != nil {
    log.Fatal(err)
}

// Process issues by severity
for _, issue := range result.Issues {
    switch issue.Severity {
    case generator.SeverityCritical:
        fmt.Printf("CRITICAL [%s]: %s\n", issue.Path, issue.Message)
    case generator.SeverityWarning:
        fmt.Printf("WARNING [%s]: %s\n", issue.Path, issue.Message)
    case generator.SeverityInfo:
        fmt.Printf("INFO [%s]: %s\n", issue.Path, issue.Message)
    }
}
```

**Security Code Generation:**

```go
// Generate client with security helpers
result, err := generator.GenerateWithOptions(
    generator.WithFilePath("openapi.yaml"),
    generator.WithPackageName("api"),
    generator.WithClient(true),
    generator.WithSecurity(true),  // Generate security helpers
)

// The generated security_helpers.go contains ClientOption functions. Each name
// begins with the name of the security scheme, here apiKey, basicAuth,
// bearerToken, OAuth2 and oidc:
// - WithApiKeyAPIKey(key string) for apiKey (header) schemes
// - WithApiKeyAPIKeyQuery(key string) for apiKey (query) schemes
// - WithApiKeyAPIKeyCookie(key string) for apiKey (cookie) schemes
// - WithBasicAuthBasicAuth(username, password string) for HTTP basic auth
// - WithBearerTokenBearerToken(token string) for HTTP bearer auth
// - WithOAuth2OAuth2Token(token string) for OAuth2
// - WithOidcToken(token string) for OpenID Connect
```

**OAuth2 Flow Generation:**

```go
// Generate full OAuth2 client implementations
result, err := generator.GenerateWithOptions(
    generator.WithFilePath("openapi.yaml"),
    generator.WithPackageName("api"),
    generator.WithClient(true),
    generator.WithOAuth2Flows(true),
)

// Generated OAuth2 code includes:
// - {SchemeName}OAuth2Config struct
// - {SchemeName}OAuth2Client with flow methods
// - GetAuthorizationURL() for authorization code flow
// - ExchangeCode() to exchange codes for tokens
// - GeneratePKCEChallenge() for PKCE challenge generation
// - GetAuthorizationURLWithPKCE() for secure authorization with PKCE
// - ExchangeCodeWithPKCE() for token exchange with PKCE
// - GetClientCredentialsToken() for client credentials
// - RefreshToken() for token refresh
// - With{SchemeName}OAuth2AutoRefresh() ClientOption
```

**Credential Management:**

```go
// Generate credential provider interfaces
result, err := generator.GenerateWithOptions(
    generator.WithFilePath("openapi.yaml"),
    generator.WithPackageName("api"),
    generator.WithClient(true),
    generator.WithCredentialMgmt(true),
)

// Generated credential code includes:
// - CredentialProvider interface
// - MemoryCredentialProvider for testing
// - EnvCredentialProvider for environment variables
// - CredentialChain for fallback providers
// - WithCredentialProvider() ClientOption
```

**Security Enforcement (Server-Side):**

```go
// Generate the operations' security requirements and a validator.
// The file is written only when a client is generated too.
result, err := generator.GenerateWithOptions(
    generator.WithFilePath("openapi.yaml"),
    generator.WithPackageName("api"),
    generator.WithClient(true),
    generator.WithServer(true),
    generator.WithSecurityEnforce(true),
)

// Generated enforcement code includes:
// - SecurityRequirement struct
// - OperationSecurity map, keyed by the name of the operation's Go method
// - SecurityValidator, whose ValidateOperation says whether a scheme the
//   operation lists is configured with the scopes it needs
```

**OpenID Connect Discovery:**

```go
// Generate OIDC discovery client
result, err := generator.GenerateWithOptions(
    generator.WithFilePath("openapi.yaml"),
    generator.WithPackageName("api"),
    generator.WithClient(true),
    generator.WithOIDCDiscovery(true),
)

// Generated OIDC code includes:
// - OIDCConfiguration struct
// - OIDCDiscoveryClient for .well-known discovery
// - GetOAuth2ConfigFromOIDC() helper
```

**File Splitting for Large APIs:**

```go
// Configure file splitting for large APIs
result, err := generator.GenerateWithOptions(
    generator.WithFilePath("large-api.yaml"),
    generator.WithPackageName("api"),
    generator.WithClient(true),
    generator.WithMaxLinesPerFile(2000),
    generator.WithMaxTypesPerFile(200),
    generator.WithMaxOperationsPerFile(100),
    generator.WithSplitByTag(true),
    generator.WithSplitByPathPrefix(true),
)

// Files will be split based on:
// 1. Operation tags (e.g., client_users.go, client_orders.go)
// 2. Path prefixes, when the tags give one group (e.g., client_v1.go, client_v2.go)
// 3. Letter ranges of operationIds, when the path prefixes do too (e.g., client_a_f.go)
// Types used by several groups are in types.go
```

**README Generation:**

```go
// Generate documentation with the code
result, err := generator.GenerateWithOptions(
    generator.WithFilePath("openapi.yaml"),
    generator.WithPackageName("api"),
    generator.WithClient(true),
    generator.WithReadme(true),
)

// README.md includes:
// - API overview and version
// - Generated file descriptions
// - Security configuration examples
// - Regeneration command
```

> 📚 **Deep Dive:** For comprehensive examples and advanced patterns, see the [Generator Deep Dive](packages/generator.md).

**Server Extensions:**

Generate a complete server framework with validation, routing, and testing support:

```go
// Generate server with all extensions
result, err := generator.GenerateWithOptions(
    generator.WithFilePath("openapi.yaml"),
    generator.WithPackageName("api"),
    generator.WithServer(true),
    generator.WithServerAll(), // Enable all server extensions
)
```

Server extension options:

- `WithServerResponses(true)`: Typed response writers with `Status*()` methods
- `WithServerBinder(true)`: Request parameter binding using httpvalidator
- `WithServerMiddleware(true)`: Validation middleware for request/response validation
- `WithServerRouter("stdlib")` or `WithServerRouter("chi")`: HTTP router generation with path matching
- `WithServerStubs(true)`: Configurable stub implementations for testing
- `WithServerEmbedSpec(true)`: Accepted, but it currently changes nothing in the generated code; the router, binder and middleware take the parsed specification as an argument

Generated server extension files:

- `server_responses.go`: Per-operation response types with `WriteTo()` methods
- `server_binder.go`: `RequestBinder` with `Bind{Operation}Request()` methods
- `server_middleware.go`: `ValidationMiddleware` with configurable error handling
- `server_router.go`: `ServerRouter` implementing `http.Handler`, which serves each path under the base path the document declares
- `server_stubs.go`: `StubServer` with configurable function fields for testing

Example router setup with error logging:

```go
// Create router with validation middleware and error logging
middleware, _ := ValidationMiddleware(parsed)
router, _ := NewServerRouter(server, parsed,
    WithMiddleware(middleware),
    WithErrorHandler(func(r *http.Request, err error) {
        log.Printf("Handler error: %s %s: %v", r.Method, r.URL.Path, err)
    }),
)
http.ListenAndServe(":8080", router)
```

**Chi router alternative:** For projects using [chi](https://github.com/go-chi/chi), use `WithServerRouter("chi")`:

```go
result, _ := generator.GenerateWithOptions(
    generator.WithFilePath("openapi.yaml"),
    generator.WithPackageName("api"),
    generator.WithServer(true),
    generator.WithServerRouter("chi"), // Generate chi-based router
)
```

`NewChiRouter` serves each path under the base path the document declares, and `NewChiRouterAt(server, prefix)` under another one, such as `""` for a router mounted in a parent router. The chi router provides native path parameter extraction via `chi.URLParam()` and integrates with chi's middleware ecosystem.

### Builder Package

The builder package enables programmatic construction of OpenAPI specifications with reflection-based schema generation from Go types.

**Basic Construction:**

```go
import (
    "net/http"
    "github.com/erraggy/oastools/builder"
    "github.com/erraggy/oastools/parser"
)

// Define Go types for your API
type User struct {
    ID   int64  `json:"id" oas:"description=Unique user identifier"`
    Name string `json:"name" oas:"minLength=1,maxLength=100"`
    Email string `json:"email" oas:"format=email"`
}

type Error struct {
    Code    int    `json:"code" oas:"description=HTTP status code"`
    Message string `json:"message" oas:"description=Error message"`
}

// Build OAS 3.0 specification
spec := builder.New(parser.OASVersion300).
    SetTitle("User API").
    SetVersion("1.0.0").
    SetDescription("Simple user management API").
    AddOperation(http.MethodGet, "/users/{id}",
        builder.WithOperationID("getUserByID"),
        builder.WithDescription("Get a user by ID"),
        builder.WithPathParam("id", "string", builder.WithParamDescription("User ID")),
        builder.WithResponse(http.StatusOK, User{}),
        builder.WithResponse(http.StatusNotFound, Error{}),
    ).
    AddOperation(http.MethodPost, "/users",
        builder.WithOperationID("createUser"),
        builder.WithRequestBody("application/json", User{}, builder.WithRequestDescription("Create user request")),
        builder.WithResponse(http.StatusCreated, User{}),
        builder.WithResponse(http.StatusBadRequest, Error{}),
    )

// Build the document as YAML (or as JSON with MarshalJSON)
data, err := spec.MarshalYAML()
if err != nil {
    log.Fatal(err)
}
fmt.Println(string(data))
```

**OAS Version Selection:**

```go
// Build for OAS 3.2.1 (latest)
spec := builder.New(parser.OASVersion321)

// Build for OAS 3.1.x
spec := builder.New(parser.OASVersion310)

// Build for OAS 3.0.x
spec := builder.New(parser.OASVersion300)

// Build for OAS 2.0 (Swagger)
spec := builder.New(parser.OASVersion20)
```

**Schema Generation from Go Types:**

```go
// Builder automatically generates JSON Schema from Go types
// Struct tags control schema properties:

type Product struct {
    ID          int64     `json:"id" oas:"description=Product ID"`
    Name        string    `json:"name" oas:"minLength=1,maxLength=255"`
    Price       float64   `json:"price" oas:"minimum=0"`
    Description string    `json:"description" oas:"maxLength=1000"`
    Tags        []string  `json:"tags" oas:"maxItems=10"`
    Active      bool      `json:"active" oas:"description=Is product active"`
    CreatedAt   time.Time `json:"created_at" oas:"format=date-time"`
}

// Builder generates the schema, spelled for the OAS version it was created with:
// - Infers types from struct field types
// - Applies constraints from oas tags
// - Handles nested structs, arrays, and time.Time
// - Generates descriptions and format hints
```

**Semantic Deduplication:**

Enable semantic deduplication to automatically consolidate structurally identical schemas:

```go
import (
    "net/http"
    "github.com/erraggy/oastools/builder"
    "github.com/erraggy/oastools/parser"
)

// Types that are structurally identical
type UserID struct {
    Value int64 `json:"value"`
}
type CustomerID struct {
    Value int64 `json:"value"`
}

// Enable semantic deduplication
spec := builder.New(parser.OASVersion320,
    builder.WithSemanticDeduplication(true),
).
    SetTitle("API").
    SetVersion("1.0.0").
    AddOperation(http.MethodGet, "/users/{id}",
        builder.WithResponse(http.StatusOK, UserID{}),
    ).
    AddOperation(http.MethodGet, "/customers/{id}",
        builder.WithResponse(http.StatusOK, CustomerID{}),
    )

doc, err := spec.BuildOAS3()
// Result: Only 1 schema instead of 2, with $refs automatically rewritten
//
// UserID and CustomerID are reached from separate operations, so nothing
// depends on telling them apart and they consolidate. Had one schema
// referenced both, both names would survive.
```

**Custom Field Processors:**

For libraries that need to support custom struct tag conventions (e.g., migrating from other OpenAPI libraries), use `WithSchemaFieldProcessor`:

```go
// Support legacy standalone tags like `description:"..."`
processor := func(schema *parser.Schema, field reflect.StructField) *parser.Schema {
    if desc := field.Tag.Get("description"); desc != "" {
        schema.Description = desc
    }
    return schema
}

spec := builder.New(parser.OASVersion320,
    builder.WithSchemaFieldProcessor(processor),
)
```

Multiple processors can be composed:

```go
composed := builder.ComposeSchemaFieldProcessors(descProcessor, enumProcessor)
spec := builder.New(parser.OASVersion320, builder.WithSchemaFieldProcessor(composed))
```

**Vendor Extensions:**

```go
// Add vendor extensions (x-* fields) to operations, parameters, responses, and request bodies
spec.AddOperation(http.MethodGet, "/users",
    builder.WithOperationExtension("x-rate-limit", 100),
    builder.WithQueryParam("limit", int32(0),
        builder.WithParamExtension("x-ui-widget", "slider"),
    ),
    builder.WithResponse(http.StatusOK, []User{},
        builder.WithResponseExtension("x-cache-ttl", 3600),
    ),
)

spec.AddOperation(http.MethodPost, "/users",
    builder.WithRequestBody("application/json", User{},
        builder.WithRequestBodyExtension("x-codegen-request-body-name", "user"),
    ),
)
```

**OAS 2.0 Specific Options:**

```go
// OAS 2.0 supports operation-level consumes/produces and special parameter options
spec := builder.New(parser.OASVersion20).
    SetTitle("API").
    SetVersion("1.0.0").
    AddOperation(http.MethodPost, "/users",
        builder.WithConsumes("application/json", "application/xml"),
        builder.WithProduces("application/json"),
        builder.WithQueryParam("tags", []string{},
            builder.WithParamCollectionFormat("csv"),  // csv, ssv, tsv, pipes, multi
            builder.WithParamAllowEmptyValue(true),
        ),
        builder.WithRequestBody("application/json", User{}),
        builder.WithResponse(http.StatusOK, User{}),
    )
```

**Explicit Type and Format Overrides:**

```go
// Override inferred type/format when Go types don't map directly to desired OpenAPI schema
spec.AddOperation(http.MethodGet, "/users/{user_id}",
    builder.WithPathParam("user_id", "",
        builder.WithParamFormat("uuid"),  // String with UUID format
    ),
    builder.WithQueryParam("version", 0,
        builder.WithParamType("integer"),
        builder.WithParamFormat("int64"),
    ),
)

// Full schema override for complex types
spec.AddOperation(http.MethodGet, "/items",
    builder.WithQueryParam("ids", nil,
        builder.WithParamSchema(&parser.Schema{
            Type:  "array",
            Items: &parser.Schema{Type: "string", Format: "uuid"},
        }),
    ),
)
```

**Multiple Content Types:**

```go
// OAS 3.x: Multiple content types for request body and responses
spec.AddOperation(http.MethodPost, "/users",
    builder.WithRequestBodyContentTypes(
        []string{"application/json", "application/xml"},
        User{},
    ),
    builder.WithResponseContentTypes(http.StatusOK,
        []string{"application/json", "application/xml"},
        User{},
    ),
)
```

> 📚 **Deep Dive:** For comprehensive examples and advanced patterns, see the [Builder Deep Dive](packages/builder.md).

### Overlay Package

The overlay package applies OpenAPI Overlay Specification v1.0.0 transformations to OpenAPI documents using JSONPath targeting.

**Basic Usage:**

```go
import "github.com/erraggy/oastools/overlay"

// Apply overlay with functional options
result, err := overlay.ApplyWithOptions(
    overlay.WithSpecFilePath("openapi.yaml"),
    overlay.WithOverlayFilePath("changes.yaml"),
)
if err != nil {
    log.Fatal(err)
}

fmt.Printf("Applied %d actions\n", result.ActionsApplied)
```

**Creating Overlays Programmatically:**

```go
// Create an overlay to update API metadata
o := &overlay.Overlay{
    Version: "1.0.0",
    Info: overlay.Info{
        Title:   "Update API Title",
        Version: "1.0.0",
    },
    Actions: []overlay.Action{
        {
            Target: "$.info",
            Update: map[string]any{
                "title":         "Production API",
                "x-environment": "production",
            },
        },
        {
            Target: "$.paths[?@.x-internal==true]",
            Remove: true,
        },
    },
}

result, err := overlay.ApplyWithOptions(
    overlay.WithSpecFilePath("openapi.yaml"),
    overlay.WithOverlayParsed(o),
)
```

**Dry-Run Mode (Preview Changes):**

```go
// Preview changes without applying
dryResult, err := overlay.DryRunWithOptions(
    overlay.WithSpecFilePath("openapi.yaml"),
    overlay.WithOverlayFilePath("changes.yaml"),
)
if err != nil {
    log.Fatal(err)
}

fmt.Printf("Would apply: %d actions\n", dryResult.WouldApply)
fmt.Printf("Would skip: %d actions\n", dryResult.WouldSkip)
for _, change := range dryResult.Changes {
    fmt.Printf("  - %s %d nodes at %s\n", change.Operation, change.MatchCount, change.Target)
}
```

**Validating Overlay Documents:**

```go
o, err := overlay.ParseOverlayFile("overlay.yaml")
if err != nil {
    log.Fatal(err)
}

errs := overlay.Validate(o)
if len(errs) > 0 {
    for _, err := range errs {
        fmt.Printf("Validation error: %s\n", err.Message)
    }
}
```

**Advanced JSONPath Targeting:**

```go
// The overlay package supports various JSONPath expressions:

// Recursive descent - find all descriptions at any depth
{Target: "$..description", Update: "Updated description"}

// Compound filters with AND
{Target: "$.paths[?@.deprecated==true && @.x-internal==true]", Remove: true}

// Compound filters with OR
{Target: "$.paths[?@.deprecated==true || @.x-obsolete==true]", Remove: true}

// Whether a member is there, whatever its value (! before @ asks for the opposite)
{Target: "$.paths[?@.x-internal]", Remove: true}

// Wildcard selectors
{Target: "$.paths.*.get", Update: map[string]any{"x-cached": true}}
```

### Walker Package

The walker package provides document traversal with typed handlers for OpenAPI specifications.

**Basic Traversal:**

```go
import (
    "github.com/erraggy/oastools/parser"
    "github.com/erraggy/oastools/walker"
)

// Parse document once
result, _ := parser.ParseWithOptions(parser.WithFilePath("openapi.yaml"))

// Walk with handlers - WalkContext provides method, path template, etc.
var operationCount int
err := walker.Walk(result,
    walker.WithOperationHandler(func(wc *walker.WalkContext, op *parser.Operation) walker.Action {
        // wc.Method contains HTTP method (get, post, etc.)
        // wc.PathTemplate contains the URL path template
        operationCount++
        return walker.Continue
    }),
)
```

**Flow Control:**

```go
// Skip internal paths - WalkContext.PathTemplate available in path handlers
walker.Walk(result,
    walker.WithPathHandler(func(wc *walker.WalkContext, pi *parser.PathItem) walker.Action {
        if strings.HasPrefix(wc.PathTemplate, "/internal") {
            return walker.SkipChildren
        }
        return walker.Continue
    }),
)

// Stop on first match - WalkContext.JSONPath shows location in document
var found *parser.Schema
walker.Walk(result,
    walker.WithSchemaHandler(func(wc *walker.WalkContext, schema *parser.Schema) walker.Action {
        if schema.Title == "Target" {
            found = schema
            return walker.Stop
        }
        return walker.Continue
    }),
)
```

**Mutation Support:**

```go
// Handlers receive pointers for in-place modification
walker.Walk(result,
    walker.WithSchemaHandler(func(wc *walker.WalkContext, schema *parser.Schema) walker.Action {
        if schema.Extra == nil {
            schema.Extra = make(map[string]any)
        }
        schema.Extra["x-processed"] = true
        return walker.Continue
    }),
)
```

> **Deep Dive:** For comprehensive examples including cycle detection, depth limiting, and all handler types, see the [Walker Deep Dive](packages/walker.md).

**Advanced Features:**

The walker package also supports:

- **Parent Tracking**: Access ancestor nodes with `WithParentTracking()` and helper methods like `ParentSchema()`, `ParentOperation()`
- **Post-Visit Handlers**: Process nodes after their children with `WithSchemaPostHandler()`, `WithOperationPostHandler()`, etc.
- **Reference Tracking**: Track `$ref` values with `WithRefHandler()` for reference analysis. Use `WithMapRefTracking()` to also detect refs in `map[string]any` structures within polymorphic schema fields (needed only for hand-constructed or externally produced documents, since the parser promotes these fields to `*parser.Schema`)
- **Lazy Paths**: Leave the text of `JSONPath` out with `WithLazyPaths()` and ask for a place with `wc.Path()`, for a document with very long names. The `Collect` functions return an error once the paths they keep hold more than 64 MiB; `WithMaxPathBytes()` sets another limit

## Advanced Patterns

### Parse-Once Pattern

For workflows that process the same document multiple times, parse once and reuse the result:

```go
// Parse once
parseResult, err := parser.ParseWithOptions(
    parser.WithFilePath("openapi.yaml"),
    parser.WithValidateStructure(true),
)
if err != nil {
    log.Fatal(err)
}

// Validate (25x faster than validator.Validate)
valResult, _ := validator.ValidateWithOptions(
    validator.WithParsed(*parseResult),
    validator.WithIncludeWarnings(true),
)

// Convert (21x faster than converter.Convert)
convResult, _ := converter.ConvertWithOptions(
    converter.WithParsed(*parseResult),
    converter.WithTargetVersion("3.0.3"),
)

// Diff against another parsed document (28x faster than differ.Diff)
targetResult, _ := parser.ParseWithOptions(parser.WithFilePath("api-v2.yaml"))
diffResult, _ := differ.DiffWithOptions(
    differ.WithSourceParsed(*parseResult),
    differ.WithTargetParsed(*targetResult),
)
```

### Package Chaining

After converting or joining documents, use `ToParseResult()` to chain the output with other packages:

**Converter to Validator/Joiner/Differ:**

```go
// Convert OAS 2.0 to OAS 3.1
convResult, err := converter.ConvertWithOptions(
    converter.WithFilePath("swagger.yaml"),
    converter.WithTargetVersion("3.1.0"),
)
if err != nil {
    log.Fatal(err)
}

// Chain to validator
v := validator.New()
valResult, _ := v.ValidateParsed(*convResult.ToParseResult())

// Or chain to joiner
j := joiner.New(joiner.DefaultConfig())
joinResult, _ := j.JoinParsed([]parser.ParseResult{
    *convResult.ToParseResult(),
    otherSpec,
})

// Or chain to differ
diffResult, _ := differ.DiffWithOptions(
    differ.WithSourceParsed(baseSpec),
    differ.WithTargetParsed(*convResult.ToParseResult()),
)
```

**Joiner to Validator/Converter/Differ:**

```go
// Join multiple documents
joinResult, err := joiner.JoinWithOptions(
    joiner.WithFilePaths("users-api.yaml", "orders-api.yaml"),
)
if err != nil {
    log.Fatal(err)
}

// Chain to validator
v := validator.New()
valResult, _ := v.ValidateParsed(*joinResult.ToParseResult())

// Or chain to converter
c := converter.New()
convResult, _ := c.ConvertParsed(*joinResult.ToParseResult(), "3.1.0")

// Or chain to fixer
fixResult, _ := fixer.FixWithOptions(
    fixer.WithParsed(*joinResult.ToParseResult()),
)
```

**Fixer to Validator/Converter/Joiner:**

```go
// Fix document
fixResult, err := fixer.FixWithOptions(
    fixer.WithFilePath("openapi.yaml"),
    fixer.WithInferTypes(true),
)
if err != nil {
    log.Fatal(err)
}

// Chain to validator
v := validator.New()
valResult, _ := v.ValidateParsed(*fixResult.ToParseResult())

// ToParseResult() carries through any errors no fix covers, and the converter
// and joiner both refuse such a document. Check before chaining into either.
if fixResult.HasParseErrors() {
    log.Fatal("the document has errors no fix covers")
}

// Or chain to converter
c := converter.New()
convResult, err := c.ConvertParsed(*fixResult.ToParseResult(), "3.1.0")

// Or chain to joiner with other specs
j := joiner.New(joiner.DefaultConfig())
joinResult, err := j.JoinParsed([]parser.ParseResult{
    *fixResult.ToParseResult(),
    otherSpec,
})
```

> **Tip:** When chaining multiple fixer passes, use `WithMutableInput(true)` on subsequent passes to skip the defensive copy. The `ToParseResult()` output of a pass that copied its input is a fresh document you already own, so in-place mutation is safe and avoids unnecessary allocations. After a dry run it holds the document you passed in, so do not hand that on with `WithMutableInput(true)` if you still need it.

**Overlay to Validator/Converter:**

```go
// Apply overlay transformations
applyResult, err := overlay.ApplyWithOptions(
    overlay.WithSpecFilePath("openapi.yaml"),
    overlay.WithOverlayFilePath("production.yaml"),
)
if err != nil {
    log.Fatal(err)
}

// Chain to validator
v := validator.New()
valResult, _ := v.ValidateParsed(*applyResult.ToParseResult())

// Or chain to converter
c := converter.New()
convResult, _ := c.ConvertParsed(*applyResult.ToParseResult(), "3.1.0")
```

**Validator to Converter/Differ (pass-through document):**

```go
// Validate document
valResult, err := validator.ValidateWithOptions(
    validator.WithFilePath("openapi.yaml"),
    validator.WithIncludeWarnings(true),
)
if err != nil {
    log.Fatal(err)
}

if valResult.Valid {
    // Chain validated document to converter
    c := converter.New()
    convResult, _ := c.ConvertParsed(*valResult.ToParseResult(), "3.1.0")
}
```

**Differ to Validator/Converter (target document):**

```go
// Compare API versions
diffResult, err := differ.DiffWithOptions(
    differ.WithSourceFilePath("api-v1.yaml"),
    differ.WithTargetFilePath("api-v2.yaml"),
    differ.WithMode(differ.ModeBreaking),
)
if err != nil {
    log.Fatal(err)
}

// Report breaking changes, then continue with target (new version)
if diffResult.HasBreakingChanges {
    fmt.Printf("⚠️  %d breaking changes\n", diffResult.BreakingCount)
}

// Chain the target (v2) to validator
v := validator.New()
valResult, _ := v.ValidateParsed(*diffResult.ToParseResult())

// ToParseResult() returns the TARGET document, enabling pipelines like:
// diff(v1, v2) → validate(v2) → convert(v2) → publish
```

**Source Naming for Pre-Parsed Documents:**

When joining pre-parsed documents, set meaningful `SourcePath` values for better collision reports:

```go
// Set meaningful names when parsing from bytes/readers
result, _ := parser.ParseWithOptions(
    parser.WithBytes(specData),
    parser.WithSourceName("users-api"),
)

// Or set SourcePath after parsing
result.SourcePath = "users-api"

// The joiner emits info-level warnings for documents with generic source names
// to help identify when source naming is needed for clear collision reports
```

### Error Handling

**Handling Parse Errors:**

```go
result, err := parser.ParseWithOptions(
    parser.WithFilePath("openapi.yaml"),
)

if err != nil {
    // File not found, network error, or YAML/JSON syntax error
    log.Fatalf("Failed to parse: %v", err)
}

if len(result.Errors) > 0 {
    // Document parsed but has structural errors
    fmt.Println("Document has structural errors:")
    for _, e := range result.Errors {
        fmt.Printf("  - %s\n", e)
    }
}
```

**Handling Conversion Errors:**

```go
result, err := converter.ConvertWithOptions(
    converter.WithFilePath("openapi.yaml"),
    converter.WithTargetVersion("2.0"),
)

if err != nil {
    // Parse error or unsupported conversion
    log.Fatalf("Conversion failed: %v", err)
}

// Check for critical issues (features that couldn't be converted)
for _, issue := range result.Issues {
    if issue.Severity == converter.SeverityCritical {
        fmt.Printf("CRITICAL: %s\n", issue.Message)
        // Decide whether to proceed or abort based on your requirements
    }
}
```

**Handling Join Errors:**

```go
result, err := joiner.JoinWithOptions(
    joiner.WithFilePaths("base.yaml", "ext.yaml"),
    joiner.WithConfig(joiner.DefaultConfig()),
)

if err != nil {
    switch {
    case strings.Contains(err.Error(), "collision"):
        fmt.Println("Path or schema collision detected")
        fmt.Println("Use a different collision strategy or resolve conflicts manually")
    case strings.Contains(err.Error(), "incompatible versions"):
        fmt.Println("Cannot join OAS 2.0 with OAS 3.x documents")
    default:
        log.Fatalf("Join failed: %v", err)
    }
}
```

### Working with Different OAS Versions

**Detecting OAS Version:**

```go
result, _ := parser.ParseWithOptions(
    parser.WithFilePath("spec.yaml"),
)

fmt.Printf("Version: %s\n", result.Version)        // the text the document declares, e.g., "3.0.3"
fmt.Printf("OAS Version: %s\n", result.OASVersion) // the parser.OASVersion constant, e.g., parser.OASVersion303; prints "3.0.3"

switch doc := result.Document.(type) {
case *parser.OAS2Document:
    // Swagger 2.0 specific handling
    fmt.Printf("Host: %s\n", doc.Host)
    fmt.Printf("BasePath: %s\n", doc.BasePath)
case *parser.OAS3Document:
    // OpenAPI 3.x specific handling
    for _, server := range doc.Servers {
        fmt.Printf("Server: %s\n", server.URL)
    }
}
```

**Version-Specific Validation:**

```go
result, _ := validator.ValidateWithOptions(
    validator.WithFilePath("spec.yaml"),
    validator.WithIncludeWarnings(true),
)

// Validation automatically applies version-specific rules
// OAS 2.0: validates against Swagger 2.0 specification
// OAS 3.x: validates against the 3.0, 3.1 or 3.2 specification the document declares.
// For example `type: [string, "null"]` is an error at 3.0 and valid from 3.1.
```

### HTTP Client Configuration

The parser supports custom HTTP clients for advanced use cases:

**Custom Timeout:**

```go
client := &http.Client{Timeout: 120 * time.Second}
result, err := parser.ParseWithOptions(
    parser.WithFilePath("https://api.example.com/openapi.yaml"),
    parser.WithHTTPClient(client),
)
```

**Corporate Proxy:**

```go
proxyURL, _ := url.Parse("http://proxy.corp.internal:8080")
client := &http.Client{
    Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)},
}
result, err := parser.ParseWithOptions(
    parser.WithFilePath("https://internal-api.corp/spec.yaml"),
    parser.WithHTTPClient(client),
)
```

**Authentication via Custom Transport:**

```go
type authTransport struct {
    token string
    base  http.RoundTripper
}

func (t *authTransport) RoundTrip(req *http.Request) (*http.Response, error) {
    req.Header.Set("Authorization", "Bearer "+t.token)
    return t.base.RoundTrip(req)
}

client := &http.Client{
    Transport: &authTransport{token: "secret", base: http.DefaultTransport},
}
result, err := parser.ParseWithOptions(
    parser.WithFilePath("https://api.example.com/openapi.yaml"),
    parser.WithHTTPClient(client),
)
```

**Connection Pooling:**

Reusing an HTTP client across multiple parse operations improves performance through connection pooling:

```go
// Create once, reuse many times
client := &http.Client{
    Timeout: 30 * time.Second,
    Transport: &http.Transport{
        MaxIdleConns:        100,
        MaxIdleConnsPerHost: 10,
        IdleConnTimeout:     90 * time.Second,
    },
}

// Use for multiple parses
result1, _ := parser.ParseWithOptions(parser.WithFilePath(url1), parser.WithHTTPClient(client))
result2, _ := parser.ParseWithOptions(parser.WithFilePath(url2), parser.WithHTTPClient(client))
```

**InsecureSkipVerify Interaction:**

When a custom client is provided, the `InsecureSkipVerify` option is ignored. Configure TLS on your client's transport instead:

```go
import (
    "crypto/tls"
    "net/http"
)

// Instead of WithInsecureSkipVerify(true), do:
client := &http.Client{
    Transport: &http.Transport{
        TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
    },
}
```

## Troubleshooting

### Common Issues

**"unable to detect OpenAPI version"**

The document doesn't specify a version. Add either:

- `openapi: "3.0.0"` (or another 3.x version) for OpenAPI 3.x
- `swagger: "2.0"` for Swagger 2.0

**"failed to resolve $ref ...: path traversal detected"**

File references resolve only inside the directory of the parsed file and its subdirectories. The reference is left as written and the message is added to `result.Warnings`. Ensure referenced files are within that directory.

**"incompatible versions: ... cannot be joined"**

An OAS 2.0 document joins only with other OAS 2.0 documents. OAS 3.x documents of different minor versions join with a warning, and the result declares the version of the first. Convert documents to a common version first.

**"collision in paths: '/users'"**

Two documents define the same path. Choose a collision strategy:

- `accept-left`: Keep the first definition
- `accept-right`: Keep the last definition
- `fail`: Abort the operation
- `fail-on-paths`: Allow schema collisions but fail on path collisions

### Performance Tips

1. **Use the Parse-Once pattern** for workflows that process the same document multiple times
2. **Disable reference resolution** when not needed: `parser.WithResolveRefs(false)`
3. **Disable validation during parsing** if you'll validate separately: `parser.WithValidateStructure(false)`
4. **Reuse instances** (Parser, Validator, Converter, Joiner, Differ) for processing multiple files

### Getting Help

- **API Documentation**: [pkg.go.dev/github.com/erraggy/oastools](https://pkg.go.dev/github.com/erraggy/oastools)
- **GitHub Issues**: [https://github.com/erraggy/oastools/issues](https://github.com/erraggy/oastools/issues)
- **Breaking Change Semantics**: See [breaking-changes.md](breaking-changes.md)
- **Performance Details**: See the [whitepaper performance section](whitepaper.md#17-performance-analysis)
