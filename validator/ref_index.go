package validator

import (
	"encoding"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v4"

	"github.com/erraggy/oastools/internal/httputil"
	"github.com/erraggy/oastools/internal/issuecap"
	"github.com/erraggy/oastools/internal/paramutil"
	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/internal/yamlutil"
	"github.com/erraggy/oastools/parser"
)

// refIndex answers whether a local $ref resolves in the document being
// validated.
//
// A reference is a JSON Pointer in a URI fragment (RFC 6901 section 6), so it may
// land on any member, not only a component. Almost every reference names a
// component spelled the way the document spells it, and those are answered from
// a set. Any other spelling (a percent-encoded name, an encoded separator, a
// pointer into a schema, a path or an inline parameter) is followed through the
// document as it is written, which is built the first time one is asked for, so
// a document whose references are all component names never pays for it.
//
// The written document can be far larger than the one held: a YAML alias, or a
// value a caller built once and used many times, is one value in memory and is
// written out at each use. So the written size is counted first, and a document
// that comes to more than limit is not written. A reference that would have
// been looked for in it is not confirmed, and the validator says so instead of
// calling it dangling.
type refIndex struct {
	// components holds the canonical reference of every component.
	components map[string]bool

	// inlineRefs holds the references to inline entries that are themselves
	// Reference Objects, which a parameter chain passes through.
	inlineRefs map[string]bool

	doc      any
	written  any
	hasWrite bool
	tried    bool

	// found remembers where each reference followed through the written
	// document led, one that led nowhere included. Several rules ask about the
	// same reference, and a pointer can be as long as the document allows.
	found map[string]foundTarget

	// operations remembers, for the same reason, whether each operationRef
	// leads to an operation: a YAML alias can give one to many links.
	operations map[string]bool

	// limit is the most bytes the document may come to, written out, and still
	// be written.
	limit int
}

// maxWrittenBytes is the largest written document a reference is looked for
// in: the limit on the text a result keeps for its issues, since both bound
// what a small document can make a validation hold.
const maxWrittenBytes = issuecap.DefaultMaxBytes

func newRefIndex(doc any, capacity int) *refIndex {
	return &refIndex{components: make(map[string]bool, capacity), doc: doc, limit: maxWrittenBytes}
}

// unconfirmed reports whether a lookup failed because the document was not
// written out, which says nothing about where the reference leads. Why it was
// not is one answer and not several: a count that stops at its limit has not
// seen what lies past it, so which of two reasons it met first is the order a
// map was ranged in.
func (x *refIndex) unconfirmed() bool {
	return x.tried && !x.hasWrite
}

// resolves reports whether ref leads to a value in the document.
func (x *refIndex) resolves(ref string) bool {
	_, ok := x.lookup(ref)
	return ok
}

// lookup returns the value ref leads to. The value is nil for a component found
// through the set, which needs no walk and so has not been read.
func (x *refIndex) lookup(ref string) (target any, ok bool) {
	if x.components[ref] {
		return nil, true
	}
	if !pathutil.IsLocalPointerRef(ref) {
		return nil, false
	}
	root, built := x.root()
	if !built {
		// A document that cannot be written out cannot be walked, so a pointer
		// into it cannot be confirmed, and an unconfirmed pointer is not accepted.
		// This is a document built in Go around a value neither encoder can
		// carry, or one that costs too much to write.
		return nil, false
	}
	if known, asked := x.found[ref]; asked {
		return known.target, known.ok
	}
	target, ok = pathutil.ResolvePointer(root, ref)
	if x.found == nil {
		x.found = make(map[string]foundTarget)
	}
	x.found[ref] = foundTarget{target: target, ok: ok}
	return target, ok
}

