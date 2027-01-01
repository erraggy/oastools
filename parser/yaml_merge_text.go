package parser

import (
	"reflect"
	"strings"
	"sync"

	"go.yaml.in/yaml/v4"
)

// The YAML library tags a plain `<<` as a merge key wherever it stands, and
// builds nothing for one that is a value and goes into an `any`: `default: <<`
// is left unset and `enum: [<<, a]` is read as `[a]`, with no error. A parse
// gives such a value the tag of a string in the tree before it is decoded
// (yamlutil.ReadNode). An UnmarshalYAML method cannot: the nodes belong to the
// caller, who may be decoding them from several goroutines. So it puts the text
// back into what the library built, by the nodes the values were built from.
//
// Nothing is built a second time, which would count twice against the library's
// limit on aliases. What is gone through is what was built, never a node alone:
// a merge can leave out a large value at each of thousands of places, and going
// through it there costs far more than the decode did.

// yamlAnyFields are the fields of a parser type that hold values of any type: an
// `any`, a list of them or a map of them.
type yamlAnyFields struct {
	byKey map[string]int  // the index of each such field that has a key
	typed map[string]bool // the keys of the other fields
	extra int             // the index of the inline map, or -1
}

// yamlAnyFieldsOf returns a function giving the yamlAnyFields of T. The excepted
// fields are ones T's own method reads, and count as typed.
func yamlAnyFieldsOf[T any](except ...string) func() *yamlAnyFields {
	return sync.OnceValue(func() *yamlAnyFields {
		t := reflect.TypeFor[T]()
		f := &yamlAnyFields{byKey: make(map[string]int), typed: make(map[string]bool), extra: -1}
		for i := range t.NumField() {
			key, options, _ := strings.Cut(t.Field(i).Tag.Get("yaml"), ",")
			switch {
			case key == "-":
				// No field to the library, so the key `-` goes into the inline map.
			case options == "inline":
				f.extra = i
			case yamlHoldsAny(t.Field(i).Type):
				f.byKey[key] = i
			default:
				f.typed[key] = true
			}
		}
		for _, key := range except {
			if _, ok := f.byKey[key]; !ok {
				panic("parser: " + t.Name() + " has no field of any type for " + key)
			}
			delete(f.byKey, key)
			f.typed[key] = true
		}
		return f
	})
}

func yamlHoldsAny(t reflect.Type) bool {
	return t == reflect.TypeFor[any]() || t == reflect.TypeFor[[]any]() || t == reflect.TypeFor[map[string]any]()
}

// restoreMergeText puts each `<<` the library left out of the fields of out, a
// pointer to the type f is of, back into them. out was filled from node, and the
// library refused nothing in it.
func (f *yamlAnyFields) restoreMergeText(node *yaml.Node, out any) {
	if node == nil || node.Kind != yaml.MappingNode {
		return
	}
	if !yamlMayLackText(node, f.typed, 0) {
		return
	}
	target := reflect.ValueOf(out).Elem()
	yamlEachMergeTextEntry(node, func(key string, value *yaml.Node) {
		if i, ok := f.byKey[key]; ok {
			field := target.Field(i)
			if text := yamlWithMergeText(value, field.Interface()); text != nil {
				field.Set(reflect.ValueOf(text))
			}
			return
		}
		if f.extra >= 0 {
			extra := target.Field(f.extra).Interface().(map[string]any)
			if built, ok := extra[key]; ok {
				extra[key] = yamlWithMergeText(value, built)
			}
		}
	})
}

// yamlEachMergeTextEntry calls visit for each entry of mapping, merges applied,
// whose value is a `<<`, a list or an object, which are the ones that can lack
// text. K is the type the library read the keys as.
func yamlEachMergeTextEntry[K comparable](mapping *yaml.Node, visit func(key K, value *yaml.Node)) {
	// The usual mapping is gone through as it is written. Where a key is not
	// plain text, or a merge is to be applied, a decoder of its own says what
	// the entries are, by the library's default rules. It reads the keys alone,
	// so no alias in a value is expanded.
	if text, ok := any(visit).(func(string, *yaml.Node)); ok && yamlKeysAreText(mapping) {
		for i := 0; i+1 < len(mapping.Content); i += 2 {
			if value := mapping.Content[i+1]; yamlValueMayLackText(value) {
				text(mapping.Content[i].Value, value)
			}
		}
		return
	}
	var values map[K]yaml.Node
	if mapping.Decode(&values) != nil {
		return
	}
	for key, value := range values {
		if yamlValueMayLackText(&value) {
			visit(key, &value)
		}
	}
}

