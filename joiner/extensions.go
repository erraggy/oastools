package joiner

import (
	"errors"

	"github.com/erraggy/oastools/internal/equalutil"
	"github.com/erraggy/oastools/internal/httputil"
	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/internal/uriref"
	"github.com/erraggy/oastools/parser"
)

// extensionObject is an object the join assembles itself, whose specification
// extensions it therefore merges: the document root and components. Every other
// object is taken whole from one document, extensions included.
type extensionObject struct {
	// section keys the origin of each extension and names the object in a
	// CollisionError.
	section string
	// label names the object in a warning.
	label string
	// prefix is the dot-joined path to the object, which a key is appended to.
	prefix string
	// mapPath is the path to the object in the source map's own notation, which
	// a key is appended to with parser.SourceMapChildPath to locate it.
	mapPath string
	// withhold is a key that is not carried from any document, or empty.
	withhold string
}

var (
	rootExtensions       = extensionObject{section: sectionRootExtensions, label: "the document root", mapPath: "$"}
	componentsExtensions = extensionObject{section: sectionComponentsExtensions, label: "components", prefix: "components.", mapPath: "$.components"}
)

// locate returns where filePath writes key on the object.
func (j *Joiner) locate(filePath string, on extensionObject, key string) (line, col int) {
	return j.getLocation(filePath, parser.SourceMapChildPath(on.mapPath, key))
}

// mergeExtensions merges the specification extensions source holds on an
// object into target, which is nil until a document writes one. A key target
// lacks is added, a key with an equal value is left alone, and a key with a
// different value is a collision the extension strategy resolves. The key
// on.withhold is skipped. Extra also holds any other key the specification
// does not define, when the parser kept it, and those are not carried: one
// warning names them for the document and object. Each value placed is copied
// by parser.DeepCopyExtensionValue: deeply for a value the parsers decode, and
// as it is for a value of another Go type set in code, which target then shares
// with source. The collision handler is not consulted.
func (j *Joiner) mergeExtensions(target *map[string]any, source map[string]any, on extensionObject, ctx documentContext, result *JoinResult) error {
	if len(source) == 0 {
		return nil
	}
	withheld := false
	if on.withhold != "" {
		_, withheld = source[on.withhold]
	}
	if *target == nil && !withheld && allExtensions(source) {
		// Every key is placed, so the whole map is copied at once.
		*target = parser.DeepCopyExtensions(source)
		for key := range source {
			result.recordOrigin(on.section, key, ctx)
		}
		return nil
	}

	strategy := j.extensionStrategy()
	place := func(key string) {
		if *target == nil {
			*target = make(map[string]any, len(source))
		}
		(*target)[key] = parser.DeepCopyExtensionValue(source[key])
		result.recordOrigin(on.section, key, ctx)
	}

	var unrecognized []string
	for _, key := range maputil.SortedKeys(source) {
		if !httputil.IsExtensionKey(key) {
			unrecognized = append(unrecognized, key)
			continue
		}
		if withheld && key == on.withhold {
			continue
		}
		existing, exists := (*target)[key]
		if !exists {
			place(key)
			continue
		}
		if equalutil.JSONEqual(existing, source[key]) {
			continue
		}

		result.CollisionCount++
		left := result.originOf(on.section, key)
		leftSource := left.filePath
		path := on.prefix + key
		if err := j.handleCollision(key, on.section, strategy, leftSource, ctx.filePath); err != nil {
			var collision *CollisionError
			if errors.As(err, &collision) {
				collision.FirstPath, collision.SecondPath = path, path
				collision.FirstLine, collision.FirstColumn = j.locate(leftSource, on, key)
				collision.SecondLine, collision.SecondColumn = j.locate(ctx.filePath, on, key)
			}
			return err
		}
		line, col := j.locate(ctx.filePath, on, key)
		if j.shouldOverwrite(strategy) {
			place(key)
			result.AddWarning(NewExtensionCollisionWarning(key, on.label, path, "overwritten", left.name(), ctx.name(), line, col))
		} else {
			result.AddWarning(NewExtensionCollisionWarning(key, on.label, path, "kept existing value", left.name(), ctx.name(), line, col))
		}
	}
	if len(unrecognized) > 0 {
		line, col := j.locate(ctx.filePath, on, unrecognized[0])
		result.AddWarning(NewUnrecognizedKeysDroppedWarning(unrecognized, on.label, on.prefix+unrecognized[0], ctx.name(), line, col))
	}
	return nil
}

