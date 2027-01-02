package mcpserver

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/erraggy/oastools/fixer"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// specWithDuplicateOperationIds has two operations sharing the same operationId.
const specWithDuplicateOperationIds = `openapi: "3.0.0"
info:
  title: Dup Test
  version: "1.0.0"
paths:
  /cats:
    get:
      operationId: listAnimals
      responses:
        "200":
          description: OK
  /dogs:
    get:
      operationId: listAnimals
      responses:
        "200":
          description: OK
`

// specWithMissingRef references a schema that does not exist.
const specWithMissingRef = `openapi: "3.0.0"
info:
  title: Stub Test
  version: "1.0.0"
paths:
  /items:
    get:
      operationId: listItems
      responses:
        "200":
          description: OK
          content:
            application/json:
              schema:
                $ref: "#/components/schemas/MissingSchema"
`

// specWithMissingPathParam has a path template variable without a declared parameter.
const specWithMissingPathParam = `openapi: "3.0.0"
info:
  title: Path Param Test
  version: "1.0.0"
paths:
  /users/{userId}:
    get:
      operationId: getUser
      responses:
        "200":
          description: OK
`

func TestFixTool_DuplicateOperationIds(t *testing.T) {
	input := fixInput{
		Spec:                     specInput{Content: specWithDuplicateOperationIds},
		FixDuplicateOperationIds: true,
	}
	_, output, err := handleFix(context.Background(), &mcp.CallToolRequest{}, input)
	require.NoError(t, err)

	assert.Equal(t, "3.0.0", output.Version)
	assert.GreaterOrEqual(t, output.FixCount, 1)
	assert.NotEmpty(t, output.Fixes)

	// At least one fix should be a duplicate-operation-id fix.
	found := false
	for _, f := range output.Fixes {
		if f.Type == string(fixer.FixTypeDuplicateOperationId) {
			found = true
			break
		}
	}
	assert.True(t, found, "expected a duplicate-operation-id fix")
}

func TestFixTool_DryRun(t *testing.T) {
	input := fixInput{
		Spec:                     specInput{Content: specWithDuplicateOperationIds},
		FixDuplicateOperationIds: true,
		DryRun:                   true,
	}
	_, output, err := handleFix(context.Background(), &mcp.CallToolRequest{}, input)
	require.NoError(t, err)

	// Dry run should still report fixes that would be applied.
	assert.GreaterOrEqual(t, output.FixCount, 1)
	assert.NotEmpty(t, output.Fixes)
	// Document should be empty in dry-run mode.
	assert.Empty(t, output.Document)
}

func TestFixTool_StubMissingRefs(t *testing.T) {
	input := fixInput{
		Spec:            specInput{Content: specWithMissingRef},
		StubMissingRefs: true,
		IncludeDocument: true,
	}
	_, output, err := handleFix(context.Background(), &mcp.CallToolRequest{}, input)
	require.NoError(t, err)

	assert.Equal(t, "3.0.0", output.Version)
	assert.GreaterOrEqual(t, output.FixCount, 1)
	assert.NotEmpty(t, output.Document)
	// The fixed document should contain the stubbed schema.
	assert.Contains(t, output.Document, "MissingSchema")
}

func TestFixTool_ExpandCSVEnums(t *testing.T) {
	const spec = `openapi: "3.0.0"
info: {title: CSV Enum Test, version: "1.0.0"}
paths: {}
components:
  schemas:
    Size: {type: integer, enum: ["10,20,50"]}
`
	for _, expand := range []bool{false, true} {
		t.Run(fmt.Sprint(expand), func(t *testing.T) {
			_, output, err := handleFix(context.Background(), &mcp.CallToolRequest{}, fixInput{
				Spec:            specInput{Content: spec},
				ExpandCSVEnums:  expand,
				IncludeDocument: true,
			})
			require.NoError(t, err)
			if !expand {
				assert.Empty(t, output.Fixes)
				assert.Contains(t, output.Document, "- 10,20,50\n")
				return
			}
			assert.Equal(t, []fixApplied{{
				Type:        string(fixer.FixTypeEnumCSVExpanded),
				Path:        "components.schemas.Size",
				Description: "expanded CSV enum string to 3 individual values",
			}}, output.Fixes)
			assert.NotContains(t, output.Document, "10,20,50")
		})
	}
}