// resolvesToOperation reports whether ref leads to an Operation Object of an
// OAS 3.x document: to an object, in a place that holds an operation.
func (x *refIndex) resolvesToOperation(ref string) bool {
	root, built := x.root()
	if !built {
		return false
	}
	if known, asked := x.operations[ref]; asked {
		return known
	}
	target, pointer, _ := pathutil.ResolvePointerSpelling(root, ref)
	_, isObject := target.(map[string]any)
	isOperation := isObject && isOperationPointer(pointer)
	if x.operations == nil {
		x.operations = make(map[string]bool)
	}
	x.operations[ref] = isOperation
	return isOperation
}

// isOperationPointer reports whether pointer, a JSON Pointer with no "#", is the
// place of an Operation Object in an OAS 3.x document: a method of a Path Item,
// or an entry of its additionalOperations.
func isOperationPointer(pointer string) bool {
	tokens := strings.Split(pointer, "/")[1:]
	for i := range tokens {
		tokens[i] = pathutil.UnescapeRefToken(tokens[i])
	}
	switch {
	case len(tokens) > 2 && (tokens[0] == "paths" || tokens[0] == "webhooks"):
		tokens = tokens[2:]
	case len(tokens) > 3 && tokens[0] == "components" && tokens[1] == "pathItems":
		tokens = tokens[3:]
	case len(tokens) > 4 && tokens[0] == "components" && tokens[1] == "callbacks":
		tokens = tokens[4:]
	default:
		return false
	}
	// tokens now starts inside a Path Item Object. An operation's callbacks lead
	// to another one: callbacks/{name}/{expression}.
	for {
		switch {
		case len(tokens) > 1 && tokens[0] == "additionalOperations":
			tokens = tokens[2:]
		case slices.Contains(operationFields[:], tokens[0]):
			tokens = tokens[1:]
		default:
			return false
		}
		if len(tokens) == 0 {
			return true
		}
		if len(tokens) < 4 || tokens[0] != "callbacks" {
			return false
		}
		tokens = tokens[3:]
	}
}

// operationFields are the fields of a Path Item Object that hold an operation.
var operationFields = httputil.FixedFieldMethods()

// foundTarget is the answer to one lookup.
type foundTarget struct {
	target any
	ok     bool
}

// root returns the document as a generic tree, the form a reader of the written
// file sees and the form the parser resolves against.
func (x *refIndex) root() (any, bool) {
	if x.tried {
		return x.written, x.hasWrite
	}
	x.tried = true
	count := countWritten(x.doc, x.limit)
	if count.noWrittenForm || !count.within {
		// A value that holds itself is not given to an encoder to refuse: each
		// parser type starts an encoder of its own, so nothing notices the
		// cycle and it is followed until the stack is spent.
		return nil, false
	}
	// JSON is not asked for a document the count knows it refuses, unless the
	// document is small enough for YAML, where asking costs little and the
	// count may have met the number in a place JSON does not write.
	asYAML := count.asYAML() <= x.limit/writtenAsYAML
	tree, err := writtenTree(x.doc, asYAML || !count.notJSON, asYAML)
	if err != nil {
		return nil, false
	}
	x.written, x.hasWrite = tree, true
	return tree, true
}

// isParameter reports whether a value found by lookup is a Parameter Object:
// one that names itself and says where it goes, which neither a Schema nor a
// Response does.
func isParameter(target any) bool {
	obj, ok := target.(map[string]any)
	if !ok {
		return false
	}
	_, hasName := obj["name"].(string)
	_, hasIn := obj["in"].(string)
	return hasName && hasIn
}

