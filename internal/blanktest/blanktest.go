package blanktest

import (
	"reflect"
	"strings"

	"github.com/erraggy/oastools/parser"
)

// Each map of pointers gets two entries: BlankKey with a nil value and
// FilledKey with a filled object, so the maps inside that object are reached
// too. A key under Paths or a Callback has to begin with a slash, a key under
// Responses has to be a status code, and a key under content has to be a
// media type, so those maps take their own spelling.
const (
	BlankKey  = "blank"
	FilledKey = "filled"
)

// schemaOrBool names the fields declared as any that hold a schema.
var schemaOrBool = map[string]bool{
	"Items":                 true,
	"AdditionalItems":       true,
	"AdditionalProperties":  true,
	"UnevaluatedItems":      true,
	"UnevaluatedProperties": true,
}

// skippedOperations names the Path Item fields left nil. Every operation is
// handled alike once reached, and filling all ten multiplies the size of the
// document by five, so Get, Post and AdditionalOperations stand for them.
var skippedOperations = map[string]bool{
	"Put":     true,
	"Delete":  true,
	"Options": true,
	"Head":    true,
	"Patch":   true,
	"Trace":   true,
	"Query":   true,
}

var (
	pathItemType = reflect.TypeFor[parser.PathItem]()
	pathsType    = reflect.TypeFor[parser.Paths]()
	callbackType = reflect.TypeFor[parser.Callback]()
	schemaType   = reflect.TypeFor[parser.Schema]()
	paramType    = reflect.TypeFor[parser.Parameter]()
	discType     = reflect.TypeFor[parser.Discriminator]()
)

// OAS3 returns an OAS 3.2 document holding a blank entry in every map of
// pointers the parser types have, at every place a type can be reached without
// repeating itself along the way, and in the schema under each schema-or-bool
// field.
func OAS3() *parser.OAS3Document {
	doc := &parser.OAS3Document{}
	fill(reflect.ValueOf(doc).Elem(), map[reflect.Type]bool{})
	doc.OpenAPI = "3.2.0"
	doc.OASVersion = parser.OASVersion320
	doc.Info = &parser.Info{Title: "blank", Version: "1"}
	return doc
}

// OAS2 returns an OAS 2.0 document holding a blank entry in every map of
// pointers, as OAS3 does.
func OAS2() *parser.OAS2Document {
	doc := &parser.OAS2Document{}
	fill(reflect.ValueOf(doc).Elem(), map[reflect.Type]bool{})
	doc.Swagger = "2.0"
	doc.OASVersion = parser.OASVersion20
	doc.Info = &parser.Info{Title: "blank", Version: "1"}
	return doc
}

// Keys returns the key a map of type t, held in the field named field, takes
// for its blank entry and for its filled one.
func Keys(t reflect.Type, field string) (blank, filled string) {
	switch {
	case t == pathsType || t == callbackType:
		return "/" + BlankKey, "/" + FilledKey
	case field == "Codes":
		return "204", "200"
	case field == "Content":
		return "application/" + BlankKey, "application/json"
	}
	return BlankKey + field, FilledKey + field
}

// PointerMap reports whether t is a map whose values are pointers.
func PointerMap(t reflect.Type) bool {
	return t.Kind() == reflect.Map && t.Elem().Kind() == reflect.Pointer
}

// fill sets the fields of the struct v that lead to a map of pointers. A type
// already on the path from the root is left zero, which ends the recursion.
func fill(v reflect.Value, onPath map[reflect.Type]bool) {
	t := v.Type()
	if full(onPath, t) {
		return
	}
	onPath[t] = true
	defer delete(onPath, t)

	switch t {
	case schemaType:
		v.FieldByName("Type").Set(reflect.ValueOf("object"))
	case paramType:
		v.FieldByName("Name").SetString("q")
		v.FieldByName("In").SetString("query")
	case discType:
		v.FieldByName("PropertyName").SetString("kind")
	}

	for i := range t.NumField() {
		f := t.Field(i)
		if !f.IsExported() || (t == pathItemType && skippedOperations[f.Name]) {
			continue
		}
		fillField(v.Field(i), f.Name, onPath)
	}
}

func fillField(v reflect.Value, name string, onPath map[reflect.Type]bool) {
	t := v.Type()
	switch {
	case PointerMap(t):
		blank, filled := Keys(t, name)
		m := reflect.MakeMap(t)
		m.SetMapIndex(reflect.ValueOf(blank).Convert(t.Key()), reflect.Zero(t.Elem()))
		elem := reflect.New(t.Elem().Elem())
		fillValue(elem.Elem(), name, onPath)
		m.SetMapIndex(reflect.ValueOf(filled).Convert(t.Key()), elem)
		v.Set(m)
	case t.Kind() == reflect.Pointer && t.Elem().Kind() == reflect.Struct:
		if full(onPath, t.Elem()) {
			return
		}
		elem := reflect.New(t.Elem())
		fill(elem.Elem(), onPath)
		v.Set(elem)
	case t.Kind() == reflect.Slice && t.Elem().Kind() == reflect.Pointer && t.Elem().Elem().Kind() == reflect.Struct:
		if full(onPath, t.Elem().Elem()) {
			return
		}
		elem := reflect.New(t.Elem().Elem())
		fill(elem.Elem(), onPath)
		s := reflect.MakeSlice(t, 1, 1)
		s.Index(0).Set(elem)
		v.Set(s)
	case t.Kind() == reflect.Interface && schemaOrBool[name]:
		s := &parser.Schema{Type: "object"}
		fillMaps(reflect.ValueOf(s).Elem())
		v.Set(reflect.ValueOf(s))
	}
}

// fillMaps gives each map of pointers in the struct v a blank entry and a
// filled one holding a zero value, and fills nothing else. A schema is always
// on the path when its schema-or-bool fields are reached, so this is how a
// schema under items or additionalProperties holds blank entries of its own.
func fillMaps(v reflect.Value) {
	for i := range v.NumField() {
		f := v.Type().Field(i)
		if !f.IsExported() || !PointerMap(f.Type) {
			continue
		}
		blank, filled := Keys(f.Type, f.Name)
		m := reflect.MakeMap(f.Type)
		m.SetMapIndex(reflect.ValueOf(blank).Convert(f.Type.Key()), reflect.Zero(f.Type.Elem()))
		m.SetMapIndex(reflect.ValueOf(filled).Convert(f.Type.Key()), reflect.New(f.Type.Elem().Elem()))
		v.Field(i).Set(m)
	}
}

// fillValue fills the value a map entry points at: a struct field by field,
// or a map of pointers (a Callback) entry by entry.
func fillValue(v reflect.Value, name string, onPath map[reflect.Type]bool) {
	switch {
	case v.Kind() == reflect.Struct:
		fill(v, onPath)
	case PointerMap(v.Type()):
		if full(onPath, v.Type()) {
			v.Set(reflect.MakeMap(v.Type()))
			return
		}
		onPath[v.Type()] = true
		defer delete(onPath, v.Type())
		fillField(v, strings.TrimSuffix(name, "s"), onPath)
	}
}

// full reports whether t already appears on the path. A schema nested in a
// schema is reached by the same recursion as the outer one in every package,
// so one level of each type is enough, and a second level of schemas makes
// the document five times larger.
func full(onPath map[reflect.Type]bool, t reflect.Type) bool {
	return onPath[t]
}
