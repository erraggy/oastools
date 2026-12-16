package parser_test

import (
	"encoding/json"
	goast "go/ast"
	goparser "go/parser"
	"go/token"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"

	"github.com/erraggy/oastools/parser"
)

// pointerMarshalers returns, by type name, the MarshalYAML and MarshalJSON
// methods this package declares on a pointer receiver, read from its source.
func pointerMarshalers(t *testing.T) map[string][]string {
	t.Helper()
	entries, err := os.ReadDir(".")
	require.NoError(t, err)
	found := make(map[string][]string)
	fset := token.NewFileSet()
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := goparser.ParseFile(fset, name, nil, goparser.SkipObjectResolution)
		require.NoError(t, err)
		for _, decl := range file.Decls {
			fn, ok := decl.(*goast.FuncDecl)
			if !ok || fn.Recv == nil || (fn.Name.Name != "MarshalYAML" && fn.Name.Name != "MarshalJSON") {
				continue
			}
			star, ok := fn.Recv.List[0].Type.(*goast.StarExpr)
			if !ok {
				continue
			}
			typeName := star.X.(*goast.Ident).Name
			found[typeName] = append(found[typeName], fn.Name.Name)
		}
	}
	return found
}

// parserTypes returns every struct type reachable from the two document
// types, by name.
func parserTypes() map[string]reflect.Type {
	types := make(map[string]reflect.Type)
	var visit func(reflect.Type)
	visit = func(t reflect.Type) {
		for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice || t.Kind() == reflect.Map {
			t = t.Elem()
		}
		if t.Kind() != reflect.Struct || t.PkgPath() != reflect.TypeFor[parser.Schema]().PkgPath() {
			return
		}
		if _, seen := types[t.Name()]; seen {
			return
		}
		types[t.Name()] = t
		for i := range t.NumField() {
			visit(t.Field(i).Type)
		}
	}
	visit(reflect.TypeFor[parser.OAS3Document]())
	visit(reflect.TypeFor[parser.OAS2Document]())
	return types
}

// TestMarshalersWriteANilPointerAsNull calls every MarshalYAML and MarshalJSON
// declared on a pointer receiver with a nil receiver, as a blank map entry
// held in an any reaches it, and checks each writes null.
func TestMarshalersWriteANilPointerAsNull(t *testing.T) {
	types := parserTypes()
	marshalers := pointerMarshalers(t)
	require.NotEmpty(t, marshalers)
	for typeName, methods := range marshalers {
		typ, ok := types[typeName]
		require.Truef(t, ok, "%s is not reachable from a document type; add it to parserTypes", typeName)
		for _, method := range methods {
			t.Run(typeName+"."+method, func(t *testing.T) {
				nilPointer := reflect.Zero(reflect.PointerTo(typ))
				var out []reflect.Value
				require.NotPanics(t, func() { out = nilPointer.MethodByName(method).Call(nil) })
				require.True(t, out[1].IsNil(), "error")
				if method == "MarshalJSON" {
					assert.Equal(t, "null", string(out[0].Bytes()))
					written, err := json.Marshal(map[string]any{"k": nilPointer.Interface()})
					require.NoError(t, err)
					assert.JSONEq(t, `{"k": null}`, string(written))
					return
				}
				assert.True(t, out[0].IsNil())
				var written []byte
				require.NotPanics(t, func() {
					var err error
					written, err = yaml.Marshal(map[string]any{"k": nilPointer.Interface()})
					require.NoError(t, err)
				})
				assert.Equal(t, "k: null\n", string(written))
			})
		}
	}
}
