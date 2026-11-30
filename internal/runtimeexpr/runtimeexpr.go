// Package runtimeexpr reads the runtime expressions of the OpenAPI
// Specification: the values a Link Object passes to another operation and the
// keys of a Callback Object.
//
// The grammar is the same ABNF in every 3.x version (3.0.0 through 3.2.0 differ
// only in the RFCs they cite for the pieces), and OAS 2.0 has no Link or
// Callback Object. https://spec.openapis.org/oas/v3.2.0.html#runtime-expressions
//
//	expression       = "$url" / "$method" / "$statusCode" / "$request." source / "$response." source
//	source           = header-reference / query-reference / path-reference / body-reference
//	header-reference = "header." token
//	query-reference  = "query." name
//	path-reference   = "path." name
//	body-reference   = "body" ["#" json-pointer]
//	json-pointer     = *( "/" reference-token )
//	reference-token  = *( unescaped / escaped )
//	token            = 1*tchar
package runtimeexpr

import (
	"errors"
	"fmt"
	"strings"
)

const (
	requestPrefix  = "$request."
	responsePrefix = "$response."
)

// Parse reports whether s is exactly one runtime expression, and says what is
// wrong when it is not.
//
// The `name` of a query or path reference is `*char`, so it can be empty and
// holds nearly anything; only the header token and the body's JSON Pointer
// carry a real restriction.
func Parse(s string) error {
	switch s {
	case "$url", "$method", "$statusCode":
		return nil
	}

	var source string
	switch {
	case strings.HasPrefix(s, requestPrefix):
		source = s[len(requestPrefix):]
	case strings.HasPrefix(s, responsePrefix):
		source = s[len(responsePrefix):]
	case strings.HasPrefix(s, "$"):
		return errors.New("not a runtime expression: expected $url, $method, $statusCode, $request.<source> or $response.<source>")
	default:
		return errors.New("not a runtime expression: it does not begin with $")
	}

	switch {
	case strings.HasPrefix(source, "header."):
		return checkToken(source[len("header."):])
	case strings.HasPrefix(source, "query."), strings.HasPrefix(source, "path."):
		return nil
	case source == "body":
		return nil
	case strings.HasPrefix(source, "body#"):
		return checkPointer(source[len("body#"):])
	case strings.HasPrefix(source, "body"):
		return errors.New("body may only be followed by # and a JSON Pointer")
	default:
		return errors.New("unknown source: expected header.<token>, query.<name>, path.<name> or body[#<json-pointer>]")
	}
}

// Check validates a string value that may be a runtime expression. A value is
// held to the grammar only when it claims to be one: it begins with `$request.`
// or `$response.`, or it embeds an expression between braces (`{$...}`), which
// is how the specification embeds one in a longer string. Anything else is a
// constant, which a Link parameter and a Callback key may also be, so it passes.
//
// A brace that opens with `{$` must close, and what lies between must be an
// expression. An embedded expression ends at the first `}`.
func Check(value string) error {
	if strings.HasPrefix(value, requestPrefix) || strings.HasPrefix(value, responsePrefix) {
		return Parse(value)
	}

	rest := value
	for {
		start := strings.Index(rest, "{$")
		if start < 0 {
			return nil
		}
		rest = rest[start+1:]
		end := strings.IndexByte(rest, '}')
		if end < 0 {
			return errors.New("embedded runtime expression has no closing brace")
		}
		if err := Parse(rest[:end]); err != nil {
			return fmt.Errorf("embedded expression %q: %w", rest[:end], err)
		}
		rest = rest[end+1:]
	}
}

// checkToken applies `token = 1*tchar`.
func checkToken(token string) error {
	if token == "" {
		return errors.New("header reference needs a token")
	}
	for i := 0; i < len(token); i++ {
		if !isTokenChar(token[i]) {
			return fmt.Errorf("header token contains %q, which is not a token character", token[i])
		}
	}
	return nil
}

// isTokenChar is `tchar`: the characters RFC 9110 section 5.6.2 allows in a
// header field name.
func isTokenChar(c byte) bool {
	switch {
	case c >= '0' && c <= '9', c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z':
		return true
	}
	return strings.IndexByte("!#$%&'*+-.^_`|~", c) >= 0
}

// checkPointer applies `json-pointer` (RFC 6901): empty, or a run of `/` and
// reference tokens, where the only character a token excludes besides `/` is
// `~`, and `~` must begin `~0` or `~1`.
func checkPointer(p string) error {
	if p == "" {
		return nil
	}
	if p[0] != '/' {
		return errors.New("JSON Pointer must be empty or begin with /")
	}
	for i := 0; i < len(p); i++ {
		if p[i] != '~' {
			continue
		}
		if i+1 >= len(p) || (p[i+1] != '0' && p[i+1] != '1') {
			return errors.New("JSON Pointer: ~ must begin ~0 or ~1")
		}
		i++
	}
	return nil
}
