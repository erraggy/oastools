package builder

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fromSpec parses spec and makes a builder from it with FromDocument or
// FromOAS2Document and opts, owning the document when owned is set.
func fromSpec(t *testing.T, spec string, owned bool, opts ...BuilderOption) *Builder {
	t.Helper()
	result, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	require.NoError(t, err)
	require.Empty(t, result.Errors)
	if doc, ok := result.OAS2Document(); ok {
		return FromOAS2Document(doc, append(opts, WithOwnedDocument(owned))...)
	}
	doc, ok := result.OAS3Document()
	require.True(t, ok)
	return FromDocument(doc, append(opts, WithOwnedDocument(owned))...)
}

// modes names the two ways a builder takes its document.
var modes = []struct {
	name  string
	owned bool
}{{"copy", false}, {"owned", true}}

// An operation added at a path the document wrote blank goes into a new Path
// Item, and a blank path the builder did not touch is written back blank.
func TestAddOperationAtABlankPath(t *testing.T) {
	tests := []struct {
		name string
		spec string
	}{
		{
			name: "OAS 3.1",
			spec: `openapi: 3.1.0
info:
  title: Pets
  version: 1.0.0
paths:
  /pets:
  /untouched:
`,
		},
		{
			name: "OAS 2.0",
			spec: `swagger: '2.0'
info:
  title: Pets
  version: 1.0.0
paths:
  /pets:
  /untouched:
`,
		},
	}
	for _, tt := range tests {
		for _, mode := range modes {
			t.Run(tt.name+" "+mode.name, func(t *testing.T) {
				b := fromSpec(t, tt.spec, mode.owned)
				requireBlank(t, b.paths, "/pets")
				b.AddOperation(http.MethodPost, "/pets", WithOperationID("addPet"), WithResponse(http.StatusOK, struct{}{}))

				var paths parser.Paths
				if b.version == parser.OASVersion20 {
					built, err := b.BuildOAS2()
					require.NoError(t, err)
					paths = built.Paths
				} else {
					built, err := b.BuildOAS3()
					require.NoError(t, err)
					paths = built.Paths
				}
				require.NotNil(t, paths["/pets"])
				require.NotNil(t, paths["/pets"].Post)
				assert.Equal(t, "addPet", paths["/pets"].Post.OperationID)
				assert.Contains(t, paths, "/untouched")
				assert.Nil(t, paths["/untouched"])
			})
		}
	}
}

// A webhook added under a name the document wrote blank goes into a new Path
// Item.
func TestAddWebhookAtABlankWebhook(t *testing.T) {
	spec := `openapi: 3.1.0
info:
  title: Pets
  version: 1.0.0
webhooks:
  petAdded:
`
	for _, mode := range modes {
		t.Run(mode.name, func(t *testing.T) {
			b := fromSpec(t, spec, mode.owned)
			requireBlank(t, b.webhooks, "petAdded")
			b.AddWebhook("petAdded", http.MethodPost, WithOperationID("onPetAdded"), WithResponse(http.StatusOK, struct{}{}))
			built, err := b.BuildOAS3()
			require.NoError(t, err)
			require.NotNil(t, built.Webhooks["petAdded"])
			require.NotNil(t, built.Webhooks["petAdded"].Post)
			assert.Equal(t, "onPetAdded", built.Webhooks["petAdded"].Post.OperationID)
		})
	}
}

// A blank webhook the builder did not touch is written back blank, whether the
// builder owns the document or copies it.
func TestBuilderKeepsABlankWebhook(t *testing.T) {
	spec := `openapi: 3.1.0
info:
  title: Pets
  version: 1.0.0
webhooks:
  untouched:
`
	for _, mode := range modes {
		t.Run(mode.name, func(t *testing.T) {
			b := fromSpec(t, spec, mode.owned)
			requireBlank(t, b.webhooks, "untouched")
			b.AddWebhook("petAdded", http.MethodPost, WithOperationID("onPetAdded"), WithResponse(http.StatusOK, struct{}{}))
			built, err := b.BuildOAS3()
			require.NoError(t, err)
			assert.Contains(t, built.Webhooks, "untouched")
			assert.Nil(t, built.Webhooks["untouched"])
		})
	}
}

