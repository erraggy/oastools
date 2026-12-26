package overlay

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"strconv"
	"unsafe"

	"github.com/erraggy/oastools/parser"
)

// typedDocToMap converts a typed parser document to the map[string]any its JSON
// form decodes to, with each number as the document holds it (see numberValue).
// A document JSON cannot hold is an error: YAML can write `.nan` and `.inf`, and
// a document built in Go can hold any type.
func typedDocToMap(doc any) (map[string]any, error) {
	data, err := json.Marshal(doc)
	if err != nil {
		return nil, err
	}
	result, err := decodeJSONForm(data)
	if err != nil {
		return nil, err
	}
	complete, ok := readNumbers(result)
	if !ok {
		// The plain decoder refuses the same numbers, and names the first one in
		// the order they are written, where ranging the maps would name any.
		if err := json.Unmarshal(data, &result); err != nil {
			return nil, fmt.Errorf("its JSON form cannot be read back: %w", err)
		}
	}
	if complete {
		return result, nil
	}

	// A number left over is a float64 or an integer written with the same digits.
	// Written again with every large integer replaced, the document has the
	// replacement where it holds an integer. A document that cannot be written or
	// read the second time shows no replacement, so each number left over is a
	// float64.
	var replaced map[string]any
	if data, err := json.Marshal(make(integerReplacer).replace(reflect.ValueOf(doc)).Interface()); err == nil {
		replaced, _ = decodeJSONForm(data)
	}
	readAmbiguousNumbers(result, replaced)
	return result, nil
}

// decodeJSONForm decodes a JSON object with each number in it a json.Number.
func decodeJSONForm(data []byte) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var result map[string]any
	if err := dec.Decode(&result); err != nil {
		return nil, fmt.Errorf("its JSON form cannot be read back: %w", err)
	}
	return result, nil
}

// readNumbers replaces each json.Number held in v, at any depth, by the value
// numberValue reads it as. It reports complete as false when it left one that is
// ambiguous, and ok as false when one is too large for a float64.
func readNumbers(v any) (complete, ok bool) {
	complete = true
	read := func(member any) (any, bool) {
		number, isNumber := member.(json.Number)
		if !isNumber {
			memberComplete, memberOK := readNumbers(member)
			complete = complete && memberComplete
			return member, memberOK
		}
		value, ok := numberValue(number.String())
		if ambiguous(value, number.String()) {
			complete = false
			return member, true
		}
		return value, ok
	}
	switch v := v.(type) {
	case map[string]any:
		for key, member := range v {
			value, ok := read(member)
			if !ok {
				return false, false
			}
			v[key] = value
		}
	case []any:
		for i, element := range v {
			value, ok := read(element)
			if !ok {
				return false, false
			}
			v[i] = value
		}
	}
	return complete, true
}

// readAmbiguousNumbers replaces each json.Number readNumbers left in v. replaced
// is the value at the same place in the document written with its large integers
// replaced: a number that is integerReplacement there is an integer, and any other
// is a float64.
func readAmbiguousNumbers(v, replaced any) {
	read := func(member, other any) any {
		number, ok := member.(json.Number)
		if !ok {
			readAmbiguousNumbers(member, other)
			return member
		}
		if other == json.Number(integerReplacement) {
			integer, _ := numberValue(number.String())
			return integer
		}
		f, _ := number.Float64() // readNumbers refused one too large
		return f
	}
	switch v := v.(type) {
	case map[string]any:
		others, _ := replaced.(map[string]any)
		for key, member := range v {
			v[key] = read(member, others[key])
		}
	case []any:
		others, _ := replaced.([]any)
		for i, element := range v {
			var other any
			if i < len(others) {
				other = others[i]
			}
			v[i] = read(element, other)
		}
	}
}

// numberValue reads a JSON number as the parser reads a YAML one: an integer is
// an int (an int64 where int is too short for it) or a uint64, and any other
// number, or an integer neither type holds, is a float64. "-0" is a float64 too,
// since no integer keeps its sign. It reports false for a number too large for a
// float64.
func numberValue(digits string) (any, bool) {
	if digits != "-0" {
		if n, err := strconv.ParseInt(digits, 10, 64); err == nil {
			if n >= math.MinInt && n <= math.MaxInt {
				return int(n), true
			}
			return n, true
		}
		if n, err := strconv.ParseUint(digits, 10, 64); err == nil {
			return n, true
		}
	}
	f, err := strconv.ParseFloat(digits, 64)
	return f, err == nil
}

