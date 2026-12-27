package validator

import (
	"encoding/json"
	"io/fs"
	"math"
	"math/big"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// aliasedText is a document whose text is small and whose written form is not:
// one long text, named once and used by alias count times. Each $ref in refs
// becomes a property of the schema H.
func aliasedText(length, count int, refs ...string) string {
	var b strings.Builder
	b.WriteString("openapi: 3.0.3\ninfo: {title: t, version: '1'}\npaths: {}\n")
	b.WriteString("x-text: &text " + strings.Repeat("a", length) + "\n")
	b.WriteString("x-uses: [" + strings.TrimSuffix(strings.Repeat("*text,", count), ",") + "]\n")
	b.WriteString("components:\n  schemas:\n    Pet: {type: object, properties: {id: {type: string}}}\n    H:\n      type: object\n      properties:\n")
	for i, ref := range refs {
		b.WriteString("        p" + string(rune('a'+i)) + ": {$ref: '" + ref + "'}\n")
	}
	return b.String()
}

// A reference that names no component is looked for in the document as it is
// written, and a YAML alias is written out at each use. The text of a document
// does not bound that, so the size is measured first, and a document that
// passes the limit is not written: each such reference is reported as one that
// could not be confirmed, and a component named as written still resolves.
func TestARefThatNamesNoComponentDoesNotWriteOutEveryAlias(t *testing.T) {
	spec := aliasedText(100_000, 1_000,
		"#/components/schemas/Pet",
		"#/components/schemas/Missing",
		"#/components/schemas/Pet/properties/id",
	)
	require.Less(t, len(spec), 200_000)
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	require.NoError(t, err)

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	result, err := ValidateWithOptions(WithParsed(*parsed))
	runtime.ReadMemStats(&after)
	require.NoError(t, err)

	var unconfirmed []string
	for _, e := range result.Errors {
		assert.NotContains(t, e.Message, "does not resolve", "a reference nothing looked for is not known to be dangling")
		if strings.Contains(e.Message, "cannot be confirmed") {
			unconfirmed = append(unconfirmed, e.Path+": "+e.Message)
		}
	}
	require.Len(t, unconfirmed, 2, "%v", unconfirmed)
	assert.Equal(t, "components.schemas.H.properties.pb: $ref '#/components/schemas/Missing' cannot be confirmed: "+
		"it names no component, and the document could not be written out and searched for it: "+
		"it is too large or too deeply nested (the limit is 64 MiB written), or it holds a value that has no written form", unconfirmed[0])
	assert.Contains(t, unconfirmed[1], "'#/components/schemas/Pet/properties/id' cannot be confirmed")

	assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(16<<20), "the document was written out")
}

// Below the limit nothing changes: the same references, with the text used few
// enough times, are followed and the dangling one is called dangling.
func TestARefThatNamesNoComponentIsFollowedBelowTheLimit(t *testing.T) {
	spec := aliasedText(1_000, 100,
		"#/components/schemas/Pet",
		"#/components/schemas/Missing",
		"#/components/schemas/Pet/properties/id",
	)
	errs := validationErrors(t, spec)
	require.Len(t, errs, 1, "%v", errs)
	assert.Contains(t, errs[0], "$ref '#/components/schemas/Missing' does not resolve to a location in the document")
}

// The limit is on the written form: a document one byte within it is written
// and searched, and one byte past it is not written at all.
func TestRefIndexWritesNoDocumentPastItsLimit(t *testing.T) {
	doc := map[string]any{"a": map[string]any{"b": strings.Repeat("x", 100)}}
	data, err := json.Marshal(doc)
	require.NoError(t, err)

	within := newRefIndex(doc, 0)
	within.limit = len(data)
	assert.True(t, within.resolves("#/a/b"))
	assert.False(t, within.resolves("#/a/c"))
	assert.False(t, within.unconfirmed())

	past := newRefIndex(doc, 0)
	past.limit = len(data) - 1
	past.components["#/c"] = true
	assert.True(t, past.resolves("#/c"), "a component named as written needs no walk")
	assert.False(t, past.unconfirmed(), "nothing has asked for the document yet")
	assert.False(t, past.resolves("#/a/b"), "an unconfirmed pointer is not accepted")
	assert.True(t, past.unconfirmed())
	assert.Nil(t, past.written)
	assert.False(t, past.resolves("#/a/b"))

	// What reads a parameter through the index stands down, as it does for a
	// document that cannot be written.
	assert.Nil(t, past.addInlineParameter(nil, "#/a"))
	assert.False(t, past.namesNonParameter(nil, "#/a"))
}

