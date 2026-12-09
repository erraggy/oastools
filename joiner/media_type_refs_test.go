package joiner

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/erraggy/oastools/internal/refpositiontest"
	"github.com/erraggy/oastools/parser"
)

// TestRefGraphFollowsEveryPosition expects an operation reference for each
// schema referenced from a path or webhook. The "Comp" positions are under
// components, where no operation holds them.
func TestRefGraphFollowsEveryPosition(t *testing.T) {
	doc, names := refpositiontest.Document(func(position string) string { return position })

	refs := buildRefGraphOAS3(doc, doc.OASVersion).operationRefs

	var missed []string
	for _, name := range names {
		if !strings.HasPrefix(name, "Comp") && len(refs[name]) == 0 {
			missed = append(missed, name)
		}
	}
	assert.Empty(t, missed)
}

// A schema named by both schema and itemSchema of one media type is one use of
// it, so a rename template does not report it as shared.
func TestRefGraphCountsAMediaTypeOnce(t *testing.T) {
	ref := func() *parser.Schema { return &parser.Schema{Ref: "#/components/schemas/Pet"} }
	doc := &parser.OAS3Document{
		OpenAPI: "3.2.0",
		Paths: parser.Paths{"/a": {Post: &parser.Operation{
			RequestBody: &parser.RequestBody{Content: map[string]*parser.MediaType{
				"application/jsonl": {Schema: ref(), ItemSchema: ref()},
			}},
		}}},
		Components: &parser.Components{Schemas: map[string]*parser.Schema{"Pet": {}}},
	}

	assert.Len(t, buildRefGraphOAS3(doc, parser.OASVersion320).operationRefs["Pet"], 1)
}

func TestRefGraphKeepsTheNameThroughContent(t *testing.T) {
	content := func() map[string]*parser.MediaType {
		return map[string]*parser.MediaType{"application/json": {Schema: &parser.Schema{Ref: "#/components/schemas/Pet"}}}
	}
	doc := &parser.OAS3Document{
		OpenAPI: "3.1.0",
		Paths: parser.Paths{"/a": {Get: &parser.Operation{
			Parameters: []*parser.Parameter{{Name: "filter", In: parser.ParamInQuery, Content: content()}},
			Responses: &parser.Responses{Default: &parser.Response{
				Headers: map[string]*parser.Header{"X-Pet": {Content: content()}},
			}},
		}}},
		Components: &parser.Components{Schemas: map[string]*parser.Schema{"Pet": {}}},
	}

	refs := buildRefGraphOAS3(doc, parser.OASVersion310).operationRefs["Pet"]
	names := make([]string, 0, len(refs))
	for _, ref := range refs {
		names = append(names, ref.ParamName)
	}

	assert.ElementsMatch(t, []string{"filter", "X-Pet"}, names)
}

func TestRefGraphSurvivesNilEntries(t *testing.T) {
	assert.NotPanics(t, func() {
		buildRefGraphOAS3(refpositiontest.NilEntries(), parser.OASVersion320)
	})
}
