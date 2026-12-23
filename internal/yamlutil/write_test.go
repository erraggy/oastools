package yamlutil

import (
	"go/parser"
	"go/token"
	"go/types"
	"maps"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
	"golang.org/x/tools/go/packages"
)

// longKey is a key too long for the library to write on the line of its value.
var longKey = strings.Repeat("k", 200)

// positions are the places a string is written at whose surroundings decide how
// far its text is indented. Each holds the string beside others, so that text
// read past its end or short of it is seen.
var positions = []struct {
	name  string
	place func(s string) any
}{
	{"document", func(s string) any { return s }},
	{"value", func(s string) any { return map[string]any{"a": s, "z": "end"} }},
	{"nested value", func(s string) any {
		return map[string]any{"a": map[string]any{"b": map[string]any{"c": s, "z": "end"}}}
	}},
	{"item", func(s string) any { return map[string]any{"a": []any{s, "end"}} }},
	{"item of a list at the root", func(s string) any { return []any{s, "end"} }},
	{"item of a list in a list", func(s string) any { return []any{[]any{s, s, "end"}} }},
	{"value in an item", func(s string) any {
		return map[string]any{"a": []any{map[string]any{"b": s, "c": s, "z": "end"}}}
	}},
	{"value in an item of a list in a list", func(s string) any {
		return []any{[]any{map[string]any{"b": s, "z": "end"}}}
	}},
	{"value below an item", func(s string) any {
		return []any{map[string]any{"b": map[string]any{"c": s, "z": "end"}}}
	}},
	{"key", func(s string) any { return map[string]any{"a": map[string]any{s + "!": s, "zz": "end"}} }},
	{"key in an item", func(s string) any { return []any{map[string]any{s + "!": s, "zz": "end"}} }},
	{"value under a long key", func(s string) any {
		return map[string]any{longKey: map[string]any{"b": s, "z": "end"}, "z": map[string]any{longKey: s}}
	}},
	{"item under a long key", func(s string) any { return map[string]any{longKey: []any{s, "end"}} }},
}

// eachString calls visit with every string of up to length pieces.
func eachString(length int, visit func(s string)) {
	pieces := []string{"\t", " ", "\n", "a", "-", "|", "\u2028", "\u2029"}
	var extend func(s string, left int)
	extend = func(s string, left int) {
		visit(s)
		if left == 0 {
			return
		}
		for _, piece := range pieces {
			extend(s+piece, left-1)
		}
	}
	extend("", length)
}

func read(t *testing.T, data []byte) (any, error) {
	t.Helper()
	var got any
	err := yaml.Unmarshal(data, &got)
	return got, err
}

// TestMarshalWritesEveryStringReadably also holds Marshal to the library's own
// text wherever that text is read back as it should be.
func TestMarshalWritesEveryStringReadably(t *testing.T) {
	for _, position := range positions {
		t.Run(position.name, func(t *testing.T) {
			corrected := 0
			eachString(3, func(s string) {
				value := position.place(s)
				want, err := yaml.Marshal(value)
				require.NoError(t, err)
				written, err := Marshal(value)
				require.NoError(t, err)
				got, err := read(t, written)
				if err != nil || !assert.ObjectsAreEqual(value, got) {
					require.Failf(t, "not read back", "%q is written as\n%s\nand read as %#v, %v", s, written, got, err)
				}
				if string(want) != string(written) {
					corrected++
					if got, err := read(t, want); err == nil && assert.ObjectsAreEqual(value, got) {
						require.Failf(t, "changed for nothing", "%q is written as\n%s\nand by the library as\n%s", s, written, want)
					}
				}
			})
			assert.Positive(t, corrected, "the library reads every string here: the correction is no longer needed")
		})
	}
}

