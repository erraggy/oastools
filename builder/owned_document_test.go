package builder

import (
	"net/http"
	"strconv"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// growOAS3 adds to b through every kind of method that reaches a document
// given to FromDocument, writing into an existing Path Item, Info and Tag
// list as well as adding new entries. A webhook is added from OAS 3.1.
func growOAS3(b *Builder) {
	type Owner struct {
		Name string `json:"name"`
	}
	ok := WithResponse(http.StatusOK, Owner{})
	b.SetTitle("Grown").SetContact(&parser.Contact{Name: "grown"})
	b.AddOperation(http.MethodPost, "/pets", WithOperationID("addPet"), ok)
	b.AddOperation(http.MethodGet, "/owners", WithOperationID("listOwners"), ok)
	if b.version >= parser.OASVersion310 {
		b.AddWebhook("ownerAdded", http.MethodPost, WithOperationID("onOwnerAdded"), ok)
	}
	b.AddTag("owners")
	b.AddServer("https://grown.example.com")
	b.AddParameter("offset", "query", "offset", 0)
	b.AddResponse("Gone", "gone", nil)
	b.AddAPIKeySecurityScheme("token", "query", "token", "")
}

// growOAS2 is growOAS3 for an OAS 2.0 builder, which has no webhooks or
// servers.
func growOAS2(b *Builder) {
	type Owner struct {
		Name string `json:"name"`
	}
	ok := WithResponse(http.StatusOK, Owner{})
	b.SetTitle("Grown").SetContact(&parser.Contact{Name: "grown"})
	b.AddOperation(http.MethodPost, "/pets", WithOperationID("addPet"), ok)
	b.AddOperation(http.MethodGet, "/owners", WithOperationID("listOwners"), ok)
	b.AddTag("owners")
	b.AddParameter("offset", "query", "offset", 0)
	b.AddResponse("Gone", "gone", nil)
	b.AddAPIKeySecurityScheme("token", "query", "token", "")
}

// Without WithOwnedDocument(true) the builder works on a copy: nothing it
// does, and no change made to a built document, reaches the given document,
// down to the Path Items, Info and component entries it holds.
func TestFromDocumentLeavesTheGivenDocumentByDefault(t *testing.T) {
	for _, opts := range [][]BuilderOption{nil, {WithOwnedDocument(false)}} {
		t.Run("OAS 3 with "+strconv.Itoa(len(opts))+" options", func(t *testing.T) {
			given := fullOAS3Document()
			b := FromDocument(given, opts...)
			growOAS3(b)
			built, err := b.BuildOAS3()
			require.NoError(t, err)

			built.Info.Version = "changed"
			built.Paths["/pets"].Get.OperationID = "changed"
			built.Webhooks["petCreated"].Post.Summary = "changed"
			built.Components.Schemas["Pet"].Type = "string"
			built.Components.Parameters["limit"].Schema.Format = "changed"
			built.Components.SecuritySchemes["key"].Name = "changed"
			built.Servers[0].Description = "changed"
			built.Tags[0].Description = "changed"

			assert.Equal(t, fullOAS3Document(), given)
		})

		t.Run("OAS 2 with "+strconv.Itoa(len(opts))+" options", func(t *testing.T) {
			given := fullOAS2Document()
			b := FromOAS2Document(given, opts...)
			growOAS2(b)
			built, err := b.BuildOAS2()
			require.NoError(t, err)

			built.Info.Version = "changed"
			built.Paths["/pets"].Get.OperationID = "changed"
			built.Definitions["Pet"].Type = "string"
			built.Parameters["limit"].Description = "changed"
			built.Responses["NotFound"].Description = "changed"
			built.SecurityDefinitions["key"].Name = "changed"
			built.Tags[0].Description = "changed"

			assert.Equal(t, fullOAS2Document(), given)
		})
	}
}

// With WithOwnedDocument(true) the builder builds the same document it builds
// from a copy, from a document with every field set, from parsed documents,
// and whether or not anything is added.
func TestFromDocumentOwnedBuildsWhatACopyBuilds(t *testing.T) {
	t.Run("every OAS 3 field", func(t *testing.T) {
		for _, grow := range []func(*Builder){func(*Builder) {}, growOAS3} {
			copied := FromDocument(fullOAS3Document())
			owned := FromDocument(fullOAS3Document(), WithOwnedDocument(true))
			grow(copied)
			grow(owned)
			want, err := copied.BuildOAS3()
			require.NoError(t, err)
			got, err := owned.BuildOAS3()
			require.NoError(t, err)
			assert.Equal(t, want, got)
		}
	})

	t.Run("every OAS 2 field", func(t *testing.T) {
		for _, grow := range []func(*Builder){func(*Builder) {}, growOAS2} {
			copied := FromOAS2Document(fullOAS2Document())
			owned := FromOAS2Document(fullOAS2Document(), WithOwnedDocument(true))
			grow(copied)
			grow(owned)
			want, err := copied.BuildOAS2()
			require.NoError(t, err)
			got, err := owned.BuildOAS2()
			require.NoError(t, err)
			assert.Equal(t, want, got)
		}
	})

	tests := []struct {
		name string
		spec string
	}{
		{
			name: "OAS 3.0 with written empties",
			spec: `openapi: 3.0.3
info:
  title: Pets
  version: 1.0.0
paths: {}
components:
  schemas: {}
`,
		},
		{
			name: "OAS 3.1 with webhooks and no paths",
			spec: `openapi: 3.1.0
info:
  title: Pets
  version: 1.0.0
webhooks:
  petCreated:
    post:
      operationId: onPetCreated
      responses:
        '200':
          description: ok
components:
  schemas:
    Pet:
      type: object
      properties:
        name:
          type: string
`,
		},
		{
			name: "OAS 3.2 with paths and security",
			spec: `openapi: 3.2.0
info:
  title: Pets
  version: 1.0.0
security:
  - key: []
paths:
  /pets:
    get:
      operationId: listPets
      responses:
        '200':
          description: ok
          content:
            application/json:
              schema:
                $ref: '#/components/schemas/Pet'
components:
  schemas:
    Pet:
      type: object
  securitySchemes:
    key:
      type: apiKey
      name: key
      in: header
`,
		},
		{
			name: "OAS 2.0 with definitions",
			spec: `swagger: '2.0'
info:
  title: Pets
  version: 1.0.0
host: pets.example.com
basePath: /v1
paths:
  /pets:
    get:
      operationId: listPets
      responses:
        '200':
          description: ok
          schema:
            $ref: '#/definitions/Pet'
definitions:
  Pet:
    type: object
`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parse := func() *parser.ParseResult {
				result, err := parser.ParseWithOptions(parser.WithBytes([]byte(tt.spec)))
				require.NoError(t, err)
				require.Empty(t, result.Errors)
				return result
			}
			copiedResult, ownedResult := parse(), parse()

			if doc, ok := copiedResult.OAS2Document(); ok {
				ownedDoc, _ := ownedResult.OAS2Document()
				copied, owned := FromOAS2Document(doc), FromOAS2Document(ownedDoc, WithOwnedDocument(true))
				growOAS2(copied)
				growOAS2(owned)
				want, err := copied.MarshalYAML()
				require.NoError(t, err)
				got, err := owned.MarshalYAML()
				require.NoError(t, err)
				assert.Equal(t, string(want), string(got))
				return
			}
			doc, ok := copiedResult.OAS3Document()
			require.True(t, ok)
			ownedDoc, _ := ownedResult.OAS3Document()
			copied, owned := FromDocument(doc), FromDocument(ownedDoc, WithOwnedDocument(true))
			growOAS3(copied)
			growOAS3(owned)
			want, err := copied.MarshalYAML()
			require.NoError(t, err)
			got, err := owned.MarshalYAML()
			require.NoError(t, err)
			assert.Equal(t, string(want), string(got))
		})
	}
}

