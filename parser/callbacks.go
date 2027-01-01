// callbacks.go holds the Callback type and the splitting and merging that keeps
// the two Go fields carrying a `callbacks` object behaving as the one field the
// specification defines. An entry is either a Callback Object or a Reference
// Object; [Callback] explains why they cannot share a field.
//
// Each of the three decode paths splits the object for itself: YAML through the
// node tree, JSON through the raw message, and decodeFromMap through the generic
// map that $ref resolution produces. They agree on two things a test pins:
//
//   - a `$ref` key selects the reference form, whatever else sits beside it
//   - the Callbacks map is non-nil exactly when the document carried a
//     `callbacks` key, so presence survives decoding on every path
//
// https://spec.openapis.org/oas/v3.2.0.html#callback-object

package parser

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"

	"go.yaml.in/yaml/v4"

	"github.com/erraggy/oastools/internal/yamlutil"
	"github.com/erraggy/oastools/parser/internal/jsonhelpers"
)

// Callback is a map of runtime expressions to path items (OAS 3.0+).
//
// A `callbacks` entry may be written either as a Callback Object or as a
// Reference Object, and the specification tells them apart by the presence of a
// `$ref` key: https://spec.openapis.org/oas/v3.2.0.html#callback-object
//
// The two forms cannot share one Go field. A Callback Object is an open map
// keyed by user-authored runtime expressions, so a named map type is the only
// faithful model, and a named map type has no field to hold `$ref`. The
// reference form therefore lands in a parallel CallbackRefs map beside the
// Callbacks map on both [Operation] and [Components]; the two are merged back
// into a single `callbacks` object on serialization.
//
// A name belongs to one map or the other. Every decode path enforces that by
// construction, and marshaling a value that breaks it is an error rather than a
// silent choice between the two.
type Callback map[string]*PathItem

const yamlKeyCallbacks = "callbacks"

// jsonCallbacksKey is the `callbacks` member as it appears in JSON source, used
// to rule the field out before decoding anything.
var jsonCallbacksKey = []byte(`"` + yamlKeyCallbacks + `"`)

// jsonUnicodeEscape is the second needle, because JSON lets a member name spell
// any character as \uXXXX. These two byte sequences are the same member name:
//
//	"callbacks"       22 63 61 6c 6c 62 61 63 6b 73 22
//	"\u0063allbacks"  22 5c 75 30 30 36 33 61 6c 6c 62 61 63 6b 73 22
//
// jsonCallbacksKey matches the first and not the second. Any letter of the word
// can be escaped that way, and more than one can, so there is no shorter piece
// of it that is safe to search for instead.
//
// Looking for \u works, rather than resolving escapes here, because \uXXXX is
// the only JSON escape that can stand for a letter. The other eight, \" \\ \/
// \b \f \n \r and \t, each mean one fixed punctuation or control character, and
// a backslash before anything else is not valid JSON. So when the member is
// present and its literal bytes are not, these two are.
var jsonUnicodeEscape = []byte(`\u`)

// UnmarshalYAML implements custom YAML unmarshaling for Operation.
//
// The `callbacks` mapping is read as a yamlCheckedCallbacks, which tells the
// reference-form entries from the rest, because Callback is a map of path items
// and a `$ref` string is not one.
func (o *Operation) UnmarshalYAML(unmarshal func(any) error) error {
	// An operation can hold itself, under a callback, so it looks over what is
	// below it first: yaml_shape.go says why.
	node, err := yamlCheckedNodeOf(unmarshal)
	if err != nil {
		return err
	}
	return o.unmarshalYAMLNode(node, unmarshal)
}

