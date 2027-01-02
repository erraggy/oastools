package joiner

import (
	"fmt"
	"slices"

	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/parser"
)

// joinOAS3Documents joins multiple OAS 3.x documents
func (j *Joiner) joinOAS3Documents(docs []parser.ParseResult, opening JoinWarnings) (*JoinResult, error) {
	// Start with a copy of the first document
	baseDoc, ok := docs[0].OAS3Document()
	if !ok || baseDoc == nil {
		return nil, fmt.Errorf("joiner: first document is not a valid OAS 3.x document")
	}

	// The rewriting after the merge needs to know which document contributed what.
	sources := make([]*parser.OAS3Document, len(docs))
	for i, doc := range docs {
		oas3Doc, ok := doc.OAS3Document()
		if !ok || oas3Doc == nil {
			return nil, fmt.Errorf("joiner: document at index %d (path: %s) is not a valid OAS 3.x document", i, doc.SourcePath)
		}
		// If already present, store a copy: the two positions would otherwise share
		// every schema, and keeping both sides would store one schema under two
		// names (#481).
		if slices.Contains(sources[:i], oas3Doc) {
			oas3Doc = oas3Doc.DeepCopy()
		}
		sources[i] = oas3Doc
	}

	result := j.newResult(docs, opening)

	// Before anything reads a source, since this replaces every one when the
	// joined document's servers would misstate where a path is served.
	rootServersFrom, err := j.mountOAS3(sources, docs, result)
	if err != nil {
		return nil, err
	}
	baseDoc = sources[0]
	result.root.servers = baseDoc.Servers

	capacity := oas3JoinCapacity(sources)
	result.origins = make(map[originKey]schemaOrigin, capacity.origins)

	// Create the joined document starting with the base
	joined := &parser.OAS3Document{
		OpenAPI:           result.Version,
		Info:              copyInfo(baseDoc.Info),
		JSONSchemaDialect: baseDoc.JSONSchemaDialect,
		Self:              joinedSelf(baseDoc, result.OASVersion),
		Servers:           copyServers(baseDoc.Servers),
		Paths:             make(parser.Paths, capacity.paths),
		Webhooks:          make(map[string]*parser.PathItem),
		Components:        &parser.Components{},
		Security:          copySecurityRequirements(baseDoc.Security),
		Tags:              copyTags(baseDoc.Tags),
		ExternalDocs:      copyExternalDocs(baseDoc.ExternalDocs),
		OASVersion:        result.OASVersion,
	}

	// Initialize component maps
	joined.Components.Schemas = make(map[string]*parser.Schema, capacity.schemas)
	joined.Components.Responses = make(map[string]*parser.Response)
	joined.Components.Parameters = make(map[string]*parser.Parameter)
	joined.Components.Examples = make(map[string]*parser.Example)
	joined.Components.RequestBodies = make(map[string]*parser.RequestBody)
	joined.Components.Headers = make(map[string]*parser.Header)
	joined.Components.SecuritySchemes = make(map[string]*parser.SecurityScheme)
	joined.Components.Links = make(map[string]*parser.Link)
	joined.Components.Callbacks = make(map[string]*parser.Callback)
	joined.Components.CallbackRefs = make(map[string]*parser.Reference)
	joined.Components.PathItems = make(map[string]*parser.PathItem)
	joined.Components.MediaTypes = make(map[string]*parser.MediaType)

	// Before any merging, so a rename is checked against the names every
	// document declares rather than only the ones merged ahead of it (#547).
	result.reserveNames = func() map[string]bool {
		return j.reserveDeclaredNames(sourcePaths(docs), func(docIndex int) map[string]*parser.Schema {
			if sources[docIndex].Components == nil {
				return nil
			}
			return sources[docIndex].Components.Schemas
		})
	}

	graphs := newRefGraphs(j.config.OperationContext, func(docIndex int) *RefGraph {
		src := sources[docIndex]
		return buildRefGraphOAS3(src, src.OASVersion)
	})

	// Merge all documents
	for i, doc := range docs {
		oas3Doc := sources[i]
		ctx := documentContext{
			filePath: doc.SourcePath,
			docIndex: i,
			result:   &doc,
		}

		// Merge paths
		pathStrategy := j.getEffectiveStrategy(j.config.PathStrategy)
		if err := j.mergePathsMap(joined.Paths, oas3Doc.Paths, pathStrategy, ctx, result); err != nil {
			return nil, err
		}
		// The join has failed, and only the paths of the remaining documents
		// are still read, for the collisions the error reports.
		if len(result.refusedPaths) > 0 {
			continue
		}

		if err := j.mergeExtensions(&joined.Extra, oas3Doc.Extra, rootExtensions, ctx, result); err != nil {
			return nil, err
		}
		j.checkSelf(joined, oas3Doc, ctx, result)
		// Only the first document's jsonSchemaDialect is copied into the joined
		// document, but every one written below OAS 3.1 is reported.
		if !j.keepDialect(oas3Doc.JSONSchemaDialect, ctx, result) && i == 0 {
			joined.JSONSchemaDialect = ""
		}
		j.checkDialect(joined, oas3Doc, ctx, result)

		// Merge webhooks (OAS 3.1+)
		// In name order, so the collision reported is the same on every run.
		webhooks := oas3Doc.Webhooks
		if !j.keepWebhooks(webhooks, ctx, result) {
			webhooks = nil
			result.withheldWebhooks = append(result.withheldWebhooks, ctx)
		}
		for _, name := range maputil.SortedKeys(webhooks) {
			webhook := oas3Doc.Webhooks[name]
			existingWebhook, exists := joined.Webhooks[name]
			if exists {
				jsonPath := fmt.Sprintf("$.webhooks.%s", name)
				result.CollisionCount++
				left := result.originOf(sectionWebhooks, name)
				leftSource, leftName := left.filePath, left.name()

				// Invoke collision handler if registered and applicable
				if j.collisionHandler != nil && j.shouldInvokeHandler(CollisionTypeWebhook) {
					collision := CollisionContext{
						Type:               CollisionTypeWebhook,
						Name:               name,
						JSONPath:           jsonPath,
						LeftSource:         leftSource,
						LeftLocation:       j.getLocationPtr(leftSource, jsonPath),
						LeftValue:          existingWebhook,
						RightSource:        ctx.filePath,
						RightLocation:      j.getLocationPtr(ctx.filePath, jsonPath),
						RightValue:         webhook,
						ConfiguredStrategy: pathStrategy,
					}

					resolution, handlerErr := j.collisionHandler(collision)
					if handlerErr != nil {
						// Log warning and fall back to configured strategy
						line, col := j.getLocation(ctx.filePath, jsonPath)
						result.AddWarning(NewHandlerErrorWarning(
							jsonPath,
							fmt.Sprintf("collision handler error: %v; using %s strategy", handlerErr, pathStrategy),
							ctx.name(), line, col,
						))
						// Fall through to strategy handling below
					} else {
						// Apply the resolution
						handled, shouldOverwrite, err := j.applyComponentResolution(componentResolutionParams{
							collision:  collision,
							resolution: resolution,
							result:     result,
							ctx:        ctx,
						})
						if err != nil {
							return nil, err
						}
						if handled {
							if shouldOverwrite {
								joined.Webhooks[name] = webhook
								result.recordOrigin(sectionWebhooks, name, ctx)
							}
							continue // Resolution handled, skip strategy handling
						}
						// ResolutionContinue falls through to strategy handling
					}
				}

				// Default strategy handling (or fallback from handler)
				if err := j.handleCollision(name, "webhooks", pathStrategy, leftSource, ctx.filePath); err != nil {
					return nil, err
				}
				if j.shouldOverwrite(pathStrategy) {
					joined.Webhooks[name] = webhook
					result.recordOrigin(sectionWebhooks, name, ctx)
					line, col := j.getLocation(ctx.filePath, jsonPath)
					result.AddWarning(NewWebhookCollisionWarning(name, "overwritten", leftName, ctx.name(), line, col))
				} else {
					line, col := j.getLocation(ctx.filePath, jsonPath)
					result.AddWarning(NewWebhookCollisionWarning(name, "kept existing value", leftName, ctx.name(), line, col))
				}
			} else {
				joined.Webhooks[name] = webhook
				result.recordOrigin(sectionWebhooks, name, ctx)
			}
		}

		// Merge components
		if oas3Doc.Components != nil {
			if err := j.mergeOAS3Components(joined.Components, oas3Doc.Components, ctx, result, graphs); err != nil {
				return nil, err
			}
		}

		// servers are settled by mountOAS3 before the merge: the documents either
		// name the same ones, which the base states, or each path item its own.

		// Merge security requirements (if configured)
		if j.config.MergeArrays && i > 0 {
			joined.Security = mergeSecurityRequirements(joined.Security, oas3Doc.Security)
		}

		// Merge tags. The first document's are copied with the joined document.
		merged := 0
		if i > 0 {
			merged = len(joined.Tags)
			joined.Tags = j.mergeTags(joined.Tags, oas3Doc.Tags)
		}
		j.tagFieldsInVersion(joined.Tags[merged:], oas3Doc.Tags, ctx, result)

		// Info object is always taken from the first document
		// Additional info sections from subsequent documents are ignored
	}

	if err := result.refusedPathsError(); err != nil {
		return nil, err
	}

	result.Document = joined

	// Taken before the collapse, which redirects a rename onto the name it kept:
	// a set taken afterwards would report that name as generated (#498).
	result.generated = result.scope.generatedNames()

	// The renames are all known and none is applied yet, which is the one point
	// at which a schema headed for a collapse can be dropped rather than
	// rewritten and copied (#487).
	var owner map[any]int
	if !result.scope.empty() || j.needsDeclarationOrder(len(joined.Components.Schemas)) {
		owner = ownersOAS3(sources)
	}
	if !result.scope.empty() {
		if err := result.scope.checkMergedAliases(owner); err != nil {
			return nil, err
		}
		j.collapseDeferredRenames(joined.Components.Schemas, owner, result)
	}

	// Before deduplication, so comparison sees references in their final form.
	copied, err := result.scope.applyOAS3(joined, owner)
	if err != nil {
		return nil, fmt.Errorf("joiner: failed to rewrite references after schema renames: %w", err)
	}

	// Apply semantic deduplication if enabled
	if j.config.SemanticDeduplication && len(joined.Components.Schemas) > 1 {
		err := j.deduplicateSchemas(dedupeTarget{
			document: joined,
			schemas:  joined.Components.Schemas,
			version:  joined.OASVersion,
			owner:    owner,
			copied:   copied,
			section:  sectionSchema,
			apply: func(schemas map[string]*parser.Schema) {
				joined.Components.Schemas = schemas
			},
		}, result)
		if err != nil {
			return nil, err
		}
	}

	// The merge writes into a non-nil Paths and Webhooks, but an empty one is
	// still written out (#519), so a join of documents that declared none keeps
	// none.
	if !slices.ContainsFunc(sources, func(doc *parser.OAS3Document) bool {
		return doc.Paths != nil
	}) {
		joined.Paths = nil
	}
	// OAS 3.0 has no webhooks field, so an empty one is cleared from a result
	// that takes a 3.0 version from its first document. The version is the parse
	// result's, since a document built in Go carries none of its own.
	if (len(joined.Webhooks) == 0 && result.OASVersion < webhooksIntroduced) ||
		!slices.ContainsFunc(sources, func(doc *parser.OAS3Document) bool {
			return doc.Webhooks != nil
		}) {
		joined.Webhooks = nil
	}
	// The merge writes into a non-nil Components as well, which is written as
	// `components: {}` even when empty, so it is kept only when a document wrote
	// one, which is also the only way the merge puts anything in it (#788).
	if !slices.ContainsFunc(sources, func(doc *parser.OAS3Document) bool {
		return doc.Components != nil
	}) {
		joined.Components = nil
	}
	// From what the joined document holds of each document, so nothing a
	// collision strategy discarded is reported.
	views := result.contributedViews(joined, result.viewsWanted())
	reportWebhookRefs(views, result)
	j.reportDialectChanges(views, result)
	reportCarriedComponents(joined.Components, result)

	j.rootInVersion(joined.Info, joined.ExternalDocs, joined.Servers, docs, rootServersFrom, result)

	result.Stats = parser.GetDocumentStats(joined)

	return result, nil
}

