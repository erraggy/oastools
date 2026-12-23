package builder

import (
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// builtSchemaRefs returns every $ref in doc, sorted, after checking that each
// names a schema doc's components hold.
func builtSchemaRefs(t *testing.T, doc *parser.OAS3Document) []string {
	t.Helper()
	data, err := json.Marshal(doc)
	require.NoError(t, err)
	var tree any
	require.NoError(t, json.Unmarshal(data, &tree))
	var refs []string
	var visit func(v any)
	visit = func(v any) {
		switch v := v.(type) {
		case map[string]any:
			for k, child := range v {
				if ref, ok := child.(string); ok && k == "$ref" {
					refs = append(refs, ref)
					continue
				}
				visit(child)
			}
		case []any:
			for _, child := range v {
				visit(child)
			}
		}
	}
	visit(tree)
	slices.Sort(refs)
	for _, ref := range refs {
		name, ok := strings.CutPrefix(ref, "#/components/schemas/")
		require.True(t, ok, "%s is not a schema reference", ref)
		require.NotNil(t, doc.Components, "%s resolves to no components", ref)
		assert.Contains(t, doc.Components.Schemas, name, "%s resolves to no schema", ref)
	}
	return refs
}

// twiceDeduplicatedSpec references Z, which deduplication folds into A.
const twiceDeduplicatedSpec = `openapi: 3.1.0
info:
  title: t
  version: "1"
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema:
                $ref: '#/components/schemas/Z'
components:
  schemas:
    A:
      type: object
      properties:
        x:
          type: string
    Z:
      type: object
      properties:
        x:
          type: string
    N:
      type: integer
`

type dedupeShapeA struct {
	X string `json:"x"`
}

type dedupeShapeB struct {
	X string `json:"x"`
}

type dedupeShapeC struct {
	X string `json:"x"`
}

type dedupeShapeInt struct {
	N int `json:"n"`
}

// zResponse is an operation answering with a reference to the schema name.
func zResponse(name string) OperationOption {
	return WithResponseRawSchema(200, "application/json", &parser.Schema{Ref: "#/components/schemas/" + name})
}

func TestDeduplicateSchemasPassesKeepEarlierAliases(t *testing.T) {
	t.Run("one pass", func(t *testing.T) {
		result, err := parser.New().ParseBytes([]byte(twiceDeduplicatedSpec))
		require.NoError(t, err)
		doc, ok := result.OAS3Document()
		require.True(t, ok)
		built, err := FromDocument(doc).DeduplicateSchemas().BuildOAS3()
		require.NoError(t, err)
		assert.Equal(t, []string{"#/components/schemas/A"}, builtSchemaRefs(t, built))
		assert.ElementsMatch(t, []string{"A", "N"}, slices.Collect(maps.Keys(built.Components.Schemas)))
	})

	t.Run("two explicit passes", func(t *testing.T) {
		result, err := parser.New().ParseBytes([]byte(twiceDeduplicatedSpec))
		require.NoError(t, err)
		doc, ok := result.OAS3Document()
		require.True(t, ok)
		built, err := FromDocument(doc).DeduplicateSchemas().DeduplicateSchemas().BuildOAS3()
		require.NoError(t, err)
		assert.Equal(t, []string{"#/components/schemas/A"}, builtSchemaRefs(t, built))
		assert.ElementsMatch(t, []string{"A", "N"}, slices.Collect(maps.Keys(built.Components.Schemas)))
	})

	t.Run("the option and an explicit pass", func(t *testing.T) {
		b := New(parser.OASVersion320, WithSemanticDeduplication(true)).SetTitle("t").SetVersion("1")
		b.RegisterTypeAs("A", dedupeShapeA{})
		b.RegisterTypeAs("Z", dedupeShapeB{})
		b.RegisterTypeAs("N", dedupeShapeInt{}) // so the build's pass has two names to compare
		b.AddOperation(http.MethodGet, "/a", zResponse("Z"))
		b.DeduplicateSchemas()
		built, err := b.BuildOAS3()
		require.NoError(t, err)
		assert.Equal(t, []string{"#/components/schemas/A"}, builtSchemaRefs(t, built))
		assert.ElementsMatch(t, []string{"A", "N"}, slices.Collect(maps.Keys(built.Components.Schemas)))
	})

	t.Run("a later pass folds an earlier canonical name", func(t *testing.T) {
		b := New(parser.OASVersion320).SetTitle("t").SetVersion("1")
		b.RegisterTypeAs("M", dedupeShapeA{})
		b.RegisterTypeAs("Z", dedupeShapeB{})
		b.AddOperation(http.MethodGet, "/m", zResponse("M"))
		b.AddOperation(http.MethodGet, "/z", zResponse("Z"))
		b.DeduplicateSchemas() // Z into M
		b.RegisterTypeAs("B", dedupeShapeC{})
		b.DeduplicateSchemas() // M into B
		built, err := b.BuildOAS3()
		require.NoError(t, err)
		assert.Equal(t, []string{"#/components/schemas/B", "#/components/schemas/B"}, builtSchemaRefs(t, built))
		assert.Len(t, built.Components.Schemas, 1)
	})

	t.Run("a name added again after its pass keeps its own schema", func(t *testing.T) {
		b := New(parser.OASVersion320).SetTitle("t").SetVersion("1")
		b.RegisterTypeAs("A", dedupeShapeA{})
		b.RegisterTypeAs("Z", dedupeShapeB{})
		b.AddOperation(http.MethodGet, "/z", zResponse("Z"))
		b.DeduplicateSchemas() // Z into A
		b.RegisterTypeAs("Z", dedupeShapeInt{})
		b.DeduplicateSchemas()
		built, err := b.BuildOAS3()
		require.NoError(t, err)
		assert.Equal(t, []string{"#/components/schemas/Z"}, builtSchemaRefs(t, built))
		assert.ElementsMatch(t, []string{"A", "Z"}, slices.Collect(maps.Keys(built.Components.Schemas)))
	})
}

type dedupeShapeD struct {
	X string `json:"x"`
}

// shipmentResponse answers with an inline schema whose origin and dest
// reference the two names given.
func shipmentResponse(origin, dest string) OperationOption {
	return WithResponseRawSchema(200, "application/json", &parser.Schema{
		Type: "object",
		Properties: map[string]*parser.Schema{
			"origin": {Ref: "#/components/schemas/" + origin},
			"dest":   {Ref: "#/components/schemas/" + dest},
		},
	})
}

// shipmentBuilder holds A, U and Z, three equal shapes, and a shipment whose
// origin is Z and whose dest is U. A first pass folds U into A and holds Z
// apart from it.
func shipmentBuilder(opts ...BuilderOption) *Builder {
	b := New(parser.OASVersion320, opts...).SetTitle("t").SetVersion("1")
	b.RegisterTypeAs("A", dedupeShapeA{})
	b.RegisterTypeAs("U", dedupeShapeB{})
	b.RegisterTypeAs("Z", dedupeShapeC{})
	b.AddOperation(http.MethodGet, "/shipment", shipmentResponse("Z", "U"))
	return b
}

// shipmentRefs returns the references the built shipment's origin and dest
// hold.
func shipmentRefs(t *testing.T, doc *parser.OAS3Document) (origin, dest string) {
	t.Helper()
	require.Contains(t, doc.Paths, "/shipment")
	op := doc.Paths["/shipment"].Get
	require.NotNil(t, op)
	schema := op.Responses.Codes["200"].Content["application/json"].Schema
	require.NotNil(t, schema)
	return schema.Properties["origin"].Ref, schema.Properties["dest"].Ref
}

// pairedHeadersSpec carries a component header whose schema is one of Z and
// U, three equal shapes A, U and Z, and W, equal too and referenced by
// nothing.
const pairedHeadersSpec = `openapi: 3.1.0
info:
  title: t
  version: "1"
paths: {}
components:
  headers:
    Pair:
      schema:
        oneOf:
          - $ref: '#/components/schemas/Z'
          - $ref: '#/components/schemas/U'
  schemas:
    A:
      type: object
      properties:
        x:
          type: string
    U:
      type: object
      properties:
        x:
          type: string
    W:
      type: object
      properties:
        x:
          type: string
    Z:
      type: object
      properties:
        x:
          type: string
`

// A name a pass folded is still written in the references until the build, so
// a later pass reads a reference to it as a reference to the name it was
// folded into.
func TestDeduplicateSchemasLaterPassesKeepNamesAParentTellsApart(t *testing.T) {
	t.Run("two explicit passes", func(t *testing.T) {
		b := shipmentBuilder()
		b.DeduplicateSchemas()
		b.RegisterTypeAs("W", dedupeShapeD{})
		b.AddOperation(http.MethodGet, "/w", zResponse("W"))
		b.DeduplicateSchemas()
		built, err := b.BuildOAS3()
		require.NoError(t, err)

		origin, dest := shipmentRefs(t, built)
		assert.NotEqual(t, origin, dest)
		builtSchemaRefs(t, built)
		assert.Equal(t, "#/components/schemas/A", built.Paths["/w"].Get.Responses.Codes["200"].Content["application/json"].Schema.Ref)
		assert.ElementsMatch(t, []string{"A", "Z"}, slices.Collect(maps.Keys(built.Components.Schemas)))
	})

	t.Run("the option and an explicit pass", func(t *testing.T) {
		b := shipmentBuilder(WithSemanticDeduplication(true))
		b.DeduplicateSchemas()
		b.RegisterTypeAs("W", dedupeShapeD{})
		b.AddOperation(http.MethodGet, "/w", zResponse("W"))
		built, err := b.BuildOAS3()
		require.NoError(t, err)

		origin, dest := shipmentRefs(t, built)
		assert.NotEqual(t, origin, dest)
		builtSchemaRefs(t, built)
		assert.Equal(t, "#/components/schemas/A", built.Paths["/w"].Get.Responses.Codes["200"].Content["application/json"].Schema.Ref)
		assert.ElementsMatch(t, []string{"A", "Z"}, slices.Collect(maps.Keys(built.Components.Schemas)))
	})

	t.Run("a name added again is its own schema to a later pass", func(t *testing.T) {
		b := New(parser.OASVersion320).SetTitle("t").SetVersion("1")
		b.RegisterTypeAs("A", dedupeShapeA{})
		b.RegisterTypeAs("Z", dedupeShapeB{})
		b.DeduplicateSchemas() // Z into A
		b.RegisterTypeAs("Z", dedupeShapeC{})
		b.AddOperation(http.MethodGet, "/shipment", shipmentResponse("Z", "A"))
		b.DeduplicateSchemas()
		built, err := b.BuildOAS3()
		require.NoError(t, err)

		origin, dest := shipmentRefs(t, built)
		assert.NotEqual(t, origin, dest)
		builtSchemaRefs(t, built)
		assert.ElementsMatch(t, []string{"A", "Z"}, slices.Collect(maps.Keys(built.Components.Schemas)))
	})

	t.Run("oneOf in a carried component header", func(t *testing.T) {
		result, err := parser.New().ParseBytes([]byte(pairedHeadersSpec))
		require.NoError(t, err)
		doc, ok := result.OAS3Document()
		require.True(t, ok)
		built, err := FromDocument(doc).DeduplicateSchemas().DeduplicateSchemas().BuildOAS3()
		require.NoError(t, err)

		require.Contains(t, built.Components.Headers, "Pair")
		oneOf := built.Components.Headers["Pair"].Schema.OneOf
		require.Len(t, oneOf, 2)
		assert.NotEqual(t, oneOf[0].Ref, oneOf[1].Ref)
		builtSchemaRefs(t, built)
		assert.ElementsMatch(t, []string{"A", "Z"}, slices.Collect(maps.Keys(built.Components.Schemas)))
	})
}

// Two schemas of one shape that a schema in an extension carrying an OAS 3.2 field
// names apart stay two.
func TestDeduplicationReadsCarriedSchemas(t *testing.T) {
	const spec = `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          content:
            application/jsonl:
              x-item-schema:
                properties:
                  from: {$ref: '#/components/schemas/Origin'}
                  to: {$ref: '#/components/schemas/Destination'}
components:
  schemas:
    Origin: {type: object, properties: {street: {type: string}}}
    Destination: {type: object, properties: {street: {type: string}}}
    Unnamed: {type: object, properties: {street: {type: string}}}
`
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	require.NoError(t, err)
	built, err := FromDocument(parsed.Document.(*parser.OAS3Document), WithSemanticDeduplication(true)).BuildOAS3()
	require.NoError(t, err)
	assert.Len(t, built.Components.Schemas, 2)
	assert.Contains(t, built.Components.Schemas, "Origin")
	assert.Contains(t, built.Components.Schemas, "Destination")
}