func TestFixTool_NoFixNullable(t *testing.T) {
	const spec = `openapi: "3.1.0"
info: {title: Nullable Test, version: "1.0.0"}
paths:
  /a/{id}:
    get: {responses: {"200": {description: ok}}}
components:
  schemas:
    Name: {type: string, nullable: true}
`
	both := []string{string(fixer.FixTypeMissingPathParameter), string(fixer.FixTypeNullableReplaced)}
	for leave, want := range map[bool][]string{false: both, true: both[:1]} {
		t.Run(fmt.Sprint(leave), func(t *testing.T) {
			_, output, err := handleFix(context.Background(), &mcp.CallToolRequest{}, fixInput{
				Spec:            specInput{Content: spec},
				NoFixNullable:   leave,
				IncludeDocument: true,
			})
			require.NoError(t, err)
			var types []string
			for _, fix := range output.Fixes {
				types = append(types, fix.Type)
			}
			assert.Equal(t, want, types)
			assert.Equal(t, leave, strings.Contains(output.Document, "nullable: true"))
		})
	}
}

func TestFixTool_MissingPathParameter(t *testing.T) {
	input := fixInput{
		Spec: specInput{Content: specWithMissingPathParam},
	}
	_, output, err := handleFix(context.Background(), &mcp.CallToolRequest{}, input)
	require.NoError(t, err)

	assert.Equal(t, "3.0.0", output.Version)
	assert.GreaterOrEqual(t, output.FixCount, 1)

	found := false
	for _, f := range output.Fixes {
		if f.Type == string(fixer.FixTypeMissingPathParameter) {
			found = true
			break
		}
	}
	assert.True(t, found, "expected a missing-path-parameter fix")
}

func TestFixTool_IncludeDocument(t *testing.T) {
	input := fixInput{
		Spec:            specInput{Content: specWithMissingPathParam},
		IncludeDocument: true,
	}
	_, output, err := handleFix(context.Background(), &mcp.CallToolRequest{}, input)
	require.NoError(t, err)

	assert.NotEmpty(t, output.Document)
	assert.Contains(t, output.Document, "userId")
}

func TestFixTool_IncludeDocument_DryRun_NoDocument(t *testing.T) {
	// When both IncludeDocument and DryRun are set, the document should
	// not be included because dry run does not actually apply fixes.
	input := fixInput{
		Spec:            specInput{Content: specWithMissingPathParam},
		IncludeDocument: true,
		DryRun:          true,
	}
	_, output, err := handleFix(context.Background(), &mcp.CallToolRequest{}, input)
	require.NoError(t, err)

	assert.Empty(t, output.Document)
	assert.GreaterOrEqual(t, output.FixCount, 1)
}

func TestFixTool_InvalidSpec(t *testing.T) {
	input := fixInput{
		Spec: specInput{Content: "not valid yaml: ["},
	}
	result, output, err := handleFix(context.Background(), &mcp.CallToolRequest{}, input)
	require.NoError(t, err)
	assert.NotNil(t, result)
	assert.True(t, result.IsError)
	assert.Empty(t, output.Version)
}

func TestFixTool_NoInputProvided(t *testing.T) {
	input := fixInput{
		Spec: specInput{},
	}
	result, output, err := handleFix(context.Background(), &mcp.CallToolRequest{}, input)
	require.NoError(t, err)
	assert.NotNil(t, result)
	assert.True(t, result.IsError)
	assert.Empty(t, output.Version)
}

