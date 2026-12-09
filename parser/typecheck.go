package parser

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
)

// A document's three decoders disagree about a value of the wrong type: the JSON
// struct decoder refuses the whole document, the YAML one coerces `title: 5` to
// "5", and decodeFromMap drops the value without a word (#710). The check below
// reads the generic map every parse path already builds, before any of them
// decodes, and reports each such value at its full path. A document with a fault
// is then built by decodeFromMap, so the three agree: the field is empty, the rest
// of the document is returned, and the fault is in ParseResult.Errors.
//
// checkOAS2Document, checkOAS3Document and each check<Type> are generated beside
// decodeFromMap from the same field list, so a new field is checked as it is
// decoded. A null is no fault: both decoders leave the field empty.

// faults collects what the check finds and tracks where it is. The position is a
// stack of segments reused for the whole walk, so a document with no fault
// allocates nothing for it; a path becomes a string only for a fault.
type faults struct {
	errs []error
	segs []faultSeg
	// foreignMap records an object whose keys are not all strings. The YAML
	// decoder produces map[any]any for one, as for `200:` under responses, which
	// the typed YAML decode reads and decodeFromMap does not.
	foreignMap bool
}

type faultSeg struct {
	key   string
	idx   int
	isIdx bool
}

func (f *faults) push(key string) { f.segs = append(f.segs, faultSeg{key: key}) }

func (f *faults) pushIndex(i int) { f.segs = append(f.segs, faultSeg{idx: i, isIdx: true}) }

func (f *faults) pop() { f.segs = f.segs[:len(f.segs)-1] }

func (f *faults) path() string {
	var b strings.Builder
	for _, s := range f.segs {
		if s.isIdx {
			b.WriteString("[" + strconv.Itoa(s.idx) + "]")
			continue
		}
		if b.Len() > 0 {
			b.WriteByte('.')
		}
		b.WriteString(s.key)
	}
	return b.String()
}

// wrong reports the value at the current position.
func (f *faults) wrong(want string, got any) {
	if got == nil {
		// An entry written as null is an empty one, as it is for every decoder.
		return
	}
	if _, ok := got.(map[any]any); ok {
		f.foreignMap = true
		return
	}
	f.errs = append(f.errs, fmt.Errorf("parser: invalid type at '%s': expected %s, got %s", f.path(), want, describeValue(got)))
}

// wrongAt reports the value under key of the current position.
func (f *faults) wrongAt(key, want string, got any) {
	f.push(key)
	f.wrong(want, got)
	f.pop()
}

func describeValue(v any) string {
	switch t := v.(type) {
	case nil:
		return "null"
	case string:
		return "string"
	case bool:
		return "boolean"
	case []any:
		return "array"
	case map[string]any:
		return "object"
	case float64, float32:
		return "number"
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return "integer"
	default:
		return fmt.Sprintf("%T", t)
	}
}

// quotedPath returns the text between the first pair of single quotes in a
// message, which is where both a fault and a structure error name their path.
func quotedPath(msg string) string {
	start := strings.IndexByte(msg, '\'')
	if start < 0 {
		return ""
	}
	end := strings.IndexByte(msg[start+1:], '\'')
	if end < 0 {
		return ""
	}
	return msg[start+1 : start+1+end]
}

// withoutFaultedFields drops each structure error that a fault already accounts
// for, so the empty field a fault leaves behind is not also reported as missing:
// an error naming a faulted path, or one about `required` naming the object whose
// `required` is faulted (a path parameter whose `required: "yes"` is not true).
func withoutFaultedFields(errs, faulted []error) []error {
	if len(faulted) == 0 || len(errs) == 0 {
		return errs
	}
	paths := make(map[string]bool, len(faulted))
	requiredOwners := make(map[string]bool)
	for _, fault := range faulted {
		path := quotedPath(fault.Error())
		paths[path] = true
		if owner, ok := strings.CutSuffix(path, ".required"); ok {
			requiredOwners[owner] = true
		}
	}
	kept := errs[:0:0]
	for _, err := range errs {
		msg := err.Error()
		path := quotedPath(msg)
		if paths[path] || (requiredOwners[path] && strings.Contains(msg, "required")) {
			continue
		}
		kept = append(kept, err)
	}
	return kept
}