// writtenTree encodes doc and decodes it again into maps and slices. JSON is the
// form a document is read back in; a value JSON cannot carry (a NaN in a number
// enum, which the validator warns about rather than refuses) is written by the
// YAML encoder instead, so such a document is still walked. Writing YAML costs
// far more than writing JSON, so asYAML says whether the caller counted that
// form within its own limit, and asJSON is false for a document already known
// to hold a value JSON refuses, which is then not written to find that out.
func writtenTree(doc any, asJSON, asYAML bool) (tree any, err error) {
	// The YAML encoder panics on a value it cannot represent (a channel or a
	// function held in an interface field), which JSON reports as an error.
	defer func() {
		if r := recover(); r != nil {
			tree, err = nil, fmt.Errorf("cannot encode document: %v", r)
		}
	}()
	if asJSON {
		if data, jsonErr := json.Marshal(doc); jsonErr == nil {
			err = json.Unmarshal(data, &tree)
			return tree, err
		}
	}
	if !asYAML {
		return nil, errors.New("the document is too large to write as YAML")
	}
	data, err := yamlutil.Marshal(doc)
	if err != nil {
		return nil, err
	}
	err = yaml.Unmarshal(data, &tree)
	return tree, err
}

// countWritten counts what writing doc out would cost, without writing it. It
// stops counting once a limit is passed, so it costs no more than the limit
// allows however large the written document would be.
//
// Three things are counted, because the text of a document bounds none of them:
//
//   - The bytes of the JSON. A value reached twice is counted twice, as it is
//     written twice. Maps, lists, texts and numbers are counted exactly. A
//     struct is counted by its json tags as encoding/json reads them, with a
//     parser type's map tagged "-" (Extra, the codes of a Responses) written
//     into the object, as its own MarshalJSON writes it.
//   - The bytes copied to write them. Each parser type writes itself through
//     its own MarshalJSON and hands the result to the type that holds it, so a
//     byte is copied once for each such type around it, and a text under a
//     thousand nested schemas is copied a thousand times. The documents of the
//     corpus copy their JSON 3 to 6 times over, and up to 16 times with every
//     reference resolved. A document may copy its own JSON, or writtenShallow
//     bytes if that is more, writtenDepth times over, and never more than
//     writtenCopies times the limit, which is about what the largest document
//     of the corpus would copy if it came to the limit itself.
//   - What YAML adds, should JSON refuse the document: each line indented by
//     its depth. This is only added up, and asYAML says what it comes to.
//
// The count is a bound on what a document can be made to cost, not a copy of
// the encoder. A document that was parsed, or copied, converted or joined from
// parsed ones, holds parser types, maps, lists, texts and numbers, and for
// those the count is the JSON's length or a little more: a parser type's own
// method leaves out a few keys their tags would write (an empty name on a
// Parameter), and no key is written that the count lacks. What makes a small
// document a large write, a value used many times and a value under many
// types, is counted as it is written.
//
// A document built in Go may hold types of the caller's own, and those are
// counted by the common rules only. Not followed: the ",string" tag option,
// an IsZero method under omitzero, the fields of an embedded struct whose type
// is not exported, a list of a byte type that writes itself, a nil pointer to
// a type that writes itself, a tag name that needs escaping, and a type with
// both a MarshalText and a MarshalJSON where the encoder picks the other. A
// caller who puts such a type in a document chose what writing it costs.
// One parser value is short by a few bytes as well, and no parse builds it: an
// Operation or a Components given CallbackRefs and no Callbacks, whose
// "callbacks" key the count does not add.
//
// The count also reads two things no encoder writes, so a value there that
// holds itself, which only a document built in Go can have, leaves a reference
// unconfirmed that the JSON would have answered: an Extra entry of a Responses
// under the name of one of its codes, and what a boolean schema held by value
// in a list holds besides its boolean. Both err toward not writing.
func countWritten(doc any, limit int) *writtenCount {
	most := math.MaxInt
	if limit <= math.MaxInt/writtenCopies {
		most = limit * writtenCopies
	}
	c := &writtenCount{left: limit, copies: most}
	c.value(reflect.ValueOf(doc))
	c.written = limit - c.left
	c.copied = most - c.copies
	c.within = !c.over() && c.copied/writtenDepth <= max(c.written, writtenShallow)
	return c
}

