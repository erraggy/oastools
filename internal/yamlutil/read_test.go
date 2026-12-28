package yamlutil

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math/rand/v2"
	"runtime"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

// A key is text wherever the mapping is and however the key is written, and
// the error says where it is and not what it holds.
func TestUnmarshalRefusesAKeyThatIsNoScalar(t *testing.T) {
	for name, tt := range map[string]struct {
		doc          string
		line, column int
	}{
		"a list":                    {`{[a, b]: 1}`, 1, 2},
		"an object":                 {`{{a: b}: 1}`, 1, 2},
		"an empty list":             {`{[]: 1}`, 1, 2},
		"a list written as a block": {"? - a\n  - b\n: 1\n", 1, 3},
		"after a key that is text": {`
a: 1
? [b]
: 2
`, 3, 3},
		"inside a list": {`
a:
  - {b: 1}
  - {[c]: 1}
`, 4, 6},
		"inside a key": {`
? {[a]: 1}
: 2
`, 2, 3},
		"an alias of a list": {`
a: &list [b]
c: {*list : 1}
`, 3, 5},
		"an alias of an object": {`
a: &object {b: 1}
c:
  *object : 1
`, 4, 3},
		"an alias of the object that holds the key": {`
a: &object
  *object : 1
`, 3, 3},
		"under a null key": {`
null: {[a]: 1}
`, 2, 8},
	} {
		t.Run(name, func(t *testing.T) {
			var out map[string]any
			want := fmt.Sprintf("yaml: line %d, column %d: a list or an object is used as a key, and a key must be a scalar", tt.line, tt.column)
			assert.EqualError(t, Unmarshal([]byte(tt.doc), &out), want)
			assert.Nil(t, out)
		})
	}
}

// A merge key takes an object or a list of them as its value, and a key may be
// an alias of a scalar.
func TestUnmarshalKeepsMergeKeysAndScalarAliases(t *testing.T) {
	var out map[string]any
	require.NoError(t, Unmarshal([]byte(`
bases: [&a {x: 1}, &b {y: 2}, &name z]
one: {<<: *a}
two: {<<: [*a, *b], *name : 3}
inline: {<<: {w: 4}}
`), &out))
	assert.Equal(t, map[string]any{"x": 1}, out["one"])
	assert.Equal(t, map[string]any{"x": 1, "y": 2, "z": 3}, out["two"])
	assert.Equal(t, map[string]any{"w": 4}, out["inline"])
}

// asUTF16 returns text in UTF-16 behind a byte order mark.
func asUTF16(text string, order binary.AppendByteOrder) string {
	out := order.AppendUint16(nil, 0xFEFF)
	for _, unit := range utf16.Encode([]rune(text)) {
		out = order.AppendUint16(out, unit)
	}
	return string(out)
}

// longPrefix is a tag prefix one byte longer than a document may declare.
var longPrefix = "t:" + strings.Repeat("a", maxTagLength-1)

// The YAML library reads a directive after a byte order mark, in UTF-16, after
// each of its line breaks and after comments. Each of these declares the prefix
// as far as the library is concerned, which the test asks it, so none may pass.
func TestUnmarshalRefusesALongTagPrefix(t *testing.T) {
	directive := "%TAG !e! " + longPrefix
	const body = "\n---\na: !e!b 1\n"
	documents := map[string]string{
		"on the first line":            directive + body,
		"after a byte order mark":      "\ufeff" + directive + body,
		"in little endian UTF-16":      asUTF16(directive+body, binary.LittleEndian),
		"in big endian UTF-16":         asUTF16(directive+body, binary.BigEndian),
		"after a comment in UTF-16":    asUTF16("# \U0001F600\n"+directive+body, binary.LittleEndian),
		"after comments":               "# a\n\n  # b\n" + directive + body,
		"after another directive":      "%TAG !x! x\n" + directive + body,
		"separated by tabs":            "%TAG\t!e!\t" + longPrefix + "\t# c" + body,
		"for the handle of core tags":  "%TAG !! " + longPrefix + "\n---\na: !!b 1\n",
		"for the handle of local tags": "%TAG ! " + longPrefix + "\n---\na: !b 1\n",
	}
	for name, br := range map[string]string{"CR": "\r", "CRLF": "\r\n", "NEL": "\u0085", "LS": "\u2028", "PS": "\u2029"} {
		documents["after a line ended by "+name] = "%YAML 1.1" + br + directive + br + "---" + br + "a: !e!b 1"
	}
	for name, doc := range documents {
		t.Run(name, func(t *testing.T) {
			var root yaml.Node
			require.NoError(t, yaml.Unmarshal([]byte(doc), &root))
			require.Greater(t, len(root.Content[0].Content[1].Tag), maxTagLength, "the library applies the prefix")

			var out map[string]any
			assert.EqualError(t, Unmarshal([]byte(doc), &out),
				"yaml: a %TAG directive declares a prefix of 129 bytes, and a tag may have at most 128")
			assert.Nil(t, out)
		})
	}

	// The length is that of the prefix a tag gets, with its escapes read.
	var out map[string]any
	assert.EqualError(t, Unmarshal([]byte("%TAG !e! "+strings.Repeat("%61", 300)+body), &out),
		"yaml: a %TAG directive declares a prefix of 300 bytes, and a tag may have at most 128")
	assert.NoError(t, Unmarshal([]byte("%TAG !e! "+strings.Repeat("%61", 100)+body), &out))
}

