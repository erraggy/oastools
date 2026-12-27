package mcpserver

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const walkSchemasTestSpec = `openapi: "3.0.0"
info:
  title: Walk Schemas Test
  version: "1.0.0"
paths:
  /pets:
    get:
      summary: List pets
      responses:
        "200":
          description: OK
          content:
            application/json:
              schema:
                type: array
                items:
                  $ref: "#/components/schemas/Pet"
    post:
      summary: Create a pet
      requestBody:
        content:
          application/json:
            schema:
              type: object
              properties:
                name:
                  type: string
                age:
                  type: integer
              required:
                - name
      responses:
        "201":
          description: Created
components:
  schemas:
    Pet:
      type: object
      properties:
        id:
          type: integer
        name:
          type: string
        tag:
          type: string
      required:
        - id
        - name
    Error:
      type: object
      properties:
        code:
          type: integer
        message:
          type: string
      required:
        - code
        - message
    Tag:
      type: string
`

func callWalkSchemas(t *testing.T, input walkSchemasInput) (*mcp.CallToolResult, walkSchemasOutput) {
	t.Helper()
	result, out, err := handleWalkSchemas(context.Background(), &mcp.CallToolRequest{}, input)
	require.NoError(t, err)
	if out == nil {
		return result, walkSchemasOutput{}
	}
	wo, ok := out.(walkSchemasOutput)
	require.True(t, ok, "expected walkSchemasOutput, got %T", out)
	return result, wo
}

func TestWalkSchemas_AllSchemas(t *testing.T) {
	input := walkSchemasInput{
		Spec: specInput{Content: walkSchemasTestSpec},
	}
	_, output := callWalkSchemas(t, input)

	// Should include both component and inline schemas.
	assert.Greater(t, output.Total, 3)
	assert.Equal(t, output.Total, output.Matched)
	assert.NotEmpty(t, output.Summaries)
}

func TestWalkSchemas_ComponentFilter(t *testing.T) {
	input := walkSchemasInput{
		Spec:      specInput{Content: walkSchemasTestSpec},
		Component: true,
	}
	_, output := callWalkSchemas(t, input)

	// Component schemas include top-level (Pet, Error, Tag) and their nested
	// property schemas (id, name, tag, code, message) since the walker marks
	// all schemas under components as IsComponent=true.
	assert.Equal(t, 8, output.Matched)
	require.Len(t, output.Summaries, 8)

	for _, s := range output.Summaries {
		assert.Equal(t, "component", s.Location)
	}

	names := make([]string, 0, len(output.Summaries))
	for _, s := range output.Summaries {
		names = append(names, s.Name)
	}
	assert.Contains(t, names, "Pet")
	assert.Contains(t, names, "Error")
	assert.Contains(t, names, "Tag")
}

func TestWalkSchemas_InlineFilter(t *testing.T) {
	input := walkSchemasInput{
		Spec:   specInput{Content: walkSchemasTestSpec},
		Inline: true,
	}
	_, output := callWalkSchemas(t, input)

	assert.Greater(t, output.Matched, 0)
	for _, s := range output.Summaries {
		assert.Equal(t, "inline", s.Location)
	}
}

func TestWalkSchemas_FilterByType(t *testing.T) {
	input := walkSchemasInput{
		Spec:      specInput{Content: walkSchemasTestSpec},
		Component: true,
		Type:      "object",
	}
	_, output := callWalkSchemas(t, input)

	// Pet and Error are object types; Tag is string.
	assert.Equal(t, 2, output.Matched)
	for _, s := range output.Summaries {
		assert.Equal(t, "object", s.Type)
	}
}

func TestWalkSchemas_FilterByName(t *testing.T) {
	input := walkSchemasInput{
		Spec: specInput{Content: walkSchemasTestSpec},
		Name: "Pet",
	}
	_, output := callWalkSchemas(t, input)

	assert.Equal(t, 1, output.Matched)
	require.Len(t, output.Summaries, 1)
	assert.Equal(t, "Pet", output.Summaries[0].Name)
	assert.Equal(t, "object", output.Summaries[0].Type)
	assert.Equal(t, 3, output.Summaries[0].PropertyCount)
	assert.Equal(t, []string{"id", "name"}, output.Summaries[0].Required)
}

