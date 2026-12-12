// Package uriref reads a URI reference as RFC 3986 defines it, which is the
// format `uri-reference` the OpenAPI Specification's schemas require of its URL
// fields.
//
// It implements the grammar directly rather than leaning on [net/url], which is a
// parser for the URLs a client will fetch and not a validator of the grammar: it
// takes a second "@" in userinfo, refuses a percent-encoded character in a host,
// and reads every bracketed host as IPv6, so it refuses IPvFuture. A caller that
// needs a rule beyond the grammar (an http URL must have a host, RFC 9110) asks
// the [Reference] this package returns.
package uriref

import (
	"fmt"
	"net/netip"
	"strings"
	"unicode/utf8"
)

// Reference is a URI reference split into the components of RFC 3986 section 3.
// Every component is kept as written, percent-encoding included.
type Reference struct {
	// Scheme is empty for a relative reference.
	Scheme string
	// HasAuthority reports whether the reference began its hierarchical part with
	// "//". An authority may be empty, so this is not the same as Host != "".
	HasAuthority bool
	// Userinfo, Host and Port are the parts of the authority. An IP-literal Host
	// keeps its brackets. Port is the digits after the colon, and is empty when
	// the colon is absent or has nothing after it.
	Userinfo string
	Host     string
	Port     string
	// Path may be empty. Query and Fragment are without their "?" and "#"; the
	// grammar cannot tell an absent query from an empty one, and neither can
	// this type.
	Path     string
	Query    string
	Fragment string
}

// SyntaxError reports the component of a reference that breaks the grammar, and
// why.
type SyntaxError struct {
	Component string
	Reason    string
}

func (e *SyntaxError) Error() string {
	return fmt.Sprintf("invalid URI reference: %s %s", e.Component, e.Reason)
}

func syntaxError(component, format string, args ...any) *SyntaxError {
	return &SyntaxError{Component: component, Reason: fmt.Sprintf(format, args...)}
}

// Parse reads s as a URI reference:
//
//	URI-reference = URI / relative-ref
//	URI           = scheme ":" hier-part [ "?" query ] [ "#" fragment ]
//	relative-ref  = relative-part [ "?" query ] [ "#" fragment ]
//
// The empty string is the grammar's empty relative reference, and Parse accepts
// it; a field that must hold something rejects it for itself.
//
// The error is a [*SyntaxError] naming the first component that fails.
func Parse(s string) (Reference, error) {
	var r Reference
	rest := s

	// The first "#" opens the fragment, and the fragment cannot hold another.
	if i := strings.IndexByte(rest, '#'); i >= 0 {
		r.Fragment = rest[i+1:]
		rest = rest[:i]
		if err := checkEncoded("fragment", r.Fragment, isQueryChar); err != nil {
			return Reference{}, err
		}
	}
	// What remains up to the first "?" is the hierarchical part, and the query
	// may hold a "?" of its own.
	if i := strings.IndexByte(rest, '?'); i >= 0 {
		r.Query = rest[i+1:]
		rest = rest[:i]
		if err := checkEncoded("query", r.Query, isQueryChar); err != nil {
			return Reference{}, err
		}
	}

	// A scheme is the text before the first ":" when it comes before any "/" and
	// is a valid scheme. Anything else with a ":" in its first segment is a
	// relative reference, which path-noscheme then refuses.
	if i := strings.IndexByte(rest, ':'); i > 0 && !strings.Contains(rest[:i], "/") && isScheme(rest[:i]) {
		r.Scheme = rest[:i]
		rest = rest[i+1:]
	}

	if strings.HasPrefix(rest, "//") {
		r.HasAuthority = true
		rest = rest[len("//"):]
		authority := rest
		if i := strings.IndexByte(rest, '/'); i >= 0 {
			authority, rest = rest[:i], rest[i:]
		} else {
			rest = ""
		}
		if err := r.parseAuthority(authority); err != nil {
			return Reference{}, err
		}
	} else if r.Scheme == "" && !strings.HasPrefix(rest, "/") {
		// path-noscheme: the first segment of a relative path may not hold a
		// colon, or it would read as a scheme.
		first, _, _ := strings.Cut(rest, "/")
		if strings.Contains(first, ":") {
			return Reference{}, syntaxError("path", "first segment %q of a relative reference holds a colon", first)
		}
	}

	r.Path = rest
	if err := checkEncoded("path", r.Path, isPathChar); err != nil {
		return Reference{}, err
	}
	return r, nil
}

