// Package yamlutil reads YAML that comes from outside the process, and writes
// YAML that is read back as it was.
//
// Marshal and EncodeNode correct the block scalars the YAML library writes with
// an indentation that a reader mistakes.
//
// ReadNode reads text into a node tree, and refuses the documents that cost the
// library memory by the product of two of their parts: a list used as a key, a
// long tag prefix and a long tag.
//
// The YAML library compares every pair of keys in a mapping and builds an error
// for each pair that matches, so the cost of a mapping grows with the square of
// its keys, in time when they differ and in memory too when they repeat.
// UniqueKeys refuses a repeat first, at a cost that grows with the document, and
// DecodeTextKeys builds a generic map with the library's own check switched off,
// for a tree in which UniqueKeys is the whole of that check.
package yamlutil

import (
	"fmt"
	"strings"

	"go.yaml.in/yaml/v4"
)

// strTag is the YAML tag of a string scalar.
const strTag = "!!str"

// maxReportedKeys is how many repeated keys an error names before it stops
// looking.
const maxReportedKeys = 10

// maxKeyText is how much of a repeated key's text an error holds.
const maxKeyText = 64

// smallMapping is the number of keys up to which a mapping is checked by
// comparing its keys with each other, which allocates nothing.
const smallMapping = 16

// DuplicateKeyError reports the keys a mapping holds more than once.
type DuplicateKeyError struct {
	// Keys holds the first repeated keys found, in document order.
	Keys []DuplicateKey
	// More is set when a repeat was found after the last of Keys, at which the
	// search stopped.
	More bool
}

// DuplicateKey is one key written a second time in its mapping.
type DuplicateKey struct {
	Key         string
	Line, First int
}

func (e *DuplicateKeyError) Error() string {
	var b strings.Builder
	b.WriteString("yaml: a mapping holds a key more than once:")
	for _, k := range e.Keys {
		fmt.Fprintf(&b, "\n  line %d: mapping key %q already defined at line %d", k.Line, k.Key, k.First)
	}
	if e.More {
		b.WriteString("\n  (no further keys were checked)")
	}
	return b.String()
}

// Unmarshal decodes data into out as yaml.Unmarshal does, after refusing what
// ReadNode refuses and a document in which a mapping holds a key more than once.
// It refuses a repeat anywhere in the document, including under a key that out
// has no field for, which the library never looks at, and a key written as an
// alias of a scalar another key spells, which the library reads as a second
// value for that key.
// A yaml.Unmarshaler receives the document's content node where yaml.Unmarshal
// hands it the document node.
//
// The library's own check still runs, since it is also what refuses two keys
// that name one struct field or decode to one value, so the time for a mapping
// whose keys all differ still grows with the square of their number.
func Unmarshal(data []byte, out any) error {
	var root yaml.Node
	if err := ReadNode(data, &root); err != nil {
		return err
	}
	if root.Kind == 0 {
		return nil // an empty document
	}
	if err := UniqueKeys(&root); err != nil {
		return err
	}
	return root.Decode(out)
}

// DecodeTextKeys builds out from root as root.Decode does, without the
// library's comparison of every pair of keys. It is for a tree that UniqueKeys
// has passed and in which every scalar key is tagged as a string, so that two
// keys become one map key only when their text is the same, which is what
// UniqueKeys compares. A tree with keys of other tags, or a struct to decode
// into, needs the library's check as well.
func DecodeTextKeys(root *yaml.Node, out *map[string]any) error {
	return root.Load(out, yaml.WithUniqueKeys(false))
}

// TextKey returns the key to decode in place of key so that it is read as the
// text the document wrote, and whether key is null, which has no text and is
// returned as it is. Decoding a mapping as written turns the key `0x1F` into 31
// and `1.10` into 1.1, and gives a mapping with an unquoted `200:` key the type
// map[any]any.
//
// A scalar key that is not a string or a merge key is marked as a string: in
// place when nothing else can name the node, and on a copy when it has an anchor
// or is an alias, since an alias elsewhere may name that scalar as a value. The
// copy is placed where the key is written. A key that is no scalar is returned
// as it is.
func TextKey(key *yaml.Node) (text *yaml.Node, null bool) {
	// A string key, the common case, is answered here, in a form small enough
	// for the compiler to inline into the caller's loop.
	text = key
	if key.Tag != strTag {
		text, null = textKey(key)
	}
	return
}

func textKey(key *yaml.Node) (text *yaml.Node, null bool) {
	scalar := key
	if scalar.Kind == yaml.AliasNode && scalar.Alias != nil {
		scalar = scalar.Alias
	}
	if scalar.Kind != yaml.ScalarNode {
		return key, false
	}
	switch scalar.ShortTag() {
	case "!!null":
		return key, true
	case strTag, "!!merge":
		return key, false
	}
	if scalar.Anchor == "" {
		scalar.Tag = strTag
		return key, false
	}
	copied := *scalar
	copied.Tag, copied.Anchor = strTag, ""
	copied.Line, copied.Column = key.Line, key.Column
	return &copied, false
}

// UniqueKeys returns a *DuplicateKeyError when a mapping under root holds a key
// more than once, and nil otherwise. Two keys are the same by the library's own
// rule, that they are nodes of one kind with one value, and a key written as an
// alias of a scalar is that scalar.
func UniqueKeys(root *yaml.Node) error {
	var found DuplicateKeyError
	uniqueKeys(root, &found)
	if len(found.Keys) == 0 {
		return nil
	}
	// A copy, so that the common case of no repeat allocates nothing.
	err := found
	return &err
}

type keyID struct {
	kind  yaml.Kind
	value string
}

// identify returns what tells key apart from the other keys of its mapping.
func identify(key *yaml.Node) keyID {
	if key.Kind == yaml.AliasNode && key.Alias != nil && key.Alias.Kind == yaml.ScalarNode {
		key = key.Alias
	}
	return keyID{key.Kind, key.Value}
}

func uniqueKeys(n *yaml.Node, found *DuplicateKeyError) {
	if n.Kind == yaml.MappingNode {
		if len(n.Content) <= 2*smallMapping {
			for i := 2; i+1 < len(n.Content); i += 2 {
				id := identify(n.Content[i])
				for j := 0; j < i; j += 2 {
					if id == identify(n.Content[j]) {
						if !found.add(n.Content[i], n.Content[j]) {
							return
						}
						break
					}
				}
			}
		} else {
			first := make(map[keyID]*yaml.Node, len(n.Content)/2)
			for i := 0; i+1 < len(n.Content); i += 2 {
				key := n.Content[i]
				id := identify(key)
				if earlier, ok := first[id]; !ok {
					first[id] = key
				} else if !found.add(key, earlier) {
					return
				}
			}
		}
	}
	for _, c := range n.Content {
		if found.More {
			return
		}
		uniqueKeys(c, found)
	}
}

// add records key as a repeat of earlier and reports whether to go on looking.
func (e *DuplicateKeyError) add(key, earlier *yaml.Node) bool {
	if len(e.Keys) == maxReportedKeys {
		e.More = true
		return false
	}
	text := identify(key).value
	if len(text) > maxKeyText {
		text = strings.ToValidUTF8(text[:maxKeyText], "") + "..."
	}
	e.Keys = append(e.Keys, DuplicateKey{Key: text, Line: key.Line, First: earlier.Line})
	return true
}
