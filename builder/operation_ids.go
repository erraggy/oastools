package builder

import (
	"github.com/erraggy/oastools/internal/httputil"
	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/parser"
)

// operationSite says which collection of Path Items an operation is in.
type operationSite int

const (
	sitePath operationSite = iota
	siteWebhook
	siteComponentPathItem
)

// duplicateOperationIDErrors returns an error for each operation whose
// operationId an earlier operation of the document already uses. Paths come
// first, then webhooks, then the given document's components.pathItems (each
// entry counted once, whether or not anything references it), each in sorted
// order with its methods sorted, as the validator reads them. The operation an
// error names as first does not depend on the order of the calls that built
// the document. Callback operations are not counted.
func (b *Builder) duplicateOperationIDErrors() []*BuilderError {
	if !b.repeatsAnOperationID() {
		return nil
	}
	var errs []*BuilderError
	first := make(map[string]operationLocation)
	for _, items := range [...]struct {
		byName map[string]*parser.PathItem
		site   operationSite
	}{{b.paths, sitePath}, {b.webhooks, siteWebhook}, {b.componentPathItems(), siteComponentPathItem}} {
		for _, name := range maputil.SortedKeys(items.byName) {
			item := items.byName[name]
			if item == nil {
				continue
			}
			ops := parser.GetOperations(item, b.version)
			for _, key := range maputil.SortedKeys(ops) {
				if ops[key] == nil || ops[key].OperationID == "" {
					continue
				}
				id := ops[key].OperationID
				method := httputil.RequestMethod(key)
				if loc, used := first[id]; used {
					switch items.site {
					case sitePath:
						errs = append(errs, NewDuplicateOperationIDError(id, method, name, &loc))
					case siteWebhook:
						errs = append(errs, NewDuplicateWebhookOperationIDError(id, name, method, &loc))
					case siteComponentPathItem:
						errs = append(errs, NewDuplicateComponentPathItemOperationIDError(id, name, method, &loc))
					}
					continue
				}
				loc := operationLocation{Method: method, Path: name}
				switch items.site {
				case siteWebhook:
					loc.IsWebhook = true
				case siteComponentPathItem:
					loc.Path = componentPathItemsPrefix + name
				}
				first[id] = loc
			}
		}
	}
	return errs
}

// repeatsAnOperationID reports whether two operations of the document may
// share an operationId, which says whether the sorted pass is needed. It reads
// every operation field of a Path Item whatever the version, in no particular
// order and without building a map for each, so it may say yes for a document
// whose repeat is in a field the version lacks or in an additionalOperations
// entry keyed by a fixed field's name, and never says no for one that has a
// repeat.
func (b *Builder) repeatsAnOperationID() bool {
	var seen map[string]struct{}
	repeats := func(op *parser.Operation) bool {
		if op == nil || op.OperationID == "" {
			return false
		}
		if _, used := seen[op.OperationID]; used {
			return true
		}
		if seen == nil {
			seen = make(map[string]struct{})
		}
		seen[op.OperationID] = struct{}{}
		return false
	}
	for _, byName := range [...]map[string]*parser.PathItem{b.paths, b.webhooks, b.componentPathItems()} {
		for _, item := range byName {
			if item == nil {
				continue
			}
			for _, op := range [...]*parser.Operation{
				item.Get, item.Put, item.Post, item.Delete, item.Options,
				item.Head, item.Patch, item.Trace, item.Query,
			} {
				if repeats(op) {
					return true
				}
			}
			for _, op := range item.AdditionalOperations {
				if repeats(op) {
					return true
				}
			}
		}
	}
	return false
}

// componentPathItems returns the given document's components.pathItems, nil
// when there is none. The builder adds none of its own.
func (b *Builder) componentPathItems() map[string]*parser.PathItem {
	if b.source3 == nil || b.source3.Components == nil {
		return nil
	}
	return b.source3.Components.PathItems
}
