package builder

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/erraggy/oastools/validator"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

// fullOAS3Document returns an OAS 3.2 document with every field of
// parser.OAS3Document and parser.Components set, as the builder writes it back.
func fullOAS3Document() *parser.OAS3Document {
	str := &parser.Schema{Type: "string"}
	return &parser.OAS3Document{
		OpenAPI:    "3.2.0",
		OASVersion: parser.OASVersion320,
		Info:       &parser.Info{Title: "Pets", Version: "1.0.0"},
		Servers:    []*parser.Server{{URL: "https://pets.example.com"}},
		Paths: parser.Paths{
			"/pets": &parser.PathItem{Get: &parser.Operation{OperationID: "listPets"}},
		},
		Webhooks: map[string]*parser.PathItem{
			"petCreated": {Post: &parser.Operation{OperationID: "onPetCreated"}},
		},
		Components: &parser.Components{
			Schemas:         map[string]*parser.Schema{"Pet": {Type: "object"}},
			Responses:       map[string]*parser.Response{"NotFound": {Description: "not found"}},
			Parameters:      map[string]*parser.Parameter{"limit": {Name: "limit", In: "query", Schema: str}},
			Examples:        map[string]*parser.Example{"cat": {Summary: "a cat", Value: "cat"}},
			RequestBodies:   map[string]*parser.RequestBody{"PetBody": {Description: "a pet"}},
			Headers:         map[string]*parser.Header{"X-Rate": {Description: "rate", Schema: str}},
			SecuritySchemes: map[string]*parser.SecurityScheme{"key": {Type: "apiKey", Name: "key", In: "header"}},
			Links:           map[string]*parser.Link{"next": {OperationID: "listPets"}},
			Callbacks: map[string]*parser.Callback{
				"onEvent": {"{$request.query.url}": &parser.PathItem{Post: &parser.Operation{OperationID: "event"}}},
			},
			CallbackRefs: map[string]*parser.Reference{"shared": {Ref: "#/components/callbacks/onEvent"}},
			PathItems:    map[string]*parser.PathItem{"item": {Summary: "an item"}},
			MediaTypes:   map[string]*parser.MediaType{"json": {Schema: str}},
			Extra:        map[string]any{"x-components": "c"},
		},
		Security:          []parser.SecurityRequirement{{"key": {}}},
		Tags:              []*parser.Tag{{Name: "pets"}},
		ExternalDocs:      &parser.ExternalDocs{URL: "https://docs.example.com"},
		JSONSchemaDialect: "https://spec.openapis.org/oas/3.1/dialect/base",
		Self:              "https://pets.example.com/openapi.yaml",
		Extra:             map[string]any{"x-top": "t"},
	}
}

// fullOAS2Document returns an OAS 2.0 document with every field of
// parser.OAS2Document set, as the builder writes it back.
func fullOAS2Document() *parser.OAS2Document {
	return &parser.OAS2Document{
		Swagger:    "2.0",
		OASVersion: parser.OASVersion20,
		Info:       &parser.Info{Title: "Pets", Version: "1.0.0"},
		Host:       "pets.example.com",
		BasePath:   "/v1",
		Schemes:    []string{"https"},
		Consumes:   []string{"application/json"},
		Produces:   []string{"application/xml"},
		Paths: parser.Paths{
			"/pets": &parser.PathItem{Get: &parser.Operation{OperationID: "listPets"}},
		},
		Definitions:         map[string]*parser.Schema{"Pet": {Type: "object"}},
		Parameters:          map[string]*parser.Parameter{"limit": {Name: "limit", In: "query", Type: "integer"}},
		Responses:           map[string]*parser.Response{"NotFound": {Description: "not found"}},
		SecurityDefinitions: map[string]*parser.SecurityScheme{"key": {Type: "apiKey", Name: "key", In: "header"}},
		Security:            []parser.SecurityRequirement{{"key": {}}},
		Tags:                []*parser.Tag{{Name: "pets"}},
		ExternalDocs:        &parser.ExternalDocs{URL: "https://docs.example.com"},
		Extra:               map[string]any{"x-top": "t"},
	}
}

// zeroFields returns "Struct.Field" for each exported field of the struct v
// points to that holds its zero value.
func zeroFields(v any) []string {
	val := reflect.ValueOf(v).Elem()
	var zero []string
	for i := range val.NumField() {
		field := val.Type().Field(i)
		if field.IsExported() && val.Field(i).IsZero() {
			zero = append(zero, val.Type().Name()+"."+field.Name)
		}
	}
	return zero
}

// TestFromDocumentFixturesSetEveryField fails when parser gains a document
// field the fixtures leave empty, so the round trips below cover it too.
func TestFromDocumentFixturesSetEveryField(t *testing.T) {
	oas3 := fullOAS3Document()
	assert.Empty(t, zeroFields(oas3), "set these in fullOAS3Document")
	assert.Empty(t, zeroFields(oas3.Components), "set these in fullOAS3Document")
	assert.Empty(t, zeroFields(fullOAS2Document()), "set these in fullOAS2Document")
}

func TestFromDocumentRoundTrip(t *testing.T) {
	for _, version := range []parser.OASVersion{
		parser.OASVersion300, parser.OASVersion303, parser.OASVersion304,
		parser.OASVersion310, parser.OASVersion311, parser.OASVersion312,
		parser.OASVersion320, parser.OASVersion321,
	} {
		t.Run("OAS "+version.String(), func(t *testing.T) {
			fixture := func() *parser.OAS3Document {
				doc := fullOAS3Document()
				doc.OpenAPI, doc.OASVersion = version.String(), version
				return doc
			}
			built, err := FromDocument(fixture()).BuildOAS3()
			require.NoError(t, err)
			assert.Equal(t, fixture(), built)
		})
	}

	t.Run("OAS 2.0", func(t *testing.T) {
		built, err := FromOAS2Document(fullOAS2Document()).BuildOAS2()
		require.NoError(t, err)
		assert.Equal(t, fullOAS2Document(), built)
	})
}

func TestFromDocumentWritersAgreeWithTheParser(t *testing.T) {
	t.Run("OAS 3.2", func(t *testing.T) {
		b := FromDocument(fullOAS3Document())
		got, err := b.MarshalJSON()
		require.NoError(t, err)
		want, err := json.Marshal(fullOAS3Document())
		require.NoError(t, err)
		assert.JSONEq(t, string(want), string(got))

		result, err := b.BuildResult()
		require.NoError(t, err)
		assert.Equal(t, fullOAS3Document(), result.Document)
	})

	t.Run("OAS 2.0", func(t *testing.T) {
		b := FromOAS2Document(fullOAS2Document())
		got, err := b.MarshalJSON()
		require.NoError(t, err)
		want, err := json.Marshal(fullOAS2Document())
		require.NoError(t, err)
		assert.JSONEq(t, string(want), string(got))

		result, err := b.BuildResult()
		require.NoError(t, err)
		assert.Equal(t, fullOAS2Document(), result.Document)
		assert.Equal(t, "2.0", result.Version, "as the parser reports a swagger 2.0 document")
	})
}

