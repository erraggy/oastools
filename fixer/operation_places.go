package fixer

import (
	"maps"

	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/parser"
)

// operation_places.go says which operations and path items of paths a
// document holds at more than one place. Only a document built in Go holds
// one at two, and a fix that is right for one path only, a parameter for a
// name of its template, must not be written into an object another place
// holds: the other place would be given it too.

// operationPlace is one place of paths that holds an operation.
type operationPlace struct{ path, method string }

// addedParameters is what the missing path parameter fix did to an operation.
type addedParameters struct {
	// before is the list the operation had. Nothing is written into it.
	before []*parser.Parameter
	// added names the parameters it was given, in order.
	added []string
}

// operationPlaces answers for the path items of paths. It reads the document
// when first asked, so a run that adds no parameter does not pay for it.
type operationPlaces struct {
	walk pathItemWalk
	// changed holds each operation the fix added parameters to where it
	// stands. It is read for every operation, and is nil until there is one.
	changed map[*parser.Operation]*addedParameters

	read bool
	// first is the first place of paths that holds each operation, in the
	// order the fix visits them.
	first map[*parser.Operation]operationPlace
	// uses counts the paths that hold each path item.
	uses map[*parser.PathItem]int
	// elsewhere holds the operations and path items that something outside
	// paths holds: a webhook, a reusable path item or a callback.
	elsewhereOperations map[*parser.Operation]bool
	elsewhereItems      map[*parser.PathItem]bool
}

// onlyAt reports whether at is the first place that holds op and nothing
// outside paths holds it, so that a later place finds what is written into it
// here in changed. It readies changed for that. An operation in changed was
// written into at its first place, so at any later one the answer is no.
func (p *operationPlaces) onlyAt(op *parser.Operation, at operationPlace) bool {
	p.readDocument()
	return p.first[op] == at && !p.elsewhereOperations[op]
}

// shared reports whether another place than one path holds the path item.
func (p *operationPlaces) shared(item *parser.PathItem) bool {
	p.readDocument()
	return p.uses[item] > 1 || p.elsewhereItems[item]
}

func (p *operationPlaces) readDocument() {
	if p.read {
		return
	}
	p.read = true
	p.changed = make(map[*parser.Operation]*addedParameters)
	p.first = make(map[*parser.Operation]operationPlace)
	p.uses = make(map[*parser.PathItem]int)
	p.elsewhereOperations = make(map[*parser.Operation]bool)
	p.elsewhereItems = make(map[*parser.PathItem]bool)

	paths := p.walk.maps[0].items
	for _, path := range maputil.SortedKeys(paths) {
		item := paths[path]
		if item == nil {
			continue
		}
		p.uses[item]++
		operations := parser.GetOperations(item, p.walk.version)
		for _, method := range maputil.SortedKeys(operations) {
			if op := operations[method]; op != nil {
				if _, held := p.first[op]; !held {
					p.first[op] = operationPlace{path: path, method: method}
				}
			}
		}
	}

	// Everything else that holds a path item: the other maps, and every
	// callback, those of the operations under paths included. A path item is
	// read once, which is what ends on one that holds itself.
	var pending []*parser.PathItem
	hold := func(item *parser.PathItem) {
		if item != nil && !p.elsewhereItems[item] {
			p.elsewhereItems[item] = true
			pending = append(pending, item)
		}
	}
	for _, m := range p.walk.maps[1:] {
		for _, item := range m.items {
			hold(item)
		}
	}
	// Many operations can hold one map of callbacks, or one callback.
	var been visited
	holdCallbacks := func(callbacks map[string]*parser.Callback) {
		if len(callbacks) == 0 || !been.first(mapAsObject(callbacks)) {
			return
		}
		for _, callback := range callbacks {
			if callback == nil || !been.first(callback) {
				continue
			}
			for _, item := range *callback {
				hold(item)
			}
		}
	}
	holdCallbacks(p.walk.components)
	for _, item := range paths {
		// Few path items have a callback, and the others cost no map of
		// their operations.
		if item != nil && holdsCallbacks(item) {
			for _, op := range parser.GetOperations(item, p.walk.version) {
				if op != nil {
					holdCallbacks(op.Callbacks)
				}
			}
		}
	}
	for len(pending) > 0 {
		item := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		for _, op := range parser.GetOperations(item, p.walk.version) {
			if op != nil {
				p.elsewhereOperations[op] = true
				holdCallbacks(op.Callbacks)
			}
		}
	}
}

// ownMap gives a field of the document a map that nothing else holds, and
// returns it. A document built in Go can use one map at two places, the
// reusable schemas as the properties of a schema or the paths as a callback,
// and a fix that adds, removes or renames an entry of the field means that
// place alone. It is called before the first such write, so a run that makes
// none costs no map.
func ownMap[M ~map[K]V, K comparable, V any](held *M) M {
	*held = maps.Clone(*held)
	return *held
}
