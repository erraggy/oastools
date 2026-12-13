# OpenAPI Specification Corpus

Public OpenAPI documents the corpus tests run against: the `TestCorpus_` tests
(`make test-corpus`) and `TestCorpusRecords` (`make corpus-check`). The list, with each
document's source, pin, sha256 and expected validation result, is
`internal/corpustest/sources.json`.

- `make corpus-download` fetches every document that is missing or whose bytes
  differ from the manifest. Downloaded documents are cached here and not
  committed.
- `make corpus-update` moves each pin to its branch's current head, rewrites the
  manifest and the vendored documents, and prints what moved. Review the diff
  before committing.
- `vendored/` holds the documents that are committed; see its README for their
  sources and licenses.
- `records/` holds one committed text record per document: what each command
  reports for it and a sha256 of each output. `make corpus-check` compares them
  with the current code (CI checks the vendored documents' records), and
  `make corpus-record` rewrites them; a change in behavior shows in their diff.
  `records/README.md` explains the layout.

To compare two revisions, run `go test -tags=integration ./integration/corpus
-run TestCorpusRecords -count=1 -timeout=30m -corpus.full=<dir>` on each, with a
different absolute `<dir>`, then `diff -r` the two directories: each holds every
record unabridged and, under `<Name>/`, every output document.

The cache files `google-maps-platform.json`, `stripe-spec3.json` and
`petstore-swagger.json` (now under `vendored/`) left here by earlier downloads
are no longer used and can be deleted.
