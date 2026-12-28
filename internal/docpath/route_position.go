package docpath

import "hash/maphash"

// PositionSeed is the seed of every hash [Route.PositionHash] returns. A hash of
// a path as text that is to be compared with one takes it too.
var PositionSeed = maphash.MakeSeed()

// minKeptHash is how much of a path is read before the state of its hash is
// kept, which costs an allocation. Less is read again as fast.
const minKeptHash = 1024

// PositionHash returns the state of a hash that was given the text of the path.
// It is for asking about many places of one document: the state is kept in the
// first step at which that much was read, and from there again, so asking about
// a place reads less than minKeptHash bytes of what is above it, beside the steps
// no question went through before, however long the names there are.
//
// It writes to steps of the Route, which other Routes made from the same base
// share. All of those belong to one goroutine once it is called.
func (r Route) PositionHash() maphash.Hash {
	var h maphash.Hash
	h.SetSeed(PositionSeed)
	r.last.writePosition(&h)
	return h
}

// writePosition gives h, which has read nothing, the text of the step and those
// before it, and keeps the states that are due on the way.
func (s *routeStep) writePosition(h *maphash.Hash) {
	for {
		// kept is the nearest step with a state, and unread the length of what
		// follows it.
		kept, unread := s, 0
		for kept != nil && kept.hashed == nil {
			unread += kept.len()
			kept = kept.up
		}
		if kept != nil {
			*h = *kept.hashed
		}
		if unread < minKeptHash {
			s.writeHash(h, kept)
			return
		}
		due := s
		for step := s; step != kept && unread >= minKeptHash; step = step.up {
			due = step
			unread -= step.len()
		}
		due.writeHash(h, kept)
		state := *h
		due.hashed = &state
	}
}
