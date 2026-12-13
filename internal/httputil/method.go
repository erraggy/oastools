package httputil

import "strings"

// IsTokenChar reports whether c is a `tchar` of RFC 9110 section 5.6.2: an
// ASCII letter or digit, or one of !#$%&'*+-.^_`|~.
// https://www.rfc-editor.org/rfc/rfc9110.html#section-5.6.2
func IsTokenChar(c byte) bool {
	switch {
	case c >= '0' && c <= '9', c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z':
		return true
	}
	switch c {
	case '!', '#', '$', '%', '&', '\'', '*', '+', '-', '.', '^', '_', '`', '|', '~':
		return true
	}
	return false
}

// IsToken reports whether s is a `token` of RFC 9110 section 5.6.2
// (`1*tchar`), which is what a header field name and a method name must be. The
// empty string is not a token.
func IsToken(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !IsTokenChar(s[i]) {
			return false
		}
	}
	return true
}

// fixedFieldMethods are the methods a Path Item Object has a fixed field for in
// some OAS version.
var fixedFieldMethods = [...]string{
	MethodGet, MethodPut, MethodPost, MethodDelete, MethodOptions,
	MethodHead, MethodPatch, MethodTrace, MethodQuery,
}

// FixedFieldMethods returns the methods a Path Item Object has a fixed field
// for in some OAS version, lowercase, in the order the specification lists the
// fields: get, put, post, delete, options, head, patch, trace, query.
func FixedFieldMethods() [len(fixedFieldMethods)]string {
	return fixedFieldMethods
}

// fixedFieldRequestMethods are the methods of fixedFieldMethods as a request
// carries them, in the same order.
var fixedFieldRequestMethods = [...]string{
	"GET", "PUT", "POST", "DELETE", "OPTIONS",
	"HEAD", "PATCH", "TRACE", "QUERY",
}

// FixedFieldMethod reports whether name, compared ignoring case as
// strings.EqualFold does, is a method a Path Item Object has a fixed field for
// in any OAS version, and returns that method's lowercase name.
func FixedFieldMethod(name string) (string, bool) {
	for _, m := range fixedFieldMethods {
		if strings.EqualFold(name, m) {
			return m, true
		}
	}
	return "", false
}

// RequestMethod returns the method a request carries for an operation keyed as
// parser.GetOperations keys it: the uppercase name for a fixed field's lowercase
// key, and any other key as written, since a custom method is sent with the
// capitalization the document gives it. A fixed method already in uppercase is
// returned as it is.
func RequestMethod(key string) string {
	for i, m := range fixedFieldMethods {
		if key == m {
			return fixedFieldRequestMethods[i]
		}
	}
	return key
}
