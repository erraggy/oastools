package yamlutil

import "go.yaml.in/yaml/v4"

// writtenIndent is the number of columns yaml.Marshal indents a level by.
const writtenIndent = 4

// Marshal writes in as yaml.Marshal does, except for the header of a literal
// block whose text begins with a tab or a space. A reader takes the indentation
// of a block from its first line of text, so the header of such a block has to
// state it:
//
//	description: |4-
//
// The library stated it only for a string whose very first character is a
// space, with a width that was wrong for an item of a sequence and for a key of
// a mapping that is such an item, and Marshal states the right width in what
// such a version wrote. The version in use (v4.0.0) states the right width
// itself, in a folded block too, so Marshal now changes nothing in what it
// writes: TestMarshalWritesEveryStringReadably holds the two to the same text.
//
// Every string held in a Go value, and every scalar node that asks for no style
// or for the literal one, is then read back as it was, unless a node has a
// comment: the library can write one so that it joins or splits the text beside
// it. A node that asks for another style is written as the library writes it,
// and it does not read all of that back: a single-quoted text that ends in a
// line break, in a flow mapping below a block, is closed at the start of a line,
// where the reader refuses the key after it.
func Marshal(in any) ([]byte, error) {
	out, err := yaml.Marshal(in)
	if err != nil {
		return nil, err
	}
	return stateIndents(out), nil
}

// EncodeNode returns the node that in is written as. The Encode and Dump methods
// of yaml.Node write the value as text and read that text back, so with a
// library version that left a block's indentation out they refused or changed
// the strings Marshal corrected. The node says nothing of a block's
// indentation, so it has to be written with Marshal too.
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

// stateIndents returns out, the text yaml.Marshal wrote, with the width of its
// indentation in the header of each literal block whose text begins with a space
// or a tab. It allocates only when a header changes.
//
// It reads the text once, from front to back: every function below returns a
// position no earlier than the one it was given, and looks ahead of that
// position by no more than one line's indentation. They read it a byte at a time
// and search it with nothing else, which is what lets a test count the work.
func stateIndents(out []byte) []byte {
	var fixed []byte
	copied := 0 // how much of out has been copied to fixed
	for at := 0; at < len(out); {
		line := at
		at = skipSpaces(out, at)
		parent, item := at-line, false
		// Collections can open on the line of the one they are in: "- - key: |".
		for opens := byteAt(out, at); (opens == '-' || opens == '?' || opens == ':') && byteAt(out, at+1) == ' '; opens = byteAt(out, at) {
			parent, item = at-line, opens == '-'
			at = skipSpaces(out, at+1)
		}
		node := at - line
		if at = skipProperties(out, at); !isBlockAt(out, at) {
			at = skipNode(out, at)
			if byteAt(out, at) == ':' && byteAt(out, at+1) == ' ' {
				parent, item = node, false // the node was a key
				if at = skipProperties(out, at+2); !isBlockAt(out, at) {
					at = skipNode(out, at)
				}
			}
			if !isBlockAt(out, at) {
				at = nextLine(out, at)
				continue
			}
		}

		// An item is written past its dash and its space, and anything else at
		// the next multiple of the indent.
		content := parent + 2
		if !item {
			content = writtenIndent * (parent/writtenIndent + 1)
		}
		literal, digit := out[at] == '|', at+1
		at = skipBreaks(out, nextLine(out, at))
		if literal && isIndented(out, at, content) && isBlank(byteAt(out, at+content)) {
			width := "01234"[content-parent] // writtenIndent at most
			if out[digit] != width {
				fixed = append(append(fixed, out[copied:digit]...), width)
				copied = digit
				if out[digit] == '0'+writtenIndent {
					copied++
				}
			}
		}
		// The text of a block can end in a break other than a newline, and the
		// next key or item then follows on the same line.
		for at < len(out) && isIndented(out, at, content) {
			at = skipBreaks(out, nextLine(out, at))
		}
	}
	if fixed == nil {
		return out
	}
	return append(fixed, out[copied:]...)
}

