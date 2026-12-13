# OpenAPI Specification Corpus

Public OpenAPI documents the corpus tests run against: the `TestCorpus_` tests
and `TestCorpusRecords` (`make corpus-check`). `make test-corpus` runs the
`TestCorpus_` tests outside `integration/corpus`; the ones in it need
`-tags=integration`. The list, with each document's source, pin, sha256 and
expected validation result, is `internal/corpustest/sources.json`.

- `make corpus-download` fetches every document that is missing, and replaces a
  downloaded one whose bytes differ from the manifest. A vendored document whose
  bytes differ is refused, not replaced. Downloaded documents are cached here and
  not committed.
- `make corpus-update` moves each pin to its branch's current head, rewrites the
  manifest and the vendored documents, and prints what moved. Then run `make
  corpus-download` and `make corpus-record`, and review both diffs before
  committing: a test that needs no download fails while a record's first line
  differs from its manifest entry, or a document has no record.
- `vendored/` holds the documents that are committed; see its README for their
  sources and licenses.
- `records/` holds one committed text record per document: what parse,
  validate, fix, convert, generate, diff and join report for it, and a sha256 of
  each output (overlay, walk, the HTTP validator and the builder are not
  recorded). CI compares the records of the five vendored documents on every
  change, and so does `make check` (`make corpus-check-vendored`); `make
  corpus-check` compares every document's record whose document is present, and
  `make corpus-record` rewrites them. `records/README.md` explains
  the layout.

To compare two revisions, run `go test -tags=integration ./integration/corpus
-run '^TestCorpusRecords$' -count=1 -timeout=30m -corpus.full=<dir>` on each,
with a different absolute `<dir>`, then `diff -r` the two directories: each
holds every record unabridged and, under `<Name>/`, every output document. The
generated `README.md`, which holds a timestamp, is not written, but OpenAI's
full record and its generated files still differ between two runs of the same
code (#590). The run refuses a `<dir>` that holds files unless an earlier run
marked it with a `.oastools-corpus-full` file, since it replaces `<Name>.txt`
and `<Name>/` for every document there, and removes them for a name no manifest
entry has.
