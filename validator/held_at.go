package validator

import "github.com/erraggy/oastools/internal/docpath"

// heldAt is the step from an object to what it holds in a field: the value
// itself, an entry of a map or an entry of a list.
//
// A walk that calls itself for what an object holds, from a loop, hands over the
// path of the object and the step apart, to a function that takes the step. A
// step taken in the loop would be allocated for each entry, since the compiler
// finds it handed to an earlier call of the function the loop is in, and so would
// every step above it.
type heldAt struct {
	field, key string
	index      int
	keyed      bool
}

func atField(field string) heldAt            { return heldAt{field: field, index: -1} }
func atKey(field, key string) heldAt         { return heldAt{field: field, key: key, keyed: true} }
func atIndex(field string, index int) heldAt { return heldAt{field: field, index: index} }

// from takes the step. A negative index, which a field that holds one schema and
// not a list of them has, names the field itself.
func (at heldAt) from(path docpath.Route) docpath.Route {
	if at.keyed {
		return path.Child(at.field, at.key)
	}
	return path.At(at.field, at.index)
}