func TestEncodeNodeKeepsEveryString(t *testing.T) {
	for _, position := range positions {
		t.Run(position.name, func(t *testing.T) {
			eachString(3, func(s string) {
				value := position.place(s)
				node, err := EncodeNode(value)
				require.NoError(t, err, "%q", s)
				var got any
				require.NoError(t, node.Decode(&got))
				require.Equal(t, value, got)
				// The caller of a MarshalYAML method may write with the library.
				written, err := yaml.Marshal(node)
				require.NoError(t, err)
				got, err = read(t, written)
				require.NoError(t, err, "%s", written)
				require.Equal(t, value, got)

				library, err := yaml.Marshal(value)
				require.NoError(t, err)
				if got, err := read(t, library); err == nil && assert.ObjectsAreEqual(value, got) {
					require.Equal(t, string(library), string(written))
				}
			})
		})
	}
}

func TestMarshalStatesTheIndent(t *testing.T) {
	tests := []struct {
		name  string
		value any
		want  string
	}{
		{"a first line holding a tab", map[string]any{"a": "\t\nb"}, `a: |4-
    ` + "\t" + `
    b
`},
		{"a line break before an indented line", map[string]any{"a": "\n  b\nc\n"}, `a: |4

      b
    c
`},
		{"an item", []any{" b\nc\n\n"}, `- |2+
   b
  c

`},
		{"a key of an item", map[string]any{"a": []any{map[string]any{"b": " c\nd"}}}, `a:
    - b: |2-
         c
        d
`},
		{"two blocks", []any{"\ta\nb", "c\nd", "\te\nf"}, `- |2-
  ` + "\t" + `a
  b
- |-
  c
  d
- |2-
  ` + "\t" + `e
  f
`},
		{"no indented first line", map[string]any{"a": "\nb\n  c"}, `a: |-

    b
      c
`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Marshal(tt.value)
			require.NoError(t, err)
			assert.Equal(t, tt.want, string(got))
		})
	}
}

// TestMarshalKeepsTextThatLooksLikeAHeader holds a string that is itself YAML
// with blocks the correction would apply to. The string itself needs none, so it
// is written as the library writes it.
func TestMarshalKeepsTextThatLooksLikeAHeader(t *testing.T) {
	const text = "- a: |\n\n      b\n- |\n  \tc\n\nd: |-\n\n     e\n" +
		"\u00a9 - |\n\n      f\n\u2019 - |\n\n      g\n\u20a8 - |\n\n      h\n"
	scalar := func(style yaml.Style, tag, anchor string) *yaml.Node {
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: tag, Anchor: anchor, Style: style, Value: text}
	}
	tests := []struct {
		name  string
		value any
	}{
		{"literal", text},
		{"double quoted", scalar(yaml.DoubleQuotedStyle, "!!str", "")},
		{"folded", scalar(yaml.FoldedStyle, "!!str", "")},
		{"tagged", scalar(yaml.LiteralStyle|yaml.TaggedStyle, "!!str", "")},
		{"anchored", scalar(yaml.LiteralStyle, "!!str", "x")},
		{"tagged and anchored", scalar(yaml.LiteralStyle|yaml.TaggedStyle, "!!str", "x")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			keys := []string{"a", "a: |", `"a": |`, "'a'': |", "it's", `\": |`, "- |", "200", longKey}
			for _, key := range keys {
				value := map[string]any{key: tt.value, "l": []any{tt.value}}
				want, err := yaml.Marshal(value)
				require.NoError(t, err)
				written, err := Marshal(value)
				require.NoError(t, err)
				assert.Equal(t, string(want), string(written))
			}
		})
	}
}

