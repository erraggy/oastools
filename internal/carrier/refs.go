package carrier

import (
	"maps"
	"reflect"
	"slices"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/parser"
)

// RefKind says what a reference is written on, which is also what it names.
type RefKind int

const (
	// SchemaRef is the $ref of a Schema Object.
	SchemaRef RefKind = iota
	// MappingRef is a value of a Discriminator Object's mapping or
	// defaultMapping, which may be a bare component name.
	MappingRef
	// HeaderRef is the $ref of a Header Object.
	HeaderRef
	// ExampleRef is the $ref of an Example Object.
	ExampleRef
)

// Ref is one reference inside a carried value.
type Ref struct {
	Kind RefKind
	// Value is the reference as it is written.
	Value string
	// Schema numbers the schemas one [Refs] call reaches that are in no other
	// schema, from 1, and is that of the one Value is in. It is 0 for a
	// reference in none.
	Schema int
	// Whole says that Value is the $ref of that schema itself, and not of one
	// inside it.
	Whole bool
	// Beside is, for an itemSchema that is a $ref, the $ref of the schema
	// beside it, and "" for any other reference.
	Beside string
	// MediaType is the key of the media type inside the carried value that holds
	// the reference, and "" when only the one carrying the value does.
	MediaType string
	// Carried is the field whose extension holds the reference: the outermost,
	// where one carried value is inside another.
	Carried *Field

	base string
	at   *docpath.Path
}

// Path returns where the object holding the reference is, under the path the
// walk began at. It is good for the duration of the visit.
func (r Ref) Path() string { return r.at.Under(r.base) }

// Refs calls visit for each reference in the values mt carries, and in those the
// Encoding Objects in its own fields carry, with base the path of mt. visit
// returns the reference to have there, which is r.Value to leave it.
//
// The value is read as it is written, so a change replaces one string and leaves
// every other key as it was. The maps and lists on the way to it are copied and
// not written to, since another document may hold them too. What is reached
// through one carried value, at any depth and through other carried values, is
// read once. Keys are visited in sorted order. A value built in Go that holds
// itself or shares its maps is read in bounded time, and then some of the
// references in it are visited at one of the places they are reached from.
//
// A reference in the fields themselves is not visited.
//
// Ask [Carries] first where visit is a function that captures something: making
// one is an allocation, which a document with no carried value has no need of.
func Refs(mt *parser.MediaType, base string, visit func(r Ref) string) {
	if !Carries(mt) {
		return
	}
	w := &refWalk{visit: visit, base: base}
	w.own(mt)
	w.nested(mt.Encoding, mt.ItemEncoding, mt.PrefixEncoding)
}

// Carries reports whether there may be something for [Refs] to visit. It allocates
// nothing, and is false for a media type with no carried value, unless its
// encodings nest others, which it does not look into.
func Carries(mt *parser.MediaType) bool {
	return mt != nil && (CarriesOn(mt) || mayCarry(mt.ItemEncoding) ||
		slices.ContainsFunc(mt.PrefixEncoding, mayCarry) || anyMayCarry(mt.Encoding))
}

// RefsOn is [Refs] for the values object itself carries, a pointer to a Media
// Type or Encoding Object of the parser's.
func RefsOn(object any, visit func(r Ref) string) {
	if !CarriesOn(object) {
		return
	}
	w := &refWalk{visit: visit}
	w.own(object)
}

// refWalk is one walk over carried values.
type refWalk struct {
	visit func(r Ref) string
	base  string
	at    docpath.Path
	// schemas counts the outermost schemas reached, in is the number of the one
	// the walk is in, or 0, and whole says it is at that one itself.
	schemas, in int
	whole       bool
	beside      string
	mediaType   string
	carried     *Field
	// seen holds the encodings that nest others, which one built in Go may do
	// in a loop.
	seen map[*parser.Encoding]bool
	bound
}

// walkCycleDepth is how many schemas and encodings deep a walk goes before it
// records what it is inside, to end a cycle. Depth alone ends nothing.
const walkCycleDepth = 1000

