package httpvalidator

import (
	"cmp"
	"fmt"
	"net/http"
	"net/url"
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
	template, _, params, err = m.match(m.prefix, method, path)
	return template, params, err
}

// MatchWithBase is Match with the base path under which it found the
// template, as the request's decoded path spells it. The base is empty for
// the root. It lets callers distinguish the operations of a template that are
// served at the requested URL (see [RequestMatcher.ServesMethod]).
func (m *RequestMatcher) MatchWithBase(method, path string) (template, base string, params map[string]string, err error) {
	return m.match(m.prefix, method, path)
}

// ServesMethod reports whether a template has an operation for method that
// is served under base, using the same method and server rules as Match.
// Give it the template and base returned by MatchWithBase.
func (m *RequestMatcher) ServesMethod(template, base, method string) bool {
	if m.prefix != nil && base != strings.TrimRight(*m.prefix, "/") {
		return false
	}
	return m.servedUnder(m.prefix, base, []string{method})(template)
}

// match is Match with the prefix given. under is the base path the template was
// found under.
func (m *RequestMatcher) match(prefix *string, method, path string) (template, under string, params map[string]string, err error) {
	if m == nil { // a Validator that New did not make
		return "", "", nil, noMatchingPath(path)
	}
	found, served := false, false
	var other, otherBase string
	var otherParams map[string]string
	for _, base := range m.basesUnder(prefix) {
		rest, ok := cutBasePath(path, base)
		if !ok {
			continue
		}
		name, values, how := m.named(prefix, base, method, rest)
		switch how {
		case namesNothing:
			continue
		case namesElsewhere:
			// The answer only for a request that names nothing else.
			if other == "" {
				other, otherBase, otherParams = name, base, values
			}
			continue
		}
		if found {
			return "", "", nil, fmt.Errorf("path %q names both %s and %s: set the path prefix to say which is meant",
				truncateForError(path, maxErrorValueLen), describeMatch(template, under), describeMatch(name, base))
		}
		template, params, found, served, under = name, values, true, how == namesHere, base
	}
	if !served && other != "" {
		return other, otherBase, otherParams, nil
	}
	if !served {
		return "", "", nil, noMatchingPath(path)
	}
	return template, under, params, nil
}

// How a path under one base path names a template.
const (
	namesNothing = iota
	// namesHere: the template is served under the base path. It may lack the
	// method, which is for the caller to answer.
	namesHere
	// namesElsewhere: the template lacks the method, and only operations with
	// servers of their own are served under the base path.
	namesElsewhere
	// namesHidden: the template is not the one meant under the base path, where
	// a literal path that is not served hides it or it answers HEAD with GET. A
	// router that was given only what is served there runs it, so it still
	// counts when the path fits another base path too.
	namesHidden
)

// named returns the template that rest, a path under base, names for a method,
// with the values of its parameters, and how it names it.
//
// A literal path hides the templated ones that fit the same text, whether or not
// it is served here. Of several templated paths the first that has the operation
// here is meant, as it is to a router that searches a tree, and where none has
// it, the first that is served here.
func (m *RequestMatcher) named(prefix *string, base, method, rest string) (template string, params map[string]string, how int) {
	fits := m.templates.bySlashes[strings.Count(rest, "/")]
	for _, matcher := range fits {
		ok, values := matcher.Match(rest)
		if !ok {
			continue
		}
		name := matcher.template
		op := operationOf(m.parsed, name, method)
		here := prefix != nil
		if !here {
			bases, _ := m.bases.Of(name, op)
			here = slices.Contains(bases, base)
		}
		elsewhere := false
		if op == nil && prefix == nil {
			// A path that lacks the method is served where its operations are,
			// which their own servers may say.
			if served, own := m.bases.ServesAny(name, base); own {
				elsewhere = served && !here
				here = here && served
			}
		}
		switch {
		case op != nil && here:
			return name, values, namesHere
		case op != nil || how != namesNothing:
			// Served elsewhere, or a path before it answers.
		case here:
			template, params, how = name, values, namesHere
		case elsewhere:
			template, params, how = name, values, namesElsewhere
		}
		// The operations behind a $ref that was not resolved are not known, so
		// no path behind it is meant.
		if item := pathsOf(m.parsed)[name]; len(matcher.paramNames) == 0 || (item != nil && item.Ref != "") {
			break
		}
	}
	if how != namesHere {
		// What a router that was given only the operations served here runs,
		// with a GET operation for HEAD where it has no other.
		hidden := firstServed(fits, rest, m.servedUnder(prefix, base, methodsAnswering(method)))
		if hidden != nil && hidden.template != template {
			return hidden.template, nil, namesHidden
		}
	}
	return template, params, how
}

