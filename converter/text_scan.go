// text_scan.go reads every string of a document, map keys included, without
// writing the document out.

package converter

import (
	"reflect"
	"strings"
)

// eachString calls visit with every string root holds: each string field, map
// key and value, and each string inside an interface, slice or array, through
// pointers. Unexported fields are skipped, since no encoding writes them.
//
// It allocates per level of map nesting and per map type at that level, never
// per value, so a document costs what its deepest nesting does.
func eachString(root any, visit func(string)) {
	s := &stringScan{visit: visit}
	s.value(reflect.ValueOf(root))
}

type stringScan struct {
	visit func(string)
	// levels holds, for each depth of map nesting, an iterator and the values a
	// key and an entry are copied into, which a map iteration would otherwise
	// allocate for each entry.
	levels []*scanLevel
	depth  int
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

// longestRun returns how many times lengthen repeats, at most, right after an
// occurrence of prefix in text, or -1 when prefix does not occur. The scan
// resumes after each match, so prefix must not overlap itself: no proper
// suffix of it may also be its prefix.
func longestRun(text, prefix, lengthen string) int {
	most := -1
	for {
		i := strings.Index(text, prefix)
		if i < 0 {
			return most
		}
		text = text[i+len(prefix):]
		count := 0
		for tail := text; strings.HasPrefix(tail, lengthen); tail = tail[len(lengthen):] {
			count++
		}
		most = max(most, count)
	}
}

// unusedPrefixes returns each of prefixes followed by enough of its lengthen that
// no string of doc holds it. A prefix must not overlap itself (no proper suffix
// of it is also its prefix), since longestRun resumes after each match; both
// prefixes the converter passes satisfy this.
func unusedPrefixes(doc any, prefixes, lengthen [2]string) [2]string {
	most := [2]int{-1, -1}
	eachString(doc, func(text string) {
		for i, prefix := range prefixes {
			most[i] = max(most[i], longestRun(text, prefix, lengthen[i]))
		}
	})
	var out [2]string
	for i, prefix := range prefixes {
		out[i] = prefix + strings.Repeat(lengthen[i], most[i]+1)
	}
	return out
}
