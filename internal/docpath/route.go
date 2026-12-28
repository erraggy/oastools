package docpath

import (
	"cmp"
	"hash/maphash"
	"strconv"
	"strings"

	"github.com/erraggy/oastools/internal/stringutil"
)

// Route is a path as the steps that lead to it, each holding the one before.
// A step costs a few words whatever the names above it are, where the text of
// the path costs every one of those names again, so code that hands a place
// down to everything below it hands down a Route and writes the text
// ([Route.String]) only where something keeps it.
//
// A Route is a value and is never changed: every method that takes a step
// returns a new Route and leaves the one it was called on as it was, so a Route
// may be kept, and used for several places below it, as a string may. It is
// written as a [Path] is: steps joined by dots, a key after its field and a
// dot, a position after its field in brackets. The zero Route writes "".
//
// Two Routes cannot be compared with ==, which would tell apart two Routes to
// one place.
type Route struct {
	_    [0]func() // makes a use of == or of a Route as a map key a compile error
	last *routeStep
}

// routeStep is one step of a Route. It is never changed once made.
type routeStep struct {
	up  *routeStep
	seg segment
	// glued is set for a step written right after the one before, with no dot.
	glued bool
	// size is the length of the text of the route that ends with this step.
	size int
}

// textOnly is the at of a segment that writes its field as it is. A Route
// alone has one.
const textOnly = fieldAndKey - 1

// RouteOf returns the Route that writes base, text that is already a path or
// the start of one. An empty base is the zero Route.
func RouteOf(base string) Route {
	return Route{}.Text(base)
}

// RouteOfKeys returns the Route that writes keys joined by dots, each as [Route.Key]
// takes it. It keeps none of the slice.
func RouteOfKeys(keys []string) Route {
	if len(keys) == 0 {
		return Route{}
	}
	steps := make([]routeStep, len(keys))
	for i, key := range keys {
		steps[i] = routeStep{seg: segment{key: key, at: keyOnly}, size: len(key)}
		if i > 0 {
			steps[i].up = &steps[i-1]
			steps[i].size += steps[i-1].size + 1
		}
	}
	return Route{last: &steps[len(keys)-1]}
}

// IsZero reports whether the Route has no step, and so writes "".
func (r Route) IsZero() bool { return r.last == nil }

// Len returns the length of the text [Route.String] writes, without writing it.
func (r Route) Len() int {
	if r.last == nil {
		return 0
	}
	return r.last.size
}

// Same reports whether the two are one Route: other is r or a copy of it. Two
// Routes made apart are not, though they may write the same text.
func (r Route) Same(other Route) bool { return r.last == other.last }

// Is reports whether the text of the Route is that of parts one after another,
// without writing either.
func (r Route) Is(parts ...string) bool {
	size := 0
	for _, part := range parts {
		size += len(part)
	}
	if r.Len() != size {
		return false
	}
	reader := r.reader()
	piece := reader.next()
	for _, part := range parts {
		for part != "" {
			n := min(len(piece), len(part))
			if piece[:n] != part[:n] {
				return false
			}
			piece, part = piece[n:], part[n:]
			if piece == "" {
				piece = reader.next()
			}
		}
	}
	return true
}

// After returns what the Route writes after base, and whether it was made from
// base by taking steps, or is base itself.
func (r Route) After(base Route) (rest string, ok bool) {
	count := 0
	at := r.last
	for ; at != nil && at != base.last; at = at.up {
		count++
	}
	if at != base.last {
		return "", false
	}
	reader := r.reader()
	for range reader.count - count {
		reader.skip()
	}
	var b strings.Builder
	b.Grow(r.Len() - base.Len())
	for piece := reader.next(); piece != ""; piece = reader.next() {
		b.WriteString(piece)
	}
	return b.String(), true
}

// Field takes the step to a fixed field, such as items or responses.
func (r Route) Field(name string) Route {
	return r.step(segment{field: name, at: fieldOnly}, false)
}

// Key takes the step to a key the document's author chose, written exactly as
// given.
func (r Route) Key(key string) Route {
	return r.step(segment{key: key, at: keyOnly}, false)
}

// Child takes the step to a key under a field, written field.key. An empty key
// is still written, after its dot.
func (r Route) Child(field, key string) Route {
	return r.step(segment{field: field, key: key, at: fieldAndKey}, false)
}

// At takes the step to a position in the list a field holds, written field[i].
// A negative i names no position and writes the field alone.
func (r Route) At(field string, i int) Route {
	return r.step(segment{field: field, at: max(i, fieldOnly)}, false)
}

// Index takes the step to a position in the list the Route stands at, written
// [i] right after it, with no dot. A negative i names no position, and the
// Route is returned as it is.
func (r Route) Index(i int) Route {
	if i < 0 {
		return r
	}
	return r.step(segment{at: i}, true)
}

// Text takes a step that writes text right after the Route, with no dot. Empty
// text is no step.
func (r Route) Text(text string) Route {
	if text == "" {
		return r
	}
	return r.step(segment{field: text, at: textOnly}, true)
}

