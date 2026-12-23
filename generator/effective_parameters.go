package generator

import (
	"fmt"
	"maps"
	"slices"

	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/internal/paramutil"
	"github.com/erraggy/oastools/parser"
)

// withEffectiveParameters returns pr over a view of its document in which each
// operation under paths lists the parameters it takes
// ([paramutil.Resolver.Effective]), so that every builder reads one list. The
// caller's document is not changed; the view shares everything it does not
// replace and is only read.
//
// A $ref that cannot be followed names a parameter the generated code will not
// have, so it is left out of the list and reported through addIssue.
func withEffectiveParameters(pr parser.ParseResult, addIssue issueAdder) parser.ParseResult {
	if doc, ok := pr.OAS3Document(); ok {
		view := *doc
		// A document built in Go may carry no version of its own, and the version
		// says which methods a path item has.
		if view.OASVersion == parser.Unknown {
			view.OASVersion = pr.OASVersion
		}
		view.Paths = effectivePaths(doc.Paths, view.OASVersion, paramutil.NewOAS3Resolver(doc), addIssue)
		pr.Document = &view
	} else if doc, ok := pr.OAS2Document(); ok {
		view := *doc
		view.Paths = effectivePaths(doc.Paths, parser.OASVersion20, paramutil.NewOAS2Resolver(doc), addIssue)
		pr.Document = &view
	}
	return pr
}

// effectivePaths copies the operations that need merging or have a $ref to
// follow, and the path items holding them. Everything else is shared.
func effectivePaths(paths parser.Paths, version parser.OASVersion, resolver paramutil.Resolver, addIssue issueAdder) parser.Paths {
	view := maps.Clone(paths)
	for _, pattern := range maputil.SortedKeys(paths) {
		item := paths[pattern]
		if item == nil {
			continue
		}

		var replaced map[*parser.Operation]*parser.Operation
		operations := parser.GetOperations(item, version)
		for _, method := range httpMethods {
			op := operations[method]
			if op == nil || (len(item.Parameters) == 0 && !slices.ContainsFunc(op.Parameters, isParameterRef)) {
				continue
			}
			params := slices.DeleteFunc(resolver.Effective(item.Parameters, op.Parameters), func(p *parser.Parameter) bool {
				if p.Ref == "" {
					return false
				}
				why := "cannot be resolved"
				if _, reason := resolver.Classify(p); reason == paramutil.ReasonExternal {
					why = "points outside the document, which is not followed"
				}
				addIssue("paths."+pattern+"."+method,
					fmt.Sprintf("$ref %q %s: the parameter is left out of the generated code", p.Ref, why),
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
// operations that has one. These are the fields of the methods in httpMethods.
func withOperations(item *parser.PathItem, replaced map[*parser.Operation]*parser.Operation) *parser.PathItem {
	view := *item
	for _, slot := range [...]**parser.Operation{
		&view.Get, &view.Put, &view.Post, &view.Delete, &view.Options,
		&view.Head, &view.Patch, &view.Trace, &view.Query,
	} {
		if r, ok := replaced[*slot]; ok {
			*slot = r
		}
	}
	return &view
}