// encodedSlash matches every percent-encoded slash of an escaped path. A "%"
// always begins an encoded byte there, so "%252F" holds none.
var encodedSlash = strings.NewReplacer("%2F", "%00", "%2f", "%00")

// conflict returns why it is unclear which operation a request asks for, or nil
// when it is clear. matched is the template its decoded path matches, and under
// the base path it is found under.
//
// Routers read an encoded path in different ways, so "/files/a%2Fb" can be run
// as "/files/{name}" and validated as "/files/{dir}/{name}". A request is
// refused when another reading of its path leads to an operation of another
// template, or to the same one with other values, which takes another base path.
//
// A segment that mixes text and a parameter is read in different ways whatever
// the encoding: chi ends the parameter at the first "." of "{name}.json", so it
// runs "/files/{name}" for "/files/a.b.json". That is refused in the same way.
func (m *RequestMatcher) conflict(prefix *string, req *http.Request, matched, under string, params map[string]string) error {
	u := req.URL
	if operationOf(m.parsed, matched, req.Method) == nil {
		return nil // Refused for its method.
	}
	if u.RawPath != "" { // Not the default encoding, which holds no encoded slash.
		// Some routers compare the path as it was sent. Others, such as
		// net/http's, split it at each "/" and then decode the segments. A null
		// byte stands for a slash inside one. EscapedPath is always a valid
		// encoding, so there is no error.
		segments, _ := url.PathUnescape(encodedSlash.Replace(u.EscapedPath()))
		methods := methodsAnswering(req.Method)
		for _, path := range []string{u.RawPath, segments} {
			template, base, found := m.otherRoute(prefix, methods, path, path == segments, matched, under)
			if found {
				return fmt.Errorf("the path %q matches %s once decoded and %s when read another way, so which operation it asks for is unclear",
					truncateForError(u.EscapedPath(), maxErrorValueLen), describeMatch(matched, under), describeMatch(template, base))
			}
		}
	}
	if m.templates.mixed {
		if template, base, found := m.otherInTree(prefix, req.Method, u, matched, under); found {
			return fmt.Errorf("the path %q fits %s and %s, and which of the two runs depends on the router, so which operation it asks for is unclear",
				truncateForError(u.EscapedPath(), maxErrorValueLen), describeMatch(matched, under), describeMatch(template, base))
		}
		if !m.sameValuesInTree(u, matched, under, params) {
			return fmt.Errorf("the path %q fits %s with more than one set of values, and which is read depends on the router, so what it asks for is unclear",
				truncateForError(u.EscapedPath(), maxErrorValueLen), describeMatch(matched, under))
		}
	}
	return nil
}

// sameValuesInTree reports whether a router that searches a tree reads the values
// the validator read for the matched template, which are params: for
// "/p/{a}-{b}" and "/p/x-y-z" the validator reads "x-y" for a, and such a router
// "x". It also does where such a router does not take the path for the template
// at all.
func (m *RequestMatcher) sameValuesInTree(u *url.URL, matched, under string, params map[string]string) bool {
	matcher := m.templates.byTemplate[matched]
	if matcher == nil || !matcher.mixed {
		return true
	}
	sent, ok := cutSentPath(u, under)
	if !ok {
		// The base path is spelled in a way of its own. The generated chi router
		// has no route for it, but what a router behind something that
		// rewrites such a spelling reads is not known, so it is not vouched for.
		return false
	}
	values := make([]string, 0, len(matcher.paramNames))
	if !fitsInTree(matched, sent, &values) {
		return true
	}
	for i, value := range values {
		if u.RawPath != "" {
			// The values of a path as it was sent are decoded. One cut inside
			// an encoded byte has no decoding and comes back empty, which no
			// value the validator reads is.
			value, _ = url.PathUnescape(value)
		}
		if value != params[matcher.paramNames[i]] {
			return false
		}
	}
	return true
}

