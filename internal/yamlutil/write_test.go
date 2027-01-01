package yamlutil

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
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

// TestMarshalWritesEveryStringReadably covers the strings written as a literal
// block whose text begins with a tab or a space: a reader takes the indentation
// of a block from its first line of text, so the header has to state it.
func TestMarshalWritesEveryStringReadably(t *testing.T) {
	for _, position := range positions {
		t.Run(position.name, func(t *testing.T) {
			eachString(3, func(s string) {
				value := position.place(s)
				written, err := Marshal(value)
				require.NoError(t, err)
				got, err := read(t, written)
				require.NoError(t, err, "%q is written as\n%s", s, written)
				require.Equal(t, value, got, "%s", written)
			})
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

				want, err := Marshal(value)
				require.NoError(t, err)
				written, err := Marshal(node)
				require.NoError(t, err)
				require.Equal(t, string(want), string(written))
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
		{"one line that ends in a break", map[string]any{"a": "\ttext\n"}, `a: |4
    ` + "\t" + `text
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

func TestMarshalWritesEachKindOfKeyReadably(t *testing.T) {
	for _, key := range []string{"200", "a: b", "'", "''", "it's: |", "#'", `"`, `\`, `a: \`, "\t\"", "\t\\", "\t\": ", "é", "a|", "a#b", "[a]: |", "*a", "a:b", "-a", "?a", ":a"} {
		value := map[string]any{key: "\tb\nc", "z": map[string]any{key: map[string]any{"c": "\n b"}}}
		written, err := Marshal(value)
		require.NoError(t, err)
		got, err := read(t, written)
		require.NoError(t, err, "%s", written)
		assert.Equal(t, value, got)
	}
}

// styledNode returns value as nodes, with each scalar in the given style.
func styledNode(value any, style yaml.Style) *yaml.Node {
	switch value := value.(type) {
	case map[string]any:
		node := &yaml.Node{Kind: yaml.MappingNode}
		for _, key := range slices.Sorted(maps.Keys(value)) {
			node.Content = append(node.Content, styledNode(key, style), styledNode(value[key], style))
		}
		return node
	case []any:
		node := &yaml.Node{Kind: yaml.SequenceNode}
		for _, item := range value {
			node.Content = append(node.Content, styledNode(item, style))
		}
		return node
	default:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Style: style, Value: value.(string)}
	}
}

// TestMarshalWritesEveryNodeReadably covers what the library writes only from a
// node: a literal block of nothing but spaces and line breaks, and a folded one.
func TestMarshalWritesEveryNodeReadably(t *testing.T) {
	styles := []struct {
		name  string
		style yaml.Style
	}{{"no style", 0}, {"literal", yaml.LiteralStyle}, {"folded", yaml.FoldedStyle}}
	for _, style := range styles {
		for _, position := range positions {
			t.Run(style.name+" "+position.name, func(t *testing.T) {
				eachString(3, func(s string) {
					value := position.place(s)
					written, err := Marshal(styledNode(value, style.style))
					require.NoError(t, err)
					got, err := read(t, written)
					require.NoError(t, err, "%q is written as\n%s", s, written)
					require.Equal(t, value, got, "%s", written)
				})
			})
		}
	}
}

func TestMarshalReportsWhatTheLibraryRefuses(t *testing.T) {
	bad := &yaml.Node{Kind: yaml.AliasNode}
	_, err := Marshal(bad)
	require.EqualError(t, err, "yaml: alias value must not be empty")
	_, err = EncodeNode(bad)
	require.EqualError(t, err, "yaml: alias value must not be empty")
}

// Text that is not UTF-8 is written as the bytes it holds, from a node that
// calls it a string as from a Go string, and read back as the same text.
func TestMarshalWritesTextThatIsNotUTF8AsItsBytes(t *testing.T) {
	for _, value := range []any{"a\xffb", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "a\xffb"}} {
		written, err := Marshal(value)
		require.NoError(t, err)
		assert.Equal(t, "!!binary Yf9i\n", string(written))
		got, err := read(t, written)
		require.NoError(t, err)
		assert.Equal(t, "a\xffb", got)

		node, err := EncodeNode(value)
		require.NoError(t, err)
		var text string
		require.NoError(t, node.Decode(&text))
		assert.Equal(t, "a\xffb", text)
	}
}

// EncodeNode returns the value's own node, whatever kind of value it is: a null,
// a scalar, a list or an object.
func TestEncodeNodeReturnsTheNodeOfTheValue(t *testing.T) {
	type object struct {
		Name string `yaml:"name"`
	}
	tests := map[string]struct {
		in    any
		kind  yaml.Kind
		tag   string
		value string
		want  any
	}{
		"nil":             {in: nil, kind: yaml.ScalarNode, tag: "!!null", value: "null"},
		"a nil pointer":   {in: (*object)(nil), kind: yaml.ScalarNode, tag: "!!null", value: "null"},
		"a string":        {in: "a", kind: yaml.ScalarNode, tag: "!!str", value: "a", want: "a"},
		"an empty string": {in: "", kind: yaml.ScalarNode, tag: "!!str", want: ""},
		"a number":        {in: 3, kind: yaml.ScalarNode, tag: "!!int", value: "3", want: 3},
		"a boolean":       {in: true, kind: yaml.ScalarNode, tag: "!!bool", value: "true", want: true},
		"a list":          {in: []int{1, 2}, kind: yaml.SequenceNode, tag: "!!seq", want: []any{1, 2}},
		"an empty list":   {in: []int{}, kind: yaml.SequenceNode, tag: "!!seq", want: []any{}},
		"an object":       {in: object{Name: "a"}, kind: yaml.MappingNode, tag: "!!map", want: map[string]any{"name": "a"}},
		"an empty object": {in: map[string]any{}, kind: yaml.MappingNode, tag: "!!map", want: map[string]any{}},
		"a list of nulls": {in: []any{nil}, kind: yaml.SequenceNode, tag: "!!seq", want: []any{nil}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			node, err := EncodeNode(tt.in)
			require.NoError(t, err)
			require.NotNil(t, node)
			assert.Equal(t, tt.kind, node.Kind)
			assert.Equal(t, tt.tag, node.Tag)
			assert.Equal(t, tt.value, node.Value)
			assert.Equal(t, 1, node.Line)
			assert.Equal(t, 1, node.Column)

			var got any
			require.NoError(t, node.Decode(&got))
			assert.Equal(t, tt.want, got)

			want, err := Marshal(tt.in)
			require.NoError(t, err)
			written, err := Marshal(node)
			require.NoError(t, err)
			assert.Equal(t, string(want), string(written))
		})
	}
}

