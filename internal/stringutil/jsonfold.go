package stringutil

import (
	"unicode"
	"unicode/utf8"
)

// FoldJSONName returns name as encoding/json folds an object key to match it
// with a struct field: two keys name the same field exactly when their folded
// forms are equal. It is encoding/json's own rule, so that code deciding which
// keys a struct decode placed in a field agrees with the decode.
func FoldJSONName(name []byte) string {
	folded := make([]byte, 0, len(name))
	for i := 0; i < len(name); {
		if c := name[i]; c < utf8.RuneSelf {
			if 'a' <= c && c <= 'z' {
				c -= 'a' - 'A'
			}
			folded = append(folded, c)
			i++
			continue
		}
		r, n := utf8.DecodeRune(name[i:])
		i += n
		folded = utf8.AppendRune(folded, foldRune(r))
	}
	return string(folded)
}

// foldRune returns the smallest rune that differs from r in case alone.
func foldRune(r rune) rune {
	for {
		next := unicode.SimpleFold(r)
		if next <= r {
			return next
		}
		r = next
	}
}