// What a document may declare, and text that only looks like a directive, is
// read as the library reads it.
func TestReadNodeReadsShortTagPrefixesAndTextThatLooksLikeOne(t *testing.T) {
	directive := "%TAG !e! " + longPrefix
	manyLines := strings.Repeat("\n%TAG !e! x", maxTagDirectives+1)
	for name, doc := range map[string]string{
		"a short prefix":                 "%TAG !e! tag:example.com,2026:\n---\na: !e!b 1\n",
		"the prefix of the core tags":    "%TAG !y! tag:yaml.org,2002:\n---\na: !y!str 1\n",
		"a tag of the longest length":    "%TAG !e! " + longPrefix[2:] + "\n---\na: !e!b 1\n",
		"as many directives as allowed":  manyTagDirectives(maxTagDirectives) + "---\na: !h0!b 1\n",
		"text":                           "a: '" + directive + "'\n",
		"a block":                        "a: |\n" + strings.Repeat("  "+directive+"\n", maxTagDirectives+1),
		"a comment":                      strings.Repeat("# "+directive+"\n", maxTagDirectives+1) + "a: 1\n",
		"lines of text in double quotes": "{a: \"" + manyLines + "\"}",
		"lines of text in an object":     "{a: '" + manyLines + "'}",
		"lines of text in a list":        "['" + manyLines + "']",
		"lines of text in a block list":  "- '" + manyLines + "'",
		"lines of text in UTF-16":        asUTF16("{\U0001F600: '"+manyLines+"'}", binary.LittleEndian),
		"lines of text after directives": manyTagDirectives(maxTagDirectives) + "--- '" + manyLines + "'\n",
		"a comment in UTF-16":            asUTF16("# "+directive+"\na: \U0001F600\n", binary.BigEndian),
		"JSON":                           `{"a": "` + directive + `"}`,
		"lines of quoted text":           "a: '" + manyLines + "'\n",
		"a second document":              "a: 1\n...\n" + directive + "\n---\nb: !e!c 1\n",
	} {
		t.Run(name, func(t *testing.T) {
			var got, want yaml.Node
			require.NoError(t, yaml.Unmarshal([]byte(doc), &want))
			require.NotZero(t, want.Kind)
			require.NoError(t, ReadNode([]byte(doc), &got))
			assert.Equal(t, want, got)
		})
	}
}

// What the library cannot read is reported in its own words.
func TestUnmarshalReportsWhatTheLibraryRefuses(t *testing.T) {
	directive := "%TAG !e! " + longPrefix
	for name, doc := range map[string]string{
		"a directive after a space":              " " + directive + "\n---\na: 1\n",
		"a directive after two byte order marks": "\ufeff\ufeff" + directive + "\n---\na: 1\n",
		"a directive with no document":           directive + "\n",
		"a directive with no prefix":             "%TAG !e!\n---\na: 1\n",
		"another directive":                      "%tag !e! x\n---\na: 1\n",
		"UTF-16 cut inside a character":          asUTF16("%TAG !e! x\n---\na: 1", binary.LittleEndian) + "\n",
		"half a surrogate pair":                  asUTF16("%TAG !e! x\n---\na: ", binary.LittleEndian) + "\x3d\xd8",
	} {
		t.Run(name, func(t *testing.T) {
			var root yaml.Node
			want := yaml.Unmarshal([]byte(doc), &root)
			require.Error(t, want)
			var out map[string]any
			assert.EqualError(t, Unmarshal([]byte(doc), &out), want.Error())
		})
	}
}

