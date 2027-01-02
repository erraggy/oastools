package joiner

import (
	"fmt"
	"maps"

	"github.com/erraggy/oastools/internal/schemarefs"
	"github.com/erraggy/oastools/parser"
)

// renameScope records schema renames per source document, so a rename rewrites
// only the references that arrived with the documents it concerns (#478).
type renameScope struct {
	// version selects the $ref spelling: "#/definitions/" or "#/components/schemas/".
	version parser.OASVersion
	// byDoc maps, per source document position, a name as spelled in that
	// document to the name it ends up under. Entries are nil until first use.
	byDoc []map[string]string
	// sources are the documents, whose own schema names tell what a reference in
	// them names when it is percent-encoded (#774).
	sources []any
	// mergedAliases are the collisions checkMergedAliases looks at again.
	mergedAliases []mergedAlias
}

// mergedAlias is a collision StrategyDeduplicateEquivalent settled by keeping
// one of two schemas that hold the same $ref.
type mergedAlias struct {
	// label is the word errors use for the schema: "schema" or "definition".
	label, name string
	left, right *parser.Schema
}

// newRenameScope returns a scope sized for docCount source documents.
func newRenameScope(docCount int, version parser.OASVersion) *renameScope {
	return &renameScope{version: version, byDoc: make([]map[string]string, docCount)}
}

// renamesFor returns the rename map for a document, creating it on first use.
func (s *renameScope) renamesFor(docIndex int) map[string]string {
	if s.byDoc[docIndex] == nil {
		s.byDoc[docIndex] = make(map[string]string)
	}
	return s.byDoc[docIndex]
}

// registerRight records that a schema from document docIndex was stored under
// newName. sourceName is its name in that document, which is what that
// document's references spell, so a prefix followed by a collision still
// resolves in one step.
func (s *renameScope) registerRight(docIndex int, sourceName, newName string) {
	if s == nil || docIndex < 0 || docIndex >= len(s.byDoc) {
		return
	}
	s.renamesFor(docIndex)[sourceName] = newName
}

// registerLeft records that the schema under oldName moved to newName to make
// room for one from document docIndex. Only earlier documents referenced it, so
// only they follow: one already mapping a name onto oldName is redirected, and
// one already mapping oldName elsewhere means a different schema.
func (s *renameScope) registerLeft(docIndex int, oldName, newName string) {
	if s == nil {
		return
	}
	for e := 0; e < docIndex && e < len(s.byDoc); e++ {
		for src, dst := range s.byDoc[e] {
			if dst == oldName {
				s.byDoc[e][src] = newName
			}
		}
		if _, taken := s.byDoc[e][oldName]; taken {
			continue
		}
		s.renamesFor(e)[oldName] = newName
	}
}

// registerMerged records a collision StrategyDeduplicateEquivalent settled by
// keeping left, if right is a reference.
func (s *renameScope) registerMerged(label, name string, left, right *parser.Schema) {
	if s == nil || right == nil || right.Ref == "" {
		return
	}
	s.mergedAliases = append(s.mergedAliases, mergedAlias{label: label, name: name, left: left, right: right})
}

// checkMergedAliases returns an error if two references merged for saying the
// same turn out to name different schemas. A collision handler or a namespace
// prefix can rename what one of them points at, and can do so after the merge
// (#742).
func (s *renameScope) checkMergedAliases(owner map[any]int) error {
	if s == nil || len(s.mergedAliases) == 0 {
		return nil
	}
	views := make([]*refView, len(s.byDoc))
	for docIndex := range views {
		views[docIndex] = s.view(docIndex)
	}
	merged := s.mergedView()
	target := func(schema *parser.Schema) string {
		if docIndex, known := owner[schema]; known {
			return views[docIndex].ref(schema.Ref)
		}
		return merged.ref(schema.Ref)
	}
	for _, alias := range s.mergedAliases {
		if left, right := target(alias.left), target(alias.right); left != right {
			return fmt.Errorf("%s '%s' collision: not equivalent, deduplicate strategy requires identical schemas ($ref resolves to '%s' in one and '%s' in the other)",
				alias.label, alias.name, left, right)
		}
	}
	return nil
}

// redirect points whatever mapped onto from at to, because the schema under
// from was collapsed into the one under to.
func (s *renameScope) redirect(docIndex int, from, to string) {
	if s == nil || docIndex < 0 || docIndex >= len(s.byDoc) || from == to {
		return
	}
	// uniqueSchemaName gives every rename a target no other entry holds, so at
	// most one source name maps onto from, and the first match ends the search.
	for source, destination := range s.byDoc[docIndex] {
		if destination != from {
			continue
		}
		if source == to {
			// The document's own spelling survived the collapse. Dropping the
			// entry is what makes the saving: with nothing left to rewrite, the
			// rewrite skips this document and copies none of its schemas.
			delete(s.byDoc[docIndex], source)
		} else {
			s.byDoc[docIndex][source] = to
		}
		return
	}
	// No rename produced from, so the document spells it as it stands and needs
	// a new entry to follow the collapse.
	s.renamesFor(docIndex)[from] = to
}