// TestFromDocumentWritesRequiredPaths holds a given document with no paths
// to the versions that require the field.
func TestFromDocumentWritesRequiredPaths(t *testing.T) {
	info := &parser.Info{Title: "t", Version: "1"}

	t.Run("OAS 3.0", func(t *testing.T) {
		built, err := FromDocument(&parser.OAS3Document{OpenAPI: "3.0.3", Info: info}).BuildOAS3()
		require.NoError(t, err)
		assert.NotNil(t, built.Paths)
		assert.Empty(t, built.Paths)
	})

	t.Run("OAS 2.0", func(t *testing.T) {
		built, err := FromOAS2Document(&parser.OAS2Document{Swagger: "2.0", Info: info}).BuildOAS2()
		require.NoError(t, err)
		assert.NotNil(t, built.Paths)
		assert.Empty(t, built.Paths)
	})
}

// withOneField returns a copy of minimal (a pointer to a struct) with field i
// set to its value in full.
func withOneField[T any](minimal, full *T, i int) *T {
	out := *minimal
	reflect.ValueOf(&out).Elem().Field(i).Set(reflect.ValueOf(full).Elem().Field(i))
	return &out
}

// TestFromDocumentCarriesEachFieldAlone builds documents that set one field
// each, so a field the build fills from elsewhere cannot pass by matching the
// rest of the fixture.
func TestFromDocumentCarriesEachFieldAlone(t *testing.T) {
	info := &parser.Info{Title: "Pets", Version: "1.0.0"}

	t.Run("OAS3Document", func(t *testing.T) {
		minimal := &parser.OAS3Document{OpenAPI: "3.2.0", OASVersion: parser.OASVersion320, Info: info}
		full := fullOAS3Document()
		for i := range reflect.TypeFor[parser.OAS3Document]().NumField() {
			field := reflect.TypeFor[parser.OAS3Document]().Field(i)
			if !field.IsExported() {
				continue
			}
			t.Run(field.Name, func(t *testing.T) {
				doc := withOneField(minimal, full, i)
				built, err := FromDocument(doc).BuildOAS3()
				require.NoError(t, err)
				assert.Equal(t, doc, built)
			})
		}
	})

	t.Run("Components", func(t *testing.T) {
		full := fullOAS3Document().Components
		for i := range reflect.TypeFor[parser.Components]().NumField() {
			field := reflect.TypeFor[parser.Components]().Field(i)
			if !field.IsExported() {
				continue
			}
			t.Run(field.Name, func(t *testing.T) {
				doc := &parser.OAS3Document{
					OpenAPI:    "3.2.0",
					OASVersion: parser.OASVersion320,
					Info:       info,
					Components: withOneField(&parser.Components{}, full, i),
				}
				built, err := FromDocument(doc).BuildOAS3()
				require.NoError(t, err)
				assert.Equal(t, doc, built)
			})
		}
	})

	t.Run("OAS2Document", func(t *testing.T) {
		minimal := &parser.OAS2Document{Swagger: "2.0", OASVersion: parser.OASVersion20, Info: info, Paths: parser.Paths{}}
		full := fullOAS2Document()
		for i := range reflect.TypeFor[parser.OAS2Document]().NumField() {
			field := reflect.TypeFor[parser.OAS2Document]().Field(i)
			if !field.IsExported() {
				continue
			}
			t.Run(field.Name, func(t *testing.T) {
				doc := withOneField(minimal, full, i)
				built, err := FromOAS2Document(doc).BuildOAS2()
				require.NoError(t, err)
				assert.Equal(t, doc, built)
			})
		}
	})
}

// normalizedYAML parses data and writes the document back as YAML.
func normalizedYAML(t *testing.T, data []byte) string {
	t.Helper()
	result, err := parser.New().ParseBytes(data)
	require.NoError(t, err)
	require.Empty(t, result.Errors)
	out, err := yaml.Marshal(result.Document)
	require.NoError(t, err)
	return string(out)
}

func TestFromDocumentRoundTripsParsedYAML(t *testing.T) {
	tests := []struct {
		name string
		spec string
	}{
		{
			name: "OAS 3.2",
			spec: `openapi: 3.2.0
$self: https://pets.example.com/openapi.yaml
jsonSchemaDialect: https://spec.openapis.org/oas/3.1/dialect/base
x-top: t
info:
  title: Pets
  version: 1.0.0
servers:
  - url: https://pets.example.com
security:
  - key: []
tags:
  - name: pets
externalDocs:
  url: https://docs.example.com
paths:
  /pets:
    get:
      operationId: listPets
      responses:
        "200":
          description: ok
webhooks:
  petCreated:
    post:
      operationId: onPetCreated
      responses:
        "200":
          description: ok
components:
  x-components: c
  schemas:
    Pet:
      type: object
  responses:
    NotFound:
      description: not found
  parameters:
    limit:
      name: limit
      in: query
      schema:
        type: integer
  examples:
    cat:
      summary: a cat
      value: cat
  requestBodies:
    PetBody:
      description: a pet
      content:
        application/json:
          schema:
            $ref: '#/components/schemas/Pet'
  headers:
    X-Rate:
      description: rate
      schema:
        type: integer
  securitySchemes:
    key:
      type: apiKey
      name: key
      in: header
  links:
    next:
      operationId: listPets
  callbacks:
    onEvent:
      '{$request.query.url}':
        post:
          operationId: event
          responses:
            "200":
              description: ok
    shared:
      $ref: '#/components/callbacks/onEvent'
  pathItems:
    item:
      summary: an item
  mediaTypes:
    json:
      schema:
        type: string
`,
		},
		{
			name: "OAS 2.0",
			spec: `swagger: "2.0"
x-top: t
info:
  title: Pets
  version: 1.0.0
host: pets.example.com
basePath: /v1
schemes:
  - https
consumes:
  - application/json
produces:
  - application/xml
security:
  - key: []
tags:
  - name: pets
externalDocs:
  url: https://docs.example.com
paths:
  /pets:
    get:
      operationId: listPets
      responses:
        "200":
          description: ok
definitions:
  Pet:
    type: object
parameters:
  limit:
    name: limit
    in: query
    type: integer
responses:
  NotFound:
    description: not found
securityDefinitions:
  key:
    type: apiKey
    name: key
    in: header
`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := parser.New().ParseBytes([]byte(tt.spec))
			require.NoError(t, err)
			require.Empty(t, result.Errors)

			var b *Builder
			if doc, ok := result.OAS3Document(); ok {
				b = FromDocument(doc)
			} else {
				doc, ok := result.OAS2Document()
				require.True(t, ok)
				b = FromOAS2Document(doc)
			}
			out, err := b.MarshalYAML()
			require.NoError(t, err)
			assert.Equal(t, normalizedYAML(t, []byte(tt.spec)), normalizedYAML(t, out))
		})
	}
}

// parserText parses spec and writes it back as the builder's writers do, as
// YAML and as indented JSON.
func parserText(t *testing.T, spec string) (asYAML, asJSON string) {
	t.Helper()
	result, err := parser.New().ParseBytes([]byte(spec))
	require.NoError(t, err)
	y, err := yaml.Marshal(result.Document)
	require.NoError(t, err)
	j, err := json.MarshalIndent(result.Document, "", "  ")
	require.NoError(t, err)
	return string(y), string(j)
}