// checkDocumentTypes runs the check over a decoded document and returns its
// faults. It returns nil for a version it has no check for, which the decode
// that follows refuses.
func checkDocumentTypes(data map[string]any, version string) []error {
	v, ok := ParseVersion(version)
	if !ok {
		return nil
	}
	var f faults
	run := func() {
		if v == OASVersion20 {
			checkOAS2Document(data, &f)
		} else {
			checkOAS3Document(data, &f)
		}
	}
	run()
	if f.foreignMap {
		// Rewrite the document's objects as map[string]any, as the JSON decoder
		// builds them, and check again. Only a document with such an object pays.
		collisions := make([]error, 0, len(f.errs))
		normalizeMapKeys(data, &faults{segs: f.segs[:0]}, &collisions)
		f = faults{segs: f.segs[:0]}
		run()
		f.errs = append(collisions, f.errs...)
	}
	// The checks range over maps, so the order they find faults in changes from
	// run to run; each message carries its full path, which makes it a stable key.
	slices.SortFunc(f.errs, func(a, b error) int { return cmp.Compare(a.Error(), b.Error()) })
	return f.errs
}

// normalizeMapKeys rewrites every map[any]any under m as a map[string]any, in
// place, spelling a key that is not a string as fmt.Sprint does. Two keys that
// spell alike (`01` and "1") cannot both be kept, so each is reported.
func normalizeMapKeys(m map[string]any, f *faults, collisions *[]error) {
	for k, v := range m {
		f.push(k)
		m[k] = normalizeValue(v, f, collisions)
		f.pop()
	}
}

func normalizeValue(v any, f *faults, collisions *[]error) any {
	switch t := v.(type) {
	case map[string]any:
		normalizeMapKeys(t, f, collisions)
		return t
	case map[any]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			key := fmt.Sprint(k)
			f.push(key)
			if _, dup := out[key]; dup {
				*collisions = append(*collisions, fmt.Errorf("parser: duplicate key at '%s': two keys of the object are spelled alike once read as strings", f.path()))
			}
			out[key] = normalizeValue(val, f, collisions)
			f.pop()
		}
		return out
	case []any:
		for i, e := range t {
			f.pushIndex(i)
			t[i] = normalizeValue(e, f, collisions)
			f.pop()
		}
		return t
	default:
		return v
	}
}

func faultString(m map[string]any, key string, f *faults) {
	if v, ok := m[key]; ok && v != nil {
		if _, ok := v.(string); !ok {
			f.wrongAt(key, "string", v)
		}
	}
}

func faultBool(m map[string]any, key string, f *faults) {
	if v, ok := m[key]; ok && v != nil {
		if _, ok := v.(bool); !ok {
			f.wrongAt(key, "boolean", v)
		}
	}
}

func isNumber(v any) bool {
	switch v.(type) {
	case float64, float32, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return true
	}
	return false
}

func faultNumber(m map[string]any, key string, f *faults) {
	if v, ok := m[key]; ok && v != nil && !isNumber(v) {
		f.wrongAt(key, "number", v)
	}
}

func faultInt(m map[string]any, key string, f *faults) {
	v, ok := m[key]
	if !ok || v == nil {
		return
	}
	switch n := v.(type) {
	case float64:
		if n == math.Trunc(n) && n >= math.MinInt && n < -math.MinInt64 {
			return
		}
	case float32:
		if float64(n) == math.Trunc(float64(n)) {
			return
		}
	case int, int8, int16, int32, int64, uint8, uint16, uint32:
		return
	case uint:
		if n <= math.MaxInt {
			return
		}
	case uint64:
		if n <= math.MaxInt {
			return
		}
	}
	f.wrongAt(key, "integer", v)
}

func faultArray(m map[string]any, key string, f *faults) {
	if v, ok := m[key]; ok && v != nil {
		if _, ok := v.([]any); !ok {
			f.wrongAt(key, "array", v)
		}
	}
}

func faultObject(m map[string]any, key string, f *faults) {
	if v, ok := m[key]; ok && v != nil {
		if _, ok := v.(map[string]any); !ok {
			f.wrongAt(key, "object", v)
		}
	}
}

// faultStrings reports each element of v that is not a string, or v itself when
// it is not an array.
func faultStrings(v any, f *faults) {
	arr, ok := v.([]any)
	if !ok {
		f.wrong("array of strings", v)
		return
	}
	for i, item := range arr {
		if _, ok := item.(string); !ok {
			f.pushIndex(i)
			f.wrong("string", item)
			f.pop()
		}
	}
}

func faultStringSlice(m map[string]any, key string, f *faults) {
	if v, ok := m[key]; ok && v != nil {
		f.push(key)
		faultStrings(v, f)
		f.pop()
	}
}

func faultStringMap(m map[string]any, key string, f *faults) {
	faultValueMap(m, key, f, "string", func(v any) bool { _, ok := v.(string); return ok })
}

