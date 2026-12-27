package jsonpath

import (
	"fmt"
	"log/slog"
	"reflect"
)

// jsonpathLogger is used for warning-level log output (e.g., depth limit
// truncation). Tests swap it with a discard logger to suppress expected noise.
var jsonpathLogger = slog.Default()

// Get evaluates the path against the document and returns all matching values.
//
// The document should be a map[string]any or []any structure (typically from
// JSON/YAML unmarshaling). Returns an empty slice if no matches are found.
func (p *Path) Get(doc any) []any {
	if len(p.segments) == 0 {
		return nil
	}

	// Start with root
	current := []any{doc}

	// Apply each segment after root
	for i := 1; i < len(p.segments); i++ {
		seg := p.segments[i]
		current = applySegment(current, seg)
		if len(current) == 0 {
			return nil
		}
	}

	return current
}

// Set sets the value at all matching locations in the document.
//
// Returns an error if no matches are found or if the path cannot be traversed.
// The document is modified in place.
func (p *Path) Set(doc any, value any) error {
	if len(p.segments) < 2 {
		return fmt.Errorf("jsonpath: cannot set on root path")
	}

	// Get the parent nodes and the final key
	parentPath := &Path{
		raw:      p.raw,
		segments: p.segments[:len(p.segments)-1],
	}

	parents := parentPath.Get(doc)
	if len(parents) == 0 {
		return fmt.Errorf("jsonpath: no matches for parent path")
	}

	lastSeg := p.segments[len(p.segments)-1]

	for _, parent := range parents {
		if err := setInParent(parent, lastSeg, value); err != nil {
			return err
		}
	}

	return nil
}

// Remove removes all matching nodes from the document.
//
// Returns the modified document. For maps, matching keys are deleted.
// For arrays, matching elements are spliced out (not set to nil).
// Returns the original document unmodified (not an error) if the path matches
// no nodes — callers that need to distinguish no-match from success should
// pre-check with Get.
func (p *Path) Remove(doc any) (any, error) {
	if len(p.segments) < 2 {
		return nil, fmt.Errorf("jsonpath: cannot remove root")
	}

	lastSeg := p.segments[len(p.segments)-1]
	parentPath := &Path{
		raw:      p.raw,
		segments: p.segments[:len(p.segments)-1],
	}

	// When the parent is the root document, apply removal directly.
	if len(parentPath.segments) <= 1 {
		return removeFromParent(doc, lastSeg), nil
	}

	// For deeper paths, go one level further to the grandparent. This lets us
	// update the grandparent's reference to the parent slice when splicing,
	// since a new slice header cannot be reflected through a plain any parameter.
	grandParentPath := &Path{
		raw:      p.raw,
		segments: p.segments[:len(p.segments)-2],
	}
	parentSeg := p.segments[len(p.segments)-2]

	grandParents := grandParentPath.Get(doc)
	if len(grandParents) == 0 {
		return doc, nil
	}

	for _, gp := range grandParents {
		modifyInParent(gp, parentSeg, func(v any) any {
			return removeFromParent(v, lastSeg)
		})
	}

	return doc, nil
}

// Modify applies a transformation function to all matching nodes.
//
// The function receives each matched value and should return the new value.
// The document is modified in place. For the root path ("$"), the document
// must be a map[string]any; fn is expected to mutate it in place (as the
// overlay package's merge does). Root replacement via fn's return value is not supported since
// the caller's variable cannot be reassigned.
//
// Documents are expected to be trees, as decoding YAML or JSON produces. A
// document built in Go that shares a container between two places is still
// walked once per container, so the work stays bounded, but fn is called once
// for each place a shared container sits, and the order in which shared
// containers are processed is not defined. A callback that adds nodes to a
// container shared between places can therefore see them again.
func (p *Path) Modify(doc any, fn func(any) any) error {
	if len(p.segments) < 2 {
		m, ok := doc.(map[string]any)
		if !ok || m == nil {
			return fmt.Errorf("jsonpath: root path Modify requires a non-nil map document; got %T", doc)
		}
		// fn is expected to mutate the map in place; return value is ignored.
		fn(m)
		return nil
	}

	// Get the parent nodes and the final segment
	parentPath := &Path{
		raw:      p.raw,
		segments: p.segments[:len(p.segments)-1],
	}

	parents := parentPath.Get(doc)
	if len(parents) == 0 {
		return nil // No matches - nothing to modify
	}

	lastSeg := p.segments[len(p.segments)-1]

	if rs, ok := lastSeg.(RecursiveSegment); ok && rs.Child != nil {
		// Parents can contain one another, so applying the descent under each
		// would call fn on a node once per matched ancestor. Gather every
		// container once, before any change, and apply the child segment to each.
		var containers []any
		seen := &visitSet{}
		for _, parent := range parents {
			collectContainers(parent, &containers, 0, seen)
		}
		// Deepest first: fn changes the node it is given, so a container must
		// have handled its own children before it is itself handed to fn as a
		// child, or it would see what fn just added. Containers were collected
		// ancestors-first, so reverse order puts descendants ahead.
		containers = dedupeNodes(containers)
		for i := len(containers) - 1; i >= 0; i-- {
			modifyInParentAt(containers[i], rs.Child, fn, 0)
		}
		return nil
	}

	for _, parent := range parents {
		modifyInParent(parent, lastSeg, fn)
	}

	return nil
}