// The library hands a type's method the document, the value or, for a null,
// nothing, and each is the one value written.
func TestWrittenValueTakesWhatEachLibraryVersionHandsOver(t *testing.T) {
	value := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Line: 1, Column: 1, Content: []*yaml.Node{
		{Kind: yaml.ScalarNode, Tag: "!!str", Value: "key", Line: 1, Column: 1},
		{Kind: yaml.ScalarNode, Tag: "!!str", Value: "value", Line: 1, Column: 6},
	}}
	written := []byte("key: value\n")

	got, err := writtenValue(&yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{value}}, written)
	require.NoError(t, err)
	assert.Same(t, value, got, "the document that holds the value")

	got, err = writtenValue(value, written)
	require.NoError(t, err)
	assert.Same(t, value, got, "the value itself")

	// No call for a null: it is read from the text, as it was written.
	for text, want := range map[string]yaml.Node{
		"null\n":          {Kind: yaml.ScalarNode, Tag: "!!null", Value: "null", Line: 1, Column: 1},
		"~\n":             {Kind: yaml.ScalarNode, Tag: "!!null", Value: "~", Line: 1, Column: 1},
		"&a null # why\n": {Kind: yaml.ScalarNode, Tag: "!!null", Value: "null", Anchor: "a", LineComment: "# why", Line: 1, Column: 1},
		"!!null \"\"\n":   {Kind: yaml.ScalarNode, Tag: "!!null", Style: yaml.TaggedStyle | yaml.DoubleQuotedStyle, Line: 1, Column: 1},
	} {
		got, err = writtenValue(nil, []byte(text))
		require.NoError(t, err, "%q", text)
		assert.Equal(t, want, *got, "%q", text)
	}

	_, err = writtenValue(nil, []byte("{"))
	assert.Error(t, err, "a text the library cannot read")
}

// A null node keeps how it was written.
func TestEncodeNodeKeepsANullNodeAsWritten(t *testing.T) {
	for name, in := range map[string]*yaml.Node{
		"a tilde":   {Kind: yaml.ScalarNode, Tag: "!!null", Value: "~"},
		"a comment": {Kind: yaml.ScalarNode, Tag: "!!null", Value: "null", LineComment: "# why"},
		"an anchor": {Kind: yaml.ScalarNode, Tag: "!!null", Value: "null", Anchor: "a"},
	} {
		t.Run(name, func(t *testing.T) {
			node, err := EncodeNode(in)
			require.NoError(t, err)
			want, err := Marshal(in)
			require.NoError(t, err)
			written, err := Marshal(node)
			require.NoError(t, err)
			assert.Equal(t, string(want), string(written))
		})
	}
}
