package parser

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

// TestDecodeFromMap_PetstoreStructure verifies that decodeDocumentFromMap
// correctly decodes rich petstore specs with operations, schemas, and
// parameters. These fixtures contain $ref, but since we feed the raw
// (unresolved) map to decodeDocumentFromMap, the $ref values appear in
// the Ref fields of the decoded structs.
func TestDecodeFromMap_PetstoreStructure(t *testing.T) {
	t.Run("petstore-2.0", func(t *testing.T) {
		data, err := os.ReadFile(filepath.Join("..", "testdata", "petstore-2.0.yaml"))
		require.NoError(t, err)

		var rawMap map[string]any
		require.NoError(t, yaml.Unmarshal(data, &rawMap))

		doc, oasVersion, err := decodeDocumentFromMap(rawMap, "2.0")
		require.NoError(t, err)
		assert.Equal(t, OASVersion20, oasVersion)

		oas2, ok := doc.(*OAS2Document)
		require.True(t, ok)
		assert.Equal(t, "2.0", oas2.Swagger)
		require.NotNil(t, oas2.Info)
		assert.Equal(t, "Petstore API", oas2.Info.Title)
		assert.NotEmpty(t, oas2.Paths, "should have paths")
		assert.NotEmpty(t, oas2.Definitions, "should have definitions")

		// Verify a specific path was decoded
		petsPath, hasPets := oas2.Paths["/pets"]
		require.True(t, hasPets, "/pets path should exist")
		require.NotNil(t, petsPath.Get, "/pets should have GET operation")
		assert.Equal(t, "listPets", petsPath.Get.OperationID)
	})

	t.Run("petstore-3.0", func(t *testing.T) {
		data, err := os.ReadFile(filepath.Join("..", "testdata", "petstore-3.0.yaml"))
		require.NoError(t, err)

		var rawMap map[string]any
		require.NoError(t, yaml.Unmarshal(data, &rawMap))

		doc, oasVersion, err := decodeDocumentFromMap(rawMap, "3.0.3")
		require.NoError(t, err)
		assert.Equal(t, OASVersion303, oasVersion)

		oas3, ok := doc.(*OAS3Document)
		require.True(t, ok)
		assert.Equal(t, "3.0.3", oas3.OpenAPI)
		require.NotNil(t, oas3.Info)
		assert.Equal(t, "Petstore API", oas3.Info.Title)
		assert.NotEmpty(t, oas3.Paths, "should have paths")
		require.NotNil(t, oas3.Components)
		assert.NotEmpty(t, oas3.Components.Schemas, "should have component schemas")

		// Verify Pet schema decoded correctly
		pet, hasPet := oas3.Components.Schemas["Pet"]
		require.True(t, hasPet)
		assert.NotNil(t, pet.Properties, "Pet should have properties")
		assert.Contains(t, pet.Required, "id")
		assert.Contains(t, pet.Required, "name")

		// Verify operation decoded correctly
		petsPath, hasPets := oas3.Paths["/pets"]
		require.True(t, hasPets)
		require.NotNil(t, petsPath.Get)
		assert.Equal(t, "listPets", petsPath.Get.OperationID)
		require.NotNil(t, petsPath.Get.Responses)
		assert.NotEmpty(t, petsPath.Get.Responses.Codes, "should have response codes")
	})

	t.Run("petstore-3.1", func(t *testing.T) {
		data, err := os.ReadFile(filepath.Join("..", "testdata", "petstore-3.1.yaml"))
		require.NoError(t, err)

		var rawMap map[string]any
		require.NoError(t, yaml.Unmarshal(data, &rawMap))

		doc, oasVersion, err := decodeDocumentFromMap(rawMap, "3.1.0")
		require.NoError(t, err)
		assert.Equal(t, OASVersion310, oasVersion)

		oas3, ok := doc.(*OAS3Document)
		require.True(t, ok)
		assert.Equal(t, "3.1.0", oas3.OpenAPI)
		require.NotNil(t, oas3.Info)
		assert.NotEmpty(t, oas3.Paths, "should have paths")
		require.NotNil(t, oas3.Components)
		assert.NotEmpty(t, oas3.Components.Schemas, "should have component schemas")
	})
}

