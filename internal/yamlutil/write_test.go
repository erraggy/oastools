package yamlutil

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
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
	pieces := []string{"\t", " ", "\n", "a", "-", "|", "\u2028"}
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
			eachString(4, func(s string) {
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
	const text = "- a: |\n\n      b\n- |\n  \tc\n\nd: |-\n\n     e\n"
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
	for _, key := range []string{"200", "a: b", "'", "''", "it's: |", "#'", `"`, `\`, `a: \`, "\t\"", "\t\\", "\t\": ", "é", "a|"} {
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

// TestTheLibraryWritesOnlyHere fails for code that writes YAML text with the
// library itself, whose text cannot always be read back. A yaml.Node's Encode
// method writes text too.
func TestTheLibraryWritesOnlyHere(t *testing.T) {
	const library = "go.yaml.in/yaml/v4"
	writers := map[string]bool{"Marshal": true, "Dump": true, "NewEncoder": true, "NewDumper": true}
	root := filepath.Join("..", "..")
	fset := token.NewFileSet()
	var found []string
	require.NoError(t, filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() && path != root && strings.HasPrefix(entry.Name(), ".") {
			return filepath.SkipDir
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		imported := false
		for _, spec := range file.Imports {
			if name, _ := strconv.Unquote(spec.Path.Value); name == library {
				imported = true
			}
		}
		if !imported {
			return nil
		}
		ast.Inspect(file, func(n ast.Node) bool {
			selector, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			pkg, _ := selector.X.(*ast.Ident)
			if pkg != nil && pkg.Name == "yaml" && writers[selector.Sel.Name] || selector.Sel.Name == "Encode" {
				position := fset.Position(selector.Pos())
				file, _ := filepath.Rel(root, position.Filename)
				found = append(found, filepath.ToSlash(file)+" "+selector.Sel.Name)
			}
			return true
		})
		return nil
	}))
	assert.Equal(t, []string{"internal/yamlutil/write.go Marshal"}, found)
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