// Join takes every step of under, the first after a dot. Joined to the zero
// Route, or with it, the other is returned as it is.
func (r Route) Join(under Route) Route {
	switch {
	case under.last == nil:
		return r
	case r.last == nil:
		return under
	}
	count := 0
	for s := under.last; s != nil; s = s.up {
		count++
	}
	steps := make([]routeStep, count)
	for i, s := count-1, under.last; i >= 0; i, s = i-1, s.up {
		steps[i] = *s
		steps[i].size += r.last.size + 1
		if i > 0 {
			steps[i].up = &steps[i-1]
		}
	}
	steps[0].up, steps[0].glued = r.last, false
	return Route{last: &steps[count-1]}
}

func (r Route) step(seg segment, glued bool) Route {
	size := seg.routeLen()
	if r.last != nil {
		size += r.last.size
		if !glued {
			size++
		}
	}
	return Route{last: &routeStep{up: r.last, seg: seg, glued: glued, size: size}}
}

// routeLen is the length a Route writes for a segment, which may be text.
func (s *segment) routeLen() int {
	if s.at == textOnly {
		return len(s.field)
	}
	return s.len()
}

// String writes the path. It builds the text on every call.
func (r Route) String() string {
	if r.last == nil {
		return ""
	}
	if r.last.up == nil {
		switch s := &r.last.seg; s.at {
		case fieldOnly, textOnly:
			return s.field
		case keyOnly:
			return s.key
		}
	}
	var b strings.Builder
	b.Grow(r.last.size)
	reader := r.reader()
	for piece := reader.next(); piece != ""; piece = reader.next() {
		b.WriteString(piece)
	}
	return b.String()
}

// WriteHash adds the text of the path to a hash, without building it.
func (r Route) WriteHash(h *maphash.Hash) {
	reader := r.reader()
	for piece := reader.next(); piece != ""; piece = reader.next() {
		_, _ = h.WriteString(piece)
	}
}

// Quoted returns the path as a message may quote it, which is what
// [stringutil.QuotedPath] returns for its text: whole when it is short, and
// otherwise its start and its end. Of a long path only those are written.
func (r Route) Quoted() string {
	size := r.Len()
	if size <= stringutil.MaxQuotedPath {
		return r.String()
	}
	const half = stringutil.MaxQuotedPath / 2
	var ends [2 * half]byte
	head, tail := ends[:0], ends[half:half]
	reader := r.reader()
	at := 0
	for piece := reader.next(); piece != ""; piece = reader.next() {
		if at < half {
			head = append(head, piece[:min(len(piece), half-at)]...)
		}
		if from := size - half - at; from < len(piece) {
			tail = append(tail, piece[max(from, 0):]...)
		}
		at += len(piece)
	}
	return strings.ToValidUTF8(string(head), "") + "..." + strings.ToValidUTF8(string(tail), "")
}

// Compare returns what [Compare] returns for the text of the Route and text,
// without writing the Route: a caller that holds the last path a list keeps
// learns from it whether this one can still be among them.
func (r Route) Compare(text string) int {
	size := r.Len()
	reader := r.reader()
	// same is how many bytes the two begin with alike, and rest what the Route
	// writes from there on.
	same := 0
	piece := reader.next()
	for piece != "" && same < len(text) {
		n := Same(piece, text[same:], 0)
		same += n
		if n < len(piece) {
			piece = piece[n:]
			break
		}
		piece = reader.next()
	}
	rest := routeRest{piece, reader}
	if same == size && same == len(text) {
		return 0
	}
	// As CompareFrom does, go back to where the digits before the difference
	// begin: they may be the start of an index that goes on. Both hold them.
	start := same
	for start > 0 && isASCIIDigit(text[start-1]) {
		start--
	}
	if start >= size || start >= len(text) {
		return cmp.Compare(size, len(text))
	}
	afterBracket := start > 0 && text[start-1] == '['
	// The run of digits each has from start, and whether a ] closes it.
	digitsR, closedR := rest.digits()
	digitsR += same - start
	end := same
	for end < len(text) && isASCIIDigit(text[end]) {
		end++
	}
	digitsT := end - start
	closedT := end < len(text) && text[end] == ']'
	indexR := afterBracket && digitsR > 0 && closedR
	indexT := afterBracket && digitsT > 0 && closedT
	switch {
	case indexR && indexT:
		return r.compareIndexes(text, rest, start, same, digitsR, digitsT)
	case indexR:
		// The Route has an index where text has a byte that begins none.
		if text[start] < '0' {
			return 1
		}
		return -1
	case indexT:
		first := text[start]
		if start == same {
			first = rest.first()
		}
		if first < '0' {
			return -1
		}
		return 1
	}
	// Byte by byte from here, and the bytes before the difference are alike.
	if same >= size || same >= len(text) {
		return cmp.Compare(size, len(text))
	}
	return cmp.Compare(rest.first(), text[same])
}

