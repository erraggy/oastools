package joiner

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"text/template"

	"github.com/erraggy/oastools/internal/fileutil"
	"github.com/erraggy/oastools/internal/issuecap"
	"github.com/erraggy/oastools/internal/parseerrors"
	"github.com/erraggy/oastools/internal/stringutil"
	"github.com/erraggy/oastools/internal/yamlutil"
	"github.com/erraggy/oastools/parser"
)

// joinerLogger is used for warnings in joiner functions.
// Tests can replace this with a discard logger to suppress expected warnings.
var joinerLogger = slog.Default()

// CollisionStrategy defines how to handle collisions when merging documents
type CollisionStrategy string

const (
	// StrategyAcceptLeft keeps values from the first document when collisions occur
	StrategyAcceptLeft CollisionStrategy = "accept-left"
	// StrategyAcceptRight keeps values from the last document when collisions occur (overwrites)
	StrategyAcceptRight CollisionStrategy = "accept-right"
	// StrategyFailOnCollision returns an error if any collision is detected
	StrategyFailOnCollision CollisionStrategy = "fail"
	// StrategyFailOnPaths fails only on path collisions, allows schema/component collisions
	StrategyFailOnPaths CollisionStrategy = "fail-on-paths"
	// StrategyRenameLeft keeps the right-side schema and renames the left-side schema
	StrategyRenameLeft CollisionStrategy = "rename-left"
	// StrategyRenameRight keeps the left-side schema and renames the right-side schema
	StrategyRenameRight CollisionStrategy = "rename-right"
	// StrategyDeduplicateEquivalent uses semantic comparison to deduplicate structurally identical schemas
	StrategyDeduplicateEquivalent CollisionStrategy = "deduplicate"
	// StrategyDeduplicateOrRename renames the incoming schema, then drops the
	// rename again for every colliding schema that turns out to be
	// interchangeable. A collision never fails the join, and a schema is only
	// renamed when it genuinely differs.
	//
	// Unlike StrategyDeduplicateEquivalent the verdict is not reached at the
	// collision. See collapseDeferredRenames for what runs instead, and when.
	StrategyDeduplicateOrRename CollisionStrategy = "deduplicate-or-rename"
)

// ValidStrategies returns all valid collision strategy strings
func ValidStrategies() []string {
	return []string{
		string(StrategyAcceptLeft),
		string(StrategyAcceptRight),
		string(StrategyFailOnCollision),
		string(StrategyFailOnPaths),
		string(StrategyRenameLeft),
		string(StrategyRenameRight),
		string(StrategyDeduplicateEquivalent),
		string(StrategyDeduplicateOrRename),
	}
}

// IsValidStrategy checks if a strategy string is valid
func IsValidStrategy(strategy string) bool {
	switch CollisionStrategy(strategy) {
	case StrategyAcceptLeft, StrategyAcceptRight, StrategyFailOnCollision, StrategyFailOnPaths,
		StrategyRenameLeft, StrategyRenameRight, StrategyDeduplicateEquivalent, StrategyDeduplicateOrRename:
		return true
	default:
		return false
	}
}

// ValidExtensionStrategies returns the collision strategies
// JoinerConfig.ExtensionStrategy accepts.
func ValidExtensionStrategies() []string {
	return []string{
		string(StrategyAcceptLeft),
		string(StrategyAcceptRight),
		string(StrategyFailOnCollision),
	}
}

// IsValidExtensionStrategy reports whether strategy is one
// JoinerConfig.ExtensionStrategy accepts.
func IsValidExtensionStrategy(strategy string) bool {
	switch CollisionStrategy(strategy) {
	case StrategyAcceptLeft, StrategyAcceptRight, StrategyFailOnCollision:
		return true
	default:
		return false
	}
}

