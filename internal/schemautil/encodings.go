package schemautil

import (
	"iter"
	"slices"
	"strconv"

	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/parser"
)

// maxEncodingDepth bounds the descent through nested Encoding Objects.
const maxEncodingDepth = 100

// DottedMember joins a map key to a path in the dotted form most packages report.
func DottedMember(path, name string) string {
	return path + "." + name
}

// EncodingHeaders yields the headers of every Encoding Object mt holds, by name,
// per item and by position, however deeply OAS 3.2 nests them. Each map comes
// with its path under base, ending in ".headers". member joins a map key to a
// path. Encodings held by name come in sorted order.
//
// An Encoding Object that holds others is read once, so a document built in Go
// whose encodings form a loop still ends. A media type whose encodings have no
// headers and hold no other encodings costs no allocation.
func EncodingHeaders(mt *parser.MediaType, base string, member func(path, name string) string) iter.Seq2[string, map[string]*parser.Header] {
	return func(yield func(string, map[string]*parser.Header) bool) {
		if mt == nil || !mayHoldHeaders(mt) {
			return
		}
		// Only an encoding that holds others can close a loop.
		var seen map[*parser.Encoding]bool

		var held func(byName map[string]*parser.Encoding, item *parser.Encoding, prefix []*parser.Encoding, path string, depth int) bool
		visit := func(enc *parser.Encoding, path string, depth int) bool {
			if enc == nil || depth > maxEncodingDepth || seen[enc] {
				return true
			}
			if len(enc.Headers) > 0 && !yield(path+".headers", enc.Headers) {
				return false
			}
			if !nests(enc) {
				return true
			}
			if seen == nil {
				seen = make(map[*parser.Encoding]bool)
			}
			seen[enc] = true
			return held(enc.Encoding, enc.ItemEncoding, enc.PrefixEncoding, path, depth+1)
		}
		held = func(byName map[string]*parser.Encoding, item *parser.Encoding, prefix []*parser.Encoding, path string, depth int) bool {
			for _, name := range maputil.SortedKeys(byName) {
				if !visit(byName[name], member(path+".encoding", name), depth) {
					return false
				}
			}
			if item != nil && !visit(item, path+".itemEncoding", depth) {
				return false
			}
			for i, enc := range prefix {
				if !visit(enc, path+".prefixEncoding["+strconv.Itoa(i)+"]", depth) {
					return false
				}
			}
			return true
		}
		held(mt.Encoding, mt.ItemEncoding, mt.PrefixEncoding, base, 0)
	}
}

// nests reports whether enc holds other Encoding Objects.
func nests(enc *parser.Encoding) bool {
	return len(enc.Encoding) > 0 || enc.ItemEncoding != nil || len(enc.PrefixEncoding) > 0
}

// mayHoldHeaders reports whether any encoding mt holds has headers, or holds
// encodings that might.
func mayHoldHeaders(mt *parser.MediaType) bool {
	holds := func(enc *parser.Encoding) bool {
		return enc != nil && (len(enc.Headers) > 0 || nests(enc))
	}
	for _, enc := range mt.Encoding {
		if holds(enc) {
			return true
		}
	}
	return holds(mt.ItemEncoding) || slices.ContainsFunc(mt.PrefixEncoding, holds)
}
