// This file implements detection and fixing of duplicate operationId values.
// The OpenAPI specification requires operationId to be unique across all operations.
// This fixer detects duplicates and renames them using configurable templates.

package fixer

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/httputil"
	"github.com/erraggy/oastools/internal/stringutil"
	"github.com/erraggy/oastools/parser"
)

// operationLocation tracks where an operationId was first seen
type operationLocation struct {
	path   string
	method string
}

// occurrences remembers the path items and operations the pass has met. A
// document built in Go can hold one of either at several places, and a rename
// written into it there would give every one of those places the new name: the
// fix would be listed and the duplicate would still be there. So a place whose
// operation is also an earlier place's gets one of its own, under the name the
// operation had when the pass first met it, and is renamed from that name as a
// separate operation would be, so the document ends with the names a copy of it
// that gives each place its own operation ends with. The exception is a path
// item that a callback holds and any other place holds too: the pass reads it
// once, so its operations keep one name for all of them, where in such a copy
// each place has its own. That holds for every run, since the copy a run
// writes to is shaped as the document is.
// No parsed document holds one at two places.
type occurrences struct {
	items map[*parser.PathItem]bool
	// operations holds, for each operation met, the operationId it had then.
	operations map[*parser.Operation]string
}

func newOccurrences() *occurrences {
	return &occurrences{items: make(map[*parser.PathItem]bool), operations: make(map[*parser.Operation]string)}
}

// meet records a path item and reports whether an earlier place holds it too.
func (o *occurrences) meet(item *parser.PathItem) bool {
	met := o.items[item]
	o.items[item] = true
	return met
}

// ownPathItem returns a path item that only one place holds, in place of one
// an earlier place holds too. Its operations and everything else below it are
// those of the original.
func ownPathItem(item *parser.PathItem) *parser.PathItem {
	own := *item
	return &own
}

// ownOperation puts an operation of its own at one method of a path item, in
// place of op, which an earlier place holds too, and returns it. Everything
// below it is what op holds. The method is a key parser.GetOperations
// returned, which names a custom method only where no fixed field has the
// name. The list of custom methods is made anew for one, since another path
// item can hold the same list.
func ownOperation(item *parser.PathItem, method string, op *parser.Operation) *parser.Operation {
	own := *op
	switch method {
	case httputil.MethodGet:
		item.Get = &own
	case httputil.MethodPut:
		item.Put = &own
	case httputil.MethodPost:
		item.Post = &own
	case httputil.MethodDelete:
		item.Delete = &own
	case httputil.MethodOptions:
		item.Options = &own
	case httputil.MethodHead:
		item.Head = &own
	case httputil.MethodPatch:
		item.Patch = &own
	case httputil.MethodTrace:
		item.Trace = &own
	case httputil.MethodQuery:
		item.Query = &own
	default:
		item.AdditionalOperations = maps.Clone(item.AdditionalOperations)
		item.AdditionalOperations[method] = &own
	}
	return &own
}

// fixDuplicateOperationIdsOAS2 fixes duplicate operationIds in an OAS 2.0 document.
func (f *Fixer) fixDuplicateOperationIdsOAS2(doc *parser.OAS2Document, result *FixResult) {
	if doc == nil {
		return
	}
	f.fixDuplicateOperationIds(pathItemsOAS2(doc), result)
}

// fixDuplicateOperationIdsOAS3 fixes duplicate operationIds in an OAS 3.x document.
// The specification wants an operationId to be unique among all operations
// described in the API, so the operations of webhooks, components.pathItems and
// callbacks share one set of names with those of paths.
func (f *Fixer) fixDuplicateOperationIdsOAS3(doc *parser.OAS3Document, result *FixResult) {
	if doc == nil {
		return
	}
	f.fixDuplicateOperationIds(pathItemsOAS3(doc), result)
}

// fixDuplicateOperationIds renames each operation whose operationId an earlier
// one of the walk has.
func (f *Fixer) fixDuplicateOperationIds(walk pathItemWalk, result *FixResult) {
	// Every operationId is collected first, so that no new name is one a later
	// operation has.
	assigned := make(map[string]bool)
	walk.each(func(place pathItemPlace) bool {
		for _, op := range parser.GetOperations(place.item, walk.version) {
			if op != nil && op.OperationID != "" {
				assigned[op.OperationID] = true
			}
		}
		return true
	})

	names := f.newOperationIdNamer(assigned)
	seen := make(map[string]operationLocation)
	met := newOccurrences()

	walk.each(func(place pathItemPlace) bool {
		pathItem := place.item
		// Never one of a callback, which the walk visits at one place only.
		shared := met.meet(pathItem)

		operations := parser.GetOperations(pathItem, walk.version)
		for _, method := range getSortedMethods(operations) {
			op := operations[method]
			if op == nil || op.OperationID == "" {
				continue
			}

			if first, again := met.operations[op]; again {
				if shared {
					pathItem, shared = ownPathItem(pathItem), false
					place.holder[place.name] = pathItem
				}
				op = ownOperation(pathItem, method, op)
				op.OperationID = first
				// A path item a later place holds too now holds this one.
				met.operations[op] = first
			} else {
				met.operations[op] = op.OperationID
			}

			at := operationLocation{path: place.name, method: method}
			if first, exists := seen[op.OperationID]; exists {
				fixPath := docpath.OperationAt(place.route(), pathItem.AdditionalOperations, method, op).Field("operationId")
				if !f.renameDuplicate(op, names, at, first, fixPath, result) {
					return false
				}
			} else {
				// First occurrence - record it
				seen[op.OperationID] = at
			}
		}
		return true
	})
}

