package yamlutil

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

const workVariable = "OASTOOLS_YAMLUTIL_WORK"

// steps counts the blocks of the pass in write.go entered since limitSteps was last called,
// in the copy of the file TestThePassReadsTheTextOnce makes. The copy panics
// past stepLimit.
var steps, stepLimit int

// limitSteps allows the steps one reading of text takes, which are the
// most for each byte where every line is empty: 35. The copy calls it as
// stateIndents begins, and a test that calls another function of the pass calls
// it first.
func limitSteps(text []byte) { steps, stepLimit = 0, 64*len(text)+64 }

// TestThePassReadsTheTextOnce runs every test of the package on a copy of
// write.go that counts each block it enters, an empty loop body too, and stops
// at a number of steps for each byte of the text. The file imports nothing but
// the YAML library, so no search of the text is hidden in one statement. The
// exported functions and methods are not part of the pass and are not counted,
// so they may hold no loop.
//
// It is the first test of the package, and ends the run when the copy was
// stopped: the tests after it would run the same endless loop with no limit.
func TestThePassReadsTheTextOnce(t *testing.T) {
	if os.Getenv(workVariable) != "" {
		t.Skip("this is the run on the copy")
	}
	const count = `
if steps++; steps > stepLimit {
	panic("the pass goes over the text again, or was called without limitSteps")
}
`
	path, err := filepath.Abs("write.go")
	require.NoError(t, err)
	source, err := os.ReadFile(path)
	require.NoError(t, err)
	files := token.NewFileSet()
	file, err := parser.ParseFile(files, path, source, parser.SkipObjectResolution)
	require.NoError(t, err)
	require.Len(t, file.Imports, 1)
	require.Equal(t, `"go.yaml.in/yaml/v4"`, file.Imports[0].Path.Value)

	inserted := map[int]string{} // by where the text of a block begins
	entry := 0
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncDecl:
			if n.Name.IsExported() {
				ast.Inspect(n, func(inner ast.Node) bool {
					switch inner.(type) {
					case *ast.ForStmt, *ast.RangeStmt:
						assert.Fail(t, "a loop whose steps are not counted", "in %s", n.Name.Name)
					}
					return true
				})
				return false
			}
			if n.Name.Name == "stateIndents" {
				entry = files.Position(n.Body.Lbrace).Offset + 1
			}
		case *ast.CaseClause:
			inserted[files.Position(n.Colon).Offset+1] = count
		case *ast.BlockStmt:
			if len(n.List) > 0 {
				if _, ok := n.List[0].(*ast.CaseClause); ok {
					break // the body of a switch
				}
			}
			inserted[files.Position(n.Lbrace).Offset+1] = count
		}
		return true
	})
	require.Contains(t, inserted, entry)
	inserted[entry] = "\nlimitSteps(out)" + count
	for _, at := range slices.Backward(slices.Sorted(maps.Keys(inserted))) {
		source = slices.Insert(source, at, []byte(inserted[at])...)
	}

	counted := filepath.Join(t.TempDir(), "write.go")
	require.NoError(t, os.WriteFile(counted, source, 0o600))
	overlay, err := json.Marshal(map[string]any{"Replace": map[string]string{path: counted}})
	require.NoError(t, err)
	overlayFile := filepath.Join(t.TempDir(), "overlay.json")
	require.NoError(t, os.WriteFile(overlayFile, overlay, 0o600))

	cmd := exec.Command("go", "test", "-count=1", "-v", "-vet=off", "-run=^Test", "-overlay="+overlayFile, ".")
	cmd.Env = append(os.Environ(), workVariable+"=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		// The test, and the text being read, are named just before the failure.
		stopped := max(strings.Index(string(out), "panic: "), strings.Index(string(out), "stack overflow"))
		failure := stopped
		if stopped < 0 {
			failure = strings.Index(string(out), "--- FAIL: ")
		}
		t.Errorf("%v\n%.3000s", err, out[max(failure-300, 0):])
		if stopped >= 0 {
			panic("the copy of write.go was stopped, so the other tests are not run")
		}
		return
	}
	require.Contains(t, string(out), "steps for each byte")
}