// requireBlank fails unless m holds key with a nil value, which is how the
// builder holds an entry the document wrote blank in either mode.
func requireBlank[V any](t *testing.T, m map[string]*V, key string) {
	t.Helper()
	require.Contains(t, m, key)
	require.Nil(t, m[key])
}

// A server built from a document with a blank path routes the other paths and
// answers a request for the blank one with a 405: it has no operation.
func TestBuildServerWithABlankPath(t *testing.T) {
	tests := []struct {
		name string
		spec string
	}{
		{
			name: "OAS 3.1",
			spec: `openapi: 3.1.0
info:
  title: Pets
  version: 1.0.0
paths:
  /blank:
  /pets:
    get:
      operationId: listPets
      responses:
        '200':
          description: ok
`,
		},
		{
			name: "OAS 2.0",
			spec: `swagger: '2.0'
info:
  title: Pets
  version: 1.0.0
paths:
  /blank:
  /pets:
    get:
      operationId: listPets
      responses:
        '200':
          description: ok
`,
		},
	}
	for _, tt := range tests {
		for _, mode := range modes {
			t.Run(tt.name+" "+mode.name, func(t *testing.T) {
				b := fromSpec(t, tt.spec, mode.owned)
				requireBlank(t, b.paths, "/blank")
				server := FromBuilder(b)
				server.Handle(http.MethodGet, "/pets", func(_ context.Context, _ *Request) Response {
					return JSON(http.StatusOK, map[string]string{})
				})
				result, err := server.BuildServer()
				require.NoError(t, err)

				for path, want := range map[string]int{"/pets": http.StatusOK, "/blank": http.StatusMethodNotAllowed} {
					rec := httptest.NewRecorder()
					result.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
					assert.Equal(t, want, rec.Code, path)
				}
			})
		}
	}
}

// BlankEmbedder embeds a pointer to itself, so its schema is still being
// generated when the embedded field asks for it.
type BlankEmbedder struct {
	*BlankEmbedder
	Name string `json:"name"`
}

// A type that embeds itself, registered under the name of a schema the
// document wrote blank, is generated from its fields.
func TestRegisterTypeEmbeddingItselfOverABlankSchema(t *testing.T) {
	spec := `openapi: 3.1.0
info:
  title: Pets
  version: 1.0.0
components:
  schemas:
    builder.BlankEmbedder:
`
	for _, mode := range modes {
		t.Run(mode.name, func(t *testing.T) {
			b := fromSpec(t, spec, mode.owned)
			requireBlank(t, b.schemas, "builder.BlankEmbedder")
			ref := b.RegisterType(BlankEmbedder{})
			assert.Equal(t, "#/components/schemas/builder.BlankEmbedder", ref.Ref)
			built, err := b.BuildOAS3()
			require.NoError(t, err)
			require.NotNil(t, built.Components.Schemas["builder.BlankEmbedder"])
			assert.Contains(t, built.Components.Schemas["builder.BlankEmbedder"].Properties, "name")
		})
	}
}

// isNilEntry reports whether entry is a nil pointer or a nil map, which is
// what a blank entry decodes to.
func isNilEntry(entry reflect.Value) bool {
	return (entry.Kind() == reflect.Pointer || entry.Kind() == reflect.Map) && entry.IsNil()
}

