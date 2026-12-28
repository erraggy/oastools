package parser

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"

	"go.yaml.in/yaml/v4"

	"github.com/erraggy/oastools/internal/stringutil"
)

// Every UnmarshalYAML in this package takes the unmarshal function and none takes
// the node. Decoding a node starts a new decoder, and the YAML library keeps two
// things in the decoder that a document can only be held to while there is one
// of them: the aliases being expanded, which is how an anchor that holds itself
// is refused, and the count of values built out of aliases, which is how a
// document that is mostly expansion is refused. A type that can hold itself
// (Schema, and Operation through its callbacks) and started a decoder per level
// overflowed the stack on the first and built four thousand schemas out of
// twelve lines on the second. The options the caller set, such as KnownFields,
// live there too.
//
// A method that needs to see the node asks for it with yamlNodeOf, a type that
// can hold itself asks with yamlCheckedNodeOf, and one that has to read a field
// as another type than its own decodes through a yamlShape.
//
// The library is not the only caller. Another YAML library that knows the
// function style calls these methods too, and hands yamlNodeOf no node, since
// the probe is written for this library's node type. A method that gets no node
// decodes its own fields as declared, which is what such a library did before
// these methods took the function, and never returns having decoded nothing.
// Response, Server and Encoding still make their second read there, since it
// only adds what the first cannot tell, and keep the first when it fails.
//
// An error the unmarshal function returns is returned as it is, never wrapped
// (no fmt.Errorf with %w, no errors.Join). The library hands back a list that
// shares its storage with the decoder's own, and then stores whatever error the
// method returns into that storage, so a wrapped one ends up holding itself and
// printing it never returns.

// yamlNodeProbe is handed the node the enclosing unmarshal function decodes,
// which the function style of UnmarshalYAML does not otherwise show. It reads
// nothing below the node.
type yamlNodeProbe struct {
	node *yaml.Node
}

// UnmarshalYAML records the node. This one method takes the node because taking
// it is its whole purpose; it starts no decoder.
func (p *yamlNodeProbe) UnmarshalYAML(node *yaml.Node) error {
	p.node = node
	return nil
}

// yamlNodeOf returns the node unmarshal decodes, with any alias and document
// wrapper already taken off by the library, or nil when the caller is another
// YAML library. The node belongs to the decoder and
// is only to be looked at: decoding it would start the second decoder this file
// exists to avoid, and changing it would change what another reader of the same
// tree sees.
func yamlNodeOf(unmarshal func(any) error) (*yaml.Node, error) {
	var probe yamlNodeProbe
	if err := unmarshal(&probe); err != nil {
		// Another library, told to refuse what no field takes, refuses the
		// probe, which has no field, and names it. This library never does: it
		// calls the method above.
		if strings.Contains(err.Error(), yamlNodeProbeName) {
			return nil, nil
		}
		return nil, err
	}
	return probe.node, nil
}

var yamlNodeProbeName = reflect.TypeFor[yamlNodeProbe]().String()

// yamlFromAnotherLibrary reports whether unmarshal belongs to another YAML
// library than the one this package reads with. Server and Response ask once
// the second of their two reads has failed: that read keeps the keys it does
// not want as this library's nodes, which another library cannot fill, and the
// first read stands as it would have had the method never run.
func yamlFromAnotherLibrary(unmarshal func(any) error) bool {
	node, err := yamlNodeOf(unmarshal)
	return err == nil && node == nil
}

// yamlMaxNesting is how many levels a value may nest once its aliases are
// followed. It is the limit the library puts on block nesting and, separately,
// on flow nesting, so text without an alias reaches it only by nesting one kind
// inside the other past that many levels in all.
const yamlMaxNesting = 10000

