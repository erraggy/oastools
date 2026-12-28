// type_faults.go asks where the parser found a value of the wrong type.

package validator

import (
	"hash/maphash"

	"github.com/erraggy/oastools/internal/docpath"
)

// faultPlace is a path as [parser.PositionPath] reads it: the state of a hash that
// has read the whole of it, and its length.
type faultPlace struct {
	hash maphash.Hash
	size int
}

// WriteHash gives h, which has read nothing, what the path writes.
func (p *faultPlace) WriteHash(h *maphash.Hash) { *h = p.hash }
func (p *faultPlace) Len() int                  { return p.size }

// placeOf reads path into the run's place. A Route handed over as the interface
// itself would be allocated, and with it every step of every walk that asks, in
// a document with no fault too.
func (v *Validator) placeOf(path docpath.Route) *faultPlace {
	v.faultPlace = faultPlace{hash: path.PositionHash(), size: path.Len()}
	return &v.faultPlace
}

// hasTypeFault reports whether the value at path, or the one fields lead to from
// there, had the wrong type, so that the parser left it out and reported it.
func (v *Validator) hasTypeFault(path docpath.Route, fields ...string) bool {
	return v.typeFaults != nil && v.typeFaults.HasAt(v.placeOf(path), fields...)
}

// faultEntries returns how many entries of the map that fields lead to from path
// had the wrong type.
func (v *Validator) faultEntries(path docpath.Route, fields ...string) int {
	if v.typeFaults == nil {
		return 0
	}
	return v.typeFaults.EntriesAt(v.placeOf(path), fields...)
}