// skipNode returns the end of the node at at, which is not a block scalar: past
// its closing quote or bracket, or where a plain scalar gives way to ": ", to a
// comment or to the end of the line. A comment has no length, since it may hold
// a quote or a bracket, and nor has a line with nothing on it: a comment can
// leave any break in front of the next node.
func skipNode(b []byte, at int) int {
	switch byteAt(b, at) {
	case '"', '\'':
		return skipQuoted(b, at)
	case '[', '{':
		return skipFlow(b, at)
	}
	for start := at; at < len(b) && breakWidth(b, at) == 0; at++ {
		if b[at] == ':' && byteAt(b, at+1) == ' ' || b[at] == '#' && (at == start || b[at-1] == ' ') {
			break
		}
	}
	return at
}

// skipQuoted returns the position past the quoted scalar at at.
func skipQuoted(b []byte, at int) int {
	quote := b[at]
	for at++; at < len(b); at++ {
		switch {
		case b[at] == '\\' && quote == '"':
			at++
		case b[at] != quote:
		case byteAt(b, at+1) == quote:
			at++ // two single quotes stand for one
		default:
			return at + 1
		}
	}
	return len(b)
}

// skipFlow returns the position past the flow collection at at. A quote opens a
// scalar only where a node begins, since a plain one can hold it: "[it's]".
func skipFlow(b []byte, at int) int {
	begins := true
	for depth := 0; at < len(b); {
		switch c := b[at]; {
		case c == '#' && b[at-1] == ' ': // a comment
			at = nextLine(b, at)
			continue
		case begins && (c == '"' || c == '\''):
			at = skipQuoted(b, at)
			continue
		case begins && (c == '!' || c == '&'):
			at = skipProperties(b, at)
			continue
		case c == '[' || c == '{':
			depth++
		case c == ']' || c == '}':
			if depth--; depth == 0 {
				return at + 1
			}
		case c == ',' || c == ':' || c == '?':
			begins = true
		case breakWidth(b, at) > 0:
			at += breakWidth(b, at)
			continue
		case c != ' ':
			begins = false
		}
		at++
	}
	return at
}

// skipProperties returns where the node at at begins, past its tag and anchor.
func skipProperties(b []byte, at int) int {
	for byteAt(b, at) == '!' || byteAt(b, at) == '&' {
		for at < len(b) && b[at] != ' ' && b[at] != '\n' {
			at++
		}
		at = skipSpaces(b, at)
	}
	return at
}

func skipSpaces(b []byte, at int) int {
	for byteAt(b, at) == ' ' {
		at++
	}
	return at
}

func skipBreaks(b []byte, at int) int {
	for at < len(b) {
		width := breakWidth(b, at)
		if width == 0 {
			break
		}
		at += width
	}
	return at
}

// nextLine returns the position past the line break that ends the line at at.
func nextLine(b []byte, at int) int {
	for ; at < len(b); at++ {
		if width := breakWidth(b, at); width > 0 {
			return at + width
		}
	}
	return at
}

// breakWidth returns the length of the line break at at, or 0. The library
// writes and reads the YAML 1.1 breaks: besides the newline a carriage return
// and U+0085, which it writes only in a comment, and U+2028 and U+2029.
func breakWidth(b []byte, at int) int {
	switch b[at] {
	case '\n', '\r':
		return 1
	case 0xC2:
		if byteAt(b, at+1) == 0x85 {
			return 2
		}
	case 0xE2:
		if last := byteAt(b, at+2); byteAt(b, at+1) == 0x80 && (last == 0xA8 || last == 0xA9) {
			return 3
		}
	}
	return 0
}

func isBlank(c byte) bool { return c == ' ' || c == '\t' }

// byteAt returns the byte at at, or 0 past the end. The library escapes a NUL.
func byteAt(b []byte, at int) byte {
	if at < len(b) {
		return b[at]
	}
	return 0
}

// isBlockAt reports whether a block scalar begins at at, where a node does: a
// plain scalar cannot begin with either character.
func isBlockAt(b []byte, at int) bool {
	return byteAt(b, at) == '|' || byteAt(b, at) == '>'
}

// isIndented reports whether the line at at begins with column spaces.
func isIndented(b []byte, at, column int) bool {
	for end := at + column; at < end; at++ {
		if byteAt(b, at) != ' ' {
			return false
		}
	}
	return true
}