func faultBoolMap(m map[string]any, key string, f *faults) {
	faultValueMap(m, key, f, "boolean", func(v any) bool { _, ok := v.(bool); return ok })
}

func faultValueMap(m map[string]any, key string, f *faults, want string, ok func(any) bool) {
	v, present := m[key]
	if !present || v == nil {
		return
	}
	f.push(key)
	defer f.pop()
	sub, isObject := v.(map[string]any)
	if !isObject {
		f.wrong("object", v)
		return
	}
	for k, val := range sub {
		if !ok(val) {
			f.wrongAt(k, want, val)
		}
	}
}

func faultDependentRequired(m map[string]any, key string, f *faults) {
	v, present := m[key]
	if !present || v == nil {
		return
	}
	f.push(key)
	defer f.pop()
	sub, ok := v.(map[string]any)
	if !ok {
		f.wrong("object", v)
		return
	}
	for k, val := range sub {
		f.push(k)
		faultStrings(val, f)
		f.pop()
	}
}

// faultSchema checks a value that is a schema: an object, or a boolean.
func faultSchema(v any, f *faults) {
	switch t := v.(type) {
	case nil, bool:
	case map[string]any:
		checkSchema(t, f)
	default:
		f.wrong("object or boolean", v)
	}
}

// faultSchemaSlice checks a field holding an array of schemas.
func faultSchemaSlice(m map[string]any, key string, f *faults) {
	v, ok := m[key]
	if !ok || v == nil {
		return
	}
	f.push(key)
	defer f.pop()
	arr, ok := v.([]any)
	if !ok {
		f.wrong("array", v)
		return
	}
	for i, item := range arr {
		f.pushIndex(i)
		faultSchema(item, f)
		f.pop()
	}
}

// faultSchemaOrBool checks a field that holds a schema, a boolean, or in OAS 2.0
// an array of schemas.
func faultSchemaOrBool(m map[string]any, key string, f *faults) {
	v, ok := m[key]
	if !ok || v == nil {
		return
	}
	f.push(key)
	defer f.pop()
	if arr, ok := v.([]any); ok {
		for i, item := range arr {
			f.pushIndex(i)
			faultSchema(item, f)
			f.pop()
		}
		return
	}
	faultSchema(v, f)
}

// faultPaths checks a Paths Object: every entry that is not an extension holds a
// Path Item.
func faultPaths(m map[string]any, key string, f *faults) {
	v, ok := m[key]
	if !ok || v == nil {
		return
	}
	f.push(key)
	defer f.pop()
	sub, ok := v.(map[string]any)
	if !ok {
		f.wrong("object", v)
		return
	}
	for k, item := range sub {
		if isExtensionKey(k) {
			continue
		}
		f.push(k)
		if im, ok := item.(map[string]any); ok {
			checkPathItem(im, f)
		} else {
			f.wrong("object", item)
		}
		f.pop()
	}
}

func faultCallbacks(m map[string]any, key string, f *faults) {
	v, ok := m[key]
	if !ok || v == nil {
		return
	}
	f.push(key)
	defer f.pop()
	sub, ok := v.(map[string]any)
	if !ok {
		f.wrong("object", v)
		return
	}
	for name, entry := range sub {
		f.push(name)
		if em, ok := entry.(map[string]any); !ok {
			f.wrong("object", entry)
		} else if _, isRef := em[jsonKeyRef]; isRef {
			checkReference(em, f)
		} else {
			for expr, item := range em {
				if isExtensionKey(expr) {
					continue
				}
				f.push(expr)
				if im, ok := item.(map[string]any); ok {
					checkPathItem(im, f)
				} else {
					f.wrong("object", item)
				}
				f.pop()
			}
		}
		f.pop()
	}
}

func faultSecurityRequirements(m map[string]any, key string, f *faults) {
	v, ok := m[key]
	if !ok || v == nil {
		return
	}
	f.push(key)
	defer f.pop()
	arr, ok := v.([]any)
	if !ok {
		f.wrong("array", v)
		return
	}
	for i, item := range arr {
		f.pushIndex(i)
		if im, ok := item.(map[string]any); ok {
			for name, scopes := range im {
				f.push(name)
				faultStrings(scopes, f)
				f.pop()
			}
		} else {
			f.wrong("object", item)
		}
		f.pop()
	}
}

// checkResponses checks a Responses Object: every key that is not an extension
// holds a Response.
func checkResponses(m map[string]any, f *faults) {
	for key, value := range m {
		if isExtensionKey(key) {
			continue
		}
		f.push(key)
		if sub, ok := value.(map[string]any); ok {
			checkResponse(sub, f)
		} else {
			f.wrong("object", value)
		}
		f.pop()
	}
}