// unmarshalYAMLNode decodes node, which is what unmarshal decodes, into o. The
// caller has seen that no anchor below it holds itself.
func (o *Operation) unmarshalYAMLNode(node *yaml.Node, unmarshal func(any) error) error {
	type Alias Operation
	if node == nil {
		// Another YAML library: the fields as declared.
		return unmarshal((*Alias)(o))
	}
	if node.Kind != yaml.MappingNode {
		// The alias type sheds this method, and the library's refusal names it
		// and the kind that was written.
		return unmarshal(new(Alias))
	}
	shape, err := operationYAMLShape().decode(unmarshal, o)
	if err != nil {
		return err
	}
	callbacks := yamlShapeValue[yamlCheckedCallbacks](shape, "Callbacks")
	o.Callbacks, o.CallbackRefs = callbacks.callbacks, callbacks.refs
	operationYAMLAnyFields().restoreMergeText(node, o)
	return nil
}

var operationYAMLAnyFields = yamlAnyFieldsOf[Operation]()

var operationYAMLShape = newYAMLShape[Operation](
	readAs[yamlCheckedCallbacks]("Callbacks"),
	readBelowAs[yamlCallbackEntry]("parser.Callback"),
	readBelowAs[yamlCheckedPathItem]("parser.PathItem"),
)

// yamlCheckedOperation is an Operation below a callback. What holds the callback
// has looked over everything below itself, so this one is decoded without
// looking again. yamlCheckedSchema says what such a type is.
type yamlCheckedOperation struct {
	operation Operation
}

// UnmarshalYAML decodes as Operation.UnmarshalYAML does, without the look.
func (o *yamlCheckedOperation) UnmarshalYAML(unmarshal func(any) error) error {
	node, err := yamlNodeOf(unmarshal)
	if err != nil {
		return err
	}
	return o.operation.unmarshalYAMLNode(node, unmarshal)
}

// yamlCheckedPathItem is a PathItem of a callback, whose operations are read as
// yamlCheckedOperation.
type yamlCheckedPathItem struct {
	item PathItem
}

// UnmarshalYAML decodes the fields as declared, the operations as checked.
func (p *yamlCheckedPathItem) UnmarshalYAML(unmarshal func(any) error) error {
	_, err := pathItemYAMLShape().decode(unmarshal, &p.item)
	return err
}

var pathItemYAMLShape = newYAMLShape[PathItem](readHeldAs[Operation, yamlCheckedOperation]())

// MarshalYAML implements custom YAML marshaling for Operation, merging
// CallbackRefs back into the single `callbacks` object and writing a non-nil
// empty Security, Consumes or Produces as `[]`, which the omitempty tags drop.
func (o *Operation) MarshalYAML() (any, error) {
	if o == nil {
		return nil, nil
	}
	type Alias Operation
	out, err := marshalYAMLWithCallbackRefs((*Alias)(o), o.Callbacks, o.CallbackRefs, operationYAMLOrder)
	emptySecurity := o.Security != nil && len(o.Security) == 0
	emptyConsumes := o.Consumes != nil && len(o.Consumes) == 0
	emptyProduces := o.Produces != nil && len(o.Produces) == 0
	if err != nil || !emptySecurity && !emptyConsumes && !emptyProduces {
		return out, err
	}

	node, err := yamlEncodedMapping(out)
	if err != nil {
		return nil, err
	}
	order := operationYAMLOrder()
	if emptySecurity {
		insertYAMLKey(node, order, "security", emptyYAMLSequence())
	}
	if emptyConsumes {
		insertYAMLKey(node, order, "consumes", emptyYAMLSequence())
	}
	if emptyProduces {
		insertYAMLKey(node, order, "produces", emptyYAMLSequence())
	}
	return node, nil
}

var operationYAMLOrder = yamlFieldOrder[Operation]()

