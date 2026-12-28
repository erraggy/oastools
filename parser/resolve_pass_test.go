package parser

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"testing"
	"unsafe"

	"github.com/erraggy/oastools/oaserrors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

// refOracle resolves a document by the rule ParseWithOptions documents, the
// slow way: from the document as written, recursively, keys in sorted order,
// sharing nothing. A $ref is replaced by its target as written, itself
// resolved by the same rule; a $ref to a target being expanded around it, to
// "#", or to nothing an object is found at is left as written.
//
// It also tracks the depth each value would sit at, the way the depth limit
// measures it: a value one level below its parent, and the target that
// replaces a $ref one level below where the $ref sat. With a cut, it counts
// the values the way the node limit counts them when the document passes the
// depth limit: following the document only to the cut, with a value past it
// counted as one. A $ref left in place is one value with every value written
// beside it, each at its depth, since those are copied at each use.
type refOracle struct {
	r        *RefResolver
	root     map[string]any
	targets  map[string]map[string]any
	path     []map[string]any
	maxDepth int
	circular bool

	cut    int
	values int64
	// capped stops the resolution once it holds more than MaxResolvedNodes
	// values, which is all a caller needs to know of a larger one.
	capped bool
}

// over reports whether a capped resolution has passed MaxResolvedNodes.
func (o *refOracle) over() bool {
	return o.capped && o.values > MaxResolvedNodes
}

// cutCount returns how many values the document holds, followed only to the
// depth cut, with file references read against baseDir.
func cutCount(root map[string]any, baseDir string, cut int) int64 {
	o := newRefOracle(root, baseDir)
	o.cut = cut
	o.resolve()
	return o.values
}

// past counts a value at depth, and reports whether it lies past the cut.
func (o *refOracle) past(depth int) bool {
	o.values++
	return o.cut > 0 && depth > o.cut || o.over()
}

func newRefOracle(root map[string]any, baseDir string) *refOracle {
	return &refOracle{
		r:       NewRefResolver(baseDir, 0, 0, 0),
		root:    root,
		targets: make(map[string]map[string]any),
	}
}

func (o *refOracle) resolve() any {
	if ref, ok := refNode(any(o.root)); ok {
		return o.ref(ref, 0)
	}
	return o.walk(o.root, 0)
}

func (o *refOracle) walk(node any, depth int) any {
	o.maxDepth = max(o.maxDepth, depth)
	if o.past(depth) {
		return node
	}
	switch v := node.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for _, k := range slices.Sorted(maps.Keys(v)) {
			if ref, ok := refNode(v[k]); ok {
				out[k] = o.ref(ref, depth+1)
				continue
			}
			out[k] = o.walk(v[k], depth+1)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, child := range v {
			if ref, ok := refNode(child); ok {
				out[i] = o.ref(ref, depth+1)
				continue
			}
			out[i] = o.walk(child, depth+1)
		}
		return out
	}
	return node
}

func (o *refOracle) ref(ref map[string]any, depth int) any {
	o.maxDepth = max(o.maxDepth, depth)
	if o.over() {
		return ref
	}
	if o.cut > 0 && depth > o.cut {
		o.values++
		return ref
	}
	written, _ := refOf(ref)
	if written == "#" {
		o.circular = true
		return o.leave(ref, depth)
	}
	target := o.target(written)
	if target == nil {
		return o.leave(ref, depth)
	}
	if slices.ContainsFunc(o.path, func(m map[string]any) bool { return mapID(m) == mapID(target) }) {
		o.circular = true
		return o.leave(ref, depth)
	}
	o.path = append(o.path, target)
	defer func() { o.path = o.path[:len(o.path)-1] }()
	if next, ok := refNode(any(target)); ok {
		return o.ref(next, depth+1)
	}
	return o.walk(target, depth+1)
}

// leave counts ref, an object holding a $ref left in place at depth, as one
// value with every value written beside it, and returns a copy of it.
func (o *refOracle) leave(ref map[string]any, depth int) any {
	o.values++
	for _, k := range slices.Sorted(maps.Keys(ref)) {
		if k != jsonKeyRef {
			o.written(ref[k], depth+1)
		}
	}
	return deepCopyJSONValue(ref)
}

// written counts node, at depth, and every value it holds as written.
func (o *refOracle) written(node any, depth int) {
	o.maxDepth = max(o.maxDepth, depth)
	if o.past(depth) {
		return
	}
	switch v := node.(type) {
	case map[string]any:
		for _, child := range v {
			o.written(child, depth+1)
		}
	case []any:
		for _, child := range v {
			o.written(child, depth+1)
		}
	}
}

func (o *refOracle) target(ref string) map[string]any {
	if target, ok := o.targets[ref]; ok {
		return target
	}
	resolved, err := o.r.Resolve(o.root, ref)
	target, _ := resolved.(map[string]any)
	if err != nil {
		target = nil
	}
	o.targets[ref] = target
	return target
}

// countValues counts the values in v the way resolution counts them against
// the node limit: an object holding a $ref is one value with every value
// written beside it.
func countValues(v any) int64 {
	switch v := v.(type) {
	case map[string]any:
		_, isRef := refOf(v)
		n := int64(1)
		for k, child := range v {
			if !isRef || k != jsonKeyRef {
				n += countValues(child)
			}
		}
		return n
	case []any:
		n := int64(1)
		for _, child := range v {
			n += countValues(child)
		}
		return n
	}
	return 1
}

func limitWarning(result *ParseResult) string {
	for _, w := range result.Warnings {
		for _, limit := range []string{"resolved_nodes", "ref_depth", "cached_documents"} {
			if strings.Contains(w, limit) {
				return limit
			}
		}
	}
	return ""
}

// requireMatchesOracle parses the document source names with resolution on and
// requires the result to be what the oracle gives, and the node and depth
// limits to be exact: the document resolves at each and comes back as written
// one below it. A document that passes the default node limit fails the test, since
// it comes back as written and there is nothing to compare.
func requireMatchesOracle(t *testing.T, baseDir string, source Option) {
	t.Helper()
	written, err := ParseWithOptions(source)
	require.NoError(t, err)
	require.NotNil(t, written.Data)
	asWritten, err := json.Marshal(written.Data)
	require.NoError(t, err)

	o := newRefOracle(written.Data, baseDir)
	o.capped = true
	want := o.resolve()
	require.False(t, o.over(), "the oracle's result passes the default node limit")

	result, err := ParseWithOptions(source, WithResolveRefs(true))
	require.NoError(t, err)
	require.Empty(t, limitWarning(result), "%v", result.Warnings)
	assert.Equal(t, want, any(result.Data))
	assert.Equal(t, o.circular, hasCircularWarning(result))

	_, err = json.Marshal(result.Data)
	require.NoError(t, err)
	_, err = yaml.Marshal(result.Data)
	require.NoError(t, err)

	n := countValues(result.Data)
	atLimit, err := ParseWithOptions(source, WithResolveRefs(true), WithMaxResolvedNodes(n))
	require.NoError(t, err)
	assert.Empty(t, limitWarning(atLimit), "the document holds %d values", n)
	below, err := ParseWithOptions(source, WithResolveRefs(true), WithMaxResolvedNodes(n-1))
	require.NoError(t, err)
	assert.Equal(t, "resolved_nodes", limitWarning(below))
	got, err := json.Marshal(below.Data)
	require.NoError(t, err)
	assert.JSONEq(t, string(asWritten), string(got), "a limit leaves the document as written")

	if o.maxDepth > 1 {
		atDepth, err := ParseWithOptions(source, WithResolveRefs(true), WithMaxRefDepth(o.maxDepth))
		require.NoError(t, err)
		assert.Empty(t, limitWarning(atDepth), "the document nests %d deep", o.maxDepth)
		tooDeep, err := ParseWithOptions(source, WithResolveRefs(true), WithMaxRefDepth(o.maxDepth-1))
		require.NoError(t, err)
		assert.Equal(t, "ref_depth", limitWarning(tooDeep))

		// Past both limits, the node limit is reported when the values to the
		// depth limit, each one past it counting as one, pass it.
		cut := cutCount(written.Data, baseDir, o.maxDepth-1)
		both, err := ParseWithOptions(source, WithResolveRefs(true), WithMaxRefDepth(o.maxDepth-1), WithMaxResolvedNodes(cut-1))
		require.NoError(t, err)
		assert.Equal(t, "resolved_nodes", limitWarning(both), "%d values to the depth limit", cut)
		depthOnly, err := ParseWithOptions(source, WithResolveRefs(true), WithMaxRefDepth(o.maxDepth-1), WithMaxResolvedNodes(cut))
		require.NoError(t, err)
		assert.Equal(t, "ref_depth", limitWarning(depthOnly), "%d values to the depth limit", cut)
	}
}

