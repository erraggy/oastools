# Detecting API Breaking Changes

## Overview

The `differ` package classifies changes between OpenAPI specifications by severity based on their impact on API consumers. This document provides a comprehensive reference for understanding breaking changes and how to handle them.

## Severity Levels

### Critical (API consumers WILL break)

Changes classified as **Critical** will definitively break existing API consumers. These require immediate attention and typically demand a major version bump.

**Examples:**

- Removed endpoints (a path such as `/users/{id}` and everything under it)

**Impact:** Consumers making requests will receive errors or unexpected responses.

**Action Required:** Major version bump (e.g., `v1` → `v2`)

---

### Error (API consumers MAY break)

Changes classified as **Error** severity have a high likelihood of breaking consumers, especially those not written defensively.

**Examples:**

- Removed operations (removing `GET`, `POST`, `DELETE`, etc. from an existing path)
- Removed required request parameters, including moving one to another location (`query` → `header`)
- Removed success response codes (`200`, `201`, etc.) or the default response
- Removed a required request body
- Added required parameters or request bodies
- Made an existing optional parameter or request body required
- Added a field to a schema's `required` list
- Changed parameter or property types (`string` → `integer`, single value → array), except as listed under Warning
- Removed a required property
- Removed enum values (`["A", "B", "C"]` → `["A", "B"]`)
- A schema written in place swapped for a `$ref` with a constraint beside it (OAS 3.1+), or the reverse, which cannot be compared
- Added or changed `const`
- Replaced a property or other named schema with `false`, which accepts nothing
- Tightened constraints (a `minimum`, `maximum`, length or count bound or a `pattern` added, a maximum lowered, a minimum raised)
- Set `additionalProperties` to `false` where it was `true` or omitted
- Removed `nullable`
- Removed a request body content type
- Removed schemas or security schemes, or changed a security scheme's type

**Impact:** Consumers may receive validation errors, type errors, or unexpected behavior.

**Action Required:** Major version bump for public APIs, thorough testing for internal APIs

---

### Warning (API consumers SHOULD be aware)

Changes classified as **Warning** typically won't break consumers but may affect behavior or require updates for best practices.

**Examples:**

- Deprecated operations
- Removed optional parameters or optional properties
- Removed an optional request body
- Removed error response codes, response content types, response schemas, response headers or links
- Removed a reusable parameter, request body, response, header, link, path item or media type definition
- Added error response codes
- Changed an OAS 2.0 parameter from `integer` to `number`, or a response header's `type`
- Relaxed constraints (a maximum raised, a minimum lowered)
- Changed `multipleOf`
- Replaced an `additionalProperties` schema with `false`
- Changed formats or an existing pattern
- Added `nullable`
- Added a `patternProperties` entry, or removed one or a `$defs` entry
- Changed `$id`, `$anchor`, `$dynamicAnchor` or `$dynamicRef`
- Changed a `$ref` that cannot be followed, such as one into another document
- Changed an `operationId`
- Added security schemes
- Removed servers

**Impact:** Consumers may notice a difference in behavior or receive deprecation warnings.

**Action Required:** Check whether consumers rely on each change (a removed optional property or parameter can still break one), document in release notes

---

### Info (Non-breaking changes)

Changes classified as **Info** are backward compatible and generally improve the API without affecting existing consumers.

**Examples:**

- Added new optional parameters, request bodies or properties
- Made a required parameter or request body optional
- Removed a field from a schema's `required` list
- Added new endpoints
- Added new operations to existing paths
- Added new success response codes (e.g., adding `201` when `200` already exists)
- Added new content types, response schemas or response headers
- Added a reusable parameter, request body, response, header, link, path item or media type definition
- Added enum values
- Removed `const`, or added a `$defs` entry
- Changed info, schema, response or response header descriptions, titles or the API version

**Impact:** No negative impact on consumers; may enable new use cases.

**Action Required:** Minor version bump for new functionality, patch for documentation-only changes

---

### References

A `$ref` is not a change in itself. When one is pointed at a different component, or swapped with a definition written out, the two are compared, and `<place>.$ref` carries the most severe difference found. A shared component's own change is reported where it is declared. That includes a shared parameter when both documents are the same major version.

---

### Not reported

These changes produce no output today:

