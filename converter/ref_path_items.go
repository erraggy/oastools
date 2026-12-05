// ref_path_items.go converts the $ref of a Path Item. Every OAS version has the
// field, so it is carried across, except where it names a path item the output
// has no place for, which is written into the path.

package converter

import (
	"fmt"
	"maps"
	"strings"

	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/parser"
)

// reportUnconvertedPathItemRef reports a path item $ref naming what the
// conversion leaves in the source version's form.
func (c *Converter) reportUnconvertedPathItemRef(ref string, result *ConversionResult, path string) {
	// A placeholder is for a deep $ref, which restoreDeepRefs reports.
	if ref == "" || c.moved.standsIn(ref) {
		return
	}
	if !strings.HasPrefix(ref, "#") {
		c.addIssueWithContext(result, path,
			fmt.Sprintf("Path item $ref %q is external; what it names is not converted", ref),
			"Convert the referenced document too, or bundle it before converting")
		return
	}
	if _, extension := pathutil.CutRefPrefix(ref, "#/x-"); extension {
		c.addIssueWithContext(result, path,
			fmt.Sprintf("Path item $ref %q names an extension, whose content is not converted", ref),
			"Extensions are carried across as written")
	}
}

// inlinePathItemRef returns the path item to convert to OAS 2.0 for src. Where
// src's $ref names a path item that version has no place for, such as one under
// components or webhooks, the result is src with that item's fields written into
// it. written holds the operations already written this way, since an
// operationId must stay unique.
func (c *Converter) inlinePathItemRef(src *parser.PathItem, doc *parser.OAS3Document, written map[*parser.Operation]bool, result *ConversionResult, path string) *parser.PathItem {
	if src.Ref == "" {
		return src
	}
	item := *src
	item.Extra, item.AdditionalOperations = maps.Clone(src.Extra), maps.Clone(src.AdditionalOperations)

	followed := make(map[*parser.PathItem]bool)
	for item.Ref != "" {
		target, placeless := c.placelessPathItem(item.Ref, doc)
		if !placeless {
			break
		}
		if target == nil || followed[target] {
			c.addIssue(result, path,
				fmt.Sprintf("Path item $ref %q reaches no path item; dropped", item.Ref), SeverityCritical)
			item.Ref = ""
			break
		}
		followed[target] = true

		from := target.DeepCopy()
		for _, method := range standardHTTPMethods {
			original := method.getter(target)
			if original == nil || original.OperationID == "" || method.getter(&item) != nil {
				continue
			}
			if written[original] {
				c.addIssueWithContext(result, fmt.Sprintf("%s.%s.operationId", path, method.name),
					fmt.Sprintf("operationId %q is dropped: another path already holds a copy of this operation", original.OperationID),
					"OAS 2.0 has no reusable path items, so each reference is written out in full")
				method.getter(from).OperationID = ""
			}
			written[original] = true
		}

		item.Ref = from.Ref
		for _, field := range overlayPathItem(&item, from) {
			c.addIssueWithContext(result, path+"."+field,
				fmt.Sprintf("%s is declared both beside a path item $ref and by its target; the one beside the $ref is kept", field),
				"The specification leaves this undefined")
		}
	}
	return &item
}

// placelessPathItem reports whether ref names a path item that OAS 2.0 has no
// place for, and returns it, or nil where there is none by that name.
func (c *Converter) placelessPathItem(ref string, doc *parser.OAS3Document) (*parser.PathItem, bool) {
	if c.moved.standsIn(ref) {
		held := c.deep.pathItem(ref)
		return held.item, held.dropped
	}
	if _, ok := pathutil.CutRefPrefix(ref, pathutil.RefPrefixPathItems); !ok {
		return nil, false
	}
	var items map[string]*parser.PathItem
	if doc.Components != nil {
		items = doc.Components.PathItems
	}
	_, item, _ := lookupComponent(items, ref, pathutil.RefPrefixPathItems)
	return item, true
}

// overlayPathItem gives into each field of from that it does not declare, and
// returns the names of those both declare. $ref is the caller's to follow.
func overlayPathItem(into, from *parser.PathItem) (both []string) {
	overlayValue(&both, "summary", &into.Summary, from.Summary)
	overlayValue(&both, "description", &into.Description, from.Description)
	overlayValue(&both, "get", &into.Get, from.Get)
	overlayValue(&both, "put", &into.Put, from.Put)
	overlayValue(&both, "post", &into.Post, from.Post)
	overlayValue(&both, "delete", &into.Delete, from.Delete)
	overlayValue(&both, "options", &into.Options, from.Options)
	overlayValue(&both, "head", &into.Head, from.Head)
	overlayValue(&both, "patch", &into.Patch, from.Patch)
	overlayValue(&both, "trace", &into.Trace, from.Trace)
	overlayValue(&both, "query", &into.Query, from.Query)
	overlaySlice(&both, "servers", &into.Servers, from.Servers)
	overlaySlice(&both, "parameters", &into.Parameters, from.Parameters)
	overlayMap(&both, "additionalOperations.", &into.AdditionalOperations, from.AdditionalOperations)
	overlayMap(&both, "", &into.Extra, from.Extra)
	return both
}

func overlayValue[T comparable](both *[]string, name string, into *T, from T) {
	var zero T
	switch {
	case from == zero:
	case *into == zero:
		*into = from
	default:
		*both = append(*both, name)
	}
}

// overlaySlice treats an empty list as declared, since it is written.
func overlaySlice[T any](both *[]string, name string, into *[]T, from []T) {
	switch {
	case from == nil:
	case *into == nil:
		*into = from
	default:
		*both = append(*both, name)
	}
}

func overlayMap[V any](both *[]string, prefix string, into *map[string]V, from map[string]V) {
	for _, key := range maputil.SortedKeys(from) {
		if _, declared := (*into)[key]; declared {
			*both = append(*both, prefix+key)
			continue
		}
		if *into == nil {
			*into = make(map[string]V, len(from))
		}
		(*into)[key] = from[key]
	}
}
