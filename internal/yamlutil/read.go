package yamlutil

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"regexp"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v4"
)

// maxTagLength is the longest tag a document may hold, and the longest prefix a
// %TAG directive may declare. The library writes the prefix into each node that
// uses it. At this length a 2 MB list of tagged entries cost no more to read than
// the costliest list of plain ones that is as large: 219 MB for lines of "- !a"
// against 239 MB for lines of "-", and 1,148 MB for "!a ," against 1,988 MB for
// "a," in brackets on one line. At twice the length the first was 321 MB.
const maxTagLength = 128

// maxTagDirectives is how many %TAG directives a document may begin with. The
// library compares each with those before it, and each tag with all of them.
const maxTagDirectives = 64

// maxNumberLength is the longest number or date a document may hold where an
// alias can name it. The library reads its text again at each alias, so the cost
// is its length times their number: 63 KB cost 690 MB. At this length 1.8 MB of
// aliases cost 1.5 GB, within what the costliest list of that size costs. No
// float64 written in digits needs more than 350 to be read back as it was.
const maxNumberLength = 1024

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
//     for each alias of its value that does not fit the type it is read into;
//   - a number or a date of more than maxNumberLength bytes that an alias can
//     name, itself or as part of a list or an object. The library works out its
//     value again at each alias.
//
// The tree may still hold a key more than once, which UniqueKeys refuses.
//
// A `<<` that is no key is given the tag of a string in the tree, as is any other
// scalar tagged `!!merge` that is no key. The library tags a plain `<<` as a merge
// key wherever it stands, and some versions of it leave such a value, with the
// key that holds it, out of what they decode:
//
//	enum: [<<, a]
//	default: <<
//
// An alias of a merge key becomes a string scalar of its own for the same reason,
// as a value and as a key: the library merges only at a key written out.
//
// A date is given the tag of a string as well, whether it is written plain or
// tagged. OpenAPI allows a document the tags of the JSON schema ruleset, which has
// none for a date, and the library would make `2024-01-01` a time.Time that no
// longer has the text the document wrote.
func ReadNode(data []byte, root *yaml.Node) error {
	if err := checkTagDirectives(data); err != nil {
		return err
	}
	if err := yaml.Unmarshal(data, root); err != nil {
		return err
	}
	return checkNodes(root, false)
}

// checkTagDirectives refuses the %TAG directives above the first document when
// they are too many or declare too long a prefix. Text the library cannot read
// is no error here, since the library reports it when it reads the document.
//
// The library itself says what the directives are: asked for stream nodes, it
// returns one holding them before it reads the document below. It is given the
// bytes as they were written, since what it makes of a line can depend on how the
// text began (it drops the first character of a line while a second byte order
// mark is at the start of its buffer). It is asked only about text with a line
// that may be a directive: a document that has none is read as far as the end of
// its first line, which for one written on a single line is all of it.
//
// The cost is bounded by the length of the text: the library reads it here at
// most twice, once cut short and, where that cannot be read, once as it is, and
// ReadNode reads it a third time.
func checkTagDirectives(data []byte) error {
	text, order := decodedUTF16(data)
	if !bytes.Contains(text, []byte("%TAG")) {
		return nil
	}
	// The library compares each directive with those before it, so it is shown one
	// more than allowed, as the start of a document of its own. Where the document
	// begins above some of the lines found, those are text.
	lines := tagDirectiveLine.FindAllIndex(text, maxTagDirectives+2)
	if len(lines) == 0 {
		return nil
	}
	var stream *yaml.Node
	if len(lines) == maxTagDirectives+2 {
		stream = streamNode(documentBelow(data, text[:lines[maxTagDirectives+1][0]], order))
	}
	if stream == nil {
		// Also when the cut text cannot be read: the cut may be inside a quoted
		// text that begins the document, which may be below too many directives.
		stream = streamNode(bytes.NewReader(data))
	}
	directives := tagDirectives(stream)
	if len(directives) > maxTagDirectives {
		return fmt.Errorf("yaml: the document begins with more than %d %%TAG directives", maxTagDirectives)
	}
	for _, directive := range directives {
		if len(directive.Prefix) > maxTagLength {
			return fmt.Errorf("yaml: a %%TAG directive declares a prefix of %d bytes, and a tag may have at most %d",
				len(directive.Prefix), maxTagLength)
		}
	}
	return nil
}

// tagDirectives returns the %TAG directives the library read for stream, the
// node streamNode returned, or none where it read no stream: the library keeps
// them with what it knows of the stream, not on the node itself.
func tagDirectives(stream *yaml.Node) []yaml.TagDirective {
	if stream == nil || stream.Stream == nil {
		return nil
	}
	return stream.Stream.TagDirectives
}

