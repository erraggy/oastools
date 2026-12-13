package generator

import (
	goparser "go/parser"
	"go/token"
	"strings"
	"testing"

	"github.com/erraggy/oastools/internal/corpustest"
	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// corpusRefusal returns text the generator's error must contain for a document
// it refuses, or "" for a document it generates from.
func corpusRefusal(t *testing.T, spec corpustest.SpecInfo) string {
	t.Helper()
	if spec.Name == "Harbor" {
		// Two of its property names hold quote characters, which a json tag
		// cannot carry.
		return `property "'os.features'"`
	}
	parsed, err := parser.ParseWithOptions(parser.WithFilePath(spec.GetLocalPath()))
	require.NoError(t, err)
	if parsed.InvalidTypeError() != nil {
		return "value of the wrong type"
	}
	return ""
}

// TestCorpus_Generate tests code generation for all non-large corpus specifications.
// This test ensures generated code is valid Go syntax by parsing it.
func TestCorpus_Generate(t *testing.T) {
	specs := corpustest.GetParseableSpecs(false) // Exclude large specs and specs with parsing issues

	for _, spec := range specs {
		t.Run(spec.Name, func(t *testing.T) {
			corpustest.SkipIfNotCached(t, spec)

			g := New()
			g.PackageName = "testpkg"
			g.GenerateClient = true
			g.GenerateServer = true
			g.GenerateTypes = true
			g.UsePointers = true

			result, err := g.Generate(spec.GetLocalPath())
			if refusal := corpusRefusal(t, spec); refusal != "" {
				require.ErrorContains(t, err, refusal)
				return
			}
			require.NoError(t, err, "Generation should complete for %s", spec.Name)
			require.NotNil(t, result)

			// Verify we generated files
			assert.NotEmpty(t, result.Files, "%s should generate files", spec.Name)

			// Verify generated code is valid Go syntax
			fset := token.NewFileSet()
			for _, file := range result.Files {
				// Skip non-Go files (README.md, etc.)
				if !strings.HasSuffix(file.Name, ".go") {
					continue
				}
				_, err := goparser.ParseFile(fset, file.Name, file.Content, goparser.AllErrors)
				assert.NoError(t, err, "%s: generated %s should be valid Go syntax", spec.Name, file.Name)
			}

			// Check for critical issues
			assert.False(t, result.HasCriticalIssues(),
				"%s should not have critical generation issues", spec.Name)

			t.Logf("%s: Types=%d, Operations=%d, Files=%d, Issues=%d",
				spec.Name, result.GeneratedTypes, result.GeneratedOperations,
				len(result.Files), len(result.Issues))
		})
	}
}

// TestCorpus_GenerateTypesOnly tests type generation for corpus specs.
func TestCorpus_GenerateTypesOnly(t *testing.T) {
	specs := corpustest.GetParseableSpecs(false)

	for _, spec := range specs {
		t.Run(spec.Name+"_TypesOnly", func(t *testing.T) {
			corpustest.SkipIfNotCached(t, spec)

			result, err := GenerateWithOptions(
				WithFilePath(spec.GetLocalPath()),
				WithPackageName("testpkg"),
				WithTypes(true),
				WithClient(false),
				WithServer(false),
				WithPointers(true),
			)
			if refusal := corpusRefusal(t, spec); refusal != "" {
				require.ErrorContains(t, err, refusal)
				return
			}
			require.NoError(t, err)

			// Should have types.go
			typesFile := result.GetFile("types.go")
			require.NotNil(t, typesFile, "%s should generate types.go", spec.Name)

			// Verify valid Go syntax
			fset := token.NewFileSet()
			_, err = goparser.ParseFile(fset, "types.go", typesFile.Content, goparser.AllErrors)
			assert.NoError(t, err, "%s: types.go should be valid Go syntax", spec.Name)

			t.Logf("%s: Generated %d types", spec.Name, result.GeneratedTypes)
		})
	}
}

// TestCorpus_GenerateClient tests client generation for corpus specs.
func TestCorpus_GenerateClient(t *testing.T) {
	// Test a selection of OAS 3.x specs for client generation
	specNames := []string{"Discord", "GitHub", "Asana"}

	for _, name := range specNames {
		spec := corpustest.GetByName(name)
		require.NotNil(t, spec, "Spec %s should exist in corpus", name)

		t.Run(spec.Name+"_Client", func(t *testing.T) {
			corpustest.SkipIfNotCached(t, *spec)
			corpustest.SkipIfHasParsingIssues(t, *spec)

			result, err := GenerateWithOptions(
				WithFilePath(spec.GetLocalPath()),
				WithPackageName("testpkg"),
				WithClient(true),
				WithTypes(true),
				WithPointers(true),
			)
			require.NoError(t, err)

			// Should have client.go and types.go
			clientFile := result.GetFile("client.go")
			require.NotNil(t, clientFile, "%s should generate client.go", spec.Name)

			// Verify valid Go syntax
			fset := token.NewFileSet()
			_, err = goparser.ParseFile(fset, "client.go", clientFile.Content, goparser.AllErrors)
			assert.NoError(t, err, "%s: client.go should be valid Go syntax", spec.Name)

			t.Logf("%s: Generated %d operations", spec.Name, result.GeneratedOperations)
		})
	}
}

// TestCorpus_OAS2Generation tests generation for OAS 2.0 (Swagger) specs.
func TestCorpus_OAS2Generation(t *testing.T) {
	spec := corpustest.GetByName("Petstore")
	require.NotNil(t, spec, "Petstore spec should exist in corpus")
	corpustest.SkipIfNotCached(t, *spec)

	result, err := GenerateWithOptions(
		WithFilePath(spec.GetLocalPath()),
		WithPackageName("petstore"),
		WithClient(true),
		WithServer(true),
		WithTypes(true),
	)
	require.NoError(t, err)

	// Verify all generated files are valid Go
	fset := token.NewFileSet()
	for _, file := range result.Files {
		// Skip non-Go files (README.md, etc.)
		if !strings.HasSuffix(file.Name, ".go") {
			continue
		}
		_, err := goparser.ParseFile(fset, file.Name, file.Content, goparser.AllErrors)
		assert.NoError(t, err, "Petstore: %s should be valid Go syntax", file.Name)
	}

	assert.False(t, result.HasCriticalIssues(),
		"Petstore should not have critical generation issues")

	t.Logf("Petstore OAS 2.0: Types=%d, Operations=%d",
		result.GeneratedTypes, result.GeneratedOperations)
}

// TestCorpus_OAS31Generation tests generation for OAS 3.1.0 specs.
func TestCorpus_OAS31Generation(t *testing.T) {
	spec := corpustest.GetByName("Discord")
	require.NotNil(t, spec, "Discord spec should exist in corpus")
	corpustest.SkipIfNotCached(t, *spec)

	result, err := GenerateWithOptions(
		WithFilePath(spec.GetLocalPath()),
		WithPackageName("discord"),
		WithClient(true),
		WithServer(true),
		WithTypes(true),
		WithPointers(true),
	)
	require.NoError(t, err)

	// Verify all generated files are valid Go
	fset := token.NewFileSet()
	for _, file := range result.Files {
		// Skip non-Go files (README.md, etc.)
		if !strings.HasSuffix(file.Name, ".go") {
			continue
		}
		_, err := goparser.ParseFile(fset, file.Name, file.Content, goparser.AllErrors)
		assert.NoError(t, err, "Discord: %s should be valid Go syntax", file.Name)
	}

	assert.False(t, result.HasCriticalIssues(),
		"Discord should not have critical generation issues")

	t.Logf("Discord OAS 3.1.0: Types=%d, Operations=%d",
		result.GeneratedTypes, result.GeneratedOperations)
}
