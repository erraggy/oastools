// Package yamlutil reads YAML that comes from outside the process.
//
// The YAML library compares every pair of keys in a mapping and builds an error
// for each pair that matches, so the cost of a mapping grows with the square of
// its keys, in time when they differ and in memory too when they repeat.
// UniqueKeys makes the same check at a cost that grows with the document, and
// Decode builds values from nodes it has checked with the library's own check
// switched off.
package yamlutil

import (
	"fmt"
	"strings"

	"go.yaml.in/yaml/v4"
)

// maxReportedKeys is how many repeated keys an error names before it stops
// looking.
const maxReportedKeys = 10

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

// Unmarshal decodes data into out as yaml.Unmarshal does, after refusing a
// document in which a mapping holds a key more than once. It refuses a repeat
// anywhere in the document, including under a key that out has no field for,
// which the library never looks at, and a key written as an alias of a scalar
// another key spells, which the library reads as a second value for that key.
// A yaml.Unmarshaler receives the document's content node where yaml.Unmarshal
// hands it the document node.
func Unmarshal(data []byte, out any) error {
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return err
	}
	if root.Kind == 0 {
		return nil // an empty document
	}
	if err := UniqueKeys(&root); err != nil {
		return err
	}
	return Decode(&root, out)
}

// Decode builds out from a node tree that UniqueKeys has passed, as root.Decode
// does but without the library's comparison of every pair of keys.
func Decode(root *yaml.Node, out any) error {
	return root.Load(out, yaml.WithUniqueKeys(false))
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
	e.Keys = append(e.Keys, DuplicateKey{Key: identify(key).value, Line: key.Line, First: earlier.Line})
	return true
}