// JoinerConfig configures how documents are joined
type JoinerConfig struct {
	// DefaultStrategy is the global strategy for all collisions
	DefaultStrategy CollisionStrategy
	// PathStrategy defines strategy specifically for path collisions
	PathStrategy CollisionStrategy
	// SchemaStrategy defines strategy specifically for schema/definition collisions
	SchemaStrategy CollisionStrategy
	// ComponentStrategy defines strategy for other component collisions (parameters, responses, etc.)
	ComponentStrategy CollisionStrategy
	// ExtensionStrategy covers the document root and components only; no other
	// node. On those two objects it is the strategy for a specification
	// extension ("x-" key) that two documents give different values, and any
	// other key the specification does not define is not carried and is
	// reported as a WarnUnrecognizedKeysDropped warning. On any other object,
	// an extension or other key travels with the object that holds it, and is
	// lost with that object when the join keeps another document's. Equal
	// values are not a collision. Valid values are StrategyAcceptLeft,
	// StrategyAcceptRight and StrategyFailOnCollision. Left empty, it is
	// DefaultStrategy when that is one of the three, and StrategyAcceptLeft
	// otherwise.
	ExtensionStrategy CollisionStrategy
	// DeduplicateTags removes duplicate tags by name
	DeduplicateTags bool
	// MergeArrays determines whether to merge array fields: security, and the
	// consumes and produces of OAS 2.0. An entry the list already holds is not
	// added again. Servers and schemes are not merged: see
	// "Where Paths Are Served" in the package documentation.
	MergeArrays bool

	// Advanced collision strategies configuration
	// RenameTemplate is a Go template for renamed schema names (default: "{{.Name}}_{{.Source}}")
	// Available variables: {{.Name}} (original name), {{.Source}} (source file), {{.Index}} (doc index)
	RenameTemplate string
	// NamespacePrefix maps source file paths to namespace prefixes for schema names
	// Example: {"users-api.yaml": "Users", "billing-api.yaml": "Billing"}
	// When a prefix is configured, schemas from that source get prefixed: User -> Users_User
	NamespacePrefix map[string]string
	// AlwaysApplyPrefix when true applies namespace prefix to all schemas from a source,
	// not just those that collide. When false (default), prefix is only applied on collision.
	AlwaysApplyPrefix bool
	// EquivalenceMode controls depth of schema comparison: "none", "shallow", or "deep"
	EquivalenceMode string
	// EquivalenceDocs controls whether documentation metadata (title, description,
	// example, examples) participates in schema equivalence.
	// Valid values: "include" (default, strict), "ignore" (legacy loose behavior).
	// When "include", semantic deduplication refuses to consolidate schemas that
	// differ only in their prose, preserving reference-site documentation.
	EquivalenceDocs string
	// CollisionReport enables detailed collision analysis reporting
	CollisionReport bool
	// SemanticDeduplication enables cross-document schema deduplication after
	// merging. When enabled, semantically identical schemas are consolidated to a
	// single canonical schema. DeduplicationMode decides what becomes of the other
	// names and how the survivor is chosen; by default they are removed and every
	// reference to them is rewritten, and the survivor is the alphabetically first
	// of the equivalent names except that a name a rename invented never wins
	// against one a document declared. See [WithDeduplicationMode] and the "Which
	// Name Survives" section of joiner/deep_dive.md.
	SemanticDeduplication bool

	// DeduplicationScope selects which names SemanticDeduplication may fold
	// into another. The zero value means DeduplicationScopeAll, so a config
	// that never set one keeps the behavior it had before the scope existed.
	DeduplicationScope DeduplicationScope

	// DeduplicationMode selects how SemanticDeduplication resolves an
	// equivalence group: DeduplicationModeRemove deletes the folded names,
	// DeduplicationModePointer leaves each in place as a $ref to the survivor.
	// The zero value means DeduplicationModeRemove, so a config that never set
	// one keeps the behavior it had before the mode existed.
	DeduplicationMode DeduplicationMode

	// DeduplicationReport enables per-consolidation reporting, recording each
	// survivor, the names folded into it, whether a rename generated each, and
	// whether the document kept it.
	// Off by default: a large join consolidates enough names that recording
	// them all is worth asking for rather than paying for.
	DeduplicationReport bool

	// OperationContext enables operation-aware context in rename templates.
	// When true, builds a reference graph to populate Path, Method, OperationID,
	// Tags, and other operation-derived fields in the rename context.
	// Default: false.
	OperationContext bool

	// PrimaryOperationPolicy determines which operation provides primary context
	// when a schema is referenced by multiple operations.
	// Default: PolicyFirstEncountered.
	PrimaryOperationPolicy PrimaryOperationPolicy

	// MaxWarnings is the most warnings a result keeps. The documents choose how
	// many warnings a join of them has, so a list of every one is as large as
	// their author likes. A result holds the first ones in the order the join
	// gives them and counts the rest (JoinResult.OmittedWarnings). Zero is the
	// default, 100,000, and a negative number is no limit.
	MaxWarnings int
	// MaxWarningBytes is about how much text the warnings a result keeps may
	// hold, counted as the path and the message of each. The warning that
	// reaches the size is kept, and the rest are counted as for MaxWarnings.
	// Zero is the default, 64 MiB, and a negative number is no limit.
	MaxWarningBytes int
}

// DefaultConfig returns a sensible default configuration
func DefaultConfig() JoinerConfig {
	return JoinerConfig{
		DefaultStrategy:   StrategyFailOnCollision,
		PathStrategy:      StrategyFailOnCollision,
		SchemaStrategy:    StrategyAcceptLeft,
		ComponentStrategy: StrategyAcceptLeft,
		ExtensionStrategy: StrategyAcceptLeft,
		DeduplicateTags:   true,
		MergeArrays:       true,
		RenameTemplate:    "{{.Name}}_{{.Source}}",
		NamespacePrefix:   make(map[string]string),
		AlwaysApplyPrefix: false,
		EquivalenceMode:   "none",
		EquivalenceDocs:   string(EquivalenceDocsInclude),
		CollisionReport:   false,

		DeduplicationScope:  DeduplicationScopeAll,
		DeduplicationMode:   DeduplicationModeRemove,
		DeduplicationReport: false,
	}
}

// Joiner handles joining of multiple OpenAPI specifications.
//
// Concurrency: Joiner instances are not safe for concurrent use.
// Create separate Joiner instances for concurrent operations.
type Joiner struct {
	config JoinerConfig
	// SourceMaps maps source file paths to their SourceMaps for location lookup.
	// When populated, collision errors and events include line/column information.
	SourceMaps map[string]*parser.SourceMap
	// collisionHandler is called when collisions are detected (nil if not configured).
	collisionHandler CollisionHandler
	// collisionHandlerTypes specifies which collision types invoke the handler.
	// Empty map means all types.
	collisionHandlerTypes map[CollisionType]bool
	// renameTemplate is RenameTemplate parsed, and renameTemplateErr whatever
	// parsing it produced. Both are set on first use, by parsedRenameTemplate.
	//
	// A sync.Once rather than a plain flag: a Joiner is documented as unsafe for
	// concurrent use and this does not change that, but every other field is
	// read-only once New returns, so two joins on one Joiner used to race over
	// nothing. These are the only fields a join writes.
	renameTemplateOnce sync.Once
	renameTemplate     *template.Template
	renameTemplateErr  error
}

// defaultRenameTemplate names a renamed schema after its source document.
const defaultRenameTemplate = "{{.Name}}_{{.Source}}"

// fallbackRenamedName is what a rename falls back to when the configured
// template cannot be used. It is defaultRenameTemplate written out in Go, so
// the two have to keep saying the same thing.
func fallbackRenamedName(originalName, source string) string {
	return originalName + "_" + source
}

// New creates a new Joiner instance with the provided configuration
func New(config JoinerConfig) *Joiner {
	return &Joiner{
		config: config,
	}
}

// buildCompareOptions builds a CompareOptions for schema equivalence using
// the joiner's configured EquivalenceDocs setting. Invalid or empty values
// fall back to EquivalenceDocsInclude (strict).
func (j *Joiner) buildCompareOptions(mode EquivalenceMode) CompareOptions {
	docs := EquivalenceDocs(j.config.EquivalenceDocs)
	if !IsValidEquivalenceDocs(string(docs)) {
		docs = EquivalenceDocsInclude
	}
	return CompareOptions{Mode: mode, Docs: docs}
}

