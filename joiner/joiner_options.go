package joiner

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/erraggy/oastools/internal/parseerrors"
	"github.com/erraggy/oastools/internal/severity"
	"github.com/erraggy/oastools/overlay"
	"github.com/erraggy/oastools/parser"
)

// Option is a function that configures a join operation
type Option func(*joinConfig) error

// joinConfig holds configuration for a join operation
type joinConfig struct {
	// Input sources (variadic, requires at least 2 total)
	filePaths  []string
	parsedDocs []parser.ParseResult

	// Configuration options (nil means use default from DefaultConfig)
	defaultStrategy   *CollisionStrategy
	pathStrategy      *CollisionStrategy
	schemaStrategy    *CollisionStrategy
	componentStrategy *CollisionStrategy
	extensionStrategy *CollisionStrategy
	deduplicateTags   *bool
	mergeArrays       *bool

	// Advanced collision strategies configuration
	renameTemplate         *string
	namespacePrefix        map[string]string
	alwaysApplyPrefix      *bool
	equivalenceMode        *string
	equivalenceDocs        *string
	collisionReport        *bool
	semanticDeduplication  *bool
	deduplicationScope     *DeduplicationScope
	deduplicationMode      *DeduplicationMode
	deduplicationReport    *bool
	operationContext       *bool
	primaryOperationPolicy *PrimaryOperationPolicy
	maxWarnings            int
	maxWarningBytes        int

	// Source location tracking
	sourceMaps map[string]*parser.SourceMap // Maps file paths to their SourceMaps

	// Collision handler configuration
	collisionHandler      CollisionHandler       // Handler called on collisions (nil if not configured)
	collisionHandlerTypes map[CollisionType]bool // Which collision types invoke the handler (nil/empty means all)

	// Overlay integration options
	preJoinOverlays     []*overlay.Overlay          // Applied to all specs before joining
	preJoinOverlayFiles []string                    // File paths for pre-join overlays
	postJoinOverlay     *overlay.Overlay            // Applied to result after joining
	postJoinOverlayFile *string                     // File path for post-join overlay
	specOverlays        map[string]*overlay.Overlay // Per-spec overlays
	specOverlayFiles    map[string]string           // Per-spec overlay file paths
}