func TestMarshalReadsEachKindOfKey(t *testing.T) {
	for _, key := range []string{"200", "a: b", "'", "''", "it's: |", "#'", `"`, `\`, `a: \`, "\t\"", "\t\\", "\t\": ", "é", "a|", "a#b", "[a]: |", "*a", "a:b", "-a", "?a", ":a"} {
		value := map[string]any{key: "\tb\nc", "z": map[string]any{key: map[string]any{"c": "\n b"}}}
		written, err := Marshal(value)
		require.NoError(t, err)
		got, err := read(t, written)
		require.NoError(t, err, "%s", written)
		assert.Equal(t, value, got)
	}
}

// plainNode returns value as nodes that say nothing of how they are written.
func plainNode(value any) *yaml.Node {
	switch value := value.(type) {
	case map[string]any:
		node := &yaml.Node{Kind: yaml.MappingNode}
		for _, key := range slices.Sorted(maps.Keys(value)) {
			node.Content = append(node.Content, plainNode(key), plainNode(value[key]))
		}
		return node
	case []any:
		node := &yaml.Node{Kind: yaml.SequenceNode}
		for _, item := range value {
			node.Content = append(node.Content, plainNode(item))
		}
		return node
	default:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value.(string)}
	}
}

// TestMarshalWritesEveryNodeReadably covers what the library writes as a block
// only from a node: a string of nothing but spaces and line breaks.
func TestMarshalWritesEveryNodeReadably(t *testing.T) {
	for _, position := range positions {
		t.Run(position.name, func(t *testing.T) {
			eachString(3, func(s string) {
				value := position.place(s)
				written, err := Marshal(plainNode(value))
				require.NoError(t, err)
				got, err := read(t, written)
				require.NoError(t, err, "%q is written as\n%s", s, written)
				require.Equal(t, value, got, "%s", written)
			})
		})
	}
}

func TestMarshalReadsPropertiesOfACollection(t *testing.T) {
	inner := plainNode(map[string]any{"b": "\tc\nd", "e": []any{" f\ng"}})
	inner.Anchor = "x"
	inner.Content[3].Anchor = "y"
	written, err := Marshal(map[string]any{"a": inner, "l": []any{inner.Content[3]}})
	require.NoError(t, err)
	got, err := read(t, written)
	require.NoError(t, err, "%s", written)
	assert.Equal(t, map[string]any{
		"a": map[string]any{"b": "\tc\nd", "e": []any{" f\ng"}},
		"l": []any{[]any{" f\ng"}},
	}, got)
}

func TestMarshalReportsWhatTheLibraryRefuses(t *testing.T) {
	bad := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "\xff"}
	_, err := Marshal(bad)
	require.EqualError(t, err, "yaml: cannot marshal invalid UTF-8 data as !!str")
	_, err = EncodeNode(bad)
	require.EqualError(t, err, "yaml: cannot marshal invalid UTF-8 data as !!str")
}

func TestStatingIndentsAllocatesNothingForOrdinaryText(t *testing.T) {
	out, err := yaml.Marshal(map[string]any{
		"a": "one line", "b": "two\nlines\n", "c": []any{"x\n\n  y", "'quoted: |"}, "d: |": 1.5, " e": "  f\ng",
	})
	require.NoError(t, err)
	assert.Zero(t, testing.AllocsPerRun(100, func() { stateIndents(out) }))
}

// TestMarshalReadsKeysWithProperties holds keys whose tag or anchor comes before
// a text that itself looks like a header.
func TestMarshalReadsKeysWithProperties(t *testing.T) {
	for _, style := range []yaml.Style{0, yaml.SingleQuotedStyle, yaml.DoubleQuotedStyle} {
		for _, name := range []string{"a", "a: |", "it's: |", `"\": |`} {
			anchored := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Anchor: "x", Style: style, Value: name}
			tagged := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Style: style | yaml.TaggedStyle, Value: name + "2"}
			value := map[string]any{"c": "\n b\n\n", "d": " e\nf"}
			written, err := Marshal([]any{&yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{
				anchored, plainNode("\tb\nc"), tagged, plainNode(value),
			}}})
			require.NoError(t, err)
			got, err := read(t, written)
			require.NoError(t, err, "%s", written)
			assert.Equal(t, []any{map[string]any{name: "\tb\nc", name + "2": value}}, got, "%s", written)
		}
	}
}

