# CLI Reference

Complete command-line reference for oastools.

## Global Usage

```bash
oastools <command> [options] [arguments]
```

### Flag Syntax

All flags accept both single-hyphen (`-flag`) and double-hyphen (`--flag`) syntax:

```bash
# These are equivalent:
oastools validate -strict openapi.yaml
oastools validate --strict openapi.yaml

# Short flags use single hyphen:
oastools generate -o ./out -p api openapi.yaml

# Long flags typically use double hyphen (convention):
oastools generate --output ./out --package api openapi.yaml

# Boolean flags can be set with or without =true:
oastools validate -strict         # equivalent to -strict=true
oastools validate --strict=false  # explicitly disable
```

## Commands Overview

| Command | Description |
|---------|-------------|
| `validate` | Validate an OpenAPI specification file or URL |
| `fix` | Automatically fix common validation errors |
| `parse` | Parse and display an OpenAPI specification |
| `convert` | Convert between OpenAPI specification versions |
| `join` | Join multiple OpenAPI specifications |
| `diff` | Compare two OpenAPI specifications |
| `generate` | Generate Go code from an OpenAPI specification |
| `overlay` | Apply OpenAPI Overlay transformations |
| `walk` | Query and inspect spec elements (operations, schemas, parameters, responses, security, paths) |
| `mcp` | Start an MCP server over stdio for AI-assisted development |
| `version` | Show version information |
| `help` | Show help information |

## validate

Validate an OpenAPI specification file, URL, or stdin against the specification version it declares.

### Synopsis

```bash
oastools validate [flags] <file|url|->
```

### Flags

| Flag | Description |
|------|-------------|
| `--strict` | Enable stricter validation beyond spec requirements |
| `--no-warnings` | Suppress warning messages (only show errors) |
| `--validate-structure` | Perform basic structure validation during parsing (default: true) |
| `-s, --source-map` | Include line numbers in output (IDE-friendly format) |
| `-q, --quiet` | Quiet mode: no diagnostic messages. In text format nothing is printed and the exit code is the result |
| `--format` | Output format: text, json, or yaml (default: "text") |
| `--include-document` | Include the full OAS document in JSON/YAML output |
| `-h, --help` | Display help for validate command |

### Examples

```bash
# Validate a local YAML file
oastools validate openapi.yaml

# Validate a local JSON file
oastools validate openapi.json

# Validate from a URL
oastools validate https://example.com/api/openapi.yaml

# Enable strict mode (adds checks beyond the specification)
oastools validate --strict openapi.yaml

# Show only errors, suppress warnings
oastools validate --no-warnings openapi.yaml

# Combine flags
oastools validate --strict --no-warnings openapi.yaml

# Skip parser structure validation (useful for examining partially valid specs)
oastools validate --validate-structure=false openapi.yaml

# Output as JSON for programmatic processing
oastools validate --format json openapi.yaml | jq '.Valid'

# Output as YAML
oastools validate --format yaml openapi.yaml

# Read from stdin (for pipelines)
cat openapi.yaml | oastools validate -

# Pipeline with quiet mode (prints nothing; the exit code is the result)
cat openapi.yaml | oastools validate -q -
```

### Pipelining

The validate command supports shell pipelines:

- Use `-` as the file path to read from stdin
- Use `--quiet/-q` to suppress diagnostic output for clean pipelining. With the default text format nothing is printed, so check the exit code
- Use `--format json/yaml` for structured output that can be parsed by other tools. It is written to stdout; the text report is written to stderr
- `--source-map` has no effect on a document read from stdin

```bash
# Validate and extract just the valid field
cat openapi.yaml | oastools validate --format json - | jq '.Valid'

# Chain with other tools
curl -s https://example.com/openapi.yaml | oastools validate -q -
```

### Output Format

```
OpenAPI Specification Validator
================================

oastools version: 1.79.0
Specification: openapi.yaml
OAS Version: 3.0.3
Source Size: 996 B
Paths: 3
Operations: 3
Schemas: 1
Load Time: 125ms
Total Time: 140ms

Errors (2):
  ✗ paths./users.get.parameters[1] (operationId: listUsers): Duplicate parameter 'limit' in 'query' (first at parameters[0])
    Spec: https://spec.openapis.org/oas/v3.0.3.html#parameter-object
  ✗ paths./users/{name} (path: /users/{name}): Equivalent templated path '/users/{name}' conflicts with '/users/{id}'
    Spec: https://spec.openapis.org/oas/v3.0.3.html#paths-object

Warnings (2):
  ⚠ components.schemas.Limit (operationId: listUsers): minimum (100) cannot be greater than maximum (1), so no number can satisfy this schema
    Spec: https://www.ietf.org/archive/id/draft-bhutton-json-schema-01.html
  ⚠ paths./users/{id}.get (operationId: getUser): Operation should have a description or summary for better documentation
    Spec: https://spec.openapis.org/oas/v3.0.3.html#operation-object

✗ Validation failed: 2 error(s), 2 warning(s)
```

With `--source-map`, each error and warning that has a position is written as `file:line:column: path: message`:

```text
Errors (2):
  openapi.yaml:15:11: paths./users.get.parameters[1]: Duplicate parameter 'limit' in 'query' (first at parameters[0])
  openapi.yaml:35:5: paths./users/{name}: Equivalent templated path '/users/{name}' conflicts with '/users/{id}'
```

A valid document ends with `✓ Validation passed`, followed by `with N warning(s)` when there are warnings.

The report lists the first 100,000 errors and the first 100,000 warnings, and at most about 64 MiB of each; a line such as `... and 250 more errors, which are not listed` counts the rest. With `--format json` or `yaml` they are counted in `OmittedErrors` and `OmittedWarnings`. The last line and the exit code speak of every one found.

### Exit Codes

| Code | Meaning |
|------|---------|
| 0 | Validation passed (warnings do not change the exit code) |
| 1 | Validation failed (errors found), or the document could not be read or parsed |

---

## fix

Automatically fix common validation errors in an OpenAPI specification file, URL, or stdin.

### Synopsis

```bash
oastools fix [flags] <file|url|->
```

### Description

The fix command automatically corrects common validation errors in OpenAPI specifications. Currently supported fixes:

- **Missing path parameters**: Adds missing path parameters (e.g., `{userId}`) that are referenced in the path but not declared in the parameters list. For an expression in the syntax of another template language, such as `{+name}` or `{proxy+}`, beside a declared `name` or `proxy` that the path has no other place for, nothing is added and the error is listed as not fixed
- **Path parameters missing `required`**: Sets `required: true` on existing `in: path` parameters that omit it, the only value any OAS version permits. Applies to reusable parameter definitions and to path item and operation parameters, under `paths`, `webhooks`, `components.pathItems` and callbacks; parameters that are a `$ref` are fixed in the definition they name
- **`nullable` in OAS 3.1 and later**: Writes `nullable: true` beside a `type` as `"null"` in that type (`type: [string, "null"]`). OAS 3.1 removed the keyword, so as written it has no effect. An `enum` or `const` that leaves null out is kept, and the fix says that null is still not accepted. A `nullable` with no `type` beside it is left as written, and so is one where a `oneOf`, `not` or `if` that accepts null could then refuse it, as beside `{type: "null"}` in a `oneOf`. `validate` still warns about both. `--no-fix-nullable` turns this fix off
- **Invalid schema names** (`--fix-schema-names`): Renames schemas whose names are illegal for the document's OAS version (OAS 3.x allows only `^[a-zA-Z0-9._-]+$` in Components keys, OAS 2.0 has no charset constraint but still gets bracket/special-character names cleaned up) using configurable naming strategies, then rewrites every `$ref` and discriminator mapping value that pointed to the old name
- **Stub missing references** (`--stub-missing-refs`): Creates stub definitions for local `$ref` pointers to a component the document does not define. Schemas get empty `{}` stubs, responses get stubs with configurable descriptions, and request bodies, headers, examples, callbacks and (from OAS 3.1) path items get the emptiest stub that is valid. A missing parameter, link or security scheme gets none, since it needs something only the author knows, such as the parameter's name. Nor does a pointer that leads nowhere inside a component that is defined, or a request body, header, example, callback or path item under a name OAS 3.x does not allow. `validate` still reports these
- **CSV enums** (`--expand-csv-enums`): Splits an `integer` or `number` enum written as one comma-separated string (`enum: ["1,2,3"]`, as some generators write it) into its values (`enum: [1, 2, 3]`). As written it allows no value at all. A part that is not a number of that type is left out and named in the report. Where the type also allows a string, the enum stays as it is. The comma is always read as a separator, so `"1,000"` becomes `1` and `0`: preview with `--dry-run`
- **Prune unused schemas** (`--prune-schemas`): Removes schema definitions that are not referenced anywhere in the document. A schema that inherits through `allOf` from a used one with a `discriminator` is kept, since a payload selects it by name
- **Prune empty paths** (`--prune-paths`): Removes path items that have no HTTP operations defined
- **Duplicate operationIds** (`--fix-duplicate-operationids`): Renames duplicate operationId values using a configurable template. Operations under `paths` keep their names first, then those under `webhooks`, `components.pathItems` and callbacks

### Flags

