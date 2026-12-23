package joiner

import (
	"net/url"
	"reflect"
	"strings"
	"sync"
	"unsafe"

	"github.com/erraggy/oastools/internal/carrier"
	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/parser"
)

// pathsRefPrefix opens a local reference into the Paths Object.
const pathsRefPrefix = "#/paths/"

// foldedRef returns ref naming the key its path was folded to. paths holds the
// keys the document wrote and renames the ones that were folded. ok is false
// for a reference that names no folded path: one into another part of the
// document, into another document, or to a key that kept its name.
//
// A pointer is read as [pathutil.ResolvePointer] reads it: as written first,
// and percent-decoded as a whole when that names no key, so an encoded "/"
// ends the key as a written one does. The written key is looked up among every
// key of the document, so a reference to a kept key that only resembles a
// folded one stays where it is. Whether the rest of a written pointer resolves
// inside a kept path item is not asked.
func foldedRef(ref string, paths parser.Paths, renames map[string]string) (folded string, ok bool) {
	pointer, written := strings.CutPrefix(ref, pathsRefPrefix)
	if written {
		token, tail := cutToken(pointer)
		exact := pathutil.UnescapeRefToken(token)
		if name, found := renames[exact]; found {
			return pathsRefPrefix + pathutil.EscapeRefToken(name) + tail, true
		}
		if _, kept := paths[exact]; kept {
			return "", false
		}
	} else if _, found := pathutil.CutRefPrefix(ref, pathsRefPrefix); !found {
		return "", false
	}

	// The pointer decoded as a whole, where an encoded "/" ends the key.
	decoded, err := url.PathUnescape(ref)
	if err != nil {
		return "", false
	}
	token, tail := cutToken(decoded[len(pathsRefPrefix):])
	name, found := renames[pathutil.UnescapeRefToken(token)]
	if !found {
		return "", false
	}
	return pathsRefPrefix + pathutil.EscapeRefToken(name) + tail, true
}

// cutToken splits a pointer below paths into the token naming the path and
// what follows it, which keeps its leading "/".
func cutToken(pointer string) (token, tail string) {
	token, _, _ = strings.Cut(pointer, "/")
	return token, pointer[len(token):]
}

// refField is one field of a struct type that a walk for references looks at.
type refField struct {
	index int
	// ref marks a string field that holds a reference: $ref or operationRef.
	ref bool
	// kind is the field's kind, so an unset field is skipped without asking.
	kind reflect.Kind
	// offset is where the field starts in its struct.
	offset uintptr
}

// unsetAt reports whether the field at p, which has the given kind, is certainly
// unset. p is an addressable struct's address plus the field's offset, so it
// stays inside that struct. The first word of a pointer, map, list
// or interface is zero exactly when it is nil (a list's data pointer, a
// map's pointer, an interface's type word), so that word alone answers; a
// non-nil list may still be empty, which the caller measures. A string is unset
// when its length is zero.
func unsetAt(p unsafe.Pointer, kind reflect.Kind) bool {
	switch kind {
	case reflect.Pointer, reflect.Map, reflect.Slice, reflect.Interface:
		return *(*unsafe.Pointer)(p) == nil
	case reflect.String:
		return len(*(*string)(p)) == 0
	default:
		return false
	}
}

// refFields caches, per struct type, the fields that can hold a reference or
// lead to one.
var refFields sync.Map // reflect.Type -> []refField

// schemaOrBoolFields names the fields of any value that hold a schema, a list
// of schemas or a boolean.
var schemaOrBoolFields = map[string]bool{
	"Items": true, "AdditionalItems": true, "AdditionalProperties": true,
	"UnevaluatedItems": true, "UnevaluatedProperties": true,
}

// refFieldsOf lists the fields of a struct type worth looking at. Extensions are
// data, like any other map of values, and are left out with them: nothing says
// which of their values names a path. The ones carrying a field of OAS 3.2 are
// read apart, by [refWalk.carried].
func refFieldsOf(t reflect.Type) []refField {
	if cached, ok := refFields.Load(t); ok {
		return cached.([]refField)
	}
	var fields []refField
	for i := range t.NumField() {
		field := t.Field(i)
		if !field.IsExported() {
			continue
		}
		if field.Type.Kind() == reflect.String {
			if field.Name == "Ref" || field.Name == "OperationRef" {
				fields = append(fields, refField{index: i, ref: true, kind: reflect.String, offset: field.Offset})
			}
			continue
		}
		// A field of any value is data (a default, an example, a constant)
		// unless it is one that takes a schema or a boolean.
		if field.Type.Kind() == reflect.Interface && !schemaOrBoolFields[field.Name] {
			continue
		}
		if holdsObjects(field.Type) {
			fields = append(fields, refField{index: i, kind: field.Type.Kind(), offset: field.Offset})
		}
	}
	refFields.Store(t, fields)
	return fields
}

