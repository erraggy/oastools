package pathutil

import (
	"net/url"
	"strconv"
	"strings"
)

// IsLocalPointerRef reports whether ref is a fragment-only reference whose
// fragment is a JSON Pointer into the current document: "#", "#/...", or the
// spelling of those with the separators percent-encoded ("#%2F...").
//
// A fragment that is not a pointer ("#anchor", a JSON Schema plain-name
// fragment) and a reference that names another document are not local pointers,
// so a caller that checks pointers leaves them to whoever owns that syntax.
func IsLocalPointerRef(ref string) bool {
	if ref == "#" {
		return true
	}
	_, ok := CutRefPrefix(ref, "#/")
	return ok
}

// ResolvePointer follows the JSON Pointer a local reference denotes through a
// decoded document (the maps and slices encoding/json or a YAML decoder
// produce) and returns the value it lands on.
//
// RFC 6901 section 6 carries a pointer in a URI fragment percent-encoded, so a
// reference is read two ways and the first that leads to a value wins. The
// fragment as written comes first, because a member may genuinely be named
// "Foo%20Bar" and decoding would stop it matching itself (see [DecodeRefToken]).
// The percent-decoded fragment comes second, which covers an encoded name
// ("P%65t") and encoded separators ("#%2Fcomponents%2F..."). Each token then
// has its "~1" and "~0" escapes reversed, and a "~" that begins neither is not a pointer.
//
// A pointer that leads nowhere reports false, whatever its spelling. An array
// index is the RFC's own form (digits, no sign, no leading zero).
func ResolvePointer(root any, ref string) (any, bool) {
	target, _, ok := ResolvePointerSpelling(root, ref)
	return target, ok
}

// ResolvePointerSpelling is [ResolvePointer] that also returns the spelling that
// led to the value: the pointer, with no "#", as written or percent-decoded.
func ResolvePointerSpelling(root any, ref string) (target any, pointer string, ok bool) {
	if ref == "#" {
		return root, "", true
	}
	if !IsLocalPointerRef(ref) {
		return nil, "", false
	}
	fragment := ref[1:]
	if rest, ok := strings.CutPrefix(fragment, "/"); ok {
		if target, found := walkPointer(root, rest); found {
			return target, fragment, true
		}
	}
	if !strings.Contains(fragment, "%") {
		return nil, "", false
	}
	decoded, err := url.PathUnescape(fragment)
	if err != nil {
		return nil, "", false
	}
	// IsLocalPointerRef guarantees the decoded fragment opens with "/".
	target, ok = walkPointer(root, strings.TrimPrefix(decoded, "/"))
	return target, decoded, ok
}

// walkPointer follows the "/"-separated tokens in path, with no leading slash.
func walkPointer(current any, path string) (any, bool) {
	for {
		token, rest, more := strings.Cut(path, "/")
		if !ValidTildes(token) {
			return nil, false
		}
		token = UnescapeRefToken(token)
		switch node := current.(type) {
		case map[string]any:
			next, ok := node[token]
			if !ok {
				return nil, false
			}
			current = next
		case []any:
			index, ok := ArrayIndex(token)
			if !ok || index >= len(node) {
				return nil, false
			}
			current = node[index]
		default:
			return nil, false
		}
		if !more {
			return current, true
		}
		path = rest
	}
}

// ArrayIndex reads a pointer token as an array index in the form RFC 6901
// gives it: digits, with no sign and no leading zero.
func ArrayIndex(token string) (int, bool) {
	if token == "" || (len(token) > 1 && token[0] == '0') {
		return 0, false
	}
	for i := 0; i < len(token); i++ {
		if token[i] < '0' || token[i] > '9' {
			return 0, false
		}
	}
	index, err := strconv.Atoi(token)
	return index, err == nil
}

// ValidTildes reports whether every "~" in token begins "~0" or "~1", the only
// escapes RFC 6901 defines.
func ValidTildes(token string) bool {
	for i := 0; i < len(token); i++ {
		if token[i] != '~' {
			continue
		}
		if i+1 >= len(token) || (token[i+1] != '0' && token[i+1] != '1') {
			return false
		}
		i++
	}
	return true
}