func TestMarshalLeavesAFoldedBlockAsTheLibraryWritesIt(t *testing.T) {
	for _, text := range []string{"\t\n? |\n#", "\n\n", " a\nb", "\n  a: |\n\n   b"} {
		node := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Style: yaml.FoldedStyle, Value: text}
		value := []any{node, map[string]any{"a": node, "b": "\nc"}}
		want, err := yaml.Marshal(value)
		require.NoError(t, err)
		written, err := Marshal(value)
		require.NoError(t, err)
		assert.Equal(t, string(want), string(written))
	}
}

func TestMarshalLeavesCommentsAndFlowCollectionsAlone(t *testing.T) {
	flow := func(style yaml.Style, text string) *yaml.Node {
		return &yaml.Node{Kind: yaml.SequenceNode, Style: yaml.FlowStyle, Content: []*yaml.Node{
			{Kind: yaml.ScalarNode, Tag: "!!str", Style: style, Value: text},
			{Kind: yaml.ScalarNode, Tag: "!!str", Value: "it's"},
		}}
	}
	commented := func(comment string) *yaml.Node {
		return &yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{
			{Kind: yaml.ScalarNode, Value: "k", HeadComment: comment},
			{Kind: yaml.ScalarNode, Value: "v", LineComment: "# b: |", FootComment: "# c: |"},
			{Kind: yaml.ScalarNode, Value: "l", HeadComment: comment},
			{Kind: yaml.ScalarNode, Tag: "!!str", Style: yaml.LiteralStyle, Value: "- |\n\n    a\n"},
		}}
	}
	commentedFlow := flow(0, "a")
	commentedFlow.Content[0].HeadComment = "# ] a: |"
	tests := []struct {
		name string
		node *yaml.Node
	}{
		{"single quoted in a flow collection", flow(yaml.SingleQuotedStyle, "k: |\na")},
		{"double quoted in a flow collection", flow(yaml.DoubleQuotedStyle, "], k: |\na")},
		{"comment in a flow collection", commentedFlow},
		{"comments", commented("# a: |")},
		{"comment holding a double quote", commented(`# a: "`)},
		{"comment holding a single quote", commented("# it's: 'a")},
		{"comment holding a bracket", commented("# a: [")},
		{"comment ending in U+0085", commented("# a\u0085")},
		{"comment ending in U+2028", commented("# a\u2028")},
		{"comment ending in a carriage return", commented("# a\r")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			want, err := yaml.Marshal(tt.node)
			require.NoError(t, err)
			written, err := Marshal(tt.node)
			require.NoError(t, err)
			assert.Equal(t, string(want), string(written))
		})
	}
}

// TestMarshalFindsTheEndOfAComment follows comments holding what opens a scalar
// or a collection by a block that needs a correction.
func TestMarshalFindsTheEndOfAComment(t *testing.T) {
	for _, comment := range []string{`# a: "`, "# a: '", "# a: [", "#", "# a: |"} {
		node := plainNode(map[string]any{"a": "b", "c": []any{"d", "\t\ne"}, "f": "\n g"})
		node.Content[0].HeadComment = comment
		node.Content[1].LineComment = comment
		node.Content[3].Content[0].HeadComment = comment
		node.Content[3].Content[0].LineComment = comment
		written, err := Marshal(node)
		require.NoError(t, err)
		got, err := read(t, written)
		require.NoError(t, err, "%s", written)
		assert.Equal(t, map[string]any{"a": "b", "c": []any{"d", "\t\ne"}, "f": "\n g"}, got, "%s", written)
	}
}

