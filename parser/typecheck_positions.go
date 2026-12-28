package parser

import (
	"errors"
	"hash/maphash"
	"strconv"
	"sync"

	"github.com/erraggy/oastools/internal/docpath"
)

// InvalidTypePositions says which values of a document had the wrong type for
// their field. The document a parse returns is missing those values, so a caller
// with a check of its own for a missing field asks it whether the field was
// written after all.
//
// It holds every such value, also those that ParseResult.Errors only counts and
// those whose path a message shortens. A nil one holds none.
//
// A path is spelled as the validator spells the path of an issue
// ("paths./pets.get.parameters[0].name"). It is where the value was written:
// what $ref resolution copies to another place is not at a position of its own.
// Two positions can have one spelling, since a key may hold a dot: a header named
// "A.content" is at the path of the `content` of a header named "A".
type InvalidTypePositions struct {
	at map[positionHash]struct{}
	// entries counts the wrong values directly under each object.
	entries map[positionHash]int
}

// positionHash is the hash of a path. The author of a document chooses how many
// values are wrong and how long the paths to them are, so what is kept for one has
// a fixed size. Two paths with one hash, like two positions with one path, can hide
// that a field is missing or count an entry of another object, but only in a
// document that is reported as invalid either way.
//
// The validator asks about several fields of each object it visits, and the path of
// one is as long as the keys above it. So the hash is one that reads a path about
// as fast as it is copied, and a field is asked about without building its path.
type positionHash uint64

var positionSeed = maphash.MakeSeed()

func hashPosition(path string, fields []string) positionHash {
	var h maphash.Hash
	h.SetSeed(positionSeed)
	_, _ = h.WriteString(path)
	for i, field := range fields {
		if i > 0 || path != "" {
			_ = h.WriteByte('.')
		}
		_, _ = h.WriteString(field)
	}
	return positionHash(h.Sum64())
}

// hashRoute is hashPosition for a path held as its steps, and for the field
// under it when one is named.
func hashRoute(path docpath.Route, field string) positionHash {
	var h maphash.Hash
	h.SetSeed(positionSeed)
	path.WriteHash(&h)
	if field != "" {
		if !path.IsZero() {
			_ = h.WriteByte('.')
		}
		_, _ = h.WriteString(field)
	}
	return positionHash(h.Sum64())
}

// hasRoute is Has for a path held as its steps.
func (p *InvalidTypePositions) hasRoute(path docpath.Route, field string) bool {
	_, ok := p.at[hashRoute(path, field)]
	return ok
}

// Has reports whether the value at path had the wrong type, or the one that fields
// lead to from there: Has("info", "title") is Has("info.title"), without the cost
// of building a long path. The path of the document itself is empty.
func (p *InvalidTypePositions) Has(path string, fields ...string) bool {
	if p == nil {
		return false
	}
	_, ok := p.at[hashPosition(path, fields)]
	return ok
}

// Entries returns how many entries of the object at path had the wrong type, not
// counting what is wrong inside an entry. It takes fields as Has does.
func (p *InvalidTypePositions) Entries(path string, fields ...string) int {
	if p == nil {
		return 0
	}
	return p.entries[hashPosition(path, fields)]
}

// PositionPath is a path held as its parts, which adds its text to a hash
// without building it. A caller that visits every object of a document and
// asks about each one holds its path this way, since the text of a path is as
// long as every name above it.
type PositionPath interface {
	// WriteHash adds the text of the path to h.
	WriteHash(h *maphash.Hash)
	// Len returns the length of that text.
	Len() int
}

// positionHashes holds the hashes HasAt and EntriesAt read a path into, which
// handing one to a PositionPath would otherwise allocate each time.
var positionHashes = sync.Pool{New: func() any { return new(maphash.Hash) }}

func hashPositionAt(path PositionPath, fields []string) positionHash {
	h, _ := positionHashes.Get().(*maphash.Hash)
	h.SetSeed(positionSeed)
	path.WriteHash(h)
	for i, field := range fields {
		if i > 0 || path.Len() > 0 {
			_ = h.WriteByte('.')
		}
		_, _ = h.WriteString(field)
	}
	sum := positionHash(h.Sum64())
	positionHashes.Put(h)
	return sum
}

// HasAt is Has for a path held as its parts.
func (p *InvalidTypePositions) HasAt(path PositionPath, fields ...string) bool {
	if p == nil {
		return false
	}
	_, ok := p.at[hashPositionAt(path, fields)]
	return ok
}

// EntriesAt is Entries for a path held as its parts.
func (p *InvalidTypePositions) EntriesAt(path PositionPath, fields ...string) int {
	if p == nil {
		return 0
	}
	return p.entries[hashPositionAt(path, fields)]
}

// InvalidTypePositions returns where the values are that r.Errors reports with
// [ErrInvalidType], or nil when there is none.
func (r *ParseResult) InvalidTypePositions() *InvalidTypePositions {
	return positionsOf(r.Errors)
}

func positionsOf(errs []error) *InvalidTypePositions {
	for _, err := range errs {
		if fault, ok := errors.AsType[*typeFault](err); ok {
			return fault.all
		}
	}
	return nil
}

// addPosition records the current position, which is a field or an entry. Each
// segment on the stack remembers its hash, so a long path is read once however
// many faults are under it.
func (f *faults) addPosition() {
	if f.positions == nil {
		f.positions = &InvalidTypePositions{at: map[positionHash]struct{}{}, entries: map[positionHash]int{}}
	}
	last := len(f.segs) - 1
	from := last
	for from > 0 && f.segs[from-1].hash == nil {
		from--
	}
	var h maphash.Hash
	if from > 0 {
		h = *f.segs[from-1].hash
	} else {
		h.SetSeed(positionSeed)
	}
	for i := from; i < last; i++ {
		f.segs[i].writeTo(&h, i == 0)
		upTo := h
		f.segs[i].hash = &upTo
	}
	f.positions.entries[positionHash(h.Sum64())]++
	f.segs[last].writeTo(&h, last == 0)
	f.positions.at[positionHash(h.Sum64())] = struct{}{}
}

// writeTo adds the segment to a path as the validator spells it.
func (s *faultSeg) writeTo(h *maphash.Hash, first bool) {
	if s.isIdx {
		_, _ = h.WriteString("[" + strconv.Itoa(s.idx) + "]")
		return
	}
	if !first {
		_ = h.WriteByte('.')
	}
	_, _ = h.WriteString(s.key)
}
