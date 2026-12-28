// text_scan.go reads every string of a document, map keys included, without
// writing the document out.

package converter

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"

	"github.com/erraggy/oastools/internal/yamlutil"
)

// scanDepthLimit is how many values deep eachString follows a document. A value
// built in Go can reach itself through a field no encoding writes, and has no
// end. A schema costs three values a level (a pointer, a struct and a map), so
// a written document nested some 3,300 schemas deep reaches the limit too.
const scanDepthLimit = 10000

// eachString calls visit with every string root holds: each string field, map
// key and value, and each string inside an interface, slice or array, through
// pointers. Unexported fields are skipped, since no encoding writes them.
//
// It allocates per level of map nesting and per map type at that level, never
// per value, so a document costs what its deepest nesting does.
//
// It reports false when it stopped at scanDepthLimit, having visited only some
// of the strings.
func eachString(root any, visit func(string)) (complete bool) {
	s := &stringScan{visit: visit}
	s.value(reflect.ValueOf(root))
	return !s.cut
}

type stringScan struct {
	visit func(string)
	// levels holds, for each depth of map nesting, an iterator and the values a
	// key and an entry are copied into, which a map iteration would otherwise
	// allocate for each entry.
	levels []*scanLevel
	depth  int
	// nesting counts the values being followed, and cut records that it reached
	// scanDepthLimit.
	nesting int
	cut     bool
}

type scanLevel struct {
	iter  reflect.MapIter
	slots []scanSlot
}

// scanSlot holds a settable key and value of one map type.
type scanSlot struct {
	typ        reflect.Type
	key, value reflect.Value
}

func (s *stringScan) value(v reflect.Value) {
	if s.cut {
		return
	}
	if s.nesting == scanDepthLimit {
		s.cut = true
		return
	}
	s.nesting++
	switch v.Kind() {
	case reflect.String:
		s.visit(v.String())
	case reflect.Pointer, reflect.Interface:
		if !v.IsNil() {
			s.value(v.Elem())
		}
	case reflect.Struct:
		for i := range v.NumField() {
			if field := v.Field(i); field.CanInterface() {
				s.value(field)
			}
		}
	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			s.value(v.Index(i))
		}
	case reflect.Map:
		if v.Len() > 0 {
			s.entries(v)
		}
	}
	s.nesting--
}

func (s *stringScan) entries(m reflect.Value) {
	if s.depth == len(s.levels) {
		s.levels = append(s.levels, &scanLevel{})
	}
	level := s.levels[s.depth]
	slot := level.slot(m.Type())
	s.depth++
	level.iter.Reset(m)
	for level.iter.Next() {
		slot.key.SetIterKey(&level.iter)
		slot.value.SetIterValue(&level.iter)
		s.value(slot.key)
		s.value(slot.value)
	}
	level.iter.Reset(reflect.Value{})
	s.depth--
}

func (l *scanLevel) slot(typ reflect.Type) scanSlot {
	for _, slot := range l.slots {
		if slot.typ == typ {
			return slot
		}
	}
	slot := scanSlot{
		typ:   typ,
		key:   reflect.New(typ.Key()).Elem(),
		value: reflect.New(typ.Elem()).Elem(),
	}
	l.slots = append(l.slots, slot)
	return slot
}

// usedNumbers is what follows a prefix in the text of a document: whether the
// prefix occurs at all, and each number written right after it and closed by an
// end.
type usedNumbers struct {
	occurs  bool
	numbers map[int]bool
}

// maxNumberDigits is the longest number usedNumbers reads. A document would have
// to hold a billion shorter ones for a longer one to be given out.
const maxNumberDigits = 9

// read adds what text holds. The scan resumes after each match, so prefix must
// not overlap itself: no proper suffix of it may also be its prefix.
func (u *usedNumbers) read(text, prefix, end string) {
	for {
		_, after, found := strings.Cut(text, prefix)
		if !found {
			return
		}
		text, u.occurs = after, true
		digits := 0
		for digits < len(text) && text[digits] >= '0' && text[digits] <= '9' {
			digits++
		}
		if digits > maxNumberDigits || !strings.HasPrefix(text[digits:], end) {
			continue
		}
		// One with a zero before it is counted as the number without it, which
		// passes over a number that could have been used and is no harm.
		number, err := strconv.Atoi(text[:digits])
		if err != nil { // no digits
			continue
		}
		if u.numbers == nil {
			u.numbers = make(map[int]bool)
		}
		u.numbers[number] = true
	}
}

// unused returns prefix itself where the text does not hold it, and otherwise
// prefix, the first number the text does not have there, and end.
func (u *usedNumbers) unused(prefix, end string) string {
	if !u.occurs {
		return prefix
	}
	number := 0
	for u.numbers[number] {
		number++
	}
	return prefix + strconv.Itoa(number) + end
}

// unusedPrefixes returns each of prefixes, followed where a string of doc holds
// it by a number and its end, such that no string of doc holds what is returned.
// A prefix must not overlap itself (no proper suffix of it is also its prefix),
// since usedNumbers resumes after each match; both prefixes the converter passes
// satisfy this.
//
// What is returned is short whatever doc holds. It is written once for each deep
// $ref, and a message quotes text over a certain length in part (see quotedRef),
// so a longer placeholder would be cut before the $ref it stands for is put back.
//
// A document eachString cannot read to its end is read as it is written, which
// holds every string a conversion can meet. What the scan read before it
// stopped is left out, since which strings those are depends on map order.
func unusedPrefixes(doc any, prefixes, ends [2]string) [2]string {
	var used [2]usedNumbers
	read := func(text string) {
		for i, prefix := range prefixes {
			used[i].read(text, prefix, ends[i])
		}
	}
	if !eachString(doc, read) {
		used = [2]usedNumbers{}
		read(writtenText(doc))
	}
	var out [2]string
	for i, prefix := range prefixes {
		out[i] = used[i].unused(prefix, ends[i])
	}
	return out
}

// writtenText returns doc as JSON writes it, or as YAML does where JSON cannot
// (see [decodedValue]), and nothing where neither can.
func writtenText(doc any) string {
	data, err := json.Marshal(doc)
	if err != nil {
		data, err = yamlutil.Marshal(doc)
	}
	if err != nil {
		return ""
	}
	return string(data)
}