// builtFrom parses spec and builds it again through FromDocument or
// FromOAS2Document, returning the built document and its YAML and JSON.
func builtFrom(t *testing.T, spec string) (doc any, asYAML, asJSON string) {
	t.Helper()
	result, err := parser.New().ParseBytes([]byte(spec))
	require.NoError(t, err)
	require.Empty(t, result.Errors)
	var b *Builder
	if oas3, ok := result.OAS3Document(); ok {
		b = FromDocument(oas3)
		doc, err = b.BuildOAS3()
	} else {
		oas2, ok := result.OAS2Document()
		require.True(t, ok)
		b = FromOAS2Document(oas2)
		doc, err = b.BuildOAS2()
	}
	require.NoError(t, err)
	y, err := b.MarshalYAML()
	require.NoError(t, err)
	j, err := b.MarshalJSON()
	require.NoError(t, err)
	return doc, string(y), string(j)
}

// TestFromDocumentKeepsWrittenEmpties holds the builder to the parser's rule
// that a non-nil empty value was written and a nil one was not.
func TestFromDocumentKeepsWrittenEmpties(t *testing.T) {
	tests := []struct {
		name  string
		spec  string
		check func(t *testing.T, doc any, asYAML, asJSON string)
	}{
		{
			name: "paths: {} at 3.1",
			spec: `openapi: 3.1.0
info:
  title: t
  version: "1"
paths: {}
`,
			check: func(t *testing.T, doc any, asYAML, asJSON string) {
				paths := doc.(*parser.OAS3Document).Paths
				assert.NotNil(t, paths)
				assert.Empty(t, paths)
				wantYAML, wantJSON := parserText(t, `openapi: 3.1.0
info:
  title: t
  version: "1"
paths: {}
`)
				assert.Contains(t, wantYAML, "paths:", "the parser writes paths: {}")
				assert.Equal(t, wantYAML, asYAML)
				assert.Equal(t, wantJSON, asJSON)
			},
		},
		{
			name: "no paths at 3.1",
			spec: `openapi: 3.1.0
info:
  title: t
  version: "1"
components:
  schemas:
    Pet:
      type: object
`,
			check: func(t *testing.T, doc any, asYAML, asJSON string) {
				assert.Nil(t, doc.(*parser.OAS3Document).Paths)
				assert.NotContains(t, asYAML, "paths")
				assert.NotContains(t, asJSON, "paths")
			},
		},
		{
			name: "components: {}",
			spec: `openapi: 3.1.0
info:
  title: t
  version: "1"
components: {}
`,
			check: func(t *testing.T, doc any, _, _ string) {
				assert.Equal(t, &parser.Components{}, doc.(*parser.OAS3Document).Components)
			},
		},
		{
			name: "components: {schemas: {}}",
			spec: `openapi: 3.1.0
info:
  title: t
  version: "1"
components:
  schemas: {}
`,
			check: func(t *testing.T, doc any, _, _ string) {
				components := doc.(*parser.OAS3Document).Components
				require.NotNil(t, components)
				assert.NotNil(t, components.Schemas)
				assert.Empty(t, components.Schemas)
			},
		},
		{
			name: "security: [] at the root",
			spec: `openapi: 3.1.0
info:
  title: t
  version: "1"
paths: {}
security: []
`,
			check: func(t *testing.T, doc any, _, _ string) {
				security := doc.(*parser.OAS3Document).Security
				assert.NotNil(t, security)
				assert.Empty(t, security)
			},
		},
		{
			name: "webhooks: {}",
			spec: `openapi: 3.1.0
info:
  title: t
  version: "1"
webhooks: {}
`,
			check: func(t *testing.T, doc any, asYAML, asJSON string) {
				webhooks := doc.(*parser.OAS3Document).Webhooks
				assert.NotNil(t, webhooks)
				assert.Empty(t, webhooks)
				wantYAML, wantJSON := parserText(t, `openapi: 3.1.0
info:
  title: t
  version: "1"
webhooks: {}
`)
				assert.Contains(t, wantYAML, "webhooks: {}", "the parser writes webhooks: {}")
				assert.Equal(t, wantYAML, asYAML)
				assert.Equal(t, wantJSON, asJSON)
				// With no paths or components, 3.1 accepts the document only
				// because it holds webhooks.
				for _, out := range []string{asYAML, asJSON} {
					reparsed, err := parser.New().ParseBytes([]byte(out))
					require.NoError(t, err)
					assert.Empty(t, reparsed.Errors)
				}
			},
		},
		{
			name: "consumes: [] and produces: [] in OAS 2.0",
			spec: `swagger: "2.0"
info:
  title: t
  version: "1"
consumes: []
produces: []
paths: {}
`,
			check: func(t *testing.T, doc any, asYAML, asJSON string) {
				oas2 := doc.(*parser.OAS2Document)
				assert.NotNil(t, oas2.Consumes)
				assert.Empty(t, oas2.Consumes)
				assert.NotNil(t, oas2.Produces)
				assert.Empty(t, oas2.Produces)
				// The text is what the parser itself writes for the document.
				wantYAML, wantJSON := parserText(t, `swagger: "2.0"
info:
  title: t
  version: "1"
consumes: []
produces: []
paths: {}
`)
				assert.Equal(t, wantYAML, asYAML)
				assert.Equal(t, wantJSON, asJSON)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc, asYAML, asJSON := builtFrom(t, tt.spec)
			tt.check(t, doc, asYAML, asJSON)
		})
	}

	t.Run("New at 3.1 with no operations leaves paths out", func(t *testing.T) {
		built, err := New(parser.OASVersion310).SetTitle("t").SetVersion("1").BuildOAS3()
		require.NoError(t, err)
		assert.Nil(t, built.Paths)
	})
}

func TestFromDocumentChecksWebhookOperationIDs(t *testing.T) {
	ok := WithResponse(http.StatusOK, struct{}{})

	t.Run("an id the builder adds again", func(t *testing.T) {
		b := FromDocument(&parser.OAS3Document{
			OpenAPI:  "3.2.0",
			Info:     &parser.Info{Title: "t", Version: "1"},
			Webhooks: map[string]*parser.PathItem{"created": {Post: &parser.Operation{OperationID: "x"}}},
		})
		b.AddOperation(http.MethodGet, "/b", WithOperationID("x"), ok)
		assert.Equal(t, []string{"POST created: x first at GET /b"}, duplicateOperationIDs(t, b))
	})

	t.Run("an id the document already repeats", func(t *testing.T) {
		b := FromDocument(&parser.OAS3Document{
			OpenAPI:  "3.2.0",
			Info:     &parser.Info{Title: "t", Version: "1"},
			Paths:    parser.Paths{"/a": &parser.PathItem{Get: &parser.Operation{OperationID: "x"}}},
			Webhooks: map[string]*parser.PathItem{"created": {Post: &parser.Operation{OperationID: "x"}}},
		})
		assert.Equal(t, []string{"POST created: x first at GET /a"}, duplicateOperationIDs(t, b))
	})
}

