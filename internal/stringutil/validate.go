package stringutil

import (
	"net/netip"
	"net/url"
	"regexp"
	"strings"
)

// spdxParenSpacer makes strings.Fields yield each parenthesis as its own token.
// spdxIDPattern matches a license or exception id, an optional "+" suffix on a
// license, or a user-defined LicenseRef with an optional DocumentRef prefix.
var spdxIDPattern = regexp.MustCompile(`^(?:[A-Za-z0-9.\-]+\+?|(?:DocumentRef-[A-Za-z0-9.\-]+:)?LicenseRef-[A-Za-z0-9.\-]+)$`)

// spdxExceptionPattern matches an exception id, or a user-defined AdditionRef
// with an optional DocumentRef prefix. Unlike a license, an exception takes no
// "+" suffix.
var spdxExceptionPattern = regexp.MustCompile(`^(?:[A-Za-z0-9.\-]+|(?:DocumentRef-[A-Za-z0-9.\-]+:)?AdditionRef-[A-Za-z0-9.\-]+)$`)

var spdxParenSpacer = strings.NewReplacer("(", " ( ", ")", " ) ")

// Limits of RFC 5321 section 4.5.3.1: 64 octets of local part, 63 per domain
// label, and 254 for the address, which is the 256 of a path less its angle
// brackets.
const (
	maxEmailLength      = 254
	maxEmailLocalLength = 64
	maxDomainLabelLen   = 63
)

// IsValidEmail reports whether s is an address of the "Mailbox" rule of RFC 5321
// section 4.1.2, which JSON Schema 2020-12 names for the `email` format and
// OpenAPI's Contact Object `email` takes as an email address.
//
// That is a local part, an at sign, and a domain. The local part is a dot-string
// of atext characters or a quoted string, and the domain is a name of
// letter-digit-hyphen labels or an address literal in brackets. A display name,
// a comment, a list of addresses, and any byte outside printable ASCII are not
// part of the rule, so none is accepted.
//
// One deliberate reading: an IPv4 address literal may not have a leading zero in
// an octet. RFC 5321 would allow it, but such a value is read as octal by some
// parsers, and the JSON Schema `ipv4` format forbids it for that reason.
func IsValidEmail(s string) bool {
	if len(s) == 0 || len(s) > maxEmailLength {
		return false
	}
	local, domain, ok := cutMailbox(s)
	if !ok || len(local) > maxEmailLocalLength {
		return false
	}
	if domain != "" && domain[0] == '[' {
		return isAddressLiteral(domain)
	}
	return isEmailDomain(domain)
}

// cutMailbox splits s at the at sign that ends its local part, and reports
// whether the local part is well formed. The domain is not checked.
func cutMailbox(s string) (local, domain string, ok bool) {
	if s[0] == '"' {
		end := quotedStringEnd(s)
		if end < 0 || end >= len(s) || s[end] != '@' {
			return "", "", false
		}
		return s[:end], s[end+1:], true
	}

	// atext holds no at sign, so the first one ends the local part.
	at := strings.IndexByte(s, '@')
	if at < 0 || !isDotString(s[:at]) {
		return "", "", false
	}
	return s[:at], s[at+1:], true
}

// quotedStringEnd returns the index just past the closing quote of the quoted
// string that starts s, or -1 when it is not one. Inside the quotes each byte is
// printable ASCII, and a backslash escapes the printable ASCII byte after it.
func quotedStringEnd(s string) int {
	for i := 1; i < len(s); i++ {
		switch c := s[i]; {
		case c == '"':
			return i + 1
		case c == '\\':
			i++
			if i >= len(s) || s[i] < ' ' || s[i] > '~' {
				return -1
			}
		case c < ' ' || c > '~':
			return -1
		}
	}
	return -1
}

// isDotString reports whether s is atext atoms joined by single dots.
func isDotString(s string) bool {
	atomStart := true
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '.':
			if atomStart {
				return false
			}
			atomStart = true
		case isAtext(c):
			atomStart = false
		default:
			return false
		}
	}
	return !atomStart
}

// isAtext reports whether c may appear in an unquoted local part atom.
func isAtext(c byte) bool {
	return isAlphaNumeric(c) || strings.IndexByte("!#$%&'*+-/=?^_`{|}~", c) >= 0
}

