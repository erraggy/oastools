package parser

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"hash/maphash"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/erraggy/oastools/internal/yamlutil"
	"go.yaml.in/yaml/v4"
)

// The check reads the document being parsed. A value of the wrong type that
// $ref resolution brings in from another file or URL, or from a part of this one
// the check does not read (an extension), is dropped without a report.
//
// decodeFromMap, which builds every parsed document, drops a value of the wrong
// type without a word, where encoding/json refuses the whole document and the
// YAML library coerces `title: 5` to "5" (#710). The check below reads the
// generic map before decodeFromMap does and reports each such value at its full
// path, so the field is empty, the rest of the document is returned, and the
// fault is in ParseResult.Errors. The schema-or-bool fields are the exception:
// decodeFromMap keeps what was written.
//
// checkOAS2Document, checkOAS3Document and each check<Type> are generated beside
// decodeFromMap from the same field list, so a new field is checked as it is
// decoded. An unquoted info.version is not a fault: see readInfoVersionAsText. A
// null is no fault: in a map of objects (properties, paths, responses) a null
// entry keeps its key.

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
	// maxPathBytes is about how long a path in a message gets, keeping both ends,
	// and maxSegmentBytes how much of one segment.
	maxPathBytes    = 512
	maxSegmentBytes = 128
)

// typeFault is the error for one value of the wrong type. path is where it is, as
// the message writes it, which for a long one is not the whole path. all holds the
// position of every value the same check found.
type typeFault struct {
	path, want, got string
	all             *InvalidTypePositions
}

func (e *typeFault) Error() string {
	return fmt.Sprintf("%v at '%s': expected %s, got %s", ErrInvalidType, e.path, e.want, e.got)
}

func (e *typeFault) Unwrap() error { return ErrInvalidType }

// faults collects what the check finds and tracks where it is. The position is a
// stack of segments reused for the whole walk, so a document with no fault
// allocates nothing for it; a path becomes a string only for a fault.
type faults struct {
	errs []error
	segs []faultSeg
	// positions holds where each fault is, those dropped past maxTypeFaults
	// included. Nil when there is none.
	positions *InvalidTypePositions
	// dates holds the positions of dates where a string is expected, or is nil
	// when there are none. The YAML decoder reads an unquoted date as a
	// time.Time, which cannot be handed back as the text the document wrote.
	dates *dateNode
	// datesRead is set once the document has been read with its dates as text, so a
	// date still found where a string belongs could not be, and is a fault.
	datesRead bool
	// unlisted counts the faults dropped past maxTypeFaults.
	unlisted int
	// rounded holds the positions of integer fields whose number was decoded
	// into a float64 of 2^53 or more, where a float64 no longer holds every
	// integer, so the number written may be another one.
	rounded *dateNode
}

type faultSeg struct {
	key   string
	idx   int
	isIdx bool
	// date is this position in faults.dates, once something under it needed one.
	date *dateNode
	// rounded is this position in faults.rounded, likewise.
	rounded *dateNode
	// hash has read the path up to this position, once something under it is a
	// fault.
	hash *maphash.Hash
}

// addRounded records the field named key at the current position in rounded,
// which shares what positions have in common as dates does: a document nested
// thousands deep with such a number at each level would otherwise hold a path
// for each of them.
func (f *faults) addRounded(key string) {
	if f.rounded == nil {
		f.rounded = &dateNode{}
	}
	node, from := f.rounded, 0
	for i := len(f.segs) - 1; i >= 0; i-- {
		if f.segs[i].rounded != nil {
			node, from = f.segs[i].rounded, i+1
			break
		}
	}
	for i := from; i < len(f.segs); i++ {
		node = node.child(f.segs[i])
		f.segs[i].rounded = node
	}
	node.child(faultSeg{key: key}).here = true
}

// dateNode is a position in the document on the way to a value to be read a
// second time: a date to be read as text, or an integer to be read from its
// digits. A tree of them shares what paths share, so no path is spelled out.
type dateNode struct {
	here  bool
	keys  map[string]*dateNode
	items map[int]*dateNode
}