// yamlMayLackText reports whether mapping, or one merged into it, has an entry
// yamlEachMergeTextEntry may visit under a key that is not in except. It looks at no more than the library does to
// apply the merges, and that refused one that holds itself; depth only bounds
// the stack.
func yamlMayLackText(mapping *yaml.Node, except map[string]bool, depth int) bool {
	if mapping.Kind == yaml.AliasNode && mapping.Alias != nil {
		mapping = mapping.Alias
	}
	if mapping.Kind != yaml.MappingNode || depth > yamlMaxNesting {
		return false
	}
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		key, value := mapping.Content[i], mapping.Content[i+1]
		if key.Kind == yaml.AliasNode && key.Alias != nil {
			key = key.Alias // never a merge: the library merges at a key written out
		} else if yamlIsMergeMark(key) {
			if value.Kind != yaml.SequenceNode {
				if yamlMayLackText(value, except, depth+1) {
					return true
				}
				continue
			}
			for _, source := range value.Content {
				if yamlMayLackText(source, except, depth+1) {
					return true
				}
			}
			continue
		}
		if !except[key.Value] && yamlValueMayLackText(value) {
			return true
		}
	}
	return false
}

// yamlValueMayLackText reports whether value is a `<<`, a list or an object.
func yamlValueMayLackText(value *yaml.Node) bool {
	if value.Kind == yaml.AliasNode && value.Alias != nil {
		value = value.Alias
	}
	return value.Kind != yaml.ScalarNode || yamlIsMergeMark(value)
}

// yamlKeysAreText reports whether every key of mapping is text written out.
func yamlKeysAreText(mapping *yaml.Node) bool {
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if key := mapping.Content[i]; key.Kind != yaml.ScalarNode || key.ShortTag() != yamlTagStr {
			return false
		}
	}
	return true
}

// yamlIsMergeMark reports whether node, or what it is an alias of, is a scalar
// the library takes for a merge key.
func yamlIsMergeMark(node *yaml.Node) bool {
	if node.Kind == yaml.AliasNode && node.Alias != nil {
		node = node.Alias
	}
	if node.Kind != yaml.ScalarNode {
		return false
	}
	if node.Tag == "" {
		// A node built in Go, which the library resolves as it decodes it.
		const quoted = yaml.SingleQuotedStyle | yaml.DoubleQuotedStyle | yaml.LiteralStyle | yaml.FoldedStyle
		return node.Value == "<<" && node.Style&quoted == 0
	}
	return node.ShortTag() == yamlTagMerge
}

// yamlWithMergeText returns built, which the library built from node for an
// `any`, with the text of each `<<` it left out. Lists and objects are changed in
// place where they can be, since every use of an alias is built on its own.
func yamlWithMergeText(node *yaml.Node, built any) any {
	if node.Kind == yaml.AliasNode && node.Alias != nil {
		node = node.Alias
	}
	switch value := built.(type) {
	case []any:
		if node.Kind == yaml.SequenceNode {
			return yamlListWithMergeText(node, value)
		}
	case map[string]any:
		yamlObjectWithMergeText(node, value)
	case map[any]any:
		yamlObjectWithMergeText(node, value)
	case nil:
		if yamlIsMergeMark(node) {
			return node.Value
		}
	}
	return built
}

// yamlListWithMergeText is yamlWithMergeText for a list, which the library
// closes up over an entry it builds nothing for.
func yamlListWithMergeText(node *yaml.Node, built []any) []any {
	list := built
	if len(built) != len(node.Content) {
		marks := 0
		for _, entry := range node.Content {
			if yamlIsMergeMark(entry) {
				marks++
			}
		}
		if len(built)+marks != len(node.Content) {
			return built // not what the library leaves out, so there is no telling which entry is which
		}
		list = make([]any, len(node.Content))
		next := 0
		for i, entry := range node.Content {
			if !yamlIsMergeMark(entry) {
				list[i] = built[next]
				next++
			}
		}
	}
	for i, entry := range node.Content {
		list[i] = yamlWithMergeText(entry, list[i])
	}
	return list
}

// yamlObjectWithMergeText is yamlWithMergeText for an object, which does not have
// a key whose value the library built nothing for.
func yamlObjectWithMergeText[K comparable](node *yaml.Node, built map[K]any) {
	if yamlMayLackText(node, nil, 0) {
		yamlEachMergeTextEntry(node, func(key K, value *yaml.Node) {
			built[key] = yamlWithMergeText(value, built[key])
		})
	}
}