// manyTagDirectives returns n directives, each for a handle of its own.
func manyTagDirectives(n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "%%TAG !h%d! x\n", i)
	}
	return b.String()
}

// The library compares every directive with those before it, and every tag with
// all of them. A comment before them that shows directives does not hide them.
func TestUnmarshalRefusesManyTagDirectives(t *testing.T) {
	doc := manyTagDirectives(maxTagDirectives+1) + "---\na: 1\n"
	for name, doc := range map[string]string{
		"one more than allowed":                    doc,
		"after a comment":                          strings.Repeat("# %TAG !e! x\n", 2*maxTagDirectives) + doc,
		"after a mark":                             "\ufeff" + doc,
		"above a line of text":                     manyTagDirectives(maxTagDirectives+1) + "--- {a: '\n%TAG'}\n",
		"above lines of text":                      manyTagDirectives(maxTagDirectives+1) + "--- '\n%TAG'\n",
		"in UTF-16":                                asUTF16(doc, binary.LittleEndian),
		"in big endian UTF-16":                     asUTF16(doc, binary.BigEndian),
		"in UTF-16 after a character of two units": asUTF16("# \U0001F600\U0001F600\n"+doc, binary.LittleEndian),
		"ended by CR":                              strings.ReplaceAll(doc, "\n", "\r"),
		"ended by NEL":                             strings.ReplaceAll(doc, "\n", "\u0085"),
		"ended by LS":                              strings.ReplaceAll(doc, "\n", "\u2028"),
		"ended by PS":                              strings.ReplaceAll(doc, "\n", "\u2029"),
	} {
		t.Run(name, func(t *testing.T) {
			var root yaml.Node
			require.NoError(t, yaml.Unmarshal([]byte(doc), &root))
			var out map[string]any
			assert.EqualError(t, Unmarshal([]byte(doc), &out), "yaml: the document begins with more than 64 %TAG directives")
			assert.Nil(t, out)
		})
	}
}

// Of a great many directives the library is shown those that are enough to refuse
// them, since its time for all of them is the square of their number.
func TestManyTagDirectivesAreRefusedCheaply(t *testing.T) {
	doc := manyTagDirectives(20_000) + "---\na: 1\n"
	for name, doc := range map[string]string{
		"in UTF-8":                                doc,
		"in little endian UTF-16":                 asUTF16(doc, binary.LittleEndian),
		"in big endian UTF-16":                    asUTF16(doc, binary.BigEndian),
		"in UTF-16 after characters of two units": asUTF16("# "+strings.Repeat("\U0001F600", 10_000)+"\n"+doc, binary.LittleEndian),
	} {
		t.Run(name, func(t *testing.T) {
			data := []byte(doc)
			var root yaml.Node
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			err := ReadNode(data, &root)
			runtime.ReadMemStats(&after)
			require.EqualError(t, err, "yaml: the document begins with more than 64 %TAG directives")
			assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(2*len(data)))
		})
	}
}

// behindTwoMarks returns text in UTF-16 behind two byte order marks and a comment
// line that begins with an "x". The library takes the first mark for the encoding
// and keeps the second in its buffer, and while it is there it drops the first
// character of each line, so that it reads the "x# c" as a comment.
func behindTwoMarks(text string, order binary.AppendByteOrder) string {
	return asUTF16("\ufeff#\nx# c\n"+strings.Repeat("# pad pad pad\n", 60)+text, order)
}

func TestDirectivesBehindTwoByteOrderMarksAreFound(t *testing.T) {
	for name, order := range map[string]binary.AppendByteOrder{"little endian": binary.LittleEndian, "big endian": binary.BigEndian} {
		for refusal, doc := range map[string]string{
			"yaml: a %TAG directive declares a prefix of 129 bytes, and a tag may have at most 128": "%TAG !e! " + longPrefix + "\n---\na: !e!b 1\n",
			"yaml: the document begins with more than 64 %TAG directives":                           manyTagDirectives(maxTagDirectives+1) + "---\na: 1\n",
		} {
			t.Run(name, func(t *testing.T) {
				data := []byte(behindTwoMarks(doc, order))
				var root yaml.Node
				require.NoError(t, yaml.Unmarshal(data, &root), "the library reads the directives")
				assert.EqualError(t, ReadNode(data, &root), refusal)
			})
		}
	}
}

