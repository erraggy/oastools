---
name: corpus-test
description: "Run the TestCorpus_ tests outside integration/corpus and compare the corpus records against real-world OpenAPI specs. Usage: /corpus-test [short]"
---

# corpus-test

Run the corpus tests against the real-world OpenAPI specifications: the `TestCorpus_` tests outside `integration/corpus` (`make test-corpus`), then the comparison of each document's record with `testdata/corpus/records` (`make corpus-check`). The `TestCorpus_` tests in `integration/corpus` need `-tags=integration` and are not run here.

**Usage:**

- `/corpus-test`: run the `TestCorpus_` tests, then compare the records
- `/corpus-test short`: exclude large specs from the `TestCorpus_` tests (faster); the records are still compared

## Step 1: Check Corpus Availability

Use the Glob tool to check for corpus files:

```text
pattern: testdata/corpus/*.{json,yaml,yml}
```

Five documents are committed under `testdata/corpus/vendored/` and are always present; the pattern above finds the downloaded ones.

If no corpus files found, download them:

```bash
make corpus-download
```

## Step 2: Run Corpus Tests

Based on the mode argument:

**Full mode** (default):

```bash
make test-corpus
```

**Short mode** (argument = "short"):

```bash
make test-corpus-short
```

Then, in either mode, compare the records:

```bash
make corpus-check
```

A record that differs from the committed one fails, naming the document and printing the difference. A document that is not downloaded is skipped and counted.

Capture and analyze the output.

## Step 3: Analyze Results

> **Note:** Corpus specs are real-world documents (Plaid, DigitalOcean, GitHub, etc.) that often contain validation errors intentionally. Validation failures are expected — the key metric is whether the fixer resolves them.

For each corpus spec, report:

- ✅ Parse/validate/fix succeeded
- ❌ Failures with error details (fixer failed to resolve validation errors)
- ⚠️ New warnings compared to expected behavior

## Step 4: Report

```markdown
## Corpus Test Results

| Spec | Parse | Validate | Fix | Notes |
|------|-------|----------|-----|-------|
| petstore.yaml | ✅ | ✅ | ✅ | |
| github-api.json | ✅ | ❌ | ⚠️ | [details] |
| ... | ... | ... | ... | ... |

### Summary
- **Passed**: N/M specs
- **Failed**: [list]
- **New issues**: [list]
```

## Step 5: Offer Actions

If failures are found:

1. **Investigate** — deep dive into specific failures
2. **Compare with main** — check if failures are regressions
3. **File issues** — create GitHub issues for new failures
