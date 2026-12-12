package joiner

import (
	"errors"

	"github.com/erraggy/oastools/internal/equalutil"
	"github.com/erraggy/oastools/internal/maputil"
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
	// withhold is a key that is not carried from any document, or empty.
	withhold string
}

var (
	rootExtensions       = extensionObject{section: sectionRootExtensions, label: "the document root"}
	componentsExtensions = extensionObject{section: sectionComponentsExtensions, label: "components", prefix: "components."}
)

// mergeExtensions merges the Extra map source holds on an object into target,
// which is nil until a document writes one. Extra holds the extensions and any
// other key the specification does not define, and both are merged alike. A
// key target lacks is added, a key with an equal value is left alone, and a key
// with a different value is a collision the extension strategy resolves. The
// key on.withhold is skipped. Each value placed is a copy, so the joined
// document shares nothing with an input. The collision handler is not
// consulted.
func (j *Joiner) mergeExtensions(target *map[string]any, source map[string]any, on extensionObject, ctx documentContext, result *JoinResult) error {
	if len(source) == 0 {
		return nil
	}
	withheld := false
	if on.withhold != "" {
		_, withheld = source[on.withhold]
	}
	if *target == nil && !withheld {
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

	for _, key := range maputil.SortedKeys(source) {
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
		leftSource := result.originOf(on.section, key).filePath
		path := on.prefix + key
		if err := j.handleCollision(key, on.section, strategy, leftSource, ctx.filePath); err != nil {
			var collision *CollisionError
			if errors.As(err, &collision) {
				collision.FirstPath, collision.SecondPath = path, path
				collision.FirstLine, collision.FirstColumn = j.getLocation(leftSource, "$."+path)
				collision.SecondLine, collision.SecondColumn = j.getLocation(ctx.filePath, "$."+path)
			}
			return err
		}
		line, col := j.getLocation(ctx.filePath, "$."+path)
		if j.shouldOverwrite(strategy) {
			place(key)
			result.AddWarning(NewExtensionCollisionWarning(key, on.label, path, "overwritten", leftSource, ctx.filePath, line, col))
		} else {
			result.AddWarning(NewExtensionCollisionWarning(key, on.label, path, "kept existing value", leftSource, ctx.filePath, line, col))
		}
	}
	return nil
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
			decision.dropped = append(decision.dropped, docs[i].SourcePath)
		}
	}
	return decision
}

// apply places the kept list in the joined root, copied, and reports the
// documents whose list it does not hold. The key is withheld from every merge,
// so no collision asks which document the list came from.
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

// statesSelf reports whether doc is of a version that has $self, which is OAS
// 3.2 or later. The version is the document's own, or that of the parse result
// it came in, for a document built in Go.
func statesSelf(doc *parser.OAS3Document, parsed *parser.ParseResult) bool {
	version := doc.OASVersion
	if version == parser.Unknown && parsed != nil {
		version = parsed.OASVersion
	}
	return version >= parser.OASVersion320
}

// joinedSelf is the $self the joined document keeps: the first document's,
// when the first document is of a version that has $self.
func joinedSelf(first *parser.OAS3Document, parsed *parser.ParseResult) string {
	if !statesSelf(first, parsed) {
		return ""
	}
	return first.Self
}

// checkSelf warns when a later document's $self differs from the one the
// joined document keeps. The later one is dropped, though relative references
// in its document were written against it. $self has that meaning from OAS 3.2
// on, so an earlier document is not warned about.
func (j *Joiner) checkSelf(joined, source *parser.OAS3Document, ctx documentContext, result *JoinResult) {
	if source.Self == "" || source.Self == joined.Self || !statesSelf(source, ctx.result) {
		return
	}
	line, col := j.getLocation(ctx.filePath, "$.$self")
	result.AddWarning(NewSelfDroppedWarning(source.Self, joined.Self, result.firstFilePath, ctx.filePath, line, col))
}
