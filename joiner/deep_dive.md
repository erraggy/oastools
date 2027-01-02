<a id="top"></a>

# Joiner Package Deep Dive

!!! tip "Try it Online"
    No installation required! [Try the joiner in your browser →](https://oastools.robnrob.com/join)

## Table of Contents

- [Overview](#overview)
- [Key Concepts](#key-concepts)
- [API Styles](#api-styles)
- [Practical Examples](#practical-examples)
- [Operation-Aware Schema Renaming](#operation-aware-schema-renaming)
- [Custom Collision Handlers](#custom-collision-handlers)
- [Limitations](#limitations)
- [Configuration Reference](#configuration-reference)
- [JoinResult Structure](#joinresult-structure)
- [Source Map Integration](#source-map-integration)
- [Package Chaining](#package-chaining)
- [Best Practices](#best-practices)
- [Common Patterns](#common-patterns)
- [CLI Usage](#cli-usage)

---

The [`joiner`](https://pkg.go.dev/github.com/erraggy/oastools/joiner) package merges multiple OpenAPI Specification documents into a single unified document. It provides sophisticated collision handling strategies, automatic reference rewriting, and semantic deduplication for large-scale API consolidation scenarios.

## Overview

When organizations maintain multiple API specifications (whether from different teams, microservices, or API modules), the joiner enables consolidation into a single document. This is particularly valuable for generating unified documentation, client SDKs, or gateway configurations from distributed API definitions.

The joiner supports OAS 2.0 documents merging with other 2.0 documents, and all OAS 3.x versions together (3.0.x, 3.1.x, 3.2.x). It uses the version and format (JSON or YAML) from the first document as the result format, ensuring consistency in the output.

The joined document writes `paths`, `webhooks` and `components` only when a document wrote one, even empty: a join of documents that have no `components` writes none, and a document's `components: {}` is kept.

### Documents of Different Versions

The joined document declares the first document's version, and what that version does not define is not written, whichever document wrote it, the first included: `webhooks`, `jsonSchemaDialect`, `info.summary` and a license's `identifier` below OAS 3.1, and a server's `name` and a tag's `summary`, `parent` and `kind` below OAS 3.2 (OAS 2.0 has none of them). A server's `name` is left out of the root `servers` and of the servers the join states on a document's path items. `$self` is never written below OAS 3.2 either, the first document's included: a document that wrote one is reported by a `WarnFieldNotInVersion` warning, except a later OAS 3.2 document, whose `$self` gets the `WarnSelfDropped` warning described under [Extensions on the Root and Components](#extensions-on-the-root-and-components) instead, worded to say the declared version has no `$self`.

What a document has left out is reported in one `WarnFieldNotInVersion` warning per field. A warning names each value once, the first ten in bytewise order and a count of the rest, and its `Context` holds every name. The version each field came in with is read from one table, `fieldVersions` in `joiner/field_versions.go`, taken from the specification texts, and a test fails for a new parser field the table does not name:

```yaml
# first.yaml                    # hooks.yaml
openapi: 3.0.3                  openapi: 3.1.0
paths:                          webhooks:
  /pets: {get: ...}               ping: {post: ...}
```

The joined document is OAS 3.0.3 with `/pets` and no `webhooks`, and the warning reads:

```text
webhooks 'ping' of hooks.yaml is not kept: the joined document declares OpenAPI 3.0.3, which has no webhooks (introduced in OpenAPI 3.1.0)
```

Webhooks the join leaves out are not compared with one another. Two later documents that each write a webhook named `ping` are each reported, and no collision strategy is applied to the two, the default that stops the join included: a join that has to stop on such a pair takes documents of OAS 3.1 or later first.

A tag field of an OAS 3.2 document is reported once per field, naming the tags:

```text
kind on tags 'a', 'b' of tags.yaml is not kept: the joined document declares OpenAPI 3.0.3, which has no kind on a Tag Object (introduced in OpenAPI 3.2.0)
```

A reference into `webhooks` the join leaves out is not rewritten, so it names nothing in the joined document. Joined after a 3.0.3 document,

```yaml
# links.yaml
openapi: 3.1.0
paths:
  /l:
    get:
      responses:
        "200":
          description: ok
          links:
            toHook: {operationRef: '#/webhooks/hook/post'}
webhooks:
  hook: {post: {responses: {"200": {description: ok}}}}
```

gives a document whose `operationRef` names no operation, which `validate` does not report. The join reports it, in a second `WarnFieldNotInVersion` warning that counts the references into the document's `webhooks` in the paths and components the joined document keeps of it (a reference in a path item or component a collision strategy discarded is not counted, and a path item or schema a collision handler supplied with `ResolutionCustom` counts as the document being merged when the collision arose, the right-hand one), and names the first in bytewise order:

```text
reference '#/webhooks/hook/post' in links.yaml names nothing in the joined document: it declares OpenAPI 3.0.3, which has no webhooks (introduced in OpenAPI 3.1.0), so the webhooks of links.yaml are not kept
```

`components.pathItems` (OAS 3.1) and `components.mediaTypes` (OAS 3.2) are carried as written whatever version the joined document declares, since a path item or media type that is a `$ref` to an entry of either would resolve to nothing were the map left out. A `WarnFieldBeyondVersion` warning names the entries the joined document keeps in each map its version lacks, and `validate` reports the map where it checks for it.

Inside a path item, an operation and a schema, values are carried as the later document wrote them, whatever version they need: an OAS 3.2 `query` operation or `additionalOperations`, a 3.1 schema's `type` list, the `name` of a server a path item or operation states itself. So are the fields inside a components entry: a security scheme, example, response, parameter, header, request body, link, callback, path item or media type keeps every field it was written with:

```yaml
# later.yaml (3.2.0)                         # joined with a 3.0.3 document (3.0.3)
components:                                  components:
  securitySchemes:                             securitySchemes:
    k: {type: apiKey, name: k,                   k: {type: apiKey, name: k,
        in: header, deprecated: true}                in: header, deprecated: true}
  examples:                                    examples:
    e: {dataValue: {id: 1}}                      e: {dataValue: {id: 1}}
```

`deprecated` on a security scheme and `dataValue` on an example came with OAS 3.2, so the joined document uses them at a version that does not define them. Join documents of one version, or convert them to it first, when the joined document has to validate at its declared version.

[↑ Back to top](#top)

## Key Concepts

### Collision Handling

When merging multiple documents, name collisions are inevitable: two documents might define different schemas with the same name, or contain overlapping paths. The joiner provides eight collision strategies to handle these situations:

| Strategy | Behavior |
|----------|----------|
| `StrategyFailOnCollision` | Return error on any collision (default, safest) |
| `StrategyAcceptLeft` | Keep value from first/left document |
| `StrategyAcceptRight` | Keep value from last/right document (overwrite) |
| `StrategyFailOnPaths` | Fail only on path collisions, allow schema merging |
| `StrategyRenameLeft` | Rename left schema, keep right under original name |
| `StrategyRenameRight` | Rename right schema, keep left under original name |
| `StrategyDeduplicateEquivalent` | Merge structurally identical schemas, fail on any colliding pair that differs. Needs `EquivalenceMode` set to `shallow` or `deep`: under the default `none` every collision fails, identical or not |
| `StrategyDeduplicateOrRename` | Merge schemas that are interchangeable, rename the rest; never fails |

Strategies can be set globally or per-component type (paths, schemas, other components, extensions), giving fine-grained control over merge behavior.

### Extensions on the Root and Components

The joiner builds the document root and `components` itself, so it merges the specification extensions written on those two objects, key by key, in document order. `ExtensionStrategy` (`WithExtensionStrategy`, `--extension-strategy`) covers the document root and components only; no other node. An extension on any other object (`info`, a tag, a path item, a schema) travels with that object, and is lost with it when the join keeps another document's: a later document's `info`, or a tag that tag deduplication drops because an earlier document has one of that name. A key the specification does not define and that does not begin with `x-`, written on the root or on `components`, is not carried, and one `WarnUnrecognizedKeysDropped` warning per document and object names it.

```yaml
# second.yaml
foo: bar          # left out, and named in the warning
x-owner: payments # kept
```

```yaml
# first.yaml                  # second.yaml
x-audience: internal          x-audience: public
x-logo: {url: logo.png}       x-logo: {url: logo.png}
components:                   components:
  x-owner: platform             x-team: payments
```

- `x-audience` differs, so it is a collision: `StrategyAcceptLeft` (the default of `DefaultConfig`, `JoinWithOptions` and the CLI) keeps `internal` and adds a `WarnExtensionCollision` warning, `StrategyAcceptRight` keeps `public` and warns, and `StrategyFailOnCollision` fails the join.
- `x-logo` has equal values, so it is kept once with no warning under every strategy. Two NaN values (`.nan`) never compare equal, so the same key holding NaN in two documents is a collision.
- `components` ends up with both `x-owner` and `x-team`, since a later document adds the keys the earlier ones lack.

No other strategy is accepted, and the collision handler is not consulted for extensions.

An OAS 2.0 document converted from OAS 3.x keeps its servers in a root `x-servers` list, which a conversion back to OAS 3.x reads. The joined root keeps it, or drops it, as one decision for the whole join, and `ExtensionStrategy` does not apply to it:

```yaml
# first.yaml                  # second.yaml
basePath: /v1                 basePath: /v1
x-servers:                    x-servers:
  - url: https://a.com/v1       - url: https://a.com/v1
paths: {/pets: ...}           paths: {/stores: ...}
```

- Every document with paths states the same list and the join leaves where they are served as written, so the joined document keeps the list.
- Had the lists differed, had one document written none, or had `second.yaml`'s `basePath` been `/v2` (which makes each `basePath` part of the path keys), no document's list would be kept, and one `WarnServersExtensionDropped` warning would name every document that wrote one.
- A document without paths serves nothing, so its list is neither kept nor compared, and the warning names it unless its list is the one kept.

An `x-servers` inside a path item or an operation follows a `basePath` the join folds into the path key, or is left out with a `WarnPathServersDropped` warning; see [Where Paths Are Served](#where-paths-are-served).

An OAS 3.2 `$self` is taken from the first document when the joined document is OAS 3.2 or later, and otherwise the joined document has none. A later document whose `$self` differs from the joined one adds a `WarnSelfDropped` warning, since relative references in that document were written against the `$self` the join drops. In a join declaring OAS 3.2 or later a document before OAS 3.2 gets that warning for its `$self` too, worded to say that no reference in it was written against a `$self` its version does not define (below OAS 3.2 each one written is reported, as [Documents of Different Versions](#documents-of-different-versions) describes).

A later document with no `$self` of its own resolved its relative references against its own location, and in the joined document they resolve against the kept `$self`:

```yaml
# first.yaml                          # second.yaml (no $self)
$self: https://a.example.com/api      paths: {/pets: {$ref: ./pets.yaml#/item}}
```

`./pets.yaml` now means `https://a.example.com/pets.yaml`, so a `WarnRelativeRefsRebased` warning names the first such `$ref` or `operationRef` in sorted order and counts them; resolve or rebase them before joining. A reference beginning `#` or one with a scheme is not counted, and a document of OAS 3.2 or later is given this warning or `WarnSelfDropped`, never both. A document before OAS 3.2 whose `$self` the join drops wrote its references against its own location as well, so it is given both when it holds such a reference and the joined document keeps a `$self`, and one that wrote the kept `$self` and holds such a reference is given this warning alone. A later document of OAS 3.2 or later stating the same relative `$self` as the first (`base.yaml`, with no scheme) gets this warning as well when it holds such a reference, worded to say its references may resolve elsewhere, since a relative `$self` names a base only with where each document was fetched from. The check has three limits:

- Only `$ref` and `operationRef` are read; an `externalValue` or a `$dynamicRef` is not, so a relative one goes unreported.
- A `$ref` inside a schema with its own `$id` resolves against that `$id`, not against `$self`, and is counted all the same.
- The document is read as it was given, so a reference in something the join did not take from it, such as a path another document won under the path strategy, is still counted.

A `jsonSchemaDialect` is taken from the first document the same way, from OAS 3.1 on, and written only when the first document wrote one. Dialects are compared as they take effect. A document stating none is read against the default its own version's text names: for 3.1.0 through 3.2.0, `https://spec.openapis.org/oas/3.1/dialect/base`, and for 3.2.1, a URI of the form `https://spec.openapis.org/oas/3.2/dialect/YYYY-MM-DD`, every id of which counts as that default (only the form of the date is checked). Ids are compared alone: a 3.1.x and a 3.2.0 document that each state none agree, a 3.2.0 and a 3.2.1 document that each state none do not, and a document stating none agrees with one stating its version's default id. Any other two ids are compared exactly. A later document whose dialect differs adds a `WarnDialectChanged` warning when the joined document holds a schema of that document that declares no `$schema`, which the joined document's dialect now governs (a schema a collision strategy discarded is not counted, and a schema a collision handler supplied with `ResolutionCustom` counts as the document being merged when the collision arose, the right-hand one). One whose `jsonSchemaDialect` the join drops is told so:

```text
jsonSchemaDialect 'https://example.com/b' of second.yaml dropped: the joined document keeps 'https://example.com/a' from first.yaml, and the schemas in second.yaml were written against the one dropped
```

A later document stating none gets the same category of warning when its default differs from the joined document's dialect, placed at its `openapi` field, which decides that default. A document before OAS 3.1 has no `jsonSchemaDialect`, and counts as stating none in a document of the joined document's version, so its schemas are read against that version's default dialect.

Below OAS 3.1 the joined document keeps no `jsonSchemaDialect` and gives no `WarnDialectChanged` warning. A document that wrote a `jsonSchemaDialect` gets the `WarnFieldNotInVersion` warning, and a later document that states none gets no warning about its dialect:

```yaml
# first.yaml                    # later.yaml
openapi: 3.0.3                  openapi: 3.1.0
paths: {}                       components: {schemas: {Pet: {type: [string, "null"]}}}
```

`Pet`, written against the default dialect of OAS 3.1, is carried into the OAS 3.0.3 document as written, and only the `WarnVersionMismatch` warning says the two documents' versions differ.

### Where Paths Are Served

A path key is only the end of a URL. The joiner keeps every operation at the URL its own document serves it at, and decides a path collision on that URL. The rules are stated once, in the [package documentation](https://pkg.go.dev/github.com/erraggy/oastools/joiner#hdr-Where_Paths_Are_Served). In short, when the documents that have paths disagree:

| What differs | What the join does |
|--------------|--------------------|
| OAS 2.0 `basePath` | Each document's `basePath` becomes part of its path keys; the joined document has none. An `x-servers` list of Server Objects on a path item or an operation follows when the `basePath` can be taken off the end of the path of every url (a trailing slash is the same place); one that cannot, such as a url whose path does not end with it, one with a query or a fragment, or a value that is not a list of Server Objects, is left out |
| OAS 2.0 `host` | The join is refused: OAS 2.0 has one host for every path |
| OAS 2.0 `schemes` | Each operation that names none takes its document's |
| OAS 2.0 `schemes` with `x-servers` on the path item | An operation given its document's `schemes` that has no `x-servers` of its own (after the fold, which leaves out a value that cannot follow it) also gets a copy of the path item's list (as it reads after the fold), when that list is one the converter reads with at least one server, so a conversion back to 3.x still serves it there |
| OAS 3.x `servers` | Each path item states its own document's servers. A path shared by all of a document's servers is folded into its keys when the documents differ in it |

```yaml
# first.yaml:  servers: [{url: https://a.example.com/v1}], paths: {/pets: ...}
# second.yaml: servers: [{url: https://b.example.com/v2}], paths: {/pets: ...}
paths:
  /v1/pets:
    servers:
      - url: https://a.example.com
  /v2/pets:
    servers:
      - url: https://b.example.com
```

Each change is reported as a warning (`WarnPathPrefixFolded`, `WarnServersPerPath`, `WarnSchemesPerOperation`, and `WarnPathServersDropped` for an `x-servers` list left out).

A document states these once and the joined document states them on every path, so a server path of 400 KB over 4,000 paths would come to 1.5 GB. A join is refused, with an error that matches `oaserrors.ErrResourceLimit`, when they would add more than 64 MiB for all of its documents together, or 32 times the size of their sources (`ParseResult.SourceSize`, added up) when that is more. A document built in Go or taken from an overlay's result has no `SourceSize`; a join with one or more such documents is allowed 512 MiB for all of its documents together, or 32 times the sizes that are known when that is more. The limit has no option. The error names the document at which the limit was reached. An `x-servers` list that follows a folded key is counted too, on every path item and operation that states it, and so is the copy of each operation that is given its document's schemes, with the path item's `x-servers` list where the operation is given that too. A server path of 100 bytes comes to that at over 600,000 paths. Documents that state the same servers are not changed, so the limit does not concern them.

### Collision Handlers

For advanced collision handling beyond the built-in strategies, you can register a **collision handler** callback. The handler is invoked when a collision is detected, receiving full context about both values and their sources. Handlers can:

1. **Observe and log** - Return `ContinueWithStrategy()` to log collisions while deferring to the configured strategy
2. **Make decisions** - Return `AcceptLeft()`, `AcceptRight()`, `Rename()`, `Deduplicate()`, or `Fail()` to override the strategy
3. **Provide custom values** - Return `UseCustomValue(mergedSchema)` to supply a custom merged result

If a handler returns an error, the joiner logs a warning and falls back to the configured strategy, ensuring handlers cannot break join operations.

See [Custom Collision Handlers](#custom-collision-handlers) for complete documentation and examples.

### Semantic Deduplication

Beyond handling same-named collisions, the joiner can identify and consolidate schemas that are structurally identical but have different names. When your Users API and Orders API both define equivalent `Address` and `Location` schemas, semantic deduplication recognizes they're identical and consolidates them.

See [Which Name Survives](#which-name-survives) for which of the equivalent names the consolidated schema keeps.

**Names one schema tree references are held apart.** Two schemas that compare equal have nothing but their names telling them apart, and a schema that references both is relying on exactly that. Consolidating them would rewrite one reference to the other's name and lose the distinction:

```yaml
Shipment:
  required: [shippedFrom, shippedTo]
  properties:
    shippedFrom: {$ref: '#/components/schemas/OriginAddress'}
    shippedTo: {$ref: '#/components/schemas/DestinationAddress'}

OriginAddress:       {properties: {street: ..., city: ...}}
DestinationAddress:  {properties: {street: ..., city: ...}}
```

`OriginAddress` and `DestinationAddress` are equivalent, so consolidating them gives a document in which a shipment's origin is its destination. Every reference still resolves and the output still validates, which is what makes it worth preventing: the only trace would be the consolidated count in the warning. Both names survive instead (#501).

The unit is the **schema tree**, a schema with no schema above it. Depth within the tree does not matter, `oneOf` alternatives are held apart from each other, and an inline parent counts the same as a named one, so an operation's request body holds its references apart just as a component does. Sharing an *operation* is not sharing a tree, so a request body and a response that happen to match still merge.

Names the same tree never references are unaffected. Add a `Warehouse` that references an equivalent `WarehouseAddress` to the example above and five schemas come out as four: `WarehouseAddress` shares a tree with neither of the others, so it consolidates with one of them.

Which one it joins is decided part by part, not for the group as a whole. The three equivalent names are sorted, the first part takes `DestinationAddress`, turns `OriginAddress` away because `Shipment` references both, then accepts `WarehouseAddress`. So `DestinationAddress` and `OriginAddress` both survive and it is `DestinationAddress` that absorbs the third.

### Deduplicate or Rename

`StrategyDeduplicateOrRename` is for joining many documents that mostly agree: a fleet of services that each vendor the same shared schemas, with occasional local divergence.

```go
config := joiner.DefaultConfig()
config.SchemaStrategy = joiner.StrategyDeduplicateOrRename
```

A collision never fails the join, and a schema is only renamed when it genuinely differs. Schemas that agree keep the single name every document wrote.

**Why the decision is not taken at the collision.** Two schemas can be byte identical and still not be interchangeable, because equivalence depends on where their references resolve:

```text
# store.yaml                          # clinic.yaml
Pet:                                  Pet:
  properties:                           properties:
    category:                             category:
      $ref: '#/components/schemas/Category'   $ref: '#/components/schemas/Category'
Category:                             Category:
  properties: {id, name}                properties: {id, name, description}
```

The two `Pet` schemas compare equal: both literally say `#/components/schemas/Category`. The divergence is one level down. Merging them at the collision, before `Category` is renamed for clinic, tells clinic's callers that `Pet.category` has no `description` when it does. The join succeeds, every reference resolves, the output validates, and only the meaning is wrong.

So the decision runs later, at the one point where every document's renames are known and none of them has been applied yet. Each side of a comparison is read through its own document's pending renames, so two schemas are equivalent exactly when they would still be equivalent in the rewritten document. `Category` and `Category_clinic` differ, so the two `Pet` schemas differ too, and both survive.

When a group of equivalent schemas collapses into one, see [Which Name Survives](#which-name-survives) for which of their names it keeps.

**One decision, not a fixed point.** A schema is compared once. When a group of schemas collapses, the schemas that *reference* them were already compared, while their references still pointed apart:

| Configuration | Result for four agreeing documents |
|---------------|-------------------------------------|
| `rename-right` | `Category`, `Category_v1..v3`, `Pet`, `Pet_v1..v3` |
| `rename-right` + `SemanticDeduplication` | `Category`, `Pet`, `Pet_v1..v3` |
| `deduplicate-or-rename` | `Category`, `Pet`, `Pet_v1..v3` |
| `deduplicate-or-rename` + `SemanticDeduplication` | `Category`, `Pet` |

One pass reaches what `rename-right` followed by semantic deduplication reaches, without renaming and rewriting twice to get there. Enable `SemanticDeduplication` as well to go further: withdrawing the `Category` renames leaves the `Pet` schemas identical in the rewritten document, which is exactly what that second pass reads.

A schema that references itself is subject to the same limit, and so is a cycle of schemas that reference each other.

An alias, a schema that is only a `$ref`, is not. It is compared after the schema it points at, so documents that agree on both keep one of each, through a chain of aliases too:

```yaml
User: {type: object, properties: {id: {type: string}}}
UserRef: {$ref: '#/components/schemas/User'}   # one UserRef if the User schemas are one, two if they differ
```

### Which Name Survives

Two things consolidate equivalent schemas, and both have to choose one name out of several to keep:

- `StrategyDeduplicateOrRename`, which withdraws the renames it turns out not to need
- `SemanticDeduplication`, which runs afterwards and consolidates schemas that never collided

Both choose the same way, by these two rules in order:

1. **A name a document wrote beats a name the join invented.** When documents collide on `Common`, the joiner stores the second one under a new name from your rename template, say `Api_Common`. If the two turn out to be equivalent after all, `Common` is what survives. Nothing ever declared `Api_Common`, so keeping it would put a name in your output that none of your inputs use.
2. **Otherwise, whichever sorts first alphabetically.** This applies when every candidate is a name some document wrote, which is the usual case for `SemanticDeduplication`: `Address`, `ShippingAddress` and `BillingAddress` consolidate to `Address`, provided no one schema tree references two of them. A group is chosen from only after it has been split, so an `Order` carrying both a `ShippingAddress` and a `BillingAddress` keeps both, and each surviving part picks its own name by these same rules.

Rule 1 matters because rule 2 alone gives an answer that depends on your rename template. `Api_Common` sorts before `Common`, `Common.api` sorts after it, and neither ordering has anything to do with which name your API actually uses. Rule 1 settles it the same way whatever the template (#498).

`DeduplicationModePointer` ranks differently, because under it the surviving name is only where the shape is stored rather than the only name left: rule 1 still applies, and the name the earliest source document declared then wins ahead of rule 2. Joining `pets.json`, `store.json` and `orders.json` stores the shape under `pets.Label` rather than under `orders.Marker`, which merely sorts first. `WithDeduplicationMode` documents both rankings.

The default leaves rules 1 and 2 alone, so it settles a group exactly the way `StrategyDeduplicateOrRename` settles it and the two passes cannot disagree about which name a document keeps (#498, #553).

### What Becomes of the Other Names

The rules above pick a survivor. `DeduplicationMode` decides what happens to the rest.

| Mode | The other names |
|------|-----------------|
| `remove` (default) | are deleted, and every reference to one is repointed at the survivor |
| `pointer` | stay in place, each as a schema that is a bare `$ref` to the survivor. No reference is rewritten |

A Schema Object may itself be a `$ref`, which is what makes the second form available. Three services each declaring their own name for one shape:

```yaml
# --dedup-mode remove (default)         # --dedup-mode pointer
definitions:                            definitions:
  orders.Marker:                          pets.Label:
    properties: {name: ..., title: ...}     properties: {name: ..., title: ...}
                                          orders.Marker: {$ref: '#/definitions/pets.Label'}
# the Pets response now says             store.Tag:     {$ref: '#/definitions/pets.Label'}
# orders.Marker
                                        # the Pets response still says pets.Label
```

One shape either way. Under `pointer` every name still names it, wherever the reference sits: an operation, a webhook, a callback, or another schema. That is what a caller publishing the joined document to consumers needs, and it is the other half of what `generated-only` offers: the scope avoids breaking a consumer by declining to consolidate declared names, leaving the duplicate shapes in place, while `pointer` consolidates the shape and keeps the names.

The consumer-visible difference is in generated code. `oastools generate -types` over the two documents above:

| | `remove` | `pointer` |
|---|---|---|
| types generated | 1 | 3 |
| | `type OrdersMarker struct {...}` | `type PetsLabel struct {...}`<br>`type OrdersMarker = PetsLabel`<br>`type StoreTag = PetsLabel` |

Those are Go type aliases, so the three names are distinct identifiers and mutually assignable, and code naming any of them keeps compiling. `fix --prune-schemas` keeps the pointers, since each is still reachable.

```go
config := joiner.DefaultConfig()
config.SemanticDeduplication = true
config.DeduplicationMode = joiner.DeduplicationModePointer
```

Or as an option, which rejects a value it does not recognize rather than reading it as the default:

```go
result, err := joiner.JoinWithOptions(
    joiner.WithFilePaths("pets.json", "store.json", "orders.json"),
    joiner.WithSemanticDeduplication(true),
    joiner.WithDeduplicationMode(joiner.DeduplicationModePointer),
)
```

**One cost.** OAS 2.0 ignores a `$ref`'s siblings, so a pointer cannot carry a `description` of its own. Where two documents described the same shape differently, the survivor's description is the one that remains. That is a real reduction rather than a pure win, though a smaller one than losing the name.

Everything else is unchanged by the mode: the equivalence comparison, which names may be folded, and the guarantee that names one schema tree references are held apart all behave the same under both.

### Which Names May Be Folded

The rules above pick a survivor. `DeduplicationScope` decides which of the other names are allowed to fold into it.

| Scope | Folds |
|-------|-------|
| `all` (default) | any equivalent name |
| `generated-only` | only names a collision rename generated |

The two populations differ in who can see them. A generated name exists because two documents collided, so nothing upstream refers to it and removing it changes nothing for a consumer. A declared name is part of a published contract, and removing it breaks a client generated from that document.

```go
config := joiner.DefaultConfig()
config.SemanticDeduplication = true
config.DeduplicationScope = joiner.DeduplicationScopeGeneratedOnly
```

Or as an option, which rejects a value it does not recognize rather than reading it as the default:

```go
result, err := joiner.JoinWithOptions(
    joiner.WithFilePaths("users-api.yaml", "orders-api.yaml"),
    joiner.WithSemanticDeduplication(true),
    joiner.WithDeduplicationScope(joiner.DeduplicationScopeGeneratedOnly),
)
```

`generated-only` does not stop a group from consolidating. The generated names still fold into the declared name that outranks them, which is the point of enabling the pass. A *second* declared name in the same group keeps its own schema instead:

| Group | `all` | `generated-only` |
|-------|-------|------------------|
| `Common`, `Api_Common` | `Common` | `Common` |
| `Inventory`, `Stock` | `Inventory` | `Inventory`, `Stock` |
| `Zebra`, `Api_Common` | `Zebra` | `Zebra` |

Everything else is unchanged by the scope: the equivalence comparison, the survivor rules, and the guarantee that names one schema tree references are held apart all behave the same under both.

### Sizing the Impact

`DeduplicationReport` records the names each consolidation folded and what became of each, so you can tell a generated alias from a declared name, and a name the document kept from one that is gone, before committing to a scope or a mode. Diffing the joined document against its inputs cannot: a missing name looks the same either way.

```go
config.DeduplicationReport = true            // or joiner.WithDeduplicationReport(true)
// result.Consolidations[i].Survivor, .SurvivorGenerated
// result.Consolidations[i].Folded[j].Name, .Generated, .Pointer
```

`Pointer` says whether the joined document still carries that name, which is the difference between a name a consumer can still refer to and one that is gone.

On the command line, `--dedup-report` prints the same thing to stderr:

```text
Consolidations (1):
  store.Inventory (declared)
    <- store.Stock (declared)
```

Under `--dedup-mode pointer` each kept name says so:

```text
Consolidations (1):
  pets.Label (declared)
    <- orders.Marker (declared) -> kept as reference
    <- store.Tag (declared) -> kept as reference
```

It is off by default, since a large join consolidates enough names that recording them all is worth asking for.

### Reference Rewriting

When schemas are renamed, or deduplicated under the default mode, `$ref` references are updated automatically.

A rename only rewrites the references of documents that used the renamed name:

- `StrategyRenameRight` and namespace prefixes rewrite the incoming document. Earlier documents keep their references.
- `StrategyRenameLeft` rewrites the earlier documents. The incoming document keeps its references, since its schema takes the original name.

Semantic deduplication rewrites every reference to a removed name, because the schemas were equivalent. Under `DeduplicationMode` `pointer` no name is removed and no reference is rewritten: each consolidated name keeps an entry that is a bare `$ref` to the survivor, and the reference resolves through it. See [What Becomes of the Other Names](#what-becomes-of-the-other-names).

`components.mediaTypes` (OAS 3.2) is merged and rewritten like any other component map, and its entries reach a schema through `schema`, `itemSchema` and the headers an `encoding` describes.

Joining does not modify the documents it was given. The merged document holds the schemas and path items its inputs contributed, so anything whose references change is copied first. Entries that are not rewritten are still shared with the input they came from, which means the result is safe to read but should not be edited in place if the inputs are still in use. What the joiner assembles at the root is copied: `info`, `tags`, `externalDocs`, `servers`, `security` and the extensions on the root and on `components`. An extension value is copied deeply when it is one the parsers decode (a map, a slice or a scalar). A value of any other Go type, which only a caller setting `Extra` in code can put there, is placed as it is, so the joined document and the input share it.

[↑ Back to top](#top)

## API Styles

See also: [Basic example](https://pkg.go.dev/github.com/erraggy/oastools/joiner#example-package), [Custom strategies example](https://pkg.go.dev/github.com/erraggy/oastools/joiner#example-package-CustomStrategies), [Semantic deduplication example](https://pkg.go.dev/github.com/erraggy/oastools/joiner#example-package-SemanticDeduplication) on pkg.go.dev

### Functional Options API

Best for single merge operations with inline configuration:

```go
result, err := joiner.JoinWithOptions(
    joiner.WithFilePaths("base.yaml", "ext.yaml"),
    joiner.WithPathStrategy(joiner.StrategyFailOnCollision),
    joiner.WithSchemaStrategy(joiner.StrategyAcceptLeft),
)
```

### Struct-Based API

Best for multiple merge operations or complex configuration:

```go
config := joiner.DefaultConfig()
config.PathStrategy = joiner.StrategyFailOnPaths
config.SchemaStrategy = joiner.StrategyDeduplicateEquivalent
config.EquivalenceMode = "deep"

j := joiner.New(config)
result1, _ := j.Join([]string{"api1-base.yaml", "api1-ext.yaml"})
result2, _ := j.Join([]string{"api2-base.yaml", "api2-ext.yaml"})
```

[↑ Back to top](#top)

## Practical Examples

### Basic Document Joining

The simplest use case merges two or more documents with default settings:

```go
package main

import (
    "fmt"
    "log"
    "os"
    "path/filepath"
    
    "github.com/erraggy/oastools/joiner"
)

func main() {
    outputPath := filepath.Join(os.TempDir(), "merged.yaml")
    
    config := joiner.DefaultConfig()
    j := joiner.New(config)
    
    result, err := j.Join([]string{
        "users-api.yaml",
        "orders-api.yaml",
        "products-api.yaml",
    })
    if err != nil {
        log.Fatal(err)
    }
    
    if err := j.WriteResult(result, outputPath); err != nil {
        log.Fatal(err)
    }
    
    fmt.Printf("Successfully merged %d documents\n", 3)
    fmt.Printf("Output version: %s\n", result.Version)
    fmt.Printf("Total paths: %d\n", result.Stats.PathCount)
    fmt.Printf("Total schemas: %d\n", result.Stats.SchemaCount)
    fmt.Printf("Collisions resolved: %d\n", result.CollisionCount)
}
```

**Example Input (users-api.yaml):**

```yaml
openapi: 3.0.3
info:
  title: Users API
  version: 1.0.0
paths:
  /users:
    get:
      operationId: listUsers
      responses:
        '200':
          description: Success
          content:
            application/json:
              schema:
                type: array
                items:
                  $ref: '#/components/schemas/User'
components:
  schemas:
    User:
      type: object
      properties:
        id:
          type: integer
        name:
          type: string
```

**Example Input (orders-api.yaml):**

```yaml
openapi: 3.0.3
info:
  title: Orders API
  version: 1.0.0
paths:
  /orders:
    get:
      operationId: listOrders
      responses:
        '200':
          description: Success
          content:
            application/json:
              schema:
                type: array
                items:
                  $ref: '#/components/schemas/Order'
components:
  schemas:
    Order:
      type: object
      properties:
        id:
          type: integer
        userId:
          type: integer
```

**Example Output (merged.yaml):**

```yaml
openapi: 3.0.3
info:
  title: Users API  # Info from first document
  version: 1.0.0
paths:
  /users:
    get:
      operationId: listUsers
      responses:
        '200':
          description: Success
          content:
            application/json:
              schema:
                type: array
                items:
                  $ref: '#/components/schemas/User'
  /orders:
    get:
      operationId: listOrders
      responses:
        '200':
          description: Success
          content:
            application/json:
              schema:
                type: array
                items:
                  $ref: '#/components/schemas/Order'
components:
  schemas:
    User:
      type: object
      properties:
        id:
          type: integer
        name:
          type: string
    Order:
      type: object
      properties:
        id:
          type: integer
        userId:
          type: integer
```

### Handling Schema Collisions with Rename Strategies

When different APIs define schemas with the same name but different structures, use rename strategies to preserve both:

```go
package main

import (
    "fmt"
    "log"
    
    "github.com/erraggy/oastools/joiner"
)

func main() {
    config := joiner.DefaultConfig()
    
    // Keep left schema, rename right schema
    config.SchemaStrategy = joiner.StrategyRenameRight
    // Template for renamed schemas: "User_orders-api" format
    config.RenameTemplate = "{{.Name}}_{{.Source}}"
    
    j := joiner.New(config)
    
    result, err := j.Join([]string{
        "users-api.yaml",    // Has User schema (id, name, email)
        "orders-api.yaml",   // Has User schema (id, customerId) - different structure!
    })
    if err != nil {
        log.Fatal(err)
    }
    
    // Result will have:
    // - User (from users-api.yaml, original name)
    // - User_orders-api (from orders-api.yaml, renamed)
    // All $refs in orders-api paths are rewritten to User_orders-api
    
    fmt.Printf("Collisions resolved: %d\n", result.CollisionCount)
    for _, warning := range result.Warnings {
        fmt.Printf("  %s\n", warning)
    }
}
```

**Example Output:**

```
Collisions resolved: 1
  schema 'User' collision: right renamed to 'User_orders-api'
```

If a generated name is already taken, a `_2`, `_3` suffix is added rather than replacing the schema under it. A name any source document declares counts as taken, including a document not merged yet, so a rename never claims a name its own author went on to use (#547). The rename warning reports the name that was used.

[Back to top](#top)

## Operation-Aware Schema Renaming

### The Problem

When joining OpenAPI specifications from different services, you often encounter generic schema names that collide. Consider two microservices:

**users-service.yaml:**

```yaml
openapi: 3.0.3
info:
  title: Users Service
  version: 1.0.0
paths:
  /users:
    get:
      operationId: listUsers
      tags: [users]
      responses:
        '200':
          description: Success
          content:
            application/json:
              schema:
                $ref: '#/components/schemas/Response'
components:
  schemas:
    Response:
      type: object
      properties:
        data:
          type: array
          items:
            $ref: '#/components/schemas/User'
        total:
          type: integer
    User:
      type: object
      properties:
        id:
          type: integer
        name:
          type: string
```

**orders-service.yaml:**

```yaml
openapi: 3.0.3
info:
  title: Orders Service
  version: 1.0.0
paths:
  /orders:
    get:
      operationId: listOrders
      tags: [orders]
      responses:
        '200':
          description: Success
          content:
            application/json:
              schema:
                $ref: '#/components/schemas/Response'
components:
  schemas:
    Response:
      type: object
      properties:
        data:
          type: array
          items:
            $ref: '#/components/schemas/Order'
        count:
          type: integer
    Order:
      type: object
      properties:
        id:
          type: integer
        userId:
          type: integer
```

Both services define a `Response` schema with different structures. A basic rename template like `{{.Name}}_{{.Source}}` would produce `Response_orders_service`, functional but not descriptive. For programmatically generated specs or code generation, you want names like `ListUsersResponse` and `ListOrdersResponse`.

### The Solution

Operation-aware renaming traces schemas back to their originating operations, enabling semantic names based on paths, methods, operation IDs, and tags:

```go
package main

import (
    "fmt"
    "log"

    "github.com/erraggy/oastools/joiner"
)

func main() {
    config := joiner.DefaultConfig()
    config.SchemaStrategy = joiner.StrategyRenameRight

    // Enable operation context for rich rename templates
    config.OperationContext = true

    // Use operation-derived naming
    config.RenameTemplate = "{{pascalCase .OperationID}}{{.Name}}"

    // Select how to pick the primary operation when a schema
    // is referenced by multiple operations
    config.PrimaryOperationPolicy = joiner.PolicyMostSpecific

    j := joiner.New(config)

    result, err := j.Join([]string{
        "users-service.yaml",
        "orders-service.yaml",
    })
    if err != nil {
        log.Fatal(err)
    }

    // Result will have:
    // - Response (from users-service, kept original)
    // - ListOrdersResponse (from orders-service, renamed with context)

    fmt.Printf("Schemas renamed with operation context\n")
    fmt.Printf("Collisions: %d\n", result.CollisionCount)
}
```

### How It Works

The joiner builds a **reference graph** that maps each schema to the operations that use it. This graph captures both direct references (operation → schema) and indirect references (operation → schema → nested schema).

```
┌─────────────────┐     ┌─────────────────┐     ┌─────────────────┐
│   GET /users    │────▶│    Response     │────▶│      User       │
│   listUsers     │     │   (schema)      │     │   (schema)      │
└─────────────────┘     └─────────────────┘     └─────────────────┘
        │                       ▲                       ▲
        │                       │                       │
        └───────────────────────┴───────────────────────┘
                      Reference Graph
```

The reference graph construction:

1. **Traverses all paths and operations** - Records which schemas are referenced in request bodies, responses, parameters, and headers
2. **Tracks schema-to-schema references** - Records `$ref` chains through properties, items, allOf/anyOf/oneOf, and other composition keywords
3. **Resolves lineage** - For any schema, walks up the reference chain to find all operations that ultimately use it
4. **Caches results** - Lineage is computed once and cached for efficient template evaluation

When a collision occurs and renaming is needed, the joiner:

1. Retrieves the operation lineage for the schema
2. Selects a primary operation based on the configured policy
3. Builds a `RenameContext` with all available operation metadata
4. Executes the rename template with this rich context

### RenameContext Reference

The `RenameContext` provides comprehensive metadata for rename template evaluation:

#### Core Fields (Always Available)

| Field | Type | Description | Example |
|-------|------|-------------|---------|
| `Name` | string | Original schema name | `"Response"` |
| `Source` | string | Source file name (sanitized, no extension) | `"orders_service"` |
| `Index` | int | Document index (0-based) | `1` |

#### Operation Context Fields (When `OperationContext` is true)

| Field | Type | Description | Example |
|-------|------|-------------|---------|
| `Path` | string | API path from primary operation | `"/orders"` |
| `Method` | string | HTTP method (lowercase) | `"get"` |
| `OperationID` | string | Operation ID if defined | `"listOrders"` |
| `Tags` | []string | Tags from primary operation | `["orders"]` |
| `UsageType` | string | Where schema is used | `"response"` |
| `StatusCode` | string | Response status code | `"200"` |
| `ParamName` | string | Parameter name (for parameter usage) | `"filter"` |
| `MediaType` | string | Content media type | `"application/json"` |
| `PrimaryResource` | string | First path segment (resource name) | `"orders"` |

#### Aggregate Context Fields (Multi-Operation Schemas)

| Field | Type | Description | Example |
|-------|------|-------------|---------|
| `AllPaths` | []string | All paths referencing this schema | `["/orders", "/orders/{id}"]` |
| `AllMethods` | []string | All HTTP methods (deduplicated) | `["get", "post"]` |
| `AllOperationIDs` | []string | All operation IDs (non-empty only) | `["listOrders", "getOrder"]` |
| `AllTags` | []string | All tags (deduplicated, sorted) | `["admin", "orders"]` |
| `RefCount` | int | Total operation references | `3` |
| `IsShared` | bool | True if used by multiple operations | `true` |

#### UsageType Values

| Value | Description |
|-------|-------------|
| `"request"` | Schema used in request body |
| `"response"` | Schema used in response body |
| `"parameter"` | Schema used in parameter definition |
| `"header"` | Schema used in header definition |
| `"callback"` | Schema used in callback definition |

### Template Functions Reference

The joiner provides built-in template functions for transforming context values:

#### Path Functions

| Function | Description | Example Input | Example Output |
|----------|-------------|---------------|----------------|
| `pathSegment` | Extract nth segment (0-indexed, negative from end) | `pathSegment "/users/{id}/orders" 0` | `"users"` |
| `pathSegment` | Negative index | `pathSegment "/users/{id}/orders" -1` | `"orders"` |
| `pathResource` | First non-parameter segment | `pathResource "/users/{id}/orders"` | `"users"` |
| `pathLast` | Last non-parameter segment | `pathLast "/users/{id}/orders"` | `"orders"` |
| `pathClean` | Sanitize path for naming | `pathClean "/users/{id}"` | `"users_id"` |

Path functions automatically skip path parameters (segments like `{id}` or `{userId}`).

#### Tag Functions

| Function | Description | Example Input | Example Output |
|----------|-------------|---------------|----------------|
| `firstTag` | First tag or empty string | `firstTag .Tags` | `"orders"` |
| `joinTags` | Join tags with separator | `joinTags .Tags "_"` | `"admin_orders"` |
| `hasTag` | Check if tag exists | `hasTag .Tags "admin"` | `true` |

#### Case Functions

| Function | Description | Example Input | Example Output |
|----------|-------------|---------------|----------------|
| `pascalCase` | PascalCase conversion | `pascalCase "list_orders"` | `"ListOrders"` |
| `camelCase` | camelCase conversion | `camelCase "list_orders"` | `"listOrders"` |
| `snakeCase` | snake_case conversion | `snakeCase "ListOrders"` | `"list_orders"` |
| `kebabCase` | kebab-case conversion | `kebabCase "ListOrders"` | `"list-orders"` |

Case functions handle various input formats: `snake_case`, `kebab-case`, `camelCase`, `PascalCase`, and space-separated words.

#### Conditional Helpers

| Function | Description | Example |
|----------|-------------|---------|
| `default` | Return fallback if value empty | `default .OperationID "Unknown"` |
| `coalesce` | First non-empty value | `coalesce .OperationID .Path .Name` |

### Primary Operation Policy

When a schema is referenced by multiple operations, the joiner must select one as the "primary" operation for template context. Three policies are available:

| Policy | Behavior | Best For |
|--------|----------|----------|
| `PolicyFirstEncountered` | Uses the first operation found during graph traversal | Deterministic results based on document order |
| `PolicyMostSpecific` | Prefers operations with operationId, then those with tags | Well-documented APIs with operation IDs |
| `PolicyAlphabetical` | Sorts by path+method, uses alphabetically first | Reproducible builds regardless of traversal order |

**Example: Policy behavior with a shared schema**

Consider an `Address` schema used by three operations:

```yaml
paths:
  /users/{id}:
    get:
      operationId: getUser
      tags: [users]
  /orders:
    post:
      operationId: createOrder
      tags: [orders]
  /shipping:
    get:
      # No operationId
      tags: [shipping]
```

| Policy | Selected Operation | Reason |
|--------|-------------------|--------|
| `PolicyFirstEncountered` | GET /users/{id} | First in document order |
| `PolicyMostSpecific` | GET /users/{id} | Has operationId (both GET /users and POST /orders do, but GET comes first) |
| `PolicyAlphabetical` | POST /orders | "/orders" + "post" comes before "/shipping" + "get" and "/users/{id}" + "get" |

Configure the policy in your joiner config:

```go
config := joiner.DefaultConfig()
config.OperationContext = true
config.PrimaryOperationPolicy = joiner.PolicyMostSpecific
```

### Example Template Patterns

Common rename template patterns for different scenarios:

| Scenario | Template | Example Output |
|----------|----------|----------------|
| Operation ID prefix | `{{pascalCase .OperationID}}{{.Name}}` | `ListOrdersResponse` |
| Resource-based | `{{pascalCase (pathResource .Path)}}{{.Name}}` | `OrdersResponse` |
| Tag-based | `{{pascalCase (firstTag .Tags)}}{{.Name}}` | `OrdersResponse` |
| Method + resource | `{{pascalCase .Method}}{{pascalCase (pathResource .Path)}}{{.Name}}` | `GetOrdersResponse` |
| Full path | `{{pascalCase (pathClean .Path)}}{{.Name}}` | `OrdersIdResponse` |
| With fallback | `{{pascalCase (coalesce .OperationID (pathResource .Path) .Source)}}{{.Name}}` | `ListOrdersResponse` |
| Versioned API | `{{.Name}}_{{pathSegment .Path 0}}_{{.Source}}` | `Response_v2_orders` |
| Response codes | `{{pascalCase .OperationID}}{{.StatusCode}}{{.Name}}` | `ListOrders200Response` |
| Shared indicator | `{{if .IsShared}}Shared{{end}}{{.Name}}_{{.Source}}` | `SharedResponse_orders` |

### Handling Shared Schemas

Schemas referenced by multiple operations require special consideration. Use the `IsShared` field to detect and handle these cases:

```go
// Template that indicates shared schemas
config.RenameTemplate = `{{if .IsShared}}Common{{else}}{{pascalCase .OperationID}}{{end}}{{.Name}}`

// Results:
// - Schema used by one operation: "ListOrdersResponse"
// - Schema used by multiple operations: "CommonResponse"
```

For more granular control, use aggregate fields:

```go
// Use all operation IDs for shared schemas
config.RenameTemplate = `{{if .IsShared}}{{range $i, $id := .AllOperationIDs}}{{if $i}}_{{end}}{{$id}}{{end}}_{{.Name}}{{else}}{{.OperationID}}_{{.Name}}{{end}}`

// Shared schema used by listOrders and getOrder: "listOrders_getOrder_Response"
// Single-use schema: "listOrders_Response"
```

## Limitations

### OAS 2.0 Support

Operation-aware renaming works with both OAS 2.0 and OAS 3.x documents. The reference graph construction adapts to each version's structure:

| OAS Version | Request Body Detection | Schema Reference Path |
|-------------|----------------------|----------------------|
| OAS 2.0 | Body parameter with `in: body` | `#/definitions/SchemaName` |
| OAS 3.x | `requestBody.content.*.schema` | `#/components/schemas/SchemaName` |

For OAS 2.0 documents:

```go
config := joiner.DefaultConfig()
config.SchemaStrategy = joiner.StrategyRenameRight
config.OperationContext = true
config.RenameTemplate = "{{pascalCase .OperationID}}{{.Name}}"

j := joiner.New(config)

// Works with OAS 2.0 (Swagger) documents
result, err := j.Join([]string{
    "swagger-users.yaml",  // OAS 2.0
    "swagger-orders.yaml", // OAS 2.0
})
```

### Webhook Support (OAS 3.1+)

For OAS 3.1+ documents with webhooks, the reference graph includes webhook operations:

```yaml
webhooks:
  orderCreated:
    post:
      operationId: handleOrderCreated
      tags: [webhooks]
      requestBody:
        content:
          application/json:
            schema:
              $ref: '#/components/schemas/OrderEvent'
```

The `Path` field for webhook operations uses the format `webhook:<name>`:

| Template | Webhook Path | Result |
|----------|--------------|--------|
| `{{.Path}}` | orderCreated webhook | `webhook:orderCreated` |
| `{{pathResource .Path}}` | orderCreated webhook | `webhook` |

### Callback Support

Callbacks in OAS 3.0+ are also tracked in the reference graph. The path includes the parent operation and callback name:

```yaml
paths:
  /orders:
    post:
      operationId: createOrder
      callbacks:
        orderStatus:
          '{$request.body#/callbackUrl}':
            post:
              requestBody:
                content:
                  application/json:
                    schema:
                      $ref: '#/components/schemas/StatusUpdate'
```

For callback operations, the `Path` field uses the format `<parent_path>-><callback_name>:<callback_path>`:

```
/orders->orderStatus:{$request.body#/callbackUrl}
```

The `UsageType` will be `"callback"` for schemas referenced within callbacks.

### Debugging Rename Templates

To debug rename templates, use a template that outputs all available fields:

```go
// Debug template that shows all context
config.RenameTemplate = `DEBUG_{{.Name}}_path={{.Path}}_method={{.Method}}_op={{.OperationID}}_usage={{.UsageType}}_shared={{.IsShared}}`
```

This produces names like:

```
DEBUG_Response_path=/orders_method=get_op=listOrders_usage=response_shared=false
```

Once you've identified the available fields, simplify to your production template.

### Performance Considerations

Building the reference graph adds a traversal pass over the document. For most specifications, this overhead is negligible:

| Document Size | Typical Overhead |
|---------------|-----------------|
| Small (< 50 paths) | < 1ms |
| Medium (50-500 paths) | 1-5ms |
| Large (500+ paths) | 5-20ms |

The reference graph is built once per document and cached. Lineage resolution is also cached, so multiple schema renames reuse the same graph traversal results.

To minimize overhead when operation context is not needed:

```go
config := joiner.DefaultConfig()
config.OperationContext = false  // Default - skip graph building
config.RenameTemplate = "{{.Name}}_{{.Source}}"  // Core fields only
```

### Integration with Semantic Deduplication

Operation-aware renaming and semantic deduplication are complementary features:

| Feature | Purpose | When to Use |
|---------|---------|-------------|
| **Semantic Deduplication** | Consolidates structurally identical schemas | When schemas are duplicated across services |
| **Operation-Aware Renaming** | Creates meaningful names for colliding schemas | When schemas have the same name but different structures |

Use both together for comprehensive schema management:

```go
config := joiner.DefaultConfig()

// Consolidate identical schemas first
config.SemanticDeduplication = true

// For remaining collisions (same name, different structure),
// use operation-aware renaming
config.SchemaStrategy = joiner.StrategyRenameRight
config.OperationContext = true
config.RenameTemplate = "{{pascalCase .OperationID}}{{.Name}}"
config.PrimaryOperationPolicy = joiner.PolicyMostSpecific

j := joiner.New(config)
result, err := j.Join(files)
```

With this configuration:

1. Structurally identical schemas (e.g., `Address` in users and orders) are consolidated
2. Structurally different schemas with the same name (e.g., different `Response` schemas) are renamed with operation context

### Common Pitfalls

**Empty OperationID:** Not all APIs define operation IDs. Use fallbacks:

```go
// Bad - empty OperationID produces "Response"
config.RenameTemplate = "{{.OperationID}}{{.Name}}"

// Good - falls back to path resource
config.RenameTemplate = "{{pascalCase (coalesce .OperationID (pathResource .Path) .Source)}}{{.Name}}"
```

**Orphaned Schemas:** Schemas not referenced by any operation will have empty operation context. These typically include:

- Base schemas used only via `allOf`/`anyOf`/`oneOf`
- Schemas defined but never referenced
- Nested `$defs` schemas

For orphaned schemas, the template receives only core fields (`Name`, `Source`, `Index`). Design templates with fallbacks:

```go
// Handles orphaned schemas gracefully
config.RenameTemplate = `{{if .Path}}{{pascalCase .OperationID}}{{.Name}}{{else}}{{.Name}}_{{.Source}}{{end}}`
```

**Path Parameters in Templates:** Path functions skip parameters, but `pathClean` converts them:

```go
pathClean("/users/{id}")       // "users_id" - includes parameter name
pathResource("/users/{id}")    // "users" - excludes parameter
pathLast("/users/{id}/orders") // "orders" - excludes parameter
```

[Back to top](#top)

## Custom Collision Handlers

While the built-in collision strategies (`StrategyAcceptLeft`, `StrategyRenameRight`, etc.) handle most use cases, some scenarios require custom logic. **Collision handlers** provide a callback mechanism for fine-grained collision control.

### When to Use Collision Handlers

Use collision handlers when you need to:

- **Log all collisions** for audit trails or debugging
- **Apply conditional logic** - different decisions based on schema names, sources, or content
- **Implement custom merging** - combine properties from both schemas
- **Integrate with external systems** - validate decisions against a schema registry
- **Fail selectively** - reject specific collisions while allowing others

### Basic Usage

Register a collision handler using `WithCollisionHandler`:

```go
package main

import (
    "fmt"
    "log"

    "github.com/erraggy/oastools/joiner"
)

func main() {
    result, err := joiner.JoinWithOptions(
        joiner.WithFilePaths("base.yaml", "overlay.yaml"),
        joiner.WithSchemaStrategy(joiner.StrategyAcceptLeft), // Default strategy
        joiner.WithCollisionHandler(func(collision joiner.CollisionContext) (joiner.CollisionResolution, error) {
            // Log all collisions
            log.Printf("Collision: %s %s at %s", collision.Type, collision.Name, collision.JSONPath)

            // Custom logic: always accept right for "Response" schemas
            if collision.Name == "Response" {
                return joiner.AcceptRightWithMessage("Response schemas always use overlay version"), nil
            }

            // Defer to configured strategy for everything else
            return joiner.ContinueWithStrategy(), nil
        }),
    )
    if err != nil {
        log.Fatal(err)
    }

    fmt.Printf("Collisions resolved: %d\n", result.CollisionCount)
}
```

### CollisionContext Reference

The handler receives a `CollisionContext` with complete information about the collision:

| Field | Type | Description |
|-------|------|-------------|
| `Type` | `CollisionType` | What collided: `CollisionTypeSchema`, `CollisionTypePath`, etc. |
| `Name` | `string` | The colliding name (e.g., "User", "/pets") |
| `JSONPath` | `string` | Full JSON path (e.g., "$.components.schemas.User") |
| `LeftSource` | `string` | Source file/identifier for the left (base) document |
| `LeftLocation` | `*SourceLocation` | Line/column in left document (nil if unknown) |
| `LeftValue` | `any` | The left component (`*parser.Schema`, `*parser.PathItem`, etc.) |
| `RightSource` | `string` | Source file/identifier for the right (incoming) document |
| `RightLocation` | `*SourceLocation` | Line/column in right document (nil if unknown) |
| `RightValue` | `any` | The right component |
| `RenameInfo` | `*RenameContext` | Operation context for rename templates (nil for paths) |
| `ConfiguredStrategy` | `CollisionStrategy` | The strategy that would apply without handler |

### Resolution Actions

Return one of these resolution helpers from your handler:

| Helper | Description |
|--------|-------------|
| `ContinueWithStrategy()` | Defer to the configured strategy (observe-only mode) |
| `AcceptLeft()` | Keep the left (base) value |
| `AcceptRight()` | Keep the right (incoming) value |
| `Rename()` | Rename the right value using the rename template |
| `Deduplicate()` | Treat colliding values as equivalent (skip the right) |
| `Fail()` | Abort the join with an error |
| `UseCustomValue(value)` | Use a custom merged value (schemas only) |

All helpers have `WithMessage(string)` variants for logging:

```go
return joiner.AcceptLeftWithMessage("Keeping base schema per policy"), nil
```

### Handler Patterns

#### Observe-Only (Logging)

Log all collisions without affecting behavior:

```go
joiner.WithCollisionHandler(func(collision joiner.CollisionContext) (joiner.CollisionResolution, error) {
    log.Printf("[COLLISION] %s: %s (%s vs %s)",
        collision.Type,
        collision.Name,
        collision.LeftSource,
        collision.RightSource,
    )
    return joiner.ContinueWithStrategy(), nil
})
```

#### Conditional Decisions

Apply different resolutions based on collision attributes:

```go
joiner.WithCollisionHandler(func(collision joiner.CollisionContext) (joiner.CollisionResolution, error) {
    // Fail on path collisions (strict)
    if collision.Type == joiner.CollisionTypePath {
        return joiner.FailWithMessage("Path collisions not allowed"), nil
    }

    // Accept right for "Error" schemas (overlay overrides)
    if collision.Name == "Error" || collision.Name == "ErrorResponse" {
        return joiner.AcceptRight(), nil
    }

    // Use deduplication for common schemas
    if collision.Name == "Pagination" || collision.Name == "Links" {
        return joiner.Deduplicate(), nil
    }

    // Default to configured strategy
    return joiner.ContinueWithStrategy(), nil
})
```

#### Custom Schema Merging

Provide a merged schema that combines properties from both:

```go
joiner.WithCollisionHandler(func(collision joiner.CollisionContext) (joiner.CollisionResolution, error) {
    if collision.Type != joiner.CollisionTypeSchema {
        return joiner.ContinueWithStrategy(), nil
    }

    leftSchema := collision.LeftValue.(*parser.Schema)
    rightSchema := collision.RightValue.(*parser.Schema)

    // Create merged schema with properties from both
    merged := &parser.Schema{
        Type:        leftSchema.Type,
        Description: rightSchema.Description, // Prefer right description
        Properties:  make(map[string]*parser.Schema),
    }

    // Copy all properties from left
    for name, prop := range leftSchema.Properties {
        merged.Properties[name] = prop
    }

    // Add/override with properties from right
    for name, prop := range rightSchema.Properties {
        merged.Properties[name] = prop
    }

    return joiner.UseCustomValueWithMessage(merged, "Merged properties from both schemas"), nil
})
```

### Type-Filtered Handlers

Use `WithCollisionHandlerFor` to handle only specific collision types:

```go
// Only handle schema collisions - paths use configured strategy
joiner.WithCollisionHandlerFor(
    func(collision joiner.CollisionContext) (joiner.CollisionResolution, error) {
        // This handler only receives schema collisions
        log.Printf("Schema collision: %s", collision.Name)
        return joiner.ContinueWithStrategy(), nil
    },
    joiner.CollisionTypeSchema,
)
```

Filter for multiple types:

```go
joiner.WithCollisionHandlerFor(
    handler,
    joiner.CollisionTypeSchema,
    joiner.CollisionTypePath,
)
```

### Supported Collision Types

| Type | Description | Custom Value Support | Rename Support |
|------|-------------|---------------------|----------------|
| `CollisionTypeSchema` | Schema in components.schemas (OAS3) or definitions (OAS2) | ✅ Yes | ✅ Yes |
| `CollisionTypePath` | Path in paths section | ❌ No | ❌ No |

Note: `Rename()` and `UseCustomValue()` are not supported for path collisions because paths are URL endpoints that cannot be renamed or custom-merged without breaking API contracts. Use `AcceptLeft()`, `AcceptRight()`, `Deduplicate()`, or `Fail()` for path collisions.

### Error Handling

If your handler returns an error, the joiner:

1. Logs a warning with the error message
2. Falls back to the configured strategy
3. Continues the join operation

This ensures handlers cannot break the join:

```go
joiner.WithCollisionHandler(func(collision joiner.CollisionContext) (joiner.CollisionResolution, error) {
    // If validation fails, error triggers fallback to strategy
    if err := validateCollision(collision); err != nil {
        return joiner.CollisionResolution{}, err
    }
    return joiner.AcceptLeft(), nil
})
```

### Warnings

Handler-related events appear in `JoinResult.StructuredWarnings`:

| Category | When |
|----------|------|
| `WarnHandlerError` | Handler returned an error (fell back to strategy) |
| `WarnHandlerResolution` | Handler provided a resolution with a message |

```go
for _, warning := range result.StructuredWarnings {
    if warning.Category == joiner.WarnHandlerError {
        log.Printf("Handler error at %s: %s", warning.Path, warning.Message)
    }
}
```

### Complete Example

A production-ready handler that implements a schema governance policy:

```go
package main

import (
    "fmt"
    "log"
    "strings"

    "github.com/erraggy/oastools/joiner"
)

// governanceHandler implements organization schema policies
func governanceHandler(collision joiner.CollisionContext) (joiner.CollisionResolution, error) {
    // Only handle schemas
    if collision.Type != joiner.CollisionTypeSchema {
        return joiner.ContinueWithStrategy(), nil
    }

    name := collision.Name

    // Policy 1: Common schemas must be deduplicated
    commonSchemas := []string{"Error", "Pagination", "Links", "Meta"}
    for _, common := range commonSchemas {
        if name == common {
            return joiner.DeduplicateWithMessage(
                fmt.Sprintf("%s is a common schema - deduplicating", name),
            ), nil
        }
    }

    // Policy 2: Response schemas always come from the service (right)
    if strings.HasSuffix(name, "Response") {
        return joiner.AcceptRightWithMessage("Service-specific response schema"), nil
    }

    // Policy 3: Request schemas always come from the base (left)
    if strings.HasSuffix(name, "Request") {
        return joiner.AcceptLeftWithMessage("Base request schema takes precedence"), nil
    }

    // Policy 4: Fail on unexpected collisions
    return joiner.FailWithMessage(
        fmt.Sprintf("Unexpected schema collision: %s - review governance policy", name),
    ), nil
}

func main() {
    result, err := joiner.JoinWithOptions(
        joiner.WithFilePaths(
            "base-api.yaml",
            "users-service.yaml",
            "orders-service.yaml",
        ),
        joiner.WithSchemaStrategy(joiner.StrategyFailOnCollision),
        joiner.WithCollisionHandler(governanceHandler),
    )
    if err != nil {
        log.Fatal(err)
    }

    fmt.Printf("Join completed with %d collisions resolved\n", result.CollisionCount)

    // Review any governance decisions
    for _, warning := range result.StructuredWarnings {
        if warning.Category == joiner.WarnHandlerResolution {
            fmt.Printf("  Policy applied at %s: %s\n", warning.Path, warning.Message)
        }
    }
}
```

[↑ Back to top](#top)

### Namespace Prefixes for Team-Based APIs

When consolidating APIs from different teams, namespace prefixes prevent collisions while maintaining clarity about schema origins:

```go
package main

import (
    "fmt"
    "log"
    
    "github.com/erraggy/oastools/joiner"
)

func main() {
    config := joiner.DefaultConfig()
    config.SchemaStrategy = joiner.StrategyAcceptLeft
    
    // Map source files to namespace prefixes
    config.NamespacePrefix = map[string]string{
        "users-api.yaml":   "Users",
        "billing-api.yaml": "Billing",
        "orders-api.yaml":  "Orders",
    }
    
    // Apply prefix to ALL schemas, not just collisions
    config.AlwaysApplyPrefix = true
    
    j := joiner.New(config)
    
    result, err := j.Join([]string{
        "users-api.yaml",
        "billing-api.yaml",
        "orders-api.yaml",
    })
    if err != nil {
        log.Fatal(err)
    }
    
    // Schemas will be named:
    // Users_User, Users_Profile
    // Billing_Invoice, Billing_Payment
    // Orders_Order, Orders_LineItem
    
    fmt.Printf("Merged with namespace prefixes\n")
    fmt.Printf("Schema count: %d\n", result.Stats.SchemaCount)
}
```

### Semantic Deduplication Across Documents

When multiple APIs define structurally identical schemas with different names, semantic deduplication consolidates them:

```go
package main

import (
    "fmt"
    "log"
    
    "github.com/erraggy/oastools/joiner"
)

func main() {
    result, err := joiner.JoinWithOptions(
        joiner.WithFilePaths(
            "users-api.yaml",    // Has Address schema
            "orders-api.yaml",   // Has ShippingAddress schema (identical structure)
            "billing-api.yaml",  // Has BillingAddress schema (identical structure)
        ),
        joiner.WithSemanticDeduplication(true),
    )
    if err != nil {
        log.Fatal(err)
    }
    
    // If Address, ShippingAddress, and BillingAddress are structurally identical,
    // they'll be consolidated to "Address", the first alphabetically
    // All references are rewritten automatically
    
    fmt.Printf("Schema count after deduplication: %d\n", result.Stats.SchemaCount)
    for _, warning := range result.Warnings {
        fmt.Printf("  %s\n", warning)
    }
}
```

**Example Input Documents:**

users-api.yaml:

```yaml
components:
  schemas:
    Address:
      type: object
      properties:
        street:
          type: string
        city:
          type: string
        zip:
          type: string
```

orders-api.yaml:

```yaml
components:
  schemas:
    ShippingAddress:
      type: object
      properties:
        street:
          type: string
        city:
          type: string
        zip:
          type: string
```

**Example Output:**

```
Schema count after deduplication: 1
  semantic deduplication: consolidated 3 duplicate definition(s)
```

#### Empty Schemas Are Preserved

Empty schemas (those with no structural constraints) are automatically excluded from deduplication, even when they appear structurally identical. This is because empty schemas serve different semantic purposes depending on context:

- **Placeholders** for schemas to be defined later
- **"Any type" markers** that accept any value
- **Context-specific wildcards** with meaning derived from their name or position

A schema is considered "empty" if it has no type, format, properties, validation rules, composition keywords, `$ref`, or `$dynamicRef`. Metadata fields (title, description, example, deprecated) are NOT considered constraints.

```yaml
# users-api.yaml
components:
  schemas:
    AnyPayload: {}           # "Accept any request body"
    User:
      type: object
      properties:
        name:
          type: string

# events-api.yaml
components:
  schemas:
    DynamicData: {}           # "Event data can be anything"
    User:                     # Identical to users-api User
      type: object
      properties:
        name:
          type: string
```

After joining with semantic deduplication enabled:

- `AnyPayload` and `DynamicData` are **both preserved** (empty schemas are never consolidated)
- The two `User` schemas are consolidated into one (structurally identical, non-empty)

### Schema Equivalence Detection

For collision handling with `StrategyDeduplicateEquivalent`, configure the depth of structural comparison:

```go
package main

import (
    "log"
    
    "github.com/erraggy/oastools/joiner"
)

func main() {
    config := joiner.DefaultConfig()
    
    // Use deduplication for same-named schemas
    config.SchemaStrategy = joiner.StrategyDeduplicateEquivalent
    
    // Configure comparison depth:
    // "none"    - No comparison, always treat as collision
    // "shallow" - Compare top-level properties and references only
    // "deep"    - Full recursive structural comparison
    config.EquivalenceMode = "deep"
    
    j := joiner.New(config)
    
    // If both files have User schema with identical structure,
    // they'll be merged without error
    // If structures differ, join fails with collision error
    result, err := j.Join([]string{"api1.yaml", "api2.yaml"})
    if err != nil {
        log.Fatal(err)
    }
    
    log.Printf("Merged successfully, %d collisions resolved", result.CollisionCount)
}
```

Two schemas with the same `$ref` are equivalent, in both modes. If a collision handler or a namespace prefix renames the schema one of them points at, they name different schemas and the join fails.

### What Deep Comparison Reads

Deep comparison reads every field of `parser.Schema`. Before v1.59.0 it read 38
of 65, so schemas differing only in an unread field compared equal and were
merged. The fields it could not see included:

| Invisible field | What two schemas could differ in and still merge |
|-----------------|--------------------------------------------------|
| `nullable`, and the OAS 3.1 type arrays expressing the same thing | Whether null was an accepted value |
| `discriminator` | Which property selects the variant of a union |
| The OAS 2.0 array serialization fields, `collectionFormat` among them | How an array is encoded on the wire |

Two schemas differing only in one of those are kept apart now, by both
`StrategyDeduplicateEquivalent` and `SemanticDeduplication`.

**If a join that used to consolidate two schemas stops doing so, this is why.**
The result is larger, and the schemas it keeps apart were never interchangeable:
merging them changed what the document said about nullability, union
discrimination, or array encoding.

Values (`enum`, `default`, `const`, `example`, `examples`, the numeric
`exclusiveMinimum` and `exclusiveMaximum`, and extensions) are compared as JSON
values, in shallow mode too for those it reads. A number equals the same number
whichever format it was read from, so these two schemas are one:

```yaml
# levels.yaml
Level: {type: integer, enum: [1, 2, 3], default: 1}
```

```json
{"Level": {"type": "integer", "enum": [1.0, 2, 3], "default": 1}}
```

A number equals no string: `enum: [1]` and `enum: ["1"]` stay apart.

An integer above 2^53 compares as the parse holds it, and a JSON parse rounds it
to the nearest `float64` ([#612](https://github.com/erraggy/oastools/issues/612)):

```yaml
default: 9007199254740993   # from YAML: kept, and not equal to the same number from JSON
default: 9007199254740992   # from YAML: equal to 9007199254740993 from JSON, which is read as this
```

An unquoted YAML date is not equal to the same date as a string
([#613](https://github.com/erraggy/oastools/issues/613)):

```yaml
example: 2020-01-01     # read as a date, and not equal to "2020-01-01" from JSON
example: "2020-01-01"   # equal to "2020-01-01" from JSON
```

### Preserving Documentation During Deduplication

Since v1.53.2, semantic equivalence is **strict by default**: two schemas that
differ only in documentation or advisory fields (`title`, `description`,
`example`, `examples`, and, since v1.59.0, `$comment`, `externalDocs` and
`deprecated`) are treated as **not equivalent** and are preserved as separate schemas. This prevents a
subtle documentation-clobbering bug where every `$ref` site to a
consolidated schema ended up pointing at a canonical schema whose prose
applied to a different context (for example, a 403 response landing on a
schema whose description said "The request is invalid").

Callers that explicitly want the legacy loose behavior (where schemas with
identical structure are merged regardless of docs) can opt in with
`WithEquivalenceDocs`:

```go
result, err := joiner.JoinWithOptions(
    joiner.WithFilePaths("users-api.yaml", "admin-api.yaml"),
    joiner.WithSemanticDeduplication(true),
    // Accept that consolidated schemas' docs will be replaced
    // at every $ref site.
    joiner.WithEquivalenceDocs("ignore"),
)
```

The CLI exposes the same control via `--equivalence-docs`:

```bash
# Default: strict. Schemas with differing docs are preserved.
oastools join --semantic-dedup -o merged.yaml api1.yaml api2.yaml

# Loose: legacy behavior. Differing docs are discarded during dedup.
oastools join --semantic-dedup --equivalence-docs ignore \
    -o merged.yaml api1.yaml api2.yaml
```

The same `WithEquivalenceDocs` option applies to the `deduplicate` collision
strategy (`SchemaStrategy = StrategyDeduplicateEquivalent`) and to the
`SemanticDeduplication` post-merge pass.

### High-Performance Joining with Pre-Parsed Documents

For integration with other oastools packages, use pre-parsed documents for 54x faster performance:

```go
package main

import (
    "fmt"
    "log"
    "time"
    
    "github.com/erraggy/oastools/joiner"
    "github.com/erraggy/oastools/parser"
    "github.com/erraggy/oastools/validator"
)

func main() {
    // Parse and validate documents
    files := []string{"api1.yaml", "api2.yaml", "api3.yaml"}
    var parsed []parser.ParseResult
    
    for _, file := range files {
        p, err := parser.ParseWithOptions(
            parser.WithFilePath(file),
            parser.WithValidateStructure(true),
        )
        if err != nil {
            log.Fatalf("Failed to parse %s: %v", file, err)
        }
        
        // Validate before joining (required)
        v, err := validator.ValidateWithOptions(
            validator.WithParsed(*p),
        )
        if err != nil {
            log.Fatalf("Failed to validate %s: %v", file, err)
        }
        if !v.Valid {
            log.Fatalf("%s has validation errors", file)
        }
        
        parsed = append(parsed, *p)
    }
    
    // Join using pre-parsed documents (54x faster)
    start := time.Now()
    result, err := joiner.JoinWithOptions(
        joiner.WithParsed(parsed...),
        joiner.WithSchemaStrategy(joiner.StrategyAcceptLeft),
    )
    elapsed := time.Since(start)
    
    if err != nil {
        log.Fatal(err)
    }
    
    fmt.Printf("Join completed in %v\n", elapsed)
    fmt.Printf("Paths: %d, Schemas: %d\n", 
        result.Stats.PathCount, result.Stats.SchemaCount)
}
```

### Collision Report Generation

For debugging complex merges, enable collision reporting:

```go
package main

import (
    "fmt"
    "log"
    
    "github.com/erraggy/oastools/joiner"
)

func main() {
    config := joiner.DefaultConfig()
    config.SchemaStrategy = joiner.StrategyAcceptLeft
    config.CollisionReport = true  // Enable detailed reporting
    
    j := joiner.New(config)
    
    result, err := j.Join([]string{
        "api1.yaml",
        "api2.yaml",
        "api3.yaml",
    })
    if err != nil {
        log.Fatal(err)
    }
    
    if result.CollisionDetails != nil {
        fmt.Printf("Collision Report:\n")
        fmt.Printf("  Total collisions: %d\n", result.CollisionDetails.TotalCollisions)
        fmt.Printf("  Resolved by rename: %d\n", result.CollisionDetails.ResolvedByRename)
        fmt.Printf("  Resolved by dedup: %d\n", result.CollisionDetails.ResolvedByDedup)
        fmt.Printf("  Resolved by accept: %d\n", result.CollisionDetails.ResolvedByAccept)
        
        for _, event := range result.CollisionDetails.Events {
            fmt.Printf("\n  Schema collision: %s\n", event.SchemaName)
            fmt.Printf("    Sources: %s, %s\n", event.LeftSource, event.RightSource)
            fmt.Printf("    Resolution: %s\n", event.Resolution)
        }
    }
}
```

### Overlay Integration During Join

Apply transformations during the join process:

```go
package main

import (
    "log"
    
    "github.com/erraggy/oastools/joiner"
)

func main() {
    result, err := joiner.JoinWithOptions(
        joiner.WithFilePaths("api1.yaml", "api2.yaml"),

        // Apply overlay to each input before merging
        joiner.WithPreJoinOverlayFile("normalize.yaml"),
        
        // Apply overlay to final result
        joiner.WithPostJoinOverlayFile("enhance.yaml"),
    )
    if err != nil {
        log.Fatal(err)
    }
    
    log.Printf("Join with overlays completed: %d paths", result.Stats.PathCount)
}
```

An action that is skipped, because its target matched no node or it failed, is reported in `result.StructuredWarnings` under `WarnOverlayAction`, naming the overlay, the document and the action. So is a null in an update (a key written with no value) that left an object or a list as it was. A pre-join overlay is named by its position in the order they are applied (`pre-join overlay[0]`): the ones given as values first, then the ones given as files. A post-join overlay sees the joined document as it is written, so this action matches nothing when no source wrote `components`:

```yaml
actions:
  - target: $.components
    update:
      schemas:
        Added: {type: string}
```

Target `$` and update `components` to add it.

**Example Pre-Join Overlay (normalize.yaml):**

```yaml
overlay: 1.0.0
info:
  title: Normalization Overlay
actions:
  - target: $.paths.*.*.responses.*.description
    update:
      description: Standardized response
```

### Different Strategies per Component Type

Fine-grained control over collision handling for different specification elements:

```go
package main

import (
    "fmt"
    "log"
    
    "github.com/erraggy/oastools/joiner"
)

func main() {
    config := joiner.JoinerConfig{
        // Fail on path collisions - paths must be unique
        PathStrategy: joiner.StrategyFailOnCollision,
        
        // For schemas, rename collisions from the right document
        SchemaStrategy: joiner.StrategyRenameRight,
        RenameTemplate: "{{.Name}}_v{{.Index}}",
        
        // For other components (parameters, responses), keep left
        ComponentStrategy: joiner.StrategyAcceptLeft,
        
        // Merge arrays (security requirements)
        MergeArrays: true,
        
        // Remove duplicate tags by name
        DeduplicateTags: true,
    }
    
    j := joiner.New(config)
    
    result, err := j.Join([]string{"base.yaml", "extension.yaml"})
    if err != nil {
        log.Fatal(err)
    }
    
    fmt.Printf("Merged with custom strategies\n")
    fmt.Printf("Warnings: %d\n", len(result.Warnings)+result.OmittedWarnings)
}
```

[↑ Back to top](#top)

## Configuration Reference

### JoinerConfig Fields

```go
type JoinerConfig struct {
    // Global default strategy for all collisions
    DefaultStrategy CollisionStrategy
    
    // Per-component type strategies (override DefaultStrategy)
    PathStrategy      CollisionStrategy
    SchemaStrategy    CollisionStrategy
    ComponentStrategy CollisionStrategy
    // Extensions on the document root and components only; no other node.
    // accept-left, accept-right or fail. DefaultConfig, JoinWithOptions and
    // the CLI use accept-left; left empty, it is DefaultStrategy when that is
    // one of the three, else accept-left
    ExtensionStrategy CollisionStrategy
    
    // Tag and array handling
    DeduplicateTags bool  // Remove duplicate tags by name
    MergeArrays     bool  // Merge security, and OAS 2.0 consumes and produces
    
    // Rename strategy configuration
    RenameTemplate string              // Go template: "{{.Name}}_{{.Source}}"
    NamespacePrefix map[string]string  // Source file → prefix mapping
    AlwaysApplyPrefix bool             // Apply prefix to all schemas, not just collisions
    
    // Equivalence detection configuration
    EquivalenceMode string  // "none", "shallow", or "deep"
    
    // Reporting
    CollisionReport bool  // Generate detailed collision analysis
    
    // Post-processing
    SemanticDeduplication bool  // Consolidate identical schemas across documents
    DeduplicationScope  DeduplicationScope  // DeduplicationScopeAll (default) or ...GeneratedOnly
    DeduplicationMode   DeduplicationMode    // DeduplicationModeRemove (default) or ...Pointer
    DeduplicationReport bool    // Record each consolidation and its provenance

    // Limits on the warnings a result keeps; 0 is the default, negative none
    MaxWarnings     int  // Default 100,000 warnings
    MaxWarningBytes int  // Default 64 MiB of paths and messages
}
```

### Available Options

| Option | Description |
|--------|-------------|
| `WithFilePaths(paths ...string)` | Input file paths or URLs |
| `WithParsed(docs ...ParseResult)` | Pre-parsed documents (54x faster) |
| `WithConfig(JoinerConfig)` | Full configuration object |
| `WithPathStrategy(CollisionStrategy)` | Strategy for path collisions |
| `WithSchemaStrategy(CollisionStrategy)` | Strategy for schema collisions |
| `WithComponentStrategy(CollisionStrategy)` | Strategy for other components |
| `WithExtensionStrategy(CollisionStrategy)` | Strategy for extensions that differ; covers the document root and components only, no other node |
| `WithSemanticDeduplication(bool)` | Enable cross-document deduplication |
| `WithDeduplicationScope(DeduplicationScope)` | Which names deduplication may fold: `all`, `generated-only` |
| `WithDeduplicationMode(DeduplicationMode)` | What becomes of the names folded into the survivor: `remove`, `pointer` |
| `WithDeduplicationReport(bool)` | Record each consolidation and the provenance of every folded name |
| `WithMaxWarnings(int)` | The most warnings the result keeps (default 100,000, negative for no limit) |
| `WithMaxWarningBytes(int)` | About how much text those warnings may hold (default 64 MiB, negative for no limit) |
| `WithCollisionHandler(handler)` | Register collision handler callback |
| `WithCollisionHandlerFor(handler, types...)` | Register handler for specific collision types |
| `WithPreJoinOverlayFile(string)` | Overlay applied to each input |
| `WithPostJoinOverlayFile(string)` | Overlay applied to merged result |
| `WithCollisionReport(bool)` | Enable detailed collision analysis in result |

[↑ Back to top](#top)

## JoinResult Structure

```go
type JoinResult struct {
    // Document contains the merged document
    // (*parser.OAS2Document or *parser.OAS3Document)
    Document any
    
    // Version is the OpenAPI version string (e.g., "3.0.3")
    Version string
    
    // OASVersion is the enumerated version
    OASVersion parser.OASVersion
    
    // SourceFormat is the format of the first source file
    SourceFormat parser.SourceFormat
    
    // Warnings contains non-fatal issues encountered, the first ones when there
    // are more than MaxWarnings or MaxWarningBytes allow
    Warnings []string
    
    // OmittedWarnings is how many more there were
    OmittedWarnings int
    
    // CollisionCount tracks resolved collisions
    CollisionCount int
    
    // Stats contains document statistics
    Stats parser.DocumentStats
    
    // CollisionDetails contains detailed analysis
    // (when CollisionReport is enabled)
    CollisionDetails *CollisionReport
}
```

### JoinResult Methods

| Method | Returns | Description |
|--------|---------|-------------|
| `ToParseResult()` | `*parser.ParseResult` | Converts result for package chaining |

[↑ Back to top](#top)

## Source Map Integration

Source maps enable **precise collision and warning locations** by tracking line and column numbers from your YAML/JSON source files. Without source maps, collision errors only show JSON paths. With source maps, collision errors include file:line:column positions that IDEs can click to jump directly to the conflict.

**Without source maps:**

```
schema collision: 'User' defined in users-api.yaml (components.schemas.User) and orders-api.yaml (components.schemas.User)
```

**With source maps:**

```
schema collision: 'User' defined in users-api.yaml:45:5 and orders-api.yaml:62:5
```

When joining multiple files, use `WithSourceMaps` (plural) to pass source maps for all input documents:

```go
sourceMaps := make(map[string]*parser.SourceMap)
var docs []parser.ParseResult

for _, path := range []string{"users-api.yaml", "orders-api.yaml"} {
    p, _ := parser.ParseWithOptions(
        parser.WithFilePath(path),
        parser.WithSourceMap(true),  // Enable line tracking during parse
    )
    sourceMaps[path] = p.SourceMap
    docs = append(docs, *p)
}

result, _ := joiner.JoinWithOptions(
    joiner.WithParsed(docs...),
    joiner.WithSourceMaps(sourceMaps),  // Pass all source maps (keyed by file path)
)

// Warnings and collision details now include line/column/file info
for _, warning := range result.Warnings {
    fmt.Println(warning)  // Includes file:line:column when available
}
```

The joiner uses `WithSourceMaps` (plural, with a map) because it needs source maps from multiple input files to track collision locations across documents.

[Back to top](#top)

## Package Chaining

The `ToParseResult()` method enables seamless chaining with other oastools packages by converting `JoinResult` to a `parser.ParseResult`:

```go
// Join then validate
joinResult, err := joiner.JoinWithOptions(
    joiner.WithFilePaths("users-api.yaml", "orders-api.yaml"),
)
if err != nil {
    log.Fatal(err)
}

// Chain to validator
v := validator.New()
valResult, _ := v.ValidateParsed(*joinResult.ToParseResult())
fmt.Printf("Valid: %v\n", valResult.Valid)

// Or chain to converter
c := converter.New()
convResult, _ := c.ConvertParsed(*joinResult.ToParseResult(), "3.1.0")

// Or chain to fixer
fixResult, _ := fixer.FixWithOptions(
    fixer.WithParsed(*joinResult.ToParseResult()),
)
```

This enables workflows like: `parse → join → validate → convert → diff`

Note: Join warnings are converted to string warnings in the resulting ParseResult.

[Back to top](#top)

## Best Practices

**Always validate input documents before joining.** The joiner requires documents with no validation errors. Use the validator package first.

**Use StrategyFailOnCollision initially** to understand what collisions exist in your documents before choosing a resolution strategy.

**Choose collision strategies based on your use case:**

- **Fail strategies** for strict merging where collisions indicate problems
- **Accept strategies** when you have a clear "primary" document
- **Rename strategies** when you need to preserve both versions
- **Deduplicate strategies** when schemas should be consolidated

**Use namespace prefixes for team-based consolidation** to maintain clarity about schema origins in large merged documents.

**Enable semantic deduplication** when consolidating APIs that likely share common schemas (addresses, pagination, error responses).

**Use the parse-once pattern** when integrating with validation or other processing for a 54x performance improvement.

**Use collision handlers** when you need conditional logic, audit logging, or custom schema merging beyond what built-in strategies provide. Start with observe-only handlers (`ContinueWithStrategy()`) to understand collision patterns before implementing custom resolution logic.

[↑ Back to top](#top)

## Common Patterns

### Microservices Consolidation

```go
// Collect all service specs
services := []string{
    "auth-service/openapi.yaml",
    "user-service/openapi.yaml",
    "order-service/openapi.yaml",
    "payment-service/openapi.yaml",
}

config := joiner.DefaultConfig()
config.PathStrategy = joiner.StrategyFailOnCollision
config.SchemaStrategy = joiner.StrategyRenameRight
config.RenameTemplate = "{{.Name}}_{{.Source}}"
config.SemanticDeduplication = true

j := joiner.New(config)
result, err := j.Join(services)
```

### API Gateway Aggregation

```go
// Prefix schemas by team for gateway configuration
config.NamespacePrefix = map[string]string{
    "team-a/api.yaml": "TeamA",
    "team-b/api.yaml": "TeamB",
    "team-c/api.yaml": "TeamC",
}
config.AlwaysApplyPrefix = true
```

### Extension Document Pattern

```go
// Base API with extensions
config.PathStrategy = joiner.StrategyAcceptRight  // Extensions override base
config.SchemaStrategy = joiner.StrategyAcceptLeft  // Base schemas take priority

result, _ := j.Join([]string{
    "base-api.yaml",       // Core API
    "custom-extension.yaml", // Customer-specific additions
})
```

---

## CLI Usage

The joiner's operation-aware schema renaming and overlay integration features are fully accessible from the command line.

### Basic Schema Renaming

```bash
# Rename colliding schemas with source file suffix
oastools join --schema-strategy rename-right \
  --rename-template "{{.Name}}_{{.Source}}" \
  -o merged.yaml users-api.yaml orders-api.yaml
```

### Operation-Aware Renaming

Enable `--operation-context` to access path, method, operation ID, and tag information in templates:

```bash
# Use operation ID as prefix (e.g., "ListUsersResponse")
oastools join --schema-strategy rename-right --operation-context \
  --rename-template "{{.OperationID | pascalCase}}{{.Name}}" \
  -o merged.yaml api1.yaml api2.yaml

# Use path resource as prefix (e.g., "OrdersResponse")
oastools join --schema-strategy rename-right --operation-context \
  --rename-template "{{pathResource .Path | pascalCase}}{{.Name}}" \
  -o merged.yaml api1.yaml api2.yaml

# Full method + resource naming (e.g., "GetOrdersResponse")
oastools join --schema-strategy rename-right --operation-context \
  --rename-template "{{.Method | pascalCase}}{{pathResource .Path | pascalCase}}{{.Name}}" \
  -o merged.yaml api1.yaml api2.yaml
```

### Primary Operation Policy

Control which operation provides context when a schema is used by multiple operations:

```bash
# Prefer operations with operationId defined
oastools join --schema-strategy rename-right --operation-context \
  --primary-operation-policy most-specific \
  --rename-template "{{.OperationID | default .Name}}" \
  -o merged.yaml api1.yaml api2.yaml

# Alphabetical for reproducible builds
oastools join --schema-strategy rename-right --operation-context \
  --primary-operation-policy alphabetical \
  --rename-template "{{.OperationID | pascalCase}}{{.Name}}" \
  -o merged.yaml api1.yaml api2.yaml
```

### Template Patterns

Common template patterns for different use cases:

```bash
# With fallback for schemas without operationId
oastools join --schema-strategy rename-right --operation-context \
  --rename-template "{{coalesce .OperationID (pathResource .Path) .Source | pascalCase}}{{.Name}}" \
  -o merged.yaml api1.yaml api2.yaml

# Different handling for shared vs single-use schemas
oastools join --schema-strategy rename-right --operation-context \
  --rename-template "{{if .IsShared}}Shared{{else}}{{.OperationID | pascalCase}}{{end}}{{.Name}}" \
  -o merged.yaml api1.yaml api2.yaml

# Include response status code
oastools join --schema-strategy rename-right --operation-context \
  --rename-template "{{.OperationID | pascalCase}}{{.StatusCode}}{{.Name}}" \
  -o merged.yaml api1.yaml api2.yaml

# Tag-based naming
oastools join --schema-strategy rename-right --operation-context \
  --rename-template "{{firstTag .Tags | pascalCase}}{{.Name}}" \
  -o merged.yaml api1.yaml api2.yaml
```

### Overlay Integration

Apply overlays during the join process:

```bash
# Pre-overlay: applied to each input before merging
# Post-overlay: applied to the final merged result
oastools join \
  --pre-overlay normalize.yaml \
  --post-overlay enhance.yaml \
  -o merged.yaml api1.yaml api2.yaml

# Multiple overlays (applied in order)
oastools join \
  --pre-overlay strip-internal.yaml \
  --pre-overlay standardize-responses.yaml \
  --post-overlay add-security.yaml \
  --post-overlay add-metadata.yaml \
  -o merged.yaml api1.yaml api2.yaml
```

**Example pre-overlay (normalize.yaml):**

```yaml
overlay: 1.0.0
info:
  title: Normalization Overlay
  version: 1.0.0
actions:
  - target: $..description
    update:
      description: ""  # Clear all descriptions before merge
```

**Example post-overlay (enhance.yaml):**

```yaml
overlay: 1.0.0
info:
  title: Enhancement Overlay
  version: 1.0.0
actions:
  - target: $.info
    update:
      title: "Unified API"
      version: "1.0.0"
  - target: $.servers
    update:
      - url: https://api.example.com/v1
        description: Production
```

### Combined Features

Use multiple features together for comprehensive join operations:

```bash
# Full-featured join with all options
oastools join \
  --schema-strategy rename-right \
  --operation-context \
  --primary-operation-policy most-specific \
  --rename-template "{{coalesce .OperationID (pathResource .Path) | pascalCase}}{{.Name}}" \
  --semantic-dedup \
  --pre-overlay normalize.yaml \
  --post-overlay finalize.yaml \
  -o merged.yaml \
  users-service.yaml orders-service.yaml billing-service.yaml
```

This command:

1. Applies `normalize.yaml` to each input document
2. Joins the documents with semantic deduplication
3. Renames colliding schemas using operation context
4. Uses the most-specific operation policy for context selection
5. Applies `finalize.yaml` to the merged result

For complete API documentation and programmatic usage, see the sections above or the [Go package documentation](https://pkg.go.dev/github.com/erraggy/oastools/joiner).

---

## Learn More

For additional examples and complete API documentation:

- 📦 [API Reference on pkg.go.dev](https://pkg.go.dev/github.com/erraggy/oastools/joiner) - Complete API documentation with all examples
- 🔗 [Basic example](https://pkg.go.dev/github.com/erraggy/oastools/joiner#example-package) - Merge two OpenAPI specifications
- ⚙️ [Custom strategies example](https://pkg.go.dev/github.com/erraggy/oastools/joiner#example-package-CustomStrategies) - Configure collision handling per component type
- 🧹 [Semantic deduplication example](https://pkg.go.dev/github.com/erraggy/oastools/joiner#example-package-SemanticDeduplication) - Consolidate identical schemas
