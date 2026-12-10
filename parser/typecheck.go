package parser

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v4"
)

// The check reads the document being parsed. A value of the wrong type that
// $ref resolution brings in from another file or URL, or from a part of this one
// the check does not read (an extension), is dropped without a report.
//
// A document's three decoders disagree about a value of the wrong type: the JSON
// struct decoder refuses the whole document, the YAML one coerces `title: 5` to
// "5", and decodeFromMap drops the value without a word (#710). The check below
// reads the generic map every parse path already builds, before any of them
// decodes, and reports each such value at its full path. A document with a fault
// is then built by decodeFromMap, so the three agree: the field is empty, the rest
// of the document is returned, and the fault is in ParseResult.Errors. The
// schema-or-bool fields are the exception: decodeFromMap keeps what was written.
//
// checkOAS2Document, checkOAS3Document and each check<Type> are generated beside
// decodeFromMap from the same field list, so a new field is checked as it is
// decoded. A null is no fault. In a map of objects (properties, paths, responses)
// a null entry is kept by the struct decoders and left out by decodeFromMap.

// ErrInvalidType is matched by each error in ParseResult.Errors that reports a
// value of the wrong type for its field.
var ErrInvalidType = errors.New("parser: invalid type")

// InvalidTypeError returns the first of r.Errors that matches [ErrInvalidType],
// or nil. Document does not hold such a value (a schema-or-bool field aside), so
// writing Document back out would lose it.
func (r *ParseResult) InvalidTypeError() error {
	for _, err := range r.Errors {
		if errors.Is(err, ErrInvalidType) {
			return err
		}
	}
	return nil
}

// An author chooses how many values are wrong and how long the path to them is,
// so what the check keeps is bounded in both.
const (
	// maxTypeFaults is how many faults are listed. The rest are only counted.
	maxTypeFaults = 1000
	// maxPathSegments is how many segments of a long path a message keeps at each
	// end, and maxSegmentBytes how much of one segment.
	maxPathSegments = 32
	maxSegmentBytes = 128
	// maxDatePathBytes bounds the exact paths held to read dates again as text.
	// Past it, the dates are reported as faults.
	maxDatePathBytes = 1 << 20
)

// faults collects what the check finds and tracks where it is. The position is a
// stack of segments reused for the whole walk, so a document with no fault
// allocates nothing for it; a path becomes a string only for a fault.
type faults struct {
	errs []error
	segs []faultSeg
	// timestamps are the paths of dates where a string is expected. The YAML
	// decoder reads an unquoted date as a time.Time, which cannot be handed back as
	// the text the document wrote.
	timestamps []string
	// dateBytes is the length of the paths in timestamps, and tooManyDates is set
	// once that passed maxDatePathBytes.
	dateBytes    int
	tooManyDates bool
	// unlisted counts the faults dropped past maxTypeFaults.
	unlisted int
	// datesRead is set once the document has been read with its dates as text, so a
	// date still found where a string belongs could not be, and is a fault.
	datesRead bool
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
	if _, ok := got.(time.Time); ok && !f.datesRead && !f.tooManyDates {
		path := f.path()
		if f.dateBytes += len(path); f.dateBytes <= maxDatePathBytes {
			f.timestamps = append(f.timestamps, path)
			return
		}
		f.tooManyDates = true
	}
	f.errs = append(f.errs, fmt.Errorf("%w at '%s': expected %s, got %s", ErrInvalidType, f.shortPath(), want, describeValue(got)))
	// Trimmed in batches, keeping the first by message so that the same ones are
	// listed on every run, whatever order the maps came out in.
	if len(f.errs) >= 2*maxTypeFaults {
		f.trim()
	}
}

// trim sorts the faults and drops those past maxTypeFaults.
func (f *faults) trim() {
	slices.SortFunc(f.errs, func(a, b error) int { return cmp.Compare(a.Error(), b.Error()) })
	if over := len(f.errs) - maxTypeFaults; over > 0 {
		f.unlisted += over
		clear(f.errs[maxTypeFaults:])
		f.errs = f.errs[:maxTypeFaults]
	}
}