// mergeOAS3Components merges components from source into target
func (j *Joiner) mergeOAS3Components(target, source *parser.Components, ctx documentContext, result *JoinResult, graphs *refGraphs) error {
	schemaStrategy := j.getEffectiveStrategy(j.config.SchemaStrategy)
	componentStrategy := j.getEffectiveStrategy(j.config.ComponentStrategy)

	// Merge schemas with detailed warnings
	if err := j.mergeSchemas(target.Schemas, source.Schemas, schemaStrategy, ctx, result, graphs); err != nil {
		return err
	}

	// Merge other components
	if err := j.mergeResponses(target.Responses, source.Responses, componentStrategy, ctx, result); err != nil {
		return err
	}
	if err := j.mergeParameters(target.Parameters, source.Parameters, componentStrategy, ctx, result); err != nil {
		return err
	}
	if err := j.mergeExamples(target.Examples, source.Examples, componentStrategy, ctx, result); err != nil {
		return err
	}
	if err := j.mergeRequestBodies(target.RequestBodies, source.RequestBodies, componentStrategy, ctx, result); err != nil {
		return err
	}
	if err := j.mergeHeaders(target.Headers, source.Headers, componentStrategy, ctx, result); err != nil {
		return err
	}
	if err := j.mergeSecuritySchemes(target.SecuritySchemes, source.SecuritySchemes, componentStrategy, ctx, result); err != nil {
		return err
	}
	if err := j.mergeLinks(target.Links, source.Links, componentStrategy, ctx, result); err != nil {
		return err
	}
	if err := j.mergeAllCallbacks(target, source, componentStrategy, ctx, result); err != nil {
		return err
	}
	if err := j.mergePathItems(target.PathItems, source.PathItems, componentStrategy, ctx, result); err != nil {
		return err
	}
	if err := j.mergeMediaTypes(target.MediaTypes, source.MediaTypes, componentStrategy, ctx, result); err != nil {
		return err
	}

	return j.mergeExtensions(&target.Extra, source.Extra, componentsExtensions, ctx, result)
}

