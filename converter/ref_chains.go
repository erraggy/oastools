// ref_chains.go follows chains of component references. The converter rewrites
// every link of a chain, so it follows one however long, and remembers where
// each link ends so that a whole map of aliases costs one walk.

package converter

import "slices"

// chainEnd is where a chain of references ends.
type chainEnd[T any] struct {
	// target is the object reached, which is not a reference. It is nil for a
	// chain that cannot be followed.
	target *T
	// unfollowed is the $ref naming nothing that stopped the chain, or "" when
	// the chain is a cycle.
	unfollowed string
	// description is the one given by the outermost reference giving one,
	// whether the chain reaches a target or stops at a reference naming nothing.
	description string
}

// chainEnds remembers where each reference followed so far ends. A nil map
// follows chains without remembering them.
type chainEnds[T any] map[*T]chainEnd[T]

// chainScanLength is how many links follow keeps in a list it searches before
// it builds a set of them. A document's chains are a link or two long, so most
// follows build no set at all.
const chainScanLength = 8

// follow returns where the chain starting at node ends. link reads an object's
// $ref and description, and next finds what a $ref names.
func (ends chainEnds[T]) follow(node *T, link func(*T) (ref, description string), next func(ref string) (*T, bool)) chainEnd[T] {
	var end chainEnd[T]
	// walked lists every reference followed, in order, and seen holds the same
	// references once the list is too long to search.
	var first [chainScanLength]*T
	walked := first[:0]
	var seen map[*T]bool
	for node != nil {
		if known, ok := ends[node]; ok {
			end = known
			break
		}
		ref, _ := link(node)
		if ref == "" {
			end.target = node
			break
		}
		if seen != nil && seen[node] || seen == nil && slices.Contains(walked, node) {
			break
		}
		walked = append(walked, node)
		switch {
		case seen != nil:
			seen[node] = true
		case len(walked) > chainScanLength:
			seen = make(map[*T]bool, 2*len(walked))
			for _, w := range walked {
				seen[w] = true
			}
		}
		named, ok := next(ref)
		if !ok {
			end.unfollowed = ref
			break
		}
		node = named
	}
	// Innermost first, so that an outer reference's description wins.
	for i := len(walked) - 1; i >= 0; i-- {
		// A cycle keeps none: its members would each find a different one.
		if _, description := link(walked[i]); description != "" && (end.target != nil || end.unfollowed != "") {
			end.description = description
		}
		if ends != nil {
			ends[walked[i]] = end
		}
	}
	return end
}
