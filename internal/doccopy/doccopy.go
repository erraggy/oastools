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
// A document that does not hold itself is copied as DeepCopy copies it: a
// pointer, map or slice that two places share is copied for each, so the copy
// shares nothing between two places. Kept shared, a fix made through one use
// would show through the others.
//
// A document that holds itself has no copy of that kind, so it is copied as
// it is shaped: each pointer, map and slice once, shared where the document
// shares and holding itself where the document does. Copy finds out which
// document it has by copying it the first way, and starts again the second
// way when it meets a value it is in the middle of copying. A nil doc gives
// nil.
func Copy[T any](doc *T) *T {
	c := copier{made: make(map[origin]reflect.Value), free: make(map[reflect.Type][]entry)}
	out := c.value(reflect.ValueOf(doc))
	if c.looped {
		c = copier{shaped: true, made: make(map[origin]reflect.Value), free: make(map[reflect.Type][]entry)}
		out = c.value(reflect.ValueOf(doc))
	}
	return out.Interface().(*T)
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
	// shaped says the document holds itself, and every value is copied once.
	shaped bool
	// looped is set by the first way of copying when it meets a value it is
	// in the middle of copying. From then on no pointer, map or slice is
	// copied, and what has been made is thrown away.
	looped bool
	// made holds the copy of each pointer, map and slice: of every one met so
	// far when shaped, and otherwise of those being copied, the ones on the
	// way from the document to the value in hand. An entry is added before
	// what it holds is copied, which is what ends a cycle.
	made map[origin]reflect.Value
	// free holds, for each map type, the entries no map is being read into.
	free map[reflect.Type][]entry
}

// again is called for a value whose copy is in made. Unless every value is
// copied once, that is a value met while it is being copied: the document
// holds itself.
func (c *copier) again() {
	if !c.shaped {
		c.looped = true
	}
}

// done is called once the copy of the value named by key is filled. Unless
// every value is copied once, the value is forgotten, so that another use of
// it gets a copy of its own.
func (c *copier) done(key origin) {
	if !c.shaped {
		delete(c.made, key)
	}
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
	if v.IsNil() || c.looped || !copied(v.Type().Elem()) {
		return v
	}
	key := origin{at: v.UnsafePointer(), typ: v.Type()}
	if out, ok := c.made[key]; ok {
		c.again()
		return out
	}
	out := reflect.New(v.Type().Elem())
	c.made[key] = out
	out.Elem().Set(v.Elem())
	c.fill(out.Elem(), v.Elem())
	c.done(key)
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
	if v.IsNil() || c.looped {
		return v
	}
	key := origin{at: v.UnsafePointer(), typ: v.Type()}
	if out, ok := c.made[key]; ok {
		c.again()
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
	c.done(key)
	return out
}

func (c *copier) slice(v reflect.Value) reflect.Value {
	if v.IsNil() || c.looped {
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
		c.again()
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
	c.done(key)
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