// JoinWithOptions joins multiple OpenAPI specifications using functional options.
// This provides a flexible, extensible API that combines input source selection
// and configuration in a single function call.
//
// When overlay options are provided, the join process follows these steps:
//  1. Parse all input specifications
//  2. Apply pre-join overlays to all specs (in order specified)
//  3. Apply per-spec overlays to their respective specs
//  4. Perform the join operation
//  5. Apply post-join overlay to the merged result
//
// Example:
//
//	result, err := joiner.JoinWithOptions(
//	    joiner.WithFilePaths("api1.yaml", "api2.yaml"),
//	    joiner.WithPathStrategy(joiner.StrategyAcceptLeft),
//	    joiner.WithPreJoinOverlayFile("normalize.yaml"),
//	    joiner.WithPostJoinOverlayFile("enhance.yaml"),
//	)
func JoinWithOptions(opts ...Option) (*JoinResult, error) {
	cfg, err := applyOptions(opts...)
	if err != nil {
		return nil, fmt.Errorf("joiner: invalid options: %w", err)
	}

	// Build JoinerConfig from options (use defaults for nil values)
	defaults := DefaultConfig()
	joinerCfg := JoinerConfig{
		DefaultStrategy:       valueOrDefault(cfg.defaultStrategy, defaults.DefaultStrategy),
		PathStrategy:          valueOrDefault(cfg.pathStrategy, defaults.PathStrategy),
		SchemaStrategy:        valueOrDefault(cfg.schemaStrategy, defaults.SchemaStrategy),
		ComponentStrategy:     valueOrDefault(cfg.componentStrategy, defaults.ComponentStrategy),
		ExtensionStrategy:     valueOrDefault(cfg.extensionStrategy, defaults.ExtensionStrategy),
		DeduplicateTags:       boolValueOrDefault(cfg.deduplicateTags, defaults.DeduplicateTags),
		MergeArrays:           boolValueOrDefault(cfg.mergeArrays, defaults.MergeArrays),
		RenameTemplate:        stringValueOrDefault(cfg.renameTemplate, defaults.RenameTemplate),
		NamespacePrefix:       mapValueOrDefault(cfg.namespacePrefix, defaults.NamespacePrefix),
		AlwaysApplyPrefix:     boolValueOrDefault(cfg.alwaysApplyPrefix, defaults.AlwaysApplyPrefix),
		EquivalenceMode:       stringValueOrDefault(cfg.equivalenceMode, defaults.EquivalenceMode),
		EquivalenceDocs:       stringValueOrDefault(cfg.equivalenceDocs, defaults.EquivalenceDocs),
		CollisionReport:       boolValueOrDefault(cfg.collisionReport, defaults.CollisionReport),
		SemanticDeduplication: boolValueOrDefault(cfg.semanticDeduplication, defaults.SemanticDeduplication),
		DeduplicationScope:    valueOrDefault(cfg.deduplicationScope, defaults.DeduplicationScope),
		DeduplicationMode:     valueOrDefault(cfg.deduplicationMode, defaults.DeduplicationMode),
		DeduplicationReport:   boolValueOrDefault(cfg.deduplicationReport, defaults.DeduplicationReport),
		MaxWarnings:           cfg.maxWarnings,
		MaxWarningBytes:       cfg.maxWarningBytes,
	}
	if cfg.operationContext != nil {
		joinerCfg.OperationContext = *cfg.operationContext
	}
	if cfg.primaryOperationPolicy != nil {
		joinerCfg.PrimaryOperationPolicy = *cfg.primaryOperationPolicy
	}

	j := New(joinerCfg)

	// Set SourceMaps if provided
	if cfg.sourceMaps != nil {
		j.SourceMaps = cfg.sourceMaps
	}

	// Set collision handler if provided
	if cfg.collisionHandler != nil {
		j.collisionHandler = cfg.collisionHandler
		j.collisionHandlerTypes = cfg.collisionHandlerTypes
	}

	// Check if any overlays are configured
	hasOverlays := len(cfg.preJoinOverlays) > 0 ||
		len(cfg.preJoinOverlayFiles) > 0 ||
		cfg.postJoinOverlay != nil ||
		cfg.postJoinOverlayFile != nil ||
		len(cfg.specOverlays) > 0 ||
		len(cfg.specOverlayFiles) > 0

	// Fast path: no overlays configured, use original logic
	if !hasOverlays {
		return joinWithoutOverlays(j, cfg)
	}

	// Slow path: overlays require us to parse, transform, then join
	return joinWithOverlays(j, cfg)
}

// joinWithoutOverlays handles the original join logic without overlay processing
func joinWithoutOverlays(j *Joiner, cfg *joinConfig) (*JoinResult, error) {
	// Route to appropriate join method based on input sources
	if len(cfg.filePaths) > 0 && len(cfg.parsedDocs) == 0 {
		return j.Join(cfg.filePaths)
	}
	if len(cfg.parsedDocs) > 0 && len(cfg.filePaths) == 0 {
		return j.JoinParsed(cfg.parsedDocs)
	}
	// Mixed: parse file paths and append to parsed docs
	allDocs := make([]parser.ParseResult, 0, len(cfg.parsedDocs)+len(cfg.filePaths))
	allDocs = append(allDocs, cfg.parsedDocs...)

	p := parser.New()
	for _, path := range cfg.filePaths {
		result, err := p.Parse(path)
		if err != nil {
			return nil, fmt.Errorf("joiner: failed to parse %s: %w", path, err)
		}
		if len(result.Errors) > 0 {
			return nil, fmt.Errorf("joiner: %s has %d parse error(s)", path, parseerrors.Count(result.Errors))
		}
		allDocs = append(allDocs, *result)
	}
	return j.JoinParsed(allDocs)
}

