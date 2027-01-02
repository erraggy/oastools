package joiner

import (
	"strings"
	"testing"

	"github.com/erraggy/oastools/internal/schemarefs"
	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A reference can spell the name it holds percent-encoded, and a rename has to
// reach it all the same. #774.
func TestSchemaRewriterFollowsAnEncodedReference(t *testing.T) {
	const old, renamed = "a.U", "A"
	tests := []struct {
		name, ref, want string
		// declared names a schema the document holds besides the renamed one.
		declared string
	}{
		{"as written", "a.U", "A", ""},
		{"encoded", "a%2EU", "A", ""},
		{"encoded in lower case", "a%2eU", "A", ""},
		{"a name that holds the escape", "a%2EU", "a%2EU", "a%2EU"},
		{"another name", "a%2DU", "a%2DU", ""},
		{"a broken escape", "a%2", "a%2", ""},
		{"a place inside the schema", "a%2EU/properties/x", "a%2EU/properties/x", ""},
	}
	for version, prefix := range map[parser.OASVersion]string{
		parser.OASVersion20:  "#/definitions/",
		parser.OASVersion310: "#/components/schemas/",
	} {
		for _, tt := range tests {
			t.Run(version.String()+" "+tt.name, func(t *testing.T) {
				holder := &parser.Schema{
					Ref: prefix + tt.ref,
					Discriminator: &parser.Discriminator{
						PropertyName: "kind", Mapping: map[string]string{"k": prefix + tt.ref}, DefaultMapping: prefix + tt.ref,
					},
				}
				schemas := map[string]*parser.Schema{"Holder": holder, renamed: {Type: "object"}}
				if tt.declared != "" {
					schemas[tt.declared] = &parser.Schema{Type: "string"}
				}
				var doc any = &parser.OAS3Document{OASVersion: version, Components: &parser.Components{Schemas: schemas}}
				if version == parser.OASVersion20 {
					doc = &parser.OAS2Document{OASVersion: version, Definitions: schemas}
				}

				rewriter := NewSchemaRewriter()
				rewriter.RegisterRename(old, renamed, version)
				require.NoError(t, rewriter.RewriteDocument(doc))

				assert.Equal(t, prefix+tt.want, holder.Ref)
				assert.Equal(t, prefix+tt.want, holder.Discriminator.Mapping["k"])
				assert.Equal(t, prefix+tt.want, holder.Discriminator.DefaultMapping)
			})
		}
	}
}

func TestSchemaRewriterFollowsAReferenceWithAnEncodedPointer(t *testing.T) {
	holder := &parser.Schema{Ref: "#%2Fcomponents%2Fschemas%2Fa.U"}
	rewriter := NewSchemaRewriter()
	rewriter.RegisterRename("a.U", "A", parser.OASVersion310)
	require.NoError(t, rewriter.RewriteDocument(&parser.OAS3Document{
		Components: &parser.Components{Schemas: map[string]*parser.Schema{"Holder": holder}},
	}))
	assert.Equal(t, "#/components/schemas/A", holder.Ref)
}

// The second document's schema is renamed because the first has another under
// its name, so a reference left as written would read the first one's.
func TestJoinRenamesASchemaAnEncodedReferenceNames(t *testing.T) {
	_, kindAt := joinEncoded(t, StrategyRenameRight, "{a.U: {type: string}}", "{a.U: {type: integer}}")
	assert.Equal(t, "string", kindAt("/left"))
	assert.Equal(t, "integer", kindAt("/right"))
}

// joinEncoded joins two documents whose path holds `$ref: a%2EU` and returns the
// result, and what type of schema the reference at a path leads to.
func joinEncoded(t *testing.T, strategy CollisionStrategy, left, right string) (*parser.OAS3Document, func(path string) any) {
	t.Helper()
	document := func(path, schemas string) parser.ParseResult {
		parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  ` + path + `:
    get:
      responses:
        "200":
          description: ok
          content: {application/json: {schema: {$ref: '#/components/schemas/a%2EU'}}}
components:
  schemas: ` + schemas + "\n")))
		require.NoError(t, err)
		return *parsed
	}
	config := DefaultConfig()
	config.SchemaStrategy = strategy
	result, err := New(config).JoinParsed([]parser.ParseResult{document("/left", left), document("/right", right)})
	require.NoError(t, err)
	doc, ok := result.Document.(*parser.OAS3Document)
	require.True(t, ok)
	return doc, func(path string) any {
		return encodedTarget(t, doc, doc.Paths[path].Get.Responses.Codes["200"].Content["application/json"].Schema.Ref).Type
	}
}

func encodedTarget(t *testing.T, doc *parser.OAS3Document, ref string) *parser.Schema {
	t.Helper()
	token, ok := strings.CutPrefix(ref, "#/components/schemas/")
	require.True(t, ok, ref)
	target := doc.Components.Schemas[schemarefs.ResolveName(token, schemarefs.ComponentSchemaNames(doc))]
	require.NotNil(t, target, "%s has no target", ref)
	return target
}

// One document declares a.U only, so `a%2EU` names that there. The other has a
// schema whose name really is a%2EU, which the joined document holds as well.
func TestJoinReadsAnEncodedReferenceInItsOwnDocument(t *testing.T) {
	const plain, both = "{a.U: {type: integer}}", "{a.U: {type: string}, a%2EU: {type: boolean}}"

	for _, strategy := range []CollisionStrategy{StrategyRenameRight, StrategyDeduplicateOrRename} {
		_, kindAt := joinEncoded(t, strategy, both, plain)
		assert.Equal(t, "boolean", kindAt("/left"), strategy)
		assert.Equal(t, "integer", kindAt("/right"), strategy)
	}

	_, kindAt := joinEncoded(t, StrategyRenameLeft, plain, both)
	assert.Equal(t, "integer", kindAt("/left"))
	assert.Equal(t, "boolean", kindAt("/right"))
}

// Holder is written the same in both documents and names a schema that is not,
// so the two are not the same schema and have to stay apart.
func TestJoinComparesAnEncodedReferenceByItsTarget(t *testing.T) {
	for name, holder := range map[string]string{
		"$ref":    "{properties: {x: {$ref: '#/components/schemas/a%2EU'}}}",
		"mapping": "{properties: {k: {type: string}}, discriminator: {propertyName: k, mapping: {x: '#/components/schemas/a%2EU'}}}",
	} {
		t.Run(name, func(t *testing.T) {
			doc, _ := joinEncoded(t, StrategyDeduplicateOrRename,
				"{a.U: {type: string}, Holder: "+holder+"}", "{a.U: {type: integer}, Holder: "+holder+"}")

			var kinds []any
			for schemaName, schema := range doc.Components.Schemas {
				if !strings.HasPrefix(schemaName, "Holder") {
					continue
				}
				ref := ""
				if schema.Discriminator != nil {
					ref = schema.Discriminator.Mapping["x"]
				} else {
					ref = schema.Properties["x"].Ref
				}
				kinds = append(kinds, encodedTarget(t, doc, ref).Type)
			}
			assert.ElementsMatch(t, []any{"string", "integer"}, kinds)
		})
	}
}
