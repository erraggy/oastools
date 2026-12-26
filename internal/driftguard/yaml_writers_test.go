package driftguard

import (
	"go/types"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/tools/go/packages"
)

// TestTheLibraryWritesOnlyHere fails for code of the main module outside its
// tests that writes YAML text with the library itself, in any version of it and
// under any import name: a use of a function in textWriters, or of a method of a
// yaml.Node that writes its value and reads the text back. The examples that are
// modules of their own are not looked at, and nor is a file the build for the
// system running the test leaves out, such as one with "//go:build windows".
//
// A child process lists the packages, and the test cache does not know what it
// read. The test therefore opens every directory of the module itself, so that a
// new or changed file is not answered from the cache.
func TestTheLibraryWritesOnlyHere(t *testing.T) {
	textWriters := map[string]bool{
		"Marshal": true, "Dump": true, "NewEncoder": true, "NewDumper": true, "Encode": true,
	}
	root := filepath.Join("..", "..")
	require.NoError(t, filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err == nil && entry.IsDir() && path != root && strings.HasPrefix(entry.Name(), ".") {
			return filepath.SkipDir
		}
		return err
	}))
	loaded, err := packages.Load(&packages.Config{
		Mode:       packages.NeedName | packages.NeedFiles | packages.NeedSyntax | packages.NeedTypes | packages.NeedTypesInfo | packages.NeedImports,
		Dir:        root,
		BuildFlags: []string{"-tags=integration,corpus"},
	}, "./...")
	require.NoError(t, err)
	require.Greater(t, len(loaded), 20)
	var found []string
	for _, pkg := range loaded {
		require.Empty(t, pkg.Errors)
		for identifier, object := range pkg.TypesInfo.Uses {
			function, ok := object.(*types.Func)
			if !ok || function.Pkg() == nil || !textWriters[function.Name()] ||
				!strings.HasPrefix(function.Pkg().Path(), "go.yaml.in/yaml/") {
				continue
			}
			file := filepath.Base(pkg.Fset.Position(identifier.Pos()).Filename)
			found = append(found, pkg.PkgPath+"/"+file+" "+function.Name())
		}
	}
	slices.Sort(found)
	assert.Equal(t, []string{"github.com/erraggy/oastools/internal/yamlutil/write.go Marshal"}, found,
		"write YAML text with yamlutil.Marshal, and make a node of a value with yamlutil.EncodeNode")
}