// applySegment applies a segment to a list of current nodes and returns the results.
func applySegment(current []any, seg Segment) []any {
	var results []any
	var visits *visitSet // shared by every start node of a recursive segment

	for _, node := range current {
		switch s := seg.(type) {
		case ChildSegment:
			if m, ok := node.(map[string]any); ok {
				if val, exists := m[s.Key]; exists {
					results = append(results, val)
				}
			}

		case WildcardSegment:
			switch v := node.(type) {
			case map[string]any:
				for _, val := range v {
					results = append(results, val)
				}
			case []any:
				results = append(results, v...)
			}

		case IndexSegment:
			if arr, ok := node.([]any); ok {
				idx := s.Index
				if idx < 0 {
					idx = len(arr) + idx // Negative indexing
				}
				if idx >= 0 && idx < len(arr) {
					results = append(results, arr[idx])
				}
			}

		case FilterSegment:
			// Filter selector iterates into a collection and selects matching children.
			// For arrays: iterate elements, include those matching filter
			// For maps: iterate values, include those matching filter
			switch v := node.(type) {
			case []any:
				for _, elem := range v {
					if evalFilter(elem, s.Expr) {
						results = append(results, elem)
					}
				}
			case map[string]any:
				for _, val := range v {
					if evalFilter(val, s.Expr) {
						results = append(results, val)
					}
				}
			}

		case RecursiveSegment:
			// Recursive descent searches all descendants
			if visits == nil {
				visits = &visitSet{}
			}
			results = append(results, recursiveDescend(node, s.Child, 0, visits)...)
		}
	}

	if _, ok := seg.(RecursiveSegment); ok && (len(current) > 1 || (visits != nil && visits.seen != nil)) {
		// With several start nodes, one can be inside another, so the same
		// subtree is reached twice. Without this, chained descents multiply:
		// $..*..*..*..* does work polynomial in the document size. A single
		// start node reaches each container of a tree once, so it is skipped,
		// unless the walk is remembering containers, which means the document
		// is not behaving like a tree and one may have been found twice.
		results = dedupeNodes(results)
	}

	return results
}

// nodeID identifies a map or slice by the memory it names.
type nodeID struct {
	ptr  uintptr
	kind reflect.Kind
	len  int
}

// nodeIDOf returns the identity of a non-empty map or slice. ok is false for
// anything else, which has no identity worth tracking.
func nodeIDOf(n any) (id nodeID, ok bool) {
	v := reflect.ValueOf(n)
	switch v.Kind() {
	case reflect.Map, reflect.Slice:
		if v.IsNil() || v.Len() == 0 {
			return nodeID{}, false
		}
		return nodeID{ptr: v.Pointer(), kind: v.Kind(), len: v.Len()}, true
	}
	return nodeID{}, false
}

// visitBudget is how many container visits a walk makes before it starts to
// remember them. A document decoded from YAML or JSON is a tree, in which no
// container is reached twice, so remembering is pure cost: a map entry per
// container. Only a document that shares containers needs it, and such a walk
// does far more visits than the document has containers, so remembering from
// here on bounds it. The work is at most the budget plus two visits per
// container. Counted on the ten real specs in the test corpus, nine have under
// 82,000 containers and only Microsoft Graph (about 360,000) goes past the
// budget, so ordinary documents never pay for remembering; and a document that
// does share containers costs milliseconds before tracking starts. It is a
// variable so a test can lower it.
var visitBudget = 1 << 18

// visitSet tracks which containers a walk has been into.
type visitSet struct {
	visits int
	seen   map[nodeID]int // nil until the budget is spent
}

// first reports whether n should be walked: always within the budget; after
// it, the first time, or again when this route reaches it more shallowly than
// any before. A walk cut off by the depth cap may have left part of a
// container unsearched, and a shallower route has to be allowed to finish it.
// Each container is then revisited at most once per depth, so the work stays
// bounded. Scalars and empty containers are always walked.
func (v *visitSet) first(n any, depth int) bool {
	switch n.(type) {
	case map[string]any, []any:
	default:
		return true
	}
	v.visits++
	if v.seen == nil {
		if v.visits <= visitBudget {
			return true
		}
		v.seen = make(map[nodeID]int)
	}
	id, ok := nodeIDOf(n)
	if !ok {
		return true
	}
	if shallowest, dup := v.seen[id]; dup && shallowest <= depth {
		return false
	}
	v.seen[id] = depth
	return true
}

