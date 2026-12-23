package yamlutil

import (
	"bytes"

	"go.yaml.in/yaml/v4"
)

// writtenIndent is the number of columns yaml.Marshal indents a level by.
const writtenIndent = 4

// Marshal writes in as yaml.Marshal does, except that every string can be read
// back as it was. The library writes a string of several lines as a block
// scalar. A reader takes the indentation of one from its first line of text, so
// where that line begins with a tab or a space the header has to state it, and
// the library states it only for a string whose very first character is a space,
// with a width that is wrong for an item of a sequence and for a key of a
// mapping that is such an item. Marshal states the right width in the header of
// each such block:
//
//	description: |4-
func Marshal(in any) ([]byte, error) {
	out, err := yaml.Marshal(in)
	if err != nil {
		return nil, err
	}
	return stateIndents(out), nil
}

// EncodeNode returns the node that in is written as. The Encode method of
// yaml.Node writes the value as text and reads that text back, so it refuses or
// changes the strings Marshal is for.
func EncodeNode(in any) (*yaml.Node, error) {
	data, err := Marshal(in)
	if err != nil {
		return nil, err
	}
	var document parsedNode
	if err := yaml.Unmarshal(data, &document); err != nil {
		return nil, err
	}
	return document.Content[0], nil
}

// parsedNode takes the node the library parsed as it is, where decoding into a
// yaml.Node allocates a decoder and copies it.
type parsedNode struct{ *yaml.Node }

func (p *parsedNode) UnmarshalYAML(node *yaml.Node) error {
	p.Node = node
	return nil
}

// stateIndents returns out, the text yaml.Marshal wrote, with the width of its
// indentation in the header of each block scalar whose text begins with a space
// or a tab. It allocates only when a header changes.
func stateIndents(out []byte) []byte {
	var fixed []byte
	copied := 0 // how much of out has been copied to fixed
	for at := 0; at < len(out); {
		next := nextLine(out, at)
		header, ok := findBlockHeader(out[at:next])
		if !ok {
			at = next
			continue
		}
		digit := at + header.indicator + 1 // where the width is written
		at = next
		for at < len(out) && breakWidth(out[at:]) > 0 {
			at += breakWidth(out[at:])
		}
		if text := at + header.content; isIndented(out[at:], header.content) && (out[text] == ' ' || out[text] == '\t') {
			width := "01234"[header.content-header.parent] // writtenIndent at most
			if out[digit] != width {
				if fixed == nil {
					fixed = make([]byte, 0, len(out)+16)
				}
				fixed = append(append(fixed, out[copied:digit]...), width)
				copied = digit
				if out[digit] >= '1' && out[digit] <= '9' {
					copied++
				}
			}
		}
		// The text of the block is not looked at for headers.
		for at < len(out) && (breakWidth(out[at:]) > 0 || isIndented(out[at:], header.content)) {
			at = nextTextLine(out, at)
		}
	}
	if fixed == nil {
		return out
	}
	return append(fixed, out[copied:]...)
}

// blockHeader is the header of a block scalar found in a line.
type blockHeader struct {
	indicator int // where in the line the "|" or ">" is
	parent    int // the column of the collection the scalar is in
	content   int // the column its text is written at
}

// findBlockHeader returns the header of the block scalar that line, which is not
// itself the text of one, opens.
func findBlockHeader(line []byte) (blockHeader, bool) {
	at := skipSpaces(line, 0)
	parent, item := at, false
	// Collections can open on the line of the one they are in: "- - key: |".
	for at+1 < len(line) && line[at+1] == ' ' && (line[at] == '-' || line[at] == '?' || line[at] == ':') {
		parent, item = at, line[at] == '-'
		at = skipSpaces(line, at+2)
	}
	value := skipProperties(line, at)
	if !isBlockIndicator(line, value) {
		value = skipProperties(line, skipKey(line, value))
		if !isBlockIndicator(line, value) {
			return blockHeader{}, false
		}
		parent, item = at, false
	}
	// An item is written past its dash and its space, and anything else at the
	// next multiple of the indent.
	content := parent + 2
	if !item {
		content = writtenIndent * (parent/writtenIndent + 1)
	}
	return blockHeader{indicator: value, parent: parent, content: content}, true
}

// skipKey returns where the value after the mapping key at at begins, which is
// past the end of the line when the line has no key there or no value after it.
func skipKey(line []byte, at int) int {
	if at == len(line) || line[at] != '"' && line[at] != '\'' {
		if colon := bytes.Index(line[at:], []byte(": ")); colon >= 0 {
			return at + colon + 2
		}
		return len(line)
	}
	quote := line[at]
	for at++; at < len(line) && line[at] != quote; at++ {
		if quote == '"' && line[at] == '\\' {
			at++
		}
	}
	// The two quotes that stand for one inside single quotes are read as the end
	// of one text and the start of another.
	if at+1 < len(line) && line[at+1] == '\'' {
		return skipKey(line, at+1)
	}
	return at + len(`": `)
}

// skipProperties returns where the node at at begins, past its tag and anchor.
func skipProperties(line []byte, at int) int {
	for at < len(line) && (line[at] == '!' || line[at] == '&') {
		space := bytes.IndexByte(line[at:], ' ')
		if space < 0 {
			return len(line)
		}
		at += space + 1
	}
	return at
}

func skipSpaces(line []byte, at int) int {
	for at < len(line) && line[at] == ' ' {
		at++
	}
	return at
}

// isBlockIndicator reports whether a block scalar begins at at, where a node
// does: a plain scalar cannot begin with either character.
func isBlockIndicator(line []byte, at int) bool {
	return at < len(line) && (line[at] == '|' || line[at] == '>')
}

// isIndented reports whether b begins with a line of text at column or past it.
func isIndented(b []byte, column int) bool {
	return len(b) > column && skipSpaces(b[:column], 0) == column
}

// rawBreaks are the line breaks YAML 1.1 has besides the newline that the
// library writes in a block scalar as they are.
var rawBreaks = [][]byte{[]byte("\u0085"), []byte("\u2028"), []byte("\u2029")}

// breakWidth returns the length of the line break b begins with, or 0.
func breakWidth(b []byte) int {
	if b[0] == '\n' {
		return 1
	}
	for _, raw := range rawBreaks {
		if bytes.HasPrefix(b, raw) {
			return len(raw)
		}
	}
	return 0
}

// nextTextLine returns where the line after the one of block text holding at
// begins, which any break ends: a key follows such a break with no newline
// between when it was the last character of the text.
func nextTextLine(b []byte, at int) int {
	next := nextLine(b, at)
	for _, raw := range rawBreaks {
		if i := bytes.Index(b[at:next], raw); i >= 0 {
			next = at + i + len(raw)
		}
	}
	return next
}

// nextLine returns where the line after the one holding at begins.
func nextLine(b []byte, at int) int {
	if end := bytes.IndexByte(b[at:], '\n'); end >= 0 {
		return at + end + 1
	}
	return len(b)
}