// randomDocument returns text made of what decides where a document begins and
// which lines above it are directives.
func randomDocument(r *rand.Rand) []byte {
	breaks := []string{"\n", "\n", "\n", "\r", "\r\n", "\u0085", "\u2028", "\u2029"}
	br := breaks[r.IntN(len(breaks))]
	directives := 0
	declare := func(n, prefix int) string {
		var b strings.Builder
		for range n {
			directives++
			fmt.Fprintf(&b, "%%TAG !h%d! %s%s", directives, strings.Repeat("p", prefix), br)
		}
		return b.String()
	}
	var b strings.Builder
	for range r.IntN(3) {
		b.WriteString("\ufeff")
	}
	for range 1 + r.IntN(9) {
		switch r.IntN(24) {
		case 0, 1, 2:
			b.WriteString(declare(1+r.IntN(3), 1+r.IntN(5)))
		case 3, 4:
			b.WriteString(declare(maxTagDirectives-2+r.IntN(5), 1))
		case 5:
			b.WriteString(declare(1, maxTagLength+r.IntN(2)))
		case 6:
			b.WriteString("%YAML 1.1" + br)
		case 7, 8:
			b.WriteString("# c \U0001F600" + br)
		case 9:
			b.WriteString(strings.Repeat("# pad pad pad"+br, r.IntN(100)))
		case 10:
			b.WriteString("x# c" + br)
		case 11:
			b.WriteString("#" + br + "x# c" + br)
		case 12:
			b.WriteString("---" + br)
		case 13:
			b.WriteString("..." + br)
		case 14:
			b.WriteString([]string{"'", "\"", "{a: '", "{a: \"", "['", "- '"}[r.IntN(6)])
		case 15:
			b.WriteString([]string{"'", "\"", "'}", "\"}", "']"}[r.IntN(5)] + br)
		case 16:
			b.WriteString([]string{"{", "[", "}", "]", "a: |", "- >", "? ", "a:"}[r.IntN(8)] + br)
		case 17:
			b.WriteString([]string{" ", "\t", "\ufeff", "x", "%", "\U0001F600", "\u00e9"}[r.IntN(7)])
		case 18:
			b.WriteString("a: 1" + br)
		case 19:
			br = breaks[r.IntN(len(breaks))]
			b.WriteString(br)
		case 20:
			b.WriteString("# %TAG !c! x" + br)
		case 21:
			b.WriteString("%TAG !h1! x" + br)
		case 22:
			b.WriteString("%TAG !e! x # c" + br + "%TAG!" + br)
		case 23:
			b.WriteString("---" + br + "a: !h1!b 1" + br)
		}
	}
	switch r.IntN(4) {
	case 0:
		return []byte(asUTF16(b.String(), binary.LittleEndian))
	case 1:
		return []byte(asUTF16(b.String(), binary.BigEndian))
	}
	return []byte(b.String())
}

// What is refused above a document is what the library would read there: no more,
// so that a document is refused only for directives it declares, and no less.
// Each seed stands for a thousand documents, and go test -fuzz tries others.
func FuzzTagDirectivesAreThoseTheLibraryReads(f *testing.F) {
	for seed := range uint64(10) {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, seed uint64) {
		r := rand.New(rand.NewPCG(seed, 0))
		refused := 0
		for range 1000 {
			data := randomDocument(r)
			err := checkTagDirectives(data)
			if err != nil {
				refused++
			}
			loader, loaderErr := yaml.NewLoader(bytes.NewReader(data), yaml.WithStreamNodes())
			require.NoError(t, loaderErr)
			var stream yaml.Node
			if loader.Load(&stream) != nil {
				var root yaml.Node
				require.Error(t, ReadNode(data, &root), "%q", data)
				continue
			}
			costly := len(stream.Stream.TagDirectives) > maxTagDirectives
			for _, directive := range stream.Stream.TagDirectives {
				costly = costly || len(directive.Prefix) > maxTagLength
			}
			require.Equal(t, costly, err != nil, "%v for %q", err, data)
		}
		require.Positive(t, refused)
	})
}

