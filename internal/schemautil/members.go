package schemautil

import (
	"slices"

	"github.com/erraggy/oastools/parser"
)

// Members returns the schemas of a composition list (allOf, anyOf, oneOf),
// without the nil entries a null leaves. A nil entry is no schema: it must not
// count as a member, nor match a value. The list itself is returned when it has
// none, so the usual case allocates nothing.
func Members(list []*parser.Schema) []*parser.Schema {
	first := slices.Index(list, nil)
	if first < 0 {
		return list
	}
	members := slices.Clone(list[:first])
	for _, s := range list[first+1:] {
		if s != nil {
			members = append(members, s)
		}
	}
	return members
}