// A value held once and used many times is written at each use, so it is
// counted at each use, and what is not a parser type is counted to the byte.
func TestWrittenSizeCountsASharedValueAtEachUse(t *testing.T) {
	text := strings.Repeat("x", 40)
	shared := map[string]any{"k": text, "": []any{}}
	var noMap map[string]any
	var noList []any
	var noText *string
	doc := []any{
		shared, shared, []any{shared}, text, &text, &text,
		nil, noMap, noList, noText, map[string]any{}, true, false,
		-12, uint8(7), 1.5, json.Number("12.50"), []byte("abcd"), []byte{}, [2]int{1, 2},
		map[int]string{12: "a"}, map[any]any{"k": 1},
		struct {
			Named   string `json:"named,omitempty"`
			Plain   int
			Zero    string `json:"zero,omitempty"`
			hidden  string
			Spelled bool           `json:"-"`
			Extra   map[string]any `json:"-"`
		}{Named: "n", Plain: 3, hidden: text, Spelled: true},
	}
	written := []any{
		shared, shared, []any{shared}, text, &text, &text,
		nil, noMap, noList, noText, map[string]any{}, true, false,
		-12, uint8(7), 1.5, json.Number("12.50"), []byte("abcd"), []byte{}, [2]int{1, 2},
		map[int]string{12: "a"}, map[string]any{"k": 1},
		map[string]any{"named": "n", "Plain": 3},
	}
	data, err := json.Marshal(written)
	require.NoError(t, err)

	size, within := writtenSize(doc, math.MaxInt)
	assert.True(t, within)
	assert.Equal(t, len(data), size, "%s", data)

	// Whatever the limit, the count is within it only when all of it is: one
	// that stops on reaching the limit exactly has not counted what follows.
	for limit := range len(data) + 2 {
		_, within = writtenSize(doc, limit)
		require.Equal(t, limit >= len(data), within, "limit %d of %d", limit, len(data))
	}
}

// A map tagged "-" is what a parser type keeps its unknown keys in, and its
// MarshalJSON writes them beside the fields.
func TestWrittenSizeCountsTheKeysATypeWritesItself(t *testing.T) {
	doc := &parser.OAS3Document{
		OpenAPI: "3.1.0",
		Info:    &parser.Info{Title: "t", Version: "1", Extra: map[string]any{"x-a": []any{"b", 1}}},
		Paths: parser.Paths{"/p": &parser.PathItem{Get: &parser.Operation{
			Responses: &parser.Responses{
				Codes: map[string]*parser.Response{"200": {Description: "d"}, "404": {Description: "e"}},
				Extra: map[string]any{"x-r": 1},
			},
		}}},
		Components: &parser.Components{Schemas: map[string]*parser.Schema{
			"Pet": {Discriminator: &parser.Discriminator{PropertyName: "kind", Mapping: map[string]string{"cat": "#/components/schemas/Cat"}}},
		}},
		Extra: map[string]any{"x-first": "1", "x-second": map[string]any{"k": "v"}},
	}
	data, err := json.Marshal(doc)
	require.NoError(t, err)
	size, within := writtenSize(doc, math.MaxInt)
	assert.True(t, within)
	assert.Equal(t, len(data), size, "%s", data)
}

// The count stops as soon as the limit is passed, so measuring costs no more
// than the limit allows whatever the value would come to.
func TestWrittenSizeStopsAtTheLimit(t *testing.T) {
	level := any(strings.Repeat("x", 100))
	for range 60 {
		level = []any{level, level}
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, within := writtenSize(level, 1<<20)
	runtime.ReadMemStats(&after)
	assert.False(t, within)
	assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(1<<20))
}

// A text is counted as encoding/json writes it, escapes included: a text of
// control characters is written six times its length.
func TestWrittenSizeOfATextIsItsJSONLength(t *testing.T) {
	check := func(text string) {
		data, err := json.Marshal(text)
		require.NoError(t, err)
		if size, _ := writtenSize(text, math.MaxInt); size != len(data) {
			require.Equal(t, len(data), size, "%q", text)
		}
	}
	for r := rune(0); r < 0x3000; r++ {
		check("a" + string(r) + "b")
	}
	for b := range 256 {
		check("a" + string([]byte{byte(b)}) + "b")
		check(string([]byte{0xE2, byte(b), 0xA8}))
	}
	check("")
	check("\uFFFD")
	check(string(utf8.MaxRune) + "\U0001F600")
	check(strings.Repeat("\x01", 100))
}

// A document built in Go may reach itself, through a field its JSON leaves out
// or one it writes. Neither keeps the count going.
func TestWrittenSizeEndsOnAValueThatHoldsItself(t *testing.T) {
	yes := true
	boolean := &parser.Schema{BoolForm: &yes}
	boolean.Not = boolean
	for _, form := range []bool{true, false} {
		boolean.BoolForm = &form
		holder := &parser.Schema{Not: boolean}
		data, err := json.Marshal(holder)
		require.NoError(t, err)
		size, within := writtenSize(holder, math.MaxInt)
		assert.True(t, within)
		assert.Equal(t, len(data), size, "%s", data)
	}

	loop := &parser.Schema{Type: "object"}
	loop.Properties = map[string]*parser.Schema{"self": loop}
	size, within := writtenSize(loop, math.MaxInt)
	assert.True(t, within)
	assert.Less(t, size, 100)

	list := []any{nil}
	list[0] = list
	_, within = writtenSize(list, math.MaxInt)
	assert.True(t, within)

	held := map[string]any{}
	held["self"] = held
	_, within = writtenSize(held, math.MaxInt)
	assert.True(t, within)
}

