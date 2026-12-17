package parser

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

// resolveRuns is how many times a determinism test parses its document. Go
// starts each map range at a random position, so a result that depends on the
// order shows up as a second distinct result within a few runs.
const resolveRuns = 50

// resolvedOutcome is everything a caller can observe about a resolved parse.
type resolvedOutcome struct {
	data, document string
	errors         []string
	warnings       []string
}

func resolveOutcome(t *testing.T, opts ...Option) (resolvedOutcome, *ParseResult) {
	t.Helper()
	result, err := ParseWithOptions(append([]Option{WithResolveRefs(true)}, opts...)...)
	require.NoError(t, err)
	data, err := json.Marshal(result.Data)
	require.NoError(t, err)
	document, err := json.Marshal(result.Document)
	require.NoError(t, err)
	errs := make([]string, 0, len(result.Errors))
	for _, e := range result.Errors {
		errs = append(errs, e.Error())
	}
	return resolvedOutcome{data: string(data), document: string(document), errors: errs, warnings: result.Warnings}, result
}

// requireStableResolution parses with resolution on resolveRuns times and
// requires every run to give the first run's outcome. It returns the first.
func requireStableResolution(t *testing.T, opts ...Option) *ParseResult {
	t.Helper()
	first, result := resolveOutcome(t, opts...)
	for run := 1; run < resolveRuns; run++ {
		got, _ := resolveOutcome(t, opts...)
		require.Equal(t, first, got, "run %d resolved the document differently from the first run", run)
	}
	return result
}

// yamlValue decodes a YAML value written in a test.
func yamlValue(t *testing.T, text string) any {
	t.Helper()
	var v any
	require.NoError(t, yaml.Unmarshal([]byte(text), &v))
	return v
}

// at returns the value at the dot-separated path in data.
func at(t *testing.T, data map[string]any, path ...string) any {
	t.Helper()
	var cur any = data
	for _, key := range path {
		m, ok := cur.(map[string]any)
		require.True(t, ok, "no object at %s", key)
		cur, ok = m[key]
		require.True(t, ok, "no key %s", key)
	}
	return cur
}

func hasCircularWarning(result *ParseResult) bool {
	for _, w := range result.Warnings {
		if strings.Contains(w, "Circular references detected") {
			return true
		}
	}
	return false
}

// A schema that refers to itself is inlined once where the document declares
// it, and once at each use, and the $ref that would repeat it is left exactly as
// written, with nothing from the schema merged into it.
func TestResolveIsStable_CircularSchemaFixture(t *testing.T) {
	result := requireStableResolution(t, WithFilePath(filepath.Join("..", "testdata", "circular-schema.yaml")))
	assert.True(t, hasCircularWarning(result))

	assert.Equal(t, yamlValue(t, `
type: object
properties:
  value: {type: string}
  next:
    type: object
    properties:
      value: {type: string}
      next: {$ref: '#/components/schemas/Node'}
`), at(t, result.Data, "components", "schemas", "Node"))
	assert.Equal(t, yamlValue(t, `
type: object
properties:
  value: {type: string}
  next: {$ref: '#/components/schemas/Node'}
`), at(t, result.Data, "paths", "/test", "get", "responses", "200", "content", "application/json", "schema"))
}

