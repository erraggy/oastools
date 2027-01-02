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
//
// A walk that hands a Route down and does not keep it allocates nothing for its
// steps, which then stay on the stack. That holds because the methods that take
// a step are small enough to be inlined, and because none of the others keeps a
// step, or returns a string a step holds. Reading a step that holds a position
// of 100 or more writes its digits, which is a small allocation each time.
type Route struct {
	_    [0]func() // makes a use of == or of a Route as a map key a compile error
	last *routeStep
}

// routeStep is one step of a Route. What it writes is never changed once made.
type routeStep struct {
	up  *routeStep
	seg segment
	// glued is set for a step written right after the one before, with no dot.
	glued bool
	// hashed is the state [Route.PositionHash] kept for the path up to here.
	hashed *maphash.Hash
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
		steps[i] = routeStep{seg: segment{key: key, at: keyOnly}}
		if i > 0 {
			steps[i].up = &steps[i-1]
		}
	}
	return Route{last: &steps[len(keys)-1]}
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
	// Both are read from the end: part is the last of parts not yet matched
	// whole, and left how much of it is not.
	part := len(parts) - 1
	left := 0
	if part >= 0 {
		left = len(parts[part])
	}
	for s := r.last; s != nil; s = s.up {
		pieces := s.pieces()
		for i := len(pieces) - 1; i >= 0; i-- {
			piece := pieces[i]
			for piece != "" {
				for left == 0 {
					part--
					left = len(parts[part])
				}
				n := min(len(piece), left)
				if piece[len(piece)-n:] != parts[part][left-n:left] {
					return false
				}
				piece, left = piece[:len(piece)-n], left-n
			}
		}
	}
	return true
}

// After returns what the Route writes after base, and whether it was made from
// base by taking steps, or is base itself.
func (r Route) After(base Route) (rest string, ok bool) {
	size := 0
	at := r.last
	for ; at != nil && at != base.last; at = at.up {
		size += at.len()
	}
	if at != base.last {
		return "", false
	}
	if size == 0 {
		return "", true
	}
	var b strings.Builder
	b.Grow(size)
	r.last.writeString(&b, base.last)
	return b.String(), true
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
		steps[i].hashed = nil // its path is another one here
		if i > 0 {
			steps[i].up = &steps[i-1]
		}
	}
	steps[0].up, steps[0].glued = r.last, false
	return Route{last: &steps[count-1]}
}

// IsZero reports whether the Route has no step, and so writes "".
func (r Route) IsZero() bool { return r.last == nil }

// Len returns the length of the text [Route.String] writes, without writing it.
func (r Route) Len() int {
	size := 0
	for s := r.last; s != nil; s = s.up {
		size += s.len()
	}
	return size
}

// Field takes the step to a fixed field, such as items or responses.
func (r Route) Field(name string) Route {
	return Route{last: &routeStep{up: r.last, seg: segment{field: name, at: fieldOnly}}}
}

// Key takes the step to a key the document's author chose, written exactly as
// given.
func (r Route) Key(key string) Route {
	return Route{last: &routeStep{up: r.last, seg: segment{key: key, at: keyOnly}}}
}

// Child takes the step to a key under a field, written field.key. An empty key
// is still written, after its dot.
func (r Route) Child(field, key string) Route {
	return Route{last: &routeStep{up: r.last, seg: segment{field: field, key: key, at: fieldAndKey}}}
}

// OperationAt takes the step from a path item to the operation op, which
// parser.GetOperations returned under the key method. additional is what the
// path item holds under additionalOperations: an operation found there is one
// step below that field, and any other is under its method. It writes what
// parser.OperationPathSegment returns, and joins no text for it.
func OperationAt[Op any](item Route, additional map[string]*Op, method string, op *Op) Route {
	if op != nil && additional[method] == op {
		return item.Child("additionalOperations", method)
	}
	return item.Key(method)
}

// At takes the step to a position in the list a field holds, written field[i].
// A negative i names no position and writes the field alone.
func (r Route) At(field string, i int) Route {
	return Route{last: &routeStep{up: r.last, seg: segment{field: field, at: max(i, fieldOnly)}}}
}

