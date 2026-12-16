package mcpserver

import (
	"context"
	"fmt"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"

	"github.com/erraggy/oastools/internal/blanktest"
)

// TestToolsTakeBlankEntries calls every tool on documents holding a blank
// entry in each map of pointers. A key written with no value reaches a tool as
// a nil value, and no tool may fail on one with anything but a result.
func TestToolsTakeBlankEntries(t *testing.T) {
	if testing.Short() {
		t.Skip("runs every entry point over documents of several megabytes")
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
	}{
		"OAS 3.2": {blanktest.OAS3(), plainOAS3},
		"OAS 2.0": {blanktest.OAS2(), plainOAS2},
	}
	overlayDoc := `overlay: 1.0.0
info:
  title: o
  version: "1"
actions:
  - target: $.info
    update:
      description: d
  - target: $..blankProperties
    remove: true
`
	for name, tc := range docs {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			data, err := yaml.Marshal(tc.doc)
			require.NoError(t, err)
			blank := map[string]any{"content": string(data)}
			plain := map[string]any{"content": tc.plain}

			calls := []struct {
				tool string
				args map[string]any
			}{
				{"validate", map[string]any{"spec": blank, "strict": true}},
				{"parse", map[string]any{"spec": blank, "full": true}},
				{"parse", map[string]any{"spec": blank, "full": true, "resolve_refs": true}},
				{"fix", map[string]any{"spec": blank, "fix_schema_names": true, "fix_duplicate_operationids": true, "prune": true, "stub_missing_refs": true, "include_document": true}},
				{"fix", map[string]any{"spec": blank, "fix_schema_names": true, "fix_duplicate_operationids": true, "prune": true, "stub_missing_refs": true, "dry_run": true}},
				{"diff", map[string]any{"base": blank, "revision": plain}},
				{"diff", map[string]any{"base": plain, "revision": blank}},
				{"diff", map[string]any{"base": blank, "revision": blank}},
				{"join", map[string]any{"specs": []any{blank, plain}}},
				{"join", map[string]any{"specs": []any{plain, blank}, "semantic_dedup": true}},
				{"join", map[string]any{"specs": []any{blank, blank}, "path_strategy": "accept-left", "schema_strategy": "rename", "semantic_dedup": true}},
				{"overlay_apply", map[string]any{"spec": blank, "overlay": map[string]any{"content": overlayDoc}}},
				{"generate", map[string]any{"spec": blank, "types": true, "output_dir": t.TempDir()}},
				{"generate", map[string]any{"spec": blank, "client": true, "output_dir": t.TempDir()}},
				{"generate", map[string]any{"spec": blank, "server": true, "output_dir": t.TempDir()}},
				{"walk_operations", map[string]any{"spec": blank, "detail": true, "resolve_refs": true}},
				{"walk_operations", map[string]any{"spec": blank, "group_by": "tag"}},
				{"walk_schemas", map[string]any{"spec": blank, "detail": true, "resolve_refs": true}},
				{"walk_schemas", map[string]any{"spec": blank, "group_by": "type"}},
				{"walk_parameters", map[string]any{"spec": blank, "detail": true, "resolve_refs": true}},
				{"walk_parameters", map[string]any{"spec": blank, "group_by": "name"}},
				{"walk_responses", map[string]any{"spec": blank, "detail": true, "resolve_refs": true}},
				{"walk_responses", map[string]any{"spec": blank, "group_by": "status_code"}},
				{"walk_security", map[string]any{"spec": blank, "detail": true}},
				{"walk_paths", map[string]any{"spec": blank, "detail": true, "resolve_refs": true}},
				{"walk_paths", map[string]any{"spec": blank, "group_by": "segment"}},
				{"walk_refs", map[string]any{"spec": blank, "detail": true}},
				{"walk_refs", map[string]any{"spec": blank, "group_by": "node_type"}},
				{"walk_headers", map[string]any{"spec": blank, "detail": true, "resolve_refs": true}},
				{"walk_headers", map[string]any{"spec": blank, "group_by": "name"}},
				{"convert", map[string]any{"spec": blank, "target": "2.0"}},
				{"convert", map[string]any{"spec": blank, "target": "3.0"}},
				{"convert", map[string]any{"spec": blank, "target": "3.1"}},
				{"convert", map[string]any{"spec": blank, "target": "3.2"}},
			}

			session := startTestSession(t)
			for i, call := range calls {
				t.Run(fmt.Sprintf("%d %s", i, call.tool), func(t *testing.T) {
					result, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: call.tool, Arguments: call.args})
					require.NoError(t, err)
					require.NotNil(t, result)
				})
			}
		})
	}
}