const (
	// writtenCopies is how many times over the limit on the written size may
	// be copied in writing a document.
	writtenCopies = 4

	// writtenAsYAML is the share of the limit a document may cost as YAML.
	// Writing and reading back YAML takes 3 to 12 times what JSON does for the
	// same value, and a parser type that writes itself as YAML writes and
	// reads back everything below it.
	writtenAsYAML = 256

	// writtenDepth is how many times over a document may copy its own JSON,
	// and writtenShallow the size below which its depth is not held against it.
	writtenDepth   = 32
	writtenShallow = 1 << 20
)

// yamlIndent is the columns the YAML encoder indents a level by, and yamlLine
// about how much text it writes before it breaks a line.
const (
	yamlIndent = 4
	yamlLine   = 32
)

// writtenCount is one count of what writing a value costs.
type writtenCount struct {
	// left is what remains of the limit on the JSON, and copies of the limit
	// on the bytes copied. Either is negative once the count has passed it.
	left   int
	copies int

	// written is the size of the JSON, once the count is done, copied the
	// bytes copied to write it, and within whether writing it is within every
	// limit.
	written int
	copied  int
	within  bool

	// noWrittenForm records a value met inside itself, and notJSON a number
	// JSON has no way to write: a NaN or an infinity.
	noWrittenForm bool
	notJSON       bool

	// indent is what YAML adds to the JSON by indenting its lines.
	indent int

	// depth is how many maps, lists and structs are open, and levels how many
	// of them are structs.
	depth  int
	levels int

	// open holds the pointers, maps and lists being counted, so that a value
	// that holds itself is counted once and not forever. Such a value has no
	// written form, so what it would have come to does not matter.
	open map[openValue]struct{}

	// types holds what is known of each struct type met.
	types map[reflect.Type]*writtenType
}

type openValue struct {
	at     uintptr
	length int
	kind   reflect.Kind
	typ    reflect.Type
}

// over reports whether the count has passed a limit.
func (c *writtenCount) over() bool {
	return c.left < 0 || c.copies < 0
}

// asYAML is about what writing the value as YAML costs: the bytes copied
// rather than the bytes written, since the types that copy what is below them
// as JSON do the same as YAML, and the indentation. It is an estimate from
// below: YAML writes some characters longer than JSON does (an emoji, a
// delete character), at most four times as long.
func (c *writtenCount) asYAML() int {
	return max(c.written, c.copied) + c.indent
}

// add counts n bytes written where the count stands.
func (c *writtenCount) add(n int) {
	c.left -= n
	c.copies -= n * c.levels
}

// line counts the indentation of lines more lines of YAML where the count
// stands.
func (c *writtenCount) line(lines int) {
	c.indent += lines * c.depth * yamlIndent
}

// enter marks v as being counted and reports whether it was not already. A
// list is told from a shorter one that begins where it does.
func (c *writtenCount) enter(v reflect.Value) (openValue, bool) {
	key := openValue{at: v.Pointer(), kind: v.Kind(), typ: v.Type()}
	if key.kind == reflect.Slice {
		key.length = v.Len()
	}
	if _, held := c.open[key]; held {
		c.noWrittenForm = true
		return key, false
	}
	if c.open == nil {
		c.open = make(map[openValue]struct{})
	}
	c.open[key] = struct{}{}
	return key, true
}

const writtenNull = len("null")

var (
	jsonNumberType     = reflect.TypeFor[json.Number]()
	jsonMarshalerType  = reflect.TypeFor[json.Marshaler]()
	textMarshalerType  = reflect.TypeFor[encoding.TextMarshaler]()
	parserTypesPackage = reflect.TypeFor[parser.Schema]().PkgPath()
)

// encoding/json writes a number in full between these and with an exponent
// outside them.
const (
	writtenFloatLowest  = 1e-6
	writtenFloatHighest = 1e21
)

