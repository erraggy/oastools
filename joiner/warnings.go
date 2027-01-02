package joiner

import (
	"fmt"
	"strings"

	"github.com/erraggy/oastools/internal/serverurl"
	"github.com/erraggy/oastools/internal/severity"
	"github.com/erraggy/oastools/internal/stringutil"
	"github.com/erraggy/oastools/parser"
)

// WarningCategory identifies the type of warning.
type WarningCategory string

const (
	// WarnVersionMismatch indicates documents have different minor versions.
	WarnVersionMismatch WarningCategory = "version_mismatch"
	// WarnPathCollision indicates a path collision was resolved.
	WarnPathCollision WarningCategory = "path_collision"
	// WarnSchemaCollision indicates a schema/definition collision was resolved.
	WarnSchemaCollision WarningCategory = "schema_collision"
	// WarnComponentCollision indicates a collision in a map of components other
	// than schemas was resolved, such as two parameters or two security schemes.
	WarnComponentCollision WarningCategory = "component_collision"
	// WarnWebhookCollision indicates a webhook collision was resolved.
	WarnWebhookCollision WarningCategory = "webhook_collision"
	// WarnSchemaRenamed indicates a schema was renamed due to collision.
	WarnSchemaRenamed WarningCategory = "schema_renamed"
	// WarnSchemaDeduplicated indicates a schema was deduplicated.
	WarnSchemaDeduplicated WarningCategory = "schema_deduplicated"
	// WarnNamespacePrefixed indicates a namespace prefix was applied.
	WarnNamespacePrefixed WarningCategory = "namespace_prefixed"
	// WarnMetadataOverride indicates the first document has no paths, so what it
	// says about where paths are served was replaced by what the documents with
	// paths say.
	WarnMetadataOverride WarningCategory = "metadata_override"
	// WarnPathPrefixFolded indicates a document's basePath or server path became
	// part of its path keys, because the documents are served under different
	// prefixes.
	WarnPathPrefixFolded WarningCategory = "path_prefix_folded"
	// WarnServersPerPath indicates the documents name different servers, so each
	// path item states its own document's.
	WarnServersPerPath WarningCategory = "servers_per_path"
	// WarnSchemesPerOperation indicates the documents name different schemes, so
	// each operation states its own document's (OAS 2.0).
	WarnSchemesPerOperation WarningCategory = "schemes_per_operation"
	// WarnSemanticDedup indicates semantic deduplication summary.
	WarnSemanticDedup WarningCategory = "semantic_dedup"
	// WarnGenericSourceName indicates a document has a generic or empty source name.
	// This makes collision reports less useful for identifying which document caused the collision.
	WarnGenericSourceName WarningCategory = "generic_source_name"
	// WarnHandlerError indicates a collision handler returned an error.
	WarnHandlerError WarningCategory = "handler_error"
	// WarnHandlerResolution indicates a collision handler resolved with a message.
	WarnHandlerResolution WarningCategory = "handler_resolution"
	// WarnExtensionCollision indicates two documents gave a specification
	// extension on the document root or on components different values.
	WarnExtensionCollision WarningCategory = "extension_collision"
	// WarnSelfDropped indicates a later document's $self differs from the
	// joined document's and was dropped.
	WarnSelfDropped WarningCategory = "self_dropped"
	// WarnRelativeRefsRebased indicates a later document holds relative
	// references that the $self the join keeps from the first document gives
	// another base: the document has no OAS 3.2 $self of its own (one written
	// by a document before OAS 3.2 is none), or states the same relative one.
	// A join that keeps no $self gives no such warning.
	WarnRelativeRefsRebased WarningCategory = "relative_refs_rebased"
	// WarnUnrecognizedKeysDropped indicates a document's root or components
	// held keys that are neither defined by the specification nor extensions
	// (beginning "x-"), which the joined document does not carry.
	WarnUnrecognizedKeysDropped WarningCategory = "unrecognized_keys_dropped"
	// WarnServersExtensionDropped indicates the root x-servers of an OAS 2.0
	// document was not kept: the joined root keeps it only from the documents
	// with paths, when they all state one list and the join moved neither a
	// path key nor schemes.
	WarnServersExtensionDropped WarningCategory = "servers_extension_dropped"
	// WarnPathServersDropped indicates an x-servers list on a path item or an
	// operation of an OAS 2.0 document was not kept: the join made the
	// document's basePath part of the path key, and the list could not follow
	// it, which takes a list of Server Objects where the basePath can be taken
	// off the end of the path of every url.
	WarnPathServersDropped WarningCategory = "path_servers_dropped"
	// WarnOverlayAction indicates an action of a pre-join, per-document or
	// post-join overlay was skipped (its target matched no node, or it
	// failed), or a null in its update left an object or a list as it was.
	WarnOverlayAction WarningCategory = "overlay_action"
	// WarnFieldNotInVersion indicates a document wrote a field the joined
	// document's OAS version does not define, which the joined document does
	// not carry: a field of the root (such as webhooks, jsonSchemaDialect or
	// $self), of info, of a license, of a server or of a tag. It is also given
	// for the references a document holds into webhooks the joined document
	// does not carry, which name nothing in it. The package documentation
	// lists the fields, under "Documents of Different Versions".
	WarnFieldNotInVersion WarningCategory = "field_not_in_version"
	// WarnFieldBeyondVersion indicates the joined document carries
	// components.pathItems or components.mediaTypes, which its OAS version
	// does not define. Such a map is carried whole, since any entry may be the
	// target of a $ref. The message names the first ten entries in sorted
	// order and counts the rest, and Context["names"] holds every entry.
	WarnFieldBeyondVersion WarningCategory = "field_beyond_version"
	// WarnDialectChanged indicates a later document's schemas are read in the
	// joined document against another dialect than their own: its
	// jsonSchemaDialect differs from the one the joined document keeps from the
	// first document and was dropped, or it states none and the first's now
	// governs them.
	WarnDialectChanged WarningCategory = "dialect_changed"
)