// A parser type's JSON form is decided by its own methods, and the count has
// to be no less than what they write, or a document is written that should not
// be, and not far over it, or a reference in an ordinary large document is
// refused. Every committed document is held to both.
func TestWrittenSizeIsNearTheJSONOfEveryCommittedDocument(t *testing.T) {
	var files []string
	require.NoError(t, filepath.WalkDir("../testdata", func(path string, entry fs.DirEntry, err error) error {
		if ext := filepath.Ext(path); err == nil && !entry.IsDir() && (ext == ".yaml" || ext == ".json") {
			files = append(files, path)
		}
		return err
	}))
	checked := 0
	for _, file := range files {
		if info, err := os.Stat(file); testing.Short() && (err != nil || info.Size() > 1<<20) {
			continue // a downloaded corpus document, which takes seconds
		}
		parsed, err := parser.ParseWithOptions(parser.WithFilePath(file))
		if err != nil || parsed.Document == nil {
			continue
		}
		data, err := json.Marshal(parsed.Document)
		if err != nil {
			continue
		}
		size, within := writtenSize(parsed.Document, math.MaxInt)
		require.True(t, within)
		assert.GreaterOrEqual(t, size, len(data), "%s: counted %d, written %d", file, size, len(data))
		assert.LessOrEqual(t, float64(size), 1.05*float64(len(data))+64, "%s: counted %d, written %d", file, size, len(data))
		checked++
	}
	assert.Greater(t, checked, 150)
}

// Which fields of a type are written is read from its tags once, not at each
// value of the type: a document holds thousands of schemas.
func TestWrittenSizeReadsAStructTypeOnce(t *testing.T) {
	schemas := make([]*parser.Schema, 10_000)
	for i := range schemas {
		schemas[i] = &parser.Schema{Type: "string"}
	}
	allocs := testing.AllocsPerRun(5, func() {
		_, within := writtenSize(schemas, math.MaxInt)
		require.True(t, within)
	})
	assert.Less(t, allocs, 100.0)
}

// A parser type writes itself through its own MarshalJSON and hands the bytes
// to the type that holds it, so a long text under many nested schemas is copied
// once for each of them: the JSON is small and writing it is not. Such a
// document is not written either.
func TestARefThatNamesNoComponentDoesNotCopyATextAtEveryDepth(t *testing.T) {
	const depth = 1_000
	spec := "openapi: 3.0.3\ninfo: {title: t, version: '1'}\npaths: {}\ncomponents:\n  schemas:\n" +
		"    H: {$ref: '#/components/schemas/Missing'}\n" +
		"    Deep: " + strings.Repeat("{not: ", depth) + "{description: " + strings.Repeat("a", 200_000) + "}" + strings.Repeat("}", depth) + "\n"
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	require.NoError(t, err)

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	result, err := ValidateWithOptions(WithParsed(*parsed))
	runtime.ReadMemStats(&after)
	require.NoError(t, err)
	assert.Equal(t, 1, countMessages(result, "'#/components/schemas/Missing' cannot be confirmed"))
	assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(64<<20), "the document was written out")
}

// The same text under a few schemas is an ordinary document, and so is a small
// document however deep: both are written and searched.
func TestWrittenSizeHoldsDepthAgainstALargeDocumentOnly(t *testing.T) {
	nested := func(depth, length int) *parser.Schema {
		schema := &parser.Schema{Description: strings.Repeat("a", length)}
		for range depth {
			schema = &parser.Schema{Not: schema}
		}
		return schema
	}
	within := func(depth, length int) bool {
		return counted(t, nested(depth, length), maxWrittenBytes).within
	}
	assert.True(t, within(writtenDepth-2, 4<<20))
	assert.False(t, within(writtenDepth+2, 4<<20))
	assert.True(t, within(500, writtenShallow/20), "a small document may be deep")
	assert.False(t, within(500, writtenShallow), "32 MiB may be copied for a document under 1 MiB, and this copies 500")

	// Whatever its depth, a document copies no more than the limit allows, and
	// the count ends there.
	count := counted(t, nested(writtenCopies+2, maxWrittenBytes-1024), maxWrittenBytes)
	assert.False(t, count.within)
	assert.GreaterOrEqual(t, count.left, 0, "the JSON is within its own limit")
	assert.Negative(t, count.copies)
	assert.True(t, counted(t, nested(writtenCopies-2, maxWrittenBytes-1024), maxWrittenBytes).within)
}

