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
// under any import name: a use of a function that writes text, or of a method of
// a yaml.Node that writes its value and reads the text back. The examples that are
// modules of their own are not looked at, and nor is a file the build for the
// system running the test leaves out, such as one with "//go:build windows".
func TestTheLibraryWritesOnlyHere(t *testing.T) {
	assert.Equal(t, []string{"github.com/erraggy/oastools/internal/yamlutil/write.go Marshal"},
		libraryUses(t, "Marshal", "Dump", "NewEncoder", "NewDumper", "Encode"),
		"write YAML text with yamlutil.Marshal, and make a node of a value with yamlutil.EncodeNode")
}

// TestTheLibraryReadsOnlyHere fails for code outside tests that hands YAML text
// to the library itself. Text from outside the process goes through
// yamlutil.ReadNode or yamlutil.Unmarshal, which refuse a document the library
// would spend far more on than its size. The uses listed here outside read.go
// read text oastools has just written, a tree ReadNode has passed (yamlutil.go)
// or the scenarios of the integration tests (loader.go).
func TestTheLibraryReadsOnlyHere(t *testing.T) {
	assert.Equal(t, []string{
		"github.com/erraggy/oastools/converter/ref_entries.go Unmarshal",
		"github.com/erraggy/oastools/integration/harness/loader.go NewDecoder",
		"github.com/erraggy/oastools/internal/yamlutil/read.go Load",
		"github.com/erraggy/oastools/internal/yamlutil/read.go NewLoader",
		"github.com/erraggy/oastools/internal/yamlutil/read.go Unmarshal",
		"github.com/erraggy/oastools/internal/yamlutil/write.go Unmarshal",
		"github.com/erraggy/oastools/internal/yamlutil/write.go Unmarshal",
		"github.com/erraggy/oastools/internal/yamlutil/yamlutil.go Load",
		"github.com/erraggy/oastools/parser/paths.go Unmarshal",
		"github.com/erraggy/oastools/validator/ref_index.go Unmarshal",
	}, libraryUses(t, "Unmarshal", "Load", "NewDecoder", "NewLoader"),
		"read YAML that comes from outside the process with yamlutil.ReadNode or yamlutil.Unmarshal")
}

// libraryUses returns each use of a function or method of the YAML library with
// one of the given names, as the file it is in and the name, sorted.
//
// A child process lists the packages, and the test cache does not know what it
// read. The test therefore opens every directory of the module itself, so that a
// new or changed file is not answered from the cache.
func libraryUses(t *testing.T, names ...string) []string {
	t.Helper()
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
			if !ok || function.Pkg() == nil || !slices.Contains(names, function.Name()) ||
				!strings.HasPrefix(function.Pkg().Path(), "go.yaml.in/yaml/") {
				continue
			}
			file := filepath.Base(pkg.Fset.Position(identifier.Pos()).Filename)
			found = append(found, pkg.PkgPath+"/"+file+" "+function.Name())
		}
	}
	slices.Sort(found)
	return found
}
