package joiner

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/internal/refpositiontest"
	"github.com/erraggy/oastools/parser"
)

// staleRefs returns the names whose old $ref the written document still holds.
// It reads the JSON the document marshals to, so it shares no traversal with
// the rewriter.
func staleRefs(t *testing.T, doc *parser.OAS3Document, names []string) []string {
	t.Helper()
	out, err := json.Marshal(doc)
	require.NoError(t, err)

	var stale []string
	for _, name := range names {
		if strings.Contains(string(out), `"#/components/schemas/`+name+`"`) {
			stale = append(stale, name)
		}
	}
	return stale
}

// A rename reaches a $ref wherever the document holds one. The rewrite does not
// depend on the declared version: a field a version does not define is still
// written back, so a $ref left in it would name another document's schema.
func TestSchemaRewriterReachesEveryPosition(t *testing.T) {
	for _, version := range []parser.OASVersion{parser.OASVersion320, parser.OASVersion312} {
		t.Run(version.String(), func(t *testing.T) {
			doc, names := refpositiontest.Document(func(position string) string { return position })
			doc.OpenAPI, doc.OASVersion = version.String(), version
			require.Equal(t, names, staleRefs(t, doc, names), "the fixture references every name")

			rewriter := NewSchemaRewriter()
			for _, name := range names {
				rewriter.RegisterRename(name, name+"_renamed", version)
			}
			require.NoError(t, rewriter.RewriteDocument(doc))

			assert.Empty(t, staleRefs(t, doc, names))
		})
	}
}

// An additionalOperations entry keyed by a fixed method's name is still part of
// the document, so its $ref is rewritten along with the fixed field's.
func TestSchemaRewriterReachesAnAdditionalOperationNamedLikeAFixedOne(t *testing.T) {
	operation := func() *parser.Operation {
		return &parser.Operation{RequestBody: &parser.RequestBody{Content: map[string]*parser.MediaType{
			"application/json": {Schema: &parser.Schema{Ref: "#/components/schemas/Pet"}},
		}}}
	}
	doc := &parser.OAS3Document{
		OpenAPI:    "3.2.0",
		OASVersion: parser.OASVersion320,
		Paths: parser.Paths{"/pets": {
			Get:                  operation(),
			AdditionalOperations: map[string]*parser.Operation{"get": operation()},
		}},
	}

	rewriter := NewSchemaRewriter()
	rewriter.RegisterRename("Pet", "Pet_right", parser.OASVersion320)
	require.NoError(t, rewriter.RewriteDocument(doc))

	assert.Empty(t, staleRefs(t, doc, []string{"Pet"}))
}

// threeMethods is an OAS 3.2 document whose one path answers with the named
// schema from a fixed method, from query and from a custom method.
func threeMethods(t *testing.T, title, schemaName, property string) parser.ParseResult {
	t.Helper()
	spec := strings.NewReplacer("TITLE", title, "NAME", schemaName, "PROPERTY", property).Replace(`
openapi: 3.2.0
info: {title: TITLE, version: "1"}
paths:
  /TITLE:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {$ref: '#/components/schemas/NAME'}
    query:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {$ref: '#/components/schemas/NAME'}
    additionalOperations:
      PURGE:
        responses:
          "200":
            description: ok
            content:
              application/json:
                schema: {$ref: '#/components/schemas/NAME'}
components:
  schemas:
    NAME:
      type: object
      properties:
        PROPERTY: {type: string}
`)
	res, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	require.NoError(t, err)
	require.Empty(t, res.Errors)
	res.SourcePath = title + ".yaml"
	return *res
}

// methodRefs returns the schema each of a path's three operations answers with.
func methodRefs(t *testing.T, doc *parser.OAS3Document, path string) map[string]string {
	t.Helper()
	item := doc.Paths[path]
	require.NotNil(t, item)
	require.NotNil(t, item.Get)
	require.NotNil(t, item.Query)
	require.NotNil(t, item.AdditionalOperations["PURGE"])

	ref := func(op *parser.Operation) string {
		return op.Responses.Codes["200"].Content["application/json"].Schema.Ref
	}
	return map[string]string{
		"get":   ref(item.Get),
		"query": ref(item.Query),
		"PURGE": ref(item.AdditionalOperations["PURGE"]),
	}
}

func allMethods(ref string) map[string]string {
	return map[string]string{"get": ref, "query": ref, "PURGE": ref}
}