// A tag written in full is written once, but the library puts it into the error
// for each alias of its value that does not fit where it is read.
func TestUnmarshalRefusesALongTag(t *testing.T) {
	long := strings.Repeat("a", maxTagLength)
	for name, tt := range map[string]struct {
		doc            string
		column, length int
	}{
		"in full":        {"a: !<" + long + "a> 1\n", 4, 129},
		"as a local tag": {"a: !" + long + " 1\n", 4, 129},
		"on a list":      {"a: !" + long + " [1]\n", 4, 129},
		"on a key":       {"!" + long + " a: 1\n", 1, 129},
		"by its prefix":  {"%TAG !e! " + long + "\n---\na: !e!bc 1\n", 4, 130},
	} {
		t.Run(name, func(t *testing.T) {
			line := 1 + strings.Count(tt.doc, "\n") - 1
			var out map[string]any
			assert.EqualError(t, Unmarshal([]byte(tt.doc), &out),
				fmt.Sprintf("yaml: line %d, column %d: a tag is %d bytes long, and may have at most 128", line, tt.column, tt.length))
			assert.Nil(t, out)
		})
	}
	var out map[string]any
	assert.NoError(t, Unmarshal([]byte("a: !<"+long+"> 1\n"), &out))
}

// The library reads a number or a date again at each alias that leads to it, so
// one that an alias can name is refused by its length, whatever the library
// would spend on it: digits cost it memory, and underscores time alone.
func TestUnmarshalRefusesALongNumberAnAliasMayName(t *testing.T) {
	const length = maxNumberLength + 1
	fraction := "0." + strings.Repeat("1", length-2)
	for name, tt := range map[string]struct {
		doc          string
		line, column int
	}{
		"a fraction":                 {"a: &a " + fraction, 1, 4},
		"a fraction with no integer": {"a: &a ." + strings.Repeat("1", length-1), 1, 4},
		"a negative number":          {"a: &a -" + fraction[:length-1], 1, 4},
		"zeros before a digit":       {"a: &a " + strings.Repeat("0", length-1) + "9", 1, 4},
		"an octal integer":           {"a: &a " + strings.Repeat("0", length-1) + "7", 1, 4},
		"a hexadecimal integer":      {"a: &a 0x" + strings.Repeat("0", length-3) + "1", 1, 4},
		"underscores":                {"a: &a 1" + strings.Repeat("_", length-1), 1, 4},
		"a time":                     {"a: &a 2020-01-01T00:00:00." + strings.Repeat("1", length-21) + "Z", 1, 4},
		"tagged and in quotes":       {`a: &a !!float "` + fraction + `"`, 1, 4},
		"tagged in full":             {`a: &a !<tag:yaml.org,2002:float> "` + fraction + `"`, 1, 4},
		"a tagged time":              {`a: &a !!timestamp "2020-01-01T00:00:00.` + strings.Repeat("1", length-21) + `Z"`, 1, 4},
		"a key":                      {"? &a " + fraction + "\n: 1", 1, 3},
		"in an object with an anchor": {`
a: &a
  b: [1, ` + fraction + `]
`, 3, 10},
		"below an anchor in an object": {`
a: {b: &a [{c: ` + fraction + `}]}
`, 2, 16},
	} {
		t.Run(name, func(t *testing.T) {
			var out map[string]any
			assert.EqualError(t, Unmarshal([]byte(tt.doc), &out),
				fmt.Sprintf("yaml: line %d, column %d: a number or a date that an alias can name is 1025 bytes long, and may have at most 1024",
					tt.line, tt.column))
			assert.Nil(t, out)
		})
	}
}