// TestMarshalFindsTheEndOfAFlowCollection follows a flow collection holding a
// plain scalar with an indicator inside it by a block that needs a correction.
func TestMarshalFindsTheEndOfAFlowCollection(t *testing.T) {
	for _, text := range []string{"a#b", "a&", "a!", "it's", `a"`, "a]", "a}", "a, 'b", "[", "", "a # b"} {
		list := &yaml.Node{Kind: yaml.SequenceNode, Style: yaml.FlowStyle, Content: []*yaml.Node{
			{Kind: yaml.MappingNode, Style: yaml.FlowStyle, Content: []*yaml.Node{plainNode("k"), plainNode(text)}},
			{Kind: yaml.ScalarNode, Tag: "!t", Style: yaml.TaggedStyle | yaml.SingleQuotedStyle, Value: "]"},
			{Kind: yaml.ScalarNode, Tag: "!!str", Anchor: "x", Style: yaml.DoubleQuotedStyle, Value: "]"},
			plainNode(text),
		}}
		written, err := Marshal(map[string]any{"a": list, "b": "\t\nc"})
		require.NoError(t, err)
		got, err := read(t, written)
		require.NoError(t, err, "%s", written)
		assert.Equal(t, map[string]any{"a": []any{map[string]any{"k": text}, "]", "]", text}, "b": "\t\nc"}, got, "%s", written)
	}
}

func TestEncodeNodeQuotesOnlyWhatABlockCannotHold(t *testing.T) {
	tests := []struct {
		name  string
		value map[string]any
		want  string
	}{
		{"none", map[string]any{"a": " b\nc", "d": "e\nf"}, `a: |4-
     b
    c
d: |-
    e
    f
`},
		{"one", map[string]any{"a": "\n b\nc", "d": "e\nf", "g": " h"}, `a: "\n b\nc"
d: |-
    e
    f
g: ' h'
`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			node, err := EncodeNode(tt.value)
			require.NoError(t, err)
			written, err := yaml.Marshal(node)
			require.NoError(t, err)
			assert.Equal(t, tt.want, string(written))
		})
	}
}

// randomTree builds node trees and the values they stand for.
type randomTree struct {
	*rand.Rand
	styles   []yaml.Style
	comments bool
	anchors  int
}

