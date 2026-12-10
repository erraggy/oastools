package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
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

// A tool that shows a document says which values are missing from it, whichever
// of its output shapes it returns.
func TestReadToolsReportValuesOfTheWrongType(t *testing.T) {
	spec := specInput{Content: wrongTypeSpec}
	ctx, req := context.Background(), &mcp.CallToolRequest{}

	calls := map[string]func() (*mcp.CallToolResult, any, error){
		"parse": func() (*mcp.CallToolResult, any, error) {
			failed, output, err := handleParse(ctx, req, parseInput{Spec: spec, Full: true})
			return failed, output, err
		},
		"operations": func() (*mcp.CallToolResult, any, error) {
			return handleWalkOperations(ctx, req, walkOperationsInput{Spec: spec})
		},
		"operations grouped": func() (*mcp.CallToolResult, any, error) {
			return handleWalkOperations(ctx, req, walkOperationsInput{Spec: spec, GroupBy: "method"})
		},
		"schemas": func() (*mcp.CallToolResult, any, error) {
			return handleWalkSchemas(ctx, req, walkSchemasInput{Spec: spec})
		},
		"schemas grouped": func() (*mcp.CallToolResult, any, error) {
			return handleWalkSchemas(ctx, req, walkSchemasInput{Spec: spec, GroupBy: "location"})
		},
		"parameters": func() (*mcp.CallToolResult, any, error) {
			return handleWalkParameters(ctx, req, walkParametersInput{Spec: spec})
		},
		"parameters grouped": func() (*mcp.CallToolResult, any, error) {
			return handleWalkParameters(ctx, req, walkParametersInput{Spec: spec, GroupBy: "name"})
		},
		"responses": func() (*mcp.CallToolResult, any, error) {
			return handleWalkResponses(ctx, req, walkResponsesInput{Spec: spec})
		},
		"responses grouped": func() (*mcp.CallToolResult, any, error) {
			return handleWalkResponses(ctx, req, walkResponsesInput{Spec: spec, GroupBy: "method"})
		},
		"headers": func() (*mcp.CallToolResult, any, error) {
			return handleWalkHeaders(ctx, req, walkHeadersInput{Spec: spec})
		},
		"headers grouped": func() (*mcp.CallToolResult, any, error) {
			return handleWalkHeaders(ctx, req, walkHeadersInput{Spec: spec, GroupBy: "name"})
		},
		"security": func() (*mcp.CallToolResult, any, error) {
			return handleWalkSecurity(ctx, req, walkSecurityInput{Spec: spec})
		},
		"paths": func() (*mcp.CallToolResult, any, error) {
			return handleWalkPaths(ctx, req, walkPathsInput{Spec: spec})
		},
		"paths grouped": func() (*mcp.CallToolResult, any, error) {
			return handleWalkPaths(ctx, req, walkPathsInput{Spec: spec, GroupBy: "segment"})
		},
		"refs": func() (*mcp.CallToolResult, any, error) {
			return handleWalkRefs(ctx, req, walkRefsInput{Spec: spec})
		},
		"refs detail": func() (*mcp.CallToolResult, any, error) {
			return handleWalkRefs(ctx, req, walkRefsInput{Spec: spec, Detail: true})
		},
		"refs grouped": func() (*mcp.CallToolResult, any, error) {
			return handleWalkRefs(ctx, req, walkRefsInput{Spec: spec, GroupBy: "node_type"})
		},
	}

	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			failed, output, err := call()
			require.NoError(t, err)
			require.Nil(t, failed)

			data, err := json.Marshal(output)
			require.NoError(t, err)
			assert.Contains(t, string(data), "components.schemas.A.required")
		})
	}
}

func TestTypeErrorsSaysWhenThereAreMore(t *testing.T) {
	result := &parser.ParseResult{}
	for range maxReportedTypeErrors + 3 {
		result.Errors = append(result.Errors, fmt.Errorf("%w at 'x'", parser.ErrInvalidType))
	}

	found := typeErrors(result)

	require.Len(t, found, maxReportedTypeErrors+1)
	assert.Contains(t, found[maxReportedTypeErrors], "more")
}
