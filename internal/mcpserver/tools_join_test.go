package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/erraggy/oastools/joiner"
	"github.com/erraggy/oastools/parser"
	"github.com/erraggy/oastools/validator"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const joinSpecA = `openapi: "3.0.0"
info:
  title: Spec A
  version: "1.0.0"
paths:
  /users:
    get:
      operationId: listUsers
      responses:
        "200":
          description: OK
components:
  schemas:
    User:
      type: object
      properties:
        id:
          type: integer
        name:
          type: string
`

const joinSpecB = `openapi: "3.0.0"
info:
  title: Spec B
  version: "1.0.0"
paths:
  /orders:
    get:
      operationId: listOrders
      responses:
        "200":
          description: OK
components:
  schemas:
    Order:
      type: object
      properties:
        id:
          type: integer
        total:
          type: number
`

func TestJoinTool_TwoSpecs(t *testing.T) {
	input := joinInput{
		Specs: []specInput{
			{Content: joinSpecA},
			{Content: joinSpecB},
		},
	}
	_, output, err := handleJoin(context.Background(), &mcp.CallToolRequest{}, input)
	require.NoError(t, err)

	assert.Equal(t, 2, output.SpecCount)
	assert.Contains(t, output.Version, "3.0")
	assert.Equal(t, 2, output.PathCount, "merged document should have 2 paths")
	assert.Equal(t, 2, output.SchemaCount, "merged document should have 2 schemas")
	assert.NotEmpty(t, output.Document, "document should be returned inline")
	assert.Empty(t, output.WrittenTo)

	// The merged document should contain paths and schemas from both specs.
	assert.Contains(t, output.Document, "/users")
	assert.Contains(t, output.Document, "/orders")
	assert.Contains(t, output.Document, "User")
	assert.Contains(t, output.Document, "Order")

	assert.Contains(t, output.Summary, "Joined 2 specs")
	assert.Contains(t, output.Summary, "2 paths")
	assert.Contains(t, output.Summary, "2 schemas")
}

func TestJoinTool_OutputFile(t *testing.T) {
	dir := t.TempDir()
	outPath := filepath.Join(dir, "merged.yaml")

	input := joinInput{
		Specs: []specInput{
			{Content: joinSpecA},
			{Content: joinSpecB},
		},
		Output: outPath,
	}
	_, output, err := handleJoin(context.Background(), &mcp.CallToolRequest{}, input)
	require.NoError(t, err)

	assert.Equal(t, outPath, output.WrittenTo)
	assert.Empty(t, output.Document, "document should not be inline when written to file")

	// Verify the file was written and contains the merged spec.
	data, err := os.ReadFile(outPath)
	require.NoError(t, err)
	content := string(data)
	assert.Contains(t, content, "/users")
	assert.Contains(t, content, "/orders")
	assert.Contains(t, content, "Spec A")
}

func TestJoinTool_TooFewSpecs(t *testing.T) {
	input := joinInput{
		Specs: []specInput{
			{Content: joinSpecA},
		},
	}
	result, output, err := handleJoin(context.Background(), &mcp.CallToolRequest{}, input)
	require.NoError(t, err)
	assert.NotNil(t, result)
	assert.True(t, result.IsError)
	assert.Empty(t, output.Document)
}

func TestJoinTool_InvalidSpec(t *testing.T) {
	input := joinInput{
		Specs: []specInput{
			{Content: joinSpecA},
			{Content: "not valid yaml: ["},
		},
	}
	result, output, err := handleJoin(context.Background(), &mcp.CallToolRequest{}, input)
	require.NoError(t, err)
	assert.NotNil(t, result)
	assert.True(t, result.IsError)
	assert.Empty(t, output.Document)
}