// listed returns the faults to report, with a last one counting any dropped.
func (f *faults) listed() []error {
	f.trim()
	if f.unlisted > 0 {
		f.errs = append(f.errs, fmt.Errorf("%w: %d more values are not listed", ErrInvalidType, f.unlisted))
	}
	return f.errs
}

// shortPath is path with a very long one cut down, for a message.
func (f *faults) shortPath() string {
	var b strings.Builder
	for i := 0; i < len(f.segs); i++ {
		if len(f.segs) > 2*maxPathSegments && i == maxPathSegments {
			b.WriteString("...")
			i = len(f.segs) - maxPathSegments
		}
		s := f.segs[i]
		if s.isIdx {
			b.WriteString("[" + strconv.Itoa(s.idx) + "]")
			continue
		}
		if b.Len() > 0 {
			b.WriteByte('.')
		}
		if len(s.key) > maxSegmentBytes {
			b.WriteString(strings.ToValidUTF8(s.key[:maxSegmentBytes], ""))
			b.WriteString("...")
			continue
		}
		b.WriteString(s.key)
	}
	return b.String()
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
	case float64, float32, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return "number"
	case time.Time:
		return "date"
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

// typeCheck is what checkDocumentTypes found in a document.
type typeCheck struct {
	// data is the document to read from here on: the one given, or when YAML
	// wrote a date where a string belongs, the document read again with its dates
	// kept as text.
	data map[string]any
	// faults are the wrong-typed values, in a stable order.
	faults []error
	// useMap reports that a fault means the document has to be built by
	// decodeFromMap.
	useMap bool
	// dateTexts are the paths whose dates data holds as text, so a document read
	// again from its bytes has to read those the same way.
	dateTexts map[string]bool
}

// checkDocumentTypes runs the check over a decoded document. root is the document's
// yaml.Node when it is YAML, which is what lets a date be read as the text written;
// it is nil for JSON. It returns no faults for a version it has no check for, which
// the decode that follows refuses.
func checkDocumentTypes(data map[string]any, version string, root *yaml.Node) typeCheck {
	v, ok := ParseVersion(version)
	if !ok {
		return typeCheck{data: data}
	}
	f := faults{segs: make([]faultSeg, 0, 32)}
	run := func() {
		if v == OASVersion20 {
			checkOAS2Document(data, &f)
		} else {
			checkOAS3Document(data, &f)
		}
	}
	run()
	var dateTexts map[string]bool
	if f.tooManyDates {
		// Too many to read again: report every one of them.
		f = faults{segs: f.segs[:0], datesRead: true}
		run()
	} else if len(f.timestamps) > 0 && root != nil {
		// Only a document with a date in a string field pays for decoding again,
		// and only those dates are read as text: a date in a field that holds any
		// value stays what the decoder made it.
		dateTexts = make(map[string]bool, len(f.timestamps))
		for _, path := range f.timestamps {
			dateTexts[path] = true
		}
		retagTimestampsAsText(root, dateTexts)
		var again map[string]any
		if root.Decode(&again) == nil {
			data = again
			f = faults{segs: f.segs[:0], datesRead: true}
			run()
		}
	}
	// The checks range over maps, so the order they find faults in changes from
	// run to run; listed sorts them by message, which carries the path.
	errs := f.listed()
	return typeCheck{data: data, faults: errs, useMap: len(errs) > 0, dateTexts: dateTexts}
}

// decodeYAMLMap decodes a YAML document into map[string]any, with each object key
// kept as the text the document wrote. Decoding straight into the map turns the
// key `0x1F` into 31 and `1.10` into 1.1, makes `1` and `1.0` one key, and gives
// an object with an unquoted `200:` key the type map[any]any, which decodeFromMap
// cannot read. The typed YAML decode takes the key's text, so this does too. The
// returned node is the document, for checkDocumentTypes to read dates from.
func decodeYAMLMap(data []byte) (map[string]any, *yaml.Node, error) {
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, nil, err
	}
	if root.Kind == 0 {
		return nil, &root, nil // an empty document
	}
	retagKeysAsText(&root)
	var out map[string]any
	if err := root.Decode(&out); err != nil {
		return nil, nil, err
	}
	return out, &root, nil
}

