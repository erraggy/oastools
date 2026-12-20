package blanktest

import (
	"reflect"
	"strings"

	"github.com/erraggy/oastools/parser"
)

// Each map of pointers gets two entries: blankKey with a nil value and
// filledKey with a filled object, so the maps inside that object are reached
// too. A key under Paths or a Callback has to begin with a slash, a key under
// Responses has to be a status code, and a key under content has to be a
// media type, so those maps take their own spelling.
const (
	blankKey  = "blank"
	filledKey = "filled"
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
// handled alike once reached, filling one fills every field an Operation has
// (a request body under get included), and filling all ten multiplies the
// size of the document by five, so Get and AdditionalOperations stand for
// them.
var skippedOperations = map[string]bool{
	"Post":    true,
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

// introduced names each field of an OAS 3 type that holds blank entries, or
// leads to a value that does, and that a later OAS 3 version added, with the
// version that added it. A conversion to an earlier version has no place to
// write such a field.
var introduced = map[string]parser.OASVersion{
	"OAS3Document.Webhooks":         parser.OASVersion310,
	"Components.PathItems":          parser.OASVersion310,
	"Schema.Defs":                   parser.OASVersion310,
	"Schema.DependentSchemas":       parser.OASVersion310,
	"Schema.PatternProperties":      parser.OASVersion310,
	"Schema.UnevaluatedItems":       parser.OASVersion310,
	"Schema.UnevaluatedProperties":  parser.OASVersion310,
	"Components.MediaTypes":         parser.OASVersion320,
	"PathItem.AdditionalOperations": parser.OASVersion320,
	"MediaType.ItemSchema":          parser.OASVersion320,
	"MediaType.ItemEncoding":        parser.OASVersion320,
	"MediaType.PrefixEncoding":      parser.OASVersion320,
	"Encoding.Encoding":             parser.OASVersion320,
	"Encoding.ItemEncoding":         parser.OASVersion320,
	"Encoding.PrefixEncoding":       parser.OASVersion320,
}

// definedAt reports whether a document of OAS version holds the field key
// ("Type.Field"). No OAS 3 Schema Object has additionalItems: 3.0 leaves it
// out and the 2020-12 dialect of 3.1 replaced it with prefixItems and items.
func definedAt(key string, version parser.OASVersion) bool {
	if key == "Schema.AdditionalItems" {
		return version == parser.OASVersion20
	}
	since, ok := introduced[key]
	return !ok || version >= since
}

// keys returns the key a map of type t, held in the field named field, takes
// for its blank entry and for its filled one.
func keys(t reflect.Type, field string) (blank, filled string) {
	switch {
	case t == pathsType || t == callbackType:
		return "/" + blankKey, "/" + filledKey
	case field == "Codes":
		return "204", "200"
	case field == "Content":
		return "application/" + blankKey, "application/json"
	}
	return blankKey + field, filledKey + field
}

// pointerMap reports whether t is a map whose values are pointers.
func pointerMap(t reflect.Type) bool {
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
	case pointerMap(t):
		blank, filled := keys(t, name)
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

// fillMaps gives each map of pointers in the struct v one blank entry and
// fills nothing else. A schema is always on the path when its schema-or-bool
// fields are reached, so this is how a schema under items or
// additionalProperties holds blank entries of its own.
func fillMaps(v reflect.Value) {
	for i := range v.NumField() {
		f := v.Type().Field(i)
		if !f.IsExported() || !pointerMap(f.Type) {
			continue
		}
		blank, _ := keys(f.Type, f.Name)
		m := reflect.MakeMap(f.Type)
		m.SetMapIndex(reflect.ValueOf(blank).Convert(f.Type.Key()), reflect.Zero(f.Type.Elem()))
		v.Field(i).Set(m)
	}
}

// fillValue fills the value a map entry points at: a struct field by field,
// or a map of pointers (a Callback) entry by entry.
func fillValue(v reflect.Value, name string, onPath map[reflect.Type]bool) {
	switch {
	case v.Kind() == reflect.Struct:
		fill(v, onPath)
	case pointerMap(v.Type()):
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

// Count returns, for each map of pointers reachable from doc, the number of
// nil values it holds, keyed by the struct type and field holding the map
// ("Components.Schemas") or by "Callback" for the entries of a Callback. A
// pointer reached twice is counted once.
func Count(doc any) map[string]int {
	return count(doc, func(string) bool { return true })
}

// CountAt returns Count of doc leaving out every field a document of OAS
// version does not define, and everything reached through one. It is what a
// conversion of doc to version can keep.
func CountAt(doc any, version parser.OASVersion) map[string]int {
	return count(doc, func(key string) bool { return definedAt(key, version) })
}

// count is Count, reading only the fields keep accepts.
func count(doc any, keep func(key string) bool) map[string]int {
	counts := make(map[string]int)
	seen := make(map[uintptr]bool)
	var visit func(v reflect.Value, key string)
	visit = func(v reflect.Value, key string) {
		switch v.Kind() {
		case reflect.Pointer:
			if v.IsNil() || seen[v.Pointer()] {
				return
			}
			seen[v.Pointer()] = true
			visit(v.Elem(), key)
		case reflect.Interface:
			if !v.IsNil() {
				visit(v.Elem(), key)
			}
		case reflect.Struct:
			for i := range v.NumField() {
				f := v.Type().Field(i)
				if key := v.Type().Name() + "." + f.Name; f.IsExported() && keep(key) {
					visit(v.Field(i), key)
				}
			}
		case reflect.Slice:
			for i := range v.Len() {
				visit(v.Index(i), key)
			}
		case reflect.Map:
			if !pointerMap(v.Type()) {
				return
			}
			if v.Type() == callbackType {
				key = "Callback"
			}
			iter := v.MapRange()
			for iter.Next() {
				if iter.Value().IsNil() {
					counts[key]++
					continue
				}
				visit(iter.Value(), key)
			}
		}
	}
	visit(reflect.ValueOf(doc), "")
	return counts
}

// Fields returns every key Count can report for a document of the type of
// doc: each field holding a map of pointers in a struct type the document can
// reach, and "Callback" where a Callback can be reached.
func Fields(doc any) []string {
	var fields []string
	seen := make(map[reflect.Type]bool)
	var visit func(t reflect.Type)
	visit = func(t reflect.Type) {
		for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice || t.Kind() == reflect.Map {
			if t == callbackType && !seen[t] {
				seen[t] = true
				fields = append(fields, "Callback")
			}
			t = t.Elem()
		}
		if t.Kind() != reflect.Struct || seen[t] {
			return
		}
		seen[t] = true
		for i := range t.NumField() {
			f := t.Field(i)
			if !f.IsExported() {
				continue
			}
			if pointerMap(f.Type) {
				fields = append(fields, t.Name()+"."+f.Name)
			}
			if f.Type.Kind() == reflect.Interface && schemaOrBool[f.Name] {
				visit(schemaType)
			}
			visit(f.Type)
		}
	}
	visit(reflect.TypeOf(doc))
	return fields
}

// AsParsed returns the counts a parse of what counts was taken from keeps. A
// parse reads a status code written with no value as an empty Response, and a
// blank Reference under CallbackRefs is written as a blank callbacks entry,
// which a parse reads as a blank Callback.
func AsParsed(counts map[string]int) map[string]int {
	parsed := make(map[string]int, len(counts))
	for field, n := range counts {
		switch field {
		case "Responses.Codes":
			continue
		case "Components.CallbackRefs":
			parsed["Components.Callbacks"] += n
		case "Operation.CallbackRefs":
			parsed["Operation.Callbacks"] += n
		default:
			parsed[field] += n
		}
	}
	return parsed
}
