package paramutil

import (
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
)

func TestSerializationDefaults(t *testing.T) {
	for _, tc := range []struct {
		in      string
		style   string
		explode bool
	}{
		{parser.ParamInQuery, StyleForm, true},
		{parser.ParamInCookie, StyleForm, true},
		{parser.ParamInPath, StyleSimple, false},
		{parser.ParamInHeader, StyleSimple, false},
		{parser.ParamInBody, "", false},
		{"querystring", "", false},
	} {
		style := DefaultStyle(tc.in)
		assert.Equal(t, tc.style, style, tc.in)
		assert.Equal(t, tc.explode, DefaultExplode(style), tc.in)
	}
	assert.True(t, DefaultExplode(StyleCookie))
	assert.False(t, DefaultExplode(StyleSpaceDelimited))
	assert.False(t, DefaultExplode(StylePipeDelimited))
}
