package parser

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/erraggy/oastools/oaserrors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

// A resolver is allowed to be used for several documents, and its node budget
// is per pass.
func TestResolveAllRefs_NodeBudgetIsPerPass(t *testing.T) {
	r := NewRefResolver(t.TempDir(), 0, 0, 0)
	r.SetMaxResolvedNodes(2)
	for i := 0; i < 3; i++ {
		require.NoError(t, r.ResolveAllRefs(map[string]any{"x": 1}), "pass %d", i)
	}
}

func TestReadConfined_SizeLimitDoesNotOverflow(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "f.yaml"), []byte("type: object\n"), 0o600))

	data, err := readConfined(dir, "f.yaml", math.MaxInt64)
	require.NoError(t, err)
	assert.Equal(t, "type: object\n", string(data), "a huge limit must not read as an empty file")

	_, err = readConfined(dir, "f.yaml", 4)
	require.Error(t, err)
}

// Continuing past a failed ref must not mean retrying the same dead URL once
// per reference: with a 30 second timeout that is hours.
func TestResolveHTTPRefs_DeadURLIsTriedOncePerPass(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		http.Error(w, "gone", http.StatusInternalServerError)
	}))
	defer srv.Close()

	var b strings.Builder
	b.WriteString("openapi: 3.0.3\ninfo: {title: t, version: \"1\"}\npaths: {}\ncomponents:\n  schemas:\n")
	for i := 0; i < 30; i++ {
		fmt.Fprintf(&b, "    S%d: {$ref: '%s/dead.yaml#/x'}\n", i, srv.URL)
	}

	p := New()
	p.ResolveRefs = true
	p.ResolveHTTPRefs = true
	res, err := p.ParseBytes([]byte(b.String()))
	require.NoError(t, err)
	require.NotEmpty(t, res.Warnings)

	// One attempt for the shallow pass and one for the deep copy retry.
	assert.LessOrEqual(t, int(hits.Load()), 2, "30 refs to one dead URL")
	assert.GreaterOrEqual(t, int(hits.Load()), 1)
}

func TestResolveAllRefs_ReportsEachDistinctRefAndDropsTheMemo(t *testing.T) {
	r := NewRefResolver(t.TempDir(), 0, 0, 0)
	doc := map[string]any{}
	for i := 0; i < 5; i++ {
		doc[fmt.Sprintf("s%d", i)] = map[string]any{"$ref": fmt.Sprintf("./missing.yaml#/s%d", i)}
		doc[fmt.Sprintf("again%d", i)] = map[string]any{"$ref": fmt.Sprintf("./missing.yaml#/s%d", i)}
	}
	err := r.ResolveAllRefs(doc)
	require.Error(t, err)
	assert.Len(t, joinedErrors(err), 5, "each ref reports its failure, once")

	// The memo is dropped with the pass, so a later direct call tries again.
	assert.Nil(t, r.failedLoads)
}

// fullyConnectedSchemas returns a document of n schemas that each reference
// every other one. The shallow pass fails on it with ref_depth after a few
// hundred values, because sharing resolved maps builds pointer cycles; the deep
// copy pass then walks tens of thousands.
func fullyConnectedSchemas(n int) string {
	var b strings.Builder
	b.WriteString("openapi: 3.0.3\ninfo: {title: t, version: \"1\"}\npaths: {}\ncomponents:\n  schemas:\n")
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "    N%d:\n      type: object\n      properties:\n", i)
		for j := 0; j < n; j++ {
			if j != i {
				fmt.Fprintf(&b, "        p%d: {$ref: '#/components/schemas/N%d'}\n", j, j)
			}
		}
	}
	return b.String()
}

// The deep copy retry can hit the node limit after the shallow pass failed for
// another reason. It must return the document as written, as the shallow pass
// does, not one that is partly inlined.
func TestResolveRefs_NodeLimitInTheDeepRetryReturnsTheDocumentAsWritten(t *testing.T) {
	const limit = 1000
	spec := []byte(fullyConnectedSchemas(3))

	// The premise: the shallow pass stops on ref_depth, under the limit, so the
	// deep pass is the one that meets it. Without this the test could pass by
	// exercising the other branch.
	var raw map[string]any
	require.NoError(t, yaml.Unmarshal(spec, &raw))
	shallow := NewRefResolver(".", 0, 0, 0)
	shallow.ShallowCopy = true
	shallow.SetMaxResolvedNodes(limit)
	err := shallow.ResolveAllRefs(raw)
	var depth *oaserrors.ResourceLimitError
	require.ErrorAs(t, err, &depth)
	require.Equal(t, "ref_depth", depth.ResourceType, "the shallow pass must fail on depth, not on the limit")
	require.Less(t, shallow.nodesVisited, int64(limit))

	plain, err := ParseWithOptions(WithBytes(spec))
	require.NoError(t, err)
	want, err := json.Marshal(plain.Document)
	require.NoError(t, err)

	limited, err := ParseWithOptions(WithBytes(spec), WithResolveRefs(true), WithMaxResolvedNodes(limit))
	require.NoError(t, err)
	got, err := json.Marshal(limited.Document)
	require.NoError(t, err)

	require.Contains(t, strings.Join(limited.Warnings, "\n"), "resolved_nodes")
	assert.True(t, string(want) == string(got), "the document must come back exactly as written")
}

// encoding/json accepts a repeated object key and keeps the last value, so a
// JSON document can have one that YAML refuses. Restoring the document as
// written after the node limit must still work for it.
func TestResolveRefs_NodeLimitOnJSONWithARepeatedKeyReturnsTheDocumentAsWritten(t *testing.T) {
	var b strings.Builder
	b.WriteString(`{"openapi":"3.0.3","info":{"title":"t","version":"1"},"info":{"title":"t","version":"2"},"paths":{},"components":{"schemas":{"L0":{"type":"string"}`)
	for i := 1; i <= 30; i++ { // inlined, L30 would hold 2^30 leaves
		prev := fmt.Sprintf("#/components/schemas/L%d", i-1)
		fmt.Fprintf(&b, `,"L%d":{"type":"object","properties":{"a":{"$ref":%q},"b":{"$ref":%q}}}`, i, prev, prev)
	}
	b.WriteString("}}}")
	spec := []byte(b.String())

	plain, err := ParseWithOptions(WithBytes(spec))
	require.NoError(t, err)
	want, err := json.Marshal(plain.Document)
	require.NoError(t, err)

	limited, err := ParseWithOptions(WithBytes(spec), WithResolveRefs(true), WithMaxResolvedNodes(5000))
	require.NoError(t, err)
	got, err := json.Marshal(limited.Document)
	require.NoError(t, err)

	require.Contains(t, strings.Join(limited.Warnings, "\n"), "resolved_nodes")
	assert.True(t, string(want) == string(got), "the document must come back exactly as written")
}
