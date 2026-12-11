package pathutil

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLookupComponent(t *testing.T) {
	components := map[string]int{"Pet": 1, "a/b": 2, "Foo%20Bar": 3, "Foo Bar": 4, "Big Dog": 5}
	tests := []struct {
		ref, want string
		found     bool
	}{
		{"#/components/schemas/Pet", "Pet", true},
		{"#/components/schemas/a~1b", "a/b", true},
		{"#/components/schemas/Foo%20Bar", "Foo%20Bar", true},
		{"#/components/schemas/Big%20Dog", "Big Dog", true},
		{"#/components/schemas/Cat", "", false},
		{"#/components/responses/Pet", "", false},
		{"other.yaml#/components/schemas/Pet", "", false},
	}
	for _, tt := range tests {
		name, component, ok := LookupComponent(components, tt.ref, RefPrefixSchemas)
		assert.Equal(t, tt.found, ok, tt.ref)
		assert.Equal(t, tt.want, name, tt.ref)
		assert.Equal(t, components[tt.want], component, tt.ref)
	}
}
