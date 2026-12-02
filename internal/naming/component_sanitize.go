package naming

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// FoldToASCII rewrites accented letters as their base letter, so "Pét" becomes
// "Pet" rather than "P_t".
//
// It decomposes each rune into a base plus its combining marks, drops the marks,
// and recomposes. That covers the Latin-alphabet names code generators actually
// produce; a script with no ASCII base form, such as "宠物", is returned
// unchanged and the caller's sanitizer replaces it.
//
// The transformer is built per call because it carries state and callers may run
// concurrently. The ASCII fast path keeps that off the common route.
func FoldToASCII(name string) string {
	if isASCII(name) {
		return name
	}
	folded, _, err := transform.String(
		transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC), name)
	if err != nil {
		return name
	}
	return folded
}

func isASCII(name string) bool {
	for i := range len(name) {
		if name[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// SanitizeComponentName reduces name to one that satisfies
// [ComponentNamePattern]: accents are folded, every other disallowed rune
// becomes "_", runs of "_" collapse and the ends are trimmed. "*Pet" becomes
// "Pet" and "map[string]interface {}" becomes "map_string_interface".
//
// The result is empty when nothing of name survives (a name made only of
// punctuation, or of a script with no ASCII form). Two different names can
// sanitize to the same result, so a caller that renames must resolve the
// collision itself.
func SanitizeComponentName(name string) string {
	name = FoldToASCII(name)

	var b strings.Builder
	b.Grow(len(name))
	for _, r := range name {
		if !IsComponentNameChar(r) {
			r = '_'
		}
		// Collapse a run of underscores as it is written.
		if r == '_' && b.Len() > 0 && strings.HasSuffix(b.String(), "_") {
			continue
		}
		b.WriteRune(r)
	}
	return strings.Trim(b.String(), "_")
}
