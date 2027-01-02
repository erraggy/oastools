package generator

import (
	"bytes"
	"fmt"

	"github.com/erraggy/oastools/oaserrors"
)

// output_limit.go bounds the code a document can ask for. A document of a few
// hundred KB can name one long text thousands of times, through a $ref or a YAML
// alias, and every use of it is written out: a name in a struct tag, a summary
// above a method. gofmt adds as much again without one text being repeated,
// since it pads each line of a struct to the longest field. The names cannot be
// shortened, so a document that comes to too much code is refused.

const (
	// minDefaultOutputBytes is the default limit for a document of up to
	// minDefaultOutputBytes / defaultOutputRatio bytes, 2 MiB.
	minDefaultOutputBytes = 64 << 20
	// defaultOutputRatio is how many bytes of output the default limit allows
	// for each byte of a larger document. With every option on, the code of the
	// corpus documents of over 1 MB is one to four times their size.
	defaultOutputRatio = 32
	// unsizedOutputBytes is the default limit for a parse result that does not
	// say how large its source was, such as one built in Go. It is over twice
	// the code of the largest document in the corpus, Microsoft Graph's.
	unsizedOutputBytes = 512 << 20
)

// maxOutput reads the MaxOutputBytes a caller set, for a document of sourceSize
// bytes. Zero in the result is no limit.
func maxOutput(set int, sourceSize int64) int64 {
	switch {
	case set > 0:
		return int64(set)
	case set < 0:
		return 0
	case sourceSize <= 0:
		return unsizedOutputBytes
	}
	return max(minDefaultOutputBytes, defaultOutputRatio*sourceSize)
}

// outputLimit counts what one generation writes and stops it at a limit. A nil
// one has no limit, which is what the exported generators of single files have.
//
// It stops by a panic with an outputLimitReached, which GenerateParsed returns
// as an error: several steps turn an error into a warning and go on.
type outputLimit struct {
	max int64
	// used is the size of the files and issues of the result so far.
	used int64
	// built is the size of the text made for the next file's template.
	built int64
}

type outputLimitReached struct{ max int64 }

// hold panics when size more bytes, which are not in the result yet, are over
// the limit. A loop that writes calls it with the size of its buffer.
func (l *outputLimit) hold(size int) {
	if l != nil && l.max > 0 && l.used+int64(size) > l.max {
		panic(outputLimitReached{l.max})
	}
}

// build counts size bytes that a template will write into the next file.
func (l *outputLimit) build(size int) {
	if l == nil {
		return
	}
	l.built += int64(size)
	l.hold(int(l.built))
}

// holdValue is hold for size bytes and the text of an enum value, which it does
// not make: a list can name one long text thousands of times, and one built in Go
// can reach a short one over millions of ways. It returns the two together. It
// counts what surrounds the items of a list and an object as fmt writes them, and
// a value that is not a text as one byte, the least it takes, so that every value
// it visits counts and none counts for more than its text.
func (l *outputLimit) holdValue(size int, value any) int {
	switch v := value.(type) {
	case string:
		size += len(v)
	case []any:
		size += len("[]") + max(0, len(v)-1)
		for _, item := range v {
			size = l.holdValue(size, item)
		}
	case map[string]any:
		size += len("map[]") + max(0, len(v)-1)
		for name, item := range v {
			size = l.holdValue(size+len(name)+len(":"), item)
		}
	default:
		size++
	}
	l.hold(size)
	return size
}

// add counts size bytes as part of the result.
func (l *outputLimit) add(size int) {
	if l == nil {
		return
	}
	l.hold(size)
	l.used += int64(size)
}

// format formats a file of Go source and counts it. The limit is applied to the
// size the file will have, before it is formatted. On an error source is still
// what the result holds.
func (l *outputLimit) format(source []byte) ([]byte, error) {
	if l != nil {
		l.add(len(source) + alignment(source))
		l.built = 0
	}
	return formatAndFixImports("generated.go", source)
}

// recovered returns the error for a value a panic carried when it is an
// outputLimitReached, and panics again with any other.
func recovered(value any) error {
	reached, ok := value.(outputLimitReached)
	if !ok {
		panic(value)
	}
	return fmt.Errorf("generator: %w", &oaserrors.ResourceLimitError{
		ResourceType: "generated_output",
		Limit:        reached.max,
		Message:      "the document comes to more bytes of code than MaxOutputBytes allows",
	})
}

// limitedBuffer is a template's output, held to the limit as it is written.
type limitedBuffer struct {
	*bytes.Buffer
	limit *outputLimit
}

func (b limitedBuffer) Write(p []byte) (int, error) {
	b.limit.hold(b.Len() + len(p))
	return b.Buffer.Write(p)
}

var (
	typeKeyword  = []byte("type ")
	structEnd    = []byte(" struct {")
	constBlock   = []byte("const (")
	commentStart = []byte("//")
)

// alignment returns how many spaces gofmt adds to source to align the names and
// types of struct fields and constants, or a little more: it takes each line of
// a block up to a blank line to be padded to the longest name and the longest
// type among them. source is as the generator writes it, with one space between
// the parts of a field.
func alignment(source []byte) int {
	total, lines, names, types := 0, 0, 0, 0
	longestName, longestType := 0, 0
	inBlock := false
	for len(source) > 0 {
		line, rest, _ := bytes.Cut(source, []byte{'\n'})
		source = rest
		if !inBlock {
			inBlock = bytes.Equal(line, constBlock) ||
				bytes.HasPrefix(bytes.TrimLeft(line, "\t"), typeKeyword) && bytes.HasSuffix(line, structEnd)
			continue
		}
		fields := bytes.TrimLeft(line, "\t")
		if len(fields) == 0 || len(fields) == len(line) || fields[0] == '}' {
			// A blank line starts a new column. A line that is not indented ends
			// the block, as does the brace of a type in a function.
			total += lines*(longestName+longestType) - names - types
			lines, names, types, longestName, longestType = 0, 0, 0, 0, 0
			inBlock = len(line) == 0
			continue
		}
		if bytes.HasPrefix(fields, commentStart) {
			continue
		}
		name, after, _ := bytes.Cut(fields, []byte{' '})
		goType, _, _ := bytes.Cut(after, []byte{' '})
		lines++
		names, types = names+len(name), types+len(goType)
		longestName, longestType = max(longestName, len(name)), max(longestType, len(goType))
	}
	return total
}