// TestFromDocumentBuildsAResolvedPathItemReference builds documents parsed with
// their references resolved, where a path or webhook holds a copy of the
// component path item it references.
func TestFromDocumentBuildsAResolvedPathItemReference(t *testing.T) {
	tests := []struct {
		name      string
		spec      string
		path      string
		webhook   string
		pathItems []string
	}{
		{
			name: "a path referencing a component path item",
			spec: `openapi: 3.1.0
info:
  title: t
  version: "1"
paths:
  /pets:
    $ref: '#/components/pathItems/Pets'
components:
  pathItems:
    Pets:
      get:
        operationId: listPets
        responses:
          "200":
            description: ok
`,
			path:      "/pets",
			pathItems: []string{"Pets"},
		},
		{
			name: "an operation with a recursive response schema",
			spec: `openapi: 3.1.0
info:
  title: t
  version: "1"
paths:
  /pets:
    $ref: '#/components/pathItems/Pets'
components:
  schemas:
    Node:
      type: object
      properties:
        next:
          $ref: '#/components/schemas/Node'
  pathItems:
    Pets:
      get:
        operationId: listPets
        responses:
          "200":
            description: ok
            content:
              application/json:
                schema:
                  $ref: '#/components/schemas/Node'
`,
			path:      "/pets",
			pathItems: []string{"Pets"},
		},
		{
			name: "a chain of component path items",
			spec: `openapi: 3.1.0
info:
  title: t
  version: "1"
paths:
  /pets:
    $ref: '#/components/pathItems/A'
components:
  pathItems:
    A:
      $ref: '#/components/pathItems/B'
    B:
      get:
        operationId: listPets
        responses:
          "200":
            description: ok
`,
			path:      "/pets",
			pathItems: []string{"A", "B"},
		},
		{
			name: "a webhook referencing a component path item",
			spec: `openapi: 3.1.0
info:
  title: t
  version: "1"
webhooks:
  petAdded:
    $ref: '#/components/pathItems/PetAdded'
components:
  pathItems:
    PetAdded:
      post:
        operationId: petAdded
        responses:
          "200":
            description: ok
`,
			webhook:   "petAdded",
			pathItems: []string{"PetAdded"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := parser.ParseWithOptions(parser.WithBytes([]byte(tt.spec)), parser.WithResolveRefs(true))
			require.NoError(t, err)
			require.Empty(t, result.Errors)
			doc, ok := result.Document.(*parser.OAS3Document)
			require.True(t, ok)

			built, err := FromDocument(doc).BuildOAS3()
			require.NoError(t, err)
			if tt.path != "" {
				assert.NotNil(t, built.Paths[tt.path])
			}
			if tt.webhook != "" {
				assert.NotNil(t, built.Webhooks[tt.webhook])
			}
			require.NotNil(t, built.Components)
			for _, name := range tt.pathItems {
				assert.Contains(t, built.Components.PathItems, name)
			}
		})
	}
}

// TestFromDocumentCountsAResolvedPathItemOnce builds a
// document, parsed with its references resolved, where /a and /b repeat an
// operationId and /pets references a component path item: only the repeat is
// reported, and the component's operation is not counted a second time.
func TestFromDocumentCountsAResolvedPathItemOnce(t *testing.T) {
	spec := `openapi: 3.1.0
info:
  title: t
  version: "1"
paths:
  /a:
    get:
      operationId: dup
      responses:
        "200":
          description: ok
  /b:
    get:
      operationId: dup
      responses:
        "200":
          description: ok
  /pets:
    $ref: '#/components/pathItems/Pets'
components:
  pathItems:
    Pets:
      get:
        operationId: listPets
        responses:
          "200":
            description: ok
`
	result, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)), parser.WithResolveRefs(true))
	require.NoError(t, err)
	doc, ok := result.Document.(*parser.OAS3Document)
	require.True(t, ok)

	assert.Equal(t, []string{"GET /b: dup first at GET /a"}, duplicateOperationIDs(t, FromDocument(doc)))
}

func TestFromDocumentAddsBuilderStateToTheDocument(t *testing.T) {
	ok := WithResponse(http.StatusOK, struct{}{})
	type Owner struct {
		Name string `json:"name"`
	}

	t.Run("OAS 3", func(t *testing.T) {
		given := fullOAS3Document()
		b := FromDocument(given)
		b.AddOperation(http.MethodPost, "/owners", WithOperationID("addOwner"), ok)
		b.AddWebhook("ownerAdded", http.MethodPost, WithOperationID("onOwnerAdded"), ok)
		b.RegisterTypeAs("Owner", Owner{})
		b.AddAPIKeySecurityScheme("token", "query", "token", "")
		b.AddParameter("offset", "query", "offset", 0)
		b.AddResponse("Gone", "gone", "")
		built, err := b.BuildOAS3()
		require.NoError(t, err)

		assert.Contains(t, built.Components.Parameters, "limit")
		assert.Contains(t, built.Components.Parameters, "offset")
		assert.Contains(t, built.Components.Responses, "NotFound")
		assert.Contains(t, built.Components.Responses, "Gone")

		assert.Contains(t, built.Paths, "/pets")
		assert.Contains(t, built.Paths, "/owners")
		assert.Contains(t, built.Webhooks, "petCreated")
		assert.Contains(t, built.Webhooks, "ownerAdded")
		assert.Contains(t, built.Components.Schemas, "Pet")
		assert.Contains(t, built.Components.Schemas, "Owner")
		assert.Contains(t, built.Components.SecuritySchemes, "key")
		assert.Contains(t, built.Components.SecuritySchemes, "token")
		assert.Equal(t, given.Components.Headers, built.Components.Headers)
		assert.Equal(t, given.Self, built.Self)

		built.Webhooks["petCreated"].Post.OperationID = "changed"
		built.Extra["x-top"] = "changed"
		built.Components.Extra["x-components"] = "changed"
		built.Components.Headers["X-Rate"].Description = "changed"
		built.Components.CallbackRefs["shared"].Ref = "changed"
		assert.Equal(t, fullOAS3Document(), given)
	})

	t.Run("OAS 2", func(t *testing.T) {
		given := fullOAS2Document()
		b := FromOAS2Document(given)
		b.AddOperation(http.MethodPost, "/owners", WithOperationID("addOwner"), ok)
		b.RegisterTypeAs("Owner", Owner{})
		b.AddAPIKeySecurityScheme("token", "query", "token", "")
		b.AddParameter("offset", "query", "offset", 0)
		b.AddResponse("Gone", "gone", "")
		built, err := b.BuildOAS2()
		require.NoError(t, err)

		assert.Contains(t, built.Parameters, "limit")
		assert.Contains(t, built.Parameters, "offset")
		assert.Contains(t, built.Responses, "NotFound")
		assert.Contains(t, built.Responses, "Gone")

		assert.Contains(t, built.Paths, "/pets")
		assert.Contains(t, built.Paths, "/owners")
		assert.Contains(t, built.Definitions, "Pet")
		assert.Contains(t, built.Definitions, "Owner")
		assert.Contains(t, built.SecurityDefinitions, "key")
		assert.Contains(t, built.SecurityDefinitions, "token")
		assert.Equal(t, given.Host, built.Host)

		built.Extra["x-top"] = "changed"
		built.Schemes[0] = "changed"
		built.Consumes[0] = "changed"
		assert.Equal(t, fullOAS2Document(), given)
	})
}