func TestWalkSchemas_FilterByNameGlob(t *testing.T) {
	input := walkSchemasInput{
		Spec: specInput{Content: walkSchemasTestSpec},
		Name: "*et*",
	}
	_, output := callWalkSchemas(t, input)

	// Should match "Pet" (case-insensitive glob).
	assert.Equal(t, 1, output.Matched)
	require.Len(t, output.Summaries, 1)
	assert.Equal(t, "Pet", output.Summaries[0].Name)
}

func TestWalkSchemas_FilterByNameGlobStar(t *testing.T) {
	input := walkSchemasInput{
		Spec:      specInput{Content: walkSchemasTestSpec},
		Name:      "*",
		Component: true,
	}
	_, output := callWalkSchemas(t, input)

	// Glob * matches all names — should return all component schemas.
	assert.Equal(t, 8, output.Matched)
}

func TestWalkSchemas_FilterByNameGlobPrefix(t *testing.T) {
	input := walkSchemasInput{
		Spec:      specInput{Content: walkSchemasTestSpec},
		Name:      "P*",
		Component: true,
	}
	_, output := callWalkSchemas(t, input)

	// Should match "Pet" only (not "Error" or "Tag").
	assert.GreaterOrEqual(t, output.Matched, 1)
	for _, s := range output.Summaries {
		assert.True(t, strings.HasPrefix(strings.ToLower(s.Name), "p"),
			"expected name starting with P, got %q", s.Name)
	}
}

func TestWalkSchemas_FilterByNameExactUnchanged(t *testing.T) {
	// No glob chars → exact match (case-insensitive), unchanged behavior.
	input := walkSchemasInput{
		Spec: specInput{Content: walkSchemasTestSpec},
		Name: "pet",
	}
	_, output := callWalkSchemas(t, input)

	assert.Equal(t, 1, output.Matched)
	require.Len(t, output.Summaries, 1)
	assert.Equal(t, "Pet", output.Summaries[0].Name)
}

func TestWalkSchemas_InvalidGlobPattern(t *testing.T) {
	input := walkSchemasInput{
		Spec: specInput{Content: walkSchemasTestSpec},
		Name: "[invalid",
	}
	result, _ := callWalkSchemas(t, input)
	require.NotNil(t, result)
	assert.True(t, result.IsError)
}

func TestWalkSchemas_DetailMode(t *testing.T) {
	input := walkSchemasInput{
		Spec:   specInput{Content: walkSchemasTestSpec},
		Name:   "Error",
		Detail: true,
	}
	_, output := callWalkSchemas(t, input)

	assert.Equal(t, 1, output.Matched)
	assert.Nil(t, output.Summaries)
	require.Len(t, output.Schemas, 1)
	assert.Equal(t, "Error", output.Schemas[0].Name)
	assert.True(t, output.Schemas[0].IsComponent)
	assert.NotNil(t, output.Schemas[0].Schema)
	assert.Equal(t, 2, len(output.Schemas[0].Schema.Properties))
}

func TestWalkSchemas_Limit(t *testing.T) {
	input := walkSchemasInput{
		Spec:      specInput{Content: walkSchemasTestSpec},
		Component: true,
		Limit:     2,
	}
	_, output := callWalkSchemas(t, input)

	assert.Equal(t, 8, output.Matched)
	assert.Equal(t, 2, output.Returned)
	assert.Len(t, output.Summaries, 2)
}

func TestWalkSchemas_ComponentAndInlineMutuallyExclusive(t *testing.T) {
	input := walkSchemasInput{
		Spec:      specInput{Content: walkSchemasTestSpec},
		Component: true,
		Inline:    true,
	}
	result, _ := callWalkSchemas(t, input)
	require.NotNil(t, result)
	assert.True(t, result.IsError)
}

