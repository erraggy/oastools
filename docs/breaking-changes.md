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
- Removed request parameters, optional ones too, including moving one to another location (`query` → `header`). A header parameter that OAS 3 says is ignored (`Accept`, `Content-Type`, `Authorization`) is a warning, and adding one as required or changing what is written in one breaks nobody either (a change in a component it names by `$ref` is graded as it is for any other use)
- Removed success response codes (`200`, `201`, etc.) or the default response, or any response code of a webhook
- Added or removed a response code that `default` or a range such as `4XX` describes in another way
- Added a media type to a body that a range such as `*/*` described in another way
- Removed a request body, an optional one too
- Added required parameters or request bodies
- Made an existing optional parameter or request body required
- Changed types to unrelated ones (`string` → `integer`, single value → array)
- A schema that accepts less in a request, or more in a response (see [Requests and Responses](#requests-and-responses))
- Removed a required property from a response
- Removed a response header, an optional one too (a `Content-Type` entry, which OAS 3 says is ignored, is a warning, and no other change written in one is breaking, though one in a component it names by `$ref` is graded as it is for any other use)
- Added a property to a request whose schema says `additionalProperties: true`, so that a client was told it could send anything under its name (a `readOnly` property too, unless from 3.1 the schema already called it `readOnly`), or removed one from such a schema in a response
- Removed a property from a request whose schema then refuses it (`additionalProperties: false`), or added one to a response whose schema refused it
- Made a required response header optional
- A schema written in place swapped for a `$ref` with a constraint beside it (OAS 3.1+), or the reverse, which cannot be compared
- Changed `const` or an existing `pattern`, or a `format` to one that does not take every value of the other
- Added a `format` in a request, or removed one in a response
- Added `readOnly` in a request, or removed it there from an OAS 2.0 or 3.0 document
- Changed `writeOnly` in a response, or added a schema to one that calls a `required` property `writeOnly` (such as an `allOf` entry)
- Lowered the version from 3.1 or later to 3.0 or 2.0 where a request holds a `readOnly` property, or raised it where that property is `required`, or where a `readOnly` schema is that of a whole body, parameter or header or stands in `items`, `additionalItems` or `additionalProperties`
- Raised the version to 3.1 or later, or lowered it from there, where a keyword beside a `$ref` then narrows a request or widens a response, since it applies from 3.1 only
- Removed a property from a request of an OAS 3.1 or later document whose `additionalProperties` is `readOnly`, unless the property was
- Removed a `$ref` that cannot be followed from a request of OAS 2.0 or 3.0, or added one to a response, beside a `required` entry it may say `readOnly` or `writeOnly` of
- Added or removed a `oneOf` alternative that can match a value another one matches
- Changed `$id`, `$dynamicAnchor`, `$dynamicRef` or an existing `$anchor`
- Changed a `$ref` that cannot be followed, such as one into another document
- Removed a response schema
- Removed a content type from a request body or a response
- Changed the media type a parameter or a response header is written in, where `content` describes it
- Removed schemas or security schemes, or changed a security scheme's type

**Impact:** Consumers may receive validation errors, type errors, or unexpected behavior.

**Action Required:** Major version bump for public APIs, thorough testing for internal APIs

---

### Warning (API consumers SHOULD be aware)

Changes classified as **Warning** typically won't break consumers but may affect behavior or require updates for best practices.

**Examples:**

- Deprecated operations
- Removed error response codes of an operation in `paths`, or response links
- Removed a reusable parameter, request body, response, header, link, path item or media type definition
- Added error response codes
- Changed an OAS 2.0 parameter from `integer` to `number`
- Relaxed or removed constraints or added `nullable` in a request (a maximum raised, a minimum lowered, a `maxLength` removed)
- Tightened or added constraints or removed `nullable` in a response
- Removed an optional property from a schema that writes no `additionalProperties` and says nothing else of the property, or from a request whose schema still accepts it
- Added a `format` in a response, or removed one in a request
- Removed a `$defs` entry
- Added or removed `readOnly` in a response or `writeOnly` in a request, or removed `readOnly` in a request from an OAS 3.1 or later document
- Changed an `operationId`
- Added security schemes
- Removed servers

**Impact:** Consumers may notice a difference in behavior or receive deprecation warnings.

**Action Required:** Check whether consumers rely on each change (a removed error response code can still break one), document in release notes

---

### Info (Non-breaking changes)

Changes classified as **Info** are backward compatible and generally improve the API without affecting existing consumers that rely on what the document states. A property added where the schema said nothing of its name is Info, and can still refuse a request that already sent that name with another kind of value.

**Examples:**

- Added new optional parameters or request bodies
- Added a property to a schema that writes no `additionalProperties` and says nothing else of the property, in a request or a response
- Added a property to a response whose schema says `additionalProperties: true`, or to a request whose schema refused it before
- Made a required parameter or request body optional
- Removed a field from a schema's `required` list in a request, or added one in a response
- Added new endpoints
- Added new operations to existing paths
- Added new success response codes that no `default` or range covered (e.g., adding `201` when `200` already exists)
- Added new content types, response schemas or response headers
- Added a reusable parameter, request body, response, header, link, path item or media type definition
- Added enum values or removed `const` in a request, or the reverse in a response
- Made a response header required
- Added a `$defs` entry
- Changed info, schema, response or response header descriptions, titles or the API version

**Impact:** No negative impact on consumers; may enable new use cases.

**Action Required:** Minor version bump for new functionality, patch for documentation-only changes

---

### Requests and Responses

Whether a schema change breaks a client depends on which way the values travel. A client that **sends** a value breaks when the schema accepts less than before. A client that **receives** it breaks when the schema accepts more, since it can get a value it was never told about.

| Change | In a request | In a response |
|---|---|---|
| Enum value added | Info | Error |
| Enum value removed | Error | Info |
| Optional property added, no `additionalProperties` written | Info | Info |
| Optional property removed, no `additionalProperties` written | Warning | Warning |
| Optional property added beside `additionalProperties: true` | Error | Info |
| Optional property removed beside `additionalProperties: true` | Warning | Error |
| Field added to `required` | Error | Info |
| Field removed from `required` | Info | Error |
| Maximum raised, minimum lowered, bound or `multipleOf` removed | Warning | Error |
| Maximum lowered, minimum raised, bound or `multipleOf` added | Error | Warning |
| `nullable` added, `integer` → `number` | Warning | Error |
| `nullable` removed, `number` → `integer` | Error | Warning |
| `oneOf` alternative added that no value of another matches | Warning | Error |
| `oneOf` alternative removed that no value of another matches | Error | Warning |
| `pattern` changed, or another change that is not worked out | Error | Error |

The rows for a schema with no `additionalProperties` written hold where no other keyword says anything of the property either. An `unevaluatedProperties` around the schema, a `patternProperties` entry that matches the name or a `required` entry for it can each make the same edit an Error. The differ's deep dive has [the rule for each](packages/differ.md#properties-and-elements-defined-on-one-side-only).

Parameters and request bodies are requests, and response bodies and headers are responses. In a webhook or a callback the API makes the request, so there the two are swapped, for required parameters and bodies as well. For a callback this shows only in a shared schema it uses, since an operation's `callbacks` are [not compared yet](#not-reported).

An object that writes no `additionalProperties` accepts any other property in JSON Schema, but its author has not said that such properties are part of the API. So adding `note` here is Info, though a client that already sent `note: 5` is refused now. With `additionalProperties: true` written beside it, the same edit is an Error in a request:

```yaml
type: object
properties:
  size: {type: string}
  note: {type: string}   # added
```

A shared component is graded by every place that uses it, through any number of `$ref`s. One used both ways, or by no operation, gets the stricter grade. A `writeOnly` property counts as part of requests only. In OAS 2.0 and 3.0 a `readOnly` one counts as part of responses only. From OAS 3.1 `readOnly` is an annotation, so a `required` entry added for such a property is breaking in a request.

Adding `readOnly` to a property of a request is an Error at every version, since a server may refuse the property from then on. Removing it is one in 2.0 and 3.0, where the `required` entry then holds for a request, and a Warning from 3.1, where the server accepts no less than before.

Changing the version alone can also break a client. From 3.1 a request may hold `id` here, and in 3.0 it should not, so lowering the version is an Error for every `readOnly` property in a request. Raising it is one for a `readOnly` property that is `required`, which a request could leave out before:

```yaml
openapi: 3.0.3   # was 3.1.0
components:
  schemas:
    Order:
      type: object
      properties:
        id: {type: string, readOnly: true}
```

Raising the version is an Error in a request for a `readOnly` in `items`, `additionalItems` or `additionalProperties` too, and for one on the schema of a whole body, parameter or header. 2.0 and 3.0 give the keyword a meaning in `properties` alone, and from 3.1 a server may refuse the value:

```yaml
openapi: 3.1.0   # was 3.0.3
components:
  schemas:
    Tags:
      type: array
      items: {type: string, readOnly: true}
```

A keyword beside a `$ref` is ignored before 3.1 and applies from there. So raising the version is graded as adding it, here an Error in a request, and lowering the version as removing it, an Error in a response:

```yaml
openapi: 3.1.0   # was 3.0.3
components:
  schemas:
    Order:
      type: object
      properties:
        note: {$ref: "#/components/schemas/Text", maxLength: 3}
```

Where `Text` says `maxLength: 3` itself, nothing changes and nothing is reported.

A schema that moves to another keyword while the version changes is compared by what it asks in each version, even where it is written the same.

The differ's deep dive lists [every rule](packages/differ.md#how-a-schema-change-is-graded).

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
- OAS 2.0 parameter constraints, and `style` or `explode` ([#582](https://github.com/erraggy/oastools/issues/582))
- Deprecating a response header, and OAS 3.x response examples
- Any change to `exclusiveMaximum` or `exclusiveMinimum`
- A `required` entry that stops holding because a `patternProperties` entry of another schema applied to the same object makes its property `readOnly` or `writeOnly`, or because a schema says so for every value where an `anyOf` entry that requires the property said so before

A reusable definition is compared where it is declared, whether or not an operation uses it.

---

## Version Compatibility

### Semantic Versioning Guidance

Based on the severity of changes detected by the differ:

| Severity Level | Version Change | Example | Reason |
|---------------|----------------|---------|--------|
| **Critical** or **Error** | MAJOR | `1.0.0 → 2.0.0` | Breaking change |
| **Warning** | MAJOR if it breaks the public API, otherwise MINOR | `1.0.0 → 2.0.0` or `1.1.0` | Deprecations, removed error response codes, relaxed constraints |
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

### Adding an Enum Value

```yaml
# v1.yaml
status:
  type: string
  enum: [open, closed]

# v2.yaml
status:
  type: string
  enum: [open, closed, archived]
```

**Severity:** Error in a response, Info in a request
**Configured by:** the `Schema` rules (`Schema.Added`, `Schema.Removed`), for the enum of a parameter as well
**Version Change:** Major (`1.0.0 → 2.0.0`) if clients receive `status`, otherwise minor
**Impact:** A client that handles `open` and `closed` can receive a value it does not know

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