| Flag | Description |
|------|-------------|
| `--infer` | Infer parameter types from naming conventions (e.g., `userId` → integer) |
| `-s, --source-map` | Include line numbers in output (IDE-friendly format) |
| `-o, --output` | Output file path (default: stdout) |
| `-q, --quiet` | Quiet mode: only output the fixed document, no diagnostic messages |
| `--fix-schema-names` | Fix invalid schema names (illegal per OAS version's charset rules) |
| `--generic-naming` | Strategy for renaming generic types: `underscore`, `of`, `for`, `flat`, `dot` (default: underscore) |
| `--generic-separator` | Separator for underscore strategy (default: `_`) |
| `--generic-param-separator` | Separator between multiple type parameters (default: `_`) |
| `--preserve-casing` | Preserve original casing of type parameters |
| `--stub-missing-refs` | Create stubs for unresolved local $ref pointers |
| `--stub-response-desc` | Description text for stub responses (default: auto-generated message) |
| `--expand-csv-enums` | Split integer and number enums written as one comma-separated string |
| `--no-fix-nullable` | Leave `nullable: true` in an OAS 3.1 or later document as written |
| `--prune-schemas` | Remove unreferenced schema definitions |
| `--prune-paths` | Remove paths with no operations |
| `--prune-all, --prune` | Apply all pruning fixes (schemas, paths) |
| `--fix-duplicate-operationids` | Rename duplicate operationId values |
| `--operationid-template` | Template for renamed operationIds (default: `{operationId}{n}`) |
| `--operationid-path-sep` | Separator for path segments in operationId template (default: `_`) |
| `--operationid-tag-sep` | Separator for tags in operationId template (default: `_`) |
| `--dry-run` | Preview changes without modifying the document |
| `-h, --help` | Display help for fix command |

### Type Inference

When `--infer` is enabled, parameter types are inferred from naming conventions:

| Pattern | Type | Format |
|---------|------|--------|
| Names ending in `id`, `Id`, `ID` | `integer` | - |
| Names containing `uuid`, `guid` | `string` | `uuid` |
| All other names | `string` | - |

### Generic Naming Strategies

When `--fix-schema-names` is enabled, schemas with names invalid for the document's OAS version are renamed using the selected strategy:

| Strategy | Example Input | Output |
|----------|---------------|--------|
| `underscore` (default) | `Response[User]` | `Response_User_` |
| `of` | `Response[User]` | `ResponseOfUser` |
| `for` | `Response[User]` | `ResponseForUser` |
| `flat` | `Response[User]` | `ResponseUser` |
| `dot` | `Response[User]` | `Response.User` |

For multi-parameter types like `Map[string,int]`:

- `underscore`: `Map_String_Int_`
- `of`: `MapOfString_OfInt` (the `_` is `--generic-param-separator`; pass `--generic-param-separator ""` for `MapOfStringOfInt`)

In an OAS 3.x document, path-like qualifiers are folded rather than discarded (`pkg/Pet` becomes `pkg.Pet`) and accented characters are folded to ASCII. With `--generic-naming of`, `Pét[User]` becomes `PetOfUser` in OAS 3.x and `PétOfUser` in OAS 2.0, where neither a slash nor an accent alone requires renaming, so `pkg/Pet` is left as written.

### Duplicate OperationId Templates

When `--fix-duplicate-operationids` is enabled, duplicate operationId values are renamed using a configurable template. The template supports placeholders and modifiers:

**Placeholders:**

| Placeholder | Description | Example |
|-------------|-------------|---------|
| `{operationId}` | Original operationId | `getUser` |
| `{method}` | HTTP method (lowercase) | `get` |
| `{path}` | URL path, webhook or path item name, or callback expression (sanitized) | `users_id` |
| `{tag}` | First operation tag | `users` |
| `{tags}` | All tags joined | `users_admin` |
| `{n}` | Collision counter (2, 3, ...) | `2` |

**Modifiers:**

Append to placeholders with colon syntax: `{operationId:pascal}`, `{path:camel}`, etc.

| Modifier | Effect | Example Input | Example Output |
|----------|--------|---------------|----------------|
| `:pascal` | PascalCase | `get_user` | `GetUser` |
| `:camel` | camelCase | `GetUser` | `getUser` |
| `:snake` | snake_case | `GetUser` | `get_user` |
| `:kebab` | kebab-case | `GetUser` | `get-user` |
| `:upper` | UPPERCASE | `getUser` | `GETUSER` |
| `:lower` | lowercase | `GetUser` | `getuser` |

**Default template:** `{operationId}{n}` produces `getUser`, `getUser2`, `getUser3`, etc. Every duplicate gets a name of its own, however many there are.

### Examples

```bash
# Fix a local file and output to stdout
oastools fix openapi.yaml

# Fix and write to a specific file
oastools fix -o fixed.yaml openapi.yaml

# Fix with type inference
oastools fix --infer -o fixed.yaml openapi.yaml

# Fix from a URL
oastools fix -o fixed.yaml https://example.com/api/openapi.yaml

# Fix invalid schema names with "Of" strategy
oastools fix --fix-schema-names --generic-naming of api.yaml

# Remove unused schemas and empty paths
oastools fix --prune-all api.yaml

# Preview changes without modifying (dry run)
oastools fix --dry-run --prune-schemas api.yaml

# Create stubs for missing $ref targets
oastools fix --stub-missing-refs api.yaml

# Create stubs with custom response description
oastools fix --stub-missing-refs --stub-response-desc "TODO: implement" api.yaml

# Split enums such as ["1,2,3"] into their values
oastools fix --expand-csv-enums api.yaml

# Apply the default fixes, but leave nullable as written
oastools fix --no-fix-nullable api.yaml

# Fix duplicate operationIds (default template: {operationId}{n})
oastools fix --fix-duplicate-operationids api.yaml

# Fix duplicate operationIds with custom template
oastools fix --fix-duplicate-operationids --operationid-template "{method:pascal}{path:pascal}" api.yaml

# Fix from stdin (for pipelines)
cat openapi.yaml | oastools fix - > fixed.yaml

# Pipeline: fix then validate
oastools fix api.yaml | oastools validate -q -

# Pipeline with quiet mode
cat openapi.yaml | oastools fix -q - | oastools validate -q -
```

### Pipelining

The fix command supports shell pipelines:

- Use `-` as the file path to read from stdin
- Use `--quiet/-q` to suppress diagnostic output for clean pipelining
- Output goes to stdout by default (use `-o` for file output)

```bash
# Fix and pipe to validate
cat openapi.yaml | oastools fix -q - | oastools validate -q -

# Chain with curl
curl -s https://example.com/openapi.yaml | oastools fix -q - > fixed.yaml
```

### Output Format

The report is written to stderr and the fixed document to stdout or the `-o` file. This one is from a run with `--infer`:

```
OpenAPI Specification Fixer
===========================

oastools version: 1.79.0
Specification: openapi.yaml
OAS Version: 3.0.3
Paths: 3
Operations: 3
Schemas: 0
Total Time: 140ms

Fixes Applied (3):
  - [missing-path-parameter] paths./docs/{documentUuid}.get.parameters: Added missing path parameter 'documentUuid' (type: string, format: uuid)
  - [missing-path-parameter] paths./projects/{projectId}.get.parameters: Added missing path parameter 'projectId' (type: integer)
  - [missing-path-parameter] paths./users/{userId}.get.parameters: Added missing path parameter 'userId' (type: integer)

✓ Applied 3 fix(es)
```

With `-o`, a last line reads `Output written to: fixed.yaml`. With `--dry-run` the list is headed `Fixes That Would Be Applied (3):`, the last line reads `⚡ Would apply 3 fix(es) (dry-run mode)`, and no document is written. The list holds the first 100,000 fixes, and at most about 64 MiB of them; a line such as `... and 250 more fixes, which are not listed` counts the rest, which are applied all the same. A document that needs no fix ends with `✓ No fixes needed - the output is valid`.

A document whose fixes would bring it to far more than its source is refused and nothing is written: the limit is the larger of 64 MiB and 32 times the size of the source, and `--dry-run` is refused where the fix would be. The limit has no flag; a Go program can change it with `fixer.WithMaxOutputBytes`.

`fix` validates the document it writes. Errors that are still in it, as
`oastools validate` reports them, are listed on their own and the command exits
1, having still written the document:

```text
Fixes Applied (1):
  - [missing-path-parameter] paths./a/{id}.get.parameters: Added missing path parameter 'id' (type: string)

Errors Not Fixed (1):
  ✗ document: oas 3.0.3: missing required field 'paths./b.get.responses': Operation must have a responses object (https://spec.openapis.org/oas/v3.0.0.html#operation-object)

✓ Applied 1 fix(es)
```

The list holds errors that an option which was not given would fix, such as a
duplicate operationId without `--fix-duplicate-operationids`. With `--dry-run`
the list and the exit code are those of the document the fixes would give.
Warnings are not listed and do not change the exit code. An output of more than
100 MiB is checked as well, though `oastools validate` refuses to read a file
that large.

### Exit Codes

| Code | Meaning |
|------|---------|
| 0 | Fix completed successfully, and the fixed document is valid |
| 1 | Fix failed (parse error or invalid input), or the fixed document still has errors |

`fix` applies what it can to a document with other problems, since that is
usually why the document is being fixed at all. It lists those problems under
"Errors Not Fixed", still writes the fixed document, and exits 1 so the result
is not read as a clean bill of health. `validate` rejects the same documents. In
a pipeline such as `oastools fix -q api.yaml | oastools convert -q -t 3.1.0 -`
the exit code of `fix` counts only when the shell is told so (`set -o pipefail`).

The exception is a value of the wrong type for its field, such as
`required: name` where a list belongs. The document read from such a file does
not hold the value, so `fix` and `overlay apply` refuse it and write nothing,
as `convert`, `diff`, `join` and `generate` do. Correct the value first;
`validate` names it. An unquoted `info.version` is not such a fault: every
command reads it as the text written, and `validate` and `parse` warn about
it.

Only the file given is checked. A value of the wrong type reached through a
`$ref` to another file or URL is not reported.

The `walk` commands do not do this: they report on whatever document they are
given, including a broken one, with a warning that names the value left out.
`parse` lists the fault and exits 1 without writing the document.

---

## parse

Parse and output OpenAPI document structure and metadata.

### Synopsis

```bash
oastools parse [flags] <file|url|->
```

### Flags

| Flag | Description |
|------|-------------|
| `--resolve-refs` | Resolve external $ref references |
| `--resolve-http-refs` | Resolve HTTP/HTTPS $ref URLs (requires --resolve-refs) |
| `--insecure` | Disable TLS certificate verification for HTTPS refs |
| `--validate-structure` | Validate document structure during parsing |
| `-q, --quiet` | Quiet mode: only output the document as JSON, no diagnostic messages |
| `-h, --help` | Display help for parse command |

### Examples

```bash
# Parse a local file
oastools parse openapi.yaml

# Parse from a URL
oastools parse https://petstore.swagger.io/v2/swagger.yaml

# Parse with external reference resolution
oastools parse --resolve-refs openapi.yaml

# Parse with structure validation
oastools parse --validate-structure openapi.yaml

# Combine both options
oastools parse --resolve-refs --validate-structure openapi.yaml

# Also resolve $ref values that are HTTP(S) URLs (off by default)
oastools parse --resolve-refs --resolve-http-refs openapi.yaml

# Read from stdin (for pipelines)
cat openapi.yaml | oastools parse -

# Pipeline with quiet mode (output only JSON)
cat openapi.yaml | oastools parse -q -
```

### Pipelining

The parse command supports shell pipelines:

- Use `-` as the file path to read from stdin
- Use `--quiet/-q` to suppress diagnostic output and get clean JSON output

```bash
# Parse and pipe to jq for processing
cat openapi.yaml | oastools parse -q - | jq '.info.title'

# Chain with other tools
curl -s https://example.com/openapi.yaml | oastools parse -q -
```

### Output Format

The document is written to stdout as JSON, whatever the format of the input, with the keys of each object in alphabetical order. Everything else is written to stderr.

```
OpenAPI Specification Parser
============================

oastools version: 1.79.0
Specification: petstore.yaml
OAS Version: 3.0.3
Source Size: 3.2 KiB
Paths: 2
Operations: 3
Schemas: 4
Load Time: 45ms

Document Type: OpenAPI 3.x
Title: Petstore API
Description: A sample API for a pet store
Version: 1.0.0
Servers: 2
Paths: 2

Raw Data (JSON):
{
  "components": {
    ...
  },
  "info": {
    "description": "A sample API for a pet store",
    "title": "Petstore API",
    "version": "1.0.0"
  },
  "openapi": "3.0.3",
  ...
}

Parsing completed successfully!
```

An OAS 2.0 document reads `Document Type: OpenAPI 2.0 (Swagger)` and has no `Servers:` line. Parser warnings are listed under `Warnings:` after the statistics.

When the parser reports errors, they are listed and nothing else is written, in quiet mode too:

```text
Validation Errors:
  - oas 3.0.3: missing required field 'paths./b.get.responses': Operation must have a responses object (https://spec.openapis.org/oas/v3.0.0.html#operation-object)
```

### Exit Codes

| Code | Meaning |
|------|---------|
| 0 | Parsing succeeded |
| 1 | Parsing failed, or the parser reported errors (structure errors are checked only with `--validate-structure`) |

---

## convert

Convert an OpenAPI specification from one version to another.

### Synopsis

```bash
oastools convert [flags] <file|url|->
```

### Flags

| Flag | Short | Description |
|------|-------|-------------|
| `--target` | `-t` | Target OAS version (required). Examples: "3.0.3", "2.0", "3.1.0" |
| `--output` | `-o` | Output file path (default: stdout) |
| `--strict` | | Fail on a warning as well as on a critical issue (info messages do not fail). Nothing is written when it fails |
| `--no-warnings` | | Suppress warning and info messages |
| `--source-map` | `-s` | Include line numbers in output (IDE-friendly format) |
| `--apply-extensions-beside-ref` | | Read `x-nullable`, `x-write-only` and `x-deprecated` beside a `$ref` in an OAS 2.0 document as applying, as go-swagger does. OAS 2.0 ignores them there, so by default they are left as written with a warning |
| `--quiet` | `-q` | Quiet mode: only output the document, no diagnostic messages |
| `--help` | `-h` | Display help for convert command |

### Supported Conversions

| Source | Target | Notes |
|--------|--------|-------|
| OAS 2.0 | OAS 3.0.x | Full support. A `nullable` in the source, which OAS 2.0 does not have, is dropped with a warning unless the schema's own keywords admit null without it, so `--strict` fails on it; one beside a boolean `x-nullable` is read with it |
| OAS 2.0 | OAS 3.1.x | Full support |
| OAS 2.0 | OAS 3.2.x | Full support. A `definitions`, `parameters`, `responses` or `securityDefinitions` key outside `^[a-zA-Z0-9._-]+$` is renamed and every reference to it rewritten; each rename is a warning, so `--strict` fails on it. So is a discriminator on an optional property, which 3.2 asks a `defaultMapping` of |
| OAS 3.x | OAS 2.0 | Some features cannot be converted. A `oneOf` of null and a schema known to refuse null becomes an `allOf` with `x-nullable: true`, as an `anyOf` of a schema and null does, reported as info. What else the schema says can stop that: the `oneOf` is then left as written, in most cases with a warning, so `--strict` fails on it, or, where a `const` beside it refuses null, may be written as an `allOf` without `x-nullable`, reported as info. The [converter deep dive](packages/converter.md#keywords-oas-20-lacks) names the cases |
| OAS 3.x | OAS 3.y (higher) | Version updates supported. From a 3.0 source to 3.1 or later, `nullable: true` beside a `type` adds `"null"` to that type and is otherwise dropped; each rewrite is reported as info. To 3.2.0 or later, a discriminator on an optional property with no `defaultMapping` is a warning and is preserved, so `--strict` fails on it. To 3.2.1 or later, a cookie parameter with `explode: false` is reported and preserved |
| OAS 3.1.x or 3.2.x | OAS 3.0.x | `type: [T, "null"]` becomes `type: T` with `nullable: true`, an `anyOf` or `oneOf` with a null member and a list of several types are rewritten to accept the same values to a reader that applies the `const` the output keeps, an array written this way with no `items` gets `items: {}`, and `type: "null"` becomes `enum: [null]`; each is reported as info. An `unevaluatedItems` beside a written `items: {}` refuses nothing more, which is a warning, so `--strict` fails on it (`{type: [array, "null"], unevaluatedItems: false}`); it is not reported where the array is behind a `$ref`. A `nullable` in the source, where it says nothing, is dropped with a warning unless the schema's own `type`, or an `anyOf` with a null member, admits null without it, so `--strict` fails on it: OAS 3.0 has the keyword, and whoever wrote it may expect null to be accepted (going to 2.0, which has no such keyword, it is dropped with info). A list that is empty or holds anything but strings is left as written with a warning, so `--strict` fails on it |
| OAS 3.2.x | OAS 3.0.x / 3.1.x | Lossy: each 3.2 field in use is preserved and reported, so the result is not valid for the target until you act on it |

### Examples

```bash
# Convert Swagger 2.0 to OpenAPI 3.0.3
oastools convert -t 3.0.3 -o openapi.yaml swagger.yaml

# Convert from URL
oastools convert -t 3.0.3 -o openapi.yaml https://example.com/swagger.yaml

# Convert to stdout (for piping)
oastools convert -t 3.0.3 swagger.yaml > openapi.yaml

# Convert OpenAPI 3.x back to Swagger 2.0
oastools convert -t 2.0 -o swagger.yaml openapi.yaml

# Strict mode: fail on warnings too
oastools convert --strict -t 3.0.3 -o openapi.yaml swagger.yaml

# Suppress warning and info messages
oastools convert --no-warnings -t 3.0.3 -o openapi.yaml swagger.yaml

# Convert a go-swagger document, whose x-nullable beside a $ref applies
oastools convert --apply-extensions-beside-ref -t 3.1.0 -o openapi.yaml swagger.yaml

# Update OpenAPI 3.0.x to 3.1.0
oastools convert -t 3.1.0 -o openapi-3.1.yaml openapi-3.0.yaml

# Read from stdin (for pipelines)
cat swagger.yaml | oastools convert -t 3.0.3 -o openapi.yaml -

# Pipeline with quiet mode (output to stdout)
cat swagger.yaml | oastools convert -q -t 3.0.3 - > openapi.yaml
```

### Pipelining

The convert command supports shell pipelines:

- Use `-` as the file path to read from stdin
- Use `--quiet/-q` to suppress diagnostic output for clean pipelining
- Output goes to stdout by default (use `-o` for file output)

```bash
# Convert and write to file
cat swagger.yaml | oastools convert -q -t 3.0.3 - > openapi.yaml

# Chain conversions
curl -s https://example.com/swagger.yaml | oastools convert -q -t 3.0.3 - > openapi.yaml
```

### Output Format

```
OpenAPI Specification Converter
===============================

oastools version: 1.79.0
Specification: swagger.yaml
Source Version: 2.0
Target Version: 3.0.3
Source Size: 8.5 KiB
Paths: 5
Operations: 12
Schemas: 8
Load Time: 85ms
Total Time: 95ms

Conversion Issues (1):
  ℹ servers: No host specified in OAS 2.0 document, using default server

✓ Conversion successful (1 info, 0 warnings)

Output written to: openapi.yaml
```

The list holds the first 100,000 issues, and at most about 64 MiB of them; a line such as `... and 250 more issues, which are not listed` counts the rest.

A document that would come to far more than its source is refused and nothing is written: the limit is the largest of 64 MiB, 32 times the size of the source and 8 times the size of the document as held in memory, the last being at most 768 times the source. The limit has no flag; a Go program can change it with `converter.WithMaxOutputBytes`.

### Exit Codes

| Code | Meaning |
|------|---------|
| 0 | Conversion successful |
| 1 | Conversion failed or reported a critical issue (with `--strict`, a warning too) |

---

## join

Join multiple OpenAPI specification files into a single document.

### Synopsis

```bash
oastools join [flags] <file1> <file2> [file3...]
```

### Flags

| Flag | Short | Description |
|------|-------|-------------|
| `--output` | `-o` | Output file path (default: stdout) |
| `--path-strategy` | | Collision strategy for paths and webhooks: `accept-left`, `accept-right`, `fail` (default) or `fail-on-paths` |
| `--schema-strategy` | | Collision strategy for schemas/definitions: `accept-left` (default) or any other strategy in the table below |
| `--component-strategy` | | Collision strategy for other components: `accept-left` (default), `accept-right`, `fail` or `fail-on-paths` |
| `--extension-strategy` | | Collision strategy for an `x-` extension that two documents give different values: `accept-left` (default), `accept-right` or `fail`. Covers the document root and components only; no other node |
| `--rename-template` | | Go template for renamed schemas (default: `{{.Name}}_{{.Source}}`) |
| `--operation-context` | | Enable operation-aware schema renaming |
| `--primary-operation-policy` | | Policy for selecting primary operation: `first`, `most-specific`, `alphabetical` (default: `first`) |
| `--semantic-dedup` | | Enable semantic deduplication to consolidate identical schemas. Equivalent names that one schema tree references, or that a discriminator chooses between, are kept apart |
| `--dedup-scope` | | Which names semantic deduplication may fold into the survivor: `all` (default), or `generated-only` to keep every name a source document declared |
| `--dedup-mode` | | What becomes of the names folded into the survivor: `remove` (default) deletes them and repoints their references, `pointer` keeps each one as a `$ref` to the survivor so every name still resolves |
| `--dedup-report` | | List each consolidation, whether a collision rename generated every folded name, and whether the joined document kept it |
| `--equivalence-mode` | | Schema comparison mode for deduplication: `none`, `shallow`, `deep` (default: `none`) |
| `--equivalence-docs` | | Whether `title`, `description`, `example`, and `examples` participate in schema equivalence: `include` (default, strict), `ignore` (legacy loose) |
| `--collision-report` | | Generate detailed collision analysis report |
| `--namespace-prefix` | | Namespace prefix for source file (format: source=prefix, can be repeated) |
| `--always-prefix` | | Apply namespace prefix to all schemas, not just on collision |
| `--no-merge-arrays` | | Don't merge arrays (security, and OAS 2.0 `consumes` and `produces`) |
| `--no-dedup-tags` | | Don't deduplicate tags by name |
| `--pre-overlay` | | Overlay file to apply before joining (can be repeated) |
| `--post-overlay` | | Overlay file to apply to merged result |
| `--source-map` | `-s` | Include line numbers in output (IDE-friendly format) |
| `--quiet` | `-q` | Quiet mode: suppress diagnostic messages (for pipelining) |
| `--help` | `-h` | Display help for join command |

### Collision Strategies

| Strategy | Applies to | Description |
|----------|------------|-------------|
| `accept-left` | All four strategy flags | Keep the first value when collisions occur |
| `accept-right` | All four strategy flags | Keep the last value when collisions occur (overwrite) |
| `fail` | All four strategy flags | Fail with an error on any collision |
| `fail-on-paths` | `--path-strategy`, `--schema-strategy`, `--component-strategy` | Fail on a path or webhook collision. A schema or component collision keeps the first value, as `accept-left` does, so on `--schema-strategy` and `--component-strategy` it never fails |
| `rename-left` | `--schema-strategy` | Rename left schema, keep right under original name |
| `rename-right` | `--schema-strategy` | Rename right schema, keep left under original name |
| `deduplicate` | `--schema-strategy` | Merge structurally identical schemas, fail on any colliding pair that differs. Needs `--equivalence-mode shallow` or `deep`: under the default `none` every collision fails, identical or not |
| `deduplicate-or-rename` | `--schema-strategy` | Merge schemas that are interchangeable, rename the rest; never fails on a collision. Add `--semantic-dedup` to also merge schemas that become interchangeable only once the schemas they reference have been merged |

The defaults are `fail` for `--path-strategy` and `accept-left` for `--schema-strategy`, `--component-strategy` and `--extension-strategy`, so two documents that define the same path do not join until `--path-strategy` says which one to keep.

### Extensions

The joiner builds the document root and `components` itself, so it merges the `x-` extensions written on those two objects, key by key and in document order. `--extension-strategy` covers them only; no other node. An extension on any other object, such as `info`, a tag, a path item or a schema, travels with that object, and is lost with it when the join keeps another document's: a later document's `info`, or a tag that tag deduplication drops because an earlier document has one of that name. A key the specification does not define and that does not begin with `x-`, written on the root or on `components`, is not carried, and a warning names it.

```yaml
# first.yaml                  # second.yaml
x-audience: internal          x-audience: public
x-logo: {url: logo.png}       x-logo: {url: logo.png}
components:                   components:
  x-owner: platform             x-team: payments
```

- `x-audience` differs, so it is a collision: the default `accept-left` keeps `internal` and warns, `accept-right` keeps `public` and warns, `fail` stops the join.
- `x-logo` has equal values, so it is kept once with no warning, under every strategy. Two NaN values (`.nan`) never compare equal, so the same key holding NaN in two documents is a collision.
- `components` ends up with both `x-owner` and `x-team`, since a later document adds the keys the earlier ones lack.

An OAS 2.0 document's root `x-servers` (written by a conversion from OAS 3.x) is decided once for the whole join, and `--extension-strategy` does not apply to it:

```yaml
# first.yaml                  # second.yaml
basePath: /v1                 basePath: /v1
x-servers:                    x-servers:
  - url: https://a.com/v1       - url: https://a.com/v1
paths: {/pets: ...}           paths: {/stores: ...}
```

- Every document with paths states the same list and the join leaves where they are served as written, so the joined document keeps the list.
- Had the lists differed, had one document written none, or had `second.yaml`'s `basePath` been `/v2` (which makes each `basePath` part of the path keys), no document's list would be kept, and one warning would name every document that wrote one.
- A document without paths serves nothing, so its list is neither kept nor compared, and the warning names it unless its list is the one kept.

An `x-servers` list on a path item or an operation follows a `basePath` the join makes part of the path key when the `basePath` can be taken off the end of the path of every url, a trailing slash being the same place (`https://f.example.com/v1` under `/v1/p` becomes `https://f.example.com`). A list that cannot follow is left out with a warning naming the path item or operation, such as one with a url whose path does not end with the `basePath`, a url with userinfo, a query or a fragment, a variable in the path or one with no default, a relative url with no leading slash, or a value that is not a list of Server Objects. An operation the join gives its document's `schemes` that has no `x-servers` of its own (after the fold, which leaves out a value that cannot follow it) also gets a copy of its path item's list (as it reads after the fold), when that list is one the converter reads with at least one server, since a conversion back to 3.x would otherwise serve it at the `schemes` and hide the path item's servers.

An OAS 3.2 `$self` is taken from the first document when the joined document is OAS 3.2 or later, and otherwise the joined document has none. A later document whose `$self` differs is reported, and its own is dropped. In a joined document below OAS 3.2 each `$self` written is reported. When the joined document keeps a `$self`, a later document with no `$self` of its own, or one before OAS 3.2 whatever `$self` it wrote, that holds a relative reference (a `$ref` or `operationRef` neither beginning `#` nor carrying a scheme, such as `./pets.yaml#/item`) is reported too, since in the joined document that reference resolves against the kept `$self` rather than beside the document it was written in; resolve or rebase such references before joining.

### Schema Renaming

When using `rename-left`, `rename-right` or `deduplicate-or-rename` strategies, schemas are renamed using Go templates. The `--rename-template` flag controls the naming pattern.

#### Basic Template Variables

| Variable | Description | Example |
|----------|-------------|---------|
| `{{.Name}}` | Original schema name | `Response` |
| `{{.Source}}` | Source file name (sanitized) | `orders_service` |
| `{{.Index}}` | Document index (0-based) | `1` |

#### Operation Context Variables

When `--operation-context` is enabled, additional variables become available based on the operations that reference each schema:

| Variable | Description | Example |
|----------|-------------|---------|
| `{{.Path}}` | API path from primary operation | `/orders` |
| `{{.Method}}` | HTTP method (lowercase) | `get` |
| `{{.OperationID}}` | Operation ID if defined | `listOrders` |
| `{{.Tags}}` | Tags from primary operation | `["orders"]` |
| `{{.UsageType}}` | Where schema is used | `response` |
| `{{.StatusCode}}` | Response status code | `200` |
| `{{.ParamName}}` | Parameter name (for parameter usage) | `filter` |
| `{{.MediaType}}` | Content media type | `application/json` |
| `{{.PrimaryResource}}` | First path segment | `orders` |

#### Aggregate Variables (Multi-Operation Schemas)

| Variable | Description | Example |
|----------|-------------|---------|
| `{{.AllPaths}}` | All paths referencing this schema | `["/orders", "/orders/{id}"]` |
| `{{.AllMethods}}` | All HTTP methods (deduplicated) | `["get", "post"]` |
| `{{.AllOperationIDs}}` | All operation IDs | `["listOrders", "getOrder"]` |
| `{{.AllTags}}` | All tags (deduplicated, sorted) | `["admin", "orders"]` |
| `{{.RefCount}}` | Total operation references | `3` |
| `{{.IsShared}}` | True if used by multiple operations | `true` |

### Template Functions

The following functions are available in rename templates:

#### Path Functions

| Function | Description | Example |
|----------|-------------|---------|
| `pathSegment` | Extract nth segment (0-indexed, negative from end) | `{{pathSegment .Path 0}}` -> `users` |
| `pathResource` | First non-parameter segment | `{{pathResource .Path}}` -> `users` |
| `pathLast` | Last non-parameter segment | `{{pathLast .Path}}` -> `orders` |
| `pathClean` | Sanitize path for naming | `{{pathClean .Path}}` -> `users_id` |

#### Case Functions

| Function | Description | Example |
|----------|-------------|---------|
| `pascalCase` | PascalCase conversion | `{{pascalCase "list_orders"}}` -> `ListOrders` |
| `camelCase` | camelCase conversion | `{{camelCase "list_orders"}}` -> `listOrders` |
| `snakeCase` | snake_case conversion | `{{snakeCase "ListOrders"}}` -> `list_orders` |
| `kebabCase` | kebab-case conversion | `{{kebabCase "ListOrders"}}` -> `list-orders` |

#### Tag Functions

| Function | Description | Example |
|----------|-------------|---------|
| `firstTag` | First tag or empty string | `{{firstTag .Tags}}` -> `orders` |
| `joinTags` | Join tags with separator | `{{joinTags .Tags "_"}}` -> `admin_orders` |
| `hasTag` | Check if tag exists | `{{if hasTag .Tags "admin"}}...{{end}}` |

#### Conditional Helpers

| Function | Description | Example |
|----------|-------------|---------|
| `default` | Return the second argument if the first is empty | `{{default .OperationID "Unknown"}}` |
| `coalesce` | First non-empty value | `{{coalesce .OperationID .Path .Name}}` |

### Primary Operation Policy

When a schema is referenced by multiple operations, the `--primary-operation-policy` flag determines which operation provides the context variables:

| Policy | Behavior |
|--------|----------|
| `first` | Uses the first operation found during graph traversal (default) |
| `most-specific` | Prefers operations with operationId, then those with tags |
| `alphabetical` | Sorts by path+method, uses alphabetically first |

### Examples

```bash
# Basic join of two files
oastools join -o merged.yaml base.yaml extension.yaml

# Join to stdout (for piping)
oastools join -q base.yaml extension.yaml | oastools validate -q -

# Join multiple files
oastools join -o api.yaml users.yaml posts.yaml comments.yaml

# Keep first value on collision
oastools join --path-strategy accept-left -o merged.yaml base.yaml ext.yaml

# Keep last value on collision (overwrite)
oastools join --path-strategy accept-right -o merged.yaml base.yaml ext.yaml

# Fail on any collision
oastools join --path-strategy fail -o merged.yaml base.yaml ext.yaml

# Different strategies for different components
oastools join \
  --path-strategy fail \
  --schema-strategy accept-left \
  --component-strategy accept-right \
  -o merged.yaml base.yaml ext.yaml

# Don't merge arrays
oastools join --no-merge-arrays -o merged.yaml base.yaml ext.yaml

# Documents served under different prefixes keep each operation at its own URL:
# /pets under basePath /v1 and /pets under basePath /v2 are joined as /v1/pets
# and /v2/pets, with a warning for each document whose keys changed
oastools join -o merged.yaml v1.yaml v2.yaml

# Don't deduplicate tags
oastools join --no-dedup-tags -o merged.yaml base.yaml ext.yaml

# Give every schema of one source a prefix (User becomes Billing_User)
oastools join --namespace-prefix billing.yaml=Billing --always-prefix \
  -o merged.yaml users.yaml billing.yaml

# Enable semantic deduplication to consolidate identical schemas
oastools join --semantic-dedup -o merged.yaml api1.yaml api2.yaml

# Semantic dedup with legacy loose mode (ignore title/description/example differences)
oastools join --semantic-dedup --equivalence-docs ignore -o merged.yaml api1.yaml api2.yaml

# Consolidate only the names collisions generated, keeping every declared name
oastools join --semantic-dedup --dedup-scope generated-only -o merged.yaml api1.yaml api2.yaml

# Consolidate the shape but keep every name, as a $ref to the one that survives
oastools join --semantic-dedup --dedup-mode pointer -o merged.yaml api1.yaml api2.yaml

# Size the impact first: which names would be removed, and did anyone declare them
oastools join --semantic-dedup --dedup-report -o merged.yaml api1.yaml api2.yaml

# Rename colliding schemas with source file suffix
oastools join --schema-strategy rename-right \
  --rename-template "{{.Name}}_{{.Source}}" \
  -o merged.yaml api1.yaml api2.yaml

# Operation-aware renaming with OperationID
oastools join --schema-strategy rename-right --operation-context \
  --rename-template "{{.OperationID | pascalCase}}{{.Name}}" \
  -o merged.yaml api1.yaml api2.yaml

# Path-based renaming (uses first path segment as prefix)
oastools join --schema-strategy rename-right --operation-context \
  --rename-template "{{pathResource .Path | pascalCase}}{{.Name}}" \
  -o merged.yaml api1.yaml api2.yaml

# Most specific operation policy (prefers operations with operationId)
oastools join --schema-strategy rename-right --operation-context \
  --primary-operation-policy most-specific \
  --rename-template "{{default .OperationID .Name}}" \
  -o merged.yaml api1.yaml api2.yaml

# Apply overlays for pre/post processing
oastools join --pre-overlay normalize.yaml --post-overlay enhance.yaml \
  -o merged.yaml api1.yaml api2.yaml

# Multiple pre-overlays (applied in order)
oastools join \
  --pre-overlay strip-internal.yaml \
  --pre-overlay standardize-responses.yaml \
  --post-overlay add-metadata.yaml \
  -o merged.yaml api1.yaml api2.yaml

# Complex template with fallbacks
oastools join --schema-strategy rename-right --operation-context \
  --rename-template "{{coalesce .OperationID (pathResource .Path) .Source | pascalCase}}{{.Name}}" \
  -o merged.yaml api1.yaml api2.yaml

# Handle shared schemas differently
oastools join --schema-strategy rename-right --operation-context \
  --rename-template "{{if .IsShared}}Shared{{else}}{{.OperationID | pascalCase}}{{end}}{{.Name}}" \
  -o merged.yaml api1.yaml api2.yaml
```

### Output Format

```
OpenAPI Specification Joiner
============================

oastools version: 1.79.0
Successfully joined 3 specification files
Output: merged.yaml
OAS Version: 3.0.3
Paths: 12
Operations: 28
Schemas: 15
Total Time: 250ms

Collisions resolved: 2

Warnings (2):
  - path '/pets' kept existing value: base.yaml -> ext.yaml
  - components.schemas 'User' kept existing value: source ext.yaml

✓ Join completed successfully!

Output written to: merged.yaml
```

Without `-o` the `Output:` line reads `<stdout>` and the last line is left out. The report goes to stderr, so it does not mix with a document written to stdout.

The list holds the first 100,000 warnings, and at most about 64 MiB of them; a line such as `... and 250 more warnings, which are not listed` counts the rest.

**With Semantic Deduplication:**

When `--semantic-dedup` is enabled, the output includes deduplication information:

```
Warnings (2):
  - components.schemas 'User' kept existing value: source ext.yaml
  - semantic deduplication: consolidated 3 duplicate schema(s)
```

`--dedup-scope`, `--dedup-mode`, and `--dedup-report` have no effect without `--semantic-dedup`.

With `--dedup-report`, each consolidation is listed with the provenance of every name:

```
Consolidations (1):
  store.Inventory (declared)
    <- store.Stock (declared)
```

A `(generated)` name is one a collision rename produced, so folding it is invisible to a consumer
of the joined document. A `(declared)` name came from a source document. Under `--dedup-mode
pointer` a folded name also reads `-> kept as reference`, since the joined document still carries it.

### Exit Codes

| Code | Meaning |
|------|---------|
| 0 | Join successful |
| 1 | Join failed (collision with a `fail` strategy, which is the default for paths, version mismatch, an output path that names an input file, etc.) |

### Notes

- All input files must be the same major OAS version (2.0 or 3.x)
- The output uses the version and format (JSON/YAML) of the first input file, and leaves out a field that version does not define (`webhooks` in a 3.0 output), with a warning per field
- Info section is taken from the first document
- `components` is written only when an input wrote one
- The joined document is written to stdout unless `-o` names a file
- Output file is written with restrictive permissions (0600) for security
- Warning is displayed if output file already exists (will be overwritten). An output path that is one of the input files is refused
- Semantic deduplication identifies structurally identical schemas and consolidates them, reducing document size
- Operation-aware renaming traces schemas back to their originating operations for semantic naming
- Pre-overlays are applied to each input document before merging; post-overlays are applied to the final result. An overlay action that matches nothing or fails is reported as a warning, and so is a null in an update that left an object or a list as it was
- When the inputs are served at different URLs, a join is refused if stating the server path, servers or schemes on every path would add more than 64 MiB (512 MiB when a pre-overlay is applied), or 32 times the size of the inputs when that is more
- For detailed template function documentation, see the [joiner deep dive](packages/joiner.md#template-functions-reference)

---

## diff

Compare two OpenAPI specification files or URLs and report differences.

### Synopsis

```bash
oastools diff [flags] <source> <target>
```

### Flags

| Flag | Description |
|------|-------------|
| `--breaking` | Enable breaking change detection and categorization |
| `--no-info` | Exclude informational changes from output |
| `-s, --source-map` | Load source maps for line numbers. No change carries a position yet ([#650](https://github.com/erraggy/oastools/issues/650)) |
| `--format` | Output format: text, json, or yaml (default: "text") |
| `-h, --help` | Display help for diff command |

### Examples

```bash
# Simple diff (all changes)
oastools diff api-v1.yaml api-v2.yaml

# Breaking change detection
oastools diff --breaking api-v1.yaml api-v2.yaml

# Exclude informational changes
oastools diff --breaking --no-info api-v1.yaml api-v2.yaml

# Compare from URLs
oastools diff \
  https://example.com/api/v1/openapi.yaml \
  https://example.com/api/v2/openapi.yaml

# Compare local with remote
oastools diff local-api.yaml https://example.com/api/openapi.yaml

# Output as JSON for programmatic processing
oastools diff --format json --breaking api-v1.yaml api-v2.yaml | jq '.HasBreakingChanges'

# Output as YAML
oastools diff --format yaml api-v1.yaml api-v2.yaml
```

### Output Format (Simple Mode)

The diff output includes document statistics showing paths, operations, and schemas for both source and target. The layout adapts automatically: side-by-side columns for short paths, single column for longer paths.

```
OpenAPI Specification Diff
==========================

oastools version: 1.79.0

Source: api-v1.yaml                      Target: api-v2.yaml
  OAS Version: 3.0.3                       OAS Version: 3.0.3
  Source Size: 12.5 KiB                    Target Size: 14.2 KiB
  Paths: 5                                 Paths: 6
  Operations: 12                           Operations: 15
  Schemas: 8                               Schemas: 10

Total Time: 125ms

Changes (5):
  ✗ document.paths./posts [added] endpoint: endpoint "/posts" added
  ✗ document.paths./users.get.deprecated [modified] operation: deprecated changed from false to true
  ✗ document.paths./users.get.parameters[filter:query] [added] parameter: parameter "filter" in query added
  ✗ document.paths./users.get.parameters[limit:query] [added] parameter: parameter "limit" in query added
  ✗ document.paths./users/{id} [removed] endpoint: endpoint "/users/{id}" removed
```

Simple mode assigns no severity, so every change shows the `✗` marker. The report is written to stdout.

### Output Format (Breaking Mode)

```
OpenAPI Specification Diff
==========================

oastools version: 1.79.0

Source: api-v1.yaml                      Target: api-v2.yaml
  OAS Version: 3.0.3                       OAS Version: 3.0.3
  Source Size: 12.5 KiB                    Target Size: 14.2 KiB
  Paths: 5                                 Paths: 6
  Operations: 12                           Operations: 15
  Schemas: 8                               Schemas: 10

Total Time: 125ms

endpoint Changes (2):
  ℹ document.paths./posts [added] endpoint: endpoint "/posts" added
  ✗ document.paths./users/{id} [removed] endpoint: endpoint "/users/{id}" removed

operation Changes (1):
  ⚠ document.paths./users.get.deprecated [modified] operation: deprecated changed from false to true

parameter Changes (2):
  ℹ document.paths./users.get.parameters[filter:query] [added] parameter: parameter "filter" in query added
  ✗ document.paths./users.get.parameters[limit:query] [added] parameter: parameter "limit" in query added

Summary:
  Total changes: 5
  ⚠️  Breaking changes: 2
  Warnings: 1
  Info: 2
```

### Severity Levels (Breaking Mode)

| Severity | Impact | Examples |
|----------|--------|----------|
| CRITICAL | API consumers WILL break | Removed endpoints |
| ERROR | API consumers MAY break | Removed operations, removed parameters (optional ones too, except a header OAS 3 says is ignored), new required parameters, a schema that accepts less in a request or more in a response |
| WARNING | Consumers SHOULD be aware | Deprecated operations, added error responses, a maximum raised in a request |
| INFO | Non-breaking changes | Added endpoints or optional parameters, description changes |

A schema change is graded by whether clients send or receive the value: a new enum value is INFO in a request and ERROR in a response. See [Requests and Responses](breaking-changes.md#requests-and-responses).

### Exit Codes

| Code | Meaning |
|------|---------|
| 0 | Comparison succeeded. In `--breaking` mode, no breaking changes were found |
| 1 | Breaking changes found in `--breaking` mode, or the comparison failed |

Without `--breaking`, differences do not change the exit code.

### Notes

- Both specifications must be valid OpenAPI documents
- Cross-version comparison (2.0 vs 3.x) is supported with limitations
- Breaking change detection helps identify backward compatibility issues
- Use in CI/CD pipelines to prevent accidental breaking changes
- Not every change is detected; see [Not reported](breaking-changes.md#not-reported)

---

## generate

Generate idiomatic Go code (clients, servers, or types) from an OpenAPI specification.

### Synopsis

```bash
oastools generate [flags] <file|url|->
```

### Description

The generate command creates Go code from OpenAPI specifications. It can generate:

- **HTTP clients** with methods for each API operation
- **Server interfaces** defining the endpoints your implementation must satisfy
- **Type definitions** for all schemas in the specification

Generated code follows Go idioms, includes proper error handling, and is suitable for production use.

### Flags

| Flag | Description |
|------|-------------|
| `-o, --output string` | Output directory for generated files **(required)** |
| `-p, --package string` | Go package name for generated code (default: "api") |
| `--client` | Generate HTTP client code |
| `--server` | Generate server interface code |
| `--types` | Generate type definitions from schemas (default: true) |
| `--no-pointers` | Don't use pointer types for optional fields |
| `--no-validation` | Don't include validation tags in generated code |
| `-s, --source-map` | Include line numbers in output (IDE-friendly format) |
| `--strict` | Fail on any generation issues (even warnings) |
| `--no-warnings` | Suppress warning and info messages |
| `-h, --help` | Display help for generate command |

**Security Generation Flags:**

| Flag | Description |
|------|-------------|
| `--no-security` | Don't generate security helper functions (default: false, security is generated) |
| `--oauth2-flows` | Generate full OAuth2 token flow helpers |
| `--credential-mgmt` | Generate credential management interfaces |
| `--security-enforce` | Generate the operations' security requirements and a `SecurityValidator` (written only with `--client`) |
| `--oidc-discovery` | Generate OpenID Connect discovery client |
| `--no-readme` | Don't generate README.md documentation (default: false, README is generated with `--client`) |

**Server Extension Flags (require `--server`):**

| Flag | Description |
|------|-------------|
| `--server-responses` | Generate typed response writers and helpers (`server_responses.go`) |
| `--server-binder` | Generate request parameter binding (`server_binder.go`) |
| `--server-middleware` | Generate validation middleware using httpvalidator (`server_middleware.go`) |
| `--server-router string` | Generate HTTP router: `stdlib` (net/http) or `chi` (go-chi/chi) (`server_router.go`) |
| `--server-stubs` | Generate stub server for testing (`server_stubs.go`) |
| `--server-embed-spec` | Embed OpenAPI spec in generated code |
| `--server-all` | Enable all server extensions (responses, binder, middleware, router=stdlib, stubs) |

**File Splitting Flags (for large APIs):**

| Flag | Description |
|------|-------------|
| `--max-lines-per-file int` | Split the output of a document estimated at more lines than this: 30 for each operation and 15 for each schema (default: 2000, 0 = no limit) |
| `--max-types-per-file int` | Split the output of a document with more schemas than this (default: 200, 0 = no limit) |
| `--max-ops-per-file int` | Split the output of a document with more operations than this (default: 100, 0 = no limit) |
| `--no-split-by-tag` | Disable splitting files by operation tag (splitting is enabled by default) |
| `--no-split-by-path` | Disable splitting files by path prefix (splitting is enabled by default) |

A document over a limit is split by tag, then by first path segment, and when that gives only one group, into chunks of at most `--max-ops-per-file` operations (100 when it is 0) ordered by operationId. The file of a tag or a path segment holds all of its operations, however many. A chunk is named after the first letters of its first and last operationId, or `misc` when neither is a letter from a to z or a digit, and a name already taken gets a number. Five operations `getApples` to `getFigs` under `/v1` with `--max-ops-per-file 2` give:

```text
client_g.go          getApples, getBananas
client_g_2.go        getCherries, getDates
client_getfigs.go    getFigs
```

Every operation of a path under `paths` whose method the document's OAS version defines is generated however the files are split, or named in a warning, which `--strict` fails on. One the version does not define, such as `query` in a 3.1 document, gets no code and no warning: `oastools validate` reports it. The operations in `callbacks` and `webhooks` get no code and no warning. `Operations:` in the output counts the generated ones. See [File Splitting for Large APIs](packages/generator.md#file-splitting-for-large-apis) for the other names that get a number, and [Which Operations Get Code](packages/generator.md#which-operations-get-code) for the operations that get none.

The command deletes no files. When the output directory holds files of an earlier run, delete its `client_*.go`, `server_*.go`, `types_*.go`, `oauth2_*.go` and `security_enforce_*.go` first: a file whose name has changed since, such as `client_linux.go`, which is now `client_linux_2.go`, would declare the same methods twice.

### Examples

**Generate HTTP client:**

```bash
oastools generate --client -o ./client -p petstore openapi.yaml
```

**Generate server interface:**

```bash
oastools generate --server -o ./server -p petstore openapi.yaml
```

**Generate both client and server:**

```bash
oastools generate --client --server -o ./generated -p myapi openapi.yaml
```

**Generate types only:**

```bash
oastools generate --types -o ./models openapi.yaml
```

A document whose output would be over 64 MiB, and over 32 times the document's own size, is refused and nothing is written: one long name or description used in thousands of places can make a small document come to hundreds of megabytes of code. The limit has no flag; a Go program can change it with `generator.WithMaxOutputBytes`.

**Generate from URL:**

```bash
oastools generate --client -o ./client https://example.com/api/openapi.yaml
```

**Generate client with OAuth2 flows:**

```bash
oastools generate --client --oauth2-flows -o ./client -p api openapi.yaml
```

**Generate with all security features:**

```bash
oastools generate --client --oauth2-flows --credential-mgmt --oidc-discovery \
  -o ./client -p api openapi.yaml
```

**Generate server with security enforcement** (the file is written only with `--client`):

```bash
oastools generate --client --server --security-enforce -o ./server -p api openapi.yaml
```

**Generate with file splitting for large APIs:**

```bash
oastools generate --client --max-lines-per-file 1500 \
  -o ./client -p api large-api.yaml
```

**Generate server with all extensions (router, validation, binding, stubs):**

```bash
oastools generate --server --server-all -o ./server -p api openapi.yaml
```

**Generate server with specific extensions:**

```bash
# Router with validation middleware
oastools generate --server --server-router=stdlib --server-middleware \
  -o ./server -p api openapi.yaml

# Just typed responses and request binding
oastools generate --server --server-responses --server-binder \
  -o ./server -p api openapi.yaml
```

### Output

The command generates the following files in the output directory:

- **`types.go`** - Struct definitions generated from schema definitions
  - Includes JSON marshaling/unmarshaling
  - Validation tags if `--no-validation` is not set
  - Comments from schema descriptions

- **`client.go`** (when `--client` is used)
  - HTTP client struct with configurable base URL
  - Methods for each operation in the specification
  - Automatic request/response marshaling
  - Comprehensive error handling

- **`server.go`** (when `--server` is used)
  - Server interface defining all endpoints
  - Request/response types for type safety
  - Framework-agnostic (implement the interface in your chosen framework)

- **`server_responses.go`** (when `--server-responses` or `--server-all` is used)
  - Per-operation response types (e.g., `ListPetsResponse`)
  - Status-specific methods (e.g., `Status200()`, `StatusDefault()`)
  - `WriteTo()` method for writing responses
  - `WriteJSON()`, `WriteError()`, `WriteNoContent()` helpers

- **`server_binder.go`** (when `--server-binder` or `--server-all` is used)
  - `RequestBinder` type with validator integration
  - Per-operation binding methods (e.g., `BindListPetsRequest()`)
  - Type-safe parameter extraction from HTTP requests
  - `BindingError` type with validation error details

- **`server_middleware.go`** (when `--server-middleware` or `--server-all` is used)
  - `ValidationMiddleware()` for request/response validation
  - `ValidationConfig` for customizing validation behavior
  - `DefaultValidationConfig()` with sensible defaults
  - Integration with `httpvalidator` package

- **`server_router.go`** (when `--server-router` or `--server-all` is used)
  - `ServerRouter` type implementing `http.Handler`
  - `NewServerRouter()` factory with options
  - Each path served under the path of a server `url`, or under the OAS 2.0 `basePath`; `WithPathPrefix()` (stdlib) and `NewChiRouterAt()` (chi) set another prefix
  - Automatic path parameter extraction
  - Middleware support via `WithMiddleware()` option

- **`param_values.go`** (when `--server-binder`, `--server-router` or `--server-all` is used)
  - Conversion of parameter values to the request field types, shared by the binder and the router

- **`server_stubs.go`** (when `--server-stubs` or `--server-all` is used)
  - `StubServer` type implementing `ServerInterface`
  - Configurable per-operation function fields
  - `NewStubServerWithOptions()` for test setup
  - `Reset()` to clear custom handlers

- **`security_helpers.go`** (generated by default with `--client`, disable with `--no-security`)
  - ClientOption functions for each security scheme
  - API key helpers (header, query, cookie)
  - HTTP basic/bearer authentication helpers
  - OAuth2 token helpers

- **`oauth2_{scheme}.go`** (when `--oauth2-flows` is used)
  - OAuth2Config and OAuth2Token types
  - OAuth2Client with flow-specific methods
  - Authorization code, client credentials, password flows
  - PKCE support (RFC 7636) for secure authorization code flows
  - Token refresh and auto-refresh support

- **`credentials.go`** (when `--credential-mgmt` is used)
  - CredentialProvider interface
  - MemoryCredentialProvider for testing
  - EnvCredentialProvider for environment variables
  - CredentialChain for fallback providers

- **`security_enforce.go`** (when `--security-enforce` is used)
  - SecurityRequirement struct
  - OperationSecurity map, keyed by the name of the operation's Go method
  - SecurityValidator, whose `ValidateOperation` says whether a scheme the operation lists is configured with the scopes it needs

- **`oidc_discovery.go`** (when `--oidc-discovery` is used)
  - OIDCConfiguration struct
  - OIDCDiscoveryClient for .well-known discovery
  - GetOAuth2ConfigFromOIDC helper

- **`README.md`** (generated with `--client`, disable with `--no-readme`)
  - API overview and version info
  - Generated file descriptions
  - Security configuration examples
  - Regeneration command

### Output Format

The report is written to stdout:

```text
OpenAPI Code Generator
=====================

oastools version: 1.79.0
Specification: openapi.yaml
OAS Version: 3.0.3
Source Size: 3.2 KiB
Package: petstore
Types: 4
Operations: 3
Total Time: 12ms

Generated Files (4):
  - ./client/types.go (614 bytes)
  - ./client/client.go (7430 bytes)
  - ./client/security_helpers.go (561 bytes)
  - ./client/README.md (1250 bytes)

✓ Generation successful
```

Issues, when there are any, are listed under `Generation Issues (N):` before the files.

### Type Mapping

OpenAPI types are mapped to Go types as follows:

| OpenAPI Type | Go Type | Notes |
|--------------|---------|-------|
| `string` | `string` | Respects format hints (uuid, email, date-time, etc.) |
| `integer` (format: int32) | `int32` | |
| `integer` | `int64` | Default for integers |
| `number` (format: float) | `float32` | |
| `number` | `float64` | Default for numbers |
| `boolean` | `bool` | |
| `array` | `[]T` | T depends on item type |
| `object` | `struct` | Generated with fields from properties |
| `null` (OAS 3.1+) | `*T` | Using pointers for optional fields |

Optional fields (not in required array) use pointer types when `--no-pointers` is not set.

### Notes

- **At least one generation mode required**: `--types` is on by default, and types are always generated with `--client` or `--server`. Passing `--types=false` with neither fails
- **Package naming**: Go package names must be valid identifiers (lowercase, no hyphens)
- **Schema support**: Generates code for all OAS versions (2.0, 3.0.x, 3.1.x, 3.2.x)
- **Validation tags**: Generated structs include `validate` struct tags for integration with validation libraries

### Exit Codes

| Code | Meaning |
|------|---------|
| 0 | Code generation successful |
| 1 | A missing output directory, no generation mode enabled, or generation failed (file read, parsing, or code generation error) |

---

## overlay

Apply OpenAPI Overlay Specification transformations to OpenAPI documents.

### Synopsis

```bash
oastools overlay <subcommand> [flags]
```

### Subcommands

| Subcommand | Description |
|------------|-------------|
| `apply` | Apply an overlay to an OpenAPI specification |
| `validate` | Validate an overlay document |

### overlay apply

Apply an overlay transformation to an OpenAPI specification.

```bash
oastools overlay apply [flags] <overlay-file>
```

#### Flags

| Flag | Short | Description |
|------|-------|-------------|
| `--spec` | `-s` | Base OpenAPI specification: a file, a URL, or `-` for stdin (required) |
| `--output` | `-o` | Output file path (default: stdout) |
| `--strict` | | Fail if any action target matches no nodes. Without it such an action is skipped with a warning |
| `--dry-run` | `-n` | Preview changes without applying |
| `--quiet` | `-q` | Quiet mode: only output the document, no diagnostic messages |
| `--help` | `-h` | Display help |

#### Examples

```bash
# Apply overlay and write to file
oastools overlay apply --spec openapi.yaml -o result.yaml changes.yaml

# Apply overlay to stdout
oastools overlay apply -s openapi.yaml changes.yaml

# Preview changes without applying
oastools overlay apply --dry-run -s openapi.yaml changes.yaml

# Strict mode (fail if targets don't match)
oastools overlay apply --strict -s openapi.yaml changes.yaml

# From stdin
cat openapi.yaml | oastools overlay apply -s - changes.yaml

# Quiet mode for pipelines
oastools overlay apply -q -s openapi.yaml changes.yaml > result.yaml
```

#### Output Format

```
OpenAPI Overlay Application
============================

oastools version: 1.79.0
Specification: openapi.yaml
Overlay: changes.yaml
Total Time: 1.2ms

Actions applied: 3
Actions skipped: 0

Changes:
  [0] update: $.info (1 match(es))
  [1] update: $.paths.*.get (5 match(es))
  [2] remove: $.paths[?@.x-internal==true] (2 match(es))

✓ Overlay applied successfully

Output written to: result.yaml
```

The report is written to stderr. The last line appears only with `-o`; without it the document is written to stdout. An update is listed as `update` when it merges an object into an object, as `append` when its target is an array, and as `replace` otherwise.

An action whose target matches nothing is skipped and reported, unless `--strict` is set, in which case the command fails and writes nothing:

```text
Actions applied: 2
Actions skipped: 1

Warnings:
  - action[2] target "$.paths[?@.x-internal==true]": target matched no nodes

Changes:
  [0] update: $.info (1 match(es))
  [1] update: $.paths.*.get (5 match(es))

✓ Overlay applied with 1 skipped action(s)
```

A key written with no value in an update is a null. Where it meets an object or a list, that value is kept and the key is reported; the action is still applied, with or without `--strict`:

```text
Warnings:
  - action[0] target "$": update['components'] is null where the target holds an object, so the target's value is kept
```

#### Dry-Run Output

When using `--dry-run` / `-n`, no changes are made and no document is written.
The output shows what *would* happen, naming each action by its `description`, or by its target when it has none:

```
OpenAPI Overlay Dry Run
=======================

oastools version: 1.79.0
Specification: openapi.yaml
Overlay: changes.yaml
Total Time: 1.1ms

Would apply: 3 action(s)
Would skip:  0 action(s)

Proposed Changes:
  [0] update: Update API info (1 match(es))
  [1] update: Add headers to all GET operations (5 match(es))
  [2] remove: Remove internal endpoints (2 match(es))

ℹ️  No changes were made (dry-run mode)
```

#### Numbers

An integer the overlay does not change is written with the digits `fix` and
`convert` write for it:

```yaml
components:
  schemas:
    Reading: {type: integer, maxLength: 12345678, example: 9007199254740993}
```

The YAML spelling differs for some numbers already in the specification. `fix`
writes a whole number of a million or more, or of minus a million or less, with
an exponent (`1e+06`, `-1e+06`) when it is a `maximum`, `minimum` or
`multipleOf`, or when it is in an extension or in a value such as `example`,
`default` or `enum` and the specification writes it with a fraction or an exponent
(`1000000.0`). `overlay apply` writes `1000000` or `-1000000` for the same number
when it is between -2^53 and 2^53.

An integer in an update from -2^63 to below 2^64, written with no fraction and no
exponent, keeps every digit. Any other number in an update is written as `fix`
writes one: `maximum: 1000000.0` is `1e+06` in YAML output.

A filter naming an integer finds it by the digits the specification writes. An integer of
2^53 or more, or of -2^53 or less, is read as the `float64` nearest to it when it is
a `maximum`, `minimum` or `multipleOf`, and in a JSON specification also when it is
in an extension or in a value such as `example`, `default` or `enum`. A filter then
selects any other integer with the same nearest `float64` too:

```json
"x-tenants": [
  {"id": 9007199254740992},
  {"id": 9007199254740993}
]
```

`$.x-tenants[?(@.id == 9007199254740992)]` selects both entries here, and only the
first one when the specification is YAML.

An integer in a filter has to be from -2^63 to below 2^63: any other, such as
18446744073709551615, is refused as an invalid number. A number written with a
fraction is compared as a `float64` in every specification, so
`@.id == 9007199254740993.0` selects both entries in YAML too.

#### Numbers JSON Cannot Write

The actions are applied to the specification's JSON form. A YAML specification
holding `.nan`, `.inf` or `-.inf` has none, so `overlay apply` refuses it, with
or without `--dry-run`, writes nothing and exits 1. `join` does the same when
`--pre-overlay` or `--post-overlay` meets one:

```yaml
components:
  schemas:
    Reading: {type: number, example: .nan}
```

### overlay validate

Validate an overlay document against the OpenAPI Overlay Specification.

```bash
oastools overlay validate [flags] <overlay-file>
```

#### Flags

| Flag | Short | Description |
|------|-------|-------------|
| `--quiet` | `-q` | Quiet mode: print nothing; the exit code is the result |
| `--help` | `-h` | Display help |

#### Examples

```bash
# Validate an overlay file
oastools overlay validate overlay.yaml

# Quiet mode
oastools overlay validate -q overlay.yaml
```

#### Output Format

```
OpenAPI Overlay Validation
===========================

oastools version: 1.79.0
Overlay: overlay.yaml
Parse Time: 140µs
Total Time: 150µs

Overlay Version: 1.0.0
Overlay Title: Update API Metadata
Actions: 5

✓ Overlay is valid
```

`Overlay Version` is the value of the document's `overlay` field. An `Extends:` line follows `Actions:` when the overlay has an `extends` field.

#### Validation Errors

```
OpenAPI Overlay Validation
===========================

oastools version: 1.79.0
Overlay: invalid-overlay.yaml
Parse Time: 100µs
Total Time: 105µs

Overlay Version: 1.0.0
Overlay Title: Update API Metadata
Actions: 0

Validation Errors (2):
  - version is required
  - at least one action is required

✗ Overlay is invalid
```

### Exit Codes

| Code | Meaning |
|------|---------|
| 0 | Success (overlay applied, previewed or valid). A skipped action does not change the exit code |
| 1 | Failure (the overlay is invalid, the specification or overlay cannot be read, or, with `--strict`, a target matched nothing) |

### JSONPath Support

The overlay package supports these JSONPath expressions:

| Expression | Description | Example |
|------------|-------------|---------|
| `$.field` | Root field access | `$.info` |
| `$.a.b.c` | Nested field access | `$.info.title` |
| `$['field']` | Bracket notation | `$.paths['/users']` |
| `$.*` | Wildcard (all children) | `$.paths.*` |
| `$[0]` | Array index | `$.servers[0]` |
| `$..field` | Recursive descent | `$..description` |
| `$[?@.x==y]` | Filter expression | `$.paths[?@.x-internal==true]` |
| `$[?@.x]` | Filter on a member that is there, whatever its value | `$.paths.*[?@.requestBody]` |
| `$[?!@.x]` | Filter on a member that is not there | `$.paths.*[?!@.operationId]` |
| `$[?@ && @]` | Compound AND filter | `$.paths[?@.deprecated==true && @.x-internal==true]` |
| `$[?@ \|\| @]` | Compound OR filter | `$.paths[?@.deprecated==true \|\| @.x-obsolete==true]` |

---

## walk

Query and inspect elements within an OpenAPI specification. The walk command provides 6 subcommands for exploring different aspects of your API spec.

### Synopsis

```bash
oastools walk <subcommand> [flags] <file|url|->
```

### Subcommands

| Subcommand | Description |
|------------|-------------|
| `operations` | List or inspect operations with method, path, tag filters |
| `schemas` | List or inspect schemas with name, type, component/inline filters |
| `parameters` | List or inspect parameters with name, location, path filters |
| `responses` | List or inspect responses with status code, path, method filters |
| `security` | List or inspect security schemes with name, type filters |
| `paths` | List or inspect path items with path pattern filters |

### Common Flags

| Flag | Description |
|------|-------------|
| `--format <text\|json\|yaml>` | Output format (default: text) |
| `-q`, `--quiet` | Suppress headers and decoration for piping |
| `--detail` | Show full node instead of summary table: one JSON array with `--format json`, one YAML sequence with `--format yaml`, and each node as YAML, one after another, when the format is text |
| `--extension <expr>` | Filter by extension (e.g., `x-internal=true`) |
| `--resolve-refs` | Resolve `$ref` pointers in detail output |

A `--path` pattern without `*` must equal the path. In a pattern with `*`, each `*` stands for one whole path segment, so `/pets/*` matches `/pets/{petId}` but not `/pets` or `/pets/{petId}/photos`, and `/pets*` matches nothing. `--method` ignores case. `--status` takes a code, `default`, or a class such as `4xx`.

A filter that matches nothing prints `No operations matched the given filters.` (or the same for the other subcommands) and exits 0. The exit code is 1 when the document cannot be read or a flag value is invalid, and when a flag is written after the file.

### Examples

```bash
# List all operations
oastools walk operations api.yaml

# Filter operations by method and path (* stands for one path segment)
oastools walk operations --method get --path '/pets/*' api.yaml

# Show full schema detail in JSON
oastools walk schemas --name Pet --detail --format json api.yaml

# List only component schemas
oastools walk schemas --component api.yaml

# Filter responses by status code wildcard
oastools walk responses --status '4xx' api.yaml

# Pipe response details to jq
oastools walk responses --status '2xx' -q --detail --format json api.yaml | jq

# List security schemes
oastools walk security api.yaml

# Filter by extension with value matching
oastools walk operations --extension 'x-internal=true' api.yaml

# Extension filter DSL: AND (+), OR (,), negation (!)
oastools walk operations --extension 'x-audited,!x-deprecated' api.yaml
```

### Extension Filter DSL

The `--extension` flag supports a mini DSL for filtering by vendor extensions:

| Syntax | Meaning | Example |
|--------|---------|---------|
| `x-foo` | Has extension | `--extension x-internal` |
| `!x-foo` | Does not have extension | `--extension '!x-deprecated'` |
| `x-foo=val` | Extension equals value | `--extension x-internal=true` |
| `x-foo!=val` | Extension absent or not equal to value | `--extension 'x-status!=draft'` |
| `a,b` | OR (either matches) | `--extension 'x-public,x-external'` |
| `a+b` | AND (both match) | `--extension 'x-audited+x-public'` |

### walk operations

List or inspect operations with method, path, tag filters.

#### Flags

| Flag | Description |
|------|-------------|
| `--method` | Filter by HTTP method (e.g., get, post) |
| `--path` | Filter by path pattern (`*` matches one path segment) |
| `--tag` | Filter by tag |
| `--deprecated` | Only show deprecated operations |
| `--operationId` | Select by operationId |
| `--format` | Output format: text, json, yaml (default: "text") |
| `-q, --quiet` | Suppress headers and decoration for piping |
| `--detail` | Show full operation instead of summary table |
| `--extension` | Filter by extension (e.g., x-internal=true) |
| `--resolve-refs` | Resolve $ref pointers in detail output |

### walk schemas

List or inspect schemas with name, type, component/inline filters.

#### Flags

| Flag | Description |
|------|-------------|
| `--name` | Select by schema name |
| `--component` | Only show component schemas |
| `--inline` | Only show inline schemas |
| `--type` | Filter by schema type (object, array, string, etc.) |
| `--format` | Output format: text, json, yaml (default: "text") |
| `-q, --quiet` | Suppress headers and decoration for piping |
| `--detail` | Show full node instead of summary table |
| `--extension` | Filter by extension (e.g., x-internal=true) |
| `--resolve-refs` | Resolve $ref pointers in detail output |

### walk parameters

List or inspect parameters with name, location, path filters.

#### Flags

| Flag | Description |
|------|-------------|
| `--in` | Filter by location (path, query, header, cookie) |
| `--name` | Filter by parameter name |
| `--path` | Filter by owning path pattern (`*` matches one path segment) |
| `--method` | Filter by owning operation method |
| `--format` | Output format: text, json, yaml (default: "text") |
| `-q, --quiet` | Suppress headers and decoration for piping |
| `--detail` | Show full parameter instead of summary table |
| `--extension` | Filter by extension (e.g., x-internal=true) |
| `--resolve-refs` | Resolve $ref pointers in detail output |

### walk responses

List or inspect responses with status code, path, method filters.

#### Flags

| Flag | Description |
|------|-------------|
| `--status` | Filter by status code (200, 4xx, etc.) |
| `--path` | Filter by owning path pattern (`*` matches one path segment) |
| `--method` | Filter by owning operation method |
| `--format` | Output format: text, json, yaml (default: "text") |
| `-q, --quiet` | Suppress headers and decoration for piping |
| `--detail` | Show full node instead of summary table |
| `--extension` | Filter by extension (e.g., x-internal=true) |
| `--resolve-refs` | Resolve $ref pointers in detail output |

### walk security

List or inspect security schemes with name, type filters.

#### Flags

| Flag | Description |
|------|-------------|
| `--name` | Filter by security scheme name |
| `--type` | Filter by type (apiKey, http, oauth2, openIdConnect) |
| `--format` | Output format: text, json, yaml (default: "text") |
| `-q, --quiet` | Suppress headers and decoration for piping |
| `--detail` | Show full security scheme instead of summary table |
| `--extension` | Filter by extension (e.g., x-scope=internal) |
| `--resolve-refs` | Resolve $ref pointers in detail output |

### walk paths

List or inspect path items with path pattern filters.

#### Flags

| Flag | Description |
|------|-------------|
| `--path` | Filter by path pattern (`*` matches one path segment) |
| `--format` | Output format: text, json, yaml (default: "text") |
| `-q, --quiet` | Suppress headers and decoration for piping |
| `--detail` | Show full path item instead of summary table |
| `--extension` | Filter by extension (e.g., x-internal=true) |
| `--resolve-refs` | Resolve $ref pointers in detail output |

---

## mcp

Start a [Model Context Protocol](https://modelcontextprotocol.io/) (MCP) server over stdio, exposing all oastools capabilities as tools for AI-assisted development environments.

### Synopsis

```bash
oastools mcp
```

### Description

The MCP command launches a server that communicates over stdio using the Model Context Protocol. It exposes 17 tools (9 core tools + 8 walk tools) that AI agents can invoke to parse, validate, fix, convert, join, diff, overlay, generate, and query OpenAPI specifications.

The server is designed for use with MCP-compatible clients such as Claude Code, Cursor, VS Code, and other AI development environments.

### Configuration

The MCP server is configured via environment variables. MCP clients typically set these via their `env` field in server configuration. The most used are listed here; the [MCP Server Guide](mcp-server.md#environment-variables) has the full list.

| Variable | Default | Description |
|----------|---------|-------------|
| `OASTOOLS_CACHE_ENABLED` | `true` | Enable/disable spec caching |
| `OASTOOLS_CACHE_MAX_SIZE` | `10` | Maximum cached specifications |
| `OASTOOLS_CACHE_FILE_TTL` | `15m` | File spec TTL |
| `OASTOOLS_CACHE_URL_TTL` | `5m` | URL-fetched spec TTL |
| `OASTOOLS_WALK_LIMIT` | `100` | Default walk result limit |
| `OASTOOLS_WALK_DETAIL_LIMIT` | `25` | Detail mode result limit |
| `OASTOOLS_VALIDATE_STRICT` | `false` | Enable strict validation by default |
| `OASTOOLS_ALLOW_PRIVATE_IPS` | `false` | Allow resolution of private/loopback IPs |

### Example

Claude Code configuration in a project's `.mcp.json`:

```json
{
  "mcpServers": {
    "oastools": {
      "type": "stdio",
      "command": "oastools",
      "args": ["mcp"],
      "env": {
        "OASTOOLS_CACHE_FILE_TTL": "30m"
      }
    }
  }
}
```

For complete tool reference and setup guides, see:

- [MCP Server Guide](mcp-server.md): Full tool reference and configuration
- [Claude Code Plugin](claude-code-plugin.md): One-command setup for Claude Code

---

## version

Display oastools version and build information.

### Synopsis

```bash
oastools version
oastools -v
oastools --version
```

### Output

```
oastools v1.78.0
commit: 540e27a
built: 2026-12-28T20:05:42Z
go: go1.26.12
```

The version command displays:

- **version**: The release version
- **commit**: The git commit hash of the build
- **built**: The build timestamp (RFC3339 format)
- **go**: The Go version used to compile the binary

A binary built from source without release build flags, such as one from `go install`, reports `oastools vdev` with `commit: unknown` and `built: unknown`. The `oastools version:` line in the report of each command shows the same version without the leading `v`.

---

## help

Display help information.

### Synopsis

```bash
oastools help
oastools -h
oastools --help
oastools <command> --help
```

Running `oastools` with no command prints the same text and exits 1. An unknown command also exits 1, with a suggestion when its name is close to a command's.

### Output

```
oastools - OpenAPI Specification Tools

Usage:
  oastools <command> [options]

Commands:
  validate    Validate an OpenAPI specification file or URL
  fix         Apply automatic fixes to common OpenAPI specification issues
  convert     Convert between OpenAPI specification versions
  diff        Compare two OpenAPI specifications and detect changes
  generate    Generate Go client/server code from an OpenAPI specification
  join        Join multiple OpenAPI specification files
  overlay     Apply or validate OpenAPI Overlay documents
  parse       Parse and display an OpenAPI specification file or URL
  walk        Query and explore OpenAPI specification documents
  mcp         Start an MCP server over stdio
  version     Show version information
  help        Show this help message

Examples:
  oastools validate openapi.yaml
  oastools fix api.yaml | oastools validate -q -
  oastools validate https://example.com/api/openapi.yaml
  oastools convert -t 3.0.3 -o openapi.yaml swagger.yaml
  oastools diff --breaking api-v1.yaml api-v2.yaml
  oastools generate --client -o ./client openapi.yaml
  oastools join -o merged.yaml base.yaml extensions.yaml
  oastools overlay apply -s openapi.yaml -o production.yaml changes.yaml
  oastools parse https://raw.githubusercontent.com/OAI/OpenAPI-Specification/main/examples/v3.0/petstore.yaml

Run 'oastools <command> --help' for more information on a command.
```

---

## Environment Variables

The `mcp` subcommand reads `OASTOOLS_*` environment variables for server configuration (cache TTLs, walk limits, join strategies, etc.). See the [MCP Server Guide](mcp-server.md#environment-variables) for the full list of supported variables.

---

## File Format Support

| Format | Extensions | Auto-Detection |
|--------|------------|----------------|
| YAML | `.yaml`, `.yml` | Yes |
| JSON | `.json` | Yes |

The format is taken from the file extension (`.json`, `.yaml`, `.yml`), and from the content for stdin and for a file with any other extension. For `fix`, `convert`, `join` and `overlay apply` the output format matches the input format (JSON input → JSON output, YAML input → YAML output), whatever the extension of the `-o` file; `join` uses the format of its first input. `parse` always writes JSON, and `validate`, `diff` and `walk` write what `--format` selects.

---

## URL Support

The following commands support loading specifications from URLs:

- `validate`
- `fix`
- `parse`
- `convert`
- `diff`
- `generate`
- `join`
- `walk`
- `overlay apply`, for the document given with `-s` (the overlay itself is a local file)

Supported URL schemes:

- `http://`
- `https://`

Note: A document loaded from a URL has no directory of its own, so a relative file `$ref` in it is not resolved, neither against the working directory nor against the remote location. The reference is left as written and reported as a warning.

---

## Stdin and Pipeline Support

The following commands support reading from stdin using `-` as the file path:

- `validate`
- `fix`
- `parse`
- `convert`
- `generate`
- `walk`
- `overlay apply`, for the document given with `-s`

`diff` and `join` take two or more documents and do not read stdin.

### Pipeline Usage

```bash
# Validate from stdin
cat openapi.yaml | oastools validate -

# Parse from stdin with quiet mode
cat openapi.yaml | oastools parse -q -

# Convert from stdin to stdout
cat swagger.yaml | oastools convert -q -t 3.0.3 - > openapi.yaml

# Chain with curl
curl -s https://example.com/openapi.yaml | oastools validate -q -

# Chain multiple operations
cat swagger.yaml | oastools convert -q -t 3.0.3 - | oastools validate -q -

# Generate client from stdin
cat openapi.yaml | oastools generate --client -o ./client -
```

### Quiet Mode

Use `-q` or `--quiet` to suppress diagnostic messages for clean pipeline output. Errors that stop a command are still written to stderr:

| Command | Quiet Mode Behavior |
|---------|---------------------|
| `validate` | Prints nothing in text format, so the exit code is the result; with `--format json` or `yaml` the result is still written |
| `fix` | Only outputs the fixed document (no banners/stats) |
| `parse` | Only outputs the document JSON (no banners/stats) |
| `convert` | Only outputs the converted document (no banners/issues) |
| `join` | Only outputs the joined document on stdout (no banners/warnings); a notice that `-o` overwrites an existing file still goes to stderr |
| `overlay apply` | Only outputs the resulting document (no banners/changes) |
| `overlay validate` | Prints nothing, so the exit code is the result |
| `walk` | Outputs the rows without the header line, separated by tabs |

### Structured Output

Use `--format json` or `--format yaml` for machine-readable output:

```bash
# Get validation result as JSON
oastools validate --format json openapi.yaml | jq '.Valid'

# Get diff result as JSON for CI/CD
oastools diff --format json --breaking v1.yaml v2.yaml | jq '.HasBreakingChanges'
```

---

## Security Considerations

1. **External References**: By default, only local file `$ref` values are resolved. HTTP(S) references require explicit opt-in via `--resolve-http-refs` (which also requires `--resolve-refs`). Use `--insecure` only in trusted environments to bypass TLS certificate verification.

2. **Path Traversal**: External file references are restricted to the base directory and subdirectories to prevent path traversal attacks.

3. **Output Permissions**: `fix`, `convert`, `join` and `overlay apply` create the `-o` file with restrictive permissions (0600) and refuse to write through a symbolic link. `join` also sets 0600 on a file that already existed. `generate` writes its files readable by all (0644).

4. **Credential Handling**: URLs may include basic authentication, but this is not recommended. Use environment-specific configuration instead.