// joinWithOverlays handles join with overlay processing
func joinWithOverlays(j *Joiner, cfg *joinConfig) (*JoinResult, error) {
	// Step 1: Parse all overlay files
	preOverlays, err := parseOverlayList(cfg.preJoinOverlays, cfg.preJoinOverlayFiles)
	if err != nil {
		return nil, fmt.Errorf("joiner: pre-join overlay: %w", err)
	}

	postOverlay, err := overlay.ParseOverlaySingle(cfg.postJoinOverlay, cfg.postJoinOverlayFile)
	if err != nil {
		return nil, fmt.Errorf("joiner: post-join overlay: %w", err)
	}

	specOverlays, err := mergeSpecOverlays(cfg.specOverlays, cfg.specOverlayFiles)
	if err != nil {
		return nil, fmt.Errorf("joiner: spec overlay: %w", err)
	}

	// Step 2: Parse all input documents
	allDocs := make([]parser.ParseResult, 0, len(cfg.parsedDocs)+len(cfg.filePaths))
	docIdentifiers := make([]string, 0, len(cfg.parsedDocs)+len(cfg.filePaths))

	// Add pre-parsed documents
	for i, doc := range cfg.parsedDocs {
		allDocs = append(allDocs, doc)
		docIdentifiers = append(docIdentifiers, strconv.Itoa(i))
	}

	// Parse file paths
	p := parser.New()
	for _, path := range cfg.filePaths {
		result, err := p.Parse(path)
		if err != nil {
			return nil, fmt.Errorf("joiner: failed to parse %s: %w", path, err)
		}
		if len(result.Errors) > 0 {
			return nil, fmt.Errorf("joiner: %s has %d parse error(s)", path, parseerrors.Count(result.Errors))
		}
		allDocs = append(allDocs, *result)
		docIdentifiers = append(docIdentifiers, path)
	}

	// Step 3: Apply pre-join overlays to all documents
	// After overlay application, we must re-parse to restore typed documents
	applier := overlay.NewApplier()
	var overlayWarnings JoinWarnings
	for i := range allDocs {
		needsReparse := false
		source := allDocs[i].SourcePath
		for n, o := range preOverlays {
			result, err := applier.ApplyParsed(&allDocs[i], o)
			if err != nil {
				return nil, fmt.Errorf("joiner: applying pre-join overlay to doc %d: %w", i, err)
			}
			allDocs[i].Document = result.Document
			needsReparse = true
			stage := fmt.Sprintf("pre-join overlay[%d] on %s", n, sourceName(source, i))
			overlayWarnings = appendOverlayWarnings(overlayWarnings, stage, sourceName(source, i), result)
		}

		// Check for spec-specific overlay
		if o, ok := specOverlays[docIdentifiers[i]]; ok {
			result, err := applier.ApplyParsed(&allDocs[i], o)
			if err != nil {
				return nil, fmt.Errorf("joiner: applying spec overlay to %s: %w", docIdentifiers[i], err)
			}
			allDocs[i].Document = result.Document
			needsReparse = true
			stage := "overlay for " + sourceName(source, i)
			overlayWarnings = appendOverlayWarnings(overlayWarnings, stage, sourceName(source, i), result)
		}

		// Re-parse to restore typed document if overlays were applied
		if needsReparse {
			reparsed, err := overlay.ReparseDocument(&allDocs[i], allDocs[i].Document)
			if err != nil {
				return nil, fmt.Errorf("joiner: failed to reparse doc %d after overlay: %w", i, err)
			}
			allDocs[i] = *reparsed
		}
	}

	// Step 4: Perform the join
	joinResult, err := j.JoinParsed(allDocs)
	if err != nil {
		return nil, err
	}

	// Step 5: Apply post-join overlay
	if postOverlay != nil {
		postResult, err := applier.ApplyParsed(&parser.ParseResult{
			Document:     joinResult.Document,
			SourceFormat: joinResult.SourceFormat,
		}, postOverlay)
		if err != nil {
			return nil, fmt.Errorf("joiner: applying post-join overlay: %w", err)
		}
		joinResult.Document = postResult.Document
		overlayWarnings = appendOverlayWarnings(overlayWarnings, "post-join overlay", "", postResult)
	}
	for _, w := range overlayWarnings {
		joinResult.AddWarning(w)
	}

	return joinResult, nil
}

// appendOverlayWarnings adds one join warning for each warning of the overlay
// package (an action whose target matched no node or that failed, a null that
// left the target's value as it is), so the join reports it as overlay.Apply
// does.
func appendOverlayWarnings(warnings JoinWarnings, stage, sourceFile string, result *overlay.ApplyResult) JoinWarnings {
	for _, w := range result.StructuredWarnings {
		warnings = append(warnings, &JoinWarning{
			Category:   WarnOverlayAction,
			Path:       w.Target,
			Message:    stage + ": " + w.String(),
			SourceFile: sourceFile,
			Severity:   severity.SeverityWarning,
			Context: map[string]any{
				"action_index": w.ActionIndex,
				"target":       w.Target,
				"category":     string(w.Category),
			},
		})
	}
	return warnings
}

