package paramutil

import "github.com/erraggy/oastools/parser"

// The style values of the OAS 3.x Parameter, Header and Encoding Objects that
// are a default or have an OAS 2.0 equivalent.
const (
	StyleForm           = "form"
	StyleSimple         = "simple"
	StyleCookie         = "cookie"
	StyleSpaceDelimited = "spaceDelimited"
	StylePipeDelimited  = "pipeDelimited"
)

// DefaultStyle returns the style OAS 3.x gives a parameter in the location in
// that names none, or "" for a location that takes no style.
func DefaultStyle(in string) string {
	switch in {
	case parser.ParamInQuery, parser.ParamInCookie:
		return StyleForm
	case parser.ParamInPath, parser.ParamInHeader:
		return StyleSimple
	default:
		return ""
	}
}

// DefaultExplode returns the explode value OAS 3.x gives a style that names
// none. The "cookie" style is OAS 3.2+.
func DefaultExplode(style string) bool {
	return style == StyleForm || style == StyleCookie
}

// The styles each location takes, in the order the Style Values table lists them.
var (
	pathStyles     = []string{"matrix", "label", StyleSimple}
	headerStyles   = []string{StyleSimple}
	queryStyles    = []string{StyleForm, StyleSpaceDelimited, StylePipeDelimited, "deepObject"}
	cookieStyles   = []string{StyleForm}
	cookieStyles32 = []string{StyleForm, StyleCookie}
)

// Styles returns the style values the Style Values table of an OAS 3.x version
// gives a parameter in the location in, or nil for a location that takes no
// style. A Header Object takes those of the "header" location. A version this
// build does not recognize is read as the latest. The caller must not change the
// slice.
func Styles(in string, version parser.OASVersion) []string {
	switch in {
	case parser.ParamInPath:
		return pathStyles
	case parser.ParamInHeader:
		return headerStyles
	case parser.ParamInQuery:
		return queryStyles
	case parser.ParamInCookie:
		if version.IsValid() && version < parser.OASVersion320 {
			return cookieStyles
		}
		return cookieStyles32
	}
	return nil
}
