package naming

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSanitizeComponentName(t *testing.T) {
	tests := map[string]string{
		"*Pet":                    "Pet",
		"map[string]interface {}": "map_string_interface",
		"Pét":                     "Pet",
		"a  b":                    "a_b",
		"pkg/Pet@v1":              "pkg_Pet_v1",
		"Pet.v1-beta_2":           "Pet.v1-beta_2",
		"***":                     "",
		"宠物":                      "",
		"":                        "",
	}
	for in, want := range tests {
		got := SanitizeComponentName(in)
		assert.Equal(t, want, got, in)
		if got != "" {
			assert.True(t, IsValidComponentName(got), in)
		}
	}
}

func TestFoldToASCII(t *testing.T) {
	assert.Equal(t, "Pet", FoldToASCII("Pet"))
	assert.Equal(t, "Pet", FoldToASCII("Pét"))
	assert.Equal(t, "宠物", FoldToASCII("宠物"))
}
