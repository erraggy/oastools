package httpvalidator

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// PathMatcher handles matching request paths against OpenAPI path templates.
// It converts path templates like "/pets/{petId}" into regex patterns and
// extracts parameter values from actual request paths.
type PathMatcher struct {
	// template is the original OAS path template (e.g., "/pets/{petId}")
	template string

	// regex is the compiled pattern for matching
	regex *regexp.Regexp

	// paramNames are the parameter names in order of appearance
	paramNames []string

	// segments is what comparePathMatchers reads of the template.
	segments []pathSegment

	// mixed is whether a segment holds a parameter and something else, such as
	// "{name}.json".
	mixed bool
}

// pathSegment is what the order of two templates is decided by, for the text
// between two slashes of each.
type pathSegment struct {
	// text is the segment with the name left out of each parameter: "{}.json".
	text string

	// literal is how much text comes before the first parameter, all of it when
	// there is none.
	literal int
	params  int
}

// pathSegments returns the segments of a template's shape, which has "{}" for
// each parameter.
func pathSegments(shape string) []pathSegment {
	parts := strings.Split(shape, "/")
	segments := make([]pathSegment, len(parts))
	for i, text := range parts {
		literal, _, _ := strings.Cut(text, "{}")
		segments[i] = pathSegment{text: text, literal: len(literal), params: strings.Count(text, "{}")}
	}
	return segments
}

// comparePathMatchers orders two templates, the one to try first before the
// other. The first segment that differs decides, as in the tree of a router
// such as chi, so that what a request is checked against is what such a router
// picks: of "/books/{id}" and "/{entity}/settings", the first takes
// "/books/settings".
//
// In a segment, literal text goes before a parameter, so the one with more text
// before its first parameter, and then the one with more text, is tried first. A
// segment with no parameter needs no rule of its own: of two that fit one text it
// has the most before a parameter.
func comparePathMatchers(a, b *PathMatcher) int {
	if c := slices.CompareFunc(a.segments, b.segments, func(x, y pathSegment) int {
		return cmp.Or(
			cmp.Compare(y.literal, x.literal),
			cmp.Compare(len(y.text)-len("{}")*y.params, len(x.text)-len("{}")*x.params),
			cmp.Compare(x.text, y.text),
		)
	}); c != 0 {
		return c
	}
	return cmp.Compare(a.template, b.template)
}

// NewPathMatcher creates a PathMatcher from an OpenAPI path template.
// The template should be in the format "/path/{param}/more/{param2}".
//
// Returns an error if the template is malformed (e.g., unclosed braces).
func NewPathMatcher(template string) (*PathMatcher, error) {
	if template == "" {
		return nil, fmt.Errorf("path template cannot be empty")
	}

	var regexBuf strings.Builder
	regexBuf.WriteString("^")

	paramNames := []string{}
	var shape strings.Builder

	i := 0
	for i < len(template) {
		if template[i] == '{' {
			// Find closing brace
			end := strings.Index(template[i:], "}")
			if end == -1 {
				return nil, fmt.Errorf("unclosed path parameter at position %d in template %q", i, template)
			}

			paramName := template[i+1 : i+end]
			if paramName == "" {
				return nil, fmt.Errorf("empty path parameter at position %d in template %q", i, template)
			}

			// Check for duplicate parameter names
			for _, existing := range paramNames {
				if existing == paramName {
					return nil, fmt.Errorf("duplicate path parameter %q in template %q", paramName, template)
				}
			}

			paramNames = append(paramNames, paramName)

			// Use named capture group matching any non-slash characters
			// This follows RFC 3986 which says path segments are separated by /
			regexBuf.WriteString("([^/]+)")

			i += end + 1
			shape.WriteString("{}")
		} else {
			// Escape regex special characters
			c := template[i]
			if strings.ContainsRune(`\.+*?()|[]{}^$`, rune(c)) {
				regexBuf.WriteByte('\\')
			}
			regexBuf.WriteByte(c)
			i++
			shape.WriteByte(c)
		}
	}

	regexBuf.WriteString("$")

	regex, err := regexp.Compile(regexBuf.String())
	if err != nil {
		return nil, fmt.Errorf("failed to compile path pattern for template %q: %w", template, err)
	}

	return &PathMatcher{
		template:   template,
		regex:      regex,
		paramNames: paramNames,
		segments:   pathSegments(shape.String()),
	}, nil
}