// compareIndexes compares the index the Route has at start with the one text
// has there, by number and then by their digits. The two are alike up to same,
// the Route goes on with rest, and each has that many digits.
func (r Route) compareIndexes(text string, rest routeRest, start, same, digitsR, digitsT int) int {
	// Leading zeros: those both have, and then those each has after same when
	// the digits both have are all zeros.
	zeros := 0
	for start+zeros < same && text[start+zeros] == '0' {
		zeros++
	}
	zerosR, zerosT := zeros, zeros
	if start+zeros == same {
		zerosR += rest.zeros()
		for start+zerosT < start+digitsT && text[start+zerosT] == '0' {
			zerosT++
		}
	}
	if c := cmp.Compare(digitsR-zerosR, digitsT-zerosT); c != 0 {
		return c
	}
	if zerosR != zerosT {
		// The digits that count begin after same in both, at places of their own.
		if c := rest.compareDigits(zerosR-(same-start), text[start+zerosT:start+digitsT]); c != 0 {
			return c
		}
	}
	// The same number: the digits decide, and they differ at same or one ends there.
	if same-start == digitsR || same-start == digitsT {
		if c := cmp.Compare(digitsR, digitsT); c != 0 {
			return c
		}
		// Both indexes end at same, alike, which the difference there rules out.
		return Compare(r.String(), text)
	}
	return cmp.Compare(rest.first(), text[same])
}

// routeRest is what a Route writes from some byte on: the rest of one piece and
// the pieces after it. It is a value, so a copy reads the same bytes again.
type routeRest struct {
	piece  string
	reader routeReader
}

// first returns the first byte, or 0 when there is none.
func (rest routeRest) first() byte {
	if rest.piece == "" {
		return 0
	}
	return rest.piece[0]
}

// digits counts the digits the rest begins with, and reports whether a ]
// follows them.
func (rest routeRest) digits() (count int, closed bool) {
	for piece := rest.piece; piece != ""; piece = rest.reader.next() {
		for i := range len(piece) {
			if !isASCIIDigit(piece[i]) {
				return count, piece[i] == ']'
			}
			count++
		}
	}
	return count, false
}

// zeros counts the zeros the rest begins with.
func (rest routeRest) zeros() int {
	count := 0
	for piece := rest.piece; piece != ""; piece = rest.reader.next() {
		for i := range len(piece) {
			if piece[i] != '0' {
				return count
			}
			count++
		}
	}
	return count
}

// compareDigits compares the bytes of the rest after the first skip with
// digits, of which the rest has at least as many.
func (rest routeRest) compareDigits(skip int, digits string) int {
	at := 0
	for piece := rest.piece; piece != "" && at < len(digits); piece = rest.reader.next() {
		if skip >= len(piece) {
			skip -= len(piece)
			continue
		}
		piece, skip = piece[skip:], 0
		n := min(len(piece), len(digits)-at)
		if c := strings.Compare(piece[:n], digits[at:at+n]); c != 0 {
			return c
		}
		at += n
	}
	return 0
}

// usualRouteDepth is how many steps of a route are read without an allocation.
const usualRouteDepth = 32

// routeReader gives the text of a Route a piece at a time, from the start. It
// is a value: a copy goes on from where the original stood.
type routeReader struct {
	near  [usualRouteDepth]*routeStep
	far   []*routeStep
	count int
	// step and part say which piece is next.
	step, part int
}

// reader returns a reader at the start of the Route's text.
func (r Route) reader() routeReader {
	var reader routeReader
	for s := r.last; s != nil; s = s.up {
		reader.count++
	}
	steps := reader.near[:]
	if reader.count > len(steps) {
		reader.far = make([]*routeStep, reader.count)
		steps = reader.far
	}
	at := reader.count
	for s := r.last; s != nil; s = s.up {
		at--
		steps[at] = s
	}
	return reader
}

// skip passes over the step that is next.
func (reader *routeReader) skip() { reader.step, reader.part = reader.step+1, 0 }

// next returns the next piece that is not empty, or "" after the last one.
func (reader *routeReader) next() string {
	steps := reader.near[:]
	if reader.far != nil {
		steps = reader.far
	}
	for reader.step < reader.count {
		s := steps[reader.step]
		pieces := s.pieces(reader.step == 0)
		for reader.part < len(pieces) {
			piece := pieces[reader.part]
			reader.part++
			if piece != "" {
				return piece
			}
		}
		reader.skip()
	}
	return ""
}

// pieces is what a step writes, in the strings it is made of. The first step
// of a route has no dot before it.
func (s *routeStep) pieces(first bool) [5]string {
	dot := "."
	if first || s.glued {
		dot = ""
	}
	switch seg := &s.seg; seg.at {
	case fieldOnly, textOnly:
		return [5]string{dot, seg.field}
	case keyOnly:
		return [5]string{dot, seg.key}
	case fieldAndKey:
		return [5]string{dot, seg.field, ".", seg.key}
	default:
		return [5]string{dot, seg.field, "[", strconv.Itoa(seg.at), "]"}
	}
}
