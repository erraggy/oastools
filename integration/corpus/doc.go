// Package corpus provides integration tests that exercise cross-package workflows
// using real-world OpenAPI specifications from the corpus.
//
// These tests verify that overlay, fixer, and differ packages work correctly
// together in realistic scenarios.
//
// TestCorpusRecords keeps one text record per corpus document under
// testdata/corpus/records: what parse, validate, fix, convert, generate, diff
// and join report for it and a sha256 of each output. `make corpus-check`
// compares the records with the current code and `make corpus-record` rewrites
// them, so a change in behavior shows in the records' diff.
//
// Run with: go test -tags=integration -v -timeout=30m -run TestCorpus ./integration/corpus/...
// (with the downloaded corpus present, the whole set needs more than go test's
// default 10m timeout), or run the records alone with `make corpus-check`.
package corpus