// parseOverlayList parses and combines overlay instances and files
func parseOverlayList(overlays []*overlay.Overlay, files []string) ([]*overlay.Overlay, error) {
	result := make([]*overlay.Overlay, 0, len(overlays)+len(files))
	result = append(result, overlays...)

	for _, path := range files {
		o, err := overlay.ParseOverlayFile(path)
		if err != nil {
			return nil, fmt.Errorf("failed to parse %s: %w", path, err)
		}
		result = append(result, o)
	}

	return result, nil
}

// mergeSpecOverlays combines spec overlay instances and files
func mergeSpecOverlays(overlays map[string]*overlay.Overlay, files map[string]string) (map[string]*overlay.Overlay, error) {
	if len(overlays) == 0 && len(files) == 0 {
		return nil, nil
	}

	result := make(map[string]*overlay.Overlay)

	// Copy existing overlays
	for k, v := range overlays {
		result[k] = v
	}

	// Parse and add file overlays (files override instances if same key)
	for spec, path := range files {
		o, err := overlay.ParseOverlayFile(path)
		if err != nil {
			return nil, fmt.Errorf("failed to parse overlay for %s: %w", spec, err)
		}
		result[spec] = o
	}

	return result, nil
}

// applyOptions applies option functions and validates configuration
func applyOptions(opts ...Option) (*joinConfig, error) {
	cfg := &joinConfig{
		filePaths:  make([]string, 0),
		parsedDocs: make([]parser.ParseResult, 0),
	}

	for _, opt := range opts {
		if err := opt(cfg); err != nil {
			return nil, err
		}
	}

	// Validate at least 2 documents total
	totalDocs := len(cfg.filePaths) + len(cfg.parsedDocs)
	if totalDocs < 2 {
		return nil, fmt.Errorf("joiner: at least 2 documents are required for joining, got %d", totalDocs)
	}

	return cfg, nil
}

// Helper functions for option defaults
func valueOrDefault[T any](ptr *T, defaultVal T) T {
	if ptr == nil {
		return defaultVal
	}
	return *ptr
}

func boolValueOrDefault(ptr *bool, defaultVal bool) bool {
	if ptr == nil {
		return defaultVal
	}
	return *ptr
}

func stringValueOrDefault(ptr *string, defaultVal string) string {
	if ptr == nil {
		return defaultVal
	}
	return *ptr
}

func mapValueOrDefault(m map[string]string, defaultVal map[string]string) map[string]string {
	if m == nil {
		return defaultVal
	}
	return m
}

// WithFilePaths specifies file paths as input sources
func WithFilePaths(paths ...string) Option {
	return func(cfg *joinConfig) error {
		cfg.filePaths = append(cfg.filePaths, paths...)
		return nil
	}
}

// WithParsed specifies parsed ParseResults as input sources.
//
// See Joiner.JoinParsed for what the join does and does not do to them.
func WithParsed(docs ...parser.ParseResult) Option {
	return func(cfg *joinConfig) error {
		cfg.parsedDocs = append(cfg.parsedDocs, docs...)
		return nil
	}
}

// WithConfig applies an entire JoinerConfig struct
// This is useful for reusing existing configurations or loading from files
func WithConfig(config JoinerConfig) Option {
	return func(cfg *joinConfig) error {
		cfg.defaultStrategy = &config.DefaultStrategy
		cfg.pathStrategy = &config.PathStrategy
		cfg.schemaStrategy = &config.SchemaStrategy
		cfg.componentStrategy = &config.ComponentStrategy
		cfg.extensionStrategy = &config.ExtensionStrategy
		cfg.deduplicateTags = &config.DeduplicateTags
		cfg.mergeArrays = &config.MergeArrays
		cfg.renameTemplate = &config.RenameTemplate
		cfg.namespacePrefix = config.NamespacePrefix
		cfg.alwaysApplyPrefix = &config.AlwaysApplyPrefix
		cfg.equivalenceMode = &config.EquivalenceMode
		cfg.equivalenceDocs = &config.EquivalenceDocs
		cfg.collisionReport = &config.CollisionReport
		cfg.semanticDeduplication = &config.SemanticDeduplication
		cfg.deduplicationScope = &config.DeduplicationScope
		cfg.deduplicationMode = &config.DeduplicationMode
		cfg.deduplicationReport = &config.DeduplicationReport
		cfg.operationContext = &config.OperationContext
		cfg.primaryOperationPolicy = &config.PrimaryOperationPolicy
		cfg.maxWarnings = config.MaxWarnings
		cfg.maxWarningBytes = config.MaxWarningBytes
		return nil
	}
}