// The types an extension carrying references is on.
var (
	mediaTypeType = reflect.TypeFor[*parser.MediaType]()
	encodingType  = reflect.TypeFor[*parser.Encoding]()
)

// holdsObjects reports whether a value of the type can hold a document object:
// a struct, a pointer, a list or a map of either, or a field that takes a
// schema or a boolean. A list or a map of any value is data, not objects.
func holdsObjects(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Pointer, reflect.Struct, reflect.Interface:
		return true
	case reflect.Slice, reflect.Array, reflect.Map:
		elem := t.Elem().Kind()
		return elem == reflect.Pointer || elem == reflect.Slice || elem == reflect.Map ||
			(elem == reflect.Struct && t.Kind() != reflect.Map)
	default:
		return false
	}
}

// refWalk visits every $ref and operationRef of a document.
type refWalk struct {
	// visit returns false to end the walk.
	visit func(ref *string) bool
	// seen holds the objects the walk has been into since it began to remember
	// them. walkRefs remembers from the start. A walk that only detects leaves
	// it nil until probe sees an object a second time, visits passes
	// detectBudget or depth reaches detectDepth.
	seen map[unsafe.Pointer]struct{}
	// probe is set for a walk that only detects.
	probe *refProbe
	// visits counts the objects gone into while seen is nil, and depth the
	// objects the walk is inside of.
	visits, depth int
	stopped       bool
	// lastType and lastFields hold the struct type looked up last, which is
	// most often the next one too: a schema's properties are schemas.
	lastType   reflect.Type
	lastFields []refField
}

// fields returns refFieldsOf(t), asking the shared cache only for a type other
// than the last one.
func (w *refWalk) fields(t reflect.Type) []refField {
	if t != w.lastType {
		w.lastType, w.lastFields = t, refFieldsOf(t)
	}
	return w.lastFields
}

// detectBudget is how many objects a walk that only detects goes into before it
// starts to remember them, and detectDepth how deep it goes before it does. A
// document parsed without resolving its references, or with them resolved, is
// a tree, so remembering every object is a map entry per object that changes
// no answer: visiting an object twice reports the same references twice. An
// object reached twice is what makes a walk that does not remember cost more
// than one that does, once for every way to it, and the walk starts to
// remember as soon as its refProbe sees one. The two limits bound what the
// probe misses: a cycle, which the depth ends before its recursion grows the
// stack by the whole budget, and a shared object reached again only after so
// many others that the probe has forgotten it. From either limit on each
// object is gone into at most once more. They are variables so a test can
// lower them.
var (
	detectBudget = 1 << 18
	detectDepth  = 1 << 12
)

// probeBits sets how many objects each table of a refProbe holds, and
// sampleBits which share of them its sampled table takes: one in sixteen.
const (
	probeBits  = 10
	sampleBits = 4
)

// refProbe tells a walk that only detects that it has gone into an object
// before, without a map entry per object. recent holds the objects gone into
// last, each in the slot its address hashes to, so a repeat after a few
// hundred others is still found. sampled holds the one object in sixteen whose
// hash says so, and since it is written sixteen times less often it still holds
// part of a large shared object when the walk reaches it again. A slot holding
// another object says nothing, so an object the probe has forgotten is gone
// into again; an object it holds was certainly gone into before.
type refProbe struct {
	recent, sampled [1 << probeBits]unsafe.Pointer
}

// repeat records p and reports whether the probe already held it.
func (r *refProbe) repeat(p unsafe.Pointer) bool {
	h := uint64(uintptr(p)) * 0x9E3779B97F4A7C15
	slot := h >> (64 - probeBits)
	if r.recent[slot] == p || r.sampled[slot] == p {
		return true
	}
	r.recent[slot] = p
	if h>>(64-probeBits-sampleBits)&(1<<sampleBits-1) == 0 {
		r.sampled[slot] = p
	}
	return false
}

// walkRefs calls visit with each $ref and operationRef a document holds, until
// visit returns false. A document that shares an object, or holds a cycle, has
// the object visited once.
func walkRefs(doc any, visit func(ref *string) bool) {
	w := &refWalk{visit: visit, seen: make(map[unsafe.Pointer]struct{})}
	w.value(reflect.ValueOf(doc))
}

