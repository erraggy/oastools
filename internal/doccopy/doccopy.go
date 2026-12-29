// Package doccopy copies a document that may hold itself.
//
// The generated DeepCopy methods of the parser types read a document as a
// tree. One built in Go need not be: a schema may hold itself (s.Items = s),
// and the generated copy never returns from one that does. It ends the process
// with a stack overflow, which Go cannot recover from. No parsed document
// holds itself. Copy is for a caller that has to copy whatever document it is
// handed.
package doccopy

import (
	"reflect"
	"sync"
	"unsafe"

	"github.com/erraggy/oastools/parser"
)

// Copy returns a deep copy of doc, a parser document or any value below one.
//
// It copies what the generated DeepCopy methods copy: every pointer, map and
// slice, and every struct the parser package declares. A nil map or slice
// stays nil and an empty one stays empty, and a map entry whose value is nil
// keeps its key. Anything else is kept as it is and shared with the original,
// as DeepCopy shares it: a struct of another package and a pointer to one, a
// function, a channel, and a struct or an array held by value in a field of
// type any, with whatever it holds.
//
// The copy is the one DeepCopy makes, except where the document holds itself.
// A pointer, map or slice met again while it is being copied, which is one
// that holds itself, is its own copy there, so the copy holds itself where the
// original does. One reached by two ways that do not pass through each other
// is copied for each, as DeepCopy copies it: the copy shares nothing between
// two places, whatever the original shares. A nil doc gives nil.
func Copy[T any](doc *T) *T {
	c := copier{made: make(map[origin]reflect.Value), free: make(map[reflect.Type][]entry)}
	return c.value(reflect.ValueOf(doc)).Interface().(*T)
}

// origin names one pointer, map or slice of the original. A pointer is named
// by the type it points to, so that one schema held under two pointer types is
// one origin, and a struct and its first field, which begin at one address,
// are two. A map and a slice are named by their own type, and a slice by its
// length too, since two slices can begin at one address and end at different
// ones.
type origin struct {
	at     unsafe.Pointer
	typ    reflect.Type
	length int
}

type copier struct {
	// made holds the copy of each pointer, map and slice that is being copied:
	// those on the way from the document to the value in hand. An entry is
	// added before what it holds is copied, which is what ends a cycle, and
	// taken away after, which is what copies a shared value for each use.
	made map[origin]reflect.Value
	// free holds, for each map type, the entries no map is being read into.
	free map[reflect.Type][]entry
}

// parserPackage is the import path of the package whose structs are copied
// field by field.
var parserPackage = reflect.TypeFor[parser.Schema]().PkgPath()

// shared caches, for each type, whether a value of it can hold something that
// has to be copied. A value that cannot is assigned as it is.
var shared sync.Map // reflect.Type -> bool

// holdsReferences reports whether a value of type t can lead to a pointer, a
// map or a slice, and so needs more than an assignment.
func holdsReferences(t reflect.Type) bool {
	if known, ok := shared.Load(t); ok {
		return known.(bool)
	}
	answer := false
	switch t.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Slice, reflect.Interface:
		answer = true
	case reflect.Array:
		answer = holdsReferences(t.Elem())
	case reflect.Struct:
		// A struct of another package is kept as it is (see Copy), so it holds
		// nothing this package copies. No parser struct holds itself by value,
		// so this recursion ends.
		answer = len(referenceFields(t)) > 0
	}
	shared.Store(t, answer)
	return answer
}

// fields caches, for each struct type, the result of referenceFields.
var fields sync.Map // reflect.Type -> []int

// referenceFields lists the fields of the struct type t whose values need more
// than an assignment, which is none for a struct of another package. Asking a
// type for a field builds its description each time, so the answer is kept:
// a schema has some seventy fields, and a document a great many schemas.
func referenceFields(t reflect.Type) []int {
	if known, ok := fields.Load(t); ok {
		return known.([]int)
	}
	var list []int
	if t.PkgPath() == parserPackage {
		for i := range t.NumField() {
			// A field the package keeps to itself cannot be set from here, so
			// it stays as assigned, shared with the original.
			if f := t.Field(i); f.IsExported() && holdsReferences(f.Type) {
				list = append(list, i)
			}
		}
	}
	fields.Store(t, list)
	return list
}

// value returns the copy of v, which is v itself where nothing below it is
// copied.
func (c *copier) value(v reflect.Value) reflect.Value {
	switch v.Kind() {
	case reflect.Pointer:
		return c.pointer(v)
	case reflect.Map:
		return c.mapping(v)
	case reflect.Slice:
		return c.slice(v)
	case reflect.Interface:
		// A string or a number held as any is returned in the interface that
		// holds it: taken out, it would be boxed again where it is stored.
		if v.IsNil() || !followed(v.Elem()) {
			return v
		}
		return c.value(v.Elem())
	case reflect.Struct, reflect.Array:
		if !holdsReferences(v.Type()) {
			return v
		}
		out := reflect.New(v.Type()).Elem()
		out.Set(v)
		c.fill(out, v)
		return out
	default:
		return v
	}
}

