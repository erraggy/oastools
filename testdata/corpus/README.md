# OpenAPI Specification Corpus

Public OpenAPI documents the `TestCorpus_` tests run against. The list, with each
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

The cache files `google-maps-platform.json`, `stripe-spec3.json` and
`petstore-swagger.json` (now under `vendored/`) left here by earlier downloads
are no longer used and can be deleted.