// Index takes the step to a position in the list the Route stands at, written
// [i] right after it, with no dot. A negative i names no position, and the
// Route is returned as it is.
func (r Route) Index(i int) Route {
	if i < 0 {
		return r
	}
	return Route{last: &routeStep{up: r.last, seg: segment{at: i}, glued: true}}
}

// Text takes a step that writes text right after the Route, with no dot. Empty
// text is no step.
func (r Route) Text(text string) Route {
	if text == "" {
		return r
	}
	return Route{last: &routeStep{up: r.last, seg: segment{field: text, at: textOnly}, glued: true}}
}

// routeLen is the length a Route writes for a segment, which may be text.
func (s *segment) routeLen() int {
	if s.at == textOnly {
		return len(s.field)
	}
	return s.len()
}

// hasDot reports whether the step writes a dot before its segment, which the
// first step of a route does not.
func (s *routeStep) hasDot() bool { return !s.glued && s.up != nil }

// len is the length of what the step writes.
func (s *routeStep) len() int {
	if s.hasDot() {
		return s.seg.routeLen() + 1
	}
	return s.seg.routeLen()
}

// String writes the path. It builds the text on every call.
func (r Route) String() string {
	size := r.Len()
	if size == 0 {
		return ""
	}
	var b strings.Builder
	b.Grow(size)
	r.last.writeString(&b, nil)
	return b.String()
}

// writeString writes what the step and those before it write, of the steps
// below after: of every step when that is nil. A route of more steps than are
// held at once is written a stretch at a time, the first first, so that no step
// is put in a list, which would move every step to the heap.
func (s *routeStep) writeString(b *strings.Builder, after *routeStep) {
	near, from, before := s.nearSteps(after)
	if before != after {
		before.writeString(b, after)
	}
	for _, step := range near[from:] {
		for _, piece := range step.pieces() {
			b.WriteString(piece)
		}
	}
}

// WriteHash adds the text of the path to a hash, without writing that text.
func (r Route) WriteHash(h *maphash.Hash) { r.last.writeHash(h, nil) }

