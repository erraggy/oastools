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
	document := func(path, kind string) parser.ParseResult {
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
  schemas:
    a.U: {type: ` + kind + `}
`)))
		require.NoError(t, err)
		return *parsed
	}
	config := DefaultConfig()
	config.SchemaStrategy = StrategyRenameRight
	result, err := New(config).JoinParsed([]parser.ParseResult{document("/left", "string"), document("/right", "integer")})
	require.NoError(t, err)

	doc, ok := result.Document.(*parser.OAS3Document)
	require.True(t, ok)
	kindAt := func(path string) any {
		ref := doc.Paths[path].Get.Responses.Codes["200"].Content["application/json"].Schema.Ref
		token, ok := strings.CutPrefix(ref, "#/components/schemas/")
		require.True(t, ok)
		target := doc.Components.Schemas[schemarefs.ResolveName(token, schemarefs.ComponentSchemaNames(doc))]
		require.NotNil(t, target, "%s has no target", ref)
		return target.Type
	}
	assert.Equal(t, "string", kindAt("/left"))
	assert.Equal(t, "integer", kindAt("/right"))
}
