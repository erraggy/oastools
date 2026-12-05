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
