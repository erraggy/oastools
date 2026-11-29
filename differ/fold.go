package differ

import (
	"github.com/erraggy/oastools/internal/httputil"
	"github.com/erraggy/oastools/parser"
)

// foldedEntry is a map entry keyed by its comparison form, remembering the name
// the document wrote so a change still reports it.
type foldedEntry[V any] struct {
	name  string
	value V
}

// foldMap re-keys m by fold(key), so two spellings of one HTTP name or media type
// meet. When two keys of one map fold together the smaller spelling is kept, so
// the result does not depend on map order.
func foldMap[V any](m map[string]V, fold func(string) string) map[string]foldedEntry[V] {
	out := make(map[string]foldedEntry[V], len(m))
	for name, value := range m {
		key := fold(name)
		if prev, dup := out[key]; dup && prev.name <= name {
			continue
		}
		out[key] = foldedEntry[V]{name: name, value: value}
	}
	return out
}

// parameterKey is what two parameters must share to be the same parameter: the
// name and location, with a header's name compared as HTTP compares it.
func parameterKey(p *parser.Parameter) string {
	if p.In == "header" {
		return httputil.HeaderKey(p.Name) + ":" + p.In
	}
	return p.Name + ":" + p.In
}
