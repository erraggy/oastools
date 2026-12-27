package stringutil

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/erraggy/oastools/internal/maputil"
)

// renderLimit is the number of bytes [RenderValue], [CutText] and [JoinCut] take
// from what they are given. A longer one is cut there and followed by what it is
// in all, so that a value a document repeats by alias costs no more to name in a
// message than a short one.
const renderLimit = 200

// RenderValue writes a value a document holds as the document would: a string
// quoted, null as null, a list in brackets. A long one is cut, without the whole
// being written first:
//
//	["string","integer","strin... (cut from a list of 5000)
func RenderValue(v any) string {
	text, _ := Render(v)
	return text
}

// Render returns what [RenderValue] does, and whether that is the whole value.
func Render(v any) (text string, whole bool) {
	var r renderer
	r.value(v)
	if !r.cut {
		return r.text.String(), true
	}
	return cutEncoded(r.text.String()) + "... (cut from " + sizeOf(v) + ")", false
}

// CutText returns s, or where it is long its start and its length.
func CutText(s string) string {
	if len(s) <= renderLimit {
		return s
	}
	return fmt.Sprintf("%s... (cut from %d bytes)", cutAt(s), len(s))
}

// JoinCut joins names with ", ". Where that is long it returns the start of it
// and the number of names.
func JoinCut(names []string) string {
	var text strings.Builder
	for i, name := range names {
		if i > 0 {
			text.WriteString(", ")
		}
		text.WriteString(name[:min(len(name), renderLimit+1)])
		if text.Len() > renderLimit {
			return fmt.Sprintf("%s... (cut from a list of %d)", cutAt(text.String()), len(names))
		}
	}
	return text.String()
}

// cutAt returns the first renderLimit bytes of s, less any part of a character
// at their end.
func cutAt(s string) string {
	if len(s) <= renderLimit {
		return s
	}
	end := renderLimit
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end]
}

// cutEncoded returns the first renderLimit bytes of s, which is JSON text, less
// any part of a character or of an escape at their end.
func cutEncoded(s string) string {
	end := 0
	for end < len(s) {
		size := 1
		switch {
		case strings.HasPrefix(s[end:], `\u`):
			size = len(`\u0000`)
		case s[end] == '\\':
			size = len(`\n`)
		case s[end] >= utf8.RuneSelf:
			_, size = utf8.DecodeRuneInString(s[end:])
		}
		if end+size > renderLimit {
			return s[:end]
		}
		end += size
	}
	return s
}

// sizeOf says what v is and how long.
func sizeOf(v any) string {
	switch v := v.(type) {
	case string:
		return fmt.Sprintf("a string of %d bytes", len(v))
	case []any:
		return fmt.Sprintf("a list of %d", len(v))
	case []string:
		return fmt.Sprintf("a list of %d", len(v))
	case map[string]any:
		return fmt.Sprintf("an object of %d keys", len(v))
	}
	return "a longer value"
}

// renderer writes a value until its text passes renderLimit, and then sets cut
// and writes no more.
type renderer struct {
	text strings.Builder
	cut  bool
}

func (r *renderer) write(s string) {
	if r.cut {
		return
	}
	r.text.WriteString(s)
	r.cut = r.text.Len() > renderLimit
}

func (r *renderer) value(v any) {
	switch v := v.(type) {
	case string:
		// The quoted form of a string is no shorter than the string.
		r.write(encodeJSON(v[:min(len(v), renderLimit+1)]))
	case []any:
		renderList(r, v)
	case []string:
		renderList(r, v)
	case map[string]any:
		r.object(v)
	default:
		r.write(encodeJSON(v))
	}
}

func renderList[T any](r *renderer, list []T) {
	r.write("[")
	for i, item := range list {
		if r.cut {
			return
		}
		if i > 0 {
			r.write(",")
		}
		r.value(item)
	}
	r.write("]")
}

// object writes the entries of m sorted by key. Of an m with too many to fit it
// writes none, since finding the first would read every key.
func (r *renderer) object(m map[string]any) {
	r.write("{")
	if len(m) > renderLimit {
		r.cut = true
		return
	}
	for i, key := range maputil.SortedKeys(m) {
		if r.cut {
			return
		}
		if i > 0 {
			r.write(",")
		}
		r.value(key)
		r.write(":")
		r.value(m[key])
	}
	r.write("}")
}

func encodeJSON(v any) string {
	var text strings.Builder
	enc := json.NewEncoder(&text)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return fmt.Sprint(v)
	}
	return strings.TrimSuffix(text.String(), "\n")
}