// Match checks if the given path matches this template and extracts parameters.
// Returns true and a map of parameter names to values if the path matches.
// Returns false and nil if the path does not match.
func (pm *PathMatcher) Match(path string) (bool, map[string]string) {
	matches := pm.regex.FindStringSubmatch(path)
	if matches == nil {
		return false, nil
	}

	// First match is the full string, subsequent matches are capture groups
	if len(matches) != len(pm.paramNames)+1 {
		return false, nil
	}

	params := make(map[string]string, len(pm.paramNames))
	for i, name := range pm.paramNames {
		params[name] = matches[i+1]
	}

	return true, params
}

// Template returns the original path template.
func (pm *PathMatcher) Template() string {
	return pm.template
}

// ParamNames returns the list of parameter names in order of appearance.
func (pm *PathMatcher) ParamNames() []string {
	return pm.paramNames
}

// PathMatcherSet manages a collection of path matchers and finds the best match
// for a given request path according to OpenAPI specification precedence rules.
type PathMatcherSet struct {
	// matchers is the list of matchers in the order of comparePathMatchers
	matchers []*PathMatcher

	// bySlashes holds the same matchers by how many slashes a path they match
	// has: a parameter holds none. A RequestMatcher asks for one request once for
	// each base path that fits it, and what each leaves has another number of
	// slashes, so a template is tried once however many base paths there are.
	bySlashes map[int][]*PathMatcher

	// subtrees holds those of bySlashes that end in "/", and deepest is the most
	// slashes one of them has.
	subtrees map[int][]*PathMatcher
	deepest  int

	// mixed is whether a template has a mixed segment, or an empty one, which a
	// router that takes an empty value for a parameter reads in another way.
	mixed bool

	// byTemplate holds each matcher by its template.
	byTemplate map[string]*PathMatcher
}

// NewPathMatcherSet creates a new PathMatcherSet from a list of path templates.
// The matchers are sorted so that more specific paths match first.
func NewPathMatcherSet(templates []string) (*PathMatcherSet, error) {
	matchers := make([]*PathMatcher, 0, len(templates))

	for _, template := range templates {
		matcher, err := NewPathMatcher(template)
		if err != nil {
			return nil, err
		}
		matchers = append(matchers, matcher)
	}

	slices.SortFunc(matchers, comparePathMatchers)

	bySlashes := make(map[int][]*PathMatcher)
	subtrees, deepest, mixed := make(map[int][]*PathMatcher), 0, false
	byTemplate := make(map[string]*PathMatcher, len(matchers))
	for _, matcher := range matchers {
		slashes := strings.Count(matcher.template, "/")
		for _, name := range matcher.paramNames {
			slashes -= strings.Count(name, "/")
		}
		bySlashes[slashes] = append(bySlashes[slashes], matcher)
		matcher.mixed = slices.ContainsFunc(matcher.segments, func(s pathSegment) bool {
			return s.params > 0 && s.text != "{}"
		})
		mixed = mixed || matcher.mixed || strings.Contains(matcher.template, "//")
		byTemplate[matcher.template] = matcher
		if strings.HasSuffix(matcher.template, "/") {
			subtrees[slashes] = append(subtrees[slashes], matcher)
			deepest = max(deepest, slashes)
		}
	}
	return &PathMatcherSet{matchers: matchers, bySlashes: bySlashes, subtrees: subtrees, deepest: deepest, mixed: mixed, byTemplate: byTemplate}, nil
}

// Match finds the best matching path template for the given request path.
// Returns the matched template, extracted parameters, and whether a match was found.
//
// A path without parameters comes before every other. Otherwise the first segment
// in which two templates differ decides, and literal text there comes before a
// parameter: "/books/{id}" takes "/books/settings" from "/{entity}/settings".
func (pms *PathMatcherSet) Match(path string) (template string, params map[string]string, found bool) {
	for _, matcher := range pms.bySlashes[strings.Count(path, "/")] {
		if matched, params := matcher.Match(path); matched {
			return matcher.template, params, true
		}
	}
	return "", nil, false
}

