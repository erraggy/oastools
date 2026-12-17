package parser

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"reflect"
	"slices"
	"unsafe"

	"github.com/erraggy/oastools/oaserrors"
)

// resolvePass is the state of one ResolveAllRefs pass.
//
// A pass reads every target as written and changes the document only after
// every replacement has been worked out, so what a $ref becomes never depends on
// the order a map is ranged in. It runs in two steps.
//
// The first step reads each $ref reachable from the document once, resolves it,
// and searches the targets for reference cycles (Tarjan's strongly connected
// components). A target that is on a cycle, or leads to one, is cyclic: what it
// expands to depends on which targets enclose the use, so each use gets its own
// copy. Any other target expands to the same thing wherever it is used, so it is
// resolved once, in place, and every use shares it. Sharing therefore never
// builds a Go pointer cycle.
//
// The second step works out each replacement and counts the values the resolved
// document will hold, against the node and depth limits. The replacements are
// applied only when neither limit was passed, so a limit leaves the document as
// written.
type resolvePass struct {
	r    *RefResolver
	root map[string]any

	// targets holds what each $ref, as written, resolves to; nil when it cannot
	// be resolved.
	targets map[string]map[string]any
	// infos holds what the search found about each target, and info holds the
	// position in infos of each target, by map identity.
	infos []targetInfo
	info  map[unsafe.Pointer]int
	// components is the search's stack, of positions in infos.
	components []int

	// expanding holds the targets being expanded around the current use (the
	// cyclic targets being copied and the links of a chain being followed),
	// innermost last: a $ref to one of them closes a cycle.
	expanding []unsafe.Pointer
	// replacements holds what each $ref the document holds is replaced by.
	replacements []replacement
	// nodes counts the values the resolved document holds, and tooDeep records
	// that it would nest past the depth limit.
	nodes    int64
	tooDeep  bool
	circular bool
}

// targetInfo is what a pass knows about one $ref target.
type targetInfo struct {
	index, low int
	onStack    bool
	// cyclic is set when the target is on a reference cycle or leads to one.
	cyclic bool
	// size and height are how many values the target's expansion holds and how
	// many levels it has below the target. They are kept for a target that is
	// not cyclic.
	size   int64
	height int
	// resolved is set once the target has been resolved in place.
	resolved bool
}

// expansion accumulates the size and height of a target's expansion while the
// search reads it, and whether it reaches a cyclic target.
type expansion struct {
	size   int64
	height int
	cyclic bool
}

// value counts one value at depth.
func (e *expansion) value(depth int) {
	e.size = addCapped(e.size, 1)
	e.height = max(e.height, depth)
}

// replacement is one $ref to replace: the value at key in m, or at index i in a.
type replacement struct {
	m   map[string]any
	a   []any
	key string
	i   int
	val any
}

// addCapped adds two counts, stopping at math.MaxInt64 rather than wrapping,
// since a small document can describe an exponentially large expansion.
func addCapped(a, b int64) int64 {
	if a > math.MaxInt64-b {
		return math.MaxInt64
	}
	return a + b
}

// mapID returns the identity of a map, which a pass uses to recognize a target
// wherever it meets it.
func mapID(m map[string]any) unsafe.Pointer {
	return reflect.ValueOf(m).UnsafePointer()
}

// refOf returns the $ref an object holds, if it holds one as a string.
func refOf(m map[string]any) (string, bool) {
	ref, ok := m[jsonKeyRef].(string)
	return ref, ok
}

// refNode returns v as an object holding a $ref, if it is one.
func refNode(v any) (map[string]any, bool) {
	m, ok := v.(map[string]any)
	if !ok {
		return nil, false
	}
	_, ok = refOf(m)
	return m, ok
}

// lookup resolves ref once per pass. It returns nil for a ref that cannot be
// resolved, having recorded why, and an error only for a limit that stops the
// pass.
func (p *resolvePass) lookup(ref string) (map[string]any, error) {
	if target, seen := p.targets[ref]; seen {
		return target, nil
	}
	var target map[string]any
	resolved, err := p.r.Resolve(p.root, ref)
	switch {
	case err != nil:
		var limit *oaserrors.ResourceLimitError
		if errors.As(err, &limit) {
			// The limit alone: which ref met it first is a matter of order.
			return nil, limit
		}
		p.r.recordRefError(ref, func() error {
			return fmt.Errorf("failed to resolve $ref %s: %w", ref, err)
		})
	default:
		if m, ok := resolved.(map[string]any); ok && m != nil {
			target = m
		} else {
			p.r.recordRefError(ref, func() error {
				return fmt.Errorf("resolved $ref %s is not an object (got %T)", ref, resolved)
			})
		}
	}
	p.targets[ref] = target
	return target, nil
}

// scan reads node, at depth below the target owner, for the search: each $ref
// is an edge from owner to its target. owner is -1 for the document itself.
func (p *resolvePass) scan(node any, depth int, owner int, acc *expansion) error {
	switch v := node.(type) {
	case map[string]any:
		if ref, ok := refOf(v); ok {
			return p.edge(ref, depth, owner, acc)
		}
		acc.value(depth)
		for _, child := range v {
			if err := p.scan(child, depth+1, owner, acc); err != nil {
				return err
			}
		}
	case []any:
		acc.value(depth)
		for _, child := range v {
			if err := p.scan(child, depth+1, owner, acc); err != nil {
				return err
			}
		}
	default:
		acc.value(depth)
	}
	return nil
}

