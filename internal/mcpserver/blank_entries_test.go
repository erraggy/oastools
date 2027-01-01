package mcpserver

import (
	"context"
	"fmt"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"

	"github.com/erraggy/oastools/internal/blanktest"
	"github.com/erraggy/oastools/parser"
)

// TestToolsTakeBlankEntries calls every tool the server registers, but those
// named in its skipped list, on the OAS 3.2 and OAS 2.0 documents of
// internal/blanktest, which hold a blank entry in each map of pointers. Each
// tool is called with the options that select its own code, some twice with
// different options: the libraries behind the tools are run over the same
// documents in internal/blanktest. A key written with no value reaches a tool
// as a nil value. Every call has to succeed, and a tool that returns a
// document it is meant to keep as it is (fix, a join with a document holding
// no blank entry, and an overlay that does not touch them) has to keep each
// blank entry, as convert does in each field its target version defines. A
// new tool is called here or named in skipped with the reason.
func TestToolsTakeBlankEntries(t *testing.T) {
	if testing.Short() {
		t.Skip("runs every tool over documents of more than a megabyte")
	}
	plainOAS3 := `openapi: 3.2.0
info:
  title: plain
  version: "1"
paths:
  /plain:
    get:
      responses:
        "200":
          description: ok
`
	plainOAS2 := `swagger: "2.0"
info:
  title: plain
  version: "1"
paths:
  /plain:
    get:
      responses:
        "200":
          description: ok
`
	docs := map[string]struct {
		doc   any
		plain string
		// within is a conversion target in the document's own version family,
		// below the document's own version where the family has one.
		within string
	}{
		"OAS 3.2": {blanktest.OAS3(), plainOAS3, "3.1"},
		"OAS 2.0": {blanktest.OAS2(), plainOAS2, "2.0"},
	}
	overlayDoc := `overlay: 1.0.0
info:
  title: o
  version: "1"
actions:
  - target: $.info
    update:
      description: d
`
	for name, tc := range docs {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			data, err := yaml.Marshal(tc.doc)
			require.NoError(t, err)
			built := blanktest.Count(tc.doc)
			for _, field := range blanktest.Fields(tc.doc) {
				require.Positive(t, built[field], "the input holds no blank entry in %s", field)
			}
			want := blanktest.AsParsed(built)
			parsed, err := parser.ParseWithOptions(parser.WithBytes(data))
			require.NoError(t, err)
			require.Equal(t, want, blanktest.Count(parsed.Document), "the input does not hold the blank entries it should")

			blank := map[string]any{"content": string(data)}
			plain := map[string]any{"content": tc.plain}
			calls := []struct {
				tool string
				args map[string]any
				// keeps names the output field holding a document that has to
				// keep every blank entry.
				keeps string
			}{
				{"validate", map[string]any{"spec": blank, "strict": true}, ""},
				{"parse", map[string]any{"spec": blank, "full": true, "resolve_refs": true}, ""},
				{"fix", map[string]any{"spec": blank, "include_document": true}, "document"},
				{"fix", map[string]any{"spec": blank, "fix_schema_names": true, "fix_duplicate_operationids": true, "prune": true, "stub_missing_refs": true, "expand_csv_enums": true, "dry_run": true}, ""},
				{"convert", map[string]any{"spec": blank, "target": tc.within}, "document"},
				{"diff", map[string]any{"base": blank, "revision": plain}, ""},
				{"join", map[string]any{"specs": []any{blank, plain}, "path_strategy": "accept-left", "schema_strategy": "accept-left"}, "document"},
				{"join", map[string]any{"specs": []any{plain, blank}, "schema_strategy": "deduplicate-or-rename", "semantic_dedup": true, "dedup_scope": "generated-only"}, ""},
				{"overlay_apply", map[string]any{"spec": blank, "overlay": map[string]any{"content": overlayDoc}}, "document"},
				{"generate", map[string]any{"spec": blank, "types": true, "client": true, "server": true, "output_dir": t.TempDir()}, ""},
				{"walk_operations", map[string]any{"spec": blank, "detail": true, "resolve_refs": true}, ""},
				{"walk_operations", map[string]any{"spec": blank, "group_by": "tag"}, ""},
				{"walk_schemas", map[string]any{"spec": blank, "detail": true, "resolve_refs": true}, ""},
				{"walk_schemas", map[string]any{"spec": blank, "group_by": "type"}, ""},
				{"walk_parameters", map[string]any{"spec": blank, "detail": true, "resolve_refs": true}, ""},
				{"walk_parameters", map[string]any{"spec": blank, "group_by": "name"}, ""},
				{"walk_responses", map[string]any{"spec": blank, "detail": true, "resolve_refs": true}, ""},
				{"walk_responses", map[string]any{"spec": blank, "group_by": "status_code"}, ""},
				{"walk_security", map[string]any{"spec": blank, "detail": true}, ""},
				{"walk_paths", map[string]any{"spec": blank, "detail": true, "resolve_refs": true}, ""},
				{"walk_paths", map[string]any{"spec": blank, "group_by": "segment"}, ""},
				{"walk_refs", map[string]any{"spec": blank, "detail": true}, ""},
				{"walk_refs", map[string]any{"spec": blank, "group_by": "node_type"}, ""},
				{"walk_headers", map[string]any{"spec": blank, "detail": true, "resolve_refs": true}, ""},
				{"walk_headers", map[string]any{"spec": blank, "group_by": "name"}, ""},
			}

			session := startTestSession(t)
			for i, call := range calls {
				t.Run(fmt.Sprintf("%d %s", i, call.tool), func(t *testing.T) {
					result, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: call.tool, Arguments: call.args})
					require.NoError(t, err)
					require.NotNil(t, result)
					if result.IsError {
						text := ""
						if len(result.Content) > 0 {
							if c, ok := result.Content[0].(*mcp.TextContent); ok {
								text = c.Text
							}
						}
						require.Fail(t, call.tool+" failed", text)
					}
					if call.keeps == "" {
						return
					}
					document, ok := unmarshalStructured(t, result)[call.keeps].(string)
					require.True(t, ok, "%s returned no %s", call.tool, call.keeps)
					out, err := parser.ParseWithOptions(parser.WithBytes([]byte(document)))
					require.NoError(t, err)
					if call.tool == "convert" {
						// A conversion keeps only the fields its target version defines.
						assert.Equal(t, blanktest.CountAt(parsed.Document, out.OASVersion), blanktest.CountAt(out.Document, out.OASVersion),
							"a conversion to %s does not keep the blank entries", tc.within)
						return
					}
					assert.Equal(t, want, blanktest.Count(out.Document), "%s does not keep the blank entries", call.tool)
				})
			}

			// Every tool the server registers is called above or named here.
			skipped := map[string]string{
				"overlay_validate": "takes an overlay document alone, with no OAS document to hold a blank entry",
			}
			called := make(map[string]bool, len(calls))
			for _, call := range calls {
				called[call.tool] = true
			}
			tools, err := session.ListTools(context.Background(), &mcp.ListToolsParams{})
			require.NoError(t, err)
			require.NotEmpty(t, tools.Tools)
			for _, tool := range tools.Tools {
				_, skip := skipped[tool.Name]
				assert.True(t, called[tool.Name] || skip, "the sweep neither calls %s nor names it in skipped", tool.Name)
			}
		})
	}
}
