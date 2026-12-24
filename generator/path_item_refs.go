package generator

import (
	"cmp"
	"fmt"
	"maps"

	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/parser"
)

// maxPathItemRefs is how many path items are followed from one path. Without a
// limit, following every path of a long chain costs the square of its length.
const maxPathItemRefs = 10

// withPathItemRefs returns pr over a view of its document in which a path item
// under paths that has a $ref holds the operations and parameters of the path
// item it names. The caller's document is not changed; the view shares everything
// it does not replace and is only read.
//
// A $ref that cannot be followed is reported through addIssue, since the
// operations behind it get no code.
func withPathItemRefs(pr parser.ParseResult, addIssue issueAdder) parser.ParseResult {
	if doc, ok := pr.OAS3Document(); ok {
		view := *doc
		// A document built in Go may leave its version to the parse result.
		view.OASVersion = oas3Version(cmp.Or(doc.OASVersion, pr.OASVersion))
		var components map[string]*parser.PathItem
		if doc.Components != nil {
			components = doc.Components.PathItems
		}
		view.Paths = followPathItemRefs(doc.Paths, components, view.OASVersion, addIssue)
		pr.Document = &view
	} else if doc, ok := pr.OAS2Document(); ok {
		view := *doc
		view.Paths = followPathItemRefs(doc.Paths, nil, parser.OASVersion20, addIssue)
		pr.Document = &view
	}
	return pr
}

// followPathItemRefs copies the path items that have a $ref. Everything else is
// shared.
func followPathItemRefs(paths parser.Paths, components map[string]*parser.PathItem, version parser.OASVersion, addIssue issueAdder) parser.Paths {
	refs := false
	for _, item := range paths {
		refs = refs || item != nil && item.Ref != ""
	}
	if !refs {
		return paths
	}

	// named holds the location of the operation that has each operationId to
	// itself. Those written under paths come before those a $ref reaches.
	named := make(map[*parser.Operation]string)
	for o := range documentOperations(paths, version).supported() {
		if named[o.op] == "" {
			named[o.op] = o.location()
		}
	}

	view := maps.Clone(paths)
	for _, pattern := range maputil.SortedKeys(paths) {
		if item := paths[pattern]; item != nil && item.Ref != "" {
			view[pattern] = followPathItemRef(item, "paths."+pattern, paths, components, version, named, addIssue)
		}
	}
	return view
}

// followPathItemRef returns item with the operations and parameters of the path
// items its $ref leads to. The specification leaves a field undefined that is
// written both beside the $ref and in the path item it names: the one beside the
// $ref is used, and the other reported.
func followPathItemRef(item *parser.PathItem, location string, paths parser.Paths, components map[string]*parser.PathItem,
	version parser.OASVersion, named map[*parser.Operation]string, addIssue issueAdder) *parser.PathItem {
	view := *item
	followed := map[*parser.PathItem]bool{item: true}
	for ref := item.Ref; ref != ""; {
		target, why := namedPathItem(ref, paths, components)
		if target != nil && followed[target] {
			// The operations of the items in between have been taken.
			addIssue(location, fmt.Sprintf("path item $ref %q leads back to a path item already followed: there is nothing more behind it", ref), SeverityInfo)
			break
		}
		if target != nil && len(followed) > maxPathItemRefs {
			why = fmt.Sprintf("is more than %d path items away", maxPathItemRefs)
		}
		if why != "" {
			addIssue(location, fmt.Sprintf("path item $ref %q %s: no code is generated for the operations behind it", ref, why), SeverityWarning)
			break
		}
		followed[target] = true

		twice := func(field string) {
			addIssue(location, fmt.Sprintf("%s is written both beside a path item $ref and in the path item %q names: the one beside the $ref is used", field, ref), SeverityWarning)
		}
		operations := parser.GetOperations(target, version)
		for i, slot := range operationSlots(&view) {
			op := operations[httpMethods[i]]
			switch {
			case op == nil:
				continue
			case *slot != nil:
				twice(httpMethods[i])
				continue
			}
			at := location + "." + httpMethods[i]
			if first := named[op]; first == "" {
				named[op] = at
			} else if op.OperationID != "" {
				// One path item reached twice: two methods cannot have one name.
				addIssue(at, fmt.Sprintf("operationId %q names the method of %s: this one is named after its path", op.OperationID, first), SeverityInfo)
				unnamed := *op
				unnamed.OperationID = ""
				op = &unnamed
			}
			*slot = op
		}
		if len(target.Parameters) > 0 {
			if view.Parameters == nil {
				view.Parameters = target.Parameters
			} else {
				twice("parameters")
			}
		}
		if version >= parser.OASVersion320 {
			custom := maps.Clone(target.AdditionalOperations)
			for _, method := range maputil.SortedKeys(view.AdditionalOperations) {
				if custom[method] != nil {
					twice("additionalOperations." + method)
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

// namedPathItem returns the path item a $ref names, or why there is none.
func namedPathItem(ref string, paths parser.Paths, components map[string]*parser.PathItem) (item *parser.PathItem, why string) {
	if _, local := pathutil.CutRefPrefix(ref, "#"); !local {
		return nil, "points outside the document, which is not followed"
	}
	_, item, _ = pathutil.LookupComponent(components, ref, pathutil.RefPrefixPathItems)
	if item == nil {
		_, item, _ = pathutil.LookupComponent(paths, ref, "#/paths/")
	}
	if item == nil {
		return nil, "names no path item under paths or components.pathItems"
	}
	return item, ""
}
