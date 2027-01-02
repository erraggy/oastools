package validator

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// resolvedDocument is a document with the given paths, webhooks and components,
// each already indented.
func resolvedDocument(sections string) string {
	return "openapi: 3.1.0\ninfo: {title: T, version: \"1.0.0\"}\n" + strings.TrimPrefix(sections, "\n")
}

// operationIDErrors parses spec, which may refer to files in dir, and returns
// each error about an operationId, the parser's included.
func operationIDErrors(t *testing.T, spec, dir string, resolve bool) []string {
	t.Helper()
	parsed, err := parser.ParseWithOptions(
		parser.WithBytes([]byte(spec)),
		parser.WithBaseDir(dir),
		parser.WithResolveRefs(resolve),
	)
	require.NoError(t, err)
	for _, warning := range parsed.Warnings {
		require.NotContains(t, warning, "ref resolution warning")
	}
	return operationIDErrorsOf(t, *parsed)
}

func operationIDErrorsOf(t *testing.T, parsed parser.ParseResult) []string {
	t.Helper()
	result, err := ValidateWithOptions(WithParsed(parsed))
	require.NoError(t, err)
	var found []string
	for _, e := range result.Errors {
		if strings.Contains(e.Message, "uplicate operationId") {
			found = append(found, e.Path+": "+e.Message)
		}
	}
	return found
}