// value counts v. Past a limit it counts nothing, which is what ends the count
// early: no value is entered once a limit is passed, so what remains is the
// rest of the maps and lists already open.
func (c *writtenCount) value(v reflect.Value) {
	if c.over() || c.writesItself(v) {
		return
	}
	switch v.Kind() {
	case reflect.Invalid:
		c.add(writtenNull)
	case reflect.Bool:
		c.add(len(strconv.FormatBool(v.Bool())))
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		c.add(len(strconv.FormatInt(v.Int(), 10)))
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		c.add(len(strconv.FormatUint(v.Uint(), 10)))
	case reflect.Float32, reflect.Float64:
		number := v.Float()
		c.notJSON = c.notJSON || math.IsNaN(number) || math.IsInf(number, 0)
		c.add(writtenFloatSize(number, v.Type().Bits()))
	case reflect.String:
		if v.Type() == jsonNumberType {
			c.add(v.Len())
			return
		}
		text := v.String()
		c.add(writtenTextSize(text))
		c.line(strings.Count(text, "\n") + len(text)/yamlLine)
	case reflect.Interface:
		c.value(v.Elem())
	case reflect.Pointer:
		c.pointer(v)
	case reflect.Map:
		c.mapValue(v)
	case reflect.Slice, reflect.Array:
		c.list(v)
	case reflect.Struct:
		c.fields(v)
	default:
		// A channel or a function has no written form; the encoders refuse it.
	}
}

func (c *writtenCount) pointer(v reflect.Value) {
	if v.IsNil() {
		c.add(writtenNull)
		return
	}
	// A boolean schema is written as true or false whatever else it holds,
	// and an OAS 2.0 discriminator as the name of its property.
	switch own := v.Interface().(type) {
	case *parser.Schema:
		if own.BoolForm != nil {
			c.add(len(strconv.FormatBool(*own.BoolForm)))
			return
		}
	case *parser.Discriminator:
		if own.StringForm {
			c.add(writtenTextSize(own.PropertyName))
			return
		}
	case *parser.Response:
		// The two keys a parse records as written, which no tag shows. Each is
		// counted with a comma, which is one byte too many where the object
		// holds nothing else.
		if own.EmptyDescription && own.Description == "" {
			c.add(len(`"description":"",`))
		}
	case *parser.Encoding:
		if own.AllowReservedFalse && !own.AllowReserved {
			c.add(len(`"allowReserved":false,`))
		}
	}
	if key, entered := c.enter(v); entered {
		c.value(v.Elem())
		delete(c.open, key)
	}
}

func (c *writtenCount) mapValue(v reflect.Value) {
	if v.IsNil() {
		c.add(writtenNull)
		return
	}
	c.add(len("{}"))
	if key, entered := c.enter(v); entered {
		c.depth++
		c.entries(v, true)
		c.depth--
		delete(c.open, key)
	}
}

// entries counts the members of the map v, each with its colon and all but the
// first with a comma. first says whether the object they are written into is
// still empty, and the answer for what follows them is returned.
func (c *writtenCount) entries(v reflect.Value, first bool) bool {
	iter := v.MapRange()
	for iter.Next() {
		key := iter.Key()
		if key.Kind() == reflect.Interface {
			key = key.Elem()
		}
		lines := 1
		if key.Kind() == reflect.String {
			name := key.String()
			c.add(writtenTextSize(name))
			lines += strings.Count(name, "\n") + len(name)/yamlLine
		} else {
			// A number is the only other key the encoders write, as text.
			c.add(len(`""`))
			c.value(key)
		}
		c.add(len(":"))
		if !first {
			c.add(len(","))
		}
		first = false
		c.line(lines)
		c.value(iter.Value())
	}
	return first
}

