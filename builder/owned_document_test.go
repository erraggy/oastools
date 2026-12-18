package builder

import (
	"go/ast"
	goparser "go/parser"
	"go/printer"
	"go/token"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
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

// wideOAS3Document returns a document with count entries in each map
// FromDocument takes: paths, webhooks, and the schemas, responses, parameters
// and security schemes of components.
func wideOAS3Document(count int) *parser.OAS3Document {
	doc := &parser.OAS3Document{
		OpenAPI:  "3.1.0",
		Info:     &parser.Info{Title: "Wide", Version: "1.0.0"},
		Paths:    make(parser.Paths, count),
		Webhooks: make(map[string]*parser.PathItem, count),
		Components: &parser.Components{
			Schemas:         make(map[string]*parser.Schema, count),
			Responses:       make(map[string]*parser.Response, count),
			Parameters:      make(map[string]*parser.Parameter, count),
			SecuritySchemes: make(map[string]*parser.SecurityScheme, count),
		},
	}
	for i := range count {
		name := "S" + strconv.Itoa(i)
		doc.Components.Schemas[name] = &parser.Schema{
			Type:       "object",
			Properties: map[string]*parser.Schema{"id": {Type: "string"}},
		}
		doc.Components.Responses[name] = &parser.Response{Description: "ok"}
		doc.Components.Parameters[name] = &parser.Parameter{Name: name, In: "query"}
		doc.Components.SecuritySchemes[name] = &parser.SecurityScheme{Type: "apiKey", Name: name, In: "header"}
		doc.Paths["/p"+strconv.Itoa(i)] = &parser.PathItem{Get: &parser.Operation{
			OperationID: "get" + name,
			Responses: &parser.Responses{Codes: map[string]*parser.Response{
				"200": {Description: "ok"},
			}},
		}}
		doc.Webhooks["hook"+name] = &parser.PathItem{Post: &parser.Operation{OperationID: "on" + name}}
	}
	return doc
}

// wideOAS2Document returns a document with count entries in each map
// FromOAS2Document takes: paths, definitions, parameters, responses and
// security definitions.
func wideOAS2Document(count int) *parser.OAS2Document {
	doc := &parser.OAS2Document{
		Swagger:             "2.0",
		Info:                &parser.Info{Title: "Wide", Version: "1.0.0"},
		Paths:               make(parser.Paths, count),
		Definitions:         make(map[string]*parser.Schema, count),
		Parameters:          make(map[string]*parser.Parameter, count),
		Responses:           make(map[string]*parser.Response, count),
		SecurityDefinitions: make(map[string]*parser.SecurityScheme, count),
	}
	for i := range count {
		name := "S" + strconv.Itoa(i)
		doc.Definitions[name] = &parser.Schema{
			Type:       "object",
			Properties: map[string]*parser.Schema{"id": {Type: "string"}},
		}
		doc.Parameters[name] = &parser.Parameter{Name: name, In: "query", Type: "string"}
		doc.Responses[name] = &parser.Response{Description: "ok"}
		doc.SecurityDefinitions[name] = &parser.SecurityScheme{Type: "apiKey", Name: name, In: "header"}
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
// the document holds, where a copy allocates for every object in it and for
// nothing else: the deep copy is the only copy. A copying build allocates
// exactly what the deep copy does and then what an owning build does (the
// Builder, its configuration, schema namer, cache and maps), so a second copy
// of any one map breaks the equality. Allocation counts do not vary from run
// to run. Each result is kept, so none can stay on the stack.
func TestFromDocumentOwnedMakesNoCopy(t *testing.T) {
	const count = 256

	t.Run("OAS 3", func(t *testing.T) {
		doc := wideOAS3Document(count)
		var kept *Builder
		copying := testing.AllocsPerRun(10, func() { kept = FromDocument(doc) })
		require.NotSame(t, doc, kept.source3)
		owning := testing.AllocsPerRun(10, func() { kept = FromDocument(doc, WithOwnedDocument(true)) })
		require.Same(t, doc, kept.source3)
		var copied *parser.OAS3Document
		deepCopyAllocs := testing.AllocsPerRun(10, func() { copied = doc.DeepCopy() })
		require.NotNil(t, copied)

		assert.Greater(t, copying, float64(5*count), "the copy allocates for each path and schema")
		assert.LessOrEqual(t, owning, 16.0, "the builder takes the document as given")
		assert.Equal(t, deepCopyAllocs+owning, copying, "the copy is the only copy")
	})

	t.Run("OAS 2", func(t *testing.T) {
		doc := wideOAS2Document(count)
		var kept *Builder
		copying := testing.AllocsPerRun(10, func() { kept = FromOAS2Document(doc) })
		require.NotSame(t, doc, kept.source2)
		owning := testing.AllocsPerRun(10, func() { kept = FromOAS2Document(doc, WithOwnedDocument(true)) })
		require.Same(t, doc, kept.source2)
		var copied *parser.OAS2Document
		deepCopyAllocs := testing.AllocsPerRun(10, func() { copied = doc.DeepCopy() })
		require.NotNil(t, copied)

		assert.Greater(t, copying, float64(5*count), "the copy allocates for each path and schema")
		assert.LessOrEqual(t, owning, 16.0, "the builder takes the document as given")
		assert.Equal(t, deepCopyAllocs+owning, copying, "the copy is the only copy")
	})
}

// takeMapSites returns, for each call of takeMap in builder.go, the name of
// the function holding it and the document map it takes, such as
// "FromDocument doc.Paths".
func takeMapSites(t *testing.T) []string {
	t.Helper()
	fset := token.NewFileSet()
	file, err := goparser.ParseFile(fset, "builder.go", nil, 0)
	require.NoError(t, err)
	var sites []string
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			if ident, ok := call.Fun.(*ast.Ident); ok && ident.Name == "takeMap" {
				var src strings.Builder
				require.NoError(t, printer.Fprint(&src, fset, call.Args[1]))
				sites = append(sites, fn.Name.Name+" "+src.String())
			}
			return true
		})
	}
	return sites
}