// With WithOwnedDocument(true) the builder works on the given document
// itself, and FromDocument leaves it as given until the builder is used.
func TestFromDocumentOwnedWorksOnTheGivenDocument(t *testing.T) {
	t.Run("OAS 3", func(t *testing.T) {
		given := fullOAS3Document()
		given.OpenAPI = "3.2.0-rc1"
		b := FromDocument(given, WithOwnedDocument(true))
		want := fullOAS3Document()
		want.OpenAPI = "3.2.0-rc1"
		require.Equal(t, want, given)

		growOAS3(b)
		built, err := b.BuildOAS3()
		require.NoError(t, err)
		assert.Equal(t, "3.2.0", built.OpenAPI)
		assert.Equal(t, "3.2.0-rc1", given.OpenAPI)
		assert.Same(t, given.Info, built.Info)
		assert.Equal(t, "Grown", given.Info.Title)
		assert.Same(t, given.Paths["/pets"], built.Paths["/pets"])
		assert.NotNil(t, given.Paths["/pets"].Post)
		assert.Contains(t, given.Paths, "/owners")
		assert.Contains(t, given.Webhooks, "ownerAdded")
		assert.Contains(t, given.Components.Schemas, "builder.Owner")
		assert.Contains(t, given.Components.Parameters, "offset")
	})

	t.Run("OAS 2", func(t *testing.T) {
		given := fullOAS2Document()
		b := FromOAS2Document(given, WithOwnedDocument(true))
		require.Equal(t, fullOAS2Document(), given)

		growOAS2(b)
		built, err := b.BuildOAS2()
		require.NoError(t, err)
		assert.Same(t, given.Info, built.Info)
		assert.Equal(t, "Grown", given.Info.Title)
		assert.Same(t, given.Paths["/pets"], built.Paths["/pets"])
		assert.NotNil(t, given.Paths["/pets"].Post)
		assert.Contains(t, given.Paths, "/owners")
		assert.Contains(t, given.Definitions, "builder.Owner")
		assert.Contains(t, given.Parameters, "offset")
	})
}