// UnmarshalYAML implements custom YAML unmarshaling for Components, splitting
// the reference-form `callbacks` entries out the way [Operation.UnmarshalYAML]
// does.
func (c *Components) UnmarshalYAML(unmarshal func(any) error) error {
	node, err := yamlNodeOf(unmarshal)
	if err != nil {
		return err
	}
	type Alias Components
	if node == nil {
		// Another YAML library: the fields as declared.
		return unmarshal((*Alias)(c))
	}
	if node.Kind != yaml.MappingNode {
		// The alias type sheds this method, and the library's refusal names it
		// and the kind that was written.
		return unmarshal(new(Alias))
	}
	shape, err := componentsYAMLShape().decode(unmarshal, c)
	if err != nil {
		return err
	}
	callbacks := yamlShapeValue[yamlCallbacks](shape, "Callbacks")
	c.Callbacks, c.CallbackRefs = callbacks.callbacks, callbacks.refs
	componentsYAMLAnyFields().restoreMergeText(node, c)
	return nil
}

var componentsYAMLAnyFields = yamlAnyFieldsOf[Components]()

var componentsYAMLShape = newYAMLShape[Components](
	readAs[yamlCallbacks]("Callbacks"),
	readBelowAs[yamlCallbackEntry]("parser.Callback"),
	readBelowAs[yamlCheckedPathItem]("parser.PathItem"),
)

// MarshalYAML implements custom YAML marshaling for Components, merging
// CallbackRefs back into the single `callbacks` object.
func (c *Components) MarshalYAML() (any, error) {
	if c == nil {
		return nil, nil
	}
	type Alias Components
	return marshalYAMLWithCallbackRefs((*Alias)(c), c.Callbacks, c.CallbackRefs, componentsYAMLOrder)
}

var componentsYAMLOrder = yamlFieldOrder[Components]()

// yamlCallbacks reads the `callbacks` mapping of a Components into the entries
// that are callbacks and the ones written in reference form. A mapping with
// nothing but references still leaves a non-nil callbacks map, as it does on the
// JSON and map paths.
//
// It looks over what is below it, for the operations there, since Components
// has not.
type yamlCallbacks struct {
	callbacks map[string]*Callback
	refs      map[string]*Reference
}

// UnmarshalYAML implements the reading yamlCallbacks describes.
func (c *yamlCallbacks) UnmarshalYAML(unmarshal func(any) error) error {
	node, err := yamlCheckedNodeOf(unmarshal)
	if err != nil {
		return err
	}
	return c.unmarshalYAMLNode(node, unmarshal)
}

// yamlCheckedCallbacks is the same for an Operation, which has looked over
// everything below itself.
type yamlCheckedCallbacks struct {
	yamlCallbacks
}

// UnmarshalYAML decodes as yamlCallbacks does, without the look.
func (c *yamlCheckedCallbacks) UnmarshalYAML(unmarshal func(any) error) error {
	node, err := yamlNodeOf(unmarshal)
	if err != nil {
		return err
	}
	return c.unmarshalYAMLNode(node, unmarshal)
}

// unmarshalYAMLNode decodes node, which is what unmarshal decodes, into c. The
// caller has seen that no anchor below it holds itself.
func (c *yamlCallbacks) unmarshalYAMLNode(node *yaml.Node, unmarshal func(any) error) error {
	// A key a caller lets be written twice comes here once for each that is
	// not a null, with what the reading before left.
	*c = yamlCallbacks{}
	var entries map[string]*yamlCallbackEntry
	if node == nil || node.Kind != yaml.MappingNode {
		// Leave the type error to the library, which names the type the value
		// belongs in.
		return unmarshal(&c.callbacks)
	}
	if err := unmarshal(&entries); err != nil {
		return err
	}
	c.callbacks = make(map[string]*Callback, len(entries))
	for name, entry := range entries {
		switch {
		case entry == nil:
			// Written with no value: the key is kept, as the library keeps it.
			c.callbacks[name] = nil
		case entry.ref != nil:
			if c.refs == nil {
				c.refs = make(map[string]*Reference)
			}
			c.refs[name] = entry.ref
		default:
			c.callbacks[name] = entry.callback
		}
	}
	return nil
}

// yamlCallbackEntry is one entry of a `callbacks` mapping: a Reference when it
// has a `$ref` key, whether written directly or merged in, and a Callback
// otherwise.
type yamlCallbackEntry struct {
	callback *Callback
	ref      *Reference
}