// allExtensions reports whether every key of m is a specification extension.
func allExtensions(m map[string]any) bool {
	for key := range m {
		if !httputil.IsExtensionKey(key) {
			return false
		}
	}
	return true
}

// serversDecision is what an OAS 2.0 join does with the root x-servers, in which a
// document converted from OAS 3.x keeps its servers list.
type serversDecision struct {
	// from is the first document with paths, whose list the joined root takes,
	// or -1 when the root takes none.
	from int
	// list is that document's list.
	list any
	// dropped names each document whose list the joined root does not hold.
	dropped []string
}

// decideRootServers keeps the root x-servers only when every document with
// paths wrote an equal list and moved is false, so no path left the place its
// document's list describes. A document without paths serves nothing, so its
// list is never the one kept.
func decideRootServers(sources []*parser.OAS2Document, docs []parser.ParseResult, moved bool) serversDecision {
	decision := serversDecision{from: -1}
	if !moved {
		for i, source := range sources {
			if len(source.Paths) == 0 {
				continue
			}
			list, ok := source.Extra[serversExtension]
			if !ok || (decision.from >= 0 && !equalutil.JSONEqual(list, decision.list)) {
				decision.from, decision.list = -1, nil
				break
			}
			if decision.from < 0 {
				decision.from, decision.list = i, list
			}
		}
	}
	for i, source := range sources {
		if list, ok := source.Extra[serversExtension]; ok && (decision.from < 0 || !equalutil.JSONEqual(list, decision.list)) {
			decision.dropped = append(decision.dropped, sourceName(docs[i].SourcePath, i))
		}
	}
	return decision
}

// apply places the kept list in the joined root, copied by
// parser.DeepCopyExtensionValue, and reports the documents whose list it does
// not hold. The key is withheld from every merge, so no collision asks which
// document the list came from.
func (d serversDecision) apply(joined *parser.OAS2Document, result *JoinResult) {
	if d.from >= 0 {
		if joined.Extra == nil {
			joined.Extra = make(map[string]any, 1)
		}
		joined.Extra[serversExtension] = parser.DeepCopyExtensionValue(d.list)
	}
	if len(d.dropped) > 0 {
		result.AddWarning(newServersExtensionDroppedWarning(d.dropped))
	}
}

// statesSelf reports whether the document parsed holds is of a version that
// has $self, which is OAS 3.2 or later, as documentVersion reads it.
func statesSelf(parsed *parser.ParseResult) bool {
	return documentVersion(parsed) >= selfIntroduced
}

// joinedSelf is the $self the joined document keeps: the first document's,
// when version, the one the joined document declares, has $self. Below that,
// $self is no field of the first document, which is read as stating none, as
// a later document of such a version is.
func joinedSelf(first *parser.OAS3Document, version parser.OASVersion) string {
	if version < selfIntroduced {
		return ""
	}
	return first.Self
}