// mergeSchemas is a specialized merger for schemas with detailed warnings
func (j *Joiner) mergeSchemas(target, source map[string]*parser.Schema, strategy CollisionStrategy, ctx documentContext, result *JoinResult, graphs *refGraphs) error {
	sourceGraph := graphs.forDoc(ctx.docIndex)

	// Get namespace prefix for this source (if configured)
	sourcePrefix := j.getNamespacePrefix(ctx.filePath)

	for _, name := range maputil.SortedKeys(source) {
		schema := source[name]
		// Determine the effective name for this schema
		effectiveName := name

		// If AlwaysApplyPrefix is true and source has a prefix, apply it to all schemas
		if j.config.AlwaysApplyPrefix && sourcePrefix != "" {
			effectiveName = j.generatePrefixedSchemaName(name, sourcePrefix)

			// Register rename for reference rewriting (original name -> prefixed name)
			result.scope.registerRight(ctx.docIndex, name, effectiveName)

			line, col := j.getLocation(ctx.filePath, fmt.Sprintf("$.components.schemas.%s", name))
			result.AddWarning(NewNamespacePrefixWarning(name, effectiveName, sectionSchema, ctx.name(), line, col))
		}

		if _, exists := target[effectiveName]; exists {
			// Handle collision based on strategy
			result.CollisionCount++

			// The left side is whichever document contributed the schema now under
			// this name, which is the first only until something replaces it.
			left := result.originOf(sectionSchemas, effectiveName)
			leftSource, leftName := left.filePath, left.name()

			// Invoke collision handler if configured
			if j.shouldInvokeHandler(CollisionTypeSchema) {
				collision := CollisionContext{
					Type:               CollisionTypeSchema,
					Name:               effectiveName,
					JSONPath:           fmt.Sprintf("$.components.schemas.%s", effectiveName),
					LeftSource:         leftSource,
					LeftLocation:       j.getLocationPtr(leftSource, fmt.Sprintf("$.components.schemas.%s", effectiveName)),
					LeftValue:          target[effectiveName],
					RightSource:        ctx.filePath,
					RightLocation:      j.getLocationPtr(ctx.filePath, fmt.Sprintf("$.components.schemas.%s", name)),
					RightValue:         schema,
					RenameInfo:         buildRenameContextPtr(effectiveName, ctx.filePath, ctx.docIndex, sourceGraph, j.config.PrimaryOperationPolicy),
					ConfiguredStrategy: strategy,
				}

				resolution, handlerErr := j.collisionHandler(collision)
				if handlerErr != nil {
					// Log warning and fall back to configured strategy
					line, col := j.getLocation(ctx.filePath, collision.JSONPath)
					result.AddWarning(NewHandlerErrorWarning(
						collision.JSONPath,
						fmt.Sprintf("collision handler error: %v; using %s strategy", handlerErr, strategy),
						ctx.name(), line, col,
					))
					// Fall through to strategy switch below
				} else {
					// Apply the resolution
					applied, err := j.applySchemaResolution(schemaResolutionParams{
						collision:   collision,
						resolution:  resolution,
						target:      target,
						result:      result,
						ctx:         ctx,
						sourceName:  name,
						section:     sectionSchemas,
						sourceGraph: sourceGraph,
						label:       sectionSchema,
					})
					if err != nil {
						return err
					}
					if applied {
						continue // Resolution handled, skip strategy switch
					}
					// ResolutionContinue falls through to strategy switch
				}
			}

			switch strategy {
			case StrategyDeduplicateEquivalent:
				// Use semantic equivalence to determine if schemas are identical
				mode := EquivalenceModeNone
				switch EquivalenceMode(j.config.EquivalenceMode) {
				case EquivalenceModeShallow:
					mode = EquivalenceModeShallow
				case EquivalenceModeDeep:
					mode = EquivalenceModeDeep
				}

				if mode != EquivalenceModeNone {
					eqResult := CompareSchemasWithOptions(target[effectiveName], schema, j.buildCompareOptions(mode))
					if eqResult.Equivalent {
						// Schemas are equivalent, keep existing and skip
						result.scope.registerMerged(sectionSchema, effectiveName, target[effectiveName], schema)
						line, col := j.getLocation(ctx.filePath, fmt.Sprintf("$.components.schemas.%s", name))
						result.AddWarning(NewSchemaDedupWarning(effectiveName, sectionSchema, ctx.name(), line, col))
						j.recordCollisionEvent(result, effectiveName, leftSource, ctx.filePath, strategy, resolutionDeduplicated, "")
						continue
					}
					// Not equivalent, fall back to default strategy or fail
					return fmt.Errorf("schema '%s' collision: not equivalent, deduplicate strategy requires identical schemas (found %d differences)", effectiveName, len(eqResult.Differences))
				}
				return fmt.Errorf("schema '%s' collision: deduplicate strategy requires equivalence mode to be 'shallow' or 'deep'", effectiveName)

			case StrategyRenameLeft:
				// Rename the existing (left) schema and keep the new (right) schema under original name
				// Name it after the contributing document, not always the first (#479).
				leftOrigin := result.originOf(sectionSchemas, effectiveName)
				leftPrefix := j.getNamespacePrefix(leftOrigin.filePath)
				var newName string
				if leftPrefix != "" {
					newName = j.generatePrefixedSchemaName(effectiveName, leftPrefix)
				} else {
					newName = j.generateRenamedSchemaName(effectiveName, leftOrigin.filePath, leftOrigin.docIndex, graphs.forDoc(leftOrigin.docIndex))
				}
				newName = uniqueSchemaName(target, result.reservedNames(), newName)

				// Move existing schema to new name
				target[newName] = target[effectiveName]
				result.moveOrigin(sectionSchemas, effectiveName, newName)

				// Add new schema under original name
				target[effectiveName] = schema
				result.recordOrigin(sectionSchemas, effectiveName, ctx)

				// Only documents merged before this one referenced the moved schema.
				result.scope.registerLeft(ctx.docIndex, effectiveName, newName)

				line, col := j.getLocation(leftOrigin.filePath, fmt.Sprintf("$.components.schemas.%s", effectiveName))
				result.AddWarning(NewSchemaRenamedWarning(effectiveName, newName, sectionSchema, leftOrigin.name(), line, col, true))
				j.recordCollisionEvent(result, effectiveName, leftOrigin.filePath, ctx.filePath, strategy, resolutionRenamed, newName)

			case StrategyDeduplicateOrRename:
				// Rename now, decide later. Whether these two schemas are
				// interchangeable depends on where their references resolve, and
				// documents still to be merged can move those targets, so the
				// verdict cannot be reached here (#487).
				newName := uniqueSchemaName(target, result.reservedNames(), j.renamedRightName(name, effectiveName, sourcePrefix, ctx, sourceGraph))

				target[newName] = schema
				result.recordOrigin(sectionSchemas, newName, ctx)
				result.scope.registerRight(ctx.docIndex, name, newName)

				line, col := j.getLocation(ctx.filePath, fmt.Sprintf("$.components.schemas.%s", name))
				// No warning and no collision event here. Either would be
				// wrong for every rename collapseDeferredRenames withdraws, so
				// both wait until it has decided.
				result.deferred = append(result.deferred, deferredRename{
					name:        effectiveName,
					newName:     newName,
					label:       sectionSchema,
					leftSource:  leftSource,
					rightSource: ctx.filePath,
					rightName:   ctx.name(),
					line:        line,
					column:      col,
				})

			case StrategyRenameRight:
				// Rename the new (right) schema and keep existing (left) schema under original name
				// sourceGraph gives the template operation-aware context for the right/new schema
				newName := uniqueSchemaName(target, result.reservedNames(), j.renamedRightName(name, effectiveName, sourcePrefix, ctx, sourceGraph))

				// Add new schema under renamed name
				target[newName] = schema
				result.recordOrigin(sectionSchemas, newName, ctx)

				// Keep existing schema under original name (no change needed)

				// Only this document referenced the renamed schema.
				result.scope.registerRight(ctx.docIndex, name, newName)

				line, col := j.getLocation(ctx.filePath, fmt.Sprintf("$.components.schemas.%s", name))
				result.AddWarning(NewSchemaRenamedWarning(effectiveName, newName, sectionSchema, ctx.name(), line, col, false))
				j.recordCollisionEvent(result, effectiveName, leftSource, ctx.filePath, strategy, resolutionRenamed, newName)

			default:
				// Handle existing strategies (accept-left, accept-right, fail, fail-on-paths)
				if err := j.handleCollision(effectiveName, "components.schemas", strategy, leftSource, ctx.filePath); err != nil {
					return err
				}
				if j.shouldOverwrite(strategy) {
					target[effectiveName] = schema
					result.recordOrigin(sectionSchemas, effectiveName, ctx)
					line, col := j.getLocation(ctx.filePath, fmt.Sprintf("$.components.schemas.%s", name))
					result.AddWarning(NewSchemaCollisionWarning(effectiveName, "overwritten", "components.schemas", leftName, ctx.name(), line, col))
					j.recordCollisionEvent(result, effectiveName, leftSource, ctx.filePath, strategy, resolutionKeptRight, "")
				} else {
					line, col := j.getLocation(ctx.filePath, fmt.Sprintf("$.components.schemas.%s", name))
					result.AddWarning(NewSchemaCollisionWarning(effectiveName, "kept existing value", "components.schemas", leftName, ctx.name(), line, col))
					j.recordCollisionEvent(result, effectiveName, leftSource, ctx.filePath, strategy, resolutionKeptLeft, "")
				}
			}
		} else {
			target[effectiveName] = schema
			result.recordOrigin(sectionSchemas, effectiveName, ctx)
		}
	}
	return nil
}

