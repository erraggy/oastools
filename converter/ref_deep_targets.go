// ref_deep_targets.go reads, during a conversion, what a deep $ref names. A
// request body, and a body or formData parameter, changes what holds it, so a
// $ref to one has to be converted as what it names rather than written again.

package converter

import (
	"slices"
	"strconv"

	"github.com/erraggy/oastools/parser"
)

// deepTargets holds, under each mark key, the path item, parameter or request
// body a deep $ref names.
type deepTargets struct {
	moved  *movedRefs
	params map[string]*parser.Parameter
	bodies map[string]*parser.RequestBody
	items  map[string]heldPathItem
	// dropped holds each parameter of params, and whether it is written where the
	// output has no place for it, so that a reference to it is converted in the
	// reference's own place.
	dropped map[*parser.Parameter]bool
	// seen holds the path items indexed, which one built in Go may share.
	seen map[*parser.PathItem]bool
	// ends remembers where each run of deep request body references ends.
	ends chainEnds[parser.RequestBody]
}

// heldPathItem is a path item a deep $ref names, and whether it is written
// where the output has no place for it.
type heldPathItem struct {
	item    *parser.PathItem
	dropped bool
}

// markOf returns the mark key of the target a placeholder stands for, or "" for
// any other $ref.
func (m *movedRefs) markOf(ref string) string {
	if !m.standsIn(ref) {
		return ""
	}
	return m.markPrefix + strconv.Itoa(m.targets[m.placeholders[ref]])
}

// index records the marked path items, their parameters and request bodies, and
// those of the callbacks under their operations. dropped says the conversion does not
// keep what it is given; it never keeps a callback written for OAS 2.0.
func (d *deepTargets) index(items map[string]*parser.PathItem, version parser.OASVersion, dropped bool) {
	for _, item := range items {
		d.indexItem(item, version, dropped)
	}
}

func (d *deepTargets) indexItem(item *parser.PathItem, version parser.OASVersion, dropped bool) {
	if item == nil || d.seen[item] {
		return
	}
	d.seen[item] = true
	for key := range item.Extra {
		if _, mark := d.moved.marks[key]; mark {
			d.items[key] = heldPathItem{item, dropped}
		}
	}
	operations := parser.GetOperations(item, version)
	// OAS 2.0 has fewer operations than OAS 3.x, and drops the others whole.
	kept := func(op *parser.Operation) bool {
		return slices.ContainsFunc(standardHTTPMethods, func(m httpMethod) bool { return m.getter(item) == op })
	}
	d.indexParams(item.Parameters, dropped)
	for _, op := range operations {
		if op == nil {
			continue
		}
		lost := dropped || !kept(op)
		d.indexParams(op.Parameters, lost)
		if body := op.RequestBody; body != nil {
			for key := range body.Extra {
				if _, mark := d.moved.marks[key]; mark {
					d.bodies[key] = body
				}
			}
		}
		for _, callback := range op.Callbacks {
			d.indexCallback(callback, version)
		}
	}
}

func (d *deepTargets) indexCallback(callback *parser.Callback, version parser.OASVersion) {
	if callback == nil {
		return
	}
	for _, item := range *callback {
		d.indexItem(item, version, true)
	}
}

func (d *deepTargets) indexParams(list []*parser.Parameter, dropped bool) {
	for _, param := range list {
		if param == nil {
			continue
		}
		for key := range param.Extra {
			if _, mark := d.moved.marks[key]; mark {
				d.params[key] = param
				d.dropped[param] = dropped
			}
		}
	}
}

// isDropped reports whether param is written where the output keeps nothing.
func (d *deepTargets) isDropped(param *parser.Parameter) bool {
	return d != nil && d.dropped[param]
}

func newDeepTargets(moved *movedRefs) *deepTargets {
	return &deepTargets{
		moved:   moved,
		params:  make(map[string]*parser.Parameter),
		bodies:  make(map[string]*parser.RequestBody),
		items:   make(map[string]heldPathItem),
		dropped: make(map[*parser.Parameter]bool),
		seen:    make(map[*parser.PathItem]bool),
		ends:    chainEnds[parser.RequestBody]{},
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

// pathItem returns the path item ref stands for, or none.
func (d *deepTargets) pathItem(ref string) heldPathItem {
	if d == nil {
		return heldPathItem{}
	}
	return d.items[d.moved.markOf(ref)]
}

// holds reports whether param is one a deep $ref names.
func (d *deepTargets) holds(param *parser.Parameter) bool {
	if d == nil {
		return false
	}
	_, held := d.dropped[param]
	return held
}

// followBodies follows the deep $refs starting at body. The end holds the body
// they reach, or the first $ref that is not one of them as unfollowed, or
// neither where they only name one another.
func (d *deepTargets) followBodies(body *parser.RequestBody) chainEnd[parser.RequestBody] {
	return d.ends.follow(body, requestBodyLink, func(ref string) (*parser.RequestBody, bool) {
		target := d.body(ref)
		return target, target != nil
	})
}
