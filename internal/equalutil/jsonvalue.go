// jsonvalue.go compares Go values as the JSON values they are written as.

package equalutil

import (
	"cmp"
	"encoding"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/erraggy/oastools/internal/maputil"
)

// JSONShape returns v as the type a JSON decoder would give back for it, so that
// a named type, a typed slice or a typed map is held to the same constraints as
// the plain value, and a nil slice, map or pointer is null. A json.Number is the
// number it spells (see numberOf), and is left alone when it spells none. A byte
// slice is left alone, since JSON writes it as a string. Only the outer value is
// converted; its members are converted when reached.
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
	case json.Number:
		if n, ok := numberOf(x); ok {
			return n.value()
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

// JSONEqual reports whether a and b are the same JSON value. It is how the
// repository compares two decoded values of any type, since the Go type of a
// number says which decoder read it and not what the document says: 1 is an int
// from YAML and a float64 from JSON.
//
// Numbers compare by value at any depth, without rounding, so int64(1<<53 + 1)
// is not float64(1<<53). A number equals no string and no bool. NaN equals
// nothing, but a slice or map holding it equals itself, as under
// reflect.DeepEqual. A nil slice or map is null and not an empty one.
//
// A json.Number is the number it spells. One that spells none these functions
// read (see UnreadNumber) equals only a json.Number of the same text, so 1e400
// is not 1E400.
//
// A value that reaches itself, which only Go code can build, is compared until a
// pair of slices or maps comes round again. One that reaches itself through an
// array, compared with one that does so through a slice, has no such pair and
// is not supported.
func JSONEqual(a, b any) bool {
	var c comparison
	return c.equal(a, b, 0)
}

// JSONEqualNilAsEmpty is JSONEqual, except that a nil []any or map[string]any
// equals an empty one at any depth, and so is not null.
func JSONEqualNilAsEmpty(a, b any) bool {
	c := comparison{nilAsEmpty: true}
	return c.equal(a, b, 0)
}

// JSONEqualSlices is JSONEqual for two slices, which it does not allocate to
// compare. A nil slice is not an empty one.
func JSONEqualSlices(a, b []any) bool {
	if (a == nil) != (b == nil) || len(a) != len(b) {
		return false
	}
	if len(a) == 0 || &a[0] == &b[0] { //nolint:gosec // G602: the lengths are equal, and not zero
		return true
	}
	return slices.EqualFunc(a, b, JSONEqual)
}

// comparison is the state of one JSONEqual call.
type comparison struct {
	nilAsEmpty bool
	// visits counts the pairs of containers compared. Past visitBudget of them, or
	// maxPlainDepth levels down, each pair is kept in seen from then on, so that a
	// value reaching itself ends and one sharing containers is not compared over
	// and over. A decoded value is a tree, which needs no such record.
	visits int
	seen   map[containerPair]struct{} // nil until then
}

// visitBudget is how many pairs of containers a comparison visits before it
// starts to remember them, and maxPlainDepth how many levels down a comparison
// or a key goes before it looks for a value that reaches itself.
const (
	visitBudget   = 1 << 20
	maxPlainDepth = 1000
)

// containerPair identifies two slices or maps of one length under comparison.
// Slices of one array may start alike and differ in length, and a slice of arrays
// starts where a slice of its first array does, so the types are part of it.
type containerPair struct {
	a, b        uintptr
	length      int
	left, right reflect.Type
}

func (c *comparison) equal(a, b any, depth int) bool {
	// Strings are most of what a document holds.
	if x, ok := a.(string); ok {
		if y, ok := b.(string); ok {
			return x == y
		}
	}
	if equal, numbers := equalNumbers(a, b); numbers {
		return equal
	}
	left, right := c.shape(a), c.shape(b)
	switch x := left.(type) {
	case []any:
		y, ok := right.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		if c.settled(a, b, depth) {
			return true
		}
		for i := range x {
			if !c.equal(x[i], y[i], depth+1) {
				return false
			}
		}
		return true
	case map[string]any:
		y, ok := right.(map[string]any)
		if !ok || len(x) != len(y) {
			return false
		}
		if c.settled(a, b, depth) {
			return true
		}
		for name, value := range x {
			other, ok := y[name]
			if !ok || !c.equal(value, other, depth+1) {
				return false
			}
		}
		return true
	case nil, bool:
		return left == right
	}
	x, y := reflect.ValueOf(left), reflect.ValueOf(right)
	if x.Kind() == reflect.Map && y.Kind() == reflect.Map && x.Type() == y.Type() && x.Len() == y.Len() {
		return c.settled(a, b, depth) || c.equalMaps(x, y, depth+1)
	}
	return reflect.DeepEqual(left, right)
}

// equalMaps compares two maps of one type and length that JSON has no object for,
// such as a map[any]any. Their keys match as Go values.
func (c *comparison) equalMaps(x, y reflect.Value, depth int) bool {
	for iter := x.MapRange(); iter.Next(); {
		other := y.MapIndex(iter.Key())
		if !other.IsValid() || !c.equal(iter.Value().Interface(), other.Interface(), depth) {
			return false
		}
	}
	return true
}

// shape is JSONShape under the comparison's reading of nil.
func (c *comparison) shape(v any) any {
	if c.nilAsEmpty {
		switch v.(type) {
		case []any, map[string]any:
			return v
		}
	}
	return JSONShape(v)
}

// settled reports whether two containers of one length need no look inside:
// they are one container, of one type, or this comparison has met the pair
// before. The pair it met is equal or the comparison ends in false where the
// difference is found, so taking it as equal changes no answer.
func (c *comparison) settled(a, b any, depth int) bool {
	x, y := reflect.ValueOf(a), reflect.ValueOf(b)
	if !hasIdentity(x) || !hasIdentity(y) {
		return false
	}
	left, right := x.Pointer(), y.Pointer()
	if left == right && x.Type() == y.Type() {
		return true
	}
	c.visits++
	if c.seen == nil {
		if c.visits <= visitBudget && depth <= maxPlainDepth {
			return false
		}
		c.seen = make(map[containerPair]struct{})
	}
	pair := containerPair{a: left, b: right, length: x.Len(), left: x.Type(), right: y.Type()}
	if _, met := c.seen[pair]; met {
		return true
	}
	c.seen[pair] = struct{}{}
	return false
}

// hasIdentity reports whether v is a slice or a map. An array is neither: it is
// held by value, so it can reach itself only through one of them.
func hasIdentity(v reflect.Value) bool {
	return v.Kind() == reflect.Slice || v.Kind() == reflect.Map
}

// number is a Go number held without rounding, as one of the three forms
// reflect reads it in.
type number struct {
	kind reflect.Kind // reflect.Int64, reflect.Uint64 or reflect.Float64
	i    int64
	u    uint64
	f    float64
}

// value returns n as the Go type of its form.
func (n number) value() any {
	switch n.kind {
	case reflect.Int64:
		return n.i
	case reflect.Uint64:
		return n.u
	default:
		return n.f
	}
}

// numberOf reads v as ExactNumber does, without allocating unless v is a
// json.Number. ok is false when v is not a number, or is NaN.
func numberOf(v any) (n number, ok bool) {
	if text, ok := v.(json.Number); ok {
		return spelledNumber(string(text))
	}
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

// spelledNumber reads the text of a json.Number: exactly when it is a whole
// number that an int64 or uint64 holds, however it is spelled (1e3, 7.0), and
// otherwise as the nearest float64. ok is false for text that is not a JSON
// number, or is past the range of a float64, or is a fraction whose nearest
// float64 is a whole number (1.00000000000000000001, 1e-400): read as that
// whole number it would be an integer, and equal to one, when what was written
// is neither.
func spelledNumber(text string) (n number, ok bool) {
	// strconv also reads text JSON has no number for, such as "+1" and "inf".
	if !IsJSONNumber(text) {
		return number{}, false
	}
	if n, ok := integerOf(text); ok {
		return n, true
	}
	digits, point, far := significand(text)
	switch {
	case digits == "":
		return number{kind: reflect.Int64}, true
	case far || point > maxDecimalPoint || point < -maxDecimalPoint:
		return number{}, false
	}
	sign := ""
	if strings.HasPrefix(text, "-") {
		sign = "-"
	}
	whole := point >= len(digits)
	// An int64 or a uint64 holds no more than 20 digits.
	if whole && point <= 20 {
		if n, ok := integerOf(sign + digits + strings.Repeat("0", point-len(digits))); ok {
			return n, true
		}
	}
	// strconv gives up counting an exponent at 10000 and misreads long runs of
	// zeros beside a large one, so it is handed the significand and its place.
	f, err := strconv.ParseFloat(sign+"0."+digits+"e"+strconv.Itoa(point), 64)
	if err != nil || (!whole && f == math.Trunc(f)) {
		return number{}, false
	}
	return number{kind: reflect.Float64, f: f}, true
}

// IsWholeJSONNumber reports whether text is a JSON number with no fraction,
// however it is spelled (1e3, 7.0). It reads the digits, since the nearest
// float64 of a fraction such as 1.9999999999999999 can be a whole number. It
// says false for an exponent of farExponent or more, which it does not count.
func IsWholeJSONNumber(text string) bool {
	if !IsJSONNumber(text) {
		return false
	}
	digits, point, far := significand(text)
	return digits == "" || !far && point >= len(digits)
}

// IsJSONNumber reports whether text is a JSON number and nothing else.
func IsJSONNumber(text string) bool {
	// json.Valid takes any JSON value, with space around it.
	if text == "" || strings.TrimLeft(text[:1], "-0123456789") != "" || strings.TrimLeft(text[len(text)-1:], "0123456789") != "" {
		return false
	}
	return json.Valid([]byte(text))
}

// integerOf reads digits as the integer an int64 or a uint64 holds.
func integerOf(digits string) (n number, ok bool) {
	if i, err := strconv.ParseInt(digits, 10, 64); err == nil {
		return number{kind: reflect.Int64, i: i}, true
	}
	if u, err := strconv.ParseUint(digits, 10, 64); err == nil {
		return number{kind: reflect.Uint64, u: u}, true
	}
	return number{}, false
}

const (
	// maxDecimalPoint is further from the digits than the decimal point of any
	// float64 but zero: the largest is below 1e309 and the smallest above 1e-324.
	maxDecimalPoint = 400
	// farExponent is an exponent no text short enough to be held brings back
	// into range with zeros.
	farExponent = 1 << 30
)

// significand reads text, a JSON number, as 0.digits times ten to the power
// point, where digits neither begins nor ends with 0 and is empty for zero. The
// number is whole exactly when point is at least len(digits). far reports an
// exponent of farExponent or more either way, and point is then not set.
func significand(text string) (digits string, point int, far bool) {
	mantissa, exponent := text, ""
	if at := strings.IndexAny(text, "eE"); at >= 0 {
		mantissa, exponent = text[:at], text[at+1:]
	}
	whole, fraction, _ := strings.Cut(strings.TrimPrefix(mantissa, "-"), ".")
	digits = strings.TrimLeft(whole+fraction, "0")
	point = len(whole) - (len(whole) + len(fraction) - len(digits))
	digits = strings.TrimRight(digits, "0")
	if exponent == "" || digits == "" {
		return digits, point, false
	}
	shift, err := strconv.Atoi(exponent)
	if err != nil || shift >= farExponent || shift <= -farExponent {
		return digits, 0, true
	}
	return digits, point + shift, false
}

// UnreadNumber finds a json.Number that spells no number these functions read
// (see spelledNumber), in v or at any depth of the slices, arrays and maps it
// holds. at is the map keys and the indexes leading to it, and the one returned
// is the first by index and by key in sorted order, each slice and map being
// walked where it is first met. Only a map no decoder gives has no such order:
// one keyed by pointers, or by two keys that are written and printed alike
// and whose types have one name.
func UnreadNumber(v any) (n json.Number, at []any, found bool) {
	var search unreadSearch
	if _, found = search.find(v, 0); !found {
		return "", nil, false
	}
	// Remembering from the start keeps a value that reaches itself out of at.
	first := unreadSearch{ordered: true, seen: make(map[container]struct{})}
	n, _ = first.find(v, 0)
	return n, first.at, true
}

// unreadSearch walks a value once. A slice or map met a second time is not
// walked again, which is remembered only once visitBudget of them have been
// walked or one lies maxPlainDepth levels down, since a decoded value is a tree
// and remembering costs a map entry for each.
type unreadSearch struct {
	// ordered visits a map's keys in sorted order and keeps in at the keys and
	// indexes that lead to where the search stands.
	ordered bool
	at      []any
	visits  int
	seen    map[container]struct{}
}

// container identifies a slice or a map. A slice of arrays starts where a slice
// of its first array does, so the type is part of it.
type container struct {
	pointer uintptr
	length  int
	kind    reflect.Type
}

// enter reports whether v, a slice or map of length members, is to be walked.
func (s *unreadSearch) enter(v any, length, depth int) bool {
	if length == 0 {
		return false
	}
	s.visits++
	if s.seen == nil {
		if s.visits <= visitBudget && depth <= maxPlainDepth {
			return true
		}
		s.seen = make(map[container]struct{})
	}
	rv := reflect.ValueOf(v)
	id := container{pointer: rv.Pointer(), length: length, kind: rv.Type()}
	if _, met := s.seen[id]; met {
		return false
	}
	s.seen[id] = struct{}{}
	return true
}

// writtenName is jsonName, except that a key whose MarshalText panics has no
// written name, as fmt gives it a printed one all the same.
func writtenName(key reflect.Value) (name string, ok bool) {
	defer func() {
		if recover() != nil {
			name, ok = "", false
		}
	}()
	return jsonName(key)
}

// mayHoldNumber reports whether a member of type t can be or hold a json.Number,
// so that a []string or a []float64 is not read member by member.
func mayHoldNumber(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Interface, reflect.Slice, reflect.Array, reflect.Map:
		return true
	}
	return t == reflect.TypeFor[json.Number]()
}

// step searches item, which index i of the container above leads to, or key
// when i is negative. The two are apart so that an index is put in an interface
// only where at is kept.
func (s *unreadSearch) step(i int, key string, item any, depth int) (json.Number, bool) {
	if !s.ordered {
		return s.find(item, depth)
	}
	if i < 0 {
		s.at = append(s.at, key)
	} else {
		s.at = append(s.at, i)
	}
	if n, found := s.find(item, depth); found {
		return n, true
	}
	s.at = s.at[:len(s.at)-1]
	return "", false
}

func (s *unreadSearch) find(v any, depth int) (json.Number, bool) {
	switch x := v.(type) {
	case nil, string, bool, float32, float64, int, int8, int16, int32, int64,
		uint, uint8, uint16, uint32, uint64, []byte:
		return "", false
	case json.Number:
		_, read := spelledNumber(string(x))
		return x, !read
	case []any:
		if !s.enter(v, len(x), depth) {
			return "", false
		}
		for i, item := range x {
			if n, found := s.step(i, "", item, depth+1); found {
				return n, true
			}
		}
		return "", false
	case map[string]any:
		if !s.enter(v, len(x), depth) {
			return "", false
		}
		if !s.ordered {
			for _, item := range x {
				if n, found := s.find(item, depth+1); found {
					return n, true
				}
			}
			return "", false
		}
		for _, name := range maputil.SortedKeys(x) {
			if n, found := s.step(-1, name, x[name], depth+1); found {
				return n, true
			}
		}
		return "", false
	}

	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Slice, reflect.Map:
		if !mayHoldNumber(rv.Type().Elem()) || !s.enter(v, rv.Len(), depth) {
			return "", false
		}
	case reflect.Array:
		if !mayHoldNumber(rv.Type().Elem()) {
			return "", false
		}
	default:
		return "", false
	}
	if rv.Kind() != reflect.Map {
		for i := range rv.Len() {
			if n, found := s.step(i, "", rv.Index(i).Interface(), depth+1); found {
				return n, true
			}
		}
		return "", false
	}
	// The members come from the iterator: a NaN key cannot be looked up.
	members := rv.MapRange()
	if !s.ordered {
		for members.Next() {
			if n, found := s.find(members.Value().Interface(), depth+1); found {
				return n, true
			}
		}
		return "", false
	}
	type member struct {
		key, kind, printed string
		value              any
	}
	var sorted []member
	for members.Next() {
		key := members.Key()
		if key.Kind() == reflect.Interface {
			key = key.Elem()
		}
		// The key is named as JSON writes it where it can be written, since
		// fmt asks a String method that may say something else.
		name, kind, printed := "<nil>", "", "<nil>"
		if key.IsValid() {
			kind, printed = key.Type().String(), fmt.Sprint(key)
			name = printed
			if written, ok := writtenName(key); ok {
				name = written
			}
		}
		sorted = append(sorted, member{key: name, kind: kind, printed: printed, value: members.Value().Interface()})
	}
	// Keys of two types can be written alike, and two keys of one type can
	// too, so the type and then what fmt prints break the tie.
	slices.SortStableFunc(sorted, func(a, b member) int {
		return cmp.Or(strings.Compare(a.key, b.key), strings.Compare(a.kind, b.kind), strings.Compare(a.printed, b.printed))
	})
	for _, m := range sorted {
		if n, found := s.step(-1, m.key, m.value, depth+1); found {
			return n, true
		}
	}
	return "", false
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
		i, whole := wholeInt64(y.f)
		return whole && i == x.i, true
	default:
		u, whole := wholeUint64(y.f)
		return whole && u == x.u, true
	}
}

