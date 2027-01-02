// This file implements stubbing for missing local $ref targets.
// When a document references a component that doesn't exist, this fixer creates
// an empty stub definition to make the document structurally valid, for each kind
// of component that can be one without the fixer making anything up.

package fixer

import (
	"reflect"
	"slices"
	"strings"

	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/internal/naming"
	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/internal/stringutil"
	"github.com/erraggy/oastools/parser"
)

// StubConfig configures how missing reference stubs are created.
type StubConfig struct {
	// ResponseDescription is the description text for stub responses.
	// If empty, defaults to DefaultStubConfig().ResponseDescription.
	ResponseDescription string
}

// DefaultStubConfig returns the default configuration for stub creation.
func DefaultStubConfig() StubConfig {
	return StubConfig{
		ResponseDescription: "Auto-generated stub for missing reference",
	}
}

// missingRefName returns the name to add a stub under for a reference of the
// kind prefix starts, or "" when the reference is not of that kind, names no
// component (nothing follows the prefix, so the name is empty), leads to or
// into an entry the document holds, or percent-encodes its prefix and goes on
// past a name. [pathutil.ResolvePointer] reads that last kind only decoded as a
// whole, where it leads into the entry of that name, so an entry under all of
// its text is one it never reaches.
func missingRefName[V any](entries map[string]*V, ref, prefix string) string {
	rest, ok := pathutil.CutRefPrefix(ref, prefix)
	if !ok {
		return ""
	}
	if !strings.HasPrefix(ref, prefix) {
		name, deeper, valid := decodedPrefixName(rest)
		if !valid || deeper != "" || entries[name] != nil {
			return ""
		}
		return name
	}
	if holdsRefTarget(entries, rest) {
		return ""
	}
	return pathutil.UnescapeRefToken(rest)
}

// missingRefNames returns the names to add stubs under for refs, each once, in
// the order of the first reference to it. Every name is decided against the
// entries the document was given, before any stub is added, so which stubs are
// added does not depend on the order the references sort in.
func missingRefNames[V any](entries map[string]*V, refs []string, prefix string, allRefs map[RefType]map[string]bool) []string {
	names := eachNameOnce(refs, func(ref string) string { return missingRefName(entries, ref, prefix) })
	// Only a name containing a percent escape can shadow the decoded reading
	// of a reference whose literal-prefix name previously led nowhere. Check
	// the entire set of references before adding any such stub. A reference
	// through a different kind (e.g. a schema inside a response) can be
	// affected too, so the production caller passes every reference kind.
	var candidates map[string]bool
	for _, name := range names {
		if strings.Contains(name, "%") {
			if candidates == nil {
				candidates = make(map[string]bool)
			}
			candidates[name] = false
		}
	}
	if len(candidates) == 0 {
		return names
	}
	protect := func(ref string) {
		rest, raw := strings.CutPrefix(ref, prefix)
		if !raw {
			return
		}
		first, deeper := cutWritten(rest)
		if !pathutil.ValidTildes(first) {
			return
		}
		name := pathutil.UnescapeRefToken(first)
		blocked, candidate := candidates[name]
		if !candidate || blocked || componentPointerResolves(entries[name], deeper) {
			return
		}
		decoded, tail, valid := decodedPrefixName(rest)
		if valid && decoded != name && componentPointerResolves(entries[decoded], tail) {
			candidates[name] = true
		}
	}
	if allRefs == nil {
		for _, ref := range refs {
			protect(ref)
		}
	} else {
		for _, refsOfKind := range allRefs {
			for ref := range refsOfKind {
				protect(ref)
			}
		}
	}
	return slices.DeleteFunc(names, func(name string) bool { return candidates[name] })
}

// componentPointerResolves reads a component and any remaining pointer tokens
// as held, using the same written-field walk as the rename pass. A missing
// component or absent member does not lead anywhere.
func componentPointerResolves[V any](entry *V, deeper string) bool {
	if entry == nil || deeper == "" {
		return entry != nil
	}
	_, ok := inside(reflect.ValueOf(entry), deeper[1:])
	return ok
}