// WithDefaultStrategy sets the global collision strategy
func WithDefaultStrategy(strategy CollisionStrategy) Option {
	return func(cfg *joinConfig) error {
		cfg.defaultStrategy = &strategy
		return nil
	}
}

// WithPathStrategy sets the collision strategy for paths
func WithPathStrategy(strategy CollisionStrategy) Option {
	return func(cfg *joinConfig) error {
		cfg.pathStrategy = &strategy
		return nil
	}
}

// WithSchemaStrategy sets the collision strategy for schemas/definitions
func WithSchemaStrategy(strategy CollisionStrategy) Option {
	return func(cfg *joinConfig) error {
		cfg.schemaStrategy = &strategy
		return nil
	}
}

// WithComponentStrategy sets the collision strategy for components
func WithComponentStrategy(strategy CollisionStrategy) Option {
	return func(cfg *joinConfig) error {
		cfg.componentStrategy = &strategy
		return nil
	}
}

// WithExtensionStrategy sets the collision strategy for the document root and
// components only; no other node. On those two objects it decides a
// specification extension ("x-" key) that two documents give different
// values, and any other key the specification does not define is not carried
// and is reported as a WarnUnrecognizedKeysDropped warning. On any other
// object, an extension or other key travels with its object, and is lost with
// it when the join keeps another document's. Equal values are not a
// collision, and the collision handler is not consulted.
// Valid values are StrategyAcceptLeft (the default), StrategyAcceptRight and
// StrategyFailOnCollision; the join refuses any other.
func WithExtensionStrategy(strategy CollisionStrategy) Option {
	return func(cfg *joinConfig) error {
		cfg.extensionStrategy = &strategy
		return nil
	}
}

// WithDeduplicateTags enables or disables tag deduplication
// Default: true
func WithDeduplicateTags(enabled bool) Option {
	return func(cfg *joinConfig) error {
		cfg.deduplicateTags = &enabled
		return nil
	}
}

// WithMergeArrays enables or disables array merging: security, and the consumes
// and produces of OAS 2.0.
// Default: true
func WithMergeArrays(enabled bool) Option {
	return func(cfg *joinConfig) error {
		cfg.mergeArrays = &enabled
		return nil
	}
}

// WithRenameTemplate sets the Go template for renamed schema names
// Default: "{{.Name}}_{{.Source}}"
// Available variables: {{.Name}}, {{.Source}}, {{.Index}}, {{.Suffix}}
func WithRenameTemplate(template string) Option {
	return func(cfg *joinConfig) error {
		cfg.renameTemplate = &template
		return nil
	}
}

// WithNamespacePrefix adds a namespace prefix mapping for a source file.
// When schemas from a source file collide (or when AlwaysApplyPrefix is true),
// the prefix is applied to schema names: e.g., "User" -> "Users_User"
// Can be called multiple times to add multiple mappings.
func WithNamespacePrefix(sourcePath, prefix string) Option {
	return func(cfg *joinConfig) error {
		if cfg.namespacePrefix == nil {
			cfg.namespacePrefix = make(map[string]string)
		}
		cfg.namespacePrefix[sourcePath] = prefix
		return nil
	}
}

// WithAlwaysApplyPrefix enables or disables applying namespace prefix to all schemas,
// not just those that collide. When false (default), prefix is only applied on collision.
func WithAlwaysApplyPrefix(enabled bool) Option {
	return func(cfg *joinConfig) error {
		cfg.alwaysApplyPrefix = &enabled
		return nil
	}
}

// WithEquivalenceMode sets the schema comparison mode for deduplication
// Valid values: "none", "shallow", "deep"
// Default: "none"
func WithEquivalenceMode(mode string) Option {
	return func(cfg *joinConfig) error {
		if !IsValidEquivalenceMode(mode) {
			return fmt.Errorf("invalid equivalence mode %q: valid values are none, shallow, deep", mode)
		}
		cfg.equivalenceMode = &mode
		return nil
	}
}

