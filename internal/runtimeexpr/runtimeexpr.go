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

// The sources an expression can read from.
const (
	SourceHeader = "header"
	SourceQuery  = "query"
	SourcePath   = "path"
	SourceBody   = "body"
)

// Expression is what one runtime expression names. The zero value is `$url`,
// `$method` or `$statusCode`, which name no source.
type Expression struct {
	// Request is true for `$request.` and false for `$response.`.
	Request bool
	// Source is one of the Source constants, empty for `$url`, `$method` and
	// `$statusCode`.
	Source string
	// Name is the header token, query name or path name. It is empty for a body
	// reference, whose JSON Pointer the grammar checks and nothing else needs.
	Name string
}

// Parse reads s as exactly one runtime expression, and says what is wrong when
// it is not one.
//
// The `name` of a query or path reference is `*char`, so it can be empty and
// holds nearly anything; only the header token and the body's JSON Pointer
// carry a real restriction.
func Parse(s string) (Expression, error) {
	switch s {
	case "$url", "$method", "$statusCode":
		return Expression{}, nil
	}

	var expr Expression
	var source string
	switch {
	case strings.HasPrefix(s, requestPrefix):
		expr.Request = true
		source = s[len(requestPrefix):]
	case strings.HasPrefix(s, responsePrefix):
		source = s[len(responsePrefix):]
	case strings.HasPrefix(s, "$"):
		return Expression{}, errors.New("not a runtime expression: expected $url, $method, $statusCode, $request.<source> or $response.<source>")
	default:
		return Expression{}, errors.New("not a runtime expression: it does not begin with $")
	}

	switch {
	case strings.HasPrefix(source, "header."):
		expr.Source, expr.Name = SourceHeader, source[len("header."):]
		return expr, checkToken(expr.Name)
	case strings.HasPrefix(source, "query."):
		expr.Source, expr.Name = SourceQuery, source[len("query."):]
		return expr, nil
	case strings.HasPrefix(source, "path."):
		expr.Source, expr.Name = SourcePath, source[len("path."):]
		return expr, nil
	case source == "body":
		expr.Source = SourceBody
		return expr, nil
	case strings.HasPrefix(source, "body#"):
		expr.Source = SourceBody
		return expr, checkPointer(source[len("body#"):])
	case strings.HasPrefix(source, "body"):
		return Expression{}, errors.New("body may only be followed by # and a JSON Pointer")
	default:
		return Expression{}, errors.New("unknown source: expected header.<token>, query.<name>, path.<name> or body[#<json-pointer>]")
	}
}

// Scan reads a string value that may be a runtime expression and returns every
// expression it holds. A value is held to the grammar only when it claims to be
// an expression: it begins with `$request.` or `$response.`, or it embeds one
// between braces (`{$...}`), which is how the specification embeds one in a
// longer string. Anything else is a constant, which a Link parameter and a
// Callback key may also be, so it yields no expression and no error.
//
// A brace that opens with `{$` must close, and what lies between must be an
// expression. An embedded expression ends at the first `}`.
func Scan(value string) ([]Expression, error) {
	if strings.HasPrefix(value, requestPrefix) || strings.HasPrefix(value, responsePrefix) {
		expr, err := Parse(value)
		if err != nil {
			return nil, err
		}
		return []Expression{expr}, nil
	}

	var found []Expression
	rest := value
	for {
		start := strings.Index(rest, "{$")
		if start < 0 {
			return found, nil
		}
		rest = rest[start+1:]
		end := strings.IndexByte(rest, '}')
		if end < 0 {
			return nil, errors.New("embedded runtime expression has no closing brace")
		}
		expr, err := Parse(rest[:end])
		if err != nil {
			return nil, fmt.Errorf("embedded expression %q: %w", rest[:end], err)
		}
		found = append(found, expr)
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
