package stringutil

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestRenderValue(t *testing.T) {
	assert.Equal(t, `"a<b"`, RenderValue("a<b"))
	assert.Equal(t, "null", RenderValue(nil))
	assert.Equal(t, `["string",5,null]`, RenderValue([]any{"string", 5, nil}))
	assert.Equal(t, "NaN", RenderValue(math.NaN()), "a value JSON cannot write")
}