func TestJoinTool_PathCollisionFail(t *testing.T) {
	// Both specs define /users, which should fail with "fail" path strategy.
	specWithUsers := `openapi: "3.0.0"
info:
  title: Another Users Spec
  version: "1.0.0"
paths:
  /users:
    post:
      operationId: createUser
      responses:
        "201":
          description: Created
`
	input := joinInput{
		Specs: []specInput{
			{Content: joinSpecA},
			{Content: specWithUsers},
		},
		PathStrategy: "fail",
	}
	result, output, err := handleJoin(context.Background(), &mcp.CallToolRequest{}, input)
	require.NoError(t, err)
	assert.NotNil(t, result)
	assert.True(t, result.IsError)
	assert.Empty(t, output.Document)
}

func TestJoinTool_PathCollisionAcceptLeft(t *testing.T) {
	specWithUsers := `openapi: "3.0.0"
info:
  title: Another Users Spec
  version: "1.0.0"
paths:
  /users:
    post:
      operationId: createUser
      responses:
        "201":
          description: Created
`
	input := joinInput{
		Specs: []specInput{
			{Content: joinSpecA},
			{Content: specWithUsers},
		},
		PathStrategy: "accept-left",
	}
	_, output, err := handleJoin(context.Background(), &mcp.CallToolRequest{}, input)
	require.NoError(t, err)

	assert.Equal(t, 2, output.SpecCount)
	assert.NotEmpty(t, output.Document)
	assert.Contains(t, output.Document, "/users")
}

func TestJoinTool_NoSpecs(t *testing.T) {
	input := joinInput{
		Specs: []specInput{},
	}
	result, output, err := handleJoin(context.Background(), &mcp.CallToolRequest{}, input)
	require.NoError(t, err)
	assert.NotNil(t, result)
	assert.True(t, result.IsError)
	assert.Empty(t, output.Document)
}

func TestJoinTool_InvalidOutputPath(t *testing.T) {
	input := joinInput{
		Specs: []specInput{
			{Content: joinSpecA},
			{Content: joinSpecB},
		},
		Output: "/nonexistent/dir/file.yaml",
	}
	result, output, err := handleJoin(context.Background(), &mcp.CallToolRequest{}, input)
	require.NoError(t, err)
	assert.NotNil(t, result)
	assert.True(t, result.IsError)
	assert.Empty(t, output.WrittenTo)
}

func TestHandleJoin_ConfigDefaults(t *testing.T) {
	specCache.reset()
	origCfg := cfg
	cfg = &serverConfig{
		CacheEnabled:       true,
		CacheMaxSize:       10,
		CacheFileTTL:       15 * time.Minute,
		CacheURLTTL:        5 * time.Minute,
		CacheContentTTL:    15 * time.Minute,
		CacheSweepInterval: 60 * time.Second,
		WalkLimit:          100,
		WalkDetailLimit:    25,
		JoinPathStrategy:   "accept-left",
		JoinSchemaStrategy: "accept-left",
		MaxInlineSize:      10 * 1024 * 1024,
		MaxJoinSpecs:       20,
	}
	t.Cleanup(func() { cfg = origCfg })

	// Use specs with a path collision (/users) to prove the config default
	// strategy (accept-left) is applied. Without it, the join would fail.
	specWithUsers := `openapi: "3.0.0"
info:
  title: Another Users Spec
  version: "1.0.0"
paths:
  /users:
    post:
      operationId: createUser
      responses:
        "201":
          description: Created
`
	input := joinInput{
		Specs: []specInput{
			{Content: joinSpecA},     // defines /users (GET)
			{Content: specWithUsers}, // also defines /users (POST)
		},
	}

	// With cfg.JoinPathStrategy="accept-left", the collision should resolve
	// using the left spec's /users rather than failing.
	_, output, err := handleJoin(context.Background(), &mcp.CallToolRequest{}, input)
	require.NoError(t, err)
	assert.Greater(t, output.PathCount, 0, "join should succeed with config default strategy")
	assert.NotEmpty(t, output.Document, "document should be returned inline")
	assert.Contains(t, output.Document, "/users")
}

