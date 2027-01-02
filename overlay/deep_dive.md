<a id="top"></a>

# Overlay Package Deep Dive

!!! tip "Try it Online"
    No installation required! [Try the overlay tool in your browser →](https://oastools.robnrob.com/overlay)

The [`overlay`](https://pkg.go.dev/github.com/erraggy/oastools/overlay) package implements the [OpenAPI Overlay Specification v1.0.0](https://github.com/OAI/Overlay-Specification), providing a standardized mechanism for augmenting OpenAPI documents through targeted transformations.

## Table of Contents

- [Overview](#overview)
- [Key Concepts](#key-concepts)
- [API Styles](#api-styles)
- [Practical Examples](#practical-examples)
- [JSONPath Reference](#jsonpath-reference)
- [Configuration Reference](#configuration-reference)
- [Package Chaining](#package-chaining)
- [Best Practices](#best-practices)

---

## Overview

Overlays use JSONPath expressions to select specific locations in an OpenAPI document and apply updates or removals. This enables environment-specific customizations, removing internal endpoints for public APIs, or batch-updating descriptions across an entire specification.

**Common use cases:**

- Remove internal/deprecated paths for public documentation
- Add environment-specific server URLs
- Update descriptions or metadata in bulk
- Add vendor extensions across multiple operations

[Back to top](#top)

---

## Key Concepts

### Overlay Document Structure

An overlay document contains:

```yaml
overlay: 1.0.0
info:
  title: Production Customizations
  version: 1.0.0
extends: https://example.com/openapi.yaml  # Optional
actions:
  - target: $.info
    update:
      x-environment: production
  - target: $.paths[?@.x-internal==true]
    remove: true
```

### Action Types

| Type | Description |
|------|-------------|
| **Update** | Merges content into matched nodes. Objects are recursively merged; arrays are appended. |
| **Remove** | Deletes matched nodes from their parent container. Takes precedence if both specified. |

The keys of an object in an update are read as the text the overlay file wrote, as the keys of an OpenAPI document are, so an unquoted status code merges like a quoted one:

```yaml
actions:
  - target: $.paths['/pets'].get.responses
    update:
      404: {description: Not found}   # the same as "404"
```

A key written with no value is a null. Where it meets an object or a list in the target, that value is left as it is and a `WarnNullKeepsTarget` warning names the key, once for each key and each kind of value it met (an object, a list), however many nodes the target matched. The Structured Overlay example of the Overlay 1.0.0 text ends this way, so it applies to a document that has `components` and `tags` without removing either:

```yaml
actions:
  - target: $
    update:
      info: {x-overlay-applied: structured-overlay}
      components:   # kept: update['components'] is null where the target holds an object
      tags:         # kept: update['tags'] is null where the target holds a list
```

A null that meets any other value replaces it, and a null for a key the target lacks is added. The action counts as applied, with or without strict targets. A dry run reports what applying each action to the document as it is would report; like the rest of a dry run, that does not take in what an earlier action of the overlay would have changed. For a target with a recursive descent (`..`) it finds them by applying the action to a copy of the document, since one match can hold another. Three updates have no kept null previewed under such a target: one whose copy would hold more than 1,048,576 values, and two that only a caller building an update in Go can hand in, one that holds itself, through an object or a list, and one that holds a typed parser document.

An update holding a null key with no spelling (`!!null "": value`), or a `!!binary` key that is not UTF-8 text, is refused when the file is parsed.

An integer the overlay does not change keeps every digit the parser read:

```yaml
components:
  schemas:
    Reading: {type: integer, maxLength: 12345678, example: 9007199254740993}
```

Given a typed parser document, each number of it has one of these types in `ApplyResult.Document` (a `map[string]any` document keeps the types it holds):

| Number | Go type |
|--------|---------|
| Integer the parser holds as an integer | `int`, or `int64` where `int` is too short for it, or `uint64` above the `int64` range |
| Whole number between -2^53 and 2^53 the parser holds as a `float64` | `int`, or `int64` where `int` is too short for it |
| Any other number, and negative zero | `float64` |

So YAML output spells `maximum: 1000000` and `example: 1000000.0`, which the parser holds as a `float64`, `1000000` and not `1e+06`. A larger one stays the `float64` it is, since the digits JSON writes for a `float64` can be those of another integer: 1234567890123456800 for 1234567890123456768. In a document built in Go, an integer with such digits that a type declared outside the `parser` package holds is a `float64` too. A Go value that writes its own JSON is written twice when the document holds such digits, and is expected to write the same both times: where the second writing fails, every number with such digits in the document is a `float64`, and where it holds `1` in the place of the digits, the number is read as an integer.

A number in an update is read as the parser reads a YAML one: an integer from -2^63 to below 2^64, written with no fraction and no exponent, keeps every digit, and any other number is a `float64`:

```yaml
actions:
  - target: $.components.schemas.Reading
    update:
      example: 9007199254740993   # written as it is here
      maximum: 1000000.0          # written 1e+06 in YAML output
```

A filter naming an integer compares an integer of the document exactly, and a `float64` with the one nearest to the integer named. The parser holds a `maximum`, `minimum` or `multipleOf` as a `float64`, and in a JSON document also an integer in an extension or in a value such as `example`, `default` or `enum`, so a filter there finds the number the document writes, and with it any other integer that has the same nearest `float64`:

```json
"x-tenants": [
  {"id": 9007199254740992},
  {"id": 9007199254740993}
]
```

`$.x-tenants[?(@.id == 9007199254740992)]` selects both entries here, and only the first one in a YAML document.

An integer in a filter has to be from -2^63 to below 2^63: any other, such as 18446744073709551615, is refused as an invalid number. A number written with a fraction is compared as a `float64` in every document, so `@.id == 9007199254740993.0` selects both entries in YAML too.

The actions are applied to the document's JSON form, so `ApplyParsed` and `DryRun` refuse a document holding a number JSON cannot write:

```yaml
components:
  schemas:
    Reading: {type: number, example: .nan}   # .inf and -.inf likewise
```

### Dry-Run Mode

See also: [Dry-run example](https://pkg.go.dev/github.com/erraggy/oastools/overlay#example-package-DryRun) on pkg.go.dev

Preview changes without modifying the document:

```go
result, _ := overlay.DryRunWithOptions(
    overlay.WithSpecFilePath("openapi.yaml"),
    overlay.WithOverlayFilePath("changes.yaml"),
)
for _, change := range result.Changes {
    fmt.Printf("Would %s %d nodes at %s\n",
        change.Operation, change.MatchCount, change.Target)
}
```

[Back to top](#top)

---

## API Styles

See also: [Basic example](https://pkg.go.dev/github.com/erraggy/oastools/overlay#example-package), [Validate example](https://pkg.go.dev/github.com/erraggy/oastools/overlay#example-package-Validate), [Parse overlay example](https://pkg.go.dev/github.com/erraggy/oastools/overlay#example-package-ParseOverlay) on pkg.go.dev

### Functional Options (Recommended)

```go
result, err := overlay.ApplyWithOptions(
    overlay.WithSpecFilePath("openapi.yaml"),
    overlay.WithOverlayFilePath("changes.yaml"),
)
if err != nil {
    log.Fatal(err)
}
fmt.Printf("Applied %d changes\n", result.ActionsApplied)
```

### Struct-Based (Reusable)

```go
a := overlay.NewApplier()
a.StrictTargets = true  // Fail if any target matches nothing

result1, _ := a.Apply("api1.yaml", "overlay1.yaml")
result2, _ := a.Apply("api2.yaml", "overlay2.yaml")
```

### Pre-Parsed Documents

For performance when processing multiple overlays:

```go
parseResult, _ := parser.ParseWithOptions(parser.WithFilePath("openapi.yaml"))
overlayDoc, _ := overlay.ParseOverlayFile("changes.yaml")

result, _ := overlay.ApplyWithOptions(
    overlay.WithSpecParsed(*parseResult),
    overlay.WithOverlayParsed(overlayDoc),
)
```

[Back to top](#top)

---

## Practical Examples

See also: [Remove action example](https://pkg.go.dev/github.com/erraggy/oastools/overlay#example-package-RemoveAction), [Recursive descent example](https://pkg.go.dev/github.com/erraggy/oastools/overlay#example-package-RecursiveDescent), [Compound filter example](https://pkg.go.dev/github.com/erraggy/oastools/overlay#example-package-CompoundFilter) on pkg.go.dev

### Remove Internal Endpoints

```go
o := &overlay.Overlay{
    Version: "1.0.0",
    Info:    overlay.Info{Title: "Remove Internal", Version: "1.0.0"},
    Actions: []overlay.Action{
        {
            Target: "$.paths[?@.x-internal==true]",
            Remove: true,
        },
    },
}
```

### Update All Descriptions (Recursive Descent)

```go
// Find and update ALL descriptions at any depth
o := &overlay.Overlay{
    Version: "1.0.0",
    Info:    overlay.Info{Title: "Update Descriptions", Version: "1.0.0"},
    Actions: []overlay.Action{
        {
            Target: "$..description",
            Update: "Updated by overlay",
        },
    },
}
```

### Compound Filters

```go
// Match paths that are BOTH deprecated AND internal
o := &overlay.Overlay{
    Version: "1.0.0",
    Info:    overlay.Info{Title: "Filter Test", Version: "1.0.0"},
    Actions: []overlay.Action{
        {
            Target: "$.paths[?@.deprecated==true && @.x-internal==true]",
            Update: map[string]any{"x-removal-scheduled": "2025-01-01"},
        },
    },
}
```

### Validation Before Application

```go
o, _ := overlay.ParseOverlayFile("changes.yaml")
if errs := overlay.Validate(o); len(errs) > 0 {
    for _, err := range errs {
        fmt.Printf("Validation error: %s\n", err.Message)
    }
}
```

[Back to top](#top)

---

## JSONPath Reference

| Expression | Description | Example |
|------------|-------------|---------|
| `$.field` | Root field access | `$.info`, `$.paths` |
| `$.paths['/users']` | Bracket notation | Access path by key |
| `$.paths.*` | Wildcard | All paths |
| `$.servers[0]` | Array index | First server |
| `$.servers[-1]` | Negative index | Last server |
| `$..field` | Recursive descent | Find field at any depth |
| `[?@.key==value]` | Simple filter | Match by property |
| `[?@.a==true && @.b==false]` | Compound AND | Multiple conditions |
| `[?@.a==true \|\| @.b==true]` | Compound OR | Either condition |
| `[?@.a==true && (@.b==1 \|\| @.c==2)]` | Grouping | `&&` binds tighter than `\|\|`; parentheses change that |
| `[?@.key]` | There | Match a property that is there, whatever its value |
| `[?!@.key]` | Not there | Match where the property is missing |
| `[?@.key==null]` | Null | Match a property that is there and `null`, not a missing one |
| `[?@.key && @.key!=null]` | Not null | `!=` alone also matches where the property is missing |

A filter reads the document as oastools writes it, which leaves out some values that say nothing. So `[?@.deprecated]` does not match an operation the source document gives `deprecated: false`, though it does match one that an earlier action gave it. `[?!@.key]` matches every value without that property, which includes text, numbers and lists: `$.paths.*[?!@.operationId]` selects a path item's `summary` and `parameters` beside its operations.

[Back to top](#top)

---

## Configuration Reference

### Functional Options

| Option | Description |
|--------|-------------|
| `WithSpecFilePath(path)` | Path to OpenAPI specification file |
| `WithSpecParsed(result)` | Pre-parsed ParseResult |
| `WithOverlayFilePath(path)` | Path to overlay file |
| `WithOverlayParsed(o)` | Pre-parsed Overlay struct |
| `WithStrictTargets(bool)` | Fail if any target matches nothing |

### Applier Fields

| Field | Type | Description |
|-------|------|-------------|
| `StrictTargets` | `bool` | When true, returns error if any action's target matches zero nodes |

### Result Fields

**ApplyResult:**

| Field | Type | Description |
|-------|------|-------------|
| `Document` | `any` | The modified document |
| `SourceFormat` | `parser.SourceFormat` | The original document format (YAML or JSON) |
| `ActionsApplied` | `int` | Number of actions that matched and modified nodes |
| `ActionsSkipped` | `int` | Number of actions with no matching targets |
| `Changes` | `[]ChangeRecord` | Details of each applied change |
| `Warnings` | `[]string` | Non-fatal warnings during application |
| `StructuredWarnings` | `ApplyWarnings` | Detailed warning information with context |

`ToParseResult()` converts the result to `*parser.ParseResult` for package chaining.

**DryRunResult:**

| Field | Type | Description |
|-------|------|-------------|
| `WouldApply` | `int` | Number of actions that would be successfully applied |
| `WouldSkip` | `int` | Number of actions that would be skipped |
| `Changes` | `[]ProposedChange` | Proposed changes that would be made (different type than ApplyResult) |
| `Warnings` | `[]string` | Non-fatal issues that would occur |
| `StructuredWarnings` | `ApplyWarnings` | Detailed warning information with context |

[Back to top](#top)

---

## Package Chaining

The `ToParseResult()` method enables seamless chaining with other oastools packages by converting `ApplyResult` to a `parser.ParseResult`:

```go
// Apply overlay then validate
applyResult, err := overlay.ApplyWithOptions(
    overlay.WithSpecFilePath("openapi.yaml"),
    overlay.WithOverlayFilePath("changes.yaml"),
)
if err != nil {
    log.Fatal(err)
}

// Chain to validator
v := validator.New()
valResult, _ := v.ValidateParsed(*applyResult.ToParseResult())
fmt.Printf("Valid: %v\n", valResult.Valid)

// Or chain to converter
c := converter.New()
convResult, _ := c.ConvertParsed(*applyResult.ToParseResult(), "3.1.0")
```

This enables workflows like: `parse → overlay → validate → convert`

[Back to top](#top)

---

## Best Practices

1. **Use dry-run first** - Preview changes before applying to production specs (`oastools overlay apply --dry-run -s spec.yaml overlay.yaml`)
2. **Validate overlays** - Call `overlay.Validate()` before application
3. **Order actions carefully** - Actions are applied in order; earlier actions affect later ones
4. **Use StrictTargets in CI** - Catch typos in JSONPath expressions
5. **Combine with converter** - Use `WithPreConversionOverlayFile` and `WithPostConversionOverlayFile` for version migrations

[Back to top](#top)

---

## Learn More

For additional examples and complete API documentation:

- 📦 [API Reference on pkg.go.dev](https://pkg.go.dev/github.com/erraggy/oastools/overlay) - Complete API documentation with all examples
- 🔍 [Dry-run example](https://pkg.go.dev/github.com/erraggy/oastools/overlay#example-package-DryRun) - Preview changes without applying
- ❌ [Remove action example](https://pkg.go.dev/github.com/erraggy/oastools/overlay#example-package-RemoveAction) - Remove nodes from documents
- 🔄 [Recursive descent example](https://pkg.go.dev/github.com/erraggy/oastools/overlay#example-package-RecursiveDescent) - Find fields at any depth
- 🧪 [Compound filter example](https://pkg.go.dev/github.com/erraggy/oastools/overlay#example-package-CompoundFilter) - Complex filter expressions
