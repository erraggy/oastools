package joiner

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/internal/serverurl"
	"github.com/erraggy/oastools/parser"
)

// copyInfo returns a deep copy of an Info object.
func copyInfo(info *parser.Info) *parser.Info {
	return info.DeepCopy()
}

// copyServers returns a deep copy of a servers list.
func copyServers(servers []*parser.Server) []*parser.Server {
	if servers == nil {
		return nil
	}
	result := make([]*parser.Server, len(servers))
	for i, server := range servers {
		result[i] = server.DeepCopy()
	}
	return result
}

// copyTags returns a deep copy of a tags slice.
func copyTags(tags []*parser.Tag) []*parser.Tag {
	if tags == nil {
		return nil
	}
	result := make([]*parser.Tag, len(tags))
	for i, tag := range tags {
		result[i] = tag.DeepCopy()
	}
	return result
}

// copyExternalDocs returns a deep copy of an ExternalDocs object.
func copyExternalDocs(docs *parser.ExternalDocs) *parser.ExternalDocs {
	return docs.DeepCopy()
}

// copySecurityRequirements creates a copy of security requirements
func copySecurityRequirements(reqs []parser.SecurityRequirement) []parser.SecurityRequirement {
	if reqs == nil {
		return nil
	}
	result := make([]parser.SecurityRequirement, len(reqs))
	for i, req := range reqs {
		copied := make(parser.SecurityRequirement)
		for k, v := range req {
			scopes := make([]string, len(v))
			copy(scopes, v)
			copied[k] = scopes
		}
		result[i] = copied
	}
	return result
}

// mergeSecurityRequirements appends copies of a later document's requirements to
// existing, leaving out each one the list already holds. Security schemes are never
// renamed, so a name stands for one scheme in both documents.
func mergeSecurityRequirements(existing, source []parser.SecurityRequirement) []parser.SecurityRequirement {
	if len(source) == 0 {
		return existing
	}
	held := make(map[string]struct{}, len(existing)+len(source))
	for _, req := range existing {
		held[securityRequirementKey(req)] = struct{}{}
	}
	for _, req := range copySecurityRequirements(source) {
		key := securityRequirementKey(req)
		if _, ok := held[key]; !ok {
			held[key] = struct{}{}
			existing = append(existing, req)
		}
	}
	return existing
}

// securityRequirementKey returns the same text for two requirements exactly when
// they name the same schemes with the same scopes, whatever the order of the scopes.
func securityRequirementKey(req parser.SecurityRequirement) string {
	var key strings.Builder
	for _, name := range maputil.SortedKeys(req) {
		fmt.Fprintf(&key, "%q:%q,", name, slices.Compact(slices.Sorted(slices.Values(req[name]))))
	}
	return key.String()
}

// copyStringSlice creates a copy of a string slice
func copyStringSlice(slice []string) []string {
	if slice == nil {
		return nil
	}
	result := make([]string, len(slice))
	copy(result, slice)
	return result
}

// mergeTags appends copies of a later document's tags to existing, leaving out
// a tag whose name existing holds when DeduplicateTags is set.
func (j *Joiner) mergeTags(existing, new []*parser.Tag) []*parser.Tag {
	if !j.config.DeduplicateTags {
		for _, tag := range new {
			existing = append(existing, tag.DeepCopy())
		}
		return existing
	}

	// Build a map of existing tag names
	tagMap := make(map[string]*parser.Tag)
	for _, tag := range existing {
		if tag != nil {
			tagMap[tag.Name] = tag
		}
	}

	// Add new tags if they don't exist
	result := existing
	for _, tag := range new {
		if tag != nil {
			if _, exists := tagMap[tag.Name]; !exists {
				copied := tag.DeepCopy()
				result = append(result, copied)
				tagMap[tag.Name] = copied
			}
		}
	}

	return result
}

