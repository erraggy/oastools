package fixer

import (
	"github.com/erraggy/oastools/internal/issuecap"
	"github.com/erraggy/oastools/parser"
)

// fixPipeline defines version-specific callbacks for the fix pipeline.
type fixPipeline struct {
	stubMissingRefs          func(*Fixer, any, *FixResult)
	fixMissingPathParams     func(*Fixer, any, *FixResult)
	fixPathParamsRequired    func(*Fixer, any, *FixResult)
	fixDuplicateOperationIds func(*Fixer, any, *FixResult)
	fixInvalidSchemas        func(*Fixer, any, *FixResult)
	fixCSVEnums              func(*Fixer, any, *FixResult)
	fixNullable              func(*Fixer, any, *FixResult)
	pruneUnusedSchemas       func(*Fixer, any, *FixResult)
	getPaths                 func(any) *parser.Paths
	getVersion               func(any) parser.OASVersion
}

// applyFixPipeline runs the shared fix pipeline on a document. It returns the
// refusal of a run that reached MaxOutputBytes, after the pass that reached it:
// no later pass runs, and the result is not finished.
func (f *Fixer) applyFixPipeline(doc any, result *FixResult, pipeline fixPipeline) error {
	// Apply enabled fixes in order. A dry run makes every pass as well, on a
	// copy of its own (see fixOAS2 and fixOAS3): a later pass reads what an
	// earlier one wrote, a stub or a schema's new name, so the list of a dry run
	// is the real run's only if the passes before it did their work.
	passes := []struct {
		fix FixType
		run func(*Fixer, any, *FixResult)
	}{
		// 0. Stub missing refs (must happen FIRST, before other fixes traverse refs)
		{FixTypeStubMissingRef, pipeline.stubMissingRefs},
		// 1. Missing path parameters
		{FixTypeMissingPathParameter, pipeline.fixMissingPathParams},
		// 2. Path parameters missing required: true. Runs after the pass above,
		// whose added parameters already carry required: true, so this pass sees
		// only parameters the document itself declared.
		{FixTypePathParameterNotRequired, pipeline.fixPathParamsRequired},
		// 3. Duplicate operationIds
		{FixTypeDuplicateOperationId, pipeline.fixDuplicateOperationIds},
		// 4. Rename invalid schema names (must happen BEFORE pruning)
		{FixTypeRenamedGenericSchema, pipeline.fixInvalidSchemas},
		// 5. Expand CSV enums
		{FixTypeEnumCSVExpanded, pipeline.fixCSVEnums},
		// 6. Replace nullable by "null" in type
		{FixTypeNullableReplaced, pipeline.fixNullable},
		// 7. Prune unused schemas
		{FixTypePrunedUnusedSchema, pipeline.pruneUnusedSchemas},
		// 8. Prune empty paths
		{FixTypePrunedEmptyPath, func(f *Fixer, doc any, result *FixResult) {
			f.pruneEmptyPaths(pipeline.getPaths(doc), result, pipeline.getVersion(doc))
		}},
	}
	for _, pass := range passes {
		if !f.isFixEnabled(pass.fix) {
			continue
		}
		pass.run(f, doc, result)
		if err := result.output.refusal(); err != nil {
			return err
		}
	}

	// Update result
	f.dropResolvedErrors(doc, result)
	result.Document = doc
	result.OmittedFixes = result.keeper.Finish(&result.Fixes)
	result.keeper = issuecap.Keeper[Fix]{}
	result.output = outputBudget{}
	return nil
}

// mustOAS2 asserts that doc is an OAS 2.0 document, panicking with a clear message if not.
func mustOAS2(doc any) *parser.OAS2Document {
	if d, ok := doc.(*parser.OAS2Document); ok {
		return d
	}
	panic("fixer: expected *parser.OAS2Document, got different type (wrong pipeline?)")
}

// oas2Pipeline is the fix pipeline for OAS 2.0 documents.
var oas2Pipeline = fixPipeline{
	stubMissingRefs: func(f *Fixer, doc any, result *FixResult) {
		f.stubMissingRefsOAS2(mustOAS2(doc), result)
	},
	fixMissingPathParams: func(f *Fixer, doc any, result *FixResult) {
		f.fixMissingPathParametersOAS2(mustOAS2(doc), result)
	},
	fixPathParamsRequired: func(f *Fixer, doc any, result *FixResult) {
		f.fixPathParamsRequiredOAS2(mustOAS2(doc), result)
	},
	fixDuplicateOperationIds: func(f *Fixer, doc any, result *FixResult) {
		f.fixDuplicateOperationIdsOAS2(mustOAS2(doc), result)
	},
	fixInvalidSchemas: func(f *Fixer, doc any, result *FixResult) {
		f.fixInvalidSchemaNamesOAS2(mustOAS2(doc), result)
	},
	fixCSVEnums: func(f *Fixer, doc any, result *FixResult) {
		f.fixCSVEnumsOAS2(mustOAS2(doc), result)
	},
	fixNullable: func(*Fixer, any, *FixResult) {}, // OAS 2.0 never had the keyword
	pruneUnusedSchemas: func(f *Fixer, doc any, result *FixResult) {
		f.pruneUnusedSchemasOAS2(mustOAS2(doc), result)
	},
	getPaths: func(doc any) *parser.Paths {
		return &mustOAS2(doc).Paths
	},
	getVersion: func(doc any) parser.OASVersion {
		return parser.OASVersion20
	},
}

// mustOAS3 asserts that doc is an OAS 3.x document, panicking with a clear message if not.
func mustOAS3(doc any) *parser.OAS3Document {
	if d, ok := doc.(*parser.OAS3Document); ok {
		return d
	}
	panic("fixer: expected *parser.OAS3Document, got different type (wrong pipeline?)")
}

// oas3Pipeline is the fix pipeline for OAS 3.x documents.
var oas3Pipeline = fixPipeline{
	stubMissingRefs: func(f *Fixer, doc any, result *FixResult) {
		f.stubMissingRefsOAS3(mustOAS3(doc), result)
	},
	fixMissingPathParams: func(f *Fixer, doc any, result *FixResult) {
		f.fixMissingPathParametersOAS3(mustOAS3(doc), result)
	},
	fixPathParamsRequired: func(f *Fixer, doc any, result *FixResult) {
		f.fixPathParamsRequiredOAS3(mustOAS3(doc), result)
	},
	fixDuplicateOperationIds: func(f *Fixer, doc any, result *FixResult) {
		f.fixDuplicateOperationIdsOAS3(mustOAS3(doc), result)
	},
	fixInvalidSchemas: func(f *Fixer, doc any, result *FixResult) {
		f.fixInvalidSchemaNamesOAS3(mustOAS3(doc), result)
	},
	fixCSVEnums: func(f *Fixer, doc any, result *FixResult) {
		f.fixCSVEnumsOAS3(mustOAS3(doc), result)
	},
	fixNullable: func(f *Fixer, doc any, result *FixResult) {
		f.fixNullable(mustOAS3(doc), result)
	},
	pruneUnusedSchemas: func(f *Fixer, doc any, result *FixResult) {
		f.pruneUnusedSchemasOAS3(mustOAS3(doc), result)
	},
	getPaths: func(doc any) *parser.Paths {
		return &mustOAS3(doc).Paths
	},
	getVersion: func(doc any) parser.OASVersion {
		return mustOAS3(doc).OASVersion
	},
}