// JoinResult contains the joined OpenAPI specification and metadata
type JoinResult struct {
	// Document contains the joined document (*parser.OAS2Document or *parser.OAS3Document)
	Document any
	// Version is the OpenAPI version of the joined document
	Version string
	// OASVersion is the enumerated version
	OASVersion parser.OASVersion
	// SourceFormat is the format of the first source file (JSON or YAML)
	SourceFormat parser.SourceFormat
	// Warnings contains non-fatal issues encountered during joining (for backward compatibility)
	Warnings []string
	// StructuredWarnings contains detailed warning information with context
	StructuredWarnings JoinWarnings
	// OmittedWarnings is how many warnings the join gave after the ones listed in
	// Warnings and StructuredWarnings, which hold no more than
	// JoinerConfig.MaxWarnings and JoinerConfig.MaxWarningBytes allow.
	OmittedWarnings int `json:",omitempty" yaml:",omitempty"`
	// CollisionCount tracks the number of collisions resolved
	CollisionCount int
	// Stats contains statistical information about the joined document
	Stats parser.DocumentStats
	// CollisionDetails contains detailed collision analysis (when CollisionReport is enabled)
	CollisionDetails *CollisionReport
	// Consolidations records what semantic deduplication folded, one entry per
	// surviving name, populated when DeduplicationReport is enabled. Names a
	// scope withdrew do not appear: nothing folded into them.
	Consolidations []Consolidation
	// warns holds the warnings to the limits of the configuration. Its zero
	// value has none.
	warns issuecap.Keeper[*JoinWarning]
	// firstFilePath stores the path of the first document for error reporting
	firstFilePath string
	// writtenKeys holds, per document, the key each of its folded paths was
	// written under. A document that folded none has no entries.
	writtenKeys []map[string]string
	// root is what the joined document states at its root about where paths
	// are served.
	root rootLocation

	// refusedPaths holds each path collision the strategy refused, in document
	// order and then path order.
	refusedPaths []*CollisionError
	// scope accumulates schema renames per source document for reference rewriting
	scope *renameScope
	// origins records which document contributed the value under each name, per
	// section.
	origins map[originKey]schemaOrigin
	// withheldWebhooks holds, in document order, each document whose webhooks
	// the joined document does not keep, so reportWebhookRefs can count the
	// references into them in what the join keeps of it.
	withheldWebhooks []documentContext
	// dialectChanges holds, in document order, each later document whose
	// dialect differs from the joined document's, so reportDialectChanges can
	// warn for the ones whose schemas the join keeps.
	dialectChanges []dialectChange
	// deferred holds the collisions StrategyDeduplicateOrRename resolved by
	// renaming, until the collapse decides which of those renames survive.
	deferred []deferredRename
	// generated is the set of names that exist only because a rename produced
	// them, taken before the collapse runs. Both the collapse and semantic
	// deduplication rank names by it, so the two cannot disagree about which
	// name a document actually wrote (#498).
	generated map[string]bool
	// reserved is every schema name any source document declares, under the
	// name it will be merged as. uniqueSchemaName refuses these, so a rename
	// cannot take a name a document merged later goes on to declare (#547).
	// Read it through reservedNames, which fills it on first use.
	reserved map[string]bool
	// reserveNames builds reserved. It is deferred because a join that renames
	// nothing never needs the set, and building it walks every schema name in
	// every source document.
	reserveNames func() map[string]bool
}

// reservedNames returns the names no rename may take, building the set on the
// first rename that asks for it.
func (r *JoinResult) reservedNames() map[string]bool {
	if r.reserved == nil && r.reserveNames != nil {
		r.reserved = r.reserveNames()
	}
	return r.reserved
}

// deferredRename is one collision StrategyDeduplicateOrRename renamed its way
// out of, carrying what reportDeferredRenames needs once the outcome is known.
type deferredRename struct {
	// name is the name that collided, which the left side keeps. newName is
	// where the incoming schema was stored.
	name    string
	newName string
	// label is the word warnings use for one entry of the section this
	// collision was in: "schema" or "definition".
	label string

	leftSource  string
	rightSource string
	// rightName is how a warning names the right document.
	rightName string
	line      int
	column    int
}

// The JSON path sections a merged value can live at, used as the origin key's
// section and in the paths reported for a collision.
const (
	sectionDefinitions = "definitions"
	sectionSchemas     = "components.schemas"
	sectionPaths       = "paths"
	sectionWebhooks    = "webhooks"

	// sectionRootExtensions and sectionComponentsExtensions hold the
	// specification extensions on the document root and on components.
	sectionRootExtensions       = "document root"
	sectionComponentsExtensions = "components object"
)

// originKey names a merged value. Sections share a namespace of names, so the
// section is part of the key.
type originKey struct {
	section string
	name    string
}

// schemaOrigin identifies the document that contributed a merged value, so a
// rename can name it after its own source (#479) and a collision can report it
// (#490).
type schemaOrigin struct {
	filePath string
	docIndex int
}

// recordOrigin notes which document contributed the value now under name. The
// map is created on demand, so a JoinResult built directly is usable.
func (r *JoinResult) recordOrigin(section, name string, ctx documentContext) {
	if r.origins == nil {
		r.origins = make(map[originKey]schemaOrigin)
	}
	r.origins[originKey{section, name}] = schemaOrigin{filePath: ctx.filePath, docIndex: ctx.docIndex}
}

// moveOrigin follows a value's origin when the join stores it under a new name.
func (r *JoinResult) moveOrigin(section, oldName, newName string) {
	if origin, ok := r.origins[originKey{section, oldName}]; ok {
		r.origins[originKey{section, newName}] = origin
	}
}

// originOf returns the document that contributed the value under name. It falls
// back to the first document, which is the only contributor a two document join
// can have on the left.
func (r *JoinResult) originOf(section, name string) schemaOrigin {
	if origin, ok := r.origins[originKey{section, name}]; ok {
		return origin
	}
	return schemaOrigin{filePath: r.firstFilePath}
}