// contextFirstFile and contextSecondFile are the Context keys naming the
// document that wrote a value first and the later one a warning concerns.
const (
	contextFirstFile  = "first_file"
	contextSecondFile = "second_file"
)

// JoinWarning represents a structured warning from the joiner package.
// It provides detailed context about non-fatal issues encountered during document joining.
type JoinWarning struct {
	// Category identifies the type of warning.
	Category WarningCategory
	// Path is the JSON path to the affected element.
	Path string
	// Message is a human-readable description.
	Message string
	// SourceFile names the document that triggered the warning: its source
	// path, or when it was given none, "document N", N being its position
	// among the documents joined, counted from 0. It is empty for a warning
	// that concerns no one input document, such as one about the joined
	// document as a whole or about an action of a post-join overlay.
	SourceFile string
	// Line is the 1-based line number (0 if unknown).
	Line int
	// Column is the 1-based column number (0 if unknown).
	Column int
	// Severity indicates warning severity (default: SeverityWarning).
	Severity severity.Severity
	// Context provides additional details.
	Context map[string]any
}

// String returns a formatted warning message.
// For most warnings, Context is included in Message via the constructor functions.
// This method returns just the Message for simplicity and backward compatibility.
func (w *JoinWarning) String() string {
	return w.Message
}

// HasLocation returns true if source location information is available.
func (w *JoinWarning) HasLocation() bool {
	return w.Line > 0
}

// Location returns an IDE-friendly location string.
func (w *JoinWarning) Location() string {
	if w.Line == 0 {
		if w.Path != "" {
			return w.Path
		}
		return w.SourceFile
	}
	if w.SourceFile != "" {
		if w.Column > 0 {
			return fmt.Sprintf("%s:%d:%d", w.SourceFile, w.Line, w.Column)
		}
		return fmt.Sprintf("%s:%d", w.SourceFile, w.Line)
	}
	if w.Column > 0 {
		return fmt.Sprintf("%d:%d", w.Line, w.Column)
	}
	return fmt.Sprintf("%d", w.Line)
}

// NewPathCollisionWarning creates a warning for path collisions.
func NewPathCollisionWarning(path, resolution, firstFile, secondFile string, line, col int) *JoinWarning {
	return &JoinWarning{
		Category:   WarnPathCollision,
		Path:       fmt.Sprintf("paths.%s", path),
		Message:    fmt.Sprintf("path '%s' %s: %s -> %s", stringutil.QuotedPath(path), resolution, firstFile, secondFile),
		SourceFile: secondFile,
		Line:       line,
		Column:     col,
		Severity:   severity.SeverityWarning,
		Context: map[string]any{
			contextFirstFile:  firstFile,
			contextSecondFile: secondFile,
			"resolution":      resolution,
		},
	}
}

