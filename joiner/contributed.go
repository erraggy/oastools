package joiner

import (
	"reflect"
	"strings"

	"github.com/erraggy/oastools/parser"
)

// contributed returns the part of joined that the document at docIndex
// contributed: the entries of paths, webhooks and each map of components whose
// recorded origin is that document, under the names joined holds them by. It
// shares the entries, copies nothing deep, and is only read, never written
// out. A path in it is a path in the joined document, not in the source.
func (r *JoinResult) contributed(joined *parser.OAS3Document, docIndex int) *parser.OAS3Document {
	view := &parser.OAS3Document{
		OpenAPI:    joined.OpenAPI,
		OASVersion: joined.OASVersion,
		Paths:      contributedEntries(r.origins, joined.Paths, sectionPaths, docIndex),
		Webhooks:   contributedEntries(r.origins, joined.Webhooks, sectionWebhooks, docIndex),
	}
	if joined.Components == nil {
		return view
	}
	view.Components = &parser.Components{}
	from := reflect.ValueOf(joined.Components).Elem()
	to := reflect.ValueOf(view.Components).Elem()
	for i := range from.NumField() {
		entries := from.Field(i)
		if entries.Kind() != reflect.Map || entries.Len() == 0 {
			continue
		}
		section := componentsSection(from.Type().Field(i))
		var kept reflect.Value
		iter := entries.MapRange()
		for iter.Next() {
			origin, ok := r.origins[originKey{section, iter.Key().String()}]
			if !ok || origin.docIndex != docIndex {
				continue
			}
			if !kept.IsValid() {
				kept = reflect.MakeMap(entries.Type())
			}
			kept.SetMapIndex(iter.Key(), iter.Value())
		}
		if kept.IsValid() {
			to.Field(i).Set(kept)
		}
	}
	return view
}

// contributedEntries returns the entries of m, a map in section, whose
// recorded origin is the document at docIndex, or nil when there are none.
func contributedEntries[M ~map[string]V, V any](origins map[originKey]schemaOrigin, m M, section string, docIndex int) M {
	var kept M
	for name, entry := range m {
		if origin, ok := origins[originKey{section, name}]; ok && origin.docIndex == docIndex {
			if kept == nil {
				kept = make(M)
			}
			kept[name] = entry
		}
	}
	return kept
}

// componentsSection returns the section a merge records the origin of an
// entry of field, a map of parser.Components, under: "components." and the
// field's JSON name. CallbackRefs holds the Reference Objects of
// components.callbacks, and Extra the extensions on components.
func componentsSection(field reflect.StructField) string {
	switch field.Name {
	case "CallbackRefs":
		return "components.callbacks"
	case "Extra":
		return sectionComponentsExtensions
	}
	name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
	return "components." + name
}
