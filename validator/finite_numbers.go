// finite_numbers.go reports a number the document writes that JSON cannot hold.

package validator

import (
	"cmp"
	"fmt"
	"maps"
	"reflect"
	"slices"

	"github.com/erraggy/oastools/internal/docpath"
)

// numbersSpecRef is where RFC 8259 says that infinity and NaN are not permitted.
const numbersSpecRef = "https://www.rfc-editor.org/rfc/rfc8259#section-6"

// validateNumbersAreFinite reports each `.inf`, `-.inf` and `.nan` in data, the
// document as it was read. YAML has these and JSON does not, and a document has to
// have a form in both. It reads the map and not the typed document, since a number
// can stand in any value an author chooses, such as an example or an extension.
//
// A document without one, which is nearly all of them, is read once and no path is
// made for it.
func (v *Validator) validateNumbersAreFinite(data map[string]any, result *ValidationResult) {
	if (heldValues{}).anyNonFinite(data) {
		v.reportNonFinite(data, docpath.Route{}, heldValues{}, result)
	}
}

// heldValues are the maps and lists already read. Resolving references puts one
// value at every place that names it, so reading it again at each could take far
// longer than the document is large.
type heldValues map[heldValue]struct{}

type heldValue struct {
	at  uintptr
	len int
}

// enter records val, a map or a list, and reports whether it is still to be read.
func (h heldValues) enter(val any) bool {
	held := reflect.ValueOf(val)
	if held.Len() == 0 {
		return false
	}
	id := heldValue{held.Pointer(), held.Len()}
	if _, ok := h[id]; ok {
		return false
	}
	h[id] = struct{}{}
	return true
}

// anyNonFinite reports whether val is, or holds, a number that is not finite.
func (h heldValues) anyNonFinite(val any) bool {
	switch val := val.(type) {
	case map[string]any:
		if h.enter(val) {
			for _, entry := range val {
				if h.anyNonFinite(entry) {
					return true
				}
			}
		}
	case map[any]any:
		if h.enter(val) {
			for _, entry := range val {
				if h.anyNonFinite(entry) {
					return true
				}
			}
		}
	case []any:
		return h.enter(val) && slices.ContainsFunc(val, h.anyNonFinite)
	default:
		return isNonFiniteFloat(val)
	}
	return false
}

// reportNonFinite reports the numbers under val, which is at path. A value many
// places hold is reported at the first of them, in the order of the keys, so that
// each run names the same one. What the parser already reported as no value of its
// field is not reported again.
func (v *Validator) reportNonFinite(val any, path docpath.Route, held heldValues, result *ValidationResult) {
	switch val := val.(type) {
	case map[string]any:
		if held.enter(val) {
			for _, key := range slices.Sorted(maps.Keys(val)) {
				v.reportNonFinite(val[key], path.Key(key), held, result)
			}
		}
	case map[any]any:
		if held.enter(val) {
			for _, entry := range sortedEntries(val) {
				v.reportNonFinite(entry.value, path.Key(entry.name), held, result)
			}
		}
	case []any:
		if held.enter(val) {
			for i := range val {
				v.reportNonFinite(val[i], path.Index(i), held, result)
			}
		}
	default:
		if isNonFiniteFloat(val) && !v.hasTypeFault(path) {
			v.addError(result, path,
				fmt.Sprintf("The number %s has no JSON form, so a document cannot hold it", nonFiniteText(val)),
				withSpecRef(numbersSpecRef),
				// As text: a result holding the number itself could not be
				// written as JSON either.
				withValue(nonFiniteText(val)),
			)
		}
	}
}

// keyedEntry is an entry of a map whose keys are not all strings.
type keyedEntry struct {
	name  string // the key as text, which another key can share: 1 and "1"
	kind  string // the Go type of the key, which tells those apart
	value any
}

// sortedEntries returns every entry of m, in an order that does not change.
func sortedEntries(m map[any]any) []keyedEntry {
	entries := make([]keyedEntry, 0, len(m))
	for key, value := range m {
		entries = append(entries, keyedEntry{fmt.Sprint(key), fmt.Sprintf("%T", key), value})
	}
	slices.SortFunc(entries, func(a, b keyedEntry) int {
		return cmp.Or(cmp.Compare(a.name, b.name), cmp.Compare(a.kind, b.kind))
	})
	return entries
}
