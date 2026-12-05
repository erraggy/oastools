// ref_deep_targets.go reads, during a conversion, what a deep $ref names. A
// request body, and a body or formData parameter, changes what holds it, so a
// $ref to one has to be converted as what it names rather than written again.

package converter

import (
	"strconv"

	"github.com/erraggy/oastools/parser"
)

// deepTargets holds, under each mark key, the operation request body or path
// parameter a deep $ref names.
type deepTargets struct {
	moved  *movedRefs
	params map[string]*parser.Parameter
	bodies map[string]*parser.RequestBody
}

// markOf returns the mark key of the target a placeholder stands for, or "" for
// any other $ref.
func (m *movedRefs) markOf(ref string) string {
	if !m.standsIn(ref) {
		return ""
	}
	return m.markPrefix + strconv.Itoa(m.targets[m.placeholders[ref]])
}

// index records the marked parameters and request bodies of the path items.
func (d *deepTargets) index(items map[string]*parser.PathItem, version parser.OASVersion) {
	params := func(list []*parser.Parameter) {
		for _, param := range list {
			if param == nil {
				continue
			}
			for key := range param.Extra {
				if _, mark := d.moved.marks[key]; mark {
					d.params[key] = param
				}
			}
		}
	}
	for _, item := range items {
		if item == nil {
			continue
		}
		params(item.Parameters)
		for _, op := range parser.GetOperations(item, version) {
			if op == nil {
				continue
			}
			params(op.Parameters)
			if op.RequestBody == nil {
				continue
			}
			for key := range op.RequestBody.Extra {
				if _, mark := d.moved.marks[key]; mark {
					d.bodies[key] = op.RequestBody
				}
			}
		}
	}
}

func newDeepTargets(moved *movedRefs) *deepTargets {
	return &deepTargets{
		moved:  moved,
		params: make(map[string]*parser.Parameter),
		bodies: make(map[string]*parser.RequestBody),
	}
}

// param returns the parameter ref stands for, or nil.
func (d *deepTargets) param(ref string) *parser.Parameter {
	if d == nil {
		return nil
	}
	return d.params[d.moved.markOf(ref)]
}

// body returns the request body ref stands for, or nil.
func (d *deepTargets) body(ref string) *parser.RequestBody {
	if d == nil {
		return nil
	}
	return d.bodies[d.moved.markOf(ref)]
}
