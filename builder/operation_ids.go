package builder

import (
	"github.com/erraggy/oastools/internal/httputil"
	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/internal/operationid"
	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/parser"
)

// duplicateOperationIDErrors returns an error for each operation whose
// operationId an earlier operation of the document already uses. Paths come
// before webhooks, each in sorted order with its methods sorted, so the
// operation an error names as first does not depend on the order of the calls
// that built the document. Those under components.pathItems come last, as in the
// validator, and a copy of an operation in a resolved document is not counted
// again. Operations in callbacks are not counted.
func (b *Builder) duplicateOperationIDErrors() []*BuilderError {
	if !b.repeatsAnOperationID() {
		return nil
	}
	var errs []*BuilderError
	var seen operationid.Seen[operationLocation]
	for _, items := range []struct {
		byName    map[string]*parser.PathItem
		refTo     func(name string) string
		component ComponentType
	}{
		{b.paths, pathutil.PathRef, ComponentOperation},
		{b.webhooks, pathutil.WebhookRef, ComponentWebhook},
		{b.componentPathItems(), pathutil.PathItemRef, ComponentPathItem},
	} {
		for _, name := range maputil.SortedKeys(items.byName) {
			item := items.byName[name]
			if item == nil {
				continue
			}
			ref := items.refTo(name)
			ops := parser.GetOperations(item, b.version)
			for _, key := range maputil.SortedKeys(ops) {
				op := ops[key]
				if op == nil {
					continue
				}
				at := operationLocation{
					Method:      httputil.RequestMethod(key),
					Path:        name,
					IsWebhook:   items.component == ComponentWebhook,
					isComponent: items.component == ComponentPathItem,
				}
				first, duplicate := seen.Add(operationid.Of(ref, op.ResolvedFrom, key, op.OperationID), at)
				if !duplicate {
					continue
				}
				err := NewDuplicateOperationIDError(op.OperationID, at.Method, name, &first)
				err.Component = items.component
				errs = append(errs, err)
			}
		}
	}
	return errs
}

// componentPathItems returns the component path items of the document the
// builder was given, if any. The builder adds none of its own.
func (b *Builder) componentPathItems() map[string]*parser.PathItem {
	if b.source3 == nil || b.source3.Components == nil {
		return nil
	}
	return b.source3.Components.PathItems
}

// repeatsAnOperationID reports whether two operations of the document may
// share an operationId, which says whether the sorted pass is needed. It reads
// every operation field of a Path Item whatever the version, in no particular
// order and without building a map for each, so it may say yes for a document
// whose repeat is in a field the version lacks, in an additionalOperations
// entry keyed by a fixed field's name or in a copy a resolved document holds,
// and never says no for one that has a repeat.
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