// With WithOwnedDocument(true), what the builder adds to a map it takes from
// the document goes into the document's own map, whether the document filled
// that map or wrote it empty. Every map FromDocument and FromOAS2Document
// take has a case, and a map taken with no case fails the test.
func TestFromDocumentOwnedAddsToTheGivenMaps(t *testing.T) {
	type Owner struct {
		Name string `json:"name"`
	}
	ok := WithResponse(http.StatusOK, struct{}{})
	cases := map[string]struct {
		add func(b *Builder)
		in3 func(doc *parser.OAS3Document) []string
		in2 func(doc *parser.OAS2Document) []string
		key string
	}{
		"FromDocument doc.Paths": {
			add: func(b *Builder) { b.AddOperation(http.MethodGet, "/added", WithOperationID("added"), ok) },
			in3: func(doc *parser.OAS3Document) []string { return slices.Collect(maps.Keys(doc.Paths)) },
			key: "/added",
		},
		"FromDocument doc.Webhooks": {
			add: func(b *Builder) { b.AddWebhook("added", http.MethodPost, WithOperationID("added"), ok) },
			in3: func(doc *parser.OAS3Document) []string { return slices.Collect(maps.Keys(doc.Webhooks)) },
			key: "added",
		},
		"FromDocument doc.Components.Schemas": {
			add: func(b *Builder) { b.RegisterTypeAs("added", Owner{}) },
			in3: func(doc *parser.OAS3Document) []string { return slices.Collect(maps.Keys(doc.Components.Schemas)) },
			key: "added",
		},
		"FromDocument doc.Components.Responses": {
			add: func(b *Builder) { b.AddResponse("added", "added", nil) },
			in3: func(doc *parser.OAS3Document) []string { return slices.Collect(maps.Keys(doc.Components.Responses)) },
			key: "added",
		},
		"FromDocument doc.Components.Parameters": {
			add: func(b *Builder) { b.AddParameter("added", "query", "added", 0) },
			in3: func(doc *parser.OAS3Document) []string { return slices.Collect(maps.Keys(doc.Components.Parameters)) },
			key: "added",
		},
		"FromDocument doc.Components.SecuritySchemes": {
			add: func(b *Builder) { b.AddAPIKeySecurityScheme("added", "query", "added", "") },
			in3: func(doc *parser.OAS3Document) []string {
				return slices.Collect(maps.Keys(doc.Components.SecuritySchemes))
			},
			key: "added",
		},
		"FromOAS2Document doc.Paths": {
			add: func(b *Builder) { b.AddOperation(http.MethodGet, "/added", WithOperationID("added"), ok) },
			in2: func(doc *parser.OAS2Document) []string { return slices.Collect(maps.Keys(doc.Paths)) },
			key: "/added",
		},
		"FromOAS2Document doc.Definitions": {
			add: func(b *Builder) { b.RegisterTypeAs("added", Owner{}) },
			in2: func(doc *parser.OAS2Document) []string { return slices.Collect(maps.Keys(doc.Definitions)) },
			key: "added",
		},
		"FromOAS2Document doc.Parameters": {
			add: func(b *Builder) { b.AddParameter("added", "query", "added", 0) },
			in2: func(doc *parser.OAS2Document) []string { return slices.Collect(maps.Keys(doc.Parameters)) },
			key: "added",
		},
		"FromOAS2Document doc.Responses": {
			add: func(b *Builder) { b.AddResponse("added", "added", nil) },
			in2: func(doc *parser.OAS2Document) []string { return slices.Collect(maps.Keys(doc.Responses)) },
			key: "added",
		},
		"FromOAS2Document doc.SecurityDefinitions": {
			add: func(b *Builder) { b.AddAPIKeySecurityScheme("added", "query", "added", "") },
			in2: func(doc *parser.OAS2Document) []string { return slices.Collect(maps.Keys(doc.SecurityDefinitions)) },
			key: "added",
		},
	}
	sites := takeMapSites(t)
	require.ElementsMatch(t, slices.Collect(maps.Keys(cases)), sites, "every takeMap site needs a case")

	documents := []struct {
		name string
		oas3 func() *parser.OAS3Document
		oas2 func() *parser.OAS2Document
	}{
		{name: "filled maps", oas3: fullOAS3Document, oas2: fullOAS2Document},
		{
			name: "maps written empty",
			oas3: func() *parser.OAS3Document {
				return &parser.OAS3Document{
					OpenAPI:  "3.1.0",
					Info:     &parser.Info{Title: "Empty", Version: "1.0.0"},
					Paths:    parser.Paths{},
					Webhooks: map[string]*parser.PathItem{},
					Components: &parser.Components{
						Schemas:         map[string]*parser.Schema{},
						Responses:       map[string]*parser.Response{},
						Parameters:      map[string]*parser.Parameter{},
						SecuritySchemes: map[string]*parser.SecurityScheme{},
					},
				}
			},
			oas2: func() *parser.OAS2Document {
				return &parser.OAS2Document{
					Swagger:             "2.0",
					Info:                &parser.Info{Title: "Empty", Version: "1.0.0"},
					Paths:               parser.Paths{},
					Definitions:         map[string]*parser.Schema{},
					Parameters:          map[string]*parser.Parameter{},
					Responses:           map[string]*parser.Response{},
					SecurityDefinitions: map[string]*parser.SecurityScheme{},
				}
			},
		},
	}
	for _, document := range documents {
		for _, site := range sites {
			t.Run(document.name+" "+site, func(t *testing.T) {
				c := cases[site]
				var held []string
				if c.in3 != nil {
					given := document.oas3()
					c.add(FromDocument(given, WithOwnedDocument(true)))
					held = c.in3(given)
				} else {
					given := document.oas2()
					c.add(FromOAS2Document(given, WithOwnedDocument(true)))
					held = c.in2(given)
				}
				assert.Contains(t, held, c.key)
			})
		}
	}
}

