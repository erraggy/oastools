package builder

import (
	"encoding/json"
	"fmt"
	"hash/crc32"
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// anonPet holds two different anonymous structs (#776).
type anonPet struct {
	Name  string `json:"name"`
	Owner struct {
		Name  string `json:"name"`
		Email string `json:"email"`
	} `json:"owner"`
	Vaccination struct {
		Vaccine string    `json:"vaccine"`
		Date    time.Time `json:"date"`
	} `json:"vaccination"`
}

type anonSliceHolder struct {
	Items []struct {
		ID int `json:"id"`
	} `json:"items"`
}

type anonPointerHolder struct {
	Ptr *struct {
		ID int `json:"id"`
	} `json:"ptr"`
}

type anonMapHolder struct {
	Map map[string]struct {
		ID int `json:"id"`
	} `json:"map"`
}

type anonNestedHolder struct {
	Outer struct {
		Inner struct {
			ID int `json:"id"`
		} `json:"inner"`
	} `json:"outer"`
}

type anonResp[T any] struct {
	Data T `json:"data"`
}

type anonNode struct {
	Kids []struct {
		Parent *anonNode `json:"parent"`
	} `json:"kids"`
}

// anonShape is one anonymous struct type used by two fields of anonTwoUses.
type anonShape = struct {
	ID int `json:"id"`
}

type anonTwoUses struct {
	A anonShape `json:"a" oas:"description=first"`
	B anonShape `json:"b"`
	C anonShape `json:"c" doc:"third"`
}

var bothVersions = []parser.OASVersion{parser.OASVersion20, parser.OASVersion320}

// newTestBuilder returns a builder with the info a build requires.
func newTestBuilder(version parser.OASVersion, opts ...BuilderOption) *Builder {
	return New(version, opts...).SetTitle("Test").SetVersion("1.0.0")
}

// buildDoc builds b for its version and returns the document and error.
func buildDoc(b *Builder) (any, error) {
	if b.version == parser.OASVersion20 {
		return b.BuildOAS2()
	}
	return b.BuildOAS3()
}

// builtSchemas builds b and returns the named schemas of the built document.
func builtSchemas(t *testing.T, b *Builder) map[string]*parser.Schema {
	t.Helper()
	doc, err := buildDoc(b)
	require.NoError(t, err)
	switch d := doc.(type) {
	case *parser.OAS2Document:
		return d.Definitions
	case *parser.OAS3Document:
		if d.Components == nil {
			return nil
		}
		return d.Components.Schemas
	}
	require.Fail(t, "unexpected document type")
	return nil
}

// builtResponseSchema builds b and returns the 200 response schema of GET path.
func builtResponseSchema(t *testing.T, b *Builder, path string) *parser.Schema {
	t.Helper()
	doc, err := buildDoc(b)
	require.NoError(t, err)
	var resp *parser.Response
	switch d := doc.(type) {
	case *parser.OAS2Document:
		resp = d.Paths[path].Get.Responses.Codes["200"]
		require.NotNil(t, resp)
		return resp.Schema
	case *parser.OAS3Document:
		resp = d.Paths[path].Get.Responses.Codes["200"]
		require.NotNil(t, resp)
		return resp.Content["application/json"].Schema
	}
	require.Fail(t, "unexpected document type")
	return nil
}

// assertInlineObject asserts s is an inline object schema with exactly props.
func assertInlineObject(t *testing.T, s *parser.Schema, props ...string) {
	t.Helper()
	require.NotNil(t, s)
	assert.Empty(t, s.Ref)
	assert.Equal(t, "object", s.Type)
	assert.ElementsMatch(t, props, keysOf(s.Properties))
}

func keysOf(m map[string]*parser.Schema) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}

// crcAnonymousName is the type name function from #776: it names an anonymous struct
// by a checksum of its type and leaves a named type to the strategy.
func crcAnonymousName(t reflect.Type) (string, bool) {
	if t.Name() != "" {
		return "", false
	}
	return fmt.Sprintf("Anonymous_%08x", crc32.ChecksumIEEE([]byte(t.String()))), true
}

func TestAnonymousStructFieldsAreInline(t *testing.T) {
	for _, v := range bothVersions {
		t.Run(v.String(), func(t *testing.T) {
			b := newTestBuilder(v)
			b.RegisterType(anonPet{})
			schemas := builtSchemas(t, b)

			assert.Equal(t, []string{"builder.anonPet"}, keysOf(schemas))
			pet := schemas["builder.anonPet"]
			require.NotNil(t, pet)
			assertInlineObject(t, pet.Properties["owner"], "name", "email")
			assertInlineObject(t, pet.Properties["vaccination"], "vaccine", "date")
			assert.NotContains(t, schemas, "AnonymousType")
		})
	}
}