// dedupeNodes removes repeated maps and slices, keeping first occurrences in
// order. Scalars are kept: a scalar repeats once per ancestor map in the input,
// which is bounded by the document's depth, not compounded.
func dedupeNodes(nodes []any) []any {
	if len(nodes) < 2 {
		return nodes
	}
	seen := make(map[nodeID]struct{}, len(nodes))
	out := nodes[:0]
	for _, n := range nodes {
		v := reflect.ValueOf(n)
		switch v.Kind() {
		case reflect.Map, reflect.Slice:
			if v.IsNil() || v.Len() == 0 {
				break
			}
			id := nodeID{ptr: v.Pointer(), kind: v.Kind(), len: v.Len()}
			if _, dup := seen[id]; dup {
				continue
			}
			seen[id] = struct{}{}
		}
		out = append(out, n)
	}
	return out
}

// maxRecursionDepth caps how deep recursive descent will traverse to prevent
// stack overflow on pathologically nested structures.
const maxRecursionDepth = 500

// recursiveDescend finds all nodes matching the child selector at any depth.
//
// seen holds the containers already visited in this descent. A document whose
// maps share children (built in Go, or resolved with shared copies) would
// otherwise be walked once per path to each.
func recursiveDescend(node any, child Segment, depth int, seen *visitSet) []any {
	if depth > maxRecursionDepth {
		jsonpathLogger.Warn("jsonpath recursive descent truncated at depth limit",
			"depth", depth,
			"maxDepth", maxRecursionDepth)
		return nil
	}

	var results []any

	// If child is nil, collect all descendants
	if child == nil {
		collectAllDescendants(node, &results, depth, seen)
		return results
	}

	// The nil-child walk above records its own visits.
	if !seen.first(node, depth) {
		return nil
	}

	// Apply child selector at this level first
	childResults := applySegment([]any{node}, child)
	results = append(results, childResults...)

	// Recurse into children
	switch v := node.(type) {
	case map[string]any:
		for _, val := range v {
			results = append(results, recursiveDescend(val, child, depth+1, seen)...)
		}
	case []any:
		for _, elem := range v {
			results = append(results, recursiveDescend(elem, child, depth+1, seen)...)
		}
	}

	return results
}

// collectAllDescendants collects all nodes in the tree (for bare ..)
func collectAllDescendants(node any, results *[]any, depth int, seen *visitSet) {
	if !seen.first(node, depth) {
		return
	}
	if depth > maxRecursionDepth {
		jsonpathLogger.Warn("jsonpath descendant collection truncated at depth limit",
			"depth", depth,
			"maxDepth", maxRecursionDepth)
		return
	}

	switch v := node.(type) {
	case map[string]any:
		for _, val := range v {
			*results = append(*results, val)
			collectAllDescendants(val, results, depth+1, seen)
		}
	case []any:
		for _, elem := range v {
			*results = append(*results, elem)
			collectAllDescendants(elem, results, depth+1, seen)
		}
	}
}

// setInParent sets a value in the parent at the location specified by the segment.
func setInParent(parent any, seg Segment, value any) error {
	switch s := seg.(type) {
	case ChildSegment:
		if m, ok := parent.(map[string]any); ok {
			m[s.Key] = value
			return nil
		}
		return fmt.Errorf("jsonpath: cannot set child on non-object")

	case IndexSegment:
		if arr, ok := parent.([]any); ok {
			idx := s.Index
			if idx < 0 {
				idx = len(arr) + idx
			}
			if idx >= 0 && idx < len(arr) {
				arr[idx] = value
				return nil
			}
			return fmt.Errorf("jsonpath: index %d out of bounds", s.Index)
		}
		return fmt.Errorf("jsonpath: cannot set index on non-array")

	case WildcardSegment:
		switch v := parent.(type) {
		case map[string]any:
			for key := range v {
				v[key] = value
			}
			return nil
		case []any:
			for i := range v {
				v[i] = value
			}
			return nil
		}
		return fmt.Errorf("jsonpath: cannot set wildcard on non-collection")

	case FilterSegment:
		switch v := parent.(type) {
		case map[string]any:
			for key, val := range v {
				if evalFilter(val, s.Expr) {
					v[key] = value
				}
			}
			return nil
		case []any:
			for i, elem := range v {
				if evalFilter(elem, s.Expr) {
					v[i] = value
				}
			}
			return nil
		}
		return fmt.Errorf("jsonpath: cannot apply filter on non-collection")

	default:
		return fmt.Errorf("jsonpath: unsupported segment type for set")
	}
}