// yamlCheckedNodeOf is yamlNodeOf for a type that can hold itself: Schema,
// Operation through its callbacks, Encoding. Before it returns the node it
// refuses one from which an anchor that holds itself can be reached, or that
// nests deeper than yamlMaxNesting once aliases are followed.
//
// The library refuses the first itself, but its refusal ends only the value
// being decoded by the nearest UnmarshalYAML, and the decode goes on with the
// values beside it. Each alias written beside the one that was refused goes
// round the anchor once more, a lap deeper on the stack every time and in every
// order the aliases can be taken in, until the stack is exhausted or the count
// of expanded aliases runs out. So such an anchor must not be entered at all,
// and every lap round one passes a value of one of these types.
//
// The walk costs a visit to each node below the value, so a value held by one
// that has been looked over is not looked over again, or text that nests would
// be visited once for every level of it: each type on the way from one of these
// types back to itself is read there as its yamlChecked type. What is still
// visited more than once is what lies below a schema or an encoding of an
// operation, which look for themselves, and what several values reach through an
// alias, once for each of them.
//
// Only a mapping is looked over, since each of these types refuses anything else
// without going below it.
func yamlCheckedNodeOf(unmarshal func(any) error) (*yaml.Node, error) {
	node, err := yamlNodeOf(unmarshal)
	if err != nil || node == nil || node.Kind != yaml.MappingNode {
		return node, err
	}
	var walk yamlWalk
	walk.height(node, 0)
	walk.close()
	switch {
	case walk.self != nil:
		// The library's words for it, since a caller may be looking for them. The
		// name is cut short, because every value that reaches the anchor says it.
		return nil, fmt.Errorf("yaml: anchor '%s' value contains itself", stringutil.Quoted(walk.self.Value))
	case walk.deep:
		return nil, fmt.Errorf("yaml: value is nested deeper than %d levels once its aliases are followed", yamlMaxNesting)
	}
	return node, nil
}

// yamlWalk looks over what can be reached from a node, following aliases, for an
// alias of an anchor it is inside of and for nesting beyond yamlMaxNesting. It
// only reads the nodes.
type yamlWalk struct {
	// heights holds each node an alias has led to so far: the height of what is
	// below it once that is known, and yamlWalkOpen while the walk is inside
	// it. A value that reaches no alias never asks for it.
	heights *yamlHeights
	self    *yaml.Node // an alias of an anchor that holds it
	deep    bool
}

// yamlHeights is the memory of one yamlWalk. It is handed from walk to walk,
// since many values can each reach the same thousands of aliases, and a map of
// those for each value came to 5 GB for 226 KB of text.
type yamlHeights struct {
	of   map[*yaml.Node]int
	keys []*yaml.Node // the keys of the map, so that emptying it costs what was put in and not what it has room for
}

var yamlHeightsPool = sync.Pool{New: func() any { return &yamlHeights{of: make(map[*yaml.Node]int)} }}

const yamlWalkOpen = -1

// height returns the number of levels below node, which is depth levels down
// from where the walk began. It stops at the first fault.
func (w *yamlWalk) height(node *yaml.Node, depth int) int {
	if node.Kind == yaml.AliasNode {
		target := node.Alias
		if target == nil {
			return 0
		}
		known, met := w.known(target)
		switch {
		case met && known == yamlWalkOpen:
			w.self = node
			return 0
		case met:
			w.deep = w.deep || depth+known > yamlMaxNesting
			return known
		}
		// Not met. Only an alias opens a node, so an anchor that holds itself is
		// found on the second time round it, and an anchor nothing aliases
		// costs nothing.
		w.open(target)
		height := w.height(target, depth)
		// After a fault nothing reads this again, so it is kept either way.
		w.heights.of[target] = height
		return height
	}
	if depth > yamlMaxNesting {
		w.deep = true
		return 0
	}
	if len(node.Content) == 0 {
		return 0
	}
	height := 0
	for _, child := range node.Content {
		height = max(height, 1+w.height(child, depth+1))
		if w.self != nil || w.deep {
			return 0
		}
	}
	return height
}

// known returns what the walk remembers of node, and whether it met it.
func (w *yamlWalk) known(node *yaml.Node) (height int, met bool) {
	if w.heights == nil {
		return 0, false
	}
	height, met = w.heights.of[node]
	return height, met
}

// open records that the walk is inside node, which it has not met.
func (w *yamlWalk) open(node *yaml.Node) {
	if w.heights == nil {
		w.heights = yamlHeightsPool.Get().(*yamlHeights)
	}
	w.heights.of[node] = yamlWalkOpen
	w.heights.keys = append(w.heights.keys, node)
}

// close gives the memory of a finished walk to the next one, holding no node.
func (w *yamlWalk) close() {
	if w.heights == nil {
		return
	}
	for _, node := range w.heights.keys {
		delete(w.heights.of, node)
	}
	clear(w.heights.keys)
	w.heights.keys = w.heights.keys[:0]
	yamlHeightsPool.Put(w.heights)
	w.heights = nil
}

