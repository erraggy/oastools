---
title: Visual Tour
description: A visual tour of oastools. Three ways in, one engine, and a worked example that takes a fleet of three services from broken documents to a gated platform catalog.
---

# One toolkit, one reading of the specification

<div class="tour-facts">
  <span>OpenAPI <strong>2.0 to 3.2</strong></span>
  <span>Current as of <strong>v1.79.0</strong></span>
  <span><strong>MIT</strong> license</span>
  <span>Go <strong>1.26</strong> or later</span>
</div>

Teams that build HTTP APIs rarely have one big OpenAPI problem. They have many small ones. A Swagger 2.0 file has to move to OpenAPI 3. Fifty services each publish a document and nobody has a catalog. A small parameter change breaks existing clients before anyone notices. Most toolchains cover these with separate programs, often in different languages, and each program reads the specification a little differently.

oastools replaces that patchwork with one Go engine that ships three ways: a command line program, twelve public Go packages, and an MCP server with 17 tools for AI assistants.

<div class="tour-kpis">
  <div class="tour-kpi">
    <span class="tour-kpi__label">Parse once speedup</span>
    <span class="tour-kpi__value">8 to 54x</span>
    <span class="tour-kpi__note">Faster than starting from the file each time: 54x on join, 36x on fix, 25x on validate.</span>
  </div>
  <div class="tour-kpi">
    <span class="tour-kpi__label">Three surfaces</span>
    <span class="tour-kpi__value">10 / 12 / 17</span>
    <span class="tour-kpi__note">10 commands, 12 Go packages and 17 MCP tools, on 4 runtime dependencies.</span>
  </div>
  <div class="tour-kpi">
    <span class="tour-kpi__label">Tests</span>
    <span class="tour-kpi__value">11,000+</span>
    <span class="tour-kpi__note">Plus a corpus of 24 public API documents, from 2 KB to the 45 MB Microsoft Graph.</span>
  </div>
  <div class="tour-kpi">
    <span class="tour-kpi__label">Releases</span>
    <span class="tour-kpi__value">154</span>
    <span class="tour-kpi__note">From v1.0.0 on November 10, 2025 to v1.79.0 on January 2, 2027.</span>
  </div>
</div>

## Three surfaces, one engine

A document validates the same way in your terminal, inside your Go service, and when an AI assistant asks, because all three run the same code.

<div class="tour-flow">
  <div class="tour-flow__box">
    <span class="tour-flow__kicker">Inputs</span>
    <strong>Files, URLs, stdin</strong>
    <span>OpenAPI 2.0 to 3.2</span>
    <span>YAML or JSON, detected</span>
  </div>
  <div class="tour-flow__arrow" aria-hidden="true"></div>
  <div class="tour-flow__box tour-flow__box--core">
    <span class="tour-flow__kicker">One engine</span>
    <strong>Parser and source maps</strong>
    <span>Confined $ref resolution</span>
    <span>Deterministic ordering</span>
    <span>4 runtime dependencies</span>
    <span>Parsed once, reused in memory</span>
  </div>
  <div class="tour-flow__arrow" aria-hidden="true"></div>
  <div class="tour-flow__stack">
    <div class="tour-flow__box tour-flow__box--surface">
      <strong>1. Command line</strong>
      <span>10 commands, pipes, exit codes for CI</span>
    </div>
    <div class="tour-flow__box tour-flow__box--surface">
      <strong>2. Go library</strong>
      <span>12 public packages, one options style</span>
    </div>
    <div class="tour-flow__box tour-flow__box--surface">
      <strong>3. MCP server</strong>
      <span>17 tools for Claude Code, Cursor, VS Code</span>
    </div>
  </div>
</div>

### The ten commands

