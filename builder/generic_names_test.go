package builder

import (
	"bufio"
	"bytes"
	"go/token"
	"net/http"
	"testing"
	"text/scanner"

	"github.com/erraggy/oastools/internal/naming"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

type genPage[T any] struct {
	Data T `json:"data"`
}

type genPair[K comparable, V any] struct {
	Key   K `json:"key"`
	Value V `json:"value"`
}

type genList[T any] struct {
	Items []T `json:"items"`
}

type genSet[T any] struct {
	Members []T `json:"members"`
}

type genUser struct {
	Name string `json:"name"`
}

// The params are written as reflect.Type.Name gives them: each type name with
// its import path, and a dot in the last element of a path as %2e.
func TestSanitizeGenericParamsKeepsEveryTypeName(t *testing.T) {
	tests := []struct {
		name           string
		param          string
		includePackage bool
		want           string
	}{
		{"builtin", "int", false, "int"},
		{"qualified", "github.com/org/models.User", false, "User"},
		{"package main", "main.User", false, "User"},
		{"nested generic", "github.com/org/api.List[github.com/org/models.User]", false, "List_User"},
		{"twice nested", "a/b.Page[a/b.List[c/d.User]]", false, "Page_List_User"},
		{"array", "[3]github.com/org/models.User", false, "_3_User"},
		{"map", "map[string]github.com/org/models.User", false, "map_string_User"},
		{"pointer", "*github.com/org/models.User", false, "_User"},
		{"pointer to builtin", "*int", false, "_int"},
		{"dot in the last path element", "gopkg.in/yaml%2ev3.Node", false, "Node"},
		{"major version path", "github.com/org/models/v2.User", false, "User"},
		{"two arguments nested", "a/b.Pair[string,c/d.User]", false, "Pair_string_User"},
		{"func", "func(int) github.com/org/models.User", false, "func_int__User"},
		{"receive channel", "<-chan github.com/org/models.User", false, "_-chan_User"},
		{"empty interface", "interface {}", false, "interface"},
		{"type declared in a function", "github.com/org/models.local·1", false, "local_1"},
		{"letters outside ASCII", "github.com/org/models.Üser", false, "Üser"},
		{"a dot in a struct tag", "struct { N int \"json:\\\"user.name\\\"\" }", false, "struct___N_int__json___user.name"},
		{"letters outside ASCII in a struct tag", "struct { N int \"json:\\\"üa\\\"\" }", false, "struct___N_int__json____a"},
		{
			"a type name after a struct tag",
			"struct { N int \"json:\\\"a.b\\\"\"; M github.com/org/models.User }", false,
			"struct___N_int__json___a.b____M_User",
		},
		{"a quote that is never closed", "struct { N int \"json:a.b", false, "struct___N_int__json_a.b"},
		{"digits outside ASCII", "github.com/org/models.User٣", false, "User٣"},

		{"builtin with package", "int", true, "int"},
		{"qualified with package", "github.com/org/models.User", true, "github_com_org_models_User"},
		{"package main with package", "main.User", true, "main_User"},
		{
			"nested generic with package", "github.com/org/api.List[github.com/org/models.User]", true,
			"github_com_org_api_List_github_com_org_models_User",
		},
		{"pointer with package", "*github.com/org/models.User", true, "_github_com_org_models_User"},
		{"dot in the last path element with package", "gopkg.in/yaml%2ev3.Node", true, "gopkg_in_yaml_v3_Node"},
		{"major version path with package", "github.com/org/models/v2.User", true, "github_com_org_models_v2_User"},
		{"a percent that is no escape", "struct { A int \"x:\\\"%zz\\\"\" }", true, "struct___A_int__x____zz"},
		{"an escape in a struct tag", "struct { A int \"x:\\\"%41\\\"\" }", true, "struct___A_int__x____41"},
		{"an escape after a dot in a struct tag", "struct { A int \"x:\\\"a.b%41\\\"\" }", true, "struct___A_int__x___a.b_41"},
		{
			"an escaped path beside a percent that is no escape",
			"struct { N example.com/probe/my%2epkg.User \"x:\\\"%zz\\\"\" }", true,
			"struct___N_example_com_probe_my_pkg_User__x____zz",
		},
		{"an escape before a dot in a struct tag", "struct { A int \"x:\\\"%41.b\\\"\" }", true, "struct___A_int__x____41.b"},
		{"a path with a percent that is no escape", "example.com/a%zz.User", true, "example_com_a_zz_User"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			namer := newSchemaNamer()
			namer.genericConfig.IncludePackage = tt.includePackage
			assert.Equal(t, []string{tt.want}, namer.sanitizeGenericParams([]string{tt.param}))
		})
	}
}