func isAlphaNumeric(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

// isEmailDomain reports whether s is dot-separated labels of letters, digits
// and hyphens, none starting or ending with a hyphen. A single label is valid.
func isEmailDomain(s string) bool {
	if len(s) == 0 {
		return false
	}
	start := 0
	for i := 0; i <= len(s); i++ {
		if i < len(s) && s[i] != '.' {
			continue
		}
		label := s[start:i]
		if len(label) == 0 || len(label) > maxDomainLabelLen ||
			!isAlphaNumeric(label[0]) || !isAlphaNumeric(label[len(label)-1]) {
			return false
		}
		for j := 1; j < len(label)-1; j++ {
			if c := label[j]; c != '-' && !isAlphaNumeric(c) {
				return false
			}
		}
		start = i + 1
	}
	return true
}

// isAddressLiteral reports whether s is a bracketed IPv4 address, or an IPv6 one
// behind the "IPv6:" tag. The tag is case-insensitive, as ABNF literals are.
func isAddressLiteral(s string) bool {
	if len(s) < 3 || s[len(s)-1] != ']' {
		return false
	}
	inner := s[1 : len(s)-1]

	if len(inner) >= len("IPv6:") && strings.EqualFold(inner[:len("IPv6:")], "IPv6:") {
		addr, err := netip.ParseAddr(inner[len("IPv6:"):])
		return err == nil && addr.Is6() && addr.Zone() == ""
	}
	addr, err := netip.ParseAddr(inner)
	return err == nil && addr.Is4()
}

// IsValidURL reports whether s is a URI reference as RFC 3986 defines it, which
// is the format the OpenAPI Specification's schemas require of its URL fields.
// A relative reference such as "./terms.html" is valid, and so is any scheme.
// An http or https URL must also have a host, which RFC 9110 requires. The
// empty string is not accepted.
func IsValidURL(s string) bool {
	u, ok := parseURIReference(s)
	if !ok {
		return false
	}

	if u.Scheme == "http" || u.Scheme == "https" {
		return u.Hostname() != ""
	}
	return true
}

// IsValidURIReference reports whether s is a URI reference as RFC 3986 defines
// it, with nothing added: unlike [IsValidURL] it does not require an http or
// https reference to have a host, so "http:relative" is accepted, as it is by the
// schemas' `format: uri-reference`. For a field whose rule is only that format.
// The empty string is not accepted.
func IsValidURIReference(s string) bool {
	_, ok := parseURIReference(s)
	return ok
}

// parseURIReference parses s when it is a URI reference by RFC 3986's character
// set, by where its brackets sit, and by [url.Parse].
func parseURIReference(s string) (*url.URL, bool) {
	if s == "" || !isURIReferenceText(s) {
		return nil, false
	}
	forParse, ok := checkBrackets(s)
	if !ok {
		return nil, false
	}
	u, err := url.Parse(forParse)
	if err != nil {
		return nil, false
	}
	return u, true
}

// checkBrackets enforces that "[" and "]" appear only as the delimiters of an
// IP-literal host, which is the one place RFC 3986 allows them (a path, query or
// fragment may hold them only percent-encoded, and userinfo not at all). It
// returns the text to hand to [url.Parse].
//
// [url.Parse] reads a bracketed host as an IPv6 address, so it refuses an
// IPvFuture literal (`[v1.a]`), which the RFC also allows. A well-formed one is
// swapped for an IPv6 placeholder in the returned text, so everything around it
// is still read by [url.Parse].
func checkBrackets(s string) (string, bool) {
	if !strings.ContainsAny(s, "[]") {
		return s, true
	}

	// The scheme, when there is one, ends at the first ":" that precedes any "/",
	// "?" or "#". It cannot hold a bracket.
	start := 0
	if i := strings.IndexAny(s, ":/?#"); i > 0 && s[i] == ':' {
		start = i + 1
	}
	if strings.ContainsAny(s[:start], "[]") || !strings.HasPrefix(s[start:], "//") {
		return "", false
	}

	// Brackets belong to the authority, which ends at the next "/", "?" or "#".
	authStart := start + len("//")
	authEnd := len(s)
	if i := strings.IndexAny(s[authStart:], "/?#"); i >= 0 {
		authEnd = authStart + i
	}
	if strings.ContainsAny(s[authEnd:], "[]") {
		return "", false
	}

	// Userinfo is everything before the last "@"; the host starts after it.
	hostStart := authStart
	if i := strings.LastIndexByte(s[authStart:authEnd], '@'); i >= 0 {
		if strings.ContainsAny(s[authStart:authStart+i], "[]") {
			return "", false
		}
		hostStart = authStart + i + 1
	}

	hostPort := s[hostStart:authEnd]
	closing := strings.IndexByte(hostPort, ']')
	if !strings.HasPrefix(hostPort, "[") || closing < 0 || strings.ContainsAny(hostPort[closing+1:], "[]") {
		return "", false
	}

	// An IPv6 literal is left to [url.Parse]; an IPvFuture one it cannot read.
	literal := hostPort[1:closing]
	if isIPvFuture(literal) {
		return s[:hostStart+1] + "::1" + s[hostStart+1+len(literal):], true
	}
	return s, true
}

// isIPvFuture reports whether s is the inside of an RFC 3986 IPvFuture literal:
// "v", one or more hex digits, ".", and one or more unreserved, sub-delimiter or
// ":" characters. The "v" is case-insensitive, as ABNF literals are.
func isIPvFuture(s string) bool {
	if len(s) < len("v1.a") || (s[0] != 'v' && s[0] != 'V') {
		return false
	}
	dot := strings.IndexByte(s, '.')
	if dot < 2 || dot == len(s)-1 {
		return false
	}
	for i := 1; i < dot; i++ {
		if !isHexDigit(s[i]) {
			return false
		}
	}
	for i := dot + 1; i < len(s); i++ {
		c := s[i]
		isUnreserved := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("-._~", c) >= 0
		if !isUnreserved && strings.IndexByte("!$&'()*+,;=:", c) < 0 {
			return false
		}
	}
	return true
}

// isURIReferenceText reports whether every character of s may appear in an
// RFC 3986 URI reference: unreserved and reserved characters, and "%" followed
// by two hex digits, with at most one "#". Anything else, including spaces and
// non-ASCII characters, must be percent-encoded.
func isURIReferenceText(s string) bool {
	fragment := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case c == '#':
			// The first "#" opens the fragment, which may not hold another.
			if fragment {
				return false
			}
			fragment = true
		case strings.IndexByte("-._~:/?[]@!$&'()*+,;=", c) >= 0:
		case c == '%':
			if i+2 >= len(s) || !isHexDigit(s[i+1]) || !isHexDigit(s[i+2]) {
				return false
			}
			i += 2
		default:
			return false
		}
	}
	return true
}

