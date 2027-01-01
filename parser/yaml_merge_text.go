package parser

import (
	"math"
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
// No value is built a second time, which would count twice against the library's
// limit on aliases. Asking for the node counts once, so Server and Response, which
// need it for nothing else, ask only where text can be missing. A key that is not
// plain text is read again, to know what it was built as. What is gone through is what was built, never a node alone:
// a merge can leave out a large value at each of thousands of places, and going
// through it there costs far more than the decode did.

// yamlAnyFields are the fields of a parser type that hold values of any type: an
// `any`, a list of them or a map of them.
type yamlAnyFields struct {
	count int             // how many fields the type has
	byKey map[string]int  // the index of each such field that has a key
	typed map[string]bool // the keys of the other fields
	extra int             // the index of the inline map, or -1
}

// yamlAnyFieldsOf returns a function giving the yamlAnyFields of T. The excepted
// fields are ones T's own method reads, and count as typed.
func yamlAnyFieldsOf[T any](except ...string) func() *yamlAnyFields {
	return sync.OnceValue(func() *yamlAnyFields {
		t := reflect.TypeFor[T]()
		f := &yamlAnyFields{byKey: make(map[string]int), typed: make(map[string]bool), count: t.NumField(), extra: -1}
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
	if node == nil || node.Kind != yaml.MappingNode || !yamlMayLackText(node, f.typed) {
		return
	}
	entries, ok := yamlEntriesOf[string](node)
	if !ok {
		return
	}
	// A key a caller lets be written twice leaves no telling which value was
	// built last.
	seen, extras := make([]bool, f.count), 0
	for _, entry := range entries {
		i, ok := f.byKey[entry.key]
		switch {
		case ok && seen[i]:
			return
		case ok:
			seen[i] = true
		case !f.typed[entry.key]:
			extras++
		}
	}
	target := reflect.ValueOf(out).Elem()
	var extra map[string]any
	if f.extra >= 0 {
		// The library keeps a key here also where it builds nothing for its
		// value, so other keys mean it read the mapping another way, such as with
		// merges turned off.
		inline := target.Field(f.extra)
		if inline.Len() != extras {
			return
		}
		extra, _ = inline.Interface().(map[string]any)
		for _, entry := range entries {
			if _, ok := f.byKey[entry.key]; ok || f.typed[entry.key] {
				continue
			}
			_, held := extra[entry.key]
			if extra == nil { // a map of nodes, as yamlWrittenDefault has
				held = inline.MapIndex(reflect.ValueOf(entry.key)).IsValid()
			}
			if !held {
				return
			}
		}
	}
	nulls := sync.OnceValue(func() map[string]bool { return yamlMergedNulls(node) })
	restored := func(entry yamlEntry[string], built any) any {
		value := yamlWithMergeText(entry.value, built)
		if built == nil && value != nil && nulls()[entry.key] {
			return nil
		}
		return value
	}
	for _, entry := range entries {
		if i, ok := f.byKey[entry.key]; ok {
			field := target.Field(i)
			if field.Kind() != reflect.Interface && field.IsNil() {
				continue // a list of nothing but `<<` is built empty, so this one was not
			}
			if value := restored(entry, field.Interface()); value != nil {
				field.Set(reflect.ValueOf(value))
			}
		} else if built, ok := extra[entry.key]; ok {
			extra[entry.key] = restored(entry, built)
		}
	}
}

// yamlMergedNulls returns the keys that have a null in a mapping merged into
// mapping. Where one is unset, the library may have built that null, by rules for
// merges the caller gave, and not left out a `<<`.
func yamlMergedNulls(mapping *yaml.Node) map[string]bool {
	source, _ := yamlMergedInto(mapping)
	if source == nil {
		return nil
	}
	nulls := make(map[string]bool)
	yamlEachMerged(source, 1, func(own *yaml.Node) bool {
		entries, ok := yamlOwnEntries[string](nil, own)
		for _, entry := range entries {
			value := entry.value
			if yamlIsMergeMark(value) {
				continue
			}
			value = yamlAliased(value)
			if (value.Kind == yaml.ScalarNode || value.Tag != "" || value.IsZero()) && yamlIsNull(value) {
				nulls[entry.key] = true
			}
		}
		return ok
	})
	return nulls
}

// yamlEntry is an entry of a mapping, its key as the library reads it.
type yamlEntry[K comparable] struct {
	key   K
	value *yaml.Node
}

// yamlEntriesOf returns the entries of mapping, with what is merged into it, by
// the library's default rules. ok is false where that cannot be told from the
// nodes. A key written twice in a mapping with no merge key is returned twice.
func yamlEntriesOf[K comparable](mapping *yaml.Node) (entries []yamlEntry[K], ok bool) {
	source, ok := yamlMergedInto(mapping)
	if !ok {
		return nil, false
	}
	if source == nil {
		return yamlOwnEntries(make([]yamlEntry[K], 0, len(mapping.Content)/2), mapping)
	}
	// What is written in the mapping comes first, then each source in turn, and
	// the first to have a key keeps it. With merges turned off the merge key is a
	// key like any other, which a caller sees as one more than the entries here,
	// unless one of them is called that too or is written twice.
	held := make(map[K]bool)
	add := func(own *yaml.Node) bool {
		found, ok := yamlOwnEntries[K](nil, own)
		first := len(entries)
		for _, entry := range found {
			if !held[entry.key] {
				entries = append(entries, entry)
			}
		}
		for _, entry := range entries[first:] {
			if held[entry.key] || any(entry.key) == "<<" {
				return false
			}
			held[entry.key] = true
		}
		return ok
	}
	if !add(mapping) || !yamlEachMerged(source, 1, add) {
		return nil, false
	}
	return entries, true
}

// yamlEachMerged calls visit for each mapping that source, the value of a merge
// key, brings in, in the order in which they give way, until visit returns false.
// It reports whether it went through them all. The library has followed the same
// merges, and refused one that holds itself; depth only bounds the stack.
func yamlEachMerged(source *yaml.Node, depth int, visit func(*yaml.Node) bool) bool {
	if source.Kind == yaml.SequenceNode {
		for _, entry := range source.Content {
			if !yamlEachMerged(entry, depth, visit) {
				return false
			}
		}
		return true
	}
	source = yamlAliased(source)
	if source.Kind != yaml.MappingNode || depth > yamlMaxNesting || !visit(source) {
		return false
	}
	next, ok := yamlMergedInto(source)
	return ok && (next == nil || yamlEachMerged(next, depth+1, visit))
}

// yamlMergedInto returns the value of the merge key written in mapping, or nil.
// ok is false where there are two. The library takes that where the caller turned
// its check off, or where a tag and not its text makes one a merge key, and goes
// by the last or by all of them, as another option says, which the nodes do not
// show. One it never looks at may hold itself.
func yamlMergedInto(mapping *yaml.Node) (source *yaml.Node, ok bool) {
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if key := mapping.Content[i]; key.Kind == yaml.ScalarNode && yamlIsMergeMark(key) {
			if source != nil {
				return nil, false
			}
			source = mapping.Content[i+1]
		}
	}
	return source, true
}

// yamlOwnEntries appends the entries written in mapping itself to entries. It
// leaves out the keys the library does: a null one where keys are read as text,
// and an alias of a `<<` where they are read as any value.
func yamlOwnEntries[K comparable](entries []yamlEntry[K], mapping *yaml.Node) ([]yamlEntry[K], bool) {
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		key := mapping.Content[i]
		if key.Kind == yaml.ScalarNode && yamlIsMergeMark(key) {
			continue
		}
		key = yamlAliased(key)
		if key.Kind != yaml.ScalarNode {
			return nil, false
		}
		entry := yamlEntry[K]{value: mapping.Content[i+1]}
		switch as := any(&entry.key).(type) {
		case *string:
			if yamlIsNull(key) {
				continue
			}
			*as = key.Value
			if key.ShortTag() == yamlTagBinary && key.Decode(as) != nil {
				return nil, false
			}
		case *any:
			if yamlIsMergeMark(key) {
				continue
			}
			if key.Tag == yamlTagStr {
				*as = key.Value
			} else if key.Decode(as) != nil {
				return nil, false
			}
		}
		entries = append(entries, entry)
	}
	return entries, true
}

// yamlIsNull reports whether the library reads key, a scalar, as a null. A node
// built in Go may have no tag, and then only its value says so, or may have
// nothing set at all, which is a null too.
func yamlIsNull(key *yaml.Node) bool {
	if key.Tag != "" || key.IsZero() {
		return key.ShortTag() == yamlTagNull
	}
	var value any
	return key.Decode(&value) == nil && value == nil
}

// yamlMayLackText reports whether mapping, or one merged into it, has a value
// that is a `<<`, a list or an object under a key that is not in except: the
// only values that can lack text.
func yamlMayLackText(mapping *yaml.Node, except map[string]bool) bool {
	may := false
	look := func(own *yaml.Node) bool {
		for i := 0; i+1 < len(own.Content); i += 2 {
			key, value := own.Content[i], own.Content[i+1]
			if key.Kind == yaml.ScalarNode && yamlIsMergeMark(key) {
				continue
			}
			key = yamlAliased(key)
			value = yamlAliased(value)
			if (value.Kind != yaml.ScalarNode || yamlIsMergeMark(value)) && !except[key.Value] {
				may = true
				return false
			}
		}
		return true
	}
	if source, _ := yamlMergedInto(mapping); look(mapping) && source != nil {
		yamlEachMerged(source, 1, look)
	}
	return may
}

// yamlAliased returns what node stands for: what it is an alias of, or what it
// holds where it is a document. Text has no alias of an alias and no document in
// a value, and a tree built in Go may have both. Where such a chain leads back to
// itself, which the library refuses in what it reads, a node in it is returned.
func yamlAliased(node *yaml.Node) *yaml.Node {
	next := func(node *yaml.Node) *yaml.Node {
		switch {
		case node.Kind == yaml.AliasNode:
			return node.Alias
		case node.Kind == yaml.DocumentNode && len(node.Content) == 1:
			return node.Content[0]
		}
		return nil
	}
	behind := node // goes half as fast, so a loop catches up with it
	for step := 1; ; step++ {
		further := next(node)
		if further == nil {
			return node
		}
		node = further
		if step%2 == 0 {
			behind = next(behind)
		}
		if node == behind {
			return node
		}
	}
}

// yamlMayLackExtension reports whether an extension can lack text: one that was
// left unset, a list or an object.
func yamlMayLackExtension(extra map[string]any) bool {
	for _, built := range extra {
		switch built.(type) {
		case nil, []any, map[string]any, map[any]any:
			return true
		}
	}
	return false
}

// yamlIsMergeMark reports whether node, or what it is an alias of, is a scalar
// the library takes for a merge key.
func yamlIsMergeMark(node *yaml.Node) bool {
	node = yamlAliased(node)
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
	node = yamlAliased(node)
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
// a key whose value the library built nothing for. Where the nodes do not account
// for what was built, entry for entry, the object is left as it is: a key may be
// written twice, or the caller may have given the library other rules for merges.
// A list or an object under a key that a merge has too is taken for the one the
// default rules keep, since a method is not told which rules the caller gave.
func yamlObjectWithMergeText[K comparable](node *yaml.Node, built map[K]any) {
	if built == nil || node.Kind != yaml.MappingNode || !yamlMayLackText(node, nil) {
		return
	}
	entries, ok := yamlEntriesOf[K](node)
	if !ok {
		return
	}
	lacking := 0
	for _, entry := range entries {
		if number, ok := any(entry.key).(float64); ok && math.IsNaN(number) {
			return // such a key is never found, whether it was built or not
		}
		lacks := yamlIsMergeMark(entry.value)
		if _, ok := built[entry.key]; ok == lacks {
			return
		}
		if lacks {
			lacking++
		}
	}
	if len(built)+lacking != len(entries) {
		return
	}
	for _, entry := range entries {
		built[entry.key] = yamlWithMergeText(entry.value, built[entry.key])
	}
}