// yamlShape decodes a mapping into a parser type with some of its fields read as
// another type than the one they are declared with. The usual alias type cannot
// do that, and reading such a field twice, once as declared and once as wanted,
// costs the whole subtree again at every level.
//
// The type it decodes into is built once by reflection: the fields of T, in
// their order and under their tags, with the type of each replaced field
// exchanged. It has none of T's methods. It is flat, with no inline struct to
// keep T apart from the replaced fields, because the library reaches the fields
// of an inline struct another way, one that panics for a merged mapping tagged
// as a null.
type yamlShape struct {
	aux      reflect.Type
	names    *strings.Replacer // the types it reads as, each to the type it stands for
	replaced []bool            // by field index: read as another type, so not copied to T
	recast   []bool            // by field index: read as a type laid out like T's, see readHeldAs
}

// newYAMLShape returns a function giving the shape of T with the named fields
// read as the given types. It panics, on first use, for a field T lacks, which
// is a mistake in this package.
func newYAMLShape[T any](replaced ...yamlShapeField) func() *yamlShape {
	return sync.OnceValue(func() *yamlShape {
		t := reflect.TypeFor[T]()
		fields := make([]reflect.StructField, t.NumField())
		for i := range fields {
			fields[i] = t.Field(i)
		}
		shape := &yamlShape{replaced: make([]bool, len(fields)), recast: make([]bool, len(fields))}
		var names []string
		for _, r := range replaced {
			if r.held != nil {
				names = append(names, r.as.String(), r.held.String())
				for i := range fields {
					if as, ok := r.heldAs(fields[i].Type); ok {
						fields[i].Type = as
						shape.recast[i] = true
					}
				}
				continue
			}
			if r.stands != "" {
				names = append(names, r.as.String(), r.stands)
				continue
			}
			field, ok := t.FieldByName(r.name)
			if !ok {
				panic("parser: " + t.Name() + " has no field " + r.name)
			}
			names = append(names, r.as.String(), field.Type.String())
			fields[field.Index[0]].Type = r.as
			shape.replaced[field.Index[0]] = true
		}
		shape.aux = reflect.StructOf(fields)
		shape.names = strings.NewReplacer(append(names, shape.aux.String(), t.String())...)
		return shape
	})
}

// yamlShapeField names a field of the shaped type and the type to read it as,
// or, with held set, stands for every field holding that type (see readHeldAs).
type yamlShapeField struct {
	name   string
	as     reflect.Type
	held   reflect.Type
	stands string // with neither: what a refusal is to call the type as, see readBelowAs
}

// readBelowAs is the yamlShapeField for a type that something below a replaced
// field is read as, so that a refusal naming R names what it stands for.
func readBelowAs[R any](standsFor string) yamlShapeField {
	return yamlShapeField{as: reflect.TypeFor[R](), stands: standsFor}
}

// readHeldAs is the yamlShapeField for reading every field that is a *H, a []*H
// or a map[string]*H as the same thing of C, a struct whose one field is an H:
// the same value, another UnmarshalYAML. Such a field is laid out exactly as
// the one it stands for, so decode hands it to T as it is, with no copy of the
// slice or the map. It panics for a C that is anything else.
func readHeldAs[H, C any]() yamlShapeField {
	held, as := reflect.TypeFor[H](), reflect.TypeFor[C]()
	if as.Kind() != reflect.Struct || as.NumField() != 1 || as.Field(0).Type != held {
		panic("parser: " + as.Name() + " is not a struct of one " + held.Name())
	}
	return yamlShapeField{as: as, held: held}
}

// heldAs returns the type to read a field of type t as, and whether t is one of
// the three forms readHeldAs names.
func (f yamlShapeField) heldAs(t reflect.Type) (reflect.Type, bool) {
	pointer, as := reflect.PointerTo(f.held), reflect.PointerTo(f.as)
	switch {
	case t == pointer:
		return as, true
	case t.Kind() == reflect.Slice && t.Elem() == pointer:
		return reflect.SliceOf(as), true
	case t.Kind() == reflect.Map && t.Elem() == pointer:
		return reflect.MapOf(t.Key(), as), true
	}
	return nil, false
}

// readAs is the yamlShapeField for reading the named field as R.
func readAs[R any](name string) yamlShapeField {
	return yamlShapeField{name: name, as: reflect.TypeFor[R]()}
}

// decode fills out, a pointer to the shaped type, from the mapping unmarshal
// decodes: every field that is not replaced by name is set, to its zero value where the
// mapping has no key for it, and the replaced fields are left for the caller,
// who sets each from yamlShapeValue. out is not touched when it fails.
//
// The node has to be a mapping: anything else is refused with the name of the
// type built above, which is the list of its fields. A refusal that names that
// type for another reason (a key written twice) is reworded to name T.
func (s *yamlShape) decode(unmarshal func(any) error, out any) (reflect.Value, error) {
	aux := reflect.New(s.aux).Elem()
	if err := unmarshal(aux.Addr().Interface()); err != nil {
		err = yamlWithEarlierRefusals(unmarshal, err)
		s.nameShapedType(err)
		return reflect.Value{}, err
	}
	target := reflect.ValueOf(out).Elem()
	for i, replaced := range s.replaced {
		switch field := target.Field(i); {
		case s.recast[i]:
			field.Set(yamlAsType(aux.Field(i), field.Type()))
		case !replaced:
			field.Set(aux.Field(i))
		}
	}
	return aux, nil
}

