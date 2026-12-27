package docpath

import "strings"

// Places remembers where a walk stood at some of the nodes it visited, for a
// caller that goes back to them after the walk. A string for each would hold
// every key on the way to it, so thousands of places under one long key would
// hold that key thousands of times. Places holds each segment once however many
// places are below it, and the text is written when [Place.String] is called.
//
// A Places belongs to one walk with one [Path].
type Places struct {
	base  string
	steps []keptStep
}

// keptStep is a segment and the index of the step it is under, or -1.
type keptStep struct {
	up  int
	seg segment
}

// PlacesUnder returns a Places whose places are written under base, as
// [Path.Under] writes a path.
func PlacesUnder(base string) *Places { return &Places{base: base} }

// Place is where a walk stood.
type Place struct {
	in *Places
	at int
}

// Keep returns the place p describes now. p may move on afterwards. The path
// remembers which of its segments are kept, and not where, so every call for a
// path that holds a segment is on one and the same Places.
func (in *Places) Keep(p *Path) Place {
	at := -1
	if p != nil {
		if n := len(p.kept); n > 0 {
			at = p.kept[n-1]
		}
		for _, seg := range p.segs[len(p.kept):] {
			in.steps = append(in.steps, keptStep{at, seg})
			at = len(in.steps) - 1
			p.kept = append(p.kept, at)
		}
	}
	return Place{in, at}
}

// String writes the place as [Path.Under] wrote the path under the base when it
// was kept.
func (p Place) String() string {
	if p.at < 0 {
		return p.in.base
	}
	var few [16]int
	way := few[:0]
	size := len(p.in.base)
	for at := p.at; at >= 0; at = p.in.steps[at].up {
		way = append(way, at)
		size += 1 + p.in.steps[at].seg.len()
	}
	var b strings.Builder
	b.Grow(size)
	b.WriteString(p.in.base)
	for i := len(way) - 1; i >= 0; i-- {
		b.WriteByte('.')
		p.in.steps[way[i]].seg.write(&b)
	}
	return b.String()
}