func TestJoinTool_MissingSpecInput(t *testing.T) {
	input := joinInput{
		Specs: []specInput{
			{Content: joinSpecA},
			{}, // No file, url, or content
		},
	}
	result, output, err := handleJoin(context.Background(), &mcp.CallToolRequest{}, input)
	require.NoError(t, err)
	assert.NotNil(t, result)
	assert.True(t, result.IsError)
	assert.Empty(t, output.Document)
}

func TestJoinTool_SpecsLimit(t *testing.T) {
	specCache.reset()
	origCfg := cfg
	cfg = &serverConfig{
		CacheEnabled:       true,
		CacheMaxSize:       100,
		CacheFileTTL:       15 * time.Minute,
		CacheURLTTL:        5 * time.Minute,
		CacheContentTTL:    15 * time.Minute,
		CacheSweepInterval: 60 * time.Second,
		WalkLimit:          100,
		WalkDetailLimit:    25,
		MaxInlineSize:      10 * 1024 * 1024,
		MaxJoinSpecs:       5, // Low limit for testing.
	}
	t.Cleanup(func() { cfg = origCfg })

	// Create 6 unique specs, exceeding the limit of 5.
	specs := make([]specInput, 6)
	for i := range specs {
		specs[i] = specInput{Content: fmt.Sprintf(`openapi: "3.0.0"
info:
  title: "Spec %d"
  version: "1.0"
paths:
  /path%d:
    get:
      operationId: op%d
      responses:
        "200":
          description: OK
`, i, i, i)}
	}
	input := joinInput{Specs: specs}
	result, _, err := handleJoin(context.Background(), &mcp.CallToolRequest{}, input)
	require.NoError(t, err)
	require.NotNil(t, result)
	assert.True(t, result.IsError)
	text := result.Content[0].(*mcp.TextContent).Text
	assert.Contains(t, text, "too many specs")
}

func TestJoinTool_SpecsLimitDefault(t *testing.T) {
	// Verify that 21 specs exceed the default limit of 20.
	specs := make([]specInput, 21)
	for i := range specs {
		specs[i] = specInput{Content: fmt.Sprintf(`openapi: "3.0.0"
info:
  title: "Spec %d"
  version: "1.0"
paths:
  /path%d:
    get:
      operationId: op%d
      responses:
        "200":
          description: OK
`, i, i, i)}
	}
	input := joinInput{Specs: specs}
	result, _, err := handleJoin(context.Background(), &mcp.CallToolRequest{}, input)
	require.NoError(t, err)
	require.NotNil(t, result)
	assert.True(t, result.IsError)
	text := result.Content[0].(*mcp.TextContent).Text
	assert.Contains(t, text, "too many specs")
}

func TestJoinTool_InvalidPathStrategy(t *testing.T) {
	specs := []specInput{
		{Content: joinSpecA},
		{Content: joinSpecB},
	}
	input := joinInput{
		Specs:        specs,
		PathStrategy: "invalid-strategy",
	}
	result, _, err := handleJoin(context.Background(), &mcp.CallToolRequest{}, input)
	require.NoError(t, err)
	require.NotNil(t, result)
	assert.True(t, result.IsError)
	text := result.Content[0].(*mcp.TextContent).Text
	assert.Contains(t, text, "invalid path_strategy")
}

func TestJoinTool_InvalidSchemaStrategy(t *testing.T) {
	specs := []specInput{
		{Content: joinSpecA},
		{Content: joinSpecB},
	}
	input := joinInput{
		Specs:          specs,
		SchemaStrategy: "bogus",
	}
	result, _, err := handleJoin(context.Background(), &mcp.CallToolRequest{}, input)
	require.NoError(t, err)
	require.NotNil(t, result)
	assert.True(t, result.IsError)
	text := result.Content[0].(*mcp.TextContent).Text
	assert.Contains(t, text, "invalid schema_strategy")
}

