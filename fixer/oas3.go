// oas3.go contains OAS 3.x specific fix implementations

package fixer

import (
	"fmt"

	"github.com/erraggy/oastools/internal/doccopy"
	"github.com/erraggy/oastools/internal/paramutil"
	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/parser"
)

// fixOAS3 applies fixes to an OAS 3.x document
func (f *Fixer) fixOAS3(parseResult parser.ParseResult, result *FixResult) (*FixResult, error) {
	// Extract the OAS 3.x document from the generic Document field
	srcDoc, ok := parseResult.OAS3Document()
	if !ok {
		return nil, fmt.Errorf("fixer: expected *parser.OAS3Document, got %T", parseResult.Document)
	}

	// The passes write to doc. The caller's document is theirs unless they
	// handed it over, and a dry run changes no document at all, so both get a
	// copy to write to. A document built in Go may hold itself, and the
	// generated DeepCopy never returns from one that does. It may also hold one
	// object at many places, and the copy holds one there too.
	doc := srcDoc
	if f.DryRun || !f.MutableInput {
		doc = doccopy.Copy(srcDoc)
	}

	// Every pass reads the version from the document, so a document built by
	// hand rather than parsed would leave them all treating it as the oldest
	// OAS 3: no TRACE, no QUERY, no additionalOperations. FixParsed already
	// routed on the version the parse result carries, so adopt it here.
	if doc.OASVersion == parser.Unknown {
		doc.OASVersion = parseResult.OASVersion
	}

	// Apply fixes using shared pipeline
	if err := f.applyFixPipeline(doc, result, oas3Pipeline); err != nil {
		return nil, err
	}
	if f.DryRun {
		// What the passes wrote is what a real run would hold. The preview is
		// the list of fixes, beside the document they were not applied to.
		result.Document = srcDoc
	}

	return result, nil
}

// fixMissingPathParametersOAS3 adds missing path parameters to an OAS 3.x document.
// Fixes are applied in sorted order (by path, method, parameter name) for deterministic output.
func (f *Fixer) fixMissingPathParametersOAS3(doc *parser.OAS3Document, result *FixResult) {
	f.fixMissingPathParameters(pathItemsOAS3(doc), paramutil.NewOAS3Resolver(doc), result)
}

// fixInvalidSchemaNamesOAS3 renames schemas with invalid characters (like generic types)
// to valid names. This must happen BEFORE pruning since pruning relies on ref collection
// which needs valid refs.
func (f *Fixer) fixInvalidSchemaNamesOAS3(doc *parser.OAS3Document, result *FixResult) {
	if doc.Components == nil || len(doc.Components.Schemas) == 0 {
		return
	}

	// Rename invalid schemas and get the ref rename map
	refRenames := f.renameInvalidSchemas(&doc.Components.Schemas, doc, result)
	if len(refRenames.refs) == 0 {
		return
	}

	// Rewrite all $refs in the document
	f.rewriteAllRefsOAS3(doc, refRenames)
}

// rewriteAllRefsOAS3 rewrites all $refs in an OAS 3.x document using the rename map.
func (f *Fixer) rewriteAllRefsOAS3(doc *parser.OAS3Document, refRenames refRenameMap) {
	if len(refRenames.refs) == 0 {
		return
	}

	// Rewrite refs in components
	if doc.Components != nil {
		// Schemas
		for _, schema := range doc.Components.Schemas {
			rewriteSchemaRefs(schema, refRenames)
		}

		// Parameters
		for _, param := range doc.Components.Parameters {
			f.rewriteParameterRefs(param, refRenames)
		}

		// Responses
		for _, resp := range doc.Components.Responses {
			f.rewriteResponseRefs(resp, refRenames)
		}

		// RequestBodies
		for _, reqBody := range doc.Components.RequestBodies {
			f.rewriteRequestBodyRefs(reqBody, refRenames)
		}

		// Headers
		for _, header := range doc.Components.Headers {
			f.rewriteHeaderRefs(header, refRenames)
		}

		// Media types (OAS 3.2+)
		for _, mt := range doc.Components.MediaTypes {
			f.rewriteMediaTypeRefs(mt, refRenames)
		}

		// Callbacks
		for _, callback := range doc.Components.Callbacks {
			if callback != nil {
				for _, pathItem := range *callback {
					f.rewritePathItemRefs(pathItem, refRenames)
				}
			}
		}

		// PathItems (OAS 3.1+)
		for _, pathItem := range doc.Components.PathItems {
			f.rewritePathItemRefs(pathItem, refRenames)
		}
	}

	// Rewrite refs in paths
	for _, pathItem := range doc.Paths {
		f.rewritePathItemRefs(pathItem, refRenames)
	}

	// Rewrite refs in webhooks (OAS 3.1+)
	for _, pathItem := range doc.Webhooks {
		f.rewritePathItemRefs(pathItem, refRenames)
	}
}

