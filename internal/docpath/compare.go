package docpath

import "cmp"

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
// path, and Compare allocates nothing. Either may be the bytes of a buffer, so a
// caller can compare a path it never makes a string of.
func Compare[A, B text](a A, b B) int {
	return CompareFrom(a, b, Same(a, b, 0))
}

// CompareFrom is Compare for two paths known to begin with the same bytes, as Same
// counts them, which it does not read again.
func CompareFrom[A, B text](a A, b B, same int) int {
	i := same
	// The digits before may be the start of an index that goes on.
	for i > 0 && isASCIIDigit(a[i-1]) {
		i--
	}
	j := i
	for i < len(a) && j < len(b) {
		endA, indexA := element(a, i)
		endB, indexB := element(b, j)
		switch {
		case indexA && indexB:
			if c := cmp.Or(compareIndexes(a[i:endA], b[j:endB]), compareBytes(a[i:endA], b[j:endB])); c != 0 {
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

// Same returns how many bytes a and b begin with alike, of which the caller knows
// the first known. Most paths that are compared share a long beginning, and it is
// compared a block at a time.
func Same[A, B text](a A, b B, known int) int {
	const block = 64
	i, end := known, min(len(a), len(b))
	for i+block <= end && string(a[i:i+block]) == string(b[i:i+block]) {
		i += block
	}
	for i < end && a[i] == b[i] {
		i++
	}
	return i
}

// text is what a path is read from.
type text interface{ string | []byte }

// element returns where the element of path starting at i ends, and whether
// it is an index: a run of ASCII digits that follows [ and is closed by ].
func element[T text](path T, i int) (end int, index bool) {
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
func compareIndexes[A, B text](a A, b B) int {
	a, b = a[leadingZeros(a):], b[leadingZeros(b):]
	return cmp.Or(cmp.Compare(len(a), len(b)), compareBytes(a, b))
}

// leadingZeros returns how many zeros digits begins with.
func leadingZeros[T text](digits T) int {
	n := 0
	for n < len(digits) && digits[n] == '0' {
		n++
	}
	return n
}

// compareBytes compares a and b byte by byte, the shorter first where it is the
// start of the other.
func compareBytes[A, B text](a A, b B) int {
	for i := range min(len(a), len(b)) {
		if a[i] != b[i] {
			return cmp.Compare(a[i], b[i])
		}
	}
	return cmp.Compare(len(a), len(b))
}

func isASCIIDigit(c byte) bool {
	return '0' <= c && c <= '9'
}
