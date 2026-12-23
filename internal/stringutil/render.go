package stringutil

import (
	"encoding/json"
	"fmt"
	"strings"
)

// RenderValue writes a value a document holds as the document would: a string
// quoted, null as null, a list in brackets.
func RenderValue(v any) string {
	var text strings.Builder
	enc := json.NewEncoder(&text)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return fmt.Sprint(v)
	}
	return strings.TrimSuffix(text.String(), "\n")
}