func TestWalkSchemas_FilterByExtension(t *testing.T) {
	spec := `openapi: "3.0.0"
info:
  title: Extension Test
  version: "1.0.0"
paths: {}
components:
  schemas:
    InternalModel:
      type: object
      x-internal: true
      properties:
        id:
          type: integer
    PublicModel:
      type: object
      properties:
        name:
          type: string
`
	input := walkSchemasInput{
		Spec:      specInput{Content: spec},
		Name:      "InternalModel",
		Extension: "x-internal=true",
	}
	_, output := callWalkSchemas(t, input)

	assert.Equal(t, 1, output.Matched)
	require.Len(t, output.Summaries, 1)
	assert.Equal(t, "InternalModel", output.Summaries[0].Name)
}

func TestWalkSchemas_SchemaTypeMatchesArrayAny(t *testing.T) {
	// OAS 3.1+ can have type as []any (e.g., ["string", "null"]).
	assert.True(t, schemaTypeMatches([]any{"string", "null"}, "string"))
	assert.True(t, schemaTypeMatches([]any{"string", "null"}, "null"))
	assert.False(t, schemaTypeMatches([]any{"string", "null"}, "integer"))
	assert.False(t, schemaTypeMatches(nil, "string"))
	assert.True(t, schemaTypeMatches("object", "object"))
	assert.False(t, schemaTypeMatches("object", "string"))
	assert.True(t, schemaTypeMatches([]string{"string", "null"}, "null"))
	assert.False(t, schemaTypeMatches([]string{"string", "null"}, "integer"))
}

func TestWalkSchemas_InvalidSpec(t *testing.T) {
	input := walkSchemasInput{
		Spec: specInput{Content: "not valid yaml: ["},
	}
	result, _ := callWalkSchemas(t, input)
	require.NotNil(t, result)
	assert.True(t, result.IsError)
}

func TestWalkSchemas_Offset(t *testing.T) {
	input := walkSchemasInput{
		Spec:      specInput{Content: walkSchemasTestSpec},
		Component: true,
		Offset:    3,
	}
	_, output := callWalkSchemas(t, input)

	assert.Equal(t, 8, output.Matched)
	assert.Equal(t, 5, output.Returned)
	assert.Len(t, output.Summaries, 5)
}

func TestWalkSchemas_OffsetAndLimit(t *testing.T) {
	input := walkSchemasInput{
		Spec:      specInput{Content: walkSchemasTestSpec},
		Component: true,
		Offset:    3,
		Limit:     2,
	}
	_, output := callWalkSchemas(t, input)

	assert.Equal(t, 8, output.Matched)
	assert.Equal(t, 2, output.Returned)
	assert.Len(t, output.Summaries, 2)
}

func TestWalkSchemas_GroupByType(t *testing.T) {
	input := walkSchemasInput{
		Spec:      specInput{Content: walkSchemasTestSpec},
		Component: true,
		GroupBy:   "type",
	}
	_, output := callWalkSchemas(t, input)

	assert.Equal(t, 8, output.Matched)
	require.NotEmpty(t, output.Groups)
	assert.Nil(t, output.Summaries)

	// Pet(object) + Error(object) = 2 object schemas, Tag(string) = 1 string schema,
	// plus property schemas: id(integer)*2, name(string)*1, tag(string)*1,
	// code(integer)*1, message(string)*1. Total: object=2, string=3, integer=3
	groupMap := make(map[string]int)
	for _, g := range output.Groups {
		groupMap[g.Key] = g.Count
	}
	assert.Greater(t, groupMap["object"], 0)
	assert.Greater(t, groupMap["string"], 0)
	assert.Greater(t, groupMap["integer"], 0)
}

func TestWalkSchemas_GroupByLocation(t *testing.T) {
	input := walkSchemasInput{
		Spec:    specInput{Content: walkSchemasTestSpec},
		GroupBy: "location",
	}
	_, output := callWalkSchemas(t, input)

	require.NotEmpty(t, output.Groups)
	assert.Nil(t, output.Summaries)

	groupMap := make(map[string]int)
	for _, g := range output.Groups {
		groupMap[g.Key] = g.Count
	}
	assert.Greater(t, groupMap["component"], 0)
	assert.Greater(t, groupMap["inline"], 0)
}

func TestWalkSchemas_GroupByAndDetailError(t *testing.T) {
	input := walkSchemasInput{
		Spec:    specInput{Content: walkSchemasTestSpec},
		GroupBy: "type",
		Detail:  true,
	}
	result, _ := callWalkSchemas(t, input)
	require.NotNil(t, result)
	assert.True(t, result.IsError)
}