// JSON cannot write a NaN, so a document holding one is written as YAML, which
// indents each line by its depth: a list of short entries a thousand lists deep
// is a thousand times its JSON. The limit is on the form that is written.
func TestARefThatNamesNoComponentDoesNotWriteDeepYAML(t *testing.T) {
	const depth = 1_000
	deep := func(nan string) string {
		return "openapi: 3.1.0\ninfo: {title: t, version: '1'}\npaths: {}\n" +
			"x-deep: " + strings.Repeat("[", depth) + strings.TrimSuffix(strings.Repeat("1,", 30_000), ",") + strings.Repeat("]", depth) + "\n" +
			"components:\n  schemas:\n    N: {type: number, enum: [" + nan + "]}\n    H: {$ref: '#/components/schemas/Missing'}\n"
	}
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(deep(".nan"))))
	require.NoError(t, err)

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	result, err := ValidateWithOptions(WithParsed(*parsed))
	runtime.ReadMemStats(&after)
	require.NoError(t, err)
	assert.Equal(t, 1, countMessages(result, "'#/components/schemas/Missing' cannot be confirmed"))
	assert.Equal(t, 0, countMessages(result, "does not resolve"))
	assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(32<<20), "the document was written out")

	// The same document without the NaN is written as JSON, which has no
	// indentation, and searched.
	parsed, err = parser.ParseWithOptions(parser.WithBytes([]byte(deep("1"))))
	require.NoError(t, err)
	result, err = ValidateWithOptions(WithParsed(*parsed))
	require.NoError(t, err)
	assert.Equal(t, 1, countMessages(result, "'#/components/schemas/Missing' does not resolve"))
}

// A document JSON refuses is written as YAML, which costs far more for the
// same value, so it is held to a share of the limit.
func TestRefIndexHoldsTheYAMLFormToAShareOfTheLimit(t *testing.T) {
	doc := map[string]any{"n": math.NaN(), "a": []any{[]any{[]any{"b", "c"}}}}
	count := counted(t, doc, math.MaxInt)
	require.Greater(t, count.asYAML(), count.written)

	within := newRefIndex(doc, 0)
	within.limit = count.asYAML() * writtenAsYAML
	assert.True(t, within.resolves("#/a/0/0/1"))
	assert.False(t, within.unconfirmed())

	past := newRefIndex(doc, 0)
	past.limit = (count.asYAML() - 1) * writtenAsYAML
	assert.False(t, past.resolves("#/a/0/0/1"))
	assert.True(t, past.unconfirmed())

}

// A parser type that writes itself as YAML writes everything below it and
// reads it back, as its JSON form copies it, so the YAML form is counted by
// the bytes copied: a few kilobytes of text under thirty nested callbacks,
// whose operations write `security: []` themselves, took 9 s and 3.9 GB.
func TestARefThatNamesNoComponentDoesNotWriteNestedYAML(t *testing.T) {
	const depth = 30
	var b strings.Builder
	b.WriteString("openapi: 3.1.0\ninfo: {title: t, version: '1'}\n")
	b.WriteString("x-list: &list [" + strings.TrimSuffix(strings.Repeat("1,", 1_000), ",") + "]\n")
	b.WriteString("components:\n  schemas:\n    N: {type: number, enum: [.nan]}\n    H: {$ref: '#/components/schemas/Missing'}\n")
	b.WriteString("paths:\n  /p:\n    post:\n      security: []\n      responses: {'200': {description: d}}\n")
	indent := "      "
	for range depth {
		b.WriteString(indent + "callbacks:\n" + indent + "  cb:\n" + indent + "    '{$request.body#/url}':\n" + indent + "      post:\n")
		indent += "        "
		b.WriteString(indent + "security: []\n" + indent + "responses: {'200': {description: d}}\n")
	}
	b.WriteString(indent + "x-uses: [" + strings.TrimSuffix(strings.Repeat("*list,", 40), ",") + "]\n")
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(b.String())))
	require.NoError(t, err)
	require.Less(t, len(b.String()), 32_000)

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	result, err := ValidateWithOptions(WithParsed(*parsed))
	runtime.ReadMemStats(&after)
	require.NoError(t, err)
	assert.Equal(t, 1, countMessages(result, "'#/components/schemas/Missing' cannot be confirmed"))
	assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(64<<20), "the document was written out")
}

// A value that holds itself has no written form, and neither encoder is asked
// for one: each parser type starts an encoder of its own, so nothing notices
// the cycle and it is followed until the stack is spent, which ends the
// process. The document is one that cannot be written, and a pointer into it
// is not confirmed.
func TestRefIndexGivesNoEncoderAValueThatHoldsItself(t *testing.T) {
	loop := &parser.Schema{Type: "object"}
	loop.Properties = map[string]*parser.Schema{"self": loop}
	doc := &parser.OAS3Document{
		OpenAPI:    "3.1.0",
		Info:       &parser.Info{Title: "t", Version: "1"},
		Components: &parser.Components{Schemas: map[string]*parser.Schema{"Loop": loop, "H": {Ref: "#/components/schemas/Missing"}}},
	}
	x := newRefIndex(doc, 0)
	assert.False(t, x.resolves("#/components/schemas/Loop/properties/self"))
	assert.True(t, x.unconfirmed())
}