// blankEntries returns where v, a document, holds nil in a map or list at its
// top level or in its components, such as "Paths./blank",
// "Components.Schemas.Blank", "Tags[0]" or "Security[0]".
func blankEntries(v any) []string {
	var found []string
	var visit func(value reflect.Value, prefix string)
	visit = func(value reflect.Value, prefix string) {
		for i := range value.NumField() {
			field, name := value.Field(i), prefix+value.Type().Field(i).Name
			switch field.Kind() {
			case reflect.Map:
				for _, key := range field.MapKeys() {
					if entry := field.MapIndex(key); isNilEntry(entry) {
						found = append(found, name+"."+key.String())
					}
				}
			case reflect.Slice:
				for j := range field.Len() {
					if entry := field.Index(j); isNilEntry(entry) {
						found = append(found, name+"["+strconv.Itoa(j)+"]")
					}
				}
			case reflect.Pointer:
				if name == "Components" && !field.IsNil() {
					visit(field.Elem(), "Components.")
				}
			}
		}
	}
	visit(reflect.ValueOf(v).Elem(), "")
	return found
}

// A document with a blank entry in each map and list the builder reads builds,
// deduplicates, writes and serves after the builder adds to each kind of
// entry, and every blank entry the builder holds in a map or list at the top
// level or in components, and did not touch, is written back blank.
func TestBlankEntriesEverywhere(t *testing.T) {
	type Owner struct {
		Name string `json:"name"`
	}
	tests := []struct {
		name string
		spec string
	}{
		{
			name: "OAS 3.1",
			spec: `openapi: 3.1.0
info:
  title: Pets
  version: 1.0.0
tags:
  -
servers:
  -
security:
  -
paths:
  /blank:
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
webhooks:
  hook:
components:
  schemas:
    Blank:
    Pet:
      type: object
    Twin:
      type: object
  responses:
    R:
  parameters:
    P:
  securitySchemes:
    S:
  requestBodies:
    B:
  headers:
    H:
  examples:
    E:
  links:
    L:
  callbacks:
    C:
    D:
      '{$request.query.url}':
  pathItems:
    I:
`,
		},
		{
			name: "OAS 2.0",
			spec: `swagger: '2.0'
info:
  title: Pets
  version: 1.0.0
tags:
  -
security:
  -
paths:
  /blank:
  /pets:
    get:
      operationId: listPets
      responses:
        '200':
          description: ok
          schema:
            $ref: '#/definitions/Pet'
definitions:
  Blank:
  Pet:
    type: object
  Twin:
    type: object
parameters:
  P:
responses:
  R:
securityDefinitions:
  S:
`,
		},
	}
	for _, tt := range tests {
		for _, mode := range modes {
			t.Run(tt.name+" "+mode.name, func(t *testing.T) {
				parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(tt.spec)))
				require.NoError(t, err)
				want := blankEntries(parsed.Document)
				require.NotEmpty(t, want, "the document writes blank entries")
				b := fromSpec(t, tt.spec, mode.owned, WithSemanticDeduplication(true))
				var held []string
				if b.source2 != nil {
					held = blankEntries(b.source2)
				} else {
					held = blankEntries(b.source3)
				}
				assert.ElementsMatch(t, want, held, "the builder holds every blank entry the document wrote")
				b.RegisterTypeAs("Owner", Owner{})
				b.AddParameter("Q", "query", "q", 0)
				b.AddResponse("Gone", "gone", nil)
				b.AddAPIKeySecurityScheme("K", "query", "k", "")
				b.AddTag("owners")
				b.AddOperation(http.MethodGet, "/owners", WithOperationID("listOwners"), WithResponse(http.StatusOK, Owner{}))

				_, err = b.MarshalYAML()
				require.NoError(t, err)
				_, err = b.MarshalJSON()
				require.NoError(t, err)
				_, err = FromBuilder(b).BuildServer()
				require.NoError(t, err)

				var written []string
				if b.version == parser.OASVersion20 {
					built, err := b.BuildOAS2()
					require.NoError(t, err)
					written = blankEntries(built)
				} else {
					built, err := b.BuildOAS3()
					require.NoError(t, err)
					written = blankEntries(built)
				}
				assert.Contains(t, held, "Paths./blank")
				assert.Subset(t, written, held)
			})
		}
	}
}