// writeHash is writeString for a hash, of the steps below after: of every step
// when that is nil.
func (s *routeStep) writeHash(h *maphash.Hash, after *routeStep) {
	near, from, before := s.nearSteps(after)
	if before != after {
		before.writeHash(h, after)
	}
	for _, step := range near[from:] {
		for _, piece := range step.pieces() {
			_, _ = h.WriteString(piece)
		}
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
	var head, tail [half]byte
	end := size
	for s := r.last; s != nil; s = s.up {
		pieces := s.pieces()
		for i := len(pieces) - 1; i >= 0; i-- {
			piece := pieces[i]
			at := end - len(piece)
			if at < half {
				copy(head[at:], piece)
			}
			if from := size - half; end > from {
				copy(tail[max(at-from, 0):], piece[max(from-at, 0):])
			}
			end = at
		}
	}
	return strings.ToValidUTF8(string(head[:]), "") + "..." + strings.ToValidUTF8(string(tail[:]), "")
}

// Compare returns what [Compare] returns for the text of the Route and text,
// without writing the Route: a caller that holds the last path a list keeps
// learns from it whether this one can still be among them.
func (r Route) Compare(text string) int {
	size := r.Len()
	// same is how many bytes the two begin with alike, and rest what the Route
	// writes from there on. The pieces are read from the last to the first, so
	// the difference found last is the first one.
	same, rest := min(size, len(text)), routeRest{last: r.last}
	end := size
	for s := r.last; s != nil; s = s.up {
		pieces := s.pieces()
		for part := len(pieces) - 1; part >= 0; part-- {
			piece := pieces[part]
			at := end - len(piece)
			end = at
			if at > len(text) || piece == "" {
				continue
			}
			facing := text[at:min(at+len(piece), len(text))]
			if facing == piece {
				continue
			}
			n := Same(piece, facing, 0)
			same, rest = at+n, routeRest{piece: piece[n:], step: s, part: part, last: r.last}
		}
	}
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
	end = same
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

// routeRest is what a Route writes from some byte on: the rest of one piece, which
// is one part of what a step writes, and the pieces after it. It is a value, so a
// copy reads the same bytes again.
type routeRest struct {
	piece string
	step  *routeStep
	part  int
	// last is the last step of the Route.
	last *routeStep
}

// next returns the rest after its piece. Its piece is empty at the end of the
// Route alone.
func (rest routeRest) next() routeRest {
	for rest.step != nil {
		pieces := rest.step.pieces()
		for part := rest.part + 1; part < len(pieces); part++ {
			if pieces[part] != "" {
				rest.piece, rest.part = pieces[part], part
				return rest
			}
		}
		after := rest.last
		for after != nil && after.up != rest.step {
			after = after.up
		}
		rest.step, rest.part = after, -1
	}
	return routeRest{}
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
	for ; rest.piece != ""; rest = rest.next() {
		piece := rest.piece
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
	for ; rest.piece != ""; rest = rest.next() {
		piece := rest.piece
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
	for ; rest.piece != "" && at < len(digits); rest = rest.next() {
		piece := rest.piece
		if skip >= len(piece) {
			skip -= len(piece)
			continue
		}
		piece, skip = piece[skip:], 0
		n := min(len(piece), len(digits)-at)
		if c := cmp.Compare(piece[:n], digits[at:at+n]); c != 0 {
			return c
		}
		at += n
	}
	return 0
}

// usualRouteDepth is how many steps of a route are held in order at once, which
// is more than most routes have.
const usualRouteDepth = 32

// nearSteps returns the step and those right before it in the order they are
// written, from the index from on, and the step before them all. It goes no
// further up than after, which is what before is once every step below it is in
// the array.
func (s *routeStep) nearSteps(after *routeStep) (near [usualRouteDepth]*routeStep, from int, before *routeStep) {
	from = len(near)
	for ; s != after && from > 0; s = s.up {
		from--
		near[from] = s
	}
	return near, from, s
}

// pieces is what a step writes, in the strings it is made of.
func (s *routeStep) pieces() [5]string {
	dot := ""
	if s.hasDot() {
		dot = "."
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

// CompareText orders two Routes by the bytes of the text each writes, as
// strings.Compare orders the two texts, without writing either. What the two
// have in common because one was made from the other, or both from a third, is
// not read.
func (r Route) CompareText(other Route) int {
	a, b := r.last, other.last
	depthA, depthB := a.depth(), b.depth()
	var nearA, nearB [usualRouteDepth]*routeStep
	stepsA, stepsB := nearA[:0], nearB[:0]
	for a != b {
		if depthA >= depthB {
			stepsA, a = append(stepsA, a), a.up
			depthA--
		} else {
			stepsB, b = append(stepsB, b), b.up
			depthB--
		}
	}
	var textA, textB string
	restA, restB := routeText{steps: stepsA}, routeText{steps: stepsB}
	for {
		if textA == "" {
			textA = restA.next()
		}
		if textB == "" {
			textB = restB.next()
		}
		if textA == "" || textB == "" {
			return cmp.Compare(len(textA), len(textB))
		}
		n := min(len(textA), len(textB))
		if c := strings.Compare(textA[:n], textB[:n]); c != 0 {
			return c
		}
		textA, textB = textA[n:], textB[n:]
	}
}

// depth is how many steps there are down to this one.
func (s *routeStep) depth() int {
	depth := 0
	for ; s != nil; s = s.up {
		depth++
	}
	return depth
}

// routeText gives out the text of steps, listed from the last one up, a piece at
// a time.
type routeText struct {
	steps  []*routeStep
	pieces [5]string
	at     int
}

// next returns the next piece that is not empty, or "" at the end.
func (t *routeText) next() string {
	for {
		for t.at > 0 {
			piece := t.pieces[len(t.pieces)-t.at]
			t.at--
			if piece != "" {
				return piece
			}
		}
		if len(t.steps) == 0 {
			return ""
		}
		last := len(t.steps) - 1
		t.pieces, t.at, t.steps = t.steps[last].pieces(), len(t.pieces), t.steps[:last]
	}
}