// Every top-level fixture that is a document resolves to what the oracle gives,
// with exact limits, and to a document JSON and YAML can write, which a Go
// pointer cycle would make them loop on.
func TestResolveMatchesOracle_Fixtures(t *testing.T) {
	// Files that hold only what other fixtures refer to. None is a document, so
	// each must be refused when parsed alone, for naming no OpenAPI version.
	fragments := []string{"common-schemas.yaml"}
	var files []string
	for _, pattern := range []string{"*.yaml", "*.json"} {
		matches, err := filepath.Glob(filepath.Join("..", "testdata", pattern))
		require.NoError(t, err)
		files = append(files, matches...)
	}
	require.NotEmpty(t, files)
	for _, fragment := range fragments {
		assert.Contains(t, files, filepath.Join("..", "testdata", fragment), "every listed fragment is a fixture")
	}
	for _, file := range files {
		t.Run(filepath.Base(file), func(t *testing.T) {
			if slices.Contains(fragments, filepath.Base(file)) {
				_, err := ParseWithOptions(WithFilePath(file))
				require.ErrorContains(t, err, "unable to detect OpenAPI version", "a listed fragment is readable and is not a document")
				return
			}
			requireMatchesOracle(t, filepath.Dir(file), WithFilePath(file))
		})
	}
}

// referenceGraph returns a small document whose schemas refer to one another at
// random: chains, cycles, references into the middle of a schema, dangling
// references, "#", arrays, and keys beside a $ref.
func referenceGraph(seed uint64) string {
	rng := rand.New(rand.NewPCG(seed, 7))
	n := 1 + rng.IntN(5)
	refTo := func() string {
		switch k := rng.IntN(20); {
		case k == 0:
			return `'#'`
		case k == 1:
			return `'#/components/schemas/Missing'`
		case k < 5:
			return fmt.Sprintf(`'#/components/schemas/S%d/properties/p0'`, rng.IntN(n))
		default:
			return fmt.Sprintf(`'#/components/schemas/S%d'`, rng.IntN(n))
		}
	}
	ref := func() string {
		if rng.IntN(5) == 0 {
			return fmt.Sprintf("{$ref: %s, description: beside}", refTo())
		}
		return fmt.Sprintf("{$ref: %s}", refTo())
	}
	value := func() string {
		switch rng.IntN(5) {
		case 0:
			return "{type: string}"
		case 1:
			return fmt.Sprintf("{type: array, items: %s}", ref())
		case 2:
			return fmt.Sprintf("{type: object, properties: {q: %s, r: {type: integer}}}", ref())
		default:
			return ref()
		}
	}
	var b strings.Builder
	b.WriteString("openapi: 3.0.3\ninfo: {title: t, version: \"1\"}\npaths:\n")
	for i := range 1 + rng.IntN(2) {
		fmt.Fprintf(&b, "  /p%d:\n    get:\n      responses:\n        \"200\":\n          description: ok\n          content:\n            application/json:\n              schema: %s\n", i, ref())
	}
	b.WriteString("components:\n  schemas:\n")
	for i := range n {
		if rng.IntN(6) == 0 {
			fmt.Fprintf(&b, "    S%d: %s\n", i, ref())
			continue
		}
		fmt.Fprintf(&b, "    S%d:\n      type: object\n      properties:\n", i)
		for j := range 1 + rng.IntN(2) {
			fmt.Fprintf(&b, "        p%d: %s\n", j, value())
		}
	}
	return b.String()
}

// Seeded generated documents resolve to what the oracle gives, with exact
// limits.
func TestResolveMatchesOracle_GeneratedGraphs(t *testing.T) {
	for seed := range uint64(300) {
		spec := referenceGraph(seed)
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			requireMatchesOracle(t, "", WithBytes([]byte(spec)))
		})
	}
}

// chainSchemas returns a document whose schemas each refer to the next one, n
// of them, with the last referring to nothing.
func chainSchemas(n int) string {
	var b strings.Builder
	b.WriteString("openapi: 3.0.3\ninfo: {title: t, version: \"1\"}\npaths: {}\ncomponents:\n  schemas:\n")
	for i := range n - 1 {
		fmt.Fprintf(&b, "    S%d: {type: object, properties: {n: {$ref: '#/components/schemas/S%d'}}}\n", i, i+1)
	}
	fmt.Fprintf(&b, "    S%d: {type: string}\n", n-1)
	return b.String()
}

// A chain a little longer than the depth limit comes back as written, with the
// depth limit as its only warning, on every run.
func TestResolveChainPastTheDepthLimitComesBackAsWritten(t *testing.T) {
	spec := []byte(chainSchemas(30))
	plain, err := ParseWithOptions(WithBytes(spec))
	require.NoError(t, err)

	result := requireStableResolution(t, WithBytes(spec), WithMaxRefDepth(20))
	assert.Equal(t, plain.Data, result.Data)
	require.Len(t, result.Warnings, 1)
	assert.Contains(t, result.Warnings[0], "ref_depth")
}

// The search for cycles keeps its own stack: a chain far longer than the depth
// limit is read with no Go recursion proportional to its length. The stack
// limit is far below what one frame per link would need, and passing it ends
// the process, so recursion fails the test rather than passing it slowly.
func TestResolveSearchUsesNoRecursionPerLink(t *testing.T) {
	const links = 200_000
	schemas := make(map[string]any, links)
	for i := range links - 1 {
		schemas[fmt.Sprintf("S%d", i)] = map[string]any{
			"type": "object",
			"properties": map[string]any{
				"n": map[string]any{"$ref": fmt.Sprintf("#/components/schemas/S%d", i+1)},
			},
		}
	}
	schemas[fmt.Sprintf("S%d", links-1)] = map[string]any{"type": "string"}
	doc := map[string]any{"openapi": "3.0.3", "components": map[string]any{"schemas": schemas}}

	defer debug.SetMaxStack(debug.SetMaxStack(8 << 20))
	err := NewRefResolver("", 0, 0, 0).ResolveAllRefs(doc)

	var limit *oaserrors.ResourceLimitError
	require.ErrorAs(t, err, &limit)
	assert.Equal(t, "#/components/schemas/S1", at(t, doc, "components", "schemas", "S0", "properties", "n", "$ref"),
		"a limit leaves the document as written")
}

