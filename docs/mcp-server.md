# MCP Server

oastools includes a built-in [Model Context Protocol](https://modelcontextprotocol.io/) (MCP) server that exposes all capabilities as tools over stdio transport. This allows LLM agents and AI-powered editors to validate, fix, convert, diff, join, parse, overlay, generate, and walk OpenAPI specs programmatically.

## Prerequisites

The MCP server is built into the `oastools` binary. Install it first:

```bash
brew install erraggy/oastools/oastools                   # Homebrew (macOS/Linux)
go install github.com/erraggy/oastools/cmd/oastools@latest  # Go install (requires Go 1.26+)
```

Or download a pre-built binary from the [Releases page](https://github.com/erraggy/oastools/releases/latest).

## Quick Start

```bash
oastools mcp
```

The server communicates over stdin/stdout using JSON-RPC, following the MCP specification. It is designed to be launched by an MCP client (such as Claude Code, Cursor, or any MCP-compatible host) rather than used interactively.

### Claude Code

The easiest way to use the MCP server with Claude Code is to install the [oastools plugin](claude-code-plugin.md), which configures the server and registers guided skills automatically. Run inside Claude Code:

```text
/plugin marketplace add erraggy/oastools
/plugin install oastools
```

Alternatively, add it manually to your project's `.mcp.json`:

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

### Other MCP Clients

Any MCP-compatible client can launch the server. The transport is stdio: the client spawns `oastools mcp` as a subprocess and communicates via stdin/stdout.

---

## Configuration

All server defaults are configurable via `OASTOOLS_*` environment variables. The Go MCP SDK does not support `initializationOptions`, so environment variables are the configuration mechanism. Set them in your MCP client's server configuration.

### Environment Variables

| Variable | Type | Default | Description |
|----------|------|---------|-------------|
| `OASTOOLS_CACHE_ENABLED` | bool | `true` | Enable/disable spec caching entirely |
| `OASTOOLS_CACHE_MAX_SIZE` | int | `10` | Maximum number of cached specs |
| `OASTOOLS_CACHE_FILE_TTL` | duration | `15m` | Cache TTL for local file specs |
| `OASTOOLS_CACHE_URL_TTL` | duration | `5m` | Cache TTL for URL-fetched specs |
| `OASTOOLS_CACHE_CONTENT_TTL` | duration | `15m` | Cache TTL for inline content specs |
| `OASTOOLS_CACHE_SWEEP_INTERVAL` | duration | `60s` | How often the background sweeper runs |
| `OASTOOLS_WALK_LIMIT` | int | `100` | Default result limit for walk tools |
| `OASTOOLS_WALK_DETAIL_LIMIT` | int | `25` | Default limit in detail mode |
| `OASTOOLS_VALIDATE_STRICT` | bool | `false` | Enable strict validation by default |
| `OASTOOLS_VALIDATE_NO_WARNINGS` | bool | `false` | Suppress warnings by default |
| `OASTOOLS_CONVERT_APPLY_EXTENSIONS_BESIDE_REF` | bool | `false` | Default for convert's `apply_extensions_beside_ref` |
| `OASTOOLS_JOIN_PATH_STRATEGY` | string | *(none)* | Default path collision strategy for join |
| `OASTOOLS_JOIN_SCHEMA_STRATEGY` | string | *(none)* | Default schema collision strategy for join |
| `OASTOOLS_ALLOW_PRIVATE_IPS` | bool | `false` | Allow resolution of private/loopback IPs |
| `OASTOOLS_MAX_INLINE_SIZE` | int | `10485760` | Maximum size of inline content (10 MiB) |
| `OASTOOLS_MAX_LIMIT` | int | `1000` | Maximum result limit for walk tools |
| `OASTOOLS_MAX_JOIN_SPECS` | int | `20` | Maximum number of specs in a join operation |

Duration values use Go syntax: `30s`, `5m`, `1h`. Invalid values log a warning and fall back to the default.

### Client Configuration Examples

**Claude Code** (`.mcp.json`):

```json
{
  "mcpServers": {
    "oastools": {
      "type": "stdio",
      "command": "oastools",
      "args": ["mcp"],
      "env": {
        "OASTOOLS_CACHE_FILE_TTL": "30m",
        "OASTOOLS_VALIDATE_STRICT": "true",
        "OASTOOLS_WALK_LIMIT": "50"
      }
    }
  }
}
```

**Claude Desktop** (`claude_desktop_config.json`):

```json
{
  "mcpServers": {
    "oastools": {
      "command": "oastools",
      "args": ["mcp"],
      "env": {
        "OASTOOLS_CACHE_URL_TTL": "10m",
        "OASTOOLS_JOIN_PATH_STRATEGY": "accept-left"
      }
    }
  }
}
```

---

## Tools (17)

The server registers 17 tools organized into two categories: 9 core tools and 8 walk tools.

### Core Tools

| Tool | Description |
|------|-------------|
| `validate` | Validate an OAS document against its version schema |
| `parse` | Parse an OAS document and return a structural summary |
| `fix` | Auto-fix common OAS issues (duplicate IDs, missing parameters, etc.) |
| `convert` | Convert between OAS versions (2.0, 3.0, 3.1, 3.2) |
| `diff` | Compare two specs and detect breaking changes |
| `join` | Merge multiple specs with collision strategies |
| `overlay_apply` | Apply an Overlay document to a spec |
| `overlay_validate` | Validate an Overlay document structure |
| `generate` | Generate Go client/server/types from a spec |

### Walk Tools

| Tool | Description |
|------|-------------|
| `walk_operations` | Query operations by method, path, tag, operationId, or deprecated status |
| `walk_schemas` | Query schemas by name, type, or component/inline location |
| `walk_parameters` | Query parameters by location, name, path, or method |
| `walk_responses` | Query responses by status code, path, or method |
| `walk_headers` | Query headers by name, path, method, status code, or component location |
| `walk_security` | Query security schemes by name or type |
| `walk_paths` | Query path items by path pattern (supports `*` glob) |
| `walk_refs` | Query `$ref` references by target pattern or node type |

---

## Input Model

Every tool except `overlay_validate` accepts an OpenAPI spec through a `spec` object with three mutually exclusive input modes:

| Field | Description |
|-------|-------------|
| `file` | Path to an OAS file on disk (a regular file, not a URL) |
| `url` | An `http://` or `https://` URL to fetch the document from |
| `content` | Inline OAS document content (JSON or YAML string) |

Exactly one must be provided.

```json
{"spec": {"file": "openapi.yaml"}}
```

```json
{"spec": {"url": "https://example.com/api/openapi.yaml"}}
```

```json
{"spec": {"content": "{\"openapi\": \"3.1.0\", ...}"}}
```

### Special Input Patterns

Some tools use different input structures:

| Tool | Input Pattern |
|------|---------------|
| `diff` | `base` + `revision` (two separate spec objects) |
| `join` | `specs` array (minimum 2) |
| `overlay_apply` | `spec` + `overlay` (spec object + overlay object) |
| `overlay_validate` | `overlay` only (an overlay object with the same `file`/`url`/`content` fields) |
| All others | Single `spec` object |

---

## Tool Reference

### validate

Validate an OpenAPI spec against its declared version schema.

**Input:**

| Field | Type | Description |
|-------|------|-------------|
| `spec` | object | The OAS document (file/url/content) |
| `strict` | boolean | Enable stricter validation beyond spec requirements |
| `no_warnings` | boolean | Suppress warning messages |
| `offset` | number | Skip this many errors/warnings (pagination) |
| `limit` | number | Maximum errors/warnings to return (default 100), applied to the `errors` and `warnings` arrays independently |

**Output:**

| Field | Type | Description |
|-------|------|-------------|
| `valid` | boolean | Whether the spec is valid |
| `version` | string | Detected OAS version |
| `error_count` | number | Number of validation errors, those in `omitted_errors` included |
| `warning_count` | number | Number of warnings, those in `omitted_warnings` included |
| `omitted_errors` | number | Errors that were counted and not kept, so no page holds them (absent when there are none) |
| `omitted_warnings` | number | The same for warnings |
| `returned` | number | Number of errors and warnings in this page |
| `errors` | array | Error details (path, message, field) |
| `warnings` | array | Warning details |

A validation keeps its first 100,000 errors and its first 100,000 warnings, and
about 64 MiB of text for each. To read every error it kept, raise `offset` by
`limit` while `offset` is below `error_count` minus `omitted_errors`; likewise
for warnings. An absent `omitted_errors` or `omitted_warnings` counts as zero.

**Example:**

```json
{
  "spec": {"file": "openapi.yaml"},
  "strict": true
}
```

---

### parse

Parse an OAS document and return a structural summary.

**Input:**

| Field | Type | Description |
|-------|------|-------------|
| `spec` | object | The OAS document |
| `full` | boolean | Return the full parsed document instead of a summary |
| `resolve_refs` | boolean | Resolve `$ref` pointers before returning |

**Output (summary mode):**

| Field | Type | Description |
|-------|------|-------------|
| `version` | string | OAS version |
| `title` | string | API title |
| `description` | string | API description |
| `path_count` | number | Number of paths |
| `operation_count` | number | Number of operations |
| `schema_count` | number | Number of schemas |
| `servers` | array | Servers (url, description) |
| `tags` | array | Tag names |
| `format` | string | Source format (`json` or `yaml`) |
| `type_errors` | array | Values of the wrong type found in the document, if any |

With `full` set, the whole document is also returned as a string in `full_document`, in the source format.

---

### fix

Auto-fix common issues in an OAS document.

**Input:**

| Field | Type | Description |
|-------|------|-------------|
| `spec` | object | The OAS document |
| `dry_run` | boolean | Preview fixes without applying |
| `include_document` | boolean | Include the fixed document in the response |
| `output` | string | File path to write the fixed document |
| `fix_duplicate_operationids` | boolean | Deduplicate operationId values |
| `expand_csv_enums` | boolean | Split integer and number enums written as one comma-separated string, such as `["1,2,3"]`, into their values, leaving out any part that is not a number of that type |
| `no_fix_nullable` | boolean | Leave `nullable: true` in an OAS 3.1 or later document as written |
| `fix_schema_names` | boolean | Rename schemas whose names are illegal for the document's OAS version, such as `Response[User]`, and rewrite the `$ref`s to them |
| `prune` | boolean | Remove empty paths and unused schemas |
| `stub_missing_refs` | boolean | Create stubs for missing `$ref` targets (not for parameters, links or security schemes) |
| `offset` | number | Skip this many fixes (pagination) |
| `limit` | number | Maximum fixes to return (default 100) |

**Output:**

| Field | Type | Description |
|-------|------|-------------|
| `version` | string | OAS version |
| `fix_count` | number | Number of fixes applied |
| `fixes` | array | Fix details (type, path, description) |
| `returned` | number | Number of fixes in `fixes` after pagination |
| `omitted_fixes` | number | Fixes counted in `fix_count` and applied, but on no page, since only the first 100,000, and at most about 64 MiB of them, are listed (left out when zero) |
| `error_count` | number | Parse errors the fixes did not resolve, or with `dry_run` would not (always exact) |
| `errors` | array | Up to 20 of those error messages |
| `written_to` | string | File path where the fixed document was written |
| `document` | string | Fixed document (when `include_document` is true) |

Read `error_count` alongside `fix_count`: a zero `fix_count` with a non-zero
`error_count` means the document still needs work, not that it was already in
good shape.

A document whose fixes would bring it to more than 64 MiB, and more than 32 times the document's own size, is refused and nothing is written, with `dry_run` as well. The tool has no setting for the limit.

---

### convert

Convert an OAS document between versions.

**Input:**

| Field | Type | Description |
|-------|------|-------------|
| `spec` | object | The OAS document |
| `target` | string | Target version (`2.0`, `3.0`, `3.1`, or `3.2`), **required** |
| `output` | string | File path to write the converted document |
| `apply_extensions_beside_ref` | boolean | Read `x-nullable`, `x-write-only` and `x-deprecated` beside a `$ref` in an OAS 2.0 document as applying, as go-swagger does (default: `OASTOOLS_CONVERT_APPLY_EXTENSIONS_BESIDE_REF`, else `false`) |

**Output:**

| Field | Type | Description |
|-------|------|-------------|
| `source_version` | string | Original OAS version |
| `target_version` | string | Target OAS version |
| `success` | boolean | Whether conversion succeeded |
| `issue_count` | number | Number of conversion issues found |
| `omitted_issues` | number | How many of them are not in `issues`, which holds the first 100,000 and at most about 64 MiB of text (when there are any) |
| `issues` | array | Issue details (severity, path, message) |
| `written_to` | string | File path where the converted document was written (when `output` is set) |
| `document` | string | Converted document (when no output file specified) |

A document that would come to far more than its source is refused with an error (see [A Limit on the Converted Document](packages/converter.md#a-limit-on-the-converted-document)). The tool has no setting for the limit.

---

### diff

Compare two OAS documents and report differences.

**Input:**

| Field | Type | Description |
|-------|------|-------------|
| `base` | object | The base/original OAS document |
| `revision` | object | The revised OAS document |
| `breaking_only` | boolean | Only show breaking changes |
| `no_info` | boolean | Suppress informational changes |
| `offset` | number | Skip this many changes (pagination) |
| `limit` | number | Maximum changes to return (default 100) |

**Output:**

| Field | Type | Description |
|-------|------|-------------|
| `total_changes` | number | Number of changes after filtering, across all pages |
| `returned` | number | Number of changes in this page |
| `breaking_count` | number | Number of breaking changes |
| `warning_count` | number | Number of warnings |
| `info_count` | number | Number of informational changes |
| `changes` | array | Change details (severity, type, path, message) |
| `summary` | string | Human-readable summary |

Severities are meaningful only with `breaking_only: true`, which returns the Critical and Error changes. Without it every change is labeled `error` ([#676](https://github.com/erraggy/oastools/issues/676)).

---

### join

Merge multiple OAS documents into one.

**Input:**

| Field | Type | Description |
|-------|------|-------------|
| `specs` | array | Array of spec objects (minimum 2) |
| `path_strategy` | string | Collision strategy for paths |
| `schema_strategy` | string | Collision strategy for schemas |
| `semantic_dedup` | boolean | Enable semantic deduplication of equivalent schemas. Names that one schema tree references, or that a discriminator chooses between, are kept apart |
| `dedup_scope` | string | Which names semantic deduplication may fold: `all` (default), or `generated-only` to keep every name a source document declared |
| `dedup_mode` | string | What becomes of the names folded into the survivor: `remove` (default) deletes them and repoints their references, `pointer` keeps each one as a `$ref` to the survivor so every name still resolves |
| `output` | string | File path to write the merged document |

Path collision strategies: `accept-left`, `accept-right`, `fail`, `fail-on-paths`

Schema collision strategies: `accept-left`, `accept-right`, `fail`, `rename-left`, `rename-right`, `deduplicate`, `deduplicate-or-rename`

`warning_count` in the output counts every warning. `warnings` lists the first ones, up to 100,000 or about 64 MiB of them, and `omitted_warnings` is how many it leaves out (absent when there are none).

A spec given as `content` has no path, so messages name it by its place in `specs`, counted from 0: `specs_0`, `specs_1`. A schema renamed after a collision takes that name too, as `Pet_specs_1`.

The tool has no option for `x-` extensions on the document root and `components`. When two documents give one key different values, the first value is kept with a warning, as `oastools join --extension-strategy accept-left` does.

---

### overlay_apply

Apply an Overlay document to an OAS spec.

**Input:**

| Field | Type | Description |
|-------|------|-------------|
| `spec` | object | The OAS document |
| `overlay` | object | The Overlay document (file/url/content) |
| `dry_run` | boolean | Preview changes without applying |
| `output` | string | File path to write the result |

---

### overlay_validate

Validate an Overlay document structure.

**Input:**

| Field | Type | Description |
|-------|------|-------------|
| `overlay` | object | The Overlay document (file/url/content) |

**Output:**

| Field | Type | Description |
|-------|------|-------------|
| `valid` | boolean | Whether the overlay is valid |
| `error_count` | number | Number of validation errors |
| `errors` | array | Validation errors |

---

### generate

Generate Go code from an OAS document.

**Input:**

| Field | Type | Description |
|-------|------|-------------|
| `spec` | object | The OAS document |
| `output_dir` | string | Directory for generated files, **required** |
| `package_name` | string | Go package name (default: `api`) |
| `client` | boolean | Generate HTTP client |
| `server` | boolean | Generate server interface |
| `types` | boolean | Generate type definitions (default: true) |

A document whose output would be over 64 MiB, and over 32 times the document's own size, is refused and nothing is written. The tool has no setting for the limit.

---

### Walk Tools

All walk tools share these input fields, except that `walk_refs` takes no `resolve_refs` or `extension` and `walk_security` takes no `group_by`:

| Field | Type | Description |
|-------|------|-------------|
| `spec` | object | The OAS document |
| `detail` | boolean | Return full objects instead of summaries |
| `resolve_refs` | boolean | Resolve `$ref` pointers before output |
| `limit` | number | Max results to return (default: 100; 25 in detail mode) |
| `offset` | number | Skip the first N results (for pagination) |
| `group_by` | string | Group results and return `{key, count}` aggregates instead of individual items |
| `extension` | string | Filter by extension (e.g., `x-internal=true`) |

**Tool-specific filters:**

| Tool | Filter Fields | `group_by` Values |
|------|---------------|-------------------|
| `walk_operations` | `method`, `path`, `tag`, `operation_id`, `deprecated` | `tag`, `method` |
| `walk_schemas` | `name`, `type`, `component`, `inline` | `type`, `location` |
| `walk_parameters` | `name`, `in`, `path`, `method` | `location`, `name` |
| `walk_responses` | `status`, `path`, `method` | `status_code`, `method` |
| `walk_headers` | `name`, `path`, `method`, `status`, `component` | `name`, `status_code` |
| `walk_security` | `name`, `type` | *(none)* |
| `walk_paths` | `path` (`*` matches one segment, `**` zero or more) | `segment` |
| `walk_refs` | `target`, `node_type` | `node_type` |

---

## Spec Caching

The MCP server maintains a session-scoped cache of parsed specs. Once a spec is parsed, subsequent tool calls referencing the same spec reuse the cached parse result instead of re-parsing. Entries have per-type TTLs and a background sweeper removes expired entries periodically.

**Cache keys and TTLs:**

| Input Mode | Key Strategy | Default TTL | Invalidation |
|------------|-------------|-------------|--------------|
| `file` | Absolute path + file modification time | 15m | New key on mtime change (stale entry expires via TTL or sweeper) |
| `content` | SHA-256 hash of the content string | 15m | Automatic (different content = different key) or TTL expiry |
| `url` | URL string | 5m | TTL expiry (shorter TTL since remote content may change) |

The cache holds a maximum of 10 entries (configurable via `OASTOOLS_CACHE_MAX_SIZE`) and uses LRU eviction when at capacity. Expired entries are lazily removed on access and proactively removed by a background sweeper (every 60s by default). Caching can be disabled entirely with `OASTOOLS_CACHE_ENABLED=false`.

**Which tools use the cache:**

- Every tool that takes a spec reads it through the cache: `parse`, `validate`, `fix`, `convert`, `diff`, `join`, `generate`, `overlay_apply` and all `walk_*` tools
- A call with `resolve_refs: true` is parsed fresh and not cached
- An Overlay document (`overlay_apply`, `overlay_validate`) is not cached

---

## Behavioral Notes

### Parse Truncation

In summary mode (the default), `parse` truncates long description fields to 200 characters. This reduces token usage for LLM consumers. Set `full=true` to retrieve complete, untruncated descriptions.

### walk_refs Count Semantics

In `walk_refs` summary mode (the default), the `total` field represents the number of unique `$ref` targets in the spec, not the total number of `$ref` occurrences. A single target referenced from 5 locations counts as 1 toward `total`.

In `detail` mode and `group_by` mode, `total` counts individual `$ref` occurrences (a target referenced 5 times counts as 5). When using `group_by=node_type`, each group's `count` is the number of `$ref` occurrences pointing to targets of that node type.

### Group Key Labels

Some walk tools use labeled group keys to represent edge cases when using `group_by` aggregation:

| Tool | `group_by` | Label | Meaning |
|------|-----------|-------|---------|
| `walk_schemas` | `type` | `(untyped)` | Schemas without an explicit `type` field -- typically compositions (`allOf`/`anyOf`/`oneOf`) or `$ref` wrappers |
| `walk_parameters` | `location` | `(ref)` | Parameters defined as a `$ref` that have not been resolved -- the `in` field is not available until the reference is followed |
| `walk_responses` | `status_code` | `(component)` | Component-level responses (defined in `components/responses`) that are not associated with a specific operation or status code |
| `walk_responses` | `method` | `(component)` | Component-level responses that are not associated with any HTTP method |

These labels appear as the `key` field in the `groups` array when the corresponding condition is met.

### Detail Mode Defaults

Walk tools in `detail=true` mode use a default limit of **25** (vs 100 for summaries) to keep output manageable. Each detail object can be 2-10KB of JSON, so 100 detail results could produce 200KB-1MB+ of output. Set `limit` explicitly to override the default.

### Filter Behaviors

- **Parameter auto-resolution:** `walk_parameters` automatically resolves `$ref` parameters when the `in` or `name` filter is specified. Without this, `$ref` parameters have empty `in` and `name` fields, causing filters to silently return 0 results. The `path` and `method` filters don't need this since they operate on location context available even for unresolved refs. **Note:** A spec whose resolution would pass a limit (`MaxResolvedNodes`, `MaxRefDepth`) is returned as written, so parameter auto-resolution does not take effect for it.
- **OAS 3.1 type filter:** `walk_schemas` `type=string` compares case-insensitively and, for an OAS 3.1 type list, matches when any member matches, so `type: [string, "null"]` matches both `type=string` and `type=null`.
- **Schema name filter scope:** `walk_schemas` `name` matches both component schema names and nested property names. Use `component=true` to restrict to component schemas only.

### Cross-Tool Limitations

- **Cross-version diff:** Comparing specs across OAS versions (e.g., 2.0 vs 3.0) with `diff` reports structural format changes as breaking. This is technically correct but reflects version differences, not API changes.
- **Fixer coverage:** `fix` handles structural issues (duplicate operationIds, missing path parameters, path parameters missing `required: true`, `nullable: true` in OAS 3.1 and later, unused schemas, missing `$ref` targets, numeric enums written as one comma-separated string). Semantic validation errors (invalid compositions, type mismatches) are not auto-fixable.

---

## Error Handling

When a tool encounters an error (invalid input, parse failure, etc.), the response uses the MCP error convention:

- `IsError` is set to `true`
- The `content` array contains a `TextContent` item with the error message

This is a **tool-level** error: the MCP protocol call itself succeeds. This allows agents to detect the error and retry with corrected input.

---

## Architecture

The MCP server is implemented in the `internal/mcpserver` package:

```text
internal/mcpserver/
├── server.go              # Entry point and tool registration
├── config.go              # Configuration via OASTOOLS_* env vars
├── input.go               # Shared specInput type and spec cache
├── tools_validate.go      # validate tool
├── tools_parse.go         # parse tool
├── tools_fix.go           # fix tool
├── tools_convert.go       # convert tool
├── tools_diff.go          # diff tool
├── tools_join.go          # join tool
├── tools_overlay.go       # overlay_apply + overlay_validate
├── tools_generate.go      # generate tool
├── tools_walk_*.go        # 8 walk tools
└── integration_test.go    # In-process integration tests
```

Each tool handler follows a consistent pattern:

1. Parse the typed input struct (auto-deserialized by the SDK via JSON Schema)
2. Resolve the spec input (file, URL, or inline content)
3. Call the underlying oastools library package
4. Return a typed output struct (auto-serialized by the SDK)

The server uses the [Go MCP SDK](https://github.com/modelcontextprotocol/go-sdk) with generics for type-safe tool registration.