// renameDuplicate gives the operation at a location a name of its own, since the
// one at first has its operationId, and records the fix at fixPath. It reports
// whether the run may go on: the new name is as long as the template makes it,
// and one more than MaxOutputBytes allows is not kept.
func (f *Fixer) renameDuplicate(op *parser.Operation, names *operationIdNamer, at, first operationLocation, fixPath docpath.Route, result *FixResult) bool {
	opId := op.OperationID
	// The tags are asked for before a name joins them: an operation can list
	// one long tag any number of times, and every other value a template takes
	// is written once in the document.
	if names.joinsTags && !result.output.fits(FixTypeDuplicateOperationId, joinedSize(op.Tags, names.config.TagSeparator)) {
		return false
	}
	newName := names.next(OperationContext{
		OperationId: opId,
		Method:      strings.ToLower(at.method), // Normalize to lowercase
		Path:        at.path,
		Tags:        op.Tags,
	})
	if !result.output.add(FixTypeDuplicateOperationId, int64(len(newName))+stringBytes) {
		return false
	}

	op.OperationID = newName

	f.addFix(result, func() Fix {
		return Fix{
			Type: FixTypeDuplicateOperationId,
			Path: fixPath.String(),
			Description: fmt.Sprintf(
				"renamed duplicate operationId %q to %q (first occurrence at %s %s)",
				quotedName(opId), quotedName(newName),
				quotedName(strings.ToUpper(first.method)), stringutil.QuotedPath(first.path),
			),
			Before: opId,
			After:  newName,
		}
	})
	return true
}

// operationIdNamer finds new names for operations that share an operationId.
type operationIdNamer struct {
	config OperationIdNamingConfig
	// assigned holds every operationId of the document and every name given.
	assigned map[string]bool
	// nextNumber holds, for the fixed text of a name whose first form was taken,
	// the first number not tried yet.
	nextNumber map[string]int
	// joinsTags is whether the template has {tags}, with a modifier or not.
	joinsTags bool
}

func (f *Fixer) newOperationIdNamer(assigned map[string]bool) *operationIdNamer {
	return &operationIdNamer{
		config:     f.OperationIdNamingConfig,
		assigned:   assigned,
		nextNumber: make(map[string]int),
		joinsTags:  templateJoinsTags(f.OperationIdNamingConfig.Template),
	}
}

// templateJoinsTags reports whether a template has the {tags} placeholder.
func templateJoinsTags(template string) bool {
	for _, at := range placeholderRegex.FindAllStringSubmatchIndex(template, -1) {
		if template[at[2]:at[3]] == "tags" {
			return true
		}
	}
	return false
}

// joinedSize is the length of tags joined as {tags} joins them, before any
// modifier.
func joinedSize(tags []string, separator string) int64 {
	if len(tags) == 0 {
		return 0
	}
	size := int64(len(tags)-1) * int64(len(cmp.Or(separator, "_")))
	for _, tag := range tags {
		size += int64(len(tag))
	}
	return size
}

// next returns a name for the operation that no other has, made from the
// template, and assigns it. The number starts at 2, since the original is the
// first, and a template with no number of its own, {n} or one with a modifier
// such as {n:upper}, has it appended from 3 on.
//
// The search goes on from where the last one with the same fixed text ended,
// since n operations sharing one operationId would otherwise cost n*n/2 attempts.
// That skips no free name, because none here becomes free again: an operation is
// renamed only when an earlier one keeps the same operationId, so nothing is ever
// taken out of assigned. The search ends because every number gives another name
// and only so many are taken.
func (r *operationIdNamer) next(ctx OperationContext) string {
	parts := operationIdTemplateParts(ctx, r.config)
	name := r.candidate(parts, 2)
	if r.assigned[name] {
		key := templatePartsKey(parts)
		n := max(3, r.nextNumber[key])
		for ; r.assigned[name]; n++ {
			name = r.candidate(parts, n)
		}
		r.nextNumber[key] = n
	}
	r.assigned[name] = true
	return name
}

// candidate is the name with the number n.
func (r *operationIdNamer) candidate(parts []string, n int) string {
	number := strconv.Itoa(n)
	name := strings.Join(parts, number)
	if n > 2 && len(parts) == 1 {
		name += number
	}
	return name
}

// templatePartsKey is a text that no other parts of the same template give: the
// lengths tell apart parts that read the same once joined.
func templatePartsKey(parts []string) string {
	key := strings.Join(parts, "")
	for _, part := range parts {
		key += "," + strconv.Itoa(len(part))
	}
	return key
}

// getSortedMethods returns the methods from an operations map in a deterministic order.
// Standard HTTP methods come first in a fixed order, followed by any custom methods sorted alphabetically.
func getSortedMethods(operations map[string]*parser.Operation) []string {
	// Standard method order for consistency
	// Note: "query" is an OAS 3.2+ method
	standardOrder := []string{"get", "put", "post", "delete", "options", "head", "patch", "trace", "query"}

	var methods []string
	seen := make(map[string]bool)

	// Add standard methods in order (if they exist)
	for _, method := range standardOrder {
		if op, exists := operations[method]; exists && op != nil {
			methods = append(methods, method)
			seen[method] = true
		}
	}

	// Collect any additional/custom methods
	var customMethods []string
	for method, op := range operations {
		if op != nil && !seen[method] {
			customMethods = append(customMethods, method)
		}
	}

	// Sort custom methods alphabetically
	slices.Sort(customMethods)
	methods = append(methods, customMethods...)

	return methods
}