// walkBudget is how many schemas and encodings a walk reads before it remembers
// them. A parsed value is a tree, where remembering is pure cost, so only one
// built in Go that shares its maps is read this far twice over. It is a variable
// so a test can lower it.
var walkBudget = 1 << 16

// bound ends a walk over a value that holds itself, and keeps one over a value
// that shares its maps from reading each once for every way to it. Every way round
// a cycle, and every branching that repeats, goes through a schema or an encoding,
// so those are what it counts.
type bound struct {
	reads, depth int
	// inside holds the maps being read past walkCycleDepth or walkBudget, and
	// read what each one came to that was read past walkBudget.
	inside map[mapAs]bool
	read   map[mapAs]outcome
}

// mapAs is one map, by address, read as a schema or as an encoding.
type mapAs struct {
	at       uintptr
	encoding bool
}

// outcome is what a reader returned.
type outcome struct {
	value   any
	changed bool
}

// bounded reads held. Past the budget a map read before is not read again: it is
// replaced as it was the first time, and visit is not called for it. A map met
// inside itself is left as it is.
func (w *refWalk) bounded(held map[string]any, encoding bool, read func(w *refWalk, held map[string]any) (any, bool)) (any, bool) {
	w.reads++
	w.depth++
	defer func() { w.depth-- }()
	if w.depth <= walkCycleDepth && w.reads <= walkBudget {
		return read(w, held)
	}
	key := mapAs{reflect.ValueOf(held).Pointer(), encoding}
	if w.inside[key] {
		// Going round again at each branch would double the reads at every
		// level, so what is read from here on is remembered.
		w.reads = max(w.reads, walkBudget)
		return held, false
	}
	if before, ok := w.read[key]; ok {
		return before.value, before.changed
	}
	if w.inside == nil {
		w.inside = make(map[mapAs]bool)
	}
	w.inside[key] = true
	value, changed := read(w, held)
	delete(w.inside, key)
	if w.reads >= walkBudget {
		if w.read == nil {
			w.read = make(map[mapAs]outcome)
		}
		w.read[key] = outcome{value, changed}
	}
	return value, changed
}

// own visits the values in the extensions of object.
func (w *refWalk) own(object any) {
	fields, extra := of(object)
	held := entries{m: *extra, own: true}
	for i := range fields {
		f := &fields[i]
		if f.Holds != Schema && f.Holds != Encodings {
			continue
		}
		if mt, ok := object.(*parser.MediaType); ok && f.Holds == Schema && mt.Schema != nil {
			w.beside = mt.Schema.Ref
		}
		w.carried = f
		w.member(&held, f.Extension, f.read())
		w.beside = ""
	}
}

// read returns the reader for the field's value.
func (f *Field) read() reader {
	switch {
	case f.Holds == Schema:
		return (*refWalk).outerSchema
	case f.Name == "encoding":
		return named((*refWalk).encoding)
	default:
		return (*refWalk).encoding
	}
}

// nested visits the values carried by the Encoding Objects an object holds in
// its fields.
func (w *refWalk) nested(byName map[string]*parser.Encoding, item *parser.Encoding, prefix []*parser.Encoding) {
	if len(byName) > 0 {
		for _, name := range maputil.SortedKeys(byName) {
			if enc := byName[name]; mayCarry(enc) {
				w.at.Child("encoding", name)
				w.typedEncoding(enc)
				w.at.Pop()
			}
		}
	}
	if mayCarry(item) {
		w.at.Field("itemEncoding")
		w.typedEncoding(item)
		w.at.Pop()
	}
	for i, enc := range prefix {
		if mayCarry(enc) {
			w.at.At("prefixEncoding", i)
			w.typedEncoding(enc)
			w.at.Pop()
		}
	}
}

func (w *refWalk) typedEncoding(enc *parser.Encoding) {
	if w.seen[enc] {
		return
	}
	w.own(enc)
	if !nests(enc) {
		return
	}
	if w.seen == nil {
		w.seen = make(map[*parser.Encoding]bool)
	}
	w.seen[enc] = true
	w.nested(enc.Encoding, enc.ItemEncoding, enc.PrefixEncoding)
}