// wholeInt64 returns f as an int64 when it is one. The conversion is exact for a
// whole float in range, and 2^63 is the first float past the range.
func wholeInt64(f float64) (int64, bool) {
	if f != math.Trunc(f) || f < math.MinInt64 || f >= -math.MinInt64 {
		return 0, false
	}
	return int64(f), true
}

// wholeUint64 returns f as a uint64 when it is one, as wholeInt64 does. 2^64 is
// the first float past the range.
func wholeUint64(f float64) (uint64, bool) {
	if f != math.Trunc(f) || f < 0 || f >= 1<<64 {
		return 0, false
	}
	return uint64(f), true
}

// CompareNumbers orders a against b, two numbers of which one is written outside
// the document the other comes from. Two integers compare exactly. When either is
// a float64 both compare as float64 values, since a document's integer may have
// been rounded on its way into one: the integer the document writes then still
// equals the same integer written elsewhere. ok is false when either is not a
// number, or is NaN.
func CompareNumbers(a, b any) (order int, ok bool) {
	x, ok := numberOf(a)
	if !ok {
		return 0, false
	}
	y, ok := numberOf(b)
	if !ok {
		return 0, false
	}
	switch {
	case x.kind == reflect.Float64 || y.kind == reflect.Float64:
		return cmp.Compare(x.float(), y.float()), true
	case x.kind == reflect.Int64 && y.kind == reflect.Int64:
		return cmp.Compare(x.i, y.i), true
	case x.kind == reflect.Int64 && x.i < 0:
		return -1, true
	case y.kind == reflect.Int64 && y.i < 0:
		return 1, true
	default:
		return cmp.Compare(x.unsigned(), y.unsigned()), true
	}
}