// checkSelf reports a $self the joined document does not keep. Below OAS 3.2
// the joined document has none, so one a document wrote is reported as a field
// the version does not define, unless a later OAS 3.2 document wrote it, which
// the WarnSelfDropped warning below reports instead.
//
// It also warns when a later document's $self differs from the one the
// joined document keeps. The later one is dropped, though relative references
// in its document were written against it. $self has that meaning from OAS 3.2
// on, so one of a document before OAS 3.2 that equals the kept one counts as
// none. One that differs is warned about in a join declaring OAS 3.2 or
// later, in words that say no reference was written against it. Either way,
// when the joined document keeps a $self, that document's relative references
// are warned about as those of a document with no $self are, since they too
// were written against its own location, in words that say its $self has no
// meaning rather than that it has none.
//
// A later document with no $self of its own resolved its relative references
// against its own location, and in the joined document they resolve against
// the kept $self, so it is warned about when it holds one. A later document
// of OAS 3.2 or later stating the same $self as the first is warned about the
// same way when that $self is relative, since a relative $self names a base
// only together with where each document was fetched from. The document is
// read for references only in those cases, so a join that keeps no $self
// pays nothing.
func (j *Joiner) checkSelf(joined, source *parser.OAS3Document, ctx documentContext, result *JoinResult) {
	states := statesSelf(ctx.result)
	if source.Self != "" && result.OASVersion < selfIntroduced && !states {
		j.withheld("$self", []string{source.Self}, "$.$self", selfIntroduced, ctx, result)
	}
	if ctx.docIndex == 0 {
		return
	}
	own := ""
	if states || (result.OASVersion >= selfIntroduced && source.Self != joined.Self) {
		own = source.Self
	}
	if own == joined.Self {
		if own == "" || isAbsoluteURI(own) {
			return
		}
		if example, count := relativeRefs(source); count > 0 {
			result.AddWarning(NewSameRelativeSelfWarning(example, count, own, sourceName(result.firstFilePath, 0), ctx.name()))
		}
		return
	}
	if own != "" {
		line, col := j.getLocation(ctx.filePath, "$.$self")
		if result.OASVersion < selfIntroduced {
			result.AddWarning(newSelfNotInVersionWarning(own, result.Version, ctx.name(), line, col))
			return
		}
		first := sourceName(result.firstFilePath, 0)
		if states {
			result.AddWarning(NewSelfDroppedWarning(own, joined.Self, first, ctx.name(), line, col))
			return
		}
		result.AddWarning(newMeaninglessSelfDroppedWarning(own, joined.Self, first, ctx.name(), line, col))
		if joined.Self == "" {
			return
		}
		if example, count := relativeRefs(source); count > 0 {
			result.AddWarning(newMeaninglessSelfRefsRebasedWarning(example, count, joined.Self, first, ctx.name()))
		}
		return
	}
	if example, count := relativeRefs(source); count > 0 {
		first := sourceName(result.firstFilePath, 0)
		if source.Self != "" {
			result.AddWarning(newMeaninglessSelfRefsRebasedWarning(example, count, joined.Self, first, ctx.name()))
			return
		}
		result.AddWarning(NewRelativeRefsRebasedWarning(example, count, joined.Self, first, ctx.name()))
	}
}

// isAbsoluteURI reports whether s is a URI reference with a scheme.
func isAbsoluteURI(s string) bool {
	parsed, err := uriref.Parse(s)
	return err == nil && parsed.Scheme != ""
}

// relativeRefs counts the $ref and operationRef values of doc that are
// relative: neither a reference into the document itself (one beginning "#")
// nor an absolute URI (one with a scheme). first is the earliest of them in
// sorted order. A value that is not a URI reference at all has no scheme to
// read, so it is counted. An externalValue or a $dynamicRef is not read. A $ref
// under a schema with its own $id, which resolves against that $id, is counted
// all the same, and so is one in a part of doc the join did not take, since doc
// is read as it was given.
func relativeRefs(doc *parser.OAS3Document) (first string, count int) {
	walkRefs(doc, func(ref *string) bool {
		if _, local := pathutil.CutRefPrefix(*ref, "#"); local {
			return true
		}
		if isAbsoluteURI(*ref) {
			return true
		}
		if count == 0 || *ref < first {
			first = *ref
		}
		count++
		return true
	})
	return first, count
}
