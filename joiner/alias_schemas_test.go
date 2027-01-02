package joiner

import (
	"fmt"
	"maps"
	"slices"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The tests here are about an alias, a component that is only a $ref to another
// (#742).

// schemaRef is a schema that is only a $ref to the component schema name.
func schemaRef(name string) *parser.Schema {
	return &parser.Schema{Ref: "#/components/schemas/" + name}
}

// schemaDocs wraps each schema map in a document, named doc0.yaml and so on.
func schemaDocs(schemas ...map[string]*parser.Schema) []parser.ParseResult {
	docs := make([]parser.ParseResult, 0, len(schemas))
	for i, s := range schemas {
		docs = append(docs, parsedAs(flatDoc(fmt.Sprintf("/doc%d", i), s), fmt.Sprintf("doc%d.yaml", i)))
	}
	return docs
}

// dedupeConfig configures StrategyDeduplicateEquivalent in one mode.
func dedupeConfig(mode EquivalenceMode) JoinerConfig {
	config := DefaultConfig()
	config.SchemaStrategy = StrategyDeduplicateEquivalent
	config.EquivalenceMode = string(mode)
	config.RenameTemplate = "{{.Name}}_v{{.Index}}"
	return config
}

var comparingModes = []EquivalenceMode{EquivalenceModeShallow, EquivalenceModeDeep}

func TestCompareSchemas_ReferenceOnly(t *testing.T) {
	user := schemaRef("User")
	tests := []struct {
		name        string
		left, right *parser.Schema
		differs     string // the path of the one difference, or "" for none
	}{
		{name: "same $ref", left: user, right: schemaRef("User")},
		{name: "different $ref", left: user, right: schemaRef("Order"), differs: "$ref"},
		{name: "same $dynamicRef", left: &parser.Schema{DynamicRef: "#node"}, right: &parser.Schema{DynamicRef: "#node"}},
		{name: "different $dynamicRef", left: &parser.Schema{DynamicRef: "#node"}, right: &parser.Schema{DynamicRef: "#leaf"}, differs: "$dynamicRef"},
		{
			name:    "different $ref beside the same type",
			left:    &parser.Schema{Type: "object", Ref: "#/components/schemas/User"},
			right:   &parser.Schema{Type: "object", Ref: "#/components/schemas/Order"},
			differs: "$ref",
		},
		{name: "$ref and a keyword shallow mode does not read", left: user, right: &parser.Schema{Nullable: true}, differs: "$ref"},
	}
	for _, tt := range tests {
		for _, mode := range comparingModes {
			t.Run(tt.name+"/"+string(mode), func(t *testing.T) {
				result := CompareSchemas(tt.left, tt.right, mode)
				if tt.differs == "" {
					assert.True(t, result.Equivalent, result.String())
					return
				}
				assert.False(t, result.Equivalent)
				paths := make([]string, 0, len(result.Differences))
				for _, d := range result.Differences {
					paths = append(paths, d.Path)
				}
				assert.Contains(t, paths, tt.differs)
			})
		}
	}

	t.Run("a $ref and an empty schema", func(t *testing.T) {
		for _, mode := range comparingModes {
			assert.False(t, CompareSchemas(user, &parser.Schema{}, mode).Equivalent)
			assert.False(t, CompareSchemas(&parser.Schema{}, user, mode).Equivalent)
		}
	})
}

func TestDeduplicate_Aliases(t *testing.T) {
	for _, mode := range comparingModes {
		t.Run(string(mode), func(t *testing.T) {
			agreeing := func() map[string]*parser.Schema {
				return map[string]*parser.Schema{"User": object("id"), "UserRef": schemaRef("User")}
			}
			assert.Equal(t, []string{"User", "UserRef"},
				schemaNames(t, dedupeConfig(mode), schemaDocs(agreeing(), agreeing(), agreeing())))

			_, err := New(dedupeConfig(mode)).JoinParsed(schemaDocs(
				map[string]*parser.Schema{"User": object("id"), "Order": object("id"), "Alias": schemaRef("User")},
				map[string]*parser.Schema{"User": object("id"), "Order": object("id"), "Alias": schemaRef("Order")},
			))
			assert.ErrorContains(t, err, "'Alias' collision: not equivalent, deduplicate strategy requires identical schemas (found 1 differences)")

			_, err = New(dedupeConfig(mode)).JoinParsed(schemaDocs(
				map[string]*parser.Schema{"User": object("id"), "UserRef": schemaRef("User")},
				map[string]*parser.Schema{"User": object("id", "name"), "UserRef": schemaRef("User")},
			))
			assert.ErrorContains(t, err, "'User' collision")

			_, err = New(dedupeConfig(mode)).JoinParsed(schemaDocs(
				map[string]*parser.Schema{"Any": {}}, map[string]*parser.Schema{"Any": {}},
			))
			assert.ErrorContains(t, err, "'Any' collision: not equivalent, deduplicate strategy requires identical schemas (found 0 differences)")
		})
	}
}

// TestDeduplicate_AliasOfARenamedSchema covers a target a handler or a prefix
// renames: the aliases say the same and name two schemas. The alias sorts before
// its target in one case and after it in the other, so the rename is known when
// the aliases meet only in the second.
func TestDeduplicate_AliasOfARenamedSchema(t *testing.T) {
	for _, alias := range []string{"Alias", "UserRef"} {
		build := func(aliasName string, properties ...string) map[string]*parser.Schema {
			return map[string]*parser.Schema{"User": object(properties...), aliasName: schemaRef("User")}
		}
		want := "'%s' collision: not equivalent, deduplicate strategy requires identical schemas " +
			"($ref resolves to '#/components/schemas/User' in one and '#/components/schemas/%s' in the other)"

		t.Run(alias+" renamed by a handler", func(t *testing.T) {
			_, err := JoinWithOptions(
				WithParsed(schemaDocs(build(alias, "id"), build(alias, "id", "name"))...),
				WithConfig(dedupeConfig(EquivalenceModeDeep)),
				WithCollisionHandler(func(c CollisionContext) (CollisionResolution, error) {
					if c.Name == "User" {
						return Rename(), nil
					}
					return ContinueWithStrategy(), nil
				}),
			)
			assert.ErrorContains(t, err, fmt.Sprintf(want, alias, "User_v1"))
		})

		t.Run(alias+" renamed by a prefix", func(t *testing.T) {
			config := dedupeConfig(EquivalenceModeDeep)
			config.NamespacePrefix = map[string]string{"doc1.yaml": "V2"}
			config.AlwaysApplyPrefix = true
			_, err := New(config).JoinParsed(schemaDocs(build("V2_"+alias, "id"), build(alias, "id", "name")))
			assert.ErrorContains(t, err, fmt.Sprintf(want, "V2_"+alias, "V2_User"))
		})

		t.Run(alias+" renamed alike in both documents", func(t *testing.T) {
			config := dedupeConfig(EquivalenceModeDeep)
			config.NamespacePrefix = map[string]string{"doc0.yaml": "V2", "doc1.yaml": "V2"}
			config.AlwaysApplyPrefix = true
			assert.Equal(t, slices.Sorted(slices.Values([]string{"V2_User", "V2_" + alias})),
				schemaNames(t, config, schemaDocs(build(alias, "id"), build(alias, "id"))))
		})
	}
}

func TestDeduplicate_AliasOfARenamedSchemaOAS2(t *testing.T) {
	build := func(source string, properties ...string) parser.ParseResult {
		return parser.ParseResult{
			Version: "2.0", OASVersion: parser.OASVersion20,
			SourcePath: source, SourceFormat: parser.SourceFormatYAML,
			Document: &parser.OAS2Document{
				Swagger: "2.0", OASVersion: parser.OASVersion20,
				Info: &parser.Info{Title: "API", Version: "1.0.0"},
				Definitions: map[string]*parser.Schema{
					"User": object(properties...), "UserRef": {Ref: "#/definitions/User"},
				},
			},
		}
	}
	join := func(action CollisionResolution, docs ...parser.ParseResult) (*JoinResult, error) {
		return JoinWithOptions(WithParsed(docs...), WithConfig(dedupeConfig(EquivalenceModeDeep)),
			WithCollisionHandler(func(c CollisionContext) (CollisionResolution, error) {
				if c.Name == "User" {
					return action, nil
				}
				return ContinueWithStrategy(), nil
			}))
	}

	result, err := join(ContinueWithStrategy(), build("one.yaml", "id"), build("two.yaml", "id"))
	require.NoError(t, err)
	doc, ok := result.Document.(*parser.OAS2Document)
	require.True(t, ok)
	assert.Equal(t, []string{"User", "UserRef"}, slices.Sorted(maps.Keys(doc.Definitions)))

	_, err = join(Rename(), build("one.yaml", "id"), build("two.yaml", "id", "name"))
	assert.ErrorContains(t, err, "definition 'UserRef' collision: not equivalent")
}

func TestDeduplicateOrRename_Aliases(t *testing.T) {
	// An alias sorts before its target in some of these and after it in others.
	tests := []struct {
		name string
		docs []map[string]*parser.Schema
		want []string
	}{
		{
			name: "the targets are one",
			docs: []map[string]*parser.Schema{
				{"User": object("id"), "UserRef": schemaRef("User"), "Alias": schemaRef("User")},
				{"User": object("id"), "UserRef": schemaRef("User"), "Alias": schemaRef("User")},
				{"User": object("id"), "UserRef": schemaRef("User"), "Alias": schemaRef("User")},
			},
			want: []string{"Alias", "User", "UserRef"},
		},
		{
			name: "the targets differ",
			docs: []map[string]*parser.Schema{
				{"User": object("id"), "UserRef": schemaRef("User"), "Alias": schemaRef("User")},
				{"User": object("id", "name"), "UserRef": schemaRef("User"), "Alias": schemaRef("User")},
			},
			want: []string{"Alias", "Alias_v1", "User", "UserRef", "UserRef_v1", "User_v1"},
		},
		{
			name: "two of three targets are one",
			docs: []map[string]*parser.Schema{
				{"User": object("id"), "Alias": schemaRef("User")},
				{"User": object("id", "name"), "Alias": schemaRef("User")},
				{"User": object("id"), "Alias": schemaRef("User")},
			},
			want: []string{"Alias", "Alias_v1", "User", "User_v1"},
		},
		{
			name: "the aliases name different schemas",
			docs: []map[string]*parser.Schema{
				{"User": object("id"), "Order": object("id"), "Alias": schemaRef("User")},
				{"User": object("id"), "Order": object("id"), "Alias": schemaRef("Order")},
			},
			want: []string{"Alias", "Alias_v1", "Order", "User"},
		},
		{
			name: "a chain whose end is one",
			docs: []map[string]*parser.Schema{
				{"A": schemaRef("M"), "M": schemaRef("B"), "B": schemaRef("User"), "User": object("id")},
				{"A": schemaRef("M"), "M": schemaRef("B"), "B": schemaRef("User"), "User": object("id")},
			},
			want: []string{"A", "B", "M", "User"},
		},
		{
			name: "a chain whose end differs",
			docs: []map[string]*parser.Schema{
				{"A": schemaRef("M"), "M": schemaRef("User"), "User": object("id")},
				{"A": schemaRef("M"), "M": schemaRef("User"), "User": object("id", "name")},
			},
			want: []string{"A", "A_v1", "M", "M_v1", "User", "User_v1"},
		},
		{
			name: "a cycle and a self reference keep their renames",
			docs: []map[string]*parser.Schema{
				{"A": schemaRef("B"), "B": schemaRef("A"), "Self": schemaRef("Self")},
				{"A": schemaRef("B"), "B": schemaRef("A"), "Self": schemaRef("Self")},
			},
			want: []string{"A", "A_v1", "B", "B_v1", "Self", "Self_v1"},
		},
		{
			name: "an alias in one document and the schema itself in the other",
			docs: []map[string]*parser.Schema{
				{"User": object("id"), "Alias": schemaRef("User")},
				{"User": object("id"), "Alias": object("id")},
			},
			want: []string{"Alias", "Alias_v1", "User"},
		},
		{
			name: "aliases of an empty schema stay apart with it",
			docs: []map[string]*parser.Schema{
				{"Any": {}, "Alias": schemaRef("Any")},
				{"Any": {}, "Alias": schemaRef("Any")},
			},
			want: []string{"Alias", "Alias_v1", "Any", "Any_v1"},
		},
		{
			name: "a schema that holds a reference is still compared once",
			docs: []map[string]*parser.Schema{
				{"User": object("id"), "Team": {Properties: map[string]*parser.Schema{"lead": schemaRef("User")}}},
				{"User": object("id"), "Team": {Properties: map[string]*parser.Schema{"lead": schemaRef("User")}}},
			},
			want: []string{"Team", "Team_v1", "User"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, schemaNames(t, dedupeOrRenameConfig(), schemaDocs(tt.docs...)))

			slices.Reverse(tt.docs)
			assert.Len(t, schemaNames(t, dedupeOrRenameConfig(), schemaDocs(tt.docs...)), len(tt.want),
				"the order of the documents changes names only")
		})
	}
}

