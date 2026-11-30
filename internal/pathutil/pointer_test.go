package pathutil

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func pointerDoc() map[string]any {
	return map[string]any{
		"components": map[string]any{
			"schemas": map[string]any{
				"Pet": map[string]any{
					"type":       "object",
					"properties": map[string]any{"tag": map[string]any{"type": "string"}},
					"$defs":      map[string]any{"Tag": map[string]any{"type": "string"}},
				},
				"Foo%20Bar": map[string]any{"type": "string"},
				"u~2x":      map[string]any{"type": "string"},
				"a/b":       map[string]any{"type": "string"},
				"t~x":       map[string]any{"type": "string"},
				"Pet List":  map[string]any{"type": "array"},
				"Paged[Pet]": map[string]any{
					"type": "object",
				},
			},
		},
		"paths": map[string]any{
			"/pets": map[string]any{
				"parameters": []any{map[string]any{"name": "a", "in": "query"}},
				"get": map[string]any{
					"responses": map[string]any{
						"200": map[string]any{
							"content": map[string]any{
								"application/json": map[string]any{"schema": map[string]any{"type": "string"}},
							},
						},
					},
				},
			},
		},
		"nothing":  nil,
		"emptykey": map[string]any{"": 1},
	}
}

func TestResolvePointer(t *testing.T) {
	doc := pointerDoc()
	tests := []struct {
		name string
		ref  string
		want bool
	}{
		{"whole document", "#", true},
		{"root slash", "#/", false},
		{"component", "#/components/schemas/Pet", true},
		{"encoded name", "#/components/schemas/P%65t", true},
		{"encoded separators", "#%2Fcomponents%2Fschemas%2FPet", true},
		{"encoded separators lowercase", "#%2fcomponents%2fschemas%2fPet", true},
		{"encoded separators dangling", "#%2Fcomponents%2Fschemas%2FMissing", false},
		{"dangling", "#/components/schemas/Missing", false},
		{"defs", "#/components/schemas/Pet/$defs/Tag", true},
		{"property", "#/components/schemas/Pet/properties/tag", true},
		{"missing property", "#/components/schemas/Pet/properties/nope", false},
		{"path with tilde escape", "#/paths/~1pets/get/responses/200/content/application~1json/schema", true},
		{"array index", "#/paths/~1pets/parameters/0", true},
		{"array index out of range", "#/paths/~1pets/parameters/1", false},
		{"array index not a number", "#/paths/~1pets/parameters/x", false},
		{"array index with sign", "#/paths/~1pets/parameters/+0", false},
		{"array index leading zero", "#/paths/~1pets/parameters/00", false},
		{"into a scalar", "#/components/schemas/Pet/type/x", false},
		{"literal percent in a name", "#/components/schemas/Foo%20Bar", true},
		{"decoded form of a literal percent name", "#/components/schemas/Foo Bar", false},
		{"slash in a name", "#/components/schemas/a~1b", true},
		{"tilde in a name", "#/components/schemas/t~0x", true},
		{"encoded tilde escape", "#/components/schemas/a%7E1b", true},
		{"space in a name", "#/components/schemas/Pet%20List", true},
		{"brackets encoded", "#/components/schemas/Paged%5BPet%5D", true},
		{"brackets raw", "#/components/schemas/Paged[Pet]", true},
		{"invalid percent sequence", "#/components/schemas/Pet%zz", false},
		{"null member", "#/nothing", true},
		{"tilde escape that is not defined", "#/components/schemas/t~2x", false},
		{"member named with an undefined escape", "#/components/schemas/u~2x", false},
		{"bare tilde", "#/components/schemas/t~x", false},
		{"trailing tilde", "#/components/schemas/t~", false},
		{"escaped tilde followed by a digit", "#/components/schemas/t~0x", true},
		{"empty member name", "#/emptykey/", true},
		{"into a null member", "#/nothing/x", false},
		{"not a fragment", "components/schemas/Pet", false},
		{"escaped hash is not a fragment", "%23/components/schemas/Pet", false},
		{"external", "other.yaml#/components/schemas/Pet", false},
		{"plain name fragment", "#anchor", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, got := ResolvePointer(doc, tt.ref)
			assert.Equal(t, tt.want, got, tt.ref)
		})
	}
}

func TestResolvePointerReturnsTarget(t *testing.T) {
	doc := pointerDoc()
	got, ok := ResolvePointer(doc, "#/components/schemas/Pet/properties/tag")
	require.True(t, ok)
	assert.Equal(t, map[string]any{"type": "string"}, got)

	got, ok = ResolvePointer(doc, "#")
	require.True(t, ok)
	assert.Equal(t, doc, got)
}

// The exact spelling wins over the decoded one: a member genuinely named
// "Foo%20Bar" must keep matching itself even when "Foo Bar" exists as well.
func TestResolvePointerExactBeforeDecoded(t *testing.T) {
	doc := map[string]any{"x": map[string]any{
		"Foo%20Bar": "literal",
		"Foo Bar":   "decoded",
	}}
	got, ok := ResolvePointer(doc, "#/x/Foo%20Bar")
	require.True(t, ok)
	assert.Equal(t, "literal", got)

	got, ok = ResolvePointer(doc, "#/x/Foo%2520Bar")
	require.True(t, ok)
	assert.Equal(t, "literal", got)
}

func TestIsLocalPointerRef(t *testing.T) {
	for ref, want := range map[string]bool{
		"#":                        true,
		"#/":                       true,
		"#/a":                      true,
		"#%2Fa":                    true,
		"#%2fa":                    true,
		"#anchor":                  false,
		"#%61":                     false,
		"":                         false,
		"a.yaml#/a":                false,
		"https://x.test/a.yaml#/a": false,
		"%23/a":                    false,
		"#/components/schemas/Pet": true,
	} {
		assert.Equal(t, want, IsLocalPointerRef(ref), ref)
	}
}