// exactFloatLimit is 2^53. Below it, an integer and the float64 written with its
// digits are the same number.
const exactFloatLimit = 1 << 53

// ambiguous reports whether value, which numberValue read from digits, is an
// integer whose digits JSON also writes for a float64 that is another number:
// 1234567890123456800 is written for the float64 1234567890123456768. Read as an
// integer, that float64 would equal neither the one in the same document with no
// overlay nor the one a request holds.
//
// The integer 2^53 is ambiguous though its float64 is equal to it, since a filter
// naming an integer compares another integer exactly and a float64 with the one
// nearest to the integer named, 9007199254740993 for example.
func ambiguous(value any, digits string) bool {
	if _, isFloat := value.(float64); isFloat {
		return false
	}
	f, err := strconv.ParseFloat(digits, 64)
	return err == nil && math.Abs(f) >= exactFloatLimit && strconv.FormatFloat(f, 'f', -1, 64) == digits
}

// integerReplacement is written for each large integer. It is not ambiguous, so a
// number left over never has these digits itself.
const integerReplacement = "1"

// parserPackage is the import path of the types a parsed document is made of.
var parserPackage = reflect.TypeFor[parser.Schema]().PkgPath()

// integerReplacer copies a document with integerReplacement for each integer whose
// digits may be ambiguous. It holds the copy of each pointer, map and slice met so
// far, so that each is copied once: a document may share one value among many
// places, and may reach itself by a field its JSON leaves out.
type integerReplacer map[reference]reflect.Value

// reference identifies a pointer, map or slice. The type is part of it since a
// struct and its first field have one address, and the length since a slice and
// the start of it do.
type reference struct {
	typ     reflect.Type
	address unsafe.Pointer
	length  int
}

// replace returns v with every large integer it holds replaced, at any depth. It
// changes nothing v holds. A value of a type declared outside the parser package,
// or a pointer to one, is returned as it is, since it may write its own JSON: an
// ambiguous number in it is read as a float64.
func (r integerReplacer) replace(v reflect.Value) reflect.Value {
	typ := v.Type()
	if typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	if pkg := typ.PkgPath(); pkg != "" && pkg != parserPackage {
		return v
	}
	var ref reference
	switch v.Kind() {
	case reflect.Interface, reflect.Pointer, reflect.Map, reflect.Slice:
		// Most fields of a schema are nil, and copying one would allocate.
		if v.IsNil() {
			return v
		}
		if v.Kind() == reflect.Interface {
			return r.replace(v.Elem())
		}
		ref = reference{typ: v.Type(), address: v.UnsafePointer()}
		if v.Kind() == reflect.Slice {
			ref.length = v.Len()
		}
		if out, met := r[ref]; met {
			return out
		}
	}
	switch v.Kind() {
	case reflect.Int, reflect.Int64:
		if n := v.Int(); n <= -exactFloatLimit || n >= exactFloatLimit {
			return reflect.ValueOf(1).Convert(v.Type())
		}
	case reflect.Uint, reflect.Uint64:
		if v.Uint() >= exactFloatLimit {
			return reflect.ValueOf(1).Convert(v.Type())
		}
	case reflect.Pointer:
		out := reflect.New(v.Type().Elem())
		r[ref] = out
		out.Elem().Set(r.replace(v.Elem()))
		return out
	case reflect.Struct:
		// The copy starts as v, so that it holds the fields v does not export:
		// the JSON a struct writes for itself may be read from one.
		out := reflect.New(v.Type()).Elem()
		out.Set(v)
		for i := range v.NumField() {
			if v.Type().Field(i).IsExported() {
				out.Field(i).Set(r.replace(v.Field(i)))
			}
		}
		return out
	case reflect.Map:
		out := reflect.MakeMapWithSize(v.Type(), v.Len())
		r[ref] = out
		for iter := v.MapRange(); iter.Next(); {
			out.SetMapIndex(iter.Key(), r.replace(iter.Value()))
		}
		return out
	case reflect.Slice:
		out := reflect.MakeSlice(v.Type(), v.Len(), v.Len())
		r[ref] = out
		for i := range v.Len() {
			out.Index(i).Set(r.replace(v.Index(i)))
		}
		return out
	case reflect.Array:
		out := reflect.New(v.Type()).Elem()
		for i := range v.Len() {
			out.Index(i).Set(r.replace(v.Index(i)))
		}
		return out
	}
	return v
}