// TestDeduplicateOrRename_AliasesKeepTheirTargets checks what each alias names
// after the join, not only how many there are.
func TestDeduplicateOrRename_AliasesKeepTheirTargets(t *testing.T) {
	result, err := New(dedupeOrRenameConfig()).JoinParsed(schemaDocs(
		map[string]*parser.Schema{"User": object("id"), "Alias": schemaRef("User")},
		map[string]*parser.Schema{"User": object("id", "name"), "Alias": schemaRef("User")},
		map[string]*parser.Schema{"User": object("id", "name"), "Alias": schemaRef("User")},
	))
	require.NoError(t, err)

	schemas := joinedSchemas(t, result)
	assert.Equal(t, []string{"Alias", "Alias_v1", "User", "User_v1"}, slices.Sorted(maps.Keys(schemas)))
	assert.Equal(t, "#/components/schemas/User", schemas["Alias"].Ref)
	assert.Equal(t, "#/components/schemas/User_v1", schemas["Alias_v1"].Ref)
	assert.NotContains(t, schemas["User"].Properties, "name")
	assert.Contains(t, schemas["User_v1"].Properties, "name")
}

func TestSemanticDeduplication_Aliases(t *testing.T) {
	config := DefaultConfig()
	config.SemanticDeduplication = true

	join := func(schemas map[string]*parser.Schema) map[string]*parser.Schema {
		result, err := New(config).JoinParsed(schemaDocs(schemas, map[string]*parser.Schema{}))
		require.NoError(t, err)
		return joinedSchemas(t, result)
	}

	schemas := join(map[string]*parser.Schema{
		"Author": schemaRef("User"), "Editor": schemaRef("User"), "Item": schemaRef("Order"),
		"User": object("id"), "Order": object("total"),
		"Post":  {Type: "object", Properties: map[string]*parser.Schema{"by": schemaRef("Editor")}},
		"AnyA":  {},
		"AnyB":  {},
		"Node":  {DynamicRef: "#node"},
		"Node2": {DynamicRef: "#node"},
		"Leaf":  {DynamicRef: "#leaf"},
	})
	assert.Equal(t, []string{"AnyA", "AnyB", "Author", "Item", "Leaf", "Node", "Order", "Post", "User"},
		slices.Sorted(maps.Keys(schemas)))
	assert.Equal(t, "#/components/schemas/Author", schemas["Post"].Properties["by"].Ref)
	assert.Equal(t, "#/components/schemas/User", schemas["Author"].Ref)

	// One schema refers to both, so their names say something.
	schemas = join(map[string]*parser.Schema{
		"Author": schemaRef("User"), "Editor": schemaRef("User"), "User": object("id"),
		"Post": {Type: "object", Properties: map[string]*parser.Schema{
			"by": schemaRef("Author"), "checkedBy": schemaRef("Editor"),
		}},
	})
	assert.Equal(t, []string{"Author", "Editor", "Post", "User"}, slices.Sorted(maps.Keys(schemas)))
}
