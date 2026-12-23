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

// TestStyles holds the table to the default of each location, and the cookie
// style to the versions that define it.
func TestStyles(t *testing.T) {
	for _, version := range []parser.OASVersion{parser.OASVersion303, parser.OASVersion310, parser.OASVersion320} {
		for _, in := range []string{parser.ParamInQuery, parser.ParamInCookie, parser.ParamInPath, parser.ParamInHeader} {
			assert.Contains(t, Styles(in, version), DefaultStyle(in), in)
		}
		assert.Nil(t, Styles(parser.ParamInBody, version))
		assert.Nil(t, Styles(parser.ParamInQueryString, version))
	}
	assert.NotContains(t, Styles(parser.ParamInCookie, parser.OASVersion303), StyleCookie)
	assert.NotContains(t, Styles(parser.ParamInCookie, parser.OASVersion312), StyleCookie)
	assert.Contains(t, Styles(parser.ParamInCookie, parser.OASVersion320), StyleCookie)
	assert.Contains(t, Styles(parser.ParamInCookie, parser.Unknown), StyleCookie)
}
