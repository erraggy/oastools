package joiner

import (
	"net/url"
	"reflect"
	"strings"
	"sync"
	"unsafe"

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
// and percent-decoded as a whole when that names nothing. A key is looked up
// as written before it is looked up decoded, among every key of the document,
// so a reference to a kept key that only resembles a folded one stays where it
// is.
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
		if name, found := renames[pathutil.DecodeRefToken(token)]; found {
			return pathsRefPrefix + pathutil.EscapeRefToken(name) + tail, true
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
// which of their values names a path.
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
				fields = append(fields, refField{index: i, ref: true})
			}
			continue
		}
		// A field of any value is data (a default, an example, a constant)
		// unless it is one that takes a schema or a boolean.
		if field.Type.Kind() == reflect.Interface && !schemaOrBoolFields[field.Name] {
			continue
		}
		if holdsObjects(field.Type) {
			fields = append(fields, refField{index: i})
		}
	}
	refFields.Store(t, fields)
	return fields
}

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
	visit   func(ref *string) bool
	seen    map[unsafe.Pointer]struct{}
	stopped bool
}

// walkRefs calls visit with each $ref and operationRef a document holds, until
// visit returns false. A document that shares an object, or holds a cycle, has
// the object visited once.
func walkRefs(doc any, visit func(ref *string) bool) {
	w := &refWalk{visit: visit, seen: make(map[unsafe.Pointer]struct{})}
	w.value(reflect.ValueOf(doc))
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
		// One write says whether the object was already there.
		known := len(w.seen)
		w.seen[v.UnsafePointer()] = struct{}{}
		if len(w.seen) == known {
			return
		}
		w.value(v.Elem())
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
		for _, field := range refFieldsOf(v.Type()) {
			value := v.Field(field.index)
			if !field.ref {
				w.value(value)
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
	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			w.value(v.Index(i))
		}
	case reflect.Map:
		for iter := v.MapRange(); iter.Next(); {
			w.value(iter.Value())
		}
	}
}

// namesFoldedPath reports whether doc holds a reference that has to follow a
// folded key.
func namesFoldedPath(doc any, paths parser.Paths, renames map[string]string) bool {
	found := false
	walkRefs(doc, func(ref *string) bool {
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