func TestFixTool_NoFixesNeeded(t *testing.T) {
	// A clean spec that has no fixable issues.
	clean := `openapi: "3.0.0"
info:
  title: Clean API
  version: "1.0.0"
paths:
  /health:
    get:
      operationId: getHealth
      responses:
        "200":
          description: OK
`
	input := fixInput{
		Spec: specInput{Content: clean},
	}
	_, output, err := handleFix(context.Background(), &mcp.CallToolRequest{}, input)
	require.NoError(t, err)

	assert.Equal(t, "3.0.0", output.Version)
	assert.Equal(t, 0, output.FixCount)
	assert.Empty(t, output.Fixes)
}

func TestFixTool_OutputFile(t *testing.T) {
	dir := t.TempDir()
	outPath := filepath.Join(dir, "fixed.yaml")

	input := fixInput{
		Spec:   specInput{Content: specWithMissingPathParam},
		Output: outPath,
	}
	_, output, err := handleFix(context.Background(), &mcp.CallToolRequest{}, input)
	require.NoError(t, err)

	assert.GreaterOrEqual(t, output.FixCount, 1)
	assert.Equal(t, outPath, output.WrittenTo)
	assert.Empty(t, output.Document, "document should not be inline when written to file")

	data, err := os.ReadFile(outPath)
	require.NoError(t, err)
	assert.Contains(t, string(data), "userId")
	assert.Contains(t, string(data), "Path Param Test")
}

func TestFixTool_OutputFile_WithIncludeDocument(t *testing.T) {
	dir := t.TempDir()
	outPath := filepath.Join(dir, "fixed.yaml")

	input := fixInput{
		Spec:            specInput{Content: specWithMissingPathParam},
		Output:          outPath,
		IncludeDocument: true,
	}
	_, output, err := handleFix(context.Background(), &mcp.CallToolRequest{}, input)
	require.NoError(t, err)

	assert.Equal(t, outPath, output.WrittenTo)
	assert.NotEmpty(t, output.Document, "document should be inline when IncludeDocument is set")

	data, err := os.ReadFile(outPath)
	require.NoError(t, err)
	assert.Equal(t, output.Document, string(data))
}

func TestFixTool_OutputFile_InvalidPath(t *testing.T) {
	input := fixInput{
		Spec:   specInput{Content: specWithMissingPathParam},
		Output: filepath.Join(t.TempDir(), "no-such-dir", "nested", "fixed.yaml"),
	}
	result, output, err := handleFix(context.Background(), &mcp.CallToolRequest{}, input)
	require.NoError(t, err)
	assert.NotNil(t, result)
	assert.True(t, result.IsError)
	assert.Empty(t, output.WrittenTo)
}

func TestFixTool_OutputFile_DryRun_NoWrite(t *testing.T) {
	dir := t.TempDir()
	outPath := filepath.Join(dir, "fixed.yaml")

	input := fixInput{
		Spec:   specInput{Content: specWithMissingPathParam},
		Output: outPath,
		DryRun: true,
	}
	_, output, err := handleFix(context.Background(), &mcp.CallToolRequest{}, input)
	require.NoError(t, err)

	assert.GreaterOrEqual(t, output.FixCount, 1)
	assert.Empty(t, output.WrittenTo, "should not write in dry-run mode")
	assert.Empty(t, output.Document)

	_, err = os.Stat(outPath)
	assert.True(t, os.IsNotExist(err), "file should not exist in dry-run mode")
}

