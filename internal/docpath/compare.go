package docpath

import (
	"cmp"
	"strings"
)

// Compare orders two paths so that list positions come in index order:
// requestBody[2] before requestBody[11]. It compares the paths one element at
// a time, where an element is an index (a run of ASCII digits that follows [
// and is closed by ]) or else a single byte. Two indexes compare by number,
// and equal numbers by their digits, so [01] comes before [1]. An index comes
// before any byte except one below '0', and two bytes compare as bytes, so two
// paths with no index compare as plain text. A path that runs out first comes
// first. Comparing element by element, rather than reading an index wherever
// one path has it, keeps the order transitive, so Compare is a total order
// that sorts can rely on. Any text may be compared, a message as well as a
// path, and Compare allocates nothing.
func Compare(a, b string) int {
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		endA, indexA := element(a, i)
		endB, indexB := element(b, j)
		switch {
		case indexA && indexB:
			if c := cmp.Or(compareIndexes(a[i:endA], b[j:endB]), strings.Compare(a[i:endA], b[j:endB])); c != 0 {
				return c
			}
		case indexA:
			if b[j] < '0' {
				return 1
			}
			return -1
		case indexB:
			if a[i] < '0' {
				return -1
			}
			return 1
		case a[i] != b[j]:
			return cmp.Compare(a[i], b[j])
		}
		i, j = endA, endB
	}
	return cmp.Compare(len(a)-i, len(b)-j)
}

// element returns where the element of path starting at i ends, and whether
// it is an index: a run of ASCII digits that follows [ and is closed by ].
func element(path string, i int) (end int, index bool) {
	if i > 0 && path[i-1] == '[' && isASCIIDigit(path[i]) {
		end = i + 1
		for end < len(path) && isASCIIDigit(path[end]) {
			end++
		}
		if end < len(path) && path[end] == ']' {
			return end, true
		}
	}
	return i + 1, false
}

// compareIndexes compares two runs of ASCII digits by the numbers they write.
func compareIndexes(a, b string) int {
	a, b = strings.TrimLeft(a, "0"), strings.TrimLeft(b, "0")
	return cmp.Or(cmp.Compare(len(a), len(b)), strings.Compare(a, b))
}

func isASCIIDigit(c byte) bool {
	return '0' <= c && c <= '9'
}
