package joiner

import (
	"reflect"
	"slices"
	"strings"

	"github.com/erraggy/oastools/parser"
)

// viewsWanted returns the position of each document whose contribution to
// the joined document a report reads: the documents whose webhooks the joined
// document does not keep, and the later documents whose dialect differs from
// the joined document's. A position may appear twice.
func (r *JoinResult) viewsWanted() []int {
	wanted := make([]int, 0, len(r.withheldWebhooks)+len(r.dialectChanges))
	for _, ctx := range r.withheldWebhooks {
		wanted = append(wanted, ctx.docIndex)
	}
	for _, change := range r.dialectChanges {
		wanted = append(wanted, change.ctx.docIndex)
	}
	return wanted
}

// contributedViews returns, at the position of each document wanted names,
// the part of joined that document contributed: the entries of paths,
// webhooks and each map of components whose recorded origin is that document,
// under the names joined holds them by. Every other position is nil, and the
// result is nil when wanted is empty. joined is read once, and each entry's
// origin looked up once, whatever the number of documents wanted. The views
// share the entries, copy nothing deep, and are only read, never written out.
// A path in a view is a path in the joined document, not in the source. A
// value a collision handler supplied with ResolutionCustom is recorded under
// the document being merged when the collision arose, the right-hand side,
// so it counts as that document's whatever the handler built it from.
func (r *JoinResult) contributedViews(joined *parser.OAS3Document, wanted []int) []*parser.OAS3Document {
	if len(wanted) == 0 {
		return nil
	}
	views := make([]*parser.OAS3Document, slices.Max(wanted)+1)
	for _, docIndex := range wanted {
		if views[docIndex] != nil {
			continue
		}
		views[docIndex] = &parser.OAS3Document{OpenAPI: joined.OpenAPI, OASVersion: joined.OASVersion}
		if joined.Components != nil {
			views[docIndex].Components = &parser.Components{}
		}
	}
	distribute(r.origins, joined.Paths, sectionPaths, views, func(view *parser.OAS3Document) *parser.Paths {
		return &view.Paths
	})
	distribute(r.origins, joined.Webhooks, sectionWebhooks, views, func(view *parser.OAS3Document) *map[string]*parser.PathItem {
		return &view.Webhooks
	})
	if joined.Components == nil {
		return views
	}
	to := make([]reflect.Value, len(views))
	for i, view := range views {
		if view != nil {
			to[i] = reflect.ValueOf(view.Components).Elem()
		}
	}
	from := reflect.ValueOf(joined.Components).Elem()
	for f := range from.NumField() {
		entries := from.Field(f)
		if entries.Kind() != reflect.Map || entries.Len() == 0 {
			continue
		}
		section := componentsSection(from.Type().Field(f))
		// Reused for every entry, since Key and Value would allocate for each.
		key := reflect.New(entries.Type().Key()).Elem()
		value := reflect.New(entries.Type().Elem()).Elem()
		iter := entries.MapRange()
		for iter.Next() {
			key.SetIterKey(iter)
			origin, ok := r.origins[originKey{section, key.String()}]
			if !ok || origin.docIndex >= len(views) || views[origin.docIndex] == nil {
				continue
			}
			kept := to[origin.docIndex].Field(f)
			if kept.IsNil() {
				kept.Set(reflect.MakeMap(entries.Type()))
			}
			value.SetIterValue(iter)
			kept.SetMapIndex(key, value)
		}
	}
	return views
}

// distribute puts each entry of m, a map in section, into the map field of
// the view of the document its recorded origin names, when that document has
// a view. field returns that map field of a view.
func distribute[M ~map[string]V, V any](origins map[originKey]schemaOrigin, m M, section string, views []*parser.OAS3Document, field func(*parser.OAS3Document) *M) {
	for name, entry := range m {
		origin, ok := origins[originKey{section, name}]
		if !ok || origin.docIndex >= len(views) || views[origin.docIndex] == nil {
			continue
		}
		kept := field(views[origin.docIndex])
		if *kept == nil {
			*kept = make(M)
		}
		(*kept)[name] = entry
	}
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
