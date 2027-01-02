<a id="top"></a>

# Fixer Package Deep Dive

!!! tip "Try it Online"
    No installation required! [Try the fixer in your browser →](https://oastools.robnrob.com/fix)

The [`fixer`](https://pkg.go.dev/github.com/erraggy/oastools/fixer) package provides automatic fixes for common OpenAPI Specification validation errors, supporting both OAS 2.0 and OAS 3.x documents.

## Table of Contents

- [Overview](#overview)
- [Fix Types](#fix-types)
- [API Styles](#api-styles)
- [Practical Examples](#practical-examples)
- [Generic Naming Strategies](#generic-naming-strategies)
- [Configuration Reference](#configuration-reference)
- [Package Chaining](#package-chaining)
- [Best Practices](#best-practices)

---

## Overview

The fixer analyzes OAS documents and applies fixes for issues that would cause validation failures. It preserves the input file format (JSON or YAML) for output consistency.

**Common use cases:**

- Add missing path parameters automatically
- Rename schemas with names illegal for the document's OAS version (e.g., `Response[User]`, `pkg/Pet`) and rewrite the `$ref`s that pointed to them
- Remove unused schema definitions
- Clean up empty path items

[Back to top](#top)

---

## Fix Types

| Fix Type | Default | Description |
|----------|---------|-------------|
| `FixTypeMissingPathParameter` | ✅ Enabled | Adds Parameter objects for undeclared path template variables |
| `FixTypePathParameterNotRequired` | ✅ Enabled | Sets `required: true` on existing `in: path` parameters that omit it |
| `FixTypeNullableReplaced` | ✅ Enabled | In OAS 3.1 and later, writes `nullable: true` beside a `type` as `"null"` in that type |
| `FixTypeRenamedGenericSchema` | ❌ Disabled | Renames schemas containing URL-unsafe characters |
| `FixTypePrunedUnusedSchema` | ❌ Disabled | Removes unreferenced schema definitions |
| `FixTypePrunedEmptyPath` | ❌ Disabled | Removes paths with no HTTP operations |
| `FixTypeEnumCSVExpanded` | ❌ Disabled | Expands CSV enum strings to typed arrays (e.g., "1,2,3" → [1, 2, 3]) |
| `FixTypeDuplicateOperationId` | ❌ Disabled | Renames duplicate operationId values to ensure uniqueness |
| `FixTypeStubMissingRef` | ❌ Disabled | Creates empty stubs for what a local `$ref` names and the document does not define. See [which kinds get a stub](#which-missing-references-get-a-stub) |

**How `FixTypeMissingPathParameter` decides what is missing**

A path template variable counts as declared when it is declared on the
operation or on the containing path item, whether inline or as a `$ref` into the
document's reusable parameter definitions (OAS 2.0's root-level `parameters` or
OAS 3.x's `components.parameters`). References are resolved, including chains of
them, so a shared parameter is never added a second time.

When a `$ref` cannot be resolved, no parameters are added for that operation.
That covers an external file or URL, a reference that dangles or names a
component which is not a parameter, and a cycle or over-long chain. The
reference may already declare the variable, and adding a duplicate name and
location would produce an invalid document.

This is deliberately more conservative than the validator, which reports a
reference naming a non-parameter component as an error. The fixer cannot know
what the author intended by such a reference, so it declines to guess rather
than adding a parameter beside one it does not understand.

OpenAPI reads everything between the braces as the parameter's name, so
`/files/{+name}` names a parameter called `+name`. Some documents write such an
expression in the syntax of another template language: an RFC 6570 operator or
modifier (`{+name}`, `{name*}`, `{name:3}`), or what a router adds to a name
(`{proxy+}`, `{*path}`, `{path...}`, `{id?}`, `{id:[0-9]+}`, `{name=projects/*}`).
Where the parameter within it (`name`) is declared, no second one is added beside
it. `validate` still reports the expression, and so does `oastools fix`, since only
the author can say whether `{name}` will do. The name is added as OpenAPI reads it
where the parameter within it is not declared, where another expression of the
template names that parameter too (`/{name}/{+name}`, `/{name:3}/{name*}`), and for
a list of names (`{x,y}`), which is read as one name throughout.

**Where `FixTypePathParameterNotRequired` applies**

Every OAS version requires `required` on an `in: path` parameter and permits no
value other than `true`, so this repair involves no judgment and loses nothing.
It runs wherever a document declares a parameter:

| Site | Reported path |
|---|---|
| OAS 2.0 root-level `parameters` | `parameters.{name}` |
| OAS 3.x `components.parameters` | `components.parameters.{name}` |
| Path item and operation, both versions | `paths.{path}[.{method}].parameters[{i}]` |
| Webhooks, OAS 3.1 and later | `webhooks.{name}[.{method}].parameters[{i}]` |
| OAS 3.x reusable path items | `components.pathItems.{name}[.{method}].parameters[{i}]` |
| OAS 3.x callbacks, nested ones included | `....callbacks.{name}.{expression}[.{method}].parameters[{i}]` |

Parameters that are a `$ref` are skipped. The defect belongs to the definition
being referenced, not to the reference: writing `required` beside a `$ref` would
add a sibling the spec does not allow there. Fixing the definition clears the
error for every use site at once.

The defect test itself, `paramutil.NeedsRequiredTrue`, is shared with the
validator, so `fix` repairs everything `validate` reports. (In a document below OAS
3.1, which has no `components.pathItems`, it also repairs the parameters of the
operations there, which `validate` passes over.) A parity test
validates a defective spec, fixes it, and re-validates to assert no
`required: true` error survives.

**What `FixTypeNullableReplaced` changes**

OAS 3.1 removed `nullable`. A schema that still has it is valid, since JSON Schema
ignores a keyword it does not know. Whether it accepts null is then up to its other
keywords: `{nullable: true}` does, and `{type: string, nullable: true}` refuses the
null its author meant to admit. In a document of OAS 3.1 or later the fix gives the keyword its 3.1
spelling, wherever a schema stands:

| Before | After |
|---|---|
| `{type: string, nullable: true}` | `{type: [string, "null"]}` |
| `{type: [string, integer], nullable: true}` | `{type: [string, integer, "null"]}` |
| `{type: [string, "null"], nullable: true}` | `{type: [string, "null"]}` |
| `{type: string, enum: [a], nullable: true}` | `{type: [string, "null"], enum: [a]}`, and the fix says that null is still not accepted |
| `{$ref: ..., nullable: true}`, or any other with no `type` | left as written |
| `{type: string, nullable: true}` beside `{type: "null"}` in a `oneOf` | left as written |

Only the type changes, as OAS 3.0 applies `nullable` only beside a `type` in the
same Schema Object, and every other keyword keeps its say over null. Where there
is no type, `validate` goes on warning. To admit null there, move the keywords that
refuse it into one member of an `anyOf`, with `{type: "null"}` as the other:
`{const: x, nullable: true}` becomes `{anyOf: [{const: x}, {type: "null"}]}`. An
`anyOf` added beside the `const` would change nothing, since the `const` still
refuses null.

A schema that accepts null before the fix is not made to refuse it. A `oneOf`
refuses a value that two of its members admit, so where it accepts null already, a
member that refuses null keeps its `nullable`, and so does a component that a
`$ref` in that member leads to. The same goes for a schema under a `not`, or under
an `if` that has a `then` or an `else`. `validate` goes on warning
about these: remove the `nullable` by hand if null is accepted as it should be.
Where a reference leads out of the document, or is a `$dynamicRef` or
the name an `$anchor` or `$id` gives, the fix cannot tell, and leaves the schemas
beside it and those with such a name too. Where a schema of the document has an
`$id`, it takes no reference as certain.

The fix reads the one document it is given. Where another document refers to a
schema in it, from a `oneOf` beside `{type: "null"}` for example, that `oneOf` can
come to refuse null, and nothing here can say so. Preview with a dry run before
you fix a document whose schemas others refer to.

To run the other fixes without this one, leave it out of `EnabledFixes`. The CLI
flag is `--no-fix-nullable` and the MCP server's option is `no_fix_nullable`.

This is asked of null alone, and not of an object or a list with null in it. Two
`oneOf` members told apart only by whether a property may be null can both accept
the same object after the fix, so the `oneOf` refuses it, and `validate` says
nothing of that. Nor is a schema read that stands under a key the specification
does not define, such as `definitions` in place of `$defs`: one there is not fixed,
and a `oneOf` there, or one that reaches a schema through it, is not kept.
A schema under `additionalItems`, which OAS 3.1 dropped, or under a field that only
OAS 3.2 has, such as `itemSchema` in an OAS 3.1 document, is not fixed either.

The fix reads the document's version and, like the validator's schema rules, not
its `jsonSchemaDialect`.

**Where `FixTypeEnumCSVExpanded` applies**

An enum written as one comma joined string is expanded only where the type
is `integer` or `number`. An OAS 3.1 type array counts, so `["integer", "null"]`
expands, and one naming both is read as `number`. A comma inside a `string` enum
value is legitimate, so an enum whose type is or includes `string` is left as the
document wrote it. The CLI flag is `--expand-csv-enums` and the MCP server's
option is `expand_csv_enums`.

A part that is no number of the type (`two`, or `NaN`, which JSON cannot write) is
left out and named in the fix's description, which ends a long list of them with
their number, and an enum with no other part is left as written. A part over 800
bytes long is left out as well, since Go can read one as another number. Where the type
is `integer`, a value past the 64-bit range is left out too, and so is one of 2^53
or more written with a point or an exponent. Where it is `number`, a value past the
64-bit range is rounded, as the parser rounds one written alone. The comma is always read
as a separator: `"1,000"` becomes `1` and `0`. A value the enum lists twice is kept
twice, and a string with no comma beside a CSV text stays a string.

The enum does not have to be in a schema. OAS 2.0 gives a non-body parameter no
schema at all: `type` and `enum` sit on the parameter object itself, as they do
on a response header and on either one's `items` chain. This pass reaches every
declaration in both versions:

| Site | Reported path |
|---|---|
| OAS 2.0 `definitions` | `definitions.{name}` |
| OAS 2.0 root-level `parameters` and `responses` | `parameters.{name}`, `responses.{name}` |
| OAS 2.0 parameter or header declaring type and enum itself | `...parameters[{i}]`, `...headers.{name}` |
| OAS 2.0 items chain, at any depth | `...parameters[{i}].items[.items...]` |
| OAS 3.x `components.schemas`, `parameters`, `headers`, `requestBodies`, `responses` | `components.{section}.{name}...` |
| OAS 3.x `components.pathItems` | `components.pathItems.{name}...` |
| Path item parameters, both versions | `paths.{path}.parameters[{i}]` |
| Operation parameters, request body, responses | `paths.{path}.{method}...` |
| Parameter or header using `content` instead of `schema` | `....content.{mediaType}.schema` |
| Media type `itemSchema` and `encoding` headers | `....itemSchema`, `....encoding.{name}.headers.{name}.schema` |
| Callbacks and webhooks | `....callbacks.{name}.{expression}...`, `webhooks.{name}...` |
| OAS 3.2 custom methods | `paths.{path}.additionalOperations.{METHOD}...` |

Within a schema the pass follows every keyword that can nest another schema:
`properties`, `items` (including the OAS 2.0 tuple form), `additionalProperties`,
`additionalItems`, `unevaluatedItems`, `unevaluatedProperties`, `allOf`, `anyOf`,
`oneOf`, `not`, `prefixItems`, `contains`, `propertyNames`, `patternProperties`,
`dependentSchemas`, `if`, `then`, `else`, `contentSchema` and `$defs`.

A path item's parameters are visited once, not once per operation it holds. Every
map is walked in sorted key order, so the fixes one document produces are
reported in the same sequence on every run. Under `DryRun` the pass still
traverses and still records each fix; it writes to a copy the run keeps to itself.

**Which operation keeps a shared operationId**

`FixTypeDuplicateOperationId` holds every operation of the document to one set of
names, as the specification does. It reads them in this order, and the first
operation with an operationId keeps it:

1. `paths`
2. `webhooks`, in OAS 3.1 and later
3. `components.pathItems`
4. callbacks: those of the operations above, then `components.callbacks`, then
   those of operations in a callback

`validate` does not yet report an operationId that only a callback repeats, so
this fix can list a rename where `validate` lists no error. In a document parsed
with `ResolveRefs`, a reusable path item or callback stands at each place that
refers to it, and each of those is an operation of its own with a name of its
own.

**How a name that is taken gets a number**

`FixTypeRenamedGenericSchema` and `FixTypeDuplicateOperationId` number a name
that is already taken, from 2 on, and use the lowest number that is free at that
moment. Every duplicate gets a name of its own, however many there are. In
earlier releases the search for an operationId stopped after 9,999 names, and
every further duplicate got the original operationId followed by `10000`, so the
fixed document still held duplicates.

<a id="which-missing-references-get-a-stub"></a>

**Which missing references get a stub**

`FixTypeStubMissingRef` adds a stub for a kind of component that can be valid
without the fixer making anything up:

| Missing component | Stub | From |
|---|---|---|
| Schema | `{}`, any value | OAS 2.0 |
| Response | a `description`, set with `WithStubResponseDescription` | OAS 2.0 |
| Request body | `content: {"*/*": {}}`, any body | OAS 3.0 |
| Header | `schema: {}`, any value | OAS 3.0 |
| Example | `{}` | OAS 3.0 |
| Callback | `{}`, no requests | OAS 3.0 |
| Path item | `{}`, no operations | OAS 3.1 |
| Parameter, link, security scheme | none | |

The last row needs something only the author knows: a parameter's name and where
it goes, the operation a link leads to, a security scheme's type. `validate` still
reports a reference to a missing one, and so does `oastools fix`.

A request body, header, example, callback or path item gets a stub only under a
name OAS 3.x allows for a component (`^[a-zA-Z0-9._-]+$`). A stub under any other
name would itself be an error. A percent-encoded name is stubbed under its decoded
form: `#/components/headers/Rate%2DLimit` adds a header named `Rate-Limit`.

**How a `$ref` that goes on past a schema is read**

A `$ref` may point inside a component, as `#/components/schemas/User/properties/age`
does. `FixTypeStubMissingRef`, `FixTypePrunedUnusedSchema` and
`FixTypeRenamedGenericSchema` read it as a use of `User`: nothing is stubbed for
it, `User` is kept, and when `User` is renamed the rest of the pointer stays as
written. The stub pass reads a reference to any other kind of component the same way.

A reference is read three ways. Two find the schema's name the way `validate`
does: as written, where `/` ends the name and `~1` and `~0` are undone, and
percent-decoded, where `%2F` ends the name too and `P%65t` is `Pet`. The third
is the fixer's own: the whole of what follows the prefix is one name, because
some generators write a name that holds a `/` without escaping it
(`#/definitions/pkg/store.Pet` for a definition named `pkg/store.Pet`). The
stub and prune passes do not look inside a schema or read the rest of the
pointer, so they cannot tell which reading resolves, and they try every reading
for every reference. They can therefore count as found a reference `validate`
still reports. What each pass does with them:

- Stubbing adds nothing when any reading finds a schema, whether or not the
  rest of the pointer leads anywhere. `validate` still reports a pointer that
  leads nowhere:

  ```yaml
  schema: {$ref: "#/components/schemas/User/properties/nope"} # no stub
  ```

- A schema or response reference no reading finds is stubbed under the whole name, so
  `#/definitions/gone/store.Pet` adds a definition named `gone/store.Pet`.
  `validate` reads that reference as a pointer into `gone` and still reports it.
  A reference that percent-encodes its prefix and goes on past a name
  (`#%2Fdefinitions%2Fgone%2Fstore.Pet`) gets no stub, since `validate` reads
  it only as a pointer into `gone` and no stub is reached by it.
- What is missing is decided against the document as it was given, before any
  stub is added, so the stub for `#/definitions/Pet` does not stand in for the
  one `#/definitions/Pet/properties/id` gets.
- Pruning keeps every schema any reading finds.
- A rename keeps a reference on what it led to. The whole name is tried first.
  Then the name as written (`a~1b` is the schema `a/b`, and `P%65t` is a schema
  called `P%65t`) and the decoded name (`P%65t` is `Pet`) are tried in that
  order, which is the order `validate` reads a pointer in, and the first whose
  pointer leads somewhere inside the schema it names decides. So
  `#/components/schemas/Pet%41/properties/id` beside a schema called `PetA`
  stays a pointer into `PetA`, unless the schema called `Pet%41` has an `id`
  property. A reference to a schema that keeps its name is left alone. The rest
  of the pointer is kept as written, except where the reference was read
  decoded, where it is written decoded:
  `#/components/schemas/Page%3CUser%3E/properties/%69d` becomes
  `#/components/schemas/Page_User_/properties/id`, since `%69d` behind the new
  name would be read as a property called `%69d`. A rest that holds a percent
  sign once decoded (`%2569d`, for a property called `%69d`) stays as written,
  behind a `/`, so that a reader that decodes once before it looks finds the
  same property.
  Where the schema also has a property spelled as the rest is written, the
  rest is written decoded, which `validate` reads as the input was read and a
  reader that decodes first does not; the fixer does not look for a spelling
  that suits both.
- A reference that led nowhere before a rename is written so that it still
  leads nowhere. It follows the rename of the schema it names where its rest,
  as that reading takes it, holds no percent sign, and is otherwise left as
  written, under the old name. One exception is not looked for: a reference
  that leads nowhere and spells a name the rename is about to give to a schema
  (`Page_User_` beside `Page<User>`) leads into that schema afterwards.
- The rename reads a schema as the fixer holds it, not as it is written, and
  takes an empty list or object for absent where writing the schema leaves it
  out. One case is read otherwise than it is written: an empty `examples` list
  in a schema that has an extension counts as there.

**Why are some fixes disabled by default?**

Disabled fixes fall into two categories:

- **Performance-sensitive**: Schema renaming (`FixTypeRenamedGenericSchema`) and pruning (`FixTypePrunedUnusedSchema`, `FixTypePrunedEmptyPath`) walk all references and compute unused schemas, which can significantly slow processing of large specifications.
- **Behavioral impact**: `FixTypeDuplicateOperationId` renames operation IDs that clients and SDK generators may already depend on. `FixTypeStubMissingRef` injects synthetic placeholder content into the document. Both are opt-in to avoid unexpected breakage.

`FixTypeEnumCSVExpanded` belongs to both categories. It walks the whole document, including callbacks, webhooks and encoding chains, and it rewrites values a client may already send. It also encodes a guess: that a comma in a numeric enum was meant to separate values rather than to be part of one.

[Back to top](#top)

---

## API Styles

### Functional Options (Recommended)

```go
result, err := fixer.FixWithOptions(
    fixer.WithFilePath("openapi.yaml"),
)
if err != nil {
    log.Fatal(err)
}
fmt.Printf("Applied %d fixes\n", result.FixCount)
```

### Struct-Based (Reusable)

```go
f := fixer.New()
f.InferTypes = true

result1, _ := f.Fix("api1.yaml")
result2, _ := f.Fix("api2.yaml")
```

### Enable Specific Fixes

```go
result, err := fixer.FixWithOptions(
    fixer.WithFilePath("api.yaml"),
    fixer.WithEnabledFixes(
        fixer.FixTypeMissingPathParameter,
        fixer.FixTypeRenamedGenericSchema,
        fixer.FixTypePrunedUnusedSchema,
    ),
)
```

### Enable ALL Fixes

```go
f := fixer.New()
f.EnabledFixes = []fixer.FixType{} // Empty slice enables all
result, _ := f.Fix("api.yaml")
```

[Back to top](#top)

---

## Practical Examples

See also: [Basic example](https://pkg.go.dev/github.com/erraggy/oastools/fixer#example-package), [Functional options](https://pkg.go.dev/github.com/erraggy/oastools/fixer#example-FixWithOptions) on pkg.go.dev

### Basic Fixing

```go
result, err := fixer.FixWithOptions(
    fixer.WithFilePath("openapi.yaml"),
)
if err != nil {
    log.Fatal(err)
}
for _, fix := range result.Fixes {
    fmt.Printf("Fixed: %s at %s\n", fix.Type, fix.Path)
}
```

### Type Inference

See also: [Type inference example](https://pkg.go.dev/github.com/erraggy/oastools/fixer#example-Fixer_InferTypes) on pkg.go.dev

When enabled, the fixer infers parameter types from naming conventions:

| Pattern | Inferred Type |
|---------|---------------|
| `*id`, `*Id`, `*ID` | `integer` |
| `*uuid`, `*guid` | `string` (format: uuid) |
| Everything else | `string` |

```go
result, err := fixer.FixWithOptions(
    fixer.WithFilePath("openapi.yaml"),
    fixer.WithInferTypes(true),
)
```

### Dry-Run Mode

See also: [Dry-run example](https://pkg.go.dev/github.com/erraggy/oastools/fixer#example-WithDryRun) on pkg.go.dev

Preview fixes without applying them:

```go
result, err := fixer.FixWithOptions(
    fixer.WithFilePath("openapi.yaml"),
    fixer.WithDryRun(true),
)
fmt.Printf("Would apply %d fixes\n", result.FixCount)
// result.Document is unchanged
```

A dry run lists the fixes a real run makes, missing reference stubs included. The
passes run in full on a copy the fixer keeps to itself, because a later pass
reads what an earlier one wrote (a stub, a schema's new name), so the document
passed in is never changed, with `WithMutableInput(true)` either, and
`result.Document` is that document as given. The copy is the cost of a preview.

### Documents Built in Go That Share Objects

No parsed document holds a schema, an operation or another such object at two
places. A document built in Go can: one schema used by several responses, one
operation under several paths. It can also hold itself. The copy a run writes to, for a dry run and for a run without
`WithMutableInput(true)`, is shaped as the document is, so it holds one object
wherever the document does. Three things follow:

- A shared object is fixed once and listed once, at the first place it has. A
  dry run, a run on a copy and a run with `WithMutableInput(true)` list the same
  fixes, and but for the cases below the document is written as the same
  JSON or YAML as when every place has an object of its own.
- The result shares as the input did, so a change made to the result at one
  place shows at every place that holds the object. Nothing in the result of a
  run on a copy is an object of the input, apart from a value Go code put in a
  field of type `any` that no parse puts there, such as a `*parser.Schema` as a
  `Default`.
- Where two places need different fixes, the later one is given an object of
  its own. A path parameter belongs to one path template, so an operation or a
  path item that two paths hold stays one object only where both templates
  name the same missing parameters, and one that a webhook, a reusable path
  item or a callback holds too is left as it was there. A duplicate
  operationId is renamed in an operation of its own at each place after the
  first. A fix that adds, removes or renames an entry of the reusable schemas,
  of another kind of component or of `paths` gives that field a map of its own
  first, so a schema whose `properties` are the same map keeps its entries.

Three cases are written differently than with separate objects, in every run:

- A path item that a callback holds and another place holds too is read once,
  so its operations have one operationId at every place that holds it.
- A place no fix reads, because the document's version does not define it (a
  `query` operation below OAS 3.2, `webhooks` in OAS 3.0) or because it is an
  extension (a callback entry whose key begins with `x-`), is written with the
  fixes of an object it holds that a place the fixes do read holds too.
- A `nullable` schema that has to be left in one place, such as a member of a
  `oneOf` that accepts null already, is left at every place that holds it, as
  one that a `$ref` leads to is. The validator goes on warning about it.

With `WithMutableInput(true)` there is one more: where Go code uses the map of
`paths`, of `webhooks` or of the reusable path items itself as a callback, a
path item the path parameter fix or the operationId fix puts into that map is
put into the callback too. A run on a copy keeps the two apart.

### Generic Schema Renaming

See also: [Generic naming example](https://pkg.go.dev/github.com/erraggy/oastools/fixer#example-FixWithOptions-GenericNaming) on pkg.go.dev

```go
result, err := fixer.FixWithOptions(
    fixer.WithFilePath("api.yaml"),
    fixer.WithEnabledFixes(fixer.FixTypeRenamedGenericSchema),
    fixer.WithGenericNaming(fixer.GenericNamingOf),
)
// Response[User] → ResponseOfUser
```

[Back to top](#top)

---

## Generic Naming Strategies

See also: [Naming config example](https://pkg.go.dev/github.com/erraggy/oastools/fixer#example-WithGenericNamingConfig), [Strategy example](https://pkg.go.dev/github.com/erraggy/oastools/fixer#example-GenericNamingStrategy) on pkg.go.dev

When fixing invalid schema names like `Response[User]`:

| Strategy | Result |
|----------|--------|
| `GenericNamingUnderscore` | `Response_User_` |
| `GenericNamingOf` | `ResponseOfUser` |
| `GenericNamingFor` | `ResponseForUser` |
| `GenericNamingFlattened` | `ResponseUser` |
| `GenericNamingDot` | `Response.User` |

Configure with `WithGenericNaming()` or `WithGenericNamingConfig()`.

[Back to top](#top)

---

## Configuration Reference

### Functional Options

| Option | Description |
|--------|-------------|
| `WithFilePath(path)` | Path to specification file |
| `WithParsed(result)` | Pre-parsed ParseResult |
| `WithInferTypes(bool)` | Infer parameter types from names |
| `WithEnabledFixes(fixes...)` | Specific fix types to enable |
| `WithGenericNaming(strategy)` | Naming strategy for generic schemas |
| `WithGenericNamingConfig(cfg)` | Custom naming configuration |
| `WithDryRun(bool)` | Preview without applying |
| `WithMutableInput(bool)` | Skip defensive copy when caller owns input (a dry run copies all the same) |
| `WithUserAgent(userAgent string)` | Custom User-Agent for HTTP requests |
| `WithSourceMap(sm *parser.SourceMap)` | Source map for line/column info in fixes |
| `WithOperationIdNamingConfig(config OperationIdNamingConfig)` | Configuration for duplicate operationId renaming |
| `WithStubConfig(config StubConfig)` | Configuration for missing reference stub creation |
| `WithStubResponseDescription(desc string)` | Default description for stubbed responses |
| `WithMaxFixes(int)` | The most fixes the result lists; the rest are still applied (default: 100,000; negative for no limit) |
| `WithMaxFixBytes(int)` | About how much the listed fixes may hold (default: 64 MiB; negative for no limit) |
| `WithMaxOutputBytes(int)` | About how large the fixed document may be (default: the larger of 64 MiB and 32 times the source; negative for no limit); see [A limit on the fixed document](#a-limit-on-the-fixed-document) |

### Fixer Fields

| Field | Type | Description |
|-------|------|-------------|
| `InferTypes` | `bool` | Enable type inference |
| `EnabledFixes` | `[]FixType` | Fix types to apply (empty = all) |
| `UserAgent` | `string` | User-Agent string for HTTP requests |
| `SourceMap` | `*parser.SourceMap` | Source location lookup for fix issues |
| `GenericNamingConfig` | `GenericNamingConfig` | Custom naming rules |
| `OperationIdNamingConfig` | `OperationIdNamingConfig` | Configuration for duplicate operationId renaming |
| `StubConfig` | `StubConfig` | Configuration for missing reference stub creation |
| `DryRun` | `bool` | Preview mode |
| `MutableInput` | `bool` | Skip defensive copy (a dry run copies all the same) |
| `MaxFixes` | `int` | The most fixes the result lists (0 = 100,000, negative = no limit) |
| `MaxFixBytes` | `int` | About how much the listed fixes may hold (0 = 64 MiB, negative = no limit) |
| `MaxOutputBytes` | `int` | About how large the fixed document may be (0 = at least 64 MiB, negative = no limit) |

### FixResult Fields

| Field | Type | Description |
|-------|------|-------------|
| `Document` | `any` | Fixed document; after a dry run, the document as given, unchanged and not a copy |
| `Fixes` | `[]Fix` | Applied fixes with details, in the order they were made |
| `FixCount` | `int` | Total fixes applied, listed or not |
| `OmittedFixes` | `int` | Fixes applied and not listed in `Fixes` |
| `ParseErrors` | `[]error` | Parse errors of the source document that the run did not resolve; after a dry run, those its fixes would leave |
| `HasParseErrors()` | `bool` | Whether any such errors remain |
| `SourceFormat` | `SourceFormat` | Preserved format |
| `ToParseResult()` | `*parser.ParseResult` | Converts result for package chaining, carrying `ParseErrors` through (after a dry run, every error of the source) |

### Limits on what a result lists

The author of a document chooses how many fixes it needs and how long each one
is to write: every fix holds the path it was made at, and a short path template
with hundreds of variables needs one fix for each of them in every operation. A
result therefore lists the first 100,000 fixes, and at most about 64 MiB of them,
and counts the rest:

```go
result, _ := fixer.FixWithOptions(fixer.WithParsed(*parsed))
fmt.Println(result.FixCount)     // every fix applied
fmt.Println(len(result.Fixes))   // those listed
fmt.Println(result.OmittedFixes) // the difference
```

**The limits are on the list, not on the fixing.** A fix that is not listed is
still applied, and `Document` is the same whatever the limits are. A caller that
undoes or replays fixes from `Fixes` should check that `OmittedFixes` is zero.

`Fixes` is in the order the fixes were made: one type after another, and each
type in the document's sorted order. The same document gives the same list on
every run, and a limit cuts that list short. The size counts paths,
descriptions, and the names and enum values in `Before` and `After`. It does not
count a path item, a parameter or a stub there: those are part of the document,
but the serialized form of `Fixes` holds each one in full and can be larger than
the limit. `WithMaxFixes(-1)` and
`WithMaxFixBytes(-1)` lift the limits for a document you trust. A description
quotes a long name or value from the document in part, with `...` where it was
cut, and says how many skipped enum values it does not name; `Path`, `Before` and
`After` are whole.

### A limit on the fixed document

Three fixes write something once for each use of what the document writes once:

| Fix | Written for each use |
|-----|----------------------|
| `missing-path-parameter` | A parameter, for each name of a path template in each operation of the path item |
| `duplicate-operation-id` | A new operationId, as long as the template makes it, for each operation that shares one |
| `enum-csv-expanded` | A value for each part of a CSV enum, for each schema or parameter the enum is written for |

The author of a document chooses both the size and the number of uses, so a
small document can come to more than a process has room for. A run counts the
size of its source and what each of these fixes adds, and one that comes to more
than the limit is refused before what would pass it is kept:

```go
result, err := fixer.FixWithOptions(
    fixer.WithFilePath("api.yaml"),
    fixer.WithMaxOutputBytes(256<<20), // 256 MiB; -1 for no limit
)
if errors.Is(err, oaserrors.ErrResourceLimit) {
    // The fixed document would be larger than that.
}
```

The default is the larger of 64 MiB and 32 times the size of the source. The
count is an estimate: the text of what is added, and the memory its objects and
lists take, which is mostly more than JSON takes (over 800 bytes on a 64-bit system for an added
parameter's schema). A dry run counts as the real run does, so a preview is
refused where the fix would be. A refused run returns no result; with
`WithMutableInput(true)` the document has been changed up to where the run
stopped, and should not be used (a dry run changes nothing).

[Back to top](#top)

---

## Package Chaining

The `ToParseResult()` method enables seamless chaining with other oastools packages by converting `FixResult` to a `parser.ParseResult`:

```go
// Fix then validate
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
fmt.Printf("Valid: %v\n", valResult.Valid)

// Or chain to converter, which refuses a document whose problems no fix covers
if fixResult.HasParseErrors() {
    log.Fatal("the document has errors no fix covers")
}
c := converter.New()
convResult, err := c.ConvertParsed(*fixResult.ToParseResult(), "3.1.0")
if err != nil {
    log.Fatal(err)
}
```

`ToParseResult()` carries `ParseErrors` through, so the converter and joiner both
refuse a document that still has problems no fix covers. An error a fix resolved,
such as a duplicate operationId it renamed, is not among them. Check
`HasParseErrors()` before chaining if you are using the fixer as a gate.

This enables workflows like: `parse → fix → validate → convert → join`

[Back to top](#top)

---

## Best Practices

1. **Start with defaults** - `DefaultEnabledFixes()` (`FixTypeMissingPathParameter`, `FixTypePathParameterNotRequired`, `FixTypeNullableReplaced`) handles the most common issues
2. **Enable expensive fixes only when needed** - Schema pruning/renaming can be slow on large specs
3. **Use dry-run in CI** - Verify what would change before applying
4. **Validate after fixing** - Ensure the fixed document is valid
5. **Pipeline usage** - `oastools fix api.yaml | oastools validate -q -`

[Back to top](#top)

---

## Learn More

For additional examples and complete API documentation:

- 📦 [API Reference on pkg.go.dev](https://pkg.go.dev/github.com/erraggy/oastools/fixer) - Complete API documentation with all examples
- 🔧 [Selective fixes example](https://pkg.go.dev/github.com/erraggy/oastools/fixer#example-WithEnabledFixes) - Enable specific fix types
- 🗑️ [Prune unused schemas](https://pkg.go.dev/github.com/erraggy/oastools/fixer#example-package-PruneUnusedSchemas) - Remove unreferenced definitions
- 📁 [Prune empty paths](https://pkg.go.dev/github.com/erraggy/oastools/fixer#example-package-PruneEmptyPaths) - Clean up empty path items
- ✅ [Check results example](https://pkg.go.dev/github.com/erraggy/oastools/fixer#example-FixResult_HasFixes) - Inspect applied fixes
