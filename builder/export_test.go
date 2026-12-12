package builder

import "reflect"

// name derives the schema name for t, as the builder does for a named struct
// type with no type name function and no conflict.
func (n *schemaNamer) name(t reflect.Type) string {
	return n.nameFor(n.buildContext(t))
}