// streamNode returns the node in which the library holds the directives above
// the first document in r, or nil when it cannot read as far as that document.
func streamNode(r io.Reader) *yaml.Node {
	loader, err := yaml.NewLoader(r, yaml.WithStreamNodes())
	if err != nil {
		return nil
	}
	var stream yaml.Node
	if loader.Load(&stream) != nil {
		return nil
	}
	return &stream
}

// documentBelow reads the part of data that decodedUTF16 returned as head, and
// below it a line that begins a document.
func documentBelow(data, head []byte, order binary.ByteOrder) io.Reader {
	const begin = "\n---\n"
	if order == nil {
		return io.MultiReader(bytes.NewReader(head), strings.NewReader(begin))
	}
	below := make([]byte, 2*len(begin))
	for i := range len(begin) {
		order.PutUint16(below[2*i:], uint16(begin[i]))
	}
	// Each two bytes after the byte order mark became one character of head.
	written := 2 + 2*utf8.RuneCount(head)
	return io.MultiReader(bytes.NewReader(data[:written]), bytes.NewReader(below))
}

// decodedUTF16 returns data that begins with a UTF-16 byte order mark, which is
// how the library knows UTF-16, as UTF-8 to look for directives in, and its byte
// order. It returns other data as it is, and no order. Each two bytes become one
// character, so that half of a surrogate pair is U+FFFD, since no directive or
// line break holds one, and an odd byte at the end is left out.
func decodedUTF16(data []byte) ([]byte, binary.ByteOrder) {
	var order binary.ByteOrder
	switch {
	case bytes.HasPrefix(data, []byte{0xFF, 0xFE}):
		order = binary.LittleEndian
	case bytes.HasPrefix(data, []byte{0xFE, 0xFF}):
		order = binary.BigEndian
	default:
		return data, nil
	}
	decoded := make([]byte, 0, len(data)/2)
	for data = data[2:]; len(data) >= 2; data = data[2:] {
		decoded = utf8.AppendRune(decoded, rune(order.Uint16(data)))
	}
	return decoded, order
}

// checkNodes refuses a key under n that is no scalar, a tag that is too long and
// a number or date that is too long where an alias can name it, naming the first
// it meets. An alias is not followed, as what it names is under the root as well.
// aliased is set when n is part of a node with an anchor, which an alias of that
// node repeats. A number under no anchor is read once, at a cost no greater than
// that of other text of its length, so it has no limit.
//
// A node's tag says what the library will do with its text: it tried the text of
// a plain scalar when it built the node, and gave what is no number the tag of a
// string, which it does not try again however the text begins.
//
// Each node under n that is no key written out goes through textIsNoMerge on the
// way, and each date becomes the string it was written as.
func checkNodes(n *yaml.Node, aliased bool) error {
	if len(n.Tag) > maxTagLength {
		return fmt.Errorf("yaml: line %d, column %d: a tag is %d bytes long, and may have at most %d",
			n.Line, n.Column, len(n.Tag), maxTagLength)
	}
	aliased = aliased || n.Anchor != ""
	if aliased && len(n.Value) > maxNumberLength {
		switch n.Tag {
		case "!!int", "!!float", timestampTag:
			return fmt.Errorf("yaml: line %d, column %d: a number or a date that an alias can name is %d bytes long, and may have at most %d",
				n.Line, n.Column, len(n.Value), maxNumberLength)
		}
	}
	if n.Kind == yaml.ScalarNode && n.Tag == timestampTag {
		n.Tag = strTag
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
	keys := n.Kind == yaml.MappingNode
	for i, c := range n.Content {
		if !keys || i%2 == 1 || c.Kind == yaml.AliasNode {
			textIsNoMerge(c)
		}
		if err := checkNodes(c, aliased); err != nil {
			return err
		}
	}
	return nil
}

// timestampTag is the tag the library gives a plain date.
const timestampTag = "!!timestamp"

// mergeTag is the tag the library gives a plain `<<`, as a node holds it however
// the document spelled it.
const mergeTag = "!!merge"

// textIsNoMerge makes value the string it was written as where the library has it
// as a merge key: a scalar with that tag, or an alias of a key that has it. value
// is a node at which no version of the library merges, which is every node but a
// key of a mapping that is written out. Such an alias becomes a scalar of its
// own, since the key it names has to keep its tag to merge. A list or an object
// with that tag is read as what it is, and stays as it is.
func textIsNoMerge(value *yaml.Node) {
	scalar := value
	if value.Kind == yaml.AliasNode && value.Alias != nil {
		scalar = value.Alias
	}
	if scalar.Kind != yaml.ScalarNode || scalar.Tag != mergeTag {
		return
	}
	if scalar != value {
		value.Kind, value.Value, value.Alias = yaml.ScalarNode, scalar.Value, nil
	}
	value.Tag = strTag
}
