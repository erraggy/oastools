package fixer

import (
	"reflect"
	"strings"
	"sync"

	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/parser"
)

// refRenameMap is what the rename pass looks a $ref up in.
type refRenameMap struct {
	// refs holds, for each schema's reference, what replaces it (see
	// [buildRefRenameMap]), and the answers worked out so far (see
	// [rememberedMark]).
	refs map[string]string
	// schemas holds every schema of the document under the name it had before
	// the pass, so that a pointer that goes on past a name can be followed.
	schemas map[string]*parser.Schema
}

// leads reports whether deeper, the rest of a pointer with its opening "/",
// leads somewhere in the schema that was called name. Each token of deeper
// has its "~1" and "~0" escapes undone and is otherwise taken as written.
func (r refRenameMap) leads(name, deeper string) bool {
	return leadsInside(reflect.ValueOf(r.schemas[name]), deeper[1:])
}

// leadsInside reports whether path, the "/"-separated tokens of a JSON Pointer,
// leads to a value below at, as [pathutil.ResolvePointer] would find walking
// what at is written as. It reads the value as it is held, without writing it,
// and each token costs a lookup or two, so a schema that holds itself is walked
// no further than the pointer is long.
//
// A struct of the parser is read by the names its fields are written under,
// with the keys of its Extra, which the writer lets replace a field. A field
// written only when it is set, and holding its zero value, is one the document
// does not write. That is close to the written form and not equal to it: a list
// or a map that is empty and not nil counts as written here. A struct from
// elsewhere is read the same way, so one that names no field, as the date an
// unquoted YAML date is held as, has nothing below it. A value only Go code
// can put in a document (a type that writes itself, a map keyed by a number)
// may be read otherwise than it is written.
func leadsInside(at reflect.Value, path string) bool {
	for {
		token, rest, more := strings.Cut(path, "/")
		if !pathutil.ValidTildes(token) {
			return false
		}
		next, ok := member(at, pathutil.UnescapeRefToken(token))
		if !ok {
			return false
		}
		if !more {
			return true
		}
		at, path = next, rest
	}
}

// maxIndirections is how many pointers and interfaces in a row [member] goes
// through to reach a value. A parsed document has two at most, and only a value
// built in Go, such as a pointer to itself, has no end of them.
const maxIndirections = 8

// member returns what at holds under token: a field or an Extra key of a
// struct, an entry of a map, or the element of a list at that index.
func member(at reflect.Value, token string) (reflect.Value, bool) {
	for range maxIndirections {
		if at.Kind() != reflect.Pointer && at.Kind() != reflect.Interface {
			break
		}
		if at.IsNil() {
			return reflect.Value{}, false
		}
		at = at.Elem()
	}
	switch at.Kind() {
	case reflect.Struct:
		fields := writtenFields(at.Type())
		if fields.scalar >= 0 && !at.Field(fields.scalar).IsZero() {
			return reflect.Value{}, false
		}
		if fields.extra >= 0 {
			if entry, held := member(at.Field(fields.extra), token); held {
				return entry, true
			}
		}
		field, named := fields.byName[token]
		if !named {
			return reflect.Value{}, false
		}
		value := at.Field(field.index)
		return value, !field.omitted || !value.IsZero()
	case reflect.Map:
		if at.Type().Key().Kind() != reflect.String {
			return reflect.Value{}, false
		}
		key := reflect.ValueOf(token)
		if at.Type().Key() != key.Type() {
			key = key.Convert(at.Type().Key())
		}
		entry := at.MapIndex(key)
		return entry, entry.IsValid()
	case reflect.Slice, reflect.Array:
		index, ok := pathutil.ArrayIndex(token)
		if !ok || index >= at.Len() {
			return reflect.Value{}, false
		}
		return at.Index(index), true
	}
	return reflect.Value{}, false
}

// writtenField is one field of a struct: where it is, and whether it is left
// out of the document when it holds its zero value.
type writtenField struct {
	index   int
	omitted bool
}

// structFields is how a struct type is written: each field under the name its
// json tag gives it, the index of its Extra field or -1, and the index of the
// field that, when set, says the value is written as a scalar (a schema given
// as a boolean, a discriminator given as a string in OAS 2.0) or -1.
type structFields struct {
	byName map[string]writtenField
	extra  int
	scalar int
}

// fieldsOf remembers the [structFields] of each type read.
var fieldsOf sync.Map // reflect.Type to structFields

func writtenFields(t reflect.Type) structFields {
	if known, ok := fieldsOf.Load(t); ok {
		return known.(structFields)
	}
	fields := structFields{byName: make(map[string]writtenField), extra: -1, scalar: -1}
	for i := range t.NumField() {
		field := t.Field(i)
		name, options, _ := strings.Cut(field.Tag.Get("json"), ",")
		switch {
		case !field.IsExported():
		case name == "-" && field.Name == "Extra" && field.Type.Kind() == reflect.Map:
			fields.extra = i
		case name == "-" && (field.Name == "StringForm" || field.Name == "BoolForm"):
			fields.scalar = i
		case name != "" && name != "-":
			fields.byName[name] = writtenField{index: i, omitted: strings.Contains(options, "omit")}
		}
	}
	fieldsOf.Store(t, fields)
	return fields
}