// eachNameOnce returns what nameOf gives for each of refs, in their order, with
// "" and every repeat left out.
func eachNameOnce(refs []string, nameOf func(ref string) string) []string {
	var names []string
	var seen map[string]struct{}
	for _, ref := range refs {
		name := nameOf(ref)
		if name == "" {
			continue
		}
		if _, dup := seen[name]; dup {
			continue
		}
		if seen == nil {
			seen = make(map[string]struct{})
		}
		seen[name] = struct{}{}
		names = append(names, name)
	}
	return names
}

// stubKind is one kind of component stubs are added for.
type stubKind struct {
	// label is what a fix calls the component.
	label string
	// field is the path of the map that holds the components of this kind.
	field string
	// prefix is what a reference to one begins with.
	prefix string
}

var (
	stubSchema2      = stubKind{"schema", "definitions", pathutil.RefPrefixDefinitions}
	stubResponse2    = stubKind{"response", "responses", pathutil.RefPrefixResponses}
	stubSchema3      = stubKind{"schema", "components.schemas", pathutil.RefPrefixSchemas}
	stubResponse3    = stubKind{"response", "components.responses", pathutil.RefPrefixResponses3}
	stubRequestBody3 = stubKind{"request body", "components.requestBodies", pathutil.RefPrefixRequestBodies}
	stubHeader3      = stubKind{"header", "components.headers", pathutil.RefPrefixHeaders}
	stubExample3     = stubKind{"example", "components.examples", pathutil.RefPrefixExamples}
	stubCallback3    = stubKind{"callback", "components.callbacks", pathutil.RefPrefixCallbacks}
	stubPathItem3    = stubKind{"path item", "components.pathItems", pathutil.RefPrefixPathItems}
)

// addStubs adds what build returns to entries, the document's components of one
// kind, under each of names. The field is given a map of its own first (see
// ownMap).
func addStubs[V any](f *Fixer, result *FixResult, kind stubKind, entries *map[string]*V, names []string, build func() *V) {
	if len(names) == 0 {
		return
	}
	if *entries == nil {
		*entries = make(map[string]*V, len(names))
	} else {
		ownMap(entries)
	}
	for _, name := range names {
		stub := build()
		(*entries)[name] = stub
		f.addFix(result, func() Fix {
			return Fix{
				Type: FixTypeStubMissingRef,
				Path: kind.field + "." + name,
				Description: "Created stub " + kind.label + " for missing reference " +
					stringutil.QuotedPath(kind.prefix+pathutil.EscapeRefToken(name)),
				Before: nil,
				After:  stub,
			}
		})
	}
}

// missingComponentNames is [missingRefNames] for a kind that gets a stub only
// under a name OAS 3.x allows for a component. No stub helps a reference with
// another name: the stub's own name would be an error, and where the name holds a
// "/" the reference would not lead to it either. The reference stands, and the
// validator reports it.
//
// A name that is not allowed as written is read decoded, as
// [pathutil.ResolvePointer] goes on to do when the document has no entry of the
// name as written: "Rate%2DLimit" leads to "Rate-Limit". aliases holds the
// entries of the kind that are written as references and held apart, which only
// callbacks have.
func missingComponentNames[V any](entries map[string]*V, aliases map[string]*parser.Reference, refs []string, prefix string) []string {
	return eachNameOnce(refs, func(ref string) string {
		name := missingRefName(entries, ref, prefix)
		if _, held := aliases[name]; held {
			return ""
		}
		if strings.HasPrefix(ref, prefix) && !naming.IsValidComponentName(name) {
			if _, held := entries[name]; held {
				return ""
			}
			// A reference that encodes its prefix has been decoded already.
			name = pathutil.DecodeRefToken(name)
			if _, held := aliases[name]; held {
				return ""
			}
		}
		if !naming.IsValidComponentName(name) {
			return ""
		}
		return name
	})
}

// stubResponse builds a stub response, whose description every OAS version requires.
func (f *Fixer) stubResponse() *parser.Response {
	description := f.StubConfig.ResponseDescription
	if description == "" {
		description = DefaultStubConfig().ResponseDescription
	}
	return &parser.Response{Description: description}
}

