package joiner

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// A rename follows a schema's name into the extensions that carry OAS 3.2
// fields, in both spellings a discriminator uses, and leaves the documents
// joined as they were.
func TestRenameFollowsCarriedFields(t *testing.T) {
	const spec = `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /PATH:
    get:
      responses:
        "200":
          description: ok
          content:
            multipart/mixed:
              schema:
                type: object
                properties:
                  bare: {type: object, discriminator: {propertyName: kind, x-default-mapping: Pet}}
                  ref: {type: object, discriminator: {propertyName: kind, x-default-mapping: '#/components/schemas/Pet'}}
              x-item-schema: {$ref: '#/components/schemas/Pet'}
              x-prefix-encoding:
                - x-item-encoding:
                    headers:
                      X-H: {schema: {$ref: '#/components/schemas/Pet'}}
            text/plain:
              x-item-schema: {type: string}
  /PATH/items:
    get:
      responses:
        "200":
          description: ok
          content:
            application/jsonl:
              x-item-schema: {allOf: [{$ref: '#/components/schemas/Pet'}], default: 1.0}
components:
  schemas:
    Pet: {type: object, required: [PATH], properties: {PATH: {type: string}}}
`
	parse := func(path string) parser.ParseResult {
		parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(strings.ReplaceAll(spec, "PATH", path))),
			parser.WithSourceName(path))
		require.NoError(t, err)
		return *parsed
	}
	left, right := parse("a"), parse("b")
	before := []*parser.OAS3Document{left.Document.(*parser.OAS3Document).DeepCopy(), right.Document.(*parser.OAS3Document).DeepCopy()}
	joined, err := JoinWithOptions(WithParsed(left, right), WithSchemaStrategy(StrategyRenameRight))
	require.NoError(t, err)
	assert.Equal(t, before, []*parser.OAS3Document{left.Document.(*parser.OAS3Document), right.Document.(*parser.OAS3Document)})

	doc := joined.Document.(*parser.OAS3Document)
	renamed := ""
	for name := range doc.Components.Schemas {
		if name != "Pet" {
			renamed = name
		}
	}
	require.NotEmpty(t, renamed)
	named := func(path string) []any {
		mt := doc.Paths[path].Get.Responses.Codes["200"].Content["multipart/mixed"]
		prefix := mt.Extra["x-prefix-encoding"].([]any)[0].(map[string]any)
		return []any{
			mt.Schema.Properties["bare"].Discriminator.Extra["x-default-mapping"],
			mt.Schema.Properties["ref"].Discriminator.Extra["x-default-mapping"],
			mt.Extra["x-item-schema"],
			prefix["x-item-encoding"],
		}
	}
	want := func(name string) []any {
		ref := map[string]any{"$ref": "#/components/schemas/" + name}
		return []any{name, ref["$ref"], ref, map[string]any{"headers": map[string]any{"X-H": map[string]any{"schema": ref}}}}
	}
	assert.Equal(t, want("Pet"), named("/a"))
	assert.Equal(t, want(renamed), named("/b"))

	// Nothing but the extension names a schema here.
	items := doc.Paths["/b/items"].Get.Responses.Codes["200"].Content["application/jsonl"]
	assert.Equal(t, []any{map[string]any{"$ref": "#/components/schemas/" + renamed}},
		items.Extra["x-item-schema"].(map[string]any)["allOf"])
}

// What is read out of extensions is kept while the addresses of visited objects
// are, so no later object is taken for one already visited.
func TestCarriedFieldsAreAllRewritten(t *testing.T) {
	const n = 3000
	content := make(map[string]*parser.MediaType, n)
	for i := range n {
		content[fmt.Sprintf("a/%d", i)] = &parser.MediaType{Extra: map[string]any{
			"x-item-schema": map[string]any{"$ref": "#/components/schemas/Pet"},
		}}
	}
	doc := &parser.OAS3Document{Components: &parser.Components{RequestBodies: map[string]*parser.RequestBody{"b": {Content: content}}}}
	r := NewSchemaRewriter()
	r.RegisterRename("Pet", "Cat", parser.OASVersion310)
	require.NoError(t, r.RewriteDocument(doc))
	for name, mt := range content {
		require.Equal(t, map[string]any{"$ref": "#/components/schemas/Cat"}, mt.Extra["x-item-schema"], name)
	}
}