// otherRoute returns a template a router would run for a path, and its base path,
// where they are not matched and under. Such a router serves the operations of
// the methods given, and with below it runs a template ending in "/" for every path
// below it that no template matches whole, as net/http does.
func (m *RequestMatcher) otherRoute(prefix *string, methods []string, path string, below bool, matched, under string) (template, base string, found bool) {
	bases := m.basesUnder(prefix)
	whole := false
	for _, base = range bases {
		rest, ok := cutBasePath(path, base)
		if !ok {
			continue
		}
		first := firstServed(m.templates.bySlashes[strings.Count(rest, "/")], rest, m.servedUnder(prefix, base, methods))
		if first == nil {
			continue
		}
		if first.template != matched || base != under {
			return first.template, base, true
		}
		whole = true
	}
	if whole || !below {
		return "", "", false
	}
	for _, base = range bases {
		if rest, ok := cutBasePath(path, base); ok {
			if template = m.templates.below(rest, m.servedUnder(prefix, base, methods)); template != "" {
				return template, base, true
			}
		}
	}
	return "", "", false
}

// otherInTree returns a template that a router which searches a tree may run for a
// path instead of matched, and its base path. There is none where no template
// fits as such a router reads the path, which then runs nothing.
func (m *RequestMatcher) otherInTree(prefix *string, method string, u *url.URL, matched, under string) (template, base string, found bool) {
	// Such a router is given each base path as the document's text, so it runs
	// a route only where the path spells the base path that way.
	path := cmp.Or(u.RawPath, u.Path)
	rest, ok := cutBasePath(path, under)
	fits := ok && fitsInTree(matched, rest, nil)
	for _, base = range m.basesUnder(prefix) {
		if rest, ok = cutBasePath(path, base); !ok {
			continue
		}
		serves := m.servedUnder(prefix, base, []string{method})
		for _, matcher := range m.templates.bySlashes[strings.Count(rest, "/")] {
			template = matcher.template
			if !fitsInTree(template, rest, nil) || !serves(template) {
				continue
			}
			// The matched one runs where the router is sure to try it first,
			// and is not before itself where the router does not take it.
			if !fits || !firstInTree(routeText{under, matched}, routeText{base, template}) {
				return template, base, true
			}
		}
	}
	return "", "", false
}

// cutSentPath returns what is left of a request's path as it was sent after base,
// which the path may spell as it is or percent-encoded in the usual way.
func cutSentPath(u *url.URL, base string) (rest string, ok bool) {
	if u.RawPath == "" {
		return cutBasePath(u.Path, base)
	}
	if rest, ok = cutBasePath(u.RawPath, base); ok {
		return rest, true
	}
	if escaped := (&url.URL{Path: base}).EscapedPath(); escaped != base {
		return cutBasePath(u.RawPath, escaped)
	}
	return "", false
}

// basesUnder returns the base paths a request is matched under: the prefix alone
// when there is one.
func (m *RequestMatcher) basesUnder(prefix *string) []string {
	if prefix != nil {
		return []string{strings.TrimRight(*prefix, "/")}
	}
	return m.bases.All()
}

// servedUnder returns a function that says whether a template has an operation
// for one of the methods that is served under base. With a prefix, which is then
// the base, every operation is.
func (m *RequestMatcher) servedUnder(prefix *string, base string, methods []string) func(template string) bool {
	return func(template string) bool {
		return slices.ContainsFunc(methods, func(method string) bool {
			op := operationOf(m.parsed, template, method)
			if op == nil || prefix != nil {
				return op != nil
			}
			bases, _ := m.bases.Of(template, op)
			return slices.Contains(bases, base)
		})
	}
}

// methodsAnswering returns the methods whose operation may answer a request:
// some routers, such as net/http's, answer HEAD with a GET operation too.
func methodsAnswering(method string) []string {
	if method == http.MethodHead {
		return []string{method, http.MethodGet}
	}
	return []string{method}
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