// mergePathsMap merges paths from source into target, handling collisions according to strategy.
// This is the shared implementation for both OAS 2.0 and OAS 3.x path merging.
func (j *Joiner) mergePathsMap(
	target, source parser.Paths,
	strategy CollisionStrategy,
	ctx documentContext,
	result *JoinResult,
) error {
	// A collision the strategy refuses is kept for one error that reports them
	// all. In path order, so the report is the same on every run.
	for _, path := range maputil.SortedKeys(source) {
		pathItem := source[path]
		if _, exists := target[path]; exists {
			result.CollisionCount++

			// The left side is whichever document contributed the path now under
			// this name, which is the first only until something replaces it (#490).
			left := result.originOf(sectionPaths, path)
			leftSource := left.filePath

			// A folded path is found in its document under the key written there.
			leftKey, rightKey := result.writtenKey(left.docIndex, path), result.writtenKey(ctx.docIndex, path)
			// The source map reads a dot-joined path, not the bracket form the
			// collision context shows.
			leftAt, rightAt := "$.paths."+leftKey, "$.paths."+rightKey

			// Invoke collision handler if configured for paths
			if j.shouldInvokeHandler(CollisionTypePath) {
				jsonPath := fmt.Sprintf("$.paths['%s']", path)
				collision := CollisionContext{
					Type:               CollisionTypePath,
					Name:               path,
					JSONPath:           jsonPath,
					LeftSource:         leftSource,
					LeftLocation:       j.getKeyLocationPtr(leftSource, leftAt),
					LeftValue:          target[path],
					RightSource:        ctx.filePath,
					RightLocation:      j.getKeyLocationPtr(ctx.filePath, rightAt),
					RightValue:         pathItem,
					ConfiguredStrategy: strategy,
				}

				resolution, handlerErr := j.collisionHandler(collision)
				if handlerErr != nil {
					// Log warning and fall back to configured strategy
					line, col := j.getKeyLocation(ctx.filePath, rightAt)
					result.AddWarning(NewHandlerErrorWarning(
						jsonPath,
						fmt.Sprintf("collision handler error: %v; using %s strategy", handlerErr, strategy),
						ctx.name(), line, col,
					))
					// Fall through to strategy handling below
				} else {
					// Apply the resolution
					applied, err := j.applyPathResolution(collision, resolution, target, result, ctx)
					if err != nil {
						return err
					}
					if applied {
						continue // Resolution handled, skip strategy handling
					}
					// ResolutionContinue falls through to strategy handling
				}
			}

			// Apply configured strategy
			if err := j.handleCollision(path, "paths", strategy, leftSource, ctx.filePath); err != nil {
				var collision *CollisionError
				if !errors.As(err, &collision) {
					return err
				}
				collision.FirstPath, collision.SecondPath = "paths."+leftKey, "paths."+rightKey
				collision.FirstLine, collision.FirstColumn = j.getKeyLocation(leftSource, leftAt)
				collision.SecondLine, collision.SecondColumn = j.getKeyLocation(ctx.filePath, rightAt)
				if servedApart(target[path], pathItem, result.root) {
					collision.Note = differentURLsNote
				}
				result.refusedPaths = append(result.refusedPaths, collision)
				continue
			}
			apart := servedApart(target[path], pathItem, result.root)
			if j.shouldOverwrite(strategy) {
				target[path] = pathItem
				result.recordOrigin(sectionPaths, path, ctx)
				line, col := j.getKeyLocation(ctx.filePath, rightAt)
				result.AddWarning(pathCollisionWarning(path, "overwritten", left.name(), ctx.name(), line, col, apart))
			} else {
				line, col := j.getKeyLocation(ctx.filePath, rightAt)
				result.AddWarning(pathCollisionWarning(path, "kept existing value", left.name(), ctx.name(), line, col, apart))
			}
		} else {
			target[path] = pathItem
			result.recordOrigin(sectionPaths, path, ctx)
		}
	}
	return nil
}

// refusedPathsError returns the error for the path collisions the strategy
// refused, which is nil when there are none.
func (r *JoinResult) refusedPathsError() error {
	switch len(r.refusedPaths) {
	case 0:
		return nil
	case 1:
		return r.refusedPaths[0]
	default:
		return &CollisionsError{Collisions: r.refusedPaths}
	}
}

// rootLocation is what a joined document states at its root about where its
// paths are served, which a path item or an operation that states none takes.
type rootLocation struct {
	// servers is the servers list of an OAS 3.x document.
	servers []*parser.Server
	// schemes is the schemes list of an OAS 2.0 document.
	schemes []string
	// oas2 says the document is OAS 2.0, where an operation states schemes and
	// nothing states servers.
	oas2 bool
}

// serversOf returns the servers an operation of item is served at.
func (root rootLocation) serversOf(item *parser.PathItem, op *parser.Operation) []*parser.Server {
	switch {
	case op != nil && len(op.Servers) > 0:
		return op.Servers
	case len(item.Servers) > 0:
		return item.Servers
	default:
		return root.servers
	}
}

// operationsApart reports whether two operations of one method, under one key,
// are served at different URLs.
func (root rootLocation) operationsApart(left *parser.PathItem, l *parser.Operation, right *parser.PathItem, r *parser.Operation) bool {
	if !root.oas2 {
		return !sameServers(root.serversOf(left, l), root.serversOf(right, r))
	}
	offered := func(op *parser.Operation) []string {
		if op.Schemes == nil {
			return root.schemes
		}
		return op.Schemes
	}
	// An operation offered under no scheme that is written is served by
	// whichever the document was read with, which is not known here.
	return len(offered(l)) > 0 && len(offered(r)) > 0 && !serverurl.SameSchemes(offered(l), offered(r))
}