func TestWalkSchemas_GroupByType_UntypedLabel(t *testing.T) {
	// Spec with a composition schema that has no type field.
	spec := `openapi: "3.0.0"
info:
  title: Untyped Test
  version: "1.0.0"
paths: {}
components:
  schemas:
    Cat:
      type: object
      properties:
        name:
          type: string
    Dog:
      type: object
      properties:
        breed:
          type: string
    Animal:
      oneOf:
        - $ref: "#/components/schemas/Cat"
        - $ref: "#/components/schemas/Dog"
`
	input := walkSchemasInput{
		Spec:      specInput{Content: spec},
		Component: true,
		GroupBy:   "type",
	}
	_, output := callWalkSchemas(t, input)

	require.NotEmpty(t, output.Groups)
	groupMap := make(map[string]int)
	for _, g := range output.Groups {
		groupMap[g.Key] = g.Count
	}
	// Animal has no type (it's a oneOf composition) -> "(untyped)"
	assert.Greater(t, groupMap["(untyped)"], 0, "expected (untyped) group for composition schemas")
	// No empty-string key should exist.
	_, hasEmpty := groupMap[""]
	assert.False(t, hasEmpty, "expected no empty-string group key")
}

func TestWalkSchemas_GroupByInvalid(t *testing.T) {
	input := walkSchemasInput{
		Spec:    specInput{Content: walkSchemasTestSpec},
		GroupBy: "invalid",
	}
	result, _ := callWalkSchemas(t, input)
	require.NotNil(t, result)
	assert.True(t, result.IsError)
}

// A page of one result costs the text of one path, not of every schema under
// the long one.
func TestWalkTools_ALongPathIsWrittenOnlyForWhatIsReturned(t *testing.T) {
	const length, items = 100_000, 500
	var headers strings.Builder
	for i := range items {
		fmt.Fprintf(&headers, "X-%d: {description: d}, ", i)
	}
	spec := specInput{Content: `openapi: 3.0.3
info: {title: t, version: '1'}
paths:
  /` + strings.Repeat("a", length) + `:
    get:
      responses:
        '200':
          description: d
          headers: {` + headers.String() + `}
          content: {a: {schema: {anyOf: [` + strings.Repeat("{$ref: '#/components/schemas/Pet'},", items) + `{type: string}]}}}
components: {schemas: {Pet: {type: object}}}
`}
	_, err := spec.resolve() // the parse is not what is measured
	require.NoError(t, err)

	tools := map[string]func() (*mcp.CallToolResult, any, error){
		"schemas": func() (*mcp.CallToolResult, any, error) {
			return handleWalkSchemas(context.Background(), nil, walkSchemasInput{Spec: spec, Inline: true, Offset: items, Limit: 1})
		},
		"refs": func() (*mcp.CallToolResult, any, error) {
			return handleWalkRefs(context.Background(), nil, walkRefsInput{Spec: spec, Detail: true, Offset: items - 1, Limit: 1})
		},
	}
	tools["headers"] = func() (*mcp.CallToolResult, any, error) {
		return handleWalkHeaders(context.Background(), nil, walkHeadersInput{Spec: spec, Offset: items - 1, Limit: 1})
	}
	want := "$.paths['/" + strings.Repeat("a", length) + "'].get.responses['200'].content['a'].schema.anyOf[499]"
	for name, call := range tools {
		t.Run(name, func(t *testing.T) {
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			_, output, err := call()
			runtime.ReadMemStats(&after)
			require.NoError(t, err)

			switch output := output.(type) {
			case walkSchemasOutput:
				require.Len(t, output.Summaries, 1)
				assert.True(t, output.Summaries[0].Name == want, "the path of the last $ref")
			case walkRefsOutput:
				require.Len(t, output.Details, 1)
				assert.True(t, output.Details[0].SourcePath == want, "the path of the last $ref")
			case walkHeadersOutput:
				assert.Equal(t, items, output.Total)
			default:
				t.Fatalf("unexpected output %T", output)
			}
			// The text of every path would be 50 MB.
			assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(5_000_000))
		})
	}
}
