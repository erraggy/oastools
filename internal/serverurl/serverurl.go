// Package serverurl reads where a document says its API is served.
//
// OAS 3.x says it with a Server Object, whose url may hold variables, and OAS
// 2.0 with the three fields host, basePath and schemes. [Expand] gives a Server
// Object's url with its variables at their defaults, and [Split] gives the parts
// of a url that OAS 2.0 names separately.
package serverurl

import (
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
	url := server.URL
	if !strings.Contains(url, "{") {
		return url, nil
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
	return b.String(), missing
}

// Prefix is what a server url says about where an API is served. Each part is
// kept as written, percent-encoding included, but for a character outside
// ASCII in the path, which is given as its percent-encoding.
type Prefix struct {
	// Scheme is empty for a url that names none.
	Scheme string
	// Host is the host with its port, and is empty for a url that is a path. A
	// name holding a character outside ASCII is given as the url writes it.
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
	uri := asURI(url)
	ref, err := uriref.Parse(uri)
	if err != nil {
		return Prefix{}, err
	}
	host := ref.Host
	if len(uri) != len(url) {
		host = unescapeOutsideASCII(host)
	}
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

// unescapeOutsideASCII returns the text of a parsed component with each
// percent-encoded byte outside ASCII decoded, and every other escape as written.
// The parser has checked that two hexadecimal digits follow each percent sign.
func unescapeOutsideASCII(text string) string {
	if !strings.Contains(text, "%") {
		return text
	}
	var b strings.Builder
	b.Grow(len(text))
	for i := 0; i < len(text); i++ {
		if text[i] == '%' {
			if high := unhex(text[i+1]); high >= 8 {
				b.WriteByte(high<<4 | unhex(text[i+2]))
				i += 2
				continue
			}
		}
		b.WriteByte(text[i])
	}
	return b.String()
}

// unhex returns the value of a hexadecimal digit, or 0 for any other byte.
func unhex(c byte) byte {
	switch {
	case c >= '0' && c <= '9':
		return c - '0'
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10
	}
	return 0
}