// NewComponentCollisionWarning creates a warning for a collision in a map of
// components other than schemas. section is where the map is written, such as
// "components.parameters".
func NewComponentCollisionWarning(name, resolution, section, firstFile, secondFile string, line, col int) *JoinWarning {
	return &JoinWarning{
		Category:   WarnComponentCollision,
		Path:       fmt.Sprintf("%s.%s", section, name),
		Message:    fmt.Sprintf("%s '%s' %s: %s -> %s", section, stringutil.QuotedPath(name), resolution, firstFile, secondFile),
		SourceFile: secondFile,
		Line:       line,
		Column:     col,
		Severity:   severity.SeverityWarning,
		Context: map[string]any{
			contextKeySection: section,
			contextFirstFile:  firstFile,
			contextSecondFile: secondFile,
			"resolution":      resolution,
		},
	}
}

// NewWebhookCollisionWarning creates a warning for webhook collisions.
func NewWebhookCollisionWarning(webhookName, resolution, firstFile, secondFile string, line, col int) *JoinWarning {
	return &JoinWarning{
		Category:   WarnWebhookCollision,
		Path:       fmt.Sprintf("webhooks.%s", webhookName),
		Message:    fmt.Sprintf("webhook '%s' %s: %s -> %s", stringutil.QuotedPath(webhookName), resolution, firstFile, secondFile),
		SourceFile: secondFile,
		Line:       line,
		Column:     col,
		Severity:   severity.SeverityWarning,
		Context: map[string]any{
			contextFirstFile:  firstFile,
			contextSecondFile: secondFile,
			"resolution":      resolution,
		},
	}
}

// NewExtensionCollisionWarning creates a warning for a key two documents gave
// different values on an object whose Extra the join merges. object names where
// the key is written: "the document root" or "components". path is the key's
// dot-joined path.
func NewExtensionCollisionWarning(key, object, path, resolution, firstFile, secondFile string, line, col int) *JoinWarning {
	return &JoinWarning{
		Category:   WarnExtensionCollision,
		Path:       path,
		Message:    fmt.Sprintf("extension '%s' on %s %s: %s -> %s", stringutil.QuotedPath(key), object, resolution, firstFile, secondFile),
		SourceFile: secondFile,
		Line:       line,
		Column:     col,
		Severity:   severity.SeverityWarning,
		Context: map[string]any{
			"object":          object,
			"key":             key,
			contextFirstFile:  firstFile,
			contextSecondFile: secondFile,
			"resolution":      resolution,
		},
	}
}

// serversExtension is the extension in which an OAS 2.0 document converted
// from OAS 3.x keeps a servers list, on the root, a path item or an operation.
const serversExtension = serverurl.Extension

// newPathServersDroppedWarning reports the x-servers lists of sourceFile that a
// fold of prefix into its path keys leaves out. objects names each path item or
// operation holding one, by its dot-joined path under the key the document
// wrote, in sorted order.
func newPathServersDroppedWarning(sourceFile, prefix string, objects []string) *JoinWarning {
	quoted := make([]string, len(objects))
	for i, object := range objects {
		quoted[i] = stringutil.QuotedPath(object)
	}
	quotedPrefix := stringutil.QuotedPath(prefix)
	verb, keys, lists := "is", "key", "list"
	if len(objects) != 1 {
		verb, keys, lists = "are", "keys", "lists"
	}
	return &JoinWarning{
		Category: WarnPathServersDropped,
		Path:     objects[0],
		Message: fmt.Sprintf("%s on %s of %s %s not kept: %s is now part of the path %s, and the %s cannot follow it, "+
			"which takes a list of Server Objects where %s can be taken off the end of the path of every url",
			serversExtension, strings.Join(quoted, ", "), sourceFile, verb, quotedPrefix, keys, lists, quotedPrefix),
		SourceFile: sourceFile,
		Severity:   severity.SeverityWarning,
		Context:    map[string]any{"prefix": prefix, "objects": objects},
	}
}

// newServersExtensionDroppedWarning reports that the joined root does not hold
// the root x-servers the named documents wrote.
func newServersExtensionDroppedWarning(documents []string) *JoinWarning {
	return &JoinWarning{
		Category: WarnServersExtensionDropped,
		Path:     serversExtension,
		Message: fmt.Sprintf("%s on the document root of %s is not kept: the joined document keeps %s only from the "+
			"documents with paths, and only when every one of them states the same list and the join leaves where "+
			"they are served as written", serversExtension, strings.Join(documents, ", "), serversExtension),
		SourceFile: documents[0],
		Severity:   severity.SeverityWarning,
		Context:    map[string]any{"documents": documents},
	}
}