// AddWarning adds a structured warning and populates the legacy Warnings slice.
// Once the result of a join holds as many warnings as its configuration allows
// (JoinerConfig.MaxWarnings and JoinerConfig.MaxWarningBytes), one more is
// counted in OmittedWarnings instead.
func (r *JoinResult) AddWarning(w *JoinWarning) {
	if !r.warns.Wants(w) {
		r.OmittedWarnings++
		return
	}
	r.warns.Add((*[]*JoinWarning)(&r.StructuredWarnings), w)
	r.Warnings = append(r.Warnings, w.String())
}

// WarningStrings returns warning messages for backward compatibility.
// Deprecated: Use StructuredWarnings directly for detailed information.
func (r *JoinResult) WarningStrings() []string {
	if len(r.StructuredWarnings) > 0 {
		return r.StructuredWarnings.Strings()
	}
	return r.Warnings
}

// ToParseResult converts the JoinResult to a ParseResult for use with
// other packages like validator, fixer, converter, and differ.
// The returned ParseResult has Document populated but Data is nil
// (consumers use Document, not Data). Its last warning says how many were not
// listed, when there are any (OmittedWarnings).
func (r *JoinResult) ToParseResult() *parser.ParseResult {
	warnings := r.WarningStrings()
	if r.OmittedWarnings > 0 {
		warnings = append(slices.Clip(warnings), fmt.Sprintf("%d more warnings are not listed", r.OmittedWarnings))
	}
	sourcePath := r.firstFilePath
	if sourcePath == "" {
		sourcePath = "joiner"
	}
	return &parser.ParseResult{
		SourcePath:   sourcePath,
		SourceFormat: r.SourceFormat,
		Version:      r.Version,
		OASVersion:   r.OASVersion,
		Document:     r.Document,
		Errors:       make([]error, 0),
		Warnings:     warnings,
		Stats:        r.Stats,
	}
}

// documentContext tracks the source file and document for error reporting
type documentContext struct {
	filePath string
	docIndex int
	result   *parser.ParseResult
}

// JoinParsed joins already parsed documents.
//
// The joined document declares the version the first document's openapi field
// states (its ParseResult.Version when the field is empty, else its
// OASVersion), and that one value decides what the joined document keeps of
// every document.
//
// The documents are not modified. A schema whose references change is copied
// before it is rewritten, which relies on the generated deep copy, so a document
// assembled in Go whose pointer graph contains a cycle is not supported and
// overflows the stack rather than returning an error (#488). Decoding cannot
// produce such a graph, so this only concerns documents built programmatically.
func (j *Joiner) JoinParsed(parsedDocs []parser.ParseResult) (*JoinResult, error) {
	if len(parsedDocs) < 2 {
		return nil, fmt.Errorf("joiner: at least 2 specification documents are required for joining, got %d", len(parsedDocs))
	}
	// Every way of joining arrives here, so this is where the configuration is
	// refused.
	if s := j.config.ExtensionStrategy; s != "" && !IsValidExtensionStrategy(string(s)) {
		return nil, fmt.Errorf("joiner: invalid extension strategy %q: valid values are %s",
			s, strings.Join(ValidExtensionStrategies(), ", "))
	}
	// Validate inputs and check for generic source names
	var genericNameWarnings JoinWarnings
	for i, doc := range parsedDocs {
		if doc.Document == nil {
			return nil, fmt.Errorf("joiner: parsedDocs[%d].Document is nil", i)
		}
		if len(doc.Errors) > 0 {
			return nil, fmt.Errorf("joiner: parsedDocs[%d].Errors is not empty: %d errors found", i, parseerrors.Count(doc.Errors))
		}
		// Warn about generic source names that make collision reports less useful
		if IsGenericSourceName(doc.SourcePath) {
			genericNameWarnings = append(genericNameWarnings, NewGenericSourceNameWarning(doc.SourcePath, i))
		}
	}

	// Verify all documents are the same major version
	baseText, baseVersion := declaredVersion(parsedDocs[0])
	var versionWarnings JoinWarnings
	for i, doc := range parsedDocs[1:] {
		docText, docVersion := declaredVersion(doc)
		if !j.versionsCompatible(baseVersion, docVersion) {
			return nil, fmt.Errorf("joiner: incompatible versions: %s (%s) and %s (%s) cannot be joined",
				sourceName(parsedDocs[0].SourcePath, 0), baseText, sourceName(doc.SourcePath, i+1), docText)
		}

		// Warn about minor version mismatches (e.g., 3.0.x with 3.1.x)
		if baseVersion != docVersion && j.hasMinorVersionMismatch(baseVersion, docVersion) {
			versionWarnings = append(versionWarnings, NewVersionMismatchWarning(
				sourceName(parsedDocs[0].SourcePath, 0), baseText,
				sourceName(doc.SourcePath, i+1), docText, baseText))
		}
	}

	// These come before any warning of the merge.
	opening := append(genericNameWarnings, versionWarnings...)

	// Join based on version
	switch {
	case baseVersion == parser.OASVersion20:
		return j.joinOAS2Documents(parsedDocs, opening)
	case baseVersion.IsValid():
		return j.joinOAS3Documents(parsedDocs, opening)
	default:
		return nil, fmt.Errorf("joiner: unsupported OpenAPI version: %s", baseText)
	}
}

// newResult returns the result a join of docs starts from, holding the warnings
// given before the merge.
func (j *Joiner) newResult(docs []parser.ParseResult, opening JoinWarnings) *JoinResult {
	declared, version := declaredVersion(docs[0])
	result := &JoinResult{
		Version:       declared,
		OASVersion:    version,
		SourceFormat:  docs[0].SourceFormat,
		Warnings:      make([]string, 0),
		warns:         newWarningKeeper(j.config),
		firstFilePath: docs[0].SourcePath,
		scope:         newRenameScope(len(docs), version),
	}
	for i := range docs {
		result.scope.sources = append(result.scope.sources, docs[i].Document)
	}
	for _, w := range opening {
		result.AddWarning(w)
	}

	// Initialize collision report if enabled
	if j.config.CollisionReport {
		result.CollisionDetails = NewCollisionReport()
	}
	return result
}