// A mistyped deduplication field is refused before any spec is resolved, so a
// spec given as a URL is never fetched to serve an input error.
func TestJoinTool_InvalidDeduplicationFields(t *testing.T) {
	tests := map[string]struct {
		input joinInput
		want  string
	}{
		"scope": {
			input: joinInput{DedupScope: "declared-only"},
			want:  "invalid dedup_scope",
		},
		"mode": {
			input: joinInput{DedupMode: "reference"},
			want:  "invalid dedup_mode",
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			tc.input.Specs = []specInput{{Content: joinSpecA}, {Content: joinSpecB}}
			result, _, err := handleJoin(context.Background(), &mcp.CallToolRequest{}, tc.input)
			require.NoError(t, err)
			require.NotNil(t, result)
			assert.True(t, result.IsError)
			assert.Contains(t, result.Content[0].(*mcp.TextContent).Text, tc.want)
		})
	}
}

// joinSpecLabel and joinSpecTag declare one shape under two names, so semantic
// deduplication has a group to consolidate. Label is declared first.
const joinSpecLabel = `openapi: "3.0.0"
info:
  title: Labels
  version: "1.0.0"
paths:
  /labels:
    get:
      operationId: listLabels
      responses:
        "200":
          description: OK
          content:
            application/json:
              schema:
                $ref: "#/components/schemas/Label"
components:
  schemas:
    Label:
      type: object
      properties:
        name:
          type: string
`

const joinSpecTag = `openapi: "3.0.0"
info:
  title: Tags
  version: "1.0.0"
paths:
  /tags:
    get:
      operationId: listTags
      responses:
        "200":
          description: OK
          content:
            application/json:
              schema:
                $ref: "#/components/schemas/Tag"
components:
  schemas:
    Tag:
      type: object
      properties:
        name:
          type: string
`

// The mode reaches the joiner: Tag survives as a $ref to Label rather than
// being removed, which the default would have done.
func TestJoinTool_PointerDeduplicationMode(t *testing.T) {
	input := joinInput{
		Specs:         []specInput{{Content: joinSpecLabel}, {Content: joinSpecTag}},
		SemanticDedup: true,
		DedupMode:     string(joiner.DeduplicationModePointer),
	}
	result, output, err := handleJoin(context.Background(), &mcp.CallToolRequest{}, input)
	require.NoError(t, err)
	assert.Nil(t, result, "nil means success in this handler pattern")
	assert.Equal(t, 2, output.SchemaCount, "both names survive")
	assert.Contains(t, output.Document, "Tag:")
	assert.Contains(t, output.Document, "#/components/schemas/Label")

	// The default removes Tag instead, which is what makes the mode observable.
	input.DedupMode = ""
	_, output, err = handleJoin(context.Background(), &mcp.CallToolRequest{}, input)
	require.NoError(t, err)
	assert.Equal(t, 1, output.SchemaCount)
}

func TestJoinTool_ValidStrategiesAccepted(t *testing.T) {
	specs := []specInput{
		{Content: joinSpecA},
		{Content: joinSpecB},
	}
	// "accept-left" and "deduplicate" are valid strategies.
	input := joinInput{
		Specs:          specs,
		PathStrategy:   "accept-left",
		SchemaStrategy: "deduplicate",
	}
	result, output, err := handleJoin(context.Background(), &mcp.CallToolRequest{}, input)
	require.NoError(t, err)
	// Should not be an error result (nil means success in this handler pattern).
	assert.Nil(t, result)
	assert.NotEmpty(t, output.Document)
}

