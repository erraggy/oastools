package validator

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/erraggy/oastools/internal/refpositiontest"
	"github.com/erraggy/oastools/parser"
)

// TestOperationContextFollowsEveryPosition expects an operation for each schema
// referenced from a path or webhook. The "Comp" positions are under components,
// where no operation holds them.
func TestOperationContextFollowsEveryPosition(t *testing.T) {
	doc, names := refpositiontest.Document(func(position string) string { return position })

	tracker := newRefTrackerOAS3(doc)

	var missed []string
	for _, name := range names {
		if !strings.HasPrefix(name, "Comp") && len(tracker.operationsAt("components.schemas."+name)) == 0 {
			missed = append(missed, name)
		}
	}
	assert.Empty(t, missed)
}

func TestOperationContextFollowsHeaderAndCallbackRefs(t *testing.T) {
	doc := &parser.OAS3Document{
		OpenAPI: "3.1.0",
		Paths: parser.Paths{"/a": {Get: &parser.Operation{
			CallbackRefs: map[string]*parser.Reference{"c": {Ref: "#/components/callbacks/C"}},
			Responses: &parser.Responses{Default: &parser.Response{
				Headers: map[string]*parser.Header{"X-H": {Ref: "#/components/headers/H"}},
			}},
		}}},
	}

	tracker := newRefTrackerOAS3(doc)

	assert.NotEmpty(t, tracker.operationsAt("components.headers.H"))
	assert.NotEmpty(t, tracker.operationsAt("components.callbacks.C"))
}

func TestOperationContextFollowsPathItemRefs(t *testing.T) {
	ref := func(name string) *parser.PathItem { return &parser.PathItem{Ref: "#/components/pathItems/" + name} }
	callback := parser.Callback{"{$request.query.url}": ref("InCallback")}
	doc := &parser.OAS3Document{
		OpenAPI: "3.1.0",
		Paths: parser.Paths{
			"/a": ref("Path"),
			"/b": {Post: &parser.Operation{Callbacks: map[string]*parser.Callback{"c": &callback}}},
		},
		Webhooks: map[string]*parser.PathItem{"hook": ref("Webhook")},
	}

	tracker := newRefTrackerOAS3(doc)

	for _, name := range []string{"Path", "InCallback", "Webhook"} {
		assert.NotEmpty(t, tracker.operationsAt("components.pathItems."+name), name)
	}
}
