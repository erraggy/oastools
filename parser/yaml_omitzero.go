package parser

import (
	"reflect"
	"slices"
	"strings"
	"sync"
)

// yamlOmitZeroView builds a private YAML-only view of a parser struct whose
// non-nil empty collections are distinguished from absent ones by the JSON
// omitzero tag. YAML's omitempty treats both as empty, but omits a pointer
// only when it is nil. A pointer to a non-nil collection therefore writes it
// unchanged, even when empty.
//
// Build one view type per parser type (not per schema or combination of empty
// fields). The view keeps field order, tags, inline extensions and nested
// marshal methods. Returning a struct directly lets YAML encode each subtree
// only once, rather than marshaling and parsing it again for every ancestor.
// Ordinary values return false so the caller keeps its existing alias path.
func yamlOmitZeroView[T any]() func(*T) (any, bool) {
	type layout struct {
		typ         reflect.Type
		collections []int
	}
	getLayout := sync.OnceValue(func() layout {
		typ := reflect.TypeFor[T]()
		fields := make([]reflect.StructField, typ.NumField())
		var collections []int
		for i := range fields {
			field := typ.Field(i)
			_, jsonOptions, _ := strings.Cut(field.Tag.Get("json"), ",")
			_, yamlOptions, _ := strings.Cut(field.Tag.Get("yaml"), ",")
			if (field.Type.Kind() == reflect.Slice || field.Type.Kind() == reflect.Map) &&
				slices.Contains(strings.Split(jsonOptions, ","), "omitzero") &&
				slices.Contains(strings.Split(yamlOptions, ","), "omitempty") {
				collections = append(collections, i)
				field.Type = reflect.PointerTo(field.Type)
			}
			fields[i] = field
		}
		return layout{reflect.StructOf(fields), collections}
	})
	return func(value *T) (any, bool) {
		src := reflect.ValueOf(value).Elem()
		l := getLayout()
		needed := false
		for _, i := range l.collections {
			field := src.Field(i)
			if !field.IsNil() && field.Len() == 0 {
				needed = true
				break
			}
		}
		if !needed {
			return nil, false
		}
		out := reflect.New(l.typ).Elem()
		for i := range src.NumField() {
			field := src.Field(i)
			if out.Field(i).Type() == field.Type() {
				out.Field(i).Set(field)
			} else if !field.IsNil() {
				out.Field(i).Set(field.Addr())
			}
		}
		return out.Interface(), true
	}
}