// A caller's own type is free to panic when it is asked to write itself, and
// the count asks it. The document is then one that cannot be written, as it is
// when the encoder meets the same panic.
func TestRefIndexSurvivesAValueThatPanicsWhenWritten(t *testing.T) {
	for name, value := range map[string]any{"as JSON": panicsAsJSON{}, "as text": panicsAsText{}} {
		t.Run(name, func(t *testing.T) {
			x := newRefIndex(map[string]any{"a": 1, "x-p": value}, 0)
			assert.False(t, x.resolves("#/a"))
			assert.True(t, x.unconfirmed())
			assert.False(t, x.resolves("#/a"))
		})
	}
}

type (
	panicsAsJSON struct{}
	panicsAsText struct{}
)

func (panicsAsJSON) MarshalJSON() ([]byte, error) { panic("boom") }
func (panicsAsText) MarshalText() ([]byte, error) { panic("boom") }

// writtenSize is about how many bytes doc comes to as JSON, and whether writing
// it is within limit.
func writtenSize(doc any, limit int) (size int, within bool) {
	count := countWritten(doc, limit)
	return count.written, count.within
}

// Several rules ask about one reference, and a pointer may be as long as the
// document allows, so each is followed once: 6,000 parameters naming one
// 10 KB pointer took 8.7 s.
func TestRefIndexFollowsAReferenceOnce(t *testing.T) {
	x := newRefIndex(map[string]any{"a": map[string]any{"b": 1}}, 0)
	target, ok := x.lookup("#/a")
	require.True(t, ok)
	assert.False(t, x.resolves("#/c"))

	// What is asked again is answered from what was found, the miss too.
	x.written = map[string]any{"c": 1}
	again, ok := x.lookup("#/a")
	require.True(t, ok)
	assert.Equal(t, target, again)
	assert.False(t, x.resolves("#/c"))
	assert.False(t, x.resolves("#/a/b"), "a reference not asked before is followed")
}

// The count meets a NaN before any encoder does, so JSON is not asked to write
// a document only to refuse it at the end: here eight megabytes that YAML is
// not given either.
func TestRefIndexDoesNotWriteJSONItKnowsWillBeRefused(t *testing.T) {
	text := strings.Repeat("a", 100_000)
	uses := make([]any, 80)
	for i := range uses {
		uses[i] = text
	}
	for name, number := range map[string]any{"NaN": math.NaN(), "infinity": math.Inf(-1), "float32": float32(math.Inf(1))} {
		t.Run(name, func(t *testing.T) {
			x := newRefIndex(map[string]any{"uses": uses, "z": number}, 0)
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			found := x.resolves("#/uses/0")
			runtime.ReadMemStats(&after)
			assert.False(t, found)
			assert.True(t, x.unconfirmed())
			assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(1<<20))
		})
	}
	assert.False(t, counted(t, []any{1.5, float32(2)}, math.MaxInt).notJSON)
	assert.True(t, counted(t, []any{math.NaN(), 1.5}, math.MaxInt).notJSON)
}

// counted is the count of doc.
func counted(_ *testing.T, doc any, limit int) *writtenCount {
	return countWritten(doc, limit)
}

// What YAML adds is counted for each line: one for each member and list entry,
// and those a text is broken into.
func TestWrittenCountAddsTheIndentationOfYAML(t *testing.T) {
	flat := counted(t, map[string]any{"a": 1, "b": "x"}, math.MaxInt)
	assert.Equal(t, flat.written+2*yamlIndent, flat.asYAML())

	nested := counted(t, map[string]any{"a": []any{1, []any{2, 3}}}, math.MaxInt)
	assert.Equal(t, nested.written+(1+2*2+2*3)*yamlIndent, nested.asYAML())

	text := counted(t, []any{strings.Repeat("a\n", 10)}, math.MaxInt)
	assert.Equal(t, text.written+(1+10)*yamlIndent, text.asYAML())

	long := counted(t, []any{strings.Repeat("a ", 10*yamlLine)}, math.MaxInt)
	assert.Equal(t, long.written+(1+20)*yamlIndent, long.asYAML())

	// A key is a text like any other, and one of several lines is written as
	// a block.
	key := counted(t, []any{map[string]any{strings.Repeat("a\n", 10) + strings.Repeat("b", 2*yamlLine): 1}}, math.MaxInt)
	assert.Equal(t, key.written+(1+2*(1+10+2))*yamlIndent, key.asYAML())

	// Under parser types the form is counted by the bytes copied.
	typed := counted(t, &parser.Schema{Not: &parser.Schema{Type: "string"}}, math.MaxInt)
	assert.Greater(t, typed.copied, typed.written)
	assert.Equal(t, typed.copied+(1+2)*yamlIndent, typed.asYAML())

	// What follows a nested value is no deeper than what came before it.
	after := counted(t, []any{[]any{1}, 2, map[string]any{"k": 1}, 3, parser.Schema{Type: "string"}, 4}, math.MaxInt)
	assert.Equal(t, after.written+(6+2+2+2)*yamlIndent, after.asYAML()-max(after.copied-after.written, 0))
	assert.Zero(t, after.depth)
	assert.Zero(t, after.levels)
}