// A document built in Go may nest far past the depth limit. It is read only to
// the limit, so its depth costs no Go stack, and it comes back as written. The
// stack limit is far below what one frame per level would need.
func TestResolveReadsADeepDocumentOnlyToTheDepthLimit(t *testing.T) {
	const levels = 100_000
	var nested any = "leaf"
	for range levels {
		nested = []any{nested}
	}
	doc := map[string]any{"x": nested}

	prev := debug.SetMaxStack(4 << 20)
	t.Cleanup(func() { debug.SetMaxStack(prev) })
	err := NewRefResolver("", 0, 0, 0).ResolveAllRefs(doc)

	var limit *oaserrors.ResourceLimitError
	require.ErrorAs(t, err, &limit)
	assert.Equal(t, "ref_depth", limit.ResourceType)
	require.Len(t, doc, 1)
	value := doc["x"]
	for level := range levels {
		list, ok := value.([]any)
		require.True(t, ok, "level %d", level)
		require.Len(t, list, 1, "level %d", level)
		value = list[0]
	}
	assert.Equal(t, "leaf", value, "the document comes back as written")
}

// A reference past the depth limit is never read: the document is too deep
// wherever it sits, so a file it names is not loaded and its failure is not
// reported beside the limit.
func TestResolveReadsNoReferencePastTheDepthLimit(t *testing.T) {
	doc := map[string]any{"a": map[string]any{"b": map[string]any{"c": map[string]any{
		"d": map[string]any{"$ref": "./missing.yaml"},
	}}}}
	err := NewRefResolver(t.TempDir(), 3, 0, 0).ResolveAllRefs(doc)
	var limit *oaserrors.ResourceLimitError
	require.ErrorAs(t, err, &limit)
	assert.Equal(t, "ref_depth", limit.ResourceType)
	assert.Len(t, joinedErrors(err), 1, "the limit is the only error")
}

// A target that leads to no cycle is counted by its size, which holds each
// $ref left in place with every value beside it, nested maps and lists
// included, so counting it by its size agrees with walking it at every limit.
func TestResolveCountsSiblingsWithinATargetCountedBySize(t *testing.T) {
	tests := []struct {
		name string
		spec string
	}{
		{
			name: "a map beside a $ref to the document is deepest",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    T:
      properties:
        p: {$ref: '#', x-map: {a: {b: {c: 1}}}}
        q: {$ref: '#/components/schemas/Missing', x-list: [1]}
    U: {properties: {t: {$ref: '#/components/schemas/T'}}}
`,
		},
		{
			name: "a list beside a $ref that names nothing is deepest",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    T:
      properties:
        p: {$ref: '#', x-map: {a: 1}}
        q: {$ref: '#/components/schemas/Missing', x-list: [[[1, 2]]]}
    U: {properties: {t: {$ref: '#/components/schemas/T'}}}
`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			requireMatchesOracle(t, "", WithBytes([]byte(tt.spec)))
		})
	}
}

// refBesideSiblings returns a document whose schema X is a $ref to "#" with a
// map of entries values beside it, used by uses properties of U.
func refBesideSiblings(entries, uses int) (doc, props map[string]any) {
	sibling := make(map[string]any, entries)
	for i := range entries {
		sibling[fmt.Sprintf("k%d", i)] = map[string]any{"v": i}
	}
	props = make(map[string]any, uses)
	for i := range uses {
		props[fmt.Sprintf("u%d", i)] = map[string]any{"$ref": "#/components/schemas/X"}
	}
	return map[string]any{"components": map[string]any{"schemas": map[string]any{
		"X": map[string]any{"$ref": "#", "x-sibling": sibling},
		"U": map[string]any{"properties": props},
	}}}, props
}

// A $ref left in place keeps the keys beside it, and they are copied at each
// use, so the count holds each use to every value written beside the $ref. A
// sibling of 5,000 entries used 400 times passes a node limit the document as
// written is well within, and the document comes back as written having copied
// nothing.
func TestResolveCountsTheSiblingsOfARefLeftInPlace(t *testing.T) {
	const entries, uses, limit = 5000, 400, 20_000
	for _, shallow := range []bool{false, true} {
		t.Run(fmt.Sprintf("ShallowCopy=%v", shallow), func(t *testing.T) {
			doc, props := refBesideSiblings(entries, uses)
			r := NewRefResolver("", 0, 0, 0)
			r.ShallowCopy = shallow
			r.SetMaxResolvedNodes(limit)

			var before, after runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&before)
			err := r.ResolveAllRefs(doc)
			runtime.ReadMemStats(&after)

			var limitErr *oaserrors.ResourceLimitError
			require.ErrorAs(t, err, &limitErr)
			assert.Equal(t, "resolved_nodes", limitErr.ResourceType)
			for name, use := range props {
				require.Equal(t, map[string]any{"$ref": "#/components/schemas/X"}, use, name)
			}
			assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(siblingCountBytesBound))
		})
	}
}

// siblingCountBytesBound bounds the bytes counting refBesideSiblings(5000, 400)
// may allocate. Counting it takes about 17 KB; copying the sibling at every use
// takes about 770 MB.
const siblingCountBytesBound = 64 << 10

// A $ref left in place with a small map beside it is copied at each use, as
// written. It counts as one value with each value beside it: X, x-sibling, k0,
// its v, k1 and its v make six, where X is declared and at each of the three
// uses, and with the document, components, schemas, U and properties the
// resolved document holds 29.
func TestResolveLeavesARefWithSiblingsAsWritten(t *testing.T) {
	want := map[string]any{"$ref": "#", "x-sibling": map[string]any{
		"k0": map[string]any{"v": 0},
		"k1": map[string]any{"v": 1},
	}}
	for _, shallow := range []bool{false, true} {
		t.Run(fmt.Sprintf("ShallowCopy=%v", shallow), func(t *testing.T) {
			doc, props := refBesideSiblings(2, 3)
			r := NewRefResolver("", 0, 0, 0)
			r.ShallowCopy = shallow
			r.SetMaxResolvedNodes(29)
			require.NoError(t, r.ResolveAllRefs(doc))
			assert.True(t, r.HasCircularRefs())
			for name, use := range props {
				assert.Equal(t, want, use, name)
			}

			doc, props = refBesideSiblings(2, 3)
			r.SetMaxResolvedNodes(28)
			var limitErr *oaserrors.ResourceLimitError
			require.ErrorAs(t, r.ResolveAllRefs(doc), &limitErr)
			assert.Equal(t, "resolved_nodes", limitErr.ResourceType)
			for name, use := range props {
				assert.Equal(t, map[string]any{"$ref": "#/components/schemas/X"}, use, name)
			}
		})
	}
}

// Values beside a $ref left in place are held to the depth limit like any
// other. u0 sits five levels below the document and the X left in place there
// one more, as a $ref inlined is a level, so the value of k0's v sits at nine,
// and in the list form, the innermost list's member does.
func TestResolveHoldsTheSiblingsOfARefLeftInPlaceToTheDepthLimit(t *testing.T) {
	tests := []struct {
		name    string
		sibling any
	}{
		{name: "a map", sibling: map[string]any{"k0": map[string]any{"v": 0}}},
		{name: "a list", sibling: []any{[]any{0}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			build := func() (doc, use map[string]any) {
				use = map[string]any{"$ref": "#/components/schemas/X"}
				return map[string]any{"components": map[string]any{"schemas": map[string]any{
					"X": map[string]any{"$ref": "#", "x-sibling": deepCopyJSONValue(tt.sibling)},
					"U": map[string]any{"properties": map[string]any{"u0": use}},
				}}}, use
			}
			doc, _ := build()
			require.NoError(t, NewRefResolver("", 9, 0, 0).ResolveAllRefs(doc))

			doc, use := build()
			var limitErr *oaserrors.ResourceLimitError
			require.ErrorAs(t, NewRefResolver("", 8, 0, 0).ResolveAllRefs(doc), &limitErr)
			assert.Equal(t, "ref_depth", limitErr.ResourceType)
			assert.Equal(t, map[string]any{"$ref": "#/components/schemas/X"}, use)
		})
	}
}