// TestWriteWork reads the long texts. It needs a process of its own, with a
// stack that a call for each piece of a text overflows.
func TestWriteWork(t *testing.T) {
	if os.Getenv(workVariable) == "" {
		t.Skip("run by TestThePassReadsTheTextOnce")
	}
	for _, pieces := range []int{1000, 8000} {
		texts := longTexts(pieces)
		for _, name := range slices.Sorted(maps.Keys(texts)) {
			out, err := yaml.Marshal(texts[name])
			require.NoError(t, err)
			t.Logf("%d of %q", pieces, name)
			done := make(chan struct{})
			go func() {
				debug.SetMaxStack(1 << 16)
				stateIndents(out)
				debug.SetMaxStack(1 << 30)
				close(done) // not deferred: a panic has to be the last thing written
			}()
			<-done
			require.Positive(t, steps)
			t.Logf("%.2f steps for each byte", float64(steps)/float64(len(out)))
		}
	}
}

// TestOnlyThePassNeedsAStepLimit calls what is outside the pass where no step is
// allowed, as in a test that runs before any other has set a limit.
func TestOnlyThePassNeedsAStepLimit(t *testing.T) {
	refused := &yaml.Node{Kind: yaml.AliasNode}
	calls := []struct {
		name string
		call func() error
		fail bool
	}{
		{"Marshal", func() error { _, err := Marshal("a"); return err }, false},
		{"Marshal of a refused value", func() error { _, err := Marshal(refused); return err }, true},
		{"EncodeNode", func() error { _, err := EncodeNode("a"); return err }, false},
		{"EncodeNode of a refused value", func() error { _, err := EncodeNode(refused); return err }, true},
		{"parsedNode", func() error { return yaml.Unmarshal([]byte("a"), &parsedNode{}) }, false},
	}
	for _, tt := range calls {
		t.Run(tt.name, func(t *testing.T) {
			steps, stepLimit = 0, 0
			assert.Equal(t, tt.fail, tt.call() != nil)
		})
	}
}

// TestStatingIndentsCorrectsWhatAnEarlierLibraryWrote holds the pass to texts
// written out here, as v4.0.0-rc.4 of the library wrote them: with no width in
// a header, or with a 4 where the text is indented by 2. The library in use
// writes each of these as the pass leaves it.
func TestStatingIndentsCorrectsWhatAnEarlierLibraryWrote(t *testing.T) {
	tests := []struct {
		name    string
		value   any
		written string
		want    string
	}{
		{"no width in an item", []any{"\t\nb"},
			"- |-\n  \t\n  b\n",
			"- |2-\n  \t\n  b\n"},
		{"no width in a value", map[string]any{"a": "\n  a"},
			"a: |-\n\n      a\n",
			"a: |4-\n\n      a\n"},
		{"a wrong width in an item", []any{"  a\nb"},
			"- |4-\n    a\n  b\n",
			"- |2-\n    a\n  b\n"},
		{"a right width at the root", "  a\nb",
			"|4-\n      a\n    b\n",
			"|4-\n      a\n    b\n"},
		{"both in the object of an item", map[string]any{"k": []any{map[string]any{"x": "  a\nb", "y": "\tc\nd"}}},
			"k:\n    - x: |4-\n          a\n        b\n      \"y\": |-\n        \tc\n        d\n",
			"k:\n    - x: |2-\n          a\n        b\n      \"y\": |2-\n        \tc\n        d\n"},
		{"a wrong width in an item of an item", []any{[]any{" a\nb"}},
			"- - |4-\n     a\n    b\n",
			"- - |2-\n     a\n    b\n"},
		{"a block that needs no width", map[string]any{"a": "plain", "b": "x\ny"},
			"a: plain\nb: |-\n    x\n    y\n",
			"a: plain\nb: |-\n    x\n    y\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, string(stateIndents([]byte(tt.written))))
			got, err := read(t, []byte(tt.want))
			require.NoError(t, err)
			assert.Equal(t, tt.value, got)
			library, err := yaml.Marshal(tt.value)
			require.NoError(t, err)
			assert.Equal(t, tt.want, string(library), "the library in use writes another text")
		})
	}
}