// OptionAddress and OptionPage are the types TestFromDocumentTakesTheOtherOptions
// registers.
type OptionAddress struct {
	City string `json:"city"`
}

// OptionLocation has the shape of OptionAddress.
type OptionLocation struct {
	City string `json:"city"`
}

// OptionPage is a generic type, named by the generic naming options.
type OptionPage[T any] struct {
	Items []T `json:"items"`
}

// Every option configures a builder made from a document as it configures one
// made with New, whether or not it owns the document. Each field of
// builderConfig has a case, and a field with none fails the test.
func TestFromDocumentTakesTheOtherOptions(t *testing.T) {
	describe := func(_ *parser.Schema, _ reflect.StructField) *parser.Schema {
		return &parser.Schema{Type: "string", Description: "processed"}
	}
	tests := []struct {
		name   string
		fields []string
		opts   []BuilderOption
		use    func(b *Builder)
		check  func(t *testing.T, schemas map[string]*parser.Schema, err error)
	}{
		{
			name:   "naming strategy",
			fields: []string{"namingStrategy"},
			opts:   []BuilderOption{WithSchemaNaming(SchemaNamingPascalCase)},
			use:    func(b *Builder) { b.RegisterType(OptionAddress{}) },
			check: func(t *testing.T, schemas map[string]*parser.Schema, err error) {
				require.NoError(t, err)
				assert.Equal(t, []string{"BuilderOptionAddress"}, slices.Sorted(maps.Keys(schemas)))
			},
		},
		{
			name:   "naming template",
			fields: []string{"namingTemplate"},
			opts:   []BuilderOption{WithSchemaNameTemplate("T_{{.Type}}")},
			use:    func(b *Builder) { b.RegisterType(OptionAddress{}) },
			check: func(t *testing.T, schemas map[string]*parser.Schema, err error) {
				require.NoError(t, err)
				assert.Equal(t, []string{"T_OptionAddress"}, slices.Sorted(maps.Keys(schemas)))
			},
		},
		{
			name:   "template error",
			fields: []string{"templateError"},
			opts:   []BuilderOption{WithSchemaNameTemplate("{{")},
			use:    func(b *Builder) { b.RegisterType(OptionAddress{}) },
			check: func(t *testing.T, _ map[string]*parser.Schema, err error) {
				require.Error(t, err)
				assert.Contains(t, err.Error(), "configuration error")
			},
		},
		{
			name:   "naming function",
			fields: []string{"namingFunc"},
			opts: []BuilderOption{WithSchemaNameFunc(func(ctx SchemaNameContext) string {
				return "F_" + ctx.Type
			})},
			use: func(b *Builder) { b.RegisterType(OptionAddress{}) },
			check: func(t *testing.T, schemas map[string]*parser.Schema, err error) {
				require.NoError(t, err)
				assert.Equal(t, []string{"F_OptionAddress"}, slices.Sorted(maps.Keys(schemas)))
			},
		},
		{
			name:   "type naming function",
			fields: []string{"typeNameFunc"},
			opts: []BuilderOption{WithSchemaTypeNameFunc(func(t reflect.Type) (string, bool) {
				return "TN_" + t.Name(), true
			})},
			use: func(b *Builder) { b.RegisterType(OptionAddress{}) },
			check: func(t *testing.T, schemas map[string]*parser.Schema, err error) {
				require.NoError(t, err)
				assert.Equal(t, []string{"TN_OptionAddress"}, slices.Sorted(maps.Keys(schemas)))
			},
		},
		{
			name:   "generic naming",
			fields: []string{"genericConfig"},
			opts:   []BuilderOption{WithSchemaNaming(SchemaNamingTypeOnly), WithGenericNaming(GenericNamingOf)},
			use:    func(b *Builder) { b.RegisterType(OptionPage[OptionAddress]{}) },
			check: func(t *testing.T, schemas map[string]*parser.Schema, err error) {
				require.NoError(t, err)
				assert.Contains(t, schemas, "OptionPageOfOptionAddress")
			},
		},
		{
			name:   "semantic deduplication",
			fields: []string{"semanticDeduplication"},
			opts:   []BuilderOption{WithSemanticDeduplication(true)},
			use: func(b *Builder) {
				b.RegisterType(OptionAddress{})
				b.RegisterType(OptionLocation{})
			},
			check: func(t *testing.T, schemas map[string]*parser.Schema, err error) {
				require.NoError(t, err)
				assert.Equal(t, []string{"builder.OptionAddress"}, slices.Sorted(maps.Keys(schemas)))
			},
		},
		{
			name:   "field processor",
			fields: []string{"schemaFieldProcessor"},
			opts:   []BuilderOption{WithSchemaFieldProcessor(describe)},
			use:    func(b *Builder) { b.RegisterType(OptionAddress{}) },
			check: func(t *testing.T, schemas map[string]*parser.Schema, err error) {
				require.NoError(t, err)
				require.Contains(t, schemas, "builder.OptionAddress")
				require.Contains(t, schemas["builder.OptionAddress"].Properties, "city")
				assert.Equal(t, "processed", schemas["builder.OptionAddress"].Properties["city"].Description)
			},
		},
	}

	covered := []string{"ownedDocument"}
	for _, tt := range tests {
		covered = append(covered, tt.fields...)
	}
	var fields []string
	for field := range reflect.TypeFor[builderConfig]().Fields() {
		fields = append(fields, field.Name)
	}
	require.ElementsMatch(t, fields, slices.Compact(slices.Sorted(slices.Values(covered))),
		"every builderConfig field needs a case")

	// schemas builds b and returns its schemas, or the build's error.
	schemas := func(b *Builder) (map[string]*parser.Schema, error) {
		if b.version == parser.OASVersion20 {
			built, err := b.BuildOAS2()
			if err != nil {
				return nil, err
			}
			return built.Definitions, nil
		}
		built, err := b.BuildOAS3()
		if err != nil {
			return nil, err
		}
		if built.Components == nil {
			return nil, nil
		}
		return built.Components.Schemas, nil
	}
	info := func() *parser.Info { return &parser.Info{Title: "Places", Version: "1.0.0"} }
	for _, tt := range tests {
		for _, mode := range modes {
			t.Run(tt.name+" "+mode.name, func(t *testing.T) {
				opts := append(slices.Clone(tt.opts), WithOwnedDocument(mode.owned))
				for _, made := range []struct {
					name string
					b    *Builder
				}{
					{name: "New OAS 3", b: New(parser.OASVersion310, tt.opts...).SetInfo(info())},
					{name: "New OAS 2", b: New(parser.OASVersion20, tt.opts...).SetInfo(info())},
					{name: "FromDocument", b: FromDocument(&parser.OAS3Document{OpenAPI: "3.1.0", Info: info()}, opts...)},
					{name: "FromOAS2Document", b: FromOAS2Document(&parser.OAS2Document{Swagger: "2.0", Info: info()}, opts...)},
				} {
					t.Run(made.name, func(t *testing.T) {
						tt.use(made.b)
						got, err := schemas(made.b)
						tt.check(t, got, err)
					})
				}
			})
		}
	}
}