// resolveAllocBound bounds what resolving a document that passes the node
// limit may allocate.
const resolveAllocBound = 400

// diamondBytesBound bounds the bytes resolving diamonds(12, 50) in place may
// allocate. Resolving it takes about 14 KB; walking a target a second time where
// the document declares it takes about 25 KB, and walking one at every use
// about 160 MB.
const diamondBytesBound = 20 << 10

// A document that will come back as written is only counted: nothing is
// copied, so a fan-out that passes the node limit costs no more than reading
// the document's references.
func TestResolvePastTheNodeLimitBuildsNothing(t *testing.T) {
	doc, ok := yamlValue(t, fullyConnectedSchemas(8)).(map[string]any)
	require.True(t, ok)
	allocs := testing.AllocsPerRun(3, func() {
		r := NewRefResolver("", 0, 0, 0)
		r.SetMaxResolvedNodes(20_000)
		err := r.ResolveAllRefs(doc)
		var limit *oaserrors.ResourceLimitError
		require.ErrorAs(t, err, &limit)
	})
	assert.Less(t, allocs, float64(resolveAllocBound))
	assert.Equal(t, "#/components/schemas/N1", at(t, doc, "components", "schemas", "N0", "properties", "p1", "$ref"))
}

// When a document passes both limits, the node limit is the one reported, on
// every run, when the values within the depth limit, each value past it
// counting as one, pass it; the depth limit is reported otherwise.
func TestResolveBothLimitsReportOneLimit(t *testing.T) {
	spec := []byte(`
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    T: {properties: {a: {properties: {b: {properties: {c: {properties: {d: {type: string}}}}}}}}}
    U: {properties: {t: {$ref: '#/components/schemas/T'}}}
`)
	full, err := ParseWithOptions(WithBytes(spec), WithResolveRefs(true))
	require.NoError(t, err)
	require.Empty(t, limitWarning(full))
	values := countValues(full.Data)
	written, err := ParseWithOptions(WithBytes(spec))
	require.NoError(t, err)
	o := newRefOracle(written.Data, "")
	o.resolve()

	for depth := 8; depth <= 11; depth++ {
		for nodes := values - 8; nodes <= values+2; nodes++ {
			t.Run(fmt.Sprintf("depth %d nodes %d", depth, nodes), func(t *testing.T) {
				result := requireStableResolution(t, WithBytes(spec), WithMaxRefDepth(depth), WithMaxResolvedNodes(nodes))
				want := ""
				switch {
				case cutCount(written.Data, "", depth) > nodes:
					want = "resolved_nodes"
				case o.maxDepth > depth:
					want = "ref_depth"
				}
				assert.Equal(t, want, limitWarning(result))
			})
		}
	}
}

// writeFiles writes each named file into dir.
func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600))
	}
}

// The external document limit counts the distinct documents the references
// name that load. One that fails to load is reported and not counted, so the
// rest of the document still resolves, and since the documents that load are
// the same whatever order the references are read in, so is the outcome. Once
// the limit is passed the document comes back as written, with the limit as
// its only warning.
func TestResolveDocumentLimitCountsDocumentsThatLoad(t *testing.T) {
	tests := []struct {
		name  string
		files map[string]string
		limit int
		// wantType is the type components.schemas.A resolves to, or "" for a
		// document that comes back as written.
		wantType string
		// warning is held in every warning given.
		warning string
	}{
		{
			name: "a missing document does not count toward the limit",
			files: map[string]string{
				"openapi.yaml": `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    A: {$ref: './a.yaml'}
    M: {$ref: './missing.yaml'}
`,
				"a.yaml": `type: string
`,
			},
			limit:    1,
			wantType: "string",
			warning:  "missing.yaml",
		},
		{
			name: "two references into one missing document do not count toward the limit",
			files: map[string]string{
				"openapi.yaml": `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    A: {$ref: './a.yaml'}
    M: {$ref: './missing.yaml'}
    X: {$ref: './missing.yaml#/x'}
`,
				"a.yaml": `type: string
`,
			},
			limit:    2,
			wantType: "string",
			warning:  "missing.yaml",
		},
		{
			name: "two documents that load pass a limit of one",
			files: map[string]string{
				"openapi.yaml": `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    A: {$ref: './a.yaml'}
    B: {$ref: './b.yaml'}
    M: {$ref: './missing.yaml'}
`,
				"a.yaml": `type: string
`,
				"b.yaml": `type: integer
`,
			},
			limit:   1,
			warning: "cached_documents",
		},
		{
			name: "three documents on a cycle and a missing one resolve within a limit of three",
			files: map[string]string{
				"openapi.yaml": `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {$ref: './a.yaml'}
components:
  schemas:
    A: {$ref: './a.yaml'}
    Missing1: {$ref: './missing.yaml'}
    Missing2: {$ref: './missing.yaml#/x'}
`,
				"a.yaml": `
type: object
properties:
  b: {$ref: './b.yaml'}
`,
				"b.yaml": `
type: object
properties:
  a: {$ref: './a.yaml'}
  c: {$ref: './c.yaml'}
`,
				"c.yaml": `
type: object
properties:
  a: {$ref: './a.yaml'}
`,
			},
			limit:    3,
			wantType: "object",
			warning:  "missing.yaml",
		},
		{
			name: "three documents on a cycle and a missing one pass a limit of two",
			files: map[string]string{
				"openapi.yaml": `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {$ref: './a.yaml'}
components:
  schemas:
    A: {$ref: './a.yaml'}
    Missing1: {$ref: './missing.yaml'}
    Missing2: {$ref: './missing.yaml#/x'}
`,
				"a.yaml": `
type: object
properties:
  b: {$ref: './b.yaml'}
`,
				"b.yaml": `
type: object
properties:
  a: {$ref: './a.yaml'}
  c: {$ref: './c.yaml'}
`,
				"c.yaml": `
type: object
properties:
  a: {$ref: './a.yaml'}
`,
			},
			limit:   2,
			warning: "cached_documents",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			writeFiles(t, dir, tt.files)
			path := filepath.Join(dir, "openapi.yaml")
			plain, err := ParseWithOptions(WithFilePath(path))
			require.NoError(t, err)

			result := requireStableResolution(t, WithFilePath(path), WithMaxCachedDocuments(tt.limit))
			for _, w := range result.Warnings {
				if !strings.Contains(w, "Circular references") {
					assert.Contains(t, w, tt.warning)
				}
			}
			if tt.wantType == "" {
				require.Len(t, result.Warnings, 1)
				assert.Equal(t, plain.Data, result.Data, "the document must come back exactly as written")
				return
			}
			assert.Equal(t, tt.wantType, at(t, result.Data, "components", "schemas", "A", "type"))
			for _, w := range result.Warnings {
				assert.NotContains(t, w, "cached_documents")
			}
		})
	}
}

