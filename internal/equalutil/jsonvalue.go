// jsonvalue.go compares Go values as the JSON values they are written as.

package equalutil

import (
	"encoding"
	"fmt"
	"maps"
	"math"
	"math/big"
	"reflect"
	"slices"
	"strconv"
)

// JSONShape returns v as the type a JSON decoder would give back for it, so that
// a named type, a typed slice or a typed map is held to the same constraints as
// the plain value, and a nil slice, map or pointer is null. A byte slice is left
// alone, since JSON writes it as a string. Only the outer value is converted;
// its members are converted when reached.
func JSONShape(v any) any {
	switch x := v.(type) {
	case nil, string, bool, float32, float64, int, int8, int16, int32, int64,
		uint, uint8, uint16, uint32, uint64:
		return v
	case []any:
		if x == nil {
			return nil
		}
		return v
	case map[string]any:
		if x == nil {
			return nil
		}
		return v
	}

	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.String:
		return rv.String()
	case reflect.Bool:
		return rv.Bool()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return rv.Int()
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return rv.Uint()
	case reflect.Float32:
		return float32(rv.Float())
	case reflect.Float64:
		return rv.Float()
	case reflect.Pointer:
		if rv.IsNil() {
			return nil
		}
	case reflect.Slice:
		if rv.IsNil() {
			return nil
		}
		// An array of bytes, unlike a slice of them, is written as an array.
		if rv.Type().Elem().Kind() == reflect.Uint8 {
			return v
		}
		return jsonArray(rv)
	case reflect.Array:
		return jsonArray(rv)
	case reflect.Map:
		if rv.IsNil() {
			return nil
		}
		out := make(map[string]any, rv.Len())
		for iter := rv.MapRange(); iter.Next(); {
			name, ok := jsonName(iter.Key())
			if !ok {
				return v
			}
			out[name] = iter.Value().Interface()
		}
		return out
	}
	return v
}

// jsonArray returns the elements of a slice or array value.
func jsonArray(rv reflect.Value) []any {
	out := make([]any, rv.Len())
	for i := range out {
		out[i] = rv.Index(i).Interface()
	}
	return out
}

// jsonName returns the member name JSON writes for a map key, if it can write it.
func jsonName(key reflect.Value) (string, bool) {
	if key.Kind() == reflect.String {
		return key.String(), true
	}
	if m, ok := key.Interface().(encoding.TextMarshaler); ok {
		// A nil pointer key is written as "", and its method may not accept it.
		if p := reflect.ValueOf(m); p.Kind() == reflect.Pointer && p.IsNil() {
			return "", true
		}
		text, err := m.MarshalText()
		return string(text), err == nil
	}
	switch key.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.FormatInt(key.Int(), 10), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return strconv.FormatUint(key.Uint(), 10), true
	}
	return "", false
}

// JSONEqual reports whether a and b are the same JSON value. Numbers compare by
// value at any depth, since a decoded enum member and a request value need not
// share a Go type.
func JSONEqual(a, b any) bool {
	if equal, numbers := equalNumbers(a, b); numbers {
		return equal
	}
	a, b = JSONShape(a), JSONShape(b)
	switch x := a.(type) {
	case []any:
		y, ok := b.([]any)
		return ok && slices.EqualFunc(x, y, JSONEqual)
	case map[string]any:
		y, ok := b.(map[string]any)
		return ok && maps.EqualFunc(x, y, JSONEqual)
	}
	return reflect.DeepEqual(a, b)
}

// number is a Go number held without rounding, as one of the three forms
// reflect reads it in.
type number struct {
	kind reflect.Kind // reflect.Int64, reflect.Uint64 or reflect.Float64
	i    int64
	u    uint64
	f    float64
}

// numberOf reads v as ExactNumber does, without allocating. ok is false when v
// is not a number, or is NaN.
func numberOf(v any) (n number, ok bool) {
	rv := reflect.ValueOf(v)
	switch {
	case rv.CanInt():
		return number{kind: reflect.Int64, i: rv.Int()}, true
	case rv.CanUint():
		return number{kind: reflect.Uint64, u: rv.Uint()}, true
	case rv.CanFloat() && !math.IsNaN(rv.Float()):
		return number{kind: reflect.Float64, f: rv.Float()}, true
	}
	return number{}, false
}

// equalNumbers reports whether a and b are equal numbers, exactly as comparing
// their ExactNumber values would. numbers is false unless both are numbers.
func equalNumbers(a, b any) (equal, numbers bool) {
	x, ok := numberOf(a)
	if !ok {
		return false, false
	}
	y, ok := numberOf(b)
	if !ok {
		return false, false
	}
	if x.kind > y.kind {
		x, y = y, x
	}
	// reflect.Int64 < reflect.Uint64 < reflect.Float64, so x is the narrower.
	switch {
	case x.kind == y.kind:
		return x.i == y.i && x.u == y.u && x.f == y.f, true
	case x.kind == reflect.Int64 && y.kind == reflect.Uint64:
		return x.i >= 0 && uint64(x.i) == y.u, true
	case x.kind == reflect.Int64:
		// A float equals an integer only when it is whole and in range, where
		// the conversion is exact. 2^63 is the first float past the range.
		return y.f == math.Trunc(y.f) && y.f >= math.MinInt64 && y.f < -math.MinInt64 && int64(y.f) == x.i, true
	default:
		// 2^64 is the first float past the range of a uint64.
		return y.f == math.Trunc(y.f) && y.f >= 0 && y.f < 1<<64 && uint64(y.f) == x.u, true
	}
}

// ExactNumber returns v without rounding, or nil when v is not a number.
func ExactNumber(v any) *big.Float {
	rv := reflect.ValueOf(v)
	switch {
	case rv.CanInt():
		return new(big.Float).SetInt64(rv.Int())
	case rv.CanUint():
		return new(big.Float).SetUint64(rv.Uint())
	case rv.CanFloat() && !math.IsNaN(rv.Float()):
		return big.NewFloat(rv.Float())
	}
	return nil
}

// AppendJSONKey appends a spelling of v that two values share exactly when
// JSONEqual holds, NaN apart, so a set of values is searched without comparing
// every pair. ok is false when v is or holds a value with no such spelling (a
// struct or a pointer, say), which has to be compared with JSONEqual.
func AppendJSONKey(key []byte, v any) (out []byte, ok bool) {
	if n := ExactNumber(v); n != nil {
		if n.Sign() == 0 {
			return append(key, '0'), true
		}
		return n.Append(key, 'p', 0), true
	}
	switch x := JSONShape(v).(type) {
	case string:
		return strconv.AppendQuote(key, x), true
	case []any:
		key = append(key, '[')
		for _, item := range x {
			if key, ok = AppendJSONKey(key, item); !ok {
				return key, false
			}
			key = append(key, ',')
		}
		return append(key, ']'), true
	case map[string]any:
		key = append(key, '{')
		for _, name := range slices.Sorted(maps.Keys(x)) {
			key = append(strconv.AppendQuote(key, name), ':')
			if key, ok = AppendJSONKey(key, x[name]); !ok {
				return key, false
			}
			key = append(key, ',')
		}
		return append(key, '}'), true
	case nil, bool, float32, float64, []byte:
		// A float reaching here is NaN.
		return fmt.Appendf(key, "%T:%v", x, x), true
	default:
		return key, false
	}
}
