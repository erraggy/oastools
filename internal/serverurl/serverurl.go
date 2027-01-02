// Package serverurl reads where a document says its API is served.
//
// OAS 3.x says it with a Server Object, whose url may hold variables, and OAS
// 2.0 with the three fields host, basePath and schemes. [Expand] gives a Server
// Object's url with its variables at their defaults, and [Split] gives the parts
// of a url that OAS 2.0 names separately. [OAS2BasePaths] and [OAS3BasePaths] give
// the base paths every path of a document is served under.
package serverurl

import (
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/erraggy/oastools/internal/uriref"
	"github.com/erraggy/oastools/parser"
)

// Expand returns server's url with each {name} replaced by the default of the
// variable of that name, which is the value the specification says is sent when
// no other is supplied.
//
// A name with no variable, or whose variable has no default, is left as written
// and listed in missing, once, in the order the url uses the names.
func Expand(server *parser.Server) (expanded string, missing []string) {
	expanded, missing, _ = expandWithin(server, math.MaxInt)
	return expanded, missing
}

// expandWithin is [Expand] for a url that may become limit bytes long. ok is
// false, and nothing is expanded, for a longer one: a short url can name a long
// default many times.
func expandWithin(server *parser.Server, limit int) (expanded string, missing []string, ok bool) {
	url := server.URL
	if len(url) > limit {
		return "", nil, false
	}
	if !strings.Contains(url, "{") {
		return url, nil, true
	}

	var b strings.Builder
	rest := url
	for {
		open := strings.IndexByte(rest, '{')
		if open < 0 {
			break
		}
		length := strings.IndexByte(rest[open:], '}')
		if length < 0 {
			break
		}
		name := rest[open+1 : open+length]
		b.WriteString(rest[:open])
		if variable, declared := server.Variables[name]; declared && variable.HasDefault() {
			if len(variable.Default) > limit-b.Len() {
				return "", nil, false
			}
			b.WriteString(variable.Default)
		} else {
			b.WriteString(rest[open : open+length+1])
			if !slices.Contains(missing, name) {
				missing = append(missing, name)
			}
		}
		rest = rest[open+length+1:]
	}
	b.WriteString(rest)
	return b.String(), missing, b.Len() <= limit
}

// Prefix is what a server url says about where an API is served. Each part is
// kept as written, percent-encoding included, but for a character outside
// ASCII, which is given as its percent-encoding.
type Prefix struct {
	// Scheme is empty for a url that names none.
	Scheme string
	// Host is the host with its port, and is empty for a url that is a path.
	Host string
	// Path is the path every path of the document is appended to. It may be
	// empty, and it does not begin with a slash when the url is relative to
	// where the document is served.
	Path string
	// Other reports that the url also holds userinfo, a query or a fragment,
	// none of which says where an API is served.
	Other bool
}

// Split reads a server url with no variables left in it.
func Split(url string) (Prefix, error) {
	ref, err := uriref.Parse(asURI(url))
	if err != nil {
		return Prefix{}, err
	}
	host := ref.Host
	if ref.Port != "" {
		host += ":" + ref.Port
	}
	other := ref.Userinfo != "" || ref.Query != "" || ref.Fragment != ""
	return Prefix{Scheme: ref.Scheme, Host: host, Path: ref.Path, Other: other}, nil
}

// asURI returns url with each byte outside ASCII percent-encoded, which is how
// RFC 3987 section 3.1 maps an IRI to the URI naming the same resource.
func asURI(url string) string {
	plain := 0
	for plain < len(url) && url[plain] < utf8.RuneSelf {
		plain++
	}
	if plain == len(url) {
		return url
	}

	const hex = "0123456789ABCDEF"
	var b strings.Builder
	b.Grow(len(url) + 2*(len(url)-plain))
	b.WriteString(url[:plain])
	for i := plain; i < len(url); i++ {
		if c := url[i]; c < utf8.RuneSelf {
			b.WriteByte(c)
		} else {
			b.WriteByte('%')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&0x0F])
		}
	}
	return b.String()
}

// CutPath cuts a Server Object's url, as written, where its path begins: base
// is what comes before the path and path is the rest, so base+path is the url.
//
// ok is false for a url whose path is not one fixed text, which is empty or
// begins with a slash: a variable in the path, a variable before the path with
// a default or an enum value that reaches into it, a variable with no default,
// a url [Split] cannot read or reports as holding
// more than a location, an empty url, and a url that begins with a path segment
// ("v1"), which is read against the path the document was served under.
func CutPath(server *parser.Server) (base, path string, ok bool) {
	url := server.URL
	start := pathStart(maskVariables(url))
	path = url[start:]
	if path != "" && path[0] != '/' {
		return "", "", false
	}
	if start == 0 && path == "" {
		return "", "", false
	}

	// A name left with no default is no url, so Split refuses it.
	expanded, _ := Expand(server)
	prefix, err := Split(expanded)
	if err != nil || prefix.Other {
		return "", "", false
	}
	// The path read with every default in place is the path written, unless a
	// variable is part of it or a default reaches into it.
	if prefix.Path != asURI(path) {
		return "", "", false
	}
	// Nor is it when a value a variable may take in place of its default does.
	for name, variable := range server.Variables {
		if !strings.Contains(url[:start], "{"+name+"}") {
			continue
		}
		for _, value := range variable.Enum {
			if reachesPath(value) {
				return "", "", false
			}
		}
	}
	return url[:start], path, true
}

// reachesPath reports whether value, standing before the path of a url, can
// say where that path begins.
func reachesPath(value string) bool {
	return strings.ContainsAny(value, "/?#")
}

// maskVariables returns url with each {name} replaced by as many x, so that
// every other byte keeps its place and no name is read as part of the url.
func maskVariables(url string) string {
	if !strings.Contains(url, "{") {
		return url
	}
	masked := []byte(url)
	for i := 0; i < len(masked); i++ {
		if masked[i] != '{' {
			continue
		}
		length := strings.IndexByte(url[i:], '}')
		if length < 0 {
			break
		}
		for j := i; j <= i+length; j++ {
			masked[j] = 'x'
		}
		i += length
	}
	return string(masked)
}

// pathStart returns where the path of a url begins: after the scheme and the
// authority, either of which a url may leave out (RFC 3986 section 3). It reads
// a url that holds no query and no fragment.
func pathStart(url string) int {
	start := 0
	if colon := strings.IndexByte(url, ':'); colon > 0 && !strings.ContainsAny(url[:colon], "/?#") {
		start = colon + 1
	}
	if !strings.HasPrefix(url[start:], "//") {
		return start
	}
	start += 2
	if slash := strings.IndexByte(url[start:], '/'); slash >= 0 {
		return start + slash
	}
	return len(url)
}

// SameSchemes reports whether two lists offer the same schemes, in any order
// and in any case.
func SameSchemes(a, b []string) bool {
	return holdsSchemes(a, b) && holdsSchemes(b, a)
}

// holdsSchemes reports whether list holds each of schemes.
func holdsSchemes(list, schemes []string) bool {
	for _, scheme := range schemes {
		if !slices.ContainsFunc(list, func(s string) bool { return strings.EqualFold(s, scheme) }) {
			return false
		}
	}
	return true
}