// WithEquivalenceDocs controls whether documentation metadata (title,
// description, example, examples) participates in schema equivalence.
// Valid values: "include" (default, strict), "ignore" (legacy loose).
//
// When "include" (strict), semantic deduplication refuses to merge schemas
// that differ only in their prose. This preserves reference-site
// documentation accuracy: a schema referenced from a 403 response won't be
// consolidated with a schema whose description applies to 400 errors.
//
// When "ignore" (loose), documentation differences are treated as
// inconsequential for equivalence. Use when you explicitly accept that the
// surviving canonical schema's docs will replace docs at every $ref site.
func WithEquivalenceDocs(mode string) Option {
	return func(cfg *joinConfig) error {
		if !IsValidEquivalenceDocs(mode) {
			return fmt.Errorf("invalid equivalence docs %q: valid values are include, ignore", mode)
		}
		cfg.equivalenceDocs = &mode
		return nil
	}
}

// WithCollisionReport enables or disables detailed collision reporting
// Default: false
func WithCollisionReport(enabled bool) Option {
	return func(cfg *joinConfig) error {
		cfg.collisionReport = &enabled
		return nil
	}
}

// WithSemanticDeduplication enables or disables semantic schema deduplication.
// When enabled, after merging all documents, the joiner identifies semantically
// identical schemas and consolidates them to a single canonical schema.
//
// Schema names that one schema tree references are held apart (e.g., if Shipment
// requires both OriginAddress and DestinationAddress, both persist even if
// structurally identical). Other equivalent schemas consolidate to one survivor:
// a name a document declared beats a name a collision rename invented, and by
// default the rest sorts alphabetically (e.g., "Address" beats "Location"). See
// the "Which Name Survives" section of joiner/deep_dive.md.
//
// By default the other names are removed and every reference to them is
// rewritten to the survivor. WithDeduplicationMode changes both that and the
// ranking above.
// Default: false
func WithSemanticDeduplication(enabled bool) Option {
	return func(cfg *joinConfig) error {
		cfg.semanticDeduplication = &enabled
		return nil
	}
}

// WithOperationContext enables operation-aware context in rename templates.
// When enabled, the joiner builds a reference graph for each document to
// populate operation-derived fields like Path, Method, OperationID, and Tags.
// This enables templates like "{{.OperationID | pascalCase}}{{.Name}}".
//
// The operation is read from the document that declared the schema being
// renamed, whichever side of the collision that is.
func WithOperationContext(enabled bool) Option {
	return func(cfg *joinConfig) error {
		cfg.operationContext = &enabled
		return nil
	}
}

// WithPrimaryOperationPolicy sets the policy for selecting the primary operation
// when a schema is referenced by multiple operations. The primary operation's
// context is used for the single-value fields (Path, Method, OperationID, Tags).
// Aggregate fields (AllPaths, AllMethods, etc.) always contain all references.
func WithPrimaryOperationPolicy(policy PrimaryOperationPolicy) Option {
	return func(cfg *joinConfig) error {
		cfg.primaryOperationPolicy = &policy
		return nil
	}
}

// WithSourceMaps provides SourceMaps for all input documents.
// The map keys should match the file paths used when parsing (e.g., ParseResult.SourcePath).
// When provided, collision errors and events include line/column information
// for both sides of the collision, enabling precise error reporting.
func WithSourceMaps(maps map[string]*parser.SourceMap) Option {
	return func(cfg *joinConfig) error {
		cfg.sourceMaps = maps
		return nil
	}
}

// WithCollisionHandler registers a handler called when collisions are detected.
// The handler receives full context and can resolve, observe, or delegate.
// If the handler returns an error, it's logged as a warning and the configured
// strategy is used instead.
//
// By default, the handler is called for all collision types. Use
// WithCollisionHandlerFor to handle specific types only.
func WithCollisionHandler(handler CollisionHandler) Option {
	return func(cfg *joinConfig) error {
		if handler == nil {
			return fmt.Errorf("collision handler cannot be nil")
		}
		cfg.collisionHandler = handler
		cfg.collisionHandlerTypes = nil // nil/empty means all types
		return nil
	}
}

// WithCollisionHandlerFor registers a handler for specific collision types only.
// Collisions of other types use the configured strategy without invoking the handler.
func WithCollisionHandlerFor(handler CollisionHandler, types ...CollisionType) Option {
	return func(cfg *joinConfig) error {
		if handler == nil {
			return fmt.Errorf("collision handler cannot be nil")
		}
		if len(types) == 0 {
			return fmt.Errorf("at least one collision type must be specified")
		}
		cfg.collisionHandler = handler
		cfg.collisionHandlerTypes = make(map[CollisionType]bool, len(types))
		for _, t := range types {
			cfg.collisionHandlerTypes[t] = true
		}
		return nil
	}
}