func TestJoinTool_CountsTheWarningsItLeavesOut(t *testing.T) {
	// Each document holds one path of 4 MiB, and each warning is located by the
	// whole path, so the 19 collisions are over the default limit on their size.
	const documents, collisions = 20, 19
	doc := "openapi: 3.0.3\ninfo: {title: t, version: '1'}\npaths:\n  /" + strings.Repeat("a", 4<<20) +
		": {get: {responses: {'200': {description: ok}}}}\n"
	input := joinInput{PathStrategy: "accept-left", Output: filepath.Join(t.TempDir(), "joined.yaml")}
	for range documents {
		input.Specs = append(input.Specs, specInput{Content: doc})
	}
	_, output, err := handleJoin(context.Background(), &mcp.CallToolRequest{}, input)
	require.NoError(t, err)
	assert.Equal(t, collisions, output.CollisionCount)
	assert.GreaterOrEqual(t, output.WarningCount, collisions)
	assert.Positive(t, output.OmittedWarnings)
	assert.Len(t, output.Warnings, output.WarningCount-output.OmittedWarnings)
	assert.Contains(t, output.Summary, fmt.Sprintf("%d warnings", output.WarningCount))

	// Nothing is said of omitted warnings when there are none.
	_, output, err = handleJoin(context.Background(), &mcp.CallToolRequest{}, joinInput{Specs: []specInput{{Content: joinSpecA}, {Content: joinSpecB}}})
	require.NoError(t, err)
	assert.Zero(t, output.OmittedWarnings)
	assert.Len(t, output.Warnings, output.WarningCount)
	text, err := json.Marshal(output)
	require.NoError(t, err)
	assert.NotContains(t, string(text), "omitted")
}

// inlinePetSpec is a document with one path and a Pet schema of the given type.
func inlinePetSpec(path, petType string) specInput {
	return specInput{Content: fmt.Sprintf(`openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  %s:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {$ref: "#/components/schemas/Pet"}
components:
  schemas:
    Pet: {type: %s}
`, path, petType)}
}

// Each inline document is named by its place in specs, so that a message can say
// which one it is about.
func TestJoinTool_NamesInlineDocuments(t *testing.T) {
	t.Run("collision", func(t *testing.T) {
		// The first and the last are one text, which the cache holds once.
		result, _, err := handleJoin(context.Background(), nil, joinInput{
			Specs:        []specInput{inlinePetSpec("/a", "string"), inlinePetSpec("/b", "string"), inlinePetSpec("/a", "string")},
			PathStrategy: "fail",
		})
		require.NoError(t, err)
		require.NotNil(t, result)
		text := result.Content[0].(*mcp.TextContent).Text
		assert.Contains(t, text, "First defined in:  specs_0 at paths./a")
		assert.Contains(t, text, "Also defined in:   specs_2 at paths./a")
	})

	t.Run("rename", func(t *testing.T) {
		result, output, err := handleJoin(context.Background(), nil, joinInput{
			Specs:          []specInput{inlinePetSpec("/a", "string"), inlinePetSpec("/b", "integer"), inlinePetSpec("/c", "boolean")},
			SchemaStrategy: "rename-right",
		})
		require.NoError(t, err)
		require.Nil(t, result)
		assert.Equal(t, []joinWarning{
			{Message: "schema 'Pet' from specs_1 renamed to 'Pet_specs_1'"},
			{Message: "schema 'Pet' from specs_2 renamed to 'Pet_specs_2'"},
		}, output.Warnings)

		joined, err := parser.ParseWithOptions(parser.WithBytes([]byte(output.Document)))
		require.NoError(t, err)
		valid, err := validator.ValidateWithOptions(validator.WithParsed(*joined))
		require.NoError(t, err)
		assert.Empty(t, valid.Errors)
	})

	t.Run("a file keeps its path", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "pets.yaml")
		require.NoError(t, os.WriteFile(path, []byte(inlinePetSpec("/a", "string").Content), 0o600))
		_, output, err := handleJoin(context.Background(), nil, joinInput{
			Specs:          []specInput{inlinePetSpec("/b", "integer"), {File: path}},
			SchemaStrategy: "rename-right",
		})
		require.NoError(t, err)
		assert.Contains(t, output.Document, "Pet_pets:")
	})
}