// Join joins multiple OpenAPI specifications into a single document
func (j *Joiner) Join(specPaths []string) (*JoinResult, error) {
	if len(specPaths) < 2 {
		return nil, fmt.Errorf("joiner: at least 2 specification files are required for joining, got %d", len(specPaths))
	}

	// Parse all documents using the parser
	parsedDocs := make([]parser.ParseResult, 0, len(specPaths))
	n := len(specPaths)
	for i, path := range specPaths {
		result, err := parser.ParseWithOptions(
			parser.WithFilePath(path),
			parser.WithValidateStructure(true),
		)
		if err != nil {
			return nil, fmt.Errorf("joiner: failed to parse %s (%d of %d): %w", path, i+1, n, err)
		}
		if len(result.Errors) > 0 {
			// Show all validation errors for better debugging
			var msg strings.Builder
			fmt.Fprintf(&msg, "joiner: validation errors (%d error(s)) in %s (%d of %d):", parseerrors.Count(result.Errors), path, i+1, n)
			for idx, e := range result.Errors {
				fmt.Fprintf(&msg, "\n  %d. %v", idx+1, e)
			}
			return nil, fmt.Errorf("%s", msg.String())
		}
		parsedDocs = append(parsedDocs, *result)
	}
	return j.JoinParsed(parsedDocs)
}

// marshalJSON marshals a document to JSON format with proper indentation
func marshalJSON(doc any) ([]byte, error) {
	return json.MarshalIndent(doc, "", "  ")
}

// WriteResult writes a join result to a file in YAML or JSON format (matching the source format)
//
// The output file is written with restrictive permissions (fileutil.OwnerReadWrite)
// to protect potentially sensitive API specifications. If the file already exists, its
// permissions will be explicitly set to match after writing.
func (j *Joiner) WriteResult(result *JoinResult, outputPath string) error {
	var data []byte
	var err error

	// Marshal to the same format as the first input file
	if result.SourceFormat == parser.SourceFormatJSON {
		// Use encoding/json for JSON format with indentation
		data, err = marshalJSON(result.Document)
	} else {
		// Default to YAML
		data, err = yamlutil.Marshal(result.Document)
	}

	if err != nil {
		return fmt.Errorf("joiner: failed to marshal joined document: %w", err)
	}

	// Write to file with restrictive permissions for potentially sensitive API specs
	cleanedPath := filepath.Clean(outputPath)
	if err := os.WriteFile(cleanedPath, data, fileutil.OwnerReadWrite); err != nil { //nolint:gosec // G703 - output path is user-provided
		return fmt.Errorf("joiner: failed to write output file: %w", err)
	}

	// Explicitly set permissions to ensure they're correct even if file existed before
	// This handles the case where an existing file may have had different permissions
	if err := os.Chmod(cleanedPath, fileutil.OwnerReadWrite); err != nil { //nolint:gosec // G703 - output path is user-provided
		return fmt.Errorf("joiner: failed to set output file permissions: %w", err)
	}

	return nil
}

// versionsCompatible checks if two OAS versions can be joined
//
// Compatibility Rules:
//   - OAS 2.0 documents can only be joined with other 2.0 documents
//   - All OAS 3.x versions (3.0.x, 3.1.x, 3.2.x) can be joined together
//   - The joined document will use the OpenAPI version of the first input document
//
// Note: Joining documents with different minor versions (e.g., 3.0.3 + 3.1.0) is allowed.
// What the declared version does not define is left out of the root, info, license,
// servers and tags, as the package documentation describes under "Documents of Different
// Versions" (#771), but values inside a path item, an operation or a schema, the
// components.pathItems and components.mediaTypes maps, and the fields inside a components
// entry (a security scheme, example, response, parameter, header, request body, link,
// callback, path item or media type), are carried as written, so the joined document
// may still use features of a later version than it declares (or the reverse): a 3.2
// security scheme's deprecated, say, or an example's dataValue. Future OAS versions with
// breaking changes may require stricter compatibility checks.
func (j *Joiner) versionsCompatible(v1, v2 parser.OASVersion) bool {
	// OAS 2.0 documents can only be joined with other 2.0 documents
	if v1 == parser.OASVersion20 || v2 == parser.OASVersion20 {
		return v1 == v2
	}

	// All OAS 3.x versions can be joined together
	// The result will use the version of the first document
	return v1.IsValid() && v2.IsValid()
}

// hasMinorVersionMismatch detects if two OAS versions have different minor versions
// (e.g., 3.0.x vs 3.1.x). This is important because minor versions can introduce
// breaking changes like webhooks in 3.1.0 or schema changes.
func (j *Joiner) hasMinorVersionMismatch(v1, v2 parser.OASVersion) bool {
	// Not applicable to OAS 2.0
	if v1 == parser.OASVersion20 || v2 == parser.OASVersion20 {
		return false
	}

	// Detect minor version by grouping versions
	// 3.0.x: OASVersion300-304
	// 3.1.x: OASVersion310-312
	// 3.2.x: OASVersion320-321
	getMinorVersion := func(v parser.OASVersion) int {
		switch v {
		case parser.OASVersion300, parser.OASVersion301, parser.OASVersion302, parser.OASVersion303, parser.OASVersion304:
			return 0
		case parser.OASVersion310, parser.OASVersion311, parser.OASVersion312:
			return 1
		case parser.OASVersion320, parser.OASVersion321:
			return 2
		default:
			return -1
		}
	}

	return getMinorVersion(v1) != getMinorVersion(v2)
}

// getEffectiveStrategy determines which strategy to use for a specific type:
// the type's own, else DefaultStrategy, else StrategyFailOnCollision.
func (j *Joiner) getEffectiveStrategy(specificStrategy CollisionStrategy) CollisionStrategy {
	if specificStrategy != "" {
		return specificStrategy
	}
	if j.config.DefaultStrategy != "" {
		return j.config.DefaultStrategy
	}
	return StrategyFailOnCollision
}