// edge records the $ref ref, met at depth below owner, for the search.
func (p *resolvePass) edge(ref string, depth int, owner int, acc *expansion) error {
	if ref == "#" {
		acc.value(depth)
		return nil
	}
	target, err := p.lookup(ref)
	if err != nil {
		return err
	}
	if target == nil {
		acc.value(depth)
		return nil
	}
	to, seen := p.info[mapID(target)]
	if !seen {
		if to, err = p.analyze(target); err != nil {
			return err
		}
		if owner >= 0 && p.infos[to].onStack {
			p.infos[owner].low = min(p.infos[owner].low, p.infos[to].low)
		}
	} else if owner >= 0 && p.infos[to].onStack {
		p.infos[owner].low = min(p.infos[owner].low, p.infos[to].index)
	}
	switch t := &p.infos[to]; {
	case t.onStack || t.cyclic:
		// A target still on the stack reaches the one being read, so the two are
		// on a cycle.
		acc.cyclic = true
	default:
		acc.size = addCapped(acc.size, t.size)
		acc.height = max(acc.height, depth+1+t.height)
	}
	return nil
}

// analyze reads target and everything it refers to, and returns the position
// in infos of what the search found about it.
func (p *resolvePass) analyze(target map[string]any) (int, error) {
	at := len(p.infos)
	p.infos = append(p.infos, targetInfo{index: at, low: at, onStack: true})
	p.info[mapID(target)] = at
	p.components = append(p.components, at)

	var acc expansion
	if err := p.scan(target, 0, at, &acc); err != nil {
		return 0, err
	}
	info := &p.infos[at]
	if info.low != info.index {
		return at, nil
	}
	// The target is the first of its component to be read, so the component is
	// complete: every target above it on the stack belongs to it.
	first := len(p.components) - 1
	for p.components[first] != at {
		first--
	}
	members := p.components[first:]
	p.components = p.components[:first]
	cyclic := len(members) > 1 || acc.cyclic
	for _, m := range members {
		p.infos[m].onStack = false
		p.infos[m].cyclic = cyclic
	}
	if !cyclic {
		info.size = acc.size
		info.height = acc.height
	}
	return at, nil
}

// infoFor returns what the search found about m, or nil when m is not a
// target. It is called once the search is over, when infos no longer grows.
func (p *resolvePass) infoFor(m map[string]any) *targetInfo {
	if at, ok := p.info[mapID(m)]; ok {
		return &p.infos[at]
	}
	return nil
}

// count adds n values to the resolved document, failing once the node limit is
// passed.
func (p *resolvePass) count(n int64) error {
	p.nodes = addCapped(p.nodes, n)
	if p.nodes > p.r.maxNodes {
		return &oaserrors.ResourceLimitError{
			ResourceType: "resolved_nodes",
			Limit:        p.r.maxNodes,
			// The count stops at the first value past the limit, wherever the
			// walk was, so it reads the same on every run.
			Actual:  p.r.maxNodes + 1,
			Message: "$ref expansion is too large",
		}
	}
	return nil
}

// deep records that a value would sit at depth, noting when that passes the
// depth limit, and reports whether it does.
func (p *resolvePass) deep(depth int) bool {
	if depth > p.r.maxRefDepth {
		p.tooDeep = true
		return true
	}
	return false
}

// resolveInPlace works out the replacements for the $refs within node, a part
// of a document or a target that is not cyclic, which sits at depth in the
// resolved document. counted is false when the caller has already counted what
// node expands to.
func (p *resolvePass) resolveInPlace(node any, depth int, counted bool) error {
	if counted {
		if err := p.count(1); err != nil {
			return err
		}
		if p.deep(depth) {
			return nil
		}
	}
	switch v := node.(type) {
	case map[string]any:
		if info := p.infoFor(v); info != nil && !info.cyclic {
			if info.resolved {
				if counted {
					p.deep(depth + info.height)
					return p.count(info.size - 1)
				}
				return nil
			}
			info.resolved = true
		}
		for k, child := range v {
			if ref, ok := refNode(child); ok {
				val, err := p.replace(ref, depth+1, counted)
				if err != nil {
					return err
				}
				if !sameNode(val, ref) {
					p.replacements = append(p.replacements, replacement{m: v, key: k, val: val})
				}
				continue
			}
			if err := p.resolveInPlace(child, depth+1, counted); err != nil {
				return err
			}
		}
	case []any:
		for i, child := range v {
			if ref, ok := refNode(child); ok {
				val, err := p.replace(ref, depth+1, counted)
				if err != nil {
					return err
				}
				if !sameNode(val, ref) {
					p.replacements = append(p.replacements, replacement{a: v, i: i, val: val})
				}
				continue
			}
			if err := p.resolveInPlace(child, depth+1, counted); err != nil {
				return err
			}
		}
	}
	return nil
}

