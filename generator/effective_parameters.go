package generator

import (
	"fmt"
	"maps"
	"slices"

	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/internal/paramutil"
	"github.com/erraggy/oastools/internal/stringutil"
	"github.com/erraggy/oastools/parser"
)

// withEffectiveParameters returns pr over a view of its document in which each
// operation under paths lists the parameters it takes
// ([paramutil.Resolver.Effective]), so that every builder reads one list. behind
// holds the lists of the path items a path's $ref leads to: its path item takes
// their parameters too, with the nearest list overriding the others. The caller's
// document is not changed; the view shares everything it does not replace and is
// only read.
//
// A $ref that cannot be followed names a parameter the generated code will not
// have, so it is left out of the list and reported through addIssue.
func withEffectiveParameters(pr parser.ParseResult, behind map[string][]pathItemParameters, addIssue issueAdder) parser.ParseResult {
	if doc, ok := pr.OAS3Document(); ok {
		view := *doc
		view.Paths = effectivePaths(doc.Paths, view.OASVersion, paramutil.NewOAS3Resolver(doc), behind, addIssue)
		pr.Document = &view
	} else if doc, ok := pr.OAS2Document(); ok {
		view := *doc
		view.Paths = effectivePaths(doc.Paths, parser.OASVersion20, paramutil.NewOAS2Resolver(doc), behind, addIssue)
		pr.Document = &view
	}
	return pr
}

// effectivePaths copies the operations that need merging or have a $ref to
// follow, and the path items holding them. Everything else is shared.
func effectivePaths(paths parser.Paths, version parser.OASVersion, resolver paramutil.Resolver,
	behind map[string][]pathItemParameters, addIssue issueAdder) parser.Paths {
	view := maps.Clone(paths)
	for _, pattern := range maputil.SortedKeys(paths) {
		item := paths[pattern]
		if item == nil {
			continue
		}

		pathLevel := item.Parameters
		for _, target := range behind[pattern] {
			pathLevel = resolver.Effective(target.list, pathLevel)
		}

		var replaced map[*parser.Operation]*parser.Operation
		operations := parser.GetOperations(item, version)
		for _, method := range httpMethods {
			op := operations[method]
			if op == nil || (len(pathLevel) == 0 && !slices.ContainsFunc(op.Parameters, isParameterRef)) {
				continue
			}
			params := slices.DeleteFunc(resolver.Effective(pathLevel, op.Parameters), func(p *parser.Parameter) bool {
				if p.Ref == "" {
					return false
				}
				why := "cannot be resolved"
				if _, reason := resolver.Classify(p); reason == paramutil.ReasonExternal {
					why = "points outside the document, which is not followed"
				}
				addIssue("paths."+pattern+"."+method,
					fmt.Sprintf("$ref %q %s: the parameter is left out of the generated code", stringutil.QuotedPath(p.Ref), why),
					SeverityWarning)
				return true
			})
			effective := *op
			effective.Parameters = params
			if replaced == nil {
				replaced = make(map[*parser.Operation]*parser.Operation, len(operations))
			}
			replaced[op] = &effective
		}
		if replaced != nil {
			view[pattern] = withOperations(item, replaced)
		}
	}
	return view
}

func isParameterRef(p *parser.Parameter) bool {
	return p != nil && p.Ref != ""
}

// withOperations returns a copy of item holding the replacement of each of its
// operations that has one.
func withOperations(item *parser.PathItem, replaced map[*parser.Operation]*parser.Operation) *parser.PathItem {
	view := *item
	for _, slot := range operationSlots(&view) {
		if r, ok := replaced[*slot]; ok {
			*slot = r
		}
	}
	return &view
}

// operationSlots returns the field of item that holds the operation of each
// method in httpMethods, in the same order.
func operationSlots(item *parser.PathItem) [9]**parser.Operation {
	return [...]**parser.Operation{
		&item.Get, &item.Put, &item.Post, &item.Delete, &item.Options,
		&item.Head, &item.Patch, &item.Trace, &item.Query,
	}
}