// A schema rename or consolidation follows the schema from every operation of a
// path item, query and custom methods included (#571).
func TestJoinRewritesQueryAndAdditionalOperations(t *testing.T) {
	tests := []struct {
		name  string
		left  parser.ParseResult
		right parser.ParseResult
		opts  []Option
		want  map[string]map[string]string
	}{
		{
			name:  "rename right",
			left:  threeMethods(t, "left", "Thing", "l"),
			right: threeMethods(t, "right", "Thing", "r"),
			opts:  []Option{WithSchemaStrategy(StrategyRenameRight)},
			want: map[string]map[string]string{
				"/left":  allMethods("#/components/schemas/Thing"),
				"/right": allMethods("#/components/schemas/Thing_right"),
			},
		},
		{
			name:  "rename left",
			left:  threeMethods(t, "left", "Thing", "l"),
			right: threeMethods(t, "right", "Thing", "r"),
			opts:  []Option{WithSchemaStrategy(StrategyRenameLeft)},
			want: map[string]map[string]string{
				"/left":  allMethods("#/components/schemas/Thing_left"),
				"/right": allMethods("#/components/schemas/Thing"),
			},
		},
		{
			name:  "semantic deduplication",
			left:  threeMethods(t, "left", "Alpha", "x"),
			right: threeMethods(t, "right", "Beta", "x"),
			opts:  []Option{WithSemanticDeduplication(true), WithEquivalenceMode("deep")},
			want: map[string]map[string]string{
				"/left":  allMethods("#/components/schemas/Alpha"),
				"/right": allMethods("#/components/schemas/Alpha"),
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			leftBefore, rightBefore := snapshot(t, tt.left), snapshot(t, tt.right)

			res, err := JoinWithOptions(append([]Option{WithParsed(tt.left, tt.right)}, tt.opts...)...)
			require.NoError(t, err)

			assert.Equal(t, leftBefore, snapshot(t, tt.left), "the left input was changed")
			assert.Equal(t, rightBefore, snapshot(t, tt.right), "the right input was changed")

			doc := res.Document.(*parser.OAS3Document)
			for path, want := range tt.want {
				got := methodRefs(t, doc, path)
				assert.Equal(t, want, got, path)
				for _, ref := range got {
					assert.Contains(t, doc.Components.Schemas, strings.TrimPrefix(ref, "#/components/schemas/"))
				}
			}
		})
	}
}

// refBesideOperations is an OAS 3.1 document whose path item has a $ref to a
// component path item and an operation of its own, each answering with Thing.
func refBesideOperations(t *testing.T, title, property string) parser.ParseResult {
	t.Helper()
	spec := strings.NewReplacer("TITLE", title, "PROPERTY", property).Replace(`
openapi: 3.1.0
info: {title: TITLE, version: "1"}
paths:
  /TITLE:
    $ref: '#/components/pathItems/TITLEShared'
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {$ref: '#/components/schemas/Thing'}
components:
  pathItems:
    TITLEShared:
      post:
        responses:
          "200":
            description: ok
            content:
              application/json:
                schema: {$ref: '#/components/schemas/Thing'}
  schemas:
    Thing:
      type: object
      properties:
        PROPERTY: {type: string}
`)
	res, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	require.NoError(t, err)
	require.Empty(t, res.Errors)
	res.SourcePath = title + ".yaml"
	return *res
}

// operationRefs returns the schema each operation of a path item answers with.
func operationRefs(item *parser.PathItem, version parser.OASVersion) map[string]string {
	refs := map[string]string{}
	for method, op := range parser.GetOperations(item, version) {
		if op != nil {
			refs[method] = op.Responses.Codes["200"].Content["application/json"].Schema.Ref
		}
	}
	return refs
}

// A path item's $ref does not keep a rename from the operations beside it.
func TestJoinRewritesOperationsBesideAPathItemRef(t *testing.T) {
	left := refBesideOperations(t, "left", "l")
	right := refBesideOperations(t, "right", "r")
	leftBefore, rightBefore := snapshot(t, left), snapshot(t, right)

	res, err := JoinWithOptions(WithParsed(left, right), WithSchemaStrategy(StrategyRenameRight))
	require.NoError(t, err)

	assert.Equal(t, leftBefore, snapshot(t, left), "the left input was changed")
	assert.Equal(t, rightBefore, snapshot(t, right), "the right input was changed")

	doc := res.Document.(*parser.OAS3Document)
	for where, want := range map[string]string{
		"left":  "#/components/schemas/Thing",
		"right": "#/components/schemas/Thing_right",
	} {
		item := doc.Paths["/"+where]
		require.NotNil(t, item)
		require.NotEmpty(t, item.Ref)
		assert.Equal(t, map[string]string{"get": want}, operationRefs(item, doc.OASVersion), where)
		assert.Equal(t, map[string]string{"post": want},
			operationRefs(doc.Components.PathItems[where+"Shared"], doc.OASVersion), where)
	}
}

// OAS 2.0 allows a path item a $ref as well, and its operations follow a
// rename the same way.
func TestSchemaRewriterReachesOperationsBesideAPathItemRefOAS2(t *testing.T) {
	doc := &parser.OAS2Document{
		Swagger:    "2.0",
		OASVersion: parser.OASVersion20,
		Paths: parser.Paths{"/pets": {
			Ref: "./shared.yaml#/paths/~1pets",
			Get: &parser.Operation{Responses: &parser.Responses{Codes: map[string]*parser.Response{
				"200": {Description: "ok", Schema: &parser.Schema{Ref: "#/definitions/Pet"}},
			}}},
		}},
	}

	rewriter := NewSchemaRewriter()
	rewriter.RegisterRename("Pet", "Pet_right", parser.OASVersion20)
	require.NoError(t, rewriter.RewriteDocument(doc))

	assert.Equal(t, "#/definitions/Pet_right", doc.Paths["/pets"].Get.Responses.Codes["200"].Schema.Ref)
}