// Helper functions for merging specific component types
func (j *Joiner) mergeResponses(target, source map[string]*parser.Response, strategy CollisionStrategy, ctx documentContext, result *JoinResult) error {
	return mergeMap(j, target, source, "components.responses", CollisionTypeResponse, strategy, ctx, result)
}

func (j *Joiner) mergeParameters(target, source map[string]*parser.Parameter, strategy CollisionStrategy, ctx documentContext, result *JoinResult) error {
	return mergeMap(j, target, source, "components.parameters", CollisionTypeParameter, strategy, ctx, result)
}

// mergeMediaTypes merges components.mediaTypes (OAS 3.2+). Its entries carry
// schema references, so renameScope attributes them and the rewriter traverses
// them alongside the other component maps.
func (j *Joiner) mergeMediaTypes(target, source map[string]*parser.MediaType, strategy CollisionStrategy, ctx documentContext, result *JoinResult) error {
	return mergeMap(j, target, source, "components.mediaTypes", CollisionTypeMediaType, strategy, ctx, result)
}

func (j *Joiner) mergeExamples(target, source map[string]*parser.Example, strategy CollisionStrategy, ctx documentContext, result *JoinResult) error {
	return mergeMap(j, target, source, "components.examples", CollisionTypeExample, strategy, ctx, result)
}