// addDate records the current position in dates. Each segment on the stack
// remembers its node, so a long key is looked up once however many dates are
// under it.
func (f *faults) addDate() {
	if f.dates == nil {
		f.dates = &dateNode{}
	}
	node, from := f.dates, 0
	for i := len(f.segs) - 1; i >= 0; i-- {
		if f.segs[i].date != nil {
			node, from = f.segs[i].date, i+1
			break
		}
	}
	for i := from; i < len(f.segs); i++ {
		node = node.child(f.segs[i])
		f.segs[i].date = node
	}
	node.here = true
}

func (d *dateNode) child(s faultSeg) *dateNode {
	if s.isIdx {
		if d.items == nil {
			d.items = make(map[int]*dateNode)
		}
		if d.items[s.idx] == nil {
			d.items[s.idx] = &dateNode{}
		}
		return d.items[s.idx]
	}
	if d.keys == nil {
		d.keys = make(map[string]*dateNode)
	}
	if d.keys[s.key] == nil {
		d.keys[s.key] = &dateNode{}
	}
	return d.keys[s.key]
}

func (f *faults) push(key string) { f.segs = append(f.segs, faultSeg{key: key}) }

func (f *faults) pushIndex(i int) { f.segs = append(f.segs, faultSeg{idx: i, isIdx: true}) }

func (f *faults) pop() { f.segs = f.segs[:len(f.segs)-1] }

