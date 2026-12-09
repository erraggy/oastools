package joiner

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/erraggy/oastools/parser"
)

// TestOperationContextFollowsWholeMediaType covers the schema positions of a
// Media Type Object besides schema itself.
func TestOperationContextFollowsWholeMediaType(t *testing.T) {
	ref := func(name string) *parser.Schema { return &parser.Schema{Ref: "#/components/schemas/" + name} }
	names := []string{"Item", "Header"}
	schemas := map[string]*parser.Schema{"Item": {}, "Header": {}}
	content := map[string]*parser.MediaType{"multipart/mixed": {
		ItemSchema:   ref("Item"),
		ItemEncoding: &parser.Encoding{Headers: map[string]*parser.Header{"X-H": {Schema: ref("Header")}}},
	}}
	doc := &parser.OAS3Document{
		OpenAPI: "3.2.0",
		Paths: parser.Paths{"/a": {Post: &parser.Operation{
			RequestBody: &parser.RequestBody{Content: content},
		}}},
		Components: &parser.Components{Schemas: schemas},
	}

	tracked := buildRefGraphOAS3(doc, parser.OASVersion320).operationRefs

	for _, name := range names {
		assert.NotEmpty(t, tracked[name], name)
	}
}