// detectRefs calls visit with each $ref and operationRef a document holds, until
// visit returns false, as walkRefs does, except that a shared object may be
// visited more than once. It suits a visit that only looks, for which a second
// visit to the same reference gives the same answer.
func detectRefs(doc any, visit func(ref *string) bool) {
	var probe refProbe
	w := &refWalk{visit: visit, probe: &probe}
	w.value(reflect.ValueOf(doc))
}

// enter reports whether the walk goes into the object at p: once, for a walk
// that remembers, and always while a walk that only detects is within its
// limits and has not seen p before.
func (w *refWalk) enter(p unsafe.Pointer) bool {
	if w.seen == nil {
		w.visits++
		if w.visits <= detectBudget && w.depth < detectDepth && !w.probe.repeat(p) {
			return true
		}
		w.seen = make(map[unsafe.Pointer]struct{})
	}
	// One write says whether the object was already there.
	known := len(w.seen)
	w.seen[p] = struct{}{}
	return len(w.seen) != known
}

func (w *refWalk) value(v reflect.Value) {
	if w.stopped {
		return
	}
	switch v.Kind() {
	case reflect.Pointer:
		if v.IsNil() {
			return
		}
		p := v.UnsafePointer()
		if !w.enter(p) {
			return
		}
		w.depth++
		if elem := v.Elem(); elem.Kind() == reflect.Struct {
			w.structAt(elem, p)
			if t := v.Type(); !w.stopped && (t == mediaTypeType || t == encodingType) {
				if object := v.Interface(); carrier.CarriesOn(object) {
					w.carried(object)
				}
			}
		} else {
			w.value(elem)
		}
		w.depth--
	case reflect.Interface:
		// A schema-or-boolean field holds a schema, a list of them or a boolean.
		if v.IsNil() {
			return
		}
		if held := v.Elem(); held.Kind() == reflect.Pointer || held.Kind() == reflect.Slice {
			if holdsObjects(held.Type()) {
				w.value(held)
			}
		}
	case reflect.Struct:
		var base unsafe.Pointer
		if v.CanAddr() {
			base = v.Addr().UnsafePointer()
		}
		w.structAt(v, base)
	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			if w.stopped {
				return
			}
			w.held(v.Index(i))
		}
	case reflect.Map:
		for iter := v.MapRange(); iter.Next(); {
			if w.stopped {
				return
			}
			w.held(iter.Value())
		}
	}
}

// carried visits the references in the values that object, which is a Media Type
// or an Encoding Object, carries in extensions.
func (w *refWalk) carried(object any) {
	carrier.RefsOn(object, func(r carrier.Ref) string {
		// A discriminator's value is no $ref, here as in a field.
		ref := r.Value
		if !w.stopped && r.Kind != carrier.MappingRef && !w.visit(&ref) {
			w.stopped = true
		}
		return ref
	})
}

// structAt walks the fields of the struct v. base is v's address, or nil when v
// is not addressable. A struct with an address has each field's first word read
// in place, which skips an unset field without building a reflect.Value for it.
func (w *refWalk) structAt(v reflect.Value, base unsafe.Pointer) {
	for _, field := range w.fields(v.Type()) {
		if base != nil && unsetAt(unsafe.Add(base, field.offset), field.kind) {
			continue
		}
		value := v.Field(field.index)
		if !field.ref {
			w.held(value)
			if w.stopped {
				return
			}
			continue
		}
		if value.Len() == 0 || !value.CanAddr() {
			continue
		}
		if !w.visit(value.Addr().Interface().(*string)) {
			w.stopped = true
			return
		}
	}
}

// held walks v unless it holds nothing: a nil pointer, interface, map or list,
// or an empty map or list. Most fields of a document object are unset, and
// skipping them here saves a call and, for a map, an iterator.
func (w *refWalk) held(v reflect.Value) {
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if v.IsNil() {
			return
		}
	case reflect.Map, reflect.Slice:
		if v.Len() == 0 {
			return
		}
	}
	w.value(v)
}

// namesFoldedPath reports whether doc holds a reference that has to follow a
// folded key.
func namesFoldedPath(doc any, paths parser.Paths, renames map[string]string) bool {
	found := false
	detectRefs(doc, func(ref *string) bool {
		_, found = foldedRef(*ref, paths, renames)
		return !found
	})
	return found
}

// followFoldedPaths rewrites, in place, every reference of doc that names a
// folded key. paths holds the keys the document wrote.
func followFoldedPaths(doc any, paths parser.Paths, renames map[string]string) {
	walkRefs(doc, func(ref *string) bool {
		if folded, ok := foldedRef(*ref, paths, renames); ok {
			*ref = folded
		}
		return true
	})
}