- Operation `summary`, `description` and `tags`
- Parameter `description`, `style` and `deprecated`
- Schema `default` and examples
- Operation `security` requirements and OAuth scopes
- Server variables
- `minContains`, `maxContains`, `dependentRequired` and `discriminator`
- A `const` of `null`: it is read as no `const`, so changing a `const` to `null` reads as removing it
- Reusable examples and callbacks, and an operation's `callbacks` and `servers` ([#581](https://github.com/erraggy/oastools/issues/581))
- A media type's `encoding` and `itemSchema` ([#581](https://github.com/erraggy/oastools/issues/581))
- OAS 2.0 parameter constraints, and `style`, `explode` or `content` ([#582](https://github.com/erraggy/oastools/issues/582))
- Deprecating a response header, and OAS 3.x response examples
- Removing a `minimum`, `maximum`, length or count bound
- Any change to `exclusiveMaximum` or `exclusiveMinimum`
- Adding or removing `multipleOf`

A reusable definition is compared where it is declared, whether or not an operation uses it.

---

## Version Compatibility

### Semantic Versioning Guidance

Based on the severity of changes detected by the differ:

| Severity Level | Version Change | Example | Reason |
|---------------|----------------|---------|--------|
| **Critical** or **Error** | MAJOR | `1.0.0 → 2.0.0` | Breaking change |
| **Warning** | MAJOR if it breaks the public API, otherwise MINOR | `1.0.0 → 2.0.0` or `1.1.0` | Deprecations, removals of optional elements, relaxed constraints |
| **Info** | MINOR for additions, PATCH for documentation only | `1.0.0 → 1.1.0` or `1.0.1` | Backward-compatible changes |

**Mixed Changes:**
If a release contains changes of multiple severities, use the highest severity level to determine the version bump.

For example, if you have:

- 3 Critical changes
- 5 Warning changes
- 10 Info changes

Use a MAJOR version bump (`1.0.0 → 2.0.0`).

---

## Detection and Usage

### Using the differ Package

The `differ` package provides two modes:

1. **ModeSimple:** Detects all changes without severity classification
2. **ModeBreaking:** Classifies changes by severity (Critical, Error, Warning, Info)

**Example:**

```go
import "github.com/erraggy/oastools/differ"

d := differ.New()
d.Mode = differ.ModeBreaking
d.IncludeInfo = true

result, err := d.Diff("api-v1.yaml", "api-v2.yaml")
if err != nil {
    log.Fatal(err)
}

// Check for breaking changes
if result.HasBreakingChanges {
    fmt.Printf("⚠️  Found %d breaking changes\n", result.BreakingCount)

    // Review critical changes
    for _, change := range result.Changes {
        if change.Severity == differ.SeverityCritical {
            fmt.Printf("CRITICAL: %s\n", change.Message)
        }
    }
}
```

### Command Line

```bash
# Detect breaking changes
oastools diff --breaking api-v1.yaml api-v2.yaml

# Hide informational changes
oastools diff --breaking --no-info api-v1.yaml api-v2.yaml
```

---

## Common Scenarios

### Adding a New Endpoint

```yaml
# v1.yaml
paths:
  /users:
    get: ...

# v2.yaml (added /posts)
paths:
  /users:
    get: ...
  /posts:
    get: ...
```

**Severity:** Info (non-breaking)
**Version Change:** Minor (`1.0.0 → 1.1.0`), since it adds functionality

---

### Removing a Required Parameter

```yaml
# v1.yaml
paths:
  /users:
    get:
      parameters:
        - name: id
          in: query
          required: true

# v2.yaml (removed required parameter)
paths:
  /users:
    get:
      parameters: []
```

**Severity:** Error (breaking)
**Version Change:** Major (`1.0.0 → 2.0.0`)
**Impact:** Existing clients sending `id` parameter may not receive expected data

---

### Making an Optional Parameter Required

```yaml
# v1.yaml
parameters:
  - name: filter
    in: query
    required: false

# v2.yaml
parameters:
  - name: filter
    in: query
    required: true
```

**Severity:** Error (likely breaking)
**Version Change:** Major (`1.0.0 → 2.0.0`)
**Impact:** Existing clients not sending `filter` will receive validation errors

---

### Adding a New Optional Parameter

```yaml
# v1.yaml
parameters:
  - name: id
    required: true

# v2.yaml (added optional parameter)
parameters:
  - name: id
    required: true
  - name: filter
    required: false
```

**Severity:** Info (non-breaking)
**Version Change:** Minor (`1.0.0 → 1.1.0`), since it adds functionality
**Impact:** Existing clients continue to work; new functionality available

---

### Changing a Response Type

```yaml
# v1.yaml
responses:
  200:
    schema:
      type: string

# v2.yaml
responses:
  200:
    schema:
      type: object
```

**Severity:** Error (breaking)
**Version Change:** Major (`1.0.0 → 2.0.0`)
**Impact:** Clients expecting a string will fail to parse the response

---

## Best Practices

### For API Developers

1. **Always run differ before releasing** to understand the impact of your changes
2. **Use ModeBreaking** to get severity classifications
3. **Document all breaking changes** in release notes with migration guides
4. **Consider deprecation first** before removing features (a deprecated operation is a Warning)
5. **Version your API properly** based on severity levels

### For API Consumers

1. **Monitor deprecation warnings** to prepare for future breaking changes
2. **Write defensive code** that handles new optional fields gracefully
3. **Pin to specific major versions** of APIs you depend on
4. **Test against new API versions** before upgrading
5. **Subscribe to API change notifications** if available

### For CI/CD Integration

```bash
#!/bin/bash
# Example: Fail CI if breaking changes are detected.
# With --breaking, the command exits 1 on Critical or Error changes.

if ! oastools diff --breaking current-api.yaml proposed-api.yaml; then
  echo "❌ Breaking changes detected, or the diff failed. Review required."
  exit 1
fi

echo "✓ No breaking changes detected"
```

---

## Additional Resources

- **OpenAPI Specification:** [spec.openapis.org/oas](https://spec.openapis.org/oas/)
- **Semantic Versioning:** [semver.org](https://semver.org/)
- **oastools differ package:** [pkg.go.dev/github.com/erraggy/oastools/differ](https://pkg.go.dev/github.com/erraggy/oastools/differ)

For questions or issues, please [open an issue](https://github.com/erraggy/oastools/issues).
