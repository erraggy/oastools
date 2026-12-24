package driftguard

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// deepEqualUses lists the functions that may call reflect.DeepEqual, with the
// reason. It compares by Go type, and a number's Go type says which decoder read
// it, so a value out of a document goes through equalutil.JSONEqual.
var deepEqualUses = map[string]string{
	"internal/equalutil/jsonvalue.go: equal": "the owner, for a value that is no number, list or object: a string, a date, a pointer, a struct",
	"parser/equals.go: equalSchemaType":      "a type that is no string or list, which no document gives",
	"parser/equals.go: equalSchemaOrBool":    "a value that is no schema or bool, which no document gives",
	"parser/equals.go: equalDocument":        "a document type the package does not know",
}

func TestDeepEqualIsNotUsedOnDocumentValues(t *testing.T) {
	const root = "../.."
	found := make(map[string]bool)
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if name := entry.Name(); path != root && (strings.HasPrefix(name, ".") || name == "testdata" || name == "examples") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		// The name the file knows reflect by, which it may have given itself.
		reflectName := ""
		for _, spec := range file.Imports {
			if spec.Path.Value == `"reflect"` {
				reflectName = "reflect"
				if spec.Name != nil {
					reflectName = spec.Name.Name
				}
			}
		}
		if reflectName == "" {
			return nil
		}
		assert.NotEqual(t, ".", reflectName, "%s imports reflect with a dot, which hides its calls", rel)
		for _, decl := range file.Decls {
			name := "package level"
			if fn, ok := decl.(*ast.FuncDecl); ok {
				name = fn.Name.Name
			}
			ast.Inspect(decl, func(n ast.Node) bool {
				if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Name == "DeepEqual" {
					if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == reflectName {
						found[filepath.ToSlash(rel)+": "+name] = true
					}
				}
				return true
			})
		}
		return nil
	})
	require.NoError(t, err)

	for use := range found {
		assert.Contains(t, deepEqualUses, use,
			"%s calls reflect.DeepEqual, which tells the int 1 of a YAML document from the float64 1 of a JSON one; "+
				"compare values from a document with equalutil.JSONEqual, or add the function here with the reason", use)
	}
	for use, reason := range deepEqualUses {
		assert.True(t, found[use], "%s no longer calls reflect.DeepEqual (%s); remove it here", use, reason)
	}
}
