// This file implements detection and fixing of duplicate operationId values.
// The OpenAPI specification requires operationId to be unique across all operations.
// This fixer detects duplicates and renames them using configurable templates.

package fixer

import (
	"cmp"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/httputil"
	"github.com/erraggy/oastools/internal/maputil"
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
// separate operation would be, so the places the pass reads end with the names
// a copy of the document that gives each place its own operation ends with. An
// operation that a place the pass does not read holds too, such as a callback,
// is still renamed there with its first place. No parsed document holds one at
// two places.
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
	if doc == nil || doc.Paths == nil {
		return
	}
	f.fixDuplicateOperationIds(doc.Paths, parser.OASVersion20, result)
}

// fixDuplicateOperationIdsOAS3 fixes duplicate operationIds in an OAS 3.x document.
// Per the OpenAPI spec, operationId must be unique across ALL operations in the document,
// including both paths and webhooks (OAS 3.1+).
func (f *Fixer) fixDuplicateOperationIdsOAS3(doc *parser.OAS3Document, result *FixResult) {
	if doc == nil {
		return
	}

	// Collect all path items (paths + webhooks) into a unified namespace
	// Per OAS spec: "The id MUST be unique among all operations described in the API"
	allPathItems := make(map[string]*parser.PathItem)
	pathTypes := make(map[string]string) // tracks whether key is from "paths" or "webhooks"

	// Add paths
	if doc.Paths != nil {
		for path, item := range doc.Paths {
			key := "paths:" + path
			allPathItems[key] = item
			pathTypes[key] = "paths"
		}
	}

	// Add webhooks (OAS 3.1+)
	if doc.OASVersion >= parser.OASVersion310 && len(doc.Webhooks) > 0 {
		for name, item := range doc.Webhooks {
			key := "webhooks:" + name
			allPathItems[key] = item
			pathTypes[key] = "webhooks"
		}
	}

	if len(allPathItems) == 0 {
		return
	}

	// A place given a path item of its own has it in the document as well. A
	// document built in Go can use one map for its paths and its webhooks, and
	// the webhooks are given a map of their own before one of the two is
	// written to.
	oneMap := reflect.ValueOf(doc.Paths).UnsafePointer() == reflect.ValueOf(doc.Webhooks).UnsafePointer()
	put := func(key string, item *parser.PathItem) {
		if oneMap {
			doc.Webhooks, oneMap = maps.Clone(doc.Webhooks), false
		}
		if name, isWebhook := strings.CutPrefix(key, "webhooks:"); isWebhook {
			doc.Webhooks[name] = item
		} else {
			doc.Paths[strings.TrimPrefix(key, "paths:")] = item
		}
	}

	// Fix duplicates across the unified namespace
	f.fixDuplicateOperationIdsUnified(allPathItems, pathTypes, put, doc.OASVersion, result)
}

// fixDuplicateOperationIds is the shared implementation for fixing duplicates in paths (OAS 2.0).
func (f *Fixer) fixDuplicateOperationIds(paths parser.Paths, version parser.OASVersion, result *FixResult) {
	f.fixDuplicateOperationIdsInPathItems(paths, version, "paths", result)
}