// parseAuthority reads authority = [ userinfo "@" ] host [ ":" port ]. Neither
// userinfo nor host can hold an "@", so the first one separates them and a second
// one fails whichever side it lands in.
func (r *Reference) parseAuthority(authority string) error {
	hostPort := authority
	if userinfo, rest, found := strings.Cut(authority, "@"); found {
		r.Userinfo, hostPort = userinfo, rest
		if err := checkEncoded("userinfo", r.Userinfo, isUserinfoChar); err != nil {
			return err
		}
	}

	var port string
	if strings.HasPrefix(hostPort, "[") {
		// IP-literal = "[" ( IPv6address / IPvFuture ) "]"
		end := strings.IndexByte(hostPort, ']')
		if end < 0 {
			return syntaxError("host", "has an unclosed IP literal %q", hostPort)
		}
		if err := checkIPLiteral(hostPort[1:end]); err != nil {
			return err
		}
		r.Host = hostPort[:end+1]
		after := hostPort[end+1:]
		if after != "" && after[0] != ':' {
			return syntaxError("host", "has %q after its IP literal, where only a port may follow", after)
		}
		port = strings.TrimPrefix(after, ":")
	} else {
		// A reg-name has no ":", so the first one begins the port, and the port's
		// own check refuses a second.
		host, p, _ := strings.Cut(hostPort, ":")
		r.Host, port = host, p
		if err := checkEncoded("host", r.Host, isRegNameChar); err != nil {
			return err
		}
	}

	for i := 0; i < len(port); i++ {
		if port[i] < '0' || port[i] > '9' {
			return syntaxError("port", "%q holds a character that is not a digit", port)
		}
	}
	r.Port = port
	return nil
}

// checkIPLiteral accepts the inside of an IP-literal: an IPv6 address, or an
// IPvFuture literal. A zone identifier ("%25eth0") is not part of RFC 3986.
func checkIPLiteral(s string) error {
	if isIPvFuture(s) {
		return nil
	}
	addr, err := netip.ParseAddr(s)
	if err != nil || !addr.Is6() || strings.Contains(s, "%") {
		return syntaxError("host", "has the IP literal %q, which is neither an IPv6 address nor an IPvFuture literal", s)
	}
	return nil
}

// isIPvFuture reports whether s is the inside of an IPvFuture literal:
//
//	IPvFuture = "v" 1*HEXDIG "." 1*( unreserved / sub-delims / ":" )
//
// The "v" is case-insensitive, as ABNF string literals are.
func isIPvFuture(s string) bool {
	if len(s) < len("v1.a") || (s[0] != 'v' && s[0] != 'V') {
		return false
	}
	dot := strings.IndexByte(s, '.')
	if dot < 2 {
		return false
	}
	for i := 1; i < dot; i++ {
		if !isHexDigit(s[i]) {
			return false
		}
	}
	tail := s[dot+1:]
	if tail == "" {
		return false
	}
	for i := 0; i < len(tail); i++ {
		if c := tail[i]; !isUnreserved(c) && !isSubDelim(c) && c != ':' {
			return false
		}
	}
	return true
}

// isScheme reports whether s is a scheme:
//
//	scheme = ALPHA *( ALPHA / DIGIT / "+" / "-" / "." )
func isScheme(s string) bool {
	if s == "" || !isAlpha(s[0]) {
		return false
	}
	for i := 1; i < len(s); i++ {
		if c := s[i]; !isAlpha(c) && !isDigit(c) && c != '+' && c != '-' && c != '.' {
			return false
		}
	}
	return true
}

// checkEncoded reports the first character of text that the component does not
// allow, where allowed is the component's set of literal characters and
// pct-encoded (a "%" and two hex digits) is accepted everywhere. Only ASCII
// appears in the grammar, so a non-ASCII character fails here.
func checkEncoded(component, text string, allowed func(byte) bool) error {
	for i := 0; i < len(text); i++ {
		c := text[i]
		switch {
		case c == '%':
			if i+2 >= len(text) || !isHexDigit(text[i+1]) || !isHexDigit(text[i+2]) {
				return syntaxError(component, "holds a \"%%\" that is not followed by two hex digits")
			}
			i += 2
		case !allowed(c):
			r, _ := utf8.DecodeRuneInString(text[i:])
			return syntaxError(component, "holds the character %q, which it may not hold unencoded", r)
		}
	}
	return nil
}

// The character classes of RFC 3986 sections 2.2 and 2.3 and the components built
// from them.
//
//	unreserved = ALPHA / DIGIT / "-" / "." / "_" / "~"
//	sub-delims = "!" / "$" / "&" / "'" / "(" / ")" / "*" / "+" / "," / ";" / "="
//	pchar      = unreserved / pct-encoded / sub-delims / ":" / "@"

func isAlpha(c byte) bool    { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }
func isDigit(c byte) bool    { return c >= '0' && c <= '9' }
func isHexDigit(c byte) bool { return isDigit(c) || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F' }

func isUnreserved(c byte) bool {
	return isAlpha(c) || isDigit(c) || c == '-' || c == '.' || c == '_' || c == '~'
}

func isSubDelim(c byte) bool { return strings.IndexByte("!$&'()*+,;=", c) >= 0 }

// isUserinfoChar: userinfo = *( unreserved / pct-encoded / sub-delims / ":" )
func isUserinfoChar(c byte) bool { return isUnreserved(c) || isSubDelim(c) || c == ':' }

// isRegNameChar: reg-name = *( unreserved / pct-encoded / sub-delims )
func isRegNameChar(c byte) bool { return isUnreserved(c) || isSubDelim(c) }

// isPathChar admits the characters of every path form: a segment is *pchar, and
// segments are joined by "/".
func isPathChar(c byte) bool {
	return isUnreserved(c) || isSubDelim(c) || c == ':' || c == '@' || c == '/'
}

// isQueryChar: query = *( pchar / "/" / "?" ), and fragment is the same set.
func isQueryChar(c byte) bool { return isPathChar(c) || c == '?' }
