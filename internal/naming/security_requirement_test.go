package naming

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestReadSecurityRequirementName(t *testing.T) {
	schemes := map[string]int{"key": 1, "a/b": 2, "Foo%20Bar": 3}
	tests := []struct {
		name    string
		byURI   bool
		wantKey string
		wantRef SchemeReference
	}{
		{name: "key", wantKey: "key", wantRef: SchemeDeclared},
		{name: "key", byURI: true, wantKey: "key", wantRef: SchemeDeclared},
		{name: "missing", byURI: true, wantRef: SchemeUndefined},
		{name: "#/components/securitySchemes/key", wantRef: SchemeUndefined},
		{name: "#/components/securitySchemes/key", byURI: true, wantKey: "key", wantRef: SchemeDeclared},
		{name: "#%2Fcomponents%2FsecuritySchemes%2Fkey", byURI: true, wantKey: "key", wantRef: SchemeDeclared},
		{name: "#/components/securitySchemes/a~1b", byURI: true, wantKey: "a/b", wantRef: SchemeDeclared},
		{name: "#/components/securitySchemes/Foo%20Bar", byURI: true, wantKey: "Foo%20Bar", wantRef: SchemeDeclared},
		{name: "#/components/securitySchemes/missing", byURI: true, wantRef: SchemeUndefined},
		{name: "https://example.com/s.yaml#/key", byURI: true, wantRef: SchemeElsewhere},
		{name: "#/components/schemas/key", byURI: true, wantRef: SchemeElsewhere},
		{name: "not a uri", byURI: true, wantRef: SchemeUndefined},
		{name: "", byURI: true, wantRef: SchemeUndefined},
	}
	for _, tt := range tests {
		key, ref := ReadSecurityRequirementName(tt.name, tt.byURI, schemes)
		assert.Equal(t, tt.wantRef, ref, "%q byURI=%v", tt.name, tt.byURI)
		assert.Equal(t, tt.wantKey, key, "%q byURI=%v", tt.name, tt.byURI)
	}
}