// WithDeduplicationScope selects which names semantic deduplication may fold
// into another. It has no effect unless WithSemanticDeduplication is enabled.
//
// Valid values:
//
//   - "all" (default): fold any equivalent name.
//   - "generated-only": fold only names a collision rename generated, leaving
//     every name a document declared under its own name.
//
// "generated-only" suits a caller publishing the joined document to consumers
// that refer to its schema names, such as a generated client SDK: a generated
// alias is a name nothing upstream refers to, while removing a declared name
// is a breaking change (#543).
//
// A group mixing the two still consolidates: the generated names fold into the
// declared name that outranks them, and every declared name keeps its own
// schema.
func WithDeduplicationScope(scope DeduplicationScope) Option {
	return func(cfg *joinConfig) error {
		if !IsValidDeduplicationScope(string(scope)) {
			return fmt.Errorf("invalid deduplication scope %q: valid values are %s",
				scope, strings.Join(ValidDeduplicationScopes(), ", "))
		}
		cfg.deduplicationScope = &scope
		return nil
	}
}

// WithDeduplicationMode selects what semantic deduplication does with the names
// it consolidates. It has no effect unless WithSemanticDeduplication is enabled.
//
// Joining three documents that each name one shape, pets.json first:
//
//	"remove" (default)                  "pointer"
//	definitions:                        definitions:
//	  orders.Marker: {properties: ...}    pets.Label:    {properties: ...}
//	                                      orders.Marker: {$ref: pets.Label}
//	                                      store.Tag:     {$ref: pets.Label}
//
//	GET /pets returns orders.Marker     GET /pets returns pets.Label
//
// Both store the shape once. "remove" deletes the other names and repoints
// their references at the survivor. "pointer" leaves each one an entry of its
// own, a bare $ref, and rewrites no reference, so every name still resolves.
// Use it when consumers refer to these names: generate -types emits
// "type StoreTag = PetsLabel", so code naming any of them keeps compiling
// (#553). WithDeduplicationScope avoids the same breakage the other way, by
// declining to consolidate declared names at all.
//
// The survivor differs too. "remove" picks it the way the collision collapse
// does, so the two passes agree (#498): a declared name beats a generated one,
// then alphabetical order, which is why orders.Marker wins above. "pointer"
// ranks a name the earliest document declared ahead of that alphabetical
// tiebreak, so pets.Label wins and the Pets response keeps a Pets name.
//
// One cost: OAS 2.0 ignores a $ref's siblings, so a pointer carries no
// description of its own. Where documents described the shape differently, the
// survivor's description is what remains.
func WithDeduplicationMode(mode DeduplicationMode) Option {
	return func(cfg *joinConfig) error {
		if !IsValidDeduplicationMode(string(mode)) {
			return fmt.Errorf("invalid deduplication mode %q: valid values are %s",
				mode, strings.Join(ValidDeduplicationModes(), ", "))
		}
		cfg.deduplicationMode = &mode
		return nil
	}
}

// WithDeduplicationReport enables per-consolidation reporting on
// JoinResult.Consolidations: each surviving name, the names folded into it,
// whether a rename generated each, and whether the document kept it as a $ref
// rather than removing it (see [WithDeduplicationMode]).
//
// It exists because diffing the joined document against its inputs cannot tell
// a generated alias from a declared name some other pass removed. Default:
// false.
func WithDeduplicationReport(enabled bool) Option {
	return func(cfg *joinConfig) error {
		cfg.deduplicationReport = &enabled
		return nil
	}
}

// WithMaxWarnings sets the most warnings the result keeps (see
// JoinerConfig.MaxWarnings). The rest are counted in the result's
// OmittedWarnings.
// Default: 0, which is 100,000. A negative number is no limit.
func WithMaxWarnings(count int) Option {
	return func(cfg *joinConfig) error {
		cfg.maxWarnings = count
		return nil
	}
}

// WithMaxWarningBytes sets about how much text the warnings the result keeps
// may hold (see JoinerConfig.MaxWarningBytes).
// Default: 0, which is 64 MiB. A negative number is no limit.
func WithMaxWarningBytes(bytes int) Option {
	return func(cfg *joinConfig) error {
		cfg.maxWarningBytes = bytes
		return nil
	}
}