// removeFromParent removes nodes from the parent at the location specified by the
// segment and returns the (possibly new) parent value. Callers must use the
// return value when the parent is a slice, since splicing produces a new header.
func removeFromParent(parent any, seg Segment) any {
	return removeFromParentAt(parent, seg, 0)
}

func removeFromParentAt(parent any, seg Segment, depth int) any {
	switch s := seg.(type) {
	case ChildSegment:
		if m, ok := parent.(map[string]any); ok {
			delete(m, s.Key)
		}

	case IndexSegment:
		if arr, ok := parent.([]any); ok {
			idx := s.Index
			if idx < 0 {
				idx = len(arr) + idx
			}
			if idx >= 0 && idx < len(arr) {
				return append(arr[:idx:idx], arr[idx+1:]...)
			}
		}

	case WildcardSegment:
		switch v := parent.(type) {
		case map[string]any:
			for key := range v {
				delete(v, key)
			}
		case []any:
			return v[:0]
		}

	case FilterSegment:
		switch v := parent.(type) {
		case map[string]any:
			for key, val := range v {
				if evalFilter(val, s.Expr) {
					delete(v, key)
				}
			}
		case []any:
			result := v[:0]
			for _, elem := range v {
				if !evalFilter(elem, s.Expr) {
					result = append(result, elem)
				}
			}
			return result
		}

	case RecursiveSegment:
		if s.Child != nil {
			if depth > maxRecursionDepth {
				jsonpathLogger.Warn("jsonpath recursive remove truncated at depth limit",
					"depth", depth, "maxDepth", maxRecursionDepth)
				return parent
			}
			// Remove child at this level, then recurse into all descendants.
			parent = removeFromParentAt(parent, s.Child, depth)
			switch v := parent.(type) {
			case map[string]any:
				for key, val := range v {
					v[key] = removeFromParentAt(val, seg, depth+1)
				}
			case []any:
				for i, elem := range v {
					v[i] = removeFromParentAt(elem, seg, depth+1)
				}
			}
		}
	}

	return parent
}

// modifyInParent applies a transformation function to matching nodes in the parent.
func modifyInParent(parent any, seg Segment, fn func(any) any) {
	modifyInParentAt(parent, seg, fn, 0)
}

func modifyInParentAt(parent any, seg Segment, fn func(any) any, depth int) {
	switch s := seg.(type) {
	case ChildSegment:
		if m, ok := parent.(map[string]any); ok {
			if val, exists := m[s.Key]; exists {
				m[s.Key] = fn(val)
			}
		}

	case IndexSegment:
		if arr, ok := parent.([]any); ok {
			idx := s.Index
			if idx < 0 {
				idx = len(arr) + idx
			}
			if idx >= 0 && idx < len(arr) {
				arr[idx] = fn(arr[idx])
			}
		}

	case WildcardSegment:
		switch v := parent.(type) {
		case map[string]any:
			for key, val := range v {
				v[key] = fn(val)
			}
		case []any:
			for i, elem := range v {
				v[i] = fn(elem)
			}
		}

	case FilterSegment:
		switch v := parent.(type) {
		case map[string]any:
			for key, val := range v {
				if evalFilter(val, s.Expr) {
					v[key] = fn(val)
				}
			}
		case []any:
			for i, elem := range v {
				if evalFilter(elem, s.Expr) {
					v[i] = fn(elem)
				}
			}
		}

	case RecursiveSegment:
		if s.Child != nil {
			if depth > maxRecursionDepth {
				jsonpathLogger.Warn("jsonpath recursive modify truncated at depth limit",
					"depth", depth, "maxDepth", maxRecursionDepth)
				return
			}
			// Freeze the containers before touching any of them. Applying fn
			// can insert new nodes, and a walk that descends into its own
			// insertions never ends (until the depth cap) when fn adds a
			// container to each one it visits.
			var containers []any
			collectContainers(parent, &containers, depth, &visitSet{})
			for _, c := range containers {
				modifyInParentAt(c, s.Child, fn, depth)
			}
		}
	}
}

// collectContainers appends node and every map or slice beneath it.
func collectContainers(node any, out *[]any, depth int, seen *visitSet) {
	if !seen.first(node, depth) {
		return
	}
	if depth > maxRecursionDepth {
		jsonpathLogger.Warn("jsonpath recursive modify truncated at depth limit",
			"depth", depth, "maxDepth", maxRecursionDepth)
		return
	}
	switch v := node.(type) {
	case map[string]any:
		*out = append(*out, v)
		for _, val := range v {
			collectContainers(val, out, depth+1, seen)
		}
	case []any:
		*out = append(*out, v)
		for _, elem := range v {
			collectContainers(elem, out, depth+1, seen)
		}
	}
}