func (r *randomTree) text() string {
	pieces := []string{
		"\t", " ", "\n", "a", "'", `"`, `\`, "#", ": ", "|", ">", "- ", "? ", "k: |\n", "\n\n  b",
		"\u2028", "\u2029", "\u0085", "\r", ",", "]", "}", "[", "{", "&", "!", "*",
	}
	var text strings.Builder
	for range r.IntN(6) {
		text.WriteString(pieces[r.IntN(len(pieces))])
	}
	return text.String()
}

func (r *randomTree) dressed(node *yaml.Node) *yaml.Node {
	if r.IntN(12) == 0 {
		r.anchors++
		node.Anchor = "x" + strconv.Itoa(r.anchors)
	}
	if r.comments {
		for _, comment := range []*string{&node.HeadComment, &node.LineComment, &node.FootComment} {
			if r.IntN(5) == 0 {
				*comment = "# " + r.text()
			}
		}
	}
	return node
}

func (r *randomTree) scalar(suffix string) (*yaml.Node, string) {
	text := r.text() + suffix
	style := r.styles[r.IntN(len(r.styles))]
	if r.IntN(10) == 0 {
		style |= yaml.TaggedStyle
	}
	return r.dressed(&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Style: style, Value: text}), text
}

func (r *randomTree) node(depth int) (*yaml.Node, any) {
	kind := r.IntN(3)
	if depth == 0 || kind == 0 {
		return r.scalar("")
	}
	node := r.dressed(&yaml.Node{Kind: yaml.SequenceNode})
	if r.IntN(4) == 0 {
		node.Style = yaml.FlowStyle
	}
	items, entries := []any{}, map[string]any{}
	if kind == 1 {
		for range r.IntN(4) {
			child, value := r.node(depth - 1)
			node.Content, items = append(node.Content, child), append(items, value)
		}
		return node, items
	}
	node.Kind = yaml.MappingNode
	for i := range r.IntN(4) {
		key, name := r.scalar(strconv.Itoa(i))
		child, value := r.node(depth - 1)
		node.Content, entries[name] = append(node.Content, key, child), value
	}
	return node, entries
}

// TestMarshalOfStyledNodes holds Marshal to the library's own bytes wherever
// those are read back as they should be, whatever the nodes ask for, and to a
// text that is read back in every other case as well where no node is folded or
// has a comment, which the library itself can write so that they are not.
func TestMarshalOfStyledNodes(t *testing.T) {
	const trees = 4000
	quoted := []yaml.Style{0, 0, yaml.SingleQuotedStyle, yaml.DoubleQuotedStyle, yaml.LiteralStyle}
	tests := []struct {
		name     string
		styles   []yaml.Style
		comments bool
		always   bool
	}{
		{"quoted and literal", quoted, false, true},
		{"folded too", append([]yaml.Style{yaml.FoldedStyle}, quoted...), false, false},
		{"with comments", quoted, true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tree := &randomTree{Rand: rand.New(rand.NewPCG(791, 1)), styles: tt.styles, comments: tt.comments}
			corrected := 0
			for range trees {
				node, value := tree.node(4)
				library, err := yaml.Marshal(node)
				require.NoError(t, err)
				written, err := Marshal(node)
				require.NoError(t, err)
				if got, err := read(t, library); err == nil && assert.ObjectsAreEqual(value, got) {
					require.Equal(t, string(library), string(written))
					continue
				}
				if tt.always {
					corrected++
					got, err := read(t, written)
					require.NoError(t, err, "%s", written)
					require.Equal(t, value, got, "%s", written)
				}
			}
			if tt.always {
				assert.Positive(t, corrected)
			}
		})
	}
}

// longTexts are texts the pass over the output could go back over, or down into,
// once for each piece.
func longTexts(pieces int) map[string]any {
	texts := map[string]any{}
	for _, piece := range []string{
		"'", `"`, `\`, "|", "-", "- ", "? ", ": ", "#", " #", "\u2028", "\u2029", "\u0085", "a\u2028", "a\u2029",
		"\n", "a\n", " ", "\t", "[", "k: |\n",
	} {
		run := strings.Repeat(piece, pieces)
		texts["plain "+piece] = map[string]any{"a": run, "b": []any{run}}
		texts["literal "+piece] = map[string]any{"a": "x\n" + run, "b": []any{"\t\n" + run}}
		texts["key "+piece] = map[string]any{run: map[string]any{run: "a"}}
		for _, style := range []yaml.Style{yaml.SingleQuotedStyle, yaml.DoubleQuotedStyle, yaml.FoldedStyle} {
			node := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Style: style, Value: "x\n" + run}
			texts["styled "+piece+strconv.Itoa(int(style))] = []any{node, &yaml.Node{
				Kind: yaml.SequenceNode, Style: yaml.FlowStyle, Content: []*yaml.Node{node, node},
			}}
		}
	}
	deep := any("\n a\n\n b")
	for range pieces / 100 {
		deep = map[string]any{"k": []any{deep}}
	}
	texts["deep"] = deep
	return texts
}

const workVariable = "OASTOOLS_YAMLUTIL_WORK"

// TestWriteWork does the work TestThePassReadsTheTextOnce counts. It runs in a
// process of its own, with a stack that a call for each piece of a text
// overflows.
func TestWriteWork(t *testing.T) {
	pieces, err := strconv.Atoi(os.Getenv(workVariable))
	if err != nil {
		t.Skip("run by TestThePassReadsTheTextOnce")
	}
	texts := longTexts(pieces)
	written := 0
	for _, name := range slices.Sorted(maps.Keys(texts)) {
		out, err := yaml.Marshal(texts[name])
		require.NoError(t, err)
		written += len(out)
		done := make(chan struct{})
		go func() {
			defer close(done)
			debug.SetMaxStack(1 << 16)
			stateIndents(out)
			debug.SetMaxStack(1 << 30)
		}()
		<-done
	}
	t.Logf("written=%d", written)
}