// Text is read once however it begins, and so is a number no alias can name.
// Neither has a limit, and both are read as the library reads them.
func TestUnmarshalReadsLongTextAndNumbers(t *testing.T) {
	const length = 4 * maxNumberLength
	digits := strings.Repeat("1", length)
	for name, value := range map[string]string{
		"a word":                     strings.Repeat("a", length),
		"a sentence":                 "12 " + strings.Repeat("words and ", length/10) + "more",
		"base64":                     strings.Repeat("0aB+", length/4) + "==",
		"digits in quotes":           `"` + digits + `"`,
		"a fraction in quotes":       `'0.` + digits + `'`,
		"a fraction as a block":      "|-\n  0." + digits + "\n",
		"a fraction tagged as text":  "!!str 0." + digits,
		"a fraction with a tag":      "!x 0." + digits,
		"digits no number is as big": digits,
		"digits and a letter":        digits + "x",
		"a hexadecimal text":         "0x" + strings.Repeat("f", length),
		"an exponent out of range":   "1e" + digits,
		"a sign":                     "-" + strings.Repeat("a", length),
		"a date and more":            "2020-01-01" + digits,
		"like infinity":              ".inf" + strings.Repeat("f", length),
		"like null":                  "~" + strings.Repeat("~", length),
		"like a boolean":             "true" + strings.Repeat("e", length),
		"a number of the limit":      "0." + digits[:maxNumberLength-2],
	} {
		t.Run(name, func(t *testing.T) {
			data := []byte("a: &a " + value + "\nb: [*a, {c: *a}]\n")
			var got, want map[string]any
			require.NoError(t, yaml.Unmarshal(data, &want))
			require.NoError(t, Unmarshal(data, &got))
			assert.Equal(t, want, got)
			assert.Equal(t, got["a"], got["b"].([]any)[0])
		})
	}
	data := []byte("a: &a [1]\nb: 0." + digits + "\nc: [*a, {d: 1" + strings.Repeat("_", length) + "}]\n")
	var got, want map[string]any
	require.NoError(t, yaml.Unmarshal(data, &want))
	require.NoError(t, Unmarshal(data, &got))
	assert.Equal(t, want, got)
	assert.InDelta(t, 0.1111, got["b"], 0.001)
}

// hostileDocuments are small to send, and cost the library memory by the
// product of two of their parts.
func hostileDocuments() map[string]string {
	long := strings.Repeat("a", 100_000)
	return map[string]string{
		"a list as a key": "l: &l " + long + "\nk:\n  ? [" + strings.Repeat("*l,", 500) + "]\n  : 1\n",
		"a tag prefix":    "%TAG !e! " + long + "\n---\na: [" + strings.Repeat("!e!a 1,", 500) + "]\n",
		"a tag prefix in UTF-16": asUTF16("%TAG !e! "+long+"\n---\na: ["+strings.Repeat("!e!a 1,", 500)+"]\n",
			binary.LittleEndian),
		"a tag by alias":    "l: &l !<" + long + "> 1\nk: [" + strings.Repeat("*l,", 500) + "]\n",
		"a number by alias": "l: &l 0." + strings.Repeat("1", 100_000) + "\nk: [" + strings.Repeat("*l,", 500) + "]\n",
		"a number in an aliased object": "l: &l {n: 0." + strings.Repeat("1", 100_000) + "}\nk: [" +
			strings.Repeat("*l,", 500) + "]\n",
	}
}

func TestHostileDocumentsAreRefusedCheaply(t *testing.T) {
	for name, doc := range hostileDocuments() {
		t.Run(name, func(t *testing.T) {
			data := []byte(doc)
			var out map[string]any
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			err := Unmarshal(data, &out)
			runtime.ReadMemStats(&after)
			require.Error(t, err)
			assert.Less(t, len(err.Error()), 300)
			assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(20*len(data)))
		})
	}
}

// The library reads ahead to the end of the line when a document is all on one,
// so asking it about the directives would double what such a document costs.
func TestTextThatHoldsTAGCostsNoSecondReading(t *testing.T) {
	list := `[` + strings.Repeat(`{"b": 1},`, 20_000) + `1]`
	for name, tt := range map[string]struct{ doc, plain string }{
		"JSON that mentions it": {`{"x": "%TAG", "a": ` + list + `}`, `{"x": "%TAX", "a": ` + list + `}`},
	} {
		t.Run(name, func(t *testing.T) {
			read := func(doc string) uint64 {
				data := []byte(doc)
				var before, after runtime.MemStats
				runtime.ReadMemStats(&before)
				var root yaml.Node
				err := ReadNode(data, &root)
				runtime.ReadMemStats(&after)
				require.NoError(t, err)
				return after.TotalAlloc - before.TotalAlloc
			}
			assert.InEpsilon(t, read(tt.plain), read(tt.doc), 0.1)
		})
	}
}