func TestFixTool_Pagination(t *testing.T) {
	// This spec has 3 missing path parameters, producing at least 3 fixes.
	content := `openapi: "3.0.0"
info:
  title: Pagination Test
  version: "1.0.0"
paths:
  /users/{userId}:
    get:
      operationId: getUser
      responses:
        "200":
          description: OK
  /items/{itemId}:
    get:
      operationId: getItem
      responses:
        "200":
          description: OK
  /posts/{postId}:
    get:
      operationId: getPost
      responses:
        "200":
          description: OK
`
	// Baseline: get total fix count without pagination.
	_, baseline, err := handleFix(context.Background(), &mcp.CallToolRequest{}, fixInput{
		Spec: specInput{Content: content},
	})
	require.NoError(t, err)
	require.GreaterOrEqual(t, baseline.FixCount, 3, "need at least 3 fixes for pagination test")

	t.Run("limit", func(t *testing.T) {
		_, output, err := handleFix(context.Background(), &mcp.CallToolRequest{}, fixInput{
			Spec:  specInput{Content: content},
			Limit: 1,
		})
		require.NoError(t, err)
		assert.Equal(t, baseline.FixCount, output.FixCount)
		assert.Equal(t, 1, output.Returned)
		assert.Len(t, output.Fixes, 1)
	})

	t.Run("offset", func(t *testing.T) {
		_, output, err := handleFix(context.Background(), &mcp.CallToolRequest{}, fixInput{
			Spec:   specInput{Content: content},
			Offset: 1,
		})
		require.NoError(t, err)
		assert.Equal(t, baseline.FixCount, output.FixCount)
		assert.Equal(t, baseline.FixCount-1, output.Returned)
	})

	t.Run("offset and limit", func(t *testing.T) {
		_, output, err := handleFix(context.Background(), &mcp.CallToolRequest{}, fixInput{
			Spec:   specInput{Content: content},
			Offset: 1,
			Limit:  1,
		})
		require.NoError(t, err)
		assert.Equal(t, baseline.FixCount, output.FixCount)
		assert.Equal(t, 1, output.Returned)
		assert.Len(t, output.Fixes, 1)
	})

	t.Run("offset beyond total", func(t *testing.T) {
		_, output, err := handleFix(context.Background(), &mcp.CallToolRequest{}, fixInput{
			Spec:   specInput{Content: content},
			Offset: baseline.FixCount,
		})
		require.NoError(t, err)
		assert.Equal(t, baseline.FixCount, output.FixCount)
		assert.Equal(t, 0, output.Returned)
		assert.Nil(t, output.Fixes)
	})
}

// specWithUnfixableError has a problem no fix covers: an OAS 3.0 operation must
// have a responses object.
const specWithUnfixableError = `openapi: "3.0.0"
info:
  title: Unfixable
  version: "1.0.0"
paths:
  /a:
    get:
      operationId: a
`

// TestFixTool_ReportsErrorsNoFixCovers covers the MCP half of #470. A caller
// reading fix_count alone would take zero fixes on this document as nothing to
// do, when validate rejects it and convert refuses it.
func TestFixTool_ReportsErrorsNoFixCovers(t *testing.T) {
	input := fixInput{
		Spec: specInput{Content: specWithUnfixableError},
	}
	_, output, err := handleFix(context.Background(), &mcp.CallToolRequest{}, input)
	require.NoError(t, err)

	assert.Equal(t, 0, output.FixCount, "no fix covers a missing responses object")
	assert.Positive(t, output.ErrorCount, "but the document is not in good shape")
	require.NotEmpty(t, output.Errors)
	assert.Contains(t, output.Errors[0], "responses")
}

// TestFixTool_CleanSpecReportsNoErrors is the half that must not regress.
func TestFixTool_CleanSpecReportsNoErrors(t *testing.T) {
	clean := `openapi: "3.0.0"
info:
  title: Clean API
  version: "1.0.0"
paths:
  /health:
    get:
      operationId: getHealth
      responses:
        "200":
          description: OK
`
	input := fixInput{
		Spec: specInput{Content: clean},
	}
	_, output, err := handleFix(context.Background(), &mcp.CallToolRequest{}, input)
	require.NoError(t, err)

	assert.Equal(t, 0, output.ErrorCount)
	assert.Empty(t, output.Errors)
}