func TestAnonymousStructInlineUses(t *testing.T) {
	for _, v := range bothVersions {
		t.Run(v.String(), func(t *testing.T) {
			t.Run("slice element", func(t *testing.T) {
				b := newTestBuilder(v)
				b.RegisterType(anonSliceHolder{})
				schemas := builtSchemas(t, b)
				assert.Equal(t, []string{"builder.anonSliceHolder"}, keysOf(schemas))
				items := schemas["builder.anonSliceHolder"].Properties["items"]
				require.NotNil(t, items)
				assert.Equal(t, "array", items.Type)
				elem, ok := items.Items.(*parser.Schema)
				require.True(t, ok)
				assertInlineObject(t, elem, "id")
			})

			t.Run("pointer", func(t *testing.T) {
				b := newTestBuilder(v)
				b.RegisterType(anonPointerHolder{})
				schemas := builtSchemas(t, b)
				assert.Equal(t, []string{"builder.anonPointerHolder"}, keysOf(schemas))
				ptr := schemas["builder.anonPointerHolder"].Properties["ptr"]
				require.NotNil(t, ptr)
				assert.Empty(t, ptr.Ref)
				assert.ElementsMatch(t, []string{"id"}, keysOf(ptr.Properties))
				if v == parser.OASVersion20 {
					assert.Equal(t, "object", ptr.Type)
					assert.Equal(t, map[string]any{"x-nullable": true}, ptr.Extra)
				} else {
					assert.Equal(t, []any{"object", "null"}, ptr.Type)
				}
				assert.False(t, ptr.Nullable)
			})

			t.Run("map value", func(t *testing.T) {
				b := newTestBuilder(v)
				b.RegisterType(anonMapHolder{})
				schemas := builtSchemas(t, b)
				assert.Equal(t, []string{"builder.anonMapHolder"}, keysOf(schemas))
				m := schemas["builder.anonMapHolder"].Properties["map"]
				require.NotNil(t, m)
				value, ok := m.AdditionalProperties.(*parser.Schema)
				require.True(t, ok)
				assertInlineObject(t, value, "id")
			})

			t.Run("nested anonymous", func(t *testing.T) {
				b := newTestBuilder(v)
				b.RegisterType(anonNestedHolder{})
				schemas := builtSchemas(t, b)
				assert.Equal(t, []string{"builder.anonNestedHolder"}, keysOf(schemas))
				outer := schemas["builder.anonNestedHolder"].Properties["outer"]
				assertInlineObject(t, outer, "inner")
				assertInlineObject(t, outer.Properties["inner"], "id")
			})

			t.Run("generic type argument", func(t *testing.T) {
				b := newTestBuilder(v)
				ref := b.RegisterType(anonResp[struct {
					X int `json:"x"`
				}]{})
				const name = "builder.anonResp_struct___X_int__json___x_"
				assert.Equal(t, b.SchemaRef(name), ref.Ref)
				schemas := builtSchemas(t, b)
				require.Len(t, schemas, 1)
				require.Contains(t, schemas, name)
				assertInlineObject(t, schemas[name].Properties["data"], "x")
			})

			t.Run("response body", func(t *testing.T) {
				b := newTestBuilder(v).AddOperation(http.MethodGet, "/thing",
					WithResponse(http.StatusOK, struct {
						ID int `json:"id"`
					}{}),
				)
				assertInlineObject(t, builtResponseSchema(t, b, "/thing"), "id")
				assert.Empty(t, builtSchemas(t, b))
			})

			t.Run("pointer to named parent", func(t *testing.T) {
				b := newTestBuilder(v)
				b.RegisterType(anonNode{})
				schemas := builtSchemas(t, b)
				assert.Equal(t, []string{"builder.anonNode"}, keysOf(schemas))
				kids := schemas["builder.anonNode"].Properties["kids"]
				require.NotNil(t, kids)
				elem, ok := kids.Items.(*parser.Schema)
				require.True(t, ok)
				assertInlineObject(t, elem, "parent")
				assert.Equal(t, b.SchemaRef("builder.anonNode"), elem.Properties["parent"].Ref)
			})
		})
	}
}

