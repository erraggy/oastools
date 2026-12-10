package mcpserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// guardSpec needs a fix: /pets/{id} declares no id parameter.
const guardSpec = `openapi: 3.0.3
info:
  title: INTERNAL-TITLE
  version: "1"
paths:
  /pets/{id}:
    get:
      responses:
        "200":
          description: ok
`

func guardServer(t *testing.T) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	hits := new(atomic.Int32)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte(guardSpec))
	}))
	t.Cleanup(srv.Close)
	return srv, hits
}

// toolCalls runs each tool that resolves a specification its own way.
var toolCalls = map[string]func(specInput) *mcp.CallToolResult{
	"resolve": func(s specInput) *mcp.CallToolResult {
		if _, err := s.resolve(); err != nil {
			return errResult(err)
		}
		return nil
	},
	"fix": func(s specInput) *mcp.CallToolResult {
		r, _, _ := handleFix(context.Background(), nil, fixInput{Spec: s, IncludeDocument: true})
		return r
	},
	"convert": func(s specInput) *mcp.CallToolResult {
		r, _, _ := handleConvert(context.Background(), nil, convertInput{Spec: s, Target: "3.1"})
		return r
	},
}

func resultText(t *testing.T, r *mcp.CallToolResult) string {
	t.Helper()
	require.NotNil(t, r, "the tool must refuse")
	require.True(t, r.IsError)
	text, ok := r.Content[0].(*mcp.TextContent)
	require.True(t, ok)
	return text.Text
}

func TestSpecURLUsesTheSafeClient(t *testing.T) {
	for name, call := range toolCalls {
		t.Run(name, func(t *testing.T) {
			specCache.reset()
			withConfig(t, func(c *serverConfig) { c.AllowPrivateIPs = false })
			srv, hits := guardServer(t)

			assert.Contains(t, resultText(t, call(specInput{URL: srv.URL})), "blocked request to private/loopback IP")
			assert.Zero(t, hits.Load(), "the server must never be contacted")

			withConfig(t, func(c *serverConfig) { c.AllowPrivateIPs = true })
			assert.Nil(t, call(specInput{URL: srv.URL}))
			assert.Equal(t, int32(1), hits.Load())
		})
	}
}

func TestSpecFileAndURLTakeOnlyTheirOwnKind(t *testing.T) {
	local := filepath.Join(t.TempDir(), "spec.yaml")
	require.NoError(t, os.WriteFile(local, []byte(guardSpec), 0o600))

	for name, call := range toolCalls {
		for _, allowPrivate := range []bool{false, true} {
			t.Run(name, func(t *testing.T) {
				specCache.reset()
				withConfig(t, func(c *serverConfig) { c.AllowPrivateIPs = allowPrivate })
				srv, hits := guardServer(t)

				assert.Contains(t, resultText(t, call(specInput{File: srv.URL})), "use url")
				assert.Contains(t, resultText(t, call(specInput{URL: local})), "http:// or https://")
				assert.Zero(t, hits.Load())
				assert.Nil(t, call(specInput{File: local}))
			})
		}
	}
}

func TestFixAndConvertHonorTheInlineSizeLimit(t *testing.T) {
	for name, call := range toolCalls {
		t.Run(name, func(t *testing.T) {
			specCache.reset()
			withConfig(t, func(c *serverConfig) { c.MaxInlineSize = int64(len(guardSpec)) - 1 })
			assert.Contains(t, resultText(t, call(specInput{Content: guardSpec})), "exceeds maximum")
		})
	}
}

// fix and convert work on the cached parse result, which other tools read.
func TestFixAndConvertLeaveTheCachedDocumentAlone(t *testing.T) {
	specCache.reset()
	t.Cleanup(specCache.reset)
	input := specInput{Content: guardSpec}
	before, err := input.resolve()
	require.NoError(t, err)

	_, fixed, err := handleFix(context.Background(), nil, fixInput{Spec: input, IncludeDocument: true})
	require.NoError(t, err)
	require.NotZero(t, fixed.FixCount)
	assert.Contains(t, fixed.Document, "in: path")

	_, converted, err := handleConvert(context.Background(), nil, convertInput{Spec: input, Target: "2.0"})
	require.NoError(t, err)
	assert.Contains(t, converted.Document, "swagger")

	after, err := input.resolve()
	require.NoError(t, err)
	require.Same(t, before, after, "the entry must still be cached")
	doc, ok := after.OAS3Document()
	require.True(t, ok)
	assert.Empty(t, doc.Paths["/pets/{id}"].Get.Parameters)
	assert.Equal(t, "3.0.3", doc.OpenAPI)
}