// CarriesOn is [Carries] for [RefsOn].
func CarriesOn(object any) bool {
	fields, extra := of(object)
	if extra == nil || len(*extra) == 0 {
		return false
	}
	for i := range fields {
		if holds := fields[i].Holds; (holds == Schema || holds == Encodings) && (*extra)[fields[i].Extension] != nil {
			return true
		}
	}
	return false
}

// mayCarry reports whether enc carries a value, or nests encodings that may.
func mayCarry(enc *parser.Encoding) bool {
	return enc != nil && (nests(enc) || CarriesOn(enc))
}

func anyMayCarry(byName map[string]*parser.Encoding) bool {
	for _, enc := range byName {
		if mayCarry(enc) {
			return true
		}
	}
	return false
}

func nests(enc *parser.Encoding) bool {
	return len(enc.Encoding) > 0 || enc.ItemEncoding != nil || len(enc.PrefixEncoding) > 0
}

// entries is a map being read, which is copied before the first write unless it
// is the walk's own to write to.
type entries struct {
	m   map[string]any
	own bool
}

func (e *entries) set(key string, value any) {
	if !e.own {
		e.m, e.own = maps.Clone(e.m), true
	}
	e.m[key] = value
}

// reader visits the references in one value, and returns the value to have in
// its place and whether that is another one. A value of a shape the
// specification does not give the object holds none.
type reader func(w *refWalk, v any) (any, bool)

// member reads the value under key, or each of those in the list it holds.
func (w *refWalk) member(e *entries, key string, read reader) {
	held, ok := e.m[key]
	if !ok {
		return
	}
	list, isList := held.([]any)
	if !isList {
		w.at.Field(key)
		if to, changed := read(w, held); changed {
			e.set(key, to)
		}
		w.at.Pop()
		return
	}
	copied := false
	for i, element := range list {
		w.at.At(key, i)
		if to, changed := read(w, element); changed {
			if !copied {
				list, copied = slices.Clone(list), true
			}
			list[i] = to
		}
		w.at.Pop()
	}
	if copied {
		e.set(key, list)
	}
}

// named returns the reader of a map of the values read reads.
func named(read reader) reader {
	return func(w *refWalk, v any) (any, bool) {
		held, ok := v.(map[string]any)
		if !ok || len(held) == 0 {
			return v, false
		}
		e := entries{m: held}
		for _, name := range maputil.SortedKeys(held) {
			w.at.Key(name)
			if to, changed := read(w, held[name]); changed {
				e.set(name, to)
			}
			w.at.Pop()
		}
		return e.m, e.own
	}
}

// ref visits the reference in the string v.
func (w *refWalk) ref(v any, kind RefKind) (any, bool) {
	value, ok := v.(string)
	if !ok || value == "" {
		return v, false
	}
	r := Ref{Kind: kind, Value: value, Schema: w.in, MediaType: w.mediaType, Carried: w.carried, base: w.base, at: &w.at}
	if kind == SchemaRef && w.whole {
		r.Whole, r.Beside = true, w.beside
	}
	to := w.visit(r)
	return to, to != value
}

// refOf visits the $ref of the object e holds.
func (w *refWalk) refOf(e *entries, kind RefKind) {
	if to, changed := w.ref(e.m["$ref"], kind); changed {
		e.set("$ref", to)
	}
}

// schemaKeywords holds each keyword of a Schema Object that holds schemas: a map
// of them where named, and otherwise one or a list. A discriminator is read
// apart.
var schemaKeywords = []struct {
	name  string
	named bool
}{
	{"properties", true}, {"items", false}, {"allOf", false}, {"anyOf", false}, {"oneOf", false},
	{"additionalProperties", false}, {"not", false}, {"patternProperties", true},
	{"prefixItems", false}, {"additionalItems", false}, {"contains", false}, {"propertyNames", false},
	{"dependentSchemas", true}, {"if", false}, {"then", false}, {"else", false},
	{"unevaluatedItems", false}, {"unevaluatedProperties", false}, {"contentSchema", false},
	{"$defs", true},
}