func TestFromDocumentBuildsTwiceAlike(t *testing.T) {
	t.Run("OAS 3", func(t *testing.T) {
		b := FromDocument(fullOAS3Document())
		first, err := b.BuildOAS3()
		require.NoError(t, err)
		first.Self = "changed"
		first.Extra = nil
		first.Components.Headers = nil
		first.Components.Schemas = nil
		first.Components.Extra = nil
		first.Components.CallbackRefs = nil

		second, err := b.BuildOAS3()
		require.NoError(t, err)
		assert.Equal(t, fullOAS3Document(), second)
	})

	for _, openAPI := range []string{"3.1", "3.0.5"} {
		t.Run("openapi "+openAPI, func(t *testing.T) {
			for _, mode := range modes {
				given := &parser.OAS3Document{OpenAPI: openAPI, Info: &parser.Info{Title: "Pets", Version: "1.0.0"}}
				b := FromDocument(given, WithOwnedDocument(mode.owned))
				first, err := b.BuildOAS3()
				require.NoError(t, err)
				second, err := b.BuildOAS3()
				require.NoError(t, err)
				assert.Equal(t, openAPI, first.OpenAPI, mode.name)
				assert.Equal(t, openAPI, second.OpenAPI, mode.name)
			}
		})
	}

	t.Run("OAS 2", func(t *testing.T) {
		b := FromOAS2Document(fullOAS2Document())
		first, err := b.BuildOAS2()
		require.NoError(t, err)
		first.Host = "changed"
		first.Extra = nil
		first.Definitions = nil
		first.Consumes = nil

		second, err := b.BuildOAS2()
		require.NoError(t, err)
		assert.Equal(t, fullOAS2Document(), second)
	})
}

// TestFromDocumentDeduplicationReadsTheWholeDocument holds two equal schemas
// apart when a schema the builder does not manage references both.
func TestFromDocumentDeduplicationReadsTheWholeDocument(t *testing.T) {
	address := func() *parser.Schema {
		return &parser.Schema{Type: "object", Properties: map[string]*parser.Schema{"city": {Type: "string"}}}
	}
	b := FromDocument(&parser.OAS3Document{
		OpenAPI: "3.2.0",
		Info:    &parser.Info{Title: "t", Version: "1"},
		Components: &parser.Components{
			Schemas: map[string]*parser.Schema{"Origin": address(), "Destination": address()},
			Headers: map[string]*parser.Header{"X-Route": {Schema: &parser.Schema{
				Type: "object",
				Properties: map[string]*parser.Schema{
					"from": {Ref: "#/components/schemas/Origin"},
					"to":   {Ref: "#/components/schemas/Destination"},
				},
			}}},
		},
	})
	built, err := b.DeduplicateSchemas().BuildOAS3()
	require.NoError(t, err)
	assert.Contains(t, built.Components.Schemas, "Origin")
	assert.Contains(t, built.Components.Schemas, "Destination")
}

// validatorDuplicateOperationIDs returns the path of each duplicate operationId
// error the validator reports for doc.
func validatorDuplicateOperationIDs(t *testing.T, doc *parser.OAS3Document) []string {
	t.Helper()
	result, err := validator.ValidateWithOptions(validator.WithParsed(parser.ParseResult{
		Version: doc.OpenAPI, OASVersion: doc.OASVersion, Document: doc,
	}))
	require.NoError(t, err)
	var found []string
	for _, e := range result.Errors {
		if strings.HasPrefix(e.Message, "Duplicate operationId") {
			found = append(found, e.Path)
		}
	}
	return found
}

