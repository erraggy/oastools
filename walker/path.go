package walker

import (
	"cmp"
	"strconv"
	"strings"
	"sync"
)

// Path is where a node is in its document, kept as its last step and the place
// that step is taken from. Paths of nodes under one another share the steps
// they have in common, so holding the Path of every node of a document costs
// one small step for each, however long the names above them are, where holding
// every [WalkContext.JSONPath] costs the whole text for each.
//
// [Path.String] writes the text. A Path stays valid after the handler that
// asked for it has returned, and after the walk, and may be read from several
// goroutines at once. The zero Path writes "".
//
// Two Paths cannot be compared with ==, which would tell apart the Paths two
// walks give for one node. [Path.Compare] compares what they say.
type Path struct {
	_    [0]func() // makes a use of == or of a Path as a map key a compile error
	node *pathNode
}

// String writes the path as [WalkContext.JSONPath] holds it. It builds the text
// on every call.
func (p Path) String() string {
	var near [usualDepth]*pathNode
	nodes := p.steps(near[:])
	size := 0
	for _, n := range nodes {
		size += n.step.size()
	}
	var b strings.Builder
	b.Grow(size)
	for _, n := range nodes {
		n.step.write(&b)
	}
	return b.String()
}

// MarshalText writes the path as [Path.String] does, so that a Path in a value
// written as JSON is that text.
func (p Path) MarshalText() ([]byte, error) {
	return []byte(p.String()), nil
}

// Compare returns what [strings.Compare] returns for the texts of two paths: 0
// when they are the same text, and otherwise -1 or +1 for the one that sorts
// first. An index is text like the rest, so [10] sorts before [2].
//
// It builds neither text, and the steps two Paths of one walk share are not
// read, so sorting paths under one long name does not cost that name for each.
func (p Path) Compare(other Path) int {
	var nearP, nearOther [usualDepth]*pathNode
	a, b := p.steps(nearP[:]), other.steps(nearOther[:])
	for len(a) > 0 && len(b) > 0 && a[0] == b[0] {
		a, b = a[1:], b[1:]
	}
	var x, y string
	var stepA, pieceA, stepB, pieceB int
	for {
		if x == "" {
			x, stepA, pieceA = pieceAfter(a, stepA, pieceA)
		}
		if y == "" {
			y, stepB, pieceB = pieceAfter(b, stepB, pieceB)
		}
		n := min(len(x), len(y))
		if n == 0 {
			return cmp.Compare(len(x), len(y))
		}
		if c := strings.Compare(x[:n], y[:n]); c != 0 {
			return c
		}
		x, y = x[n:], y[n:]
	}
}

// size is the length of the text [Path.String] writes, without writing it.
func (p Path) size() int64 {
	var size int64
	for n := p.node; n != nil; n = n.parent {
		size += int64(n.step.size())
	}
	return size
}

// usualDepth is how many steps of a path are listed without an allocation.
const usualDepth = 32

// steps lists the steps of a path from the root down, in buf when they fit.
func (p Path) steps(buf []*pathNode) []*pathNode {
	count := 0
	for n := p.node; n != nil; n = n.parent {
		count++
	}
	if count > len(buf) {
		buf = make([]*pathNode, count)
	}
	buf = buf[:count]
	for n := p.node; n != nil; n = n.parent {
		count--
		buf[count] = n
	}
	return buf
}

// pieceAfter returns the next piece of the text of some steps that is not empty,
// and the place after it, or "" after the last one. A place is a step and a
// piece of that step. It is not kept behind a pointer, which would make Compare
// allocate its lists of steps.
func pieceAfter(nodes []*pathNode, step, piece int) (text string, nextStep, nextPiece int) {
	for ; step < len(nodes); step, piece = step+1, 0 {
		pieces := nodes[step].step.pieces()
		for ; piece < len(pieces); piece++ {
			if pieces[piece] != "" {
				return pieces[piece], step, piece + 1
			}
		}
	}
	return "", step, 0
}

// pathNode is one step of a [Path]. It is never changed once made.
type pathNode struct {
	parent *pathNode
	step   pathStep
}

// The at of a step is a position in a list when zero or more. A negative at
// says which of the other forms the step is written in.
const (
	stepField = -1 - iota // .field
	stepKey               // .field['key'], or ['key'] with no field
	stepText              // field, as it is
)

// pathStep is what one step adds to the path above it. An index is written
// .field[0], or [0] with no field.
type pathStep struct {
	field string
	key   string
	at    int
}

func (s *pathStep) size() int {
	n := len(s.field)
	if s.at == stepText {
		return n
	}
	if n > 0 || s.at == stepField {
		n++
	}
	switch s.at {
	case stepField:
		return n
	case stepKey:
		return n + len("['']") + len(s.key)
	}
	n += len("[]") + 1
	for i := s.at; i >= 10; i /= 10 {
		n++
	}
	return n
}

func (s *pathStep) write(b *strings.Builder) {
	if s.at == stepText {
		b.WriteString(s.field)
		return
	}
	if s.field != "" || s.at == stepField {
		b.WriteByte('.')
		b.WriteString(s.field)
	}
	switch s.at {
	case stepField:
	case stepKey:
		b.WriteString("['")
		b.WriteString(s.key)
		b.WriteString("']")
	default:
		var digits [20]byte
		b.WriteByte('[')
		b.Write(strconv.AppendInt(digits[:0], int64(s.at), 10))
		b.WriteByte(']')
	}
}