// extensionStrategy is the strategy for the extensions on the document root
// and components: ExtensionStrategy, else DefaultStrategy when it is one
// ExtensionStrategy accepts, else StrategyAcceptLeft.
func (j *Joiner) extensionStrategy() CollisionStrategy {
	if j.config.ExtensionStrategy != "" {
		return j.config.ExtensionStrategy
	}
	if IsValidExtensionStrategy(string(j.config.DefaultStrategy)) {
		return j.config.DefaultStrategy
	}
	return StrategyAcceptLeft
}

// CollisionError provides detailed information about a collision
type CollisionError struct {
	Section string
	// Key is the name the two sides share in the joined document. For a path
	// it is the key after any basePath or server path became part of it.
	Key       string
	FirstFile string
	// FirstPath and SecondPath say where each side is in its own document,
	// under the key written there.
	FirstPath    string
	FirstLine    int // 1-based line number in first file (0 if unknown)
	FirstColumn  int // 1-based column number in first file (0 if unknown)
	SecondFile   string
	SecondPath   string
	SecondLine   int // 1-based line number in second file (0 if unknown)
	SecondColumn int // 1-based column number in second file (0 if unknown)
	Strategy     CollisionStrategy
	// Note is a further line of the message. It is set for two paths under one
	// key that are served at different URLs, and is empty otherwise.
	Note string
}

func (e *CollisionError) Error() string {
	firstLoc := ""
	if e.FirstLine > 0 {
		firstLoc = fmt.Sprintf(" (line %d)", e.FirstLine)
	}
	secondLoc := ""
	if e.SecondLine > 0 {
		secondLoc = fmt.Sprintf(" (line %d)", e.SecondLine)
	}
	note := ""
	if e.Note != "" {
		note = "  " + e.Note + "\n"
	}
	return fmt.Sprintf("joiner: collision in %s: '%s'\n"+
		"  First defined in:  %s%s at %s\n"+
		"  Also defined in:   %s%s at %s\n"+
		"%s"+
		"  Strategy: %s",
		e.Section, stringutil.QuotedPath(e.Key),
		e.FirstFile, firstLoc, stringutil.QuotedPath(e.FirstPath),
		e.SecondFile, secondLoc, stringutil.QuotedPath(e.SecondPath),
		note, e.strategyHint())
}

// where says where each side of the collision is written, when that is more
// than the section and the key say: a line is known, or a document wrote the
// path under another key.
func (e *CollisionError) where() string {
	joined := e.Section + "." + e.Key
	if e.FirstLine <= 0 && e.SecondLine <= 0 && e.FirstPath == joined && e.SecondPath == joined {
		return ""
	}
	side := func(path string, line int) string {
		path = stringutil.QuotedPath(path)
		if line > 0 {
			return fmt.Sprintf("%s (line %d)", path, line)
		}
		return path
	}
	return fmt.Sprintf(": first at %s, also at %s", side(e.FirstPath, e.FirstLine), side(e.SecondPath, e.SecondLine))
}

// strategyHint names the strategy that refused the collision and the flag that
// chooses another.
func (e *CollisionError) strategyHint() string {
	return fmt.Sprintf("%s (set --%s-strategy to 'accept-left' or 'accept-right' to resolve)",
		e.Strategy, getSectionStrategyFlag(e.Section))
}

// differentURLsNote is the CollisionError.Note for two path items under one key
// that name different servers.
const differentURLsNote = "The two are served at different URLs, which one path key cannot say"

// differentURLsClause says the same inside another sentence.
const differentURLsClause = "the two are served at different URLs, which one path key cannot say"

// CollisionsError reports every path that the path strategy refused because it
// collides with a path already joined, document by document and in path order
// within each. A join returns it for two or more; a single collision is a
// *CollisionError.
type CollisionsError struct {
	// Collisions holds one entry per refused path, in that order.
	Collisions []*CollisionError
}

// Error lists each collision, up to about 64 MiB of text, and counts the rest.
func (e *CollisionsError) Error() string { return e.text(issuecap.DefaultMaxBytes) }

func (e *CollisionsError) text(maxBytes int) string {
	if len(e.Collisions) == 0 {
		return "joiner: collisions"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "joiner: %d collisions in %s:\n", len(e.Collisions), e.Collisions[0].Section)
	for i, collision := range e.Collisions {
		fmt.Fprintf(&b, "  '%s'%s", stringutil.QuotedPath(collision.Key), collision.where())
		if collision.Note != "" {
			b.WriteString(" (served at different URLs)")
		}
		b.WriteByte('\n')
		next := i + 1
		full := next < len(e.Collisions) && b.Len() >= maxBytes
		// The documents are named once for each run of paths they share.
		if !full && next < len(e.Collisions) &&
			e.Collisions[next].FirstFile == collision.FirstFile && e.Collisions[next].SecondFile == collision.SecondFile {
			continue
		}
		fmt.Fprintf(&b, "  First defined in:  %s\n  Also defined in:   %s\n", collision.FirstFile, collision.SecondFile)
		if full {
			fmt.Fprintf(&b, "  and %d more\n", len(e.Collisions)-next)
			break
		}
	}
	b.WriteString("  Strategy: " + e.Collisions[0].strategyHint())
	return b.String()
}

// Unwrap returns each collision, so errors.As finds the first as a
// *CollisionError.
func (e *CollisionsError) Unwrap() []error {
	errs := make([]error, len(e.Collisions))
	for i, collision := range e.Collisions {
		errs[i] = collision
	}
	return errs
}

// getSectionStrategyFlag returns the CLI flag name for a given section
func getSectionStrategyFlag(section string) string {
	switch section {
	case "paths", "webhooks":
		return "path"
	case "definitions", "components.schemas":
		return "schema"
	case sectionRootExtensions, sectionComponentsExtensions:
		return "extension"
	default:
		return "component"
	}
}