// Each case is a document and what resolution makes of the parts named.
func TestResolveIsStable_ByRule(t *testing.T) {
	tests := []struct {
		name     string
		spec     string
		circular bool
		want     map[string]string // dot-free path, joined by "|", to the YAML wanted there
	}{
		{
			name: "self reference with siblings beside the $ref",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /node:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {$ref: '#/components/schemas/Node'}
components:
  schemas:
    Node:
      type: object
      title: Node
      description: a node
      required: [value]
      additionalProperties: false
      properties:
        value: {type: string}
        weight: {type: number}
        tag: {type: string}
        next: {$ref: '#/components/schemas/Node', description: the next node}
`,
			circular: true,
			want: map[string]string{
				"components|schemas|Node": `
type: object
title: Node
description: a node
required: [value]
additionalProperties: false
properties:
  value: {type: string}
  weight: {type: number}
  tag: {type: string}
  next:
    type: object
    title: Node
    description: a node
    required: [value]
    additionalProperties: false
    properties:
      value: {type: string}
      weight: {type: number}
      tag: {type: string}
      next: {$ref: '#/components/schemas/Node', description: the next node}
`,
				"paths|/node|get|responses|200|content|application/json|schema": `
type: object
title: Node
description: a node
required: [value]
additionalProperties: false
properties:
  value: {type: string}
  weight: {type: number}
  tag: {type: string}
  next: {$ref: '#/components/schemas/Node', description: the next node}
`,
			},
		},
		{
			name: "a cycle through three schemas, entered from each",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {$ref: '#/components/schemas/A'}
  /b:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {$ref: '#/components/schemas/B'}
  /c:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {$ref: '#/components/schemas/C'}
components:
  schemas:
    A:
      type: object
      properties:
        name: {type: string}
        b: {$ref: '#/components/schemas/B'}
    B:
      type: object
      properties:
        name: {type: string}
        c: {$ref: '#/components/schemas/C'}
    C:
      type: object
      properties:
        name: {type: string}
        a: {$ref: '#/components/schemas/A'}
`,
			circular: true,
			want: map[string]string{
				"components|schemas|A": `
type: object
properties:
  name: {type: string}
  b:
    type: object
    properties:
      name: {type: string}
      c:
        type: object
        properties:
          name: {type: string}
          a:
            type: object
            properties:
              name: {type: string}
              b: {$ref: '#/components/schemas/B'}
`,
				"paths|/b|get|responses|200|content|application/json|schema": `
type: object
properties:
  name: {type: string}
  c:
    type: object
    properties:
      name: {type: string}
      a:
        type: object
        properties:
          name: {type: string}
          b: {$ref: '#/components/schemas/B'}
`,
			},
		},
		{
			name: "a chain of references ends at the schema it leads to",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /x:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {$ref: '#/components/schemas/X'}
components:
  schemas:
    X: {$ref: '#/components/schemas/Y', description: dropped}
    Y: {$ref: '#/components/schemas/Z'}
    Z: {type: string, enum: [a, b, c], description: a letter}
    Loop: {$ref: '#/components/schemas/Loop'}
`,
			circular: true,
			want: map[string]string{
				"components|schemas|X": `{type: string, enum: [a, b, c], description: a letter}`,
				"components|schemas|Y": `{type: string, enum: [a, b, c], description: a letter}`,
				"paths|/x|get|responses|200|content|application/json|schema": `{type: string, enum: [a, b, c], description: a letter}`,
				"components|schemas|Loop":                                    `{$ref: '#/components/schemas/Loop'}`,
			},
		},
		{
			name: "a schema leading to a cycle without being on it",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /w:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {$ref: '#/components/schemas/Wrapper'}
components:
  schemas:
    Wrapper:
      type: object
      properties:
        first: {$ref: '#/components/schemas/Node'}
        second: {$ref: '#/components/schemas/Node'}
        label: {type: string}
    Node:
      type: object
      properties:
        next: {$ref: '#/components/schemas/Node'}
`,
			circular: true,
			want: map[string]string{
				"paths|/w|get|responses|200|content|application/json|schema": `
type: object
properties:
  first:
    type: object
    properties:
      next: {$ref: '#/components/schemas/Node'}
  second:
    type: object
    properties:
      next: {$ref: '#/components/schemas/Node'}
  label: {type: string}
`,
			},
		},
		{
			name: "the same target from many places",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /p:
    get:
      parameters:
        - {$ref: '#/components/parameters/Limit'}
        - {$ref: '#/components/parameters/Limit'}
      responses:
        "200": {$ref: '#/components/responses/Pets'}
        "201": {$ref: '#/components/responses/Pets'}
        "202": {$ref: '#/components/responses/Pets'}
components:
  parameters:
    Limit: {name: limit, in: query, schema: {$ref: '#/components/schemas/Count'}}
  responses:
    Pets:
      description: pets
      content:
        application/json:
          schema: {type: array, items: {$ref: '#/components/schemas/Pet'}}
  schemas:
    Count: {type: integer, minimum: 1}
    Pet:
      type: object
      properties:
        id: {$ref: '#/components/schemas/Count'}
        name: {type: string}
`,
			want: map[string]string{
				"paths|/p|get|responses|201": `
description: pets
content:
  application/json:
    schema:
      type: array
      items:
        type: object
        properties:
          id: {type: integer, minimum: 1}
          name: {type: string}
`,
				"components|parameters|Limit": `{name: limit, in: query, schema: {type: integer, minimum: 1}}`,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := requireStableResolution(t, WithBytes([]byte(tt.spec)))
			assert.Equal(t, tt.circular, hasCircularWarning(result))
			for path, want := range tt.want {
				assert.Equal(t, yamlValue(t, want), at(t, result.Data, strings.Split(path, "|")...), path)
			}
		})
	}
}

// Schemas that each refer to every other one: each use is expanded until it
// meets a schema already being expanded around it, so every member of the cycle
// is reached from every other, in every order.
func TestResolveIsStable_FullyConnected(t *testing.T) {
	result := requireStableResolution(t, WithBytes([]byte(fullyConnectedSchemas(4))))
	assert.True(t, hasCircularWarning(result))

	// N0 as declared: each other schema inlined, each of those inlining the two
	// left, and so on, until a schema already on the way is met.
	n0 := at(t, result.Data, "components", "schemas", "N0")
	assert.Equal(t, "#/components/schemas/N1",
		at(t, n0.(map[string]any), "properties", "p1", "properties", "p0", "properties", "p1", "$ref"))
	assert.Equal(t, "#/components/schemas/N2",
		at(t, n0.(map[string]any), "properties", "p1", "properties", "p2", "properties", "p3", "properties", "p2", "$ref"))
}

// A document whose expansion passes a limit comes back exactly as written, on
// every run, with the limit as its only warning.
func TestResolveIsStable_Limits(t *testing.T) {
	tests := []struct {
		name  string
		spec  string
		opts  []Option
		limit string
	}{
		{
			name:  "node limit",
			spec:  fullyConnectedSchemas(5),
			opts:  []Option{WithMaxResolvedNodes(2000)},
			limit: "resolved_nodes",
		},
		{
			name: "depth limit",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {$ref: '#/components/schemas/A'}
components:
  schemas:
    A: {type: object, properties: {b: {$ref: '#/components/schemas/B'}, s: {type: string}}}
    B: {type: object, properties: {c: {$ref: '#/components/schemas/C'}, s: {type: string}}}
    C: {type: object, properties: {d: {$ref: '#/components/schemas/D'}, s: {type: string}}}
    D: {type: object, properties: {s: {type: string}}}
`,
			opts:  []Option{WithMaxRefDepth(12)},
			limit: "ref_depth",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			plain, err := ParseWithOptions(WithBytes([]byte(tt.spec)))
			require.NoError(t, err)

			result := requireStableResolution(t, append([]Option{WithBytes([]byte(tt.spec))}, tt.opts...)...)
			assert.Equal(t, plain.Data, result.Data, "the document must come back exactly as written")
			require.Len(t, result.Warnings, 1)
			assert.Contains(t, result.Warnings[0], tt.limit)
		})
	}
}

