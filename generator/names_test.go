package generator

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func generateDoc(t *testing.T, doc map[string]any, opts ...Option) (*GenerateResult, error) {
	t.Helper()
	data, err := json.Marshal(doc)
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "spec.json")
	require.NoError(t, os.WriteFile(path, data, 0o600))
	return GenerateWithOptions(append([]Option{WithFilePath(path), WithPackageName("api")}, opts...)...)
}

func petDoc(props map[string]any) map[string]any {
	return map[string]any{
		"openapi": "3.0.3",
		"info":    map[string]any{"title": "t", "version": "1"},
		"paths":   map[string]any{},
		"components": map[string]any{"schemas": map[string]any{
			"Pet": map[string]any{"type": "object", "properties": props},
		}},
	}
}

// enumKey is the schema keyword, named once so the test files do not repeat it.
const enumKey = "enum"

var str = map[string]any{"type": "string"}

func TestBacktickInPropertyNameIsRefused(t *testing.T) {
	_, err := generateDoc(t, petDoc(map[string]any{"na`me": str}), WithTypes(true))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "backtick")
	assert.Contains(t, err.Error(), `"na`+"`"+`me"`)
	assert.Contains(t, err.Error(), "$.components.schemas")
}

func TestBacktickInNestedInlinePropertyIsRefused(t *testing.T) {
	doc := petDoc(map[string]any{"ok": str})
	doc["paths"] = map[string]any{"/pets": map[string]any{"get": map[string]any{
		"operationId": "listPets",
		"responses": map[string]any{"200": map[string]any{"description": "ok", "content": map[string]any{
			"application/json": map[string]any{"schema": map[string]any{"type": "object", "properties": map[string]any{
				"outer": map[string]any{"type": "object", "properties": map[string]any{"in`ner": str}},
			}}},
		}}},
	}}}
	_, err := generateDoc(t, doc, WithTypes(true), WithClient(true))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "in`ner")
}

func TestBacktickInDiscriminatorPropertyIsRefused(t *testing.T) {
	doc := petDoc(map[string]any{"ok": str})
	doc["components"].(map[string]any)["schemas"].(map[string]any)["Animal"] = map[string]any{
		"oneOf":         []any{map[string]any{"$ref": "#/components/schemas/Pet"}},
		"discriminator": map[string]any{"propertyName": "ki`nd"},
	}
	_, err := generateDoc(t, doc, WithTypes(true))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "discriminator property")
}

func TestBacktickInQueryParameterIsRefusedOnlyForClients(t *testing.T) {
	doc := petDoc(map[string]any{"ok": str})
	doc["paths"] = map[string]any{"/pets": map[string]any{"get": map[string]any{
		"operationId": "listPets",
		"parameters":  []any{map[string]any{"name": "li`mit", "in": "query", "schema": str}},
		"responses":   map[string]any{"200": map[string]any{"description": "ok"}},
	}}}

	_, err := generateDoc(t, doc, WithTypes(true), WithClient(true))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "query parameter")

	// Without a client the name never reaches a struct tag.
	result, err := generateDoc(t, doc, WithTypes(true))
	require.NoError(t, err)
	assertNoInjection(t, result)
}

func TestBacktickInOAS2PropertyIsRefused(t *testing.T) {
	doc := map[string]any{
		"swagger": "2.0",
		"info":    map[string]any{"title": "t", "version": "1"},
		"paths":   map[string]any{},
		"definitions": map[string]any{
			"Pet": map[string]any{"type": "object", "properties": map[string]any{"na`me": str}},
		},
	}
	_, err := generateDoc(t, doc, WithTypes(true))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "na`me")
}

func TestRefusalListsAtMostFiveNames(t *testing.T) {
	props := map[string]any{}
	for _, n := range []string{"a`1", "a`2", "a`3", "a`4", "a`5", "a`6", "a`7"} {
		props[n] = str
	}
	_, err := generateDoc(t, petDoc(props), WithTypes(true))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "and 2 more")
}

// Only a backtick is refused. The other characters that need care in a tag or
// literal are escaped, and the field keeps the wire name the spec gives it.
func TestOtherSpecialNamesStillGenerate(t *testing.T) {
	doc := petDoc(map[string]any{
		`quo"te`:      str,
		"new\nline":   str,
		"back\\slash": str,
		enumKey:       map[string]any{"type": "string", enumKey: []any{"a`b", "c"}, "description": "has a ` backtick"},
	})
	result, err := generateDoc(t, doc, WithTypes(true))
	require.NoError(t, err)
	assertNoInjection(t, result)
}