// NewSelfDroppedWarning creates a warning for a later document's $self that
// differs from the one the joined document keeps, which is kept and is the
// first document's (empty when it declares none).
func NewSelfDroppedWarning(dropped, kept, firstFile, secondFile string, line, col int) *JoinWarning {
	return selfDroppedWarning("relative references in "+secondFile+" were written against the one dropped",
		dropped, kept, firstFile, secondFile, line, col)
}

// selfDroppedWarning is a WarnSelfDropped warning for dropped, the $self of
// secondFile, which differs from kept, the one the joined document keeps from
// firstFile (empty when it declares none). consequence says what the drop
// means for secondFile's relative references.
func selfDroppedWarning(consequence, dropped, kept, firstFile, secondFile string, line, col int) *JoinWarning {
	keptText := "no $self"
	if kept != "" {
		keptText = "'" + stringutil.QuotedPath(kept) + "'"
	}
	return &JoinWarning{
		Category: WarnSelfDropped,
		Path:     "$self",
		Message: fmt.Sprintf("$self '%s' of %s dropped: the joined document keeps %s from %s, and %s",
			stringutil.QuotedPath(dropped), secondFile, keptText, firstFile, consequence),
		SourceFile: secondFile,
		Line:       line,
		Column:     col,
		Severity:   severity.SeverityWarning,
		Context: map[string]any{
			"dropped":         dropped,
			"kept":            kept,
			contextFirstFile:  firstFile,
			contextSecondFile: secondFile,
		},
	}
}

// newMeaninglessSelfDroppedWarning reports that dropped, the $self of
// secondFile, differs from kept, the one the joined document keeps from
// firstFile (empty when it declares none), and is not kept. secondFile declares
// a version before the one that introduced $self, so the message says that no
// relative reference in it was written against dropped, where
// NewSelfDroppedWarning says they were.
func newMeaninglessSelfDroppedWarning(dropped, kept, firstFile, secondFile string, line, col int) *JoinWarning {
	w := selfDroppedWarning(fmt.Sprintf("%s declares a version before OpenAPI %s, where $self has no meaning, so no "+
		"relative reference in it was written against the one dropped", secondFile, selfIntroduced),
		dropped, kept, firstFile, secondFile, line, col)
	w.Context["introduced_in"] = selfIntroduced.String()
	return w
}

// newSelfNotInVersionWarning reports that dropped, the $self of secondFile, a
// document of a version that has $self, is not kept because declared, the
// version the joined document declares, has none.
func newSelfNotInVersionWarning(dropped, declared, secondFile string, line, col int) *JoinWarning {
	return &JoinWarning{
		Category: WarnSelfDropped,
		Path:     "$self",
		Message: fmt.Sprintf("$self '%s' of %s dropped: the joined document declares OpenAPI %s, which has no $self "+
			"(introduced in OpenAPI %s), and relative references in %s were written against the one dropped",
			stringutil.QuotedPath(dropped), secondFile, declared, selfIntroduced, secondFile),
		SourceFile: secondFile,
		Line:       line,
		Column:     col,
		Severity:   severity.SeverityWarning,
		Context: map[string]any{
			"dropped":          dropped,
			"kept":             "",
			"declared_version": declared,
			"introduced_in":    selfIntroduced.String(),
			contextSecondFile:  secondFile,
		},
	}
}

// newWebhookRefsWarning reports that sourceFile holds count references into
// its webhooks, the first in sorted order being example, which name nothing
// in the joined document, since declared, the version it declares, has no
// webhooks.
func newWebhookRefsWarning(example string, count int, declared, sourceFile string) *JoinWarning {
	refs := fmt.Sprintf("reference '%s' in %s names", stringutil.QuotedPath(example), sourceFile)
	if count != 1 {
		refs = fmt.Sprintf("%d references in %s (the first is '%s') name", count, sourceFile, stringutil.QuotedPath(example))
	}
	return &JoinWarning{
		Category: WarnFieldNotInVersion,
		Path:     "webhooks",
		Message: fmt.Sprintf("%s nothing in the joined document: it declares OpenAPI %s, which has no webhooks "+
			"(introduced in OpenAPI %s), so the webhooks of %s are not kept", refs, declared, webhooksIntroduced, sourceFile),
		SourceFile: sourceFile,
		Severity:   severity.SeverityWarning,
		Context: map[string]any{
			"example":          example,
			"count":            count,
			"declared_version": declared,
			"introduced_in":    webhooksIntroduced.String(),
		},
	}
}

