package joiner

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"

	"github.com/erraggy/oastools/parser"
)

// An empty value that means something its absence does not is kept in the
// joined document (#725, #519, #700).
func TestJoinKeepsMeaningfulEmpties(t *testing.T) {
	tests := []struct {
		name  string
		specs []string
		paths [][]string
	}{
		{
			name: "3.0 documents with empty paths",
			specs: []string{`openapi: 3.0.3
info:
  title: A
  version: "1"
paths: {}
components:
  schemas:
    Pet:
      type: object
`, `openapi: 3.0.3
info:
  title: B
  version: "1"
paths: {}
components:
  schemas:
    Owner:
      type: object
`},
			paths: [][]string{{"paths"}},
		},
		{
			name: "3.0 operation security",
			specs: []string{`openapi: 3.0.3
info:
  title: A
  version: "1"
security:
  - key: []
paths:
  /a:
    get:
      security: []
      responses:
        "200":
          description: ok
components:
  securitySchemes:
    key:
      type: apiKey
      name: k
      in: header
`, `openapi: 3.0.3
info:
  title: B
  version: "1"
paths:
  /b:
    get:
      responses:
        "200":
          description: ok
`},
			paths: [][]string{{"paths", "/a", "get", "security"}},
		},
		{
			name: "2.0 operation security, consumes and produces",
			specs: []string{`swagger: "2.0"
info:
  title: A
  version: "1"
consumes:
  - application/json
produces:
  - application/json
paths:
  /a:
    get:
      security: []
      consumes: []
      produces: []
      responses:
        "200":
          description: ok
`, `swagger: "2.0"
info:
  title: B
  version: "1"
paths:
  /b:
    get:
      responses:
        "200":
          description: ok
`},
			paths: [][]string{
				{"paths", "/a", "get", "security"},
				{"paths", "/a", "get", "consumes"},
				{"paths", "/a", "get", "produces"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			docs := make([]parser.ParseResult, 0, len(tt.specs))
			for _, spec := range tt.specs {
				pr, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
				require.NoError(t, err)
				require.Empty(t, pr.Errors)
				docs = append(docs, *pr)
			}

			result, err := JoinWithOptions(WithParsed(docs...))
			require.NoError(t, err)

			yamlOut, err := yaml.Marshal(result.Document)
			require.NoError(t, err)
			jsonOut, err := json.Marshal(result.Document)
			require.NoError(t, err)
			for format, written := range map[string][]byte{"yaml": yamlOut, "json": jsonOut} {
				var root any
				require.NoError(t, yaml.Unmarshal(written, &root))
				for _, path := range tt.paths {
					node := root
					for _, key := range path {
						m, ok := node.(map[string]any)
						require.True(t, ok, "%s: no mapping above %q:\n%s", format, key, written)
						node, ok = m[key]
						require.True(t, ok, "%s: %q missing:\n%s", format, key, written)
					}
					assert.NotNil(t, node, "%s: %v written as null:\n%s", format, path, written)
					assert.Empty(t, node, "%s: %v written non-empty:\n%s", format, path, written)
				}
			}
		})
	}
}

// A join of documents that declared no `paths` writes none, and one that any
// document declared, even empty, is kept.
func TestJoinPathsPresence(t *testing.T) {
	tests := []struct {
		name      string
		specs     []string
		wantPaths bool
	}{
		{
			name: "none declared",
			specs: []string{`openapi: 3.1.0
info:
  title: A
  version: "1"
components:
  schemas:
    Pet:
      type: object
`, `openapi: 3.1.0
info:
  title: B
  version: "1"
webhooks:
  ping:
    post:
      responses:
        "200":
          description: ok
`},
		},
		{
			name: "second declares empty",
			specs: []string{`openapi: 3.1.0
info:
  title: A
  version: "1"
components:
  schemas:
    Pet:
      type: object
`, `openapi: 3.1.0
info:
  title: C
  version: "1"
paths: {}
`},
			wantPaths: true,
		},
		{
			name: "first declares empty",
			specs: []string{`openapi: 3.1.0
info:
  title: C
  version: "1"
paths: {}
`, `openapi: 3.1.0
info:
  title: B
  version: "1"
webhooks:
  ping:
    post:
      responses:
        "200":
          description: ok
`},
			wantPaths: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			docs := make([]parser.ParseResult, 0, len(tt.specs))
			for _, spec := range tt.specs {
				pr, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
				require.NoError(t, err)
				require.Empty(t, pr.Errors)
				docs = append(docs, *pr)
			}

			result, err := JoinWithOptions(WithParsed(docs...))
			require.NoError(t, err)

			yamlOut, err := yaml.Marshal(result.Document)
			require.NoError(t, err)
			jsonOut, err := json.Marshal(result.Document)
			require.NoError(t, err)
			for format, written := range map[string][]byte{"yaml": yamlOut, "json": jsonOut} {
				var root map[string]any
				require.NoError(t, yaml.Unmarshal(written, &root))
				paths, ok := root["paths"]
				require.Equal(t, tt.wantPaths, ok, "%s: paths presence:\n%s", format, written)
				if ok {
					assert.Empty(t, paths, "%s:\n%s", format, written)
					assert.NotNil(t, paths, "%s:\n%s", format, written)
				}
			}
		})
	}
}

