package fixer

import (
	"net/url"
	"reflect"
	"strings"
	"sync"

	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/parser"
)

// refRenameMap is what the rename pass looks a $ref up in.
type refRenameMap struct {
	// refs holds component-name lookup entries; never cache reference answers
	// in it, because those entries are not resolved pointer spellings.
	refs map[string]string
	// answers remembers the result for each reference spelled as it was seen.
	answers map[string]string
	// mappings remembers the result for each discriminator mapping value, where
	// a bare name is a schema's and no reference.
	mappings map[string]string
	// schemas holds every schema of the document under the name it had before
	// the pass, so that a pointer that goes on past a name can be followed.
	schemas map[string]*parser.Schema
	// visited holds the objects whose references the pass has rewritten, of
	// those that can lead back to themselves: schemas, media types
	// and path items. Every loop through a header goes through a media type.
	visited *visited
}

// leads reports whether deeper, the rest of a pointer with its opening "/",
// leads somewhere in the schema that was called name. Each token of deeper
// has its "~1" and "~0" escapes undone and is otherwise taken as written.
func (r refRenameMap) leads(name, deeper string) bool {
	_, ok := inside(reflect.ValueOf(r.schemas[name]), deeper[1:])
	return ok
}

// inside returns the value below at that path, the "/"-separated tokens of a
// JSON Pointer, leads to, as [pathutil.ResolvePointer] would find walking what at
// is written as. It reads the value as it is held, without writing it,
// and each token costs a lookup or two, so a schema that holds itself is walked
// no further than the pointer is long.
//
// A struct of the parser is read by the names its fields are written under,
// with the keys of its Extra, which the writer lets replace a field. A field
// written only when it is set is one the document does not write where the
// writer leaves it out (see [leftOut]). That is close to the written form and
// not equal to it: an empty "examples" list beside an extension counts as
// written here and is not. A struct from elsewhere is read by its json tags
// too, so one that names no field, as the date an unquoted YAML date is held
// as, has nothing below it. A value only Go code can put in a document (a type
// that writes itself, a map keyed by a number, a struct that embeds another or
// has a custom IsZero method) may be read otherwise than it is written.
func inside(at reflect.Value, path string) (reflect.Value, bool) {
	for {
		token, rest, more := strings.Cut(path, "/")
		if !pathutil.ValidTildes(token) {
			return reflect.Value{}, false
		}
		next, ok := member(at, pathutil.UnescapeRefToken(token))
		if !ok {
			return reflect.Value{}, false
		}
		if !more {
			return next, true
		}
		at, path = next, rest
	}
}

// schemasAt returns the schemas below root that ref, a local $ref, may lead to.
// The fragment is read as written and percent-decoded, the two readings
// [pathutil.ResolvePointer] tries in turn. There are two where each leads
// somewhere, and one is nil where it leads to something other than a schema.
func schemasAt(root reflect.Value, ref string) []*parser.Schema {
	if !pathutil.IsLocalPointerRef(ref) {
		return nil
	}
	spellings := []string{ref[1:]}
	if decoded, err := url.PathUnescape(ref[1:]); err == nil && decoded != ref[1:] {
		spellings = append(spellings, decoded)
	}
	var found []*parser.Schema
	for _, pointer := range spellings {
		value, ok := inside(root, strings.TrimPrefix(pointer, "/"))
		if !ok || !value.CanInterface() {
			continue
		}
		schema, _ := value.Interface().(*parser.Schema)
		found = append(found, schema)
	}
	return found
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
		if at.Type() == reflect.TypeFor[parser.Responses]() {
			// Codes are written beside default, with no name of their own in the
			// json tags.
			if response, held := at.Interface().(parser.Responses).Codes[token]; held {
				return reflect.ValueOf(response), true
			}
		}
		field, named := fields.byName[token]
		if !named {
			return reflect.Value{}, false
		}
		value := at.Field(field.index)
		// Response writes an explicitly empty description despite its
		// omitempty tag. Treat it as present just as the writer does.
		if token == "description" && at.Type() == reflect.TypeFor[parser.Response]() &&
			at.FieldByName("EmptyDescription").Bool() {
			return value, true
		}
		bare := fields.extra < 0 || at.Field(fields.extra).Len() == 0
		return value, !field.omitted || !leftOut(value, bare && !field.zeroOnly)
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

// leftOut reports whether the writer leaves out a field that is written only
// when it is set and holds value. omitEmptyCollections is true for an
// omitempty field in a struct with no Extra entry. A non-nil omitzero
// collection is kept even when empty.
func leftOut(value reflect.Value, omitEmptyCollections bool) bool {
	if value.IsZero() {
		return true
	}
	return omitEmptyCollections && (value.Kind() == reflect.Slice || value.Kind() == reflect.Map) && value.Len() == 0
}

// writtenField is one field of a struct: where it is, and whether it is
// written only when it is set (see [leftOut]).
type writtenField struct {
	index    int
	omitted  bool
	zeroOnly bool
}

// structFields is how a struct type is written: each field under the name its
// json tag gives it, or its own where the tag gives none, the index of its Extra field or -1, and the index of the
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
	// The two fields that say a value is written as a scalar are the parser's
	// own, and mean nothing on another type.
	marker := ""
	switch t {
	case reflect.TypeFor[parser.Schema]():
		marker = "BoolForm"
	case reflect.TypeFor[parser.Discriminator]():
		marker = "StringForm"
	}
	for i := range t.NumField() {
		field := t.Field(i)
		tag := field.Tag.Get("json")
		name, options, _ := strings.Cut(tag, ",")
		switch {
		case !field.IsExported():
		case tag == "-" && field.Name == "Extra" && field.Type.Kind() == reflect.Map:
			fields.extra = i
		case tag == "-" && field.Name == marker:
			fields.scalar = i
		case tag == "-":
		case name == "" && field.Anonymous:
			// The writer gives an embedded struct's fields to the struct that
			// holds it, which is not followed here.
		case name == "":
			// A field with no name of its own is written under its Go name.
			fields.byName[field.Name] = writtenField{index: i, omitted: strings.Contains(options, "omit"), zeroOnly: strings.Contains(options, "omitzero") && !strings.Contains(options, "omitempty")}
		default:
			fields.byName[name] = writtenField{index: i, omitted: strings.Contains(options, "omit"), zeroOnly: strings.Contains(options, "omitzero") && !strings.Contains(options, "omitempty")}
		}
	}
	fieldsOf.Store(t, fields)
	return fields
}