func (j *Joiner) mergeRequestBodies(target, source map[string]*parser.RequestBody, strategy CollisionStrategy, ctx documentContext, result *JoinResult) error {
	return mergeMap(j, target, source, "components.requestBodies", CollisionTypeRequestBody, strategy, ctx, result)
}

func (j *Joiner) mergeHeaders(target, source map[string]*parser.Header, strategy CollisionStrategy, ctx documentContext, result *JoinResult) error {
	return mergeMap(j, target, source, "components.headers", CollisionTypeHeader, strategy, ctx, result)
}

func (j *Joiner) mergeSecuritySchemes(target, source map[string]*parser.SecurityScheme, strategy CollisionStrategy, ctx documentContext, result *JoinResult) error {
	return mergeMap(j, target, source, "components.securitySchemes", CollisionTypeSecurityScheme, strategy, ctx, result)
}

func (j *Joiner) mergeLinks(target, source map[string]*parser.Link, strategy CollisionStrategy, ctx documentContext, result *JoinResult) error {
	return mergeMap(j, target, source, "components.links", CollisionTypeLink, strategy, ctx, result)
}

// mergeAllCallbacks merges the components.callbacks section, which two Go maps
// carry between them: see parser.Callback.
//
// They share one namespace, so the same name in different forms is a collision.
// mergeMap only compares like with like, so the check below covers the pairing
// it misses. Left through, the joined document would hold that name in both
// maps, which cannot be written.
//
// That check fails the join outright, without consulting the collision handler
// or the configured CollisionStrategy, unlike every same-form collision. There is
// no resolution to offer: keeping either side, renaming, or deduplicating all
// leave a name whose form depends on which document won, and the result is a
// document rather than a component the caller chose. Same-form collisions still
// route through the handler in mergeCallbacks and mergeCallbackRefs below.
func (j *Joiner) mergeAllCallbacks(target, source *parser.Components, strategy CollisionStrategy, ctx documentContext, result *JoinResult) error {
	// The clash may be between the two documents or inside the incoming one:
	// decoding cannot produce a name in both maps, but a document assembled in
	// Go can, and merging it would carry the clash into the result.
	for name := range source.CallbackRefs {
		_, inSource := source.Callbacks[name]
		_, inTarget := target.Callbacks[name]
		if inSource || inTarget {
			return errCallbackFormCollision(name)
		}
	}
	for name := range source.Callbacks {
		if _, ok := target.CallbackRefs[name]; ok {
			return errCallbackFormCollision(name)
		}
	}
	if err := j.mergeCallbacks(target.Callbacks, source.Callbacks, strategy, ctx, result); err != nil {
		return err
	}
	return j.mergeCallbackRefs(target.CallbackRefs, source.CallbackRefs, strategy, ctx, result)
}

