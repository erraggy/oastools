package jsonpath

import (
	"reflect"
	"runtime"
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

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	got := p.Get(doc)
	runtime.ReadMemStats(&after)

	// A scalar can repeat once per ancestor map, so the result is bounded by
	// nodes x depth (about 45,000 here). Without de-duplication it grows with
	// depth to the power of the number of descents.
	assert.LessOrEqual(t, len(got), 50_000)
	// The work is held to a count of allocations (about 222,000 here), which
	// is the same on every machine, where elapsed time is not.
	assert.Less(t, after.Mallocs-before.Mallocs, uint64(1_000_000), "unbounded repetition allocates without end here")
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

	// Before the budget is spent the walk takes every path, so the first
	// visitBudget visits can repeat a result; after it, each container is
	// walked once. The work and the result are bounded either way.
	for _, expr := range []string{"$..*", "$..a", "$..v"} {
		p, err := Parse(expr)
		require.NoError(t, err)
		var got []any
		within(t, 5*time.Second, "Get("+expr+")", func() { got = p.Get(doc) })
		assert.Less(t, len(got), 3*visitBudget, expr)
	}

	// Remembering from the start, each is found once.
	lowerVisitBudget(t, 0)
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
	lowerVisitBudget(t, 0) // remember containers from the first visit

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

// lowerVisitBudget makes walks remember containers after n visits for the rest
// of the test. Tests that use it must not run in parallel.
func lowerVisitBudget(t *testing.T, n int) {
	t.Helper()
	orig := visitBudget
	visitBudget = n
	t.Cleanup(func() { visitBudget = orig })
}

func TestVisitSetRemembersNothingWithinTheBudget(t *testing.T) {
	v := &visitSet{}
	a, b := map[string]any{"x": 1}, []any{1}
	for i := 0; i < visitBudget; i++ {
		require.True(t, v.first(a, 0))
		require.True(t, v.first(b, 0))
		if v.visits >= visitBudget {
			break
		}
	}
	assert.Nil(t, v.seen, "a tree-sized walk must not allocate the map")
	assert.True(t, v.first("scalar", 0), "scalars are always walked")
}

func TestVisitSetRemembersAfterTheBudget(t *testing.T) {
	lowerVisitBudget(t, 2)
	v := &visitSet{}
	m := map[string]any{"x": 1}
	assert.True(t, v.first(m, 3))
	assert.True(t, v.first(m, 3))
	assert.Nil(t, v.seen)
	assert.True(t, v.first(m, 3), "the first visit once it is remembering")
	assert.False(t, v.first(m, 3), "then it is seen")
	assert.False(t, v.first(m, 5), "reached more deeply: skipped")
	assert.True(t, v.first(m, 1), "reached more shallowly: walked again")
	assert.False(t, v.first(m, 2))
}

// Chained descents have several start nodes, one inside another: that is the
// case the dedupe is for. A single start node needs none.
func TestChainedDescentsStillTerminateQuicklyWithTheBudget(t *testing.T) {
	doc := chainDoc(150)
	p, err := Parse("$..*..*..*..*..*")
	require.NoError(t, err)
	var got []any
	within(t, 2*time.Second, "chained descents", func() { got = p.Get(doc) })
	assert.LessOrEqual(t, len(got), 50_000)
}