// With the shared copy off, each place a target is used holds its own copy.
func TestResolveAllRefs_DeepCopyDoesNotShare(t *testing.T) {
	doc, ok := yamlValue(t, `
a: {$ref: '#/defs/Pet'}
b: {$ref: '#/defs/Pet'}
defs:
  Pet: {type: object, properties: {tags: {type: array, items: {$ref: '#/defs/Tag'}}}}
  Tag: {type: string}
`).(map[string]any)
	require.True(t, ok)
	r := NewRefResolver("", 0, 0, 0)
	require.NoError(t, r.ResolveAllRefs(doc))

	want := yamlValue(t, `{type: object, properties: {tags: {type: array, items: {type: string}}}}`)
	assert.Equal(t, want, doc["a"])
	assert.Equal(t, want, doc["b"])
	at(t, doc, "a", "properties", "tags").(map[string]any)["type"] = "changed"
	assert.Equal(t, "array", at(t, doc, "b", "properties", "tags", "type"))
	assert.Equal(t, "array", at(t, doc, "defs", "Pet", "properties", "tags", "type"))
}

// More external documents than may be cached leaves the document as written,
// with the limit as its only warning: which references were read before it was
// met is a matter of order, so none of them is reported.
func TestResolveIsStable_CacheLimit(t *testing.T) {
	dir := t.TempDir()
	var spec strings.Builder
	spec.WriteString(`openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
`)
	for i := range 6 {
		name := fmt.Sprintf("s%d.yaml", i)
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte("type: string\n"), 0o600))
		fmt.Fprintf(&spec, "    S%d: {$ref: './%s'}\n", i, name)
	}
	spec.WriteString("    Broken: {$ref: './missing.yaml'}\n")
	path := filepath.Join(dir, "openapi.yaml")
	require.NoError(t, os.WriteFile(path, []byte(spec.String()), 0o600))

	plain, err := ParseWithOptions(WithFilePath(path))
	require.NoError(t, err)

	result := requireStableResolution(t, WithFilePath(path), WithMaxCachedDocuments(3))
	assert.Equal(t, plain.Data, result.Data, "the document must come back exactly as written")
	require.Len(t, result.Warnings, 1)
	assert.Contains(t, result.Warnings[0], "cached_documents")
	assert.False(t, hasCircularWarning(result))
}
