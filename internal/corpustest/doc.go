// Package corpustest provides utilities for loading and managing the
// integration test corpus of real-world public OpenAPI specifications.
//
// The corpus is listed in sources.json, embedded in this package. Each entry is
// pinned: a document on GitHub by the commit at its branch's head when the pin
// last moved, a document on a live host by its sha256 alone. Five small
// documents are committed under testdata/corpus/vendored/; the rest are
// downloaded to testdata/corpus/.
//
// # Usage
//
// Tests should use the SkipIfNotCached helper, which skips when a downloaded
// document is absent and fails when the manifest fails its check, the corpus
// path is not absolute, a vendored document is missing, or any document
// cannot be read or differs from its pin:
//
//	func TestCorpus_Parse(t *testing.T) {
//	    for _, spec := range corpustest.GetSpecs(false) {
//	        t.Run(spec.Name, func(t *testing.T) {
//	            corpustest.SkipIfNotCached(t, spec)
//	            // ... test implementation
//	        })
//	    }
//	}
//
// # Downloading the Corpus
//
// Run `make corpus-download` to fetch the pinned documents, and `make
// corpus-update` to move the pins (internal/corpustest/cmd/corpus does both).
package corpustest
