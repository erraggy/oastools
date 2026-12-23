package carrier

import (
	"fmt"
	"reflect"
	"strings"
	"sync"
	"time"

	"go.yaml.in/yaml/v4"
)

// plain returns v as the maps, slices and scalars a parse of it written out as
// YAML holds: each struct as a map of the keys its yaml tags name, without what
// omitempty leaves out. An empty map or list that is not nil was written by the
// author and is kept, which the YAML writer does not do. The value is built
// directly rather than through the text, whose indentation alone costs the square
// of how deep v is.
//
// A map or a list of any value is what a parse holds already and is returned as
// it is.
func plain(v any) (any, error) {
	switch x := v.(type) {
	case nil, string, bool, map[string]any, []any, time.Time:
		return v, nil
	case *yaml.Node:
		var out any
		err := x.Decode(&out)
		return out, err
	}
	return plainValue(reflect.ValueOf(v))
}

func plainValue(v reflect.Value) (any, error) {
	// A nil map or list is written as an empty one.
	if k := v.Kind(); (k == reflect.Pointer || k == reflect.Interface) && v.IsNil() {
		return nil, nil
	} else if k == reflect.Interface {
		return plain(v.Interface())
	}
	if m, ok := v.Interface().(yaml.Marshaler); ok {
		written, err := m.MarshalYAML()
		if err != nil {
			return nil, err
		}
		return plain(written)
	}

	switch v.Kind() {
	case reflect.Pointer:
		return plainValue(v.Elem())
	case reflect.Struct:
		return plainStruct(v)
	case reflect.Map:
		out := make(map[string]any, v.Len())
		for iter := v.MapRange(); iter.Next(); {
			value, err := plainValue(iter.Value())
			if err != nil {
				return nil, err
			}
			out[iter.Key().String()] = value
		}
		return out, nil
	case reflect.Slice:
		out := make([]any, v.Len())
		for i := range out {
			value, err := plainValue(v.Index(i))
			if err != nil {
				return nil, err
			}
			out[i] = value
		}
		return out, nil
	}
	return v.Interface(), nil
}

func plainStruct(v reflect.Value) (any, error) {
	if when, ok := v.Interface().(time.Time); ok {
		return when, nil
	}
	fields := plainFieldsOf(v.Type())
	out := make(map[string]any)
	for _, f := range fields.named {
		held := v.Field(f.index)
		if f.omitEmpty && held.IsZero() {
			continue
		}
		value, err := plainValue(held)
		if err != nil {
			return nil, err
		}
		out[f.name] = value
	}
	if fields.inline < 0 {
		return out, nil
	}
	for iter := v.Field(fields.inline).MapRange(); iter.Next(); {
		key := iter.Key().String()
		if fields.names[key] {
			return nil, fmt.Errorf("the key %q in Extra is the name of a field", key)
		}
		value, err := plainValue(iter.Value())
		if err != nil {
			return nil, err
		}
		out[key] = value
	}
	return out, nil
}

type plainField struct {
	index     int
	name      string
	omitEmpty bool
}

// plainFields is how a struct type is written: its named fields, their names, and
// the index of the map written inline, or -1.
type plainFields struct {
	named  []plainField
	names  map[string]bool
	inline int
}

var plainFieldsCache sync.Map // reflect.Type -> *plainFields

func plainFieldsOf(t reflect.Type) *plainFields {
	if cached, ok := plainFieldsCache.Load(t); ok {
		return cached.(*plainFields)
	}
	fields := &plainFields{names: make(map[string]bool), inline: -1}
	for i := range t.NumField() {
		field := t.Field(i)
		tag := field.Tag.Get("yaml")
		if !field.IsExported() || tag == "-" {
			continue
		}
		name, options, _ := strings.Cut(tag, ",")
		if options == "inline" {
			fields.inline = i
			continue
		}
		if name == "" {
			name = strings.ToLower(field.Name)
		}
		fields.named = append(fields.named, plainField{index: i, name: name, omitEmpty: options == "omitempty"})
		fields.names[name] = true
	}
	plainFieldsCache.Store(t, fields)
	return fields
}
