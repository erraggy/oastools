package parser

import (
	"errors"
	"strconv"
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

// positionHash is the FNV-1a hash of a path. The author of a document chooses how
// many values are wrong and how long the paths to them are, so what is kept for
// one has a fixed size. Two paths with one hash, like two positions with one path,
// can hide that a field is missing or count an entry of another object, but only
// in a document that is reported as invalid either way.
type positionHash uint64

const (
	emptyPath positionHash = 14695981039346656037
	fnvPrime  positionHash = 1099511628211
)

// with returns the hash of the path that s is added to.
func (h positionHash) with(s string) positionHash {
	for i := range len(s) {
		h = (h ^ positionHash(s[i])) * fnvPrime
	}
	return h
}

// Has reports whether the value at path had the wrong type.
func (p *InvalidTypePositions) Has(path string) bool {
	if p == nil {
		return false
	}
	_, ok := p.at[emptyPath.with(path)]
	return ok
}

// Entries returns how many entries of the object at path had the wrong type, not
// counting what is wrong inside an entry.
func (p *InvalidTypePositions) Entries(path string) int {
	if p == nil {
		return 0
	}
	return p.entries[emptyPath.with(path)]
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
	from := len(f.segs) - 1
	for from > 0 && !f.segs[from-1].hashed {
		from--
	}
	parent := emptyPath
	if from > 0 {
		parent = f.segs[from-1].hash
	}
	for i := from; ; i++ {
		s := &f.segs[i]
		switch {
		case s.isIdx:
			s.hash = parent.with("[" + strconv.Itoa(s.idx) + "]")
		case i == 0:
			s.hash = parent.with(s.key)
		default:
			s.hash = parent.with(".").with(s.key)
		}
		s.hashed = true
		if i == len(f.segs)-1 {
			f.positions.at[s.hash] = struct{}{}
			f.positions.entries[parent]++
			return
		}
		parent = s.hash
	}
}