// A date written unquoted in YAML is read as a time, which writes itself as
// text, and so does any other type of a caller's own. Each is counted by what
// its method writes, not by its fields.
func TestWrittenSizeCountsWhatATypeWritesItself(t *testing.T) {
	date := time.Date(2001, 1, 2, 3, 4, 5, 6, time.FixedZone("x", 3600))
	number := big.NewInt(1).Lsh(big.NewInt(1), 4_000)
	doc := []any{
		date, &date, number, *number, []big.Int{*number}, netip.MustParseAddr("192.0.2.1"), []*big.Int{nil},
		json.RawMessage(`{"a":[1,2]}`), selfJSON{}, &selfJSON{}, selfText{}, []selfText{{}},
		pointerJSON{Kept: "k"}, &pointerJSON{}, []pointerJSON{{}}, pointerText{Kept: "k"}, &pointerText{}, []pointerText{{}},
	}
	data, err := json.Marshal(doc)
	require.NoError(t, err)
	require.Greater(t, len(data), 2_000)
	size, within := writtenSize(doc, math.MaxInt)
	assert.True(t, within)
	assert.Equal(t, len(data), size, "%s", data)

	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`
openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
x-dates: [2001-01-02, 2001-01-02T03:04:05.123456789+01:00]
`)))
	require.NoError(t, err)
	data, err = json.Marshal(parsed.Document)
	require.NoError(t, err)
	size, _ = writtenSize(parsed.Document, math.MaxInt)
	assert.Equal(t, len(data), size, "%s", data)
}

// A number is counted as encoding/json writes it, which is in full between
// 1e-6 and 1e21.
func TestWrittenSizeOfANumberIsItsJSONLength(t *testing.T) {
	for _, number := range []float64{0, 1, -1.5, 1e20, 1e21, 1e22, -1e21, 1e-6, 1e-7, 9.99e-7, 1e-10, 1.5e300, 5e-324, 123456789.125, 1e100} {
		data, err := json.Marshal(number)
		require.NoError(t, err)
		size, _ := writtenSize(number, math.MaxInt)
		assert.Equal(t, len(data), size, "%s", data)

		narrow := float32(number)
		if math.IsInf(float64(narrow), 0) {
			continue
		}
		data, err = json.Marshal(narrow)
		require.NoError(t, err)
		size, _ = writtenSize(narrow, math.MaxInt)
		assert.Equal(t, len(data), size, "float32 %s", data)
	}
}

// A list that begins where a longer one does is another list: one built from
// its own beginnings is not a list that holds itself.
func TestWrittenSizeTellsAListFromItsOwnBeginning(t *testing.T) {
	list := make([]any, 12)
	for i := range list {
		list[i] = list[:i]
	}
	data, err := json.Marshal(list)
	require.NoError(t, err)
	size, within := writtenSize(list, math.MaxInt)
	assert.True(t, within)
	assert.Equal(t, len(data), size)
}

// A reference that ends in a slash and could not be looked for is unconfirmed
// like any other: nothing found its name to be empty.
func TestAnUnconfirmedRefIsNotSaidToNameAnEmptySchema(t *testing.T) {
	spec := aliasedText(100_000, 1_000, "#/x-named/", "other.yaml#/definitions/") + "x-named: {'': {type: string}}\n"
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	require.NoError(t, err)
	result, err := ValidateWithOptions(WithParsed(*parsed))
	require.NoError(t, err)
	assert.Equal(t, 1, countMessages(result, "empty schema name"))
	assert.Equal(t, 1, countMessages(result, `"other.yaml#/definitions/" references an empty schema name`),
		"a reference into another document was never one to look for here")
	assert.Equal(t, 1, countMessages(result, "'#/x-named/' cannot be confirmed"))

	small := aliasedText(10, 1, "#/x-named/", "#/x-other/") + "x-named: {'': {type: string}}\n"
	parsed, err = parser.ParseWithOptions(parser.WithBytes([]byte(small)))
	require.NoError(t, err)
	result, err = ValidateWithOptions(WithParsed(*parsed))
	require.NoError(t, err)
	assert.Equal(t, 1, countMessages(result, "empty schema name"))
	assert.Equal(t, 1, countMessages(result, `"#/x-other/" references an empty schema name`))
}

