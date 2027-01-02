<a id="top"></a>

# Validator Package Deep Dive

!!! tip "Try it Online"
    No installation required! [Try the validator in your browser →](https://oastools.robnrob.com/validate)

## Table of Contents

- [Overview](#overview)
- [Key Concepts](#key-concepts)
- [API Styles](#api-styles)
- [Practical Examples](#practical-examples)
- [Validation Coverage](#validation-coverage)
- [Validation Result Structure](#validation-result-structure)
  - [Operation Context](#operation-context)
- [Configuration Reference](#configuration-reference)
- [Source Map Integration](#source-map-integration)
- [Package Chaining](#package-chaining)
- [Best Practices](#best-practices)

---

The [`validator`](https://pkg.go.dev/github.com/erraggy/oastools/validator) package performs comprehensive validation of OpenAPI Specification documents against their declared version. It checks structural correctness, semantic constraints, format compliance, and best practices, producing detailed error reports with specification references for every issue found.

## Overview

Validation ensures your OpenAPI documents are correct before using them for code generation, documentation, or API gateway configuration. The validator catches issues ranging from missing required fields to invalid reference targets, malformed URLs, and inconsistent parameter declarations.

The validator supports OAS 2.0 through OAS 3.2.1, automatically adapting its rules to match the declared specification version. Each validation error includes a reference to the relevant section of the OpenAPI Specification, making it easy to understand why something is flagged and how to fix it.

[↑ Back to top](#top)

## Key Concepts

### Validation vs Parsing

Understanding the distinction between parsing and validation is important. The parser converts YAML or JSON into structured Go types, performing basic syntax checking but minimal semantic validation. The validator then examines the parsed structure for specification compliance.

This separation allows you to parse a document (which might have validation errors) to understand its structure, then validate it to identify issues. It also enables the 25x performance improvement when using `ValidateParsed` on pre-parsed documents.

### Severity Levels

Validation issues are categorized by severity, helping you prioritize fixes and configure appropriate behavior for your workflow.

**SeverityError** indicates specification violations that make the document invalid according to the OpenAPI Specification. These must be fixed for the document to be compliant.

**SeverityWarning** indicates best practice violations or recommendations that don't prevent the document from being technically valid but may cause issues with tooling or API consumers. Examples include operations without descriptions, trailing slashes in paths, deprecated patterns, an enum member no instance can match (a member of the wrong type, or a NaN or infinity in a number enum), or bounds that contradict each other (`minimum` above `maximum`, `minLength` above `maxLength`).

**SeverityInfo** indicates informational messages that may be useful for debugging or understanding validator behavior but don't require action.

**SeverityCritical** indicates severe issues that prevent further processing. These are rare and typically indicate fundamental document problems.

### Strict Mode

By default, the validator reports errors separately from warnings, and a document is considered valid if it has no errors (warnings are allowed). Strict mode adds checks beyond what the specification requires: a warning for a numeric status code the HTTP RFCs do not define, and a warning for an operation with no 2XX or default response. It does not change which issues are errors.

Use strict mode in CI/CD pipelines where you want to enforce best practices, not just specification compliance.

[↑ Back to top](#top)

## API Styles

See also: [Basic example](https://pkg.go.dev/github.com/erraggy/oastools/validator#example-Validator_Validate), [Strict mode example](https://pkg.go.dev/github.com/erraggy/oastools/validator#example-Validator_Validate_strictMode), [Custom validation example](https://pkg.go.dev/github.com/erraggy/oastools/validator#example-package-CustomValidation) on pkg.go.dev

### Functional Options API

Best for one-off validations with inline configuration:

```go
result, err := validator.ValidateWithOptions(
    validator.WithFilePath("openapi.yaml"),
    validator.WithIncludeWarnings(true),
    validator.WithStrictMode(false),
)
```

### Struct-Based API

Best for validating multiple documents with consistent configuration:

```go
v := validator.New()
v.IncludeWarnings = true
v.StrictMode = true

result1, _ := v.Validate("api1.yaml")
result2, _ := v.Validate("api2.yaml")
```

[↑ Back to top](#top)

## Practical Examples

### Basic Validation

The simplest use case validates a single specification file:

```go
package main

import (
    "fmt"
    "log"
    
    "github.com/erraggy/oastools/validator"
)

func main() {
    result, err := validator.ValidateWithOptions(
        validator.WithFilePath("openapi.yaml"),
        validator.WithIncludeWarnings(true),
    )
    if err != nil {
        log.Fatal(err)
    }
    
    fmt.Printf("OAS Version: %s\n", result.Version)
    fmt.Printf("Valid: %v\n", result.Valid)
    fmt.Printf("Errors: %d\n", result.ErrorCount)
    fmt.Printf("Warnings: %d\n", result.WarningCount)
    
    if !result.Valid {
        fmt.Println("\nValidation Errors:")
        for _, e := range result.Errors {
            fmt.Printf("  [%s] %s: %s\n", e.Severity, e.Path, e.Message)
            if e.SpecRef != "" {
                fmt.Printf("       Spec: %s\n", e.SpecRef)
            }
        }
    }
    
    if result.WarningCount > 0 {
        fmt.Println("\nWarnings:")
        for _, w := range result.Warnings {
            fmt.Printf("  [%s] %s: %s\n", w.Severity, w.Path, w.Message)
        }
    }
}
```

**Example Input (with issues):**

```yaml
openapi: 3.0.3
info:
  title: Test API
  # Missing required 'version' field
paths:
  /users/:           # Trailing slash (warning)
    get:
      responses:
        '200':
          description: Success
  /users/{userId}:
    get:
      operationId: getUser
      # Missing declaration for 'userId' path parameter (error)
      responses:
        '200':
          description: Success
```

**Example Output:**

```
OAS Version: 3.0.3
Valid: false
Errors: 3
Warnings: 3

Validation Errors:
  [error] document: oas 3.0.3: missing required field 'info.version': Info object must have a version string per spec
  [error] info.version: Info object must have a version
       Spec: https://spec.openapis.org/oas/v3.0.3.html#info-object
  [error] paths./users/{userId}.get: Path template references parameter '{userId}' but it is not declared in parameters
       Spec: https://spec.openapis.org/oas/v3.0.3.html#path-item-object

Warnings:
  [warning] paths./users/: Path has trailing slash, which is discouraged by REST best practices
  [warning] paths./users/.get: Operation should have a description or summary for better documentation
  [warning] paths./users/{userId}.get: Operation should have a description or summary for better documentation
```

Errors and warnings are each sorted by path, then message, then field, spec reference and value. A list index in a path or message is read as a number, so `parameters[2]` comes before `parameters[10]`. A message that names another site picks it in the same order: a duplicate `operationId` names as the first the operation the walk meets first: `paths`, then `webhooks`, then `components.pathItems`, each by path and then method name, so the output is the same on every run.

### Strict Mode for CI/CD

Fail CI on errors, with strict mode's extra checks enabled:

```go
package main

import (
    "fmt"
    "log"
    "os"
    
    "github.com/erraggy/oastools/validator"
)

func main() {
    result, err := validator.ValidateWithOptions(
        validator.WithFilePath("openapi.yaml"),
        validator.WithIncludeWarnings(true),
        validator.WithStrictMode(true),  // Add checks beyond the specification
    )
    if err != nil {
        log.Fatalf("Validation failed: %v", err)
    }
    
    if !result.Valid {
        fmt.Fprintf(os.Stderr, "❌ Validation failed\n")
        fmt.Fprintf(os.Stderr, "   Errors: %d\n", result.ErrorCount)
        fmt.Fprintf(os.Stderr, "   Warnings: %d\n", result.WarningCount)
        
        // Print all issues
        allIssues := append(result.Errors, result.Warnings...)
        for _, issue := range allIssues {
            fmt.Fprintf(os.Stderr, "\n[%s] %s\n", issue.Severity, issue.Path)
            fmt.Fprintf(os.Stderr, "  %s\n", issue.Message)
        }
        
        os.Exit(1)
    }
    
    fmt.Println("✓ Validation passed (including best practices)")
}
```

### High-Performance Validation with Pre-Parsed Documents

When integrating validation into a pipeline that also uses other oastools packages, parse once and reuse the result for 25x faster validation:

```go
package main

import (
    "fmt"
    "log"
    "time"
    
    "github.com/erraggy/oastools/parser"
    "github.com/erraggy/oastools/validator"
)

func main() {
    // Parse once
    parseResult, err := parser.ParseWithOptions(
        parser.WithFilePath("openapi.yaml"),
        parser.WithValidateStructure(true),
    )
    if err != nil {
        log.Fatalf("Parse failed: %v", err)
    }
    
    // Validate using pre-parsed document (25x faster)
    start := time.Now()
    valResult, err := validator.ValidateWithOptions(
        validator.WithParsed(*parseResult),
        validator.WithIncludeWarnings(true),
    )
    elapsed := time.Since(start)
    
    if err != nil {
        log.Fatalf("Validation failed: %v", err)
    }
    
    fmt.Printf("Validation completed in %v\n", elapsed)
    fmt.Printf("Valid: %v\n", valResult.Valid)
    
    // parseResult can now be used with other packages
    // (fixer, converter, joiner, generator) without re-parsing
}
```

### Validating Multiple Documents

For batch validation scenarios:

```go
package main

import (
    "fmt"
    "log"
    "path/filepath"
    
    "github.com/erraggy/oastools/validator"
)

func main() {
    // Create reusable validator
    v := validator.New()
    v.IncludeWarnings = true
    v.StrictMode = false
    
    // Find all OpenAPI files
    files, err := filepath.Glob("specs/*.yaml")
    if err != nil {
        log.Fatal(err)
    }
    
    var failed []string
    
    for _, file := range files {
        result, err := v.Validate(file)
        if err != nil {
            log.Printf("Error validating %s: %v", file, err)
            failed = append(failed, file)
            continue
        }
        
        if result.Valid {
            fmt.Printf("✓ %s (warnings: %d)\n", file, result.WarningCount)
        } else {
            fmt.Printf("✗ %s (errors: %d, warnings: %d)\n", 
                file, result.ErrorCount, result.WarningCount)
            failed = append(failed, file)
        }
    }
    
    if len(failed) > 0 {
        fmt.Printf("\n%d/%d files failed validation\n", len(failed), len(files))
    } else {
        fmt.Printf("\nAll %d files passed validation\n", len(files))
    }
}
```

### Processing Validation Errors Programmatically

Extract and categorize validation issues for custom reporting:

```go
package main

import (
    "fmt"
    "log"
    "strings"
    
    "github.com/erraggy/oastools/validator"
)

func main() {
    result, err := validator.ValidateWithOptions(
        validator.WithFilePath("openapi.yaml"),
        validator.WithIncludeWarnings(true),
    )
    if err != nil {
        log.Fatal(err)
    }
    
    // Categorize errors by location
    bySection := make(map[string][]validator.ValidationError)
    
    for _, e := range result.Errors {
        // Extract top-level section from path
        section := "document"
        if parts := strings.SplitN(e.Path, ".", 2); len(parts) > 0 {
            section = parts[0]
        }
        bySection[section] = append(bySection[section], e)
    }
    
    // Report by section
    for section, errors := range bySection {
        fmt.Printf("\n%s issues (%d):\n", strings.ToUpper(section), len(errors))
        for _, e := range errors {
            fmt.Printf("  • %s: %s\n", e.Path, e.Message)
        }
    }
    
    // Identify patterns
    missingFields := 0
    invalidRefs := 0
    formatErrors := 0
    
    for _, e := range result.Errors {
        switch {
        case strings.Contains(e.Message, "missing required"):
            missingFields++
        case strings.Contains(e.Message, "does not resolve"):
            invalidRefs++
        case strings.Contains(e.Message, "Invalid"):
            formatErrors++
        }
    }
    
    fmt.Printf("\nError patterns:\n")
    fmt.Printf("  Missing required fields: %d\n", missingFields)
    fmt.Printf("  Invalid references: %d\n", invalidRefs)
    fmt.Printf("  Format errors: %d\n", formatErrors)
}
```

### Validation with Custom User Agent

When validating specifications from URLs, set a custom User-Agent:

```go
package main

import (
    "log"
    
    "github.com/erraggy/oastools/validator"
)

func main() {
    result, err := validator.ValidateWithOptions(
        validator.WithFilePath("https://api.example.com/openapi.yaml"),
        validator.WithUserAgent("MyValidationTool/1.0"),
        validator.WithIncludeWarnings(true),
    )
    if err != nil {
        log.Fatalf("Validation failed: %v", err)
    }
    
    log.Printf("Valid: %v, Load time: %v", result.Valid, result.LoadTime)
}
```

### Integration with Fixer

A common pattern validates, identifies fixable issues, applies fixes, and re-validates:

```go
package main

import (
    "fmt"
    "log"
    
    "github.com/erraggy/oastools/fixer"
    "github.com/erraggy/oastools/parser"
    "github.com/erraggy/oastools/validator"
)

func main() {
    // Parse once
    parseResult, err := parser.ParseWithOptions(
        parser.WithFilePath("openapi.yaml"),
    )
    if err != nil {
        log.Fatal(err)
    }
    
    // Initial validation
    valResult, _ := validator.ValidateWithOptions(
        validator.WithParsed(*parseResult),
    )
    
    fmt.Printf("Initial validation: %d errors\n", valResult.ErrorCount)
    
    if !valResult.Valid {
        // Attempt automatic fixes
        fixResult, err := fixer.FixWithOptions(
            fixer.WithParsed(*parseResult),
            fixer.WithInferTypes(true),
        )
        if err != nil {
            log.Fatalf("Fixer failed: %v", err)
        }
        
        if fixResult.HasFixes() {
            fmt.Printf("Applied %d fixes\n", fixResult.FixCount)
            
            // Re-validate fixed document
            // Create a new ParseResult from the fixed document
            fixedParse := &parser.ParseResult{
                Document:   fixResult.Document,
                Version:    parseResult.Version,
                OASVersion: parseResult.OASVersion,
            }
            
            valResult, _ = validator.ValidateWithOptions(
                validator.WithParsed(*fixedParse),
            )
            
            fmt.Printf("After fixes: %d errors\n", valResult.ErrorCount)
        }
    }
    
    if valResult.Valid {
        fmt.Println("✓ Document is valid")
    } else {
        fmt.Println("✗ Manual fixes required:")
        for _, e := range valResult.Errors {
            fmt.Printf("  %s: %s\n", e.Path, e.Message)
        }
    }
}
```

[↑ Back to top](#top)

## Validation Coverage

The validator performs comprehensive checks across all document sections. Understanding what's validated helps you interpret results and know what to expect.

### Numbers With No JSON Form

YAML can write an infinity and a NaN (`.inf`, `-.inf`, `.nan`) and JSON cannot, so a parsed document that holds one gets an error wherever it stands: a schema's `maximum` or `default`, an example, or an extension.

```text
components.schemas.N.maximum: The number .inf has no JSON form, so a document cannot hold it
```

A value that several references share is reported once. A document built in Go, whose `ParseResult` has no `Data`, is not searched.

### Version-Specific Field Gating

A field is reported when the document's declared version does not define it. A
document declaring 3.0.x or 3.1.x that uses an OAS 3.2 fixed field gets an
**error**, naming the field and the version that introduced it:

```text
'querystring' is an OAS 3.2 field and this document declares 3.0.3
```

The gate covers the 3.2 additions across Path Item, Operation, Response, Media
Type, Encoding, Example, Tag, Server and Security Scheme, plus the XML and
Discriminator Objects nested in a Schema (`xml.nodeType`,
`discriminator.defaultMapping`).

Not every 3.2 addition is a field, and the ones that are not are reported by a
different check. `in: "querystring"` is a new **parameter location**, so an
earlier document using it is rejected by the parameter-location check rather
than by this gate:

```text
"querystring" is not a location of a parameter in this version; 'in' must be one of: query, header, path, cookie
```

An error rather than a warning is deliberate. The document declares a version
whose consumers have no way to interpret the field, so its two statements
contradict each other, and a tool downstream would be entitled to reject it.

The same gating runs in the other direction, for rules a later version relaxed.
An Operation with no `responses` is an error at 3.0.x and permitted from 3.1,
which removed the requirement. Enforcing a constraint no version states is the
same class of defect as missing one, and both are gated per version rather than
applied everywhere.

The 3.1 Info fields are gated the same way: `info.summary` and
`info.license.identifier` are errors before 3.1 (see
[Info Object Validation](#info-object-validation)).

[Back to top](#top)

---

### OpenAPI Object Validation

- `jsonSchemaDialect` (from 3.1) must be an RFC 3986 URI reference.
- `$self` (from 3.2) must be a URI reference with no fragment, since it is the document's base URI.
- Below the version that introduces them, the fields are the version gate's concern and their values are not checked.

### Info Object Validation

The validator checks that required fields are present, formats are correct, and
fields appear only in the versions that define them. The rules live in
`internal/inforules`, which the builder also uses, so a document the builder
produces always passes these checks.

**Checked Fields:**

- `title`, `version` (required; the spec sets no minimum length, so any non-empty string is accepted)
- `termsOfService` (URI reference when present, from 3.0; 2.0 describes it as free text)
- `contact.url` (URI reference when present)
- `contact.email` (an RFC 5321 Mailbox when present)
- `license.name` (required when a `license` is present, in every version)
- `license.url` (URI reference when present)
- `summary`, `license.identifier` (an error before 3.1, which introduced them)
- `license.identifier` (from 3.1: an SPDX license expression, and mutually exclusive with `license.url`)

### Tag Object Validation

- `name` is required in every version. A tag without one, or with an empty one, is an error at `tags[i]`.

### Path Validation

Paths receive thorough structural and semantic validation.

**Path Template Checks:**

- Properly formed parameter placeholders (`{paramName}`)
- No unclosed braces
- No reserved characters in parameter names
- No consecutive slashes (`//`)
- Trailing slash warnings (best practice)

**Path Parameter Consistency:**

- Every `{param}` in the path template must have a corresponding parameter definition with `in: path`
- Path parameters must be marked as `required: true` (in every version)
- Declared path parameters should be used in the template

Parameters may be declared on the operation or on the path item (where they
apply to every operation the item contains), and either may be a `$ref` into the
document's reusable parameter definitions: OAS 2.0's root-level `parameters` or
OAS 3.x's `components.parameters`. References are resolved, including chains of
them, before the template is checked.

A reference the validator cannot resolve is treated as unknown rather than
empty, so no undeclared parameter error is reported for that operation. That
suppression is safe because each reason a reference fails to resolve is reported
by some other check:

| Reference | Reported as |
|-----------|-------------|
| Local, target missing | `$ref '...' does not resolve to a location in the document` |
| Local, names no component, document not written out | `$ref '...' cannot be confirmed: it names no component, and the document could not be written out and searched for it: it is too large or too deeply nested (the limit is 64 MiB written), or it holds a value that has no written form` |
| Local, target exists but is not a parameter | `$ref '...' resolves to a component that is not a parameter definition` |
| Chain that revisits a reference | `$ref '...' leads to a reference cycle between parameter definitions` |
| Chain longer than 10 hops without repeating | `$ref '...' leads to a parameter reference chain too long to follow` |
| External file or URL | Not reported: genuinely unknowable without resolving the reference |

A local reference is read as the JSON Pointer its fragment denotes (RFC 6901
section 6), so it may land anywhere in the document: a component, a `$defs`
entry, a schema's own `properties`, an inline parameter under `paths`, or another
Path Item. The fragment may be percent-encoded, in a name (`P%65t`) or in the
separators (`#%2Fcomponents%2Fschemas%2FPet`), and a pointer that leads nowhere
is an error in every spelling. A fragment that is not a pointer (`#anchor`) is
left alone. The parser reads the same references through the same function, so
the two cannot disagree about a document.

A reference that names a component, spelled as the document spells it, is
answered from the set of components. Any other is looked for in the document as
it is written, and the text of a document does not bound what writing it costs:
a YAML alias is written out at each use, and a value under many nested schemas
is copied once for each of them. So the validator counts the cost first, without
writing anything, and does not write a document that

- comes to more than 64 MiB as JSON,
- copies its own JSON more than 32 times over in being written (any document
  may copy 32 MiB, and none more than 256 MiB), or
- holds a value JSON cannot carry, such as a NaN, and costs more than 256 KiB
  to write as YAML instead, counting the indentation of each line and the
  copying, since writing and reading back YAML takes several times what JSON
  does.

Each reference it would have looked for there is reported as one that cannot be
confirmed, which is an error like a dangling one but does not say the target is
missing. References to components are checked as before. The documents of the
corpus stay inside these limits as they are written: the largest comes to
37 MiB and copies itself 3 times over. With every reference resolved before
validation (`parser.WithResolveRefs`) six of them pass a limit, two by their
size and four by what they copy, so a pointer left in such a document that names
no component is reported this way.

A document built in Go that holds itself, or holds a value no encoder can
write or whose own `MarshalJSON` panics, has no written form, and a reference
into it that names no component is reported the same way: why a document was
not written is one answer, since a count that stops at its limit has not seen
what lies past it.

External references are the only case that stays silent, and only because
nothing in the document can settle them.

The middle three need their own check, because reference validation cannot catch
them: it asks only whether a reference leads to a value, so it cannot tell which
kind belongs in a parameter slot, and a cycle or an
over-long chain is built entirely from references that individually exist. Every
one of them would otherwise make a broken document validate clean.

Reusable parameter definitions are checked the same way, so an alias that points
at a non-parameter is reported against the definition rather than against each
operation that references it. A reference reaching a definition is only checked
as far as that definition: whatever is wrong beyond it belongs to the
definition, and is reported there.

The ten-hop limit is the validator's, not the specification's. A longer chain is
reported rather than followed, on the grounds that a parameter alias chain that
deep is far more likely to be a mistake than an intention.

Path parameters are also checked for `required: true`. That check applies to the
path item's own parameters even when the item declares no operations, which is
legal: a path item may carry only `summary`, `servers`, or a `$ref`.

Where a problem is reported follows where it lives, so a single mistake is
reported once. This applies to warnings as well as errors:

- A problem in a path item's own parameters is reported against the path item,
  not repeated for each operation the item contains
- A problem in a reusable parameter definition is reported against the
  definition, not repeated at each place it is referenced

The undeclared-parameter error is the exception, and necessarily so: whether a
template variable is declared depends on the path item's parameters *and* the
operation's together, so it belongs to the operation.

### Operation Validation

Each operation (GET, POST, PUT, etc.) is validated for completeness and correctness.

**Required Checks:**

- `responses` object must be present, **at OAS 2.0 and OAS 3.0.x only**. OAS 3.1
  removed the requirement, so an operation without one is valid from 3.1 onward
  and is not reported. See [Version-Specific Field Gating](#version-specific-field-gating)
- A `responses` object that is present must hold at least one response: a status code, a range such as `2XX`, or `default`. Specification extensions (`x-`) do not count. This holds in every version and for every operation wherever it appears (paths, webhooks, callbacks, `components.pathItems`, `additionalOperations`), and is reported at the Responses Object, for example `paths./a.get.responses`. The parser's structure check reports the same fault for the operations under `paths` and `webhooks`, so `fix` lists it as a problem no fix covers and `convert` refuses the document. `validate` reports it once, at the Responses Object: the parser's copy is a `*parser.StructureError` of kind `StructureEmptyResponses`, which the validator recognizes and leaves out
- A runtime expression that a value claims to be must follow the specification's grammar: a Link Object's `parameters` values and `requestBody`, and the keys of a Callback Object, in every position they appear (operations, callbacks, webhooks, `components.links`, `components.callbacks`, `components.pathItems`). A string is held to the grammar only when it begins with `$request.` or `$response.` or embeds `{$...}`; anything else is a constant and passes. An embedded expression must close its brace, a `header.` source needs a token, and a `body#` pointer must be a JSON Pointer. A `$request.header.`, `$request.query.` or `$request.path.` expression must also name a parameter that the enclosing operation or its path item declares (the specification says request parameters MUST be declared in the parameters of the parent operation); a header token is compared case-insensitively, a query or path name exactly, `Accept`, `Content-Type` and `Authorization` are never reported because a parameter of those names is ignored, an OAS 3.2 `in: querystring` parameter supplies any query name, and a parameter whose `$ref` cannot be followed leaves the answer unknown so nothing is reported. A Link, Callback or Response under `components` has no parent operation where it is declared, so there it is checked for grammar only; each operation that reaches it by `$ref` checks the names against its own parameters, and the error is reported at that `$ref` (for example `paths./a.get.responses.200.links.L.$ref`). A Link holding `$ref` is read no further, since its siblings are ignored
- Every Response Object must have a `description` at OAS 2.0, 3.0 and 3.1, wherever it appears: under an operation, in a callback or webhook, and under `components.responses` (root `responses` at OAS 2.0). `description: ""` is one. OAS 3.2 made the field optional. A `$ref` stands for the whole object, except in the root `responses` of OAS 2.0, which hold Response Objects alone: `Alias: {$ref: '#/responses/R'}` there is an error, and the headers written beside the `$ref` are held to the rules. A `schema` written beside it is not read
- A response written with no value is read as an empty Response Object under an operation, and holds no Response Object to check under `components.responses` (root `responses` at OAS 2.0):

```yaml
openapi: 3.1.0
paths:
  /pets:
    get:
      responses:
        "200":      # Response must have a description
components:
  responses:
    Blank:          # no error
```

- An operation under `additionalOperations` (OAS 3.2) is reported at `paths./p.additionalOperations.PURGE`, where the document spells it. A key that names a method the Path Item defines with a fixed field (`get`, `GET`, `Query`), compared ignoring case, is an error at that key, on paths, webhooks, `components.pathItems` and callbacks

**Errors:**

- Duplicate `operationId` values across operations, webhooks, callbacks and `components.pathItems`. In a document parsed with `parser.WithResolveRefs(true)` each `$ref` to a path item is a copy of it, and an operation is counted once however many copies there are (`parser.Operation.ResolvedFrom` says which are)

**Best Practice Warnings:**

- Missing `summary` or `description`

### Parameter Validation

Parameters are checked for correct structure and usage.

**Structural Checks:**

These rules hold for a Parameter Object wherever it appears: on an operation or a
path item, under `paths`, `webhooks`, a callback or `components.pathItems`, and
under `components.parameters` (root `parameters` at OAS 2.0). A component is
checked once, where it is declared, and not at each `$ref` to it. In a document
parsed with `parser.WithResolveRefs(true)` each `$ref` is a copy of what it names,
so a fault in a component is also reported at each copy, and a value of the wrong
type, reported where it was written, can be called missing at a copy.

What the specification says SHALL be ignored is not held to them:

```yaml
openapi: 3.0.3
paths:
  /pets:
    get:
      parameters:
        - $ref: '#/components/parameters/Limit'
          content: {}                          # beside a $ref
        - {name: Accept, in: header}           # also Content-Type and Authorization, in any case
      responses:
        "200":
          description: ok
          headers: {Content-Type: {description: d}}   # here and in an encoding
```

OAS 2.0 does not say so of the headers, so there they are held to the rules.

Nor is a `requestBody` at OAS 3.0 under a method whose request body HTTP gives no meaning, which is every one but POST, PUT and PATCH. OAS 3.1 permits it, so there it is held to the rules:

```yaml
openapi: 3.0.3
paths:
  /pets:
    get:
      requestBody: {content: {application/json: {schema: {type: strang}}}}   # ignored: no error for the type
      responses: {"200": {description: ok}}
```

A field the declared version does not have gets an error saying so, and what stands under it is left alone as well: `webhooks` at 3.0, and `itemSchema`, `components.mediaTypes`, `query` and `additionalOperations` before 3.2. The error for `webhooks` is the parser's, so a document built in Go does not get it.

`components.pathItems` at 3.0 gets no error of its own. What stands under it is left alone, except that a path parameter of a path item must still have `required: true`:

```yaml
openapi: 3.0.3
components:
  pathItems:
    Pet:
      parameters:
        - {name: id, in: path, schema: {type: strang}}   # Path parameters must have required: true; no error for the type
```

Nor are the headers of an encoding that does not apply:

```yaml
openapi: 3.0.3
paths:
  /pets:
    post:
      requestBody:
        content:
          multipart/form-data:                            # held to the rules
            encoding: {photo: {headers: {X-Id: {schema: {type: string}}}}}
          application/json:                               # ignored: not a multipart
            encoding: {photo: {headers: {X-Id: {}}}}
      responses:
        "200":
          description: ok
          content:
            multipart/mixed:                              # ignored before 3.2: not a request body
              encoding: {photo: {headers: {X-Id: {}}}}
```

An encoding nested in another (OAS 3.2) goes by the `contentType` of the one around it. In `multipart/form-data` and `application/x-www-form-urlencoded`, an encoding that writes `style`, `explode` or `allowReserved` has its `contentType` ignored, so the headers of those nested in it are ignored as well. `explode: false` and `allowReserved: false` count as written; `style: ""` is read as if it were not. Under `components.mediaTypes` the media type is not known, so the headers there are held to the rules.

An encoding whose key names no property SHALL be ignored from OAS 3.2 (before that the key MUST name one). The keys are not compared with the schema's properties, so its headers are held to the rules:

```yaml
openapi: 3.2.0
paths:
  /pets:
    post:
      requestBody:
        content:
          multipart/form-data:
            schema: {type: object, properties: {photo: {type: string}}}
            encoding: {other: {headers: {X-Id: {}}}}      # Header must have either a schema or content
```

- `name` is required
- `in` is required, and must be one of the locations the version has:

| Version | Values of `in` |
|---------|----------------|
| 2.0 | `query`, `header`, `path`, `formData`, `body` |
| 3.0, 3.1 | `query`, `header`, `path`, `cookie` |
| 3.2 | `query`, `querystring`, `header`, `path`, `cookie` |

- Path parameters must have `required: true`
- OAS 2.0: an `in: body` parameter must have a `schema`, and any other a `type`
- OAS 3.x: a parameter must have a `schema` or `content`, and not both. A `content` map must have exactly one entry, and one of the wrong type counts
- The `style` of a parameter with a `schema` is one its location takes. Any other is an error from OAS 3.2, the first version to say that such a combination is "not permitted", and a warning at 3.0 and 3.1, also when the version does not define the style at all (`cookie`, `comma`). Whether it suits the schema's type is not checked:

| Location | Values of `style` |
|----------|-------------------|
| `path` | `matrix`, `label`, `simple` |
| `query` | `form`, `spaceDelimited`, `pipeDelimited`, `deepObject` |
| `header`, and a Header Object | `simple` |
| `cookie` | `form`, and from 3.2 `cookie` |

- A Header Object, in a response, an encoding or `components.headers`, is held to the same rules for `schema` and `content`, and a `style` other than `simple` is an error at every 3.x version. An OAS 2.0 response header must have a `type`
- OAS 2.0: an Items Object, in a parameter, a header or another `items`, must have a `type`
- A cookie parameter with `explode: false` (style `form` or `cookie`, or unset) is an error in a document declaring 3.2.1 or later; 3.2.0 and earlier allow it
- No two parameters in one list share a `name` and `in`: `Duplicate parameter 'q' in 'query' (first at parameters[0])`. A `$ref` is followed to the parameter it names, and a path item parameter overridden by an operation one is allowed, since each list is checked alone. A header parameter's name is compared ignoring case, in every version, so `X-Id` and `x-id` are duplicates
- Templated paths that differ only in the names of their variables (`/pets/{id}` and `/pets/{name}`) are an error, reported against each later path in sorted order
- A header parameter named `Accept`, `Content-Type` or `Authorization` (any case) is a warning in OAS 3.x, since the specification says it SHALL be ignored: `Header parameter "Accept" SHALL be ignored...`
- In a Response or Encoding Object's `headers`, a `Content-Type` key is a warning (SHALL be ignored), and two keys that differ only in case are a warning, since one definition replaces the other (OAS 3.x)

**Format Checks:**

- Valid parameter types and formats
- Consistent use of serialization styles

### Schema/Definition Validation

Structural validation reaches every position a Schema Object can occupy, not only
those under `components`: request bodies, responses, parameters, headers,
encoding headers, a media type's `itemSchema`, and anything inside a callback.

That list is illustrative rather than exhaustive, and deliberately so. The rule
is positional independence: a Schema Object is a Schema Object wherever it
appears, so the same checks apply in each place.

**Checked Items:**

- In OAS 3.0, `type` is one name: a list (`type: [string, "null"]`) is an error at the schema's `type`, and `type: "null"` an error at the schema, but neither where the specification says content SHALL be ignored (beside a `$ref` and below what stands there, and the other places listed above). OAS 2.0, whose `type` follows JSON Schema draft 4, and OAS 3.1 and later accept both
- Correct `format` for the specified `type`
- `$ref` targets must resolve to existing schemas
- Nested schema structures (`allOf`, `oneOf`, `anyOf`, `not`, `properties`, `items`, `additionalProperties`), and from OAS 3.1 those under `prefixItems`, `contains`, `patternProperties`, `propertyNames`, `dependentSchemas`, `if`, `then`, `else`, `contentSchema`, `$defs`, `unevaluatedItems` and `unevaluatedProperties`
- `enum` members must match `type`; a mismatch is a warning. `null` is accepted with `nullable: true` at 3.0 and `x-nullable: true` at 2.0, integers beyond int64 are accepted, and NaN and infinity are not
- `nullable: true` from OAS 3.1, which removed the keyword, is a warning that says how to admit null instead. The fixer rewrites it where the schema has a `type`, unless a `oneOf`, `not` or `if` around it could then refuse null
- `minimum` above `maximum`, or `minLength` above `maxLength`, is a warning
- `type` names a type: see [Type Names](#type-names)
- `required` names need not appear in `properties`, since composition and `additionalProperties` can supply them
- `discriminator` uses the form its version requires: a bare string in OAS 2.0, an object with `propertyName` in OAS 3.0+. Skipped when `ParseResult.OASVersion` is unset or invalid, since an unrecognized version says nothing about which form is correct

#### Type Names

A `type` that names no type is an error at the `type` itself (`components.schemas.Pet.type`), or at the entry of a list (`components.schemas.Pet.type[1]`):

```yaml
openapi: 3.1.0
components:
  schemas:
    A: {type: String}           # "String" is not a type here; it must be one of: array, boolean, ...
    B: {type: [string, null]}   # "type" lists null; ... To admit null, write it in quotes: "null"
    C: {type: [string, string]} # "type" lists "string" more than once; remove the repeat
    D: {type: 5}                # "type" is 5; it must be the name of a type
    E: {type: []}               # "type" is an empty list; it must name at least one type
```

| Object | Names | List |
|--------|-------|------|
| Schema Object, OAS 3.1 and later | `array`, `boolean`, `integer`, `null`, `number`, `object`, `string` | One or more names, each at most once |
| Schema Object, OAS 3.0 | The same without `null` | Error, at the `type` |
| Schema Object, OAS 2.0 | The same as 3.1, and `file` for the root of a response's `schema`, outside a list | One or more names, each at most once |
| OAS 2.0 Parameter (not `in: body`), Header and Items Object | `array`, `boolean`, `integer`, `number`, `string`, and `file` for a parameter with `in: formData` | Error |

- OAS 2.0 takes `type` from JSON Schema draft 4, which has `"null"` and lists. OAS 3.0 is the first version to refuse them
- Before OAS 3.1 a `type` beside a `$ref`, or anywhere below what stands beside one, is ignored
- A schema in an ignored place stays unchecked when another `$ref` points into that place, unless the document was parsed with `parser.WithResolveRefs(true)`, which puts a copy at each `$ref`:

```yaml
openapi: 3.0.3
components:
  schemas:
    A: {$ref: '#/components/schemas/B', properties: {p: {type: "null"}}}   # ignored: no error
    B: {$ref: '#/components/schemas/A/properties/p'}                       # resolves, and p is still not checked
```

- At OAS 2.0 a `type` under `not`, `oneOf`, `anyOf` or `additionalItems` is not looked at, since a 2.0 Schema Object does not have those keywords. In the schema of a response or a body parameter no other schema rule looks there either, except the check that a `$ref` resolves
- The names are the same whatever dialect a schema declares, as the other schema rules read no `$schema` either. A dialect with type names of its own gets an error:

```yaml
openapi: 3.1.0
components:
  schemas:
    Price: {$schema: 'https://example.com/dialect', type: money}   # "money" is not a type here
```

- A long list has its first eight entries checked. A valid one has no more than seven, so a longer one always gets an error
- A response reaches a definition through a `$ref`, so `file` is accepted at the root of any OAS 2.0 definition, one that only a body parameter uses included

**Reference Validation:**

- `$ref` uses correct path format for the OAS version
- A local `$ref` resolves, read as a JSON Pointer that may land anywhere in the document (see [Path Validation](#path-validation))
- A Link's `operationRef` that begins with `#` leads to an Operation Object in the document: a method or an `additionalOperations` entry of a path item, under `paths`, `webhooks`, `components.pathItems` or a callback. One into another document is not followed, and one beside a `$ref` is ignored. A link under `components` is checked where it is declared
- No circular references that would cause infinite loops

### Security Scheme Validation

Security definitions are validated for completeness.

**Checked by Type:**

- `apiKey`: `name` and `in` are required
- `http`: `scheme` is required
- `oauth2`: `flows` object with required flow properties
- `openIdConnect`: `openIdConnectUrl` is required and valid URL
- Every name in a Security Requirement must match a declared scheme, wherever the requirement sits (root, operations, callbacks, webhooks, `components.pathItems`), and in OAS 2.0 a declared `securityDefinitions` entry, at the root and on each operation alike. From 3.2 a name outside the component-name grammar may be the URI of a scheme: a local pointer is resolved and an external URI is accepted

### Server Validation (OAS 3.x)

Server objects are checked for correct structure.

**Checked Items:**

- `url` is required and valid format
- Server variables have a string `default`: an empty string is valid, a missing or non-string default is an error. A `default` outside a non-empty `enum` is an error, and an empty `enum` is an error from OAS 3.1
- Variable placeholders in URL match defined variables

[↑ Back to top](#top)

## Validation Result Structure

```go
type ValidationResult struct {
    // Valid is true if no errors were found (warnings allowed)
    Valid bool

    // Version is the detected OAS version string (e.g., "3.0.3")
    Version string

    // OASVersion is the enumerated version
    OASVersion parser.OASVersion

    // Document contains the validated document (*parser.OAS2Document or *parser.OAS3Document)
    Document any

    // SourceFormat preserves the original document format for output
    SourceFormat parser.SourceFormat

    // SourcePath is the original source path from the parsed document
    SourcePath string

    // Errors contains the validation errors, sorted by path then message, up to
    // the limits (see Limits on what a result keeps)
    Errors []ValidationError

    // Warnings contains the validation warnings (if IncludeWarnings is true), in
    // the same order and within the same limits
    Warnings []ValidationError

    // Counts of every issue found, listed or not
    ErrorCount   int
    WarningCount int

    // Issues found and not kept in Errors and Warnings
    OmittedErrors   int
    OmittedWarnings int

    // Performance metrics
    LoadTime   time.Duration
    SourceSize int64

    // Document statistics
    Stats parser.DocumentStats
}

// ToParseResult converts the validation result to a ParseResult for use with other packages.
func (r *ValidationResult) ToParseResult() *parser.ParseResult

type ValidationError struct {
    // Path is the JSON path to the issue location
    Path string
    
    // Message describes the issue
    Message string
    
    // Severity indicates the issue level
    Severity Severity
    
    // SpecRef is a URL to the relevant specification section
    SpecRef string
    
    // Field is the specific field that has the issue (optional)
    Field string
    
    // Value is the problematic value (optional)
    Value any

    // OperationContext provides API operation context (optional)
    OperationContext *issues.OperationContext
}
```

### Operation Context

Validation errors now include operation context to help identify which API endpoint is affected. This makes debugging significantly easier, especially for errors in shared components where the connection to a specific endpoint isn't obvious from the error path alone.

```go
// Operation-level errors include method, path, and operationId
err.OperationContext = &issues.OperationContext{
    Method:      "GET",
    Path:        "/users/{id}",
    OperationID: "getUser",
}
// Renders as: paths./users/{id}.get.parameters[0] (operationId: getUser): ...

// Path-level errors show only the path
err.OperationContext = &issues.OperationContext{
    Path: "/users/{id}",
}
// Renders as: paths./users/{id}.parameters[0] (path: /users/{id}): ...

// Shared component errors show referencing operations
err.OperationContext = &issues.OperationContext{
    Method:              "GET",
    Path:                "/users",
    OperationID:         "listUsers",
    IsReusableComponent: true,
    AdditionalRefs:      3,
}
// Renders as: components.schemas.User.properties.email (operationId: listUsers, +3 operations): ...
```

The operation context is automatically populated during validation. For programmatic access:

```go
result, _ := validator.ValidateWithOptions(
    validator.WithFilePath("api.yaml"),
)
for _, err := range result.Errors {
    if err.OperationContext != nil {
        fmt.Printf("Affected operation: %s %s\n",
            err.OperationContext.Method,
            err.OperationContext.Path)
    }
}
```

[↑ Back to top](#top)

## Configuration Reference

### Validator Fields

```go
type Validator struct {
    // IncludeWarnings determines whether to include best practice warnings
    IncludeWarnings bool  // Default: true

    // StrictMode adds checks beyond the specification
    StrictMode bool  // Default: false

    // ValidateStructure controls whether the parser performs basic structure validation
    ValidateStructure bool  // Default: true

    // UserAgent for HTTP requests when fetching URLs
    UserAgent string

    // SourceMap provides source location lookup for validation errors.
    // When set, validation errors will include Line, Column, and File fields.
    SourceMap *parser.SourceMap

    // MaxIssues is the most errors, and the most warnings, a result keeps
    MaxIssues int  // Default: 0 (100,000), negative = no limit

    // MaxIssueBytes is about how much text the kept errors, and the kept warnings, may hold
    MaxIssueBytes int  // Default: 0 (64 MiB), negative = no limit
}
```

### Available Options

| Option | Description |
|--------|-------------|
| `WithFilePath(string)` | Input file path or URL |
| `WithParsed(ParseResult)` | Pre-parsed document (25x faster) |
| `WithIncludeWarnings(bool)` | Include best practice warnings |
| `WithStrictMode(bool)` | Add checks beyond the specification |
| `WithValidateStructure(bool)` | Enable/disable parser structure validation (default: true) |
| `WithUserAgent(string)` | Custom User-Agent for HTTP requests |
| `WithSourceMap(sm *parser.SourceMap)` | Source map for line/column info in errors |
| `WithMaxIssues(int)` | The most errors, and the most warnings, the result keeps (default: 100,000; negative for no limit; the parser's own limit stays) |
| `WithMaxIssueBytes(int)` | About how much text the kept errors, and the kept warnings, may hold (default: 64 MiB; negative for no limit; the parser's own limit stays) |

### Limits on what a result keeps

The author of a document chooses how many issues it has and how long each is to
write: every issue under a path holds that path, so a path of 200 KB with a
thousand faults below it is 200 MB of issues from a document a quarter of a
megabyte long. A result therefore keeps the first 100,000 errors and the first
100,000 warnings in its order (by path, then message), and at most about 64 MiB
of text for each, and counts the rest. The text of an issue is its path, its
message, its value and its operation (method, path and operationId), counted
for every issue because `String()`, `ToParseResult()` and JSON write them for
every issue. A value is kept whole:

```go
result, _ := validator.ValidateWithOptions(validator.WithParsed(*parsed))
fmt.Println(result.ErrorCount)    // every error found
fmt.Println(len(result.Errors))   // those kept
fmt.Println(result.OmittedErrors) // the difference
```

`Errors` is the list a run with no limit returns, cut short, so the same
document gives the same list on every run. `ErrorCount`, `WarningCount` and
`Valid` speak of every issue found. `WithMaxIssues(-1)` and
`WithMaxIssueBytes(-1)` lift the limits for a document you trust. A message
quotes a long name or value from the document in part, with `...` where it
was cut.

**Limitation:** the parser has a limit of its own on the structure errors it
lists, the first 100,000 and about 64 MiB of them, which is fixed.
`WithMaxIssues(-1)` does not lift it. The result counts the errors past it that
the validator does not report itself in `ErrorCount` and `OmittedErrors`, and
`Errors` does not hold them whatever the validator's limits are. See
`parser.OmittedStructureErrors`.

[↑ Back to top](#top)

## Source Map Integration

When you need line numbers for IDE-friendly error reporting, enable source maps during parsing and pass them to the validator:

```go
parseResult, _ := parser.ParseWithOptions(
    parser.WithFilePath("openapi.yaml"),
    parser.WithSourceMap(true),
)
result, _ := validator.ValidateWithOptions(
    validator.WithParsed(*parseResult),
    validator.WithSourceMap(parseResult.SourceMap),
)
for _, err := range result.Errors {
    fmt.Printf("%s: %s\n", err.Location(), err.Message)
}
```

[↑ Back to top](#top)

## Package Chaining

The `ToParseResult()` method enables seamless chaining with other oastools packages by converting `ValidationResult` to a `parser.ParseResult`:

```go
// Validate then convert
valResult, err := validator.ValidateWithOptions(
    validator.WithFilePath("openapi.yaml"),
    validator.WithIncludeWarnings(true),
)
if err != nil {
    log.Fatal(err)
}

if valResult.Valid {
    // Chain to converter
    c := converter.New()
    convResult, _ := c.ConvertParsed(*valResult.ToParseResult(), "3.1.0")

    // Or chain to differ
    diffResult, _ := differ.DiffWithOptions(
        differ.WithSourceParsed(baseSpec),
        differ.WithTargetParsed(*valResult.ToParseResult()),
    )
}
```

Note: Validation errors and warnings are converted to string warnings in the resulting ParseResult, preserving severity information in the format `[severity] message`. Where the result left issues out, one more warning for each severity says how many.

[↑ Back to top](#top)

## Best Practices

**Always validate before using specifications** for code generation, documentation, or gateway configuration. Invalid specifications can produce incorrect or broken outputs.

**Use strict mode in CI/CD pipelines** to enforce both specification compliance and best practices from the start. It's easier to maintain quality than to fix accumulated issues later.

**Leverage the parse-once pattern** when combining validation with other operations. Parse once, then pass the `ParseResult` to validator, fixer, converter, and other packages for significant performance improvements.

**Include spec references in error reports** when building developer-facing tooling. The `SpecRef` field provides direct links to documentation that helps developers understand and fix issues.

**Categorize issues by severity** in your reporting. Critical and Error issues must be fixed; Warnings should be addressed but don't block validity; Info messages are informational only.

**Consider validation as part of your API design workflow.** Validating specifications early catches issues before they propagate to generated code, documentation, or runtime systems.

**Use warnings as guidance, not just rules.** The best practice warnings reflect common patterns that improve API usability and tooling compatibility. Understanding why something is flagged helps you make informed decisions about whether to address it.

---

## Learn More

For additional examples and complete API documentation:

- 📦 [API Reference on pkg.go.dev](https://pkg.go.dev/github.com/erraggy/oastools/validator) - Complete API documentation with all examples
- ✅ [Basic example](https://pkg.go.dev/github.com/erraggy/oastools/validator#example-Validator_Validate) - Validate an OpenAPI specification
- 🔒 [Strict mode example](https://pkg.go.dev/github.com/erraggy/oastools/validator#example-Validator_Validate_strictMode) - Enforce best practices
- ⚙️ [Custom validation example](https://pkg.go.dev/github.com/erraggy/oastools/validator#example-package-CustomValidation) - Process validation issues by severity
