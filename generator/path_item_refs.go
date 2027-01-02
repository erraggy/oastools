package generator

import (
	"cmp"
	"fmt"
	"maps"

	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/internal/stringutil"
	"github.com/erraggy/oastools/parser"
)

// maxPathItemRefs is how many path items are followed from one path. Without a
// limit, following every path of a long chain costs the square of its length.
const maxPathItemRefs = 10

// behindPathItemRefs is what the $refs of path items lead to.
type behindPathItemRefs struct {
	// operations holds the operations a $ref brings to a path.
	operations map[operationKey]bool
	// parameters holds, for each path, the lists of the path items its $ref leads
	// to, the nearest first.
	parameters map[string][]pathItemParameters
}

// pathItemParameters is the parameter list written in the path item at location.
type pathItemParameters struct {
	location string
	list     []*parser.Parameter
}

// withPathItemRefs returns pr over a view of its document in which a path item
// under paths that has a $ref holds the operations and servers of the path item it
// names. The caller's document is not changed; the view shares everything it does not
// replace and is only read.
//
// What the $refs lead to is returned with the view. The parameters are left out
// of the view, since each list is checked as written before
// [withEffectiveParameters] merges them.
//
// A $ref that cannot be followed is reported through addIssue, since the
// operations behind it get no code.
func withPathItemRefs(pr parser.ParseResult, addIssue issueAdder) (parser.ParseResult, behindPathItemRefs) {
	behind := behindPathItemRefs{make(map[operationKey]bool), make(map[string][]pathItemParameters)}
	if doc, ok := pr.OAS3Document(); ok {
		view := *doc
		// A document built in Go may leave its version to the parse result.
		view.OASVersion = oas3Version(cmp.Or(doc.OASVersion, pr.OASVersion))
		var components map[string]*parser.PathItem
		if doc.Components != nil {
			components = doc.Components.PathItems
		}
		view.Paths = followPathItemRefs(doc.Paths, components, view.OASVersion, behind, addIssue)
		pr.Document = &view
	} else if doc, ok := pr.OAS2Document(); ok {
		view := *doc
		view.Paths = followPathItemRefs(doc.Paths, nil, parser.OASVersion20, behind, addIssue)
		pr.Document = &view
	}
	return pr, behind
}

// followPathItemRefs copies the path items that have a $ref, and records in
// behind what each $ref leads to. Everything else is shared.
func followPathItemRefs(paths parser.Paths, components map[string]*parser.PathItem, version parser.OASVersion,
	behind behindPathItemRefs, addIssue issueAdder) parser.Paths {
	refs := false
	for _, item := range paths {
		refs = refs || item != nil && item.Ref != ""
	}
	if !refs {
		return paths
	}

	view := maps.Clone(paths)
	for _, pattern := range maputil.SortedKeys(paths) {
		if item := paths[pattern]; item != nil && item.Ref != "" {
			view[pattern] = followPathItemRef(item, pattern, paths, components, version, behind, addIssue)
		}
	}
	return view
}

// followPathItemRef returns item with the operations and servers of the path items
// its $ref leads to, and records in behind what they hold. The specification leaves a field
// undefined that is written both beside the $ref and in the path item it names,
// so one is reported: the operation or servers beside the $ref are used, and the parameter
// lists are left for [withEffectiveParameters] to merge.
func followPathItemRef(item *parser.PathItem, pattern string, paths parser.Paths, components map[string]*parser.PathItem,
	version parser.OASVersion, behind behindPathItemRefs, addIssue issueAdder) *parser.PathItem {
	location := "paths." + pattern
	view := *item
	followed := map[*parser.PathItem]bool{item: true}
	for ref := item.Ref; ref != ""; {
		target, targetLocation, why := namedPathItem(ref, paths, components)
		if target != nil && followed[target] {
			// The operations of the items in between have been taken.
			addIssue(location, fmt.Sprintf("path item $ref %q leads back to a path item already followed: there is nothing more behind it", stringutil.QuotedPath(ref)), SeverityInfo)
			break
		}
		if target != nil && len(followed) > maxPathItemRefs {
			why = fmt.Sprintf("is more than %d path items away", maxPathItemRefs)
		}
		if why != "" {
			addIssue(location, fmt.Sprintf("path item $ref %q %s: no code is generated for the operations behind it", stringutil.QuotedPath(ref), why), SeverityWarning)
			break
		}
		followed[target] = true

		const besideUsed = "the one beside the $ref is used"
		twice := func(field, outcome string) {
			addIssue(location, fmt.Sprintf("%s is written both beside a path item $ref and in the path item %q names: %s", stringutil.Quoted(field), stringutil.QuotedPath(ref), outcome), SeverityWarning)
		}
		operations := parser.GetOperations(target, version)
		for i, slot := range operationSlots(&view) {
			op := operations[httpMethods[i]]
			switch {
			case op == nil:
				continue
			case *slot != nil:
				twice(httpMethods[i], besideUsed)
				continue
			}
			*slot = op
			behind.operations[operationKey{pattern, httpMethods[i]}] = true
		}
		if len(target.Servers) > 0 {
			if len(view.Servers) > 0 {
				twice("servers", besideUsed)
			} else {
				view.Servers = target.Servers
			}
		}
		if len(target.Parameters) > 0 {
			if view.Parameters != nil || len(behind.parameters[pattern]) > 0 {
				outcome := "the lists are merged, and " + besideUsed + " for a parameter in both"
				if version == parser.OASVersion20 {
					outcome += ", and for the body if both have one"
				}
				twice("parameters", outcome)
			}
			behind.parameters[pattern] = append(behind.parameters[pattern], pathItemParameters{targetLocation, target.Parameters})
		}
		if version >= parser.OASVersion320 {
			custom := maps.Clone(target.AdditionalOperations)
			for _, method := range maputil.SortedKeys(view.AdditionalOperations) {
				if custom[method] != nil {
					twice("additionalOperations."+method, besideUsed)
				}
				if custom == nil {
					custom = make(map[string]*parser.Operation)
				}
				custom[method] = view.AdditionalOperations[method]
			}
			view.AdditionalOperations = custom
		}
		ref = target.Ref
	}
	return &view
}

// namedPathItem returns the path item a $ref names and where it is written, or
// why there is none.
func namedPathItem(ref string, paths parser.Paths, components map[string]*parser.PathItem) (item *parser.PathItem, location, why string) {
	if _, local := pathutil.CutRefPrefix(ref, "#"); !local {
		return nil, "", "points outside the document, which is not followed"
	}
	if name, item, _ := pathutil.LookupComponent(components, ref, pathutil.RefPrefixPathItems); item != nil {
		return item, "components.pathItems." + name, ""
	}
	if name, item, _ := pathutil.LookupComponent(paths, ref, "#/paths/"); item != nil {
		return item, "paths." + name, ""
	}
	return nil, "", "names no path item under paths or components.pathItems"
}