// newFieldBeyondVersionWarning reports that the joined document keeps names,
// the entries of field, a components map, though declared, the version it
// declares, comes before introduced, which defines the map.
func newFieldBeyondVersionWarning(field string, names []string, declared string, introduced parser.OASVersion) *JoinWarning {
	return &JoinWarning{
		Category: WarnFieldBeyondVersion,
		Path:     field,
		Message: fmt.Sprintf("the joined document keeps %s %s, so that a $ref to one still names it, though it "+
			"declares OpenAPI %s, which has no %s (introduced in OpenAPI %s)",
			field, boundedList(names), declared, field, introduced),
		Severity: severity.SeverityWarning,
		Context: map[string]any{
			"names":            names,
			"declared_version": declared,
			"introduced_in":    introduced.String(),
		},
	}
}

// NewRelativeRefsRebasedWarning creates a warning for a later document that has
// no $self of its own and holds count relative references ($ref or
// operationRef values, counted as the joiner's relativeRefs counts them), which
// in the joined document resolve against kept, the $self the joined document
// keeps from firstFile. example is the first of them in sorted order.
func NewRelativeRefsRebasedWarning(example string, count int, kept, firstFile, secondFile string) *JoinWarning {
	refs, pronoun := relativeRefsPhrase(example, count, "now resolves", "now resolve")
	return relativeRefsWarning(fmt.Sprintf("%s has no $self of its own, so its %s against the $self '%s' the joined "+
		"document keeps from %s: resolve or rebase %s before joining", secondFile, refs, stringutil.QuotedPath(kept), firstFile, pronoun),
		example, count, kept, firstFile, secondFile)
}

// newMeaninglessSelfRefsRebasedWarning is NewRelativeRefsRebasedWarning for a
// later document that wrote a $self its version does not define, whether the
// one kept or another: its relative references were written against its own
// location all the same.
func newMeaninglessSelfRefsRebasedWarning(example string, count int, kept, firstFile, secondFile string) *JoinWarning {
	refs, pronoun := relativeRefsPhrase(example, count, "now resolves", "now resolve")
	return relativeRefsWarning(fmt.Sprintf("the $self of %s has no meaning before OpenAPI %s, so its %s against the "+
		"$self '%s' the joined document keeps from %s: resolve or rebase %s before joining",
		secondFile, selfIntroduced, refs, stringutil.QuotedPath(kept), firstFile, pronoun),
		example, count, kept, firstFile, secondFile)
}

// NewSameRelativeSelfWarning creates a warning for a later document that states
// the same relative $self as the first document, self, and holds count
// relative references (counted as NewRelativeRefsRebasedWarning counts them).
// A relative $self names a base only together with where its document was
// fetched from, which the join cannot know, so those references may resolve
// elsewhere in the joined document. example is the first of them in sorted
// order.
func NewSameRelativeSelfWarning(example string, count int, self, firstFile, secondFile string) *JoinWarning {
	refs, pronoun := relativeRefsPhrase(example, count, "may resolve", "may resolve")
	return relativeRefsWarning(fmt.Sprintf("%s states the same relative $self '%s' as %s, which names a base only "+
		"with where each document was fetched from, so its %s elsewhere in the joined document: resolve or rebase "+
		"%s before joining", secondFile, stringutil.QuotedPath(self), firstFile, refs, pronoun),
		example, count, self, firstFile, secondFile)
}

// relativeRefsPhrase names count relative references by example, followed by
// one of the verbs, and returns the pronoun that refers back to them.
func relativeRefsPhrase(example string, count int, verbOne, verbMany string) (refs, pronoun string) {
	example = stringutil.QuotedPath(example)
	if count == 1 {
		return fmt.Sprintf("relative reference '%s' %s", example, verbOne), "it"
	}
	return fmt.Sprintf("%d relative references (the first is '%s') %s", count, example, verbMany), "them"
}

// relativeRefsWarning is a WarnRelativeRefsRebased warning with message about
// secondFile's relative references, whose base is kept, from firstFile.
func relativeRefsWarning(message, example string, count int, kept, firstFile, secondFile string) *JoinWarning {
	return &JoinWarning{
		Category:   WarnRelativeRefsRebased,
		Path:       "$self",
		Message:    message,
		SourceFile: secondFile,
		Severity:   severity.SeverityWarning,
		Context: map[string]any{
			"example":         example,
			"count":           count,
			"kept":            kept,
			contextFirstFile:  firstFile,
			contextSecondFile: secondFile,
		},
	}
}