// float returns n rounded to the nearest float64.
func (n number) float() float64 {
	switch n.kind {
	case reflect.Int64:
		return float64(n.i)
	case reflect.Uint64:
		return float64(n.u)
	default:
		return n.f
	}
}

// unsigned returns n, an integer that is not negative, as a uint64.
func (n number) unsigned() uint64 {
	if n.kind == reflect.Int64 {
		return uint64(n.i) //nolint:gosec // G115: n is not negative
	}
	return n.u
}

// Text returns v as fmt prints it, except that a float64, a float32 or a
// json.Number that is an integer an int64 or a uint64 holds is printed in digits,
// alone or inside a []any or a map[string]any: 1000000 is 1000000 whether it was
// read from YAML as an int or from JSON as a float64, which fmt prints as 1e+06.
func Text(v any) string {
	return fmt.Sprint(integersAsIntegers(v))
}

// integersAsIntegers returns v with each whole float64 or json.Number in it, in
// lists and maps too, as an integer type where one holds it.
func integersAsIntegers(v any) any {
	switch x := v.(type) {
	case float32, float64, json.Number:
		n, ok := numberOf(x)
		if !ok {
			break
		}
		if n.kind != reflect.Float64 {
			// A json.Number that spells a whole number (1e6) is that integer.
			return n.value()
		}
		if i, whole := wholeInt64(n.f); whole {
			return i
		}
		if u, whole := wholeUint64(n.f); whole {
			return u
		}
	case []any:
		out := make([]any, len(x))
		for i := range x {
			out[i] = integersAsIntegers(x[i])
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		for name, value := range x {
			out[name] = integersAsIntegers(value)
		}
		return out
	}
	return v
}

// ExactNumber returns v without rounding, or nil when v is not a number. A
// json.Number is the number a parse of its text gives (see spelledNumber).
func ExactNumber(v any) *big.Float {
	n, ok := numberOf(v)
	if !ok {
		return nil
	}
	return n.exact()
}

func (n number) exact() *big.Float {
	switch n.kind {
	case reflect.Int64:
		return new(big.Float).SetInt64(n.i)
	case reflect.Uint64:
		return new(big.Float).SetUint64(n.u)
	default:
		return big.NewFloat(n.f)
	}
}

// appendKey appends a spelling of n that two numbers share exactly when they are
// equal, whatever form each is held in.
func (n number) appendKey(key []byte) []byte {
	switch n.kind {
	case reflect.Int64:
		return strconv.AppendInt(key, n.i, 10)
	case reflect.Uint64:
		return strconv.AppendUint(key, n.u, 10)
	}
	if i, whole := wholeInt64(n.f); whole {
		return strconv.AppendInt(key, i, 10)
	}
	if u, whole := wholeUint64(n.f); whole {
		return strconv.AppendUint(key, u, 10)
	}
	return strconv.AppendFloat(key, n.f, 'x', -1, 64)
}

// AppendJSONKey appends a spelling of v that two values share exactly when
// JSONEqual holds, NaN apart, so a set of values is searched without comparing
// every pair. ok is false when v is or holds a value with no such spelling (a
// struct or a pointer, say) or reaches itself, and v then has to be compared with
// JSONEqual. Two equal values have the same ok. What was appended before ok turned
// false says nothing.
func AppendJSONKey(key []byte, v any) (out []byte, ok bool) {
	return appendJSONKey(key, v, trail{next: maxPlainDepth})
}

// trail finds a value that reaches itself on the way down through it, holding
// only one container met above. At depth next that container is replaced by the
// one there and next is doubled, so once a cycle has been entered and its length
// is within next, the container held comes round again.
type trail struct {
	depth, next int
	above       containerID
}

// containerID identifies a slice or a map.
type containerID struct {
	pointer uintptr
	length  int
}

// enter returns the trail one container further down, and whether v is the
// container held.
func (t trail) enter(v any) (down trail, cyclic bool) {
	t.depth++
	if t.depth < maxPlainDepth {
		return t, false
	}
	rv := reflect.ValueOf(v)
	if !hasIdentity(rv) {
		return t, false
	}
	id := containerID{pointer: rv.Pointer(), length: rv.Len()}
	if id == t.above {
		return t, true
	}
	if t.depth >= t.next {
		t.above, t.next = id, 2*t.depth
	}
	return t, false
}

func appendJSONKey(key []byte, v any, t trail) (out []byte, ok bool) {
	if n, ok := numberOf(v); ok {
		return n.appendKey(key), true
	}
	switch x := JSONShape(v).(type) {
	case string:
		return strconv.AppendQuote(key, x), true
	case []any:
		t, cyclic := t.enter(v)
		if cyclic {
			return key, false
		}
		key = append(key, '[')
		for _, item := range x {
			if key, ok = appendJSONKey(key, item, t); !ok {
				return key, false
			}
			key = append(key, ',')
		}
		return append(key, ']'), true
	case map[string]any:
		t, cyclic := t.enter(v)
		if cyclic {
			return key, false
		}
		key = append(key, '{')
		for _, name := range maputil.SortedKeys(x) {
			key = append(strconv.AppendQuote(key, name), ':')
			if key, ok = appendJSONKey(key, x[name], t); !ok {
				return key, false
			}
			key = append(key, ',')
		}
		return append(key, '}'), true
	case json.Number:
		// It spells no number, and may hold any text.
		return strconv.AppendQuote(append(key, "json.Number:"...), string(x)), true
	case nil, bool, float32, float64, []byte:
		// A float reaching here is NaN.
		return fmt.Appendf(key, "%T:%v", x, x), true
	default:
		return key, false
	}
}