// rewritePathItemRefs rewrites $refs in a path item and all its operations.
func (f *Fixer) rewritePathItemRefs(pathItem *parser.PathItem, refRenames refRenameMap) {
	if pathItem == nil || !refRenames.visited.first(pathItem) {
		return
	}

	// Path-level parameters
	for _, param := range pathItem.Parameters {
		f.rewriteParameterRefs(param, refRenames)
	}

	// Operations
	operations := []*parser.Operation{
		pathItem.Get, pathItem.Put, pathItem.Post, pathItem.Delete,
		pathItem.Options, pathItem.Head, pathItem.Patch, pathItem.Trace, pathItem.Query,
	}

	for _, op := range operations {
		f.rewriteOperationRefs(op, refRenames)
	}
	for _, op := range pathItem.AdditionalOperations {
		f.rewriteOperationRefs(op, refRenames)
	}
}

// rewriteOperationRefs rewrites $refs in an operation.
func (f *Fixer) rewriteOperationRefs(op *parser.Operation, refRenames refRenameMap) {
	if op == nil {
		return
	}

	// Parameters
	for _, param := range op.Parameters {
		f.rewriteParameterRefs(param, refRenames)
	}

	// Request body
	f.rewriteRequestBodyRefs(op.RequestBody, refRenames)

	// Responses
	if op.Responses != nil {
		if op.Responses.Default != nil {
			f.rewriteResponseRefs(op.Responses.Default, refRenames)
		}
		for _, resp := range op.Responses.Codes {
			f.rewriteResponseRefs(resp, refRenames)
		}
	}

	// Callbacks
	for _, callback := range op.Callbacks {
		if callback != nil {
			for _, pathItem := range *callback {
				f.rewritePathItemRefs(pathItem, refRenames)
			}
		}
	}
}

// rewriteRequestBodyRefs rewrites $refs in a request body.
func (f *Fixer) rewriteRequestBodyRefs(reqBody *parser.RequestBody, refRenames refRenameMap) {
	if reqBody == nil {
		return
	}
	f.rewriteContentRefs(reqBody.Content, refRenames)
}

// rewriteResponseRefs rewrites $refs in a response.
func (f *Fixer) rewriteResponseRefs(resp *parser.Response, refRenames refRenameMap) {
	if resp == nil {
		return
	}
	f.rewriteContentRefs(resp.Content, refRenames)
	for _, header := range resp.Headers {
		f.rewriteHeaderRefs(header, refRenames)
	}
}

// rewriteParameterRefs rewrites $refs in a parameter.
func (f *Fixer) rewriteParameterRefs(param *parser.Parameter, refRenames refRenameMap) {
	if param == nil {
		return
	}
	if param.Schema != nil {
		rewriteSchemaRefs(param.Schema, refRenames)
	}
	f.rewriteContentRefs(param.Content, refRenames)
}

// rewriteHeaderRefs rewrites $refs in a header.
func (f *Fixer) rewriteHeaderRefs(header *parser.Header, refRenames refRenameMap) {
	if header == nil {
		return
	}
	if header.Schema != nil {
		rewriteSchemaRefs(header.Schema, refRenames)
	}
	f.rewriteContentRefs(header.Content, refRenames)
}

// rewriteContentRefs rewrites $refs in each media type of a content map.
func (f *Fixer) rewriteContentRefs(content map[string]*parser.MediaType, refRenames refRenameMap) {
	for _, mt := range content {
		f.rewriteMediaTypeRefs(mt, refRenames)
	}
}

// rewriteMediaTypeRefs rewrites $refs in a media type, its encoding headers included.
func (f *Fixer) rewriteMediaTypeRefs(mt *parser.MediaType, refRenames refRenameMap) {
	if mt == nil || !refRenames.visited.first(mt) {
		return
	}
	if mt.Schema != nil {
		rewriteSchemaRefs(mt.Schema, refRenames)
	}
	if mt.ItemSchema != nil {
		rewriteSchemaRefs(mt.ItemSchema, refRenames)
	}
	for headers := range schemautil.EncodingHeaderMaps(mt) {
		for _, header := range headers {
			f.rewriteHeaderRefs(header, refRenames)
		}
	}
}

// pruneUnusedSchemasOAS3 removes schemas that are not referenced anywhere in the document.
// This uses transitive reference analysis to ensure schemas that are only referenced
// by other schemas (not directly by operations) are not incorrectly pruned.
func (f *Fixer) pruneUnusedSchemasOAS3(doc *parser.OAS3Document, result *FixResult) {
	if doc.Components == nil || len(doc.Components.Schemas) == 0 {
		return
	}

	// Collect all refs in the document
	collector := newPassCollector(doc.OASVersion)
	collector.CollectOAS3(doc)

	// Prune unreferenced schemas
	f.pruneSchemas(&doc.Components.Schemas, collector, doc, result)

	// Set schemas to nil if all were pruned
	if len(doc.Components.Schemas) == 0 {
		doc.Components.Schemas = nil
	}

	// Set components to nil if all fields are empty after pruning, unless it is
	// the only one of the three root fields of which OAS 3.1 requires one.
	if isComponentsEmpty(doc.Components) && (doc.Paths != nil || doc.Webhooks != nil) {
		doc.Components = nil
	}
}
