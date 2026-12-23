// ref_entries.go reads and copies a document one entry at a time, an entry being
// one component, definition, path item or webhook. A deep $ref names something
// inside an entry and is written inside one, so following a few of them costs
// what those entries cost rather than what the whole document does (#707).

package converter

import (
	"encoding/json"
	"maps"
	"reflect"
	"slices"

	"github.com/erraggy/oastools/internal/yamlutil"
	"github.com/erraggy/oastools/parser"
	"go.yaml.in/yaml/v4"
)

// The names of the maps OAS 2.0 and OAS 3.x components share.
const (
	mapParameters = "parameters"
	mapResponses  = "responses"
)

// oas3ComponentMaps names the maps of an OAS 3.x components object, each of
// whose entries is an entry.
var oas3ComponentMaps = []string{
	"schemas", mapResponses, mapParameters, "examples", "requestBodies", "headers",
	"securitySchemes", "links", "callbacks", "pathItems", "mediaTypes",
}

// docEntry is one entry of a document: the map of the document, or of its
// components, holding it (field, under components when component is set), and
// its key there.
type docEntry struct {
	component bool
	field     string
	name      string
}

// entryOf returns the entry of doc a pointer's tokens lead into, and how many of
// the tokens name it. It reports false for a pointer that leads anywhere else,
// such as into info.
func entryOf(doc any, tokens []string) (docEntry, int, bool) {
	switch doc.(type) {
	case *parser.OAS2Document:
		if len(tokens) >= 2 {
			switch tokens[0] {
			case "definitions", mapParameters, mapResponses, "securityDefinitions", "paths":
				return docEntry{field: tokens[0], name: tokens[1]}, 2, true
			}
		}
	case *parser.OAS3Document:
		if len(tokens) >= 2 && (tokens[0] == "paths" || tokens[0] == "webhooks") {
			return docEntry{field: tokens[0], name: tokens[1]}, 2, true
		}
		if len(tokens) >= 3 && tokens[0] == "components" && slices.Contains(oas3ComponentMaps, tokens[1]) {
			return docEntry{component: true, field: tokens[1], name: tokens[2]}, 3, true
		}
	}
	return docEntry{}, 0, false
}

// docReader finds values in a document as JSON writes it, decoding only the
// entries asked about. A pointer into no entry decodes the whole document.
// Each entry is written alone, so whether YAML stands in for JSON (see
// [decodedValue]) is decided for that entry and not for the document.
type docReader struct {
	doc     any
	entries map[docEntry]decodedEntry
	whole   any
	read    bool
}

// decodedEntry is an entry as JSON writes it, and whether the document writes it.
type decodedEntry struct {
	value   any
	present bool
}

func newDocReader(doc any) *docReader {
	return &docReader{doc: doc}
}

// has reports whether tokens lead to a value, null included.
func (r *docReader) has(tokens []string) bool {
	_, found := r.find(tokens)
	return found
}

// at returns what tokens lead to, or nil.
func (r *docReader) at(tokens []string) any {
	value, _ := r.find(tokens)
	return value
}

func (r *docReader) find(tokens []string) (any, bool) {
	if entry, n, ok := entryOf(r.doc, tokens); ok {
		if decoded, ok := r.entry(entry); ok {
			if !decoded.present {
				return nil, false
			}
			return findValue(decoded.value, tokens[n:])
		}
	}
	if !r.read {
		r.whole = decodedValue(r.doc)
		r.read = true
	}
	return findValue(r.whole, tokens)
}

// entry returns an entry as JSON writes it, and false where the entry alone
// cannot say (see [entryMap]).
func (r *docReader) entry(entry docEntry) (decodedEntry, bool) {
	if decoded, ok := r.entries[entry]; ok {
		return decoded, true
	}
	value, present, ok := entryValue(r.doc, entry)
	if !ok {
		return decodedEntry{}, false
	}
	decoded := decodedEntry{present: present}
	if present {
		decoded.value = decodedValue(value)
	}
	if r.entries == nil {
		r.entries = make(map[docEntry]decodedEntry)
	}
	r.entries[entry] = decoded
	return decoded, true
}

// entryValue returns the object an entry of doc holds and whether doc holds it.
// It reports false where the entry alone cannot say what JSON writes.
func entryValue(doc any, entry docEntry) (value any, present, ok bool) {
	m, ok := entryMap(doc, entry)
	if !ok {
		return nil, false, false
	}
	held := reflect.ValueOf(m)
	if !held.IsValid() {
		return nil, false, true
	}
	found := held.MapIndex(reflect.ValueOf(entry.name))
	if !found.IsValid() {
		return nil, false, true
	}
	return found.Interface(), true, true
}

