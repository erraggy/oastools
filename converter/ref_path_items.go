// ref_path_items.go converts the $ref of a Path Item. Every OAS version has the
// field, so it is carried across, except where it names a path item the output
// has no place for, which is written into the path.

package converter

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/parser"
)

// reportExternalPathItemRef reports a path item $ref naming another document,
// which the conversion does not reach.
func (c *Converter) reportExternalPathItemRef(ref string, result *ConversionResult, path docpath.Route) {
	if ref == "" || strings.HasPrefix(ref, "#") {
		return
	}
	c.addIssueWithContext(result, path,
		fmt.Sprintf("Path item $ref %q is external; what it names is not converted", quotedRef(ref)),
		"Convert the referenced document too, or bundle it before converting")
}

// checkLocalPathItemRefs judges each local path item $ref by what it names in
// the converted document, so it runs once every $ref is written. One that names
// no object there is dropped, and one that names an object other than a path
// item, such as an extension's content, is reported. Only a $ref, which is not
// an object, is removed here, so no verdict depends on the order of the paths.
func (c *Converter) checkLocalPathItemRefs(result *ConversionResult) {
	var paths map[string]*parser.PathItem
	switch doc := result.Document.(type) {
	case *parser.OAS2Document:
		paths = doc.Paths
	case *parser.OAS3Document:
		paths = doc.Paths
	}

	var output *docReader
	var items map[string]bool
	for _, pattern := range maputil.SortedKeys(paths) {
		item := paths[pattern]
		if item == nil || !strings.HasPrefix(item.Ref, "#") {
			continue
		}
		// Almost every one names a path, which needs no decoding to see. Only a
		// pointer taken as written is read here.
		if name, ok := strings.CutPrefix(item.Ref, "#/paths/"); ok && !strings.Contains(name, "/") &&
			pathutil.ValidTildes(name) && paths[pathutil.UnescapeRefToken(name)] != nil {
			continue
		}
		// The walk does not enter an extension, so what it calls a path item is
		// one that was converted.
		if items == nil {
			output = newDocReader(result.Document)
			items = make(map[string]bool)
			visitRefNodes(result.Document, func(at []string, n refNode) {
				if n.kind == refKindPathItem {
					items[pointerKey(at)] = true
				}
			})
		}

		path := docpath.Route{}.Child("paths", pattern)
		spellings := pointerSpellingsOf(item.Ref, output)
		i := slices.IndexFunc(spellings, func(tokens []string) bool {
			_, object := output.at(tokens).(map[string]any)
			return object
		})
		switch {
		case i < 0:
			c.addIssue(result, path,
				fmt.Sprintf("Path item $ref %q names no object in the converted document; dropped", quotedRef(item.Ref)), SeverityCritical)
			item.Ref = ""
		case !items[pointerKey(spellings[i])]:
			c.addIssueWithContext(result, path,
				fmt.Sprintf("Path item $ref %q names no converted path item", quotedRef(item.Ref)),
				"What it names, such as the content of an extension, is not converted as a path item")
		}
	}
}

// inlinePathItemRef returns the path item to convert to OAS 2.0 for src. Where
// src's $ref names a path item that version has no place for, such as one under
// components or webhooks, the result is src with that item's fields written into
// it, and copied says which those are. written holds the operations already
// written this way, since an operationId must stay unique.
func (c *Converter) inlinePathItemRef(src *parser.PathItem, doc *parser.OAS3Document, written map[*parser.Operation]bool, result *ConversionResult, path docpath.Route) (inlined *parser.PathItem, copied copiedFields) {
	if src.Ref == "" {
		return src, copied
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
				fmt.Sprintf("Path item $ref %q reaches no path item; dropped", quotedRef(item.Ref)), SeverityCritical)
			item.Ref = ""
			break
		}
		followed[target] = true

		// Converting the item copies what it holds, and only what the loop below
		// changes needs a copy before that.
		from := *target
		for _, method := range standardHTTPMethods {
			original := method.getter(target)
			if original == nil || method.getter(&item) != nil {
				continue
			}
			if copied.operations == nil {
				copied.operations = make(map[*parser.Operation]*parser.Operation)
			}
			if original.OperationID == "" {
				copied.operations[original] = original
				continue
			}
			if written[original] {
				c.addIssueWithContext(result, path.Field(method.name).Field("operationId"),
					fmt.Sprintf("operationId %q is dropped: another path already holds a copy of this operation", quotedName(original.OperationID)),
					"OAS 2.0 has no reusable path items, so each reference is written out in full")
				unnamed := *original
				unnamed.OperationID = ""
				method.setter(&from, &unnamed)
			}
			copied.operations[method.getter(&from)] = original
			written[original] = true
		}
		copied.parameters = copied.parameters || item.Parameters == nil && len(from.Parameters) > 0
		copied.servers = copied.servers || item.Servers == nil && len(from.Servers) > 0
		c.addTakenExtensions(target, item.Extra)

		item.Ref = from.Ref
		for _, field := range overlayPathItem(&item, &from) {
			c.addIssueWithContext(result, path.Field(field),
				fmt.Sprintf("%s is declared both beside a path item $ref and by its target; the one beside the $ref is kept", field),
				"The specification leaves this undefined")
		}
	}
	return &item, copied
}

// copiedFields is what the $ref of a path item gave it, which the path item that
// holds it may give to others.
type copiedFields struct {
	// operations holds, for each operation, the one it is a copy of, which is
	// itself unless its operationId was dropped.
	operations          map[*parser.Operation]*parser.Operation
	parameters, servers bool
}

// addTakenExtensions counts the extensions of target that a path item with those
// of own takes from it.
func (c *Converter) addTakenExtensions(target *parser.PathItem, own map[string]any) {
	if len(target.Extra) == 0 || c.output.max == 0 {
		return
	}
	taken := target.Extra
	for key := range own {
		if _, both := target.Extra[key]; both {
			taken = maps.Clone(target.Extra)
			maps.DeleteFunc(taken, func(key string, _ any) bool { _, both := own[key]; return both })
			c.output.add(1, c.output.sizeOf(taken))
			return
		}
	}
	c.output.addWritten(target, taken, c.output.used)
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
	_, item, _ := pathutil.LookupComponent(items, ref, pathutil.RefPrefixPathItems)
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

func overlaySlice[T any](both *[]string, name string, into *[]T, from []T) {
	switch {
	case len(from) == 0:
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
