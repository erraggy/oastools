<a id="top"></a>

# Differ Package Deep Dive

!!! tip "Try it Online"
    No installation required! [Try the differ in your browser →](https://oastools.robnrob.com/diff)

## Table of Contents

- [Overview](#overview)
- [Key Concepts](#key-concepts)
- [API Styles](#api-styles)
- [Practical Examples](#practical-examples)
- [Schema Comparison Details](#schema-comparison-details)
- [Extension Field Coverage](#extension-field-coverage)
- [Source Map Integration](#source-map-integration)
- [Integration with Other Packages](#integration-with-other-packages)
- [Best Practices](#best-practices)
- [Configurable Breaking Change Rules](#configurable-breaking-change-rules)
- [DiffResult Structure](#diffresult-structure)
- [Package Chaining](#package-chaining)

---

The [`differ`](https://pkg.go.dev/github.com/erraggy/oastools/differ) package provides OpenAPI specification comparison and breaking change detection. It enables you to identify differences between API versions, categorize changes by severity, and detect backward-incompatible modifications that could break existing clients.

## Overview

The differ supports comparing OAS 2.0 and OAS 3.x documents, offering two operational modes: simple semantic diffing and breaking change detection with severity classification. It integrates seamlessly with the parse-once pattern, delivering 28x faster performance when working with pre-parsed documents.

## Key Concepts

### Diff Modes

The differ operates in two modes that determine how changes are analyzed and reported:

**ModeSimple** lists differences without judging severity. Use this mode when you need to know what changed. The `Severity` field is not assigned in this mode and holds its zero value, `SeverityError` ([#676](https://github.com/erraggy/oastools/issues/676)). See also: [Simple diff example](https://pkg.go.dev/github.com/erraggy/oastools/differ#example-package-Simple) on pkg.go.dev

**ModeBreaking** categorizes every change by both category (what part of the spec changed) and severity (how impactful the change is). This mode is essential for CI/CD pipelines that need to gate releases based on API compatibility. See also: [Breaking change detection example](https://pkg.go.dev/github.com/erraggy/oastools/differ#example-package-Breaking) on pkg.go.dev

### Change Categories

Changes are organized by the specification element that was modified:

| Category | Description |
|----------|-------------|
| `CategoryEndpoint` | Path and webhook additions and removals, and reusable path item definitions |
| `CategoryOperation` | Operation additions, removals, `operationId` and deprecation |
| `CategoryParameter` | Parameter changes, reusable definitions included |
| `CategoryRequestBody` | Request body additions, removals, `required` and media types, reusable definitions included |
| `CategoryResponse` | Status codes, response headers, links, media types and OAS 2.0 response schemas, reusable definitions included |
| `CategorySchema` | Schema changes, enum values included, wherever the schema is used |
| `CategorySecurity` | Security scheme additions, removals and type changes |
| `CategoryServer` | Server (and OAS 2.0 host and base path) changes |
| `CategoryInfo` | Metadata changes (title, version, description, tags) |
| `CategoryExtension` | Specification extension (x-*) changes |

### Severity Levels

In `ModeBreaking`, each change receives a severity level indicating its impact on API consumers:

| Severity | Impact | Examples |
|----------|--------|----------|
| `SeverityCritical` | Breaking - immediate client failure | Removed endpoint |
| `SeverityError` | Breaking - client code changes required | Removed operation, parameter, request body or response header (optional ones too), newly required parameter or request body, `string` to `integer`, a schema that accepts less in a request or more in a response |
| `SeverityWarning` | Potentially problematic | Deprecated operations, added error responses, removed reusable definition other than a schema or security scheme, maximum raised in a request |
| `SeverityInfo` | Non-breaking | Optional additions, a new enum value in a request, a new `required` entry in a response |

Whether a schema change is breaking depends on whether a client sends or receives the value: see [How a Schema Change Is Graded](#how-a-schema-change-is-graded).

[↑ Back to top](#top)

## API Styles

The differ provides two complementary API patterns:

### Functional Options API

Best for one-off comparisons with inline configuration:

```go
result, err := differ.DiffWithOptions(
    differ.WithSourceFilePath("api-v1.yaml"),
    differ.WithTargetFilePath("api-v2.yaml"),
    differ.WithMode(differ.ModeBreaking),
    differ.WithIncludeInfo(true),
)
```

### Struct-Based API

Best for comparing multiple document pairs with consistent configuration:

```go
d := differ.New()
d.Mode = differ.ModeBreaking
d.IncludeInfo = false

// Compare multiple API versions
result1, _ := d.Diff("api-v1.yaml", "api-v2.yaml")
result2, _ := d.Diff("api-v2.yaml", "api-v3.yaml")
```

[↑ Back to top](#top)

## Practical Examples

See also: [Basic example](https://pkg.go.dev/github.com/erraggy/oastools/differ#example-package), [Breaking changes](https://pkg.go.dev/github.com/erraggy/oastools/differ#example-package-BreakingChanges) on pkg.go.dev

### Basic Difference Detection

The simplest use case compares two specifications and reports all changes:

```go
package main

import (
    "fmt"
    "log"
    
    "github.com/erraggy/oastools/differ"
)

func main() {
    result, err := differ.DiffWithOptions(
        differ.WithSourceFilePath("api-v1.yaml"),
        differ.WithTargetFilePath("api-v2.yaml"),
    )
    if err != nil {
        log.Fatal(err)
    }
    
    fmt.Printf("Found %d changes between versions\n", len(result.Changes))
    fmt.Printf("Source version: %s\n", result.SourceVersion)
    fmt.Printf("Target version: %s\n", result.TargetVersion)
    
    for _, change := range result.Changes {
        fmt.Println(change.String())
    }
}
```

**Example Input (api-v1.yaml):**

```yaml
openapi: 3.0.3
info:
  title: Pet Store API
  version: 1.0.0
paths:
  /pets:
    get:
      operationId: listPets
      parameters:
        - name: limit
          in: query
          schema:
            type: integer
      responses:
        '200':
          description: Success
```

**Example Input (api-v2.yaml):**

```yaml
openapi: 3.0.3
info:
  title: Pet Store API
  version: 2.0.0
paths:
  /pets:
    get:
      operationId: listPets
      parameters:
        - name: limit
          in: query
          required: true
          schema:
            type: integer
        - name: offset
          in: query
          schema:
            type: integer
      responses:
        '200':
          description: Success
```

**Example Output:**

```
Found 3 changes between versions
Source version: 3.0.3
Target version: 3.0.3
✗ document.info.version [modified] info: API version changed from "1.0.0" to "2.0.0"
✗ document.paths./pets.get.parameters[limit:query].required [modified] parameter: required changed from false to true
✗ document.paths./pets.get.parameters[offset:query] [added] parameter: parameter "offset" in query added
```

### Breaking Change Detection for CI/CD

Use breaking change detection to gate deployments:

```go
package main

import (
    "fmt"
    "log"
    "os"
    
    "github.com/erraggy/oastools/differ"
)

func main() {
    result, err := differ.DiffWithOptions(
        differ.WithSourceFilePath("current-api.yaml"),
        differ.WithTargetFilePath("proposed-api.yaml"),
        differ.WithMode(differ.ModeBreaking),
        differ.WithIncludeInfo(true),
    )
    if err != nil {
        log.Fatal(err)
    }
    
    fmt.Printf("Summary: %d breaking, %d warnings, %d info\n",
        result.BreakingCount, result.WarningCount, result.InfoCount)
    
    if result.HasBreakingChanges {
        fmt.Println("\n⚠️  Breaking changes detected!")
        for _, change := range result.Changes {
            if change.Severity == differ.SeverityCritical || 
               change.Severity == differ.SeverityError {
                fmt.Printf("  [%s] %s: %s\n",
                    change.Severity, change.Path, change.Message)
            }
        }
        os.Exit(1)
    }
    
    fmt.Println("✓ No breaking changes detected")
}
```

**Example Output** (the two documents above, saved as `current-api.yaml` and `proposed-api.yaml`):

```
Summary: 1 breaking, 0 warnings, 2 info

⚠️  Breaking changes detected!
  [error] document.paths./pets.get.parameters[limit:query].required: required changed from false to true
```

### High-Performance Diffing with Pre-Parsed Documents

See also: [Parsed documents example](https://pkg.go.dev/github.com/erraggy/oastools/differ#example-package-Parsed) on pkg.go.dev

When processing multiple comparisons or integrating with other oastools packages, use pre-parsed documents for 28x faster performance:

```go
package main

import (
    "fmt"
    "log"
    "time"
    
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
    
    // Compare using parsed documents (skips parsing overhead)
    start := time.Now()
    result, err := differ.DiffWithOptions(
        differ.WithSourceParsed(*source),
        differ.WithTargetParsed(*target),
        differ.WithMode(differ.ModeBreaking),
    )
    elapsed := time.Since(start)
    
    if err != nil {
        log.Fatal(err)
    }
    
    fmt.Printf("Diff completed in %v\n", elapsed)
    fmt.Printf("Changes: %d\n", len(result.Changes))
}
```

### Grouping Changes by Category

See also: [Change analysis example](https://pkg.go.dev/github.com/erraggy/oastools/differ#example-package-ChangeAnalysis) on pkg.go.dev

Organize diff results for better reporting:

```go
package main

import (
    "fmt"
    "log"
    
    "github.com/erraggy/oastools/differ"
)

func main() {
    result, err := differ.DiffWithOptions(
        differ.WithSourceFilePath("api-v1.yaml"),
        differ.WithTargetFilePath("api-v2.yaml"),
        differ.WithMode(differ.ModeBreaking),
    )
    if err != nil {
        log.Fatal(err)
    }
    
    // Group changes by category
    categories := make(map[differ.ChangeCategory][]differ.Change)
    for _, change := range result.Changes {
        categories[change.Category] = append(
            categories[change.Category], change)
    }
    
    // Report in logical order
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
                fmt.Printf("  [%s] %s\n", change.Severity, change.String())
            }
        }
    }
}
```

**Example Output** (the two documents above):

```
parameter Changes (2):
  [error] ✗ document.paths./pets.get.parameters[limit:query].required [modified] parameter: required changed from false to true
  [info] ℹ document.paths./pets.get.parameters[offset:query] [added] parameter: parameter "offset" in query added

info Changes (1):
  [info] ℹ document.info.version [modified] info: API version changed from "1.0.0" to "2.0.0"
```

### Filtering Changes by Severity

See also: [Filter by severity example](https://pkg.go.dev/github.com/erraggy/oastools/differ#example-package-FilterBySeverity) on pkg.go.dev

Focus on specific severity levels:

```go
package main

import (
    "fmt"
    "log"
    
    "github.com/erraggy/oastools/differ"
)

func main() {
    result, err := differ.DiffWithOptions(
        differ.WithSourceFilePath("api-v1.yaml"),
        differ.WithTargetFilePath("api-v2.yaml"),
        differ.WithMode(differ.ModeBreaking),
        differ.WithIncludeInfo(false), // Exclude informational changes
    )
    if err != nil {
        log.Fatal(err)
    }
    
    // Only process breaking changes (Critical + Error)
    var breaking []differ.Change
    for _, change := range result.Changes {
        switch change.Severity {
        case differ.SeverityCritical, differ.SeverityError:
            breaking = append(breaking, change)
        }
    }
    
    if len(breaking) == 0 {
        fmt.Println("No breaking changes found")
        return
    }
    
    fmt.Printf("Found %d breaking changes:\n", len(breaking))
    for _, change := range breaking {
        fmt.Printf("  %s\n", change.String())
    }
}
```

### Comparing Multiple API Version Pairs

See also: [Reusable differ example](https://pkg.go.dev/github.com/erraggy/oastools/differ#example-package-ReusableDiffer) on pkg.go.dev

When you need to analyze an API's evolution across multiple versions:

```go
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
    d.IncludeInfo = false
    
    // Compare multiple version pairs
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
            fmt.Printf("  ⚠️  %d warnings\n", result.WarningCount)
        } else {
            fmt.Printf("  ✓ No breaking changes\n")
            if result.WarningCount > 0 {
                fmt.Printf("  ℹ️  %d warnings\n", result.WarningCount)
            }
        }
    }
}
```

[↑ Back to top](#top)

## Schema Comparison Details

Schema comparison covers:

**Type Information:** type, format

**Numeric Constraints:** multipleOf, maximum, minimum

**String Constraints:** maxLength, minLength, pattern

**Array Constraints:** maxItems, minItems, uniqueItems

**Object Constraints:** maxProperties, minProperties, the `required` list

**OAS-specific Fields:** nullable, readOnly, writeOnly, deprecated

**Boolean schemas:** rewriting `true` as the empty schema `{}` or back reports nothing. `false` accepts nothing, so a schema that becomes `false` accepts less.

**Fixed values:** `const` is an `enum` of one value, so rewriting one as the other reports nothing. An `enum` of no value (`enum: []`) allows nothing, and is reported when it is added or removed. A `const` of `null` is not read. Values are compared as JSON values: `1` equals `1.0`, and `1` to `"1"` is a value removed and another added. A message writes a number in full (`0.0000001`, not `1e-7`). Where both sides are an `enum`, a number or a bool is put in quotes when no string of that `enum` reads the same: `enum value "1" removed` for `[1, 2]` to `[2]`, and `enum value 1 removed`, `enum value "1" added` for `[1]` to `["1"]`.

**Subschemas by name:** a `patternProperties` entry added or removed is graded by [the direction it is used in](#how-a-schema-change-is-graded). A `$defs` entry added is INFO and one removed WARNING.

**Identifiers:** `$id`, `$anchor`, `$dynamicAnchor` and `$dynamicRef` are compared as strings. What a changed one reaches is not followed, so it is an ERROR, except an `$anchor` that was added, which nothing referred to: a WARNING.

The exclusive bounds ([#675](https://github.com/erraggy/oastools/issues/675)), `minContains`, `maxContains`, `dependentRequired` and `discriminator` are not compared. A `maximum` or `minimum` that one document writes where the other writes a numeric `exclusiveMaximum` or `exclusiveMinimum` is therefore an ERROR in a request and in a response, unless it is the same bound in the spelling of OAS 3.0 (`maximum: 5` beside `exclusiveMaximum: true`) and of 3.1 (`exclusiveMaximum: 5`).

### References

A `$ref` is a way of writing, so it is not reported for its own sake. Moving a definition behind a `$ref`, or writing one out, reports nothing when the content is the same.

| Edit | Reported |
|---|---|
| A component changes | once, where it is declared |
| A `$ref` is pointed at a different component, or swapped with a definition written in place, and the two differ | the differences once for each [direction](#which-way-a-schema-is-used), at one of those places, and a `<place>.$ref` change at every place with the gravest severity found |
| The same, and the two are alike | nothing at the place |
| A `$ref` that cannot be followed changes (another document, a pointer into a component, an anchor, an undefined name) | an ERROR at `<place>.$ref`, or a WARNING for a link |

Where both sides are references, what is written beside each is compared as written, apart from the targets. OAS 2.0 and 3.0 ignore what stands beside a schema's `$ref`, so between two such documents a change to it is an INFO that says so. From OAS 3.1 a constraint beside a schema's `$ref` applies along with its target, so a `$ref` with one cannot be compared with a schema written in place: that change says so and is an ERROR. A description beside a schema's `$ref` is carried over to its target.

The order of `allOf`, `anyOf` and `oneOf` means nothing, so entries naming one component are compared with each other wherever they stand, and the rest in the order they come.

Within one version, a parameter declared under one name in both documents is compared only where it is declared, not again at each operation that takes it. Pairs are followed 32 deep, and past about 100,000 additions no further pair is started, so a small document cannot make an unbounded report. A place past either bound gets an ERROR that says it was not compared.

A Media Type `$ref` is followed only in a document read as YAML: the parser does not keep one read from JSON.

### Tuple-Form items and additionalItems

`items`, `additionalItems`, `additionalProperties`, `unevaluatedItems` and `unevaluatedProperties`
each hold either a single schema, a boolean, or a list of schemas: the tuple form, which JSON
Schema 2020-12 later renamed to `prefixItems`.

Only `items` and `additionalItems` legally hold a tuple, and only in OAS 2.0. The parser promotes
a list on all five fields, so a malformed document can produce the shape anywhere, and the differ
compares it wherever it appears rather than reporting the document unrecognizable.

Two tuples are compared element by element, and the reported path carries the index:

```
document.definitions.A.items[0].type   schema type changed
document.definitions.A.items[1]        items tuple element removed
```

Element severities match `prefixItems`, so the same edit reports the same way under either
spelling. Elements present in both are compared recursively, and one present on one side only is
graded by [what the other side asks there](#properties-and-elements-defined-on-one-side-only).

When a field changes shape (tuple to single schema, tuple to boolean, and so on) the change is
reported once at the field path, naming both shapes rather than element by element.

`additionalItems` is graded as `additionalProperties` is.

### How a Schema Change Is Graded

A schema change breaks a client in one of two ways, depending on which way the values travel:

- **Request:** the client sends them. A change that accepts less breaks it, because a value it was free to send is refused.
- **Response:** the client receives them. A change that accepts more breaks it, because it can get a value it was told would never come.

A schema used both ways, or by no operation, gets the stricter of the two grades.

| Change | Request | Response | Both or neither |
|---|---|---|---|
| `type` narrowed (`number` to `integer`, `[string, "null"]` to `string`, one added) | ERROR | WARNING | ERROR |
| `type` widened, the reverse | WARNING | ERROR | ERROR |
| `type` changed otherwise (`string` to `integer`) | ERROR | ERROR | ERROR |
| `nullable` removed | ERROR | WARNING | ERROR |
| `nullable` added | WARNING | ERROR | ERROR |
| `required` entry added | ERROR | INFO | ERROR |
| `required` entry removed | INFO | ERROR | ERROR |
| Property added to an object that writes nothing for the properties it does not name | INFO | INFO | INFO |
| Property added beside `additionalProperties: true`, or another keyword that took what the property refuses | ERROR | INFO | ERROR |
| `readOnly` property added beside such a keyword, unless [that said `readOnly` of it already](#readonly-and-writeonly) | ERROR | as any other | ERROR |
| Property added where the source refused it | INFO | ERROR | ERROR |
| Property added where the source asked the same of it, or that accepts anything | INFO | INFO | INFO |
| Property added otherwise | ERROR | ERROR | ERROR |
| The INFO of a property added together with its `required` entry (the entry is a change of its own) | WARNING | INFO | WARNING |
| Property removed from an object that writes nothing for the properties it does not name | WARNING | WARNING, or ERROR if it was required | WARNING, or ERROR if it was required |
| Property removed beside `additionalProperties: true`, or another keyword that takes what the property refused | WARNING | ERROR | ERROR |
| Property removed from an OAS 3.1 or later document, where the keyword that governs it from then on [calls it `readOnly`](#readonly-and-writeonly) | ERROR | as any other | ERROR |
| Property removed where the target refuses it | ERROR | WARNING, or ERROR if it was required | ERROR |
| Property removed where the target asks the same of it, or that accepted anything | WARNING | WARNING, or ERROR if it was required | WARNING, or ERROR if it was required |
| Property removed otherwise | ERROR | ERROR | ERROR |
| `enum` value removed, or a whole `enum` or a `const` added | ERROR | INFO | ERROR |
| `enum` value added, or a whole `enum` or a `const` removed | INFO | ERROR | ERROR |
| `const` changed | ERROR | ERROR | ERROR |
| A `minimum`, `maximum`, length or count bound added or tightened, `uniqueItems` set | ERROR | WARNING | ERROR |
| Such a bound relaxed or removed, `uniqueItems` unset | WARNING | ERROR | ERROR |
| `minLength`, `minItems` or `minProperties` of 0 added or removed, which refuses nothing | WARNING | WARNING | WARNING |
| `multipleOf` added, or changed to a multiple of itself (2 to 4) | ERROR | WARNING | ERROR |
| `multipleOf` removed, or changed to a divisor of itself (4 to 2) | WARNING | ERROR | ERROR |
| `multipleOf` changed otherwise (2 to 3) | ERROR | ERROR | ERROR |
| `pattern` added | ERROR | WARNING | ERROR |
| `pattern` removed | WARNING | ERROR | ERROR |
| `pattern` changed | ERROR | ERROR | ERROR |
| `format` added, or narrowed (`int64` to `int32`, `double` to `float`) | ERROR | WARNING | ERROR |
| `format` removed, or widened, the reverse | WARNING | ERROR | ERROR |
| `format` changed otherwise | ERROR | ERROR | ERROR |
| `format: password` added or removed, which asks nothing | WARNING | WARNING | WARNING |
| `additionalProperties`, `additionalItems`, `unevaluatedProperties` or `unevaluatedItems` accepts less | ERROR | INFO | ERROR |
| The same keywords accept more | WARNING, or INFO for `false` that becomes `true` and for a removed `false` of the two `additional` ones | ERROR | ERROR |
| `items` accepts less, or was added | ERROR | WARNING | ERROR |
| `items` accepts more, or was removed | WARNING | ERROR | ERROR |
| `items` that accepts anything added or removed | WARNING | WARNING | WARNING |
| `allOf` entry added | ERROR | INFO | ERROR |
| `allOf` entry removed | INFO | ERROR | ERROR |
| `allOf` entry that asks nothing (`{description: d}`) added or removed | INFO | INFO | INFO |
| `allOf` entry that is `readOnly` added or removed | [as `readOnly` itself](#readonly-and-writeonly) | as above | the graver of the two |
| `allOf` entry that is `writeOnly` added or removed | as above | ERROR | ERROR |
| First `anyOf` or `oneOf` entries added, or last ones removed, for one that is `readOnly` | as for `allOf`, or as below if that is graver | as below | the graver of the two |
| The same for one that is `writeOnly` | as below | ERROR | ERROR |
| `then`, `else` or `dependentSchemas` entry that is `readOnly` or `writeOnly` added or removed | as for `allOf` | as for `allOf` | as for `allOf` |
| `anyOf` entry removed, or the first ones added | ERROR | INFO | ERROR |
| `anyOf` entry added, or the last ones removed | INFO | ERROR | ERROR |
| `oneOf` entry removed that shares no value with another, or the first ones added | ERROR | WARNING | ERROR |
| `oneOf` entry added that shares no value with another, or the last ones removed | WARNING | ERROR | ERROR |
| `oneOf` entry added or removed that [may share one](#entries-of-oneof) | ERROR | ERROR | ERROR |
| `not`, `propertyNames` or a `dependentSchemas` entry added | ERROR | WARNING | ERROR |
| `not`, `propertyNames` or a `dependentSchemas` entry removed | WARNING | ERROR | ERROR |
| `propertyNames` or a `dependentSchemas` entry that asks nothing added or removed | WARNING | WARNING | WARNING |
| `contains` added | ERROR | INFO | ERROR |
| `contains` removed | WARNING | ERROR | ERROR |
| A schema replaced by `false`, which accepts nothing | ERROR | INFO | ERROR |
| `false` replaced by another schema | INFO | ERROR | ERROR |
| The schema of a request body added | ERROR | WARNING | by its place |
| The schema of a response body, a parameter or a header added | ERROR | INFO | by its place |
| The schema of a body, a parameter or a header removed | WARNING | ERROR | by its place |
| `readOnly` added, and removed from an OAS 2.0 or 3.0 document | ERROR | WARNING | ERROR |
| `readOnly` removed from an OAS 3.1 or later document | WARNING | WARNING | WARNING |
| `writeOnly` changed | WARNING | ERROR | ERROR |
| Version lowered from 3.1 or later to 3.0 or 2.0, for each `readOnly` property | ERROR | not reported | ERROR |
| Version raised from 2.0 or 3.0 to 3.1 or later, for each `required` entry of a `readOnly` property | ERROR | not reported | ERROR |
| The same, for each `readOnly` schema of a whole body, parameter or header, in `items`, `additionalItems` or `additionalProperties` | ERROR | not reported | ERROR |
| Version raised to 3.1 or later, or lowered from there, for each keyword beside a `$ref` that does not [repeat what it names](#readonly-and-writeonly) | as that keyword added, or removed, in the rows above | the same | the same |
| `deprecated` set | WARNING | WARNING | WARNING |
| `if` added beside a `then` or `else`, or one of those added beside an `if` | ERROR | WARNING | ERROR |
| The same removed | WARNING | ERROR | ERROR |
| `if` without either, or either without an `if`, which ask nothing | WARNING | WARNING | WARNING |
| `patternProperties` entry added that asks more, where nothing refused such a name | ERROR | WARNING | ERROR |
| `patternProperties` entry removed that asked more, where nothing refuses such a name | WARNING | ERROR | ERROR |
| `patternProperties` entry added where `additionalProperties: false` refused every such name | WARNING | ERROR | ERROR |
| `patternProperties` entry removed where it refuses every such name now | ERROR | WARNING | ERROR |
| `patternProperties` entry added or removed that accepts anything, or asks the same as `additionalProperties`, where nothing refuses such a name | WARNING | WARNING | WARNING |
| `patternProperties` entry added or removed otherwise | ERROR | ERROR | ERROR |
| `contentEncoding`, `contentMediaType` or `contentSchema` added | ERROR | INFO | ERROR |
| The same removed | WARNING | ERROR | ERROR |
| `contentEncoding` or `contentMediaType` changed | ERROR | ERROR | ERROR |
| `prefixItems` entry or OAS 2.0 tuple element added or removed | as a property, by what the other side asks at its position | | |
| `$defs` entry added | INFO | INFO | INFO |
| `$defs` entry removed | WARNING | WARNING | WARNING |
| Component schema removed | ERROR | ERROR | ERROR |
| Component schema added, `title` or `description` changed, `deprecated` unset | INFO | INFO | INFO |

Where the differ does not work out whether a schema accepts more or less, the change is an ERROR in every column. A row that stays below ERROR in every column is a change that breaks no client relying on what the document states: an annotation, a definition nothing applies, a constraint that asks nothing new, one whose break is a change of its own, or a property defined where the schema [said nothing of the names it left out](#properties-and-elements-defined-on-one-side-only). The last of these can still refuse a client that sent such a name.

#### readOnly and writeOnly

In OAS 2.0 and 3.0 `readOnly` says who sends a property, and its `required` entry holds only where it is received. So a request can be refused for holding a property that became `readOnly`, and for leaving out one that no longer is. `writeOnly` is the same for a response, at every version. From OAS 3.1 `readOnly` is an annotation: a request can hold the property and a `required` entry asks for it there too, so the property is graded as any other is. With this schema in a request, adding `required: [id]` is INFO in 3.0 and an ERROR from 3.1, where `{}` was accepted and is refused:

```yaml
type: object
properties:
  id: {type: string, readOnly: true}
```

`readOnly` added to a property is an ERROR in a request at every version: 3.1 says that a server MAY treat a `readOnly` field as an error, so a client that sends it can be refused. `readOnly` removed is an ERROR in 2.0 and 3.0, where the `required` entry holds for a request from then on. From 3.1 the entry held before too, and the server accepts all it did, so removing it is a WARNING. Each document goes by its own version: a removal by that of the source, and an addition by that of the target.

```yaml
type: object
required: [id]
properties:
  id: {type: string, readOnly: true}   # readOnly removed: ERROR in 3.0, WARNING in 3.1
```

The same holds in 2.0 and 3.0 where an entry of the property's `allOf` is what says `readOnly`, or a schema its `$ref` names, so adding `required: [id]` is an INFO in a request here too:

```yaml
type: object
required: [id]   # added
properties:
  id:
    type: string
    allOf:
      - {type: string, readOnly: true}
```

An entry of the property's `allOf`, `anyOf` or `oneOf` can say `readOnly` or `writeOnly` too, itself, by its `$ref` or by an entry of its own. In 3.0 the request `{}` is accepted here, and refused once the `anyOf` is removed, so both the `anyOf` entry and `required[id]` are an ERROR in a request:

```yaml
type: object
required: [id]
properties:
  id:
    type: string
    anyOf:
      - {type: string, readOnly: true}   # removed
```

Another schema applied to the same object can say it as well. This `allOf` entry leaves a client without the `secret` it was promised, so a change to `required[secret]` is reported, an ERROR in a response at every version. Where the entry goes again that change is INFO. In 2.0 and 3.0 an entry that says `readOnly` does the reverse for a request: the one that goes is the ERROR. That holds as well where some other component, used or not, extends this schema and calls `secret` `writeOnly` in both documents.

```yaml
type: object
required: [secret]
properties:
  secret: {type: string}
allOf:
  - properties:
      secret: {type: string, writeOnly: true}   # added
```

A property that is both `readOnly` and `writeOnly`, which 3.0 forbids, counts as neither for its `required` entry, wherever the two are written. Here `V` says one and the entry beside it the other, so a response has to hold `a`. Once `V` no longer says `readOnly` only `writeOnly` is left, and `required[a]` is an ERROR in a response:

```yaml
type: object
required: [a]
properties:
  a:
    allOf:
      - $ref: "#/components/schemas/V"   # was readOnly
      - writeOnly: true
```

An annotation is read from the `properties` of each schema applied to the object. One that reaches the property only through a `patternProperties` entry is not read for this, so a `required` entry that such an entry takes out of effect is not reported. An entry of an `anyOf` or a `oneOf` that requires the property and says it is `writeOnly` is read as taking the required entry around it out of effect, though it speaks only for the values it accepts: a schema that then says the same for every value takes the property from the other values too, and that is not reported. A `then` or an `else` is read though no `if` stands beside it, which can give an ERROR where no client breaks.

A parse puts each schema at one place. A document built in Go can put one `*parser.Schema` inside two others, and a reference inside it is then read with what stands beside the first of them.

A `$ref` that is not followed may say either. In 2.0 and 3.0 removing one can leave a request refused for the lack of `id`, so `required[id]` is an ERROR in a request here. Adding one can leave a client without `id`, so the entry is an ERROR in a response then, at every version. The message says that it is not worked out:

```yaml
type: object
required: [id]
properties:
  id: {type: string}
allOf:
  - $ref: "other.yaml#/Base"   # removed
```

Defining a `readOnly` property in an object that says `additionalProperties: true` is an ERROR in a request at every version, for the same reason as an added `readOnly`: a client was told it could send anything under that name, and can be refused for it now. From 3.1 that holds for a `readOnly` in a new `additionalProperties`, `patternProperties`, `unevaluatedProperties`, `items` or `prefixItems` too; 2.0 and 3.0 give the keyword a meaning in `properties` alone. Removing a `writeOnly` one from such an object is an ERROR in a response, where anything can arrive under a name that was not sent before. Where the object writes nothing for the properties it does not name, both are graded [as any property is](#properties-and-elements-defined-on-one-side-only).

From 3.1 the source can have called such a value `readOnly` by the keyword that governed it. Then a server could refuse it before too, and no client is told anything new. So `id` is an INFO here. It would be an ERROR beside `additionalProperties: true`, and in 3.0:

```yaml
type: object
additionalProperties: {type: string, readOnly: true}
properties:
  id: {type: string, readOnly: true}   # added
```

The reverse is a value that such a keyword starts to govern because its own definition goes. A client could send `id` here and can be refused for it now, so the removal is an ERROR in a request. The same goes for an entry of `patternProperties` or `prefixItems`, for `additionalProperties` or `items` beside an unevaluated keyword that says `readOnly`, and for an `allOf` entry:

```yaml
type: object
additionalProperties: {type: string, readOnly: true}
properties:
  id: {type: string}   # removed
```

In 2.0 and 3.0 a name that stays in `required` while its `readOnly` property leaves `properties` is asked for in a request from then on, so this is an ERROR in a request. Defining a `writeOnly` property under a name that `required` already lists is an ERROR in a response for the reverse reason: a client can miss a field it was promised.

```yaml
type: object
required: [id]
properties:
  id: {type: string, readOnly: true}   # removed
```

From 3.1 the request had to hold `id` before too, and the schema that says what it may be is gone. Every request accepted before is accepted now, unless something else in the schema refuses `id`, so this is a WARNING. In a response it is an ERROR at every version, since anything can arrive under a name a client was told about.

#### Properties and elements defined on one side only

A property that leaves `properties` can still be sent, and one that enters it could have been received before, holding whatever the rest of the schema asks of a name it does not define. So its schema is compared with that rest, read from the target for a removal and from the source for an addition:

- `additionalProperties: true` or `{}`, or `unevaluatedProperties: true` where there is no `additionalProperties`, lets anything through
- `additionalProperties: false` refuses it, and so does `unevaluatedProperties: false` where there is no `additionalProperties`
- a schema there asks the same when it is written like the property's own, annotations such as `description` aside
- a `patternProperties` entry counts unless its pattern does not match the name. A match is worked out for a pattern of letters, digits, `_` and `-` with or without `^` and `$`. An entry both documents have with one schema was asked of the value already
- where none of these stands beside it, an [`unevaluatedProperties` around the schema](#keywords-around-a-schema) decides
- a name the schema lists in `required` is one it describes, whatever else it writes

So an optional property added to a request is an ERROR where the object said that other properties are welcome: a client could send `note: 5`, which is refused now. Removing `note` again is an ERROR in a response, since anything can arrive under that name.

```yaml
type: object
additionalProperties: true
properties:
  size: {type: string}
  note: {type: string}   # added
```

It is INFO where nothing could be sent under that name, as with `additionalProperties: false`, and where the new schema accepts anything.

It is also INFO where no schema applied to the object writes any of these keywords. JSON Schema lets any property through there, but the author did not say that properties the schema does not name are part of what it describes, so a client that sent `note: 5` relied on nothing the document states. This is the usual way to add a field, and the same edit without the `additionalProperties` line is INFO in a request and in a response:

```yaml
type: object
properties:
  size: {type: string}
  note: {type: string}   # added: INFO
```

Removing `note` from this one is a WARNING, or an ERROR in a response that listed it in `required`.

That holds where a schema that accepts less makes the whole accept less. Under a `not` it is the reverse, and under an `if`, in a `oneOf` entry that may share a value with another and in a `contains` that `maxContains` counts it can be: the whole then lets through a value it refused, whatever the value holds under other names. So there a property defined is an ERROR in a response and one removed an ERROR in a request. Here no object could arrive before, and `{note: 5}` can now:

```yaml
not:
  type: object
  properties:
    note: {type: string}   # added: ERROR in a response
```

The keyword counts wherever it applies to the same object: in the schema that holds `properties`, in one around it, in an `allOf` (or `anyOf`, `oneOf`, `then`) entry beside it or inside it, in what a `$ref` there names, and around or beside a use of the component the schema is in. A use of a schema with a `discriminator`, or of another name for it, is a use of each of its subtypes here, since it can hold one. So does anything else there that names the property, since it says that the property is part of what the object describes:

- a `required` entry for the name
- a `properties` entry for the name, or a `patternProperties` entry that may match it, unless it is written like the property's own schema
- the name in `dependentRequired`, as a key or in a list, or as a key of `dependentSchemas`
- the name in the `enum` of `propertyNames`, or as its `const`, written there or in a schema it leads to by `$ref`, `allOf` and the like

Only the keyword of the schema itself and an `unevaluatedProperties` around it are compared with the property. For any other the value is taken to have been accepted, so the change is an ERROR. Here a `note` had to be an integer and can be nothing now:

```yaml
allOf:
  - type: object
    properties:
      note: {type: string}   # added: ERROR in a request
  - additionalProperties: {type: integer}
```

Here the request body says the same of `note` beside its use of `Base`, so adding `note: {type: string}` to `Base` is an ERROR, and so it is with `required: [note]` or `properties: {note: {type: integer}}` in place of the pattern:

```yaml
allOf:
  - $ref: "#/components/schemas/Base"   # gains note: {type: string}
patternProperties:
  "^n": {type: integer}
```

Whatever this does not settle is graded as breaking. Here removing `size` from a request is an ERROR, though every `size` is still accepted:

```yaml
type: object
properties:
  size: {type: string, maxLength: 5}   # removed
additionalProperties: {type: string}
```

A `prefixItems` entry is graded the same way by `items`, or else by `unevaluatedItems`, and an OAS 2.0 tuple element by `additionalItems`. A position added after others where none of them is written is INFO, and one added beside `items: true` is an ERROR in a request. The first positions an array is given, where no schema applied to every such array defined any (one entry of an `anyOf`, or a schema beside another use of the component, does not count), are graded as a new `items` is: a `prefixItems` that asks something of an element is an ERROR in a request, since `[1]` was accepted and `prefixItems: [{type: string}]` refuses it. So is one added where a schema applied to the same array defines that position otherwise in its own `prefixItems` or tuple.

A tuple of 2.0 is a `prefixItems` from 3.1, so where one takes the other's place each position is compared with what stood there. The added `prefixItems` is an ERROR in a request here, wherever the array stands, since `["a"]` was accepted and is refused:

```yaml
openapi: 3.1.0   # was 2.0, with items: [{type: string}]
components:
  schemas:
    Row:
      type: array
      prefixItems:
        - {type: integer}
```

The elements after the positions are compared likewise: `additionalItems` beside a tuple is what `items` is beside `prefixItems`. So lowering this to 2.0 as `items: [{type: string}]` with `additionalItems: false` breaks no client, and what is reported of it stays below ERROR. Without the `additionalItems` it is an ERROR in a response, since `["a", 1]` can arrive then:

```yaml
openapi: 3.1.0
components:
  schemas:
    Row:
      type: array
      prefixItems:
        - {type: string}
      items: false
```

Where `additionalProperties` or `items` is absent, the `unevaluatedProperties` or `unevaluatedItems` beside it governs the same values. Adding `additionalProperties: {type: string}` beside `unevaluatedProperties: false` therefore lets strings in, and is an ERROR in a response.

#### Which way a schema is used

| Place | In `paths` | In a webhook or a callback |
|---|---|---|
| Parameter, request body | request | response |
| Response body, response header | response | request |

In a webhook or a callback the API makes the request and the client answers it, so the two are the other way round. A callback of a webhook is turned round twice. An operation's own `callbacks` are not compared yet ([#581](https://github.com/erraggy/oastools/issues/581)), so for a callback this shows only in the grade of a schema under `components` that the callback uses: a parameter, a request body or a header removed inside one is not reported.

The same holds for what is not a schema. A parameter, a request body or a header made required is graded like a `required` entry added, and one made optional like an entry removed. A parameter, a request body or a response header that is removed is an ERROR, optional or required, in `paths` and in a webhook: a client that sent it gets another result, since it is no longer read, and one that read it no longer finds it. OAS 3 says that a header parameter named `Accept`, `Content-Type` or `Authorization`, and a response header named `Content-Type`, are ignored, so removing one of those from an OAS 3 document takes nothing from a client and stays a WARNING. For the same reason adding one as required, making one required and a change to its schema are graded as harmless. A media type removed from a request body is an ERROR and one added is INFO. In a webhook, where the client has to read the body, the reverse holds. A media type removed from a response is an ERROR both ways: a client that asks for it by an `Accept` header is refused, and one that sends the response can no longer send it. A response code removed from a webhook is an ERROR for that reason too, an error code as well.

A status code that a document stops listing is covered from then on by its range (`4XX`) or by `default`, where the document has one of them, and one it starts to list was covered by them before in the same way. With neither entry, the code alone is removed or added. Where the two do not say the same of the answer, the change is an ERROR for a client that relied on the first. The message names the entry. A media type and the range that covers it (`*/*`) are read the same way. Here a client was told that a 404 is a string:

```yaml
responses:
  default:
    description: any other answer
    content: {application/json: {schema: {type: string}}}
  "404":   # added
    description: not found
    content: {application/json: {schema: {type: object}}}
```

Two such entries are compared by their media types, their headers (one the later entry lacks counts as removed, one it alone has counts where it is required, and a `Content-Type` entry of an OAS 3 document counts for nothing in either) and the schemas of both, where a schema has to accept anything or to be written like the other. Whatever that leaves open is an ERROR.

The schema of a parameter or header is graded as added or removed too, and one replaced by `content` or an OAS 2.0 type is an ERROR, since the two are not compared. Where both documents use `content`, the schema in it is compared like any other, and another media type is an ERROR, since the value is written in another way:

```yaml
parameters:
  - name: filter
    in: query
    content:
      application/json:           # changed to application/xml: ERROR
        schema: {type: string}    # changed to integer: ERROR in a request
```

A schema under `components` (or `definitions`) is graded by where the operations of both documents use it, however many `$ref`s lie between: through properties, `allOf`, reusable parameters, bodies, responses, headers, path items and callbacks, the schemas a `discriminator` maps to, and those that extend the discriminated schema by `allOf`. An `allOf` written in place that names a discriminated schema can hold any of these too. So can a component that includes the discriminated schema and defines no property of its own, since it is another name for that schema. A component that defines a property is one subtype, so it can hold only what extends it in turn:

```yaml
Pet:
  type: object
  required: [petType]
  properties: {petType: {type: string}}
  discriminator: {propertyName: petType}
Cat:                   # returned by GET /cats
  allOf:
    - $ref: "#/components/schemas/Pet"
    - properties: {mood: {enum: [calm, wild, sleepy]}}
Wrap:                  # no property of its own: any Pet, a Cat too
  allOf: [{$ref: "#/components/schemas/Pet"}]
  minProperties: 1
Dog:                   # a property of its own: a subtype beside Cat
  allOf:
    - $ref: "#/components/schemas/Pet"
    - properties: {bark: {type: boolean}}
```

Removing `sleepy` from `mood` is an ERROR where a request body is `Pet` or `Wrap`, since a client may send a cat there, and INFO where the only request body is `Dog`. In the other direction, a value added to `mood` is an ERROR where a response is `Pet` or `Wrap` and requests alone hold `Cat`.

A component's own keywords are those written in it or in an entry of its `allOf`, at any depth, and those of a component one of them names by `$ref` that neither has a `discriminator` nor extends a schema with one (a set of fields kept under a name). It defines a property of its own where they hold `patternProperties`, an `additionalProperties` schema that refuses something, or under `properties` a name that the schema it extends does not define, nor anything that schema includes. Any other keyword (`required`, `minProperties`, `additionalProperties: true`, a `description`) leaves it another name for what it includes, and so does a limit on a property the extended schema has:

```yaml
Known:                 # petType is Pet's: any Pet, a Cat too
  allOf:
    - $ref: "#/components/schemas/Pet"
    - properties: {petType: {enum: [Cat, Dog]}}
```

A schema only an unused component refers to counts as used by nothing. So does one that only a `readOnly` property of a request holds before OAS 3.1, since no request holds it: removing a value from the `enum` of such a component is an ERROR, though the same `enum` written in the property is INFO. A reusable parameter, request body or path item no operation uses is graded as a request, and a reusable response as a response.

Three keywords change the direction of what is under them:

- Under `not`, a schema that accepts more makes the whole accept less, so the grades are swapped.
- Under `if`, either can happen, so both count.
- A `writeOnly` property is only sent, and in OAS 2.0 and 3.0 a `readOnly` one is only received. A change that could break only the other direction gets the milder grade. From OAS 3.1 a `readOnly` property is sent and received.

For example, in a 3.0 document `status` is only ever received here, so the added value is an ERROR even though requests use `Order` as well, and a removed value would be INFO. In a 3.1 document the removed value is an ERROR too:

```yaml
components:
  schemas:
    Order:
      type: object
      properties:
        status:
          readOnly: true
          type: string
          enum: [open, closed, archived]   # archived is new
```

Each document goes by its own version, so raising one from 3.0 to 3.1 puts the `required` entry of a `readOnly` property into effect for requests. The request `{}` was accepted here and is refused now, so the entry is an ERROR in a request though neither document changed it:

```yaml
openapi: 3.1.0   # was 3.0.3
components:
  schemas:
    Order:
      type: object
      required: [id]
      properties:
        id: {type: string, readOnly: true}
```

The `readOnly` can stand in any schema that applies to the same object, such as the base of an `allOf`, though not in another entry of one `anyOf` or `oneOf`. The entry here is an ERROR for the same reason. Within 2.0 and 3.0 it is one too where `Base` stops defining `id`, since the request then has to hold it:

```yaml
openapi: 3.1.0   # was 3.0.3
components:
  schemas:
    Base:
      properties:
        id: {type: string, readOnly: true}
    Order:
      allOf:
        - $ref: "#/components/schemas/Base"
        - required: [id]
          properties:
            id: {type: string}
```

Were `Base` in another file, its `$ref` would not be followed and could name a schema that says `readOnly`, so raising the version is an ERROR for each entry beside it, with a message that says the entry may hold only now. An entry whose property is known to be `writeOnly` is not reported, since it held for a request before too, even if that `$ref` says `readOnly`. Such a `$ref` counts for the object it is applied to, and not for the objects inside that one.

A `$ref` can also lead to a schema inside a component. It uses that schema by itself, so the `readOnly` beside it, or a `not` around it, takes nothing away. With this parameter `status` is sent in 3.0 too, and a value removed from it is an ERROR. Which schema inside `Order` is meant is not worked out, so the parameter counts for all of them:

```yaml
parameters:
  - name: status
    in: query
    schema: {$ref: "#/components/schemas/Order/properties/status"}
```

Lowering the version tells a client the reverse: 3.1 calls `readOnly` an annotation, 3.0 says that such a property SHOULD NOT be sent in a request, and 2.0 that it MUST NOT. So every `readOnly` property of a schema used in a request is an ERROR, optional or required, as one that becomes `readOnly` within one version is. Nothing is reported for a schema that is only received. The request `{id: a}` was fine here, and should not be sent now:

```yaml
openapi: 3.0.3   # was 3.1.0
components:
  schemas:
    Order:
      type: object
      properties:
        id: {type: string, readOnly: true}   # ERROR in a request
```

The change is reported at the property, `document.components.schemas.Order.properties.id`. The `required` entry of such a property asks nothing of a request any more, which is an INFO of its own. A `$ref` that is not followed, on the property or beside the schema that defines it, may say `readOnly`, so the property is an ERROR then too, with a message that says it is not known.

What is written beside a `$ref` is ignored before 3.1 and applies from there. So raising the version does what adding the keyword does within one version, and lowering it what removing the keyword does, though both documents write the same. The request `{"note": "abcd"}` was fine here and is refused now:

```yaml
openapi: 3.1.0   # was 3.0.3
components:
  schemas:
    Order:
      type: object
      properties:
        id: {$ref: "#/components/schemas/Text", readOnly: true}      # ERROR in a request, WARNING in a response
        note: {$ref: "#/components/schemas/Text", maxLength: 3}      # ERROR in a request, WARNING in a response
        secret: {$ref: "#/components/schemas/Text", writeOnly: true} # WARNING in a request, ERROR in a response
```

From 3.1.0 to 3.0.3 the three are a WARNING in a request, and in a response `note` and `secret` are an ERROR. The change is reported at the keyword, `document.components.schemas.Order.properties.note.maxLength`, with a message that says why. A `title`, `description` or `deprecated` there and an extension change nothing by it. Nor does a `nullable`, which 3.1 does not define. One that only the 2.0 or 3.0 document writes beside a `$ref` was ignored there, so dropping it while the version is raised, or adding it while it is lowered, is not reported (one that only the 3.1 document writes still is):

```yaml
openapi: 3.0.3   # and 3.1.0 without the nullable
components:
  schemas:
    Order:
      type: object
      properties:
        note: {$ref: "#/components/schemas/Text", nullable: true}   # not reported, in either direction
```

Nor does a keyword that repeats what the `$ref` names, since that holds at every version:

```yaml
openapi: 3.1.0   # was 3.0.3
components:
  schemas:
    User: {type: object}
    Order:
      type: object
      properties:
        owner: {$ref: "#/components/schemas/User", type: object}   # not reported
```

The same goes for one that only one of the two documents writes there. A `readOnly` that only the 3.1 document writes, and a `writeOnly` that either writes alone, are still reported as added or removed. The keyword has to be written alike (an `enum` in any order) in the named schema, in an entry of its `allOf`, or in every entry of its `anyOf` or of its `oneOf` (which 2.0 does not have). A `type` counts as repeated only where that schema is not `nullable`. `items`, `properties` and the other keywords that hold schemas are reported even where they are repeated. So is a `const`: 2.0 and 3.0 do not define it, so there the named schema does not limit the value to it.

The same goes for a `readOnly` in `items`, `additionalItems` or `additionalProperties`. 2.0 and 3.0 call the keyword relevant only for `properties` definitions, so it said nothing there. From 3.1 a server MAY treat a `readOnly` field as an error, so the request `["a"]` was fine here and can be refused now. The change is reported at the keyword, `document.components.schemas.Tags.items`:

```yaml
openapi: 3.1.0   # was 3.0.3
components:
  schemas:
    Tags:
      type: array
      items: {type: string, readOnly: true}   # ERROR in a request
```

The schema of a whole request body, parameter or header stands outside `properties` in the same way. The request `q=a` was fine here and can be refused now, and the change is reported at the schema, `document.paths./orders.get.parameters[q:query].schema`. A component is reported where it is used so, and not where it is declared, since what it describes can be a property elsewhere:

```yaml
openapi: 3.1.0   # was 3.0.3
paths:
  /orders:
    get:
      parameters:
        - name: q
          in: query
          schema: {type: string, readOnly: true}   # ERROR in a request
```

Raising the version from 2.0 reports nothing there, since 2.0 has no schema on a parameter other than the body, and the body becomes a `requestBody`, which is reported on its own.

Because the version decides what a schema asks, two schemas written the same can differ. Where a schema moves to another keyword while the version changes, it is compared by what it asks in each version. Here `items` becomes `prefixItems` with the same schema, and the added `prefixItems` is an ERROR in a request, since `[{}]` was accepted in 3.0 and is refused in 3.1. With both documents at 3.1 the first element is asked the same as before, so it is an INFO:

```yaml
openapi: 3.1.0   # was 3.0.3, with items: {type: object, required: [id], ...}
components:
  schemas:
    Orders:
      type: array
      prefixItems:
        - type: object
          required: [id]
          properties:
            id: {type: string, readOnly: true}
```

From 3.1 to 2.0 the lowered version is reported for the schemas under `components`, which are compared with `definitions`. A schema written in a request body itself is not compared, since 2.0 has a body parameter in its place, and the body removed and the parameter added are reported instead.

#### Entries of oneOf

A value has to match one entry of `oneOf` and no other, so an entry that shares a value with another one can refuse it. An entry is graded as in the table where it is known to share none with the others. Two entries are known to share no value where:

- they have no type in common (`string` and `integer`; an `integer` is a `number` too, so those two overlap)
- their `enum` or `const` values have no value in common
- both take only objects, and one requires a property that the other does not allow, or allows only values this list tells apart. The property can be a `kind` with a `const` of its own in each. A `writeOnly` one does not count, nor a `readOnly` one before OAS 3.1, since it can be left out one way

Entries under `allOf` and behind a `$ref` count as part of the schema. Among entries that may overlap, one added or removed is an ERROR in a request and in a response, and so is any change inside one, but for a [property defined or removed where nothing is written for the others](#properties-and-elements-defined-on-one-side-only), which is an ERROR one way only. A request with `3` was accepted here, and matches both entries now:

```yaml
oneOf:
  - type: integer
  - type: number   # added
```

A `discriminator` is not read for this. Cards and banks that only their names tell apart may overlap. So may the entries of a very large `oneOf` or `enum`, since the work of telling them apart is bounded.

#### Keywords around a schema

An `unevaluatedProperties` or `unevaluatedItems` governs what no schema applied to the same value names, however deep it stands in `allOf`, `anyOf`, `oneOf`, `if`, `then`, `else` or `dependentSchemas`, or behind a `$ref`. Removing `size` here is an ERROR in a request, since `unevaluatedProperties` now refuses it:

```yaml
allOf:
  - properties:
      name: {type: string}
      size: {type: string}   # removed
unevaluatedProperties: false
```

A component is graded where it is declared, with what stands around the places that use it. It is an ERROR when any use breaks. The keyword counts only in the direction it is used in, so one around a response does not make a removal an ERROR for requests. An entry of `allOf` or of another list that is added or removed counts as naming whatever its `properties`, `patternProperties`, `items` and the like may name.

Under `contains`, a schema that accepts more can make the array refuse more when there is a `maxContains`, because that counts the matches. Every change inside is then an ERROR in both directions, with the same exception as in a `oneOf` entry.

#### What the grade does not see

Each change is graded by itself, with the rest of the schema taken as given. Where that leaves open whether a client breaks, the grade is ERROR, so an ERROR can be one that breaks nobody.

A header OAS 3 says is ignored (`Accept`, `Content-Type` or `Authorization` as a parameter, `Content-Type` in a response) breaks nobody where the change is written in it. A component it names is graded where the component is declared, as one any other header or body may use, so both of these are an ERROR:

```yaml
paths:
  /a:
    get:
      parameters:
        - {name: Accept, in: header, schema: {$ref: "#/components/schemas/Kind"}}
      responses:
        "200":
          description: ok
          headers:
            Content-Type: {$ref: "#/components/headers/CT"}
components:
  headers:
    CT: {schema: {type: string, enum: [a]}}        # b added
  schemas:
    Kind: {type: string, enum: [a, b]}             # b removed
```

A sibling that names a property too is not read. Removing `size` from `properties` is an ERROR in a request here, though the `allOf` still lets it through:

```yaml
properties:
  size: {type: string}   # removed
allOf:
  - properties:
      size: {type: string}
unevaluatedProperties: false
```

Of a keyword for other properties written beside the schema and not in it, only that it is written is read. Adding `note` is an ERROR in a request here, though it was refused before and is refused now:

```yaml
allOf:
  - type: object
    properties:
      note: {type: string}   # added
  - additionalProperties: false
```

A schema beside the one compared that names the property is read only for whether it is written like the property's own schema. Adding `note: {type: string}` to `Base` is an ERROR in a request here, though every `note` accepted before is accepted now:

```yaml
allOf:
  - $ref: "#/components/schemas/Base"   # gains note: {type: string}
  - properties:
      note: {type: string, maxLength: 5}
```

An `unevaluatedProperties` around a `not` is not read for a property defined or removed under the `not`. Adding `note` is an ERROR in a response here, though the keyword refuses every object that holds a `note`:

```yaml
not:
  properties:
    note: {type: string}   # added
unevaluatedProperties: false
```

What is written beside one use of a component counts for every use of it. With `required: [note]` beside a response's use of `Base`, adding `note` to `Base` is an ERROR in a request that uses `Base` too, though that request said nothing of `note`.

Of an `unevaluatedProperties` around the uses of a component, only that it refuses something is read. Adding `size` to `Base` is an ERROR in a request here, though it was refused before:

```yaml
components:
  schemas:
    Order:   # what the request holds
      allOf: [{$ref: "#/components/schemas/Base"}]
      unevaluatedProperties: false
    Base:
      properties:
        size: {type: string}   # added
```

Six more places are read on the careful side, and can give an ERROR where no client breaks:

- A parameter of a path item counts as sent though every operation replaces it with its own, since a `$ref` into the path item can still lead to it.
- A `$defs` entry counts as applied where it is written, whether or not a `$ref` names it. What it refers to takes the direction of the schema around it, and a change inside it is graded under an `unevaluatedProperties` around that schema.
- A response media type that is removed is an ERROR though a range the response still lists (`application/*`) covers it with the same schema.
- A request media type removed under such a range is an ERROR too, and so is one added under it in a webhook: the two entries are compared by their schemas, and an `encoding` can still tell them apart.
- A `contains` beside `minContains: 0` and no `maxContains` refuses no array, and still counts as a use of the component it names, since its annotations reach the elements it matches.
- A `then` or an `else` with no `if` applies to nothing, and still counts as a use of the component it names.

A `$ref` that is not followed can lead to any schema, so its direction, and an `unevaluatedProperties` or `unevaluatedItems` around it, count for every schema of the document. That is a `$ref` to another document, which can refer back to this one, to this document by its own URI, or to a place outside `components`. For one to a whole path item or callback, both directions count. An `$anchor` or a full `$id` that a component holds is looked up. Here a change to `Order`, which only responses use, is graded for both directions:

```yaml
paths:
  /pets:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {$ref: "#/components/schemas/Pet"}
    post:
      requestBody:
        content:
          application/json:
            schema:
              $ref: "#/paths/~1pets/get/responses/200/content/application~1json/schema"
  /orders:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {$ref: "#/components/schemas/Order"}
```

A document parsed with `ResolveRefs` has no `$ref` left to follow, so its components count as used by nothing. The places that used them are graded by their own direction.

[↑ Back to top](#top)

## Extension Field Coverage

The differ reports a change to any key an object holds that the specification does not define, an `x-` extension or otherwise, at these locations:

**Diffed Locations:** Document level, Info, Server, PathItem, Operation, Parameter, RequestBody, Responses, Response, Header, Link, MediaType, Schema, SecurityScheme, Tag, Components

**Not Diffed:** Paths, Contact, License, ExternalDocs, ServerVariable, Reference, Items, Example, Encoding, Discriminator, XML, OAuthFlows

All extension changes are reported with `SeverityInfo` since extensions are non-normative.

[↑ Back to top](#top)

## Source Map Integration

> **No change carries a position today** ([#650](https://github.com/erraggy/oastools/issues/650)): the differ's paths do not match the source map's, so `HasLocation()` returns `false` and `Location()` returns the path. The options below are accepted, and the rest of this section describes the intended behavior.

Source maps enable **precise change locations** by tracking line and column numbers from your YAML/JSON source files. Without source maps, changes only show JSON paths. With source maps, changes include file:line:column positions that IDEs can click to jump directly to the modification.

**Without source maps:**

```
paths./pets.get.parameters.limit: required changed from false to true
```

**With source maps:**

```
api-v2.yaml:45:11: required changed from false to true
```

The differ compares two documents, so it accepts both `WithSourceMap` (for the source/old document) and `WithTargetMap` (for the target/new document):

```go
source, _ := parser.ParseWithOptions(
    parser.WithFilePath("api-v1.yaml"),
    parser.WithSourceMap(true),  // Enable line tracking during parse
)
target, _ := parser.ParseWithOptions(
    parser.WithFilePath("api-v2.yaml"),
    parser.WithSourceMap(true),  // Enable line tracking during parse
)

result, _ := differ.DiffWithOptions(
    differ.WithSourceParsed(*source),
    differ.WithTargetParsed(*target),
    differ.WithSourceMap(source.SourceMap),   // Source document locations
    differ.WithTargetMap(target.SourceMap),   // Target document locations
    differ.WithMode(differ.ModeBreaking),
)

// Changes now include line/column/file info
for _, change := range result.Changes {
    if change.HasLocation() {
        // IDE-friendly format: file:line:column
        fmt.Printf("%s: %s\n", change.Location(), change.Message)
    } else {
        // Fallback to JSON path
        fmt.Printf("%s: %s\n", change.Path, change.Message)
    }
}
```

The `Location()` method returns the IDE-friendly `file:line:column` format pointing to where the change occurred in the target document. The `HasLocation()` method checks if line info is available (returns `true` when `Line > 0`).

[Back to top](#top)

## Integration with Other Packages

The differ integrates naturally with the oastools ecosystem:

```go
// Parse → Validate → Diff workflow
source, _ := parser.ParseWithOptions(parser.WithFilePath("api-v1.yaml"))
target, _ := parser.ParseWithOptions(parser.WithFilePath("api-v2.yaml"))

// Validate both documents
sourceVal, _ := validator.ValidateWithOptions(validator.WithParsed(*source))
targetVal, _ := validator.ValidateWithOptions(validator.WithParsed(*target))

if !sourceVal.Valid || !targetVal.Valid {
    log.Fatal("Documents must be valid before comparison")
}

// Compare validated documents
result, _ := differ.DiffWithOptions(
    differ.WithSourceParsed(*source),
    differ.WithTargetParsed(*target),
    differ.WithMode(differ.ModeBreaking),
)
```

[↑ Back to top](#top)

## Best Practices

**Always use ModeBreaking for production workflows** to get severity classifications that enable automated decision-making.

**Document all breaking changes in release notes** with migration guides for each Critical or Error severity change.

**Consider deprecation first** before removing features. Deprecating an operation or a schema appears as Warning severity, giving consumers time to adapt. Deprecating a parameter is not reported.

**Pin to specific major versions** based on severity levels: Critical and Error changes warrant major version bumps.

**Use the parse-once pattern** when comparing multiple documents or integrating with other packages for a 28x performance improvement.

[↑ Back to top](#top)

## Configurable Breaking Change Rules

Organizations often have custom policies for what constitutes a breaking change. The differ supports configurable rules that let you override default severity levels or completely ignore certain change types.

### Rule Configuration

Use `BreakingRulesConfig` to customize breaking change detection.

> **Not every rule is applied yet.** The rules that take effect are each group's `Added` and `Removed`, `Operation.OperationIDModified` and `Extension.Modified`. The others match no change, so `StrictRules()` and `LenientRules()` apply only part of what they set. An `Added` or `Removed` rule covers every change of that type in its group: `Schema.Removed` also covers removed properties, enum values and `required` list entries. Enum changes are in the schema group wherever they stand, so `Schema.Added` applies to a value added to a parameter's enum and `Parameter.Added` does not.

```go
rules := &differ.BreakingRulesConfig{
    Operation: &differ.OperationRules{
        // Downgrade operationId changes to Info (not breaking for us)
        OperationIDModified: &differ.BreakingChangeRule{
            Severity: differ.SeverityPtr(differ.SeverityInfo),
        },
    },
    Server: &differ.ServerRules{
        // Completely ignore server removal (we handle this differently)
        Removed: &differ.BreakingChangeRule{Ignore: true},
    },
}

result, err := differ.DiffWithOptions(
    differ.WithSourceFilePath("api-v1.yaml"),
    differ.WithTargetFilePath("api-v2.yaml"),
    differ.WithMode(differ.ModeBreaking),
    differ.WithBreakingRules(rules),
)
```

### Preset Rule Configurations

Three preset configurations are available for common use cases:

```go
// DefaultRules - uses built-in severity defaults
defaults := differ.DefaultRules()

// StrictRules - elevates warnings to errors (stricter)
strict := differ.StrictRules()

// LenientRules - downgrades some errors to warnings (more permissive)
lenient := differ.LenientRules()
```

### Available Rule Categories

| Category | Description | Key Rules |
|----------|-------------|-----------|
| `OperationRules` | Operation-level changes | `Removed`, `OperationIDModified`, `SummaryModified`, `DescriptionModified`, `DeprecatedModified`, `TagsModified`, `Added` |
| `ParameterRules` | Parameter changes | `Removed`, `Added`, `RequiredChanged`, `TypeChanged`, `FormatChanged`, `StyleChanged`, `SchemaChanged`, `DescriptionModified` |
| `RequestBodyRules` | Request body changes | `Removed`, `Added`, `RequiredChanged`, `MediaTypeRemoved`, `MediaTypeAdded`, `SchemaChanged` |
| `ResponseRules` | Response changes | `Removed`, `Added`, `DescriptionModified`, `MediaTypeRemoved`, `MediaTypeAdded`, `HeaderRemoved`, `HeaderAdded`, `SchemaChanged` |
| `SchemaRules` | Schema changes | `Removed`, `Added`, `TypeChanged`, `FormatChanged`, `RequiredAdded`, `RequiredRemoved`, `PropertyRemoved`, `PropertyAdded`, `EnumValueRemoved`, `EnumValueAdded`, `MaximumDecreased`, `MinimumIncreased`, `MaxLengthDecreased`, `MinLengthIncreased`, `PatternChanged`, `NullableRemoved`, `NullableAdded`, `AdditionalPropertiesChanged`, `DescriptionModified` |
| `SecurityRules` | Security scheme changes | `Removed`, `Added`, `TypeChanged`, `ScopeRemoved`, `ScopeAdded` |
| `ServerRules` | Server changes | `Removed`, `Added`, `DescriptionModified`, `VariableChanged` |
| `EndpointRules` | Endpoint changes | `Removed`, `Added`, `DescriptionModified` |
| `InfoRules` | Info object changes | `TitleModified`, `VersionModified`, `DescriptionModified` |
| `ExtensionRules` | Extension field changes | `Removed`, `Added`, `Modified` |

### Struct-Based Configuration

For reusable differ instances:

```go
d := differ.New()
d.Mode = differ.ModeBreaking
d.BreakingRules = &differ.BreakingRulesConfig{
    Operation: &differ.OperationRules{
        OperationIDModified: &differ.BreakingChangeRule{
            Severity: differ.SeverityPtr(differ.SeverityError), // Upgrade to error
        },
    },
}

result1, _ := d.Diff("api-v1.yaml", "api-v2.yaml")
result2, _ := d.Diff("api-v2.yaml", "api-v3.yaml")
```

[↑ Back to top](#top)

## DiffResult Structure

```go
type DiffResult struct {
    // SourceVersion is the OAS version of the source document
    SourceVersion string
    // SourceOASVersion is the enumerated source OAS version
    SourceOASVersion parser.OASVersion
    // SourceStats contains statistical information about the source document
    SourceStats parser.DocumentStats
    // SourceSize is the size of the source document in bytes
    SourceSize int64
    // TargetVersion is the OAS version of the target document
    TargetVersion string
    // TargetOASVersion is the enumerated target OAS version
    TargetOASVersion parser.OASVersion
    // TargetStats contains statistical information about the target document
    TargetStats parser.DocumentStats
    // TargetSize is the size of the target document in bytes
    TargetSize int64
    // Changes contains all detected changes
    Changes []Change
    // BreakingCount is the number of breaking changes (Critical + Error)
    BreakingCount int
    // WarningCount is the number of warnings
    WarningCount int
    // InfoCount is the number of informational changes
    InfoCount int
    // HasBreakingChanges is true if any breaking changes were detected
    HasBreakingChanges bool

    // TargetDocument is the target/right document for ToParseResult() chaining
    TargetDocument any
    // TargetSourcePath is the path of the target document
    TargetSourcePath string
    // TargetSourceFormat is the format of the target document
    TargetSourceFormat parser.SourceFormat
}

// ToParseResult() converts the DiffResult to a ParseResult representing
// the target document, enabling pipeline workflows.

type Change struct {
    Type        ChangeType     // added, removed, modified
    Category    ChangeCategory // endpoint, operation, parameter, etc.
    Severity    Severity       // critical, error, warning, info
    Path        string         // JSON path to changed element
    Message     string         // Human-readable description
    OldValue    any            // Value in the source document, nil for additions
    NewValue    any            // Value in the target document, nil for removals
    Line        int            // 1-based source line, 0 when unknown
    Column      int            // 1-based source column, 0 when unknown
    File        string         // Source file, empty when unknown
}
```

JSON has no spelling for `.inf` or `.nan`, so a result whose `OldValue` or `NewValue` holds one cannot be written as JSON. YAML output can.

[↑ Back to top](#top)

## Package Chaining

The `ToParseResult()` method enables seamless chaining with other oastools packages by converting `DiffResult` to a `parser.ParseResult`. The method returns the **target (right) document**, which fits the pipeline model where you compare old vs new, then continue processing the newer version:

```go
// Diff then validate the new version
diffResult, err := differ.DiffWithOptions(
    differ.WithSourceFilePath("api-v1.yaml"),
    differ.WithTargetFilePath("api-v2.yaml"),
    differ.WithMode(differ.ModeBreaking),
)
if err != nil {
    log.Fatal(err)
}

// Report breaking changes
if diffResult.HasBreakingChanges {
    fmt.Printf("⚠️  %d breaking changes detected\n", diffResult.BreakingCount)
}

// Chain the target (new version) to validator
v := validator.New()
valResult, _ := v.ValidateParsed(*diffResult.ToParseResult())

// Or chain to converter for version upgrade
c := converter.New()
convResult, _ := c.ConvertParsed(*diffResult.ToParseResult(), "3.1.0")
```

This enables workflows like: `diff(v1, v2) → validate(v2) → convert(v2) → publish`

Note: Diff changes are converted to string warnings in the resulting ParseResult, preserving severity and path information in the format `[severity] path: message`.

[↑ Back to top](#top)

---

## Learn More

For additional examples and complete API documentation:

- 📦 [API Reference on pkg.go.dev](https://pkg.go.dev/github.com/erraggy/oastools/differ) - Complete API documentation with all examples
- 🔍 [Simple diff example](https://pkg.go.dev/github.com/erraggy/oastools/differ#example-package-Simple) - Basic semantic diffing
- ⚠️ [Breaking changes example](https://pkg.go.dev/github.com/erraggy/oastools/differ#example-package-BreakingChanges) - Comprehensive breaking change detection
- 📊 [Change analysis example](https://pkg.go.dev/github.com/erraggy/oastools/differ#example-package-ChangeAnalysis) - Grouping changes by category
- 🔧 [Reusable differ example](https://pkg.go.dev/github.com/erraggy/oastools/differ#example-package-ReusableDiffer) - Comparing multiple API versions