func errCallbackFormCollision(name string) error {
	return fmt.Errorf("joiner: components.callbacks.%s is a Callback Object in one document "+
		"and a Reference Object in another: the two forms cannot be merged", name)
}

func (j *Joiner) mergeCallbacks(target, source map[string]*parser.Callback, strategy CollisionStrategy, ctx documentContext, result *JoinResult) error {
	return mergeMap(j, target, source, "components.callbacks", CollisionTypeCallback, strategy, ctx, result)
}

func (j *Joiner) mergeCallbackRefs(target, source map[string]*parser.Reference, strategy CollisionStrategy, ctx documentContext, result *JoinResult) error {
	return mergeMap(j, target, source, "components.callbacks", CollisionTypeCallback, strategy, ctx, result)
}

func (j *Joiner) mergePathItems(target, source map[string]*parser.PathItem, strategy CollisionStrategy, ctx documentContext, result *JoinResult) error {
	// Note: pathItems in components is distinct from paths at the document root
	// We don't have a specific collision type for pathItems, so we treat them like paths
	return mergeMap(j, target, source, "components.pathItems", CollisionTypePath, strategy, ctx, result)
}

// mergeMap is a generic helper function to merge component maps with collision handler support.
func mergeMap[T any](j *Joiner, target, source map[string]T, section string, collisionType CollisionType, strategy CollisionStrategy, ctx documentContext, result *JoinResult) error {
	for _, name := range maputil.SortedKeys(source) {
		item := source[name]
		existing, exists := target[name]
		if exists {
			jsonPath := fmt.Sprintf("$.%s.%s", section, name)
			result.CollisionCount++

			// The left side is whichever document contributed the value now under
			// this name, which is the first only until something replaces it (#490).
			left := result.originOf(section, name)
			leftSource := left.filePath
			resolve := func(overwrite bool) {
				resolution := "kept existing value"
				if overwrite {
					resolution = "overwritten"
					target[name] = item
					result.recordOrigin(section, name, ctx)
				}
				line, col := j.getLocation(ctx.filePath, jsonPath)
				result.AddWarning(NewComponentCollisionWarning(name, resolution, section, left.name(), ctx.name(), line, col))
			}

			// Invoke collision handler if registered and applicable
			if j.collisionHandler != nil && j.shouldInvokeHandler(collisionType) {
				collision := CollisionContext{
					Type:               collisionType,
					Name:               name,
					JSONPath:           jsonPath,
					LeftSource:         leftSource,
					LeftLocation:       j.getLocationPtr(leftSource, jsonPath),
					LeftValue:          existing,
					RightSource:        ctx.filePath,
					RightLocation:      j.getLocationPtr(ctx.filePath, jsonPath),
					RightValue:         item,
					ConfiguredStrategy: strategy,
				}

				resolution, handlerErr := j.collisionHandler(collision)
				if handlerErr != nil {
					// Log warning and fall back to configured strategy
					line, col := j.getLocation(ctx.filePath, jsonPath)
					result.AddWarning(NewHandlerErrorWarning(
						jsonPath,
						fmt.Sprintf("collision handler error: %v; using %s strategy", handlerErr, strategy),
						ctx.name(), line, col,
					))
					// Fall through to strategy handling below
				} else {
					// Apply the resolution
					handled, shouldOverwrite, err := j.applyComponentResolution(componentResolutionParams{
						collision:  collision,
						resolution: resolution,
						result:     result,
						ctx:        ctx,
					})
					if err != nil {
						return err
					}
					if handled {
						// A deduplication has been reported as one.
						if resolution.Action != ResolutionDeduplicate {
							resolve(shouldOverwrite)
						}
						continue // Resolution handled, skip strategy handling
					}
					// ResolutionContinue falls through to strategy handling
				}
			}

			// Default strategy handling (or fallback from handler)
			if err := j.handleCollision(name, section, strategy, leftSource, ctx.filePath); err != nil {
				return err
			}
			resolve(j.shouldOverwrite(strategy))
		} else {
			target[name] = item
			result.recordOrigin(section, name, ctx)
		}
	}
	return nil
}