// wrong reports the value at the current position.
func (f *faults) wrong(want string, got any) {
	if got == nil {
		// An entry written as null is an empty one, as it is for every decoder.
		return
	}
	if _, ok := got.(time.Time); ok && !f.datesRead {
		f.addDate()
		return
	}
	f.addPosition()
	f.errs = append(f.errs, &typeFault{path: f.shortPath(), want: want, got: describeValue(got), all: f.positions})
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

// shortPath is the current position, the middle of a very long path left out and
// a very long segment cut.
func (f *faults) shortPath() string {
	// The two halves are measured first, so only what is kept is built.
	head, used := 0, 0
	for ; head < len(f.segs) && used < maxPathBytes/2; head++ {
		used += f.segs[head].length()
	}
	tail, used := len(f.segs), 0
	for ; tail > head && used < maxPathBytes/2; tail-- {
		used += f.segs[tail-1].length()
	}
	var b strings.Builder
	for i := 0; i < len(f.segs); i++ {
		if i == head && head < tail {
			// Jump the omitted middle: stepping through it costs its length on
			// every fault. tail is below len(f.segs) whenever it is above head.
			b.WriteString("...")
			i = tail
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

// length is about how much of a message the segment takes.
func (s faultSeg) length() int {
	if s.isIdx {
		return 4
	}
	return min(len(s.key), maxSegmentBytes) + 1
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

// fieldError is a structure error about one field of the document. Its message
// is its error's own; field is that field's path, as a type fault spells it.
type fieldError struct {
	field string
	// emptyIn is set when the error is that the map at field has no entry, to the
	// path of the object holding it, which may be a Reference Object.
	emptyIn string
	error
}

func atField(field string, err error) error { return &fieldError{field: field, error: err} }

func (e *fieldError) Unwrap() error { return e.error }

// explain reports whether a value of the wrong type is why err was found, so
// that what one leaves behind (an empty field, a map without the entry, a
// Reference Object without its $ref) is not also reported as missing.
func (p *InvalidTypePositions) explain(err error) bool {
	var field *fieldError
	if errors.As(err, &field) {
		if p.Has(field.field) {
			return true
		}
		if field.emptyIn != "" && (p.Entries(field.field) > 0 || p.Has(field.emptyIn, "$ref")) {
			return true
		}
	}
	var structure *StructureError
	if !errors.As(err, &structure) {
		return false
	}
	switch structure.Kind {
	case StructureEmptyResponses, StructureParameterName, StructureParameterIn, StructureParameterRequired:
		// These are about a whole object, which is what Path names.
	default:
		// The others are about one field or key. Where a wrong type can explain
		// one, its fieldError says which; its Path is there for the reader.
		return false
	}
	if structure.Kind == StructureEmptyResponses && p.Entries(structure.Path) > 0 {
		return true
	}
	return p.Has(structure.Path) || p.Has(structure.Path, "$ref")
}

// explainsAt is explain for a structure error that is not written yet. It reads
// the paths it asks about a step at a time and builds none.
func (p *InvalidTypePositions) explainsAt(at structureFault) bool {
	if at.isField {
		field := hashRoute(at.path, at.field)
		if _, ok := p.at[field]; ok {
			return true
		}
		if at.emptyIn && (p.entries[field] > 0 || p.hasRoute(at.in, "$ref")) {
			return true
		}
	}
	switch at.kind {
	case StructureEmptyResponses, StructureParameterName, StructureParameterIn, StructureParameterRequired:
		// These are about a whole object, which is what path names.
	default:
		return false
	}
	if at.kind == StructureEmptyResponses && p.entries[hashRoute(at.path, "")] > 0 {
		return true
	}
	return p.hasRoute(at.path, "") || p.hasRoute(at.path, "$ref")
}

// typeCheck is what checkDocumentTypes found in a document.
type typeCheck struct {
	// data is the document to read from here on: the one given, or when YAML
	// wrote a date where a string belongs, the document read again with its dates
	// kept as text.
	data map[string]any
	// faults are the wrong-typed values, in a stable order.
	faults []error
	// warnings are for values read as another type than written.
	warnings []string
}

// checkDocumentTypes runs the check over a decoded document. root is the document's
// yaml.Node when it is YAML, which is what lets a date be read as the text written;
// it is nil for JSON, where raw holds the document's bytes instead. It returns no faults for a version it has no check for, which
// the decode that follows refuses.
func checkDocumentTypes(data map[string]any, version string, root *yaml.Node, raw []byte) typeCheck {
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
	warning, coerced := readInfoVersionAsText(data, root, raw)
	run()
	if rounded := f.rounded; rounded != nil && readExactIntegers(data, raw, rounded) {
		// A number that was rounded past the int limit was reported, and is
		// judged again by its digits.
		f = faults{segs: f.segs[:0]}
		run()
	}
	if dates := f.dates; dates != nil && root != nil {
		// Only a document with a date in a string field pays for decoding again,
		// and only those dates are read as text: a date in a field that holds any
		// value stays what the decoder made it.
		retagTimestampsAsText(root, dates)
		var again map[string]any
		if yamlutil.DecodeMap(root, &again) == nil {
			data = again
			f = faults{segs: f.segs[:0], datesRead: true}
			readInfoVersionAsText(data, root, raw)
			run()
		}
	}
	// The checks range over maps, so the order they find faults in changes from
	// run to run; listed sorts them by message, which carries the path.
	errs := f.listed()
	checked := typeCheck{data: data, faults: errs}
	if coerced {
		checked.warnings = []string{warning}
	}
	return checked
}

// readExactIntegers replaces, in data, each number at one of the given positions
// by the int its JSON literal names, and reports whether it replaced any. raw is
// the document's bytes; it replaces nothing when they are not JSON, and YAML
// decodes an integer written in digits exactly in the first place. Only a document
// holding an integer field of 2^53 or more pays for this second read, and only a
// literal written as plain digits is replaced: `9007199254740993.0` stays the
// float64 nearest to it.
func readExactIntegers(data map[string]any, raw []byte, positions *dateNode) bool {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var literals any
	if err := dec.Decode(&literals); err != nil {
		return false
	}
	return exactIntegers(positions, data, literals)
}

// exactIntegers walks data and literals, two decodings of one document, along
// the positions under at, and replaces the numbers at those marked.
func exactIntegers(at *dateNode, data, literals any) bool {
	replaced := false
	if holder, ok := data.(map[string]any); ok {
		written, _ := literals.(map[string]any)
		for key, next := range at.keys {
			if next.here && exactInteger(holder, key, written[key]) {
				replaced = true
			}
			if exactIntegers(next, holder[key], written[key]) {
				replaced = true
			}
		}
	}
	if items, ok := data.([]any); ok {
		written, _ := literals.([]any)
		for i, next := range at.items {
			if i < len(items) && i < len(written) && exactIntegers(next, items[i], written[i]) {
				replaced = true
			}
		}
	}
	return replaced
}

// exactInteger replaces holder[key] by the int that written names, and reports
// whether it replaced it. A literal below the int range that was rounded onto the
// limit is replaced by the next float64 down, so that the check reports it.
func exactInteger(holder map[string]any, key string, written any) bool {
	literal, ok := written.(json.Number)
	if !ok {
		return false
	}
	n, err := strconv.Atoi(literal.String())
	switch {
	case err == nil:
		holder[key] = n
		return true
	case errors.Is(err, strconv.ErrRange) && holder[key] == float64(math.MinInt):
		// An integer just below the int limit was rounded up onto it, where
		// it would pass for the limit itself. The next float64 down is out
		// of range, as the number written is, so the check reports it.
		holder[key] = math.Nextafter(float64(math.MinInt), math.Inf(-1))
		return true
	}
	return false
}

// decodeYAMLMap decodes a YAML document into map[string]any, with each object key
// kept as the text the document wrote. Decoding straight into the map turns the
// key `0x1F` into 31 and `1.10` into 1.1, and gives an object with an unquoted
// `200:` key the type map[any]any, which decodeFromMap cannot read. The typed
// YAML decode takes the key's text, so this does too. The returned node is the
// document, for checkDocumentTypes to read dates from.
func decodeYAMLMap(data []byte) (map[string]any, *yaml.Node, error) {
	var root yaml.Node
	if err := yamlutil.ReadNode(data, &root); err != nil {
		return nil, nil, err
	}
	if root.Kind == 0 {
		return nil, &root, nil // an empty document
	}
	if err := yamlutil.UniqueKeys(&root); err != nil {
		return nil, nil, err
	}
	if err := retagKeysAsText(&root); err != nil {
		return nil, nil, err
	}
	var out map[string]any
	if err := yamlutil.DecodeMap(&root, &out); err != nil {
		return nil, nil, err
	}
	return out, &root, nil
}

// retagKeysAsText makes scalar mapping keys decode as the text written.
// It rejects null keys with no spelling, which the decoder would drop.
func retagKeysAsText(n *yaml.Node) error {
	if n.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(n.Content); i += 2 {
			key, null := yamlutil.TextKey(n.Content[i])
			if null {
				return fmt.Errorf("empty YAML mapping key at line %d, column %d (use a quoted string key)",
					key.Line, key.Column)
			}
			n.Content[i] = key
		}
	}
	for _, c := range n.Content {
		if err := retagKeysAsText(c); err != nil {
			return err
		}
	}
	return nil
}

// retagTimestampsAsText retags as a string each date at a position marked in
// dates, so that decoding again reads it as the text the document wrote. A node
// is copied before it is changed, along with those leading to it, since an alias
// may name any of them where a date is wanted as a date.
func retagTimestampsAsText(root *yaml.Node, dates *dateNode) {
	seen := map[retagVisit]*yaml.Node{}
	for i, c := range root.Content {
		root.Content[i] = retagged(c, dates, seen)
	}
}

type retagVisit struct {
	n  *yaml.Node
	at *dateNode
}

// retagged returns n as it reads at the position at: n itself when no date under
// it is wanted as text, and otherwise a copy. It follows an alias to the node it
// names and the entries a `<<` key merges into the mapping that holds it, since a
// value read through either sits at the position of the alias or of the merging
// mapping. Only the positions leading to a date are entered, and a node is read
// once for each: an alias can be written many times, and following every one
// afresh is exponential.
func retagged(n *yaml.Node, at *dateNode, seen map[retagVisit]*yaml.Node) *yaml.Node {
	visit := retagVisit{n, at}
	if done, ok := seen[visit]; ok {
		return done
	}
	seen[visit] = n // a loop back to n reads it as written
	out := n
	switch n.Kind {
	case yaml.AliasNode:
		if named := retagged(n.Alias, at, seen); named != n.Alias {
			out = named
		}
	case yaml.MappingNode:
		var content []*yaml.Node
		for i := 0; i+1 < len(n.Content); i += 2 {
			key, value := n.Content[i], n.Content[i+1]
			replacement := value
			if key.ShortTag() == "!!merge" {
				replacement = retaggedMerge(value, at, seen)
			} else if child := at.keys[keyText(key)]; child != nil {
				replacement = retagged(value, child, seen)
			}
			if replacement != value {
				if content == nil {
					content = slices.Clone(n.Content)
				}
				content[i+1] = replacement
			}
		}
		out = withContent(n, content)
	case yaml.SequenceNode:
		var content []*yaml.Node
		for i, child := range at.items {
			if i >= len(n.Content) {
				continue
			}
			if replacement := retagged(n.Content[i], child, seen); replacement != n.Content[i] {
				if content == nil {
					content = slices.Clone(n.Content)
				}
				content[i] = replacement
			}
		}
		out = withContent(n, content)
	case yaml.ScalarNode:
		if at.here && n.ShortTag() == "!!timestamp" {
			text := *n
			text.Tag, text.Anchor = yamlTagStr, ""
			out = &text
		}
	}
	seen[visit] = out
	return out
}

// retaggedMerge is retagged for what a `<<` key merges: one mapping, or a
// sequence of them, each possibly an alias, at the position of the mapping that
// merges them.
func retaggedMerge(n *yaml.Node, at *dateNode, seen map[retagVisit]*yaml.Node) *yaml.Node {
	if n.Kind != yaml.SequenceNode {
		return retagged(n, at, seen)
	}
	var content []*yaml.Node
	for i, c := range n.Content {
		if replacement := retaggedMerge(c, at, seen); replacement != c {
			if content == nil {
				content = slices.Clone(n.Content)
			}
			content[i] = replacement
		}
	}
	return withContent(n, content)
}

// withContent returns n when content is nil, and otherwise a copy of n holding it.
func withContent(n *yaml.Node, content []*yaml.Node) *yaml.Node {
	if content == nil {
		return n
	}
	changed := *n
	changed.Content, changed.Anchor = content, ""
	return &changed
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

// A JSON number reaches the check as a float64, which holds an integer exactly
// only below 2^53. A larger one is recorded for readExactIntegers, which reads
// its digits; one written with a fraction or an exponent stays the float64, so
// the few hundred just below the upper int limit are rounded up past it and
// reported, those just past the lower limit are rounded onto it and read as
// it, and a fraction too small for a float64 to hold is dropped.
func faultInt(m map[string]any, key string, f *faults) {
	v, ok := m[key]
	if !ok || v == nil {
		return
	}
	switch n := v.(type) {
	case float64:
		if n >= 1<<53 || n <= -(1<<53) {
			f.addRounded(key)
		}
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

// faultPaths checks a Paths Object: every entry holds a Path Item, an
// extension's included, since decodePaths reads each object as one.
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
		f.push(k)
		if im, ok := item.(map[string]any); ok {
			// An extension is checked as a Path Item too, since decodePaths
			// reads every object here as one (#611).
			checkPathItem(im, f)
		} else {
			// Paths has nowhere to keep a value that is no object, an
			// extension's included, so without the report it would be left out
			// of the document unseen.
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
				f.push(expr)
				if im, ok := item.(map[string]any); ok {
					// As in faultPaths: every object is read as a Path Item.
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