func TestGenericTypeArgumentsGiveDistinctSchemaNames(t *testing.T) {
	for _, v := range bothVersions {
		t.Run(v.String(), func(t *testing.T) {
			b := newTestBuilder(v)
			b.AddOperation(http.MethodGet, "/users", WithResponse(http.StatusOK, genPage[genUser]{}))
			b.AddOperation(http.MethodGet, "/lists", WithResponse(http.StatusOK, genPage[genList[genUser]]{}))
			b.AddOperation(http.MethodGet, "/sets", WithResponse(http.StatusOK, genPage[genSet[genUser]]{}))
			schemas := builtSchemas(t, b)

			assert.ElementsMatch(t, []string{
				"builder.genUser",
				"builder.genList_genUser_",
				"builder.genSet_genUser_",
				"builder.genPage_genUser_",
				"builder.genPage_genList_genUser_",
				"builder.genPage_genSet_genUser_",
			}, keysOf(schemas))

			data := map[string]string{
				"builder.genPage_genUser_":         "builder.genUser",
				"builder.genPage_genList_genUser_": "builder.genList_genUser_",
				"builder.genPage_genSet_genUser_":  "builder.genSet_genUser_",
			}
			for page, want := range data {
				require.Contains(t, schemas, page)
				require.Contains(t, schemas[page].Properties, "data", page)
				assert.Equal(t, b.SchemaRef(want), schemas[page].Properties["data"].Ref, page)
			}
			assert.Equal(t, b.SchemaRef("builder.genPage_genList_genUser_"), builtResponseSchema(t, b, "/lists").Ref)
			assert.Equal(t, b.SchemaRef("builder.genPage_genSet_genUser_"), builtResponseSchema(t, b, "/sets").Ref)
		})
	}
}

