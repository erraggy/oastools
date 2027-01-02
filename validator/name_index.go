package validator

import (
	"iter"
	"slices"
	"strings"

	"github.com/erraggy/oastools/internal/maputil"
)

// nameIndex finds which of a fixed set of names a dot-joined text begins with. A
// name may hold dots itself, so the text alone cannot say where it ends.
//
// Looking up each leading part of the text in a map instead would read the text
// once for each dot in it, and the author of a document chooses how many dots a
// name has. Here the text is read a few times, however many it has.
//
// The zero value holds no name.
type nameIndex struct {
	names []string // sorted
	// shorter holds for each name the position of the longest other name it begins
	// with, or -1.
	shorter []int
}

// indexNames returns an index of the keys of m.
func indexNames[V any](m map[string]V) nameIndex {
	names := maputil.SortedKeys(m)
	shorter := make([]int, len(names))
	for i, name := range names {
		// What a name begins with sorts before it, and everything sorted between
		// the two begins with it as well.
		at := i - 1
		for at >= 0 && !strings.HasPrefix(name, names[at]) {
			at = shorter[at]
		}
		shorter[i] = at
	}
	return nameIndex{names: names, shorter: shorter}
}

// leading yields the names s is, or begins with up to a dot, longest first. The
// empty name is never among them.
func (x nameIndex) leading(s string) iter.Seq[string] {
	return func(yield func(string) bool) {
		at, found := slices.BinarySearch(x.names, s)
		if !found {
			at-- // the last name sorted before s
		}
		if at < 0 {
			return
		}
		shared := 0
		for last := x.names[at]; shared < min(len(last), len(s)) && last[shared] == s[shared]; {
			shared++
		}
		for ; at >= 0; at = x.shorter[at] {
			end := len(x.names[at])
			if end == 0 || end > shared || (end < len(s) && s[end] != '.') {
				continue
			}
			if !yield(x.names[at]) {
				return
			}
		}
	}
}

// cut reads the name s begins with: the longest one accept takes, or the longest
// of all when accept is nil. It returns what follows the name's dot too, and more
// is false when nothing does. A longest-first order keeps a path "/v1" from
// claiming an issue under "/v1.0". ok is false when accept takes none.
func (x nameIndex) cut(s string, accept func(name, rest string) bool) (name, rest string, more, ok bool) {
	for name := range x.leading(s) {
		rest, more := "", len(name) < len(s)
		if more {
			rest = s[len(name)+1:]
		}
		if accept == nil || accept(name, rest) {
			return name, rest, more, true
		}
	}
	return "", "", false, false
}