// declared returns the schema names a source document holds.
func (s *renameScope) declared(docIndex int) map[string]struct{} {
	if docIndex >= len(s.sources) {
		return nil
	}
	return schemarefs.ComponentSchemaNames(s.sources[docIndex])
}

// declaredByAny returns the schema names of all the source documents, which is
// what an entry no document contributed is read against.
func (s *renameScope) declaredByAny() map[string]struct{} {
	all := make(map[string]struct{})
	for docIndex := range s.sources {
		maps.Copy(all, s.declared(docIndex))
	}
	return all
}

// generatedNames returns the names that exist only because a rename produced
// them, which is what tells a generated alias apart from a name a document
// wrote when a collapse has to choose between them (#487).
func (s *renameScope) generatedNames() map[string]bool {
	if s == nil {
		return nil
	}
	// Every rename target qualifies: uniqueSchemaName picks a name no document
	// declares, checked against all of them rather than only the ones merged
	// ahead of the rename, so no document can have spelled it (#547).
	generated := make(map[string]bool)
	for _, renames := range s.byDoc {
		for _, destination := range renames {
			generated[destination] = true
		}
	}
	return generated
}

// view returns the reference view for one source document: how the names that
// document spells read once its renames are applied. It is nil when the
// document has no renames, which refView treats as the identity.
func (s *renameScope) view(docIndex int) *refView {
	if s == nil || docIndex < 0 || docIndex >= len(s.byDoc) {
		return nil
	}
	if len(s.byDoc[docIndex]) == 0 {
		return nil
	}
	return newRefView(s.byDoc[docIndex], s.declared(docIndex), s.version)
}

// mergedView returns the view for entries no source document contributed,
// matching how rewriteUnowned rewrites them.
func (s *renameScope) mergedView() *refView {
	if s == nil {
		return nil
	}
	return newRefView(s.mergedRenames(), s.declaredByAny(), s.version)
}

// mergedRenames returns every document's renames in one map, merge order
// breaking the tie when two documents renamed the same name.
//
// Entries no document contributed have no namespace of their own to be read in,
// so every rename applies to them. mergedView and rewriteUnowned both read this
// so the comparison and the rewrite cannot disagree about which.
func (s *renameScope) mergedRenames() map[string]string {
	merged := make(map[string]string)
	for _, renames := range s.byDoc {
		maps.Copy(merged, renames)
	}
	return merged
}

// newRefView builds the view for one set of renames. declared holds the names the
// references are read against.
func newRefView(renames map[string]string, declared map[string]struct{}, version parser.OASVersion) *refView {
	if len(renames) == 0 {
		return nil
	}
	view := &refView{
		refs: make(map[string]string, len(renames)),
		// Cloned, not shared. The collapse redirects renames once it has
		// finished comparing, and a view that followed those edits would judge
		// later groups against a mapping earlier groups never saw.
		names:    maps.Clone(renames),
		prefix:   schemaRefPath("", version),
		declared: declared,
	}
	// Both spellings, so a $ref and a discriminator entry naming the same schema
	// resolve through the same view.
	for oldName, newName := range renames {
		view.refs[schemaRefPath(oldName, version)] = schemaRefPath(newName, version)
	}
	return view
}

// empty reports whether no document has a rename recorded.
func (s *renameScope) empty() bool {
	if s == nil {
		return true
	}
	for _, m := range s.byDoc {
		if len(m) > 0 {
			return false
		}
	}
	return true
}

// applyOAS2 rewrites the joined document's references, one source document's
// renames at a time. sources are the merged documents, in order.
//
// Keep the claimed containers in step with rewriteOAS2Document: an unclaimed
// entry counts as belonging to no document.
func (s *renameScope) applyOAS2(joined *parser.OAS2Document, owner map[any]int) (map[any]bool, error) {
	if s.empty() {
		return nil, nil
	}
	return s.rewrite(joined, owner)
}

// ownersOAS2 records which document contributed each top-level entry.
//
// Keep the claimed containers in step with rewriteOAS2Document: an unclaimed
// entry counts as belonging to no document.
func ownersOAS2(sources []*parser.OAS2Document) map[any]int {
	owner := make(map[any]int)
	for docIndex, src := range sources {
		claimEntries(owner, docIndex, src.Definitions)
		claimEntries(owner, docIndex, src.Parameters)
		claimEntries(owner, docIndex, src.Responses)
		claimEntries(owner, docIndex, src.Paths)
	}
	return owner
}