// sameNode reports whether val is the object ref itself, left in place.
func sameNode(val any, ref map[string]any) bool {
	m, ok := val.(map[string]any)
	return ok && mapID(m) == mapID(ref)
}

// replace returns what the object ref, holding a $ref and sitting at depth in
// the resolved document, is replaced by: ref as written when it is left in
// place.
func (p *resolvePass) replace(ref map[string]any, depth int, counted bool) (any, error) {
	if counted && p.deep(depth) {
		return ref, nil
	}
	written, _ := refOf(ref)
	target := p.targets[written]
	if written == "#" || target == nil {
		p.circular = p.circular || written == "#"
		return p.leave(ref), p.countIf(counted, 1)
	}
	id := mapID(target)
	if slices.Contains(p.expanding, id) {
		p.circular = true
		return p.leave(ref), p.countIf(counted, 1)
	}
	if _, ok := refOf(target); ok {
		// A target that is itself a $ref is followed to the end of the chain.
		p.expanding = append(p.expanding, id)
		val, err := p.replace(target, depth+1, counted)
		p.expanding = p.expanding[:len(p.expanding)-1]
		return val, err
	}
	info := p.infoFor(target)
	if !info.cyclic {
		if counted {
			p.deep(depth + 1 + info.height)
			if err := p.count(info.size); err != nil {
				return nil, err
			}
		}
		return target, p.ensureResolved(target, info)
	}
	p.expanding = append(p.expanding, id)
	val, _, err := p.expandCopy(target, depth+1)
	p.expanding = p.expanding[:len(p.expanding)-1]
	return val, err
}

// leave returns ref, an object holding a $ref that is left in place, as written.
// Keys beside the $ref are copied: they are never resolved, but a part of them
// may be the target of another $ref and be resolved in place, and the copy keeps
// both the value as written and the resolved document free of cycles.
func (p *resolvePass) leave(ref map[string]any) any {
	if len(ref) == 1 {
		return ref
	}
	return deepCopyJSONValue(ref)
}

func (p *resolvePass) countIf(counted bool, n int64) error {
	if !counted {
		return nil
	}
	return p.count(n)
}

// ensureResolved resolves target, which is not cyclic, in place, once.
func (p *resolvePass) ensureResolved(target map[string]any, info *targetInfo) error {
	if info.resolved {
		return nil
	}
	return p.resolveInPlace(target, 0, false)
}

// expandCopy returns node, read as written at depth in the resolved document,
// with each $ref within it replaced, and whether that differs from node. A part
// that holds no $ref is shared rather than copied, since nothing changes it.
func (p *resolvePass) expandCopy(node any, depth int) (any, bool, error) {
	if err := p.count(1); err != nil {
		return nil, false, err
	}
	if p.deep(depth) {
		return node, false, nil
	}
	switch v := node.(type) {
	case map[string]any:
		if info := p.infoFor(v); info != nil && !info.cyclic {
			// A target that is not cyclic expands the same wherever it is.
			p.deep(depth + info.height)
			if err := p.count(info.size - 1); err != nil {
				return nil, false, err
			}
			return v, false, p.ensureResolved(v, info)
		}
		var out map[string]any
		for k, child := range v {
			val, changed, err := p.expandChild(child, depth+1)
			if err != nil {
				return nil, false, err
			}
			if changed {
				if out == nil {
					out = maps.Clone(v)
				}
				out[k] = val
			}
		}
		if out != nil {
			return out, true, nil
		}
	case []any:
		var out []any
		for i, child := range v {
			val, changed, err := p.expandChild(child, depth+1)
			if err != nil {
				return nil, false, err
			}
			if changed {
				if out == nil {
					out = slices.Clone(v)
				}
				out[i] = val
			}
		}
		if out != nil {
			return out, true, nil
		}
	}
	return node, false, nil
}

// expandChild is expandCopy for a value within a copy. An object holding a $ref
// always counts as changed: even one left in place has a parent that resolving
// the document as written may change, so that parent is copied.
func (p *resolvePass) expandChild(child any, depth int) (any, bool, error) {
	if ref, ok := refNode(child); ok {
		val, err := p.replace(ref, depth, true)
		return val, true, err
	}
	return p.expandCopy(child, depth)
}

// apply makes the replacements, copying each one when shared values are not
// wanted.
func (p *resolvePass) apply(deepCopy bool) {
	for _, rep := range p.replacements {
		rep.set(rep.val)
	}
	if !deepCopy {
		return
	}
	// Every replacement is complete once all are made, so a copy of each holds
	// the whole expansion.
	for _, rep := range p.replacements {
		rep.set(deepCopyJSONValue(rep.get()))
	}
}

func (rep replacement) set(val any) {
	switch {
	case rep.m != nil:
		rep.m[rep.key] = val
	case rep.a != nil:
		rep.a[rep.i] = val
	}
}

func (rep replacement) get() any {
	switch {
	case rep.m != nil:
		return rep.m[rep.key]
	case rep.a != nil:
		return rep.a[rep.i]
	}
	return nil
}