// servedApart reports whether two path items under one key are different URLs:
// every method both define is served at different servers, or for OAS 2.0
// under different schemes, on each side. Two items that share no method are
// apart when the items themselves are served at different servers. Nothing is
// said of an item written as a $ref, whose operations and servers are those of
// what it references.
func servedApart(left, right *parser.PathItem, root rootLocation) bool {
	if left == nil || right == nil || left.Ref != "" || right.Ref != "" {
		return false
	}
	shared := false
	rightOps := operationFields(right)
	for i, field := range operationFields(left) {
		l, r := *field, *rightOps[i]
		if l == nil || r == nil {
			continue
		}
		if !root.operationsApart(left, l, right, r) {
			return false
		}
		shared = true
	}
	for method, l := range left.AdditionalOperations {
		r := right.AdditionalOperations[method]
		if l == nil || r == nil {
			continue
		}
		if !root.operationsApart(left, l, right, r) {
			return false
		}
		shared = true
	}
	if shared {
		return true
	}
	return !sameServers(root.serversOf(left, nil), root.serversOf(right, nil))
}

// pathCollisionWarning reports a path collision that was resolved, and says so
// when the path dropped was served at a different URL from the one kept.
func pathCollisionWarning(path, resolution, firstFile, secondFile string, line, col int, apart bool) *JoinWarning {
	w := NewPathCollisionWarning(path, resolution, firstFile, secondFile, line, col)
	if apart {
		w.Message += " (" + differentURLsClause + ")"
		w.Context["served_apart"] = true
	}
	return w
}

// applyPathResolution applies a CollisionResolution to a path collision.
// Returns true if the resolution was fully handled, false if strategy should still be applied.
func (j *Joiner) applyPathResolution(
	collision CollisionContext,
	resolution CollisionResolution,
	target parser.Paths,
	result *JoinResult,
	ctx documentContext,
) (bool, error) {
	// Record message as warning if provided
	if resolution.Message != "" {
		line, col := collision.RightLocation.position()
		result.AddWarning(NewHandlerResolutionWarning(collision.JSONPath, resolution.Message, ctx.name(), line, col))
	}
	leftName := result.originOf(sectionPaths, collision.Name).name()

	pathItem, ok := collision.RightValue.(*parser.PathItem)
	if !ok {
		return false, fmt.Errorf("collision handler: RightValue is %T, expected *parser.PathItem", collision.RightValue)
	}
	apart := servedApart(target[collision.Name], pathItem, result.root)

	switch resolution.Action {
	case ResolutionContinue:
		// Delegate to configured strategy
		return false, nil

	case ResolutionAcceptLeft:
		// Keep existing (left), discard incoming (right) - no action needed
		j.recordPathCollisionEvent(result, collision, resolutionKeptLeft)
		line, col := collision.RightLocation.position()
		result.AddWarning(pathCollisionWarning(collision.Name, "kept existing value", leftName, ctx.name(), line, col, apart))
		return true, nil

	case ResolutionAcceptRight:
		// Replace with incoming (right)
		target[collision.Name] = pathItem
		result.recordOrigin(sectionPaths, collision.Name, ctx)
		j.recordPathCollisionEvent(result, collision, resolutionKeptRight)
		line, col := collision.RightLocation.position()
		result.AddWarning(pathCollisionWarning(collision.Name, "overwritten", leftName, ctx.name(), line, col, apart))
		return true, nil

	case ResolutionRename:
		// Rename is not supported for paths - paths are URLs and cannot be renamed
		return true, fmt.Errorf("collision handler: ResolutionRename is not supported for path collisions (paths are URL endpoints)")

	case ResolutionDeduplicate:
		// Keep left, discard right (treat as equivalent)
		j.recordPathCollisionEvent(result, collision, resolutionDeduplicated)
		line, col := collision.RightLocation.position()
		result.AddWarning(pathCollisionWarning(collision.Name, "deduplicated (kept existing value)", leftName, ctx.name(), line, col, apart))
		return true, nil

	case ResolutionFail:
		// Return error with handler's message
		msg := resolution.Message
		if msg == "" {
			msg = fmt.Sprintf("path collision on %q rejected by handler", collision.Name)
		}
		return true, fmt.Errorf("collision handler: %s", msg)

	case ResolutionCustom:
		// Custom PathItem allows merging operations from both path items
		if resolution.CustomValue == nil {
			return true, fmt.Errorf("collision handler: ResolutionCustom requires CustomValue")
		}
		customPathItem, ok := resolution.CustomValue.(*parser.PathItem)
		if !ok {
			return true, fmt.Errorf("collision handler: CustomValue is %T, expected *parser.PathItem for path collisions", resolution.CustomValue)
		}
		target[collision.Name] = customPathItem
		result.recordOrigin(sectionPaths, collision.Name, ctx)
		j.recordPathCollisionEvent(result, collision, "custom")
		return true, nil

	default:
		return false, fmt.Errorf("unknown resolution action: %d", resolution.Action)
	}
}
