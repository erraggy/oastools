package httpvalidator

import (
	"fmt"
	"slices"
	"strings"

	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/internal/serverurl"
	"github.com/erraggy/oastools/internal/stringutil"
	"github.com/erraggy/oastools/parser"
)

// RequestMatcher finds the path of a document that a request names. It reads
// where the document says the path is served, which a [PathMatcherSet] does not:
// under a server url "https://api.example.com/v1", or an OAS 2.0 basePath "/v1",
// the address of /pets is /v1/pets, and /pets names nothing.
//
// The servers of a path item or an operation replace the document's. A server
// variable is read at its default and at each value of its enum. A server url
// whose path cannot be known, as one relative to where the document is served
// ("v1"), is left out, and a path with no other server is served at the root.
//
// A RequestMatcher may be used from many goroutines at once.
type RequestMatcher struct {
	parsed    *parser.ParseResult
	templates *PathMatcherSet
	bases     *serverurl.BasePaths

	// prefix is the one prefix a request path has, or nil to read the document.
	prefix *string
}

// NewRequestMatcher returns a RequestMatcher for a parsed document. It returns
// an error if the document is nil, holds an invalid path template, or holds a value
// of the wrong type (see [parser.ParseResult.InvalidTypeError]), since a base path
// or a path may then be missing from it.
func NewRequestMatcher(parsed *parser.ParseResult) (*RequestMatcher, error) {
	if parsed == nil {
		return nil, fmt.Errorf("httpvalidator: parsed result cannot be nil")
	}
	if err := parsed.InvalidTypeError(); err != nil {
		return nil, fmt.Errorf("httpvalidator: %w", err)
	}
	m := &RequestMatcher{parsed: parsed}
	if doc, ok := parsed.OAS3Document(); ok {
		m.bases = serverurl.OAS3BasePaths(doc)
	} else {
		doc, _ := parsed.OAS2Document()
		m.bases = serverurl.OAS2BasePaths(doc)
	}

	// Sorted, so a document with several malformed templates is refused
	// naming the first of them in sorted order.
	templates, err := NewPathMatcherSet(maputil.SortedKeys(pathsOf(parsed)))
	if err != nil {
		return nil, fmt.Errorf("httpvalidator: %w", err)
	}
	m.templates = templates
	return m, nil
}

// SetPathPrefix sets the one prefix a request path has in front of the paths of
// the document, in place of what the document says: "/v1", or "" for none. It is
// for a deployment whose proxy or router adds, changes or removes the base path
// before the request arrives. It returns an error for a prefix that is not empty
// and does not begin with a slash. Call it before the first request.
func (m *RequestMatcher) SetPathPrefix(prefix string) error {
	if err := checkPathPrefix(prefix); err != nil {
		return err
	}
	m.prefix = &prefix
	return nil
}

func checkPathPrefix(prefix string) error {
	if prefix != "" && prefix[0] != '/' {
		return fmt.Errorf("httpvalidator: path prefix %q must begin with a slash", prefix)
	}
	return nil
}

// Match returns the template a request names and the values of its path
// parameters. path is the request's decoded path (req.URL.Path). The path may
// have no operation for method: that is for the caller to answer. A path whose
// operation for method is served under other base paths alone is not named, and
// neither is one that lacks the method where none of its operations is served.
//
// The error says why no template is named. One cause is a path that fits two
// base paths and names another template under each, as /v1/pets does when /pets
// and /{version}/pets are both served under "/v1" and at the root. The document
// cannot say which is meant, and [RequestMatcher.SetPathPrefix] can.
func (m *RequestMatcher) Match(method, path string) (template string, params map[string]string, err error) {
	return m.match(m.prefix, method, path)
}

// match is Match with the prefix given.
func (m *RequestMatcher) match(prefix *string, method, path string) (template string, params map[string]string, err error) {
	if m == nil { // a Validator that New did not make
		return "", nil, noMatchingPath(path)
	}
	if prefix != nil {
		base := strings.TrimRight(*prefix, "/")
		if rest, ok := cutBasePath(path, base); ok {
			if template, params, ok = m.templates.Match(rest); ok {
				return template, params, nil
			}
		}
		return "", nil, noMatchingPath(path)
	}

	found, under := false, ""
	var other string
	var otherParams map[string]string
	for _, base := range m.bases.All() {
		rest, ok := cutBasePath(path, base)
		if !ok {
			continue
		}
		name, values, ok := m.templates.Match(rest)
		if !ok {
			continue
		}
		// A literal path hides the templated ones that fit the same text,
		// whether or not it is served here.
		op := operationOf(m.parsed, name, method)
		bases, _ := m.bases.Of(name, op)
		here := slices.Contains(bases, base)
		if op == nil {
			// A path that lacks the method is served where its operations are,
			// which their own servers may say.
			if served, own := m.bases.ServesAny(name, base); own {
				// Served here by another operation's servers alone, it is the
				// answer only for a request that names nothing else.
				if served && !here && other == "" {
					other, otherParams = name, values
				}
				here = here && served
			}
		}
		if !here {
			continue
		}
		if found {
			return "", nil, fmt.Errorf("path %q names both %s and %s: set the path prefix to say which is meant",
				truncateForError(path, maxErrorValueLen), describeMatch(template, under), describeMatch(name, base))
		}
		template, params, found, under = name, values, true, base
	}
	if !found && other != "" {
		return other, otherParams, nil
	}
	if !found {
		return "", nil, noMatchingPath(path)
	}
	return template, params, nil
}

// cutBasePath returns what is left of a request path after base, which ends
// where a segment does: /v1 is no prefix of /v1beta/pets.
func cutBasePath(path, base string) (rest string, ok bool) {
	rest, ok = strings.CutPrefix(path, base)
	return rest, ok && (base == "" || strings.HasPrefix(rest, "/"))
}

// describeMatch names a template and where it was found.
func describeMatch(template, base string) string {
	if base == "" {
		return stringutil.QuotedPath(template) + " at the root"
	}
	return stringutil.QuotedPath(template) + " under " + stringutil.QuotedPath(base)
}

func noMatchingPath(path string) error {
	return fmt.Errorf("no matching path found for %q", truncateForError(path, maxErrorValueLen))
}

// pathsOf returns the paths of a parsed document, or nil when it has none.
func pathsOf(parsed *parser.ParseResult) map[string]*parser.PathItem {
	if accessor := parsed.AsAccessor(); accessor != nil {
		return accessor.GetPaths()
	}
	return nil
}