// yamlAsType returns value, a pointer, slice or map holding a yamlChecked type,
// as the type that holds what it stands for: the same one, not a copy. The two
// are laid out alike (see readHeldAs).
func yamlAsType(value reflect.Value, as reflect.Type) reflect.Value {
	return reflect.NewAt(as, value.Addr().UnsafePointer()).Elem()
}

// yamlWithEarlierRefusals returns err, which unmarshal returned, with the
// refusals the library recorded before it. Where the library gives up on a value
// altogether (a collection as a key below it, a merge of something that is no
// mapping) it returns that error alone and leaves the earlier refusals in its own
// list, where nameShapedType could not reword them. It hands them over at the
// next call, and err is put after them, where the library would have put it:
// as it is when it is a refusal of the library's that says where it stands,
// and otherwise as a refusal at the node being read. The library gives no
// place to a value it cannot read as its tag says (`!!int abc`).
func yamlWithEarlierRefusals(unmarshal func(any) error, err error) error {
	var list *yaml.LoadErrors
	if errors.As(err, &list) {
		return err
	}
	var probe yamlNodeProbe
	if !errors.As(unmarshal(&probe), &list) {
		return err
	}
	var last *yaml.LoadError
	if !errors.As(err, &last) || last.Mark.Line == 0 {
		var at yaml.Mark
		if probe.node != nil { // the library hands a null to no method
			at = yaml.Mark{Line: probe.node.Line, Column: probe.node.Column}
		}
		last = yaml.NewLoadError(yaml.ConstructorStage, err.Error(), at, err)
	}
	list.Errors = append(list.Errors, last)
	return list
}

// nameShapedType rewords each refusal in err that names a type the shape reads
// as (the one built above, or one it was given for a field), so that it names
// the type the document's author would know.
//
// Only the end of a message is reworded, from where it says what type the
// value was to go into, so a key or a value the document wrote is left as
// written unless it holds those words itself. The entries are the library's,
// and their messages are changed in place, which is all of an entry that can
// be changed: the error under one (errors.Unwrap) is the library's own and
// still names the type the shape read as.
//
// Each entry is then marked as read, so that the shapes above this one, which
// are handed the same entries, pass over it: a refusal is read once, not once
// for every level it is under. The mark on the first says how many were read
// with it, so the shape above steps over all of them at once: looking at each
// mark came to a billion looks for 289 KB of text. The library keeps what one
// method returns together and in order, which is what that count relies on.
func (s *yamlShape) nameShapedType(err error) {
	var list *yaml.LoadErrors
	if !errors.As(err, &list) || len(list.Errors) == 0 {
		return
	}
	for at := 0; at < len(list.Errors); {
		refusal := list.Errors[at]
		if run := yamlReadTogether(refusal); run > 0 {
			at += run
			continue
		}
		message := refusal.Message
		if at := max(strings.LastIndex(message, " into "), strings.LastIndex(message, " in type ")); at >= 0 {
			refusal.Message = message[:at] + s.names.Replace(message[at:])
		}
		yamlMarkRead(refusal, 1)
		at++
	}
	yamlMarkRead(list.Errors[0], len(list.Errors))
}

// A refusal has no field of its own for the mark, so it is kept in the byte
// offset of the refusal's position, which the library leaves at zero for a
// refusal of a value (it knows the line and the column of a node, not its
// offset) and prints nowhere: minus the number of refusals read together.

// yamlReadTogether returns how many refusals from refusal on a shape has read,
// itself included, or zero when none has read it.
func yamlReadTogether(refusal *yaml.LoadError) int {
	return max(-refusal.Mark.Index, 0)
}

// yamlMarkRead marks refusal as read together with the run-1 refusals after it.
func yamlMarkRead(refusal *yaml.LoadError, run int) {
	refusal.Mark.Index = -run
}

// yamlShapeValue returns what the named replaced field of a decoded shape was
// read as.
func yamlShapeValue[R any](aux reflect.Value, name string) *R {
	return aux.FieldByName(name).Addr().Interface().(*R)
}
