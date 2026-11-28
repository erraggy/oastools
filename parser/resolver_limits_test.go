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

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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

func TestResolveAllRefs_ReportsEveryFailureAndDropsTheMemo(t *testing.T) {
	r := NewRefResolver(t.TempDir(), 0, 0, 0)
	doc := map[string]any{}
	for i := 0; i < 5; i++ {
		doc[fmt.Sprintf("s%d", i)] = map[string]any{"$ref": "./missing.yaml"}
	}
	err := r.ResolveAllRefs(doc)
	require.Error(t, err)
	assert.Len(t, joinedErrors(err), 5, "every ref still reports its failure")

	// The memo is dropped with the pass, so a later direct call tries again.
	assert.Nil(t, r.failedLoads)
}

// The deep copy retry can hit the node limit after the shallow pass failed for
// another reason. It must return the document as written, as the shallow pass
// does, not one that is partly inlined.
func TestResolveRefs_NodeLimitInTheDeepRetryReturnsTheDocumentAsWritten(t *testing.T) {
	const spec = "../testdata/corpus/digitalocean-public.v2.yaml"
	if _, err := os.Stat(spec); err != nil {
		t.Skip("corpus not downloaded (make corpus-download)")
	}

	plain, err := ParseWithOptions(WithFilePath(spec))
	require.NoError(t, err)
	want, err := json.Marshal(plain.Document)
	require.NoError(t, err)

	// This spec fails the shallow pass with ref_depth after tens of thousands of
	// values and the deep pass needs over 100,000. Map order decides which pass
	// meets a limit of 100,000 first, so several runs make sure the deep pass is
	// the one that stops in at least one: five runs in six, each.
	for i := 0; i < 8; i++ {
		limited, err := ParseWithOptions(WithFilePath(spec), WithResolveRefs(true), WithMaxResolvedNodes(100_000))
		require.NoError(t, err)
		got, err := json.Marshal(limited.Document)
		require.NoError(t, err)

		require.Contains(t, strings.Join(limited.Warnings, "\n"), "resolved_nodes", "run %d", i)
		assert.True(t, string(want) == string(got), "run %d: the document must come back exactly as written", i)
	}
}
