package joiner

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"

	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/parser"
	"github.com/erraggy/oastools/validator"
)

// parseDocs parses each spec, naming the documents doc0.yaml, doc1.yaml and on.
func parseDocs(t *testing.T, specs ...string) []parser.ParseResult {
	t.Helper()
	docs := make([]parser.ParseResult, 0, len(specs))
	for i, spec := range specs {
		pr, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
		require.NoError(t, err)
		require.Empty(t, pr.Errors)
		pr.SourcePath = fmt.Sprintf("doc%d.yaml", i)
		docs = append(docs, *pr)
	}
	return docs
}

// A field the joined document's version does not define is not written, and a
// warning names each value left out (#771).
func TestJoinWritesOnlyWhatTheVersionDefines(t *testing.T) {
	tests := []struct {
		name  string
		specs []string
		// wantYAML and wantJSON are the whole joined document as written.
		wantYAML string
		wantJSON string
		// wantWarnings are the join's warnings other than the version mismatch
		// and servers per path notices, in order.
		wantWarnings []string
	}{
		{
			name: "3.1 webhooks and dialect into a 3.0 result",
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
jsonSchemaDialect: https://example.com/dialect
webhooks:
  pong:
    post:
      responses:
        "200":
          description: ok
  ping:
    post:
      responses:
        "200":
          description: ok
components:
  schemas:
    Pet:
      type: object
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
components:
    schemas:
        Pet:
            type: object
`,
			wantJSON: `{
  "openapi": "3.0.3",
  "info": {"title": "A", "version": "1"},
  "paths": {"/a": {"get": {"responses": {"200": {"description": "ok"}}}}},
  "components": {"schemas": {"Pet": {"type": "object"}}}
}`,
			wantWarnings: []string{
				"jsonSchemaDialect 'https://example.com/dialect' of doc1.yaml is not kept: the joined document declares OpenAPI 3.0.3, which has no jsonSchemaDialect (introduced in OpenAPI 3.1.0)",
				"webhooks 'ping', 'pong' of doc1.yaml are not kept: the joined document declares OpenAPI 3.0.3, which has no webhooks (introduced in OpenAPI 3.1.0)",
			},
		},
		{
			name: "3.2 tag fields into a 3.1 result",
			specs: []string{`openapi: 3.1.0
info:
  title: A
  version: "1"
webhooks:
  ping:
    post:
      responses:
        "200":
          description: ok
tags:
  - name: first
`, `openapi: 3.2.0
info:
  title: B
  version: "1"
webhooks:
  pong:
    post:
      responses:
        "200":
          description: ok
tags:
  - name: parent
    summary: Parent
    description: The parent
    kind: nav
  - name: child
    parent: parent
  - name: plain
components: {}
`},
			wantYAML: `openapi: 3.1.0
info:
    title: A
    version: "1"
webhooks:
    ping:
        post:
            responses:
                "200":
                    description: ok
    pong:
        post:
            responses:
                "200":
                    description: ok
components: {}
tags:
    - name: first
    - name: parent
      description: The parent
    - name: child
    - name: plain
`,
			wantJSON: `{
  "openapi": "3.1.0",
  "info": {"title": "A", "version": "1"},
  "webhooks": {
    "ping": {"post": {"responses": {"200": {"description": "ok"}}}},
    "pong": {"post": {"responses": {"200": {"description": "ok"}}}}
  },
  "components": {},
  "tags": [
    {"name": "first"},
    {"name": "parent", "description": "The parent"},
    {"name": "child"},
    {"name": "plain"}
  ]
}`,
			wantWarnings: []string{
				"summary on tag 'parent' of doc1.yaml is not kept: the joined document declares OpenAPI 3.1.0, which has no summary on a Tag Object (introduced in OpenAPI 3.2.0)",
				"parent on tag 'child' of doc1.yaml is not kept: the joined document declares OpenAPI 3.1.0, which has no parent on a Tag Object (introduced in OpenAPI 3.2.0)",
				"kind on tag 'parent' of doc1.yaml is not kept: the joined document declares OpenAPI 3.1.0, which has no kind on a Tag Object (introduced in OpenAPI 3.2.0)",
			},
		},
		{
			name: "webhooks of two documents into a 3.0 result collide with nothing",
			specs: []string{`openapi: 3.0.3
info:
  title: A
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
`, `openapi: 3.2.0
info:
  title: C
  version: "1"
webhooks:
  ping:
    post:
      responses:
        "204":
          description: gone
`},
			wantYAML: `openapi: 3.0.3
info:
    title: A
    version: "1"
paths: {}
`,
			wantJSON: `{
  "openapi": "3.0.3",
  "info": {"title": "A", "version": "1"},
  "paths": {}
}`,
			wantWarnings: []string{
				"webhooks 'ping' of doc1.yaml is not kept: the joined document declares OpenAPI 3.0.3, which has no webhooks (introduced in OpenAPI 3.1.0)",
				"webhooks 'ping' of doc2.yaml is not kept: the joined document declares OpenAPI 3.0.3, which has no webhooks (introduced in OpenAPI 3.1.0)",
			},
		},
		{
			name: "older documents into a 3.2 result lose nothing",
			specs: []string{`openapi: 3.2.0
info:
  title: A
  version: "1"
paths: {}
tags:
  - name: parent
    kind: nav
components:
  mediaTypes:
    Json:
      schema:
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
components:
  pathItems:
    Shared:
      get:
        responses:
          "200":
            description: ok
`},
			wantYAML: `openapi: 3.2.0
info:
    title: A
    version: "1"
paths: {}
webhooks:
    ping:
        post:
            responses:
                "200":
                    description: ok
components:
    pathItems:
        Shared:
            get:
                responses:
                    "200":
                        description: ok
    mediaTypes:
        Json:
            schema:
                type: object
tags:
    - name: parent
      kind: nav
`,
			wantJSON: `{
  "openapi": "3.2.0",
  "info": {"title": "A", "version": "1"},
  "paths": {},
  "webhooks": {"ping": {"post": {"responses": {"200": {"description": "ok"}}}}},
  "components": {
    "pathItems": {"Shared": {"get": {"responses": {"200": {"description": "ok"}}}}},
    "mediaTypes": {"Json": {"schema": {"type": "object"}}}
  },
  "tags": [{"name": "parent", "kind": "nav"}]
}`,
		},
		{
			name: "a 2.0 tag kind",
			specs: []string{`swagger: "2.0"
info:
  title: A
  version: "1"
paths: {}
tags:
  - name: pets
    kind: nav
`, `swagger: "2.0"
info:
  title: B
  version: "1"
paths: {}
tags:
  - name: owners
    summary: Owners
`},
			wantYAML: `swagger: "2.0"
info:
    title: A
    version: "1"
paths: {}
tags:
    - name: pets
    - name: owners
`,
			wantJSON: `{
  "swagger": "2.0",
  "info": {"title": "A", "version": "1"},
  "paths": {},
  "tags": [{"name": "pets"}, {"name": "owners"}]
}`,
			wantWarnings: []string{
				"kind on tag 'pets' of doc0.yaml is not kept: the joined document declares OpenAPI 2.0, which has no kind on a Tag Object (introduced in OpenAPI 3.2.0)",
				"summary on tag 'owners' of doc1.yaml is not kept: the joined document declares OpenAPI 2.0, which has no summary on a Tag Object (introduced in OpenAPI 3.2.0)",
			},
		},
		{
			name: "the first document's own newer fields",
			specs: []string{`openapi: 3.0.3
info:
  title: A
  summary: Short
  version: "1"
  license:
    name: MIT
    identifier: MIT
servers:
  - url: https://a.example.com
    name: Production
paths: {}
`, `openapi: 3.0.3
info:
  title: B
  version: "1"
servers:
  - url: https://a.example.com
    name: Production
paths: {}
`},
			wantYAML: `openapi: 3.0.3
info:
    title: A
    license:
        name: MIT
    version: "1"
servers:
    - url: https://a.example.com
paths: {}
`,
			wantJSON: `{
  "openapi": "3.0.3",
  "info": {"title": "A", "license": {"name": "MIT"}, "version": "1"},
  "servers": [{"url": "https://a.example.com"}],
  "paths": {}
}`,
			wantWarnings: []string{
				"info.summary of doc0.yaml is not kept: the joined document declares OpenAPI 3.0.3, which has no summary on an Info Object (introduced in OpenAPI 3.1.0)",
				"info.license.identifier of doc0.yaml is not kept: the joined document declares OpenAPI 3.0.3, which has no identifier on a License Object (introduced in OpenAPI 3.1.0)",
				"name on server 'https://a.example.com' of doc0.yaml is not kept: the joined document declares OpenAPI 3.0.3, which has no name on a Server Object (introduced in OpenAPI 3.2.0)",
			},
		},
		{
			name: "a 2.0 first document's info summary and license identifier",
			specs: []string{`swagger: "2.0"
info:
  title: A
  summary: Short
  version: "1"
  license:
    name: MIT
    identifier: MIT
paths: {}
`, `swagger: "2.0"
info:
  title: B
  version: "1"
paths: {}
`},
			wantYAML: `swagger: "2.0"
info:
    title: A
    license:
        name: MIT
    version: "1"
paths: {}
`,
			wantJSON: `{
  "swagger": "2.0",
  "info": {"title": "A", "license": {"name": "MIT"}, "version": "1"},
  "paths": {}
}`,
			wantWarnings: []string{
				"info.summary of doc0.yaml is not kept: the joined document declares OpenAPI 2.0, which has no summary on an Info Object (introduced in OpenAPI 3.1.0)",
				"info.license.identifier of doc0.yaml is not kept: the joined document declares OpenAPI 2.0, which has no identifier on a License Object (introduced in OpenAPI 3.1.0)",
			},
		},
		{
			name: "a later document's server names stated on its path items",
			specs: []string{`openapi: 3.1.0
info:
  title: A
  version: "1"
servers:
  - url: https://a.example.com
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
`, `openapi: 3.2.0
info:
  title: B
  version: "1"
servers:
  - url: https://b.example.com
    name: B
paths:
  /b:
    get:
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
        servers:
            - url: https://a.example.com
    /b:
        get:
            responses:
                "200":
                    description: ok
        servers:
            - url: https://b.example.com
`,
			wantJSON: `{
  "openapi": "3.1.0",
  "info": {"title": "A", "version": "1"},
  "paths": {
    "/a": {"get": {"responses": {"200": {"description": "ok"}}}, "servers": [{"url": "https://a.example.com"}]},
    "/b": {"get": {"responses": {"200": {"description": "ok"}}}, "servers": [{"url": "https://b.example.com"}]}
  }
}`,
			wantWarnings: []string{
				"name on server 'https://b.example.com' of doc1.yaml is not kept: the joined document declares OpenAPI 3.1.0, which has no name on a Server Object (introduced in OpenAPI 3.2.0)",
			},
		},
		{
			name: "3.1 fields into a 3.0.4 result",
			specs: []string{`openapi: 3.0.4
info:
  title: A
  version: "1"
paths: {}
`, `openapi: 3.1.0
info:
  title: B
  version: "1"
jsonSchemaDialect: https://example.com/dialect
webhooks:
  ping:
    post:
      responses:
        "200":
          description: ok
components: {}
`},
			wantYAML: `openapi: 3.0.4
info:
    title: A
    version: "1"
paths: {}
components: {}
`,
			wantJSON: `{
  "openapi": "3.0.4",
  "info": {"title": "A", "version": "1"},
  "paths": {},
  "components": {}
}`,
			wantWarnings: []string{
				"jsonSchemaDialect 'https://example.com/dialect' of doc1.yaml is not kept: the joined document declares OpenAPI 3.0.4, which has no jsonSchemaDialect (introduced in OpenAPI 3.1.0)",
				"webhooks 'ping' of doc1.yaml is not kept: the joined document declares OpenAPI 3.0.4, which has no webhooks (introduced in OpenAPI 3.1.0)",
			},
		},
		{
			name: "3.2 fields into a 3.1.2 result",
			specs: []string{`openapi: 3.1.2
info:
  title: A
  version: "1"
paths: {}
`, `openapi: 3.2.0
info:
  title: B
  version: "1"
tags:
  - name: pets
    kind: nav
components: {}
`},
			wantYAML: `openapi: 3.1.2
info:
    title: A
    version: "1"
paths: {}
components: {}
tags:
    - name: pets
`,
			wantJSON: `{
  "openapi": "3.1.2",
  "info": {"title": "A", "version": "1"},
  "paths": {},
  "components": {},
  "tags": [{"name": "pets"}]
}`,
			wantWarnings: []string{
				"kind on tag 'pets' of doc1.yaml is not kept: the joined document declares OpenAPI 3.1.2, which has no kind on a Tag Object (introduced in OpenAPI 3.2.0)",
			},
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

			var warnings []string
			for _, w := range result.StructuredWarnings {
				if w.Category == WarnVersionMismatch || w.Category == WarnServersPerPath {
					continue
				}
				assert.Equal(t, WarnFieldNotInVersion, w.Category, w.Message)
				warnings = append(warnings, w.Message)
			}
			assert.Equal(t, tt.wantWarnings, warnings)
			assert.Zero(t, result.CollisionCount)

			yamlOut, err := yaml.Marshal(result.Document)
			require.NoError(t, err)
			assert.Equal(t, tt.wantYAML, string(yamlOut))
			jsonOut, err := json.Marshal(result.Document)
			require.NoError(t, err)
			assert.JSONEq(t, tt.wantJSON, string(jsonOut))
		})
	}
}

// The warning says where the value left out was written, and what it was.
func TestFieldNotInVersionWarningLocation(t *testing.T) {
	base := []byte(`openapi: 3.0.3
info:
  title: A
  version: "1"
paths: {}
`)
	later := []byte(`openapi: 3.2.0
info:
  title: B
  version: "1"
webhooks:
  ping:
    post:
      responses:
        "200":
          description: ok
tags:
  - name: other
  - name: pets
    kind: nav
`)
	specs := [][]byte{base, later}
	docs := make([]parser.ParseResult, 0, len(specs))
	maps := make(map[string]*parser.SourceMap, len(specs))
	for i, spec := range specs {
		pr, err := parser.ParseWithOptions(parser.WithBytes(spec), parser.WithSourceMap(true))
		require.NoError(t, err)
		pr.SourcePath = fmt.Sprintf("doc%d.yaml", i)
		maps[pr.SourcePath] = pr.SourceMap
		docs = append(docs, *pr)
	}

	result, err := JoinWithOptions(WithParsed(docs...), WithSourceMaps(maps))
	require.NoError(t, err)

	fieldWarnings := result.StructuredWarnings.ByCategory(WarnFieldNotInVersion)
	got := make([]string, 0, len(fieldWarnings))
	for _, w := range fieldWarnings {
		assert.True(t, w.HasLocation(), w.Message)
		got = append(got, fmt.Sprintf("%s %s %s %v", w.Path, w.SourceFile, w.Severity, w.Context))
	}
	assert.Equal(t, []string{
		"webhooks doc1.yaml warning map[declared_version:3.0.3 introduced_in:3.1.0 names:[ping]]",
		"tags[1] doc1.yaml warning map[declared_version:3.0.3 introduced_in:3.2.0 names:[pets]]",
	}, got)
}

// components.pathItems and components.mediaTypes are carried whatever version
// the joined document declares, so a $ref to an entry of either still
// resolves in it.
func TestJoinCarriesTheComponentsAReferenceNames(t *testing.T) {
	tests := []struct {
		name  string
		specs []string
	}{
		{
			name: "a path item into a 3.0 result",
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
paths:
  /b:
    $ref: '#/components/pathItems/B'
components:
  pathItems:
    B:
      get:
        responses:
          "200":
            description: ok
`},
		},
		{
			name: "a media type into a 3.1 result",
			specs: []string{`openapi: 3.1.0
info:
  title: A
  version: "1"
paths: {}
`, `openapi: 3.2.0
info:
  title: M
  version: "1"
paths:
  /m:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              $ref: '#/components/mediaTypes/Json'
components:
  mediaTypes:
    Json:
      schema:
        type: object
`},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := JoinWithOptions(WithParsed(parseDocs(t, tt.specs...)...))
			require.NoError(t, err)
			data, err := yaml.Marshal(result.Document)
			require.NoError(t, err)
			var written map[string]any
			require.NoError(t, yaml.Unmarshal(data, &written))
			refs := refsIn(written)
			require.NotEmpty(t, refs)
			for _, ref := range refs {
				_, found := pathutil.ResolvePointer(written, ref)
				assert.True(t, found, "%s names nothing in the joined document", ref)
			}

			reparsed, err := parser.ParseWithOptions(parser.WithBytes(data))
			require.NoError(t, err)
			validated, err := validator.ValidateWithOptions(validator.WithParsed(*reparsed))
			require.NoError(t, err)
			for _, issue := range validated.Errors {
				assert.NotContains(t, issue.Message, "$ref", "%s", issue)
			}
		})
	}
}

// refsIn returns every $ref value in v, a decoded document.
func refsIn(v any) []string {
	var refs []string
	switch v := v.(type) {
	case map[string]any:
		for key, value := range v {
			if ref, ok := value.(string); ok && key == "$ref" {
				refs = append(refs, ref)
				continue
			}
			refs = append(refs, refsIn(value)...)
		}
	case []any:
		for _, value := range v {
			refs = append(refs, refsIn(value)...)
		}
	}
	return refs
}
