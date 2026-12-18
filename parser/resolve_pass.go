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
// the order a map is ranged in. It runs in three steps.
//
// The first step reads each $ref reachable from the document once, resolves it,
// and searches the targets for reference cycles. A target that is on a cycle, or
// leads to one, is cyclic: what it expands to depends on which targets enclose
// the use, so each use gets its own copy. Any other target expands to the same
// thing wherever it is used, so it is resolved once, in place, and every use
// shares it. Sharing therefore never builds a Go pointer cycle. The search keeps
// its own stack, so a long chain of references costs no Go stack, and it reads
// the document and each target only as deep as the depth limit, since anything
// deeper is past the limit at every use.
//
// The second step counts the values the resolved document would hold and how
// deep it would nest, building nothing. It follows the document only to the
// depth limit, counting a value past it as one, and stops past the node limit.
// It reads one value for each value it counts, so its work is bounded by the
// node limit and its recursion by the depth limit. A chain of references, links
// that are each an object holding a $ref, costs no recursion per link: one that
// leads to no cycle, or that closes a cycle among its own links, is read once in
// a pass (chainEnd, cycleEnd), and one that leads to a cycle through a target
// that is not a $ref is followed one link at a time at each use, in a loop.
//
// The third step runs only when the count passed neither limit. It walks the
// document again by the same rule, builds each replacement and applies them
// all, so a limit leaves the document as written and costs no copies.
type resolvePass struct {
	r    *RefResolver
	root map[string]any

	// targets holds what each $ref, as written, resolves to; nil when it cannot
	// be resolved.
	targets map[string]map[string]any
	// infos holds what the search found about each target, maps holds the target
	// itself at the same position, and info holds that position, by identity.
	infos []targetInfo
	maps  []map[string]any
	info  map[unsafe.Pointer]int
	// edges holds every $ref the search follows, those of each target together.
	edges []searchEdge
	// stack is the search's stack, of positions in infos.
	stack []int
	// links holds the links of the chain chainEnd or cycleEnd is reading.
	links []int
	// marked holds the links followChain has marked expanding, innermost last.
	marked []int

	// building is set for the third step; until then the walk only counts.
	building bool
	// replacements holds what each $ref the document holds is replaced by.
	replacements []replacement
	// refs counts the $refs the search has read; rootRefs is how many the
	// document itself holds, which bounds how many replacements the document
	// as written needs.
	refs, rootRefs int
	// nodes counts the values the resolved document holds, and tooDeep records
	// that it would nest past the depth limit.
	nodes    int64
	tooDeep  bool
	circular bool
}

// The colours of the search: a target not yet reached, one whose references are
// still being followed, and one finished.
const (
	unvisited = iota
	onPath
	finished
)

// targetInfo is what a pass knows about one $ref target.
type targetInfo struct {
	// first and end bound the target's references in edges, and next is the
	// next one the search follows.
	first, end, next int
	state            uint8
	// cyclic is set when the target is on a reference cycle or leads to one.
	cyclic bool
	// resolved is set once the target has been resolved in place.
	resolved bool
	// expanding is set while the target is being expanded around the current use
	// (a cyclic target being copied, or a link of a chain being followed): a $ref
	// to it then closes a cycle.
	expanding bool
	// last and toLast describe the chain of references starting at a target that
	// is an object holding a $ref. last is the position of the link the chain
	// ends at, plus one, and zero until it is worked out: for a chain that leads
	// to no cycle its last link, and for one that closes a cycle among its own
	// links the link whose $ref closes it. toLast is how many links lead to that
	// one, the target and that link included. last is -1 for a cyclic chain that
	// ends in anything else, and onWalk is the position of the target in the
	// chain cycleEnd is reading, plus one, while it reads it.
	last, toLast, onWalk int
	// size and height are how many values the target's expansion holds and how
	// many levels it has below the target. They are kept for a target that is
	// not cyclic.
	size   int64
	height int
}

// searchEdge is one $ref within a target that resolves to another target, at
// to in infos, met at depth below the target.
type searchEdge struct {
	to, depth int
}