// An ordinary document costs what the library's own reading of it does.
func TestReadNodeAllocatesNothingOfItsOwn(t *testing.T) {
	for name, doc := range map[string]string{
		"small": "a: {b: [1, 2], c: !!str 3}\n",
		"large": manyKeys(1000, -1) + "percent: 100%\n",
		"marks": "o: {&m <<: {x: 1}}\nv: [" + strings.Repeat("<<, *m , ", 500) + "a]\nk: {*m : 1}\n",
	} {
		t.Run(name, func(t *testing.T) {
			data := []byte(doc)
			library := testing.AllocsPerRun(10, func() {
				var root yaml.Node
				checked = yaml.Unmarshal(data, &root)
			})
			require.NoError(t, checked)
			ours := testing.AllocsPerRun(10, func() {
				var root yaml.Node
				checked = ReadNode(data, &root)
			})
			require.NoError(t, checked)
			// The library's count varies by one or two from run to run.
			assert.InDelta(t, library, ours, 5)
		})
	}
}

// mergeTagged counts the scalars under n that hold the tag of a merge key, apart
// for those that are a key of a mapping and those that are not.
func mergeTagged(n *yaml.Node, key bool) (keys, values int) {
	if n.Kind == yaml.ScalarNode && n.Tag == mergeTag {
		if key {
			keys++
		} else {
			values++
		}
	}
	for i, c := range n.Content {
		k, v := mergeTagged(c, n.Kind == yaml.MappingNode && i%2 == 0)
		keys, values = keys+k, values+v
	}
	return keys, values
}

// A `<<` is a merge key only as a key. Anywhere else it is the text written, and
// the tree says so, since the library decides by a node's tag what it is.
func TestReadNodeReadsAMergeMarkThatIsNoKeyAsText(t *testing.T) {
	tests := map[string]struct {
		doc    string
		want   any
		merges int // the keys that merge
	}{
		"a value": {
			doc: `
default: <<
`,
			want: map[string]any{"default": "<<"},
		},
		"an entry of a list": {
			doc: `
enum:
  - <<
  - a
`,
			want: map[string]any{"enum": []any{"<<", "a"}},
		},
		"an entry of a list in brackets": {
			doc: `
enum: [<<, a]
`,
			want: map[string]any{"enum": []any{"<<", "a"}},
		},
		"inside an example": {
			doc: `
example: {text: <<, lists: [[<<]], deep: {a: {b: <<}}}
`,
			want: map[string]any{"example": map[string]any{
				"text":  "<<",
				"lists": []any{[]any{"<<"}},
				"deep":  map[string]any{"a": map[string]any{"b": "<<"}},
			}},
		},
		"the whole document": {
			doc: `
<<
`,
			want: "<<",
		},
		"the entries of a document that is a list": {
			doc: `
- <<
- [<<]
`,
			want: []any{"<<", []any{"<<"}},
		},
		"a tag written out": {
			doc: `
a: !!merge <<
b: !!merge x
c: !<tag:yaml.org,2002:merge> y
`,
			want: map[string]any{"a": "<<", "b": "x", "c": "y"},
		},
		"beside a key that merges": {
			doc: `
base: &base {x: 1}
other: &other {z: 2}
one:
  <<: *base
  y: <<
two: {<<: [*base, *other], y: [<<]}
`,
			want: map[string]any{
				"base":  map[string]any{"x": 1},
				"other": map[string]any{"z": 2},
				"one":   map[string]any{"x": 1, "y": "<<"},
				"two":   map[string]any{"x": 1, "z": 2, "y": []any{"<<"}},
			},
			merges: 2,
		},
		"an alias of a key that merges": {
			doc: `
one:
  &mark <<: {x: 1}
value: *mark
list: [*mark]
`,
			want: map[string]any{
				"one":   map[string]any{"x": 1},
				"value": "<<",
				"list":  []any{"<<"},
			},
			merges: 1,
		},
		"an alias of a key that merges, used as a key": {
			doc: `
one:
  &mark <<: {x: 1}
text: {*mark : kept}
mixed: {200: ok, *mark : kept}
`,
			want: map[string]any{
				"one":   map[string]any{"x": 1},
				"text":  map[string]any{"<<": "kept"},
				"mixed": map[any]any{200: "ok", "<<": "kept"},
			},
			merges: 1,
		},
		"an alias of a key that merges by its tag alone": {
			doc: `
one:
  &mark !!merge x: {y: 1}
value: *mark
`,
			want: map[string]any{
				"one":   map[string]any{"y": 1},
				"value": "x",
			},
			merges: 1,
		},
		"a value with an anchor that a value and a key name": {
			doc: `
value: &mark <<
again: *mark
object: {*mark : 1}
`,
			want: map[string]any{
				"value":  "<<",
				"again":  "<<",
				"object": map[string]any{"<<": 1},
			},
		},
		"text in quotes or with the tag of a string": {
			doc: `
a: "<<"
b: '<<'
c: !!str <<
d: |-
  <<
`,
			want: map[string]any{"a": "<<", "b": "<<", "c": "<<", "d": "<<"},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			var root yaml.Node
			require.NoError(t, ReadNode([]byte(tt.doc), &root))
			keys, values := mergeTagged(&root, false)
			assert.Equal(t, tt.merges, keys, "keys that merge")
			assert.Zero(t, values, "scalars that are no key and hold the tag of a merge key")

			var got any
			require.NoError(t, root.Decode(&got))
			assert.Equal(t, tt.want, got)
		})
	}
}