// pieces is what write writes, in the strings it is made of.
func (s *pathStep) pieces() [5]string {
	if s.at == stepText {
		return [5]string{s.field}
	}
	dot := ""
	if s.field != "" || s.at == stepField {
		dot = "."
	}
	switch s.at {
	case stepField:
		return [5]string{dot, s.field}
	case stepKey:
		return [5]string{dot, s.field, "['", s.key, "']"}
	}
	return [5]string{dot, s.field, "[", strconv.Itoa(s.at), "]"}
}

// pathID names a place on the way from the root to where a walk stands: its
// position in a [pathStack].
type pathID int

// rootPath is the document itself, "$".
const rootPath pathID = 0

// pathStack is the way from the root to where a walk stands. A step costs no
// text: the text of a place is written when it is first asked for, and once.
//
// Making a step from a place drops whatever was below that place, so a pathID
// is good until another step is made from a place above it. A walk that goes
// down one branch at a time never holds one past that.
//
// A walk that writes no text takes places out of the stack instead, as steps
// that never change (path). It does so for every node a handler is called for,
// before the call: a handler may copy its context and ask the copy for its Path
// when the stack stands somewhere else, or ask from several goroutines.
type pathStack struct {
	places []pathPlace
	// taken is the block the next steps taken out are put in. A block is never
	// used again, as a Path may hold any step of it.
	taken []pathNode
}

// Steps are allocated in blocks, so that taking the place of every node costs
// few allocations. The first block is small for the sake of a small document,
// and none is large, as a Path that is kept holds the whole blocks its steps
// are in.
const (
	firstPathBlock = 8
	maxPathBlock   = 64
)

// pathPlace is one place of a [pathStack], with what has been asked for there.
type pathPlace struct {
	step pathStep
	text string    // the path as text, once written
	node *pathNode // the step taken out, once it was
}

// maxPooledPlaces bounds the stack kept for the next walk.
const maxPooledPlaces = 256

var pathStackPool = sync.Pool{
	New: func() any { return &pathStack{places: make([]pathPlace, 0, 32)} },
}

func acquirePathStack() *pathStack {
	p := pathStackPool.Get().(*pathStack)
	p.places = append(p.places[:0], pathPlace{step: pathStep{field: "$", at: stepText}, text: "$"})
	return p
}

// release gives the stack back, holding nothing of the document.
func (p *pathStack) release() {
	places := p.places[:cap(p.places)]
	clear(places)
	p.places = places[:0]
	p.taken = nil
	if cap(places) <= maxPooledPlaces {
		pathStackPool.Put(p)
	}
}

func (p *pathStack) push(parent pathID, step pathStep) pathID {
	p.places = append(p.places[:parent+1], pathPlace{step: step})
	return parent + 1
}

// Field steps to a fixed field: .name
func (p *pathStack) Field(parent pathID, name string) pathID {
	return p.push(parent, pathStep{field: name, at: stepField})
}

// Key steps to an entry of the map a field holds: .field['key'], or ['key']
// when parent is the map.
func (p *pathStack) Key(parent pathID, field, key string) pathID {
	return p.push(parent, pathStep{field: field, key: key, at: stepKey})
}

// Index steps to an entry of the list a field holds: .field[i], or [i] when
// parent is the list. A negative i names no entry, so the place is the field.
func (p *pathStack) Index(parent pathID, field string, i int) pathID {
	if i < 0 {
		if field == "" {
			return parent
		}
		return p.Field(parent, field)
	}
	return p.push(parent, pathStep{field: field, at: i})
}

// text writes the path of a place, or returns the text written before.
func (p *pathStack) text(id pathID) string {
	from, size := id, 0
	for p.places[from].text == "" {
		size += p.places[from].step.size()
		from--
	}
	if from == id {
		return p.places[id].text
	}
	var b strings.Builder
	b.Grow(len(p.places[from].text) + size)
	b.WriteString(p.places[from].text)
	for i := from + 1; i <= id; i++ {
		p.places[i].step.write(&b)
	}
	p.places[id].text = b.String()
	return p.places[id].text
}

// node takes a place out of the stack. The places above it are taken with it,
// each once however many places below it are.
func (p *pathStack) node(id pathID) *pathNode {
	from := id
	for from >= 0 && p.places[from].node == nil {
		from--
	}
	var node *pathNode
	if from >= 0 {
		node = p.places[from].node
	}
	for i := from + 1; i <= id; i++ {
		if len(p.taken) == cap(p.taken) {
			p.taken = make([]pathNode, 0, min(max(firstPathBlock, 2*cap(p.taken)), maxPathBlock))
		}
		p.taken = append(p.taken, pathNode{parent: node, step: p.places[i].step})
		node = &p.taken[len(p.taken)-1]
		p.places[i].node = node
	}
	return node
}

// pathOf is the Path of a node taken from the stack, or a Path of the text the
// walk wrote instead.
func pathOf(node *pathNode, text string) Path {
	if node == nil {
		node = &pathNode{step: pathStep{field: text, at: stepText}}
	}
	return Path{node: node}
}