// firstServed returns the first matcher that fits a path and whose template a
// router serves, or nil. A router goes past a template that does not define the
// method.
func firstServed(matchers []*PathMatcher, path string, serves func(template string) bool) *PathMatcher {
	for _, matcher := range matchers {
		if matcher.regex.MatchString(path) && serves(matcher.template) {
			return matcher
		}
	}
	return nil
}

// below returns the longest template ending in "/" that a path lies below, of
// those a router serves, or "". Each start of the path has another number of
// slashes, so a template is tried once for each base path the path is under.
func (pms *PathMatcherSet) below(path string, serves func(template string) bool) string {
	longest := ""
	for i, slashes := 0, 0; i < len(path) && slashes < pms.deepest; i++ {
		if path[i] != '/' {
			continue
		}
		slashes++
		if matcher := firstServed(pms.subtrees[slashes], path[:i+1], serves); matcher != nil {
			longest = matcher.template
		}
	}
	return longest
}

// Templates returns all path templates in the set.
func (pms *PathMatcherSet) Templates() []string {
	templates := make([]string, len(pms.matchers))
	for i, m := range pms.matchers {
		templates[i] = m.template
	}
	return templates
}

// fitsInTree reports whether a router that searches a tree, such as chi, takes a
// path for a template, and adds the values it reads to values when that is not
// nil. There a parameter ends at the first byte equal to the one written after
// it, so "{name}.json" does not fit "a.b.json", and a parameter with text behind
// it may be empty. One written right before another ends where the path has a
// "{" and is empty where it has none.
func fitsInTree(template, path string, values *[]string) bool {
	for template != "" {
		if template[0] != '{' {
			if path == "" || path[0] != template[0] {
				return false
			}
			template, path = template[1:], path[1:]
			continue
		}
		_, template, _ = strings.Cut(template, "}")
		if path == "" {
			return false
		}
		end := strings.IndexByte(path, '/')
		if end < 0 {
			end = len(path)
		}
		if tail := afterParameter(template); tail != '/' {
			// Without that byte the parameter is empty: the path then fits
			// only where another parameter follows.
			end = max(strings.IndexByte(path[:end], tail), 0)
		}
		if values != nil {
			*values = append(*values, path[:end])
		}
		path = path[end:]
	}
	return path == ""
}

// afterParameter returns the byte a parameter ends at, given the template behind
// it: a "/" also where nothing is.
func afterParameter(rest string) byte {
	if rest == "" {
		return '/'
	}
	return rest[0]
}

// routeText is a route as a router is given it: a base path, which is literal
// text whatever it holds, and a template.
type routeText struct {
	base, template string
}

// next returns whether a parameter begins the route, and the route behind that
// parameter or behind its first byte.
func (r routeText) next() (parameter bool, rest routeText) {
	if r.base != "" {
		return false, routeText{r.base[1:], r.template}
	}
	if r.template[0] != '{' {
		return false, routeText{template: r.template[1:]}
	}
	_, after, _ := strings.Cut(r.template, "}")
	return true, routeText{template: after}
}

// firstInTree reports whether such a router tries route a before b whatever
// order they were added in, given that a path fits both. It tries literal text
// before a parameter, and a parameter that is a whole segment last. Of "{x}.json"
// and "{x}-{y}" it tries first the one added first.
func firstInTree(a, b routeText) bool {
	for a != (routeText{}) && b != (routeText{}) {
		parameter, restA := a.next()
		otherParameter, restB := b.next()
		a, b = restA, restB
		// One path fits both, so two bytes of literal text are the same byte.
		if parameter != otherParameter {
			return !parameter
		}
		if parameter {
			// Only a template holds a parameter, so its text is all that is left.
			if tail := afterParameter(b.template); afterParameter(a.template) != tail {
				return tail == '/'
			}
		}
	}
	return true
}