func isHexDigit(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

// IsValidSPDXExpression reports whether s is a well-formed SPDX license
// expression: ids joined by the uppercase operators AND or OR, an id followed
// by WITH and an exception id, and parentheses for grouping. The ids are not
// checked against the SPDX license list.
func IsValidSPDXExpression(s string) bool {
	tokens := strings.Fields(spdxParenSpacer.Replace(s))
	p := spdxParser{tokens: tokens}
	return p.expression() && p.pos == len(tokens)
}

type spdxParser struct {
	tokens []string
	pos    int
}

func (p *spdxParser) peek() string {
	if p.pos < len(p.tokens) {
		return p.tokens[p.pos]
	}
	return ""
}

func isSPDXKeyword(t string) bool {
	return t == "AND" || t == "OR" || t == "WITH"
}

// id consumes one license or exception id.
func (p *spdxParser) id(pattern *regexp.Regexp) bool {
	t := p.peek()
	if isSPDXKeyword(t) || !pattern.MatchString(t) {
		return false
	}
	p.pos++
	return true
}

// expression parses term { (AND | OR) term }.
func (p *spdxParser) expression() bool {
	if !p.term() {
		return false
	}
	for p.peek() == "AND" || p.peek() == "OR" {
		p.pos++
		if !p.term() {
			return false
		}
	}
	return true
}

// term parses "(" expression ")" or id [WITH id].
func (p *spdxParser) term() bool {
	if p.peek() == "(" {
		p.pos++
		if !p.expression() || p.peek() != ")" {
			return false
		}
		p.pos++
		return true
	}
	if !p.id(spdxIDPattern) {
		return false
	}
	if p.peek() == "WITH" {
		p.pos++
		return p.id(spdxExceptionPattern)
	}
	return true
}