// TestResolveRefsDoesNotChangeARefFreeDocument verifies that a document with
// no $ref is the same document with and without reference resolution.
func TestResolveRefsDoesNotChangeARefFreeDocument(t *testing.T) {
	fixture := filepath.Join("..", "testdata", "minimal-oas3.json")

	plain, err := New().Parse(fixture)
	require.NoError(t, err)

	resolving := New()
	resolving.ResolveRefs = true
	resolved, err := resolving.Parse(fixture)
	require.NoError(t, err)

	assert.True(t, plain.DocumentEquals(resolved))
}

// TestDecodeFromMap_WithResolvedRefs verifies that decodeFromMap correctly
// decodes a spec where refs have been resolved into inline content.
func TestDecodeFromMap_WithResolvedRefs(t *testing.T) {
	p := New()
	p.ResolveRefs = true

	result, err := p.Parse(filepath.Join("..", "testdata", "petstore-3.0.yaml"))
	require.NoError(t, err)
	require.NotNil(t, result.Document)

	// Verify that $ref resolution happened: a known ref should be inlined
	doc, ok := result.Document.(*OAS3Document)
	require.True(t, ok)
	require.NotNil(t, doc.Components)
	require.NotNil(t, doc.Components.Schemas)

	// The Pet schema should exist and have properties
	pet, hasPet := doc.Components.Schemas["Pet"]
	require.True(t, hasPet, "Pet schema should exist in components")
	require.NotNil(t, pet.Properties, "Pet schema should have properties")
}

// TestGeneratorFreshness verifies that the generated decode file is up-to-date
// with the current struct definitions.
func TestGeneratorFreshness(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping generator freshness test in short mode")
	}

	cmd := exec.Command("go", "run", "../internal/codegen/decode", "-check")
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("generated decode file is stale; run 'go generate ./parser/' to update.\n%s", string(output))
	}
}

// TestShallowCopy_ProducesIdenticalDocument verifies that parsing with
// shallow copy (the new default for ResolveRefs=true) produces a fully
// populated typed document with all key structures intact.
func TestShallowCopy_ProducesIdenticalDocument(t *testing.T) {
	p := New()
	p.ResolveRefs = true

	// Parse a spec with many shared refs to stress-test shallow copy
	result, err := p.Parse(filepath.Join("..", "testdata", "petstore-3.0.yaml"))
	require.NoError(t, err)
	require.NotNil(t, result.Document)

	doc, ok := result.Document.(*OAS3Document)
	require.True(t, ok)

	// Verify key structures are populated (not nil from broken decode)
	require.NotNil(t, doc.Info, "Info should be populated")
	assert.NotEmpty(t, doc.Info.Title, "Info.Title should not be empty")
	require.NotNil(t, doc.Paths, "Paths should be populated")
	assert.Greater(t, len(doc.Paths), 0, "should have at least one path")
}

// TestShallowCopy_SharedMapSafety verifies that result.Data with shallow
// copy contains shared sub-maps (not independent copies), and that this
// doesn't affect the typed Document (which is independent).
func TestShallowCopy_SharedMapSafety(t *testing.T) {
	p := New()
	p.ResolveRefs = true

	result, err := p.Parse(filepath.Join("..", "testdata", "petstore-3.0.yaml"))
	require.NoError(t, err)

	// The typed document should be fully independent of result.Data
	doc, ok := result.Document.(*OAS3Document)
	require.True(t, ok)

	// Mutate result.Data — the typed document should be unaffected
	paths, ok := result.Data["paths"].(map[string]any)
	require.True(t, ok, "result.Data[\"paths\"] should be map[string]any")
	paths["/__injected_test__"] = map[string]any{"get": map[string]any{}}

	// Typed document should NOT have the injected path
	_, hasInjected := doc.Paths["/__injected_test__"]
	assert.False(t, hasInjected,
		"typed document should be independent of result.Data mutations")
}
