package generator

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/internal/paramutil"
	"github.com/erraggy/oastools/internal/stringutil"
	"github.com/erraggy/oastools/parser"
)

// rejectDuplicateParameters refuses a document whose parameter list holds the
// same parameter twice. Each would become a field of one name, so the generated
// code would not compile, and the specification forbids it ("MUST NOT include
// duplicated parameters"). A parameter is unique by name and location, with a
// header's name compared as HTTP compares it ([paramutil.Identity]). Each list
// stands alone: a path item parameter and an operation one of the same identity
// are an override, and so are one beside a path item $ref and one in behind, the
// lists of the path items it leads to.
func rejectDuplicateParameters(pr *parser.ParseResult, behind map[string][]pathItemParameters) error {
	var (
		paths    map[string]*parser.PathItem
		resolver paramutil.Resolver
		version  parser.OASVersion
	)
	if doc, ok := pr.OAS3Document(); ok {
		paths, resolver, version = doc.Paths, paramutil.NewOAS3Resolver(doc), doc.OASVersion
	} else if doc, ok := pr.OAS2Document(); ok {
		paths, resolver, version = doc.Paths, paramutil.NewOAS2Resolver(doc), parser.OASVersion20
	} else {
		return nil
	}

	var found []string
	check := func(params []*parser.Parameter, path string) {
		var seen map[string]int
		for i, param := range params {
			resolved, ok := resolver.Resolve(param)
			if !ok || resolved == nil || resolved.Name == "" || resolved.In == "" {
				continue
			}
			id := paramutil.Identity(resolved.Name, resolved.In)
			if first, dup := seen[id]; dup {
				found = append(found, fmt.Sprintf("duplicate parameter %q in %s at %s.parameters[%d] (first at parameters[%d])",
					stringutil.Quoted(resolved.Name), resolved.In, stringutil.QuotedPath(path), i, first))
				continue
			}
			if seen == nil {
				seen = make(map[string]int, len(params))
			}
			seen[id] = i
		}
	}

	for _, pattern := range maputil.SortedKeys(paths) {
		item := paths[pattern]
		if item == nil {
			continue
		}
		prefix := "paths." + pattern
		check(item.Parameters, prefix)
		for _, target := range behind[pattern] {
			check(target.list, target.location)
		}
		for method, op := range parser.GetOperations(item, version) {
			if op != nil {
				check(op.Parameters, prefix+"."+parser.OperationPathSegment(item, method, op))
			}
		}
	}
	if len(found) == 0 {
		return nil
	}

	sort.Strings(found)
	// Several paths may lead to one path item.
	found = slices.Compact(found)
	const shown = 5
	more := ""
	if len(found) > shown {
		more = " (and " + strconv.Itoa(len(found)-shown) + " more)"
		found = found[:shown]
	}
	return fmt.Errorf("generator: a parameter may appear once in a list, and a header name is compared ignoring case: %s%s",
		strings.Join(found, "; "), more)
}
