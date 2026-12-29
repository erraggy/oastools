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

// EncodingPath is how a walk writes where it is: as text, or as anything else a
// step can be made from. P is a place.
type EncodingPath[P any] interface {
	// Field is the place of a field of the object at p.
	Field(p P, name string) P
	// Key is the place of an entry of the map a field holds.
	Key(p P, field, key string) P
	// Index is the place of an entry of the list a field holds.
	Index(p P, field string, i int) P
}

// textPath writes places as text, a map key joined by member.
type textPath struct {
	member func(path, name string) string
}

func (t textPath) Field(p, name string) string { return p + "." + name }

func (t textPath) Key(p, field, key string) string { return t.member(p+"."+field, key) }

func (t textPath) Index(p, field string, i int) string {
	return p + "." + field + "[" + strconv.Itoa(i) + "]"
}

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
	return EncodingHeadersAt(mt, base, textPath{member: member})
}

// EncodingHeadersAt is [EncodingHeaders] for a walk whose places are not text.
// A place is made only after everything under the place beside it has been
// yielded, so a walk may keep them as a stack.
func EncodingHeadersAt[P any](mt *parser.MediaType, base P, at EncodingPath[P]) iter.Seq2[P, map[string]*parser.Header] {
	return func(yield func(P, map[string]*parser.Header) bool) {
		if mt == nil || !mayHoldHeaders(mt) {
			return
		}
		// Only an encoding that holds others can close a loop.
		var seen map[*parser.Encoding]bool

		var held func(byName map[string]*parser.Encoding, item *parser.Encoding, prefix []*parser.Encoding, path P, depth int) bool
		visit := func(enc *parser.Encoding, path P, depth int) bool {
			if enc == nil || depth > maxEncodingDepth || seen[enc] {
				return true
			}
			if len(enc.Headers) > 0 && !yield(at.Field(path, "headers"), enc.Headers) {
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
		held = func(byName map[string]*parser.Encoding, item *parser.Encoding, prefix []*parser.Encoding, path P, depth int) bool {
			for _, name := range maputil.SortedKeys(byName) {
				if !visit(byName[name], at.Key(path, "encoding", name), depth) {
					return false
				}
			}
			if item != nil && !visit(item, at.Field(path, "itemEncoding"), depth) {
				return false
			}
			for i, enc := range prefix {
				if !visit(enc, at.Index(path, "prefixEncoding", i), depth) {
					return false
				}
			}
			return true
		}
		held(mt.Encoding, mt.ItemEncoding, mt.PrefixEncoding, base, 0)
	}
}

// noPlace is the place of a walk that asks of none.
type noPlace struct{}

func (noPlace) Field(noPlace, string) noPlace { return noPlace{} }

func (noPlace) Key(noPlace, string, string) noPlace { return noPlace{} }

func (noPlace) Index(noPlace, string, int) noPlace { return noPlace{} }

// EncodingHeaderMaps is [EncodingHeaders] for a walk that asks of no map where
// it is, in the same order. A name above the maps costs it nothing, where a path
// would be written again for each of them.
func EncodingHeaderMaps(mt *parser.MediaType) iter.Seq[map[string]*parser.Header] {
	return func(yield func(map[string]*parser.Header) bool) {
		for _, headers := range EncodingHeadersAt(mt, noPlace{}, noPlace{}) {
			if !yield(headers) {
				return
			}
		}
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
