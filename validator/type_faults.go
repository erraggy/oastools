// type_faults.go asks where the parser found a value of the wrong type.

package validator

import (
	"hash/maphash"

	"github.com/erraggy/oastools/internal/docpath"
)

// pathText is the text of a path as [parser.PositionPath] reads it.
type pathText []byte

func (p *pathText) WriteHash(h *maphash.Hash) { _, _ = h.Write(*p) }
func (p *pathText) Len() int                  { return len(*p) }

// writePath writes path in the run's buffer. A Route handed over as the interface
// itself would be allocated, and with it every step of every walk that asks, in
// a document with no fault too.
func (v *Validator) writePath(path docpath.Route) *pathText {
	v.faultPath = path.AppendTo(v.faultPath[:0])
	return &v.faultPath
}

// hasTypeFault reports whether the value at path, or the one fields lead to from
// there, had the wrong type, so that the parser left it out and reported it.
func (v *Validator) hasTypeFault(path docpath.Route, fields ...string) bool {
	return v.typeFaults != nil && v.typeFaults.HasAt(v.writePath(path), fields...)
}

// faultEntries returns how many entries of the map that fields lead to from path
// had the wrong type.
func (v *Validator) faultEntries(path docpath.Route, fields ...string) int {
	if v.typeFaults == nil {
		return 0
	}
	return v.typeFaults.EntriesAt(v.writePath(path), fields...)
}
