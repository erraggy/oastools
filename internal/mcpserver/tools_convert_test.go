package mcpserver

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/erraggy/oastools/internal/issuecap"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const oas30Spec = `openapi: "3.0.0"
info:
  title: Test API
  version: "1.0.0"
paths:
  /pets:
    get:
      operationId: listPets
      responses:
        "200":
          description: OK
`

func TestConvertTool_OAS30ToOAS31(t *testing.T) {
	input := convertInput{
		Spec:   specInput{Content: oas30Spec},
		Target: "3.1",
	}
	_, output, err := handleConvert(context.Background(), &mcp.CallToolRequest{}, input)
	require.NoError(t, err)

	assert.True(t, output.Success)
	assert.Equal(t, "3.0.0", output.SourceVersion)
	assert.Contains(t, output.TargetVersion, "3.1")
	assert.NotEmpty(t, output.Document)
	assert.Empty(t, output.WrittenTo)
	// The converted document should contain the 3.1 version marker.
	assert.Contains(t, output.Document, "3.1")
}

func TestConvertTool_SaysHowManyIssuesAreNotListed(t *testing.T) {
	// Every issue holds the long path, so the parameters pass the size limit.
	const found, pathLen = 137, 500_000
	require.Greater(t, found*pathLen, issuecap.DefaultMaxBytes)
	doc := "openapi: 3.0.3\ninfo: {title: t, version: '1'}\npaths:\n  /" + strings.Repeat("a", pathLen) + ":\n    get:\n      responses: {'200': {description: d}}\n      parameters: [" +
		strings.TrimSuffix(strings.Repeat("{name: c, in: cookie, schema: {type: string}},", found), ",") + "]\n"
	_, output, err := handleConvert(context.Background(), &mcp.CallToolRequest{}, convertInput{
		Spec: specInput{Content: doc}, Target: "2.0",
	})
	require.NoError(t, err)
	assert.False(t, output.Success)
	assert.NotEmpty(t, output.Issues)
	assert.Equal(t, found, output.IssueCount)
	assert.Positive(t, output.OmittedIssues)
	assert.Equal(t, found-len(output.Issues), output.OmittedIssues)
}

func TestConvertTool_OutputFile(t *testing.T) {
	dir := t.TempDir()
	outPath := filepath.Join(dir, "converted.yaml")

	input := convertInput{
		Spec:   specInput{Content: oas30Spec},
		Target: "3.1",
		Output: outPath,
	}
	_, output, err := handleConvert(context.Background(), &mcp.CallToolRequest{}, input)
	require.NoError(t, err)

	assert.True(t, output.Success)
	assert.Equal(t, outPath, output.WrittenTo)
	assert.Empty(t, output.Document, "document should not be inline when written to file")

	// Verify the file was written and contains the converted spec.
	data, err := os.ReadFile(outPath)
	require.NoError(t, err)
	assert.Contains(t, string(data), "3.1")
	assert.Contains(t, string(data), "Test API")
}

func TestConvertTool_FileInput(t *testing.T) {
	input := convertInput{
		Spec:   specInput{File: "../../testdata/petstore-3.0.yaml"},
		Target: "3.1",
	}
	_, output, err := handleConvert(context.Background(), &mcp.CallToolRequest{}, input)
	require.NoError(t, err)

	assert.True(t, output.Success)
	assert.Contains(t, output.TargetVersion, "3.1")
	assert.NotEmpty(t, output.Document)
}

func TestConvertTool_MissingTarget(t *testing.T) {
	input := convertInput{
		Spec: specInput{Content: oas30Spec},
	}
	result, output, err := handleConvert(context.Background(), &mcp.CallToolRequest{}, input)
	require.NoError(t, err)
	assert.NotNil(t, result)
	assert.True(t, result.IsError)
	assert.Empty(t, output.SourceVersion)
}

func TestConvertTool_InvalidSpec(t *testing.T) {
	input := convertInput{
		Spec:   specInput{Content: "not valid yaml: ["},
		Target: "3.1",
	}
	result, output, err := handleConvert(context.Background(), &mcp.CallToolRequest{}, input)
	require.NoError(t, err)
	assert.NotNil(t, result)
	assert.True(t, result.IsError)
	assert.Empty(t, output.SourceVersion)
}

func TestConvertTool_NoInputProvided(t *testing.T) {
	input := convertInput{
		Spec:   specInput{},
		Target: "3.1",
	}
	result, output, err := handleConvert(context.Background(), &mcp.CallToolRequest{}, input)
	require.NoError(t, err)
	assert.NotNil(t, result)
	assert.True(t, result.IsError)
	assert.Empty(t, output.SourceVersion)
}

func TestConvertTool_InvalidOutputPath(t *testing.T) {
	input := convertInput{
		Spec:   specInput{Content: oas30Spec},
		Target: "3.1",
		Output: "/nonexistent/dir/file.yaml",
	}
	result, output, err := handleConvert(context.Background(), &mcp.CallToolRequest{}, input)
	require.NoError(t, err)
	assert.NotNil(t, result)
	assert.True(t, result.IsError)
	assert.Empty(t, output.WrittenTo)
}

func TestConvertTool_OAS20ToOAS30(t *testing.T) {
	input := convertInput{
		Spec:   specInput{File: "../../testdata/petstore-2.0.yaml"},
		Target: "3.0",
	}
	_, output, err := handleConvert(context.Background(), &mcp.CallToolRequest{}, input)
	require.NoError(t, err)

	assert.True(t, output.Success)
	assert.Equal(t, "2.0", output.SourceVersion)
	assert.Contains(t, output.TargetVersion, "3.0")
	assert.NotEmpty(t, output.Document)
}

// TestConvertTool_ApplyExtensionsBesideRef checks that the call's
// apply_extensions_beside_ref decides, and that the configured default decides
// when the call leaves it out.
func TestConvertTool_ApplyExtensionsBesideRef(t *testing.T) {
	const spec = `swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  Str: {type: string}
  Bare: {$ref: '#/definitions/Str', x-nullable: true}
`
	on, off := true, false
	tests := []struct {
		name       string
		configured bool
		input      *bool
		apply      bool
	}{
		{"default", false, nil, false},
		{"configured on", true, nil, true},
		{"call on", false, &on, true},
		{"call off over configured on", true, &off, false},
	}
	origCfg := cfg
	t.Cleanup(func() { cfg = origCfg })
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := *origCfg
			c.ConvertApplyExtensionsBesideRef = tt.configured
			cfg = &c
			_, output, err := handleConvert(context.Background(), &mcp.CallToolRequest{}, convertInput{
				Spec:                     specInput{Content: spec},
				Target:                   "3.1.0",
				ApplyExtensionsBesideRef: tt.input,
			})
			require.NoError(t, err)
			if tt.apply {
				assert.Contains(t, output.Document, "anyOf")
			} else {
				assert.Contains(t, output.Document, "x-nullable: true")
			}
		})
	}
}
