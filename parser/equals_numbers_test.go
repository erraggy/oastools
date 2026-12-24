package parser

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A number decodes to an int from YAML and a float64 from JSON. The two
// documents are equal wherever a field holds any value.
func TestEqualsReadsNumbersByValue(t *testing.T) {
	const yamlOAS3 = `
openapi: 3.1.0
info: {title: t, version: "1", x-n: 1000000}
paths:
  /p:
    get:
      parameters:
        - {name: q, in: query, example: 1000000, schema: {type: integer}}
      responses:
        "200":
          description: ok
          headers:
            H: {example: 1000000, schema: {type: integer}}
          content:
            application/json:
              example: [1000000]
              examples: {one: {value: {n: 1000000}}}
          links:
            next: {operationId: o, parameters: {n: 1000000}, requestBody: 1000000}
components:
  schemas:
    S:
      type: integer
      enum: [1, 1000000]
      default: 1
      example: 1
      examples: [1]
      const: 1
      exclusiveMinimum: 0
      exclusiveMaximum: 1000000
      x-n: {list: [1000000]}
      externalDocs: {url: "https://example.com", x-n: 1}
`
	const jsonOAS3 = `{
  "openapi": "3.1.0",
  "info": {"title": "t", "version": "1", "x-n": 1000000},
  "paths": {"/p": {"get": {
    "parameters": [{"name": "q", "in": "query", "example": 1000000, "schema": {"type": "integer"}}],
    "responses": {"200": {
      "description": "ok",
      "headers": {"H": {"example": 1000000, "schema": {"type": "integer"}}},
      "content": {"application/json": {"example": [1000000], "examples": {"one": {"value": {"n": 1000000}}}}},
      "links": {"next": {"operationId": "o", "parameters": {"n": 1000000}, "requestBody": 1000000}}
    }}
  }}},
  "components": {"schemas": {"S": {
    "type": "integer",
    "enum": [1, 1000000],
    "default": 1,
    "example": 1,
    "examples": [1],
    "const": 1,
    "exclusiveMinimum": 0,
    "exclusiveMaximum": 1000000,
    "x-n": {"list": [1000000]},
    "externalDocs": {"url": "https://example.com", "x-n": 1}
  }}}
}`
	const yamlOAS2 = `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /p:
    get:
      parameters:
        - {name: q, in: query, type: array, default: [1], items: {type: integer, enum: [1], default: 1}}
        - {name: r, in: query, type: integer, enum: [1, 2], default: 1}
      responses:
        "200":
          description: ok
          headers:
            H: {type: integer, enum: [1, 2], default: 1}
          examples: {application/json: {n: 1}}
`
	const jsonOAS2 = `{
  "swagger": "2.0",
  "info": {"title": "t", "version": "1"},
  "paths": {"/p": {"get": {
    "parameters": [
      {"name": "q", "in": "query", "type": "array", "default": [1], "items": {"type": "integer", "enum": [1], "default": 1}},
      {"name": "r", "in": "query", "type": "integer", "enum": [1, 2], "default": 1}
    ],
    "responses": {"200": {
      "description": "ok",
      "headers": {"H": {"type": "integer", "enum": [1, 2], "default": 1}},
      "examples": {"application/json": {"n": 1}}
    }}
  }}}
}`
	for _, tc := range []struct{ name, yaml, json string }{
		{"OAS 3.1", yamlOAS3, jsonOAS3},
		{"OAS 2.0", yamlOAS2, jsonOAS2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fromYAML, err := ParseWithOptions(WithBytes([]byte(tc.yaml)))
			require.NoError(t, err)
			require.Empty(t, fromYAML.Errors)
			fromJSON, err := ParseWithOptions(WithBytes([]byte(tc.json)))
			require.NoError(t, err)
			require.Empty(t, fromJSON.Errors)
			assert.True(t, fromYAML.Equals(fromJSON))
			assert.True(t, fromJSON.Equals(fromYAML))
		})
	}
}

// Each field that holds any value tells two different numbers apart.
func TestSchemaEqualsTellsNumbersApart(t *testing.T) {
	for name, build := range map[string]func(any) *Schema{
		"enum":             func(v any) *Schema { return &Schema{Enum: []any{v}} },
		"examples":         func(v any) *Schema { return &Schema{Examples: []any{v}} },
		"default":          func(v any) *Schema { return &Schema{Default: v} },
		"example":          func(v any) *Schema { return &Schema{Example: v} },
		"const":            func(v any) *Schema { return &Schema{Const: v} },
		"exclusiveMinimum": func(v any) *Schema { return &Schema{ExclusiveMinimum: v} },
		"exclusiveMaximum": func(v any) *Schema { return &Schema{ExclusiveMaximum: v} },
		"extension":        func(v any) *Schema { return &Schema{Extra: map[string]any{"x-n": v}} },
	} {
		t.Run(name, func(t *testing.T) {
			assert.True(t, build(1).Equals(build(1.0)))
			assert.True(t, build(uint64(1<<63)).Equals(build(float64(1<<63))))
			assert.False(t, build(1).Equals(build(1.5)))
			assert.False(t, build(1).Equals(build("1")))
			assert.False(t, build(1).Equals(build(true)))
			assert.False(t, build(int64(1<<53+1)).Equals(build(float64(1<<53))))
		})
	}
}

// In these fields a nil slice or map equals an empty one, and neither equals a
// field left out.
func TestEqualJSONValueNilContainers(t *testing.T) {
	assert.True(t, equalJSONValue([]any(nil), []any{}))
	assert.True(t, equalJSONValue(map[string]any{"a": map[string]any(nil)}, map[string]any{"a": map[string]any{}}))
	assert.False(t, equalJSONValue(nil, []any(nil)))
	assert.False(t, equalJSONValue(map[string]any(nil), nil))
	// A pointer that is nil is written as null, which is not a field left out.
	assert.False(t, equalJSONValue(nil, (*int)(nil)))
}