// countMessages is how many errors of result hold text.
func countMessages(result *ValidationResult, text string) int {
	count := 0
	for _, e := range result.Errors {
		if strings.Contains(e.Message, text) {
			count++
		}
	}
	return count
}

// selfJSON and selfText write themselves from a value, and pointerJSON and
// pointerText from a pointer only, which the encoder uses where it can take the
// address: in a list, and not in an interface.
type (
	selfJSON    struct{ Kept string }
	selfText    struct{ Kept string }
	pointerJSON struct{ Kept string }
	pointerText struct{ Kept string }
)

func (selfJSON) MarshalJSON() ([]byte, error)     { return []byte(`{"self":"json"}`), nil }
func (selfText) MarshalText() ([]byte, error)     { return []byte(`self "text"`), nil }
func (*pointerJSON) MarshalJSON() ([]byte, error) { return []byte(`[1,2,3,4,5,6,7,8,9]`), nil }
func (*pointerText) MarshalText() ([]byte, error) { return []byte(`pointer <text>`), nil }

// Why a document was not written is one answer. A count that stops at its limit
// has not seen what lies past it, so with a value that holds itself beside one
// too large to write, which it met first is the order a map was ranged in, and
// the message may not depend on that.
func TestAnUnwrittenDocumentGivesOneMessageWhateverTheCountMetFirst(t *testing.T) {
	text := strings.Repeat("a", 1<<20)
	uses := make([]any, 70)
	for i := range uses {
		uses[i] = text
	}
	messages := map[string]bool{}
	for range 50 {
		loop := map[string]any{}
		loop["self"] = loop
		doc := &parser.OAS3Document{
			OpenAPI:    "3.1.0",
			Info:       &parser.Info{Title: "t", Version: "1"},
			Components: &parser.Components{Schemas: map[string]*parser.Schema{"H": {Ref: "#/components/schemas/Missing"}}},
			Extra:      map[string]any{"x-loop": loop, "x-uses": uses, "x-panics": panicsAsJSON{}},
		}
		result, err := ValidateWithOptions(WithParsed(parser.ParseResult{Document: doc, Version: "3.1.0", OASVersion: parser.OASVersion310}))
		require.NoError(t, err)
		for _, e := range result.Errors {
			if strings.Contains(e.Message, "#/components/schemas/Missing") {
				messages[e.Message] = true
			}
		}
	}
	require.Len(t, messages, 1, "%v", messages)
	for message := range messages {
		assert.Contains(t, message, "cannot be confirmed")
	}
}

// A document no encoder can write, for a reason only the encoder finds, is
// unconfirmed like the others.
func TestRefIndexDoesNotConfirmWhatNoEncoderWrites(t *testing.T) {
	x := newRefIndex(map[string]any{"c": make(chan int)}, 0)
	assert.False(t, x.unconfirmed(), "nothing has asked")
	assert.False(t, x.resolves("#/c"))
	assert.True(t, x.unconfirmed())
}

// The count is of what is written, so a number JSON refuses, or a value that
// holds itself, in a place that is not written does not stand in the way: a
// field of a caller's own type tagged "-", or what an OAS 2.0 discriminator
// holds beside the name it is written as.
func TestWrittenCountLeavesOutWhatIsNotWritten(t *testing.T) {
	loop := map[string]any{"nan": math.NaN()}
	loop["self"] = loop
	type callers struct {
		Kept   string         `json:"kept"`
		Hidden map[string]any `json:"-"`
	}
	doc := []any{
		&callers{Kept: "k", Hidden: loop},
		&parser.Schema{Discriminator: &parser.Discriminator{PropertyName: "kind", StringForm: true, Extra: loop}},
	}
	data, err := json.Marshal(doc)
	require.NoError(t, err)
	count := counted(t, doc, math.MaxInt)
	assert.Equal(t, len(data), count.written, "%s", data)
	assert.False(t, count.notJSON)
	assert.False(t, count.noWrittenForm)
}

// A small document is offered to JSON even when the count met a number JSON
// refuses, since the count may have met it where JSON does not look, and
// asking costs little at that size.
func TestRefIndexStillAsksJSONForASmallDocument(t *testing.T) {
	x := newRefIndex(map[string]any{"a": 1, "n": math.NaN()}, 0)
	assert.True(t, x.resolves("#/a"), "written as YAML")

	// A key a Responses has no field for is not written when a status code
	// has its name. The count reads it, and the NaN it holds, and JSON writes
	// the document all the same.
	// The key under "j" is one only the JSON form has.
	x = newRefIndex(map[string]any{
		"j": selfJSON{},
		"r": &parser.Responses{
			Codes: map[string]*parser.Response{"200": {Description: "d"}},
			Extra: map[string]any{"200": math.NaN()},
		},
	}, 0)
	require.True(t, counted(t, x.doc, math.MaxInt).notJSON)
	assert.True(t, x.resolves("#/j/self"))

	tree, err := writtenTree(map[string]any{"a": 1}, true, false)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"a": 1.0}, tree)
	_, err = writtenTree(map[string]any{"a": 1}, false, false)
	assert.Error(t, err)
}