// At the default limit, a misspelt reference beside as many documents as the
// limit allows is reported, and every document that loads is resolved.
func TestResolveDocumentLimitIgnoresAMisspeltReference(t *testing.T) {
	dir := t.TempDir()
	var root strings.Builder
	root.WriteString(`openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
`)
	for i := range MaxCachedDocuments {
		fmt.Fprintf(&root, "    S%d: {$ref: './s%d.yaml'}\n", i, i)
		writeFiles(t, dir, map[string]string{fmt.Sprintf("s%d.yaml", i): `type: string
`})
	}
	fmt.Fprintf(&root, "    Typo: {$ref: './s%d.yaml'}\n", MaxCachedDocuments)
	writeFiles(t, dir, map[string]string{"openapi.yaml": root.String()})

	result, err := ParseWithOptions(WithFilePath(filepath.Join(dir, "openapi.yaml")), WithResolveRefs(true))
	require.NoError(t, err)
	require.Len(t, result.Warnings, 1)
	assert.Contains(t, result.Warnings[0], fmt.Sprintf("s%d.yaml", MaxCachedDocuments))
	for i := range MaxCachedDocuments {
		assert.Equal(t, "string", at(t, result.Data, "components", "schemas", fmt.Sprintf("S%d", i), "type"))
	}
}

// A chain of references across files ends at a schema whose own references
// are resolved too.
func TestResolveChainAcrossFilesResolvesItsEnd(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"openapi.yaml": `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    U: {properties: {x: {$ref: './link.yaml'}}}
`,
		"link.yaml": `$ref: './end.yaml'
`,
		"end.yaml": `
type: object
properties:
  a: {$ref: './leaf.yaml'}
`,
		"leaf.yaml": `type: integer
`,
	})
	result := requireStableResolution(t, WithFilePath(filepath.Join(dir, "openapi.yaml")))
	assert.Empty(t, result.Warnings)
	assert.Equal(t, yamlValue(t, `{type: integer}`), at(t, result.Data, "components", "schemas", "U", "properties", "x", "properties", "a"))
}

// The external document limit holds for documents fetched over HTTP as it does
// for files: the documents that load are counted, and one that fails to load
// is reported and not counted.
func TestResolveDocumentLimitOverHTTP(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/a.yaml":
			_, _ = w.Write([]byte(`type: string
`))
		case "/b.yaml":
			_, _ = w.Write([]byte(`type: integer
`))
		default:
			http.NotFound(w, req)
		}
	}))
	defer server.Close()
	fetch := func(url string) ([]byte, string, error) {
		resp, err := server.Client().Get(url) //nolint:noctx // test server
		if err != nil {
			return nil, "", err
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			return nil, "", fmt.Errorf("status %d", resp.StatusCode)
		}
		body, err := io.ReadAll(resp.Body)
		return body, resp.Header.Get("Content-Type"), err
	}

	tests := []struct {
		name  string
		names []string
		limit int
		// want is what each schema resolves to, or nil for a document that
		// comes back as written.
		want map[string]any
	}{
		{
			name:  "a missing document does not count toward the limit",
			names: []string{"a", "b", "missing"},
			limit: 2,
			want: map[string]any{
				"a":       map[string]any{"type": "string"},
				"b":       map[string]any{"type": "integer"},
				"missing": map[string]any{"$ref": server.URL + "/missing.yaml"},
			},
		},
		{
			name:  "two documents that load pass a limit of one",
			names: []string{"a", "b", "missing"},
			limit: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for range resolveRuns {
				schemas := make(map[string]any, len(tt.names))
				for _, name := range tt.names {
					schemas[name] = map[string]any{"$ref": server.URL + "/" + name + ".yaml"}
				}
				doc := map[string]any{"components": map[string]any{"schemas": schemas}}

				err := NewRefResolverWithHTTP("", server.URL, fetch, 0, tt.limit, 0).ResolveAllRefs(doc)
				require.Error(t, err)
				if tt.want == nil {
					assert.Contains(t, err.Error(), "cached_documents")
					for _, name := range tt.names {
						assert.Equal(t, map[string]any{"$ref": server.URL + "/" + name + ".yaml"}, schemas[name])
					}
					continue
				}
				assert.NotContains(t, err.Error(), "cached_documents")
				assert.Contains(t, err.Error(), "missing.yaml")
				assert.Equal(t, tt.want, schemas)
			}
		})
	}
}