// TestResolvedPathItemIsCountedOnce holds the duplicate operationId check of a
// document parsed with its references resolved, where each use of a path item
// holds a copy of it, to the operations the document writes (#773).
func TestResolvedPathItemIsCountedOnce(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "shared.yaml"), []byte(`
Pets:
  get: {operationId: listPets, responses: {"200": {description: OK}}}
Other:
  get: {operationId: listPets, responses: {"200": {description: OK}}}
`), 0o600))

	const pets = `
components:
  pathItems:
    Pets:
      get: {operationId: listPets, responses: {"200": {description: OK}}}
`
	tests := []struct {
		name string
		spec string
	}{
		{"a path", resolvedDocument(`
paths:
  /pets: {$ref: '#/components/pathItems/Pets'}` + pets)},
		{"two paths and a webhook", resolvedDocument(`
paths:
  /a: {$ref: '#/components/pathItems/Pets'}
  /b: {$ref: '#/components/pathItems/Pets'}
webhooks:
  c: {$ref: '#/components/pathItems/Pets'}
  d: {$ref: '#/components/pathItems/Pets'}` + pets)},
		{"a percent-encoded reference", resolvedDocument(`
paths:
  /a: {$ref: '#/components/pathItems/P%65ts'}
  /b: {$ref: '#%2Fcomponents%2FpathItems%2FPets'}` + pets)},
		{"a chain, entered at each link", resolvedDocument(`
paths:
  /a: {$ref: '#/components/pathItems/A'}
  /b: {$ref: '#/components/pathItems/B'}
  /c: {$ref: '#/components/pathItems/Pets'}` + pets + `    A: {$ref: '#/components/pathItems/B'}
    B: {$ref: '#/components/pathItems/Pets'}
`)},
		{"another path", resolvedDocument(`
paths:
  /a: {$ref: '#/paths/~1b'}
  /b:
    get: {operationId: listPets, responses: {"200": {description: OK}}}
  /c: {$ref: '#/paths/~1a'}
`)},
		{"a schema that refers to itself", resolvedDocument(`
paths:
  /pets: {$ref: '#/components/pathItems/Pets'}
  /cats: {$ref: '#/components/pathItems/Pets'}
components:
  schemas:
    Node:
      type: object
      properties:
        next: {$ref: '#/components/schemas/Node'}
  pathItems:
    Pets:
      get:
        operationId: listPets
        responses:
          "200":
            description: OK
            content:
              application/json:
                schema: {$ref: '#/components/schemas/Node'}
`)},
		{"another file, used twice", resolvedDocument(`
paths:
  /a: {$ref: 'shared.yaml#/Pets'}
  /b: {$ref: '#/components/pathItems/Pets'}
components:
  pathItems:
    Pets: {$ref: 'shared.yaml#/Pets'}
`)},
		{"OAS 2.0", `
swagger: "2.0"
info: {title: T, version: "1.0.0"}
paths:
  /a:
    get: {operationId: listPets, responses: {"200": {description: OK}}}
  /b: {$ref: '#/paths/~1a'}
`},
		{"JSON", `{"openapi": "3.1.0", "info": {"title": "T", "version": "1"},
			"paths": {"/a": {"$ref": "#/components/pathItems/Pets"}, "/b": {"$ref": "#/components/pathItems/Pets"}},
			"components": {"pathItems": {"Pets": {"get": {"operationId": "listPets"}}}}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Empty(t, operationIDErrors(t, tt.spec, dir, false), "as written")
			assert.Empty(t, operationIDErrors(t, tt.spec, dir, true), "resolved")
		})
	}

	// What a resolved document writes twice is still reported, once for each
	// operation after the first. The parser's own check reads paths, and webhooks,
	// by themselves.
	t.Run("a path with the id of a path item used twice", func(t *testing.T) {
		assert.Equal(t, []string{
			"document: oas 3.1.0: duplicate operationId 'listPets' at 'paths./b.get': previously defined at 'paths./a.get' (operationIds must be unique across all operations)",
			"paths./b.get: Duplicate operationId 'listPets' (first seen at paths./a.get)",
		}, operationIDErrors(t, resolvedDocument(`
paths:
  /a:
    get: {operationId: listPets, responses: {"200": {description: OK}}}
  /b: {$ref: '#/components/pathItems/Pets'}
  /c: {$ref: '#/components/pathItems/Pets'}`+pets), dir, true))
	})
	t.Run("two methods of a path item used twice", func(t *testing.T) {
		assert.Equal(t, []string{
			"document: oas 3.1.0: duplicate operationId 'x' at 'paths./a.post': previously defined at 'paths./a.get' (operationIds must be unique across all operations)",
			"paths./a.post: Duplicate operationId 'x' (first seen at paths./a.get)",
		}, operationIDErrors(t, resolvedDocument(`
paths:
  /a: {$ref: '#/components/pathItems/Two'}
  /b: {$ref: '#/components/pathItems/Two'}
components:
  pathItems:
    Two:
      get: {operationId: x, responses: {"200": {description: OK}}}
      post: {operationId: x, responses: {"200": {description: OK}}}
`), dir, true))
	})
	t.Run("a path item and an unused one", func(t *testing.T) {
		assert.Equal(t, []string{
			"components.pathItems.Cats.get: Duplicate operationId 'listPets' (first seen at paths./a.get)",
		}, operationIDErrors(t, resolvedDocument(`
paths:
  /a: {$ref: '#/components/pathItems/Pets'}`+pets+`    Cats:
      get: {operationId: listPets, responses: {"200": {description: OK}}}
`), dir, true))
	})
	t.Run("a webhook with the id of a path item", func(t *testing.T) {
		assert.Equal(t, []string{
			"webhooks.b.post: Duplicate operationId 'listPets' (first seen at paths./a.get)",
		}, operationIDErrors(t, resolvedDocument(`
paths:
  /a: {$ref: '#/components/pathItems/Pets'}
webhooks:
  b:
    post: {operationId: listPets, responses: {"200": {description: OK}}}`+pets), dir, true))
	})
	t.Run("two path items of another file", func(t *testing.T) {
		assert.Equal(t, []string{
			"document: oas 3.1.0: duplicate operationId 'listPets' at 'paths./b.get': previously defined at 'paths./a.get' (operationIds must be unique across all operations)",
			"paths./b.get: Duplicate operationId 'listPets' (first seen at paths./a.get)",
		}, operationIDErrors(t, resolvedDocument(`
paths:
  /a: {$ref: 'shared.yaml#/Pets'}
  /b: {$ref: 'shared.yaml#/Other'}
`), dir, true))
	})
}

// TestResolvedPathItemChangedInGo changes a resolved document, whose copies are
// operations of their own from then on.
func TestResolvedPathItemChangedInGo(t *testing.T) {
	parse := func(t *testing.T) (parser.ParseResult, *parser.OAS3Document) {
		t.Helper()
		parsed, err := parser.ParseWithOptions(parser.WithResolveRefs(true), parser.WithBytes([]byte(resolvedDocument(`
paths:
  /a: {$ref: '#/components/pathItems/Pets'}
  /b: {$ref: '#/components/pathItems/Pets'}
  /c:
    get: {operationId: other, responses: {"200": {description: OK}}}
components:
  pathItems:
    Pets:
      get: {operationId: listPets, responses: {"200": {description: OK}}}
`))))
		require.NoError(t, err)
		doc, ok := parsed.OAS3Document()
		require.True(t, ok)
		return *parsed, doc
	}

	t.Run("a copy given the id of another path", func(t *testing.T) {
		parsed, doc := parse(t)
		doc.Paths["/b"].Get.OperationID = "other"
		assert.Equal(t, []string{"paths./c.get: Duplicate operationId 'other' (first seen at paths./b.get)"},
			operationIDErrorsOf(t, parsed))
	})
	t.Run("one id added under one method to two copies", func(t *testing.T) {
		parsed, doc := parse(t)
		doc.Paths["/a"].Post = &parser.Operation{OperationID: "new"}
		doc.Paths["/b"].Post = &parser.Operation{OperationID: "new"}
		assert.Equal(t, []string{"paths./b.post: Duplicate operationId 'new' (first seen at paths./a.post)"},
			operationIDErrorsOf(t, parsed))
	})
	t.Run("one path item built in Go at two paths", func(t *testing.T) {
		item := &parser.PathItem{Get: &parser.Operation{OperationID: "x"}}
		doc := &parser.OAS3Document{
			OpenAPI: "3.1.0", OASVersion: parser.OASVersion310,
			Info:  &parser.Info{Title: "T", Version: "1"},
			Paths: parser.Paths{"/a": item, "/b": item},
		}
		assert.Equal(t, []string{"paths./b.get: Duplicate operationId 'x' (first seen at paths./a.get)"},
			operationIDErrorsOf(t, parser.ParseResult{Version: "3.1.0", OASVersion: parser.OASVersion310, Document: doc}))
	})
}