// TestFromDocumentOperationIDCheckAgreesWithTheValidator holds the build-time
// duplicate operationId check over paths, webhooks and component path items to
// what the validator reports for the same document.
func TestFromDocumentOperationIDCheckAgreesWithTheValidator(t *testing.T) {
	get := func(id string) *parser.PathItem {
		return &parser.PathItem{Get: &parser.Operation{OperationID: id}}
	}
	info := &parser.Info{Title: "t", Version: "1"}

	tests := []struct {
		name          string
		doc           func() *parser.OAS3Document
		want          []string
		wantValidator []string
	}{
		{
			name: "two paths among many",
			doc: func() *parser.OAS3Document {
				paths := parser.Paths{}
				for _, name := range []string{"/a", "/b", "/c", "/d", "/e", "/f", "/g", "/h", "/i", "/j"} {
					paths[name] = get("id" + name)
				}
				paths["/c"] = get("x")
				paths["/h"] = get("x")
				return &parser.OAS3Document{OpenAPI: "3.2.0", Info: info, Paths: paths}
			},
			want:          []string{"GET /h: x first at GET /c"},
			wantValidator: []string{"paths./h.get"},
		},
		{
			name: "a path and a webhook",
			doc: func() *parser.OAS3Document {
				return &parser.OAS3Document{
					OpenAPI:  "3.2.0",
					Info:     info,
					Paths:    parser.Paths{"/a": get("x")},
					Webhooks: map[string]*parser.PathItem{"hook": {Post: &parser.Operation{OperationID: "x"}}},
				}
			},
			want:          []string{"POST hook: x first at GET /a"},
			wantValidator: []string{"webhooks.hook.post"},
		},
		{
			name: "a path and a component path item",
			doc: func() *parser.OAS3Document {
				return &parser.OAS3Document{
					OpenAPI:    "3.2.0",
					Info:       info,
					Paths:      parser.Paths{"/a": get("x")},
					Components: &parser.Components{PathItems: map[string]*parser.PathItem{"shared": get("x")}},
				}
			},
			want:          []string{"GET shared: x first at GET /a"},
			wantValidator: []string{"components.pathItems.shared.get"},
		},
		{
			name: "two component path items",
			doc: func() *parser.OAS3Document {
				return &parser.OAS3Document{
					OpenAPI:    "3.2.0",
					Info:       info,
					Components: &parser.Components{PathItems: map[string]*parser.PathItem{"b": get("x"), "a": get("x")}},
				}
			},
			want:          []string{"GET b: x first at component path item a (GET)"},
			wantValidator: []string{"components.pathItems.b.get"},
		},
		{
			name: "copies of one component path item, and a path with its id",
			doc: func() *parser.OAS3Document {
				shared := func() *parser.PathItem {
					item := get("x")
					item.Get.ResolvedFrom = "#/components/pathItems/shared"
					return item
				}
				return &parser.OAS3Document{
					OpenAPI:    "3.2.0",
					Info:       info,
					Paths:      parser.Paths{"/a": get("x"), "/b": shared(), "/c": shared()},
					Components: &parser.Components{PathItems: map[string]*parser.PathItem{"shared": get("x")}},
				}
			},
			want:          []string{"GET /b: x first at GET /a"},
			wantValidator: []string{"paths./b.get"},
		},
		{
			name: "an operation added under one method to two copies",
			doc: func() *parser.OAS3Document {
				shared := func() *parser.PathItem {
					item := get("x")
					item.Get.ResolvedFrom = "#/components/pathItems/shared"
					item.Post = &parser.Operation{OperationID: "y"}
					return item
				}
				return &parser.OAS3Document{
					OpenAPI:    "3.2.0",
					Info:       info,
					Paths:      parser.Paths{"/a": shared(), "/b": shared()},
					Components: &parser.Components{PathItems: map[string]*parser.PathItem{"shared": get("x")}},
				}
			},
			want:          []string{"POST /b: y first at POST /a"},
			wantValidator: []string{"paths./b.post"},
		},
		{
			name: "distinct ids everywhere",
			doc: func() *parser.OAS3Document {
				return &parser.OAS3Document{
					OpenAPI:    "3.2.0",
					Info:       info,
					Paths:      parser.Paths{"/a": get("a")},
					Webhooks:   map[string]*parser.PathItem{"hook": {Post: &parser.Operation{OperationID: "b"}}},
					Components: &parser.Components{PathItems: map[string]*parser.PathItem{"shared": get("c")}},
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for range 20 {
				if !assert.Equal(t, tt.want, duplicateOperationIDs(t, FromDocument(tt.doc()))) {
					break
				}
			}
			doc := tt.doc()
			version, parsed := parser.ParseVersion(doc.OpenAPI)
			require.True(t, parsed)
			doc.OASVersion = version
			assert.Equal(t, tt.wantValidator, validatorDuplicateOperationIDs(t, doc))
		})
	}
}

// TestBuildOAS2WritesBuilderState holds the OAS 2.0 build to the builder's
// own top-level fields, whether or not a given document supplies them too.
func TestBuildOAS2WritesBuilderState(t *testing.T) {
	security := []parser.SecurityRequirement{SecurityRequirement("token")}
	docs := &parser.ExternalDocs{URL: "https://other.example.com"}

	t.Run("New", func(t *testing.T) {
		b := New(parser.OASVersion20).SetTitle("t").SetVersion("1")
		b.AddTag("owners")
		b.SetSecurity(security...)
		b.SetExternalDocs(docs)
		built, err := b.BuildOAS2()
		require.NoError(t, err)
		assert.Equal(t, parser.OASVersion20, built.OASVersion)
		require.Len(t, built.Tags, 1)
		assert.Equal(t, "owners", built.Tags[0].Name)
		assert.Equal(t, security, built.Security)
		assert.Equal(t, docs, built.ExternalDocs)
	})

	t.Run("FromOAS2Document", func(t *testing.T) {
		b := FromOAS2Document(fullOAS2Document())
		b.AddTag("owners")
		b.SetSecurity(security...)
		b.SetExternalDocs(docs)
		built, err := b.BuildOAS2()
		require.NoError(t, err)
		require.Len(t, built.Tags, 2)
		assert.Equal(t, "pets", built.Tags[0].Name)
		assert.Equal(t, "owners", built.Tags[1].Name)
		assert.Equal(t, security, built.Security)
		assert.Equal(t, docs, built.ExternalDocs)
	})

	t.Run("a given document with no OASVersion", func(t *testing.T) {
		built, err := FromOAS2Document(&parser.OAS2Document{
			Swagger: "2.0",
			Info:    &parser.Info{Title: "t", Version: "1"},
			Paths:   parser.Paths{},
		}).BuildOAS2()
		require.NoError(t, err)
		assert.Equal(t, parser.OASVersion20, built.OASVersion)
	})
}

func TestFromDocumentChoosesTheVersion(t *testing.T) {
	info := &parser.Info{Title: "t", Version: "1"}
	tests := []struct {
		name        string
		doc         *parser.OAS3Document
		wantOpenAPI string
		wantVersion parser.OASVersion
		wantPaths   bool
	}{
		{
			name:        "a later 3.0 patch is written as given",
			doc:         &parser.OAS3Document{OpenAPI: "3.0.5", Info: info},
			wantOpenAPI: "3.0.5",
			wantVersion: parser.OASVersion304,
			wantPaths:   true,
		},
		{
			name:        "no string, OASVersion 3.0.3",
			doc:         &parser.OAS3Document{OASVersion: parser.OASVersion303, Info: info},
			wantOpenAPI: "3.0.3",
			wantVersion: parser.OASVersion303,
			wantPaths:   true,
		},
		{
			name:        "no string and no OASVersion",
			doc:         &parser.OAS3Document{Info: info},
			wantOpenAPI: "3.2.1",
			wantVersion: parser.OASVersion321,
		},
		{
			name:        "a later 3.1 patch is written as given",
			doc:         &parser.OAS3Document{OpenAPI: "3.1.9", Info: info},
			wantOpenAPI: "3.1.9",
			wantVersion: parser.OASVersion312,
		},
		{
			name:        "a 3.1 prerelease is replaced by its release",
			doc:         &parser.OAS3Document{OpenAPI: "3.1.0-rc1", Info: info},
			wantOpenAPI: "3.1.0",
			wantVersion: parser.OASVersion310,
		},
		{
			name:        "a 3.0 prerelease is replaced by its release",
			doc:         &parser.OAS3Document{OpenAPI: "3.0.0-rc2", Info: info},
			wantOpenAPI: "3.0.0",
			wantVersion: parser.OASVersion300,
			wantPaths:   true,
		},
		{
			name:        "an unreadable string is replaced",
			doc:         &parser.OAS3Document{OpenAPI: "invalid", Info: info},
			wantOpenAPI: "3.2.1",
			wantVersion: parser.OASVersion321,
		},
		{
			name:        "an unknown major version is replaced",
			doc:         &parser.OAS3Document{OpenAPI: "4.0.0", Info: info},
			wantOpenAPI: "3.2.1",
			wantVersion: parser.OASVersion321,
		},
		{
			name:        "2.0 in an OAS 3 document builds OAS 3",
			doc:         &parser.OAS3Document{OpenAPI: "2.0", Info: info, Self: "https://example.com/api"},
			wantOpenAPI: "3.2.1",
			wantVersion: parser.OASVersion321,
		},
		{
			name:        "no string, OASVersion 2.0",
			doc:         &parser.OAS3Document{OASVersion: parser.OASVersion20, Info: info},
			wantOpenAPI: "3.2.1",
			wantVersion: parser.OASVersion321,
		},
		{
			name:        "2.0 with a 3.x OASVersion",
			doc:         &parser.OAS3Document{OpenAPI: "2.0", OASVersion: parser.OASVersion303, Info: info},
			wantOpenAPI: "3.0.3",
			wantVersion: parser.OASVersion303,
			wantPaths:   true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			built, err := FromDocument(tt.doc).BuildOAS3()
			require.NoError(t, err)
			assert.Equal(t, tt.wantOpenAPI, built.OpenAPI)
			assert.Equal(t, tt.wantVersion, built.OASVersion)
			assert.Equal(t, tt.wantPaths, built.Paths != nil, "a 3.0 document with no paths gets an empty one")
			assert.Equal(t, tt.doc.Self, built.Self)
		})
	}

	t.Run("as the parser reads a later 3.0 patch", func(t *testing.T) {
		result, err := parser.New().ParseBytes([]byte(`openapi: 3.0.5
info:
  title: t
  version: "1"
paths: {}
`))
		require.NoError(t, err)
		parsed, ok := result.OAS3Document()
		require.True(t, ok)
		built, err := FromDocument(parsed).BuildOAS3()
		require.NoError(t, err)
		assert.Equal(t, parsed.OpenAPI, built.OpenAPI)
		assert.Equal(t, parsed.OASVersion, built.OASVersion)
		assert.Equal(t, result.OASVersion, built.OASVersion)

		built2, err := FromDocument(parsed).BuildResult()
		require.NoError(t, err)
		assert.Equal(t, result.Version, built2.Version)
		assert.Equal(t, result.OASVersion, built2.OASVersion)

		server, err := FromBuilder(FromDocument(parsed), WithoutValidation()).BuildServer()
		require.NoError(t, err)
		assert.Equal(t, result.Version, server.ParseResult.Version)
		assert.Equal(t, result.OASVersion, server.ParseResult.OASVersion)
	})

	t.Run("a prerelease with an added webhook reparses", func(t *testing.T) {
		result, err := parser.New().ParseBytes([]byte(`openapi: 3.1.0-rc1
info:
  title: t
  version: "1"
paths: {}
`))
		require.NoError(t, err)
		parsed, ok := result.OAS3Document()
		require.True(t, ok)
		b := FromDocument(parsed).AddWebhook("hook", http.MethodPost, WithResponse(http.StatusOK, nil))
		asYAML, err := b.MarshalYAML()
		require.NoError(t, err)
		asJSON, err := b.MarshalJSON()
		require.NoError(t, err)
		for _, out := range [][]byte{asYAML, asJSON} {
			reparsed, err := parser.New().ParseBytes(out)
			require.NoError(t, err)
			assert.Empty(t, reparsed.Errors)
			assert.Equal(t, parser.OASVersion310, reparsed.OASVersion)
		}
	})
}