// An alias of a merge key becomes a scalar where the alias stood, as a value and
// as a key, and the key it named still merges.
func TestReadNodeGivesAnAliasOfAMergeKeyItsOwnScalar(t *testing.T) {
	var root yaml.Node
	require.NoError(t, ReadNode([]byte(`one:
  &mark <<: {x: 1}
value: *mark # kept
object:
  *mark : 1
`), &root))
	object := root.Content[0]
	key, value, aliasKey := object.Content[1].Content[0], object.Content[3], object.Content[5].Content[0]
	assert.Equal(t, yaml.Node{
		Kind: yaml.ScalarNode, Tag: mergeTag, Value: "<<", Anchor: "mark", Line: 2, Column: 3,
	}, *key)
	assert.Equal(t, yaml.Node{
		Kind: yaml.ScalarNode, Tag: strTag, Value: "<<", Line: 3, Column: 8, LineComment: "# kept",
	}, *value)
	assert.Equal(t, yaml.Node{
		Kind: yaml.ScalarNode, Tag: strTag, Value: "<<", Line: 5, Column: 3,
	}, *aliasKey)
}

// The library reads a list or an object as what it is whatever its tag, so one
// tagged as a merge key keeps the tag, and so does an alias of one.
func TestReadNodeLeavesAListOrAnObjectTaggedAsAMergeKey(t *testing.T) {
	var root yaml.Node
	require.NoError(t, ReadNode([]byte(`
object: &object !!merge {x: 1}
list: &list !!merge [x]
again: [*object, *list]
`), &root))
	entries := root.Content[0].Content
	assert.Equal(t, yaml.MappingNode, entries[1].Kind)
	assert.Equal(t, mergeTag, entries[1].Tag)
	assert.Equal(t, yaml.SequenceNode, entries[3].Kind)
	assert.Equal(t, mergeTag, entries[3].Tag)
	for _, alias := range entries[5].Content {
		assert.Equal(t, yaml.AliasNode, alias.Kind)
		assert.Empty(t, alias.Tag)
	}

	var got any
	require.NoError(t, root.Decode(&got))
	object, list := map[string]any{"x": 1}, []any{"x"}
	assert.Equal(t, map[string]any{"object": object, "list": list, "again": []any{object, list}}, got)
}

// The library keeps the directives with what it read of the stream, and a node
// that holds nothing of a stream has none.
func TestTagDirectivesOfANodeWithNoStream(t *testing.T) {
	assert.Empty(t, tagDirectives(nil))
	assert.Empty(t, tagDirectives(&yaml.Node{Kind: yaml.DocumentNode}))

	stream := streamNode(strings.NewReader("%TAG !e! tag:example.com,2026:\n--- !e!a 1\n"))
	require.NotNil(t, stream)
	directives := tagDirectives(stream)
	require.Len(t, directives, 1)
	assert.Equal(t, "!e!", directives[0].Handle)
	assert.Equal(t, "tag:example.com,2026:", directives[0].Prefix)
}