// handleCollision processes a collision based on the strategy
func (j *Joiner) handleCollision(name, section string, strategy CollisionStrategy, firstFile, secondFile string) error {
	if strategy == StrategyAcceptLeft || strategy == StrategyAcceptRight {
		return nil
	}
	firstPath := section
	if name != "" {
		firstPath = fmt.Sprintf("%s.%s", section, name)
	}
	secondPath := firstPath

	// Look up line/column for both sides if SourceMaps are available
	var firstLine, firstCol, secondLine, secondCol int
	if j.SourceMaps != nil {
		jsonPath := "$." + firstPath
		firstLine, firstCol = j.getLocation(firstFile, jsonPath)
		secondLine, secondCol = j.getLocation(secondFile, jsonPath)
	}

	switch strategy {
	case StrategyFailOnCollision:
		return &CollisionError{
			Section:      section,
			Key:          name,
			FirstFile:    firstFile,
			FirstPath:    firstPath,
			FirstLine:    firstLine,
			FirstColumn:  firstCol,
			SecondFile:   secondFile,
			SecondPath:   secondPath,
			SecondLine:   secondLine,
			SecondColumn: secondCol,
			Strategy:     strategy,
		}
	case StrategyFailOnPaths:
		if section == "paths" || section == "webhooks" {
			return &CollisionError{
				Section:      section,
				Key:          name,
				FirstFile:    firstFile,
				FirstPath:    firstPath,
				FirstLine:    firstLine,
				FirstColumn:  firstCol,
				SecondFile:   secondFile,
				SecondPath:   secondPath,
				SecondLine:   secondLine,
				SecondColumn: secondCol,
				Strategy:     strategy,
			}
		}
		return nil
	default:
		return fmt.Errorf("joiner: unknown collision strategy: %s", strategy)
	}
}

// shouldOverwrite determines if a value should be overwritten based on strategy
func (j *Joiner) shouldOverwrite(strategy CollisionStrategy) bool {
	return strategy == StrategyAcceptRight
}

// parsedRenameTemplate returns the configured rename template, parsing it on
// first use and reusing that result for every later rename.
func (j *Joiner) parsedRenameTemplate() (*template.Template, error) {
	// The template is fixed for the life of a Joiner. Parsing it per rename made
	// that parse the largest single cost of any join that renames at all: see
	// BenchmarkJoinDeduplicateOrRename.
	j.renameTemplateOnce.Do(func() {
		tmplStr := j.config.RenameTemplate
		if tmplStr == "" {
			tmplStr = defaultRenameTemplate
		}
		j.renameTemplate, j.renameTemplateErr = template.New("rename").Funcs(renameFuncs()).Parse(tmplStr)
	})
	return j.renameTemplate, j.renameTemplateErr
}

// generateRenamedSchemaName generates a new name for a renamed schema based on the template
func (j *Joiner) generateRenamedSchemaName(originalName, sourcePath string, docIndex int, graph *RefGraph) string {
	// Build the rename context (handles both basic and operation-aware modes)
	ctx := buildRenameContext(originalName, sourcePath, docIndex, graph, j.config.PrimaryOperationPolicy)

	tmpl, err := j.parsedRenameTemplate()
	if err != nil {
		// Fall back to default pattern on template parse error
		joinerLogger.Warn("joiner: template parse error",
			"schema", originalName, "template", j.config.RenameTemplate, "error", err)
		return fallbackRenamedName(originalName, ctx.Source)
	}

	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, ctx); err != nil {
		// Fall back to default pattern on template execution error
		joinerLogger.Warn("joiner: template execution error",
			"schema", originalName, "template", j.config.RenameTemplate, "error", err)
		return fallbackRenamedName(originalName, ctx.Source)
	}

	return buf.String()
}

// renamedRightName is the name an incoming schema is stored under when the
// schema already in the join keeps the one they collided on.
func (j *Joiner) renamedRightName(sourceName, effectiveName, sourcePrefix string, ctx documentContext, graph *RefGraph) string {
	// A namespace prefix for the incoming document wins over the template,
	// unless it has already been applied to every schema from that document: the
	// collision is then between two prefixed names, which the prefix cannot
	// separate and the template can.
	if sourcePrefix != "" && !j.config.AlwaysApplyPrefix {
		return j.generatePrefixedSchemaName(sourceName, sourcePrefix)
	}
	return j.generateRenamedSchemaName(effectiveName, ctx.filePath, ctx.docIndex, graph)
}

// uniqueSchemaName returns candidate, or the first free candidate_2,
// candidate_3 and so on. A rename template can generate a name that is already
// taken, and storing the schema there would drop the one under it (#483). The
// rename warning reports the name that was used.
func uniqueSchemaName(taken map[string]*parser.Schema, reserved map[string]bool, candidate string) string {
	if nameAvailable(taken, reserved, candidate) {
		return candidate
	}
	// One of the first len(taken)+len(reserved)+2 names is free.
	for n := 2; ; n++ {
		name := candidate + "_" + strconv.Itoa(n)
		if nameAvailable(taken, reserved, name) {
			return name
		}
	}
}

// nameAvailable reports whether a rename may store a schema under name.
//
// taken is what the join holds so far. reserved is what the source documents
// declare, including the ones not merged yet: without it a rename picks a name
// only against the documents behind it, and a document merged later that
// declares that same name is renamed out of its own spelling (#547).
func nameAvailable(taken map[string]*parser.Schema, reserved map[string]bool, name string) bool {
	if _, exists := taken[name]; exists {
		return false
	}
	return !reserved[name]
}

// recordCollisionEvent records a collision event if reporting is enabled
func (j *Joiner) recordCollisionEvent(result *JoinResult, schemaName, leftSource, rightSource string, strategy CollisionStrategy, resolution, newName string) {
	if result.CollisionDetails == nil {
		return
	}

	// Look up line/column for both sides if SourceMaps are available
	// The JSON path for OAS 3.x schemas is $.components.schemas.<name>
	// The JSON path for OAS 2.0 definitions is $.definitions.<name>
	var leftLine, leftCol, rightLine, rightCol int
	if j.SourceMaps != nil {
		// Try OAS 3.x path first
		leftLine, leftCol = j.getLocation(leftSource, "$.components.schemas."+schemaName)
		if leftLine == 0 {
			// Fall back to OAS 2.0 path
			leftLine, leftCol = j.getLocation(leftSource, "$.definitions."+schemaName)
		}
		rightLine, rightCol = j.getLocation(rightSource, "$.components.schemas."+schemaName)
		if rightLine == 0 {
			rightLine, rightCol = j.getLocation(rightSource, "$.definitions."+schemaName)
		}
	}

	result.CollisionDetails.AddEvent(CollisionEvent{
		SchemaName:  schemaName,
		LeftSource:  leftSource,
		LeftLine:    leftLine,
		LeftColumn:  leftCol,
		RightSource: rightSource,
		RightLine:   rightLine,
		RightColumn: rightCol,
		Strategy:    strategy,
		Resolution:  resolution,
		NewName:     newName,
	})
}

