<a id="top"></a>

# Parser Package Deep Dive

The [`parser`](https://pkg.go.dev/github.com/erraggy/oastools/parser) package provides parsing for OpenAPI Specification documents, supporting OAS 2.0 through OAS 3.2.1 in YAML and JSON formats.

## Table of Contents

- [Overview](#overview)
- [Key Concepts](#key-concepts)
- [OAS 3.2.0 Features](#oas-320-features)
- [JSON Schema 2020-12 Support](#json-schema-2020-12-support)
- [API Styles](#api-styles)
- [Practical Examples](#practical-examples)
- [Configuration Reference](#configuration-reference)
- [Document Type Helpers](#document-type-helpers)
- [Version-Agnostic Access (DocumentAccessor)](#version-agnostic-access-documentaccessor)
- [Order-Preserving Marshaling](#order-preserving-marshaling)
- [Best Practices](#best-practices)

---

## Overview

The parser can load specifications from local files or remote URLs, resolve external references (`$ref`), validate structure, and preserve unknown fields for forward compatibility. It automatically detects the file format (JSON/YAML) and OAS version.

The root must declare exactly one version field, `swagger` for OAS 2.0 or `openapi` for OAS 3.x. If both are present, parsing returns an error because choosing either version could silently discard fields from the other.

**Key capabilities:**

- Parse files, URLs, readers, or byte slices
- Resolve local and external `$ref` references
- Detect and handle circular references safely
- Enforce configurable resource limits
- Preserve source format for downstream tools

[Back to top](#top)

---

## Key Concepts

### Format Detection

The parser automatically detects format from:

1. File extension (`.json`, `.yaml`, `.yml`)
2. Content inspection (JSON starts with `{` or `[`)
3. Defaults to YAML if unknown

### Unknown Fields Are Kept

Every parser struct carries an `Extra` map. It holds each key of the object that
the struct has no field for: a specification extension (`x-...`) and any other
key, from YAML and from JSON alike. `Responses` is the exception: its `Extra`
holds extensions only, and every other key is a response in `Codes`.

```yaml
components:
  schemas:
    Pet:
      type: object
      x-internal: true   # Extra["x-internal"]
      optional: true     # Extra["optional"], a key no OAS version defines
```

Both keys are written back when the document is marshaled, in either format, so
a field oastools does not model (one added by a later OAS revision, or a
vendor's key written without the `x-` prefix) survives a round trip. The
validator reads some undefined keys from `Extra` to report them, such as
`allowReserved` on a Header Object.

A key is matched exactly as written. `MaxLength` is not `maxLength`: it sets no
field and is kept in `Extra`.

A YAML key is read as the text written, whatever YAML would resolve it to: an
unquoted `200:` is the key `"200"`, `1.10:` is `"1.10"`, and a key written
`null`, `Null`, `NULL` or `~` is that word or that tilde. A key with no text at
all (`? ` with nothing after it, or `!!null ""`) names nothing, so the document
is refused with an error that gives the key's line and column. Quote the key
(`"":`) if an empty name is what is meant.

Before moving an `Extra` map onto another parser type, drop each key that type
has a field for. `parser.Declares[parser.Schema](key)` answers for `OAS2Document`,
`OAS3Document`, `Parameter` and `Schema`, matching the field's name in any letter
case, as `encoding/json` does when the output is read back.

The types' own `UnmarshalJSON` and `UnmarshalYAML` methods, which
`json.Unmarshal` or `yaml.Unmarshal` into a parser type reaches, keep the same
keys. They are not a parse, though, and each library applies its own rules to
the values:

- `encoding/json` matches a field name ignoring case, so there `MaxLength` sets
  the field and is not kept in `Extra`, where a parse keeps it in `Extra` and
  leaves the field unset.
- `encoding/json` returns an error for a value of the wrong type, and for
  `3.0` in an integer field, where a parse reports the first in
  `ParseResult.Errors` and reads the second as 3.
- The YAML library reads `title: 5` as the text `"5"`, where a parse reports
  it.
- The YAML library takes a mapping key that it resolves to null (`null`, `Null`,
  `NULL`, `~`, or a key with no text) as no key at all, so `yaml.Unmarshal`
  into a parser type leaves that entry out and returns no error, where a parse
  keeps the key under the text written and refuses a key with no text (#922).
  Parse the document (`parser.ParseWithOptions`) when such a key may be
  present, or quote it.
- The YAML library takes an unquoted `<<` as a merge key also where it is a
  value, and builds nothing for one that goes into a field of type `any` or into
  `Extra`. The types with an `UnmarshalYAML` method of their own (`Schema`,
  `Operation`, `Components`, `Response`, `Responses`, `Server`,
  `ServerVariable`, `Encoding` and `Discriminator`) put the text back, so
  `enum: [<<, a]` and `default: <<` in a schema are read as written. They leave
  an object as the library built it where its keys do not say what each value is,
  such as one key spelled two ways (`{0x1: a, 1: <<}`) or two merge keys in one
  object, and a field or an extension unset where a merge has a null for it.
  Otherwise they go by the library's default rules for merges: with
  `mergekey.WithConflicts("last")`, a list or an object that holds a `<<` and is
  replaced by a merged one can put its `<<` into that one. The fields of the
  other types lose it with no error: a `Parameter` reads `example: <<` as unset.
  Parse the document, or quote it (`"<<"`).
- An anchor that holds itself is refused, as is a schema, an operation or an
  encoding nested deeper than 10,000 levels once its aliases are followed.

Every `UnmarshalYAML` of an exported type in the package has the signature
`UnmarshalYAML(unmarshal func(any) error) error`. Before v1.77.0 those of
`Schema`, `Operation`, `Components`, `Response`, `Server`, `ServerVariable` and
`Discriminator` took a `*yaml.Node`. Code that called one of them with a node
calls `node.Decode(&schema)` instead.

### Discriminator Dialects

OAS 2.0 spells a Schema Object's discriminator as a bare string naming the
property; OAS 3.0+ uses an object with `propertyName` and an optional `mapping`.
Both decode into `*Discriminator`, and `StringForm` records which spelling the
document used:

```go
pet := doc.Definitions["Pet"]          // OAS 2.0: discriminator: petType
pet.Discriminator.PropertyName          // "petType"
pet.Discriminator.StringForm            // true
```

Marshaling reproduces the form it was given, so a 2.0 document is not silently
rewritten into the 3.x object form on a round trip. `Mapping` and any `x-*`
extensions have no representation in the string form and are dropped when
`StringForm` is set.

The parser accepts either dialect regardless of version, because a Schema Object
is decoded before the document version is known to it. Rejecting the form that is
wrong for the version is the validator's job, and re-spelling it for a target
version is the converter's.

### Response Descriptions

A Response's `description` is REQUIRED before OAS 3.2, and `""` is a valid one. Every decoder sets `Response.EmptyDescription` when the document writes `""`, and the marshalers write it back; call `HasDescription()` and not `Description != ""`. A `Response` built in Go with neither field set has no description.

### Encoding allowReserved

From OAS 3.2 an Encoding Object that writes `allowReserved`, `false` included, has its `contentType` ignored under `multipart/form-data` and `application/x-www-form-urlencoded`. Every decoder sets `Encoding.AllowReservedFalse` when the document writes `false`, and the marshalers write it back; call `HasAllowReserved()` to ask whether the field has a value. A null is no value, and an `Encoding` built in Go with neither field set has none. `Parameter.AllowReserved` has no such flag: there `false` reads as absent and is not written back.

### Server Variable Defaults

A Server Variable's `default` is REQUIRED and a string, so `""` is a valid default. Every decoder sets `ServerVariable.DefaultAbsent` when the key is missing or is not a string; call `HasDefault()` and not `Default != ""`. A `ServerVariable` built in Go leaves `DefaultAbsent` false, so its default is whatever `Default` holds. `DefaultAbsent` is not a serialized field: the JSON and YAML marshalers leave `default` out when it is absent and write it, even as `""`, when it is present, so a round trip keeps the difference. Copy with `DeepCopy()` as for any parser type.

### Callback References

A `callbacks` entry is either a [Callback Object](https://spec.openapis.org/oas/v3.2.0.html#callback-object)
or a [Reference Object](https://spec.openapis.org/oas/v3.2.0.html#reference-object).
Both positions that hold one are typed `Map[string, Callback Object | Reference Object]`:
[Operation](https://spec.openapis.org/oas/v3.2.0.html#operation-callbacks) and
[Components](https://spec.openapis.org/oas/v3.2.0.html#components-callbacks).
The [JSON Schema](https://spec.openapis.org/oas/3.2/schema/2025-09-17) tells the
two apart by the presence of a `$ref` key (`callbacks-or-reference` is
`if: {required: [$ref]}, then: reference, else: callbacks`), and declares nine
such unions in all.

Eight of the nine are objects with fixed field names, so each is modeled here as a
struct with a `Ref` field. The Callback Object is the exception: it is an open map
keyed by user-authored runtime expressions, so `Callback` is a map type, and a map
type has no field to hold `$ref`.

The reference form therefore lands on a parallel field, on both `Operation` and
`Components`:

```go
op.Callbacks     // map[string]*Callback:  the Callback Object form
op.CallbackRefs  // map[string]*Reference: the Reference Object form
```

```yaml
callbacks:
  onPetCreated:                                      # → Callbacks
    '{$request.query.callbackUrl}': { post: ... }
  onPetShipped:                                      # → CallbackRefs
    $ref: '#/components/callbacks/shipped'
```

A name appears in one map or the other, never both. Marshaling merges them back
into the single `callbacks` object, so a document round trips with the reference
verbatim; a value assembled in Go that puts one name in both maps is a marshaling
error rather than a silent choice between the forms.

**Reading only `Callbacks` misses the referenced ones.** Anything counting
callbacks, or collecting the components a document depends on, has to read both.
The `walker` package inherits the split: it reports the reference form to its ref
handler as a `callback` node type rather than to its callback handler, so a
traversal registering only the callback handler has the same gap. See that
package's deep dive for the handler pairing.

Enabling `ResolveRefs` replaces a resolvable callback reference with what it
points at, the way it does for every other reference form, and `CallbackRefs` is
then left holding only the references that could not be resolved.

### Reference Resolution

External `$ref` values are resolved when `ResolveRefs` is enabled:

| Reference Type | Example | Security |
|---------------|---------|----------|
| Local | `#/components/schemas/User` | Always allowed |
| File | `./common.yaml#/schemas/Error` | Confined to the base directory, symlinks included. Only for file input, or bytes and readers with `WithBaseDir`; never for URL input |
| HTTP/HTTPS | `https://example.com/schemas.yaml` | Opt-in via `WithResolveHTTPRefs` |

A local reference is read as the JSON Pointer its fragment denotes (RFC 6901): as written first, then percent-decoded, so `#/components/schemas/P%65t` and `#%2Fcomponents%2Fschemas%2FPet` both resolve, and so does a pointer into a schema (`#/components/schemas/Pet/properties/name`). Only `#` is the document root; `#/` names the member `""`.

### What a Reference Resolves To

What a document resolves to depends on the document alone, never on the order a map is ranged in, so every parse gives the same result. Each `$ref` is replaced by its target as written, itself resolved by the same rule, and keys written beside the `$ref` are dropped.

```yaml
paths:
  /node:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {$ref: '#/components/schemas/Node'}
components:
  schemas:
    Node:
      type: object
      properties:
        next: {$ref: '#/components/schemas/Node', description: the next node}
    Chain: {$ref: '#/components/schemas/Name'}
    Name: {type: string}
```

- **A self-reference**: a `$ref` met while its target is already being expanded around it closes a cycle and is left exactly as written, siblings included. The response schema becomes `Node` with `next` left as `{$ref: '#/components/schemas/Node', description: the next node}`.
- **Where a schema is declared** is not inside its own expansion, so `components.schemas.Node` gets `Node` inlined once at `next`, with the `$ref` left one level further down.
- **A cycle through several schemas** (`A` to `B` to `C` to `A`) is unrolled from wherever it is entered until it returns to a schema already on the way.
- **A chain**: `Chain` becomes `{type: string}`, the end of the chain. Each link of a chain is on the way as well, so given `X: {$ref: Y}` and `Y: {properties: {back: {$ref: X}}}`, a use of `X` becomes `Y` with `back` left as `{$ref: X}`.
- **Keys beside a `$ref`** that is replaced, such as a `description`, are dropped, whatever the OAS version. In OAS 3.1 they carry meaning (a Reference Object's `summary` and `description` override the target's, and a Schema Object's other keywords apply beside its `$ref`), so `{$ref: '#/components/schemas/Name', description: a name}` resolves to `{type: string}`, losing the description.
- **A Path Item `$ref`** under `paths`, `webhooks` or `components.pathItems` puts a copy of each operation where the `$ref` was. `Operation.ResolvedFrom` holds the reference it was copied from (`#/components/pathItems/Pets`, the last one of a chain), so a check over all operations can count it once. It is empty on an operation the document writes in place, and never written to JSON or YAML.
- **A target used in many places** resolves to the same value at each. With `ResolveRefs`, a target that is not on a cycle and leads to none is one value shared by every place in `ParseResult.Data`.
- **A target that leads to a cycle without being on one** is inlined at each use, holding the cycle unrolled as above.
- **`#`** (the whole document) is never inlined.
- **A `$ref` that names nothing**, or names a value that is not an object, is left exactly as written, with a warning naming it.

A `$ref` left in place because it closes a cycle, or because it is `#`, adds the circular references warning to `result.Warnings`.

A resolved document shares values between the places that use one target. In `ParseResult.Data`, a target that is neither on a cycle nor leads to one is one value at every use. In the typed `Document` each use has its own `Schema`, but they share the values the `Schema` holds as written: the `Enum` slice, the `Example` and `Default` values, and the values in `Extra`. A caller that changes a resolved document in place, through any of those, should take `DeepCopy()` first (see [Safe Document Mutation with DeepCopy](#safe-document-mutation-with-deepcopy)), or the change shows at every use. The `fixer`, `converter`, `joiner` and `overlay` packages never write through a shared value, but two of their results hand the shared values on: `converter.ConvertParsed` to the same version returns the source's own `Document`, and a joined document's schemas are the sources' own, enum, example, default and extension values included. A caller editing either result in place should take `DeepCopy()` first as well.

### Bounded Resolution

When the resolved document would hold more than `MaxResolvedNodes` values, nest deeper than `MaxRefDepth`, or need more external documents than `MaxCachedDocuments`, it is returned exactly as written, with one warning naming the limit, never partly inlined. A `$ref` to itself (`A: {$ref: '#/components/schemas/A'}`) stays as written, while 30 schemas that each refer twice to the one before describe 2^30 values and hit the node limit.

The values are counted before anything is copied, as the resolved document would hold them. A `$ref` left in place is copied at each use with the keys written beside it, so it counts as one value with every value beside it, and those values are held to `MaxRefDepth` like any other. The count follows the document only as deep as `MaxRefDepth`, and a value past it counts as one, so a document past both limits reports the node limit when the values within the depth limit pass it, and the depth limit otherwise. Either way the count stops at the node limit, and it reads one value for each value it counts, except that a chain of references (a `$ref` to a `$ref`) that leads to a cycle through a schema holding no `$ref` is followed one link at a time at each use, so a use of one costs up to the depth limit in links. Any other chain, a ring of references included, is read once, whether it ends in a schema, in a `$ref` left as written, or past the depth limit.

In this document `X` is a `$ref` to the whole document, so it is left in place with `x-note` beside it:

```yaml
components:
  schemas:
    X:
      $ref: '#'
      x-note: {a: 1, b: 2}
    U:
      properties:
        u0: {$ref: '#/components/schemas/X'}
        u1: {$ref: '#/components/schemas/X'}
```

`X` counts four values (`X`, `x-note`, `a` and `b`) where it is declared and at each use, twelve in all.

The external document limit counts the distinct documents the references name that load; one that fails to load is reported and not counted. Where `a.yaml` and `b.yaml` exist and `missing.yaml` does not, this document loads two:

```yaml
components:
  schemas:
    A: {$ref: './a.yaml'}
    B: {$ref: './b.yaml'}
    M: {$ref: './missing.yaml'}
```

With `WithMaxCachedDocuments(1)` it is returned as written with the `cached_documents` warning; with `WithMaxCachedDocuments(2)`, `A` and `B` resolve and the warning says `missing.yaml` could not be read.

A file is known by its absolute path, so `./a.yaml` and the absolute path of the same file count once. A symbolic link within the base directory whose target is a relative path (one whose target is an absolute path is refused as escaping the base, even when that path lies inside it), or a different letter case on a file system that ignores case, is a second spelling the path does not reveal, so here `L` and `C` each count as a document apart from `A`:

```yaml
components:
  schemas:
    A: {$ref: './a.yaml'}
    L: {$ref: './link-to-a.yaml'}  # a symbolic link to a.yaml
    C: {$ref: './A.yaml'}          # a.yaml again where file names ignore case
```

### Resource Limits

| Limit | Default | Description |
|-------|---------|-------------|
| `MaxRefDepth` | 100 | Maximum nested `$ref` resolution depth |
| `MaxCachedDocuments` | 100 | Maximum distinct external documents that load; one that fails to load is not counted |
| `MaxResolvedNodes` | 5,000,000 | Maximum values a resolved document may hold; beyond it the document is returned as written with a warning |
| `MaxFileSize` | 10MB | Maximum file size for external references |

[Back to top](#top)

---

## OAS 3.2.0 Features

The parser models the full set of fixed fields OAS 3.2.0 added over 3.1.1. The
sections below cover the ones with behavior worth explaining; the complete list is
in `parser/doc.go`. Fields added in v1.59.0 include Tag `summary`/`parent`/`kind`,
Server `name`, Response `summary`, the Media Type and Encoding sequential-media-type
fields, Example `dataValue`/`serializedValue`, the Security Scheme and OAuth device
authorization fields, Discriminator `defaultMapping`, XML `nodeType`, and Parameter
`in: "querystring"`.

### Document Identity ($self)

The `$self` field provides a canonical URL for the document:

```go
result, _ := parser.ParseWithOptions(parser.WithFilePath("api.yaml"))
doc, _ := result.OAS3Document()

if doc.Self != "" {
    fmt.Printf("Document identity: %s\n", doc.Self)
}
```

### Additional HTTP Methods (additionalOperations)

Custom HTTP methods beyond the standard set can be defined via `additionalOperations`:

```go
pathItem := doc.Paths["/resource"]
for method, op := range pathItem.AdditionalOperations {
    fmt.Printf("Custom method %s: %s\n", method, op.OperationID)
}

// Use GetOperations to get all operations including custom methods
allOps := parser.GetOperations(pathItem, parser.OASVersion320)
```

`GetOperations` returns a custom method under its bare name, but the document holds it under `additionalOperations`. Build a path segment with `parser.OperationPathSegment(pathItem, method, op)`, which returns `additionalOperations.PURGE` for a custom method and `get` for a standard one. It compares the operation, not just the key, because `GetOperations` ignores `additionalOperations` below 3.2. At 3.2 it leaves out an entry keyed by a fixed-field method's own lowercase name (`get`), so it never takes that field's place. The specification forbids an `additionalOperations` entry for a method a fixed field defines (for example `POST`), and the validator reports a key naming one ignoring case, so `get` is reported too.

### Reusable Media Types (components/mediaTypes)

Media type definitions can be defined once and referenced:

```go
if doc.Components != nil && doc.Components.MediaTypes != nil {
    for name, mediaType := range doc.Components.MediaTypes {
        fmt.Printf("Media type %s: %v\n", name, mediaType.Schema)
    }
}
```

### QUERY Method

OAS 3.2.0 adds native support for the QUERY HTTP method:

```go
if pathItem.Query != nil {
    fmt.Printf("QUERY operation: %s\n", pathItem.Query.OperationID)
}
```

[Back to top](#top)

---

## JSON Schema 2020-12 Support

The parser supports all JSON Schema Draft 2020-12 keywords used in OAS 3.1+:

### Boolean Schemas

A schema may be written as a bare boolean rather than an object. `true` accepts
every instance and `false` accepts none, and both are legal anywhere a Schema
Object is expected:

```yaml
components:
  schemas:
    Anything: true
    Nothing: false
    Unconstrained: {}       # an object schema with no keywords, NOT `true`
```

`Schema` is a struct, so the boolean is recorded on a field of its own and read
back through a method rather than by comparing against a value:

```go
value, isBool := doc.Components.Schemas["Anything"].IsBool()
// value == true, isBool == true

value, isBool = doc.Components.Schemas["Unconstrained"].IsBool()
// value == false, isBool == false
```

The two returns are independent, and conflating them is the mistake to avoid:
`(false, false)` is an ordinary object schema, while `(false, true)` is the
boolean schema `false`, which accepts nothing. Construct one with
`NewBoolSchema(true)`.

An empty object and `true` are different schemas, and marshaling reproduces the
form it was given so a round trip does not silently swap one for the other. Every
other field is meaningless alongside the boolean form and is dropped when it is
set, since a boolean schema has no keywords by definition.

The form is valid only for OAS 3.1+, which adopt the 2020-12 dialect. The parser
accepts it at any version, because a Schema Object is decoded before the document
version is known to it; the validator rejects it for 3.0 and 2.0.

### Content Keywords

For schemas representing encoded content:

| Keyword | Type | Description |
|---------|------|-------------|
| `contentEncoding` | `string` | Encoding (e.g., "base64", "base32") |
| `contentMediaType` | `string` | Media type of decoded content |
| `contentSchema` | `*Schema` | Schema for decoded content |

```go
schema := doc.Components.Schemas["EncodedData"]
if schema.ContentEncoding != "" {
    fmt.Printf("Encoding: %s, Media type: %s\n",
        schema.ContentEncoding, schema.ContentMediaType)
}
```

### Unevaluated Keywords

For strict validation of object and array schemas:

| Keyword | Type | Description |
|---------|------|-------------|
| `unevaluatedProperties` | `any` | `*Schema`, `[]*Schema` (OAS 2.0 tuple form), or `bool` for uncovered properties |
| `unevaluatedItems` | `any` | `*Schema`, `[]*Schema` (OAS 2.0 tuple form), or `bool` for uncovered array items |

Every decode path promotes these to `*Schema` or, for the OAS 2.0 tuple form,
`[]*Schema`, so a parsed document never leaves a raw `map[string]any` here (only
a hand-constructed one can). Never type-assert to `*parser.Schema` alone: that
drops the tuple form. Three cases cover a parsed document:

```go
schema := doc.Components.Schemas["StrictObject"]
switch v := schema.UnevaluatedProperties.(type) {
case *parser.Schema:
    // Typed schema
    fmt.Printf("Unevaluated properties must match: %s\n", v.Ref)
case []*parser.Schema:
    // OAS 2.0 tuple form: one schema per position
    for i, s := range v {
        fmt.Printf("unevaluatedProperties[%d] must match: %s\n", i, s.Ref)
    }
case bool:
    // Boolean value: false disallows, true allows any
    fmt.Printf("Unevaluated properties allowed: %v\n", v)
default:
    // nil or unexpected type
    fmt.Println("No unevaluatedProperties constraint")
}
```

### Array Index References

JSON Pointer references now support array indices per RFC 6901:

```yaml
# Example: Reference the first parameter's schema
$ref: '#/paths/~1users/get/parameters/0/schema'
```

The resolver handles:

- Valid indices: `0`, `1`, `2`, etc.
- Out-of-bounds errors with descriptive messages
- Non-numeric index errors

[Back to top](#top)

---

## API Styles

See also: [Basic example](https://pkg.go.dev/github.com/erraggy/oastools/parser#example-package), [Functional options example](https://pkg.go.dev/github.com/erraggy/oastools/parser#example-package-FunctionalOptions), [Reusable parser example](https://pkg.go.dev/github.com/erraggy/oastools/parser#example-package-ReusableParser) on pkg.go.dev

### Functional Options (Recommended)

```go
result, err := parser.ParseWithOptions(
    parser.WithFilePath("openapi.yaml"),
    parser.WithValidateStructure(true),
    parser.WithResolveRefs(true),
)
if err != nil {
    log.Fatal(err)
}
```

### Struct-Based (Reusable)

```go
p := parser.New()
p.ResolveRefs = false
p.ValidateStructure = true

result1, _ := p.Parse("api1.yaml")
result2, _ := p.Parse("api2.yaml")
```

### Alternative Input Sources

```go
// From URL
result, _ := parser.ParseWithOptions(
    parser.WithFilePath("https://example.com/api/openapi.yaml"),
)

// From reader
result, _ := p.ParseReader(reader, "config.yaml")

// From bytes
result, _ := p.ParseBytes(data, "inline.yaml")
```

[Back to top](#top)

---

## Practical Examples

### Basic File Parsing

```go
result, err := parser.ParseWithOptions(
    parser.WithFilePath("openapi.yaml"),
)
if err != nil {
    log.Fatal(err)
}
if len(result.Errors) > 0 {
    fmt.Printf("Parse errors: %d\n", len(result.Errors))
}
fmt.Printf("Parsed %s v%s\n", result.Version, result.OASVersion)
```

Check both, because they answer different questions. A returned `err` means no
document was produced: the input could not be read (a missing file, a failed
fetch, a size limit) or could not be decoded (malformed YAML or JSON, an
unsupported version). A document that decodes but breaks a rule of the
specification comes back with the problem in
`result.Errors`: an invalid response status code is one of those, and so is a
`responses` object that is present and holds no response (checked for the
operations under `paths` and `webhooks`; the `validator` package also covers
callbacks and component path items). Treating a
nil `err` as "this document is valid" misses every structural fault.

A structure error about something under `paths` or `webhooks` is a
`*parser.StructureError`, which carries a `Kind`, the dot-joined `Path` and the
`Message` (use `errors.As`). `Path` is whole, while a message quotes a long path
or value in part, so two errors can have one message and still differ in `Path`.
The rest, about the document as a whole, are plain errors.

The first 100,000 structure errors are listed, and at most about 64 MiB of them,
since the author of a document chooses how many it has. When there are more, the
last entry is a `*parser.OmittedStructureErrors`, which holds how many are not
listed (`Total`) and how many of those are of each kind (`Kinds`):

```go
var omitted *parser.OmittedStructureErrors
if n := len(result.Errors); n > 0 && errors.As(result.Errors[n-1], &omitted) {
    fmt.Printf("%d errors listed, %d more\n", n-1, omitted.Total)
}
```

A YAML syntax error in the returned `err` is the YAML library's own, and its position can be read from it:

```go
var syntax *yaml.LoadError // go.yaml.in/yaml/v4
if errors.As(err, &syntax) {
    fmt.Println(syntax.Message, syntax.Mark.Line, syntax.Mark.Column)
}
```

`Mark.Line` is 0 when the library names no position. Before v1.78.0 these were the fields `Err`, `Line` and `Column`. The wording of a message is the library's and can change with its version, so do not compare it.

The limit is fixed: no option changes it. An error that a value of the wrong type
explains is neither listed nor counted.

A value of the wrong type for its field is also reported in `result.Errors`, and
the document is returned **without** the value. Check
`result.InvalidTypeError()` before writing the document out or enforcing what it
says; these errors match `parser.ErrInvalidType`. At most 1000 are listed, and a
last entry counts the rest. To tell a field that was written with the wrong type
from a missing one, ask `result.InvalidTypePositions().Has(path)`, which knows of
every such value, listed or not. Under a long path, `Has(path, "name")` asks about
a field without building the field's path. A walk that holds its place as parts can
ask with `HasAt` and `EntriesAt`, which take a `parser.PositionPath` (a type that adds
its text to a hash and gives its length) and need no path text at all. A key may hold a dot, so two positions can have
one path: a header named `A.content` is at the path of the `content` of a header
named `A`.

`info.version` is the exception. `version: 1.10` without quotes is read as the
string `"1.10"`, with a warning in `result.Warnings`, because nothing in a
specification acts on that value.

**Limitation:** only the document being parsed is type checked. A value of the
wrong type that `$ref` resolution brings in from another file or URL is left out
of the resolved document with no error.

**Limitation:** a number is checked as a `float64` holds it. For an integer field,
a fraction too small to survive that, such as `maxLength: 3.00000000000000001`,
can be read as the integer beside it.

The other entries come from structure validation, which
`WithValidateStructure(false)` turns off (type errors are reported either way).
Disable it and the structural findings go with it; the `validator` package
reports them independently.

### HTTP Reference Resolution

A document fetched over HTTP never resolves file refs. Its relative refs resolve against its own URL, on the same host.

See also: [HTTP refs example](https://pkg.go.dev/github.com/erraggy/oastools/parser#example-package-ParseWithHTTPRefs), [Parse from URL example](https://pkg.go.dev/github.com/erraggy/oastools/parser#example-package-ParseFromURL) on pkg.go.dev

```go
result, err := parser.ParseWithOptions(
    parser.WithFilePath("openapi.yaml"),
    parser.WithResolveRefs(true),          // HTTP refs need resolution on
    parser.WithResolveHTTPRefs(true),      // Enable HTTP refs
    parser.WithInsecureSkipVerify(true),   // For self-signed certs
)
```

### Custom Resource Limits

```go
result, err := parser.ParseWithOptions(
    parser.WithFilePath("large-api.yaml"),
    parser.WithResolveRefs(true), // Limits apply only when resolving
    parser.WithMaxRefDepth(50),
    parser.WithMaxCachedDocuments(200),
    parser.WithMaxFileSize(20*1024*1024), // 20MB
)
```

### Safe Document Mutation with DeepCopy

See also: [DeepCopy example](https://pkg.go.dev/github.com/erraggy/oastools/parser#example-package-DeepCopy) on pkg.go.dev

```go
result, _ := parser.ParseWithOptions(parser.WithFilePath("api.yaml"))

// Get the typed document
doc, _ := result.OAS3Document()

// Deep copy before mutation
docCopy := doc.DeepCopy()
docCopy.Info.Title = "Modified API"

// Original unchanged
fmt.Println(doc.Info.Title) // Original title
```

A map entry written with no value keeps its key in a parse and in a copy, so check for nil when ranging a map of pointers:

```yaml
components:
  schemas:
    Pet: {type: object}
    Draft:          # doc.Components.Schemas["Draft"] is nil
```

### Copying Individual Fields

`DeepCopy()` copies a whole object. When building an object field by field from
an existing one, two fields need an explicit copy, since assigning them directly
leaves both objects sharing the same map or slice:

```go
target.Extra = parser.DeepCopyExtensions(source.Extra)
target.Security = parser.DeepCopySecurityRequirements(source.Security)
```

Both copy nil to nil and empty to empty, so an object with no extensions does not gain an empty map, and an operation's `security: []` (no security) does not turn into a missing `security` (inherit the document's).

To carry one key of an `Extra` map rather than the whole map, copy its value:

```go
if target.Extra == nil {
    target.Extra = make(map[string]any)
}
target.Extra["x-owner"] = parser.DeepCopyExtensionValue(source.Extra["x-owner"])
```

Both extension copies copy the values the parsers decode (maps, slices and scalars) deeply, and keep a nil list or map nil. A value of another Go type, set from code, is carried as it is, so the copy and the source share it.

[Back to top](#top)

---

## Configuration Reference

### Functional Options

| Option | Description |
|--------|-------------|
| `WithFilePath(path)` | File path or URL to parse |
| `WithBytes(data []byte)` | Parse from byte slice |
| `WithReader(r io.Reader)` | Parse from an io.Reader |
| `WithResolveRefs(bool)` | Enable `$ref` resolution (default: false) |
| `WithBaseDir(dir string)` | Directory file refs resolve against for `WithBytes` and `WithReader` (default: none, file refs refused) |
| `WithResolveHTTPRefs(bool)` | Enable HTTP/HTTPS ref resolution (default: false) |
| `WithValidateStructure(bool)` | Validate document structure during parsing |
| `WithInsecureSkipVerify(bool)` | Skip TLS verification for HTTPS refs |
| `WithSourceMap(enabled bool)` | Enable source map tracking for line/column info |
| `WithPreserveOrder(enabled bool)` | Preserve original field ordering from source |
| `WithUserAgent(ua string)` | Custom User-Agent for HTTP requests |
| `WithHTTPClient(client *http.Client)` | Custom HTTP client for remote refs |
| `WithMaxRefDepth(n)` | Max nested ref depth (default: 100) |
| `WithMaxCachedDocuments(n)` | Max distinct external documents that load (default: 100) |
| `WithMaxResolvedNodes(n)` | Max values a resolved document may hold (default: 5,000,000) |
| `WithMaxFileSize(n)` | Max file size in bytes (default: 10MB) |
| `WithMaxInputSize(size int)` | Max input size in bytes; a file path must name a regular file or a pipe |
| `WithSourceName(name string)` | Override source name for bytes/reader input |

### ParseResult Fields

| Field | Type | Description |
|-------|------|-------------|
| `Document` | `any` | Parsed document (OAS2Document or OAS3Document) |
| `Version` | `string` | Raw version string from document |
| `OASVersion` | `OASVersion` | Parsed version constant |
| `SourceFormat` | `SourceFormat` | Detected format (JSON or YAML) |
| `SourcePath` | `string` | Original file path |
| `Errors` | `[]error` | Structural faults in a document that was produced; a document that could not be read or decoded comes back as the returned error instead |
| `Warnings` | `[]string` | Non-fatal warnings |
| `SourceMap` | `*SourceMap` | Line and column of each node, when `WithSourceMap(true)` is set |

### Source Map Lookups

With `WithSourceMap(true)`, `ParseResult.SourceMap` answers line and column for a node. Use `GetPath` with the dot-joined path the validator, fixer, converter, differ, joiner and generator report (`paths./v1.0/pets.get.responses.200`); it reads each segment against the keys the document holds, so a key holding a dot is still one key. `Get` takes the map's own notation, which `SourceMapChildPath` builds one key at a time (`SourceMapChildPath("$", "x-team.owner")` names that one key, where `GetPath("x-team.owner")` reads the nested `owner` under `x-team` when the document has both). A path that names nothing returns a zero `SourceLocation`, which `IsKnown()` reports. The map holds the document parsed alone: with references resolved too, a path inside what an external document supplied has no location. See `ExampleSourceMap_GetPath`.

[Back to top](#top)

---

## Document Type Helpers

See also: [Document type helpers example](https://pkg.go.dev/github.com/erraggy/oastools/parser#example-package-DocumentTypeHelpers) on pkg.go.dev

ParseResult provides convenient methods for version checking and type assertion:

```go
result, _ := parser.ParseWithOptions(parser.WithFilePath("api.yaml"))

// Version checking
if result.IsOAS2() {
    fmt.Println("This is a Swagger 2.0 document")
}
if result.IsOAS3() {
    fmt.Println("This is an OAS 3.x document")
}

// Safe type assertion
if doc, ok := result.OAS3Document(); ok {
    fmt.Printf("API: %s v%s\n", doc.Info.Title, doc.Info.Version)
}
if doc, ok := result.OAS2Document(); ok {
    fmt.Printf("Swagger: %s v%s\n", doc.Info.Title, doc.Info.Version)
}
```

[Back to top](#top)

---

## Version-Agnostic Access (DocumentAccessor)

See also: [DocumentAccessor example](https://pkg.go.dev/github.com/erraggy/oastools/parser#example-package-DocumentAccessor) on pkg.go.dev

For code that needs to work uniformly across both OAS 2.0 and 3.x documents without type switches, use the `DocumentAccessor` interface:

```go
result, _ := parser.ParseWithOptions(parser.WithFilePath("api.yaml"))
if accessor := result.AsAccessor(); accessor != nil {
    // These methods work identically for both versions
    for path := range accessor.GetPaths() {
        fmt.Println("Path:", path)
    }

    // GetSchemas() abstracts the difference:
    // - OAS 2.0: returns doc.Definitions
    // - OAS 3.x: returns doc.Components.Schemas
    for name := range accessor.GetSchemas() {
        fmt.Println("Schema:", name)
    }

    // Get the $ref prefix for schema references
    fmt.Println("Prefix:", accessor.SchemaRefPrefix())
}
```

### DocumentAccessor Methods

| Method | OAS 2.0 Source | OAS 3.x Source |
|--------|---------------|----------------|
| `GetInfo()` | `doc.Info` | `doc.Info` |
| `GetPaths()` | `doc.Paths` | `doc.Paths` |
| `GetSchemas()` | `doc.Definitions` | `doc.Components.Schemas` |
| `GetSecuritySchemes()` | `doc.SecurityDefinitions` | `doc.Components.SecuritySchemes` |
| `GetParameters()` | `doc.Parameters` | `doc.Components.Parameters` |
| `GetResponses()` | `doc.Responses` | `doc.Components.Responses` |
| `SchemaRefPrefix()` | `#/definitions/` | `#/components/schemas/` |

[Back to top](#top)

---

## Order-Preserving Marshaling

The parser can preserve original field ordering from source documents, enabling deterministic output for hash-based caching and diff-friendly serialization.

### Why It Matters

1. **Hash stability**: When caching parsed specs by content hash, roundtrip through parse-then-marshal should produce identical output. Without preserved order, map iteration order causes non-deterministic output.

2. **Diff-friendly**: Editing and re-serializing specs should minimize diffs. Alphabetical reordering of all keys makes diffs noisy and hard to review.

3. **Human readability**: Authors typically place important fields like `openapi`, `info`, and `paths` at the top. Preserving this order maintains the document's logical structure.

### How It Works

When `WithPreserveOrder(true)` is enabled:

1. **Source tree storage**: The parser stores the original `yaml.Node` tree alongside the typed document
2. **Key order extraction**: During marshal, keys are extracted from source nodes in original order
3. **Extra key handling**: Keys added during processing (not in source) are sorted alphabetically and appended
4. **Performance**: O(n) with hash-based indexing for child node lookup

### When to Use It

| Use Case | Recommendation |
|----------|----------------|
| Hash-based caching | Enable - ensures roundtrip identity |
| CI pipelines comparing output | Enable - deterministic output |
| Version control of specs | Enable - cleaner diffs |
| One-off validation | Disable - lower memory overhead |
| Programmatic construction | N/A - no source order available |

### Code Examples

**Parsing with order preservation:**

```go
result, err := parser.ParseWithOptions(
    parser.WithFilePath("openapi.yaml"),
    parser.WithPreserveOrder(true),
)
if err != nil {
    log.Fatal(err)
}

// Check if order information is available
if result.HasPreservedOrder() {
    fmt.Println("Order was preserved from source")
}
```

**JSON output with preserved order:**

```go
// Compact JSON
jsonBytes, err := result.MarshalOrderedJSON()

// Indented JSON
jsonIndented, err := result.MarshalOrderedJSONIndent("", "  ")
```

**YAML output with preserved order:**

```go
yamlBytes, err := result.MarshalOrderedYAML()
```

With order preserved, `MarshalOrderedYAML` writes a floating point number with no fraction as a whole number: `1.0` is written `1`, and `1000000.0` is written `1000000`, where the fallback below writes `1e+06`. A floating point number of 2^53 or more, or of -2^53 or less, is written with an exponent (`9.223372036854776e+18`), and an infinity or a NaN as `.inf`, `-.inf` or `.nan`. Releases before v1.78.0 wrote a tag before such numbers (`!!float 1`).

### Fallback Behavior

When `PreserveOrder` is not enabled (or for programmatically constructed documents), the ordered marshal methods fall back to standard marshaling:

- **JSON**: Uses `encoding/json` which sorts map keys alphabetically
- **YAML**: Uses `go.yaml.in/yaml/v4` which also sorts keys alphabetically

This ensures deterministic output in all cases, just without preserving the original order.

### Text With an Indented First Line

`MarshalOrderedYAML` writes such a string so that it is read back as it was, with or without `PreserveOrder`. Most strings that hold a line break are written as a block, and one whose text begins with a space or a tab needs its indentation width in the header of the block:

```yaml
description: |4-

      an indented first line
    and a second one
```

A block written by hand may leave the width out, also where its first line with text begins with a tab. Each value here is the same string, a tab and `text`:

```yaml
info:
  x-plain: |-
    	text
  x-stated: |2-
    	text
  x-quoted: "\ttext"
```

Earlier releases of oastools refused the first with `found a tab character where an indentation space is expected`. oastools writes this string in quotes, since it holds no line break. With a line break at its end, `"\ttext\n"`, it is written as a block that states the width.

`yaml.Marshal` of a document, or of any object of one, writes such a string the same way, as for the string `"\t\nb"` here:

```go
op := &parser.Operation{
    Description: "\t\nb",
    Security:    []parser.SecurityRequirement{},
}
data, err := yaml.Marshal(op) // description: |4-
```

With the YAML library of earlier releases it wrote some of these strings without the width, or with a wrong one, so that the text was refused or read back without its indentation. Before that it returned an error for this operation, because its `Security` is empty and not nil. It returns none now, for this operation or for the other objects it used to refuse:

- a `Responses`
- an `Operation` whose `Security`, `Consumes` or `Produces` is empty and not nil
- an `OAS3Document` whose `Webhooks`, or a `SecurityScheme` whose `Scopes`, is empty and not nil
- an `Operation` or a `Components` with an entry in `CallbackRefs`
- any object that holds one of these, up to the whole document

Which call writes a document depends on what is to be written:

| To write | Call |
|---|---|
| A document that was not changed, in the key order of its source | `result.MarshalOrderedYAML()` with `PreserveOrder`, which writes `result.Data` |
| A document that was changed, parsed without `PreserveOrder` | `result.MarshalOrderedYAML()`, which writes `result.Document` |
| A document that was changed, parsed with `PreserveOrder`, or one held on its own | `(&parser.ParseResult{Document: doc}).MarshalOrderedYAML()` |

With `PreserveOrder`, a field set in `result.Document` is **not** in the output of `result.MarshalOrderedYAML()`. A change made inside a map or a list that `Document` and `Data` share (in an extension, `example`, `default` or `enum`) is:

```go
doc.Info.Title = "New"                              // not in the output
doc.Info.Extra["x-a"] = "new"                       // not in the output
doc.Info.Extra["x-b"].(map[string]any)["k"] = "new" // in the output
```

### Memory Overhead

Enabling `PreserveOrder` stores an additional `*yaml.Node` tree in the `ParseResult`. For typical API specs:

| Spec Size | Approximate Overhead |
|-----------|---------------------|
| Small (<1KB) | ~2-5KB |
| Medium (10-50KB) | ~20-100KB |
| Large (>100KB) | ~200KB+ |

For most use cases, this overhead is negligible compared to the benefits of deterministic output.

### Limitations

- Only works when parsing from source (file, bytes, reader)
- Not available for documents constructed programmatically via the builder package
- Source node structure must match parsed document structure for correct ordering

[Back to top](#top)

---

## Best Practices

1. **Parse once, use many** - Cache ParseResult for operations like validate, convert, diff
2. **Use pre-parsed methods** - `ValidateParsed()`, `ConvertParsed()`, etc. are 8-54x faster
3. **Check warnings for circular refs** - They indicate unresolved references
4. **Enable HTTP refs carefully** - Only for trusted sources; use `WithInsecureSkipVerify` sparingly
5. **Use DeepCopy for mutations** - Never modify the original parsed document

[Back to top](#top)

---

## Learn More

For additional examples and complete API documentation:

- 📦 [API Reference on pkg.go.dev](https://pkg.go.dev/github.com/erraggy/oastools/parser) - Complete API documentation with all examples
- 🔧 [Functional options example](https://pkg.go.dev/github.com/erraggy/oastools/parser#example-package-FunctionalOptions) - Configure parsing with options
- 🌐 [HTTP refs example](https://pkg.go.dev/github.com/erraggy/oastools/parser#example-package-ParseWithHTTPRefs) - Resolve external HTTP references
- 📋 [DeepCopy example](https://pkg.go.dev/github.com/erraggy/oastools/parser#example-package-DeepCopy) - Safe document mutation
- 🔍 [Type helpers example](https://pkg.go.dev/github.com/erraggy/oastools/parser#example-package-DocumentTypeHelpers) - Version checking and type assertions
- 🔀 [DocumentAccessor example](https://pkg.go.dev/github.com/erraggy/oastools/parser#example-package-DocumentAccessor) - Version-agnostic document access
