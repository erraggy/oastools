package mcpserver

import (
	"context"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const wrongTypeSpec = `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses: {"200": {description: ok}}
components:
  schemas:
    A: {type: object, required: name}
`

// A tool that shows a document says which values are missing from it.
func TestReadToolsReportValuesOfTheWrongType(t *testing.T) {
	spec := specInput{Content: wrongTypeSpec}
	const path = "components.schemas.A.required"

	_, parsed, err := handleParse(context.Background(), &mcp.CallToolRequest{}, parseInput{Spec: spec, Full: true})
	require.NoError(t, err)
	require.Len(t, parsed.TypeErrors, 1)
	assert.Contains(t, parsed.TypeErrors[0], path)

	_, walked, err := handleWalkSchemas(context.Background(), &mcp.CallToolRequest{}, walkSchemasInput{Spec: spec})
	require.NoError(t, err)
	schemas, ok := walked.(walkSchemasOutput)
	require.True(t, ok)
	require.Len(t, schemas.TypeErrors, 1)
	assert.Contains(t, schemas.TypeErrors[0], path)
}
