package yamlutil

import "go.yaml.in/yaml/v4"

// Marshal writes in as yaml.Marshal does. It is the one place that writes YAML
// text, so that its tests hold what every caller writes to what is read back:
// every string held in a Go value, and every scalar node outside a flow
// collection that asks for no style or for a block one.
//
// The library does not write every node readably. A comment can join or split
// the text beside it, and a single-quoted text that ends in a line break, in a
// flow mapping two or more levels deep in blocks, can be closed at the start of
// a line, where the reader refuses what follows it.
func Marshal(in any) ([]byte, error) { return yaml.Marshal(in) }

// EncodeNode returns the node that in is written as, read from the text Marshal
// writes for it, so that the node has the style and the line and column of that
// text.
func EncodeNode(in any) (*yaml.Node, error) {
	out, err := Marshal(in)
	if err != nil {
		return nil, err
	}
	var parsed parsedNode
	if err := yaml.Unmarshal(out, &parsed); err != nil {
		return nil, err
	}
	return writtenValue(parsed.Node, out)
}

// writtenValue returns the node of the one value that out, a text Marshal wrote,
// holds. parsed is what the library handed the method of a type that out was
// read into, and versions of the library differ in that. One hands over the
// document that holds the value. Another hands over the value itself, and calls
// no method for a null, so that parsed is nil: a null is then read into a node,
// which keeps the comment and the anchor a null node was written with.
func writtenValue(parsed *yaml.Node, out []byte) (*yaml.Node, error) {
	if parsed == nil {
		parsed = new(yaml.Node)
		if err := yaml.Unmarshal(out, parsed); err != nil {
			return nil, err
		}
	}
	if parsed.Kind == yaml.DocumentNode {
		return parsed.Content[0], nil
	}
	return parsed, nil
}

// parsedNode takes the node the library parsed as it is, where decoding into a
// yaml.Node allocates a decoder and copies it.
type parsedNode struct{ *yaml.Node }

func (p *parsedNode) UnmarshalYAML(node *yaml.Node) error {
	p.Node = node
	return nil
}