// retagKeysAsText marks each scalar object key that is not already a string or a
// merge key as one, which decodes it as its text. An entry under a null key is
// left out: the typed YAML decode drops it, and map[string]any has no key for it.
func retagKeysAsText(n *yaml.Node) {
	if n.Kind == yaml.MappingNode {
		kept := n.Content[:0]
		for i := 0; i+1 < len(n.Content); i += 2 {
			key, value := n.Content[i], n.Content[i+1]
			if key.Kind == yaml.ScalarNode {
				switch key.ShortTag() {
				case "!!null":
					continue
				case yamlTagStr, "!!merge":
				default:
					key.Tag = yamlTagStr
				}
			}
			kept = append(kept, key, value)
		}
		n.Content = kept
	}
	for _, c := range n.Content {
		retagKeysAsText(c)
	}
}

// retagTimestampsAsText marks the date scalars at the given paths as strings. A path
// is spelled as a fault spells it: keys joined by dots, an index in brackets.
func retagTimestampsAsText(n *yaml.Node, paths map[string]bool) {
	retagTimestampsAt(n, "", paths)
}

func retagTimestampsAt(n *yaml.Node, path string, paths map[string]bool) {
	retagTimestampsWalk(n, []byte(path), paths, map[*yaml.Node]bool{})
}

// retagTimestampsWalk follows an alias to the node it names and the entries a
// `<<` key merges into the mapping that holds it, which a value read through
// them sits at the path of the alias or of the merging mapping. seen stops a walk
// that comes back to a node it is inside. path is one buffer reused down the
// walk, so a long key is not copied for every node under it.
func retagTimestampsWalk(n *yaml.Node, path []byte, paths map[string]bool, seen map[*yaml.Node]bool) {
	if seen[n] {
		return
	}
	switch n.Kind {
	case yaml.AliasNode:
		seen[n] = true
		retagTimestampsWalk(n.Alias, path, paths, seen)
		delete(seen, n)
	case yaml.DocumentNode:
		for _, c := range n.Content {
			retagTimestampsWalk(c, path, paths, seen)
		}
	case yaml.MappingNode:
		seen[n] = true
		for i := 0; i+1 < len(n.Content); i += 2 {
			key, value := n.Content[i], n.Content[i+1]
			if key.ShortTag() == "!!merge" {
				retagMerged(value, path, paths, seen)
				continue
			}
			child := path
			if len(child) > 0 {
				child = append(child, '.')
			}
			child = append(child, key.Value...)
			retagTimestampsWalk(value, child, paths, seen)
			path = child[:len(path)] // keep a grown buffer for the next entry
		}
		delete(seen, n)
	case yaml.SequenceNode:
		for i, c := range n.Content {
			child := append(path, '[')
			child = strconv.AppendInt(child, int64(i), 10)
			child = append(child, ']')
			retagTimestampsWalk(c, child, paths, seen)
			path = child[:len(path)]
		}
	case yaml.ScalarNode:
		if paths[string(path)] && n.ShortTag() == "!!timestamp" {
			n.Tag = yamlTagStr
		}
	}
}

// retagMerged walks what a `<<` key merges: one mapping, or a sequence of them,
// each possibly an alias, at the path of the mapping that merges them.
func retagMerged(n *yaml.Node, path []byte, paths map[string]bool, seen map[*yaml.Node]bool) {
	if n.Kind == yaml.SequenceNode {
		for _, c := range n.Content {
			retagMerged(c, path, paths, seen)
		}
		return
	}
	retagTimestampsWalk(n, path, paths, seen)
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
		if n == math.Trunc(n) && n >= float64(math.MinInt) && n < -float64(math.MinInt) {
			return
		}
	case float32:
		if float64(n) == math.Trunc(float64(n)) {
			return
		}
	case int, int8, int16, int32, uint8, uint16:
		return
	case int64:
		if int64(int(n)) == n {
			return
		}
	case uint32:
		if uint64(n) <= math.MaxInt {
			return
		}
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