// applyOAS3 rewrites the joined document's references, one source document's
// renames at a time. sources are the merged documents, in order.
//
// Keep the claimed containers in step with rewriteOAS3Document: an unclaimed
// entry counts as belonging to no document.
func (s *renameScope) applyOAS3(joined *parser.OAS3Document, owner map[any]int) (map[any]bool, error) {
	if s.empty() {
		return nil, nil
	}
	return s.rewrite(joined, owner)
}

// ownersOAS3 records which document contributed each top-level entry.
//
// Keep the claimed containers in step with rewriteOAS3Document: an unclaimed
// entry counts as belonging to no document.
func ownersOAS3(sources []*parser.OAS3Document) map[any]int {
	owner := make(map[any]int)
	for docIndex, src := range sources {
		if src.Components != nil {
			claimEntries(owner, docIndex, src.Components.Schemas)
			claimEntries(owner, docIndex, src.Components.Parameters)
			claimEntries(owner, docIndex, src.Components.Responses)
			claimEntries(owner, docIndex, src.Components.RequestBodies)
			claimEntries(owner, docIndex, src.Components.Headers)
			claimEntries(owner, docIndex, src.Components.Callbacks)
			claimEntries(owner, docIndex, src.Components.PathItems)
			claimEntries(owner, docIndex, src.Components.MediaTypes)
		}
		claimEntries(owner, docIndex, src.Paths)
		claimEntries(owner, docIndex, src.Webhooks)
	}
	return owner
}

// rewrite runs one pass per source document that recorded a rename, each
// restricted to the entries that document contributed, then one for the rest.
func (s *renameScope) rewrite(joined any, owner map[any]int) (map[any]bool, error) {
	copied := make(map[any]bool)
	for docIndex, renames := range s.byDoc {
		if len(renames) == 0 {
			continue
		}
		rewriter := NewSchemaRewriter()
		for oldName, newName := range renames {
			rewriter.RegisterRename(oldName, newName, s.version)
		}
		rewriter.readAgainst(s.declared(docIndex))
		rewriter.restrictTo(func(entry any) bool {
			contributor, known := owner[entry]
			return known && contributor == docIndex
		})
		rewriter.copyOnWrite(copied, reown(owner))
		if err := rewriter.RewriteDocument(joined); err != nil {
			return nil, err
		}
	}
	return copied, s.rewriteUnowned(joined, owner, copied)
}

// rewriteUnowned rewrites entries that came from no source document, which a
// collision handler produces with ResolutionCustom. There is no document whose
// namespace to read them in, so every rename applies.
func (s *renameScope) rewriteUnowned(joined any, owner map[any]int, copied map[any]bool) error {
	rewriter := NewSchemaRewriter()
	for oldName, newName := range s.mergedRenames() {
		rewriter.RegisterRename(oldName, newName, s.version)
	}
	rewriter.readAgainst(s.declaredByAny())
	rewriter.restrictTo(func(entry any) bool {
		_, known := owner[entry]
		return !known
	})
	rewriter.copyOnWrite(copied, reown(owner))
	return rewriter.RewriteDocument(joined)
}

// reown keeps the ownership map following an entry that copy-on-write replaced,
// so a later pass still reads the copy as belonging to the same document.
func reown(owner map[any]int) func(old, replacement any) {
	return func(old, replacement any) {
		if contributor, known := owner[old]; known {
			owner[replacement] = contributor
		}
	}
}

// rewriteDedupeAliases repoints references from deduplicated names to canonical
// ones. Document-wide, unlike a collision rename: the schemas were found
// equivalent, so the reference means the same thing whoever wrote it.
func rewriteDedupeAliases(joined any, aliases map[string]string, version parser.OASVersion, copied map[any]bool) error {
	rewriter := NewSchemaRewriter()
	for alias, canonical := range aliases {
		rewriter.RegisterRename(alias, canonical, version)
	}
	rewriter.copyOnWrite(copied, nil)
	return rewriter.RewriteDocument(joined)
}

// claimEntries records which document contributed each entry of a top-level
// container. The joiner merges by pointer, so pointer identity links a joined
// entry back to its document. First contributor wins. The *T value type keeps
// non-pointer entries out, which would be matched on content instead.
func claimEntries[T any](owner map[any]int, docIndex int, entries map[string]*T) {
	for _, entry := range entries {
		if entry == nil {
			continue
		}
		if _, claimed := owner[entry]; !claimed {
			owner[entry] = docIndex
		}
	}
}
