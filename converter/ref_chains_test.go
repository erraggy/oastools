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
