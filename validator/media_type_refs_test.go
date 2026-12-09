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

	tracked := buildRefTrackerOAS3(doc).componentToOps

	var missed []string
	for _, name := range names {
		if !strings.HasPrefix(name, "Comp") && len(tracked["components.schemas."+name]) == 0 {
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

	tracked := buildRefTrackerOAS3(doc).componentToOps

	assert.NotEmpty(t, tracked["components.headers.H"])
	assert.NotEmpty(t, tracked["components.callbacks.C"])
}