// A document a build returns shares the maps and objects of the builder that
// built it, so an owned builder made from it writes into that builder.
func TestFromDocumentOwnedWritesIntoTheBuilderThatBuiltIt(t *testing.T) {
	first := FromDocument(fullOAS3Document())
	built, err := first.BuildOAS3()
	require.NoError(t, err)

	second := FromDocument(built, WithOwnedDocument(true))
	second.AddOperation(http.MethodPost, "/pets", WithOperationID("addPet"), WithResponse(http.StatusOK, struct{}{}))
	second.AddOperation(http.MethodGet, "/owners", WithOperationID("listOwners"), WithResponse(http.StatusOK, struct{}{}))

	require.NotNil(t, first.paths["/pets"].Post)
	assert.Equal(t, "addPet", first.paths["/pets"].Post.OperationID)
	assert.Contains(t, first.paths, "/owners")
}

// What a builder adds after a build reaches the document that build returned,
// whether the source's schema map was filled or written empty.
func TestBuildResultSeesLaterAdditions(t *testing.T) {
	tests := []struct {
		name string
		spec string
	}{
		{
			name: "filled",
			spec: `openapi: 3.1.0
info:
  title: Pets
  version: 1.0.0
components:
  schemas:
    Pet:
      type: object
`,
		},
		{
			name: "written empty",
			spec: `openapi: 3.1.0
info:
  title: Pets
  version: 1.0.0
components:
  schemas: {}
`,
		},
		{
			name: "OAS 2.0 filled",
			spec: `swagger: '2.0'
info:
  title: Pets
  version: 1.0.0
paths: {}
definitions:
  Pet:
    type: object
`,
		},
		{
			name: "OAS 2.0 written empty",
			spec: `swagger: '2.0'
info:
  title: Pets
  version: 1.0.0
paths: {}
definitions: {}
`,
		},
	}
	type Owner struct {
		Name string `json:"name"`
	}
	for _, tt := range tests {
		for _, mode := range modes {
			t.Run(tt.name+" "+mode.name, func(t *testing.T) {
				b := fromSpec(t, tt.spec, mode.owned)
				var schemas map[string]*parser.Schema
				if b.version == parser.OASVersion20 {
					built, err := b.BuildOAS2()
					require.NoError(t, err)
					schemas = built.Definitions
				} else {
					built, err := b.BuildOAS3()
					require.NoError(t, err)
					schemas = built.Components.Schemas
				}
				b.RegisterTypeAs("Owner", Owner{})
				assert.Contains(t, schemas, "Owner")
			})
		}
	}
}