// stubMissingRefsOAS2 creates stub definitions for unresolved local references
// in an OAS 2.0 document. A reference to a parameter gets none, as in OAS 3.x
// (see [Fixer.stubMissingRefsOAS3]).
func (f *Fixer) stubMissingRefsOAS2(doc *parser.OAS2Document, result *FixResult) {
	if doc == nil {
		return
	}

	// Collect all refs in the document
	collector := newPassCollector(parser.OASVersion20)
	collector.CollectOAS2(doc)

	// The refs of each kind are sorted for deterministic output order.
	addStubs(f, result, stubSchema2, &doc.Definitions,
		missingRefNames(doc.Definitions, maputil.SortedKeys(collector.RefsByType[RefTypeSchema]), stubSchema2.prefix, collector.RefsByType),
		func() *parser.Schema { return &parser.Schema{} })
	addStubs(f, result, stubResponse2, &doc.Responses,
		missingRefNames(doc.Responses, maputil.SortedKeys(collector.RefsByType[RefTypeResponse]), stubResponse2.prefix, collector.RefsByType),
		f.stubResponse)
}

// stubMissingRefsOAS3 creates stub definitions for unresolved local references
// in an OAS 3.x document.
//
// A kind gets a stub where its Object is valid with nothing in it, or with only
// what says nothing about the API: a description, a schema that takes any value,
// a media type range that takes any body. The other kinds have a field only the
// author knows the value of, and a stub would state something false about the
// API: a parameter's name and place, the operation a link leads to, a security
// scheme's type. A reference to one of those is left for the validator to report.
func (f *Fixer) stubMissingRefsOAS3(doc *parser.OAS3Document, result *FixResult) {
	if doc == nil {
		return
	}

	// Collect all refs in the document
	collector := newPassCollector(doc.OASVersion)
	collector.CollectOAS3(doc)

	// The document gets a Components Object only when a stub goes into it.
	components, before := doc.Components, result.FixCount
	if components == nil {
		components = &parser.Components{}
	}
	// The refs of each kind are sorted for deterministic output order.
	refs := func(refType RefType) []string {
		return maputil.SortedKeys(collector.RefsByType[refType])
	}

	addStubs(f, result, stubSchema3, &components.Schemas,
		missingRefNames(components.Schemas, refs(RefTypeSchema), stubSchema3.prefix, collector.RefsByType),
		func() *parser.Schema { return &parser.Schema{} })
	addStubs(f, result, stubResponse3, &components.Responses,
		missingRefNames(components.Responses, refs(RefTypeResponse), stubResponse3.prefix, collector.RefsByType),
		f.stubResponse)
	addStubs(f, result, stubRequestBody3, &components.RequestBodies,
		missingComponentNames(components.RequestBodies, nil, refs(RefTypeRequestBody), stubRequestBody3.prefix),
		func() *parser.RequestBody {
			// "content" is required, and "*/*" is the range that takes any body.
			return &parser.RequestBody{Content: map[string]*parser.MediaType{"*/*": {}}}
		})
	addStubs(f, result, stubHeader3, &components.Headers,
		missingComponentNames(components.Headers, nil, refs(RefTypeHeader), stubHeader3.prefix),
		func() *parser.Header {
			// A header has either a "schema" or a "content".
			return &parser.Header{Schema: &parser.Schema{}}
		})
	addStubs(f, result, stubExample3, &components.Examples,
		missingComponentNames(components.Examples, nil, refs(RefTypeExample), stubExample3.prefix),
		func() *parser.Example { return &parser.Example{} })

	addStubs(f, result, stubCallback3, &components.Callbacks,
		missingComponentNames(components.Callbacks, components.CallbackRefs, refs(RefTypeCallback), stubCallback3.prefix),
		func() *parser.Callback { return &parser.Callback{} })

	// components.pathItems is new in OAS 3.1.
	if doc.OASVersion >= parser.OASVersion310 {
		addStubs(f, result, stubPathItem3, &components.PathItems,
			missingComponentNames(components.PathItems, nil, refs(RefTypePathItem), stubPathItem3.prefix),
			func() *parser.PathItem { return &parser.PathItem{} })
	}

	if result.FixCount > before {
		doc.Components = components
	}
}
