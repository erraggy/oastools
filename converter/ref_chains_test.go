package converter

import (
	"strconv"
	"testing"

	"github.com/erraggy/oastools/internal/paramutil"
	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
)

func TestChainEnds(t *testing.T) {
	const prefix = "#/components/parameters/"
	params := map[string]*parser.Parameter{
		"End":      {Name: "q", In: "query", Description: "own"},
		"Dangling": {Ref: prefix + "Missing"},
		"Loop":     {Ref: prefix + "Pool"},
		"Pool":     {Ref: prefix + "Loop"},
		"Self":     {Ref: prefix + "Self"},

		"DescribedLoop": {Ref: prefix + "DescribedPool", Description: "loop"},
		"DescribedPool": {Ref: prefix + "DescribedLoop"},
		// A tail leading into a cycle it is not part of.
		"Tail":  {Ref: prefix + "Loop"},
		"Inner": {Ref: prefix + "End", Description: "inner"},
		"Outer": {Ref: prefix + "Inner", Description: "outer"},
		"Quiet": {Ref: prefix + "Inner"},
	}
	// A chain well past the limit paramutil.Resolver.Classify keeps.
	last := "End"
	for i := range 20 {
		name := "A" + strconv.Itoa(i)
		params[name] = &parser.Parameter{Ref: prefix + last}
		last = name
	}
	r := paramutil.NewOAS3Resolver(&parser.OAS3Document{Components: &parser.Components{Parameters: params}})
	ref := func(name string) *parser.Parameter { return &parser.Parameter{Ref: prefix + name} }

	cases := []struct {
		name        string
		param       *parser.Parameter
		target      *parser.Parameter
		unfollowed  string
		description string
	}{
		{"long chain", ref(last), params["End"], "", ""},
		{"inline", params["End"], params["End"], "", ""},
		{"dangling", ref("Dangling"), nil, prefix + "Missing", ""},
		{"external", &parser.Parameter{Ref: "other.yaml#/x"}, nil, "other.yaml#/x", ""},
		{"cycle", ref("Loop"), nil, "", ""},
		{"self", ref("Self"), nil, "", ""},
		{"tail into a cycle", ref("Tail"), nil, "", ""},
		{"outermost description", params["Outer"], params["End"], "", "outer"},
		{"description further along", params["Quiet"], params["End"], "", "inner"},
		// A cycle reaches nothing a description could be given to, whichever of
		// its members is asked first.
		{"described cycle", ref("DescribedLoop"), nil, "", ""},
		{"described cycle, other member", ref("DescribedPool"), nil, "", ""},
		{"nil", nil, nil, "", ""},
	}
	// The same answers whether nothing is remembered or everything asked before is.
	for label, ends := range map[string]chainEnds[parser.Parameter]{"forgetting": nil, "remembering": {}} {
		for range 2 {
			for _, tc := range cases {
				end := followParam(ends, r, nil, tc.param)
				if tc.target == nil {
					assert.Nil(t, end.target, "%s: %s", label, tc.name)
				} else {
					assert.Same(t, tc.target, end.target, "%s: %s", label, tc.name)
				}
				assert.Equal(t, tc.unfollowed, end.unfollowed, "%s: %s", label, tc.name)
				assert.Equal(t, tc.description, end.description, "%s: %s", label, tc.name)
			}
		}
	}
}

// Following every link of a chain looks each one up once, so a map of aliases is
// not walked once per entry.
func TestChainEndsWalkEachLinkOnce(t *testing.T) {
	const length = 1000
	nodes := make(map[string]*parser.Parameter, length+1)
	nodes[strconv.Itoa(length)] = &parser.Parameter{Name: "q", In: "query"}
	for i := range length {
		nodes[strconv.Itoa(i)] = &parser.Parameter{Ref: strconv.Itoa(i + 1)}
	}
	lookups := 0
	ends := chainEnds[parser.Parameter]{}
	for i := range length {
		end := ends.follow(nodes[strconv.Itoa(i)], parameterLink, func(ref string) (*parser.Parameter, bool) {
			lookups++
			node, ok := nodes[ref]
			return node, ok
		})
		assert.Same(t, nodes[strconv.Itoa(length)], end.target)
	}
	assert.Equal(t, length, lookups)
}

// chainOf returns n references, each naming the next, with the last naming
// close, and the lookup that resolves them. A nil close leaves the last
// reference naming an inline parameter, and an index into the chain closes it
// into a cycle there.
func chainOf(n int, close *int) ([]*parser.Parameter, *parser.Parameter, func(string) (*parser.Parameter, bool)) {
	end := &parser.Parameter{Name: "q", In: "query"}
	nodes := make([]*parser.Parameter, n)
	byRef := make(map[string]*parser.Parameter, n+1)
	byRef["end"] = end
	for i := range n {
		nodes[i] = &parser.Parameter{Ref: strconv.Itoa(i + 1), Description: "link " + strconv.Itoa(i)}
		byRef[strconv.Itoa(i)] = nodes[i]
	}
	switch {
	case n == 0:
	case close == nil:
		nodes[n-1].Ref = "end"
	default:
		nodes[n-1].Ref = strconv.Itoa(*close)
	}
	return nodes, end, func(ref string) (*parser.Parameter, bool) {
		node, ok := byRef[ref]
		return node, ok
	}
}

// A chain or a cycle has the same end whether follow searches the references
// it has walked as a list or as a set, on either side of the length where it
// switches, and every reference walked is remembered with that end and the
// description the chain from it would give.
func TestChainEndsEitherSideOfTheScanLength(t *testing.T) {
	lengths := []int{1, 2, chainScanLength - 1, chainScanLength, chainScanLength + 1, chainScanLength + 2, 3 * chainScanLength}
	for _, n := range lengths {
		t.Run("chain of "+strconv.Itoa(n), func(t *testing.T) {
			nodes, end, next := chainOf(n, nil)
			ends := chainEnds[parser.Parameter]{}
			got := ends.follow(nodes[0], parameterLink, next)
			assert.Same(t, end, got.target)
			assert.Empty(t, got.unfollowed)
			assert.Equal(t, "link 0", got.description)
			assert.Len(t, ends, n)
			for i, node := range nodes {
				want := got
				want.description = "link " + strconv.Itoa(i)
				assert.Equal(t, want, ends[node])
			}
		})
		// A cycle through every reference, and one entered after a tail of
		// half the references.
		for _, at := range []int{0, n / 2} {
			t.Run("cycle of "+strconv.Itoa(n-at)+" after "+strconv.Itoa(at), func(t *testing.T) {
				nodes, _, next := chainOf(n, &at)
				ends := chainEnds[parser.Parameter]{}
				got := ends.follow(nodes[0], parameterLink, next)
				assert.Equal(t, chainEnd[parser.Parameter]{}, got)
				assert.Len(t, ends, n)
				for _, node := range nodes {
					assert.Equal(t, got, ends[node])
				}
			})
		}
	}
}

// A chain no longer than the scan length is followed without allocating, so a
// document whose references name their targets directly pays nothing per
// reference for the cycle check.
func TestChainEndsShortChainAllocatesNothing(t *testing.T) {
	for _, n := range []int{1, chainScanLength} {
		nodes, end, next := chainOf(n, nil)
		var ends chainEnds[parser.Parameter]
		var got chainEnd[parser.Parameter]
		allocs := testing.AllocsPerRun(100, func() {
			got = ends.follow(nodes[0], parameterLink, next)
		})
		assert.Same(t, end, got.target)
		assert.Zero(t, allocs, "chain of %d", n)
	}
}