func TestGenericTypeArgumentSchemaNames(t *testing.T) {
	tests := []struct {
		name  string
		value any
		opts  []BuilderOption
		want  string
	}{
		{"named", genPage[genUser]{}, nil, "builder.genPage_genUser_"},
		{"pointer", genPage[*genUser]{}, nil, "builder.genPage__genUser_"},
		{"pointer to builtin", genPage[*int]{}, nil, "builder.genPage__int_"},
		{"slice of builtin", genPage[[]int]{}, nil, "builder.genPage___int_"},
		{"slice of slices", genPage[[][]int]{}, nil, "builder.genPage_____int_"},
		{"slice of pointers", genPage[[]*genUser]{}, nil, "builder.genPage____genUser_"},
		{"map", genPage[map[string]genUser]{}, nil, "builder.genPage_map_string_genUser_"},
		{"twice nested", genPage[genPage[genList[genUser]]]{}, nil, "builder.genPage_genPage_genList_genUser_"},
		{"second argument nested", genPair[string, genList[genUser]]{}, nil, "builder.genPair_string_genList_genUser_"},
		{"other package", genPage[bytes.Buffer]{}, nil, "builder.genPage_Buffer_"},
		{"module with a major version", genPage[yaml.Node]{}, nil, "builder.genPage_Node_"},
		{"func", genPage[func() genUser]{}, nil, "builder.genPage_func___genUser_"},
		{"send channel", genPage[chan<- genUser]{}, nil, "builder.genPage_chan_-_genUser_"},
		{"empty interface", genPage[any]{}, nil, "builder.genPage_interface_"},
		{
			"anonymous struct", genPage[struct {
				X int `json:"x"`
			}]{}, nil, "builder.genPage_struct___X_int__json___x_",
		},
		{
			"comma in a struct tag", genPage[struct {
				A float64 `validate:"min=0.5,max=9.5"`
			}]{}, nil, "builder.genPage_struct___A_float64__validate___min_0.5_max_9.5_",
		},
		{
			"comma in a struct tag of the first argument", genPair[struct {
				A int `json:"a,omitempty"`
			}, int]{}, []BuilderOption{WithGenericNaming(GenericNamingOf)},
			"builder.genPairOfstruct___A_int__json___a_omitempty_Ofint",
		},
		{
			"comma in a func", genPair[string, func(int, string)]{},
			[]BuilderOption{WithGenericNaming(GenericNamingOf)}, "builder.genPairOfstring_Offunc_int__string",
		},
		{"of", genPage[genList[genUser]]{}, []BuilderOption{WithGenericNaming(GenericNamingOf)}, "builder.genPageOfgenList_genUser"},
		{
			"with package", genPage[bytes.Buffer]{},
			[]BuilderOption{WithGenericIncludePackage(true)}, "builder.genPage_bytes_Buffer_",
		},
		{
			"module with a major version with package", genPage[yaml.Node]{},
			[]BuilderOption{WithGenericIncludePackage(true)},
			"builder.genPage_go_yaml_in_yaml_v4_internal_libyaml_Node_",
		},
		{
			"nested with package", genPage[genList[bufio.Reader]]{},
			[]BuilderOption{WithGenericIncludePackage(true)},
			"builder.genPage_github_com_erraggy_oastools_builder_genList_bufio_Reader_",
		},
	}
	for _, tt := range tests {
		for _, v := range bothVersions {
			t.Run(tt.name+" "+v.String(), func(t *testing.T) {
				b := newTestBuilder(v, tt.opts...)
				assert.Equal(t, b.SchemaRef(tt.want), b.RegisterType(tt.value).Ref)
				assert.Contains(t, keysOf(builtSchemas(t, b)), tt.want)
				assert.True(t, naming.IsValidComponentName(tt.want), tt.want)
			})
		}
	}
}

func TestGenericIncludePackageKeepsTypesFromPackagesOfOneNameApart(t *testing.T) {
	for _, v := range bothVersions {
		t.Run(v.String(), func(t *testing.T) {
			b := newTestBuilder(v, WithGenericIncludePackage(true))
			first := b.RegisterType(genPage[scanner.Position]{})
			second := b.RegisterType(genPage[token.Position]{})
			assert.Equal(t, b.SchemaRef("builder.genPage_text_scanner_Position_"), first.Ref)
			assert.Equal(t, b.SchemaRef("builder.genPage_go_token_Position_"), second.Ref)
			assert.Subset(t, keysOf(builtSchemas(t, b)), []string{
				"builder.genPage_text_scanner_Position_", "builder.genPage_go_token_Position_",
			})
		})
	}
}

// The names are written as reflect.Type.Name gives them.
func TestExtractGenericParamsSplitsOnlyBetweenParameters(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want []string
	}{
		{
			"comma in a struct tag",
			`Pair[struct { A int "json:\"a,omitempty\"" },int]`,
			[]string{`struct { A int "json:\"a,omitempty\"" }`, "int"},
		},
		{
			"bracket and escaped quote in a struct tag",
			`Pair[struct { A int "x:\"]\\\",[\"" },int]`,
			[]string{`struct { A int "x:\"]\\\",[\"" }`, "int"},
		},
		{"comma in a func", "Pair[func(int, string),int]", []string{"func(int, string)", "int"}},
		{
			"comma in an interface method",
			"Pair[interface { M(int, string) },int]",
			[]string{"interface { M(int, string) }", "int"},
		},
		{"nested generic", "Pair[a/b.Pair[string,int],int]", []string{"a/b.Pair[string,int]", "int"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, extractGenericParams(tt.in))
		})
	}
}