// UnmarshalYAML implements the reading yamlCallbackEntry describes.
func (e *yamlCallbackEntry) UnmarshalYAML(unmarshal func(any) error) error {
	node, err := yamlNodeOf(unmarshal)
	if err != nil {
		return err
	}
	hasRef := childValueNode(node, jsonKeyRef) != nil
	if !hasRef && node.Kind == yaml.MappingNode && yamlHasMergeKey(node) {
		// Let the caller's decoder apply the merges. Reading the values as
		// nodes gives us the keys without building any path items.
		var fields map[string]yaml.Node
		if err := unmarshal(&fields); err != nil {
			return err
		}
		_, hasRef = fields[jsonKeyRef]
	}
	if hasRef {
		e.ref = new(Reference)
		return unmarshal(e.ref)
	}
	e.callback = new(Callback)
	if node.Kind != yaml.MappingNode {
		// The library's refusal names the type the value belongs in.
		return unmarshal(e.callback)
	}
	var items map[string]*yamlCheckedPathItem
	if err := unmarshal(&items); err != nil {
		return err
	}
	*e.callback = yamlAsType(reflect.ValueOf(&items).Elem(), reflect.TypeFor[Callback]()).Interface().(Callback)
	return nil
}

// marshalYAMLWithCallbackRefs encodes an alias of a callback-carrying type and
// folds the reference-form entries back into its `callbacks` mapping. order is
// the type's field order, which places a `callbacks` key the alias did not write.
func marshalYAMLWithCallbackRefs[T any](alias *T, callbacks map[string]*Callback, refs map[string]*Reference, order func() map[string]int) (any, error) {
	// Nothing to fold in, so the alias goes back untouched. This is the common
	// case, and the one whose output must not change.
	if len(refs) == 0 {
		return alias, nil
	}
	if err := checkCallbackNameConflicts(callbacks, refs); err != nil {
		return nil, err
	}

	node, err := yamlutil.EncodeNode(alias)
	if err != nil {
		return nil, err
	}
	// An alias with nothing else to write encodes as a flow mapping, `{}`. It
	// gains a `callbacks` key below and is written in block style.
	node.Style &^= yaml.FlowStyle
	entries := childValueNode(node, yamlKeyCallbacks)
	if entries == nil {
		// Every entry is a reference, so the alias emitted no `callbacks` key.
		entries = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		insertYAMLKey(node, order(), yamlKeyCallbacks, entries)
	}
	for _, name := range slices.Sorted(maps.Keys(refs)) {
		value, err := yamlutil.EncodeNode(refs[name])
		if err != nil {
			return nil, err
		}
		entries.Content = append(entries.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Tag: yamlTagStr, Value: name},
			value)
	}
	return node, nil
}