// wideOAS3Document returns a document with count paths and count schemas.
func wideOAS3Document(count int) *parser.OAS3Document {
	doc := &parser.OAS3Document{
		OpenAPI:    "3.1.0",
		Info:       &parser.Info{Title: "Wide", Version: "1.0.0"},
		Paths:      make(parser.Paths, count),
		Components: &parser.Components{Schemas: make(map[string]*parser.Schema, count)},
	}
	for i := range count {
		name := "S" + strconv.Itoa(i)
		doc.Components.Schemas[name] = &parser.Schema{
			Type:       "object",
			Properties: map[string]*parser.Schema{"id": {Type: "string"}},
		}
		doc.Paths["/p"+strconv.Itoa(i)] = &parser.PathItem{Get: &parser.Operation{
			OperationID: "get" + name,
			Responses: &parser.Responses{Codes: map[string]*parser.Response{
				"200": {Description: "ok"},
			}},
		}}
	}
	return doc
}

// wideOAS2Document is wideOAS3Document for OAS 2.0.
func wideOAS2Document(count int) *parser.OAS2Document {
	doc := &parser.OAS2Document{
		Swagger:     "2.0",
		Info:        &parser.Info{Title: "Wide", Version: "1.0.0"},
		Paths:       make(parser.Paths, count),
		Definitions: make(map[string]*parser.Schema, count),
	}
	for i := range count {
		name := "S" + strconv.Itoa(i)
		doc.Definitions[name] = &parser.Schema{
			Type:       "object",
			Properties: map[string]*parser.Schema{"id": {Type: "string"}},
		}
		doc.Paths["/p"+strconv.Itoa(i)] = &parser.PathItem{Get: &parser.Operation{
			OperationID: "get" + name,
			Responses: &parser.Responses{Codes: map[string]*parser.Response{
				"200": {Description: "ok"},
			}},
		}}
	}
	return doc
}

// A builder that owns its document allocates the same few objects whatever
// the document holds, where a copy allocates for every object in it. Each
// builder is kept, so none can stay on the stack.
func TestFromDocumentOwnedMakesNoCopy(t *testing.T) {
	const count = 256

	t.Run("OAS 3", func(t *testing.T) {
		doc := wideOAS3Document(count)
		var kept *Builder
		copying := testing.AllocsPerRun(10, func() { kept = FromDocument(doc) })
		require.NotSame(t, doc, kept.source3)
		owning := testing.AllocsPerRun(10, func() { kept = FromDocument(doc, WithOwnedDocument(true)) })
		require.Same(t, doc, kept.source3)

		assert.Greater(t, copying, float64(5*count), "the copy allocates for each path and schema")
		assert.LessOrEqual(t, owning, 16.0, "the builder takes the document as given")
	})

	t.Run("OAS 2", func(t *testing.T) {
		doc := wideOAS2Document(count)
		var kept *Builder
		copying := testing.AllocsPerRun(10, func() { kept = FromOAS2Document(doc) })
		require.NotSame(t, doc, kept.source2)
		owning := testing.AllocsPerRun(10, func() { kept = FromOAS2Document(doc, WithOwnedDocument(true)) })
		require.Same(t, doc, kept.source2)

		assert.Greater(t, copying, float64(5*count), "the copy allocates for each path and schema")
		assert.LessOrEqual(t, owning, 16.0, "the builder takes the document as given")
	})
}