// NewUnrecognizedKeysDroppedWarning creates a warning for the keys, in sorted
// order, that sourceFile wrote on object ("the document root" or "components")
// and the joined document does not carry, since none of them is a
// specification extension. path is the dot-joined path of the first key, and
// line and col its location.
func NewUnrecognizedKeysDroppedWarning(keys []string, object, path, sourceFile string, line, col int) *JoinWarning {
	noun, verb := "key", "is"
	if len(keys) != 1 {
		noun, verb = "keys", "are"
	}
	return &JoinWarning{
		Category: WarnUnrecognizedKeysDropped,
		Path:     path,
		Message: fmt.Sprintf("unrecognized %s %s on %s of %s %s not kept: the joined document carries only "+
			"specification extensions (keys beginning x-)", noun, quotedList(keys), object, sourceFile, verb),
		SourceFile: sourceFile,
		Line:       line,
		Column:     col,
		Severity:   severity.SeverityWarning,
		Context: map[string]any{
			"keys":   keys,
			"object": object,
		},
	}
}

// fieldNotInVersion describes what a WarnFieldNotInVersion warning reports.
type fieldNotInVersion struct {
	// subject names what is not kept, as the start of the message
	// ("webhooks 'ping'", "summary and kind on tag 'pets'"), and plural says
	// whether it takes "are".
	subject string
	plural  bool
	// missing names what the declared version has no place for.
	missing string
	// path is the dot-joined path in sourceFile of what the warning is placed
	// at: the field itself for a field of the root or of info or a license
	// ("webhooks", "info.summary"), and the first object the message names
	// for a field of the objects of a list ("tags[1]"). names lists everything
	// the warning is about, in the message's order: the entries of a map, the
	// value of a root field, the field of info or a license, or the objects of
	// a list (a tag's name, a server's url). The message names the first
	// namedInMessage of them and counts the rest.
	path       string
	names      []string
	sourceFile string
	// declared is the version the joined document declares, as written, and
	// introduced the first version defining what is not kept.
	declared     string
	introduced   parser.OASVersion
	line, column int
}

// newFieldNotInVersionWarning creates a WarnFieldNotInVersion warning.
func newFieldNotInVersionWarning(f fieldNotInVersion) *JoinWarning {
	verb := "is"
	if f.plural {
		verb = "are"
	}
	return &JoinWarning{
		Category: WarnFieldNotInVersion,
		Path:     f.path,
		Message: fmt.Sprintf("%s of %s %s not kept: the joined document declares OpenAPI %s, which has no %s "+
			"(introduced in OpenAPI %s)", f.subject, f.sourceFile, verb, f.declared, f.missing, f.introduced),
		SourceFile: f.sourceFile,
		Line:       f.line,
		Column:     f.column,
		Severity:   severity.SeverityWarning,
		Context: map[string]any{
			"names":            f.names,
			"declared_version": f.declared,
			"introduced_in":    f.introduced.String(),
		},
	}
}

// quotedList quotes each name, a long one in part, and separates them with
// commas.
func quotedList(names []string) string {
	quoted := make([]string, len(names))
	for i, name := range names {
		quoted[i] = "'" + stringutil.QuotedPath(name) + "'"
	}
	return strings.Join(quoted, ", ")
}

// newSchemesNotStatedWarning reports the paths of sourceFile, in sorted order,
// whose operations could not be given its schemes: each path item is a $ref to
// one outside the document's paths, which holds the operations.
func newSchemesNotStatedWarning(sourceFile string, schemes, keys []string) *JoinWarning {
	where := "path " + quotedList(keys) + ", since it is"
	if len(keys) != 1 {
		where = "paths " + quotedList(keys) + ", since each is"
	}
	quoted := make([]string, len(schemes))
	for i, scheme := range schemes {
		quoted[i] = stringutil.QuotedPath(scheme)
	}
	return &JoinWarning{
		Category: WarnSchemesPerOperation,
		Path:     "schemes",
		Message: fmt.Sprintf("the schemes of %s (%s) are not stated on the operations of %s a $ref to a path item outside the document's paths: "+
			"those operations are served over the scheme the joined document is fetched with",
			sourceFile, strings.Join(quoted, ", "), where),
		SourceFile: sourceFile,
		Severity:   severity.SeverityWarning,
		Context:    map[string]any{"schemes": schemes, "paths": keys},
	}
}

