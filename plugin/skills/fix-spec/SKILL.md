---
name: fix-spec
description: Auto-fix common OpenAPI spec issues with a preview-first workflow
---

# Fix an OpenAPI Specification

## Step 1: Preview fixes with dry run

Always start with a dry run to see what would change:

```json
{
  "spec": {"file": "<path>"},
  "dry_run": true
}
```

Include any specific fix flags the user requested:

- `fix_schema_names` -- Rename schemas whose names are illegal for the document's OAS version, such as `Response[User]`, and rewrite the `$ref`s to them
- `fix_duplicate_operationids` -- Deduplicate operationId values
- `expand_csv_enums` -- Split integer and number enums written as one comma-separated string, such as `["1,2,3"]`, into their values. Check the preview: a part that is not a number of that type is left out, and `"1,000"` becomes `1` and `0`
- `prune` -- Remove empty paths and unused schemas
- `stub_missing_refs` -- Create stubs for missing `$ref` targets (not for parameters, links or security schemes, which need the author)

If no specific flags are given, the tool applies the default fixes: adding missing path parameters, setting `required: true` on path parameters that omit it, and, in OAS 3.1 and later, writing `nullable: true` beside a `type` as `"null"` in that type. The last one changes which values a schema accepts; `no_fix_nullable` leaves it out.

A document whose fixes would make it far larger than its source is refused with a `resource limit exceeded` error, in a dry run as well. The error names the fix that reached the limit, or says that the source alone is over it. The tool has no setting for the limit. When the named fix is one the user asked for, run again without its flag.

## Step 2: Present the preview

Show the user a clear summary of planned fixes:

- Number of fixes that will be applied
- For each fix: what it changes, where (JSON path), and why

### Paginating large fix lists

Results are paginated (default limit: 100). There are more fixes to read while the next `offset` is below `fix_count - omitted_fixes` (an absent `omitted_fixes` is zero; those fixes are applied and on no page):

```json
{"spec": {"file": "<path>"}, "dry_run": true, "offset": 100, "limit": 100}
```

✅ Page through all fixes so the user gets a complete picture before confirming. Group fixes by type for readability (e.g., "842 missing path parameters, 12 duplicate operationIds").

Ask the user to confirm before proceeding. If they want to exclude certain fixes, adjust the flags and preview again:

- `"no_fix_nullable": true` leaves out the `nullable` rewrite
- Leave out the flag of any other fix that has one
- The two path parameter fixes have no flag and always run

Use the same flags in step 3.

## Step 3: Apply fixes and persist

Run the `fix` tool without `dry_run`, using `output` to write the result to disk:

```json
{
  "spec": {"file": "<path>"},
  "output": "<output-path>",
  "fix_schema_names": true
}
```

⚠️ **Important:** The `fix` tool does not modify the input file. Without `output`, the fixed document only exists in the response (when `include_document: true`). Always use `output` to persist the result for subsequent steps.

For in-place updates, set `output` to the same path as the input file. Add `"include_document": true` if the user also wants to see the full corrected spec in the response.

## Step 4: Validate the result

Run the `validate` tool on the **output file** from step 3:

```json
{"spec": {"file": "<output-path>"}}
```

Report the final validation status. If new issues were introduced, investigate and explain them.

## Step 5: Summary

Provide a final summary:

- Total fixes applied
- Remaining issues (if any)
- Suggested next steps (e.g., manual review of renamed schemas, re-running code generation)