// recordPathCollisionEvent records a path collision a handler resolved, at the
// locations the handler was given: each side under the key its document wrote.
// NewName is always empty, since a path cannot be renamed.
func (j *Joiner) recordPathCollisionEvent(result *JoinResult, collision CollisionContext, resolution string) {
	if result.CollisionDetails == nil {
		return
	}
	name, leftSource, rightSource, strategy := collision.Name, collision.LeftSource, collision.RightSource, collision.ConfiguredStrategy
	leftLine, leftCol := collision.LeftLocation.position()
	rightLine, rightCol := collision.RightLocation.position()

	result.CollisionDetails.AddEvent(CollisionEvent{
		SchemaName:  name, // Reusing SchemaName field for the collision item name
		LeftSource:  leftSource,
		LeftLine:    leftLine,
		LeftColumn:  leftCol,
		RightSource: rightSource,
		RightLine:   rightLine,
		RightColumn: rightCol,
		Strategy:    strategy,
		Resolution:  resolution,
		NewName:     "", // Paths don't support renaming
	})
}

// generatePrefixedSchemaName generates a schema name with a namespace prefix.
// The format is: Prefix_OriginalName (e.g., "Users_User", "Billing_Invoice")
func (j *Joiner) generatePrefixedSchemaName(originalName, prefix string) string {
	if prefix == "" {
		return originalName
	}
	return prefix + "_" + originalName
}

// getNamespacePrefix returns the namespace prefix configured for a source file path.
// Returns empty string if no prefix is configured for the source.
func (j *Joiner) getNamespacePrefix(sourcePath string) string {
	if j.config.NamespacePrefix == nil {
		return ""
	}
	return j.config.NamespacePrefix[sourcePath]
}

// shouldInvokeHandler checks if the handler wants this collision type.
func (j *Joiner) shouldInvokeHandler(collisionType CollisionType) bool {
	if j.collisionHandler == nil {
		return false
	}
	if len(j.collisionHandlerTypes) == 0 {
		return true // empty means all types
	}
	return j.collisionHandlerTypes[collisionType]
}

// getLocation looks up the source location for a JSON path in a specific file.
// Returns line and column (both 0 if no SourceMap is available or path not found).
// The jsonPath is dot-joined with an optional "$." prefix (e.g., "$.components.schemas.Pet").
func (j *Joiner) getLocation(filePath, jsonPath string) (line, col int) {
	if j.SourceMaps == nil {
		return 0, 0
	}
	sm := j.SourceMaps[filePath]
	if sm == nil {
		return 0, 0
	}
	loc := sm.GetPath(jsonPath)
	return loc.Line, loc.Column
}

// getKeyLocation is like getLocation but reports where the key itself is
// written. In a YAML block mapping the value starts on the line after its key,
// which is where getLocation points, so a collision about the key uses this.
func (j *Joiner) getKeyLocation(filePath, jsonPath string) (line, col int) {
	if j.SourceMaps != nil {
		if sm := j.SourceMaps[filePath]; sm != nil {
			if key := sm.GetKey(jsonPath); key.Line > 0 {
				return key.Line, key.Column
			}
		}
	}
	return j.getLocation(filePath, jsonPath)
}

// getLocationPtr returns a *SourceLocation for the given file and JSON path.
// Returns nil if no SourceMap is available or path not found.
func (j *Joiner) getLocationPtr(filePath, jsonPath string) *SourceLocation {
	line, col := j.getLocation(filePath, jsonPath)
	if line == 0 {
		return nil
	}
	return &SourceLocation{Line: line, Column: col}
}

// getKeyLocationPtr is like getLocationPtr but reports where the key itself is
// written, as [Joiner.getKeyLocation] does.
func (j *Joiner) getKeyLocationPtr(filePath, jsonPath string) *SourceLocation {
	line, col := j.getKeyLocation(filePath, jsonPath)
	if line == 0 {
		return nil
	}
	return &SourceLocation{Line: line, Column: col}
}

// reserveDeclaredNames returns every schema name the source documents declare,
// under the name each will be merged as.
//
// declaredNames yields one document's schema names; the caller supplies it
// because OAS 2.0 keeps them in definitions and OAS 3.x under
// components.schemas. paths gives each document's source path, which is what
// selects its namespace prefix.
//
// A prefixed document is spelled as the prefix will spell it, since that is the
// name the merge stores and therefore the name a rename must not take. Callers
// that configure no prefix at all get the declared names unchanged.
//
// Only declared names are reserved. A prefix applied on collision produces a
// rename target rather than a declaration, and uniqueSchemaName already checks
// those against what the join holds.
func (j *Joiner) reserveDeclaredNames(paths []string, declaredNames func(docIndex int) map[string]*parser.Schema) map[string]bool {
	reserved := make(map[string]bool)
	for i, path := range paths {
		prefix := j.getNamespacePrefix(path)
		applyPrefix := j.config.AlwaysApplyPrefix && prefix != ""
		for name := range declaredNames(i) {
			if applyPrefix {
				name = j.generatePrefixedSchemaName(name, prefix)
			}
			reserved[name] = true
		}
	}
	return reserved
}

// sourcePaths returns each document's source path, in document order.
func sourcePaths(docs []parser.ParseResult) []string {
	paths := make([]string, len(docs))
	for i, doc := range docs {
		paths[i] = doc.SourcePath
	}
	return paths
}
