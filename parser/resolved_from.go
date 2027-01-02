package parser

import (
	"github.com/erraggy/oastools/internal/pathutil"
)

// pathItemSources maps the reference to each path item under paths, webhooks
// and components.pathItems that is written as a $ref to the reference its
// operations come from (see [Operation.ResolvedFrom]). It is read from the
// generic document before its references are resolved, since nothing in the
// resolved one tells a copy from what the document wrote there.
type pathItemSources map[string]string

func newPathItemSources(doc map[string]any) pathItemSources {
	sources := make(pathItemSources)
	ends := make(map[string]string)
	add := func(refTo func(string) string, items any) {
		byName, _ := items.(map[string]any)
		for name, item := range byName {
			if node, ok := refNode(item); ok {
				ref, _ := refOf(node)
				sources[refTo(name)] = lastRef(doc, ref, ends)
			}
		}
	}
	add(pathutil.PathRef, doc["paths"])
	add(pathutil.WebhookRef, doc["webhooks"])
	if components, ok := doc["components"].(map[string]any); ok {
		add(pathutil.PathItemRef, components["pathItems"])
	}
	return sources
}

// lastRef follows ref through the references within doc and returns the last
// one of the chain, spelled as an unencoded JSON Pointer when it is local. It
// returns "" for a chain that comes back to itself, which resolution leaves as
// written. ends keeps the answer for each reference read, so a long chain is
// read once.
func lastRef(doc map[string]any, ref string, ends map[string]string) string {
	var chain []string
	end := ref
	for {
		if known, ok := ends[ref]; ok {
			end = known
			break
		}
		ends[ref] = ""
		chain = append(chain, ref)
		target, pointer, ok := pathutil.ResolvePointerSpelling(doc, ref)
		if !ok {
			end = ref
			break
		}
		next, ok := refNode(target)
		if !ok {
			end = "#" + pointer
			break
		}
		ref, _ = refOf(next)
	}
	for _, link := range chain {
		ends[link] = end
	}
	return end
}

// record sets ResolvedFrom on the operations of each path item of doc, an
// *OAS2Document or an *OAS3Document, whose $ref was resolved.
func (s pathItemSources) record(doc any) {
	if len(s) == 0 {
		return
	}
	set := func(refTo func(string) string, items map[string]*PathItem) {
		for name, item := range items {
			if item == nil || item.Ref != "" {
				continue
			}
			source, resolved := s[refTo(name)]
			if !resolved {
				continue
			}
			// The latest version has every method an earlier one has.
			for _, op := range GetOperations(item, OASVersion321) {
				if op != nil {
					op.ResolvedFrom = source
				}
			}
		}
	}
	switch d := doc.(type) {
	case *OAS2Document:
		set(pathutil.PathRef, d.Paths)
	case *OAS3Document:
		set(pathutil.PathRef, d.Paths)
		set(pathutil.WebhookRef, d.Webhooks)
		if d.Components != nil {
			set(pathutil.PathItemRef, d.Components.PathItems)
		}
	}
}
