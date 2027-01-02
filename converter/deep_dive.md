<a id="top"></a>

# Converter Package Deep Dive

!!! tip "Try it Online"
    No installation required! [Try the converter in your browser →](https://oastools.robnrob.com/convert)

The [`converter`](https://pkg.go.dev/github.com/erraggy/oastools/converter) package provides version conversion for OpenAPI Specification documents, supporting bidirectional conversion between OAS 2.0 and OAS 3.x.

## Table of Contents

- [Overview](#overview)
- [Key Concepts](#key-concepts)
- [API Styles](#api-styles)
- [Practical Examples](#practical-examples)
- [Conversion Details](#conversion-details)
- [Version-Specific Considerations](#version-specific-considerations)
- [Common Pitfalls and Solutions](#common-pitfalls-and-solutions)
- [Loss of Fidelity](#loss-of-fidelity)
- [Overlay Integration](#overlay-integration)
- [Configuration Reference](#configuration-reference)
- [Package Chaining](#package-chaining)
- [Best Practices](#best-practices)

---

## Overview

The converter performs best-effort conversion with detailed issue tracking. Features converted include servers, schemas, parameters, security schemes, and request/response bodies. It preserves the input file format (JSON or YAML) for output consistency.

**Supported conversions:**

- OAS 2.0 (Swagger) -> OAS 3.0.x / 3.1.x / 3.2.x
- OAS 3.0.x / 3.1.x / 3.2.x -> OAS 2.0 (Swagger)
- OAS 3.0.x <-> OAS 3.1.x <-> OAS 3.2.x

A conversion within OAS 3.x can lose information, which is easy to overlook
because both ends are "OAS 3". See the "OAS 3.2 -> OAS 3.0 / 3.1" section under
Conversion Details.

[Back to top](#top)

---

## Key Concepts

### Issue Severity Levels

| Severity | Description |
|----------|-------------|
| Info | Conversion choices and decisions made |
| Warning | Lossy conversions where data may be simplified |
| Critical | Features that cannot be converted |

### Conversion Philosophy

The converter follows these principles:

1. **Best-effort conversion**: Convert as much as possible, track what cannot be converted
2. **Transparency**: Every conversion decision is recorded as an issue
3. **Reversibility awareness**: Some conversions are lossy and cannot be reversed
4. **Version detection**: Automatically detect source version and validate target version

### What Cannot Convert

**OAS 3.x -> OAS 2.0:**

- Webhooks (3.1+ only)
- Callbacks
- Links
- TRACE HTTP method
- Cookie parameters
- Security schemes OAS 2.0 cannot define (`http` other than `basic`, `openIdConnect`, `mutualTLS`, an `apiKey` in a cookie): the scheme is dropped, and each requirement naming it is kept and reported as critical
- Servers at more than one host or basePath, and server variables (written at their defaults; the list is kept under `x-servers`)
- Content negotiation complexity
- An operation with no `responses` (legal from 3.1): a `default` response is added, with a warning
- Schema keywords: `if`/`then`/`else`, `prefixItems`, `contains`, `propertyNames` (warnings emitted). `nullable`, `writeOnly` and `deprecated` are written as extensions; see [Keywords OAS 2.0 Lacks](#keywords-oas-20-lacks)

**OAS 2.0 -> OAS 3.x:**

- `collectionFormat` values with no `style` equivalent (see [Array serialization](#array-serialization))
- File upload patterns differ significantly

[Back to top](#top)

---

## API Styles

See also: [Basic example](https://pkg.go.dev/github.com/erraggy/oastools/converter#example-package), [Handling issues example](https://pkg.go.dev/github.com/erraggy/oastools/converter#example-package-HandleConversionIssues), [Complex conversion example](https://pkg.go.dev/github.com/erraggy/oastools/converter#example-package-ComplexConversion) on pkg.go.dev

### Functional Options (Recommended)

```go
result, err := converter.ConvertWithOptions(
    converter.WithFilePath("swagger.yaml"),
    converter.WithTargetVersion("3.0.3"),
)
if err != nil {
    log.Fatal(err)
}
```

### Struct-Based (Reusable)

```go
c := converter.New()
c.StrictMode = false

result1, _ := c.Convert("api1.yaml", "3.0.3")
result2, _ := c.Convert("api2.yaml", "3.0.3")
```

### Pre-Parsed Documents

```go
parseResult, _ := parser.ParseWithOptions(parser.WithFilePath("swagger.yaml"))

result, _ := converter.ConvertWithOptions(
    converter.WithParsed(*parseResult),
    converter.WithTargetVersion("3.0.3"),
)
```

[Back to top](#top)

---

## Practical Examples

### OAS 2.0 to OAS 3.0 Conversion

This is the most common conversion scenario - upgrading legacy Swagger specs:

```go
package main

import (
    "encoding/json"
    "fmt"
    "log"
    "os"

    "github.com/erraggy/oastools/converter"
)

func main() {
    // Convert Swagger 2.0 to OpenAPI 3.0.3
    result, err := converter.ConvertWithOptions(
        converter.WithFilePath("swagger.yaml"),
        converter.WithTargetVersion("3.0.3"),
    )
    if err != nil {
        log.Fatal(err)
    }

    // Check for issues
    fmt.Printf("Conversion complete: %d info, %d warnings, %d critical\n",
        result.InfoCount, result.WarningCount, result.CriticalCount)

    // Review any warnings or critical issues
    for _, issue := range result.Issues {
        if issue.Severity != converter.SeverityInfo {
            fmt.Printf("[%s] %s: %s\n", issue.Severity, issue.Path, issue.Message)
        }
    }

    // Write the result using the converted document
    data, _ := json.MarshalIndent(result.Document, "", "  ")
    os.WriteFile("openapi.yaml", data, 0644)
}
```

**Example Input (swagger.yaml):**

```yaml
swagger: "2.0"
info:
  title: Pet Store API
  version: "1.0.0"
host: api.petstore.io
basePath: /v1
schemes:
  - https
consumes:
  - application/json
produces:
  - application/json
paths:
  /pets:
    get:
      operationId: listPets
      parameters:
        - name: limit
          in: query
          type: integer
          format: int32
      responses:
        200:
          description: A list of pets
          schema:
            type: array
            items:
              $ref: '#/definitions/Pet'
    post:
      operationId: createPet
      parameters:
        - name: body
          in: body
          required: true
          schema:
            $ref: '#/definitions/NewPet'
      responses:
        201:
          description: Pet created
          schema:
            $ref: '#/definitions/Pet'
definitions:
  Pet:
    type: object
    required:
      - id
      - name
    properties:
      id:
        type: integer
        format: int64
      name:
        type: string
      tag:
        type: string
  NewPet:
    type: object
    required:
      - name
    properties:
      name:
        type: string
      tag:
        type: string
```

**Generated Output (openapi.yaml):**

```yaml
openapi: 3.0.3
info:
  title: Pet Store API
  version: "1.0.0"
servers:
  - url: https://api.petstore.io/v1
paths:
  /pets:
    get:
      operationId: listPets
      parameters:
        - name: limit
          in: query
          schema:
            type: integer
            format: int32
      responses:
        '200':
          description: A list of pets
          content:
            application/json:
              schema:
                type: array
                items:
                  $ref: '#/components/schemas/Pet'
    post:
      operationId: createPet
      requestBody:
        required: true
        content:
          application/json:
            schema:
              $ref: '#/components/schemas/NewPet'
      responses:
        '201':
          description: Pet created
          content:
            application/json:
              schema:
                $ref: '#/components/schemas/Pet'
components:
  schemas:
    Pet:
      type: object
      required:
        - id
        - name
      properties:
        id:
          type: integer
          format: int64
        name:
          type: string
        tag:
          type: string
    NewPet:
      type: object
      required:
        - name
      properties:
        name:
          type: string
        tag:
          type: string
```

### OAS 3.0 to OAS 3.1 Conversion

Upgrading to take advantage of JSON Schema alignment:

```go
result, err := converter.ConvertWithOptions(
    converter.WithFilePath("openapi-3.0.yaml"),
    converter.WithTargetVersion("3.1.0"),
)
if err != nil {
    log.Fatal(err)
}

// type: string with nullable: true becomes type: ["string", "null"]
fmt.Printf("Converted to %s\n", result.TargetVersion)
```

**Key Changes in 3.0 -> 3.1:**

- `nullable: true` beside a `type` adds `"null"` to that type: `type: ["string", "null"]`.
- JSON Schema keywords like `unevaluatedProperties` become available
- Webhooks support is added

### OAS 3.1 or 3.2 to OAS 3.0 Conversion

OAS 3.0 takes the name of one type in `type`, and has no `"null"` type. The conversion writes each spelling it lacks as one it has, with an Info issue at the schema, so that the schema accepts the same values, but for arrays an `unevaluatedItems` refused, below:

```yaml
# OAS 3.1
a: {type: [string, "null"]}
b: {anyOf: [{type: string}, {type: "null"}]}                             # oneOf too
c: {anyOf: [{type: string}, {type: integer}, {type: "null"}]}            # oneOf too
d: {anyOf: [{$ref: '#/components/schemas/Owner'}, {type: "null"}]}       # oneOf too
e: {type: [string, array, "null"], items: {type: string}, minLength: 2}
f: {type: "null"}
g: {type: string, nullable: true}

# OAS 3.0
a: {type: string, nullable: true}
b: {type: string, nullable: true}
c: {anyOf: [{type: string, nullable: true}, {type: integer}]}
d: {anyOf: [{$ref: '#/components/schemas/Owner'}, {enum: [null]}]}
e: {anyOf: [{type: string, nullable: true}, {type: array, items: {type: string}}], minLength: 2}
f: {enum: [null]}
g: {type: string}                                                        # warning
```

- **Where `nullable` goes.** In the words of OAS 3.0.4, `nullable` "only takes effect if `type` is explicitly defined within the same Schema Object", so beside an `anyOf` it would say nothing, and null would be refused unless a member admits it. It goes on the first member with a `type` and nothing else that can refuse null, whose `enum`, if it has one, gains null.
- **One member left.** The schema becomes that member, as in `b`, unless both write one keyword, the schema has another keyword that constrains a value, one of the two is `readOnly` and the other `writeOnly` (OAS 3.0 forbids both on one schema), or the member has an `xml`, a `discriminator` or an identifier such as `$id`, which are read by where they stand; then the `anyOf` or `oneOf` stays with its one member.
- **No member that can take it.** A `$ref`, or a member with a composition or a `const`, cannot be given `nullable`, so the null member stays as `enum: [null]`, as the builder writes it. So does one a `$ref` points to or that has a keyword of its own (a `description`). A `oneOf` refuses null where two members admit it, so its null member is replaced only by a member that refuses null, and stays where each member with a `type` admits null already, or where two members are null alone:

  ```yaml
  {oneOf: [{type: string}, {type: [integer, "null"]}, {type: "null"}]}                   # refuses null
  {oneOf: [{type: string, nullable: true}, {type: integer, nullable: true}]}             # and still does
  {oneOf: [{type: [string, "null"]}, {type: "null"}]}                                     # refuses null
  {oneOf: [{type: string, nullable: true}, {enum: [null]}]}                              # and still does
  ```

- **Several types.** Every other keyword stays on the schema, where it constrains the values it is defined for and no others. `items`, `prefixItems`, `additionalItems`, `minItems`, `maxItems` and `uniqueItems` go with `type: array`, since OAS 3.0 requires `items` beside it. Where the schema has an `anyOf` already, the types go into an `allOf` beside it.
- **An array with no `items`.** OAS 3.0.4 says "`items` MUST be present if `type` is `"array"`", so each array whose `type` is written out of a list, or that takes `nullable` from a null member, gets `items: {}`, which accepts everything. An array the source wrote as one name, and that the conversion does not change, stays as written:

  ```yaml
  # OAS 3.1
  a: {type: [array, "null"]}
  b: {anyOf: [{type: array}, {type: "null"}]}
  c: {type: array}
  # OAS 3.0
  a: {type: array, items: {}, nullable: true}
  b: {type: array, items: {}, nullable: true}
  c: {type: array}
  ```

- **`const`.** OAS 3.0 has no `const`, so it is written as an `enum` of that one value, with no report, in place of an `enum` that allows the value. Beside an `enum` that does not, the schema accepts nothing and goes on doing so: the `enum` stays and the value goes in an `allOf`, with Info. Beside a `$schema` whose dialect has no `const` (draft-04), it had no effect and is dropped, with Info. A `const` in an OAS 3.0 source says nothing and is left as written:

  ```yaml
  # OAS 3.1
  a: {type: string, const: x}
  b: {const: x, enum: [x, y]}
  c: {const: z, enum: [x, y]}
  # OAS 3.0
  a: {type: string, enum: [x]}
  b: {enum: [x]}
  c: {enum: [x, y], allOf: [{enum: [z]}]}
  ```

- **A `const` that refuses null.** A null that a `const` refuses in the source is removed from beside other types or members, with Info, and no `nullable` is written. A null that stands alone becomes `enum: [null]` as it does without a `const`, since a schema without it accepts more. Beside a `$schema` whose dialect has no `const`, or that the converter does not know, the null is written as above:

  ```yaml
  # OAS 3.1
  a: {type: [string, "null"], const: x}
  b: {const: x, anyOf: [{type: string}, {type: "null"}]}
  c: {type: "null", const: x}
  # OAS 3.0
  a: {type: string, enum: [x]}
  b: {enum: [x], anyOf: [{type: string}]}
  c: {enum: [null], allOf: [{enum: [x]}]}
  ```

  A `oneOf` refuses null where two members admit it, so its null member is removed only where every other member is known to refuse null, by its `type` or `enum`, by those of each member of its `anyOf`, or by those of the component its `$ref` leads to. Elsewhere it is written as it is without a `const`:

  ```yaml
  # OAS 3.1
  d: {const: x, oneOf: [{type: [string, "null"]}, {type: "null"}]}
  # OAS 3.0
  d: {enum: [x], oneOf: [{type: string, nullable: true}, {enum: [null]}]}
  ```

- **`unevaluatedItems`.** It constrains only the elements no `items` describes, so beside a written `items: {}`, including the one that replaces the positions of a `prefixItems`, it refuses nothing, in the output or converted back to 3.1. That is a Warning at the schema holding it, which may have the array in its `allOf`, `anyOf` or another keyword applying to the same value. An `unevaluatedItems` of `true`, or of a schema holding only keywords that describe (`description`, `title`, an `x-` extension), refused nothing in the source and gets none. Behind a `$ref` it is not reported:

  ```yaml
  # OAS 3.1
  a: {type: [string, array], unevaluatedItems: false}                      # refuses [1]
  T: {type: [string, array]}
  b: {$ref: '#/components/schemas/T', unevaluatedItems: false}             # refuses [1]
  # OAS 3.0
  a: {unevaluatedItems: false, anyOf: [{type: string}, {type: array, items: {}}]}   # accepts [1]: warning
  T: {anyOf: [{type: string}, {type: array, items: {}}]}
  b: {unevaluatedItems: false, allOf: [{$ref: '#/components/schemas/T'}]}           # accepts [1]: no warning
  ```

- **`nullable` in the source.** OAS 3.1 and later have no such keyword, so it is dropped before anything else: OAS 3.0 would read it as admitting null. Going to 3.0 that is a Warning, since OAS 3.0 has the keyword and whoever wrote it may expect null to be accepted, but Info where the schema admits null without it; going to 2.0 it is Info, since the output has no such keyword to expect anything of. Only the schema's own `type`, `enum`, `const` and an `anyOf` with a member of null alone are read for that. Beside a `$ref`, `allOf`, `oneOf`, `not`, `if`, `$dynamicRef` or other `anyOf`, which may refuse null, it is a Warning even where null is admitted:

  ```yaml
  a: {type: [string, "null"], nullable: true}                      # info
  b: {anyOf: [{type: string}, {type: "null"}], nullable: true}     # info
  c: {oneOf: [{type: string}, {type: "null"}], nullable: true}     # warning
  ```

- **A list that names no type.** `type: []` and a list holding anything but strings, such as `[string, null]` with the null unquoted, is left as written, with a warning.

An OAS 2.0 source takes `type` from JSON Schema draft 4, which has lists and `"null"`, and going to 3.0 its types are written the same way. A `nullable`, which says nothing in 2.0, is dropped in the same way, whether beside one name, a list or no type. One beside an `x-nullable` that is true or false is read with it, unless the `type` is null alone, which becomes `enum: [null]` with neither beside it: see [Keywords OAS 2.0 Lacks](#keywords-oas-20-lacks).

### OAS 3.x to OAS 2.0 Downgrade

When you need to support older tooling:

```go
result, err := converter.ConvertWithOptions(
    converter.WithFilePath("openapi.yaml"),
    converter.WithTargetVersion("2.0"),
    converter.WithStrictMode(false), // Allow conversion despite critical issues
)
if err != nil {
    log.Fatal(err)
}

// IMPORTANT: Check for critical issues - features that couldn't convert
if result.HasCriticalIssues() {
    fmt.Println("WARNING: Some features could not be converted:")
    for _, issue := range result.Issues {
        if issue.Severity == converter.SeverityCritical {
            fmt.Printf("  - %s: %s\n", issue.Path, issue.Message)
        }
    }
}

data, _ := result.ToParseResult().MarshalOrderedYAML()
os.WriteFile("swagger.yaml", data, 0644)
```

### Handling Conversion Issues

```go
result, _ := converter.ConvertWithOptions(
    converter.WithFilePath("api.yaml"),
    converter.WithTargetVersion("3.0.3"),
    converter.WithIncludeInfo(true), // Include info-level issues for full visibility
)

// Categorize issues by type
var schemaIssues, pathIssues, securityIssues []converter.ConversionIssue

for _, issue := range result.Issues {
    switch {
    case strings.Contains(issue.Path, "schemas"):
        schemaIssues = append(schemaIssues, issue)
    case strings.Contains(issue.Path, "paths"):
        pathIssues = append(pathIssues, issue)
    case strings.Contains(issue.Path, "security"):
        securityIssues = append(securityIssues, issue)
    }
}

fmt.Printf("Schema issues: %d\n", len(schemaIssues))
fmt.Printf("Path issues: %d\n", len(pathIssues))
fmt.Printf("Security issues: %d\n", len(securityIssues))
```

### Batch Conversion

Converting multiple files with consistent settings:

```go
c := converter.New()
c.StrictMode = false
c.IncludeInfo = false // Only warnings and critical

files := []string{"api1.yaml", "api2.yaml", "api3.yaml"}
var totalCritical int

for _, file := range files {
    result, err := c.Convert(file, "3.0.3")
    if err != nil {
        log.Printf("Failed to convert %s: %v", file, err)
        continue
    }

    totalCritical += result.CriticalCount

    // Write output with matching extension
    outFile := strings.TrimSuffix(file, ".yaml") + "-v3.yaml"
    data, _ := result.ToParseResult().MarshalOrderedYAML()
    os.WriteFile(outFile, data, 0644)

    fmt.Printf("Converted %s: %d warnings, %d critical\n",
        file, result.WarningCount, result.CriticalCount)
}

fmt.Printf("\nTotal critical issues across all files: %d\n", totalCritical)
```

[Back to top](#top)

---

## Conversion Details

### OAS 2.0 -> OAS 3.0

| OAS 2.0 | OAS 3.0 | Notes |
|---------|---------|-------|
| `host`, `basePath`, `schemes` | `servers` array | Combined into URL template |
| `definitions` | `components.schemas` | Reference paths updated |
| `parameters` | `components.parameters` | Reference paths updated |
| `responses` | `components.responses` | Reference paths updated |
| `securityDefinitions` | `components.securitySchemes` | OAuth flows restructured |
| A name outside `^[a-zA-Z0-9._-]+$` in any of those four maps | Renamed | One warning per rename; every `$ref`, security requirement and discriminator value follows |
| `consumes` + body param | `requestBody.content` | Media types explicit |
| `produces` + schema | `response.content` | Media types explicit |
| `consumes: []` or `produces: []` on an operation | The default media type | The empty list clears the document's: `application/json`, or `application/x-www-form-urlencoded` for form fields. With `produces: []`, a response with neither a schema nor `examples` gets no `content`. A response reached by `$ref` keeps the document's `produces`, whatever the operation lists |
| response `examples` | `response.content.<media type>.example` | Info issued for one that is null or whose media type the operation does not produce; it is dropped |
| `type: file` (a `formData` parameter or a response schema) | Binary string + format | `type: string, format: binary`; another `format` written beside it is replaced, with an Info |
| `discriminator: petType` | `discriminator.propertyName` | Bare string promoted to the object form |
| `collectionFormat` | `style` + `explode` | See [Array serialization](#array-serialization) |
| `info.termsOfService` (free text) | Dropped unless it is a URL | Warning issued; OAS 3.x requires a URL |
| `x-nullable`, `x-write-only`, `x-deprecated`, `x-example` | `nullable` (3.0) or `"null"` in `type` (3.1+), `writeOnly`, `deprecated`, `example` | See [Keywords OAS 2.0 Lacks](#keywords-oas-20-lacks) |

**Server URL Construction:**

The converter combines OAS 2.0's separate fields into OAS 3.0's servers array:

```yaml
# OAS 2.0
host: api.example.com
basePath: /v1
schemes:
  - https
  - http

# Converts to OAS 3.0
servers:
  - url: https://api.example.com/v1
  - url: http://api.example.com/v1
```

A document with no `host` is served where it is found. With no `basePath` either, it gets no `servers`, which means the same in OAS 3.x; otherwise it gets one server whose URL is its `basePath` (written after `/.` when it begins with two slashes, which would otherwise read as a host; the other direction leaves that `/.` out of `basePath`). An operation's own `schemes` become that operation's servers at the document's `host`, and are reported and dropped when the document names none. A `host` with no `schemes` is given `https`, with an info message. An `x-servers` extension holding a list of Server Objects, on the document, a path item or an operation, is read as the servers there in place of all of this, and a `host`, `basePath` or `schemes` beside it that says something else is reported, as are an operation's `schemes` beside its own list.

**Request Body Extraction:**

Body parameters are extracted and converted to requestBody. A body or `formData` parameter declared on a path item belongs to every operation under it, so each operation takes it into its own request body, and the operation's own parameter of the same name overrides it (an operation's body parameter overrides the path item's whatever its name):

```yaml
# OAS 2.0
parameters:
  - name: body
    in: body
    required: true
    schema:
      $ref: '#/definitions/Pet'

# Converts to OAS 3.0
requestBody:
  required: true
  content:
    application/json:  # From consumes
      schema:
        $ref: '#/components/schemas/Pet'
```

A parameter reached by `$ref` is followed first, so it is converted as what it names:

| OAS 2.0 definition | OAS 3.x result |
|--------------------|----------------|
| body parameter under `parameters` | `components.requestBodies` entry, written with the document's `consumes`. An operation consuming the same media types references it; one consuming others gets its own copy (Info) |
| `formData` parameter under `parameters` | No component. Its fields go into the request body of each operation that uses it; one nothing uses is dropped with a warning |

In the other direction, each `components.requestBodies` entry becomes a body parameter under the root `parameters` (suffixed `_body` when a parameter already has the name), and an operation referencing it references that parameter and lists its media types in `consumes`. A `components.parameters` entry that is itself a reference is written out in full, and a reference to a cookie parameter is dropped with it. A request body `$ref` that names nothing in the document is reported as a critical issue. The media types of a request body no operation uses are not kept, and are reported where they differ from the root `consumes` its definition would be read with. A request body's `encoding`, `itemSchema`, `itemEncoding` and `prefixEncoding` have no OAS 2.0 form and are reported; its media `example` and `examples` are dropped with an Info. A schema `$ref` into a request body (`#/components/requestBodies/{name}/content/{type}/schema`) follows it to the body parameter. A `components.parameters` alias that does not lead through other definitions to a parameter is not written, and an operation referencing it refers to the alias's target instead. A `$ref` to another operation's request body, or to another operation's `body` or `formData` parameter, is converted as what it names, however many references lead there. A chain ending at a component refers to the converted parameter definition; one ending at an inline body or parameter gets a copy of its own. Extensions written beside the reference being replaced, and on the alias being written out, are kept; those on references further along a chain are not. So is a parameter or request body written only where OAS 2.0 keeps nothing, such as a webhook or a callback. An OAS 2.0 form operation takes every form encoding it consumes; one with a file takes only `multipart/form-data`. Where OAS 3.1 lets an alias override a description, the override is written into the definition.

### Array serialization

OAS 2.0 joins an array by `collectionFormat`, which defaults to `csv`. OAS 3.x uses `style` and `explode`, and a query parameter or form field there defaults to one value per element. The converter writes whichever fields keep the joining the source has.

Query parameters and form fields:

| OAS 2.0 `collectionFormat` | OAS 3.x |
|----------------------------|---------|
| `csv` (the default) | `style: form`, `explode: false` |
| `multi` | the default (`form`, `explode: true`) |
| `ssv` | `style: spaceDelimited`, `explode: false` |
| `pipes` | `style: pipeDelimited`, `explode: false` |
| `tsv` | no equivalent: written as `csv`, with a warning |

A path parameter or header joins with commas in both versions (`style: simple`), so only `csv` carries across and anything else is reported.

Whether a form field can be joined depends on the target version:

| Target | `application/x-www-form-urlencoded` | `multipart/form-data` |
|--------|-------------------------------------|------------------------|
| 3.0 | Encoding Object | not possible: `style` and `explode` are ignored there |
| 3.1 | Encoding Object | Encoding Object |
| 3.2 and later | not possible | not possible |

OAS 3.2 applies a property's Encoding Object to each item of an array, so nothing joins them. Where joining is not possible, no `style` is written, each element is sent separately, and a warning names the media type.

Converting down, `spaceDelimited` and `pipeDelimited` are expressible on a query parameter only. `label`, `matrix`, `deepObject` and the 3.2 `cookie` style have no OAS 2.0 equivalent and are reported.

### Inline declarations

OAS 2.0 declares a parameter outside the body, and a response header, with `type`, `items` and the constraints beside them, with no `$ref` or composition. Converting down, the converter reads the schema into that form:

| OAS 3.x schema | OAS 2.0 declaration |
|----------------|---------------------|
| `$ref` to a component schema, through any chain | The target's keywords |
| Keywords beside a `$ref` | Applied from OAS 3.1, unless the schema's [dialect](#keywords-oas-20-lacks) ignores them or is not known; ignored in 3.0, as 3.0 requires |
| `allOf` | The members merged; a keyword set twice differently keeps the first and is reported |
| `anyOf` or `oneOf` with one alternative beside `null` | That alternative, with a warning |
| `anyOf` or `oneOf` with several alternatives | One type (and its element types), with a warning; no alternative's constraints. A `false` alternative is not counted |
| `const` (OAS 3.1+) | `enum` with that one value; a warning if the schema's `enum` does not allow it |
| `enum` or `const` with no `type` | The type its values share |
| An inclusive and an exclusive bound together (OAS 3.1+) | The one that admits less |
| `false`, `not`, several types, closed tuple tails, `$dynamicRef` | Reported: a declaration cannot say them |
| `nullable`, `writeOnly`, `deprecated`, on the schema or on a component a `$ref` leads to | Dropped, with a warning at the place in the declaration that lost it; a `nullable` that had no effect, or whose `enum` has no null member, with Info |
| Any other `$ref`, or a schema that refers to itself | Reported; the declaration falls back to `string` |

### Keywords OAS 2.0 Lacks

OAS 2.0 has no `nullable`, `writeOnly`, `deprecated` on a schema or a parameter, or `example` on a parameter, so 2.0 documents say them with extensions. The converter turns each into the target's keyword and back, under the names the builder writes at OAS 2.0, so a document survives a conversion to OAS 3.x and back (#806):

| OAS 2.0 | OAS 3.0 | OAS 3.1 and 3.2 | Where |
|---------|---------|-----------------|-------|
| `x-nullable: true` | `nullable: true` | `"null"` in `type` | A Schema Object, anywhere |
| `x-write-only: true` | `writeOnly: true` | same | A Schema Object, anywhere |
| `x-deprecated: true` | `deprecated: true` | same | A Schema Object, a parameter outside the body, a header |
| `x-example` | `example` | same | A parameter outside the body, a header |

A `formData` parameter becomes a property of the request body, so its extensions become that property's keywords; those of an Items Object below it stay extensions, as under any other parameter. Each change is reported as Info.

`x-nullable: true` beside an `allOf` has no type to widen, and the reference would still refuse null, so it becomes the `anyOf` the builder writes from OAS 3.0 (one shared rule, `schemautil.AdmitNull`). An `allOf` of one schema is that schema:

```yaml
# OAS 2.0
owner:
  allOf: [{$ref: '#/definitions/Owner'}]
  description: who
  x-nullable: true

# Converts to OAS 3.0
owner:
  anyOf: [{$ref: '#/components/schemas/Owner'}, {enum: [null]}]
  description: who

# Converts to OAS 3.1
owner:
  anyOf: [{$ref: '#/components/schemas/Owner'}, {type: "null"}]
  description: who
```

Converting back writes the `allOf` form with `x-nullable: true`. A `oneOf` of a schema and null is written the same way where that schema is known to refuse null, by its `type` or `enum` or by those of the component its `$ref` leads to (OAS 2.0 reads one whose source has `x-nullable: true` as admitting null, unless its `enum` refuses it); one that admits null makes the `oneOf` refuse it, so any other is left as written, with a warning unless a `type`, `enum` or `const` beside the `oneOf` refuses null. Beside a `type` that refuses null, an `anyOf` or `oneOf` of a schema and null is left as written with no report, since its null member admits nothing. `x-nullable` is written only where null is admitted whatever the schema's other keywords say, as `x-nullable` admits it: a type that admits null, an `anyOf` of a schema and null, or a `oneOf` of null and a schema known to refuse it, with no `$ref`, `allOf`, `not`, other `oneOf` or other `anyOf` beside it (an `anyOf` with a member that is null alone admits null too), and from OAS 3.1 no `$dynamicRef` or `if`. Elsewhere `nullable` is left as written and reported as a warning, since the output keeps a keyword OAS 2.0 does not define. An `anyOf` of a schema and null left as written there is reported as a warning too, unless a `type`, `enum` or `const` beside it refuses null, since its null member then admits nothing. An `x-nullable` already there that is not `true`, as in `{x-nullable: false, oneOf: [{type: string}, {type: "null"}]}`, says otherwise than the null to be written, so that null is left as written with a warning, beside an `enum` that refuses null too. Beside a `const` that refuses null, or, for an `anyOf` or `oneOf` of a schema and null, a `type` that does, no null is to be written and there is no warning. An OAS 3.0 `nullable` with no `type` beside it, and any `nullable` in an OAS 3.1 or later source, which has no such keyword, had no effect, so it is dropped with Info, as in the 3.0 to 3.1 conversion: the two refuse null alike, and the warning is for the keyword that stays in the output (going to OAS 3.0 a 3.1 `nullable` is dropped with a warning where the schema does not admit null without it, since 3.0 has the keyword and whoever wrote it may expect null to be accepted). Beside a `const` that is not null, which refuses null in an OAS 3.1 or later source whatever else stands beside it, a null listed in `type` with other types is removed, as is that of an `anyOf` of a schema and null, or of a `oneOf` whose schema refuses null, with no other composition and no `type` that refuses null beside it, and no `x-nullable` is written, with Info, since OAS 2.0 has no `const` to refuse it with. An `anyOf` or `oneOf` whose null member a `$ref` points to is left as written, with a warning at its path unless a `type`, `enum` or `const` beside it refuses null, so the `$ref` keeps its target.

```yaml
# OAS 3.0
e: {type: object, nullable: true, allOf: [{$ref: '#/components/schemas/O'}]}  # warning: left as written
f: {nullable: true, allOf: [{$ref: '#/components/schemas/O'}]}                # Info: dropped, it had no effect
```

The other cases:

```yaml
a: {type: string, x-nullable: "yes"}                  # not a boolean: warning naming the value "yes"
b: {type: string, writeOnly: true, x-write-only: false} # they disagree: warning
c: {type: string, x-nullable: false}                  # false is what no keyword says: removed, no report (kept beside a $ref left as written)
d: {description: d, x-nullable: true}                 # no type: null is already admitted, removed with Info
g: {enum: [a, s], x-nullable: true}                   # no type, and the enum refuses null in both versions: removed with Info
h: {type: string, readOnly: true, x-write-only: true} # OAS 3.0 forbids both keywords being true: warning, left as written; writeOnly from 3.1
i: {type: string, readOnly: true, writeOnly: true}    # both kept, as OAS 3.0 forbids: warning, from any version going to 3.0
```

`x-nullable` and `x-write-only` on a parameter that stays a parameter, on a header and on an Items Object stay extensions with nothing reported, since such a value is sent as text, which has no null, and so do `x-deprecated` and `x-example` on an Items Object. Every extension of an Items Object is carried back to OAS 2.0 (below a `formData` parameter, inside the schema of the body parameter its form comes back as, where OAS 2.0 reads `x-nullable`, `x-write-only` and `x-deprecated` as keywords, so one that is `true` and says what the schema does not is reported as a warning), as are those a schema declared inline on a parameter or header writes itself (or, from OAS 3.0, the component its `$ref` names), which are added to the parameter or header (one it already holds with another value is kept, with a warning). Its `nullable`, `writeOnly` and `deprecated` are not written as extensions there, since `x-nullable` and `x-write-only` are not read there and `x-deprecated` says the parameter itself is deprecated. `x-deprecated` and `x-example` on a body parameter stay extensions too, since it becomes a request body, a Request Body Object having neither keyword. An `enum` is left as written, so one without a null member still refuses null, as it did in OAS 2.0; that is reported as Info.

Converting to OAS 2.0, a parameter's or header's `examples` map with one named example is written as `x-example`, with Info, which chooses nothing for the author and reads back as `example`. Any other map is dropped with a warning: OAS 2.0 has no field for named examples, and `x-example` holds one value, so keeping one of several would choose. So is one example given by `$ref`, or with an `externalValue` or a `serializedValue`, even beside a `dataValue`, since `x-example` has no place for the form the author gave, and any map beside an `example` or an `x-example`, which is the value kept.

```yaml
# OAS 3.x parameter
examples: {only: {value: 5}}           # Info: written as x-example: 5
examples: {a: {value: 1}, b: {value: 2}} # Warning: dropped
```

**Extensions OAS 3.x gives no meaning:** the four extensions mean nothing in an OAS 3.x document, but OAS 2.0 reads them as keywords. One a 3.x source writes where its keywords do not say the same is left as written, as this package leaves what it does not convert, and reported as a warning at its path, since the OAS 2.0 output now says it:

```yaml
# OAS 3.0
S: {type: string, x-nullable: true}  # warning: OAS 2.0 reads it as admitting null
T: {type: string, nullable: true, x-nullable: true}  # Info only: they agree
U: {description: d, x-nullable: true}  # no report: a schema with no type admits null already
W: {type: string, enum: [a], x-nullable: true}  # no report: the enum refuses null in OAS 2.0 too
V: {allOf: [{$ref: '#/components/schemas/O'}], x-nullable: true}  # warning: OAS 2.0 reads it as admitting null whatever the allOf refuses
```

**Keywords beside a `$ref`:** OAS 2.0 and 3.0 ignore every keyword beside a `$ref`, and OAS 3.1 applies them. A keyword that can refuse a value, and `readOnly`, `writeOnly` and `deprecated`, which say when a value is sent and whether to use it, is dropped, with a warning at its own path, wherever the output would apply it: at every `$ref` going from 2.0 or 3.0 to 3.1 or later, and, with `ApplyExtensionsBesideRef` on, going from 2.0 to 3.0 where `x-nullable` moves the `$ref` into an `anyOf` or `x-write-only` or `x-deprecated` moves it into an `allOf`, either of which leaves the keyword standing alone. Annotations (`description`, `title`, `example`, `default`, `discriminator`, `contentSchema` and the like) are kept, since they say the same whether or not they apply, and so are `$id`, `$anchor`, `$dynamicAnchor`, `$vocabulary` and `$defs`, which another `$ref` may name. A keyword holding what another `$ref` points into, a schema or a boolean, is kept too, with a warning that the output now applies it, since dropping it would leave that `$ref` naming nothing; `additionalItems` is kept together with the tuple beside it. A `readOnly`, `writeOnly`, `deprecated` or `uniqueItems` written `false` says nothing in either reading and is omitted from the output. An `exclusiveMinimum` or `exclusiveMaximum` written `false` is kept or dropped as any other keyword. A keyword meant to apply belongs in an `allOf` with the `$ref`, which every version reads.

```yaml
# OAS 3.0
RO: {$ref: '#/components/schemas/Str', readOnly: true}
# OAS 3.1, with a warning at RO.readOnly
RO: {$ref: '#/components/schemas/Str'}
```

Going the other way, from 3.1 or 3.2 to 3.0 or 2.0, a `$ref` with a keyword beside it that can refuse a value, or with `readOnly`, `writeOnly` or `deprecated` beside it, is moved into an `allOf`, appended after any members already there, so the keyword keeps applying; this is Info. Going to 2.0, `writeOnly` and `deprecated` then become `x-write-only` and `x-deprecated` beside the `allOf`, where OAS 2.0 reads them. A `$ref` with only other annotations beside it is left as it is.

```yaml
# OAS 3.1
D: {$ref: '#/components/schemas/Str', deprecated: true}
# OAS 2.0
D: {allOf: [{$ref: '#/definitions/Str'}], x-deprecated: true}
```

An `x-nullable`, `x-write-only` or `x-deprecated` that a 3.x source writes beside a `$ref` is left as written going to 2.0, with a warning: OAS 2.0 ignores it there, but go-swagger takes it as applying. A `nullable`, `writeOnly` or `deprecated` still beside a `$ref` going to 2.0 had no effect in the source (3.0 ignores it there, and 3.1 has no `nullable`), so it is dropped with Info rather than written as an extension go-swagger would apply.

```yaml
# OAS 3.1
code: {$ref: '#/components/schemas/Str', minLength: 3}
# Converts to OAS 3.0 (and back to 3.1 as written here)
code: {allOf: [{$ref: '#/components/schemas/Str'}], minLength: 3}
```

JSON Schema ignored a keyword beside a `$ref` until 2019-09, so in an OAS 3.1 or later document the schema's dialect says whether it applies: the nearest `$schema`, or else the document's `jsonSchemaDialect`. The dialect decides that, and whether a `const`, `if` or `$dynamicRef` can refuse null going to OAS 2.0 (`const` came with draft-06, `if` with draft-07, `$dynamicRef` with 2020-12), and nothing else. Under a dialect the converter does not know, a schema with a keyword for null (`"null"` in `type`, an `anyOf` of a schema and null, a `nullable`) keeps those keywords as written going to 2.0, with one warning, since what else stands there may or may not refuse null:

```yaml
S: {$schema: 'https://example.com/my-dialect', type: [string, "null"], const: a}  # warning: null left as written
```

| Dialect | A keyword beside a `$ref` | Going to 3.0 or 2.0 |
|---------|---------------------------|---------------------|
| None named, an OAS dialect, 2020-12, 2019-09 | Applies | The `$ref` moves into an `allOf` |
| draft-07, draft-06, draft-04 | Ignored | The keywords stay beside the `$ref`, as from a 3.0 source, with no `allOf`; going to 2.0, `writeOnly` and `deprecated` are still dropped, with Info |
| Any other | Not known | The keywords stay beside the `$ref`, with no `allOf` and one warning |

A schema inside a keyword that stays is still spelled for the target version, which changes nothing the source applied where the dialect or the version ignores the keyword:

```yaml
# OAS 3.1, draft-07
A: {$ref: '#/components/schemas/Str', properties: {p: {type: [string, "null"]}}}
# OAS 2.0, with Info at A.properties.p
A: {$ref: '#/definitions/Str', properties: {p: {type: string, x-nullable: true}}}
```

Going to 2.0, a feature OAS 2.0 lacks is reported for a schema inside an ignored keyword only where another `$ref` names that schema, or one applying it:

```yaml
# OAS 3.1, draft-07
A: {$ref: '#/components/schemas/Str', properties: {p: {type: array, contains: {type: string}}}}
B: {$ref: '#/components/schemas/A/properties/p'}  # without B, no warning for the contains
```

A schema with its own `$id`, `$anchor` or `$dynamicAnchor` counts as named. Every schema there does where the document holds a reference whose target the converter does not know: a `$dynamicRef`, a `$ref` to another file or URI, or one inside an extension or a keyword the parser does not decode, such as `definitions`.

A parameter or header that OAS 2.0 declares inline has no `$ref` to leave a keyword beside, so an ignored one is left out, and so is one whose dialect is not known, with a warning. The same reading decides what a `jsonSchemaDialect` or `$schema` carried into a 3.1 output does with a keyword the source ignored.

```yaml
# OAS 3.1
jsonSchemaDialect: http://json-schema.org/draft-07/schema#
components:
  schemas:
    code: {$ref: '#/components/schemas/Str', minLength: 3}  # no allOf in OAS 3.0 or 2.0
```

```yaml
# OAS 2.0
code: {$ref: '#/definitions/Str', minLength: 3, description: d}

# Converts to OAS 3.0, which ignores minLength there as 2.0 does
code: {$ref: '#/components/schemas/Str', minLength: 3, description: d}

# Converts to OAS 3.1; warning at code.minLength
code: {$ref: '#/components/schemas/Str', description: d}
```

**Extensions beside a bare `$ref`:** OAS 2.0 ignores every keyword beside a `$ref`, which is why the builder writes `allOf: [{$ref}]` beside these extensions. By default `x-nullable`, `x-write-only` and `x-deprecated` written beside a bare `$ref` are left as written, with a warning at that path, and nothing is wrapped, so nothing beside the `$ref` is dropped for their sake; one that is `false` says nothing either way and is not reported. go-swagger writes them beside a bare `$ref` meaning that they apply. `Converter.ApplyExtensionsBesideRef` (`WithApplyExtensionsBesideRef(true)`, CLI `--apply-extensions-beside-ref`, MCP `apply_extensions_beside_ref` or `OASTOOLS_CONVERT_APPLY_EXTENSIONS_BESIDE_REF`) reads them that way: they convert as anywhere else, with Info, and at OAS 3.0, which ignores a keyword beside a `$ref` too, the `$ref` moves into the `anyOf` or into an `allOf` so they apply.

```yaml
# OAS 2.0
owner: {$ref: '#/definitions/Owner', x-nullable: true}

# Converts to OAS 3.1 by default; warning: 'x-nullable: true' beside a $ref left as written
owner: {$ref: '#/components/schemas/Owner', x-nullable: true}

# Converts to OAS 3.1 with --apply-extensions-beside-ref; Info
owner: {anyOf: [{$ref: '#/components/schemas/Owner'}, {type: "null"}]}
```

The setting reads OAS 2.0 only; the other direction is the same either way. Converting back to OAS 2.0 writes the `anyOf` as `allOf: [{$ref}]` beside `x-nullable: true`, which OAS 2.0 reads, so a go-swagger document converted up with the setting on and back says what it said.

### Component Names OAS 3.x Forbids

OAS 2.0 sets no charset on the keys of `definitions`, `parameters`, `responses` and `securityDefinitions`, but OAS 3.x requires every Components key to match `^[a-zA-Z0-9._-]+$`. A name such as `*Pet`, `Pét` or `map[string]interface {}` is valid in the source and invalid in the result, so the converter renames it: accents are folded (`Pét` becomes `Pet`), other disallowed characters become `_`, runs of `_` collapse and the ends are trimmed (`map[string]interface {}` becomes `map_string_interface`). A name with nothing left becomes `Schema`, `Parameter`, `Response` or `SecurityScheme`, and a result that collides with an existing name or another rename gets `_2`, `_3` and so on. Names are visited in sorted order, so the output is deterministic.

Every reference follows the rename:

- A `$ref`, including one into the component (`#/definitions/*Pet/properties/id` becomes `#/components/schemas/Pet/properties/id`). `~1` and `~0` escapes are read first, then the token as written, then percent-decoded.
- Security requirement keys, global and per operation.
- Discriminator values: OAS 2.0 picks a child by its definition name, so a renamed child of a discriminated `allOf` parent gets an explicit `mapping` entry from its original name, and a renamed discriminated schema keeps its own original name as a value. A mapping the document already has for that value wins.

Each rename is a warning, for example `schema name "*Pet" is not a valid OAS 3.x component name; renamed to "Pet"` at `definitions.*Pet`, so `--strict` fails such a conversion.

### Path Item `$ref`

Every version has a `$ref` on the Path Item, so it is carried across. An external one is reported, since the document it names is not converted. Between OAS 2.0 and 3.x, a local one is judged by what it names in the output: one naming no object there is dropped and reported as critical, and one naming an object other than a path item, such as the content of an extension, is reported. A 3.x to 3.x conversion does not check it.

OAS 2.0 has no place for `components.pathItems`, `webhooks` or callbacks, so a path naming a path item in one of them is given that item's fields instead, following aliases:

- A field declared both beside the `$ref` and by its target is undefined by the specification. The one beside the `$ref` is kept, and the other reported.
- An `operationId` must be unique, so of several paths taking the same operation only the first, by path, keeps it.
- A chain of aliases that names a missing component, or only itself, is dropped and reported as critical.

The OAS 2.0 Path Item Object has no `summary`, `description` or `servers`. The first two are dropped and reported; `servers` are reported and kept under `x-servers`.

### `$ref`s That Point Past a Component

A local `$ref` may name something inside a component or a path, such as `#/definitions/Pair/items/0` or `#/paths/~1pets/get/responses/200/schema`. Conversion moves much of what such a pointer goes through, and the `$ref` is rewritten to wherever its target ends up: a tuple position under `prefixItems`, a response schema under its media type, a parameter at its new place in the list.

A target the output does not hold (a dropped tuple position, a media type that was not kept, a parameter that became a request body) is reported as a critical issue. The `$ref` is then emptied, except that a parameter is removed from its list and a response is given a placeholder description. A `$ref` that named nothing in the source is left as it was apart from its component prefix (between 2.0 and 3.x a Path Item's is dropped, as above). A document built in Go that holds a cycle, or shares path items without bound, cannot be copied, so converting it returns an error. A rewritten pointer is percent-encoded where a URI fragment requires it, so `{id}` in a path template becomes `%7Bid%7D`.

### Keys the Source Version Does Not Define

A key the parser has no field for is carried to the object it becomes, unless that object has a field of the same name (in any letter case). Then the key is left out with a warning, and the converted field is what the output holds:

```yaml
# OAS 2.0 query parameter, converted to 3.x
items:
  type: string
  description: One tag   # no field of an OAS 2.0 Items Object, but a field of the Schema it becomes
```

Rename such a key to an `x-` extension to have it carried.

The parser reads the fields of an operation and a response in every version. Between 2.0 and 3.x, one that the source version does not define is left out with a warning too:

| Source | Operation | Response |
|--------|-----------|----------|
| 2.0 | `requestBody`, `callbacks`, `servers` | `content`, `links`, `summary` |
| 3.x | `schemes`, `consumes`, `produces` | `schema`, `examples` |

### OAS 3.0 -> OAS 2.0

| OAS 3.0 | OAS 2.0 | Notes |
|---------|---------|-------|
| `servers` | `host`, `basePath`, `schemes`, `x-servers` | See Server URL Decomposition below |
| `http` security scheme other than `basic` (`bearer`, `digest`), `openIdConnect` and `mutualTLS` security schemes, an `apiKey` in a cookie | Dropped | Critical issue logged; OAS 2.0 has no definition that says what any of them is. A security requirement naming one is kept; see below |
| `components.schemas` | `definitions` | Reference paths updated |
| `requestBody` | `consumes` + body parameter | One schema kept, chosen by rank rather than by map order; every media type is listed in `consumes`, with a warning |
| `webhooks` | Dropped | Critical issue logged |
| `callbacks` | Dropped | Critical issue logged |
| Operation with no `responses` (3.1+) | A `default` response | Warning issued; see [Operations with no responses](#operations-with-no-responses) |
| `links` | Dropped | Critical issue logged |
| `cookie` parameters | Dropped | Critical issue logged |
| TRACE method | Dropped | Critical issue logged |
| `nullable`, `writeOnly`, `deprecated`, parameter and header `deprecated` and `example` | `x-nullable`, `x-write-only`, `x-deprecated`, `x-example` | Info issued; see [Keywords OAS 2.0 Lacks](#keywords-oas-20-lacks) |
| response `example` and `examples` of each media type | response `examples.<media type>` | One value is kept for each media type: `example`, or else the first named example, by name, that holds a value. Info issued for what is left out |
| parameter and header `examples` | `x-example` for one named example, else dropped | Info for one, Warning otherwise; OAS 2.0 has no field for named examples |
| `if`/`then`/`else` | Detected | Warning issued (JSON Schema 2020-12) |
| `prefixItems`, `contains`, `propertyNames` | Detected | Warning issued (JSON Schema 2020-12) |
| `discriminator` object | Bare string | `propertyName` preserved as the OAS 2.0 string form |
| `discriminator.mapping` | Dropped | Warning issued (OAS 2.0 resolves by schema name only) |
| `discriminator` extensions (`x-*`) | Dropped | Warning issued (the bare string has no object to hold them) |
| `info.summary`, `info.license.identifier` (3.1+) | Dropped | Warning issued; no OAS 2.0 equivalent, and no `license.url` is synthesized |

**Server URL Decomposition:**

OAS 2.0 names one host and one basePath for the whole document, with a list of schemes. They are read from the first server, with each variable replaced by its default, and every other server at the same host and basePath adds its scheme. A server that loses a part does not add one, and neither does a server naming no scheme beside a first server that names one, or the reverse. Host names are compared ignoring case, and a character outside ASCII is written as its percent-encoding. What that cannot say is reported, without repeating the URL or the values of a variable that could supply userinfo or a query, since either may hold a credential: a variable's other values, a server elsewhere, a URL relative to the document, a scheme other than `http`, `https`, `ws` and `wss`, a port with no host, userinfo, a query or a fragment. A document with no servers gets no `host`, `basePath` or `schemes`.

```yaml
# OAS 3.0
servers:
  - url: https://{region}.example.com/v1
    variables:
      region: {default: eu, enum: [eu, us]}
  - url: http://eu.example.com/v1
  - url: https://staging.example.com/v2  # Reported: not at the first server's host and basePath

# Converts to OAS 2.0
host: eu.example.com
basePath: /v1
schemes:
  - https
  - http
x-servers:  # the list as written
  - url: https://{region}.example.com/v1
    variables:
      region: {default: eu, enum: [eu, us]}
  - url: http://eu.example.com/v1
  - url: https://staging.example.com/v2
```

The servers of a path item or an operation are kept under `x-servers` on that object and reported, since OAS 2.0 describes every operation at the document's address. Two cases lose nothing but their variables' other values, which are reported as the document's are: servers that say what the document's say (the same host, basePath and schemes, the schemes in any order), and an operation whose servers name the document's host and basePath under schemes of their own, which are written as its `schemes`. Any other list is reported with what about it cannot be said, which includes a path item's servers under another scheme, since a path item has no `schemes`, and an operation's servers naming no scheme. A conversion back to OAS 3.x reads each `x-servers` as the servers list.

**Requirements Naming a Dropped Scheme:**

A security requirement that names a dropped scheme is kept as written, and each one is reported as critical at its own path, at the root and on each operation. The output then fails validation, since it names a definition it does not hold. The rule is read from the output, so it covers every name `securityDefinitions` does not hold, such as one the source declares no scheme for (`security: [{ghost: []}]` with no `ghost` under `securitySchemes`). A scheme written with no value (`bearer:` and nothing after it) is left out with a warning, and a requirement naming it is reported as critical, as above. Removing the requirement would change what a server enforces: an operation left with no requirement has no security at all, and a requirement naming several schemes asks for all of them together, so removing one name would loosen it.

```yaml
# OAS 3.0
security: [{bearer: []}]
paths:
  /p:
    get:
      security: [{bearer: []}, {key: []}]
components:
  securitySchemes:
    bearer: {type: http, scheme: bearer}  # Critical: OAS 2.0 cannot define it
    key: {type: apiKey, name: k, in: header}

# Converts to OAS 2.0
security: [{bearer: []}]                   # Critical at security[0].bearer
paths:
  /p:
    get:
      security: [{bearer: []}, {key: []}]  # Critical at paths./p.get.security[0].bearer
securityDefinitions:
  key: {type: apiKey, name: k, in: header}
```

**Scheme References and URIs:**

OAS 2.0 names a scheme only by its `securityDefinitions` key. A security scheme written as a `$ref` is written as a copy of the scheme it names, under its own name, with an Info issue, and is dropped like any other scheme when OAS 2.0 cannot define what it names; a `$ref` that names nothing, names something outside the document's security schemes (another file, for one) or leads into a loop of references is critical. An OAS 3.1 or later `$ref` may carry a `description` that replaces the scheme's, so the copy takes it; OAS 3.0 ignores one. An empty one (`description: ""`) is read as none, so the copy keeps the scheme's. An OAS 3.2 requirement naming by URI a scheme the output defines is written with that scheme's name, with an Info issue, and one whose URI names something else is kept as written and reported as critical. A requirement naming one scheme more than once (by URI and by name, or by two spellings of the URI) asks for the scopes of each, so they are merged under the name, and the Info issue says so: `{'#/components/securitySchemes/oa': [read], oa: [write]}` becomes `{oa: [write, read]}`.

```yaml
# OAS 3.2
security:
  - '#/components/securitySchemes/key': []     # Info: written as key
  - 'https://example.com/schemes.yaml#/k': []  # Critical: OAS 2.0 cannot refer to it
components:
  securitySchemes:
    key: {type: apiKey, name: k, in: header}
    alias: {$ref: '#/components/securitySchemes/key'}  # Info: written as a copy

# Converts to OAS 2.0
security:
  - key: []
  - 'https://example.com/schemes.yaml#/k': []
securityDefinitions:
  alias: {type: apiKey, name: k, in: header}
  key: {type: apiKey, name: k, in: header}
```

### OAS 3.0 -> OAS 3.1

| OAS 3.0 | OAS 3.1 | Notes |
|---------|---------|-------|
| `type: T` + `nullable: true` | `type: [T, "null"]` | Applies to a 3.0 source with a 3.1 or later target |
| `nullable: true` without `type` | Dropped | The keyword had no effect in 3.0 |
| `example` | `example` | Not rewritten; OAS 3.1 accepts both `example` and `examples` |
| N/A | `webhooks` | New in 3.1; not available in 3.0 |
| `exclusiveMinimum: true` + `minimum` | `exclusiveMinimum: <value>` | JSON Schema Draft 2020-12 alignment |
| `exclusiveMaximum: true` + `maximum` | `exclusiveMaximum: <value>` | JSON Schema Draft 2020-12 alignment |
| N/A | `unevaluatedProperties` | New JSON Schema keyword in 3.1 |
| N/A | `prefixItems` | Replaces `items` array tuple form in 3.1 |

Each `nullable` rewrite is reported at Info severity. `enum` and the other
constraints are left as written, so a schema whose `enum` has no `null` member
still rejects `null`, as it did in 3.0; that is noted too. A `nullable` in a 3.1
or later source is left alone between those versions, which have no such keyword,
and dropped going to 3.0, with a warning unless the schema's own keywords admit
null without it, or to 2.0, with Info: 3.0 has the
keyword, so whoever wrote it may expect null to be accepted, and 2.0 does not.

### OAS 3.2 -> OAS 3.0 / 3.1

Whenever the target is below 3.2, the OAS 3.2 fixed fields the source uses are
reported:

```text
'<field>' is OAS 3.2+ only and has no equivalent in OAS <target>
```

| Object | OAS 3.2 field |
|--------|---------------|
| Document (root) | `$self` |
| Components | `mediaTypes` |
| Path Item | `query`, `additionalOperations` |
| Parameter | `in: "querystring"` |
| Response | `summary` |
| Media Type | `itemSchema`, `itemEncoding`, `prefixEncoding` |
| Encoding | `encoding`, `itemEncoding`, `prefixEncoding` |
| Example | `dataValue`, `serializedValue` |
| Tag | `summary`, `parent`, `kind` |
| Server | `name` |
| Link | `server.name` |
| Security Scheme | `deprecated`, `oauth2MetadataUrl` |
| OAuth Flows | `deviceAuthorization`, and `deviceAuthorizationUrl` within a flow |
| XML Object (under a Schema) | `nodeType` |
| Discriminator Object (under a Schema) | `defaultMapping` |

Each is preserved in a 3.x output, so validate the output. An OAS 2.0 output keeps
the Tag fields, `in: "querystring"` and `nodeType` and leaves the rest out; the
issue's context says which happened. `converter/oas32_features.go`
is what defines this set, so check there if this table and the tool disagree.

**In a 3.x output the field is preserved rather than dropped**, so the output is not a valid
document for the version it now declares. That is deliberate: silently
discarding a field the author wrote is worse than returning something that needs
a decision, and the report names what to decide about. Validate the result
against the target version before shipping it.

Info fields are the exception: `info.summary` and `info.license.identifier` are
dropped with a warning when the target is below 3.1 (see the OAS 3.1 to OAS 3.0
table).

[Back to top](#top)

---

### OAS 2.0, 3.0 or 3.1 -> OAS 3.2

3.2 requires a `defaultMapping` in a discriminator whose property is optional, and no earlier version has that field. Converting to 3.2.0 or later warns for each schema that declares the discriminating property, leaves it out of `required` and has no `defaultMapping` (`discriminator has no 'defaultMapping', which OAS 3.2 requires because its property 'kind' is optional`). The discriminator is left as written, so the output is not valid for the target until you add a `defaultMapping` or list the property in `required`. Which schema is the default is not something the converter can know.

### OAS 3.x below 3.2.1 -> OAS 3.2.1

3.2.1 made `explode: false` invalid on a cookie parameter, because the Cookie header forbids the commas it produces. Converting a document below 3.2.1 to 3.2.1 or later warns for each such parameter (`cookie parameter has 'explode: false', which is invalid from OAS 3.2.1`). The parameter is left as written, so the output is not valid for the target until you remove `explode: false` or keep the target below 3.2.1.

### OAS 3.1 -> OAS 3.0

| OAS 3.1 | OAS 3.0 | Notes |
|---------|---------|-------|
| `type: [T, "null"]` | `type: T` + `nullable: true` | Info issued. See [OAS 3.1 or 3.2 to OAS 3.0 Conversion](#oas-31-or-32-to-oas-30-conversion) for this row and the next four |
| `anyOf` or `oneOf` with a `type: "null"` member | `nullable: true` on a member with a `type`, else a member of `enum: [null]` | Info issued |
| `type` naming several types | `anyOf` of one schema for each | Info issued. A list that is empty or holds anything but strings is left as written, with a warning |
| `type: "null"` | `enum: [null]` | Info issued |
| `nullable: true` | Dropped | Warning issued; the keyword says nothing in 3.1, and whoever wrote it may expect null to be accepted at 3.0. Info where the schema's own keywords admit null without it. Going to 2.0, which has no such keyword, it is dropped with Info |
| `webhooks` | Kept, with no issue | The output is not valid OAS 3.0; remove it ([#565](https://github.com/erraggy/oastools/issues/565)) |
| `exclusiveMinimum: <value>` | `exclusiveMinimum: true` + `minimum` | Numeric to boolean + value pair |
| `exclusiveMaximum: <value>` | `exclusiveMaximum: true` + `maximum` | Numeric to boolean + value pair |
| `$comment`, `unevaluatedProperties` | Kept, with no issue | JSON Schema keywords OAS 3.0 does not define |
| `unevaluatedItems` | Kept | Warning issued where the conversion writes `items: {}` beside it, which leaves it nothing to refuse |
| `prefixItems` | `items: {}`, or the one schema every position holds where no other element can follow | Warning issued where positions are dropped |
| A keyword beside `$ref` that can refuse a value, or `readOnly`, `writeOnly` or `deprecated` | The `$ref` moved into `allOf` | Info issued; OAS 3.0 ignores a keyword beside a `$ref`. See [Keywords OAS 2.0 Lacks](#keywords-oas-20-lacks) |
| `readOnly: true` with `writeOnly: true` | Kept | Warning issued; OAS 3.0 forbids both being true, and neither says which is meant |
| `info.summary`, `info.license.identifier` | Dropped | Warning issued; introduced in 3.1 |
| No `paths` | `paths: {}` | Info issue issued; OAS 3.0 requires the field, which 3.1 made optional. Also applies to a 3.2 source |
| Operation with no `responses` | A `default` response | Warning issued; see below. Also applies to a 3.2 source |

#### Operations with no responses

OAS 2.0 and 3.0 require `responses` on an operation, and OAS 3.1 made it optional. Going from 3.1 or 3.2 to 3.0 or 2.0, an operation without it gains one, with a warning at the operation's path:

```yaml
paths:
  /pets:
    get:
      summary: List pets
      responses:                                  # added
        default:
          description: No response is documented
```

The added response says more than the source did. `default` covers every status code, where the source documents none, so `httpvalidator` no longer reports a status code of that operation as undocumented. In OAS 2.0 a response with no `schema` also says that no content is returned.

This covers the operations the output holds: under `paths`, `webhooks` and `components.pathItems`, in callbacks at any depth, and the 3.2 `query` and `additionalOperations`. An operation under an `x-` key of a Callback Object is part of an extension, and gains no response.

A Responses Object with no response in it (`responses: {}`, or one holding only `x-` keys) is invalid in every version. Under `paths` and `webhooks` it is a parse error, which stops the conversion. Where the parser does not look for it (`components.pathItems`, callbacks, a document built in Go or parsed with structure validation off), it is given the `default` response too.

Nothing marks the response as added, so a conversion back to 3.1 does not remove it. By way of 2.0 it can also gain the media types of other operations, which the 2.0 document lists in its root `produces`:

```yaml
# OAS 3.1 source, converted to 2.0 and back
paths:
  /a:
    get:
      summary: List pets                    # no responses
  /b:
    get:
      responses:
        '200':
          description: OK
          content:
            application/json: {}

# /a get, on the way back
responses:
  default:
    description: No response is documented
    content:
      application/json: {}                  # from the root produces of the 2.0 document
```

[Back to top](#top)

---

## Version-Specific Considerations

### Converting to OAS 3.0.x

**Choose Your Patch Version:**

- `3.0.0` - Initial release, use for maximum compatibility
- `3.0.1` - Clarifications only
- `3.0.2` - More clarifications
- `3.0.3` - **Recommended** - Most stable and widely supported

**Watch For:**

- Security schemes with OAuth2 flows need careful mapping
- Form data and file uploads have different patterns than 2.0
- Global consumes/produces become per-operation content types

### Converting to OAS 3.1.x

**JSON Schema Alignment:**
OAS 3.1 fully aligns with JSON Schema Draft 2020-12. This means:

- `type` can be an array: `type: ["string", "null"]`
- There is no `nullable` keyword; `"null"` in `type` replaces it
- New keywords available: `unevaluatedProperties`, `prefixItems`, etc.

**Webhooks:**
OAS 3.1+ introduces webhooks:

```yaml
webhooks:
  newPet:
    post:
      requestBody:
        content:
          application/json:
            schema:
              $ref: '#/components/schemas/Pet'
      responses:
        '200':
          description: Webhook processed
```

**Choose Your Patch Version:**

- `3.1.0` - Initial JSON Schema alignment
- `3.1.1` - Bug fixes and clarifications

### Downgrading to OAS 2.0

**Feature Loss:**
Expect to lose these OAS 3.x features:

- Webhooks (cannot be represented)
- Callbacks (cannot be represented)
- Links (cannot be represented)
- Cookie parameters (not supported)
- Multiple content types per request/response (simplified)
- Schema keywords without OAS 2.0 equivalents: `if`/`then`/`else`, `prefixItems`, `contains`, `propertyNames` (warnings emitted)

**Best Practices:**

1. Always check `HasCriticalIssues()` after conversion
2. Review all critical issues to understand what was lost
3. Consider if the target tooling truly requires 2.0
4. Document the conversion limitations for API consumers

[Back to top](#top)

---

## Common Pitfalls and Solutions

### Pitfall 1: Ignoring Conversion Issues

**Problem:** Converting without checking the result for issues.

```go
// WRONG: Ignoring issues
result, _ := converter.ConvertWithOptions(
    converter.WithFilePath("api.yaml"),
    converter.WithTargetVersion("2.0"),
)
data, _ := result.ToParseResult().MarshalOrderedYAML()
os.WriteFile("swagger.yaml", data, 0644)
// Webhooks, callbacks, links silently dropped!
```

**Solution:** Always check for issues, especially critical ones:

```go
// CORRECT: Check issues
result, err := converter.ConvertWithOptions(
    converter.WithFilePath("api.yaml"),
    converter.WithTargetVersion("2.0"),
)
if err != nil {
    log.Fatal(err)
}

if result.HasCriticalIssues() {
    log.Printf("WARNING: %d features could not be converted", result.CriticalCount)
    for _, issue := range result.Issues {
        if issue.Severity == converter.SeverityCritical {
            log.Printf("  %s: %s", issue.Path, issue.Message)
        }
    }
}
```

### Pitfall 2: Strict Mode for Downgrades

**Problem:** Using strict mode when downgrading from 3.x to 2.0.

```go
// WRONG: Strict mode fails on any critical issue
result, err := converter.ConvertWithOptions(
    converter.WithFilePath("modern-api.yaml"), // Has webhooks
    converter.WithTargetVersion("2.0"),
    converter.WithStrictMode(true),
)
// Error: conversion has critical issues
```

**Solution:** Disable strict mode for downgrades, handle issues manually:

```go
// CORRECT: Allow conversion, check issues
result, err := converter.ConvertWithOptions(
    converter.WithFilePath("modern-api.yaml"),
    converter.WithTargetVersion("2.0"),
    converter.WithStrictMode(false),
)
if err != nil {
    log.Fatal(err)
}

// Now check what was lost
for _, issue := range result.Issues {
    if issue.Severity == converter.SeverityCritical {
        log.Printf("Feature lost: %s", issue.Message)
    }
}
```

### Pitfall 3: Assuming Reference Paths Are Updated

**Problem:** Assuming only schema refs are updated.

All component references are updated during conversion:

```yaml
# OAS 2.0 refs
$ref: '#/definitions/Pet'
$ref: '#/parameters/LimitParam'
$ref: '#/responses/NotFound'

# After conversion to OAS 3.0
$ref: '#/components/schemas/Pet'
$ref: '#/components/parameters/LimitParam'
$ref: '#/components/responses/NotFound'
```

The converter handles this automatically, but be aware when processing results.

### Pitfall 4: Multiple Content Types

**Problem:** OAS 3.x allows multiple content types per operation; OAS 2.0 doesn't.

```yaml
# OAS 3.0
requestBody:
  content:
    application/json:
      schema: {...}
    application/xml:
      schema: {...}
    text/plain:
      schema: {...}
```

When downgrading to 2.0, only one content type is preserved. The choice is deterministic: `application/json` wins, then any media type with a `+json` suffix, then the alphabetically first of the rest. A media type carrying no schema is skipped rather than selected. A warning issue is logged.

**Solution:** Review warnings and ensure the selected content type is appropriate:

```go
for _, issue := range result.Issues {
    if strings.Contains(issue.Message, "content type") {
        log.Printf("Content type selection: %s", issue.Message)
    }
}
```

### Pitfall 5: OAuth Flow Differences

**Problem:** OAuth2 flows have different structures in 2.0 vs 3.0.

```yaml
# OAS 2.0
securityDefinitions:
  oauth2:
    type: oauth2
    flow: accessCode  # Single flow
    authorizationUrl: https://auth.example.com/authorize
    tokenUrl: https://auth.example.com/token
    scopes:
      read: Read access

# OAS 3.0
components:
  securitySchemes:
    oauth2:
      type: oauth2
      flows:  # Multiple flows possible
        authorizationCode:  # Renamed from 'accessCode'
          authorizationUrl: https://auth.example.com/authorize
          tokenUrl: https://auth.example.com/token
          scopes:
            read: Read access
```

The converter handles the flow name mapping (`accessCode` <-> `authorizationCode`, etc.).

[Back to top](#top)

---

## Loss of Fidelity

Understanding what information is lost during conversion is crucial for making informed decisions.

### OAS 3.x -> OAS 2.0 (Significant Loss)

| Feature | Impact | Mitigation |
|---------|--------|------------|
| Webhooks | Complete loss | Document externally or use extensions |
| Callbacks | Complete loss | Document externally |
| Links | Complete loss | Document relationships externally |
| Cookie params | Complete loss | Use header params if possible |
| Multiple servers, server variables | First server at its defaults | The list is kept under `x-servers`, which a conversion back to 3.x restores |
| Multiple content types | Deterministic selection | `application/json` wins, then any `+json` suffix type, then the alphabetically first of the rest |
| TRACE method | Dropped | Use custom extension if needed |
| Operation with no `responses` (3.1+) | Gains a `default` response, which says that no content is returned and which a conversion back does not remove | Warning issued; document the operation's responses |
| Schema keywords (`if`/`then`/`else`, `prefixItems`, `contains`, `propertyNames`) | No equivalent | Warning issued; document constraints externally |
| `nullable`, `writeOnly`, `deprecated` in a schema OAS 2.0 declares inline (a parameter outside the body, a header) | Dropped | Warning issued; the extensions that say them do not describe the value there, so say it in the description if clients need it |
| `discriminator.mapping` and its extensions | Complete loss | Warning issued; rename target definitions to match discriminator values |
| Header `content` field | Dropped | OAS 2.0 headers use primitive types only |
| `style` with no `collectionFormat`, `allowReserved` | Dropped | Warning issued; see [Array serialization](#array-serialization) |
| Header `required` (response) | Dropped | OAS 2.0 has no way to mark response headers required |
| Header `$ref` | Dropped | A Swagger 2.0 Header Object has no `$ref` member; the reference is reported and removed |
| Header or non-body parameter of a tuple type | First position only | `items` naming several positions cannot be spelled here; the count is reported |
| Header or non-body parameter of a type OAS 2.0 cannot name | Recorded as `string` | Only string, number, integer, boolean and array are available |

### OAS 2.0 -> OAS 3.0 (Minimal Loss)

| Feature | Impact | Mitigation |
|---------|--------|------------|
| `collectionFormat` with no `style` equivalent | Written as comma separated, or one part per element | Warning issued; see [Array serialization](#array-serialization) |
| `allowEmptyValue` | Defined for query parameters in 3.x too | Kept on a query parameter. A `formData` parameter becomes a request body property, which has no equivalent, so it is dropped with a warning |
| File type | Becomes binary string | Functionally equivalent. A `format` other than `binary` beside it is replaced, with an Info |

### OAS 3.0 <-> OAS 3.1 (Semantic Only)

| Feature | Impact | Mitigation |
|---------|--------|------------|
| `nullable` vs type array | Rewritten in both directions | The schema accepts the same values, but for arrays an `unevaluatedItems` refused, which is reported |
| `const` (3.1 only) | Written as an `enum` of one value going to 3.0, which a conversion back does not undo | The schema accepts the same values |
| JSON Schema keywords | Available in 3.1 only | Document requirements |
| Operation with no `responses` | Gains a `default` response going to 3.0, which a conversion back does not remove | Warning issued; document the operation's responses |

### Measuring Fidelity Loss

```go
result, _ := converter.ConvertWithOptions(
    converter.WithFilePath("api.yaml"),
    converter.WithTargetVersion("2.0"),
    converter.WithIncludeInfo(true),
)

// Calculate fidelity score
totalFeatures := result.InfoCount + result.WarningCount + result.CriticalCount
if totalFeatures > 0 {
    fidelity := 1.0 - (float64(result.CriticalCount) / float64(totalFeatures))
    fmt.Printf("Conversion fidelity: %.1f%%\n", fidelity*100)
}

// Categorize losses
var losses = map[string]int{}
for _, issue := range result.Issues {
    if issue.Severity == converter.SeverityCritical {
        losses[issue.Path]++
    }
}
fmt.Printf("Features lost by location: %v\n", losses)
```

[Back to top](#top)

---

## Overlay Integration

Apply transformations before or after conversion:

```go
result, err := converter.ConvertWithOptions(
    converter.WithFilePath("swagger.yaml"),
    converter.WithTargetVersion("3.0.3"),
    converter.WithPreConversionOverlayFile("fix-v2.yaml"),   // Fix v2-specific issues
    converter.WithPostConversionOverlayFile("enhance.yaml"), // Add v3 extensions
)
```

**Use Cases:**

### Pre-Conversion Overlays

Fix issues in the source document before conversion:

```yaml
# fix-v2.yaml
overlay: 1.0.0
info:
  title: Fix OAS 2.0 Issues
actions:
  - target: $.info
    update:
      contact:
        email: api@example.com
  - target: $.paths./legacy-endpoint
    remove: true  # Remove deprecated endpoint before conversion
```

### Post-Conversion Overlays

Add OAS 3.x specific enhancements:

```yaml
# enhance.yaml
overlay: 1.0.0
info:
  title: Add OAS 3.0 Enhancements
actions:
  - target: $.servers
    update:
      - url: https://api.example.com/v3
        description: Production
      - url: https://staging.example.com/v3
        description: Staging
  - target: $.components.schemas.Pet
    update:
      x-oai-display-name: Pet Object
```

[Back to top](#top)

---

## Configuration Reference

### Functional Options

| Option | Description |
|--------|-------------|
| `WithFilePath(path)` | Path to specification file |
| `WithParsed(result)` | Pre-parsed ParseResult |
| `WithTargetVersion(v)` | Target OAS version (e.g., "3.0.3", "2.0") |
| `WithStrictMode(bool)` | Return an error on any critical issue or warning |
| `WithIncludeInfo(bool)` | Include info-level issues |
| `WithApplyExtensionsBesideRef(bool)` | Read `x-nullable`, `x-write-only` and `x-deprecated` beside a `$ref` in an OAS 2.0 document as applying; see [Keywords OAS 2.0 Lacks](#keywords-oas-20-lacks) |
| `WithMaxIssues(int)` | The most issues the result keeps (default: 100,000; negative for no limit); see [Limits on What a Result Keeps](#limits-on-what-a-result-keeps) |
| `WithMaxIssueBytes(int)` | About how much text the kept issues may hold (default: 64 MiB; negative for no limit) |
| `WithMaxOutputBytes(int)` | About how large the converted document may be (default: the largest of 64 MiB, 32 times the source and 8 times the document as held, up to 768 times the source; negative for no limit); see [A Limit on the Converted Document](#a-limit-on-the-converted-document) |
| `WithPreConversionOverlayFile(path)` | Overlay to apply before conversion |
| `WithPostConversionOverlayFile(path)` | Overlay to apply after conversion |

### Converter Fields

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `StrictMode` | `bool` | `false` | Return an error on any critical issue or warning |
| `IncludeInfo` | `bool` | `true` | Include info-level issues in result |
| `ApplyExtensionsBesideRef` | `bool` | `false` | Read `x-nullable`, `x-write-only` and `x-deprecated` beside a `$ref` in an OAS 2.0 document as applying |
| `MaxIssues` | `int` | `0` (100,000) | The most issues the result keeps; negative for no limit |
| `MaxIssueBytes` | `int` | `0` (64 MiB) | About how much text the kept issues may hold; negative for no limit |
| `MaxOutputBytes` | `int` | `0` (at least 64 MiB) | About how large the converted document may be; negative for no limit |

### ConversionResult Fields

| Field | Type | Description |
|-------|------|-------------|
| `Document` | `any` | Converted document (`OAS2Document` or `OAS3Document`) |
| `TargetVersion` | `string` | Target OAS version string |
| `Issues` | `[]ConversionIssue` | The conversion issues, sorted by path, then message (`parameters[2]` before `parameters[10]`), up to the [limits](#limits-on-what-a-result-keeps) |
| `OmittedIssues` | `int` | Number of issues found and not kept in `Issues` |
| `CriticalCount` | `int` | Number of critical issues found |
| `WarningCount` | `int` | Number of warnings found |
| `InfoCount` | `int` | Number of info items found |
| `SourceFormat` | `SourceFormat` | Original format (JSON/YAML) |
| `ToParseResult()` | `*parser.ParseResult` | Converts result for package chaining |

### Limits on What a Result Keeps

The author of a document chooses how many issues its conversion has and how long
each is to write: every issue holds its path, so a path of 200 KB with a
thousand features below it that the target lacks is 200 MB of issues from a
document a quarter of a megabyte long. A result therefore keeps the first
100,000 issues in its order (by path, then message), and at most about 64 MiB of
paths, messages and contexts, and counts the rest:

```go
result, _ := converter.ConvertWithOptions(
    converter.WithFilePath("api.yaml"),
    converter.WithTargetVersion("2.0"),
)
found := result.CriticalCount + result.WarningCount + result.InfoCount
fmt.Println(found)                // every issue found
fmt.Println(len(result.Issues))   // those kept
fmt.Println(result.OmittedIssues) // the difference
```

`Issues` is the list a run with no limit returns, cut short, so the same
document gives the same list on every run. There is one exception: a strict
conversion that fails returns its info messages though `IncludeInfo` is `false`,
and there they take only the room the warnings and critical issues leave, so an
info message is listed only where every one of those is. The three counts and `Success` speak
of every issue found: a critical issue that is not listed still fails the
conversion. The order is by path and not by severity, so read `CriticalCount`
to know whether there is one. `ToParseResult()` adds one warning describing the
issues not listed. `WithMaxIssues(-1)` and `WithMaxIssueBytes(-1)` lift the
limits for a document you trust. The size limit counts the text as held, not as
an encoder escapes it: JSON can write one byte of it as six. A message quotes a long name, value or `$ref`
from the document in part, with `...` where it was cut; the few that say what an
Info Object field held, once for a document, quote it whole.

### A Limit on the Converted Document

Some things one version can say once, another has to say at every use:

| Conversion | Written out at each use |
|------------|-------------------------|
| 2.0 to 3.x | A response, body or form schema, for each media type `produces` or `consumes` lists |
| 2.0 to 3.x | A `formData` parameter definition, in the request body of each operation using it |
| 2.0 to 3.x | The `host` and `basePath`, for each scheme of each operation listing its own |
| 3.x to 2.0 | A component schema or header, for each query, path or header parameter and response header using it |
| 3.x to 2.0 | A component path item, for each path that is a `$ref` to it |
| both | A parameter, request body or security scheme component, for each other component that is a `$ref` to it |

The author of a document chooses both the size and the number of uses, so 84 KB
of document could come to 632 MB. A conversion counts the size of its source and
what every copy writes, which is not what OAS 2.0 leaves out of one (the
properties of a header's schema, or an operation the referring path declares
itself), and refuses a document that comes to more than the largest of 64 MiB,
32 times the size of the source, and 8 times the size of the document as it is
held in memory (a document parsed with its `$ref`s resolved can be far larger
than its source). The last is at most 768 times the size of the source, since a
short text such as `{}` can take hundreds of bytes:

```go
_, err := converter.ConvertWithOptions(
    converter.WithFilePath("api.yaml"),
    converter.WithTargetVersion("2.0"),
    converter.WithMaxOutputBytes(256<<20), // 256 MiB; -1 for no limit
)
if errors.Is(err, oaserrors.ErrResourceLimit) {
    // The converted document would be larger than that.
}
```

The count is an estimate: the text of each copy, and the memory its objects,
lists and maps take, which is mostly more than JSON takes (over 800 bytes for a
schema, however little it says). It counts text as held, not as an encoder
escapes it. A parse result that does not give its source's size
(`SourceSize` is 0), such as one built in Go, has the 64 MiB limit and counts
only the copies. A source that is of the target version already is returned as it
is, and is refused like any other where it is over a limit you set.

The limit is on the conversion. A post-conversion overlay is applied to the
converted document afterwards, and what it adds is not held to the limit. A
document a pre-conversion overlay has changed is the source, and counts as it
is after the change.

### ConversionIssue Fields

| Field | Type | Description |
|-------|------|-------------|
| `Severity` | `Severity` | Severity level (use `SeverityInfo`, `SeverityWarning`, `SeverityCritical` constants) |
| `Path` | `string` | JSON path to affected element |
| `Message` | `string` | Human-readable description |

Note: `Location()` is available as a method that returns the path with line/column info when source maps are enabled.

[Back to top](#top)

---

## Package Chaining

The `ToParseResult()` method enables seamless chaining with other oastools packages by converting `ConversionResult` to a `parser.ParseResult`:

```go
// Convert then validate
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
fmt.Printf("Valid: %v\n", valResult.Valid)

// Or chain to joiner with other specs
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

This enables workflows like: `parse -> convert -> validate -> join -> diff`

Note: Conversion issues are converted to string warnings in the resulting ParseResult.

[Back to top](#top)

---

## Best Practices

1. **Always check issues** - Use `HasCriticalIssues()` and review warnings before using converted documents in production.

2. **Validate after conversion** - The converted document may have structural issues that the converter cannot detect. Run through the validator:

   ```go
   result, _ := converter.ConvertWithOptions(...)
   parseResult := &parser.ParseResult{Document: result.Document, ...}
   valResult, _ := validator.ValidateWithOptions(validator.WithParsed(*parseResult))
   ```

3. **Review critical issues** - Critical issues indicate features that couldn't be converted. Document these for API consumers.

4. **Use overlays for fixes** - Pre/post conversion overlays can address gaps that the converter cannot handle automatically.

5. **Preserve format** - Use `result.ToParseResult()` to chain with other packages, and write YAML with `result.ToParseResult().MarshalOrderedYAML()`.

6. **Test round-trip conversions** - If you need bidirectional compatibility, test converting A->B->A and verify the result.

7. **Document version requirements** - If your API requires 3.1+ features (webhooks, JSON Schema keywords), document this for consumers.

8. **Use appropriate target versions**:
   - For maximum compatibility: `3.0.3` or `2.0`
   - For latest features: `3.1.0` or `3.2.0`
   - For JSON Schema alignment: `3.1.0+`

9. **Handle nullable correctly** - Converting between 3.0 and 3.1 rewrites `nullable: true` and type arrays into each other. Remove a `nullable` from a 3.1 document, where it says nothing, or write `"null"` in `type` if null is meant to be accepted.

10. **Consider tooling compatibility** - Some tools don't support 3.1+ yet. Check your toolchain before upgrading.

[Back to top](#top)

---

## Learn More

For additional examples and complete API documentation:

- [API Reference on pkg.go.dev](https://pkg.go.dev/github.com/erraggy/oastools/converter) - Complete API documentation with all examples
- [Basic example](https://pkg.go.dev/github.com/erraggy/oastools/converter#example-package) - Convert OAS 2.0 to OAS 3.x
- [Handling issues example](https://pkg.go.dev/github.com/erraggy/oastools/converter#example-package-HandleConversionIssues) - Process conversion issues by severity
- [Complex conversion example](https://pkg.go.dev/github.com/erraggy/oastools/converter#example-package-ComplexConversion) - Advanced conversion scenarios