// TestFixTool_CapsReportedErrors covers maxReportedFixErrors. The count stays
// exact so a caller can tell how much was withheld; only the messages are
// trimmed, since this tool already produces the server's largest output.
func TestFixTool_CapsReportedErrors(t *testing.T) {
	var sb strings.Builder
	sb.WriteString("openapi: \"3.0.0\"\ninfo:\n  title: Many\n  version: \"1.0.0\"\npaths:\n")
	const operations = maxReportedFixErrors + 10
	for i := range operations {
		fmt.Fprintf(&sb, "  /p%d:\n    get:\n      operationId: op%d\n", i, i)
	}

	input := fixInput{Spec: specInput{Content: sb.String()}}
	_, output, err := handleFix(context.Background(), &mcp.CallToolRequest{}, input)
	require.NoError(t, err)

	assert.Equal(t, operations, output.ErrorCount, "the count must not be trimmed")
	assert.Len(t, output.Errors, maxReportedFixErrors, "the messages must be")
}

// TestFixTool_CountsErrorsTheParserDidNotList has more errors than a parse lists.
func TestFixTool_CountsErrorsTheParserDidNotList(t *testing.T) {
	// Each error holds the long path twice, so a hundred reach the size limit.
	const faults = 137
	content := "openapi: 3.0.3\ninfo: {title: t, version: '1'}\npaths:\n  /" + strings.Repeat("a", 500_000) + ":\n    get:\n      responses: {'200': {description: d}}\n      parameters: [" +
		strings.TrimSuffix(strings.Repeat("{in: query},", faults), ",") + "]\n"
	_, output, err := handleFix(context.Background(), &mcp.CallToolRequest{}, fixInput{Spec: specInput{Content: content}, DryRun: true})
	require.NoError(t, err)
	assert.Equal(t, faults, output.ErrorCount)
}

// TestFixTool_ReturnsDocumentDespiteErrors keeps the document flowing for a
// spec with problems no fix covers. ToParseResult now carries those errors, and
// marshaling must not start refusing because of them.
func TestFixTool_ReturnsDocumentDespiteErrors(t *testing.T) {
	input := fixInput{
		Spec:            specInput{Content: specWithUnfixableError},
		IncludeDocument: true,
	}
	_, output, err := handleFix(context.Background(), &mcp.CallToolRequest{}, input)
	require.NoError(t, err)

	assert.Positive(t, output.ErrorCount)
	assert.NotEmpty(t, output.Document, "the fixed document is still returned")
	assert.Contains(t, output.Document, "operationId: a")
}

// TestFixTool_CountsFixesNotListed covers a document that needs more fixes than
// a result lists: the page is cut from the listed ones, so the caller is told
// how many no offset reaches.
func TestFixTool_CountsFixesNotListed(t *testing.T) {
	// Each fix holds the long path, so 200 of them are over the size limit.
	const count = 200
	var sb strings.Builder
	sb.WriteString("openapi: 3.0.0\ninfo: {title: Many, version: '1'}\npaths:\n  /" + strings.Repeat("a", 500_000))
	for i := range count {
		fmt.Fprintf(&sb, "/{v%d}", i)
	}
	sb.WriteString(": {get: {responses: {'200': {description: d}}}}\n")

	input := fixInput{Spec: specInput{Content: sb.String()}, Limit: 5}
	_, output, err := handleFix(context.Background(), &mcp.CallToolRequest{}, input)
	require.NoError(t, err)
	assert.Equal(t, count, output.FixCount)
	require.Positive(t, output.OmittedFixes)
	require.Less(t, output.OmittedFixes, count-5)
	assert.Equal(t, 5, output.Returned)

	input.Offset = output.FixCount - output.OmittedFixes - 2
	_, output, err = handleFix(context.Background(), &mcp.CallToolRequest{}, input)
	require.NoError(t, err)
	assert.Equal(t, 2, output.Returned, "the last page of the listed fixes")
}
