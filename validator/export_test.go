package validator

import (
	"slices"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/parser"
)

// newRefTracker creates a tracker with no document, for tests that record
// references directly.
func newRefTracker() *refTracker {
	return &refTracker{built: true}
}

// addRef records ref, written somewhere other than a schema, as used by op,
// which is identified by its method, path, webhook flag and custom flag. It
// clears the index and every cached answer, so a lookup made before it leaves
// nothing stale.
func (rt *refTracker) addRef(ref string, op operationRef) {
	id := slices.IndexFunc(rt.ops, func(known operationRef) bool {
		return known.Method == op.Method && known.Path == op.Path &&
			known.IsWebhook == op.IsWebhook && known.Custom == op.Custom
	})
	if id < 0 {
		id = rt.addOperation(op)
	}
	rt.refer(toParameter, ref, operationReferrer(id))
	rt.recordRef(ref, rt.refIDs[refKey{toParameter, ref}])
	rt.used = nameIndex{}
	for _, uses := range rt.uses {
		uses.counted = false
	}
}

// getOperationsForComponent returns the operations that use the component an
// issue path falls under, ordered by compareOperations, or nil when nothing uses
// it.
func (rt *refTracker) getOperationsForComponent(issuePath string) []operationRef {
	return rt.operationsOf(rt.componentUsesFor(issuePath))
}

// operationsAt returns the operations that use the component at exactly the
// normalized path key, ordered by compareOperations.
func (rt *refTracker) operationsAt(key string) []operationRef {
	rt.build()
	return rt.operationsOf(rt.uses[key])
}

func (rt *refTracker) operationsOf(uses *componentUses) []operationRef {
	if uses == nil {
		return nil
	}
	var ops []operationRef
	rt.visitOperations(uses, func(op int) {
		ops = append(ops, rt.ops[op])
	})
	slices.SortFunc(ops, compareOperations)
	return ops
}

// The methods below call one walk each with the place it starts from given as
// text, which is how a test that runs a single walk names it.

func (v *Validator) validateSchema(schema *parser.Schema, path string, result *ValidationResult) {
	v.validateSchemaAt(schema, docpath.RouteOf(path), result)
}

//nolint:unparam // use is named at each call, as the walk names it
func (v *Validator) validateMediaTypeSchemas(mt *parser.MediaType, path string, use encodingUse, result *ValidationResult) {
	v.validateMediaTypeSchemasAt(mt, docpath.RouteOf(path), use, result)
}

func (v *Validator) visitMediaTypeExamples(mt *parser.MediaType, prefix string, result *ValidationResult) {
	v.visitMediaTypeExamplesAt(mt, docpath.RouteOf(prefix), result)
}

func (v *Validator) validateOAuth2Flows(flows *parser.OAuthFlows, path string, result *ValidationResult, baseURL string) {
	v.validateOAuth2FlowsAt(flows, docpath.RouteOf(path), result, baseURL)
}

func (v *Validator) validateOAS3TraversalPathItem(item *parser.PathItem, prefix string, version parser.OASVersion, ops map[string]*parser.Operation, result *ValidationResult) {
	v.validateOAS3TraversalPathItemAt(item, docpath.RouteOf(prefix), version, ops, result)
}

func (v *Validator) validateOAS3OperationSchemas(op *parser.Operation, item *parser.PathItem, path string, result *ValidationResult) {
	v.validateOAS3OperationSchemasAt(op, item, docpath.RouteOf(path), result)
}

func (v *Validator) validateDiscriminatorForm(schema *parser.Schema, path string, result *ValidationResult) {
	v.validateDiscriminatorFormAt(schema, docpath.RouteOf(path), result)
}

func (v *Validator) validateHeaderAllowReserved(header *parser.Header, path string, result *ValidationResult) {
	v.validateHeaderAllowReservedAt(header, docpath.RouteOf(path), result)
}
