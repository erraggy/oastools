package httputil

import (
	"errors"
	"iter"
	"mime"
	"net/http"
	"strings"
)

// Names and values that map to HTTP concepts follow HTTP's case rules, whatever
// version of the OpenAPI Specification a document declares: a header name, an
// HTTP authentication scheme and a media type's type, subtype and parameter names
// are all case-insensitive (RFC 9110). A caller comparing or keying one of them
// goes through this file, so a fourth package cannot write its own `==`.

// HeaderKey returns the form under which a header name is compared and keyed:
// net/http's canonical form, which is the one a request's header map uses. A name
// that is not an HTTP token is returned as written.
func HeaderKey(name string) string {
	return http.CanonicalHeaderKey(name)
}

// EqualHeaderName reports whether two header names are the same header. It is
// the equality of [HeaderKey], so it agrees with a map keyed by it.
func EqualHeaderName(a, b string) bool {
	return HeaderKey(a) == HeaderKey(b)
}

// IsIgnoredHeaderParam reports whether a header parameter of this name is one the
// specification says SHALL be ignored: Accept, Content-Type and Authorization.
func IsIgnoredHeaderParam(name string) bool {
	switch HeaderKey(name) {
	case "Accept", "Content-Type", "Authorization":
		return true
	}
	return false
}

// IsIgnoredHeaderField reports whether a response header, or an encoding header,
// of this name is one the specification says SHALL be ignored. Only Content-Type
// is: the other two names IsIgnoredHeaderParam lists are ordinary response
// headers.
func IsIgnoredHeaderField(name string) bool {
	return HeaderKey(name) == "Content-Type"
}

// EqualScheme reports whether two HTTP authentication scheme names are the same
// scheme.
func EqualScheme(a, b string) bool {
	return strings.EqualFold(a, b)
}

// MediaTypeKey returns the form under which a media type is compared and keyed:
// type, subtype and parameter names in lower case, parameter values as written.
// Text that is not a media type, which includes the ranges `*/*` and `text/*`
// only where mime cannot parse them, is lower-cased whole.
func MediaTypeKey(mediaType string) string {
	trimmed := strings.TrimSpace(mediaType)
	parsed, params, err := mime.ParseMediaType(trimmed)
	if err != nil {
		return strings.ToLower(trimmed)
	}
	if len(params) == 0 {
		return parsed
	}
	return mime.FormatMediaType(parsed, params)
}

// MediaTypeEssence is MediaTypeKey without parameters.
func MediaTypeEssence(mediaType string) string {
	trimmed := strings.TrimSpace(mediaType)
	if parsed, _, err := mime.ParseMediaType(trimmed); err == nil {
		return parsed
	}
	essence, _, _ := strings.Cut(trimmed, ";")
	return strings.ToLower(strings.TrimSpace(essence))
}

// maxContentType is the longest Content-Type header read with its parameters.
// mime.ParseMediaType allocates many times the length of what it parses, and a
// server takes a header of a megabyte.
const maxContentType = 1 << 10

// ErrContentTypeTooLong is what ParseContentType returns for a header whose
// parameters it did not read.
var ErrContentTypeTooLong = errors.New("Content-Type header is too long")

// ParseContentType returns the media type a Content-Type header names, without
// its parameters. As mime.ParseMediaType does, it returns the media type beside
// the error where only the parameters are at fault, which includes a header too
// long to read them.
func ParseContentType(header string) (string, error) {
	if len(header) <= maxContentType {
		mediaType, _, err := mime.ParseMediaType(header)
		return mediaType, err
	}
	header, _, _ = strings.Cut(header, ";")
	mediaType, _, _ := mime.ParseMediaType(header)
	return mediaType, ErrContentTypeTooLong
}

// IsMultipart reports whether a media type is a multipart of any subtype.
func IsMultipart(mediaType string) bool {
	typ, _, hasSubtype := strings.Cut(strings.TrimSpace(mediaType), "/")
	return hasSubtype && strings.EqualFold(typ, "multipart")
}

// SplitMediaTypes yields each entry of a comma-separated list of media types,
// without the space around it. An empty entry is left out. A comma in a quoted
// parameter value is part of the value, and a quoted string that is not closed
// runs to the end of the list.
func SplitMediaTypes(list string) iter.Seq[string] {
	return func(yield func(string) bool) {
		for rest, more := list, true; more; {
			var entry string
			entry, rest, more = cutListEntry(rest)
			if entry = strings.TrimSpace(entry); entry != "" && !yield(entry) {
				return
			}
		}
	}
}

// cutListEntry cuts list at its first comma outside a quoted string (RFC 9110,
// section 5.6.4), where a backslash takes the character after it literally.
func cutListEntry(list string) (entry, rest string, more bool) {
	quoted := false
	for i := 0; i < len(list); i++ {
		switch c := list[i]; {
		case c == '"':
			quoted = !quoted
		case c == '\\' && quoted:
			i++
		case c == ',' && !quoted:
			return list[:i], list[i+1:], true
		}
	}
	return list, "", false
}

// Specificity of a content key against a media type, lowest first. The
// specification says that for a request matching several keys "only the most
// specific key is applicable".
const (
	// MediaTypeMatchAny is the range `*/*`.
	MediaTypeMatchAny = iota + 1
	// MediaTypeMatchType is a range such as `text/*`.
	MediaTypeMatchType
	// MediaTypeMatchExact names the media type itself.
	MediaTypeMatchExact
)

// MediaTypeMatchRank reports how specifically a content key covers a media type,
// as one of the MediaTypeMatch constants, or false when it does not cover it.
// Parameters are ignored on both sides, so `application/*; charset=utf-8` is the
// range `application/*`.
func MediaTypeMatchRank(pattern, mediaType string) (int, bool) {
	pattern = MediaTypeEssence(pattern)
	mediaType = MediaTypeEssence(mediaType)

	if pattern == "*/*" {
		return MediaTypeMatchAny, true
	}
	if prefix, ok := strings.CutSuffix(pattern, "/*"); ok {
		typ, subtype, hasSlash := strings.Cut(mediaType, "/")
		return MediaTypeMatchType, hasSlash && subtype != "" && typ == prefix
	}
	return MediaTypeMatchExact, pattern == mediaType
}

// MatchMediaType reports whether a media type, or a media type range such as
// `text/*` or `*/*`, covers a media type. Parameters are ignored on both sides.
func MatchMediaType(pattern, mediaType string) bool {
	_, ok := MediaTypeMatchRank(pattern, mediaType)
	return ok
}
