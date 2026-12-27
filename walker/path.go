package walker

import (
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
// asked for it has returned, and after the walk. The zero Path writes "".
type Path struct {
	node *pathNode
}

// String writes the path as [WalkContext.JSONPath] holds it. It builds the text
// on every call.
func (p Path) String() string {
	size, steps := 0, 0
	for n := p.node; n != nil; n = n.parent {
		size += n.step.size()
		steps++
	}
	var near [32]*pathNode
	nodes := near[:]
	if steps > len(near) {
		nodes = make([]*pathNode, steps)
	}
	nodes = nodes[:steps]
	for n := p.node; n != nil; n = n.parent {
		steps--
		nodes[steps] = n
	}
	var b strings.Builder
	b.Grow(size)
	for _, n := range nodes {
		n.step.write(&b)
	}
	return b.String()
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
type pathStack struct {
	places []pathPlace
}

// pathPlace is one place of a [pathStack], with what has been asked for there.
type pathPlace struct {
	step pathStep
	text string    // the path as text, once written
	node *pathNode // the path as a Path, once taken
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

// path takes a place out of the stack as a [Path]. The places above it are
// taken with it, each once however many Paths go through it.
func (p *pathStack) path(id pathID) Path {
	from := id
	for from >= 0 && p.places[from].node == nil {
		from--
	}
	var node *pathNode
	if from >= 0 {
		node = p.places[from].node
	}
	for i := from + 1; i <= id; i++ {
		node = &pathNode{parent: node, step: p.places[i].step}
		p.places[i].node = node
	}
	return Path{node: node}
}