// splitJSONCallbackRefs returns the given JSON object with the reference-form
// entries removed from its `callbacks` member, plus those entries decoded.
//
// Like the YAML split, the input is returned unchanged when there is nothing to
// split, so only a document that actually uses the form pays for the extra
// decode and re-encode.
func splitJSONCallbackRefs(data []byte) ([]byte, map[string]*Reference, error) {
	// Ruling the field out by scanning beats decoding the object only to find it
	// absent, which is what every operation in a document would otherwise pay
	// for.
	//
	// Two searches rather than one pass over the bytes: each bytes.Contains is
	// vectorized, and the second needle begins with a byte most documents never
	// contain, so it adds almost nothing to the first. A hand-written loop
	// answering both questions at once measured several times slower.
	//
	// Either match only costs the decode below, which is the right answer for
	// that input anyway.
	if !bytes.Contains(data, jsonCallbacksKey) && !bytes.Contains(data, jsonUnicodeEscape) {
		return data, nil, nil
	}

	// A shape this cannot split is left alone rather than reported: the caller's
	// decode runs next and names the field the value belongs to, which is a
	// better error than anything available here.
	object, ok := jsonObjectMembers(data)
	if !ok {
		return data, nil, nil
	}
	raw, ok := object[yamlKeyCallbacks]
	if !ok {
		return data, nil, nil
	}
	entries, ok := jsonObjectMembers(raw)
	if !ok {
		return data, nil, nil
	}

	var refs map[string]*Reference
	for name, entry := range entries {
		if !jsonObjectHasKey(entry, jsonKeyRef) {
			continue
		}
		ref := new(Reference)
		if err := json.Unmarshal(entry, ref); err != nil {
			return nil, nil, fmt.Errorf("callback %q: %w", name, err)
		}
		if refs == nil {
			refs = make(map[string]*Reference)
		}
		refs[name] = ref
		delete(entries, name)
	}
	if refs == nil {
		return data, nil, nil
	}

	// The `callbacks` member stays even when nothing is left under it, so
	// Callbacks decodes non-nil here as it does on the YAML and map paths.
	remaining, err := json.Marshal(entries)
	if err != nil {
		return nil, nil, err
	}
	object[yamlKeyCallbacks] = remaining
	rest, err := json.Marshal(object)
	if err != nil {
		return nil, nil, err
	}
	return rest, refs, nil
}

// unmarshalJSONWithCallbackRefs decodes data into alias, returning the
// reference-form callbacks and the extensions for the caller to store.
//
// declares reports the keys the type has a field for; every other member of the
// object is returned for Extra. They are read from the original bytes, not from
// the split remainder, which keeps the two independent of each other.
func unmarshalJSONWithCallbackRefs[A any](data []byte, alias *A, declares func(key []byte) bool) (map[string]*Reference, map[string]any, error) {
	rest, refs, err := splitJSONCallbackRefs(data)
	if err != nil {
		return nil, nil, err
	}
	if err := json.Unmarshal(rest, alias); err != nil {
		return nil, nil, err
	}
	return refs, jsonhelpers.ExtractUndeclared(data, declares), nil
}

// jsonObjectMembers decodes a JSON object into its raw members, reporting false
// when the value is not an object.
func jsonObjectMembers(raw json.RawMessage) (map[string]json.RawMessage, bool) {
	var members map[string]json.RawMessage
	if err := json.Unmarshal(raw, &members); err != nil {
		return nil, false
	}
	return members, true
}

// jsonObjectHasKey reports whether raw is a JSON object carrying key.
func jsonObjectHasKey(raw json.RawMessage, key string) bool {
	members, ok := jsonObjectMembers(raw)
	if !ok {
		return false
	}
	_, ok = members[key]
	return ok
}

// mergedCallbacks renders the two Go fields as the single `callbacks` object the
// specification defines, or nil when both are empty.
func mergedCallbacks(callbacks map[string]*Callback, refs map[string]*Reference) (map[string]any, error) {
	if len(callbacks) == 0 && len(refs) == 0 {
		return nil, nil
	}
	if err := checkCallbackNameConflicts(callbacks, refs); err != nil {
		return nil, err
	}
	merged := make(map[string]any, len(callbacks)+len(refs))
	for name, callback := range callbacks {
		merged[name] = callback
	}
	for name, ref := range refs {
		merged[name] = ref
	}
	return merged, nil
}

// checkCallbackNameConflicts rejects a name held by both maps. Decoding cannot
// produce one, since each entry is classified once; a value assembled in Go can,
// and serializing it would have to pick a form, which is a choice no caller
// asked for.
func checkCallbackNameConflicts(callbacks map[string]*Callback, refs map[string]*Reference) error {
	for _, name := range slices.Sorted(maps.Keys(refs)) {
		if _, ok := callbacks[name]; ok {
			return fmt.Errorf("callback %q is present as both a Callback Object and a Reference Object: "+
				"a callbacks entry is one or the other", name)
		}
	}
	return nil
}
