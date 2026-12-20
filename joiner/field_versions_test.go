package joiner

import (
	"reflect"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// Every field of an object the joiner writes at the root of the joined
// document has a version in fieldVersions, which every check that leaves out a
// field reads. A new parser field fails here until someone says which version
// introduced it, so it is not carried into a version that lacks it by default.
func TestFieldVersionsNameEveryField(t *testing.T) {
	types := []reflect.Type{
		reflect.TypeFor[parser.OAS3Document](),
		reflect.TypeFor[parser.Components](),
		reflect.TypeFor[parser.Info](),
		reflect.TypeFor[parser.License](),
		reflect.TypeFor[parser.Contact](),
		reflect.TypeFor[parser.Server](),
		reflect.TypeFor[parser.ServerVariable](),
		reflect.TypeFor[parser.Tag](),
		reflect.TypeFor[parser.ExternalDocs](),
		reflect.TypeFor[parser.OAS2Document](),
	}
	assert.Len(t, fieldVersions, len(types), "fieldVersions lists a type this test does not")
	for _, typ := range types {
		versions, listed := fieldVersions[typ]
		if !assert.True(t, listed, "fieldVersions has no entry for parser.%s", typ.Name()) {
			continue
		}
		written := make([]string, 0, typ.NumField())
		for field := range typ.Fields() {
			name := jsonName(field)
			if name == "" {
				continue
			}
			written = append(written, name)
			_, known := versions.fields[name]
			assert.True(t, known, "parser.%s.%s (%q) has no version in fieldVersions: add the version "+
				"that introduced it, from the specification text", typ.Name(), field.Name, name)
		}
		for name := range versions.fields {
			assert.Contains(t, written, name, "fieldVersions names %q, which parser.%s does not write", name, typ.Name())
		}
	}
}

// Every field some version lacks, on every object fieldVersions lists, is left
// out of a joined document that declares the earliest version, at every place
// the type appears among those objects (an External Documentation Object at
// the root and on a tag, say): the check runs the join, so a place the joiner
// does not strip fails here, naming the field and the place. OAS 2.0 has one
// version, so the Swagger Object has no such field.
func TestFieldVersionsLimitOnlyObjectsTheJoinerStrips(t *testing.T) {
	for typ, n := range newerFields {
		if typ == reflect.TypeFor[parser.OAS2Document]() {
			assert.Empty(t, n.fields, "the Swagger Object has a field some version lacks")
			continue
		}
		places := placesOf(reflect.TypeFor[parser.OAS3Document](), typ, nil)
		if typ == reflect.TypeFor[parser.OAS3Document]() {
			places = append(places, nil)
		}
		if !assert.NotEmpty(t, places, "parser.%s is in fieldVersions, and no object the joiner writes holds one", typ.Name()) {
			continue
		}
		for _, place := range places {
			for _, field := range n.fields {
				// The joined document keeps these two maps whatever version
				// it declares, since stripping one would leave a $ref to its
				// entries resolving to nothing.
				if typ == reflect.TypeFor[parser.Components]() && (field.name == "pathItems" || field.name == "mediaTypes") {
					continue
				}
				name := placeName(place) + "." + field.name
				t.Run(name, func(t *testing.T) {
					source := &parser.OAS3Document{
						OpenAPI: "3.0.0",
						Info: &parser.Info{
							Title: "A", Version: "1",
							License: &parser.License{Name: "l"},
							Contact: &parser.Contact{Name: "c"},
						},
						Paths:      parser.Paths{},
						Components: &parser.Components{},
						Servers: []*parser.Server{{
							URL:       "https://{v}.example.com",
							Variables: map[string]parser.ServerVariable{"v": {Default: "a"}},
						}},
						Tags:         []*parser.Tag{{Name: "t", ExternalDocs: &parser.ExternalDocs{URL: "https://tag.example.com"}}},
						ExternalDocs: &parser.ExternalDocs{URL: "https://docs.example.com"},
					}
					visit(reflect.ValueOf(source).Elem(), place, func(object reflect.Value) {
						fill(object.Field(field.index))
					})
					result, err := JoinWithOptions(WithParsed(
						parser.ParseResult{SourcePath: "first.yaml", OASVersion: parser.OASVersion300, Document: source},
						parser.ParseResult{SourcePath: "second.yaml", OASVersion: parser.OASVersion300, Document: &parser.OAS3Document{
							OpenAPI: "3.0.0", Info: &parser.Info{Title: "B", Version: "1"}, Paths: parser.Paths{},
						}},
					))
					require.NoError(t, err)
					reached := false
					visit(reflect.ValueOf(result.Document).Elem(), place, func(object reflect.Value) {
						reached = true
						assert.False(t, isSet(object.Field(field.index)),
							"%s, which OpenAPI 3.0.0 does not define, is written into a joined 3.0.0 document", name)
					})
					assert.True(t, reached, "the joined document holds no %s", placeName(place))
				})
			}
		}
	}
}

// placesOf returns the field paths, from an object of type from, to each
// object of type want reached through objects fieldVersions lists. A slice or
// map is passed through to its elements.
func placesOf(from, want reflect.Type, at []int) [][]int {
	var places [][]int
	for i := range from.NumField() {
		elem := from.Field(i).Type
		for elem.Kind() == reflect.Pointer || elem.Kind() == reflect.Slice || elem.Kind() == reflect.Map {
			elem = elem.Elem()
		}
		if _, listed := fieldVersions[elem]; !listed {
			continue
		}
		path := append(slices.Clone(at), i)
		if elem == want {
			places = append(places, path)
		}
		places = append(places, placesOf(elem, want, path)...)
	}
	return places
}

// placeName spells a path placesOf returned with the JSON names of its fields.
func placeName(path []int) string {
	typ := reflect.TypeFor[parser.OAS3Document]()
	name := typ.Name()
	for _, i := range path {
		field := typ.Field(i)
		name += "." + jsonName(field)
		typ = field.Type
		for typ.Kind() == reflect.Pointer || typ.Kind() == reflect.Slice || typ.Kind() == reflect.Map {
			typ = typ.Elem()
		}
	}
	return name
}

// visit calls f with each object at path below object, a struct: through a
// pointer, every element of a slice and every value of a map, which is stored
// back once f has run.
func visit(object reflect.Value, path []int, f func(reflect.Value)) {
	if len(path) == 0 {
		f(object)
		return
	}
	var into func(v reflect.Value)
	into = func(v reflect.Value) {
		switch v.Kind() {
		case reflect.Pointer:
			if !v.IsNil() {
				into(v.Elem())
			}
		case reflect.Slice:
			for i := range v.Len() {
				into(v.Index(i))
			}
		case reflect.Map:
			for _, key := range v.MapKeys() {
				value := reflect.New(v.Type().Elem()).Elem()
				value.Set(v.MapIndex(key))
				into(value)
				v.SetMapIndex(key, value)
			}
		default:
			visit(v, path[1:], f)
		}
	}
	into(object.Field(path[0]))
}

// isSet reports whether value, a field, is written: a slice or map when it
// holds an entry, as clearNewer counts it, and anything else when it is not
// its zero value.
func isSet(value reflect.Value) bool {
	switch value.Kind() {
	case reflect.Map, reflect.Slice:
		return value.Len() > 0
	default:
		return !value.IsZero()
	}
}

// fill sets value, a field, to something other than its zero value: a map or
// slice holds one entry.
func fill(value reflect.Value) {
	switch value.Kind() {
	case reflect.String:
		value.SetString("x")
	case reflect.Map:
		m := reflect.MakeMap(value.Type())
		elem := reflect.Zero(value.Type().Elem())
		if elem.Kind() == reflect.Pointer {
			elem = reflect.New(elem.Type().Elem())
		}
		m.SetMapIndex(reflect.ValueOf("x"), elem)
		value.Set(m)
	case reflect.Slice:
		value.Set(reflect.MakeSlice(value.Type(), 1, 1))
	case reflect.Pointer:
		value.Set(reflect.New(value.Type().Elem()))
	case reflect.Bool:
		value.SetBool(true)
	default:
		panic("fill: no value for a " + value.Kind().String())
	}
}