// TestThePassReadsTheTextOnce counts, with the coverage counters, how often the
// statements of write.go run for texts of two lengths. The file imports nothing
// but the YAML library, so no search of the text is hidden in one statement.
func TestThePassReadsTheTextOnce(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "write.go", nil, parser.ImportsOnly)
	require.NoError(t, err)
	require.Len(t, file.Imports, 1)
	require.Equal(t, `"go.yaml.in/yaml/v4"`, file.Imports[0].Path.Value)

	perByte := func(pieces int) float64 {
		profile := filepath.Join(t.TempDir(), "work.out")
		cmd := exec.Command("go", "test", "-count=1", "-v", "-run=^TestWriteWork$", "-covermode=count", "-coverprofile="+profile, ".")
		cmd.Env = append(os.Environ(), workVariable+"="+strconv.Itoa(pieces))
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%.2000s", out)
		_, size, found := strings.Cut(string(out), "written=")
		require.True(t, found, "%s", out)
		size, _, _ = strings.Cut(size, "\n")
		written, err := strconv.Atoi(size)
		require.NoError(t, err)

		data, err := os.ReadFile(profile)
		require.NoError(t, err)
		work := 0
		for line := range strings.Lines(string(data)) {
			if !strings.Contains(line, "/write.go:") {
				continue
			}
			fields := strings.Fields(line) // position, statements, count
			require.Len(t, fields, 3)
			statements, err := strconv.Atoi(fields[1])
			require.NoError(t, err)
			count, err := strconv.Atoi(fields[2])
			require.NoError(t, err)
			work += statements * count
		}
		require.Positive(t, work)
		return float64(work) / float64(written)
	}
	short, long := perByte(1000), perByte(8000)
	assert.Less(t, long, short*1.2, "statements run for each byte written")
}

// TestTheLibraryWritesOnlyHere fails for code of the main module outside its
// tests that writes YAML text with the library itself, in any version of it and
// under any import name: a use of a function in textWriters, or of a method of a
// yaml.Node that writes its value and reads the text back. The examples that are
// modules of their own are not looked at.
func TestTheLibraryWritesOnlyHere(t *testing.T) {
	textWriters := map[string]bool{
		"Marshal": true, "Dump": true, "NewEncoder": true, "NewDumper": true, "Encode": true,
	}
	loaded, err := packages.Load(&packages.Config{
		Mode:       packages.NeedName | packages.NeedFiles | packages.NeedSyntax | packages.NeedTypes | packages.NeedTypesInfo | packages.NeedImports,
		Dir:        filepath.Join("..", ".."),
		BuildFlags: []string{"-tags=integration,corpus"},
	}, "./...")
	require.NoError(t, err)
	require.Greater(t, len(loaded), 20)
	var found []string
	for _, pkg := range loaded {
		require.Empty(t, pkg.Errors)
		for identifier, object := range pkg.TypesInfo.Uses {
			function, ok := object.(*types.Func)
			if !ok || function.Pkg() == nil || !textWriters[function.Name()] ||
				!strings.HasPrefix(function.Pkg().Path(), "go.yaml.in/yaml/") {
				continue
			}
			file := filepath.Base(pkg.Fset.Position(identifier.Pos()).Filename)
			found = append(found, pkg.PkgPath+"/"+file+" "+function.Name())
		}
	}
	slices.Sort(found)
	const here = "github.com/erraggy/oastools/internal/yamlutil/write.go Marshal"
	assert.Equal(t, []string{here, here}, found,
		"write YAML text with yamlutil.Marshal, and make a node of a value with yamlutil.EncodeNode")
}

func BenchmarkMarshal(b *testing.B) {
	text := strings.Repeat("Some words of a description.\n", 4)
	ordinary, indented := map[string]any{}, map[string]any{}
	for i := range 500 {
		key := "k" + strconv.Itoa(i)
		ordinary[key] = []any{text, key, map[string]any{"description": text}}
		indented[key] = []any{"\t" + text, key, map[string]any{"description": "\t" + text}}
	}
	for _, bb := range []struct {
		name  string
		value any
	}{{"Ordinary", ordinary}, {"IndentedFirstLines", indented}} {
		b.Run(bb.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := Marshal(bb.value); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