// fixDuplicateOperationIdsUnified fixes duplicates across paths and webhooks in a unified namespace.
// This ensures operationId uniqueness across ALL operations per the OAS spec.
func (f *Fixer) fixDuplicateOperationIdsUnified(
	allPathItems map[string]*parser.PathItem,
	pathTypes map[string]string,
	put func(key string, item *parser.PathItem),
	version parser.OASVersion,
	result *FixResult,
) {
	if allPathItems == nil {
		return
	}

	seen := make(map[string]operationLocation)
	assigned := make(map[string]bool)

	// Sort keys for deterministic output
	sortedKeys := maputil.SortedKeys(allPathItems)

	// First pass: collect all existing operationIds
	for _, key := range sortedKeys {
		pathItem := allPathItems[key]
		if pathItem == nil {
			continue
		}

		operations := parser.GetOperations(pathItem, version)
		for _, op := range operations {
			if op != nil && op.OperationID != "" {
				assigned[op.OperationID] = true
			}
		}
	}

	names := f.newOperationIdNamer(assigned)
	met := newOccurrences()

	// Second pass: find and fix duplicates
	for _, key := range sortedKeys {
		pathItem := allPathItems[key]
		if pathItem == nil {
			continue
		}
		shared := met.meet(pathItem)

		// Extract the actual path/webhook name from the prefixed key
		pathType := pathTypes[key]
		actualPath := strings.TrimPrefix(key, pathType+":")

		operations := parser.GetOperations(pathItem, version)
		methods := getSortedMethods(operations)

		for _, method := range methods {
			op := operations[method]
			if op == nil || op.OperationID == "" {
				continue
			}

			if first, again := met.operations[op]; again {
				if shared {
					pathItem, shared = ownPathItem(pathItem), false
					put(key, pathItem)
				}
				op = ownOperation(pathItem, method, op)
				op.OperationID = first
				// A path item a later place holds too now holds this one.
				met.operations[op] = first
			} else {
				met.operations[op] = op.OperationID
			}
			opId := op.OperationID

			at := operationLocation{path: actualPath, method: method}
			if loc, exists := seen[opId]; exists {
				if !f.renameDuplicate(op, names, at, loc,
					docpath.OperationAt(docpath.Route{}.Child(pathType, actualPath), pathItem.AdditionalOperations, method, op).Field("operationId"), result) {
					return
				}
			} else {
				// First occurrence - record it
				seen[opId] = at
			}
		}
	}
}

// fixDuplicateOperationIdsInPathItems is the unified implementation for fixing duplicate
// operationIds in a map of path items. The pathType parameter ("paths" or "webhooks")
// determines the JSON path prefix used in fix descriptions.
func (f *Fixer) fixDuplicateOperationIdsInPathItems(
	pathItems map[string]*parser.PathItem,
	version parser.OASVersion,
	pathType string,
	result *FixResult,
) {
	if pathItems == nil {
		return
	}

	// Initialize tracking maps and get sorted keys for deterministic output
	seen, assigned, sortedKeys := initOperationIdTracking(pathItems, version)

	names := f.newOperationIdNamer(assigned)
	met := newOccurrences()

	// Find and fix duplicates
	for _, key := range sortedKeys {
		pathItem := pathItems[key]
		if pathItem == nil {
			continue
		}
		shared := met.meet(pathItem)

		operations := parser.GetOperations(pathItem, version)
		methods := getSortedMethods(operations)

		for _, method := range methods {
			op := operations[method]
			if op == nil || op.OperationID == "" {
				continue
			}

			if first, again := met.operations[op]; again {
				if shared {
					pathItem, shared = ownPathItem(pathItem), false
					pathItems[key] = pathItem
				}
				op = ownOperation(pathItem, method, op)
				op.OperationID = first
				// A path item a later place holds too now holds this one.
				met.operations[op] = first
			} else {
				met.operations[op] = op.OperationID
			}
			opId := op.OperationID

			at := operationLocation{path: key, method: method}
			if loc, exists := seen[opId]; exists {
				if !f.renameDuplicate(op, names, at, loc,
					docpath.OperationAt(docpath.Route{}.Child(pathType, key), pathItem.AdditionalOperations, method, op).Field("operationId"), result) {
					return
				}
			} else {
				// First occurrence - record it
				seen[opId] = at
			}
		}
	}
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

// initOperationIdTracking initializes the tracking maps for duplicate operationId detection.
// It returns:
//   - seen: map tracking operationId -> first location (for duplicate detection)
//   - assigned: map tracking all operationIds (for collision avoidance when renaming)
//   - sortedKeys: sorted keys from pathItems for deterministic processing order
func initOperationIdTracking(
	pathItems map[string]*parser.PathItem,
	version parser.OASVersion,
) (seen map[string]operationLocation, assigned map[string]bool, sortedKeys []string) {
	seen = make(map[string]operationLocation)
	assigned = make(map[string]bool)

	// Sort keys for deterministic output
	sortedKeys = maputil.SortedKeys(pathItems)

	// First pass: collect all existing operationIds into the assigned map
	for _, key := range sortedKeys {
		pathItem := pathItems[key]
		if pathItem == nil {
			continue
		}

		operations := parser.GetOperations(pathItem, version)
		methods := getSortedMethods(operations)

		for _, method := range methods {
			op := operations[method]
			if op == nil || op.OperationID == "" {
				continue
			}
			assigned[op.OperationID] = true
		}
	}

	return seen, assigned, sortedKeys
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