Pick a command to see what it does, what it reads, what exit code 1 means, and a real run. The outputs on this page come from the example fleet described [below](#a-fleet-walkthrough), with banner, version and timing lines trimmed.

=== "validate"

    Checks a document against the rules of the version it declares, 2.0 through 3.2. Each finding names its location and, where they apply, the operation it belongs to and the part of the specification it comes from.

    - **Go package:** `validator`
    - **Reads:** a file, a URL, or stdin
    - **Exit code 1:** the document has errors (warnings never change the exit code)
    - **Key flags:** `--strict`, `--no-warnings`, `--format json`, `-s` for line numbers, `-q`

    ```bash
    oastools validate specs/payments.yaml
    ```

    ```text
    Errors (4):
      ✗ document: oas 3.0.3: duplicate operationId 'getPayment' at 'paths./payments/{paymentId}/refunds.post': previously defined at 'paths./payments/{paymentId}.get' (operationIds must be unique across all operations)
      ✗ paths./payments/{paymentId}.get (operationId: getPayment): Path template references parameter '{paymentId}' but it is not declared in parameters
        Spec: https://spec.openapis.org/oas/v3.0.3.html#path-item-object
      ✗ paths./payments/{paymentId}/refunds.post (operationId: getPayment): Duplicate operationId 'getPayment' (first seen at paths./payments/{paymentId}.get)
        Spec: https://spec.openapis.org/oas/v3.0.3.html#operation-object
      ✗ paths./payments/{paymentId}/refunds.post.responses.201.content.application/json.schema (operationId: getPayment): $ref '#/components/schemas/Refund' does not resolve to a location in the document
        Spec: https://spec.openapis.org/oas/v3.0.3.html

    ✗ Validation failed: 4 error(s), 3 warning(s)
    ```

=== "fix"

    Repairs common errors. It adds path parameters the URL template uses but nobody declared, sets `required: true` on path parameters that omit it, and writes a `nullable: true` left beside a `type` in an OAS 3.1 or later document as `"null"` in that type. It leaves one where a `oneOf`, `not` or `if` that accepts null could then refuse it, or where a reference it cannot follow keeps it from telling; the [fixer deep dive](packages/fixer.md) lists every exception. On request it renames illegal schema names (`--fix-schema-names`), creates placeholders for references that point at nothing (`--stub-missing-refs`), removes unused schemas and empty paths (`--prune-schemas`, `--prune-paths`), splits numeric enums written as one comma-separated string (`--expand-csv-enums`), and renames duplicate operation IDs (`--fix-duplicate-operationids`).

    - **Go package:** `fixer`
    - **Reads:** a file, a URL, or stdin
    - **Exit code 1:** the fixed document still has validation errors (it is written all the same)
    - **Key flags:** `--dry-run`, `-o`, `--operationid-template`

    ```bash
    oastools fix --stub-missing-refs --fix-duplicate-operationids -o fixed.yaml specs/payments.yaml
    ```

    ```text
    Fixes Applied (3):
      - [stub-missing-ref] components.schemas.Refund: Created stub schema for missing reference #/components/schemas/Refund
      - [missing-path-parameter] paths./payments/{paymentId}.get.parameters: Added missing path parameter 'paymentId' (type: string)
      - [duplicate-operation-id] paths./payments/{paymentId}/refunds.post.operationId: renamed duplicate operationId "getPayment" to "getPayment2" (first occurrence at GET /payments/{paymentId})
    ```

    The command validates what it wrote, and this file is valid now, so it returns exit code 0. Errors still in the file are listed under "Errors Not Fixed".

=== "parse"

    Prints a summary of the document, then the parsed document as JSON. It prints both for a document that parses but is not valid, which makes it the first command to reach for when another command refuses a file.

    - **Go package:** `parser`
    - **Reads:** a file, a URL, or stdin
    - **Exit code 1:** the document could not be parsed or holds a value of the wrong type (with `--validate-structure`, also when it has structure errors)

    ```bash
    oastools parse specs/users.yaml
    ```

    ```text
    Specification: specs/users.yaml
    OAS Version: 3.0.3
    Source Size: 2.2 KiB
    Paths: 3
    Operations: 3
    Schemas: 3

    Document Type: OpenAPI 3.x
    Title: Users API
    Description:
    Version: 1.5.0
    Servers: 0
    Paths: 3
    ```

    The parsed document follows as JSON.

=== "convert"

    Translates a document between OpenAPI 2.0, 3.0, 3.1 and 3.2, keeps the input format (YAML or JSON), and reports what it rewrote and what the target version cannot say.

    - **Go package:** `converter`
    - **Reads:** a file, a URL, or stdin
    - **Exit code 1:** the conversion failed or reported a critical issue (with `--strict`, a warning too)
    - **Key flags:** `-t` for the target version, `-o`, `--strict`

    ```bash
    oastools convert -t 3.1.0 -o inventory.yaml legacy.yaml
    ```

    ```text
    Source Version: 2.0
    Target Version: 3.1.0

    Conversion Issues (1):
      ℹ components.schemas.Item.properties.note: 'x-nullable: true' replaced by 'null' in 'type'
        Context: OAS 3.1.0 has no 'x-nullable'

    ✓ Conversion successful (1 info, 0 warnings)
    ```

=== "diff"

    Compares a baseline with a proposed revision. With `--breaking` it gives every difference one of four severities: critical (consumers will break), error (consumers may break), warning (consumers should be aware) and info (not breaking). Critical and error together count as breaking.

    - **Go package:** `differ`
    - **Reads:** two files or URLs
    - **Exit code 1:** with `--breaking`, a breaking change was found; without it, only when the comparison itself failed
    - **Key flags:** `--breaking`, `--no-info`, `--format json`

    ```bash
    oastools diff --breaking baseline/users.yaml specs/users.yaml
    ```

    ```text
    endpoint Changes (1):
      ℹ document.paths./users/{userId}/sessions [added] endpoint: endpoint "/users/{userId}/sessions" added

    operation Changes (1):
      ⚠ document.paths./users/{userId}.get.deprecated [modified] operation: deprecated changed from false to true

    parameter Changes (1):
      ✗ document.paths./users.get.parameters[tenant:query] [added] parameter: parameter "tenant" in query added

    response Changes (1):
      ⚠ document.paths./users/{userId}.get.responses[404] [removed] response: response code 404 removed

    schema Changes (2):
      ℹ document.components.schemas.User.properties.displayName [added] schema: property "displayName" added
      ✗ document.paths./users.get.parameters[limit:query].schema.maximum [modified] schema: maximum constraint changed

    info Changes (1):
      ℹ document.info.version [modified] info: API version changed from "1.4.0" to "1.5.0"

    Summary:
      Total changes: 7
      ⚠️  Breaking changes: 2
      Warnings: 2
      Info: 3
    ```

=== "join"

    Merges two or more documents of the same major version (all 2.0 or all 3.x) into one. When two documents declare the same name, a collision strategy decides what happens, and paths, schemas and other components each take their own strategy.

    - **Go package:** `joiner`
    - **Reads:** two or more files or URLs
    - **Exit code 1:** a collision under a strategy that stops, or a version mismatch
    - **Key flags:** `--schema-strategy`, `--path-strategy`, `--equivalence-mode`, `--rename-template`, `--semantic-dedup`, `--post-overlay`

    ```bash
    oastools join --schema-strategy deduplicate-or-rename --equivalence-mode deep \
      --rename-template '{{.Source | pascalCase}}{{.Name}}' \
      -o platform.yaml specs/users.yaml specs/orders.yaml specs/payments.yaml
    ```

    ```text
    Successfully joined 3 specification files
    OAS Version: 3.0.3
    Paths: 8
    Operations: 9
    Schemas: 7

    Collisions resolved: 3

    Warnings (3):
      - schema 'Address' from specs/orders.yaml renamed to 'OrdersAddress'
      - schema 'Error' deduplicated (structurally equivalent): specs/orders.yaml
      - schema 'Error' deduplicated (structurally equivalent): specs/payments.yaml
    ```

=== "overlay"

    Implements the OpenAPI Overlay Specification 1.0.0. An overlay is a small file of changes, each aimed at part of a document with an RFC 9535 JSONPath expression: remove internal endpoints, set a production server URL, or stamp review metadata, all without editing the source file. Two subcommands: `apply` and `validate`.

    - **Go package:** `overlay`
    - **Reads:** a document and an overlay
    - **Exit code 1:** the overlay failed (with `--strict`, also when a target matches nothing)
    - **Key flags:** `-s` for the document, `--dry-run`, `--strict`, `-o`

    ```bash
    oastools overlay apply --dry-run -s specs/users.yaml platform-overlay.yaml
    ```

    ```text
    Would apply: 2 action(s)
    Would skip:  0 action(s)

    Proposed Changes:
      [0] update: Name the joined document (1 match(es))
      [1] update: Mark every operation as reviewed (3 match(es))
    ```

=== "walk"

    Lists parts of a document as a table, or as JSON or YAML. Six subcommands: `operations`, `schemas`, `parameters`, `responses`, `security` and `paths`. Each has filters, and `--extension` selects by vendor extension, for example every operation marked `x-internal=true`.

    - **Go package:** `walker`
    - **Reads:** a file, a URL, or stdin
    - **Exit code 1:** the query failed
    - **Key flags:** `--format json`, `--detail`, `--extension`, `-q`

    ```bash
    oastools walk responses --status '4xx' platform.yaml
    ```

    ```text
    STATUS  DESCRIPTION            PATH                   METHOD  EXTENSIONS
    400     The order was refused  /orders                POST
    404     No such payment        /payments/{paymentId}  GET
    ```

=== "generate"

    Writes Go code from a document: a type for every schema, an HTTP client with a method per operation, and a server interface. Optional extras include a router for the standard library or chi, request binding, validation middleware, test stubs, OAuth2 flows with PKCE, and OpenID Connect discovery.

    - **Go package:** `generator`
    - **Reads:** a file, a URL, or stdin
    - **Exit code 1:** generation failed
    - **Key flags:** `--client`, `--server`, `-o`, `-p` for the package name

    ```bash
    oastools generate --client --server -o ./gen -p users specs/users.yaml
    ```

    ```text
    Package: users
    Types: 3
    Operations: 3

    Generated Files (4):
      - ./gen/types.go (649 bytes)
      - ./gen/client.go (7480 bytes)
      - ./gen/server.go (1726 bytes)
      - ./gen/README.md (929 bytes)

    ✓ Generation successful
    ```

=== "mcp"

    Starts a Model Context Protocol server on standard input and output, so an AI coding assistant can call the same engine. It offers 17 tools: nine core tools and eight walk tools. See [AI assistants and MCP](#ai-assistants-and-mcp) below.

    - **Go package:** every package above
    - **Reads:** MCP messages on stdin
    - **Runs until:** the MCP client ends the process

    ```bash
    oastools mcp
    ```

!!! tip "Commands chain"

    For a command that reads one document, a file name of `-` means standard input, so commands pipe into each other with no temporary files:

    ```bash
    curl -s https://example.com/swagger.yaml | oastools convert -q -t 3.0.3 - | oastools validate -q -
    ```

## A fleet walkthrough

An organization runs many services. Each has an OpenAPI document, owned by a different team and changing on that team's schedule. The platform team has four recurring questions: is every document correct, what changed and did it break anyone, how do we stop a bad change before it ships, and how do we publish one catalog for everything.

The example fleet is three invented services, all OpenAPI 3.0.3. Every output below is a real run against them.

| Service | Document | API version | Paths | Operations | Schemas |
|---------|----------|-------------|-------|------------|---------|
| Users | `specs/users.yaml` | 1.5.0 | 3 | 3 | 3 |
| Orders | `specs/orders.yaml` | 2.1.0 | 2 | 3 | 3 |
| Payments | `specs/payments.yaml` | 0.9.0 | 3 | 3 | 2, then 3 after repair |

The same steps apply to three services or to three hundred, because each per document step is one command inside a loop.

=== "1. Validate"

    **Payments fails with 4 errors. Orders and Users pass with warnings.**

    With `--format json` the result is structured, so a short loop turns the fleet into one report:

    ```bash
    for f in specs/*.yaml; do
      oastools validate --format json "$f" |
        jq -r --arg f "$f" '[$f, .Version, (if .Valid then "valid" else "INVALID" end), (.Errors|length), (.Warnings|length)] | @tsv'
    done
    ```

    | Document | OpenAPI version | Result | Errors | Warnings |
    |----------|-----------------|--------|-------:|---------:|
    | specs/orders.yaml | 3.0.3 | valid | 0 | 3 |
    | specs/payments.yaml | 3.0.3 | **INVALID** | 4 | 3 |
    | specs/users.yaml | 3.0.3 | valid | 0 | 3 |

    The Payments document has three real defects: two operations share one operation ID, a path parameter is used but never declared, and a reference points at a schema that does not exist. The [validate tab above](#the-ten-commands) shows the full output.

    Each JSON record carries `Path` and `Message`, and where they apply `SpecRef`, an `OperationContext` (method, path and operation ID, so a finding can be routed to the team that owns the endpoint), and `Line`, `Column` and `File` when source maps are on.

    A reasonable fleet policy is to block on errors, which the specification forbids, and to track warnings, such as an operation with no summary, as a trend.

=== "2. Fix"

    **Three defects repaired automatically. Payments validates afterwards.**

    ```bash
    oastools fix --stub-missing-refs --fix-duplicate-operationids -o specs/payments.yaml specs/payments.yaml
    ```

    ```text
    Fixes Applied (3):
      - [stub-missing-ref] components.schemas.Refund: Created stub schema for missing reference #/components/schemas/Refund
      - [missing-path-parameter] paths./payments/{paymentId}.get.parameters: Added missing path parameter 'paymentId' (type: string)
      - [duplicate-operation-id] paths./payments/{paymentId}/refunds.post.operationId: renamed duplicate operationId "getPayment" to "getPayment2" (first occurrence at GET /payments/{paymentId})
    ```

    ```bash
    oastools validate --no-warnings specs/payments.yaml
    ```

    ```text
    ✓ Validation passed
    ```

    | Service | Before | After |
    |---------|--------|-------|
    | orders.yaml | 0 errors | 0 errors |
    | payments.yaml | **4 errors** | 0 errors |
    | users.yaml | 0 errors | 0 errors |

    !!! warning "Two cautions for a fleet"

        A stub is a placeholder, not a design. The `Refund` schema now exists but is empty, so the owning team still has to describe it.

        The default new operation ID is the old one with a number added. With `--operationid-template '{method}{path:pascal}'` the refund operation becomes `postPaymentsPaymentIdRefunds` instead of `getPayment2`.

=== "3. Diff and gate"

    **Exit code 1 stops a breaking change before it merges.**

    The Users team proposes version 1.5.0. Compared with the 1.4.0 baseline there are seven changes:

    | Change | Severity | Why |
    |--------|----------|-----|
    | New required query parameter `tenant` | Breaking | Every existing caller omits it and will be refused |
    | `limit` maximum lowered from 100 to 50 | Breaking | A caller sending 75 was valid yesterday and is invalid today |
    | `getUser` marked deprecated | Warning | Nothing breaks yet, but consumers should plan |
    | 404 response removed | Warning | Consumers that handle it lose a documented case |
    | New endpoint for sessions | Info | Purely additive |
    | New optional property `displayName` | Info | Purely additive |
    | Version number changed | Info | Metadata |

    === "Breaking changes only"

        ```bash
        oastools diff --breaking --no-info baseline/users.yaml specs/users.yaml
        ```

        ```text
        operation Changes (1):
          ⚠ document.paths./users/{userId}.get.deprecated [modified] operation: deprecated changed from false to true

        parameter Changes (1):
          ✗ document.paths./users.get.parameters[tenant:query] [added] parameter: parameter "tenant" in query added

        response Changes (1):
          ⚠ document.paths./users/{userId}.get.responses[404] [removed] response: response code 404 removed

        schema Changes (1):
          ✗ document.paths./users.get.parameters[limit:query].schema.maximum [modified] schema: maximum constraint changed

        Summary:
          Total changes: 4
          ⚠️  Breaking changes: 2
          Warnings: 2
        ```

        Exit code 1. Without `--no-info` the same run lists all seven changes, as the [diff tab above](#the-ten-commands) shows.

    === "A gate script"

        This script gates one service's change. It stops on an invalid document and on a breaking change, and prints the breaking changes so the author sees why.

        ```bash
        #!/usr/bin/env bash
        # Usage: ci-gate.sh <baseline> <proposed>
        set -u
        baseline="$1"; proposed="$2"; status=0

        echo "1. validate"
        if ! oastools validate -q --no-warnings "$proposed"; then
          echo "   FAIL: the proposed spec is not valid"; status=1
        fi

        echo "2. breaking changes"
        if ! oastools diff --breaking --no-info --format json "$baseline" "$proposed" > diff.json; then
          echo "   FAIL: $(jq .BreakingCount diff.json) breaking change(s)"
          jq -r '.Changes[] | select(.Severity == 0 or .Severity == 3) | "   " + .Path + ": " + .Message' diff.json
          status=1
        fi
        exit $status
        ```

        Run against the Users change, it stops the pipeline with exit code 1:

        ```text
        1. validate
        2. breaking changes
           FAIL: 2 breaking change(s)
           document.paths./users.get.parameters[limit:query].schema.maximum: maximum constraint changed
           document.paths./users.get.parameters[tenant:query]: parameter "tenant" in query added
        ```

        Run against the Orders document, which did not change, it passes with exit code 0:

        ```text
        1. validate
        2. breaking changes
        ```

    !!! note "What diff does not report"

        Today `diff` reports nothing for changes to operation summaries, descriptions and tags, parameter descriptions, schema defaults and examples, operation security requirements and OAuth scopes, and server variables, among others. [Detecting API Breaking Changes](breaking-changes.md#not-reported) has the full list.

=== "4. Join"

    **All three documents declare `Error`. Users and Orders both declare `Address`, and they differ.**

    The three `Error` schemas are identical. The two `Address` schemas are not: the Orders one has an extra postal code. Pick a strategy to see what it does with them.

    === "deduplicate-or-rename"

        Merges schemas that really are the same and renames the ones that differ, so nothing is lost and nothing stops. This is the strategy that fits a fleet. Result: **7 schemas**, exit code 0.

        ```bash
        oastools join --schema-strategy deduplicate-or-rename --equivalence-mode deep \
          --rename-template '{{.Source | pascalCase}}{{.Name}}' \
          --post-overlay platform-overlay.yaml \
          -o platform.yaml specs/users.yaml specs/orders.yaml specs/payments.yaml
        ```

        ```text
        Successfully joined 3 specification files
        OAS Version: 3.0.3
        Paths: 8
        Operations: 9
        Schemas: 7

        Collisions resolved: 3

        Warnings (3):
          - schema 'Address' from specs/orders.yaml renamed to 'OrdersAddress'
          - schema 'Error' deduplicated (structurally equivalent): specs/orders.yaml
          - schema 'Error' deduplicated (structurally equivalent): specs/payments.yaml
        ```

        The three `Error` schemas became one. The Orders address was renamed `OrdersAddress`, and every reference to it inside the Orders operations was rewritten to follow. The joined document validates cleanly.

    === "accept-left"

        The default for schemas. Keeps the first definition and warns about each collision. Fine for `Error`, wrong for `Address`: the catalog keeps the Users shape, so the Orders postal code is gone, with only a warning to say so. Result: **6 schemas**, exit code 0.

        ```bash
        oastools join -o platform.yaml specs/users.yaml specs/orders.yaml specs/payments.yaml
        ```

        ```text
        Collisions resolved: 3

        Warnings (3):
          - components.schemas 'Address' kept existing value: source specs/orders.yaml
          - components.schemas 'Error' kept existing value: source specs/orders.yaml
          - components.schemas 'Error' kept existing value: source specs/payments.yaml
        ```

    === "accept-right"

        Keeps the last definition. The Orders `Address` replaces the Users one. Result: **6 schemas**, exit code 0.

        ```bash
        oastools join --schema-strategy accept-right -o platform.yaml specs/users.yaml specs/orders.yaml specs/payments.yaml
        ```

        ```text
        Collisions resolved: 3

        Warnings (3):
          - components.schemas 'Address' overwritten: source specs/orders.yaml
          - components.schemas 'Error' overwritten: source specs/orders.yaml
          - components.schemas 'Error' overwritten: source specs/payments.yaml
        ```

    === "fail"

        Stops on the first collision and says exactly where it is. Good for finding out what collides. Exit code 1.

        ```bash
        oastools join --schema-strategy fail -o platform.yaml specs/users.yaml specs/orders.yaml specs/payments.yaml
        ```

        ```text
        Error: joining specifications: joiner: collision in components.schemas: 'Address'
          First defined in:  specs/users.yaml at components.schemas.Address
          Also defined in:   specs/orders.yaml at components.schemas.Address
          Strategy: fail (set --schema-strategy to 'accept-left' or 'accept-right' to resolve)
        ```

    === "fail-on-paths"

        A path strategy: stops only when two documents declare the same path, and leaves schema names to the schema strategy. The three services share no path, so the join goes through, and the schemas fall to the default `accept-left`. Result: **6 schemas**, exit code 0.

        ```bash
        oastools join --path-strategy fail-on-paths -o platform.yaml specs/users.yaml specs/orders.yaml specs/payments.yaml
        ```

        ```text
        Collisions resolved: 3

        Warnings (3):
          - components.schemas 'Address' kept existing value: source specs/orders.yaml
          - components.schemas 'Error' kept existing value: source specs/orders.yaml
          - components.schemas 'Error' kept existing value: source specs/payments.yaml
        ```

    === "rename-left"

        Keeps both. The earlier definition takes a new name and the later one keeps the original. Result: **9 schemas**, exit code 0.

        ```bash
        oastools join --schema-strategy rename-left -o platform.yaml specs/users.yaml specs/orders.yaml specs/payments.yaml
        ```

        ```text
        Collisions resolved: 3

        Warnings (3):
          - schema 'Address' from specs/users.yaml renamed to 'Address_users' (incoming document takes the original name)
          - schema 'Error' from specs/users.yaml renamed to 'Error_users' (incoming document takes the original name)
          - schema 'Error' from specs/orders.yaml renamed to 'Error_orders' (incoming document takes the original name)
        ```

    === "rename-right"

        Keeps both. The earlier definition keeps the original name and the later one takes a new name, even where the two are identical. Result: **9 schemas**, exit code 0.

        ```bash
        oastools join --schema-strategy rename-right -o platform.yaml specs/users.yaml specs/orders.yaml specs/payments.yaml
        ```

        ```text
        Collisions resolved: 3

        Warnings (3):
          - schema 'Address' from specs/orders.yaml renamed to 'Address_orders'
          - schema 'Error' from specs/orders.yaml renamed to 'Error_orders'
          - schema 'Error' from specs/payments.yaml renamed to 'Error_payments'
        ```

    === "deduplicate"

        Merges identical schemas and stops when two differ. Good for enforcing shared models: the `Address` difference is refused. Exit code 1.

        ```bash
        oastools join --schema-strategy deduplicate --equivalence-mode deep -o platform.yaml specs/users.yaml specs/orders.yaml specs/payments.yaml
        ```

        ```text
        Error: joining specifications: schema 'Address' collision: not equivalent, deduplicate strategy requires identical schemas (found 1 differences)
        ```

=== "5. Query the catalog"

    **8 paths, 9 operations, 7 schemas, every operation marked `x-reviewed`.**

    The joined `platform.yaml` is an ordinary OpenAPI 3.0.3 document, so every command applies to it. The post overlay gave it its own title, Example Platform API, and marked every operation as reviewed.

    ```bash
    oastools walk operations platform.yaml
    ```

    ```text
    METHOD  PATH                           SUMMARY  TAGS      EXTENSIONS
    GET     /orders                                 orders    x-reviewed=true
    POST    /orders                                 orders    x-reviewed=true
    GET     /orders/{orderId}                       orders    x-reviewed=true
    POST    /payments                               payments  x-reviewed=true
    GET     /payments/{paymentId}                   payments  x-reviewed=true
    POST    /payments/{paymentId}/refunds           payments  x-reviewed=true
    GET     /users                                  users     x-reviewed=true
    GET     /users/{userId}                         users     x-reviewed=true
    GET     /users/{userId}/sessions                users     x-reviewed=true
    ```

    ```bash
    oastools walk parameters --in query platform.yaml
    ```

    ```text
    NAME    IN     REQUIRED  PATH     METHOD  EXTENSIONS
    status  query  false     /orders  GET
    limit   query  false     /users   GET
    tenant  query  true      /users   GET
    ```

    !!! example "A nightly fleet job"

        1. Fetch every service's released document.
        2. Validate each one with JSON output and store the counts.
        3. Convert any 2.0 documents to the fleet's 3.x version.
        4. Join everything with `deduplicate-or-rename` and a post overlay.
        5. Validate the catalog.
        6. Diff the catalog against yesterday's and publish the change log.

## Parse once

Parsing YAML or JSON and resolving `$ref` is the most expensive step in an OpenAPI pipeline. In the Go library a program parses a document one time and hands the `*parser.ParseResult` to every other package.

<div class="tour-bars">
  <div class="tour-bar"><span>Join</span><span class="tour-bar__track"><span class="tour-bar__fill" style="width: 90%"></span></span><span class="tour-bar__value">54x</span></div>
  <div class="tour-bar"><span>Fix</span><span class="tour-bar__track"><span class="tour-bar__fill" style="width: 60%"></span></span><span class="tour-bar__value">36x</span></div>
  <div class="tour-bar"><span>Diff</span><span class="tour-bar__track"><span class="tour-bar__fill" style="width: 46.7%"></span></span><span class="tour-bar__value">28x</span></div>
  <div class="tour-bar"><span>Validate</span><span class="tour-bar__track"><span class="tour-bar__fill" style="width: 41.7%"></span></span><span class="tour-bar__value">25x</span></div>
  <div class="tour-bar"><span>Convert</span><span class="tour-bar__track"><span class="tour-bar__fill" style="width: 35%"></span></span><span class="tour-bar__value">21x</span></div>
  <div class="tour-bar"><span>Overlay apply</span><span class="tour-bar__track"><span class="tour-bar__fill" style="width: 13.3%"></span></span><span class="tour-bar__value">8x</span></div>
</div>

Speedup when an operation is given a parsed document, compared with starting from the file each time. Measured on a small document. Source: [Benchmarks](benchmarks.md).
{ .tour-caption }

Every package follows the same functional options style, so learning one teaches the rest.

=== "Parse once"

    ```go
    result, err := parser.ParseWithOptions(parser.WithFilePath("api.yaml"))
    if err != nil {
        return err
    }

    // Reuse the parsed document in memory.
    vResult, _ := validator.ValidateWithOptions(validator.WithParsed(*result))
    fResult, _ := fixer.FixWithOptions(fixer.WithParsed(*result))
    ```

=== "Breaking changes"

    ```go
    result, err := differ.DiffWithOptions(
        differ.WithSourceFilePath("api-v1.yaml"),
        differ.WithTargetFilePath("api-v2.yaml"),
        differ.WithMode(differ.ModeBreaking),
        differ.WithIncludeInfo(true),
    )

    if result.HasBreakingChanges {
        fmt.Printf("Found %d breaking changes\n", result.BreakingCount)
    }
    ```

=== "Live HTTP"

    ```go
    parsed, _ := parser.ParseWithOptions(parser.WithFilePath("openapi.yaml"))
    v, _ := httpvalidator.New(parsed)

    req, _ := http.NewRequest("GET", "/users/123?page=1", nil)
    result, err := v.ValidateRequest(req)
    // A valid result carries the path and query parameters,
    // already converted to their declared types.
    ```

=== "Builder"

    ```go
    spec := builder.New(parser.OASVersion300).
        SetTitle("User API").
        SetVersion("1.0.0").
        AddOperation(http.MethodGet, "/users/{id}",
            builder.WithOperationID("getUserByID"),
            builder.WithPathParam("id", "string"),
            builder.WithResponse(http.StatusOK, User{}),
        )
    doc, err := spec.BuildOAS3()
    ```

    A related type, `ServerBuilder`, builds a runnable HTTP server from the same description. The [browser demo](https://oastools.robnrob.com) is built with it.

### The twelve public packages

The import path is `github.com/erraggy/oastools/` followed by the package name.

| Group | Package | What it does |
|-------|---------|--------------|
| Spec lifecycle | [`parser`](packages/parser.md) | Reads YAML or JSON from files, URLs or readers, detects the version, resolves references |
| Spec lifecycle | [`validator`](packages/validator.md) | Checks structure and meaning against the declared version |
| Spec lifecycle | [`fixer`](packages/fixer.md) | Repairs common validation errors |
| Spec lifecycle | [`converter`](packages/converter.md) | Converts between OpenAPI 2.0, 3.0, 3.1 and 3.2 |
| Multi spec operations | [`joiner`](packages/joiner.md) | Merges documents, with collision strategies and schema deduplication |
| Multi spec operations | [`differ`](packages/differ.md) | Compares two documents and classifies breaking changes |
| Multi spec operations | [`overlay`](packages/overlay.md) | Applies OpenAPI Overlay 1.0.0 files with JSONPath targeting |
| Code and query | [`generator`](packages/generator.md) | Generates Go clients, servers and types, with security support |
| Code and query | [`builder`](packages/builder.md) | Constructs OpenAPI documents in Go code, and includes `ServerBuilder` |
| Code and query | [`walker`](packages/walker.md) | Traverses a document with typed handlers and flow control |
| Runtime | [`httpvalidator`](packages/httpvalidator.md) | Validates live HTTP requests and responses against a document |
| Runtime | `oaserrors` | Structured error types for programmatic handling |

### Safe with documents you did not write

- **Confined file references.** A reference to another file resolves only inside a directory the caller named, and HTTP references are off unless explicitly enabled.
- **Resource limits.** Reference depth, the number of external documents and the file size are bounded and configurable. By default a document may be up to 100 MiB and a file it references up to 10 MiB.
- **Structured errors.** `oaserrors` works with `errors.Is` and `errors.As`, with types for parse, reference, validation, resource limit, conversion and configuration errors.
- **Safe copies.** The parser's document types have generated `DeepCopy` methods, so a program can change a copy without touching the original.
- **Deterministic output.** The same input gives the same output, in the same order, on every run.

## Versions and corpus

The same idea is spelled differently in each OpenAPI version. A field that may be null is `x-nullable: true` in 2.0, `nullable: true` in 3.0, and `"null"` inside the `type` list from 3.1 on. The converter follows one rule: **report a loss, never approximate.**

| Version | What sets it apart |
|---------|--------------------|
| **2.0** (Swagger) | One host and one `basePath`, shared `definitions`, body parameters. Still common in older services. |
| **3.0** (3.0.0 to 3.0.4) | `servers`, `components`, `requestBody`, several media types per response. |
| **3.1** (3.1.0 to 3.1.2) | JSON Schema 2020-12, `type` lists that can hold `"null"`, webhooks. |
| **3.2** (3.2.0 to 3.2.1) | The `QUERY` method, `additionalOperations`, tag hierarchies, streaming media types, the OAuth device flow. |

### What convert supports

| From | To | Support |
|------|----|---------|
| 2.0 | 3.0, 3.1 or 3.2 | Full support |
| 3.x | a higher 3.x | Full support, each rewrite reported |
| 3.x | 2.0 | Some features cannot be expressed. Most are reported, but not every schema keyword: `oneOf`, `anyOf`, `not` and `const`, for example, are written as they are |
| 3.1 | 3.0 | Accepted. Not everything 3.1 adds is rewritten or reported yet |
| 3.2 | 3.0 or 3.1 | Lossy: each 3.2 field in use is preserved and reported, so the result is not valid for the target until you act on it |

With `--strict`, a reported warning fails the command. A downgrade can still carry across something the target version does not define without reporting it, and `validate` catches only some of those, so read what a downgrade writes. The [converter deep dive](packages/converter.md), the [CLI reference](cli-reference.md) and the [white paper](whitepaper.md#7-converter-package) have the detail for each pair.

### The corpus

24 public API documents, each pinned by checksum. What the commands report for each one is recorded, so a change in behavior shows up as a visible difference.

| OpenAPI version | Documents |
|-----------------|-----------|
| 2.0 (4) | Petstore, Harbor, Docker Engine, Kubernetes |
| 3.0 (9) | Petstore, PayPal Invoicing, Box, Plaid, Asana, DigitalOcean, Stripe, GitHub, Microsoft Graph (45 MB) |
| 3.1 (7) | Petstore, Scalar Galaxy, US National Weather Service, Adyen Checkout, Discord, OpenAI, GitHub |
| 3.2 (4) | Two OpenAPI Initiative examples, Train Travel, Docker Engine |

## AI assistants and MCP

`oastools mcp` starts a Model Context Protocol server on standard input and output. Instead of guessing which endpoints lack a 4xx response, or whether a schema change breaks consumers, an assistant such as Claude Code, Cursor or VS Code calls the engine and reads the answer. Every tool takes a document as a file path, a URL, or inline content.

| Kind | Tools |
|------|-------|
| Core (9) | `validate`, `parse`, `fix`, `convert`, `diff`, `join`, `overlay_apply`, `overlay_validate`, `generate` |
| Walk (8) | `walk_operations`, `walk_schemas`, `walk_parameters`, `walk_responses`, `walk_headers`, `walk_security`, `walk_paths`, `walk_refs` |

=== "Claude Code"

    The plugin configures the server:

    ```text
    /plugin marketplace add erraggy/oastools
    /plugin install oastools
    ```

=== "Any other MCP client"

    ```json
    {
      "mcpServers": {
        "oastools": {
          "type": "stdio",
          "command": "oastools",
          "args": ["mcp"]
        }
      }
    }
    ```

The server is configured with `OASTOOLS_` environment variables. The defaults:

- The document cache is on: 10 documents, kept 15 minutes for files and 5 minutes for URLs.
- Walk tools return 100 results, or 25 in detail mode.
- Private network addresses are not fetched.

See [MCP Server](mcp-server.md) for every tool and setting, and [Claude Code Plugin](claude-code-plugin.md) for the plugin.

## 152 releases, three phases

The repository was created on November 9, 2025, and v1.0.0 shipped a day later. The toolkit grew outward for two months, reached AI assistants in February 2026, and spent the second half of 2026 on conformance, security and determinism.

=== "1. Breadth"

    **November 2025 to January 2026.** The toolkit grew outward: the converter, differ, builder, generator, fixer and overlay packages all arrived.

    | Date | Version | Milestone |
    |------|---------|-----------|
    | Nov 10, 2025 | v1.0.0 | First release |
    | Nov 16, 2025 | v1.5.0 | The converter: translate between OpenAPI versions |
    | Nov 18, 2025 | v1.7.0 | Benchmark infrastructure and performance work |
    | Nov 21, 2025 | v1.9.0 | The `diff` command and the differ package |
    | Nov 29, 2025 | v1.12.0 | The builder package: construct documents in Go code |
    | Dec 5, 2025 | v1.16.0 | The generator package and the `generate` command |
    | Dec 7, 2025 | v1.19.0 | The fixer package, starting with missing path parameters |
    | Dec 13, 2025 | v1.24.0 | OpenAPI Overlay Specification 1.0.0 support |
    | Dec 15, 2025 | v1.27.0 | Source maps: line numbers in findings |
    | Dec 28, 2025 | v1.34.0 | `ServerBuilder`: runnable HTTP servers from a description |

=== "2. Reach"

    **February and March 2026.** Documents became queryable, and a day later every capability was available to AI assistants.

    | Date | Version | Milestone |
    |------|---------|-----------|
    | Feb 13, 2026 | v1.50.0 | The `walk` command: query documents from the command line |
    | Feb 14, 2026 | v1.51.0 | The MCP server and the Claude Code plugin |
    | Feb 21, 2026 | v1.52.0 | Security hardening across all packages |

=== "3. Depth"

    **July to December 2026.** The focus moved from new features to correctness.

    | Date | Version | Milestone |
    |------|---------|-----------|
    | Aug 1, 2026 | v1.59.0 | Full OpenAPI 3.2 support, and validation reaches much more of each document |
    | Aug 8, 2026 | v1.61.0 | Eight joiner correctness fixes |
    | Aug 24, 2026 | v1.64.0 | Deduplication learns that a name can carry meaning, such as origin and destination |
    | Nov 28, 2026 | v1.68.0 | Security hardening: confined file references, bounded resolution, escaped generated code |
    | Dec 5, 2026 | v1.71.0 | Conversion that keeps what the author wrote |
    | Dec 13, 2026 | v1.74.0 | Join, convert and builder fidelity, and a much faster validate |
    | Dec 20, 2026 | v1.75.0 | Faster on large documents, and one answer on every run |
    | Dec 27, 2026 | v1.76.0 | Stricter validation, conversions the target version can read, and numbers that keep their digits |
    | Dec 28, 2026 | v1.77.0 | Limits on what a document or a request can cost, on by default |
    | Dec 29, 2026 | v1.78.0 | Breaking changes graded by the direction a schema travels, a limit on what fixes can add, and builds beside yaml v4.0.0 again |
    | Dec 30, 2026 | v1.78.1 | Generated clients encode path values, and fixes read a reference that goes on past a schema |
    | Jan 2, 2027 | v1.79.0 | Requests are matched under the base path and to the operation that handles them, and fix exits 1 when its output is not valid |

Two rules come up again and again in the release notes.

<div class="tour-rules">
  <div class="tour-rule">
    <strong>1. Report a loss, never approximate.</strong>
    <span>When the target of a conversion cannot say what the source says, oastools reports it instead of writing something close. Where it does not yet, that is a defect.</span>
  </div>
  <div class="tour-rule">
    <strong>2. One answer on every run.</strong>
    <span>The same input produces the same output, the same warnings and the same order, every time.</span>
  </div>
</div>

## Install

```bash
# Homebrew (macOS or Linux)
brew install erraggy/oastools/oastools

# Or with Go 1.26 or later
go install github.com/erraggy/oastools/cmd/oastools@latest
```

Nothing to install for the [browser demo](https://oastools.robnrob.com), which runs validate, convert, diff, fix, join and overlay on your own document.

| Resource | Address |
|----------|---------|
| Source code | [github.com/erraggy/oastools](https://github.com/erraggy/oastools) |
| Go package reference | [pkg.go.dev/github.com/erraggy/oastools](https://pkg.go.dev/github.com/erraggy/oastools) |
| Go library guide | [Developer Guide](developer-guide.md) |
| Every command and flag | [CLI Reference](cli-reference.md) |

## Glossary

| Term | Meaning |
|------|---------|
| Breaking change | A change that can make an existing API consumer fail, such as a removed endpoint or a new required parameter. Critical and error severity in `diff`. |
| Collision and strategy | When joining, two documents that declare the same schema or path name. The strategy decides whether to keep the first, keep the last, stop, rename, or merge. |
| Exit code 1 | What a command returns when validation finds errors, `diff --breaking` finds a breaking change, or a join stops on a collision. A pipeline step fails on it, so no plugin is needed for a CI gate. |
| Fleet | A large group of services owned by one organization, each publishing its own OpenAPI document. |
| JSONPath (RFC 9535) | The query language an overlay uses to aim a change at part of a document. |
| MCP (Model Context Protocol) | An open protocol that lets an AI assistant call external tools, here over standard input and output. |
| Overlay | A separate file (OpenAPI Overlay 1.0.0) listing changes to apply to a document, such as removing internal endpoints, without editing the source. |
| Parse once | Reading a document one time and passing the parsed result to the validator, converter, differ, joiner and fixer. |
| `$ref` | A reference that reuses a definition from elsewhere in the same document or from another file. |
| Semantic deduplication | A join pass (`--semantic-dedup`) that finds schemas with different names and the same shape, while keeping apart names that carry meaning, such as `OriginAddress` and `DestinationAddress`. |
| Source map | Line and column positions recorded while parsing, so a finding points at a line in the YAML or JSON. |
| Vendor extension | A custom field whose name begins with `x-`, such as `x-internal`. oastools keeps them, and `walk` can filter by them. |