func TestAnonymousStructUsesDoNotShareSchemas(t *testing.T) {
	processor := func(schema *parser.Schema, field reflect.StructField) *parser.Schema {
		if doc := field.Tag.Get("doc"); doc != "" {
			schema.Description = doc
		}
		return schema
	}
	for _, v := range bothVersions {
		t.Run(v.String(), func(t *testing.T) {
			b := newTestBuilder(v, WithSchemaFieldProcessor(processor))
			b.RegisterType(anonTwoUses{})
			props := builtSchemas(t, b)["builder.anonTwoUses"].Properties

			a, bb, c := props["a"], props["b"], props["c"]
			assertInlineObject(t, a, "id")
			assertInlineObject(t, bb, "id")
			assertInlineObject(t, c, "id")
			assert.Equal(t, "first", a.Description)
			assert.Empty(t, bb.Description)
			assert.Equal(t, "third", c.Description)
			assert.NotSame(t, a, bb)
			assert.NotSame(t, bb, c)
			assert.NotSame(t, a, c)
		})
	}
}

func TestRegisterTypeAnonymousStruct(t *testing.T) {
	for _, v := range bothVersions {
		t.Run(v.String(), func(t *testing.T) {
			t.Run("RegisterType returns inline schema", func(t *testing.T) {
				b := newTestBuilder(v)
				schema := b.RegisterType(struct {
					ID int `json:"id"`
				}{})
				assertInlineObject(t, schema, "id")
				assert.Empty(t, builtSchemas(t, b))
			})

			t.Run("RegisterTypeAs registers a component", func(t *testing.T) {
				b := newTestBuilder(v)
				schema := b.RegisterTypeAs("Named", struct {
					ID int `json:"id"`
				}{})
				assert.Equal(t, b.SchemaRef("Named"), schema.Ref)
				schemas := builtSchemas(t, b)
				assert.Equal(t, []string{"Named"}, keysOf(schemas))
				assertInlineObject(t, schemas["Named"], "id")
			})
		})
	}
}

func TestSchemaTypeNameFunc(t *testing.T) {
	t.Run("consulted before the name function", func(t *testing.T) {
		b := newTestBuilder(parser.OASVersion320,
			WithSchemaTypeNameFunc(func(reflect.Type) (string, bool) { return "FromHook", true }),
			WithSchemaNameFunc(func(SchemaNameContext) string { return "FromFunc" }),
		)
		b.RegisterType(testUser{})
		assert.Equal(t, []string{"FromHook"}, keysOf(builtSchemas(t, b)))
	})

	declined := func(reflect.Type) (string, bool) { return "", false }
	fallbacks := []struct {
		name string
		opts []BuilderOption
		want string
	}{
		{
			name: "falls back to the name function",
			opts: []BuilderOption{WithSchemaNameFunc(func(ctx SchemaNameContext) string { return "Func" + ctx.Type })},
			want: "FunctestUser",
		},
		{
			name: "falls back to the template",
			opts: []BuilderOption{WithSchemaNameTemplate(`Tmpl{{pascal .Type}}`)},
			want: "TmplTestUser",
		},
		{
			name: "falls back to the strategy",
			opts: []BuilderOption{WithSchemaNaming(SchemaNamingPascalCase)},
			want: "BuilderTestUser",
		},
	}
	for _, tt := range fallbacks {
		t.Run(tt.name, func(t *testing.T) {
			opts := append([]BuilderOption{WithSchemaTypeNameFunc(declined)}, tt.opts...)
			b := newTestBuilder(parser.OASVersion320, opts...)
			b.RegisterType(testUser{})
			assert.Equal(t, []string{tt.want}, keysOf(builtSchemas(t, b)))
		})
	}

	t.Run("names anonymous structs as components", func(t *testing.T) {
		for _, v := range bothVersions {
			t.Run(v.String(), func(t *testing.T) {
				b := newTestBuilder(v, WithSchemaTypeNameFunc(crcAnonymousName))
				b.RegisterType(anonPet{})
				schemas := builtSchemas(t, b)

				ownerType := reflect.TypeFor[anonPet]().Field(1).Type
				vaccinationType := reflect.TypeFor[anonPet]().Field(2).Type
				ownerName, _ := crcAnonymousName(ownerType)
				vaccinationName, _ := crcAnonymousName(vaccinationType)
				require.NotEqual(t, ownerName, vaccinationName)

				assert.ElementsMatch(t, []string{"builder.anonPet", ownerName, vaccinationName}, keysOf(schemas))
				pet := schemas["builder.anonPet"]
				assert.Equal(t, b.SchemaRef(ownerName), pet.Properties["owner"].Ref)
				assert.Equal(t, b.SchemaRef(vaccinationName), pet.Properties["vaccination"].Ref)
				assertInlineObject(t, schemas[ownerName], "name", "email")
				assertInlineObject(t, schemas[vaccinationName], "vaccine", "date")
			})
		}
	})

	t.Run("receives dereferenced struct types and never time.Time", func(t *testing.T) {
		var seen []reflect.Type
		b := newTestBuilder(parser.OASVersion320, WithSchemaTypeNameFunc(func(t reflect.Type) (string, bool) {
			seen = append(seen, t)
			return "", false
		}))
		b.RegisterType(&anonPointerHolder{})
		b.RegisterType(anonPet{})
		_ = builtSchemas(t, b)

		require.NotEmpty(t, seen)
		for _, st := range seen {
			assert.Equal(t, reflect.Struct, st.Kind(), st.String())
		}
		assert.Contains(t, seen, reflect.TypeFor[anonPointerHolder]())
		assert.Contains(t, seen, reflect.TypeFor[anonPointerHolder]().Field(0).Type.Elem())
		assert.NotContains(t, seen, reflect.TypeFor[time.Time]())
	})

	t.Run("names from the function do not depend on the order types are met", func(t *testing.T) {
		build := func(first, second string) []byte {
			b := newTestBuilder(parser.OASVersion320, WithSchemaTypeNameFunc(crcAnonymousName))
			ops := map[string]any{
				"/pets":   anonPet{},
				"/nested": anonNestedHolder{},
			}
			b.AddOperation(http.MethodGet, first, WithResponse(http.StatusOK, ops[first]))
			b.AddOperation(http.MethodGet, second, WithResponse(http.StatusOK, ops[second]))
			doc, err := b.BuildOAS3()
			require.NoError(t, err)
			data, err := json.Marshal(doc)
			require.NoError(t, err)
			return data
		}
		assert.JSONEq(t, string(build("/pets", "/nested")), string(build("/nested", "/pets")))
	})
}

