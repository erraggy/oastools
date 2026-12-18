package converter

import (
	"slices"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// Each schema position is visited with the path the converter's reports use:
// a key after its field and a dot however it is spelled, a list entry with its
// position, and a callback's expression as a key of its own.
func TestForEachOAS3SchemaSpellsEveryPosition(t *testing.T) {
	source := `openapi: 3.2.0
info:
  title: t
  version: "1"
paths:
  /a.b:
    parameters:
      - name: shared
        in: query
        schema: {type: string}
    get:
      parameters:
        - name: c
          in: query
          content:
            application/json:
              schema: {type: string}
      responses:
        default:
          description: fallback
          headers:
            X.H:
              schema: {type: string}
        "200":
          description: ok
          content:
            application/x.y+json:
              schema: {type: string}
              itemSchema: {type: string}
              encoding:
                "":
                  headers:
                    X-E:
                      schema: {type: string}
              prefixEncoding:
                - headers:
                    X-PE:
                      schema: {type: string}
              itemEncoding:
                itemEncoding:
                  headers:
                    X-IE:
                      schema: {type: string}
      callbacks:
        on.event:
          '{$request.body#/u}':
            post:
              requestBody:
                content:
                  text/plain:
                    schema: {type: string}
              responses:
                "200":
                  description: ok
    additionalOperations:
      LINK:
        responses:
          "204":
            description: none
          "200":
            description: ok
            content:
              application/json:
                schema: {type: string}
webhooks:
  hook.a:
    query:
      requestBody:
        content:
          application/json:
            schema: {type: string}
      responses:
        "200":
          description: ok
components:
  schemas:
    "":
      type: string
    a.b:
      type: string
  parameters:
    P:
      name: p
      in: query
      schema: {type: string}
  headers:
    H:
      content:
        text/plain:
          schema: {type: string}
  requestBodies:
    B:
      content:
        application/json:
          schema: {type: string}
  responses:
    R:
      description: ok
      content:
        application/json:
          schema: {type: string}
  pathItems:
    I:
      get:
        responses:
          "200":
            description: ok
            content:
              application/json:
                schema: {type: string}
  mediaTypes:
    M:
      itemSchema: {type: string}
  callbacks:
    C:
      '{$url}':
        post:
          responses:
            "200":
              description: ok
              content:
                application/json:
                  schema: {type: string}
`
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(source)))
	require.NoError(t, err)
	doc, ok := parsed.Document.(*parser.OAS3Document)
	require.True(t, ok)

	var paths []string
	forEachOAS3Schema(doc, func(_ *parser.Schema, path string) {
		paths = append(paths, path)
	})
	slices.Sort(paths)

	assert.Equal(t, []string{
		"components.callbacks.C.{$url}.post.responses.200.content.application/json.schema",
		"components.headers.H.content.text/plain.schema",
		"components.mediaTypes.M.itemSchema",
		"components.parameters.P.schema",
		"components.pathItems.I.get.responses.200.content.application/json.schema",
		"components.requestBodies.B.content.application/json.schema",
		"components.responses.R.content.application/json.schema",
		"components.schemas.",
		"components.schemas.a.b",
		"paths./a.b.additionalOperations.LINK.responses.200.content.application/json.schema",
		"paths./a.b.get.callbacks.on.event.{$request.body#/u}.post.requestBody.content.text/plain.schema",
		"paths./a.b.get.parameters[0].content.application/json.schema",
		"paths./a.b.get.responses.200.content.application/x.y+json.encoding..headers.X-E.schema",
		"paths./a.b.get.responses.200.content.application/x.y+json.itemEncoding.itemEncoding.headers.X-IE.schema",
		"paths./a.b.get.responses.200.content.application/x.y+json.itemSchema",
		"paths./a.b.get.responses.200.content.application/x.y+json.prefixEncoding[0].headers.X-PE.schema",
		"paths./a.b.get.responses.200.content.application/x.y+json.schema",
		"paths./a.b.get.responses.default.headers.X.H.schema",
		"paths./a.b.parameters[0].schema",
		"webhooks.hook.a.query.requestBody.content.application/json.schema",
	}, paths)
}

// A path is written out only for a schema the walk visits, so path items,
// operations, parameters, responses and media types holding none cost no
// allocation each. Writing a path for each of them would cost at least one.
func TestForEachOAS3SchemaWritesNoPathWithoutASchema(t *testing.T) {
	const items = 100
	doc := &parser.OAS3Document{Paths: make(parser.Paths, items)}
	for i := range items {
		responses := &parser.Responses{Codes: map[string]*parser.Response{
			"200": {Description: "ok", Content: map[string]*parser.MediaType{
				"application/json": {},
				"text/plain":       {},
			}},
			"404": {Description: "missing"},
		}}
		doc.Paths["/items/"+strconv.Itoa(i)] = &parser.PathItem{
			Parameters: []*parser.Parameter{{Name: "shared", In: "query"}},
			Get: &parser.Operation{
				Parameters: []*parser.Parameter{
					{Name: "q", In: "query"},
					{Name: "c", In: "query", Content: map[string]*parser.MediaType{"application/json": {}}},
				},
				Responses: responses,
			},
			Post: &parser.Operation{
				RequestBody: &parser.RequestBody{Content: map[string]*parser.MediaType{
					"application/json": {},
					"application/xml":  {},
				}},
				Responses: responses,
			},
		}
	}

	visited := 0
	allocs := testing.AllocsPerRun(10, func() {
		forEachOAS3Schema(doc, func(*parser.Schema, string) { visited++ })
	})
	assert.Zero(t, visited)
	assert.Less(t, allocs, float64(items)/10)
}