// followed reports whether held, the value in a field of type any, is copied.
// A pointer, a map and a slice are. A struct or an array held by value is
// kept with what it holds, as DeepCopy keeps it.
func followed(held reflect.Value) bool {
	switch held.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Slice:
		return true
	default:
		return false
	}
}

// copied reports whether a pointer to a value of type t is followed. A pointer
// to a struct of another package is kept, as that struct is.
func copied(t reflect.Type) bool {
	return t.Kind() != reflect.Struct || t.PkgPath() == parserPackage
}

func (c *copier) pointer(v reflect.Value) reflect.Value {
	if v.IsNil() || !copied(v.Type().Elem()) {
		return v
	}
	key := origin{at: v.UnsafePointer(), typ: v.Type().Elem()}
	// The pointer kept is of the unnamed type reflect.New gives, and v may be
	// of a named one.
	if out, ok := c.made[key]; ok {
		return out.Convert(v.Type())
	}
	out := reflect.New(v.Type().Elem())
	c.made[key] = out
	out.Elem().Set(v.Elem())
	c.fill(out.Elem(), v.Elem())
	delete(c.made, key)
	return out.Convert(v.Type())
}

// entry is a place to read one key of a map into and one for its value.
type entry struct{ key, elem reflect.Value }

// take returns an entry for a map of type t that no map being copied is using.
func (c *copier) take(t reflect.Type) entry {
	if spare := c.free[t]; len(spare) > 0 {
		pair := spare[len(spare)-1]
		c.free[t] = spare[:len(spare)-1]
		return pair
	}
	return entry{key: reflect.New(t.Key()).Elem(), elem: reflect.New(t.Elem()).Elem()}
}

func (c *copier) mapping(v reflect.Value) reflect.Value {
	if v.IsNil() {
		return v
	}
	key := origin{at: v.UnsafePointer(), typ: v.Type()}
	if out, ok := c.made[key]; ok {
		return out
	}
	t := v.Type()
	out := reflect.MakeMapWithSize(t, v.Len())
	c.made[key] = out
	deep := holdsReferences(t.Elem())
	// Reading an entry into a new reflect.Value costs an allocation, so each
	// entry is read into the same two places. They are handed back for the
	// next map of the type: a map below this one takes two of its own.
	pair := c.take(t)
	for entries := v.MapRange(); entries.Next(); {
		pair.key.SetIterKey(entries)
		pair.elem.SetIterValue(entries)
		if deep {
			out.SetMapIndex(pair.key, c.value(pair.elem))
		} else {
			out.SetMapIndex(pair.key, pair.elem)
		}
	}
	c.free[t] = append(c.free[t], pair)
	delete(c.made, key)
	return out
}

func (c *copier) slice(v reflect.Value) reflect.Value {
	if v.IsNil() {
		return v
	}
	t := v.Type()
	if v.Len() == 0 {
		// Written and empty, which is not absent. Every empty slice may begin
		// at one address, so none is remembered.
		return reflect.MakeSlice(t, 0, 0)
	}
	key := origin{at: v.UnsafePointer(), typ: t, length: v.Len()}
	if out, ok := c.made[key]; ok {
		return out
	}
	out := reflect.MakeSlice(t, v.Len(), v.Len())
	c.made[key] = out
	reflect.Copy(out, v)
	if holdsReferences(t.Elem()) {
		for i := range v.Len() {
			c.fill(out.Index(i), v.Index(i))
		}
	}
	delete(c.made, key)
	return out
}

// fill replaces what out, an assigned copy of in, still shares with in. out is
// addressable and in need not be.
func (c *copier) fill(out, in reflect.Value) {
	switch in.Kind() {
	case reflect.Struct:
		for _, i := range referenceFields(in.Type()) {
			c.fill(out.Field(i), in.Field(i))
		}
	case reflect.Array:
		if !holdsReferences(in.Type().Elem()) {
			return
		}
		for i := range in.Len() {
			c.fill(out.Index(i), in.Index(i))
		}
	case reflect.Interface:
		if in.IsNil() {
			return
		}
		if held := in.Elem(); followed(held) {
			out.Set(c.value(held))
		}
	case reflect.Pointer, reflect.Map, reflect.Slice:
		if !in.IsNil() {
			out.Set(c.value(in))
		}
	}
}