// A join of documents that declared no `webhooks` writes none, one that any
// document declared, even empty, is kept, and declared webhooks are merged.
func TestJoinWebhooksPresence(t *testing.T) {
	tests := []struct {
		name  string
		specs []string
		// want is the joined webhooks as written, or nil when none is.
		want map[string]any
	}{
		{
			name: "3.0 documents",
			specs: []string{`openapi: 3.0.3
info:
  title: A
  version: "1"
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
`, `openapi: 3.0.3
info:
  title: B
  version: "1"
paths: {}
`},
		},
		{
			name: "3.1 documents declaring none",
			specs: []string{`openapi: 3.1.0
info:
  title: A
  version: "1"
components:
  schemas:
    Pet:
      type: object
`, `openapi: 3.1.0
info:
  title: B
  version: "1"
paths: {}
`},
		},
		{
			name: "second declares empty",
			specs: []string{`openapi: 3.1.0
info:
  title: A
  version: "1"
paths: {}
`, `openapi: 3.1.0
info:
  title: B
  version: "1"
webhooks: {}
`},
			want: map[string]any{},
		},
		{
			name: "first declares empty",
			specs: []string{`openapi: 3.1.0
info:
  title: A
  version: "1"
webhooks: {}
`, `openapi: 3.1.0
info:
  title: B
  version: "1"
components:
  schemas:
    Pet:
      type: object
`},
			want: map[string]any{},
		},
		{
			name: "3.0 base and a 3.1 document declaring empty",
			specs: []string{`openapi: 3.0.3
info:
  title: A
  version: "1"
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
`, `openapi: 3.1.0
info:
  title: B
  version: "1"
webhooks: {}
`},
		},
		{
			name: "3.1 base, a 3.0 document and a 3.1 document declaring empty",
			specs: []string{`openapi: 3.1.0
info:
  title: A
  version: "1"
paths: {}
`, `openapi: 3.0.3
info:
  title: B
  version: "1"
paths:
  /b:
    get:
      responses:
        "200":
          description: ok
`, `openapi: 3.1.0
info:
  title: C
  version: "1"
webhooks: {}
`},
			want: map[string]any{},
		},
		{
			name: "declared webhooks are merged",
			specs: []string{`openapi: 3.1.0
info:
  title: A
  version: "1"
webhooks:
  ping:
    post:
      summary: p
`, `openapi: 3.1.0
info:
  title: B
  version: "1"
webhooks:
  pong:
    post:
      summary: q
`},
			want: map[string]any{
				"ping": map[string]any{"post": map[string]any{"summary": "p"}},
				"pong": map[string]any{"post": map[string]any{"summary": "q"}},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			docs := make([]parser.ParseResult, 0, len(tt.specs))
			for _, spec := range tt.specs {
				pr, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
				require.NoError(t, err)
				require.Empty(t, pr.Errors)
				docs = append(docs, *pr)
			}

			result, err := JoinWithOptions(WithParsed(docs...))
			require.NoError(t, err)
			joined, ok := result.Document.(*parser.OAS3Document)
			require.True(t, ok, "document is %T", result.Document)
			if tt.want == nil {
				assert.Nil(t, joined.Webhooks)
			} else {
				assert.NotNil(t, joined.Webhooks)
				assert.Len(t, joined.Webhooks, len(tt.want))
			}

			yamlOut, err := yaml.Marshal(result.Document)
			require.NoError(t, err)
			jsonOut, err := json.Marshal(result.Document)
			require.NoError(t, err)
			for format, written := range map[string][]byte{"yaml": yamlOut, "json": jsonOut} {
				var root map[string]any
				require.NoError(t, yaml.Unmarshal(written, &root))
				webhooks, ok := root["webhooks"]
				require.Equal(t, tt.want != nil, ok, "%s: webhooks presence:\n%s", format, written)
				if ok {
					assert.Equal(t, tt.want, webhooks, "%s:\n%s", format, written)
				}

				again, err := parser.ParseWithOptions(parser.WithBytes(written))
				require.NoError(t, err)
				assert.Empty(t, again.Errors, "%s:\n%s", format, written)
			}
		})
	}
}