// TestFromDocumentDeduplicationRewritesCarriedReferences holds the rewrite of
// a deduplicated name to the components the builder does not manage.
func TestFromDocumentDeduplicationRewritesCarriedReferences(t *testing.T) {
	address := func() *parser.Schema {
		return &parser.Schema{Type: "object", Properties: map[string]*parser.Schema{"city": {Type: "string"}}}
	}
	ref := func() *parser.Schema { return &parser.Schema{Ref: "#/components/schemas/Origin"} }
	b := FromDocument(&parser.OAS3Document{
		OpenAPI: "3.2.0",
		Info:    &parser.Info{Title: "t", Version: "1"},
		Components: &parser.Components{
			Schemas:    map[string]*parser.Schema{"Origin": address(), "Destination": address()},
			Headers:    map[string]*parser.Header{"X-Origin": {Schema: ref()}},
			MediaTypes: map[string]*parser.MediaType{"origin": {Schema: ref()}},
			PathItems: map[string]*parser.PathItem{"origin": {Get: &parser.Operation{Responses: &parser.Responses{
				Codes: map[string]*parser.Response{"200": {Description: "ok", Content: map[string]*parser.MediaType{
					"application/json": {Schema: ref()},
				}}},
			}}}},
		},
	})
	b.DeduplicateSchemas()
	for range 2 {
		built, err := b.BuildOAS3()
		require.NoError(t, err)
		require.Len(t, built.Components.Schemas, 1)
		var kept string
		for name := range built.Components.Schemas {
			kept = "#/components/schemas/" + name
		}
		assert.Equal(t, kept, built.Components.Headers["X-Origin"].Schema.Ref)
		assert.Equal(t, kept, built.Components.MediaTypes["origin"].Schema.Ref)
		assert.Equal(t, kept, built.Components.PathItems["origin"].Get.Responses.Codes["200"].Content["application/json"].Schema.Ref)
	}
}