func (c *writtenCount) list(v reflect.Value) {
	if v.Kind() == reflect.Slice && v.IsNil() {
		c.add(writtenNull)
		return
	}
	if v.Kind() == reflect.Slice && v.Type().Elem().Kind() == reflect.Uint8 {
		// encoding/json writes a slice of bytes as base64 text, and an array
		// of them as the list of numbers it is.
		c.add(len(`""`) + (v.Len()+2)/3*4)
		return
	}
	count := v.Len()
	c.add(len("[]") + max(count-1, 0))
	if v.Kind() == reflect.Slice {
		key, entered := c.enter(v)
		if !entered {
			return
		}
		defer delete(c.open, key)
	}
	c.depth++
	c.line(count)
	for i := range count {
		c.value(v.Index(i))
	}
	c.depth--
}

// writesItself counts v by what its own method writes, when it is of a named
// type outside the parser that has one, such as a date, and reports whether it
// did. The parser's types are counted field by field.
func (c *writtenCount) writesItself(v reflect.Value) bool {
	if !v.IsValid() {
		return false
	}
	if path := v.Type().PkgPath(); path == "" || path == parserTypesPackage {
		return false
	}
	t := c.writtenType(v.Type())
	switch {
	case t.writesItself:
	case t.pointerWritesItself && v.CanAddr():
		v = v.Addr()
	default:
		return false
	}
	c.add(writtenByItself(v))
	return true
}

// fields counts the struct v as an object of its written fields.
func (c *writtenCount) fields(v reflect.Value) {
	// A parser type writes itself through its own method where the encoder
	// can call it, which for most of them takes the value's address. One held
	// by value in a map or an interface is written by its tags like any other
	// struct, and nothing is copied for it.
	t := c.writtenType(v.Type())
	byMethod := t.writesItself || t.pointerWritesItself && v.CanAddr()
	c.add(len("{}"))
	c.depth++
	if byMethod {
		c.levels++
	}
	first := true
	for _, field := range t.fields {
		value := v.Field(field.index)
		if field.inObject {
			if byMethod {
				first = c.entries(value, first)
			}
			continue
		}
		if field.leftOut(value, byMethod) {
			continue
		}
		c.add(field.name)
		if !first {
			c.add(len(","))
		}
		first = false
		c.line(1)
		c.value(value)
	}
	if byMethod {
		c.levels--
	}
	c.depth--
}

// leftOut reports whether the field is not written for value, which its tag
// decides: an empty one under omitempty, which a struct or an array with
// elements never is, and a zero one under omitzero. A parser type's own method
// writes a list or a map that is empty and not nil, so there only a nil one
// is left out. For its other fields the method writes the keys the tags do
// and leaves out a few more, so the count of one is not below what is written.
func (f writtenField) leftOut(value reflect.Value, byMethod bool) bool {
	if f.omitZero && value.IsZero() {
		return true
	}
	if !f.omitEmpty {
		return false
	}
	if kind := value.Kind(); byMethod && (kind == reflect.Map || kind == reflect.Slice) {
		return value.IsNil()
	}
	switch value.Kind() {
	case reflect.Array, reflect.Map, reflect.Slice, reflect.String:
		return value.Len() == 0
	case reflect.Struct:
		return false
	default:
		return value.IsZero()
	}
}

// writtenByItself is the size of what v's own MarshalJSON or MarshalText
// writes. One that fails is refused by the encoder as well, and one that
// panics, as a caller's type is free to, is left to the encoder, which meets
// the same panic where it is expected.
func writtenByItself(v reflect.Value) (size int) {
	defer func() { _ = recover() }()
	switch own := v.Interface().(type) {
	case json.Marshaler:
		data, _ := own.MarshalJSON()
		return writtenJSONSize(data)
	case encoding.TextMarshaler:
		text, _ := own.MarshalText()
		return writtenTextSize(string(text))
	}
	return 0
}

// writtenJSONSize is the length of the JSON a MarshalJSON returned once the
// encoder has copied it in, which escapes the characters a browser could read
// as markup, as it does in a text.
func writtenJSONSize(data []byte) int {
	size := len(data)
	for i := 0; i < len(data); {
		if b := data[i]; b < utf8.RuneSelf {
			if b == '<' || b == '>' || b == '&' {
				size += len(`\u003c`) - 1
			}
			i++
			continue
		}
		r, width := utf8.DecodeRune(data[i:])
		if r == '\u2028' || r == '\u2029' {
			size += len(`\u2028`) - width
		}
		i += width
	}
	return size
}