// expansion accumulates the size and height of a target's own values while the
// search reads it.
type expansion struct {
	size   int64
	height int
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

// search reads the document and every target its references reach, and marks
// each target cyclic or works out its size and height.
func (p *resolvePass) search(doc map[string]any) error {
	var root expansion
	if err := p.collect(doc, 0, &root); err != nil {
		return err
	}
	p.rootRefs = p.refs
	// The document's own references come first in edges, before the search
	// reads any target.
	for i, end := 0, len(p.edges); i < end; i++ {
		if err := p.searchFrom(p.edges[i].to); err != nil {
			return err
		}
	}
	return nil
}

// collect reads node, which sits at depth below the target being read, adding
// its own values to acc and its $refs to edges. A value past the depth limit is
// counted as one and not read: every use of the target puts it at least that
// deep, so the count stops there and never reaches what it holds.
func (p *resolvePass) collect(node any, depth int, acc *expansion) error {
	if depth > p.r.maxRefDepth {
		acc.value(depth)
		return nil
	}
	switch v := node.(type) {
	case map[string]any:
		if ref, ok := refOf(v); ok {
			return p.collectRef(ref, v, depth, acc)
		}
		acc.value(depth)
		for _, child := range v {
			if err := p.collect(child, depth+1, acc); err != nil {
				return err
			}
		}
	case []any:
		acc.value(depth)
		for _, child := range v {
			if err := p.collect(child, depth+1, acc); err != nil {
				return err
			}
		}
	default:
		acc.value(depth)
	}
	return nil
}

// collectRef reads the $ref ref, held by node and met at depth. One that is left
// as written is a value of its own with every value written beside it, as leave
// counts it; any other is an edge to its target.
func (p *resolvePass) collectRef(ref string, node map[string]any, depth int, acc *expansion) error {
	p.refs++
	if ref != "#" {
		target, err := p.lookup(ref)
		if err != nil {
			return err
		}
		if target != nil {
			p.edges = append(p.edges, searchEdge{to: p.targetAt(target), depth: depth})
			return nil
		}
	}
	acc.value(depth)
	for k, v := range node {
		if k != jsonKeyRef {
			collectWritten(v, depth+1, p.r.maxRefDepth, acc)
		}
	}
	return nil
}

// collectWritten adds node, at depth, and every value it holds as written to
// acc, reading no value past maxDepth.
func collectWritten(node any, depth, maxDepth int, acc *expansion) {
	acc.value(depth)
	if depth > maxDepth {
		return
	}
	switch v := node.(type) {
	case map[string]any:
		for _, child := range v {
			collectWritten(child, depth+1, maxDepth, acc)
		}
	case []any:
		for _, child := range v {
			collectWritten(child, depth+1, maxDepth, acc)
		}
	}
}

// targetAt returns the position of target in infos, adding it unvisited the
// first time.
func (p *resolvePass) targetAt(target map[string]any) int {
	id := mapID(target)
	if at, ok := p.info[id]; ok {
		return at
	}
	at := len(p.infos)
	p.infos = append(p.infos, targetInfo{})
	p.maps = append(p.maps, target)
	p.info[id] = at
	return at
}

// searchFrom runs a depth-first search from the target at start. A target is
// cyclic when one of its references reaches a target still on the search path,
// which closes a cycle, or one already found cyclic.
func (p *resolvePass) searchFrom(start int) error {
	if p.infos[start].state != unvisited {
		return nil
	}
	if err := p.enter(start); err != nil {
		return err
	}
	for len(p.stack) > 0 {
		at := p.stack[len(p.stack)-1]
		t := &p.infos[at]
		if t.next == t.end {
			t.state = finished
			p.stack = p.stack[:len(p.stack)-1]
			continue
		}
		e := p.edges[t.next]
		switch to := &p.infos[e.to]; to.state {
		case unvisited:
			// The edge is followed again once the target is finished.
			if err := p.enter(e.to); err != nil {
				return err
			}
			continue
		case onPath:
			t.cyclic = true
		default:
			if to.cyclic {
				t.cyclic = true
			} else {
				t.size = addCapped(t.size, to.size)
				t.height = max(t.height, e.depth+1+to.height)
			}
		}
		t.next++
	}
	return nil
}

// enter puts the target at onto the search path, reading its own values and
// references.
func (p *resolvePass) enter(at int) error {
	first := len(p.edges)
	var acc expansion
	p.infos[at].state = onPath
	if err := p.collect(p.maps[at], 0, &acc); err != nil {
		return err
	}
	t := &p.infos[at]
	t.first, t.end, t.next = first, len(p.edges), first
	t.size, t.height = acc.size, acc.height
	p.stack = append(p.stack, at)
	return nil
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
// passed. Building counts nothing: the count already passed.
func (p *resolvePass) count(n int64) error {
	if p.building {
		return nil
	}
	p.nodes = addCapped(p.nodes, n)
	if p.nodes > p.r.maxNodes {
		return &oaserrors.ResourceLimitError{
			ResourceType: "resolved_nodes",
			Limit:        p.r.maxNodes,
			// The count stops at the first value past the limit, so it reads the
			// same on every run.
			Actual:  p.r.maxNodes + 1,
			Message: "$ref expansion is too large",
		}
	}
	return nil
}

// deep records that a value would sit at depth, noting when that passes the
// depth limit, and reports whether it does. Building checks nothing: the count
// already passed.
func (p *resolvePass) deep(depth int) bool {
	if p.building {
		return false
	}
	if depth > p.r.maxRefDepth {
		p.tooDeep = true
		return true
	}
	return false
}

// counted reports whether a target that leads to no cycle, met at depth, is
// counted by its size: always when building, and when counting only if its
// expansion stays within the depth limit. One that would pass it is walked
// instead, so the values past the limit count as the walk counts them.
func (p *resolvePass) counted(info *targetInfo, depth int) bool {
	return p.building || depth+info.height <= p.r.maxRefDepth
}

// resolveRoot resolves doc, which may itself be an object holding a $ref, and
// returns what replaces it.
func (p *resolvePass) resolveRoot(doc map[string]any) (any, error) {
	if ref, ok := refNode(any(doc)); ok {
		return p.replace(ref, 0)
	}
	return doc, p.resolveInPlace(doc, 0)
}

// resolveInPlace works out the replacements for the $refs within node, a part
// of a document or a target that is not cyclic, which sits at depth in the
// resolved document.
func (p *resolvePass) resolveInPlace(node any, depth int) error {
	if err := p.count(1); err != nil {
		return err
	}
	if p.deep(depth) {
		return nil
	}
	switch v := node.(type) {
	case map[string]any:
		if info := p.infoFor(v); info != nil && !info.cyclic && p.counted(info, depth) {
			// A target that is not cyclic is counted by its size wherever it is
			// met, and resolved in place the first time.
			if !p.building {
				return p.count(info.size - 1)
			}
			if info.resolved {
				return nil
			}
			info.resolved = true
		}
		for k, child := range v {
			if ref, ok := refNode(child); ok {
				val, err := p.replace(ref, depth+1)
				if err != nil {
					return err
				}
				if p.building && !sameNode(val, ref) {
					p.replacements = append(p.replacements, replacement{m: v, key: k, val: val})
				}
				continue
			}
			if err := p.resolveInPlace(child, depth+1); err != nil {
				return err
			}
		}
	case []any:
		for i, child := range v {
			if ref, ok := refNode(child); ok {
				val, err := p.replace(ref, depth+1)
				if err != nil {
					return err
				}
				if p.building && !sameNode(val, ref) {
					p.replacements = append(p.replacements, replacement{a: v, i: i, val: val})
				}
				continue
			}
			if err := p.resolveInPlace(child, depth+1); err != nil {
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
func (p *resolvePass) replace(ref map[string]any, depth int) (any, error) {
	if p.deep(depth) {
		return ref, p.count(1)
	}
	written, _ := refOf(ref)
	target := p.targets[written]
	if written == "#" || target == nil {
		p.circular = p.circular || written == "#"
		return p.leave(ref, depth)
	}
	at := p.info[mapID(target)]
	info := &p.infos[at]
	if info.expanding {
		p.circular = true
		return p.leave(ref, depth)
	}
	if _, ok := refOf(target); ok {
		if !info.cyclic {
			return p.replaceChain(at, depth)
		}
		if end, links, ok := p.cycleEnd(at); ok {
			return p.replaceClosedChain(at, end, depth, links)
		}
		return p.followChain(at, depth)
	}
	return p.replaceTarget(target, info, depth)
}

// replaceTarget returns what a $ref to target, an object that holds no $ref and
// is not being expanded, met at depth, is replaced by.
func (p *resolvePass) replaceTarget(target map[string]any, info *targetInfo, depth int) (any, error) {
	if !info.cyclic {
		if !p.counted(info, depth+1) {
			_, _, err := p.expandCopy(target, depth+1)
			return target, err
		}
		if err := p.count(info.size); err != nil {
			return nil, err
		}
		return target, p.ensureResolved(target, info)
	}
	info.expanding = true
	val, _, err := p.expandCopy(target, depth+1)
	info.expanding = false
	return val, err
}

// replaceClosedChain returns what a $ref to the chain of references starting
// at the target at, met at depth, is replaced by, when the chain closes a cycle
// among its own links: the link whose $ref closes it, end, left as written. It
// gives what following the chain one link at a time gives, without doing so:
// the links sit one level apart below depth, and none of them can be expanding
// around the use, since only a chain that ends in a target holding no $ref is
// still being followed while anything else is resolved.
func (p *resolvePass) replaceClosedChain(at, end, depth, links int) (any, error) {
	if p.deep(depth + links) {
		// Some link sits past the depth limit, and the first one that does is
		// counted as one value.
		return p.maps[at], p.count(1)
	}
	p.circular = true
	return p.leave(p.maps[end], depth+links)
}

// followChain returns what a $ref to the chain of references starting at the
// target at, met at depth, is replaced by, when the chain leads to a cycle
// through a target that holds no $ref, or ends in a $ref left in place. It
// follows the chain a link at a time, in a loop, marking each link expanding
// until the chain's end is resolved: a $ref to a link met meanwhile closes a
// cycle.
func (p *resolvePass) followChain(at, depth int) (any, error) {
	base := len(p.marked)
	defer func() {
		for _, m := range p.marked[base:] {
			p.infos[m].expanding = false
		}
		p.marked = p.marked[:base]
	}()
	for {
		p.infos[at].expanding = true
		p.marked = append(p.marked, at)
		depth++
		link := p.maps[at]
		if p.deep(depth) {
			return link, p.count(1)
		}
		written, _ := refOf(link)
		target := p.targets[written]
		if written == "#" || target == nil {
			p.circular = p.circular || written == "#"
			return p.leave(link, depth)
		}
		next := p.info[mapID(target)]
		info := &p.infos[next]
		if info.expanding {
			p.circular = true
			return p.leave(link, depth)
		}
		if _, ok := refOf(target); !ok {
			return p.replaceTarget(target, info, depth)
		}
		// A link that leads to a cycle refers to another that does.
		at = next
	}
}

// cycleEnd returns, for the chain of references starting at the cyclic target
// at, the link whose $ref closes a cycle among the chain's own links, and how
// many links lead to it, both included; ok is false when the chain ends in
// anything else. Following the chain marks each link expanding in turn, so the
// first $ref to a link already marked closes the cycle: for a link on the cycle
// that is the link before it on the cycle, and for one leading to the cycle the
// link before the one where it joins. It keeps what it finds for every link it
// reads, so each link is read once in a pass.
func (p *resolvePass) cycleEnd(at int) (end, links int, ok bool) {
	path := p.links[:0]
	ok = true
	for cur := at; ; {
		t := &p.infos[cur]
		if t.last != 0 {
			end, links, ok = t.last-1, t.toLast, t.last > 0
			break
		}
		if t.onWalk > 0 {
			// The chain has come back to a link it read: the links from there
			// on form the cycle, each closed by the link before it.
			join := t.onWalk - 1
			cycle := path[join:]
			for i, link := range cycle {
				prev := cycle[(i+len(cycle)-1)%len(cycle)]
				p.infos[link].last, p.infos[link].toLast, p.infos[link].onWalk = prev+1, len(cycle), 0
			}
			end, links = path[len(path)-1], len(cycle)
			path = path[:join]
			break
		}
		if t.first == t.end {
			ok = false
			break
		}
		next := p.edges[t.first].to
		if _, isRef := refOf(p.maps[next]); !isRef {
			ok = false
			break
		}
		t.onWalk = len(path) + 1
		path = append(path, cur)
		cur = next
	}
	for i := len(path) - 1; i >= 0; i-- {
		t := &p.infos[path[i]]
		t.onWalk = 0
		if !ok {
			t.last = -1
			continue
		}
		links++
		t.last, t.toLast = end+1, links
	}
	p.links = path[:0]
	return end, links, ok
}

// replaceChain returns what a $ref to the chain of references starting at the
// target at, met at depth, is replaced by, when the chain leads to no cycle. It
// gives what following the chain one link at a time gives, without doing so:
// the links sit one level apart below depth, and the last one is replaced by
// the target it leads to, or left as written when it leads to none. No link can
// be on the way, since none is on a cycle.
func (p *resolvePass) replaceChain(at, depth int) (any, error) {
	last, links := p.chainEnd(at)
	if p.deep(depth + links) {
		// Some link sits past the depth limit, and the first one that does is
		// counted as one value.
		return p.maps[at], p.count(1)
	}
	t := &p.infos[last]
	if t.first == t.end {
		// The last link refers to "#" or to nothing an object is found at.
		written, _ := refOf(p.maps[last])
		p.circular = p.circular || written == "#"
		return p.leave(p.maps[last], depth+links)
	}
	end := p.edges[t.first].to
	target, info := p.maps[end], &p.infos[end]
	if !p.counted(info, depth+links+1) {
		_, _, err := p.expandCopy(target, depth+links+1)
		return target, err
	}
	if err := p.count(info.size); err != nil {
		return nil, err
	}
	return target, p.ensureResolved(target, info)
}

// chainEnd returns the position of the last link of the chain of references
// starting at the target at, and how many links lead to it, both included. It
// is called only for a chain that leads to no cycle, and it keeps what it finds
// for every link, so each link is read once in a pass.
func (p *resolvePass) chainEnd(at int) (last, links int) {
	path := p.links[:0]
	for cur := at; ; {
		t := &p.infos[cur]
		if t.last > 0 {
			last, links = t.last-1, t.toLast
			break
		}
		path = append(path, cur)
		if t.first == t.end {
			last = cur
			break
		}
		next := p.edges[t.first].to
		if _, ok := refOf(p.maps[next]); !ok {
			last = cur
			break
		}
		cur = next
	}
	for i := len(path) - 1; i >= 0; i-- {
		links++
		p.infos[path[i]].last, p.infos[path[i]].toLast = last+1, links
	}
	p.links = path[:0]
	return last, links
}

// leave returns ref, an object holding a $ref that is left in place at depth,
// as written. Keys beside the $ref are copied at each use: they are never
// resolved, but a part of them may be the target of another $ref and be
// resolved in place, and the copy keeps both the value as written and the
// resolved document free of cycles. Counting therefore counts ref as one value
// with every value written beside its $ref, held to the depth limit like any
// other, so the node limit sees each copy before it is made.
func (p *resolvePass) leave(ref map[string]any, depth int) (any, error) {
	if p.building {
		if len(ref) == 1 {
			return ref, nil
		}
		return deepCopyJSONValue(ref), nil
	}
	if err := p.count(1); err != nil {
		return ref, err
	}
	for k, v := range ref {
		if k == jsonKeyRef {
			continue
		}
		if err := p.countWritten(v, depth+1); err != nil {
			return ref, err
		}
	}
	return ref, nil
}

// countWritten counts node, which sits at depth, and every value it holds as
// written, following it only to the depth limit, a value past it counting as
// one.
func (p *resolvePass) countWritten(node any, depth int) error {
	if err := p.count(1); err != nil {
		return err
	}
	if p.deep(depth) {
		return nil
	}
	switch v := node.(type) {
	case map[string]any:
		for _, child := range v {
			if err := p.countWritten(child, depth+1); err != nil {
				return err
			}
		}
	case []any:
		for _, child := range v {
			if err := p.countWritten(child, depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}

// ensureResolved resolves target, which is not cyclic, in place, once. Counting
// resolves nothing: the caller counted the target by its size.
func (p *resolvePass) ensureResolved(target map[string]any, info *targetInfo) error {
	if !p.building || info.resolved {
		return nil
	}
	return p.resolveInPlace(target, 0)
}

// expandCopy returns node, read as written at depth in the resolved document,
// with each $ref within it replaced, and whether that differs from node. A part
// that holds no $ref is shared rather than copied, since nothing changes it.
// Counting copies nothing.
func (p *resolvePass) expandCopy(node any, depth int) (any, bool, error) {
	if err := p.count(1); err != nil {
		return nil, false, err
	}
	if p.deep(depth) {
		return node, false, nil
	}
	switch v := node.(type) {
	case map[string]any:
		if info := p.infoFor(v); info != nil && !info.cyclic && p.counted(info, depth) {
			// A target that is not cyclic expands the same wherever it is.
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
			if changed && p.building {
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
			if changed && p.building {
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
		val, err := p.replace(ref, depth)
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
