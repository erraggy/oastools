# oastools: An OpenAPI Toolkit for Go

**White Paper**

**Current as of:** v1.79.0<br>
**Repository:** [github.com/erraggy/oastools](https://github.com/erraggy/oastools)<br>
**Documentation:** [pkg.go.dev/github.com/erraggy/oastools](https://pkg.go.dev/github.com/erraggy/oastools)<br>
**License:** MIT

---

## Executive Summary

oastools is a Go library and command-line tool for [OpenAPI Specification](https://spec.openapis.org/) (OAS) documents. It parses, validates, fixes, converts, joins, diffs, walks and applies overlays to documents from [OAS 2.0](https://spec.openapis.org/oas/v2.0.html) (Swagger) through [OAS 3.2.1](https://spec.openapis.org/oas/v3.2.1.html), generates Go clients and servers from them, builds them from Go types, and validates live HTTP traffic against them. It implements the [OpenAPI Overlay Specification 1.0.0](https://spec.openapis.org/overlay/v1.0.0.html), and it ships an [MCP server](#15-mcp-server) that offers the same operations to AI coding assistants.

Three things shape the design. A document is parsed once and the parsed form is handed from package to package. Each rule (what a component name may contain, how a `$ref` is read, which media type wins) has one owner in the code, so two packages cannot disagree about it. And a document that cannot be read in full is refused by the tools that would write it back out, rather than silently losing the part they could not read.

This paper is for an engineer deciding whether and how to use oastools. It describes each package, the decisions that matter to a user, and the limits. The package deep dives, the [CLI reference](cli-reference.md) and the [MCP server page](mcp-server.md) hold the detail.

---

## Table of Contents

1. [Introduction and Motivation](#1-introduction-and-motivation)
2. [External Specification Compliance](#2-external-specification-compliance)
3. [Package Architecture](#3-package-architecture)
4. [Parser Package](#4-parser-package)
5. [Validator Package](#5-validator-package)
6. [Fixer Package](#6-fixer-package)
7. [Converter Package](#7-converter-package)
8. [Joiner Package](#8-joiner-package)
9. [Overlay Package](#9-overlay-package)
10. [Differ Package](#10-differ-package)
11. [Generator Package](#11-generator-package)
12. [Builder Package](#12-builder-package)
13. [HTTP Validator Package](#13-http-validator-package)
14. [Walker Package](#14-walker-package)
15. [MCP Server](#15-mcp-server)
16. [Error Handling with oaserrors](#16-error-handling-with-oaserrors)
17. [Performance Analysis](#17-performance-analysis)
18. [Real-World Validation](#18-real-world-validation)
19. [CLI Reference](#19-cli-reference)
20. [API Design Patterns](#20-api-design-patterns)
21. [Security Considerations](#21-security-considerations)
22. [Conclusion](#22-conclusion)
23. [References](#23-references)

---

## 1. Introduction and Motivation

The [OpenAPI Specification](https://spec.openapis.org/) is the common way to describe an HTTP API. A team that keeps its API description in OpenAPI needs to read it, check it, merge it with others, move it between specification versions, compare two releases of it, and turn it into code. oastools does all of these in one Go module, with one parsed representation shared by every step.

### 1.1 Problems It Addresses

- **Version coverage.** OAS 3.1 aligned the Schema Object with [JSON Schema 2020-12](https://json-schema.org/draft/2020-12/json-schema-core.html), so `type` may be a list and `nullable` is gone. OAS 3.2 adds the `QUERY` method, custom methods under `additionalOperations`, media types for streams of items (`itemSchema`) and tag hierarchies. oastools reads, validates and converts every version from 2.0 through 3.2.1.
- **Fidelity.** A tool that rewrites a document can change what it means while the output still validates: a schema dropped from an `items` list, a query parameter that changes how it joins array values, a discriminator value that no longer names a schema. oastools treats such a change as a defect, and where a conversion cannot carry something it reports a loss instead of approximating.
- **Repeated parsing.** A pipeline that validates, fixes, converts and generates should not read the same file four times. Every package that reads a document accepts one that is already parsed (see [Package Chaining](#33-package-chaining)).
- **Dependency weight.** The module has five direct dependencies (listed in 1.2).
- **Security code generation.** The generator writes OAuth 2.0 flow helpers, PKCE ([RFC 7636](https://datatracker.ietf.org/doc/html/rfc7636)) and OpenID Connect discovery clients from a document's security schemes.

### 1.2 Design Principles

- **Parse once.** The [parser](#4-parser-package) returns a `*parser.ParseResult`, and every other package takes one through `WithParsed` or a `*Parsed` method.
- **One owner per rule.** A rule that more than one package applies lives in one function, usually under `internal/` (see [3.2](#32-shared-rules-in-internal)).
- **Copy, never share by accident.** The parser's document types have generated `DeepCopy()` methods. Packages that build a document from another copy what they take, so a change to the output never changes the input.
- **Refuse what cannot be written faithfully.** A parse that found a value of the wrong type returns a document without that value. The tools that would write that document back out or enforce it refuse it.
- **Two API styles.** Every package offers functional options for a single call and a reusable struct for many calls (see [API Design Patterns](#20-api-design-patterns)).

The direct dependencies, from `go.mod`:

| Module | Used for |
|--------|----------|
| `go.yaml.in/yaml/v4` | YAML reading and writing. |
| `golang.org/x/text` | Unicode case and normalization when names are built or sanitized (`builder`, `fixer`, `internal/naming`) |
| `golang.org/x/tools` | Import fixing in generated Go code (`generator`) and the code generator for the decoders |
| `github.com/modelcontextprotocol/go-sdk` | The MCP server |
| `github.com/stretchr/testify` | Tests |

### 1.3 Examples

Runnable examples are in the [examples directory](https://github.com/erraggy/oastools/tree/main/examples) of the repository. The Petstore example holds the Go client, server and OAuth 2.0 and OpenID Connect helpers generated from the Swagger Petstore document, in `net/http` and chi variants. The quickstart example parses and validates a document.

---

## 2. External Specification Compliance

### 2.1 OpenAPI Specification

oastools reads the `openapi` or `swagger` field to choose a version. The versions it knows:

| Series | Versions | What the series brings |
|--------|----------|------------------------|
| [OAS 2.0](https://spec.openapis.org/oas/v2.0.html) | 2.0 | `definitions`, `host`, `basePath`, `schemes`, body and form parameters |
| [OAS 3.0](https://spec.openapis.org/oas/v3.0.4.html) | 3.0.0, 3.0.1, 3.0.2, 3.0.3, 3.0.4 | `requestBody`, `servers`, `components`, `content` maps, `nullable` |
| [OAS 3.1](https://spec.openapis.org/oas/v3.1.2.html) | 3.1.0, 3.1.1, 3.1.2 | JSON Schema 2020-12 schemas, `webhooks`, `components.pathItems`, `jsonSchemaDialect` |
| [OAS 3.2](https://spec.openapis.org/oas/v3.2.1.html) | 3.2.0, 3.2.1 | `QUERY`, `additionalOperations`, `$self`, `components.mediaTypes`, media types for streams of items, tag hierarchies |

A patch version the code does not list is read as the latest known patch of its series, so `3.0.5` is handled as 3.0.4. Documents may be JSON or YAML.

**OAS 3.1 schemas.** The parser models the JSON Schema 2020-12 forms: `type` as a string or a list (`Schema.Type` is `any`), `exclusiveMinimum` and `exclusiveMaximum` as numbers where 3.0 has booleans, `prefixItems`, `unevaluatedProperties`, `unevaluatedItems`, `contentEncoding`, `contentMediaType`, `contentSchema`, and boolean schemas. The converter rewrites between the spellings (`nullable: true` in 3.0, `"null"` in `type` from 3.1).

**OAS 3.2 fields.** `$self` on the document; `query` and `additionalOperations` on a Path Item; `mediaTypes` under `components`; `itemSchema`, `itemEncoding` and `prefixEncoding` on a Media Type; `summary`, `parent` and `kind` on a Tag; `defaultMapping` on a Discriminator; `nodeType` on an XML Object; `dataValue` and `serializedValue` on an Example. The validator reports any of these in a document that declares an earlier version (see [5.2](#52-what-it-checks)).

### 2.2 OpenAPI Overlay Specification

The [Overlay Specification 1.0.0](https://spec.openapis.org/overlay/v1.0.0.html) describes changes to an OpenAPI document in a separate file: an `overlay` version, `info`, an optional `extends`, and a list of `actions`. Each action has a JSONPath `target` and either an `update` or `remove: true`.

- `update` merges into each matched node: an object's properties are merged recursively, and the value is appended to a matched array.
- `remove: true` deletes each matched node from its parent. When an action has both, `remove` wins.

The [overlay package](#9-overlay-package) applies overlays, and the converter and joiner accept overlays before and after their own work.

### 2.3 JSONPath

Overlay targets are JSONPath expressions. `internal/jsonpath` implements a subset of [RFC 9535](https://datatracker.ietf.org/doc/html/rfc9535), the part that overlays commonly use:

- root `$`, child access in dot and bracket form (`.paths`, `['/pets']`), wildcard `*`
- array index, including negative indexes
- recursive descent `..` and `..name`
- filters with `==`, `!=`, `<`, `<=`, `>`, `>=`, combined with `&&` and `||` (`[?@.in == 'query']`), and on whether a member is there (`[?@.x-internal]`, `[?!@.x-internal]`)

Array slices (`[start:end:step]`), unions, negation of a group and filter functions (`length()`, `count()`) are not supported; [9.3](#93-jsonpath-support) has the full list.

### 2.4 Go

Building oastools needs Go 1.26 or later.

### 2.5 Related RFCs

| RFC | Where it is applied |
|-----|---------------------|
| [RFC 3986](https://datatracker.ietf.org/doc/html/rfc3986) (URI) | `internal/uriref` reads a URI reference by the RFC 3986 grammar; the validator uses it for URL and URI fields (`$self`, `jsonSchemaDialect`, contact and license URLs), and `internal/serverurl`, which the converter and joiner use, reads server URLs through it |
| [RFC 6901](https://datatracker.ietf.org/doc/html/rfc6901) (JSON Pointer) | Every local `$ref`, read by `internal/pathutil` |
| [RFC 9535](https://datatracker.ietf.org/doc/html/rfc9535) (JSONPath) | Overlay targets, as the subset above |
| [RFC 9110](https://datatracker.ietf.org/doc/html/rfc9110) (HTTP Semantics) | Method names and header names must be tokens; strict mode's list of defined status codes |
| [RFC 6749](https://datatracker.ietf.org/doc/html/rfc6749) (OAuth 2.0) | The OAuth 2.0 flow helpers the generator writes |
| [RFC 7636](https://datatracker.ietf.org/doc/html/rfc7636) (PKCE) | The PKCE helpers the generator writes for authorization code flows |

---

## 3. Package Architecture

### 3.1 Public Packages

oastools has twelve public packages and a command, `cmd/oastools`.

```
oastools/
├── parser/         Parse OAS documents from files, URLs, readers or bytes
├── validator/      Validate a document against the OAS version it declares
├── fixer/          Fix common validation errors
├── converter/      Convert between OAS 2.0 and 3.x versions
├── joiner/         Merge several documents, with collision strategies
├── overlay/        Apply Overlay Specification documents
├── differ/         Compare two documents and classify breaking changes
├── generator/      Generate Go client, server and types
├── builder/        Build a document from Go code and Go types
├── httpvalidator/  Validate HTTP requests and responses against a document
├── walker/         Traverse a document with typed handlers
├── oaserrors/      Error types and sentinel errors, returned by the reference resolver and the builder
├── cmd/oastools/   The CLI
└── internal/       Shared implementation, including the MCP server
```

```mermaid
flowchart TB
    Input[File, URL, io.Reader, bytes] --> Parser[parser<br/>ParseResult]
    Builder[builder] --> Doc[OAS2Document / OAS3Document]
    Parser --> Validator[validator]
    Parser --> Fixer[fixer]
    Parser --> Converter[converter]
    Parser --> Joiner[joiner]
    Parser --> Overlay[overlay]
    Parser --> Differ[differ]
    Parser --> Walker[walker]
    Parser --> Generator[generator]
    Parser --> HTTPValidator[httpvalidator]
    Parser --> MCP[MCP server]
```

The parser's types (`OAS2Document`, `OAS3Document`, `Schema`, `Operation` and the rest) are the data model of every package. The builder produces the same types, so a built document can go anywhere a parsed one can. The fixer, converter, joiner and differ each return a result that can be turned back into a `ParseResult` for the next step. The [oaserrors](#16-error-handling-with-oaserrors) package holds the error types that the parser's reference resolver and the builder return.

### 3.2 Shared Rules in internal/

`internal/` holds the code more than one package needs but that is not part of the public API. Where two packages must agree about a rule, the rule lives here once, and each package calls it. The ones that explain the design:

| Package | The one rule it owns |
|---------|----------------------|
| `internal/naming` | Which characters an OAS 3.x component name may use (`^[a-zA-Z0-9._-]+$`), and how to turn an illegal name into a legal one. The validator, fixer and converter call it. |
| `internal/inforules` | The Info, Contact and License rules. The validator and builder both call it. |
| `internal/httputil` | Which parts of HTTP ignore case (header names, auth schemes, media types), which method names exist, and the preferred order of media types. |
| `internal/paramutil` | The parameters an operation takes: its path item's merged with its own, `$ref` entries followed. The differ, httpvalidator and generator read it. |
| `internal/serverurl` | Expanding a Server Object's URL with its variable defaults, and splitting it into scheme, host and path. |
| `internal/uriref` | Reading a URI reference by the RFC 3986 grammar. |
| `internal/pathutil` | Reading a local `$ref` as a JSON Pointer. |
| `internal/yamlutil` | Reading YAML from outside the process, refusing a mapping that repeats a key, a list or an object used as a key, a long tag and a long number an alias can name before the YAML library spends far more on them than their size, and writing YAML text in one place, whose tests hold it to what is read back. |

### 3.3 Package Chaining

The fixer, converter, joiner, differ and validator results each have a `ToParseResult()` method, so the output of one step is the input of the next without reparsing. An overlay result holds its document as a `map[string]any`, so pass it through `overlay.ReparseDocument` first ([9.1](#91-actions)).

```go
parsed, err := parser.ParseWithOptions(parser.WithFilePath("swagger.yaml"))
if err != nil {
    return err
}
fixed, err := fixer.FixWithOptions(fixer.WithParsed(*parsed))
if err != nil {
    return err
}
converted, err := converter.ConvertWithOptions(
    converter.WithParsed(*fixed.ToParseResult()),
    converter.WithTargetVersion("3.1.0"),
)
if err != nil {
    return err // refused if the document still carries parse errors
}
result, err := validator.ValidateWithOptions(
    validator.WithParsed(*converted.ToParseResult()),
)
```

A chain can stop on purpose. The converter, joiner and generator refuse a `ParseResult` whose `Errors` is not empty. `FixResult.ToParseResult()` carries through every parse error the fixes did not resolve, and `ValidationResult.ToParseResult()` carries the errors for values of the wrong type, so one of them refuses such a document after a fix or a validation as it refuses it from a file. The differ, fixer, overlay and `httpvalidator.New` refuse only a value of the wrong type (see [16.1](#161-failed-parse-and-parse-with-faults)).

Each `ToParseResult()` sets `Document` but not `Data`. The validator, converter and differ turn their issues into `Warnings` strings with a severity prefix such as `[warning]`. The joiner and overlay pass their own warnings through as written, and the fixer adds none.

### 3.4 Format Preservation

The parser records whether the source was JSON or YAML in `ParseResult.SourceFormat`, from the file extension (or, for a URL, its path and `Content-Type`), then the content (JSON starts with `{` or `[`), then YAML as the default. The fixer, converter, joiner and overlay carry it to their results, so the CLI writes output in the input's format. A join takes the format of its first document.

---

## 4. Parser Package

> **Links:** [pkg.go.dev](https://pkg.go.dev/github.com/erraggy/oastools/parser) | [Deep Dive](packages/parser.md)

The parser reads an OAS 2.0 or 3.x document from a file path, a URL, an `io.Reader` or a byte slice, detects its version and format, and returns a `*ParseResult` holding a typed `*OAS2Document` or `*OAS3Document`. Every other package works on that result.

### 4.1 Results and Errors

A parse reports problems in two places:

- A returned `error` means no document was produced: the input could not be read (missing file, failed fetch, size limit) or could not be decoded (malformed YAML or JSON, an unsupported version).
- A document that decodes but breaks a rule is returned, with the problems in `ParseResult.Errors` and non-fatal notes in `ParseResult.Warnings`. Check both.

An excerpt of `ParseResult`:

```go
type ParseResult struct {
    SourcePath   string
    SourceFormat SourceFormat    // JSON or YAML
    Version      string          // "2.0", "3.0.3", "3.2.1", ...
    OASVersion   OASVersion
    Data         map[string]any  // the generic map the document was built from
    Document     any             // *OAS2Document or *OAS3Document
    Errors       []error
    Warnings     []string
    SourceMap    *SourceMap      // with WithSourceMap(true)
    // LoadTime, SourceSize and Stats omitted
}
```

`OAS2Document()` and `OAS3Document()` return the typed document with an ok flag. `Data` and `Document` come from one decode, so a map or list inside an extension, an `example`, a `default` or an `enum` is the same object in both: changing it in one changes it in the other. `InvalidTypeError()` returns the first error for a value of the wrong type, or nil; check it before writing the document out or enforcing it.

Structure checks (required fields, status code keys, duplicate operation IDs) run by default and `WithValidateStructure(false)` turns them off (`oastools parse` runs them only with `--validate-structure`). Type errors are reported either way.

### 4.2 Reference Resolution

`$ref` values are resolved when `WithResolveRefs(true)` is set.

| Reference | Example | Rule |
|-----------|---------|------|
| Local | `#/components/schemas/User` | Read as a JSON Pointer (RFC 6901): as written first, then percent-decoded, so `#/components/schemas/P%65t` finds `Pet`. Only `#` is the root; `#/` names the member `""`. |
| File | `./common.yaml#/Error` | Resolves only inside a directory the caller named, see below. |
| HTTP(S) | `https://example.com/schemas.yaml` | Needs `WithResolveHTTPRefs(true)` as well. A document fetched over HTTP resolves its relative refs against its own URL, on the same host, and never reads files. |

**File references are confined.** A file `$ref` resolves only inside one directory:

- `Parse` (and `WithFilePath`) uses the directory of the file being parsed.
- A document fetched from a URL has none, so its file references are refused.
- `ParseBytes` and `ParseReader` (and `WithBytes`, `WithReader`) have none unless the caller names one with `WithBaseDir` or `Parser.BaseDir`.

Reads go through `os.OpenRoot` on that directory, so neither `../` nor a symlink can reach a file outside it.

**A circular reference** is inlined until it would repeat: the `$ref` that closes a cycle is left as written. With `Node.next` pointing back at `Node`, a use of `Node` becomes `Node` with `next` still the `$ref`, and `components.schemas.Node` itself gets one copy at `next`. The non-circular references resolve normally, and `Warnings` says circular references were found. The result depends on the document alone, never on map order.

**Limits.** Resolution and input reading are bounded:

| Limit | Default | Option |
|-------|---------|--------|
| Input size of the document being parsed (file, URL, reader or bytes) | 100 MiB | `WithMaxInputSize` |
| Size of a file or URL a `$ref` names | 10 MiB | `WithMaxFileSize` |
| Depth of nested `$ref` resolution | 100 | `WithMaxRefDepth` |
| Distinct external documents that load (a failed one is not counted) | 100 | `WithMaxCachedDocuments` |
| Values a resolved document may hold | 5,000,000 | `WithMaxResolvedNodes` |

Inlining copies a target at every use, so a few kilobytes of references can expand exponentially. Past `MaxResolvedNodes`, `MaxRefDepth` or `MaxCachedDocuments` the whole document is returned exactly as written, with one warning naming the limit; it is never partly inlined. A `$ref` whose file is too large or fails to load is left as written with a warning. Only the primary document's input size returns an error.

### 4.3 How a Parse Decodes

Every parse follows the same path:

1. The input is read into one generic `map[string]any`. YAML is read through its node tree, with every key taken as the text written, so `1.10:` stays `"1.10"`, an unquoted `200:` is the key `"200"` and `null:` or `~:` is that word or that tilde. A key with no text at all (`!!null ""`) is an error that names its line and column. A YAML mapping that repeats a key is refused by `internal/yamlutil` before the YAML library's own pairwise comparison runs.
2. A generated type check reads that map and reports each value of the wrong type once, at its full path (`title: 5` is an error at `info.title`). The check runs before `$ref` resolution, so a fault in a shared schema is reported once and not at each use.
3. The generated `decodeFromMap` builds the typed document from the same map. A wrong-typed field is left empty and the rest of the document is returned.

What that means for a user:

- **`Extra` keeps every unknown key.** Each parser type's `Extra` map holds every key the type has no field for, `x-` extensions and any other key alike, and both are written back on output. `Responses` is the exception: its other keys are responses.
- **A blank entry keeps its key.** `components.responses.NotFound:` with no value is still a key, with a nil value. `DeepCopy` keeps it too, so code ranging a map of pointers, from a parse or a copy, checks for nil.
- **An empty value the author wrote is kept.** `security: []` on an operation (no security) is not the same as a missing `security` (inherit the root's), and `paths: {}` is how a document with no paths stays valid. Both survive a round trip.
- **Large integers are exact.** A JSON integer of 2^53 or more in an integer field is read again from its digits, so `maxLength: 9007199254740993` is not rounded. `3.0` and `1e1` in an integer field are the integers 3 and 10.
- **An unquoted `info.version`** such as `version: 1.0` is read as the text written, with a warning.

Limits of the decoder:

```yaml
maxLength: 3.00000000000000001   # read as 3: the value is a float64 before anything sees it
```

```yaml
# common.yaml, inlined by a $ref
Error:
  title: 5      # dropped without an error: only the document being parsed is type-checked
```

### 4.4 OAS 3.2 Operations

OAS 3.2 lets a Path Item hold custom methods under `additionalOperations`. `parser.GetOperations(item, version)` returns every operation a Path Item has at that version (TRACE from 3.0, QUERY and custom methods from 3.2) in one map keyed by method. A fixed-field method is one with its own Path Item field (`get`, `post` and the rest); a custom method has only its key under `additionalOperations`. A key from that map is not always a document path, so `parser.OperationPathSegment` gives the segment to report:

```go
doc, _ := result.OAS3Document()
for path, item := range doc.Paths {
    for method, op := range parser.GetOperations(item, result.OASVersion) {
        if op == nil {
            continue
        }
        // "get", or "additionalOperations.PURGE" for a custom method
        fmt.Printf("paths.%s.%s\n", path, parser.OperationPathSegment(item, method, op))
    }
}
```

### 4.5 Working with Documents

- **`DocumentAccessor`** (`result.AsAccessor()`) reads the fields OAS 2.0 and 3.x share without a type switch: `GetInfo`, `GetPaths`, `GetTags`, `GetSecurity`, `GetExternalDocs`, `GetSchemas`, `GetSecuritySchemes`, `GetParameters`, `GetResponses`, `GetVersion`, `GetVersionString` and `SchemaRefPrefix` (`#/definitions/` or `#/components/schemas/`). The maps it returns are the document's own.
- **`DeepCopy()`** is generated for the parser's document types and keeps what a JSON round trip would lose: `Schema.Type` as a string or a list, boolean versus numeric `exclusiveMinimum`, every `Extra` key, and a map key written with no value. `ParseResult.Copy()` deep copies `Document`, `Data`, `Errors`, `Warnings` and `SourceMap`; the copy does not keep the source's key order.
- **`Equals()`** on `OAS2Document`, `OAS3Document`, `Schema` and `ParseResult` compares structure, reading a number alike from YAML and from JSON (up to 2^53: a JSON parse rounds a larger integer in a value such as `default` or an extension, [#612](https://github.com/erraggy/oastools/issues/612)). `ParseResult.Equals` ignores load metadata (path, format, timing, errors); `DocumentEquals` ignores the version too.
- **Key order.** With `WithPreserveOrder(true)`, `MarshalOrderedJSON()` and `MarshalOrderedYAML()` write keys in the source's order. Without it they fall back to standard marshaling. With it they write `ParseResult.Data`, not `Document`, so a field set in `Document` afterwards is not in the output, while a change made inside a map or a list that the two share (section 4.1) is.
- **Writing a document as YAML.** `(&parser.ParseResult{Document: doc}).MarshalOrderedYAML()` writes any document as it stands, changed or not; it is what `MarshalOrderedYAML()` does on a result parsed without `WithPreserveOrder(true)`.

The parse options, besides the inputs (`WithFilePath`, `WithBytes`, `WithReader`) and the limits above, are `WithResolveRefs`, `WithResolveHTTPRefs`, `WithBaseDir`, `WithHTTPClient`, `WithInsecureSkipVerify`, `WithUserAgent`, `WithSourceMap`, `WithPreserveOrder`, `WithSourceName`, `WithValidateStructure` and `WithLogger`. Parsing from bytes with a base directory:

```go
result, err := parser.ParseWithOptions(
    parser.WithBytes(data),
    parser.WithBaseDir("specs"), // file $refs resolve only inside specs/
    parser.WithResolveRefs(true),
)
if err != nil {
    log.Fatal(err)
}
if err := result.InvalidTypeError(); err != nil {
    log.Fatal(err) // the document is missing a value it was given
}
```

See the [parser deep dive](packages/parser.md) for discriminator dialects, callback references, source maps and the full option list.

---

## 5. Validator Package

> **Links:** [pkg.go.dev](https://pkg.go.dev/github.com/erraggy/oastools/validator) | [Deep Dive](packages/validator.md)

The validator checks a document against the OAS version it declares and returns each problem it finds, up to a limit on how many are listed, with its path, a link to the relevant section of the specification, and the operation it affects. A document is valid when it has no errors; warnings do not make it invalid.

### 5.1 Results

`ValidationResult` holds `Valid`, `Errors`, `Warnings`, their counts, the version and the validated `Document`. It lists the first 100,000 errors and the first 100,000 warnings, and at most about 64 MiB of text for each; `OmittedErrors` and `OmittedWarnings` count the rest, and `ErrorCount`, `WarningCount` and `Valid` speak of every one found (`WithMaxIssues`, `WithMaxIssueBytes`). `ValidationError` is an alias for the shared `issues.Issue` type: `Path`, `Message`, `Severity`, `Field`, `Value`, `SpecRef`, `Line`, `Column`, `File`, `Context` and `OperationContext`. Both types live in `internal/` packages, so a caller reads the fields and methods but cannot import them. The severity type has four levels shared across packages (Info, Warning, Error, Critical); the validator reports errors and warnings.

`Errors` and `Warnings` are each sorted by path, then message, with list entries in index order (`parameters[2]` before `parameters[10]`), so two runs over the same document print the same report. `OperationContext` names the method, path and operationId an issue belongs to; for an issue in a reusable component it says how many operations reach it, or that none does. Parser errors appear as validation errors at the path `document`.

### 5.2 What It Checks

- **Structure.** Required fields, field types, URL, email and media type formats, status code keys, path templates (unclosed braces, reserved characters, consecutive slashes) and parameter consistency. Schemas are checked wherever they appear, not only under `components`, and under every keyword that holds one.
- **`nullable` from OAS 3.1.** OAS 3.1 removed the keyword, so `nullable: true` there is a warning that says how to admit null instead. `fix` rewrites it where the schema has a `type`, unless a `oneOf`, `not` or `if` around it could then refuse null.
- **Type names.** `type` must name a type the version has, and at 2.0 and from 3.1 may be a list of one or more of them without repeats. OAS 2.0 parameters, headers and `items` take fewer names (no `object`), and `file` only for a `formData` parameter, the root of a response's schema, and the root of a definition, which a response can reach through a `$ref`.
- **Parameters, headers and responses.** The fields each must have are checked in every position the object has: `name` and an `in` the version defines, `schema` or `content` and not both, one `content` entry, and a response's `description` before 3.2 (`""` is one). A parameter `style` its location does not take is an error from 3.2 and a warning before that, and a header `style` other than `simple` is an error at every 3.x version. A component is checked where it is declared, not at each `$ref` to it (parsing with `WithResolveRefs(true)` puts a copy at each). What the specification says SHALL be ignored, such as the fields beside a `$ref`, a header parameter named `Accept`, or the `requestBody` of a GET at 3.0, is not held to these rules or to the one for type names.
- **References.** Every local `$ref` is read as a JSON Pointer by `pathutil.ResolvePointer`, as written first and then percent-decoded, so `#/components/schemas/P%65t` resolves and a dangling reference is an error in every spelling.
- **Version gating.** A field the declared version does not define is an error: an OAS 3.2 field in a 3.0 or 3.1 document, `info.summary` in 3.0, a string `discriminator` in 3.x. Rules the specification dropped are gated the same way: a missing `responses` is an error at 2.0 and 3.0 and allowed from 3.1. An `additionalOperations` key must be an RFC 9110 token and must not name a fixed-field method in any case.
- **Names.** OAS 3.x component names must match `^[a-zA-Z0-9._-]+$`; OAS 2.0 `definitions` keys have no charset rule.
- **Runtime expressions.** A Link parameter or Callback key that begins `$request.` or `$response.`, or embeds `{$`, is held to the runtime expression grammar. A `$request.header`, `query` or `path` name must be declared by the operation that holds the callback or the link's response. A string such as `$5.00` is a constant and is not checked.
- **HTTP case rules.** Header names are compared ignoring case, through `internal/httputil`. In OAS 3.x, a header parameter named `Accept`, `Content-Type` or `Authorization`, which the specification says is ignored, is a warning. So is a `Content-Type` key, or two keys differing only in case, in a response or encoding `headers` map. Two header parameters whose names differ only in case are a duplicate-parameter error.
- **Duplicate operationIds.** The message names where the first one is (`Duplicate operationId 'getPet' (first seen at ...)`), and the first is chosen in a fixed order: paths sorted, then methods sorted, `paths` before `webhooks` before `components.pathItems`.

A constraint that cannot hold is valid JSON Schema, so it is a warning, not an error:

```yaml
type: string
minLength: 5
maxLength: 2     # warning: no string satisfies both
enum: [a, 1]     # warning: 1 can never match a string
```

`required` is not checked against `properties`, because `allOf`, `additionalProperties`, `patternProperties` and composition can each supply the name.

**Strict mode** (`WithStrictMode(true)`, `--strict`) adds two warnings: a numeric status code the HTTP RFCs do not define, and an operation with no 2XX or `default` response. It does not change which issues are errors. `WithIncludeWarnings(false)` (`--no-warnings`) drops warnings.

### 5.3 Usage

Validating a parsed document skips a second parse: about 25x faster on the small benchmark fixture (see [Performance Analysis](#17-performance-analysis)). Line and column numbers need the parser's source map passed through:

```go
parsed, err := parser.ParseWithOptions(
    parser.WithFilePath("api.yaml"),
    parser.WithSourceMap(true),
)
if err != nil {
    log.Fatal(err)
}
result, err := validator.ValidateWithOptions(
    validator.WithParsed(*parsed),
    validator.WithSourceMap(parsed.SourceMap),
)
if err != nil {
    log.Fatal(err)
}
for _, e := range result.Errors {
    fmt.Printf("%d:%d %s: %s\n", e.Line, e.Column, e.Path, e.Message)
}
```

From the CLI, structure validation during parsing (`--validate-structure`) is on by default, and `-s` adds line numbers:

```bash
oastools validate --strict -s openapi.yaml
oastools validate --format json openapi.yaml | jq '.Valid'
```

See the [validator deep dive](packages/validator.md) for the full list of checks by object.

---

## 6. Fixer Package

> **Links:** [pkg.go.dev](https://pkg.go.dev/github.com/erraggy/oastools/fixer) | [Deep Dive](packages/fixer.md)

The fixer repairs common defects that make a document fail validation, and records each repair as a `Fix` (type, path, before, after, and a line and column when a source map is given). It works on OAS 2.0 and every OAS 3.x version, and writes its output in the format it was given.

### 6.1 Fix Types

| Fix type | What it does | On by default |
|----------|--------------|---------------|
| `FixTypeMissingPathParameter` | Adds a parameter for a path template variable (`/users/{id}`) the operation never declares | yes |
| `FixTypePathParameterNotRequired` | Sets `required: true` on an `in: path` parameter that omits it, the only value every OAS version allows. A `$ref` is fixed in the definition it names, not at each use | yes |
| `FixTypeNullableReplaced` | In OAS 3.1 and later, writes `nullable: true` beside a `type` as `"null"` in that type. OAS 3.1 removed the keyword, so as written it has no effect | yes |
| `FixTypeRenamedGenericSchema` | Renames a schema whose name is illegal for the document's version (`Response[User]`) and rewrites the references to it | no |
| `FixTypePrunedUnusedSchema` | Removes schemas nothing outside the schema definitions reaches, directly or through other schemas | no |
| `FixTypePrunedEmptyPath` | Removes path items that hold no operation | no |
| `FixTypeEnumCSVExpanded` | Expands an enum written as one comma-separated string (`"1,2,3"`) into its values | no |
| `FixTypeDuplicateOperationId` | Renames a repeated `operationId`, across `paths`, `webhooks` (from OAS 3.1), `components.pathItems` and callbacks | no |
| `FixTypeStubMissingRef` | Creates an empty schema, a response with a description, or an empty request body, header, example, callback or (from OAS 3.1) path item for a local `$ref` that names nothing. A missing parameter, link or security scheme gets none | no |

`DefaultEnabledFixes()` returns the two path parameter fixes, each of which repairs a defect the specification leaves no room to interpret, and the `nullable` fix, which gives a removed keyword its OAS 3.1 spelling. The first two look at parameters alone, and the third walks the schemas of an OAS 3.1 or later document. The rest rename, remove, expand or invent content, so they are opt-in through `WithEnabledFixes`. An empty list enables every fix type. Each opt-in fix has a CLI flag (see the [CLI reference](cli-reference.md)).

### 6.2 What the Fixer Guarantees

**Schema renames follow the version's rule.** OAS 3.x restricts `components` keys to `^[a-zA-Z0-9._-]+$`, so any other character leads to a rename. OAS 2.0 sets no charset on `definitions` keys, so a name such as `pkg/Pet` is valid there and is left alone; under 2.0 only characters that break tooling (brackets, angle brackets, braces, a comma, a space, `|`, `\`, `^`, a backtick) lead to a rename. `charsetForVersion` makes that choice. The replacement is built by one of five strategies (`GenericNamingOf` turns `Response[User]` into `ResponseOfUser`; the others are listed in the deep dive).

**Every `$ref` spelling is followed.** Generators mix escaping conventions, for example percent-encoding brackets while leaving `/` raw. A rename looks the whole name up as written first, so a schema genuinely named `Foo%20Bar` still matches itself, and then reads the reference as a JSON Pointer, as written and percent-decoded, so `#/definitions/Paged%5BPet%5D` reaches `Paged[Pet]`. A reference that goes on past a schema, such as `#/components/schemas/User/properties/age`, is a use of `User`: a rename of `User` follows it, pruning keeps `User`, and no stub is made for it. Pruning keeps a schema that any reading of a reference finds.

**The input is not changed.** The fixer deep-copies the parsed document before working on it. `WithMutableInput(true)` skips that copy when the caller hands over a document it will not use again, for example when chaining fix passes. `Fixer.Fix`, which parses the file itself, works in place, except in a dry run.

**Problems no fix covers are recorded, not refused.** `FixResult.ParseErrors` holds the errors the parser reported that the fixes did not resolve, and `HasParseErrors()` says whether there are any. `ToParseResult()` carries those errors through, so `converter` and `joiner` will refuse the fixed document until they are resolved. The one parse fault the fixer refuses outright is a value of the wrong type, since the document does not hold that value and the output would be written without it.

**The list of fixes has a limit, and so has the fixed document.** `Fixes` holds the first 100,000 fixes and at most about 64 MiB of them, and `OmittedFixes` counts the rest, which are applied all the same (`WithMaxFixes`, `WithMaxFixBytes`). Those limits are on the list, not on the fixing. The document is limited apart from them: a run whose fixes would bring it past the larger of 64 MiB and 32 times its source is refused with an error matching `oaserrors.ErrResourceLimit` (`WithMaxOutputBytes`).

**Duplicate operationIds** are renamed by a template. The default `{operationId}{n}` gives `getUser`, `getUser2`, `getUser3`. Placeholders are `{operationId}`, `{method}`, `{path}`, `{tag}`, `{tags}` and `{n}`, each with optional modifiers such as `:pascal` or `:upper` (`WithOperationIdNamingConfig`, `--operationid-template`).

**Enums and type inference.** The CSV expansion applies only where the declared type is `integer` or `number` and not also `string` (a comma inside a string enum value is legitimate), and it reaches OAS 2.0 parameters, headers and `items` that declare `enum` on the object itself. `WithInferTypes(true)` gives an added path parameter `integer` for a name ending in `id`, `Id` or `ID`, `string` with format `uuid` for one containing `uuid` or `guid`, and `string` otherwise. Both are covered in the deep dive.

### 6.3 Limits

Dry run (`WithDryRun`, `--dry-run`) records what each pass would do without changing the document. It lists the fixes a real run makes, missing-reference stubs included, because the passes run in full on a copy the fixer keeps to itself, with `WithMutableInput(true)` too; `FixResult.Document` is then the document as given. That copy is what a preview costs.

### 6.4 Example

```go
parsed, err := parser.ParseWithOptions(parser.WithFilePath("api.yaml"))
if err != nil {
    log.Fatal(err)
}
result, err := fixer.FixWithOptions(
    fixer.WithParsed(*parsed),
    fixer.WithEnabledFixes(append(fixer.DefaultEnabledFixes(),
        fixer.FixTypeRenamedGenericSchema,
        fixer.FixTypePrunedUnusedSchema)...),
    fixer.WithGenericNaming(fixer.GenericNamingOf),
    fixer.WithMutableInput(true), // parsed is not used again
)
if err != nil {
    log.Fatal(err)
}
for _, fix := range result.Fixes {
    fmt.Printf("%s at %s\n", fix.Type, fix.Path)
}
if result.HasParseErrors() {
    fmt.Println("still has problems no fix covers")
}
```

The same from the command line:

```bash
oastools fix --fix-schema-names --generic-naming of --prune-schemas -o fixed.yaml api.yaml
```

See the [fixer deep dive](packages/fixer.md) for the naming strategies, stub configuration and chaining.

---

## 7. Converter Package

> **Links:** [pkg.go.dev](https://pkg.go.dev/github.com/erraggy/oastools/converter) | [Deep Dive](packages/converter.md)

The converter rewrites a document for another OAS version: OAS 2.0 to any of 3.0.0 through 3.2.1, any OAS 3.x to 2.0, and between OAS 3.x versions in either direction. It returns the converted document with a list of issues sorted by path, then message, each with a path, a message and a severity. The list holds the first 100,000 issues and at most about 64 MiB of text; `OmittedIssues` counts the rest, and the severity counts and `Success` speak of every issue found. Something the target version has to write out at each use can make a small document very large, so a conversion that comes to more than `MaxOutputBytes` is refused with an error that matches `oaserrors.ErrResourceLimit`. The default is the largest of 64 MiB, 32 times the source and 8 times the document as held in memory, the last being at most 768 times the source.

### 7.1 Reported Losses

The design rule is to report a loss and never approximate: where the target version cannot say what the source says, the converter reports it rather than writing something close. Severity says how much was lost:

| Severity | Meaning |
|----------|---------|
| Critical | Something the source says is not in the output |
| Warning | Carried with a change, or carried in a form the target version does not define |
| Info | A structural change that loses nothing (included by default; `WithIncludeInfo(false)` leaves these out) |

`Success` is true when there is no Critical issue, and `HasCriticalIssues()` says the same thing. `WithStrictMode(true)` (`--strict`) returns an error for any Critical issue or Warning, with the result still attached.

What OAS 2.0 cannot hold, reported as Critical when converting from OAS 3.x:

| Source feature | Why |
|----------------|-----|
| `webhooks`, `callbacks`, response `links` | No OAS 2.0 equivalent |
| `trace`, `query` and `additionalOperations` methods | OAS 2.0 defines neither TRACE, QUERY nor custom methods |
| `openIdConnect` and `mutualTLS` security schemes | OAS 2.0 has neither |
| an `apiKey` scheme in a cookie, or a parameter `in: cookie` | OAS 2.0 has no cookie location |
| an `http` scheme other than `basic` (for example `bearer`) | OAS 2.0 defines only `basic` |
| a security requirement naming one of those schemes, or any other name the output has no definition for | Kept as written, and reported at its own path at the root and on each operation; the output then fails validation, but removing the requirement would change what a server enforces |
| an OAS 3.2 security requirement naming a scheme by a URI outside the declared schemes | Kept as written, since OAS 2.0 names a scheme only by its key; a URI naming a scheme the output defines is written as that scheme's name, as Info |
| a security scheme `$ref` that names nothing, names something outside the document's security schemes or leads into a loop | OAS 2.0 cannot hold a reference there; a `$ref` that can be followed is written as a copy of its scheme, as Info |

Not reported: `oneOf`, `anyOf` and `not` in a body or component schema are written into the 2.0 output as they are, though OAS 2.0 does not define them.

A local `$ref` is kept pointing at the same object when the conversion moves or renames it (a schema under `#/definitions` becomes one under `#/components/schemas`, a reference into a tuple position or a response schema follows it). A reference whose target the output does not hold is Critical.

### 7.2 What a Conversion Carries

**Servers.** Converting to OAS 2.0, the first server gives `host` and `basePath` with each variable at its `default`, and servers differing only by scheme become `schemes`. The whole server list is always kept under `x-servers`, and what the three fields cannot say (another host, another path, a variable with no default) is a Warning. Converting back to OAS 3.x reads `x-servers` on the document, a path item and an operation as their `servers`, so a round trip keeps where the API is served.

**Array serialization.** OAS 2.0 joins an array by `collectionFormat`, which defaults to `csv`. An OAS 3.x query parameter or form field defaults to `style: form` with `explode: true`, one value per element. The converter maps the two in both directions, on parameters, response headers and form fields (to and from the Encoding Object), and writes the fields that keep the joining when the source wrote none:

```yaml
# OAS 2.0 source            # OAS 3.0 output
- name: ids                 - name: ids
  in: query                   in: query
  type: array                 style: form
  items: {type: string}       explode: false
                              schema: {type: array, items: {type: string}}
```

What the target cannot express is reported: `tsv`, a delimiter on a path parameter or header, a nested array, and the styles OAS 2.0 lacks.

**Component names.** OAS 2.0 sets no charset on `definitions`, `parameters`, `responses` and `securityDefinitions` keys, while OAS 3.x requires `^[a-zA-Z0-9._-]+$`. Converting 2.0 to 3.x renames each name that fails, with a Warning each, and follows every way the name is reached: a `$ref` (keeping any pointer after the name), a security requirement key, and a discriminator value that relied on the schema name, which gains an explicit `mapping` entry.

**`nullable`.** Converting an OAS 3.0 source to 3.1 or later replaces `nullable: true` beside a `type` with `"null"` in that type, and drops it where there is no type, since it had no effect there; each rewrite is Info. `nullable` means something only in OAS 3.0, so one found in a 3.1 source is left alone from 3.1 up, and dropped going to 3.0 or 2.0. Going to 3.0 that is a Warning, since 3.0 has the keyword and whoever wrote it may expect null to be accepted, or Info where the schema's own keywords admit null without it; one in a 2.0 source, which has no such keyword either, is dropped going to 3.0 in the same way. Going to 2.0, which has no such keyword, it is Info.

**Types at OAS 3.0.** OAS 3.0 takes one name in `type` and has no `"null"`. Going there, `type: [T, "null"]` becomes `type: T` with `nullable: true`, a list of several types becomes an `anyOf` of one schema for each, and `type: "null"` becomes `enum: [null]`. The null member of an `anyOf` or `oneOf` becomes `nullable: true` on a member that has a `type`, since 3.0 applies the keyword nowhere else, and stays as `enum: [null]` where no member can take it, as beside a `$ref`. An array written this way gets `items: {}` where it had no `items`, since 3.0 requires one. A null that a `const` refuses is removed from beside other types or members with no `nullable: true` written, since 3.0 has no `const`; alone it becomes `enum: [null]` all the same, and under a `oneOf` with a member not known to refuse null it is written as without the `const`, since the two together refuse null. Each is Info, and the output accepts the values the source did to a reader that applies the `const` it keeps, but for arrays an `unevaluatedItems` refused: beside `items: {}` it refuses nothing, which is a Warning. A list that is empty or holds anything but strings is left as written, with a Warning.

**Keywords OAS 2.0 lacks.** OAS 2.0 documents say `nullable`, `writeOnly`, `deprecated` and a parameter's `example` with `x-nullable`, `x-write-only`, `x-deprecated` and `x-example`. Converting to OAS 3.x turns each into the target's keyword, and converting to OAS 2.0 writes it back, under the names the builder writes at 2.0, so what the builder writes at 2.0 converts to what it writes at 3.x and back. `x-nullable` beside an `allOf` becomes the builder's `anyOf` of the schema and null, through the same function. Beside a bare `$ref`, which OAS 2.0 ignores, the extensions are left as written with a Warning unless `WithApplyExtensionsBesideRef(true)` (`--apply-extensions-beside-ref`) asks for the go-swagger reading, where they apply. Each change is Info; a value that is not a boolean, or an extension that contradicts its keyword, is left as written with a Warning, as is one of these extensions in a 3.x source, where it means nothing but OAS 2.0 would read it as a keyword.

**Keywords beside a `$ref`.** OAS 2.0 and 3.0 ignore every keyword beside a `$ref`, and OAS 3.1 applies them. A keyword that can refuse a value, and `readOnly`, `writeOnly` and `deprecated`, is dropped, with a Warning at its own path, wherever the output would apply it, so the converted document accepts what the source did; annotations such as `description` are kept. From OAS 3.1 or later to 3.0 or 2.0, the `$ref` moves into an `allOf` with Info, so such a keyword keeps applying, as do `readOnly`, `writeOnly` and `deprecated`.

**Between OAS 3.x versions.** Every schema is converted for the target: `exclusiveMinimum` and `exclusiveMaximum` between the 3.0 boolean form and the 3.1 number form, and tuples between `items` arrays and `prefixItems`. When the target is below 3.2, the OAS 3.2 fields the source uses are left in the output and reported as Warnings, so a 3.2 to 3.0 conversion can return a document its declared version does not define:

```text
'<field>' is OAS 3.2+ only and has no equivalent in OAS 3.0.3
```

Info fields the target lacks (`info.summary`, `license.identifier` below 3.1) are removed from the output with a Warning. A source without `paths` gains an empty one when the target is 3.0. Validate the result against the target version before using it.

**Operations with no responses.** OAS 2.0 and 3.0 require `responses` on an operation, and OAS 3.1 made it optional. Converting from 3.1 or later to 3.0 or 2.0 gives each operation without it a `default` response described as `No response is documented`, with a Warning at the operation's path. That says more than the source did: `default` covers every status code, and in OAS 2.0 a response with no `schema` says that no content is returned. A conversion back to 3.1 does not remove it, and by way of 2.0 it can gain the media types of other operations. A Responses Object with no response in it is invalid in every version: under `paths` and `webhooks` it stops the conversion as a parse error, and elsewhere it is given the `default` response too. An operation under an `x-` key of a Callback Object is part of an extension, and gains no response.

**Keys the source version does not define.** A key the parser has no field for is carried, unless the object it becomes has a field of that name (a root `securityDefinitions` in a 3.x source going to 2.0). Then it is left out with a Warning.

**Copies, not shared objects.** What the converter builds is a copy: Info, tags, external docs, security requirements, response headers, OAuth scope maps, extensions and schema values such as `default` and `enum`, so a write to the converted document does not reach the source. Between OAS 3.x versions the whole document is deep-copied. The one exception is a conversion to the source's own version, which returns the source document itself, with an Info issue.

**Parse errors are refused.** `ConvertParsed`, which every entry point reaches (`Convert` from a file, `WithParsed`, `ConvertWithOptions`), returns an error for a `ParseResult` that carries any parse error.

**Overlays.** `WithPreConversionOverlay(File)` applies an [overlay](#9-overlay-package) to the source and `WithPostConversionOverlay(File)` to the result. A post-conversion overlay leaves `ConversionResult.Document` as a `map[string]any`, not a typed document; `overlay.ReparseDocument` turns it back.

### 7.3 Example

```go
result, err := converter.ConvertWithOptions(
    converter.WithFilePath("openapi.yaml"),
    converter.WithTargetVersion("2.0"),
)
if err != nil {
    log.Fatal(err) // includes a source the parser reported errors for
}
for _, issue := range result.Issues {
    fmt.Printf("[%s] %s: %s\n", issue.Severity, issue.Path, issue.Message)
}
if result.HasCriticalIssues() {
    log.Fatal("the OAS 2.0 document leaves out something the source says")
}
```

```bash
oastools convert --strict -t 3.1.0 -o openapi.yaml swagger.yaml
```

See the [converter deep dive](packages/converter.md) for every mapping and the full list of reported losses.

---

## 8. Joiner Package

> **Links:** [pkg.go.dev](https://pkg.go.dev/github.com/erraggy/oastools/joiner) | [Deep Dive](packages/joiner.md)

The joiner merges several documents into one: OAS 2.0 with OAS 2.0, or any mix of OAS 3.x versions. The result takes its version, format and `info` from the first document. Name collisions in paths, schemas and other components are settled by a strategy per section, and every reference to something renamed is rewritten.

### 8.1 Collision Strategies

| Strategy | Behavior |
|----------|----------|
| `StrategyFailOnCollision` (`fail`) | Refuse the join. Default for paths |
| `StrategyFailOnPaths` (`fail-on-paths`) | Refuse a collision in `paths` or `webhooks`; elsewhere keep the first |
| `StrategyAcceptLeft` (`accept-left`) | Keep the first document's value. Default for schemas, other components and extensions |
| `StrategyAcceptRight` (`accept-right`) | Keep the last document's value |
| `StrategyRenameLeft`, `StrategyRenameRight` (`rename-left`, `rename-right`) | Schemas: keep both, give the earlier (left) or later (right) one a name from `RenameTemplate` (`{{.Name}}_{{.Source}}` by default) |
| `StrategyDeduplicateEquivalent` (`deduplicate`) | Schemas: keep one when both compare equal under `EquivalenceMode` `shallow` or `deep`, fail otherwise. With the default mode `none` every collision fails |
| `StrategyDeduplicateOrRename` (`deduplicate-or-rename`) | Schemas: keep one name for schemas that are interchangeable, rename the rest. Never fails |

These are the values `DefaultConfig()` sets (paths `fail`, schemas, components and extensions `accept-left`), along with `MergeArrays` and `DeduplicateTags` both true. Always start from `DefaultConfig()`: a zero `JoinerConfig` falls back to `fail` for paths, schemas and other components, and to `accept-left` for extensions. `StrategyDeduplicateOrRename` works out every rename first, then merges two schemas only if they are still equal once every `$ref` has been rewritten for those renames.

When a strategy refuses paths, every refused path in every document is reported at once in a `CollisionsError`, document by document and in path order; a single one is a `CollisionError`, which `errors.As` finds in either case. A webhook collision is reported on its own, as a `CollisionError`.

### 8.2 What a Join Preserves

**Each operation stays at the URL its document serves it at.** A path key is the end of a URL, so the joiner compares whole URLs, not keys. Where the documents differ in where they are served, each document's paths are rewritten before the merge to say where it is served: an OAS 2.0 `basePath` or a shared OAS 3.x server path is folded into its path keys, OAS 3.x servers move onto each path item, and OAS 2.0 schemes move onto each operation. Two OAS 2.0 documents naming different hosts are refused, since OAS 2.0 has one host for every path. A join is refused too when stating where each document is served on every path would add over 64 MiB for all of them together, or over 32 times the size of their sources when that is more (512 MiB in place of 64 when a document has no `SourceSize`, such as one built in Go). An OAS 2.0 `x-servers` list (where `convert` keeps 3.x servers) moves with a folded key or is dropped with a warning.

```yaml
# users.yaml: basePath /v1, paths /pets
# store.yaml: basePath /v2, paths /pets
# joined: no basePath, paths /v1/pets and /v2/pets, no collision
```

**References follow renames.** A rename rewrites every `$ref` to the old name, including those under OAS 3.2 `query` operations, `additionalOperations` and `components.mediaTypes`.

**Root and components extensions** are merged key by key. Equal values are not a collision; differing values follow `ExtensionStrategy` (`accept-left`, `accept-right` or `fail`). An OAS 3.2 `$self` is taken from the first document, and a later document whose `$self` differs, or whose relative references would resolve against the joined `$self` instead of its own location, gets a warning. A key on the root or on `components` that the specification does not define and that does not begin with `x-` is not carried, and a warning names it (`WarnUnrecognizedKeysDropped`).

**Version and presence.** The joined document declares the first document's version and leaves out what that version does not define (`webhooks` and `jsonSchemaDialect` below 3.1, `$self` below 3.2), with a `WarnFieldNotInVersion` warning per document and field. The `$self` of a later OAS 3.2 document is reported by a `WarnSelfDropped` warning instead. `components.pathItems` and `components.mediaTypes` are kept whatever the version, so a `$ref` to them still resolves, and reported (`WarnFieldBeyondVersion`). `components` is written only when a document wrote one.

**Arrays.** With `MergeArrays`, root `security` (and OAS 2.0 `consumes` and `produces`) are merged, and an entry the list already holds is not added again. Root `servers` are not: a list at the root applies to every path, so documents served at different places keep their servers on their own path items. Tags are deduplicated by name.

**Inputs are not changed.** Anything whose references change is copied before it is rewritten. Entries the join does not rewrite are shared with the input they came from, so edit the result in place only when the inputs are no longer in use. External `$ref` values are kept as written and not resolved.

**Parse errors are refused**, as in the converter: `JoinParsed` returns an error when any input's `ParseResult` carries errors.

### 8.3 Semantic Deduplication

`WithSemanticDeduplication(true)` consolidates equivalent schemas that never collided because their names differ. Equivalence compares shapes, so a name's meaning has to be protected separately:

```yaml
Shipment:
  properties:
    from: {$ref: '#/components/schemas/OriginAddress'}
    to:   {$ref: '#/components/schemas/DestinationAddress'}
OriginAddress:      {properties: {street: ..., city: ...}}
DestinationAddress: {properties: {street: ..., city: ...}}
```

Merging the two addresses would give a document that validates and says a shipment's origin is its destination. A schema that refers to two equivalent schemas, at any depth, therefore keeps both: `Shipment` refers to both addresses, so `OriginAddress` and `DestinationAddress` stay separate. An equivalent schema that `Shipment` does not refer to is still merged with one of them.

Each group of equivalent schemas keeps one name. A name a document wrote beats a name a rename made. In the default mode a tie goes to alphabetical order, the ranking `StrategyDeduplicateOrRename` uses too; in `DeduplicationModePointer` it goes to the earlier document, then alphabetical order. A rename never takes a name that any source declares, including a document merged later.

`WithDeduplicationMode` chooses what happens to the other names: `DeduplicationModeRemove` (the default) deletes them and repoints their references, and `DeduplicationModePointer` keeps each as a bare `$ref` to the survivor so every published name still resolves. `WithDeduplicationScope(DeduplicationScopeGeneratedOnly)` folds only generated names.

### 8.4 Collision Handlers, Renaming Context and Overlays

A `CollisionHandler` (`WithCollisionHandler`, or `WithCollisionHandlerFor` for chosen collision types) sees both values, their sources and locations, and the strategy that would apply, and returns a resolution: continue with the strategy, accept left or right, rename, deduplicate, fail, or a custom merged value. `WithOperationContext(true)` gives a rename template the operation that uses the schema being renamed, read from the document that declared that schema (path, method, `operationId`, tags, usage), for names such as `CreateUserRequest`.

`WithPreJoinOverlayFile` applies an [overlay](#9-overlay-package) to every input before the merge (`WithSpecOverlayFile` to one input), and `WithPostJoinOverlayFile` to the merged result, which leaves `JoinResult.Document` as a `map[string]any` (`overlay.ReparseDocument` turns it back). An overlay action that is skipped is reported as a `WarnOverlayAction` warning.

### 8.5 Example

`JoinParsed` with documents already parsed is 54x faster than joining from files on the small benchmark fixture ([Performance](#17-performance-analysis)).

```go
result, err := joiner.JoinWithOptions(
    joiner.WithFilePaths("users.yaml", "orders.yaml", "billing.yaml"),
    joiner.WithSchemaStrategy(joiner.StrategyDeduplicateOrRename),
    joiner.WithSemanticDeduplication(true),
)
var collision *joiner.CollisionError
if errors.As(err, &collision) {
    log.Fatalf("%s %q: %s vs %s", collision.Section, collision.Key,
        collision.FirstFile, collision.SecondFile)
}
if err != nil {
    log.Fatal(err)
}
for _, w := range result.StructuredWarnings {
    fmt.Println(w)
}
```

```bash
oastools join --schema-strategy deduplicate-or-rename --semantic-dedup -o merged.yaml users.yaml orders.yaml
```

See the [joiner deep dive](packages/joiner.md) for where paths are served, the survivor rules, rename templates and collision handlers.

---

## 9. Overlay Package

> **Links:** [pkg.go.dev](https://pkg.go.dev/github.com/erraggy/oastools/overlay) | [Deep Dive](packages/overlay.md)

The overlay package applies documents written to the [OpenAPI Overlay Specification 1.0.0](https://spec.openapis.org/overlay/v1.0.0.html): an ordered list of actions, each selecting nodes with a JSONPath expression and updating or removing them. It is used on its own and by the converter and joiner for overlays before and after their work.

```yaml
overlay: 1.0.0
info:
  title: Production configuration
  version: 1.0.0
actions:
  - target: $.info
    update:
      x-environment: production
  - target: $.paths[?@.x-internal == true]
    remove: true
```

### 9.1 Actions

An `update` on an object is merged into it recursively: keys in the update replace or add, nested objects merge. An `update` on an array appends the update value as one element, and on a scalar replaces it. A `remove: true` deletes each match from its parent, splicing array elements out. When an action gives both, `remove` wins.

Two properties hold for every application:

- **A value placed in the document is copied** (`deepCopyValue`) at every placement. A shared map would become a cycle once a later action edits it, and a cycle ends the process with a stack overflow Go cannot recover from.
- **Matches are found before anything changes.** `jsonpath.Modify` collects the matched containers first and handles descendants before ancestors, so an update that adds nodes does not match its own additions.

The source document is not changed: the applier works on a copy, which it holds as a `map[string]any`. `ApplyResult.Document` is that map. `ReparseDocument` turns it back into a typed `parser.ParseResult` for other packages; `ToParseResult()` passes the map along as it is, with an empty version and a warning saying so.

An action whose target matches nothing is skipped with a `WarnNoMatch` warning; an action that fails is skipped with `WarnActionError`. `WithStrictTargets(true)` (`--strict`) makes either an error. A null in an update (a key written with no value) that meets an object or a list leaves it as it is, with a `WarnNullKeepsTarget` warning that stays a warning under `--strict`. A document with a wrong-typed value is refused, since the output would be written without it. So is a YAML document holding `.nan`, `.inf` or `-.inf`: it has no JSON form, and JSON is the form the actions are applied to.

### 9.2 Checking an Overlay Before Applying It

`Validate` reports missing required fields (`overlay`, `info.title`, `info.version`, `actions`), an overlay version other than 1.0.0, a target that is not valid JSONPath, and an action with neither `update` nor `remove`. An overlay file that repeats a key in one mapping is refused when read, naming the first repeats. The keys of an update are read as the text written (`404:` is `"404"`), and an update holding a null key with no spelling is refused when read. `DryRunWithOptions` (`--dry-run`) evaluates every target without changing anything and returns a `ProposedChange` per action: the operation (`update`, `replace`, `append` or `remove`, judged from the first match) and the match count.

### 9.3 JSONPath Support

`internal/jsonpath` implements the subset of [RFC 9535](https://datatracker.ietf.org/doc/html/rfc9535) that overlays commonly need.

| Supported | Example |
|-----------|---------|
| Root, child by name | `$.info.title` |
| Child by quoted name (any characters) | `$.paths['/users']` |
| Wildcard | `$.paths.*`, `$.paths[*]` |
| Array index, negative from the end | `$.servers[0]`, `$.tags[-1]` |
| Recursive descent | `$..description`, `$..*` |
| Filter comparing one member to a literal | `$.paths.*[?@.deprecated == true]` |
| Filter on whether a member is there | `[?@.x-internal]`, `[?!@.x-internal]` |
| Filter conditions joined by `&&` or <code>&#124;&#124;</code> | `[?@.a == 1 && @.b != 'x']` |

A filter compares `@.name` (one member, of letters, digits, `_` and `-`) with `==`, `!=`, `<`, `<=`, `>` or `>=` against a string, a number, `true`, `false` or `null`. An absent member equals no value, `null` included, so `!=` is true of it. `@.name` by itself asks whether the member is there, whatever its value, and `!@.name` whether it is not. `&&` binds tighter than `||`, and parentheses group conditions. A filter is applied to the children of the node before it, so `$.paths.*[?@.deprecated == true]` selects operations. The applier works from the typed document, so a value that document does not write (an explicit `deprecated: false`) is absent to a filter.

Not supported: slices (`[0:3]`), unions (`['a','b']`, `[0,1]`), negation of a group (`!(...)`), nested members in a filter (`@.a.b`), and functions (`length()`, `count()`, `match()`, `search()`, `value()`). A bracketed name is a literal key, not a pattern:

```yaml
- target: $.paths['/internal/*']   # matches only a path written as "/internal/*"
  remove: true
```

### 9.4 Example

```go
preview, err := overlay.DryRunWithOptions(
    overlay.WithSpecFilePath("openapi.yaml"),
    overlay.WithOverlayFilePath("changes.yaml"),
)
if err != nil {
    log.Fatal(err)
}
for _, c := range preview.Changes {
    fmt.Printf("would %s %d node(s) at %s\n",
        c.Operation, c.MatchCount, c.Target)
}
for _, w := range preview.StructuredWarnings {
    fmt.Println(w) // a target that matches nothing
}
```

```bash
oastools overlay apply --strict -s openapi.yaml -o production.yaml changes.yaml
```

See the [overlay deep dive](packages/overlay.md) for update semantics in detail and the warning categories.

---

## 10. Differ Package

> **Links:** [pkg.go.dev](https://pkg.go.dev/github.com/erraggy/oastools/differ) | [Deep Dive](packages/differ.md)

The differ package compares two OpenAPI documents and lists what changed. In breaking mode it also grades each change by what it does to an existing client, so it can gate a release: `oastools diff --breaking` exits with status 1 when it finds a breaking change.

### 10.1 Modes and Severity

`ModeSimple` lists the differences. `ModeBreaking` also gives each change a severity. Critical and Error count as breaking.

| Severity | Examples |
|----------|----------|
| Critical | An endpoint removed |
| Error | An operation, success response, parameter (optional or required) or component schema removed; a required parameter or request body added; `string` changed to `integer`; a request schema that accepts less (an enum value removed, a maximum lowered, an entry added to `required`); a response schema that accepts more (an enum value added, a maximum raised) |
| Warning | An operation deprecated; an error response added; a maximum raised in a request, or lowered in a response |
| Info | An endpoint, operation or optional parameter added; an enum value added in a request, or removed in a response; a documentation or extension change |

Whether a schema change is an Error depends on whether a client sends the value or receives it. A shared component is graded by every place that uses it. The deep dive lists [every rule](packages/differ.md#how-a-schema-change-is-graded).

Each change also carries one of ten categories (`CategoryEndpoint`, `CategoryOperation`, `CategoryParameter`, `CategoryRequestBody`, `CategoryResponse`, `CategorySchema`, `CategorySecurity`, `CategoryServer`, `CategoryInfo`, `CategoryExtension`). `DiffResult.Changes` is sorted by path, then type, category and message, so the same pair of documents always gives the same list.

`Change.Severity` is set only in breaking mode. In simple mode it holds the zero value, which is `SeverityError`, so read severity only from a breaking diff. The [breaking changes guide](breaking-changes.md) lists more cases and what is not reported.

### 10.2 What Is Compared

- **References.** A `$ref` is followed, not compared as text. If both documents refer to the same component, the component is compared once, where it is declared. If they refer to different components, or only one side uses a `$ref`, the two schemas the references stand for are compared.
- **Parameters.** Each operation is compared on the parameters it takes: the Path Item's merged with its own, each `$ref` followed (`paramutil.Resolver.Effective`).
- **Schemas.** Type, format, `enum` and `const` (read as an enum of one value), the numeric, string, array and object bounds, entries of `required`, `nullable`, `readOnly`, `writeOnly`, `deprecated`, `patternProperties` and `$defs` by name, and the boolean schemas (`false` accepts nothing; rewriting `true` as `{}` reports nothing). The order of `allOf`, `anyOf` and `oneOf` is ignored for entries naming one component.
- **OAS 2.0 tuple-form `items`** (`items` written as a list, one schema per position) are compared position by position. An added or removed position is graded by what the other document asks of an element there.
- **HTTP names.** Header names and media type keys are compared the way HTTP compares them (`internal/httputil`), so respelling `X-Rate-Limit` as `x-rate-limit` is not reported as a removal and an addition.
- **Undefined keys.** Every key an object holds that the specification does not define is diffed, an `x-` extension or not, on the document, Info, Server, Path Item, Operation, Parameter, Request Body, Responses, Response, Header, Link, Media Type, Schema, Security Scheme, Tag and Components objects. These changes are `CategoryExtension` and Info severity by default.

### 10.3 Custom Breaking Rules

`BreakingRulesConfig` (passed with `WithBreakingRules`, or set on `Differ.BreakingRules`) lets an organization override the severity of a change or ignore it. `DefaultRules()`, `StrictRules()` and `LenientRules()` are starting points. Only some fields take effect: each group's `Added` and `Removed`, `Operation.OperationIDModified` and `Extension.Modified`. The other fields match no change, and `go doc ./differ.BreakingRulesConfig` says so.

### 10.4 Limits

- A parse result holding a value of the wrong type is refused (`ParseResult.InvalidTypeError()`), since a change to the missing value would not be reported. Diffing from file paths refuses any parse error.
- Not compared: the exclusive bounds, `minContains`, `maxContains`, `dependentRequired`, `discriminator`, OAS 3.x media type examples, and keys on Contact, License, External Docs, Server Variable, Items, Example, Encoding, XML and OAuth flow objects.
- Only a `$ref` to a component of the same document is followed. A `$ref` to another document, a pointer into a component or an anchor is compared as a string, and a changed one is an Error, or a Warning in a Link Object.
- Between OAS 2.0 and 3.x, schemas both documents declare under one name are compared; shared responses are not.
- From OAS 3.1, a keyword written next to a `$ref` applies on top of the target. The differ does not merge them for the comparison, so these two are reported as different:

```yaml
# v1 (OAS 3.1), where Name is {type: string}
nickname: {$ref: '#/components/schemas/Name', maxLength: 20}
# v2
nickname: {type: string, maxLength: 20}
```

The two mean the same, but the change is reported and graded Error.

### 10.5 Example

```go
result, err := differ.DiffWithOptions(
    differ.WithSourceParsed(*v1),
    differ.WithTargetParsed(*v2),
    differ.WithMode(differ.ModeBreaking),
    differ.WithBreakingRules(&differ.BreakingRulesConfig{
        Server: &differ.ServerRules{Removed: &differ.BreakingChangeRule{Ignore: true}},
    }),
)
if err != nil {
    log.Fatal(err)
}
for _, c := range result.Changes {
    if c.Severity == differ.SeverityCritical || c.Severity == differ.SeverityError {
        fmt.Println(c.String())
    }
}
```

Diffing two documents already parsed is 28x faster than diffing from files (14.6 μs against 415 μs on the small benchmark fixture; see [Performance Analysis](#17-performance-analysis)). `DiffResult.ToParseResult()` returns the target document, with the changes as warnings, for a pipeline that goes on to validate or publish it. From the command line: `oastools diff --breaking --format json api-v1.yaml api-v2.yaml`.

---

## 11. Generator Package

> **Links:** [pkg.go.dev](https://pkg.go.dev/github.com/erraggy/oastools/generator) | [Deep Dive](packages/generator.md)

The generator package writes Go source from an OAS 2.0 or 3.x document: a type for each schema, an HTTP client, and a server interface with optional router, validation middleware, request binder and typed responses. The output uses `net/http`; the server-side pieces call [httpvalidator](#13-http-validator-package) at run time.

### 11.1 What Is Generated

| File | Generated with | Contents |
|------|----------------|----------|
| `types.go` | always | One Go type per schema |
| `client.go` | `-client` | `Client`, `NewClient(baseURL, ...ClientOption)`, one method per operation (path parameters as arguments, query parameters in a params struct), `APIError` |
| `security_helpers.go` | `-client` (unless `-no-security`) | One `ClientOption` per security scheme, named after it: `With{Name}APIKey`, `With{Name}APIKeyQuery`, `With{Name}APIKeyCookie`, `With{Name}BasicAuth`, `With{Name}BearerToken`, `With{Name}OAuth2Token`, `With{Name}Token` (OpenID Connect), `With{Name}HTTPAuth` (another HTTP scheme) |
| `oauth2_<scheme>.go` | `-oauth2-flows` | A client per OAuth2 scheme for its flows, plus `GeneratePKCEChallenge() (*PKCEChallenge, error)`, `GetAuthorizationURLWithPKCE(state, pkce)`, `ExchangeCodeWithPKCE(ctx, code, codeVerifier)` and `RefreshToken` |
| `credentials.go` | `-credential-mgmt` | `CredentialProvider`, `NewMemoryCredentialProvider()` (filled with `Set(name, value)`), `NewEnvCredentialProvider(prefix)`, `NewCredentialChain(...)`, `WithCredentialProvider(provider, credentialName)` |
| `oidc_discovery.go` | `-oidc-discovery` | `NewOIDCDiscoveryClient(discoveryURL, ...)` and `GetConfiguration(ctx)` |
| `security_enforce.go` | `-security-enforce` | `SecurityValidator`, which checks that a scheme an operation lists is configured with the scopes it needs |
| `server.go` | `-server` | `ServerInterface` with one method per operation, a request struct per operation, `UnimplementedServer` |
| `server_router.go` | `-server-router` | `NewServerRouter` (`stdlib`) or `NewChiRouter` (`chi`), dispatching requests to a `ServerInterface` and serving each path under the base path the document declares |
| `server_middleware.go`, `server_binder.go`, `server_responses.go`, `server_stubs.go` | `-server-middleware`, `-server-binder`, `-server-responses`, `-server-stubs` | Validation middleware, binding of a validated request into its request struct, a typed response per operation, and a stub server for tests |
| `README.md` | `-client`, unless `-no-readme` | What was generated and how to use it |

`{Name}` is the scheme's name in Go type case: a scheme named `headerKey` gives `WithHeaderKeyAPIKey`. The security, OAuth 2.0, credential and OpenID Connect files are generated only with `-client`. `-server-all` turns on the router (`stdlib`), middleware, binder, responses and stubs. Large APIs can be split across files by tag, by path prefix, or into chunks of operations, when the document's lines, types or operations are over a limit (`WithSplitByTag`, `WithMaxLinesPerFile` and related options); whichever way they are split, every operation of a path under `paths` whose method the document's OAS version defines is generated or named in a warning. The CLI requires `-o` for the output directory.

### 11.2 Type Mapping

| Schema | Go type |
|--------|---------|
| `string` | `string`; `date-time` gives `time.Time`, `byte` and `binary` give `[]byte` |
| `integer` | `int64`; `int32` gives `int32` |
| `number` | `float64`; `float` gives `float32` |
| `boolean` | `bool` |
| `array` | `[]T` |
| Named object schema | `struct` |
| Inline object | `map[string]T` from `additionalProperties`, else `map[string]any` |
| Named string `enum` | A named string type with one constant per value |
| Named `allOf` | A struct embedding each referenced type, plus the inline properties |
| Named `oneOf` or `anyOf` | A struct with one pointer field per alternative; `MarshalJSON` writes the alternative that is set, and a `discriminator` adds an `UnmarshalJSON` that picks one by its value: by `mapping`, schema name, `defaultMapping` (3.2) or the `enum` or `const` of one alternative |
| OAS 2.0 tuple-form `items` | A struct with a field per position (`Item0`, `Item1`, ...) and a `Rest` field unless `additionalItems: false`, marshalled as a JSON array |

Optional fields are pointers unless `-no-pointers` is given; slices and maps are never wrapped.

### 11.3 Design Decisions

- **Spec text cannot become code.** Every string from the document that reaches generated Go goes through `quote` (a Go string literal), `tagLiteral` (a struct tag) or `oneLine` (a `//` comment). A test plants a hostile value (a backtick, a quote and a newline followed by a declaration) at one site of the document at a time, generates, and parses every output file with `go/parser`.
- **A name `encoding/json` cannot carry is refused, not sanitized.** A property, query parameter (when a client is generated) or discriminator name becomes a `json` tag, and `encoding/json` silently sends a field under its Go name when it rejects the tag. Renaming would change the wire name, so the document is refused.
- **What an operation takes has one source.** Parameters come from `paramutil.Resolver.Effective`: the Path Item's merged with the operation's, each `$ref` followed. A parameter declared on the Path Item or through `$ref` reaches the client method and the server request struct. A `$ref` that cannot be followed is left out and reported as a warning.
- **One media type by a fixed rank.** Where a request body or response offers several media types, the generator picks `application/json`, then a `+json` type, then the rest by name, never Go's map order, so the same document gives the same code.
- **Refusals.** `GenerateParsed` refuses a parse result holding a value of the wrong type or any other parse error.

### 11.4 Limits

Nothing is generated from the operations under `webhooks` or in an operation's `callbacks`, with no warning. An OAS 3.2 custom method is not generated either:

```yaml
paths:
  /cache/{key}:
    query:                     # generated: client.QueryKey
      operationId: queryKey
    additionalOperations:
      PURGE:                   # skipped with a warning
        operationId: purgeKey
```

The fixed-field methods, `query` included, get client and server methods; an operation under `additionalOperations` gets neither, and a warning names it (`paths./cache/{key}.additionalOperations.PURGE`).

### 11.5 Example

Generated with `oastools generate -client -p api -o ./api openapi.yaml` from a document whose `GET /pets/{petId}` takes `petId` from its Path Item and `limit` through a `$ref`, and whose API key scheme is named `headerKey`:

```go
client, err := api.NewClient("https://api.example.com",
    api.WithHeaderKeyAPIKey(os.Getenv("SHOP_KEY")),
)
if err != nil {
    log.Fatal(err)
}
limit := int32(10)
pet, err := client.GetPet(ctx, 42, &api.GetPetParams{Limit: &limit})
```

From Go, the same output comes from `generator.GenerateWithOptions` with `WithFilePath`, `WithPackageName` and `WithClient(true)`; `GenerateResult.Files` holds each file's name and content.

---

## 12. Builder Package

> **Links:** [pkg.go.dev](https://pkg.go.dev/github.com/erraggy/oastools/builder) | [Deep Dive](packages/builder.md)

The builder package constructs an OpenAPI document in Go, with schemas generated from Go types by reflection. It writes OAS 2.0 (`BuildOAS2`) or 3.x (`BuildOAS3`), and `FromDocument` and `FromOAS2Document` start from an existing document, adding to a copy of it (or, with `WithOwnedDocument(true)`, working on the document itself). `ServerBuilder` extends it into a runnable HTTP server.

### 12.1 Schemas from Go Types

| Go type | Schema |
|---------|--------|
| `string` | `string` |
| `int`, `int8` to `int32`, `uint`, `uint8` to `uint32` | `integer`, format `int32` |
| `int64`, `uint64`, `time.Duration` | `integer`, format `int64` |
| `float32`, `float64` | `number`, format `float`, `double` |
| `bool` | `boolean` |
| `[]T`, `[N]T` | `array` with `items` from `T` |
| `map[K]V` | `object` with `additionalProperties` from `V` |
| Named struct | A component schema, used through `$ref` |
| Anonymous struct | An object schema written inline at each use |
| `time.Time` | `string`, format `date-time` |
| `*T` | `T`, also admitting null; a pointer to a named struct is a bare `$ref` |
| `any` | `{}` (anything) |

A field is required when it is not a pointer and its `json` tag has no `omitempty`; `oas:"required=false"` or `oas:"required=true"` overrides that. The `oas` tag sets `description`, `format`, `enum` (values separated by `|`), bounds, `pattern`, `readOnly`, `writeOnly`, `deprecated`, `example`, `default`, `title` and `nullable`. A tag value that cannot be read as what its key takes (a number, a count, `true` or `false`, a value of the field's type) fails the build; it is never coerced or skipped. A `time.Duration` field also takes values such as `30s`.

```go
type User struct {
    ID        int64     `json:"id"`
    Name      string    `json:"name" oas:"minLength=1"`
    Email     string    `json:"email,omitempty" oas:"format=email"`
    Nickname  *string   `json:"nickname"`
    Role      string    `json:"role" oas:"enum=admin|user|guest"`
    CreatedAt time.Time `json:"created_at"`
}

spec := builder.New(parser.OASVersion310).SetTitle("Users API").SetVersion("1.0.0")
spec.RegisterType(User{})
// required: [id, name, role, created_at]
// nickname: {type: [string, "null"]}
doc, err := spec.BuildOAS3() // a bad oas: tag value is reported here
```

Schema names follow a `SchemaNamingStrategy` given with `WithSchemaNaming` (`models.User`, `ModelsUser`, `User` and others) and generic types a `GenericNamingStrategy` (`Response_User_`, `ResponseOfUser` and others), or a function given with `WithSchemaNameFunc`.

### 12.2 Spelled for the Target Version

A Go type means the same at every OAS version, but the keyword for it does not, so each schema is spelled for the builder's version:

| Meaning | 2.0 | 3.0 | 3.1 and 3.2 |
|---------|-----|-----|-------------|
| Admits null | `x-nullable: true` | `nullable: true` | `"null"` in `type` |
| Keyword beside a `$ref` | wrapped in `allOf` | wrapped in `allOf` | kept beside the `$ref` |
| `writeOnly`, `deprecated` on a schema | `x-write-only`, `x-deprecated` | keyword | keyword |
| `deprecated`, `example` on a parameter | `x-deprecated`, `x-example` | keyword | keyword |

A nullable `$ref` becomes an `anyOf` of the `$ref` and a null schema from 3.0, and carries `x-nullable` at 2.0. The validator and httpvalidator both read `x-nullable` in a 2.0 document. `validate` refuses `"null"` in `type` at 3.0, but it accepts other spellings from the wrong version, such as `nullable: true` at 2.0 or 3.1 and `x-nullable: true` at 3.0. The right spelling is therefore a guarantee of the builder, not something validation would always catch.

### 12.3 Guarantees

- **Info rules are the validator's.** Info, Contact and License are checked by `internal/inforules.Check`, the same function the [validator](#5-validator-package) calls, so the two cannot disagree about an Info object. Beyond Info, the builder checks what its own methods and options are given (methods, operationIds, parameter constraints, `oas` tag values, and extension names, which must begin with `x-`) and not the document as a whole, so a built document can still fail validation elsewhere.
- **Methods by version.** A fixed method is given in lowercase or uppercase. `TRACE` needs OAS 3.0, and `QUERY` and any other token need 3.2; a custom one is stored under `additionalOperations` as spelled. A method the version lacks, or a duplicate `operationId`, fails the build.
- **Semantic deduplication** (`WithSemanticDeduplication(true)`) merges structurally identical schemas at build time with the code the [joiner](#8-joiner-package) uses (`internal/schemautil`), the surviving name chosen alphabetically. Names that one schema tree references, or that a discriminator chooses between, are held apart, so `OriginAddress` and `DestinationAddress` both survive under a `Shipment` that holds both.

### 12.4 Server Builder

`ServerBuilder` registers a handler with each operation and builds an `http.Handler` (`BuildServer`).

```go
srv := builder.NewServerBuilder(parser.OASVersion320).
    SetTitle("Pet Store").
    SetVersion("1.0.0")
srv.AddOperation(http.MethodGet, "/pets",
    builder.WithHandler(func(ctx context.Context, req *builder.Request) builder.Response {
        return builder.JSON(http.StatusOK, []Pet{{ID: 1, Name: "Rex"}})
    }),
    builder.WithResponse(http.StatusOK, []Pet{}),
)
result, err := srv.BuildServer()
```

A path is served where the document says it is: with a server `https://api.example.com/v1`, `/pets` is served at `/v1/pets` and not at `/pets`. `WithPathPrefix` sets another prefix, or none, for a server behind a proxy that changes the path. Routing runs before validation: a path no operation matches gets 404, an undeclared method gets 405 with an `Allow` header, and an operation with no handler gets 501. Requests are then validated with [httpvalidator](#13-http-validator-package) (`WithoutValidation` turns that off); responses are not.

A request body up to 10 MiB is read into `Request.RawBody` (and decoded into `Request.Body` when it is JSON); a larger or multipart body is left for the handler to read from the request. With validation on, a body over the validator's own 10 MiB limit is refused with 400 before the handler runs. A request body whose schema is a `$ref`, which every named Go type is, is not checked against that schema (see [13.3](#133-limits-and-bounds)). OAS 3.2 methods, `QUERY` and custom ones, are routed as spelled.

`NewServerTest`, `NewTestRequest` and `StubHandler` support tests. The [builder deep dive](packages/builder.md) covers middleware, routers and response helpers.

---

## 13. HTTP Validator Package

> **Links:** [pkg.go.dev](https://pkg.go.dev/github.com/erraggy/oastools/httpvalidator) | [Deep Dive](packages/httpvalidator.md)

The httpvalidator package checks live HTTP requests and responses against an OpenAPI document, for use in middleware, gateways and tests. It works with OAS 2.0 and 3.x documents.

### 13.1 What Is Checked

**Requests:** the path, with the base path its `servers` or `basePath` declare, matched against the document's path templates, path, query, header and cookie parameters (deserialized and coerced to their schema types, available afterwards in `PathParams`, `QueryParams`, `HeaderParams` and `CookieParams`), and the request body against its schema.

**Responses:** the status code against the documented responses (the exact code first, then its range such as `2XX`, then `default`), response headers, and the body.

Parameters are read in each OAS 3.x style: `simple`, `label` and `matrix` in a path, `form`, `spaceDelimited`, `pipeDelimited` and `deepObject` in a query, `simple` in a header and `form` in a cookie. An unwritten `style` and `explode` take the 3.x defaults from `internal/paramutil`. A `deepObject` key names a property only when it is exactly `name[prop]`.

Errors and warnings are sorted by path (an array index by its number), then message.

### 13.2 Fidelity

- **OAS 2.0 parameters.** A non-body parameter and a response header carry `type`, `enum`, `items` and the other constraints on the object itself, and are read that way. An array is split by its `collectionFormat` (`csv` when unwritten), at each level of `items`.
- **Effective parameters.** An operation takes the Path Item's parameters merged with its own, each `$ref` followed (`paramutil.Resolver.Effective`).
- **HTTP's case rules.** Header names and media types are matched the way HTTP compares them (`internal/httputil`); `Accept`, `Content-Type` and `Authorization` declared as header parameters are ignored, as the specification says.
- **Methods.** A method with a Path Item field (`get`, `post` and the rest) is matched ignoring case; an OAS 3.2 custom method under `additionalOperations` is matched exactly as the document spells it. `TRACE` is matched only from OAS 3.0, and `QUERY` and custom methods only from 3.2.
- **Tuple-form `items`.** Each position is checked against its own schema, and `additionalItems: false` caps the array at the tuple's length. An empty tuple with `additionalItems: false` admits only an empty array.
- **Null.** `nullable: true` (3.0), `"null"` in `type` (3.1 and later) and, in a 2.0 document, `x-nullable: true` admit null.

### 13.3 Limits and Bounds

- `New` refuses a parse result holding a value of the wrong type (`ParseResult.InvalidTypeError()`), since the validator would enforce a document missing that value.
- `New` resolves each operation's parameters once, so treat the document as fixed after `New`. One Validator may be used from many goroutines.
- Security requirements are not checked: a request missing the credentials an operation requires passes.
- A body larger than the limit (10 MiB by default, `WithMaxBodySize`) is an error.
- Compiled `pattern` regular expressions are cached, up to 1,000; past that the cache is cleared and refilled. Patterns are compiled with Go's `regexp`, which refuses some ECMA-262 patterns OpenAPI allows.
- A result keeps the first 10,000 errors and about 16 MiB of them, and as many warnings, and counts the rest in `OmittedErrors` and `OmittedWarnings` (`WithMaxIssues`, `WithMaxIssueBytes`); `Valid` speaks of every error found.
- Header and cookie values are left out of error messages. The request path, `Content-Type` and read or parse errors are cut to 200 bytes; a query or body value, and any name, is quoted up to 128 bytes.
- A schema written as a `$ref` is checked only when the document was parsed with `parser.WithResolveRefs(true)`. A recursive reference stays unchecked below the cycle, and a Path Item that is a `$ref` is not followed.

### 13.4 Strict Mode

`StrictMode` (or `WithStrictMode(true)`) rejects unknown query parameters, unknown headers other than standard HTTP ones, unknown cookies, a request body whose `Content-Type` the OAS 3.x operation does not declare, and an undocumented response status code. Without it, an undocumented status code is a warning (when warnings are included, the default).

### 13.5 Example

```go
v, err := httpvalidator.New(parsed)
if err != nil {
    log.Fatal(err)
}
v.StrictMode = true

result, err := v.ValidateRequest(req)
if err != nil {
    log.Fatal(err)
}
for _, e := range result.Errors {
    fmt.Println(e.Path, e.Message)
}
limit := result.QueryParams["limit"] // deserialized and coerced
```

For a single call, `ValidateRequestWithOptions(req, opts...)` and `ValidateResponseWithOptions` take `WithFilePath` or `WithParsed`, `WithStrictMode`, `WithMaxBodySize`, `WithMaxIssues`, `WithMaxIssueBytes`, `WithIncludeWarnings` and `WithSkipBodyValidation`, `WithSkipQueryValidation`, `WithSkipHeaderValidation`, `WithSkipCookieValidation`. `ValidateResponseData(req, status, headers, body)` checks a response a middleware has already captured.

---

## 14. Walker Package

> **Links:** [pkg.go.dev](https://pkg.go.dev/github.com/erraggy/oastools/walker) | [Deep Dive](packages/walker.md)

The walker package traverses a parsed OAS 2.0 or 3.x document and calls typed handlers for the nodes it meets. Each handler receives a pointer to the node, so it can read or change it, and a `WalkContext` with the node's JSON path. The `walk` CLI command and the MCP server's walk tools are built on it, as is the generator's name check, and it suits analysis, auditing, filtering and bulk edits.

### 14.1 Handlers and Flow Control

There are 20 pre-visit handler options, in groups:

- Document: `WithDocumentHandler` (either version), `WithOAS2DocumentHandler`, `WithOAS3DocumentHandler`, `WithInfoHandler`, `WithServerHandler`, `WithTagHandler`, `WithExternalDocsHandler`, `WithSecuritySchemeHandler`
- Paths and operations: `WithPathHandler` (each entry under `paths`, with its template), `WithPathItemHandler` (every Path Item, including webhooks and callbacks), `WithOperationHandler`, `WithParameterHandler`, `WithRequestBodyHandler`, `WithResponseHandler`, `WithCallbackHandler`, `WithLinkHandler`
- Content: `WithSchemaHandler` (every schema, nested ones included), `WithMediaTypeHandler`, `WithHeaderHandler`, `WithExampleHandler`

Each returns an `Action`: `Continue` visits the children, `SkipChildren` moves on to the next sibling, and `Stop` ends the walk.

Beside them: 8 post-visit handlers (`WithSchemaPostHandler`, `WithOperationPostHandler` and others) run after a node's children, for bottom-up work (a handler that returns `SkipChildren` skips the node's post-visit handler too); `WithRefHandler` with `WithRefTracking` reports each `$ref`; `WithParentTracking` gives typed access to ancestors (`ParentSchema()`, `ParentOperation()`, `Ancestors()`); and `WithSchemaSkippedHandler` reports a schema left out. `CollectSchemas`, `CollectOperations`, `CollectParameters`, `CollectResponses` and `CollectSecuritySchemes` gather one kind of node without a handler. A collector keeps the text of every item's path, so it returns a `ResourceLimitError` and no items once those hold more than 64 MiB (`WithMaxPathBytes`).

### 14.2 Behavior

- **Only what a handler can reach is walked.** A subtree in which no registered handler could be called is skipped, so a walk with only an operation handler never visits schemas.
- **Every schema position.** Within a Media Type Object the walker visits `schema`, `itemSchema`, the headers of each Encoding Object and the examples, and it walks `components.mediaTypes`. Tuple-form `items` are followed position by position.
- **Cycles and depth.** A schema met again inside itself (compared by pointer) is skipped, as is a schema deeper than the limit (100 by default, `WithMaxSchemaDepth`). Both call the skipped handler, with the reason `"cycle"` or `"depth"`. A schema shared by two places that do not contain each other is visited at each. `WithMaxDepth` is deprecated in favor of `WithMaxSchemaDepth`.
- **Order.** Map entries are visited in sorted key order, so a walk is deterministic.
- **Context.** `WithContext` hands a `context.Context` to handlers as `wc.Context()`. The walker does not stop when it is cancelled; a handler that checks it returns `Stop`.

A `WalkContext` comes from a `sync.Pool` and is reused once the handler returns. A handler must not keep it; copy the fields it needs. `WithLazyPaths()` leaves the text of the paths out, and `wc.Path()` then gives a place that may be kept after the walk and writes its text when asked.

### 14.3 Example

```go
var operations, schemas int
err := walker.Walk(result,
    walker.WithPathHandler(func(wc *walker.WalkContext, pi *parser.PathItem) walker.Action {
        if strings.HasPrefix(wc.PathTemplate, "/internal") {
            return walker.SkipChildren
        }
        return walker.Continue
    }),
    walker.WithOperationHandler(func(wc *walker.WalkContext, op *parser.Operation) walker.Action {
        operations++
        return walker.Continue
    }),
    walker.WithSchemaHandler(func(wc *walker.WalkContext, s *parser.Schema) walker.Action {
        schemas++
        return walker.Continue
    }),
)
```

The CLI exposes six queries built on the walker as `oastools walk` (see the [CLI reference](cli-reference.md)); the MCP server has those and two more, for `$ref`s and headers. The [walker deep dive](packages/walker.md) has the full handler reference, the visit order and more patterns.

---

## 15. MCP Server

> **Links:** [MCP Server Guide](mcp-server.md) | [Claude Code Plugin](claude-code-plugin.md) | [Model Context Protocol](https://modelcontextprotocol.io/)

`oastools mcp` starts a [Model Context Protocol](https://modelcontextprotocol.io/) server over stdio, so an MCP client (Claude Code, Cursor and others) can call oastools as a set of tools. The server is `internal/mcpserver`, built on the Go MCP SDK.

It registers 17 tools:

- nine that run an operation: `validate`, `parse`, `fix`, `convert`, `diff`, `join`, `overlay_apply`, `overlay_validate` and `generate`
- eight that query a document through the [walker](#14-walker-package): `walk_operations`, `walk_schemas`, `walk_parameters`, `walk_responses`, `walk_security`, `walk_paths`, `walk_refs` and `walk_headers`

A tool that reads an OpenAPI document takes it as exactly one of `file`, `url` or `content`; `diff` and `join` take several of these. Each is read through one function, which parses it once and caches the result for the session. The overlay tools read the overlay itself separately, without the cache. A `file` input may name any regular file the server's process can read, so run the server with the access you would give the agent using it.

Configuration is by `OASTOOLS_*` environment variables, which an MCP client sets in the `env` field of its server entry. The Go MCP SDK does not support MCP's `initializationOptions`, so environment variables are the only way to pass settings. A changed variable takes effect when the server restarts.

The safety controls. The address filter, the inline size limit, the pagination limits and the cache are configurable by the environment variables listed in the MCP server guide; the output and error rules are fixed.

- **Private addresses.** A URL that resolves to a private, loopback, link-local, multicast or unspecified address (and several reserved ranges, including cloud metadata addresses) is refused, and each redirect is resolved and checked again. `OASTOOLS_ALLOW_PRIVATE_IPS=true` allows them for an internal API.
- **Inline size.** Inline content above 10 MiB is refused before it is parsed.
- **Pagination.** The tools that list results page them with `offset` and `limit`, and `limit` is capped at 1,000. A join takes at most 20 documents.
- **Parsed-spec cache.** A file is cached under its absolute path and modification time, so an edited file is parsed again. Every entry also expires after a TTL (file, URL and inline content each have their own), and a background sweep removes expired ones.
- **Output and errors.** An output path is cleaned and refused if it is a symlink (see [Security Considerations](#21-security-considerations)), a generated package name must match `[a-z][a-z0-9_]*`, and absolute paths under common system and home directories (`/home`, `/Users`, `/tmp`, `/var` and a few others) are replaced by `<path>` in error messages.

The tool parameters, the environment variable table and the client setup for each editor are in the [MCP server guide](mcp-server.md).

---

## 16. Error Handling with oaserrors

> **Links:** [pkg.go.dev](https://pkg.go.dev/github.com/erraggy/oastools/oaserrors)

### 16.1 Failed Parse and Parse with Faults

A parse ends in one of two ways, and a caller has to check both.

**The parse fails.** `parser.ParseWithOptions` returns an error and no `ParseResult` when nothing usable could be read: the input cannot be opened or is over the size limit, the YAML or JSON is malformed, a YAML mapping repeats a key, or the document declares neither `swagger` nor `openapi`.

**The parse succeeds with faults.** A document that can be read is returned, and what is wrong with it is listed in `ParseResult.Errors`. A value of the wrong type (`title: 5`) is one entry, reported at its full path (the first 1,000 are listed, then one more entry says how many were left out), and the field is left empty while the rest of the document is kept. `ParseResult.InvalidTypeError()` returns the first such entry, or nil. With `ValidateStructure` set, the parser's structure check adds its findings to `Errors` as well: the first 100,000 and at most about 64 MiB of them, then an `*OmittedStructureErrors` that counts the rest. A `$ref` that cannot be resolved is not an error: it is recorded as text in `ParseResult.Warnings`, and the reference is left as written.

```go
result, err := parser.ParseWithOptions(parser.WithFilePath("api.yaml"))
if err != nil {
    log.Fatal(err) // nothing could be read: there is no ParseResult
}
if err := result.InvalidTypeError(); err != nil {
    fmt.Println("a value has the wrong type:", err)
}
for _, e := range result.Errors {
    fmt.Println("parse error:", e)
}
```

A document missing a value cannot be written back or enforced as written, so each package that writes a document or enforces one refuses such a result at its parsed entry point:

| Package | Refuses a `ParseResult` with |
|---------|------------------------------|
| [converter](#7-converter-package) (`ConvertParsed`) | any entry in `Errors` |
| [joiner](#8-joiner-package) (`JoinParsed`) | any entry in `Errors` |
| [generator](#11-generator-package) (`GenerateParsed`) | any entry in `Errors` |
| [differ](#10-differ-package) (`DiffParsed`) | a wrong-typed value (`InvalidTypeError`) |
| [fixer](#6-fixer-package) (`FixParsed`) | a wrong-typed value |
| [overlay](#9-overlay-package) (`ApplyParsed`, `DryRun`) | a wrong-typed value |
| [httpvalidator](#13-http-validator-package) (`New`) | a wrong-typed value |

The [validator](#5-validator-package) refuses nothing: it reports the parse errors with its own findings.

### 16.2 Error Types and Sentinels

`oaserrors` defines six error types, each matched by a sentinel through `errors.Is`, and two sentinels for a particular kind of `ReferenceError`:

| Type | Sentinel | Meaning |
|------|----------|---------|
| `ParseError` | `ErrParse` | YAML or JSON could not be parsed |
| `ReferenceError` | `ErrReference` | a `$ref` could not be resolved |
| `ReferenceError` with `IsCircular` | `ErrCircularReference` | the `$ref` leads back to itself |
| `ReferenceError` with `IsPathTraversal` | `ErrPathTraversal` | a file `$ref` leaves the base directory |
| `ValidationError` | `ErrValidation` | a specification violation |
| `ResourceLimitError` | `ErrResourceLimit` | a depth, size or count limit was reached |
| `ConversionError` | `ErrConversion` | a conversion failed |
| `ConfigError` | `ErrConfig` | invalid configuration or input options |

Each type except `ResourceLimitError` keeps the underlying error in `Cause` and returns it from `Unwrap()`, so `errors.Is` and `errors.As` see through it.

Which code returns them:

- `parser.RefResolver` (`Resolve`, `ResolveLocal`, `ResolveExternal`, `ResolveHTTP`, `ResolveAllRefs`) returns `ReferenceError` and `ResourceLimitError`. During a parse the same failures become warning text, as 16.1 says, so test for them when driving the resolver directly.
- Every `builder.BuilderError` and `builder.ConstraintError` matches `ErrConfig`.
- `ParseError`, `ValidationError` and `ConversionError` are not returned by any oastools package. A failed parse is a wrapped error with a `parser:` prefix, and validation and conversion findings are issues in the result, not errors.

```go
r := parser.NewRefResolver("/srv/specs", 0, 0, 0) // 0 means the default limit
err := r.ResolveAllRefs(doc)
if errors.Is(err, oaserrors.ErrPathTraversal) {
    log.Fatal("a $ref leaves the base directory")
}
var limit *oaserrors.ResourceLimitError
if errors.As(err, &limit) {
    fmt.Printf("limit %s reached: %d\n", limit.ResourceType, limit.Limit)
}
```

### 16.3 Locations on Issues and Warnings

Findings and some errors carry a location through `HasLocation()` and `Location()`: validator and converter issues, `fixer.Fix`, `differ.Change`, `joiner.JoinWarning`, `overlay.ApplyWarning`, `builder.BuilderError` and `builder.ConstraintError`. For the first five, `HasLocation()` reports a line from a source map, and `Location()` gives `file:line:column` then, and the document path otherwise. An overlay warning's location is its action (`action[2]`), and a builder error's is the operation, path or component it is about.

```go
var be *builder.BuilderError
if errors.As(err, &be) && be.HasLocation() {
    fmt.Printf("%s: %s\n", be.Location(), be.Message)
}
```

---

## 17. Performance Analysis

Each subsection names the benchmark that measures the mechanism. The only figures given are the ones in 17.1 and 17.2; [17.9](#179-running-benchmarks) says how to produce the rest and which of them to trust.

### 17.1 Pre-Parsed Workflow Optimization

Every package that reads a document also accepts a `parser.ParseResult`, so a document used by several operations is parsed once. The table compares each operation reading a file with the same operation given a parse result.

| Operation | From a file | Pre-parsed | Speedup |
|-----------|-------------|------------|---------|
| [Validate](#5-validator-package) | 142 μs | 5.6 μs | 25x |
| [Convert](#7-converter-package) (2.0 to 3.0) | 140 μs | 6.6 μs | 21x |
| [Join](#8-joiner-package) (two documents) | 205 μs | 3.8 μs | 54x |
| [Diff](#10-differ-package) | 415 μs | 14.6 μs | 28x |
| [Fix](#6-fixer-package) | 140 μs | 3.9 μs | 36x |
| [Overlay apply](#9-overlay-package) | 258 μs | 30.5 μs | 8x |

Measured on the small benchmark fixture (Apple M4, Go 1.26). The ratios are the claim; the times depend on the machine. The gain is smaller on a larger document, where the operation itself is a larger share of the work: validation is 17x faster pre-parsed on the large fixture.

```go
parsed, err := parser.ParseWithOptions(parser.WithFilePath("api.yaml"))
if err != nil {
    log.Fatal(err)
}
valResult, _ := validator.ValidateWithOptions(validator.WithParsed(*parsed))
fixResult, _ := fixer.FixWithOptions(fixer.WithParsed(*parsed))
convResult, _ := converter.ConvertWithOptions(
    converter.WithParsed(*parsed),
    converter.WithTargetVersion("3.1.0"),
)
```

The pre-parsed path is measured by `BenchmarkValidateParsed`, `BenchmarkConvertParsedOAS2ToOAS3`, `BenchmarkJoinParsed`, the `Parsed` case of `BenchmarkDiff`, `BenchmarkFixParsed` and `BenchmarkApplyParsed`.

### 17.2 One Decode per Parse

A parse decodes the input into a generic `map[string]any`. The version is read from that map, the type check reads it, `$ref` resolution works on it, and the generated `decodeFromMap` methods build the typed document from it, so the typed document is never a second decode of the bytes. JSON input is not also read as YAML unless a source map or key order is asked for, since only those two need line positions or the order of keys.

Parse cost of real documents (Apple M4, Go 1.26, `BenchmarkCorpus_ParseBytes`):

| Document | Format | Time | Allocations |
|----------|--------|------|-------------|
| GitHub | JSON | 133 ms | 0.90M |
| Stripe | YAML | 174 ms | 2.09M |
| Microsoft Graph | YAML | 1.21 s | 15.8M |

`BenchmarkCorpus_ParseBytes` parses each [corpus](#18-real-world-validation) document from memory and needs the `corpus` build tag. `BenchmarkParseCore` parses the small, medium and large fixtures from memory; it is quick, but its fixtures are too small to show a cost that grows with nesting or with the number of schemas.

### 17.3 Generated Deep Copy

The parser's document types have `DeepCopy()` methods generated from their fields (`parser/zz_generated_deepcopy.go`). It keeps the Go type of each `any` field, so an OAS 3.1 `type: [string, "null"]` stays a slice and a schema-or-bool field stays a `*Schema`, a `[]*Schema` or a `bool`. A JSON round trip would lose both and drop fields tagged `json:"-"`. Measured by `BenchmarkDeepCopy`.

### 17.4 JSON Marshaling

Go's `encoding/json` cannot inline a map, so each parser type with an `Extra` map has a hand-written `MarshalJSON`. A value with no `Extra` entries takes a fast path through standard marshaling. One with entries builds a single map of its set fields, merges `Extra` into it and marshals once. Measured by `BenchmarkMarshalOAS3Document` (and `BenchmarkMarshalOAS3DocumentYAML` for YAML).

### 17.5 Buffer Pools

Five `sync.Pool`s exist, in three packages, each internal to its package:

- **parser** (`parser/pool.go`): `bytes.Buffer`s for the fast marshaling path, starting at 4 KB. A buffer grown past 1 MB is left for the garbage collector rather than returned. Measured by `BenchmarkMarshalBufferPool`.
- **generator** (`generator/pool.go`): buffers for template output, in 8, 32 and 64 KB tiers; template execution takes the 32 KB tier. Measured by `BenchmarkTemplateBuffer_WithPool`.
- **walker** (`walker/context.go`): the `WalkContext` passed to each handler is taken from a pool and cleared on release, so a handler must not keep it after returning. Measured by `BenchmarkWalk_WithPooling`.

Each pool resets what it hands out.

### 17.6 Mutable Input for the Fixer

The fixer copies its input before changing it, so the caller's document is untouched. `fixer.WithMutableInput(true)` (or `Fixer.MutableInput`) hands ownership to the fixer, which then changes the document in place and skips the copy. A dry run copies the document all the same and changes nothing the caller holds. Use it when the caller made its own copy or chains fixer passes; the original must not be used afterwards. `BenchmarkFixParsed` measures the default, copying path; no benchmark measures the mutable path separately.

### 17.7 Validator Reference Lookups on Demand

A validator message about a reusable component can name the operations that use it. The validator does not work this out up front. On the first lookup under a component it reads the document once, recording only direct references, then searches those references backwards from the component (`validator/ref_tracker.go`). A run with no such issue pays nothing, and one with issues costs one pass plus one search per component asked about, instead of following every operation to every schema it reaches. `BenchmarkValidateParsedSchemaRing` measures it on a document whose operations all reach a ring of schemas, with and without an issue under a component.

### 17.8 Walker Pruning

Before a walk, the walker computes which kinds of node its registered handlers can be called for (`walker/prune.go`), and it skips any subtree in which none of them could be called. A walk with only an operation handler does not descend into schemas, examples or media types. Measured by `BenchmarkWalkOperationsOnly`, on a document whose bulk lies where the walk has no handler, and by `BenchmarkWalkSchemaOnly` and `BenchmarkWalkNoHandlers`.

### 17.9 Running Benchmarks

`make bench` runs the benchmarks of parser, validator, fixer, httpvalidator, converter, joiner, differ, generator and builder with `-benchmem` (`make bench-overlay` runs the overlay ones, and walker's run with `go test -bench=. -benchmem ./walker`); `make bench-corpus` runs the corpus benchmarks, which need the `corpus` build tag and the downloaded corpus (`make corpus-download`) and use a lot of memory.

Two rules apply when reading results:

- **Prefer the benchmarks that do no file I/O.** A benchmark that reads a file on every iteration (`BenchmarkParse`, `BenchmarkJoin`) varies with filesystem state; the `*Core`, `*Bytes` and `*Parsed` benchmarks do not.
- **Trust allocations per operation over time per operation.** The benchmark files committed under `benchmarks/` are produced in CI, which runs each package in its own job, and the jobs land on machines with different CPUs, so one file can hold times from several CPU models. Time is not comparable across those files; allocations are. To compare two revisions for time, run both on one machine, alternating which runs first over several rounds, and compare with `benchstat`.

The published results are on the [benchmarks page](benchmarks.md).

---

## 18. Real-World Validation

oastools is checked against a corpus of 24 public API documents, from a 2 KB OpenAPI Initiative example to Microsoft Graph at 45 MB.

### 18.1 Test Corpus

The list is `internal/corpustest/sources.json`. Every entry carries a sha256 that the download verifies, and each document taken from a GitHub repository is pinned to a commit, so a comparison between two revisions of oastools is never a comparison between two revisions of an upstream document.

| Version | Count | Documents |
|---------|-------|-----------|
| OAS 2.0 | 4 | Petstore, Harbor, Docker Engine, Kubernetes |
| OAS 3.0 | 9 | Petstore 3.0, PayPal Invoicing, Box, Plaid, Asana, DigitalOcean, Stripe, GitHub, Microsoft Graph |
| OAS 3.1 | 7 | Petstore 3.1, Scalar Galaxy, US National Weather Service, Adyen Checkout, Discord, OpenAI, GitHub (next) |
| OAS 3.2 | 4 | two OpenAPI Initiative flight examples, Train Travel, Docker Engine |

Docker Engine and GitHub each appear twice, both versions pinned to one commit. Five small documents (the three Petstores and the two flight examples) are committed under `testdata/corpus/vendored/`; the rest are downloaded into a local cache.

### 18.2 Records

Each document has a record in `testdata/corpus/records/`: a text file of what oastools reports for it. A record starts with the document's manifest entry and then has one section per step, each starting from one parse:

- `parse`: errors, warnings, the path, operation and schema counts, and the sha256 of the document written back
- `validate (strict)`: every error and warning
- `fix`, with the default fix types and with all of them: the fixes, and the output read back
- `convert`: one section for each of 2.0, 3.0.3, 3.1.0 and 3.2.0 whose minor version differs from the document's, with the issues and the output parsed and validated again
- `generate`: counts, issues, and one sha256 over the generated Go files
- `diff with itself`
- `join with itself`: collisions, warnings, counts, and what differ reports between the source and the join

A step the code refuses records the refusal. A list longer than 40 lines is summarized by kind with a sha256 over the full list, so any change to any line changes the record. The format is described in `testdata/corpus/records/README.md`.

```bash
make corpus-download   # fetch what is missing, verify every checksum
make corpus-check      # compare each cached document's record with the committed one
make corpus-record     # rewrite the records after an intended change in behavior
```

A change in what oastools does to a document shows up as a diff of its record, which is reviewed with the code change. CI has only the five committed documents, so on every pull request it compares their records; `make corpus-check` compares all 24 where the downloaded documents are present.

---

## 19. CLI Reference

### 19.1 Installation

```bash
brew install erraggy/oastools/oastools                       # Homebrew (macOS, Linux)
go install github.com/erraggy/oastools/cmd/oastools@latest  # Go 1.26 or later
```

### 19.2 Commands

| Command | Purpose | Example |
|---------|---------|---------|
| `validate` | Validate a document against the version it declares | `oastools validate --strict openapi.yaml` |
| `fix` | Fix common errors | `oastools fix --prune-schemas -o fixed.yaml openapi.yaml` |
| `convert` | Convert between OAS versions | `oastools convert -t 3.1.0 -o openapi.yaml swagger.yaml` |
| `diff` | Compare two documents | `oastools diff --breaking v1.yaml v2.yaml` |
| `generate` | Generate a Go client, server or types (`-o` is required) | `oastools generate --client -o ./client openapi.yaml` |
| `join` | Join several documents | `oastools join --path-strategy fail --schema-strategy rename-right -o merged.yaml users.yaml orders.yaml` |
| `overlay` | Apply (`apply`) or check (`validate`) an Overlay | `oastools overlay apply -s openapi.yaml -o production.yaml changes.yaml` |
| `parse` | Parse a document and print its structure | `oastools parse --resolve-refs openapi.yaml` |
| `walk` | Query operations, schemas, parameters, responses, security schemes or paths | `oastools walk operations --method get openapi.yaml` |
| `mcp` | Start the [MCP server](#15-mcp-server) over stdio | `oastools mcp` |
| `version` | Print the version | `oastools version` |

A command that reads one document takes a file path, a URL, or `-` for stdin (`overlay apply` takes `-s -`), and a command that writes a document keeps the input's format (JSON or YAML). Flags belong to their command: there are no global flags, and `-q` (quiet, for pipelines) is accepted by `validate`, `fix`, `convert`, `join`, `parse`, `walk` and the `overlay` subcommands; `diff` and `generate` have none. `join` takes a separate strategy for each kind of collision: `-path-strategy`, `-schema-strategy`, `-component-strategy` and `-extension-strategy`.

```bash
oastools fix -q api.yaml | oastools convert -q -t 3.1.0 - | oastools validate -q -
```

### 19.3 Exit Codes

Every command exits 0 on success and 1 on failure. `validate`, `parse` and `overlay validate` exit 1 when the document or overlay has errors. Three more exit 1 for a result a script should notice: `diff --breaking` when it finds a breaking change, `fix` when the fixed document still has validation errors (it is still written), and `convert` when it reports a critical issue (with `--strict`, any warning too).

Every flag, output format and example is in the [CLI reference](cli-reference.md).

---

## 20. API Design Patterns

### 20.1 Two API Styles

Most packages offer their operations in two forms.

**Functional options**, for a single call with its configuration written beside it:

```go
result, err := parser.ParseWithOptions(
    parser.WithFilePath("api.yaml"),
    parser.WithResolveRefs(true),
    parser.WithSourceMap(true),
)
```

**A configured struct**, for many calls with one configuration:

```go
p := parser.New()
p.ResolveRefs = true
p.ValidateStructure = true

for _, file := range files {
    result, err := p.Parse(file)
    // ...
}
```

`New()` sets the defaults, and the exported fields are the same settings the options set.

### 20.2 Parse Once

Every package that reads a document has an entry point taking a `parser.ParseResult`: `ValidateParsed`, `FixParsed`, `ConvertParsed`, `JoinParsed`, `DiffParsed`, `GenerateParsed`, `ApplyParsed`, `httpvalidator.New`, or the `WithParsed` option (`WithSourceParsed` and `WithTargetParsed` in `differ`, `WithSpecParsed` in `overlay`). A file path or bytes passed to the convenience form are parsed and handed to the same entry point. [17.1](#171-pre-parsed-workflow-optimization) gives the cost this saves.

### 20.3 Chaining with ToParseResult

The results of `validator`, `fixer`, `converter`, `joiner`, `differ` and `overlay` have a `ToParseResult()` method, so the output of one step is the input of the next without being written and parsed again:

```go
parsed, err := parser.ParseWithOptions(parser.WithFilePath("swagger.yaml"))
if err != nil {
    return err
}
fixed, err := fixer.FixWithOptions(fixer.WithParsed(*parsed))
if err != nil {
    return err
}
converted, err := converter.ConvertWithOptions(
    converter.WithParsed(*fixed.ToParseResult()),
    converter.WithTargetVersion("3.1.0"),
)
if err != nil {
    return err
}
report, err := validator.ValidateWithOptions(validator.WithParsed(*converted.ToParseResult()))
```

### 20.4 Refusals at the Parsed Entry Point

A package that refuses a document does so in its parsed entry point (`ConvertParsed`, `JoinParsed`, `GenerateParsed`, `DiffParsed`, `FixParsed`, `ApplyParsed`, `httpvalidator.New`), not in the wrapper that reads a file. A caller holding a `ParseResult`, one reading from stdin and one passing a path all meet the same check. [16.1](#161-failed-parse-and-parse-with-faults) lists what each package refuses.

### 20.5 Results Hold Findings, Errors Mean Failure

An operation returns an error when it could not run, refused its input, or was told to fail on a finding (the converter's strict mode). What it found is in its result: `ValidationResult.Errors` and `Warnings`, `ConversionResult.Issues`, `FixResult.Fixes`, `DiffResult.Changes`, `JoinResult.StructuredWarnings`. A document that fails validation is a successful call with `Valid` set to false. See [Error Handling](#16-error-handling-with-oaserrors) for the error types.

---

## 21. Security Considerations

oastools reads documents it cannot trust. The [security policy](https://github.com/erraggy/oastools/blob/main/SECURITY.md) names the areas of most interest (crashes, hangs or unbounded memory on a crafted document; `$ref` resolution that reads unintended files or makes unintended requests; injection into generated code; the MCP server) and says how to report a vulnerability privately. This section takes each surface in turn: the defence and where it lives.

### 21.1 References

**Files.** A file `$ref` resolves only inside a directory the caller named, and reads go through `os.OpenRoot`, so neither `..` nor a symlink leaves it (`parser/resolver.go`, `readConfined`). `Parse` uses the directory of the file it was given. Bytes, a reader and a URL have no location of their own, so `ParseBytes` and `ParseReader` resolve file refs only under `WithBaseDir` (or `Parser.BaseDir`), an empty `BaseDir` refuses every file ref, and a document fetched by URL resolves none (GitHub security advisory GHSA-g5qm-38v2-7wx4). A ref that names a path outside the base with `..`, or reaches outside through a symlink, fails with a `ReferenceError` matching `oaserrors.ErrPathTraversal`. A file whose name only begins with two dots (`..common.yaml`) is a file inside the base. During a parse a refused ref is a warning naming the ref.

```go
result, err := parser.ParseWithOptions(
    parser.WithBytes(data),
    parser.WithResolveRefs(true),
    parser.WithBaseDir("/srv/specs"), // without this, every file $ref is refused
)
```

**HTTP.** HTTP and HTTPS refs are resolved only with `WithResolveHTTPRefs(true)`. A relative ref inside a fetched document resolves against that document's URL, on the same host. The parser does not filter addresses itself; a caller that needs that passes a client with `WithHTTPClient`, as the MCP server does.

**Bounds.** Every expansion has a limit (`parser/resolver.go`, `parser/parser.go`):

| Limit | Default | Bounds |
|-------|---------|--------|
| Input size (`MaxInputSize`) | 100 MiB | the primary document, from any source |
| `MaxFileSize` | 10 MiB | each external file or URL a `$ref` reads |
| `MaxRefDepth` | 100 | nested `$ref` resolution |
| `MaxCachedDocuments` | 100 | distinct external documents that load (a failed one is not counted) |
| `MaxResolvedNodes` | 5,000,000 | values a resolved document may hold, since inlining a shared `$ref` at every use can grow a small document exponentially |

When resolution would pass `MaxResolvedNodes`, `MaxRefDepth` or `MaxCachedDocuments`, the document is returned as written with a warning; the values are counted before anything is copied. A file or URL that failed to load is remembered for the rest of the pass, so one dead reference used many times costs one attempt.

**Results.** The author of a document also chooses how many issues it has and how long each is. The validator, fixer, converter and joiner each list the first 100,000, and at most about 64 MiB of text, and count the rest in an `Omitted` field; the parser does the same for its structure errors, with a fixed limit. A converted document, a fixed document, generated code, and what a join states on each path are held to a limit of their own, and past it the call returns an error that matches `oaserrors.ErrResourceLimit`.

### 21.2 YAML

The YAML library compares every pair of keys in a mapping and builds an error for each matching pair, so a small file repeating one key thousands of times costs gigabytes. `internal/yamlutil` refuses a mapping that repeats a key by reading the node tree first, naming the first ten repeats, and the parse and a `$ref` file build their maps with the library's own pairwise check switched off. The library also prints a list or an object used as a key in full, with every alias written out, and writes the prefix a `%TAG` directive declares into every value tagged with it, so `yamlutil.ReadNode` refuses such a key, a tag or tag prefix of more than 128 bytes, and more than 64 `%TAG` directives. The library works out a number or a date again at each alias that leads to it, so `ReadNode` also refuses one of more than 1,024 bytes that has an anchor or is part of a list or an object that has one. It decodes a `!!binary` value again for each alias of it, so `yamlutil.ShareBinary` decodes each one once and every alias reads the same text. The parse, each file or URL a `$ref` names, and an overlay file are read through it. `go.mod` names the oldest version of the YAML library oastools builds with. A program that uses oastools gets a newer one when another of its modules asks for it, and `make newest-yaml-check` builds and runs such a program with the newest release.

### 21.3 Generated Code

Text from a specification reaches generated Go as a string literal through `quote` (`strconv.Quote`) or `tagLiteral`, as a comment through `oneLine`, or as an identifier through the naming functions, so a description or a name cannot close a string or a comment (GitHub security advisory GHSA-6r5q-pr6q-c6hm). `generator/injection_test.go` places a hostile value at each specification site in turn and parses every generated file with `go/parser`. A property, query parameter or discriminator name that `encoding/json` cannot carry in a struct tag is refused, not sanitized, since `encoding/json` would otherwise send the field under its Go name. A generated file name containing a path separator is refused when files are written.

Generated OAuth 2.0 code includes PKCE helpers ([RFC 7636](https://datatracker.ietf.org/doc/html/rfc7636)), and generated clients default to an `http.Client` with a 30-second timeout.

The amount of code is bounded too. A name or a description written once can be used in thousands of places, and `gofmt` pads each struct field to the longest one, so 310 KB of document came to 404 MB of Go. A document whose output is over `MaxOutputBytes` (64 MiB by default, or 32 times the size of the source when that is more) is refused with an error that matches `oaserrors.ErrResourceLimit`.

### 21.4 Overlays

A value an overlay places into a document is copied at every placement, since a shared map becomes a cycle once a later action edits it, and a cycle would end the process with a stack overflow. Before modifying anything, JSONPath evaluation collects its matches and handles descendants before ancestors, so an update that adds nodes cannot match its own additions. Recursive descent stops at a depth of 500.

### 21.5 HTTP Validator

Request and response bodies are read up to 10 MiB by default (`WithMaxBodySize`), and a larger body is reported as an error. Compiled `pattern` expressions are cached up to 1,000 entries, after which the cache is cleared. Patterns are compiled with Go's `regexp`, whose matching time is linear in the input. A result keeps the first 10,000 errors and about 16 MiB of them, and as many warnings, and counts the rest.

### 21.6 MCP Server

The server fetches URLs through a client that refuses private, loopback, link-local and reserved addresses, on the first request and on every redirect, unless `OASTOOLS_ALLOW_PRIVATE_IPS` is set (`internal/mcpserver/safeclient.go`). Inline content is limited to 10 MiB, `limit` to 1,000 and a join to 20 documents. The convert, fix, join and overlay_apply tools write through `pathutil.WriteFile` (below). The generate tool cleans the output directory and refuses a symlink there, then writes each file with `os.WriteFile`, so that check and the write are two steps. A `file` input may name any regular file the server's process can read. A generated package name must match `[a-z][a-z0-9_]*`, and absolute paths under common system and home directories are replaced by `<path>` in error messages. See [MCP Server](#15-mcp-server).

### 21.7 Output Paths

The CLI's `convert`, `fix`, `join` and `overlay apply` clean the `-o` path and refuse it if it is a symlink (`RejectSymlinkOutput` in `cmd/oastools/commands/common.go`), and `join` refuses an output path that names one of its inputs. The check and the write are two steps.

The MCP server's writes go through `internal/pathutil`: `SanitizeOutputPath` cleans the path and refuses a symlink, and `WriteFile` opens the parent directory with `os.OpenRoot`, opens the file without truncating it, and compares it with an `Lstat` of the name before truncating, so a symlink put in place between the check and the write is refused.

---

## 22. Conclusion

oastools reads, checks, changes and produces OpenAPI documents in Go, from OAS 2.0 through 3.2.1 and the Overlay Specification 1.0.0. The packages can be used alone or together, and they pass a single `parser.ParseResult` between them, so a pipeline parses once.

The design choices that matter to a user:

- **What the document says is kept.** A value of the wrong type is reported at its path instead of coerced, an empty value the author wrote is written back, and a conversion that cannot carry something reports it rather than approximating it.
- **Each rule has one owner.** Reference reading, media type choice, parameter merging, case folding and naming rules each live in one internal package that the others call, so two packages cannot disagree about them.
- **Untrusted input is bounded.** File references stay in a named directory, HTTP references are opt-in, every expansion has a limit, and generated code quotes every string it takes from a specification.
- **Behavior is recorded.** What seven commands report for each of 24 public documents is committed as text, and a change in behavior shows up as a diff.

The module requires `go.yaml.in/yaml/v4`, `golang.org/x/text`, `golang.org/x/tools` and `github.com/modelcontextprotocol/go-sdk`, with `github.com/stretchr/testify` for tests.

---

## 23. References

### 23.1 OpenAPI Initiative Specifications

1. **OpenAPI Specification v2.0.** OpenAPI Initiative. [https://spec.openapis.org/oas/v2.0.html](https://spec.openapis.org/oas/v2.0.html)
2. **OpenAPI Specification v3.0.0.** OpenAPI Initiative. [https://spec.openapis.org/oas/v3.0.0.html](https://spec.openapis.org/oas/v3.0.0.html)
3. **OpenAPI Specification v3.0.3.** OpenAPI Initiative. [https://spec.openapis.org/oas/v3.0.3.html](https://spec.openapis.org/oas/v3.0.3.html)
4. **OpenAPI Specification v3.0.4.** OpenAPI Initiative. [https://spec.openapis.org/oas/v3.0.4.html](https://spec.openapis.org/oas/v3.0.4.html)
5. **OpenAPI Specification v3.1.0.** OpenAPI Initiative. [https://spec.openapis.org/oas/v3.1.0.html](https://spec.openapis.org/oas/v3.1.0.html)
6. **OpenAPI Specification v3.1.2.** OpenAPI Initiative. [https://spec.openapis.org/oas/v3.1.2.html](https://spec.openapis.org/oas/v3.1.2.html)
7. **OpenAPI Specification v3.2.0.** OpenAPI Initiative. [https://spec.openapis.org/oas/v3.2.0.html](https://spec.openapis.org/oas/v3.2.0.html)
8. **OpenAPI Specification v3.2.1.** OpenAPI Initiative. [https://spec.openapis.org/oas/v3.2.1.html](https://spec.openapis.org/oas/v3.2.1.html)
9. **OpenAPI Overlay Specification v1.0.0.** OpenAPI Initiative. [https://spec.openapis.org/overlay/v1.0.0.html](https://spec.openapis.org/overlay/v1.0.0.html)

oastools reads every OAS release from 2.0 through 3.2.1: 2.0, 3.0.0 through 3.0.4, 3.1.0 through 3.1.2, 3.2.0 and 3.2.1. The entries above are the latest of each series and the first of each.

### 23.2 JSON Schema

10. **JSON Schema: A Media Type for Describing JSON Documents (Draft 2020-12).** [https://json-schema.org/draft/2020-12/json-schema-core.html](https://json-schema.org/draft/2020-12/json-schema-core.html)

### 23.3 IETF RFCs

11. **RFC 3339: Date and Time on the Internet: Timestamps.** IETF. [https://datatracker.ietf.org/doc/html/rfc3339](https://datatracker.ietf.org/doc/html/rfc3339)
12. **RFC 3986: Uniform Resource Identifier (URI): Generic Syntax.** IETF. [https://datatracker.ietf.org/doc/html/rfc3986](https://datatracker.ietf.org/doc/html/rfc3986)
13. **RFC 6749: The OAuth 2.0 Authorization Framework.** IETF. [https://datatracker.ietf.org/doc/html/rfc6749](https://datatracker.ietf.org/doc/html/rfc6749)
14. **RFC 6901: JavaScript Object Notation (JSON) Pointer.** IETF. [https://datatracker.ietf.org/doc/html/rfc6901](https://datatracker.ietf.org/doc/html/rfc6901)
15. **RFC 7636: Proof Key for Code Exchange by OAuth Public Clients (PKCE).** IETF. [https://datatracker.ietf.org/doc/html/rfc7636](https://datatracker.ietf.org/doc/html/rfc7636)
16. **RFC 8628: OAuth 2.0 Device Authorization Grant.** IETF. [https://datatracker.ietf.org/doc/html/rfc8628](https://datatracker.ietf.org/doc/html/rfc8628)
17. **RFC 9110: HTTP Semantics.** IETF. [https://datatracker.ietf.org/doc/html/rfc9110](https://datatracker.ietf.org/doc/html/rfc9110)
18. **RFC 9535: JSONPath: Query Expressions for JSON.** IETF. [https://datatracker.ietf.org/doc/html/rfc9535](https://datatracker.ietf.org/doc/html/rfc9535)

RFC 3339 governs httpvalidator's `date-time` format check, RFC 3986 the URI grammar in `internal/uriref`, RFC 6901 every local `$ref`, RFC 9110 the case rules for header names, media types and methods, and RFC 9535 the overlay JSONPath (a subset). RFC 6749 and 7636 describe the OAuth 2.0 flows the generator writes clients for. RFC 8628 describes the device flow that OAS 3.2 declares and the validator checks; the generator writes no client for it.

### 23.4 Go

19. **The Go Programming Language Specification.** [https://go.dev/ref/spec](https://go.dev/ref/spec)
20. **Go 1.26 Release Notes.** [https://go.dev/doc/go1.26](https://go.dev/doc/go1.26)

### 23.5 Model Context Protocol

21. **Model Context Protocol Specification.** [https://modelcontextprotocol.io/](https://modelcontextprotocol.io/)
22. **Go MCP SDK.** [https://github.com/modelcontextprotocol/go-sdk](https://github.com/modelcontextprotocol/go-sdk)

### 23.6 oastools Documentation

23. **oastools GitHub Repository.** [https://github.com/erraggy/oastools](https://github.com/erraggy/oastools)
24. **oastools API Documentation.** [https://pkg.go.dev/github.com/erraggy/oastools](https://pkg.go.dev/github.com/erraggy/oastools)
25. **oastools Documentation Site.** [https://erraggy.github.io/oastools/](https://erraggy.github.io/oastools/)
26. **Security Policy.** [https://github.com/erraggy/oastools/blob/main/SECURITY.md](https://github.com/erraggy/oastools/blob/main/SECURITY.md)

### 23.7 Package Documentation

| Package | API | Deep dive |
|---------|-----|-----------|
| parser | [pkg.go.dev](https://pkg.go.dev/github.com/erraggy/oastools/parser) | [parser deep dive](packages/parser.md) |
| validator | [pkg.go.dev](https://pkg.go.dev/github.com/erraggy/oastools/validator) | [validator deep dive](packages/validator.md) |
| fixer | [pkg.go.dev](https://pkg.go.dev/github.com/erraggy/oastools/fixer) | [fixer deep dive](packages/fixer.md) |
| converter | [pkg.go.dev](https://pkg.go.dev/github.com/erraggy/oastools/converter) | [converter deep dive](packages/converter.md) |
| joiner | [pkg.go.dev](https://pkg.go.dev/github.com/erraggy/oastools/joiner) | [joiner deep dive](packages/joiner.md) |
| overlay | [pkg.go.dev](https://pkg.go.dev/github.com/erraggy/oastools/overlay) | [overlay deep dive](packages/overlay.md) |
| differ | [pkg.go.dev](https://pkg.go.dev/github.com/erraggy/oastools/differ) | [differ deep dive](packages/differ.md) |
| generator | [pkg.go.dev](https://pkg.go.dev/github.com/erraggy/oastools/generator) | [generator deep dive](packages/generator.md) |
| builder | [pkg.go.dev](https://pkg.go.dev/github.com/erraggy/oastools/builder) | [builder deep dive](packages/builder.md) |
| httpvalidator | [pkg.go.dev](https://pkg.go.dev/github.com/erraggy/oastools/httpvalidator) | [httpvalidator deep dive](packages/httpvalidator.md) |
| walker | [pkg.go.dev](https://pkg.go.dev/github.com/erraggy/oastools/walker) | [walker deep dive](packages/walker.md) |
| oaserrors | [pkg.go.dev](https://pkg.go.dev/github.com/erraggy/oastools/oaserrors) | none |

---

*For the latest documentation, visit the [GitHub repository](https://github.com/erraggy/oastools) or the [documentation site](https://erraggy.github.io/oastools/).*
