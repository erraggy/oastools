package fixer

import (
	"maps"
	"reflect"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/httputil"
	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/parser"
)

// path_items.go is the one walk over the path items of a document, for a fix
// that applies to every operation wherever it is declared. A fix that ranges
// doc.Paths alone leaves the same fault under a webhook, a reusable path item
// and a callback, where the validator reports it.

// pathItemPlace is one place of a document that holds a path item.
type pathItemPlace struct {
	// name is the key that holds the path item: a path, the name of a webhook or
	// of a reusable path item, or the runtime expression of a callback.
	name string
	// under is the path of what holds the path item.
	under docpath.Route
	item  *parser.PathItem
	// holder is the map that holds the path item under name, and nil for a
	// callback, whose path items are each visited at one place only.
	holder map[string]*parser.PathItem
}

// route is the path of the path item. It is made when asked for, since most
// places need no fix and a step that is kept costs an allocation.
func (p pathItemPlace) route() docpath.Route { return p.under.Key(p.name) }

// pathItemMap is a map of path items a document holds, and its path.
type pathItemMap struct {
	path  string
	items map[string]*parser.PathItem
}

// callbackMap is a map of callbacks, held by the object at route under field.
type callbackMap struct {
	route     docpath.Route
	field     string
	callbacks map[string]*parser.Callback
}

// pathItemWalk visits every path item of a document in an order that is the
// same on every run: those of each map in turn, in key order, and then those of
// the callbacks. Callbacks come last so that of two operations that share an
// operationId the one a client calls keeps it, and not one the client serves.
type pathItemWalk struct {
	maps       []pathItemMap
	components map[string]*parser.Callback
	version    parser.OASVersion
}

// pathItemsOAS2 is the walk of an OAS 2.0 document, which has no other place for
// a path item than paths.
func pathItemsOAS2(doc *parser.OAS2Document) pathItemWalk {
	return pathItemWalk{maps: []pathItemMap{{"paths", doc.Paths}}, version: parser.OASVersion20}
}

// pathItemsOAS3 is the walk of an OAS 3.x document. Webhooks are left out below
// OAS 3.1, where the field itself is the fault and what it holds means nothing.
// components.pathItems, which 3.1 adds too, is not: below 3.1 the validator says
// nothing of the field and still reports both of these faults in it. It passes
// over the parameters of an operation there, which the walk reaches all the same.
//
// A document built in Go can use one map in two of these places, and the walk
// lets a fix put another path item at one of them, so the later place is given
// a map of its own first.
func pathItemsOAS3(doc *parser.OAS3Document) pathItemWalk {
	walk := pathItemWalk{maps: []pathItemMap{{"paths", doc.Paths}}, version: doc.OASVersion}
	if sameMap(doc.Webhooks, doc.Paths) {
		doc.Webhooks = maps.Clone(doc.Webhooks)
	}
	if doc.OASVersion >= parser.OASVersion310 {
		walk.maps = append(walk.maps, pathItemMap{"webhooks", doc.Webhooks})
	}
	if comp := doc.Components; comp != nil {
		if sameMap(comp.PathItems, doc.Paths) || sameMap(comp.PathItems, doc.Webhooks) {
			comp.PathItems = maps.Clone(comp.PathItems)
		}
		walk.maps = append(walk.maps, pathItemMap{"components.pathItems", comp.PathItems})
		walk.components = comp.Callbacks
	}
	return walk
}

// sameMap reports whether a and b are one map, and not two that are equal.
func sameMap(a, b map[string]*parser.PathItem) bool {
	return a != nil && reflect.ValueOf(a).UnsafePointer() == reflect.ValueOf(b).UnsafePointer()
}

// each calls visit for every path item until it answers false. A path item in a
// callback is visited once however many callbacks hold it, and not at all where
// one of the maps holds it, which only a document built in Go can do: one
// reached again through its own callback would otherwise never end.
func (w pathItemWalk) each(visit func(pathItemPlace) bool) {
	var pending []callbackMap
	for _, m := range w.maps {
		if len(m.items) == 0 {
			continue
		}
		under := docpath.RouteOf(m.path)
		for _, name := range maputil.SortedKeys(m.items) {
			item := m.items[name]
			if item == nil {
				continue
			}
			place := pathItemPlace{name: name, under: under, item: item, holder: m.items}
			if !visit(place) {
				return
			}
			pending = w.appendCallbacks(pending, place)
		}
	}
	if len(w.components) > 0 {
		pending = append(pending, callbackMap{field: "components.callbacks", callbacks: w.components})
	}
	if len(pending) == 0 {
		return
	}

	visited := make(map[*parser.PathItem]bool)
	for _, m := range w.maps {
		for _, item := range m.items {
			visited[item] = true
		}
	}
	// The list grows by the callbacks of the operations in a callback.
	for i := 0; i < len(pending); i++ {
		held := pending[i]
		for _, name := range maputil.SortedKeys(held.callbacks) {
			callback := held.callbacks[name]
			if callback == nil {
				continue
			}
			under := held.route.Child(held.field, name)
			for _, expression := range maputil.SortedKeys(*callback) {
				item := (*callback)[expression]
				if item == nil || visited[item] || httputil.IsExtensionKey(expression) {
					continue
				}
				visited[item] = true
				place := pathItemPlace{name: expression, under: under, item: item}
				if !visit(place) {
					return
				}
				pending = w.appendCallbacks(pending, place)
			}
		}
	}
}

// appendCallbacks adds the callbacks of each operation of a path item to pending.
func (w pathItemWalk) appendCallbacks(pending []callbackMap, place pathItemPlace) []callbackMap {
	if w.version == parser.OASVersion20 || !holdsCallbacks(place.item) {
		return pending // OAS 2.0 has no Callback Object
	}
	operations := parser.GetOperations(place.item, w.version)
	route := place.route()
	for _, method := range maputil.SortedKeys(operations) {
		if op := operations[method]; op != nil && len(op.Callbacks) > 0 {
			at := docpath.OperationAt(route, place.item.AdditionalOperations, method, op)
			pending = append(pending, callbackMap{route: at, field: "callbacks", callbacks: op.Callbacks})
		}
	}
	return pending
}

// holdsCallbacks reports whether an operation of a path item has callbacks, one
// the version does not define included. Few do, and reading the fields costs no
// map of operations for a path item with none.
func holdsCallbacks(item *parser.PathItem) bool {
	for _, op := range [...]*parser.Operation{
		item.Get, item.Put, item.Post, item.Delete, item.Options, item.Head, item.Patch, item.Trace, item.Query,
	} {
		if op != nil && len(op.Callbacks) > 0 {
			return true
		}
	}
	for _, op := range item.AdditionalOperations {
		if op != nil && len(op.Callbacks) > 0 {
			return true
		}
	}
	return false
}