// outerSchema reads a schema that is in no other.
func (w *refWalk) outerSchema(v any) (any, bool) {
	w.schemas++
	w.in, w.whole = w.schemas, true
	defer func() { w.in, w.whole = 0, false }()
	return w.schema(v)
}

func (w *refWalk) schema(v any) (any, bool) {
	held, ok := v.(map[string]any)
	if !ok {
		return v, false
	}
	return w.bounded(held, false, (*refWalk).schemaObject)
}

func (w *refWalk) schemaObject(held map[string]any) (any, bool) {
	e := entries{m: held}
	w.refOf(&e, SchemaRef)
	w.whole = false
	for _, keyword := range schemaKeywords {
		if keyword.named {
			w.member(&e, keyword.name, named((*refWalk).schema))
		} else {
			w.member(&e, keyword.name, (*refWalk).schema)
		}
	}
	w.member(&e, "discriminator", (*refWalk).discriminator)
	return e.m, e.own
}

func (w *refWalk) discriminator(v any) (any, bool) {
	held, ok := v.(map[string]any)
	if !ok {
		return v, false
	}
	e := entries{m: held}
	w.member(&e, "mapping", named((*refWalk).mapping))
	for i := range discriminatorFields {
		w.member(&e, discriminatorFields[i].Name, (*refWalk).mapping)
		w.member(&e, discriminatorFields[i].Extension, (*refWalk).mapping)
	}
	return e.m, e.own
}

func (w *refWalk) mapping(v any) (any, bool) { return w.ref(v, MappingRef) }

func (w *refWalk) encoding(v any) (any, bool) {
	held, ok := v.(map[string]any)
	if !ok {
		return v, false
	}
	return w.bounded(held, true, (*refWalk).encodingObject)
}

func (w *refWalk) encodingObject(held map[string]any) (any, bool) {
	e := entries{m: held}
	w.member(&e, "headers", named((*refWalk).header))
	w.fields(&e, encodingFields)
	return e.m, e.own
}

// fields reads the OAS 3.2 fields of the object e holds, under their own names
// and under the extensions carrying them.
func (w *refWalk) fields(e *entries, fields []Field) {
	for i := range fields {
		read := fields[i].read()
		w.member(e, fields[i].Name, read)
		w.member(e, fields[i].Extension, read)
	}
}

func (w *refWalk) header(v any) (any, bool) {
	held, ok := v.(map[string]any)
	if !ok {
		return v, false
	}
	e := entries{m: held}
	w.refOf(&e, HeaderRef)
	w.member(&e, "schema", (*refWalk).outerSchema)
	w.member(&e, "content", (*refWalk).content)
	w.member(&e, "examples", named((*refWalk).example))
	return e.m, e.own
}

func (w *refWalk) example(v any) (any, bool) {
	held, ok := v.(map[string]any)
	if !ok {
		return v, false
	}
	e := entries{m: held}
	w.refOf(&e, ExampleRef)
	return e.m, e.own
}

func (w *refWalk) content(v any) (any, bool) {
	held, ok := v.(map[string]any)
	if !ok {
		return v, false
	}
	outer := w.mediaType
	defer func() { w.mediaType = outer }()
	e := entries{m: held}
	for _, name := range maputil.SortedKeys(held) {
		w.mediaType = name
		w.at.Key(name)
		if to, changed := w.mediaTypeObject(held[name]); changed {
			e.set(name, to)
		}
		w.at.Pop()
	}
	return e.m, e.own
}

func (w *refWalk) mediaTypeObject(v any) (any, bool) {
	held, ok := v.(map[string]any)
	if !ok {
		return v, false
	}
	e := entries{m: held}
	w.member(&e, "schema", (*refWalk).outerSchema)
	if schema, ok := held["schema"].(map[string]any); ok {
		w.beside, _ = schema["$ref"].(string)
	}
	w.fields(&e, mediaTypeFields[:1])
	w.beside = ""
	w.member(&e, "encoding", named((*refWalk).encoding))
	w.fields(&e, mediaTypeFields[1:])
	w.member(&e, "examples", named((*refWalk).example))
	return e.m, e.own
}