// entryMap returns the map holding an entry [entryOf] named, nil when its
// components are absent. It reports false for a map an extension of the same
// name replaces in the output, and for callbacks, which JSON writes from two
// maps.
func entryMap(doc any, entry docEntry) (any, bool) {
	if doc, oas2 := doc.(*parser.OAS2Document); oas2 {
		if _, replaced := doc.Extra[entry.field]; replaced {
			return nil, false
		}
		switch entry.field {
		case "definitions":
			return doc.Definitions, true
		case mapParameters:
			return doc.Parameters, true
		case mapResponses:
			return doc.Responses, true
		case "securityDefinitions":
			return doc.SecurityDefinitions, true
		default:
			return doc.Paths, true
		}
	}
	d := doc.(*parser.OAS3Document)
	if !entry.component {
		if _, replaced := d.Extra[entry.field]; replaced {
			return nil, false
		}
		if entry.field == "webhooks" {
			return d.Webhooks, true
		}
		return d.Paths, true
	}
	_, replaced := d.Extra["components"]
	c := d.Components
	if c != nil {
		_, shadowed := c.Extra[entry.field]
		replaced = replaced || shadowed
	}
	if replaced || entry.field == "callbacks" {
		return nil, false
	}
	if c == nil {
		return nil, true
	}
	switch entry.field {
	case "schemas":
		return c.Schemas, true
	case mapResponses:
		return c.Responses, true
	case mapParameters:
		return c.Parameters, true
	case "examples":
		return c.Examples, true
	case "requestBodies":
		return c.RequestBodies, true
	case "headers":
		return c.Headers, true
	case "securitySchemes":
		return c.SecuritySchemes, true
	case "links":
		return c.Links, true
	case "pathItems":
		return c.PathItems, true
	default:
		return c.MediaTypes, true
	}
}

// decodedValue returns v as written out and decoded again, or nil when it
// cannot be written. JSON cannot hold every value YAML can, such as NaN, so YAML
// is tried where JSON fails.
func decodedValue(v any) any {
	var root any
	if data, err := json.Marshal(v); err == nil {
		_ = json.Unmarshal(data, &root)
	} else if data, err := yamlutil.Marshal(v); err == nil {
		_ = yaml.Unmarshal(data, &root)
	}
	return root
}

// fieldsOf groups entries by the map holding them.
func fieldsOf(entries map[docEntry]bool) map[docEntry][]string {
	byField := make(map[docEntry][]string)
	for entry := range entries {
		field := docEntry{component: entry.component, field: entry.field}
		byField[field] = append(byField[field], entry.name)
	}
	return byField
}

// copyOAS2Entries returns doc with each of entries deep copied and every other
// entry shared, so that writing to the copies writes nothing to doc. Each map
// holding a copy is a copy too. entries are as [entryOf] names them.
func copyOAS2Entries(doc *parser.OAS2Document, entries map[docEntry]bool) *parser.OAS2Document {
	out := *doc
	for field, names := range fieldsOf(entries) {
		switch field.field {
		case "definitions":
			out.Definitions = withCopies(out.Definitions, names)
		case mapParameters:
			out.Parameters = withCopies(out.Parameters, names)
		case mapResponses:
			out.Responses = withCopies(out.Responses, names)
		case "securityDefinitions":
			out.SecurityDefinitions = withCopies(out.SecurityDefinitions, names)
		case "paths":
			out.Paths = withCopies(out.Paths, names)
		}
	}
	return &out
}

// copyOAS3Entries is copyOAS2Entries for an OAS 3.x document.
func copyOAS3Entries(doc *parser.OAS3Document, entries map[docEntry]bool) *parser.OAS3Document {
	out := *doc
	if doc.Components != nil {
		c := *doc.Components
		out.Components = &c
	}
	c := out.Components
	for field, names := range fieldsOf(entries) {
		switch {
		case field.field == "paths" && !field.component:
			out.Paths = withCopies(out.Paths, names)
		case field.field == "webhooks" && !field.component:
			out.Webhooks = withCopies(out.Webhooks, names)
		case c == nil:
		case field.field == "schemas":
			c.Schemas = withCopies(c.Schemas, names)
		case field.field == mapResponses:
			c.Responses = withCopies(c.Responses, names)
		case field.field == mapParameters:
			c.Parameters = withCopies(c.Parameters, names)
		case field.field == "examples":
			c.Examples = withCopies(c.Examples, names)
		case field.field == "requestBodies":
			c.RequestBodies = withCopies(c.RequestBodies, names)
		case field.field == "headers":
			c.Headers = withCopies(c.Headers, names)
		case field.field == "securitySchemes":
			c.SecuritySchemes = withCopies(c.SecuritySchemes, names)
		case field.field == "links":
			c.Links = withCopies(c.Links, names)
		case field.field == "pathItems":
			c.PathItems = withCopies(c.PathItems, names)
		case field.field == "mediaTypes":
			c.MediaTypes = withCopies(c.MediaTypes, names)
		case field.field == "callbacks":
			c.Callbacks = withCallbackCopies(c.Callbacks, names)
			c.CallbackRefs = withCopies(c.CallbackRefs, names)
		}
	}
	return &out
}

// withCopies returns m with each of names it holds deep copied, in a copy of m
// when it holds any of them.
func withCopies[M ~map[string]V, V interface{ DeepCopy() V }](m M, names []string) M {
	var out M
	for _, name := range names {
		v, ok := m[name]
		if !ok {
			continue
		}
		if out == nil {
			out = maps.Clone(m)
		}
		out[name] = v.DeepCopy()
	}
	if out == nil {
		return m
	}
	return out
}

// withCallbackCopies is withCopies for callbacks, which have no DeepCopy of their
// own: each is copied as the only callback of a components object.
func withCallbackCopies(m map[string]*parser.Callback, names []string) map[string]*parser.Callback {
	var out map[string]*parser.Callback
	for _, name := range names {
		callback, ok := m[name]
		if !ok {
			continue
		}
		if out == nil {
			out = maps.Clone(m)
		}
		one := &parser.Components{Callbacks: map[string]*parser.Callback{name: callback}}
		out[name] = one.DeepCopy().Callbacks[name]
	}
	if out == nil {
		return m
	}
	return out
}
