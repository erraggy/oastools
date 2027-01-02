package jsonpath

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// Locations returns the normalized path (RFC 9535 section 2.7) of each node the
// path matches, such as $['paths']['/users'], up to limit of them and up to the
// one that brings their text to maxBytes. The keys of an object are taken in
// alphabetical order, so the result does not change from one run to the next.
//
// It stops at the limit, so a caller that knows how many nodes match saves the
// search beyond the last of them by saying so.
//
// A container that a document built in Go holds in several places can be listed
// at more than one of them.
func (p *Path) Locations(doc any, limit, maxBytes int) []string {
	if len(p.segments) == 0 {
		return nil
	}
	l := &locator{segments: p.segments, limit: limit, room: maxBytes}
	l.match(doc, 1)
	return l.found
}

// locator walks a document the way Get does, and keeps the route to where it is.
type locator struct {
	segments []Segment
	limit    int
	room     int    // how many more bytes of text may be found
	route    []step // what leads to the node
	found    []string
	visits   int // containers a descent has searched
	descents map[descent]struct{}
}

func (l *locator) full() bool { return len(l.found) >= l.limit || l.room <= 0 }

// step goes from a container to one of its children, by key, or by index when the
// container is an array.
type step struct {
	key     string
	index   int
	isIndex bool
}

// descent is a recursive segment that has searched a container. One inside
// another is reached from both when one descent follows another, and is searched
// once.
type descent struct {
	segment int
	node    nodeID
}

// match applies the segments from next on to node.
func (l *locator) match(node any, next int) {
	if l.full() {
		return
	}
	if next == len(l.segments) {
		path := normalizedPath(l.route)
		l.found = append(l.found, path)
		l.room -= len(path)
		return
	}
	if seg, ok := l.segments[next].(RecursiveSegment); ok {
		l.descend(node, seg, next, 0)
		return
	}
	l.each(node, l.segments[next], func(child any) { l.match(child, next+1) })
}

// descend matches seg, which is segment number at, against node and all beneath it.
func (l *locator) descend(node any, seg RecursiveSegment, at, depth int) {
	if l.full() || depth > maxRecursionDepth {
		return
	}
	if !l.first(node, at) {
		return
	}

	if seg.Child != nil {
		l.each(node, seg.Child, func(child any) { l.match(child, at+1) })
	}
	l.each(node, WildcardSegment{}, func(child any) {
		if seg.Child == nil {
			l.match(child, at+1)
		}
		l.descend(child, seg, at, depth+1)
	})
}

// first reports whether segment number at, a descent, still has to search node.
//
// The first descent of a path reaches each container of a tree once, so, as in
// Get, it remembers none until it has searched more than most documents hold
// (see visitBudget). One that follows another starts from nodes inside each
// other, and remembers from the start.
func (l *locator) first(node any, at int) bool {
	switch node.(type) {
	case map[string]any, []any:
	default:
		return false // no children
	}
	l.visits++
	if l.visits <= visitBudget && !slices.ContainsFunc(l.segments[:at], isRecursive) {
		return true
	}
	id, ok := nodeIDOf(node)
	if !ok {
		return false // no children
	}
	if _, searched := l.descents[descent{at, id}]; searched {
		return false
	}
	if l.descents == nil {
		l.descents = make(map[descent]struct{})
	}
	l.descents[descent{at, id}] = struct{}{}
	return true
}

func isRecursive(seg Segment) bool {
	_, ok := seg.(RecursiveSegment)
	return ok
}

// each calls visit for every child of node that seg selects, with the route
// leading to that child.
func (l *locator) each(node any, seg Segment, visit func(child any)) {
	take := func(s step, child any) {
		l.route = append(l.route, s)
		visit(child)
		l.route = l.route[:len(l.route)-1]
	}
	selected := func(child any) bool {
		filter, ok := seg.(FilterSegment)
		return !ok || evalFilter(child, filter.Expr)
	}

	switch s := seg.(type) {
	case ChildSegment:
		if object, ok := node.(map[string]any); ok {
			if child, exists := object[s.Key]; exists {
				take(step{key: s.Key}, child)
			}
		}
	case IndexSegment:
		if array, ok := node.([]any); ok {
			i := s.Index
			if i < 0 {
				i += len(array)
			}
			if i >= 0 && i < len(array) {
				take(step{index: i, isIndex: true}, array[i])
			}
		}
	case WildcardSegment, FilterSegment:
		switch node := node.(type) {
		case map[string]any:
			for _, key := range slices.Sorted(maps.Keys(node)) {
				if l.full() {
					return
				}
				if selected(node[key]) {
					take(step{key: key}, node[key])
				}
			}
		case []any:
			for i, child := range node {
				if l.full() {
					return
				}
				if selected(child) {
					take(step{index: i, isIndex: true}, child)
				}
			}
		}
	}
}

func normalizedPath(route []step) string {
	var b strings.Builder
	b.WriteByte('$')
	for _, s := range route {
		if s.isIndex {
			b.WriteString("[" + strconv.Itoa(s.index) + "]")
			continue
		}
		b.WriteString("['")
		writeNormalizedName(&b, s.key)
		b.WriteString("']")
	}
	return b.String()
}

// writeNormalizedName writes a member name as it stands between the quotes of a
// normalized path.
func writeNormalizedName(b *strings.Builder, name string) {
	for _, r := range name {
		switch r {
		case '\'', '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case '\b':
			b.WriteString(`\b`)
		case '\t':
			b.WriteString(`\t`)
		case '\n':
			b.WriteString(`\n`)
		case '\f':
			b.WriteString(`\f`)
		case '\r':
			b.WriteString(`\r`)
		default:
			if r < ' ' {
				fmt.Fprintf(b, `\u%04x`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
}
