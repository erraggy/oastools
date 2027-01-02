package fixer

import "reflect"

// visited holds the objects a walk over a document has been to. A parsed
// document is a tree. One built in Go may hold an object at many places, or
// lead back to it from below, and a walk that goes into each object once ends
// on any of them. Remembering only the objects the walk is inside of would end
// too, but not soon: of objects that all hold each other, it takes every order
// there is to put them in.
//
// It is made by the first object, so that a walk that meets none costs nothing.
type visited map[any]struct{}

// first reports whether object, a pointer, is new to the walk, which has been
// there from then on.
func (v *visited) first(object any) bool {
	if _, seen := (*v)[object]; seen {
		return false
	}
	if *v == nil {
		*v = make(visited)
	}
	(*v)[object] = struct{}{}
	return true
}

// mapAsObject is what stands for m, which is no pointer and cannot be compared,
// in a set of objects.
func mapAsObject[M ~map[K]V, K comparable, V any](m M) any {
	return reflect.ValueOf(m).UnsafePointer()
}
