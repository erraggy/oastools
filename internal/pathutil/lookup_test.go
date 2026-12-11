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

func TestLookupComponentEdges(t *testing.T) {
	for _, components := range []map[string]int{nil, {}} {
		_, _, ok := LookupComponent(components, "#/components/schemas/Pet", RefPrefixSchemas)
		assert.False(t, ok)
	}
	components := map[string]int{"Zero": 0}
	_, _, ok := LookupComponent(components, "", RefPrefixSchemas)
	assert.False(t, ok, "an empty reference")
	name, component, ok := LookupComponent(components, "#/components/schemas/Zero", RefPrefixSchemas)
	assert.True(t, ok, "a component holding the zero value is found")
	assert.Equal(t, "Zero", name)
	assert.Zero(t, component)
}