// writtenType is what the count needs to know of a named type.
type writtenType struct {
	// writesItself marks a type with a MarshalJSON or a MarshalText, and
	// pointerWritesItself one whose pointer has it, which the encoder calls for
	// a value it can take the address of. The parser's types have them too and
	// are not asked.
	writesItself        bool
	pointerWritesItself bool

	fields []writtenField
}

// writtenField is one field of a struct that has a written form.
type writtenField struct {
	index int

	// name is the length of the member name as written, quotes and colon
	// included.
	name int

	// inObject marks a map whose entries are written into the object itself.
	inObject bool

	// omitEmpty and omitZero are the tag's options for leaving the field out.
	omitEmpty bool
	omitZero  bool
}

// writtenType reads what is written of the type t, once for each type.
func (c *writtenCount) writtenType(t reflect.Type) *writtenType {
	if known, ok := c.types[t]; ok {
		return known
	}
	pointer := reflect.PointerTo(t)
	read := &writtenType{
		writesItself:        t.Implements(jsonMarshalerType) || t.Implements(textMarshalerType),
		pointerWritesItself: pointer.Implements(jsonMarshalerType) || pointer.Implements(textMarshalerType),
	}
	for i := 0; t.Kind() == reflect.Struct && i < t.NumField(); i++ {
		field := t.Field(i)
		if !field.IsExported() {
			continue
		}
		name, options, withOptions := strings.Cut(field.Tag.Get("json"), ",")
		if name == "-" && !withOptions {
			// Written by a parser type's own MarshalJSON, into the object itself
			// when it is a map. A flag that only records how a value was spelled
			// is not written, and nor is such a field of any other type.
			if field.Type.Kind() == reflect.Map && t.PkgPath() == parserTypesPackage {
				read.fields = append(read.fields, writtenField{index: i, inObject: true})
			}
			continue
		}
		if name == "" {
			name = field.Name
		}
		read.fields = append(read.fields, writtenField{
			index:     i,
			name:      len(`"":`) + len(name),
			omitEmpty: hasTagOption(options, "omitempty"),
			omitZero:  hasTagOption(options, "omitzero"),
		})
	}
	if c.types == nil {
		c.types = make(map[reflect.Type]*writtenType)
	}
	c.types[t] = read
	return read
}

// hasTagOption reports whether a json tag's comma-separated options hold option.
func hasTagOption(options, option string) bool {
	for options != "" {
		var one string
		one, options, _ = strings.Cut(options, ",")
		if one == option {
			return true
		}
	}
	return false
}

// writtenFloatSize is the length of a number as encoding/json writes it: in
// full, and with an exponent only below 1e-6 and from 1e21.
func writtenFloatSize(number float64, bits int) int {
	size := math.Abs(number)
	lowest, highest := float64(writtenFloatLowest), float64(writtenFloatHighest)
	if bits == 32 {
		lowest, highest = float64(float32(lowest)), float64(float32(highest))
	}
	if size == 0 || size >= lowest && size < highest {
		return len(strconv.FormatFloat(number, 'f', -1, bits))
	}
	text := strconv.FormatFloat(number, 'e', -1, bits)
	if n := len(text); n >= 4 && text[n-4] == 'e' && text[n-2] == '0' {
		return n - 1 // e-07 is written e-7
	}
	return len(text)
}

