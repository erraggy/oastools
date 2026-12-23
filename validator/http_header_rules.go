// http_header_rules.go holds the rules about a header's name that every OAS 3.x
// version states: which names SHALL be ignored, and that two spellings of a name
// are one header. HTTP's own case rules apply whatever the version, but the
// "SHALL be ignored" sentences are in the 3.x text only, so these rules are
// gated to it.

package validator

import (
	"fmt"

	"github.com/erraggy/oastools/internal/httputil"
	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/parser"
)

// headerIgnoreRulesApply reports whether the "SHALL be ignored" sentences are in
// force. They appear in every 3.x version and not in 2.0. An unrecognized version
// counts as in scope, matching oas3TraversalApplies.
func headerIgnoreRulesApply(version parser.OASVersion) bool {
	return !version.IsValid() || version >= parser.OASVersion300
}

// isIgnoredHeaderParam reports whether param is a header parameter that SHALL be
// ignored.
func (v *Validator) isIgnoredHeaderParam(param *parser.Parameter) bool {
	return param.In == parser.ParamInHeader && headerIgnoreRulesApply(v.oasVersion) && httputil.IsIgnoredHeaderParam(param.Name)
}

// isIgnoredHeaderField reports whether an entry of this name in a Response
// Object's or an Encoding Object's headers map SHALL be ignored.
func (v *Validator) isIgnoredHeaderField(name string) bool {
	return headerIgnoreRulesApply(v.oasVersion) && httputil.IsIgnoredHeaderField(name)
}

// reportIgnoredHeaderParam warns that a header parameter named Accept,
// Content-Type or Authorization is ignored. The Parameter Object says "the
// parameter definition SHALL be ignored", so nothing is wrong with the document,
// but whatever the author meant by it has no effect.
func (v *Validator) reportIgnoredHeaderParam(name, path string, result *ValidationResult) {
	if !headerIgnoreRulesApply(v.oasVersion) || !httputil.IsIgnoredHeaderParam(name) {
		return
	}
	v.addWarning(result, path,
		fmt.Sprintf("Header parameter %q SHALL be ignored: the specification ignores a header parameter named Accept, Content-Type or Authorization (compared ignoring case)", name),
		withSpecRef(v.specRef("#parameter-object")),
		withField("name"),
		withValue(name),
	)
}

// validateHeaderMapNames applies the rules about the names of a Response Object's
// or an Encoding Object's headers map: a Content-Type header SHALL be ignored,
// and two keys that differ only in case name one header. specRef is the object
// that owns the map.
func (v *Validator) validateHeaderMapNames(headers map[string]*parser.Header, path, specRef string, result *ValidationResult) {
	if !headerIgnoreRulesApply(v.oasVersion) {
		return
	}
	var first map[string]string
	var keys []string
	if len(headers) > 1 {
		keys = maputil.SortedKeys(headers)
		first = make(map[string]string, len(keys))
	} else {
		for name := range headers {
			keys = append(keys, name)
		}
	}
	for _, name := range keys {
		headerPath := path + ".headers." + name
		if httputil.IsIgnoredHeaderField(name) {
			v.addWarning(result, headerPath,
				fmt.Sprintf("Header %q SHALL be ignored: the specification ignores a Content-Type header here (compared ignoring case)", name),
				withSpecRef(specRef),
				withField("headers"),
				withValue(name),
			)
		}
		if first == nil {
			continue
		}
		key := httputil.HeaderKey(name)
		if earlier, dup := first[key]; dup {
			v.addWarning(result, headerPath,
				fmt.Sprintf("Header %q is the same header as %q: header names are case-insensitive, so one definition replaces the other", name, earlier),
				withSpecRef(specRef),
				withField("headers"),
				withValue(name),
			)
			continue
		}
		first[key] = name
	}
}
