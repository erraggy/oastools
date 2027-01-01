package fixer

import (
	"strings"

	"github.com/erraggy/oastools/internal/pathutil"
)

// A local reference under a component prefix is read three ways. The first two
// find the component's name as [pathutil.ResolvePointer] does, and the third is
// the fixer's own. rest is what the reference holds after the prefix.
//
//   - As written: "/" ends the component's name, and the name has its "~1" and
//     "~0" escapes undone. [cutWritten] makes that cut.
//   - Decoded: the reference is percent-decoded first, so "%2F" ends the name as
//     "/" does, and the name is decoded as well. [cutDecoded] makes that cut.
//   - As one name: the whole of rest is the name, which is how generators that
//     do not escape a "/" inside a name write a reference to it
//     ("#/definitions/pkg/store.Pet").
//
// Where a cut leaves a rest of the pointer, the reference leads into the
// component the name before it denotes, which is a use of that component. For
// stubbing and pruning, what the component holds below is not followed and the
// rest of the pointer is not read, so a pointer [pathutil.ResolvePointer]
// refuses for what comes after the name still counts as leading into the
// component. A rename has to write the reference again, so it follows the rest
// of the pointer inside the schema (see [rewrittenRef]).
//
// A reference that percent-encodes any of its prefix has no reading as written
// that leads to a component: as written its prefix names no member of the
// document, so [pathutil.ResolvePointer] finds one only by decoding it.
//
// Only these readings are tried, so reading a reference stays linear in its
// length, which the document's author chooses.

// cutWritten splits rest at its first "/" into a name token and the rest of the
// pointer, which keeps its separator. A rest with no "/" is all name.
func cutWritten(rest string) (first, deeper string) {
	if i := strings.IndexByte(rest, '/'); i >= 0 {
		return rest[:i], rest[i:]
	}
	return rest, ""
}

// cutDecoded splits rest at its first separator, a "/" or the percent-encoded
// form of one, into a name token and the rest of the pointer, which keeps its
// separator as written. A rest with no separator is all name.
//
// The "~1" of RFC 6901 is a "/" inside a name and separates nothing.
func cutDecoded(rest string) (first, deeper string) {
	for from := 0; ; {
		i := strings.IndexAny(rest[from:], "/%")
		if i < 0 {
			return rest, ""
		}
		i += from
		if rest[i] == '/' || (i+2 < len(rest) && rest[i+1] == '2' && (rest[i+2] == 'F' || rest[i+2] == 'f')) {
			return rest[:i], rest[i:]
		}
		from = i + 1
	}
}

// holdsRefTarget reports whether entries holds the component a reference leads
// to or into, under any of the three readings: stubbing asks it of the
// document's components of one kind before it calls a reference missing. rest is
// what the reference holds after its prefix, and raw says it writes that prefix
// as it is spelled, without which only the decoded names count.
//
// A pointer into an entry that is there counts as found whether or not it
// resolves, since an empty stub cannot supply what an existing component lacks.
// An entry written with no value is one the document does not hold, so a
// reference to it is still missing ([missingComponentNames] makes an exception
// for one under a name no component may have).
func holdsRefTarget[V any](entries map[string]*V, rest string, raw bool) bool {
	if raw {
		if entries[pathutil.UnescapeRefToken(rest)] != nil {
			return true
		}
		if first, deeper := cutWritten(rest); deeper != "" && entries[pathutil.UnescapeRefToken(first)] != nil {
			return true
		}
		if !strings.Contains(rest, "%") {
			// With nothing to decode, the decoded names are the ones just tried.
			return false
		}
	}
	if entries[pathutil.DecodeRefToken(rest)] != nil {
		return true
	}
	first, deeper := cutDecoded(rest)
	return deeper != "" && entries[pathutil.DecodeRefToken(first)] != nil
}

// stubName returns the name a stub is added under for a missing reference. rest
// is what the reference holds after prefix.
//
// A reference that writes its prefix as it is spelled names the entry with only
// the RFC 6901 escapes undone, which is the reading [pathutil.ResolvePointer]
// tries first. One that percent-encodes its prefix is read decoded as a whole,
// so its name is decoded too.
func stubName(ref, prefix, rest string) string {
	if strings.HasPrefix(ref, prefix) {
		return pathutil.UnescapeRefToken(rest)
	}
	return pathutil.DecodeRefToken(rest)
}