// NewSchemaCollisionWarning creates a warning for schema/definition collisions.
func NewSchemaCollisionWarning(schemaName, resolution, section, firstFile, secondFile string, line, col int) *JoinWarning {
	return &JoinWarning{
		Category:   WarnSchemaCollision,
		Path:       fmt.Sprintf("%s.%s", section, schemaName),
		Message:    fmt.Sprintf("%s '%s' %s: source %s", section, stringutil.QuotedPath(schemaName), resolution, secondFile),
		SourceFile: secondFile,
		Line:       line,
		Column:     col,
		Severity:   severity.SeverityWarning,
		Context: map[string]any{
			contextKeySection: section,
			contextFirstFile:  firstFile,
			contextSecondFile: secondFile,
			"resolution":      resolution,
		},
	}
}

// NewSchemaRenamedWarning creates a warning when a schema is renamed.
//
// sourceFile names the document the renamed schema came from. For keptOriginal
// (rename-left) that is the document already in the join, not the incoming one.
func NewSchemaRenamedWarning(originalName, newName, section, sourceFile string, line, col int, keptOriginal bool) *JoinWarning {
	msg := fmt.Sprintf("%s '%s' from %s renamed to '%s'", section, stringutil.QuotedPath(originalName), sourceFile, stringutil.QuotedPath(newName))
	if keptOriginal {
		msg += " (incoming document takes the original name)"
	}
	return &JoinWarning{
		Category:   WarnSchemaRenamed,
		Path:       fmt.Sprintf("%s.%s", section, originalName),
		Message:    msg,
		SourceFile: sourceFile,
		Line:       line,
		Column:     col,
		Severity:   severity.SeverityInfo,
		Context: map[string]any{
			"original_name":   originalName,
			"new_name":        newName,
			contextKeySection: section,
			"kept_original":   keptOriginal,
		},
	}
}

// NewSchemaDedupWarning creates a warning for schema deduplication.
func NewSchemaDedupWarning(schemaName, section, sourceFile string, line, col int) *JoinWarning {
	return &JoinWarning{
		Category:   WarnSchemaDeduplicated,
		Path:       fmt.Sprintf("%s.%s", section, schemaName),
		Message:    fmt.Sprintf("%s '%s' deduplicated (structurally equivalent): %s", section, stringutil.QuotedPath(schemaName), sourceFile),
		SourceFile: sourceFile,
		Line:       line,
		Column:     col,
		Severity:   severity.SeverityInfo,
		Context: map[string]any{
			contextKeySection: section,
		},
	}
}

// NewNamespacePrefixWarning creates a warning when a namespace prefix is applied.
func NewNamespacePrefixWarning(originalName, newName, section, sourceFile string, line, col int) *JoinWarning {
	return &JoinWarning{
		Category:   WarnNamespacePrefixed,
		Path:       fmt.Sprintf("%s.%s", section, originalName),
		Message:    fmt.Sprintf("%s '%s' prefixed to '%s' (namespace prefix from %s)", section, stringutil.QuotedPath(originalName), stringutil.QuotedPath(newName), sourceFile),
		SourceFile: sourceFile,
		Line:       line,
		Column:     col,
		Severity:   severity.SeverityInfo,
		Context: map[string]any{
			"original_name":   originalName,
			"new_name":        newName,
			contextKeySection: section,
		},
	}
}

// NewVersionMismatchWarning creates a warning for version mismatches.
func NewVersionMismatchWarning(file1, version1, file2, version2, targetVersion string) *JoinWarning {
	return &JoinWarning{
		Category: WarnVersionMismatch,
		Message: fmt.Sprintf(
			"joining documents with different minor versions: %s (%s) and %s (%s). Result will use version %s",
			file1, version1, file2, version2, targetVersion),
		Severity: severity.SeverityWarning,
		Context: map[string]any{
			"file1":          file1,
			"version1":       version1,
			"file2":          file2,
			"version2":       version2,
			"target_version": targetVersion,
		},
	}
}

const (
	// sectionSchema and sectionDefinition name the schema container a warning
	// concerns, spelled the way the document's OAS version does.
	sectionSchema     = "schema"
	sectionDefinition = "definition"

	// contextKeySection is the JoinWarning.Context key carrying that name.
	contextKeySection = "section"
)

// NewSemanticDedupSummaryWarning creates a summary warning for semantic deduplication.
func NewSemanticDedupSummaryWarning(count int, section string) *JoinWarning {
	return &JoinWarning{
		Category: WarnSemanticDedup,
		Message:  fmt.Sprintf("semantic deduplication: consolidated %d duplicate %s(s)", count, section),
		Severity: severity.SeverityInfo,
		Context: map[string]any{
			"count":           count,
			contextKeySection: section,
		},
	}
}

