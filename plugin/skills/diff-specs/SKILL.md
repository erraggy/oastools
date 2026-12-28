---
name: diff-specs
description: Compare two OpenAPI spec versions, highlight breaking changes, and suggest migration steps
---

# Diff Two OpenAPI Specifications

## Step 1: Compare the specs

> ⚠️ **Note:** The `diff` tool is designed for comparing **versions of the same API** (e.g., v1.2 vs v1.3). Diffing unrelated APIs (e.g., Stripe vs GitHub) will produce thousands of changes that aren't meaningful. If the user wants to compare different APIs, suggest exploring each one separately with the `explore-api` workflow.

Call the `diff` tool with both spec versions:

```json
{
  "base": {"file": "<old-version-path>"},
  "revision": {"file": "<new-version-path>"}
}
```

To focus only on breaking changes:

```json
{
  "base": {"file": "<old-version-path>"},
  "revision": {"file": "<new-version-path>"},
  "breaking_only": true
}
```

## Step 2: Categorize changes

### Paginating large diffs

Results are paginated (default limit: 100). There are more changes while `offset + returned < total_changes` (`offset` is `0` on the first call). Page the full call and the `breaking_only: true` call separately, and keep `breaking_only: true` on every page of the filtered one:

```json
{
  "base": {"file": "<old-version-path>"},
  "revision": {"file": "<new-version-path>"},
  "offset": 100, "limit": 100
}
```

⚠️ **Strategy for large diffs:** Start with `breaking_only: true` to see all breaking changes first — these are usually the most important and fewest. Then page through the full diff only if the user needs the complete picture. The `total_changes`, `breaking_count`, `warning_count`, and `info_count` fields always reflect the full result, even when paginated.

**Severity from the MCP tool is meaningful only with `breaking_only: true`.** That call returns the Critical and Error changes and nothing else. Without it, every change is labeled `error` and counted in `breaking_count`, so use that result as the list of what changed and ignore its severities and severity counts. `total_changes` and `returned` are still right for paging through it.

1. **Breaking (critical/error)** -- the changes `breaking_only: true` returns, such as:
   - Removed endpoints or operations
   - Removed parameters, request bodies or response headers (optional ones too), or success responses
   - Added required parameters
   - In what clients send: enum values removed, new `required` entries, a lowered maximum, a property added to an object that says `additionalProperties: true` (one added where `additionalProperties` is not written and nothing else names it is Info, or Warning when it is newly required)
   - In what clients receive: enum values added, `required` entries removed, a raised maximum, a required property removed
   - Unrelated schema type changes, such as `string` to `integer`
   - Schema changes the diff cannot rank, such as a changed `pattern`: check whether the new one accepts what the old one did
   - Removed security schemes or changed scheme types

2. **Everything else** -- the changes in the full result that are not in the breaking list. To split them into Warning and Info, run `oastools diff --breaking --format json <old> <new>` on the command line and read each change's `Severity` (`0` error, `1` warning, `2` info, `3` critical).

Changes to operation `security` requirements and OAuth scopes are not reported, so compare those by hand.

## Step 3: Explain breaking changes

For each breaking change:

- Describe **what** changed (the specific path and property)
- Explain **why** it breaks consumers (e.g., "Clients sending requests to `DELETE /users/{id}` will get 404"). For a schema change, say whether clients send or receive the value
- Estimate the **scope of impact** (how many operations/schemas are affected)

## Step 4: Suggest migration path

For each breaking change, provide a concrete migration step:

| Change type | Migration guidance |
|------------|-------------------|
| Removed endpoint | Update client to use the replacement endpoint (if one exists) |
| Removed parameter | Remove the parameter from requests; check if behavior changed |
| Type change | Update request/response handling for the new type |
| Auth change | Update authentication configuration |
| Renamed field | Update all references to use the new name |

## Step 5: Summary

Provide a migration checklist:

- Total changes, and how many are breaking (`total_changes` from the full call and from the `breaking_only: true` call)
- List of required client-side updates
- Recommended testing strategy for the migration
- Whether the version bump follows semver conventions (breaking changes = major bump)