// TestDeduplicationHoldsApartSchemasOneTreeReferences covers each place the
// builder holds a tree of its own, so the snapshot deduplication reads cannot
// leave one out.
func TestDeduplicationHoldsApartSchemasOneTreeReferences(t *testing.T) {
	address := func() *parser.Schema {
		return &parser.Schema{Type: "object", Properties: map[string]*parser.Schema{"city": {Type: "string"}}}
	}
	route := func() *parser.Schema {
		return &parser.Schema{Type: "object", Properties: map[string]*parser.Schema{
			"from": {Ref: "#/components/schemas/Origin"},
			"to":   {Ref: "#/components/schemas/Destination"},
		}}
	}
	body := func() *parser.RequestBody {
		return &parser.RequestBody{Content: map[string]*parser.MediaType{"application/json": {Schema: route()}}}
	}
	tests := []struct {
		name string
		doc  func() *parser.OAS3Document
	}{
		{
			name: "a component parameter",
			doc: func() *parser.OAS3Document {
				return &parser.OAS3Document{Components: &parser.Components{
					Parameters: map[string]*parser.Parameter{"route": {Name: "route", In: "query", Schema: route()}},
				}}
			},
		},
		{
			name: "a component response",
			doc: func() *parser.OAS3Document {
				return &parser.OAS3Document{Components: &parser.Components{
					Responses: map[string]*parser.Response{"Route": {Description: "r", Content: map[string]*parser.MediaType{
						"application/json": {Schema: route()},
					}}},
				}}
			},
		},
		{
			name: "a webhook",
			doc: func() *parser.OAS3Document {
				return &parser.OAS3Document{
					Webhooks:   map[string]*parser.PathItem{"routed": {Post: &parser.Operation{RequestBody: body()}}},
					Components: &parser.Components{},
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := tt.doc()
			doc.OpenAPI, doc.Info = "3.2.0", &parser.Info{Title: "t", Version: "1"}
			doc.Components.Schemas = map[string]*parser.Schema{"Origin": address(), "Destination": address()}
			built, err := FromDocument(doc).DeduplicateSchemas().BuildOAS3()
			require.NoError(t, err)
			assert.Contains(t, built.Components.Schemas, "Origin")
			assert.Contains(t, built.Components.Schemas, "Destination")
		})
	}
}

// TestDeduplicationHoldsApartSchemasAnAddedTreeReferences is the same for a
// parameter and a response added through the builder.
func TestDeduplicationHoldsApartSchemasAnAddedTreeReferences(t *testing.T) {
	type Origin struct {
		City string `json:"city"`
	}
	type Destination struct {
		City string `json:"city"`
	}
	tests := []struct {
		name string
		add  func(b *Builder)
	}{
		{
			name: "a component parameter",
			add: func(b *Builder) {
				b.AddParameter("route", "query", "route", "", WithParamSchema(&parser.Schema{
					Type: "object",
					Properties: map[string]*parser.Schema{
						"from": b.RegisterTypeAs("Origin", Origin{}),
						"to":   b.RegisterTypeAs("Destination", Destination{}),
					},
				}))
			},
		},
		{
			name: "a component response",
			add: func(b *Builder) {
				b.AddResponse("Route", "r", "", WithResponseHeader("X-Route", &parser.Header{Schema: &parser.Schema{
					Type: "object",
					Properties: map[string]*parser.Schema{
						"from": b.RegisterTypeAs("Origin", Origin{}),
						"to":   b.RegisterTypeAs("Destination", Destination{}),
					},
				}}))
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := New(parser.OASVersion320).SetTitle("t").SetVersion("1")
			tt.add(b)
			built, err := b.DeduplicateSchemas().BuildOAS3()
			require.NoError(t, err)
			assert.Len(t, built.Components.Schemas, 2, "Origin and Destination")
		})
	}
}

func TestBuildOAS3WritesComponentsHoldingOnlyAResponse(t *testing.T) {
	built, err := New(parser.OASVersion320).SetTitle("t").SetVersion("1").
		AddResponse("Gone", "gone", "").BuildOAS3()
	require.NoError(t, err)
	require.NotNil(t, built.Components)
	assert.Contains(t, built.Components.Responses, "Gone")
}

// refusedWebhooks builds b and returns the errors of the build that name
// the webhook version rule, as their Path.
func refusedWebhooks(t *testing.T, b *Builder) []string {
	t.Helper()
	_, err := b.BuildResult()
	if err == nil {
		return nil
	}
	var all BuilderErrors
	require.ErrorAs(t, err, &all)
	var found []string
	for _, e := range all {
		if e.Component == ComponentWebhook && e.FirstOccurrence == nil {
			found = append(found, e.Path)
		}
	}
	return found
}

func TestBuildRefusesAddedWebhooksBelowOAS31(t *testing.T) {
	ok := WithResponse(http.StatusOK, struct{}{})
	newBuilder := func(version parser.OASVersion) *Builder {
		return New(version).SetTitle("t").SetVersion("1")
	}

	t.Run("one webhook at 3.0.3", func(t *testing.T) {
		b := newBuilder(parser.OASVersion303).AddWebhook("created", http.MethodPost, ok)
		_, err := b.BuildOAS3()
		require.Error(t, err)
		var be *BuilderError
		require.ErrorAs(t, err, &be)
		assert.Equal(t, ComponentWebhook, be.Component)
		assert.Equal(t, "created", be.Path)
		assert.Equal(t, `builder: webhook created: webhooks require OAS version 3.1.0 or later (version is 3.0.3)`, err.Error())
	})

	t.Run("one webhook at 2.0", func(t *testing.T) {
		b := newBuilder(parser.OASVersion20).AddWebhook("created", http.MethodPost, ok)
		_, err := b.BuildOAS2()
		var be *BuilderError
		require.ErrorAs(t, err, &be)
		assert.Equal(t, ComponentWebhook, be.Component)
		assert.Equal(t, "created", be.Path)
		assert.Contains(t, err.Error(), "version is 2.0")
	})

	t.Run("two webhooks are reported in sorted order", func(t *testing.T) {
		b := newBuilder(parser.OASVersion303).
			AddWebhook("updated", http.MethodPost, ok).
			AddWebhook("created", http.MethodPost, ok)
		assert.Equal(t, []string{"created", "updated"}, refusedWebhooks(t, b))
	})

	t.Run("every writer refuses", func(t *testing.T) {
		b := newBuilder(parser.OASVersion303).AddWebhook("created", http.MethodPost, ok)
		_, err := b.MarshalYAML()
		require.Error(t, err)
		_, err = b.MarshalJSON()
		require.Error(t, err)
		require.Error(t, b.WriteFile(t.TempDir()+"/out.yaml"))
		_, err = FromBuilder(b).BuildServer()
		require.Error(t, err)
	})

	t.Run("a second build fails the same way", func(t *testing.T) {
		b := newBuilder(parser.OASVersion303).AddWebhook("created", http.MethodPost, ok)
		assert.Equal(t, []string{"created"}, refusedWebhooks(t, b))
		assert.Equal(t, []string{"created"}, refusedWebhooks(t, b))
	})

	for _, version := range []parser.OASVersion{parser.OASVersion310, parser.OASVersion320} {
		t.Run("builds at "+version.String(), func(t *testing.T) {
			built, err := newBuilder(version).AddWebhook("created", http.MethodPost, ok).BuildOAS3()
			require.NoError(t, err)
			assert.Contains(t, built.Webhooks, "created")
		})
	}

	t.Run("a builder adding no webhook is unaffected", func(t *testing.T) {
		b := newBuilder(parser.OASVersion303)
		b.AddOperation(http.MethodGet, "/a", ok)
		_, err := b.BuildOAS3()
		require.NoError(t, err)
	})

	given := func() *parser.OAS3Document {
		return &parser.OAS3Document{
			OpenAPI:  "3.0.3",
			Info:     &parser.Info{Title: "t", Version: "1"},
			Paths:    parser.Paths{},
			Webhooks: map[string]*parser.PathItem{"given": {Post: &parser.Operation{OperationID: "given"}}},
		}
	}

	t.Run("a 3.0 document's own webhooks are written back", func(t *testing.T) {
		built, err := FromDocument(given()).BuildOAS3()
		require.NoError(t, err)
		assert.Equal(t, given().Webhooks, built.Webhooks)
	})

	t.Run("a webhook added to a 3.0 document is refused alone", func(t *testing.T) {
		b := FromDocument(given()).AddWebhook("added", http.MethodPost, ok)
		assert.Equal(t, []string{"added"}, refusedWebhooks(t, b))
	})

	t.Run("an operation added to a carried webhook is refused", func(t *testing.T) {
		b := FromDocument(given()).AddWebhook("given", http.MethodPut, ok)
		assert.Equal(t, []string{"given"}, refusedWebhooks(t, b))
	})

	t.Run("a carried webhook's operation replaced is refused", func(t *testing.T) {
		b := FromDocument(given()).AddWebhook("given", http.MethodPost, ok)
		assert.Equal(t, []string{"given"}, refusedWebhooks(t, b))
		assert.Equal(t, []string{"given"}, refusedWebhooks(t, b), "a second build fails the same way")
	})
}

// TestFromDocumentKeepsBlankEntries checks that a key written with no value
// is built back with no value, as the parser writes it.
func TestFromDocumentKeepsBlankEntries(t *testing.T) {
	tests := []struct {
		name string
		spec string
	}{
		{
			name: "OAS 3.1",
			spec: `openapi: 3.1.0
info:
  title: t
  version: "1"
components:
  schemas:
    Blank:
webhooks:
  hook:
`,
		},
		{
			name: "OAS 2.0",
			spec: `swagger: "2.0"
info:
  title: t
  version: "1"
paths:
  /p:
definitions:
  Blank:
parameters:
  Param:
`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, asYAML, asJSON := builtFrom(t, tt.spec)
			wantYAML, wantJSON := parserText(t, tt.spec)
			assert.Equal(t, wantYAML, asYAML)
			assert.Equal(t, wantJSON, asJSON)
		})
	}
}