// A type of a caller's own is written by encoding/json's rules, which the
// count follows: a field at its zero value is left out only where its tag says
// so, an array of bytes is a list of numbers and only a slice of them is
// base64, what a MarshalJSON returns has its angle brackets and ampersands
// escaped, and a parser type held by value, whose own method the encoder cannot
// call, is written without the keys it has no field for.
func TestWrittenSizeFollowsEncodingJSONForACallersType(t *testing.T) {
	type plain struct {
		Values    [64]bool
		Text      string
		Kept      *int
		List      []int
		Skipped   string          `json:",omitempty"`
		Zero      [2]int          `json:"zero,omitzero"`
		EmptyList []int           `json:"l,omitempty"`
		EmptyMap  map[string]int  `json:"m,omitempty"`
		Off       bool            `json:"off,omitempty"`
		None      float64         `json:"none,omitempty"`
		Count     uint            `json:"count,omitempty"`
		Whole     int             `json:"whole,omitempty"`
		Held      any             `json:"held,omitempty"`
		Inner     struct{ A int } `json:"inner,omitempty"`
		Dash      int             `json:"-,omitempty"` //nolint:staticcheck // a field named "-" is the case
		Hidden    int             `json:"-"`
		Second    []int           `json:"second,omitzero,omitempty"`
	}
	extra := map[string]any{"x-n": 1}
	extra["self"] = extra
	doc := []any{
		&plain{}, plain{}, &plain{EmptyList: []int{}, EmptyMap: map[string]int{}, Zero: [2]int{0, 1}, Second: []int{}, Hidden: 7, Dash: 1},
		&plain{Skipped: "s", EmptyList: []int{0}, EmptyMap: map[string]int{"a": 0}, Off: true, None: 1.5, Count: 2, Whole: -3, Held: 0},
		[4]byte{255, 255, 255, 255}, &[3]uint8{1, 2, 3}, []byte{255, 255, 255, 255},
		json.RawMessage("\"<<<&&&>>> \u2028\u2029 \u00e9\""),
		map[string]any{"s": parser.Schema{Type: "string", Extra: extra}},
		[]parser.ServerVariable{{Default: "d", Extra: map[string]any{"x-v": 1}}},
		map[string]any{"v": parser.ServerVariable{Default: "d", Extra: map[string]any{"x-v": 1}}},
	}
	data, err := json.Marshal(doc)
	require.NoError(t, err)
	count := counted(t, doc, math.MaxInt)
	assert.Equal(t, len(data), count.written, "%s", data)
	assert.False(t, count.noWrittenForm, "the map that holds itself is not written")

	// A parser type's own method writes a field its tag does not let it leave
	// out, and the count has it too.
	for _, own := range []any{
		&parser.Server{}, &parser.Info{}, &parser.ServerVariable{}, &parser.OAS3Document{},
		&parser.Tag{Extra: map[string]any{"x-a": 1}}, &parser.OAS2Document{Extra: map[string]any{"x-a": 1}},
		&parser.Schema{Enum: []any{}, Properties: map[string]*parser.Schema{}, Extra: map[string]any{"x-a": 1}},
		&parser.Discriminator{PropertyName: "p", Mapping: map[string]string{}, Extra: map[string]any{"x-a": 1}},
	} {
		data, err := json.Marshal(own)
		require.NoError(t, err)
		assert.Equal(t, len(data), counted(t, own, math.MaxInt).written, "%s", data)
	}
}

// A parse records that an empty description, or an allowReserved of false, was
// written, and the type writes the key back. The count has it.
func TestWrittenSizeCountsAKeyAFlagWritesBack(t *testing.T) {
	for _, own := range []any{
		&parser.Response{EmptyDescription: true, Extra: map[string]any{"x-a": 1}},
		&parser.Response{EmptyDescription: true, Ref: "#/r"},
		&parser.Encoding{AllowReservedFalse: true, Style: "form"},
		&parser.Encoding{AllowReservedFalse: true, Extra: map[string]any{"x-a": 1}},
		&parser.Response{EmptyDescription: true, Description: "d"},
		&parser.Encoding{AllowReservedFalse: true, AllowReserved: true},
		&parser.Response{Description: "d"},
		&parser.Encoding{ContentType: "text/plain"},
	} {
		data, err := json.Marshal(own)
		require.NoError(t, err)
		assert.Equal(t, len(data), counted(t, own, math.MaxInt).written, "%s", data)
	}
	for _, alone := range []any{
		&parser.Response{EmptyDescription: true},
		&parser.Encoding{AllowReservedFalse: true},
	} {
		data, err := json.Marshal(alone)
		require.NoError(t, err)
		assert.GreaterOrEqual(t, counted(t, alone, math.MaxInt).written, len(data), "%s", data)
	}
}
