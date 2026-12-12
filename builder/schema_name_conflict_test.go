package builder

import (
	"bufio"
	"bytes"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type conflictA struct {
	Alpha string `json:"alpha"`
}

type conflictB struct {
	Beta string `json:"beta"`
}

// conflictHolder uses conflictB three times.
type conflictHolder struct {
	One   conflictB  `json:"one"`
	Two   *conflictB `json:"two"`
	Three conflictB  `json:"three"`
}

// conflictPhantom never stores T, so instantiations whose type arguments
// share a name differ only in their package.
type conflictPhantom[T any] struct {
	ID int `json:"id"`
}

type conflictOuter struct {
	Self  *conflictOuter `json:"self"`
	Inner conflictInner  `json:"inner"`
}

type conflictInner struct {
	Value string `json:"value"`
}

const builderPkg = "github.com/erraggy/oastools/builder"

// buildErrs builds b for its version and returns the build error.
func buildErrs(t *testing.T, b *Builder) error {
	t.Helper()
	doc, err := buildDoc(b)
	require.Error(t, err)
	assert.Nil(t, doc)
	return err
}

func sameName(name string) SchemaNameFunc {
	return func(SchemaNameContext) string { return name }
}

func TestSchemaNameConflictRegisterTypeAs(t *testing.T) {
	for _, v := range bothVersions {
		t.Run(v.String(), func(t *testing.T) {
			b := newTestBuilder(v)
			b.RegisterTypeAs("Thing", conflictA{})
			ref := b.RegisterTypeAs("Thing", conflictB{})
			assert.Equal(t, b.SchemaRef("Thing"), ref.Ref)

			err := buildErrs(t, b)
			assert.Equal(t, "builder: schema Thing: name used by both "+
				builderPkg+".conflictA and "+builderPkg+".conflictB", err.Error())

			require.Contains(t, b.schemas, "Thing")
			assertInlineObject(t, b.schemas["Thing"], "alpha")
		})
	}
}

func TestSchemaNameConflictTypeNameFunc(t *testing.T) {
	for _, v := range bothVersions {
		t.Run(v.String(), func(t *testing.T) {
			b := newTestBuilder(v, WithSchemaTypeNameFunc(func(reflect.Type) (string, bool) { return "Thing", true }))
			b.RegisterType(conflictA{})
			b.RegisterType(conflictB{})

			err := buildErrs(t, b)
			assert.Equal(t, "builder: schema Thing: name used by both "+
				builderPkg+".conflictA and "+builderPkg+".conflictB", err.Error())
			assertInlineObject(t, b.schemas["Thing"], "alpha")
		})
	}
}

func TestSchemaNameConflictDerivedAndFallback(t *testing.T) {
	for _, v := range bothVersions {
		t.Run(v.String(), func(t *testing.T) {
			b := newTestBuilder(v)
			first := b.RegisterType(conflictPhantom[strings.Reader]{})
			second := b.RegisterType(conflictPhantom[bytes.Reader]{})
			third := b.RegisterType(conflictPhantom[bufio.Reader]{})

			fallback := "github.com_erraggy_oastools_builder_conflictPhantom_Reader_"
			assert.Equal(t, b.SchemaRef("builder.conflictPhantom_Reader_"), first.Ref)
			assert.Equal(t, b.SchemaRef(fallback), second.Ref)
			assert.Equal(t, b.SchemaRef(fallback), third.Ref)

			err := buildErrs(t, b)
			assert.Equal(t, "builder: schema "+fallback+": name used by both "+
				builderPkg+".conflictPhantom[bytes.Reader] and "+builderPkg+".conflictPhantom[bufio.Reader]",
				err.Error())
		})
	}
}

func TestSchemaNamesSeparatedByPackagePath(t *testing.T) {
	for _, v := range bothVersions {
		t.Run(v.String(), func(t *testing.T) {
			b := newTestBuilder(v)
			b.RegisterType(conflictPhantom[strings.Reader]{})
			b.RegisterType(conflictPhantom[bytes.Reader]{})
			assert.ElementsMatch(t, []string{
				"builder.conflictPhantom_Reader_",
				"github.com_erraggy_oastools_builder_conflictPhantom_Reader_",
			}, keysOf(builtSchemas(t, b)))
		})
	}
}

func TestSchemaNameConflictAnonymousStructs(t *testing.T) {
	for _, v := range bothVersions {
		t.Run(v.String(), func(t *testing.T) {
			b := newTestBuilder(v, WithSchemaTypeNameFunc(func(t reflect.Type) (string, bool) {
				return "Anon", t.Name() == ""
			}))
			b.RegisterType(anonPet{})

			err := buildErrs(t, b)
			assert.Equal(t, "builder: schema Anon: name used by both "+
				`struct { Name string "json:\"name\""; Email string "json:\"email\"" } and `+
				`struct { Vaccine string "json:\"vaccine\""; Date time.Time "json:\"date\"" }`,
				err.Error())
			assertInlineObject(t, b.schemas["Anon"], "name", "email")
		})
	}
}

func TestSchemaNameEmpty(t *testing.T) {
	tests := []struct {
		name string
		opt  BuilderOption
	}{
		{"type name function", WithSchemaTypeNameFunc(func(reflect.Type) (string, bool) { return "", true })},
		{"template", WithSchemaNameTemplate(`{{if false}}x{{end}}`)},
		{"name function", WithSchemaNameFunc(sameName(""))},
	}
	for _, tt := range tests {
		for _, v := range bothVersions {
			t.Run(tt.name+" "+v.String(), func(t *testing.T) {
				b := newTestBuilder(v, tt.opt)
				b.RegisterType(conflictA{})
				// A second use reports nothing more and is an empty schema.
				assert.Equal(t, &parser.Schema{}, b.RegisterType(conflictA{}))
				err := buildErrs(t, b)
				assert.Equal(t, "builder: schema: empty schema name for type "+builderPkg+".conflictA", err.Error())
				assert.NotContains(t, b.schemas, "")
			})
		}
	}
}

func TestSchemaNameSameTypeTwice(t *testing.T) {
	for _, v := range bothVersions {
		t.Run(v.String(), func(t *testing.T) {
			b := newTestBuilder(v)
			b.RegisterTypeAs("Thing", conflictA{})
			b.RegisterTypeAs("Thing", conflictA{})
			assert.Equal(t, []string{"Thing"}, keysOf(builtSchemas(t, b)))
		})
	}
}

func TestSchemaNameConflictReportedOncePerType(t *testing.T) {
	for _, v := range bothVersions {
		t.Run(v.String(), func(t *testing.T) {
			b := newTestBuilder(v, WithSchemaTypeNameFunc(func(t reflect.Type) (string, bool) {
				if t == reflect.TypeFor[conflictA]() || t == reflect.TypeFor[conflictB]() {
					return "Same", true
				}
				return "", false
			}))
			b.RegisterType(conflictA{})
			b.RegisterType(conflictHolder{})

			err := buildErrs(t, b)
			var errs BuilderErrors
			require.True(t, errors.As(err, &errs))
			assert.Len(t, errs, 1)

			holder := b.schemas["builder.conflictHolder"]
			require.NotNil(t, holder)
			for _, prop := range []string{"one", "two", "three"} {
				assert.Equal(t, b.SchemaRef("Same"), holder.Properties[prop].Ref, prop)
			}
		})
	}
}

func TestSchemaNameDecidedOnceForCircularType(t *testing.T) {
	for _, v := range bothVersions {
		t.Run(v.String(), func(t *testing.T) {
			b := newTestBuilder(v, WithSchemaNameFunc(sameName("Same")))
			ref := b.RegisterType(conflictOuter{})
			assert.Equal(t, b.SchemaRef("Same"), ref.Ref)

			schemas := builtSchemas(t, b)
			innerName := "github.com_erraggy_oastools_builder_conflictInner"
			assert.ElementsMatch(t, []string{"Same", innerName}, keysOf(schemas))
			outer := schemas["Same"]
			assertInlineObject(t, outer, "self", "inner")
			require.Contains(t, outer.Properties, "self")
			require.Contains(t, outer.Properties, "inner")
			assert.Equal(t, b.SchemaRef("Same"), outer.Properties["self"].Ref)
			assert.Equal(t, b.SchemaRef(innerName), outer.Properties["inner"].Ref)
			assertInlineObject(t, schemas[innerName], "value")
		})
	}
}

func TestBuildContextPackageWithoutPath(t *testing.T) {
	namer := newSchemaNamer()
	for _, typ := range []reflect.Type{reflect.TypeFor[int](), reflect.TypeFor[struct{ X int }]()} {
		ctx := namer.buildContext(typ)
		assert.Empty(t, ctx.Package, typ.String())
		assert.Empty(t, ctx.PackagePath, typ.String())
	}
}

func TestSchemaNameFoldedByDeduplicationCanBeRegisteredAgain(t *testing.T) {
	b := newTestBuilder(parser.OASVersion320)
	b.RegisterTypeAs("A", dedupeShapeA{})
	b.RegisterTypeAs("Z", dedupeShapeB{})
	b.DeduplicateSchemas() // Z into A
	assert.Equal(t, b.SchemaRef("Z"), b.RegisterTypeAs("Z", dedupeShapeInt{}).Ref)
	assert.Equal(t, b.SchemaRef("A"), b.RegisterType(dedupeShapeB{}).Ref)
	assert.ElementsMatch(t, []string{"A", "Z"}, keysOf(builtSchemas(t, b)))
}

func TestSchemaNameFoldedThenRegisteredAgainIsHeld(t *testing.T) {
	b := newTestBuilder(parser.OASVersion320)
	b.RegisterTypeAs("A", dedupeShapeA{})
	b.RegisterTypeAs("Z", dedupeShapeB{})
	b.DeduplicateSchemas() // Z into A
	b.RegisterTypeAs("Z", dedupeShapeInt{})
	b.RegisterTypeAs("Z", conflictA{})

	_, err := b.BuildOAS3()
	require.Error(t, err)
	assert.Equal(t, "builder: schema Z: name used by both "+
		builderPkg+".dedupeShapeInt and "+builderPkg+".conflictA", err.Error())
}

func TestRegisterTypeAsOutranksTypeNameFunc(t *testing.T) {
	for _, v := range bothVersions {
		t.Run(v.String(), func(t *testing.T) {
			b := newTestBuilder(v, WithSchemaTypeNameFunc(func(reflect.Type) (string, bool) { return "FromHook", true }))
			assert.Equal(t, b.SchemaRef("Explicit"), b.RegisterTypeAs("Explicit", conflictA{}).Ref)
			assert.Equal(t, b.SchemaRef("FromHook"), b.RegisterType(conflictB{}).Ref)
			assert.ElementsMatch(t, []string{"Explicit", "FromHook"}, keysOf(builtSchemas(t, b)))
		})
	}
}

func TestSchemaNameFoldedByDeduplicationStaysHeld(t *testing.T) {
	t.Run("a derived name falls back", func(t *testing.T) {
		b := newTestBuilder(parser.OASVersion320, WithSchemaNameFunc(func(ctx SchemaNameContext) string {
			if ctx.Type == "dedupeShapeInt" {
				return "dedupeShapeB"
			}
			return ctx.Type
		}))
		b.RegisterType(dedupeShapeA{})
		b.RegisterType(dedupeShapeB{})
		b.DeduplicateSchemas() // dedupeShapeB into dedupeShapeA
		other := b.RegisterType(dedupeShapeInt{})

		assert.Equal(t, b.SchemaRef("github.com_erraggy_oastools_builder_dedupeShapeInt"), other.Ref)
		assert.Equal(t, b.SchemaRef("dedupeShapeB"), b.RegisterType(dedupeShapeB{}).Ref)
		assert.ElementsMatch(t,
			[]string{"dedupeShapeA", "github.com_erraggy_oastools_builder_dedupeShapeInt"},
			keysOf(builtSchemas(t, b)))
	})

	t.Run("a type name function's name is refused", func(t *testing.T) {
		b := newTestBuilder(parser.OASVersion320, WithSchemaTypeNameFunc(func(rt reflect.Type) (string, bool) {
			if rt == reflect.TypeFor[dedupeShapeInt]() {
				return "dedupeShapeB", true
			}
			return rt.Name(), true
		}))
		b.RegisterType(dedupeShapeA{})
		b.RegisterType(dedupeShapeB{})
		b.DeduplicateSchemas() // dedupeShapeB into dedupeShapeA
		b.RegisterType(dedupeShapeInt{})

		_, err := b.BuildOAS3()
		require.Error(t, err)
		assert.Equal(t, "builder: schema dedupeShapeB: name used by both "+
			builderPkg+".dedupeShapeB and "+builderPkg+".dedupeShapeInt", err.Error())
	})
}

func TestSchemaNameFallbackDoesNotTakeAFoldedName(t *testing.T) {
	const fallback = "github.com_erraggy_oastools_builder_dedupeShapeInt"
	b := newTestBuilder(parser.OASVersion320, WithSchemaNameFunc(sameName("A")))
	b.RegisterTypeAs("A", dedupeShapeA{})
	b.RegisterTypeAs(fallback, dedupeShapeB{})
	b.DeduplicateSchemas() // the fallback name into A
	b.RegisterType(dedupeShapeInt{})

	_, err := b.BuildOAS3()
	require.Error(t, err)
	assert.Equal(t, "builder: schema "+fallback+": name used by both "+
		builderPkg+".dedupeShapeB and "+builderPkg+".dedupeShapeInt", err.Error())
}

func TestSchemaNameEmptyForAnonymousStruct(t *testing.T) {
	for _, v := range bothVersions {
		t.Run(v.String(), func(t *testing.T) {
			b := newTestBuilder(v, WithSchemaTypeNameFunc(func(reflect.Type) (string, bool) { return "", true }))
			b.RegisterType(struct {
				A int `json:"a"`
			}{})
			err := buildErrs(t, b)
			assert.Equal(t, `builder: schema: empty schema name for type struct { A int "json:\"a\"" }`, err.Error())
		})
	}
}

type conflictSelf struct {
	Next *conflictSelf `json:"next,omitempty"`
}

func TestRegisterTypeAsSelfReferenceUsesTheGivenName(t *testing.T) {
	for _, v := range bothVersions {
		t.Run(v.String(), func(t *testing.T) {
			b := newTestBuilder(v)
			assert.Equal(t, b.SchemaRef("TreeNode"), b.RegisterTypeAs("TreeNode", conflictSelf{}).Ref)
			schemas := builtSchemas(t, b)
			assert.Equal(t, []string{"TreeNode"}, keysOf(schemas))
			require.Contains(t, schemas["TreeNode"].Properties, "next")
			assert.Equal(t, b.SchemaRef("TreeNode"), schemas["TreeNode"].Properties["next"].Ref)
		})
	}
}