// writtenTextSize is the length of text as encoding/json writes it, quotes and
// escapes included.
func writtenTextSize(text string) int {
	size := len(`""`)
	for i := 0; i < len(text); {
		b := text[i]
		if b < utf8.RuneSelf {
			i++
			switch {
			case b == '"' || b == '\\' || b == '\n' || b == '\r' || b == '\t' || b == '\b' || b == '\f':
				size += len(`\n`)
			case b < ' ' || b == '<' || b == '>' || b == '&':
				size += len(`\u0000`)
			default:
				size++
			}
			continue
		}
		r, width := utf8.DecodeRuneInString(text[i:])
		i += width
		switch {
		case r == utf8.RuneError && width == 1, r == '\u2028', r == '\u2029':
			size += len(`\ufffd`)
		default:
			size += width
		}
	}
	return size
}

// withInlineParameters teaches r the inline Parameter Objects that references in
// params reach, wherever the document holds them. A resolver built from the
// reusable definitions alone cannot follow a pointer such as
// "#/paths/~1pets/parameters/0", and a check that reads the name and location of
// a parameter it cannot follow must stand down. Safe on a nil index.
func (x *refIndex) withInlineParameters(r paramutil.Resolver, params []*parser.Parameter) paramutil.Resolver {
	for _, param := range params {
		if param != nil && param.Ref != "" {
			r = x.addInlineParameter(r, param.Ref)
		}
	}
	return r
}

// resolveParameter follows param's $ref to the parameter it names, teaching the
// validator's resolver first the inline parameter a $ref into another
// operation lands on. The rules share the resolver, so each teaching it what
// it reads keeps every verdict independent of the order the paths are visited
// in.
func (v *Validator) resolveParameter(param *parser.Parameter) (*parser.Parameter, bool) {
	if param != nil && param.Ref != "" {
		v.paramResolver = v.refs.addInlineParameter(v.paramResolver, param.Ref)
	}
	return v.paramResolver.Resolve(param)
}

// addInlineParameter teaches r the Parameter Object ref lands on. A reusable
// definition is a component, answered from the set without a walk, so it adds
// nothing, unless it is itself a Reference Object, which is followed. An entry
// that is a Reference Object is recorded as the reference it is and followed
// too, so a chain reaches its parameter whatever it passes through; the
// resolver reports a cycle or a chain too long to follow.
func (x *refIndex) addInlineParameter(r paramutil.Resolver, ref string) paramutil.Resolver {
	if x == nil {
		return r
	}
	for range maxInlineHops {
		if known, ok := r[ref]; ok {
			if known == nil || known.Ref == "" {
				return r
			}
			ref = known.Ref
			continue
		}
		target, found := x.lookup(ref)
		obj, isObject := target.(map[string]any)
		if !found || !isObject {
			return r
		}
		if r == nil {
			r = make(paramutil.Resolver)
		}
		if next, isRef := obj["$ref"].(string); isRef && next != "" {
			r[ref] = &parser.Parameter{Ref: next}
			if x.inlineRefs == nil {
				x.inlineRefs = make(map[string]bool)
			}
			x.inlineRefs[ref] = true
			ref = next
			continue
		}
		if !isParameter(obj) {
			return r
		}
		name, _ := obj["name"].(string)
		in, _ := obj["in"].(string)
		required, _ := obj["required"].(bool)
		r[ref] = &parser.Parameter{Name: name, In: in, Required: required}
		return r
	}
	return r
}

// maxInlineHops bounds how many references addInlineParameter follows from one.
const maxInlineHops = 10

// namesNonParameter reports whether ref leads to a value that is not a
// parameter, and that no parameter definition answers for. A reference to a
// reusable definition is that definition's business, and so is a break further
// down its own chain. An inline entry that is only a Reference Object has no
// definition to carry it, so the chain is followed through such entries to its
// end. A cycle or a chain too long to follow is reported where the resolver finds
// it, and is not a non-parameter here.
func (x *refIndex) namesNonParameter(r paramutil.Resolver, ref string) bool {
	for hops := 0; hops < maxInlineHops && x.inlineRefs[ref]; hops++ {
		ref = r[ref].Ref
	}
	if r.Defines(ref) {
		return false
	}
	target, found := x.lookup(ref)
	return found && !isParameter(target)
}