// NewSemanticDedupPointerSummaryWarning creates a summary warning for semantic
// deduplication under DeduplicationModePointer, where the consolidated names are
// kept as references to the survivor rather than removed.
func NewSemanticDedupPointerSummaryWarning(count int, section string) *JoinWarning {
	return &JoinWarning{
		Category: WarnSemanticDedup,
		Message: fmt.Sprintf("semantic deduplication: consolidated %d duplicate %s(s) into references to their surviving name",
			count, section),
		Severity: severity.SeverityInfo,
		Context: map[string]any{
			"count":           count,
			contextKeySection: section,
			"mode":            string(DeduplicationModePointer),
		},
	}
}

// IsGenericSourceName returns true if the source path appears to be a generic
// parser-generated name rather than a meaningful identifier.
// Generic names include empty strings and default names like "ParseBytes.yaml".
func IsGenericSourceName(sourcePath string) bool {
	if sourcePath == "" {
		return true
	}
	genericPrefixes := []string{
		"ParseBytes.",
		"ParseReader.",
	}
	for _, prefix := range genericPrefixes {
		if strings.HasPrefix(sourcePath, prefix) {
			return true
		}
	}
	return false
}

// NewGenericSourceNameWarning creates a warning when a document has a generic source name.
// This helps users identify that collision reports may be unclear and guides them to set
// meaningful source names using ParseResult.SourcePath.
func NewGenericSourceNameWarning(sourcePath string, docIndex int) *JoinWarning {
	var msg string
	if sourcePath == "" {
		msg = fmt.Sprintf("document %d has empty source name - collision reports will be unclear. "+
			"Set ParseResult.SourcePath to a meaningful identifier before joining", docIndex)
	} else {
		msg = fmt.Sprintf("document %d has generic source name '%s' - collision reports may be unclear. "+
			"Set ParseResult.SourcePath to a meaningful identifier (e.g., service name) before joining", docIndex, sourcePath)
	}
	return &JoinWarning{
		Category:   WarnGenericSourceName,
		Message:    msg,
		SourceFile: sourcePath,
		Severity:   severity.SeverityInfo,
		Context: map[string]any{
			"doc_index":   docIndex,
			"source_path": sourcePath,
		},
	}
}

// NewHandlerErrorWarning creates a warning when a collision handler returns an error.
func NewHandlerErrorWarning(jsonPath, message, source string, line, col int) *JoinWarning {
	return &JoinWarning{
		Category:   WarnHandlerError,
		Path:       jsonPath,
		Message:    message,
		SourceFile: source,
		Line:       line,
		Column:     col,
		Severity:   severity.SeverityWarning,
	}
}

// NewHandlerResolutionWarning creates a warning when a handler provides a resolution message.
func NewHandlerResolutionWarning(jsonPath, message, source string, line, col int) *JoinWarning {
	return &JoinWarning{
		Category:   WarnHandlerResolution,
		Path:       jsonPath,
		Message:    message,
		SourceFile: source,
		Line:       line,
		Column:     col,
		Severity:   severity.SeverityInfo,
	}
}

// JoinWarnings is a collection of JoinWarning.
type JoinWarnings []*JoinWarning

// Strings returns warning messages for backward compatibility.
func (ws JoinWarnings) Strings() []string {
	result := make([]string, len(ws))
	for i, w := range ws {
		if w == nil {
			continue
		}
		result[i] = w.String()
	}
	return result
}

// ByCategory filters warnings by category.
func (ws JoinWarnings) ByCategory(cat WarningCategory) JoinWarnings {
	var result JoinWarnings
	for _, w := range ws {
		if w.Category == cat {
			result = append(result, w)
		}
	}
	return result
}

// BySeverity filters warnings by severity.
func (ws JoinWarnings) BySeverity(sev severity.Severity) JoinWarnings {
	var result JoinWarnings
	for _, w := range ws {
		if w.Severity == sev {
			result = append(result, w)
		}
	}
	return result
}

// Summary returns a formatted summary of warnings.
func (ws JoinWarnings) Summary() string {
	if len(ws) == 0 {
		return ""
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "%d warning(s):\n", len(ws))
	for _, w := range ws {
		sb.WriteString("  - ")
		sb.WriteString(w.String())
		sb.WriteString("\n")
	}
	return strings.TrimSuffix(sb.String(), "\n")
}