func TestSchemaTypeNameFuncNamedAnonymousStructIsOneComponent(t *testing.T) {
	for _, v := range bothVersions {
		t.Run(v.String(), func(t *testing.T) {
			asked := 0
			b := newTestBuilder(v, WithSchemaTypeNameFunc(func(rt reflect.Type) (string, bool) {
				if rt.Name() != "" {
					return "", false
				}
				asked++
				return "Shape", true
			}))
			b.RegisterType(anonTwoUses{})
			schemas := builtSchemas(t, b)

			assert.ElementsMatch(t, []string{"Shape", "builder.anonTwoUses"}, keysOf(schemas))
			assertInlineObject(t, schemas["Shape"], "id")
			props := schemas["builder.anonTwoUses"].Properties
			for _, prop := range []string{"b", "c"} {
				assert.Equal(t, b.SchemaRef("Shape"), props[prop].Ref, prop)
			}
			// OAS 2.0 ignores a keyword beside a $ref, so a's description wraps it.
			a := props["a"]
			assert.Equal(t, "first", a.Description)
			if v == parser.OASVersion20 {
				assert.Empty(t, a.Ref)
				assert.Equal(t, []*parser.Schema{{Ref: b.SchemaRef("Shape")}}, a.AllOf)
			} else {
				assert.Equal(t, b.SchemaRef("Shape"), a.Ref)
			}
			assert.Equal(t, 1, asked)
		})
	}
}

func TestSchemaTypeNameFuncAskedAtEachInlineUse(t *testing.T) {
	asked := 0
	b := newTestBuilder(parser.OASVersion320, WithSchemaTypeNameFunc(func(rt reflect.Type) (string, bool) {
		if rt.Name() == "" {
			asked++
		}
		return "", false
	}))
	b.RegisterType(anonTwoUses{})
	assert.Equal(t, 3, asked)
}

func TestSchemaTypeNameFuncNil(t *testing.T) {
	for _, v := range bothVersions {
		t.Run(v.String(), func(t *testing.T) {
			b := newTestBuilder(v, WithSchemaTypeNameFunc(nil))
			b.RegisterType(anonPet{})
			schemas := builtSchemas(t, b)
			assert.Equal(t, []string{"builder.anonPet"}, keysOf(schemas))
			assertInlineObject(t, schemas["builder.anonPet"].Properties["owner"], "email", "name")
		})
	}
}

func TestSchemaTypeNameFuncKeptByLaterNamingOptions(t *testing.T) {
	fn := func(reflect.Type) (string, bool) { return "FromTypeFunc", true }
	tests := []struct {
		name  string
		later BuilderOption
	}{
		{"strategy", WithSchemaNaming(SchemaNamingPascalCase)},
		{"template", WithSchemaNameTemplate(`{{.Type}}`)},
		{"function", WithSchemaNameFunc(sameName("FromFunc"))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := newTestBuilder(parser.OASVersion320, WithSchemaTypeNameFunc(fn), tt.later)
			assert.Equal(t, b.SchemaRef("FromTypeFunc"), b.RegisterType(anonPet{}).Ref)
		})
	}
}