// TestStatingIndentsAllocatesByTheLengthOfTheText corrects many headers. The
// count of steps does not see a statement that copies the whole output again
// for each of them. The text is written out here, with the headers of a library
// version that states no width: the one in use states it.
func TestStatingIndentsAllocatesByTheLengthOfTheText(t *testing.T) {
	for _, blocks := range []int{1000, 8000} {
		out := []byte(strings.Repeat("- |-\n  \t\n  b\n", blocks))
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		fixed := stateIndents(out)
		runtime.ReadMemStats(&after)
		require.Len(t, fixed, len(out)+blocks, "a width in each header")
		// A slice that grows by a quarter is copied about five times over.
		assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(10*len(out)), "%d blocks, %d bytes", blocks, len(out))
	}
}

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
// text wherever that text is read back as it should be, which with the library
// version in use is everywhere: it states the width in each header itself.
func TestMarshalWritesEveryStringReadably(t *testing.T) {
	for _, position := range positions {
		t.Run(position.name, func(t *testing.T) {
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
					if got, err := read(t, want); err == nil && assert.ObjectsAreEqual(value, got) {
						require.Failf(t, "changed for nothing", "%q is written as\n%s\nand by the library as\n%s", s, written, want)
					}
				}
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

// TestMarshalLeavesAReadableFoldedBlockAlone holds folded texts, some of which
// look like the header of a block.
func TestMarshalLeavesAReadableFoldedBlockAlone(t *testing.T) {
	for _, text := range []string{"a\nb\n", "a: |\nb", "- |\n- >\n\nc\n", "|\n|2-\na: |", "\n\n"} {
		node := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Style: yaml.FoldedStyle, Value: text}
		value := []any{node, map[string]any{"a": node, "b": "\nc"}}
		want, err := yaml.Marshal(value)
		require.NoError(t, err)
		require.Contains(t, string(want), "a: >")
		written, err := Marshal(value)
		require.NoError(t, err)
		assert.Equal(t, string(want), string(written))
		got, err := read(t, written)
		require.NoError(t, err, "%s", written)
		assert.Equal(t, []any{text, map[string]any{"a": text, "b": "\nc"}}, got, "%s", written)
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
// or a collection by a block that needed a correction before the library stated the width itself.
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
// plain scalar with an indicator inside it by a block that needed a correction before the library stated the width itself.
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

// TestMarshalFindsTheNodeAfterABreak writes comments that leave a line break
// other than a newline before the node that follows them, on its line.
func TestMarshalFindsTheNodeAfterABreak(t *testing.T) {
	const text = "]\n- |\n\n            \ta"
	comments := []string{
		"\r", "\u0085", "\u2028", "\u2029", "\r\r", "# a\r\r", "# a\u0085\u0085", "# a\u2028\u2028", "# a\u2029\u2029",
		"# a\n\r", "# a\n\u2028", "# a\r\n", "# a\n\u2029\n",
	}
	places := []struct {
		name  string
		place func(node *yaml.Node, comment string)
	}{
		{"head", func(node *yaml.Node, comment string) { node.HeadComment = comment }},
		{"foot", func(node *yaml.Node, comment string) { node.FootComment = comment }},
	}
	for _, place := range places {
		for _, comment := range comments {
			for _, style := range []yaml.Style{0, yaml.FlowStyle} {
				list := plainNode([]any{text, "b", text})
				list.Style = style
				list.Content[2].Style = yaml.SingleQuotedStyle
				place.place(list.Content[0], comment)
				place.place(list.Content[2], comment)
				value := map[string]any{"a": list, "b": text, "c": "d"}
				want, err := yaml.Marshal(value)
				require.NoError(t, err)
				written, err := Marshal(value)
				require.NoError(t, err)
				assert.Equal(t, string(want), string(written), "%s comment %q", place.name, comment)
			}
		}
	}
}

// TestMarshalReadsAQuoteInAPlainScalar follows a flow collection whose one quote
// opens nothing by a block that needed a correction before the library stated the width itself.
func TestMarshalReadsAQuoteInAPlainScalar(t *testing.T) {
	list := &yaml.Node{Kind: yaml.SequenceNode, Style: yaml.FlowStyle, Content: []*yaml.Node{plainNode("it's")}}
	written, err := Marshal(map[string]any{"a": list, "b": "\t\nc"})
	require.NoError(t, err)
	assert.Equal(t, `a: [it's]
b: |4-
    `+"\t"+`
    c
`, string(written))
	got, err := read(t, written)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"a": []any{"it's"}, "b": "\t\nc"}, got)
}

func TestSkipFlowReadsANodeAfterEachBreak(t *testing.T) {
	for _, lineBreak := range []string{"\n", "\r", "\u0085", "\u2028", "\u2029"} {
		text := []byte("[ # a" + lineBreak + lineBreak + `"]"]`)
		limitSteps(text)
		assert.Equal(t, len(text), skipFlow(text, 0), "%q", lineBreak)
	}
}

func TestIsIndented(t *testing.T) {
	tests := []struct {
		text   string
		column int
		want   bool
	}{
		{"", 0, true},
		{"", 2, false},
		{"  ", 2, true},
		{"  ", 3, false},
		{"  a", 2, true},
		{" a", 2, false},
		{" \ta", 2, false},
	}
	for _, tt := range tests {
		limitSteps([]byte(tt.text))
		assert.Equal(t, tt.want, isIndented([]byte(tt.text), 0, tt.column), "%q %d", tt.text, tt.column)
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
	return r.join(
		"\t", " ", "\n", "a", "'", `"`, `\`, "#", ": ", "|", ">", "- ", "? ", "k: |\n", "\n\n  b",
		"\u2028", "\u2029", "\u0085", "\r", ",", "]", "}", "[", "{", "&", "!", "*", "- |\n\n   \ta",
	)
}

// comment returns lines that end in any break, some of them empty.
func (r *randomTree) comment() string {
	return r.join("\n", "\r", "\u0085", "\u2028", "\u2029", "# a", "# b: |", "# '", "# [")
}

func (r *randomTree) join(pieces ...string) string {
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
				*comment = r.comment()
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
// has a comment. A comment the library itself can write so that the text is
// not read back, and a folded node could be written so by the versions of the
// library whose headers Marshal corrects.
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
					got, err := read(t, written)
					require.NoError(t, err, "%s", written)
					require.Equal(t, value, got, "%s", written)
				}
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
	long := strings.Repeat("a", pieces)
	texts["tag"] = &yaml.Node{Kind: yaml.ScalarNode, Tag: "!" + long, Style: yaml.TaggedStyle, Value: "a"}
	texts["anchor"] = &yaml.Node{Kind: yaml.SequenceNode, Style: yaml.FlowStyle, Content: []*yaml.Node{
		{Kind: yaml.ScalarNode, Tag: "!!str", Anchor: long, Value: "a"},
	}}
	nested := &yaml.Node{Kind: yaml.SequenceNode, Style: yaml.FlowStyle}
	row := &yaml.Node{Kind: yaml.SequenceNode, Style: yaml.FlowStyle}
	for range pieces {
		row.Content = append(row.Content, &yaml.Node{Kind: yaml.MappingNode, Style: yaml.FlowStyle})
		nested = &yaml.Node{Kind: yaml.SequenceNode, Style: yaml.FlowStyle, Content: []*yaml.Node{nested}}
	}
	texts["brackets"] = []any{nested, row}
	deep := any("\n a\n\n b")
	for range pieces / 100 {
		deep = map[string]any{"k": []any{deep}}
	}
	texts["deep"] = deep
	nodes := &yaml.Node{Kind: yaml.SequenceNode}
	for range pieces {
		nodes.Content = append(nodes.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Style: yaml.DoubleQuotedStyle, Value: "some words"},
			plainNode("\tsome words\nand more"),
			&yaml.Node{Kind: yaml.SequenceNode},
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!t", Style: yaml.TaggedStyle, Value: "some words"},
		)
	}
	texts["nodes"] = nodes
	return texts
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
