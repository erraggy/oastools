// Package doccopy copies a document that may hold itself.
//
// The generated DeepCopy methods of the parser types read a document as a
// tree. One built in Go need not be: a schema may hold itself (s.Items = s),
// and the generated copy never returns from one that does by a field it
// follows. It ends the process with a stack overflow, which Go cannot recover
// from. No parsed document holds itself. Copy is for a caller that has to copy
// whatever document it is handed.
package doccopy

import (
	"reflect"
	"sync"
	"unsafe"

	"github.com/erraggy/oastools/parser"
)

// Copy returns a deep copy of doc, a parser document or any value below one.
//
// It copies what the generated DeepCopy methods copy. Every pointer, map and
// slice a parser type declares, and every struct the parser package declares.
// In a field of type any, an object (map[string]any), a list ([]any) and a
// list of texts, and in a schema-or-bool field a schema or a tuple of them. A
// nil map or slice stays nil and an empty one stays empty, and a map entry
// whose value is nil keeps its key. Anything else a field of type any holds
// is kept as it is and shared with the original: a pointer, a struct, a
// function, a map of another type.
//
// The copy is shaped as the document is: each pointer, map and slice is
// copied once, so a value two places of the document hold is one value at the
// same two places of the copy, and a document that holds itself has a copy
// that holds itself the same way. Two things are two values here though the
// document keeps them in one place in memory: one map used as two types
// (parser.Paths and a map of path items), and two lists that begin together
// and differ in length. A parse gives every place an object of its own (a
// schema, an operation), and the copy of a parsed document is deeply equal to
// the one DeepCopy makes. A document built in Go can use one schema at any
// number of places, and those at any number of places again, so a copy for
// each use has no bound the document's size gives. A caller that changes the
// copy at one place of several changes all of them, as it would in the
// document. A nil doc gives nil.
func Copy[T any](doc *T) *T {
	c := copier{made: make(map[origin]reflect.Value), free: make(map[reflect.Type][]entry)}
	return c.value(reflect.ValueOf(doc)).Interface().(*T)
}

// origin names one pointer, map or slice of the original. The type is part of
// it because two values of different types can begin at one address, and the
// length because two slices can begin at one address and end at different
// ones.
type origin struct {
	at     unsafe.Pointer
	typ    reflect.Type
	length int
}

type copier struct {
	// made holds the copy of each pointer, map and slice met so far. An entry
	// is added before what it holds is copied, which is what ends a cycle.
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

var (
	objectType      = reflect.TypeFor[map[string]any]()
	listType        = reflect.TypeFor[[]any]()
	textsType       = reflect.TypeFor[[]string]()
	schemaType      = reflect.TypeFor[parser.Schema]()
	schemaPointer   = reflect.TypeFor[*parser.Schema]()
	schemaTuple     = reflect.TypeFor[[]*parser.Schema]()
	schemaOrBoolean = schemaOrBooleanFields()
)

// schemaOrBooleanFields gives the index of each Schema field that is declared
// as any and holds a schema, a tuple of schemas or a boolean.
func schemaOrBooleanFields() map[int]bool {
	fields := map[int]bool{}
	for _, name := range []string{"Items", "AdditionalItems", "AdditionalProperties", "UnevaluatedItems", "UnevaluatedProperties"} {
		field, ok := schemaType.FieldByName(name)
		if !ok {
			panic("doccopy: parser.Schema has no field " + name)
		}
		fields[field.Index[0]] = true
	}
	return fields
}

// followed reports whether held, the value in a field of type any, is copied:
// an object, a list or a list of texts, which are what a parse puts there.
// Whatever else a caller put there is kept, as DeepCopy keeps it. A pointer
// in particular: a schema that is its own default does not hold itself as far
// as a copy goes, and one held as the default and the example of each schema
// of a chain would be copied twice for each schema of it.
func followed(held reflect.Value) bool {
	switch held.Type() {
	case objectType, listType, textsType:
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
	key := origin{at: v.UnsafePointer(), typ: v.Type()}
	if out, ok := c.made[key]; ok {
		return out
	}
	out := reflect.New(v.Type().Elem())
	c.made[key] = out
	out.Elem().Set(v.Elem())
	c.fill(out.Elem(), v.Elem())
	return out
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
	return out
}

// fill replaces what out, an assigned copy of in, still shares with in. out is
// addressable and in need not be.
func (c *copier) fill(out, in reflect.Value) {
	switch in.Kind() {
	case reflect.Struct:
		t := in.Type()
		for _, i := range referenceFields(t) {
			if t == schemaType && schemaOrBoolean[i] {
				c.fillSchemaOrBoolean(out.Field(i), in.Field(i))
				continue
			}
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

// fillSchemaOrBoolean copies the schema, or the tuple of schemas, that a
// schema-or-bool field holds. A nil schema held there becomes a field that
// holds nothing, as DeepCopy makes it, and anything else is kept.
func (c *copier) fillSchemaOrBoolean(out, in reflect.Value) {
	if in.IsNil() {
		return
	}
	switch held := in.Elem(); held.Type() {
	case schemaPointer:
		if held.IsNil() {
			out.SetZero()
			return
		}
		out.Set(c.pointer(held))
	case schemaTuple:
		out.Set(c.slice(held))
	}
}
