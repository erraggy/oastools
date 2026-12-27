package yamlutil

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"regexp"
	"unicode/utf8"

	"go.yaml.in/yaml/v4"
)

// maxTagLength is the longest tag a document may hold, and the longest prefix a
// %TAG directive may declare. The library writes the prefix into each node that
// uses it. At this length a list of tagged values costs it no more than a list
// of plain ones that is as long to write.
const maxTagLength = 256

// maxTagDirectives is how many %TAG directives a document may begin with. The
// library compares each with those before it, and each tag with all of them.
const maxTagDirectives = 64

// tagDirectiveLine finds a line that is a %TAG directive if it is written above
// the document. It knows the line breaks the library reads. A byte order mark
// may be written before the first line, but nothing else before the "%".
var tagDirectiveLine = regexp.MustCompile(`(?:\A\x{FEFF}?|[\r\n\x{85}\x{2028}\x{2029}])%TAG`)

// ReadNode reads the first document in data into root, as yaml.Unmarshal does,
// and leaves root as it is when there is none. It is the way to a node tree for
// text from outside the process, since it refuses what costs the library far
// more than the size of the text, each with an error that quotes none of it:
//
//   - a %TAG directive with a prefix of more than maxTagLength bytes, and more
//     than maxTagDirectives of them, before the library builds a node;
//   - a list or an object used as a key, or an alias of one. The library prints
//     the key, with every alias in it written out, to say that it is no key;
//   - a tag of more than maxTagLength bytes. The library puts it into the error
//     for each alias of its value that does not fit the type it is read into.
//
// The tree may still hold a key more than once, which UniqueKeys refuses.
func ReadNode(data []byte, root *yaml.Node) error {
	if err := checkTagDirectives(data); err != nil {
		return err
	}
	if err := yaml.Unmarshal(data, root); err != nil {
		return err
	}
	return checkNodes(root)
}

// checkTagDirectives refuses the %TAG directives above the first document when
// they are too many or declare too long a prefix. Text the library cannot read
// is no error here, since the library reports it when it reads the document.
//
// The library itself says what the directives are: asked for stream nodes, it
// returns one holding them before it reads the document below. It is asked only
// about text that holds "%TAG", so other documents are searched and no more.
func checkTagDirectives(data []byte) error {
	data = decodedUTF16(data)
	if !bytes.Contains(data, []byte("%TAG")) {
		return nil
	}
	// The library is shown the text up to the first line too many. Where it
	// finds the document begun by then, that line is text and no directive. A
	// document that is one quoted text holding all those lines is refused too,
	// and no mapping can begin with such a text.
	lines := tagDirectiveLine.FindAllIndex(data, maxTagDirectives+1)
	tooMany := len(lines) > maxTagDirectives
	if tooMany {
		data = data[:lines[maxTagDirectives][0]]
	}
	loader, err := yaml.NewLoader(bytes.NewReader(data), yaml.WithStreamNodes())
	if err != nil {
		return err
	}
	var stream yaml.Node
	if err := loader.Load(&stream); err != nil {
		if tooMany {
			return fmt.Errorf("yaml: the document begins with more than %d %%TAG directives", maxTagDirectives)
		}
		return nil
	}
	for _, directive := range stream.TagDirectives {
		if len(directive.Prefix) > maxTagLength {
			return fmt.Errorf("yaml: a %%TAG directive declares a prefix of %d bytes, and a tag may have at most %d",
				len(directive.Prefix), maxTagLength)
		}
	}
	return nil
}

// decodedUTF16 returns data that begins with a UTF-16 byte order mark, which is
// how the library knows UTF-16, as UTF-8 to look for directives in, and other
// data as it is. Half of a surrogate pair becomes U+FFFD, since no directive or
// line break holds one, and an odd byte at the end is left out.
func decodedUTF16(data []byte) []byte {
	var order binary.ByteOrder
	switch {
	case bytes.HasPrefix(data, []byte{0xFF, 0xFE}):
		order = binary.LittleEndian
	case bytes.HasPrefix(data, []byte{0xFE, 0xFF}):
		order = binary.BigEndian
	default:
		return data
	}
	decoded := make([]byte, 0, len(data)/2)
	for data = data[2:]; len(data) >= 2; data = data[2:] {
		decoded = utf8.AppendRune(decoded, rune(order.Uint16(data)))
	}
	return decoded
}

// checkNodes refuses a key under n that is no scalar and a tag that is too long,
// naming the first it meets. An alias is not followed, as what it names is under
// the root as well.
func checkNodes(n *yaml.Node) error {
	if len(n.Tag) > maxTagLength {
		return fmt.Errorf("yaml: line %d, column %d: a tag is %d bytes long, and may have at most %d",
			n.Line, n.Column, len(n.Tag), maxTagLength)
	}
	if n.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(n.Content); i += 2 {
			key := n.Content[i]
			if key.Kind != yaml.ScalarNode && (key.Kind != yaml.AliasNode || key.Alias.Kind != yaml.ScalarNode) {
				return fmt.Errorf("yaml: line %d, column %d: a list or an object is used as a key, and a key must be a scalar",
					key.Line, key.Column)
			}
		}
	}
	for _, c := range n.Content {
		if err := checkNodes(c); err != nil {
			return err
		}
	}
	return nil
}
