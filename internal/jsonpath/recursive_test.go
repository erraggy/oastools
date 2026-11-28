package jsonpath

import (
	"reflect"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// chainDoc is a spine of nested maps, each with a few scalar leaves: a node
// has many ancestors, which is what makes chained descents repeat work.
func chainDoc(depth int) map[string]any {
	root := map[string]any{"leaf": "x"}
	cur := root
	for i := 0; i < depth; i++ {
		next := map[string]any{"leaf": "x", "n": float64(i)}
		cur["next"] = next
		cur = next
	}
	return root
}

func TestChainedDescendantsDoNotMultiplyWork(t *testing.T) {
	doc := chainDoc(150)
	p, err := Parse("$..*..*..*..*..*")
	require.NoError(t, err)

	start := time.Now()
	got := p.Get(doc)
	elapsed := time.Since(start)

	// A scalar can repeat once per ancestor map, so the result is bounded by
	// nodes x depth (about 45,000 here). Without de-duplication it grows with
	// depth to the power of the number of descents.
	assert.LessOrEqual(t, len(got), 50_000)
	assert.Less(t, elapsed, 500*time.Millisecond, "unbounded repetition took tens of seconds here")
}

func TestRecursiveSegmentReturnsEachMapOnce(t *testing.T) {
	shared := map[string]any{"v": "1"}
	doc := map[string]any{"a": map[string]any{"b": shared}}
	p, err := Parse("$..*..*")
	require.NoError(t, err)

	got := p.Get(doc)
	seen := map[uintptr]int{}
	maps := 0
	for _, n := range got {
		if m, ok := n.(map[string]any); ok {
			maps++
			seen[reflectPtr(m)]++
		}
	}
	for _, c := range seen {
		assert.Equal(t, 1, c)
	}
	assert.Equal(t, 1, maps, "the only map reachable by $..*..* is shared")
}

func TestDedupeNodesKeepsScalarsAndOrder(t *testing.T) {
	m := map[string]any{"k": "v"}
	s := []any{"a"}
	in := []any{"x", m, "x", s, m, s, nil, nil, map[string]any{}, map[string]any{}}
	got := dedupeNodes(in)
	assert.Equal(t, []any{"x", m, "x", s, nil, nil, map[string]any{}, map[string]any{}}, got)
}

func reflectPtr(m map[string]any) uintptr { return reflect.ValueOf(m).Pointer() }

// An update that adds a container to every node it visits must not be applied
// to the containers it just added.
func TestModifyDoesNotDescendIntoItsOwnInsertions(t *testing.T) {
	doc := map[string]any{"a": map[string]any{"b": map[string]any{"c": "v"}}}
	p, err := Parse("$..*..*")
	require.NoError(t, err)

	calls := 0
	require.NoError(t, p.Modify(doc, func(elem any) any {
		calls++
		require.Less(t, calls, 100, "Modify keeps visiting what it inserts")
		if m, ok := elem.(map[string]any); ok {
			m["added"] = map[string]any{"again": "x"}
		}
		return elem
	}))
	assert.Equal(t, 2, calls, "one call per node the path matched before any change, however many matched ancestors it has")
}

// sharedChildren builds a document in which every map holds the SAME child
// map under two keys, levels deep. Walked as a tree it has 2^levels paths.
func sharedChildren(levels int) map[string]any {
	cur := map[string]any{"v": "leaf"}
	for i := 0; i < levels; i++ {
		cur = map[string]any{"a": cur, "b": cur}
	}
	return cur
}

// within fails the test, instead of hanging it, if fn takes longer than d.
func within(t *testing.T, d time.Duration, what string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { fn(); close(done) }()
	select {
	case <-done:
	case <-time.After(d):
		require.Fail(t, "too slow", "%s did not finish in %s", what, d)
	}
}

func TestRecursiveDescentVisitsSharedChildrenOnce(t *testing.T) {
	doc := sharedChildren(30)

	for _, expr := range []string{"$..*", "$..a", "$..v"} {
		p, err := Parse(expr)
		require.NoError(t, err)
		var got []any
		within(t, 5*time.Second, "Get("+expr+")", func() { got = p.Get(doc) })
		assert.Less(t, len(got), 200, expr)
	}
}

func TestRecursiveModifyVisitsSharedChildrenOnce(t *testing.T) {
	doc := sharedChildren(30)
	p, err := Parse("$..*..*")
	require.NoError(t, err)

	calls := 0
	within(t, 5*time.Second, "Modify", func() {
		require.NoError(t, p.Modify(doc, func(elem any) any { calls++; return elem }))
	})
	assert.Less(t, calls, 200)
}

// A container first reached deep, where the depth cap truncates the walk, must
// still be searched when another route reaches it at a shallow depth.
func TestRecursiveDescentRevisitsAContainerReachedMoreShallowly(t *testing.T) {
	suppressJSONPathLogger(t)

	shared := map[string]any{"target": map[string]any{"v": 1}}
	var deep any = shared
	for i := 0; i < maxRecursionDepth-1; i++ {
		deep = map[string]any{"w": deep}
	}
	doc := []any{deep, shared}

	p, err := Parse("$..v")
	require.NoError(t, err)
	assert.Len(t, p.Get(doc), 1, "the shallow route to the shared container must still find v")

	// The same holds for the container collection that Modify uses.
	p, err = Parse("$..target.v")
	require.NoError(t, err)
	calls := 0
	require.NoError(t, p.Modify(doc, func(elem any) any { calls++; return elem }))
	assert.Equal(t, 1, calls)
}
