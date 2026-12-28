package docpath

import (
	"strconv"
	"strings"
)

// The at of a segment is its position when zero or more. A negative at names
// no position and says instead which of the segment's parts it writes, which
// keeps a segment to two strings and an int.
const (
	// fieldOnly writes the field.
	fieldOnly = -1 - iota
	// keyOnly writes the key.
	keyOnly
	// fieldAndKey writes the field, a dot, and the key.
	fieldAndKey
)

// segment is one step of a Path.
type segment struct {
	field string
	key   string
	at    int
}

// Path is the way to where a walk stands. See the package documentation.
type Path struct {
	segs []segment
	// kept is the step RouteUnder made for one of the segments, the one at
	// keptLen-1, with those before it above it and base above them all. With
	// keptLen zero there is none.
	kept, base *routeStep
	keptLen    int
}

// Grow makes room for n more segments, so a walk no deeper than that pushes
// without allocating.
func (p *Path) Grow(n int) {
	if p == nil {
		return
	}
	if free := cap(p.segs) - len(p.segs); n > free {
		segs := make([]segment, len(p.segs), len(p.segs)+n)
		copy(segs, p.segs)
		p.segs = segs
	}
}

// Field pushes a fixed field name, such as items or responses.
func (p *Path) Field(name string) {
	if p != nil {
		p.segs = append(p.segs, segment{field: name, at: fieldOnly})
	}
}

// Key pushes a key the document's author chose, such as a path template or a
// property name, written exactly as given.
func (p *Path) Key(key string) {
	if p != nil {
		p.segs = append(p.segs, segment{key: key, at: keyOnly})
	}
}

// Child pushes a field and a key under it as one segment, written
// field.key. An empty key is still written, after its dot.
func (p *Path) Child(field, key string) {
	if p != nil {
		p.segs = append(p.segs, segment{field: field, key: key, at: fieldAndKey})
	}
}

// At pushes a field and a position in the list it holds, written field[i].
// A negative i names no position and writes the field alone, as
// [IndexSuffix] does. An empty field writes the position as a segment of its
// own.
func (p *Path) At(field string, i int) {
	if p != nil {
		p.segs = append(p.segs, segment{field: field, at: max(i, fieldOnly)})
	}
}

// Pop removes the segment pushed last. On an empty path it does nothing.
func (p *Path) Pop() {
	if p != nil && len(p.segs) > 0 {
		p.segs = p.segs[:len(p.segs)-1]
		if p.keptLen > len(p.segs) {
			p.kept = p.kept.up
			p.keptLen--
		}
	}
}

// Len returns the number of segments pushed and not popped.
func (p *Path) Len() int {
	if p == nil {
		return 0
	}
	return len(p.segs)
}

// String writes the path with its segments joined by dots. The empty path is
// the empty string, and a path of one field or one key is that string itself.
func (p *Path) String() string {
	if p == nil || len(p.segs) == 0 {
		return ""
	}
	if len(p.segs) == 1 {
		switch s := &p.segs[0]; s.at {
		case fieldOnly:
			return s.field
		case keyOnly:
			return s.key
		}
	}
	var b strings.Builder
	b.Grow(p.size())
	for i := range p.segs {
		if i > 0 {
			b.WriteByte('.')
		}
		p.segs[i].write(&b)
	}
	return b.String()
}

// Route returns the place the path describes now as a [Route], which stays what
// it is when the path moves on. It costs a step for each segment and writes no
// text.
func (p *Path) Route() Route {
	var r Route
	if p != nil {
		for _, seg := range p.segs {
			r = Route{last: &routeStep{up: r.last, seg: seg}}
		}
	}
	return r
}

// size is the length String writes for a path that has a segment: every
// segment, and a dot between each two.
func (p *Path) size() int {
	n := len(p.segs) - 1
	for i := range p.segs {
		n += p.segs[i].len()
	}
	return n
}

// sizeUnder is the length Under writes for a path that has a segment: base,
// a dot, and what String writes.
func (p *Path) sizeUnder(base string) int {
	return len(base) + 1 + p.size()
}

// Under writes base followed by every segment, each after a dot. With no
// segments it returns base itself.
func (p *Path) Under(base string) string {
	if p == nil || len(p.segs) == 0 {
		return base
	}
	var b strings.Builder
	b.Grow(p.sizeUnder(base))
	b.WriteString(base)
	for i := range p.segs {
		b.WriteByte('.')
		p.segs[i].write(&b)
	}
	return b.String()
}

// RouteUnder returns the Route to where the path stands under base, which stays
// as it is when the path moves on. Under the zero Route it writes what String
// does. The steps for the segments pushed since the last call are made in one
// allocation, and those before them are the ones already made, so thousands of
// Routes kept under one long key hold that key once.
func (p *Path) RouteUnder(base Route) Route {
	if p == nil || len(p.segs) == 0 {
		return base
	}
	if p.base != base.last {
		p.kept, p.base, p.keptLen = nil, base.last, 0
	}
	fresh := p.segs[p.keptLen:]
	up := p.kept
	if p.keptLen == 0 {
		up = base.last
	}
	steps := make([]routeStep, len(fresh))
	for i := range fresh {
		steps[i] = routeStep{up: up, seg: fresh[i]}
		up = &steps[i]
	}
	p.kept, p.keptLen = up, len(p.segs)
	return Route{last: up}
}

// IndexSuffix writes a position as a Path writes it after a field: "[i]",
// or nothing for a negative i, which names no position.
func IndexSuffix(i int) string {
	if i < 0 {
		return ""
	}
	var buf [maxIndexLen]byte
	return string(appendIndex(buf[:0], i))
}

// maxIndexLen fits the brackets around the longest int.
const maxIndexLen = 2 + 20

func appendIndex(dst []byte, i int) []byte {
	dst = append(dst, '[')
	dst = strconv.AppendInt(dst, int64(i), 10)
	return append(dst, ']')
}

// indexLen is the length appendIndex writes for i, which is not negative.
func indexLen(i int) int {
	n := 3
	for i >= 10 {
		i /= 10
		n++
	}
	return n
}

func (s *segment) len() int {
	switch s.at {
	case fieldOnly:
		return len(s.field)
	case keyOnly:
		return len(s.key)
	case fieldAndKey:
		return len(s.field) + 1 + len(s.key)
	}
	return len(s.field) + indexLen(s.at)
}

func (s *segment) write(b *strings.Builder) {
	switch s.at {
	case fieldOnly:
		b.WriteString(s.field)
	case keyOnly:
		b.WriteString(s.key)
	case fieldAndKey:
		b.WriteString(s.field)
		b.WriteByte('.')
		b.WriteString(s.key)
	default:
		b.WriteString(s.field)
		var buf [maxIndexLen]byte
		b.Write(appendIndex(buf[:0], s.at))
	}
}