// A chain that ends in a $ref to the whole document leaves that $ref as
// written at each use, and reports a circular reference, also where the
// document's own walk never meets the last link.
func TestResolveChainToTheDocumentIsCircular(t *testing.T) {
	tests := []struct {
		name  string
		files map[string]string
		// use is what components.schemas.U.properties.x resolves to.
		use string
	}{
		{
			name: "the last link is a schema the document declares",
			files: map[string]string{
				"openapi.yaml": `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Self: {$ref: '#'}
    Link: {$ref: '#/components/schemas/Self'}
    U: {type: object, properties: {x: {$ref: '#/components/schemas/Link'}}}
`,
			},
			use: `{$ref: '#'}`,
		},
		{
			// What x becomes is #655, a "#" written in another file naming
			// that file, so it is not asserted here.
			name: "the last link is another file",
			files: map[string]string{
				"openapi.yaml": `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    U: {properties: {x: {$ref: './hashlink.yaml'}}}
`,
				"hashlink.yaml": `$ref: '#'
`,
			},
		},
		{
			name: "the last link sits beside a $ref that is replaced",
			files: map[string]string{
				"openapi.yaml": `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    A: {$ref: '#/components/schemas/B', x-l: {$ref: '#'}}
    B: {type: string}
    U: {properties: {x: {$ref: '#/components/schemas/A/x-l'}}}
`,
			},
			use: `{$ref: '#'}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			writeFiles(t, dir, tt.files)
			result := requireStableResolution(t, WithFilePath(filepath.Join(dir, "openapi.yaml")))
			assert.True(t, hasCircularWarning(result))
			if tt.use != "" {
				assert.Equal(t, yamlValue(t, tt.use), at(t, result.Data, "components", "schemas", "U", "properties", "x"))
			}
		})
	}
}

// A target declared deeper than any place that uses it is held to the depth
// limit where it is declared: it is counted by its size there, not walked, so
// its own depth is checked there.
func TestResolveTargetDeclaredDeeperThanItsUse(t *testing.T) {
	requireMatchesOracle(t, "", WithBytes([]byte(`
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
x-use: {$ref: '#/x-defs/a/b/c/T'}
x-defs:
  a:
    b:
      c:
        T: {type: object, properties: {name: {type: string}}}
`)))
}

// A target that leads to no cycle is one value in ParseResult.Data, shared by
// every place that uses it, including a copy of a schema on a cycle that holds
// it.
func TestResolveSharesATargetWithinACopy(t *testing.T) {
	result := requireStableResolution(t, WithBytes([]byte(`
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /n:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {$ref: '#/components/schemas/Node'}
components:
  schemas:
    Node:
      type: object
      properties:
        next: {$ref: '#/components/schemas/Node'}
        meta:
          type: object
          properties:
            tag: {$ref: '#/components/schemas/Tag'}
    Tag: {type: string}
    Meta: {$ref: '#/components/schemas/Node/properties/meta'}
`)))
	declared, ok := at(t, result.Data, "components", "schemas", "Node", "properties", "meta").(map[string]any)
	require.True(t, ok)
	used, ok := at(t, result.Data, "paths", "/n", "get", "responses", "200", "content", "application/json", "schema", "properties", "meta").(map[string]any)
	require.True(t, ok)
	named, ok := at(t, result.Data, "components", "schemas", "Meta").(map[string]any)
	require.True(t, ok)

	assert.Equal(t, yamlValue(t, `{type: object, properties: {tag: {type: string}}}`), any(used))
	assert.True(t, mapID(declared) == mapID(used), "the copy of Node shares meta")
	assert.True(t, mapID(declared) == mapID(named), "Meta is meta")
}

// A document that is itself an object holding a $ref is replaced by what the
// $ref resolves to.
func TestResolveAllRefs_RootReference(t *testing.T) {
	text := `
$ref: '#/defs/A'
defs:
  A: {type: object, properties: {b: {$ref: '#/defs/B'}}}
  B: {type: string}
`
	doc, ok := yamlValue(t, text).(map[string]any)
	require.True(t, ok)
	written, ok := yamlValue(t, text).(map[string]any)
	require.True(t, ok)

	require.NoError(t, NewRefResolver("", 0, 0, 0).ResolveAllRefs(doc))
	assert.Equal(t, yamlValue(t, `{type: object, properties: {b: {type: string}}}`), any(doc))
	assert.Equal(t, newRefOracle(written, "").resolve(), any(doc))
}

// The source maps of the external documents a parse reads are merged in path
// order, so where two of them hold the same path the later file's location
// wins on every run.
func TestResolveMergesExternalSourceMapsInPathOrder(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"openapi.yaml": `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    A: {$ref: './a.yaml'}
    B: {$ref: './b.yaml'}
`,
		"a.yaml": `type: string
`,
		"b.yaml": `
description: b
type: integer
`,
	})
	path := filepath.Join(dir, "openapi.yaml")
	for range resolveRuns {
		result, err := ParseWithOptions(WithFilePath(path), WithResolveRefs(true), WithSourceMap(true))
		require.NoError(t, err)
		// a.yaml holds type on its first line, b.yaml on its third.
		require.Equal(t, 3, result.SourceMap.Get("$.type").Line)
	}
}

// A document a limit leaves as written holds nothing from the external
// documents, so their source maps are not merged, whichever loaded first.
func TestResolvePastALimitMergesNoExternalSourceMap(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"openapi.yaml": `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    A: {$ref: './a.yaml'}
    B: {$ref: './b.yaml'}
`,
		"a.yaml": `x-a: 1
type: string
`,
		"b.yaml": `type: integer
`,
	})
	path := filepath.Join(dir, "openapi.yaml")
	written, err := ParseWithOptions(WithFilePath(path), WithSourceMap(true))
	require.NoError(t, err)
	for range resolveRuns {
		result, err := ParseWithOptions(WithFilePath(path), WithResolveRefs(true), WithSourceMap(true), WithMaxCachedDocuments(1))
		require.NoError(t, err)
		require.Len(t, result.Warnings, 1)
		require.Contains(t, result.Warnings[0], "cached_documents")
		// A parse that resolves nothing holds the root document's locations
		// alone, so neither a.yaml's $.type nor b.yaml's may be added.
		require.Equal(t, written.SourceMap.locations, result.SourceMap.locations)
		require.Equal(t, written.SourceMap.keyLocations, result.SourceMap.keyLocations)
	}
}

// pureChain returns a document whose schemas P0 to P{links-1} each refer to the
// next, with the last one a string, and which uses P0 at sites places.
func pureChain(links, sites int) (doc map[string]any, uses map[string]any) {
	schemas := make(map[string]any, links+1)
	for i := range links {
		schemas[fmt.Sprintf("P%d", i)] = map[string]any{"$ref": fmt.Sprintf("#/components/schemas/P%d", i+1)}
	}
	schemas[fmt.Sprintf("P%d", links)] = map[string]any{"type": "string"}
	uses = make(map[string]any, sites)
	for i := range sites {
		uses[fmt.Sprintf("p%d", i)] = map[string]any{"$ref": "#/components/schemas/P0"}
	}
	schemas["Uses"] = map[string]any{"type": "object", "properties": uses}
	return map[string]any{"openapi": "3.0.3", "components": map[string]any{"schemas": schemas}}, uses
}

// Every use of a chain of references that leads to no cycle is replaced by the
// schema the chain ends at.
func TestResolveReplacesEachUseOfAChain(t *testing.T) {
	doc, uses := pureChain(90, 50)
	r := NewRefResolver("", 0, 0, 0)
	require.NoError(t, r.ResolveAllRefs(doc))
	for name, use := range uses {
		assert.Equal(t, map[string]any{"type": "string"}, use, name)
	}
}

// A use of a chain that leads to no cycle is replaced by the schema it ends at
// without following its links: a chain far longer than the Go stack could hold
// one frame per link for resolves under a small stack limit. Passing the limit
// ends the process, so following the links fails the test.
func TestResolveReplacesAChainWithoutFollowingIt(t *testing.T) {
	const links = 200_000
	doc, uses := pureChain(links, 3)
	defer debug.SetMaxStack(debug.SetMaxStack(8 << 20))
	require.NoError(t, NewRefResolver("", links+1000, 0, 0).ResolveAllRefs(doc))
	for name, use := range uses {
		assert.Equal(t, map[string]any{"type": "string"}, use, name)
	}
}

// chainEnd reads each link of a chain once in a pass: asked again, it answers
// from what it kept, not from the links, so a use of the chain costs the same
// however long it is.
func TestChainEndReadsEachLinkOnce(t *testing.T) {
	doc, _ := pureChain(90, 1)
	p := &resolvePass{
		r:       NewRefResolver("", 0, 0, 0),
		root:    doc,
		targets: make(map[string]map[string]any),
		info:    make(map[unsafe.Pointer]int),
	}
	require.NoError(t, p.search(doc))
	schemas := doc["components"].(map[string]any)["schemas"].(map[string]any)
	first := p.info[mapID(schemas["P1"].(map[string]any))]

	last, links := p.chainEnd(first)
	assert.Equal(t, mapID(schemas["P89"].(map[string]any)), mapID(p.maps[last]))
	assert.Equal(t, 89, links)

	middle := p.info[mapID(schemas["P45"].(map[string]any))]
	p.maps[middle] = map[string]any{"type": "string"}
	again, againLinks := p.chainEnd(first)
	assert.Equal(t, last, again)
	assert.Equal(t, links, againLinks)
}

// A chain that would pass the depth limit is refused on depth, and the document
// comes back as written.
func TestResolveChainOfReferencesPastTheDepthLimit(t *testing.T) {
	doc, uses := pureChain(30, 3)
	r := NewRefResolver("", 20, 0, 0)
	err := r.ResolveAllRefs(doc)
	var limit *oaserrors.ResourceLimitError
	require.ErrorAs(t, err, &limit)
	assert.Equal(t, "ref_depth", limit.ResourceType)
	for name, use := range uses {
		assert.Equal(t, map[string]any{"$ref": "#/components/schemas/P0"}, use, name)
	}
}

// A schema holding a $ref to the whole document leads to no cycle through it,
// since "#" is never inlined, so it is shared by every use like any other.
func TestResolveSharesASchemaReferringToTheDocument(t *testing.T) {
	result := requireStableResolution(t, WithBytes([]byte(`
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    A: {type: object, properties: {doc: {$ref: '#'}}}
    B: {type: object, properties: {one: {$ref: '#/components/schemas/A'}, two: {$ref: '#/components/schemas/A'}}}
`)))
	one, ok := at(t, result.Data, "components", "schemas", "B", "properties", "one").(map[string]any)
	require.True(t, ok)
	two, ok := at(t, result.Data, "components", "schemas", "B", "properties", "two").(map[string]any)
	require.True(t, ok)
	assert.True(t, mapID(one) == mapID(two), "both uses of A are one value")
}

// diamonds returns a document whose schemas D0 to D{n-1} each refer twice to
// the next, which no cycle runs through, and which uses D0 at sites places.
func diamonds(n, sites int) map[string]any {
	schemas := make(map[string]any, n+2)
	for i := range n {
		next := map[string]any{"$ref": fmt.Sprintf("#/components/schemas/D%d", i+1)}
		schemas[fmt.Sprintf("D%d", i)] = map[string]any{"type": "object", "properties": map[string]any{
			"a": next, "b": map[string]any{"$ref": next["$ref"]},
		}}
	}
	schemas[fmt.Sprintf("D%d", n)] = map[string]any{"type": "string"}
	uses := make(map[string]any, sites)
	for i := range sites {
		uses[fmt.Sprintf("u%d", i)] = map[string]any{"$ref": "#/components/schemas/D0"}
	}
	schemas["Uses"] = map[string]any{"type": "object", "properties": uses}
	return map[string]any{"openapi": "3.0.3", "components": map[string]any{"schemas": schemas}}
}

// A target that leads to no cycle is resolved in place once however many uses
// and paths reach it, so resolving a document whose expansion doubles at every
// level allocates in proportion to the document as written.
func TestResolveResolvesEachTargetOnce(t *testing.T) {
	docs := []map[string]any{diamonds(12, 50)}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	r := NewRefResolver("", 0, 0, 0)
	r.ShallowCopy = true
	require.NoError(t, r.ResolveAllRefs(docs[0]))
	runtime.ReadMemStats(&after)
	assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(diamondBytesBound))
	assert.Equal(t, "string", at(t, docs[0], "components", "schemas", "D11", "properties", "a", "type"))
	use, ok := at(t, docs[0], "components", "schemas", "Uses", "properties", "u0").(map[string]any)
	require.True(t, ok)
	declared, ok := at(t, docs[0], "components", "schemas", "D0").(map[string]any)
	require.True(t, ok)
	assert.True(t, mapID(use) == mapID(declared), "the use is the schema declared")
}

// refRing returns schemas R0 to R{n-1}, each holding only a $ref to the next
// and the last one to R0, with a description naming it when siblings is set.
// E0 and E1 lead into the ring at R0, Holder uses R1 from a schema that leads
// to no cycle, and Loop uses R0 from a schema on a cycle of its own.
func refRing(n int, siblings bool) map[string]any {
	schemas := make(map[string]any, n+4)
	for i := range n {
		s := map[string]any{"$ref": fmt.Sprintf("#/components/schemas/R%d", (i+1)%n)}
		if siblings {
			s["description"] = fmt.Sprintf("R%d", i)
		}
		schemas[fmt.Sprintf("R%d", i)] = s
	}
	schemas["E0"] = map[string]any{"$ref": "#/components/schemas/E1"}
	schemas["E1"] = map[string]any{"$ref": "#/components/schemas/R0"}
	schemas["Holder"] = map[string]any{
		"type":       "object",
		"properties": map[string]any{"r": map[string]any{"$ref": "#/components/schemas/R1"}},
	}
	schemas["Loop"] = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"self": map[string]any{"$ref": "#/components/schemas/Loop"},
			"r":    map[string]any{"$ref": "#/components/schemas/R0"},
		},
	}
	return map[string]any{"components": map[string]any{"schemas": schemas}}
}

// Each use of a ring of references resolves to the link whose $ref closes the
// cycle, as written with any keys beside its $ref: a ring member's own
// declaration to itself, a use from outside to the member before the one it
// names.
func TestResolveRingOfReferences(t *testing.T) {
	tests := []struct {
		name     string
		n        int
		siblings bool
		want     string
	}{
		{
			name: "two",
			n:    2,
			want: `
E0: {$ref: '#/components/schemas/R0'}
E1: {$ref: '#/components/schemas/R0'}
Holder: {properties: {r: {$ref: '#/components/schemas/R1'}}, type: object}
Loop: {properties: {r: {$ref: '#/components/schemas/R0'}, self: {properties: {r: {$ref: '#/components/schemas/R0'}, self: {$ref: '#/components/schemas/Loop'}}, type: object}}, type: object}
R0: {$ref: '#/components/schemas/R1'}
R1: {$ref: '#/components/schemas/R0'}
`,
		},
		{
			name:     "two with siblings",
			n:        2,
			siblings: true,
			want: `
E0: {$ref: '#/components/schemas/R0', description: R1}
E1: {$ref: '#/components/schemas/R0', description: R1}
Holder: {properties: {r: {$ref: '#/components/schemas/R1', description: R0}}, type: object}
Loop: {properties: {r: {$ref: '#/components/schemas/R0', description: R1}, self: {properties: {r: {$ref: '#/components/schemas/R0', description: R1}, self: {$ref: '#/components/schemas/Loop'}}, type: object}}, type: object}
R0: {$ref: '#/components/schemas/R1', description: R0}
R1: {$ref: '#/components/schemas/R0', description: R1}
`,
		},
		{
			name: "three",
			n:    3,
			want: `
E0: {$ref: '#/components/schemas/R0'}
E1: {$ref: '#/components/schemas/R0'}
Holder: {properties: {r: {$ref: '#/components/schemas/R1'}}, type: object}
Loop: {properties: {r: {$ref: '#/components/schemas/R0'}, self: {properties: {r: {$ref: '#/components/schemas/R0'}, self: {$ref: '#/components/schemas/Loop'}}, type: object}}, type: object}
R0: {$ref: '#/components/schemas/R1'}
R1: {$ref: '#/components/schemas/R2'}
R2: {$ref: '#/components/schemas/R0'}
`,
		},
		{
			name:     "three with siblings",
			n:        3,
			siblings: true,
			want: `
E0: {$ref: '#/components/schemas/R0', description: R2}
E1: {$ref: '#/components/schemas/R0', description: R2}
Holder: {properties: {r: {$ref: '#/components/schemas/R1', description: R0}}, type: object}
Loop: {properties: {r: {$ref: '#/components/schemas/R0', description: R2}, self: {properties: {r: {$ref: '#/components/schemas/R0', description: R2}, self: {$ref: '#/components/schemas/Loop'}}, type: object}}, type: object}
R0: {$ref: '#/components/schemas/R1', description: R0}
R1: {$ref: '#/components/schemas/R2', description: R1}
R2: {$ref: '#/components/schemas/R0', description: R2}
`,
		},
		{
			name: "five",
			n:    5,
			want: `
E0: {$ref: '#/components/schemas/R0'}
E1: {$ref: '#/components/schemas/R0'}
Holder: {properties: {r: {$ref: '#/components/schemas/R1'}}, type: object}
Loop: {properties: {r: {$ref: '#/components/schemas/R0'}, self: {properties: {r: {$ref: '#/components/schemas/R0'}, self: {$ref: '#/components/schemas/Loop'}}, type: object}}, type: object}
R0: {$ref: '#/components/schemas/R1'}
R1: {$ref: '#/components/schemas/R2'}
R2: {$ref: '#/components/schemas/R3'}
R3: {$ref: '#/components/schemas/R4'}
R4: {$ref: '#/components/schemas/R0'}
`,
		},
		{
			name:     "five with siblings",
			n:        5,
			siblings: true,
			want: `
E0: {$ref: '#/components/schemas/R0', description: R4}
E1: {$ref: '#/components/schemas/R0', description: R4}
Holder: {properties: {r: {$ref: '#/components/schemas/R1', description: R0}}, type: object}
Loop: {properties: {r: {$ref: '#/components/schemas/R0', description: R4}, self: {properties: {r: {$ref: '#/components/schemas/R0', description: R4}, self: {$ref: '#/components/schemas/Loop'}}, type: object}}, type: object}
R0: {$ref: '#/components/schemas/R1', description: R0}
R1: {$ref: '#/components/schemas/R2', description: R1}
R2: {$ref: '#/components/schemas/R3', description: R2}
R3: {$ref: '#/components/schemas/R4', description: R3}
R4: {$ref: '#/components/schemas/R0', description: R4}
`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for range resolveRuns {
				doc := refRing(tt.n, tt.siblings)
				r := NewRefResolver("", 0, 0, 0)
				require.NoError(t, r.ResolveAllRefs(doc))
				assert.True(t, r.HasCircularRefs())
				assert.Equal(t, yamlValue(t, tt.want), at(t, doc, "components", "schemas"))
			}
		})
	}
}

// A chain of references that leads to a cycle through a schema holding no $ref
// is followed a link at a time, each link expanding until the schema is
// resolved: a $ref to a link met meanwhile is left as written.
func TestResolveChainIntoACycleThroughASchema(t *testing.T) {
	doc := yamlValue(t, `
components:
  schemas:
    T0: {$ref: '#/components/schemas/T1', description: T0}
    T1: {$ref: '#/components/schemas/Node', description: T1}
    Node:
      type: object
      properties:
        back: {$ref: '#/components/schemas/T0'}
        mid: {$ref: '#/components/schemas/T1'}
    Use:
      type: object
      properties:
        t: {$ref: '#/components/schemas/T0'}
`).(map[string]any)
	want := yamlValue(t, `
Node: {properties: {back: {properties: {back: {$ref: '#/components/schemas/T0'}, mid: {$ref: '#/components/schemas/T1'}}, type: object}, mid: {properties: {back: {$ref: '#/components/schemas/T1', description: T0}, mid: {$ref: '#/components/schemas/T1'}}, type: object}}, type: object}
T0: {properties: {back: {$ref: '#/components/schemas/T1', description: T0}, mid: {$ref: '#/components/schemas/T1'}}, type: object}
T1: {properties: {back: {$ref: '#/components/schemas/Node', description: T1}, mid: {$ref: '#/components/schemas/Node', description: T1}}, type: object}
Use: {properties: {t: {properties: {back: {$ref: '#/components/schemas/T0'}, mid: {$ref: '#/components/schemas/T1'}}, type: object}}, type: object}
`)
	r := NewRefResolver("", 0, 0, 0)
	require.NoError(t, r.ResolveAllRefs(doc))
	assert.True(t, r.HasCircularRefs())
	assert.Equal(t, want, at(t, doc, "components", "schemas"))
}

// A ring far longer than the Go stack could hold one frame per link for, under
// a depth limit it stays within, resolves under a small stack limit, each link
// to the one whose $ref closes the ring: neither reading the ring nor any use of
// it costs a Go frame per link, since passing the stack limit ends the process.
// At the default depth limit the same ring is refused on depth and comes back
// as written. TestRingUseReadsNoLink checks that a use is not followed link by
// link.
func TestResolveRingWithoutFollowingIt(t *testing.T) {
	const n = 10_000
	defer debug.SetMaxStack(debug.SetMaxStack(256 << 10))

	doc := refRing(n, false)
	r := NewRefResolver("", n+10, 0, 0)
	require.NoError(t, r.ResolveAllRefs(doc))
	for i := range n {
		assert.Equal(t, map[string]any{"$ref": fmt.Sprintf("#/components/schemas/R%d", (i+1)%n)},
			at(t, doc, "components", "schemas", fmt.Sprintf("R%d", i)))
	}
	assert.Equal(t, map[string]any{"$ref": "#/components/schemas/R0"}, at(t, doc, "components", "schemas", "E0"))

	written := refRing(n, false)
	doc = refRing(n, false)
	err := NewRefResolver("", 0, 0, 0).ResolveAllRefs(doc)
	var limit *oaserrors.ResourceLimitError
	require.ErrorAs(t, err, &limit)
	assert.Equal(t, "ref_depth", limit.ResourceType)
	assert.Equal(t, written, doc)
}

// cycleEnd reads each link of a ring once in a pass: asked again, from any
// link, it answers from what it kept, not from the links, so a use of the ring
// costs the same however long it is.
func TestCycleEndReadsEachLinkOnce(t *testing.T) {
	const n = 90
	doc := refRing(n, false)
	p := &resolvePass{
		r:       NewRefResolver("", 0, 0, 0),
		root:    doc,
		targets: make(map[string]map[string]any),
		info:    make(map[unsafe.Pointer]int),
	}
	require.NoError(t, p.search(doc))
	schemas := doc["components"].(map[string]any)["schemas"].(map[string]any)
	position := func(name string) int { return p.info[mapID(schemas[name].(map[string]any))] }

	// E1 is the one link leading into the ring that a $ref names.
	end, links, ok := p.cycleEnd(position("E1"))
	require.True(t, ok)
	assert.Equal(t, position(fmt.Sprintf("R%d", n-1)), end, "a chain into the ring closes at the member before R0")
	assert.Equal(t, n+1, links)

	// Every link has been read: one no longer holding a $ref is not noticed.
	p.maps[position("R45")] = map[string]any{"type": "string"}
	for i := range n {
		end, links, ok := p.cycleEnd(position(fmt.Sprintf("R%d", i)))
		require.True(t, ok)
		assert.Equal(t, position(fmt.Sprintf("R%d", (i+n-1)%n)), end, "R%d closes at the member before it", i)
		assert.Equal(t, n, links)
	}
}

// A use of a ring of references is answered from what cycleEnd kept, reading
// no link on the way: once a use has read the ring, a link that no longer holds
// a $ref changes no use but the one closing at it, while following the links
// would stop at it.
func TestRingUseReadsNoLink(t *testing.T) {
	const n = 90
	doc := refRing(n, false)
	p := &resolvePass{
		r:       NewRefResolver("", n+10, 0, 0),
		root:    doc,
		targets: make(map[string]map[string]any),
		info:    make(map[unsafe.Pointer]int),
	}
	require.NoError(t, p.search(doc))
	schemas := doc["components"].(map[string]any)["schemas"].(map[string]any)
	position := func(name string) int { return p.info[mapID(schemas[name].(map[string]any))] }
	use := func(name string) map[string]any {
		got, err := p.replace(map[string]any{"$ref": "#/components/schemas/" + name}, 0)
		require.NoError(t, err)
		m, ok := got.(map[string]any)
		require.True(t, ok)
		return m
	}

	// E1 leads into the ring at R0, so the ring closes at the member before it.
	assert.True(t, mapID(use("E1")) == mapID(p.maps[position(fmt.Sprintf("R%d", n-1))]))

	p.maps[position("R45")] = map[string]any{"type": "string"}
	assert.True(t, mapID(use("E1")) == mapID(p.maps[position(fmt.Sprintf("R%d", n-1))]))
	for i := range n {
		closing := p.maps[position(fmt.Sprintf("R%d", (i+n-1)%n))]
		assert.True(t, mapID(use(fmt.Sprintf("R%d", i))) == mapID(closing), "a use of R%d is the member before it", i)
	}
}