// A document built in Go carries no version of its own, so whether the result
// is 3.0 is read from the parse result.
func TestJoinEmptyWebhooksVersionFromParseResult(t *testing.T) {
	newDoc := func(title string, webhooks map[string]*parser.PathItem) parser.ParseResult {
		return parser.ParseResult{
			Version:    "3.1.0",
			OASVersion: parser.OASVersion310,
			Document: &parser.OAS3Document{
				OpenAPI:  "3.1.0",
				Info:     &parser.Info{Title: title, Version: "1"},
				Webhooks: webhooks,
			},
		}
	}
	result, err := JoinWithOptions(WithParsed(
		newDoc("A", map[string]*parser.PathItem{}),
		newDoc("B", nil),
	))
	require.NoError(t, err)
	joined, ok := result.Document.(*parser.OAS3Document)
	require.True(t, ok, "document is %T", result.Document)
	assert.NotNil(t, joined.Webhooks)
	assert.Empty(t, joined.Webhooks)
}

// A join writes `components` only when a document wrote one, even empty, and
// a 2.0 join writes no empty definitions, parameters, responses or
// securityDefinitions (#788).
func TestJoinComponentsPresence(t *testing.T) {
	tests := []struct {
		name  string
		specs []string
		// wantYAML and wantJSON are the whole joined document as written.
		wantYAML string
		wantJSON string
	}{
		{
			name: "3.0 documents declaring none",
			specs: []string{`openapi: 3.0.3
info:
  title: A
  version: "1"
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
`, `openapi: 3.0.3
info:
  title: B
  version: "1"
paths:
  /b:
    get:
      responses:
        "200":
          description: ok
`},
			wantYAML: `openapi: 3.0.3
info:
    title: A
    version: "1"
paths:
    /a:
        get:
            responses:
                "200":
                    description: ok
    /b:
        get:
            responses:
                "200":
                    description: ok
`,
			wantJSON: `{
  "openapi": "3.0.3",
  "info": {"title": "A", "version": "1"},
  "paths": {
    "/a": {"get": {"responses": {"200": {"description": "ok"}}}},
    "/b": {"get": {"responses": {"200": {"description": "ok"}}}}
  }
}`,
		},
		{
			name: "3.1 documents declaring none",
			specs: []string{`openapi: 3.1.0
info:
  title: A
  version: "1"
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
`, `openapi: 3.1.0
info:
  title: B
  version: "1"
webhooks:
  ping:
    post:
      responses:
        "200":
          description: ok
`},
			wantYAML: `openapi: 3.1.0
info:
    title: A
    version: "1"
paths:
    /a:
        get:
            responses:
                "200":
                    description: ok
webhooks:
    ping:
        post:
            responses:
                "200":
                    description: ok
`,
			wantJSON: `{
  "openapi": "3.1.0",
  "info": {"title": "A", "version": "1"},
  "paths": {"/a": {"get": {"responses": {"200": {"description": "ok"}}}}},
  "webhooks": {"ping": {"post": {"responses": {"200": {"description": "ok"}}}}}
}`,
		},
		{
			name: "second declares empty",
			specs: []string{`openapi: 3.0.3
info:
  title: A
  version: "1"
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
`, `openapi: 3.0.3
info:
  title: B
  version: "1"
paths: {}
components: {}
`},
			wantYAML: `openapi: 3.0.3
info:
    title: A
    version: "1"
paths:
    /a:
        get:
            responses:
                "200":
                    description: ok
components: {}
`,
			wantJSON: `{
  "openapi": "3.0.3",
  "info": {"title": "A", "version": "1"},
  "paths": {"/a": {"get": {"responses": {"200": {"description": "ok"}}}}},
  "components": {}
}`,
		},
		{
			name: "first declares schemas",
			specs: []string{`openapi: 3.0.3
info:
  title: A
  version: "1"
paths: {}
components:
  schemas:
    Pet:
      type: object
`, `openapi: 3.0.3
info:
  title: B
  version: "1"
paths: {}
`},
			wantYAML: `openapi: 3.0.3
info:
    title: A
    version: "1"
paths: {}
components:
    schemas:
        Pet:
            type: object
`,
			wantJSON: `{
  "openapi": "3.0.3",
  "info": {"title": "A", "version": "1"},
  "paths": {},
  "components": {"schemas": {"Pet": {"type": "object"}}}
}`,
		},
		{
			name: "first declares empty",
			specs: []string{`openapi: 3.0.3
info:
  title: A
  version: "1"
paths: {}
components: {}
`, `openapi: 3.0.3
info:
  title: B
  version: "1"
paths:
  /b:
    get:
      responses:
        "200":
          description: ok
`},
			wantYAML: `openapi: 3.0.3
info:
    title: A
    version: "1"
paths:
    /b:
        get:
            responses:
                "200":
                    description: ok
components: {}
`,
			wantJSON: `{
  "openapi": "3.0.3",
  "info": {"title": "A", "version": "1"},
  "paths": {"/b": {"get": {"responses": {"200": {"description": "ok"}}}}},
  "components": {}
}`,
		},
		{
			name: "2.0 documents declaring none",
			specs: []string{`swagger: "2.0"
info:
  title: A
  version: "1"
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
`, `swagger: "2.0"
info:
  title: B
  version: "1"
paths:
  /b:
    get:
      responses:
        "200":
          description: ok
`},
			wantYAML: `swagger: "2.0"
info:
    title: A
    version: "1"
paths:
    /a:
        get:
            responses:
                "200":
                    description: ok
    /b:
        get:
            responses:
                "200":
                    description: ok
`,
			wantJSON: `{
  "swagger": "2.0",
  "info": {"title": "A", "version": "1"},
  "paths": {
    "/a": {"get": {"responses": {"200": {"description": "ok"}}}},
    "/b": {"get": {"responses": {"200": {"description": "ok"}}}}
  }
}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			docs := make([]parser.ParseResult, 0, len(tt.specs))
			for i, spec := range tt.specs {
				pr, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
				require.NoError(t, err)
				require.Empty(t, pr.Errors)
				pr.SourcePath = fmt.Sprintf("doc%d.yaml", i)
				docs = append(docs, *pr)
			}

			result, err := JoinWithOptions(WithParsed(docs...))
			require.NoError(t, err)
			assert.Empty(t, result.Warnings)

			yamlOut, err := yaml.Marshal(result.Document)
			require.NoError(t, err)
			assert.Equal(t, tt.wantYAML, string(yamlOut))
			jsonOut, err := json.Marshal(result.Document)
			require.NoError(t, err)
			assert.JSONEq(t, tt.wantJSON, string(jsonOut))
		})
	}
}

// A document that writes only an empty map inside components still wrote
// components, so the joined document keeps a components object (#788).
func TestJoinKeepsComponentsHoldingAnEmptyMap(t *testing.T) {
	docs := make([]parser.ParseResult, 0, 2)
	for _, spec := range []string{`openapi: 3.0.3
info:
  title: A
  version: "1"
paths: {}
`, `openapi: 3.0.3
info:
  title: B
  version: "1"
paths: {}
components:
  schemas: {}
`} {
		parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
		require.NoError(t, err)
		docs = append(docs, *parsed)
	}
	result, err := JoinWithOptions(WithParsed(docs...))
	require.NoError(t, err)
	joined, ok := result.Document.(*parser.OAS3Document)
	require.True(t, ok, "document is %T", result.Document)
	assert.NotNil(t, joined.Components)
}
