package walker

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// eachPathMode runs f with the text of paths written by the walk and without.
func eachPathMode(t *testing.T, f func(t *testing.T, opts ...Option)) {
	t.Helper()
	t.Run("text", func(t *testing.T) { f(t) })
	t.Run("lazy", func(t *testing.T) { f(t, WithLazyPaths()) })
}

const threeSchemas = `openapi: 3.0.3
info: {title: t, version: '1'}
paths: {}
components:
  schemas:
    A: {type: object, properties: {a: {type: string}}}
    B: {type: array, items: {type: string}}
    C: {type: string}
`

var threeSchemasPaths = []string{
	"$.components.schemas['A']",
	"$.components.schemas['A'].properties['a']",
	"$.components.schemas['B']",
	"$.components.schemas['B'].items",
	"$.components.schemas['C']",
}

func pathsOf(contexts []*WalkContext) []string {
	got := make([]string, 0, len(contexts))
	for _, wc := range contexts {
		got = append(got, wc.Path().String())
	}
	return got
}

// A copy of a context is a copy of where its node is too, first asked while the
// walk is somewhere else, after it, or inside another walk.
func TestPathOfACopiedContextIsThePathOfItsNode(t *testing.T) {
	eachPathMode(t, func(t *testing.T, opts ...Option) {
		type key struct{}
		result := parseText(t, threeSchemas)
		var copies []*WalkContext
		require.NoError(t, Walk(result, append(opts, WithSchemaHandler(func(wc *WalkContext, _ *parser.Schema) Action {
			assert.Equal(t, threeSchemasPaths[:len(copies)], pathsOf(copies), "during the walk")
			if len(copies)%2 == 0 {
				c := *wc
				copies = append(copies, &c)
			} else {
				copies = append(copies, wc.WithContext(context.WithValue(wc.Context(), key{}, 1)))
			}
			return Continue
		}))...))
		assert.Equal(t, threeSchemasPaths, pathsOf(copies), "after the walk")

		require.NoError(t, Walk(result, append(opts, WithInfoHandler(func(*WalkContext, *parser.Info) Action {
			assert.Equal(t, threeSchemasPaths, pathsOf(copies), "inside another walk")
			return Continue
		}))...))
	})
}

// Run with -race: a context may be asked from several goroutines at once, and a
// copy of one while the walk goes on.
func TestPathMayBeAskedFromManyGoroutines(t *testing.T) {
	eachPathMode(t, func(t *testing.T, opts ...Option) {
		var got [5][4]string
		var copied [5]string
		var later sync.WaitGroup
		node := 0
		require.NoError(t, Walk(parseText(t, threeSchemas), append(opts, WithSchemaHandler(func(wc *WalkContext, _ *parser.Schema) Action {
			at := node
			node++
			c := *wc
			later.Go(func() { copied[at] = c.Path().String() })
			var now sync.WaitGroup
			for i := range got[at] {
				now.Go(func() { got[at][i] = wc.Path().String() })
			}
			now.Wait()
			return Continue
		}))...))
		later.Wait()
		for i, want := range threeSchemasPaths {
			assert.Equal(t, [4]string{want, want, want, want}, got[i])
			assert.Equal(t, want, copied[i])
		}
	})
}

// Two Paths of one node are different steps in memory when they come from two
// walks, so == would call them different.
func TestAPathCannotBeComparedByItsAddress(t *testing.T) {
	assert.False(t, reflect.TypeFor[Path]().Comparable())
	// These could be compared before a context knew its Path, and still can.
	assert.True(t, reflect.TypeFor[WalkContext]().Comparable())
	assert.True(t, reflect.TypeFor[ParentInfo]().Comparable())
}

func TestAPathIsWrittenAsTextInJSON(t *testing.T) {
	eachPathMode(t, func(t *testing.T, opts ...Option) {
		var kept []Path
		require.NoError(t, Walk(parseText(t, threeSchemas), append(opts, WithSchemaHandler(func(wc *WalkContext, _ *parser.Schema) Action {
			kept = append(kept, wc.Path())
			return Continue
		}))...))
		got, err := json.Marshal(map[string]any{"at": kept, "zero": Path{}})
		require.NoError(t, err)
		want, err := json.Marshal(map[string]any{"at": threeSchemasPaths, "zero": ""})
		require.NoError(t, err)
		assert.JSONEq(t, string(want), string(got))
	})
}

// Compare answers as the texts do, whether the steps are shared, made apart or
// cut in other places, and however deep they are.
func TestComparePathsAsTheirTexts(t *testing.T) {
	if testing.Short() {
		t.Skip("large documents: skipped in short mode, which the race detector run uses")
	}
	var paths []Path
	eachFixture(t, func(file string, result *parser.ParseResult) {
		if len(paths) > 1_000 {
			return
		}
		for _, opts := range [][]Option{{WithLazyPaths()}, {WithLazyPaths()}, nil} {
			taken := 0
			require.NoError(t, Walk(result, append(opts, everyHandler(func(wc *WalkContext, _ any) {
				if taken++; taken <= 40 {
					paths = append(paths, wc.Path())
				}
			})...)...), file)
		}
	})
	step := func(above Path, field, key string, at int) Path {
		return Path{node: &pathNode{parent: above.node, step: pathStep{field: field, key: key, at: at}}}
	}
	text := func(s string) Path { return step(Path{}, s, "", stepText) }
	deep := text("$")
	for range 2 * usualDepth {
		deep = step(deep, "not", "", stepField)
	}
	tags := step(text("$"), "tags", "", stepField)
	paths = append(paths, Path{}, text(""), text("$"), text("$.tags[10]"), tags,
		step(text("$"), "tags", "", 10), step(tags, "", "", 10), step(tags, "", "", 2), step(tags, "", "", 102),
		step(text("$"), "", "", stepField), step(tags, "", "", stepKey), step(tags, "", "10]", stepKey),
		deep, step(deep, "not", "", stepField), step(deep, "a", "", stepField))

	texts := make([]string, len(paths))
	for i, p := range paths {
		texts[i] = p.String()
	}
	equal := 0
	for i, p := range paths {
		for j, other := range paths {
			want := strings.Compare(texts[i], texts[j])
			if got := p.Compare(other); got != want {
				require.Equal(t, want, got, "%s and %s", texts[i], texts[j])
			}
			if want == 0 && p.node != other.node {
				equal++
			}
		}
	}
	assert.Greater(t, equal, 1_000, "pairs of two Paths with one text")
}

func TestComparingPathsUnderALongNameWritesNothing(t *testing.T) {
	stack := acquirePathStack()
	defer stack.release()
	list := stack.Key(rootPath, "paths", strings.Repeat("a", 100_000))
	a := Path{node: stack.node(stack.Index(list, "tags", 1))}
	b := Path{node: stack.node(stack.Index(list, "tags", 2))}
	assert.InDelta(t, 0, testing.AllocsPerRun(100, func() { _ = a.Compare(b) }), 0)
}

// Taking the place of every node, asked for or not, costs an allocation for a
// block of them.
func TestTakingPlacesCostsFewAllocations(t *testing.T) {
	const nodes = 10 * maxPathBlock
	stack := acquirePathStack()
	defer stack.release()
	list := stack.Field(rootPath, "tags")
	allocs := testing.AllocsPerRun(10, func() {
		for i := range nodes {
			_ = stack.node(stack.Index(list, "", i))
		}
	})
	assert.LessOrEqual(t, allocs, float64(nodes/maxPathBlock+4))
	// A Path that is kept holds the block its step is in, so blocks stay small.
	assert.Equal(t, maxPathBlock, cap(stack.taken))
}
