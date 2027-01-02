package validator

import (
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/internal/issues"
	"github.com/erraggy/oastools/parser"
)

// TestNameIndexFindsWhatAMapLookupAtEachDotFinds compares the index with the
// plain way to ask the same: look up every leading part that ends at a dot.
func TestNameIndexFindsWhatAMapLookupAtEachDotFinds(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	text := func(most int) string {
		b := make([]byte, rng.IntN(most+1))
		for i := range b {
			b[i] = "ab.-"[rng.IntN(4)]
		}
		return string(b)
	}
	found := 0
	for range 20_000 {
		names := map[string]bool{}
		for range rng.IntN(12) {
			names[text(5)] = true
		}
		s := text(8)
		var want []string
		for end := len(s); end > 0; end = strings.LastIndex(s[:end], ".") {
			if names[s[:end]] {
				want = append(want, s[:end])
			}
		}
		require.Equal(t, want, slices.Collect(indexNames(names).leading(s)), "%q in %q", names, s)
		found += len(want)
	}
	assert.Greater(t, found, 1_000)
}

func TestNameIndexCut(t *testing.T) {
	index := indexNames(map[string]bool{"/v1": true, "/v1.0": true, "/v1.0/x": true, "": true})
	refuse := func(refused string) func(string, string) bool {
		return func(name, _ string) bool { return name != refused }
	}
	for _, tt := range []struct {
		s          string
		accept     func(name, rest string) bool
		name, rest string
		more, ok   bool
	}{
		{s: "/v1.0.get.tags", name: "/v1.0", rest: "get.tags", more: true, ok: true},
		{s: "/v1.0.get.tags", accept: refuse("/v1.0"), name: "/v1", rest: "0.get.tags", more: true, ok: true},
		{s: "/v1.0", name: "/v1.0", ok: true},
		{s: "/v1.", name: "/v1", more: true, ok: true},
		{s: "/v12.get"},
		{s: ".get"},
		{s: ""},
	} {
		name, rest, more, ok := index.cut(tt.s, tt.accept)
		assert.Equal(t, tt.name, name, tt.s)
		assert.Equal(t, tt.rest, rest, tt.s)
		assert.Equal(t, tt.more, more, tt.s)
		assert.Equal(t, tt.ok, ok, tt.s)
	}
	_, _, _, ok := nameIndex{}.cut("a.b", nil)
	assert.False(t, ok)
}

// TestOperationContextReadsALongNameOnce holds each lookup to a cost that does not
// grow with the dots of a name times its length. What grows is time and not
// allocation, so this is measured in time: reading the name once for each dot takes
// several times the limit here, and reading it a few times under a hundredth of it.
func TestOperationContextReadsALongNameOnce(t *testing.T) {
	const limit = time.Second
	long := "a" + strings.Repeat(".a", 600_000)
	get := func() *parser.PathItem { return &parser.PathItem{Get: &parser.Operation{OperationID: "get"}} }

	// A small map compares lengths before it hashes, which hides the cost.
	many := func() map[string]*parser.PathItem {
		items := map[string]*parser.PathItem{}
		for _, name := range strings.Split("bcdefghijklmnopqrstuvwxyz", "") {
			items[name] = get()
		}
		return items
	}
	paths, webhooks := many(), many()
	custom := map[string]*parser.Operation{long: {OperationID: "custom"}}
	for name, item := range many() {
		custom[name] = item.Get
	}
	paths["/custom"] = &parser.PathItem{AdditionalOperations: custom}
	inside := "#/components/schemas/" + strings.ReplaceAll(long, ".", "/")
	for name := range many() {
		paths["b"].Get.Parameters = append(paths["b"].Get.Parameters,
			&parser.Parameter{Schema: &parser.Schema{Ref: "#/components/schemas/" + name}})
	}
	paths["c"].Get.Parameters = []*parser.Parameter{{Schema: &parser.Schema{Ref: inside}}}
	doc := &parser.OAS3Document{OASVersion: parser.OASVersion320, Paths: paths, Webhooks: webhooks}

	for _, tt := range []struct {
		name, path string
		want       issues.OperationContext
	}{
		{"long path in a component", "components.schemas.z." + long,
			issues.OperationContext{Method: "GET", Path: "b", OperationID: "get", IsReusableComponent: true}},
		{"value inside a component", "components.schemas." + long + ".type",
			issues.OperationContext{Method: "GET", Path: "c", OperationID: "get", IsReusableComponent: true}},
		{"path", "paths.d.get." + long, issues.OperationContext{Method: "GET", Path: "d", OperationID: "get"}},
		{"webhook", "webhooks.d.get." + long,
			issues.OperationContext{Method: "GET", Path: "d", OperationID: "get", IsWebhook: true}},
		{"custom method", "paths./custom.additionalOperations.d." + long,
			issues.OperationContext{Method: "d", Path: "/custom", OperationID: "get"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tracker := newRefTrackerOAS3(doc)
			start := time.Now()
			ctx := tracker.getOperationContext(tt.path, doc)
			elapsed := time.Since(start)
			require.NotNil(t, ctx)
			assert.True(t, tt.want == *ctx, "wrong operation")
			assert.Less(t, elapsed, limit)
		})
	}
}
