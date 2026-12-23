// yaml_nodes.go holds helpers for reading a decoded YAML tree directly, used by
// the types whose shape the struct tags cannot express on their own:
//
//   - a schema-or-bool field, which has to be promoted after decoding
//   - a `callbacks` entry, which has to be classified before decoding
//   - a list or map written empty on purpose, which `omitempty` would drop
//
// The first two need the node the decoder saw rather than the value it produced,
// which is what childValueNode and unwrapYAMLNode return. The third builds on the
// node an encoder produced, through yamlFieldOrder and insertYAMLKey.

package parser

import (
	"reflect"
	"strings"
	"sync"

	"github.com/erraggy/oastools/internal/yamlutil"
	"go.yaml.in/yaml/v4"
)

// childValueNode returns the value node stored under key in a mapping node, or
// nil when the mapping has no such key.
func childValueNode(node *yaml.Node, key string) *yaml.Node {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			return node.Content[i+1]
		}
	}
	return nil
}

// unwrapYAMLNode strips the wrappers that stand between a node and the mapping
// or scalar it represents: a DocumentNode when the value is the root of the
// decoded document (yaml.Unmarshal hands an Unmarshaler the document node rather
// than its content), and an AliasNode when the value was written as `*anchor`.
// Returns nil when no node is left to unwrap.
func unwrapYAMLNode(node *yaml.Node) *yaml.Node {
	for node != nil {
		switch node.Kind {
		case yaml.DocumentNode:
			if len(node.Content) != 1 {
				return node
			}
			node = node.Content[0]
		case yaml.AliasNode:
			node = node.Alias
		default:
			return node
		}
	}
	return nil
}

// yamlFieldOrder returns a function reporting the position of each yaml key T's
// struct tags name, in declaration order. The reflection runs once per type, on
// the first call. Fields without a key of their own (`-` and `,inline`) are left
// out.
func yamlFieldOrder[T any]() func() map[string]int {
	return sync.OnceValue(func() map[string]int {
		typ := reflect.TypeFor[T]()
		order := make(map[string]int, typ.NumField())
		for i := range typ.NumField() {
			name, _, _ := strings.Cut(typ.Field(i).Tag.Get("yaml"), ",")
			if name == "" || name == "-" {
				continue
			}
			order[name] = i
		}
		return order
	})
}

// insertYAMLKey inserts key with value into a mapping node at the place the
// struct field order gives it: before the first key that comes later in order.
// A key the order does not name, such as a specification extension from an
// inline map, comes after every named one, which is where the encoder writes
// those.
func insertYAMLKey(mapping *yaml.Node, order map[string]int, key string, value *yaml.Node) {
	rank := order[key]
	at := len(mapping.Content)
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if other, named := order[mapping.Content[i].Value]; !named || other > rank {
			at = i
			break
		}
	}
	keyNode := &yaml.Node{Kind: yaml.ScalarNode, Tag: yamlTagStr, Value: key}
	mapping.Content = append(mapping.Content, nil, nil)
	copy(mapping.Content[at+2:], mapping.Content[at:])
	mapping.Content[at], mapping.Content[at+1] = keyNode, value
}

// yamlEncodedMapping returns the mapping node a MarshalYAML result encodes to,
// encoding it when it is not a node already.
func yamlEncodedMapping(out any) (*yaml.Node, error) {
	if node, ok := out.(*yaml.Node); ok {
		return node, nil
	}
	node, err := yamlutil.EncodeNode(out)
	if err != nil {
		return nil, err
	}
	// A value with nothing to write encodes as a flow mapping, `{}`. It is
	// about to gain a key, and is written in block style like its siblings.
	node.Style &^= yaml.FlowStyle
	return node, nil
}

// emptyYAMLSequence is a node written as `[]`.
func emptyYAMLSequence() *yaml.Node {
	return &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
}

// emptyYAMLMapping is a node written as `{}`.
func emptyYAMLMapping() *yaml.Node {
	return &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
}
