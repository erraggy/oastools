// oas2.go contains OAS 2.0 (Swagger) specific fix implementations

package fixer

import (
	"fmt"
	"slices"

	"github.com/erraggy/oastools/internal/doccopy"
	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/internal/paramutil"
	"github.com/erraggy/oastools/parser"
)

// fixOAS2 applies fixes to an OAS 2.0 document
func (f *Fixer) fixOAS2(parseResult parser.ParseResult, result *FixResult) (*FixResult, error) {
	// Extract the OAS 2.0 document from the generic Document field
	srcDoc, ok := parseResult.OAS2Document()
	if !ok {
		return nil, fmt.Errorf("fixer: expected *parser.OAS2Document, got %T", parseResult.Document)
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

	// Apply fixes using shared pipeline
	if err := f.applyFixPipeline(doc, result, oas2Pipeline); err != nil {
		return nil, err
	}
	if f.DryRun {
		// What the passes wrote is what a real run would hold. The preview is
		// the list of fixes, beside the document they were not applied to.
		result.Document = srcDoc
	}

	return result, nil
}

// fixMissingPathParametersOAS2 adds missing path parameters to an OAS 2.0 document.
// Fixes are applied in sorted order (by path, method, parameter name) for deterministic output.
func (f *Fixer) fixMissingPathParametersOAS2(doc *parser.OAS2Document, result *FixResult) {
	f.fixMissingPathParameters(pathItemsOAS2(doc), paramutil.NewOAS2Resolver(doc), result)
}

// fixMissingPathParameters is the shared implementation for both OAS versions.
// resolver looks through $refs into the document's reusable parameter
// definitions so an already-declared parameter is not added a second time.
//
// Only a path has a template, so the pass reads the path items of paths alone,
// and walk says what else holds one of them or one of their operations.
func (f *Fixer) fixMissingPathParameters(walk pathItemWalk, resolver paramutil.Resolver, result *FixResult) {
	paths, version := walk.maps[0].items, walk.version
	if paths == nil {
		return
	}
	places := operationPlaces{walk: walk}

	// Sort path patterns for deterministic order
	pathPatterns := maputil.SortedKeys(paths)

	for _, pathPattern := range pathPatterns {
		pathItem := paths[pathPattern]
		if pathItem == nil {
			continue
		}

		// Get operations for this path
		operations := parser.GetOperations(pathItem, version)

		// Sort methods for deterministic order
		methods := maputil.SortedKeys(operations)

		// The template and the path item's own parameters are read once for
		// the path item, not once for each of its operations.
		undeclared := undeclaredTemplateParams(pathPattern, pathItem, resolver)
		// own is whether this path alone holds pathItem, which is so for one
		// made here.
		own := false

		for _, method := range methods {
			op := operations[method]
			if op == nil {
				continue
			}

			// An operation an earlier place holds too has the parameters that
			// place was missing, and is read as it was before.
			declared, earlier := op.Parameters, places.changed[op]
			if earlier != nil {
				declared = earlier.before
			}
			missingParams := findMissingPathParams(undeclared, declared, resolver)
			if earlier != nil && slices.Equal(missingParams, earlier.added) {
				continue // the parameters it was given are the ones this place needs
			}
			if len(missingParams) == 0 && earlier == nil {
				continue
			}
			if !result.output.add(FixTypeMissingPathParameter, addedParametersSize(missingParams, version == parser.OASVersion20)) {
				return
			}
			at := operationPlace{path: pathPattern, method: method}
			if earlier != nil || !places.onlyAt(op, at) {
				// Another place holds the operation, and needs other parameters
				// or none. This one gets an operation of its own, in a path item
				// of its own where another place holds that too.
				if !own && places.shared(pathItem) {
					pathItem = ownPathItem(pathItem)
					paths[pathPattern] = pathItem
				}
				own = true
				op = ownOperation(pathItem, method, op)
				op.Parameters = declared
			} else if len(missingParams) > 0 {
				places.changed[op] = &addedParameters{before: declared, added: missingParams}
			}
			// The list is one another operation may hold, with room a second
			// list would be written into, so the parameters go into a list of
			// this operation's own.
			if len(missingParams) > 0 {
				op.Parameters = append(make([]*parser.Parameter, 0, len(op.Parameters)+len(missingParams)), op.Parameters...)
			}
			// One text for every parameter the operation is missing, since they
			// are all added to the same list. It is written for the first fix the
			// result lists.
			fixPath := ""
			for _, paramName := range missingParams {
				// Determine type
				paramType := "string"
				paramFormat := ""
				if f.InferTypes {
					paramType, paramFormat = inferParameterType(paramName)
				}

				// Create and add the parameter
				newParam := createMissingPathParameter(paramName, paramType, paramFormat, version == parser.OASVersion20)
				op.Parameters = append(op.Parameters, newParam)

				// Record the fix
				f.addFix(result, func() Fix {
					if fixPath == "" {
						fixPath = fmt.Sprintf("paths.%s.%s.parameters", pathPattern, parser.OperationPathSegment(pathItem, method, op))
					}
					return Fix{
						Type:        FixTypeMissingPathParameter,
						Path:        fixPath,
						Description: buildMissingParamDescription(paramName, paramType, paramFormat),
						Before:      nil,
						After:       newParam,
					}
				})
			}
		}
	}
}

// fixInvalidSchemaNamesOAS2 renames schemas with invalid characters (e.g., generic type names
// like "Response[User]") to valid names in an OAS 2.0 document.
// This must run BEFORE pruning to ensure refs are updated correctly.
func (f *Fixer) fixInvalidSchemaNamesOAS2(doc *parser.OAS2Document, result *FixResult) {
	if len(doc.Definitions) == 0 {
		return
	}

	// Rename invalid schemas and get the ref rename map
	refRenames := f.renameInvalidSchemas(doc.Definitions, doc, result)
	if len(refRenames.refs) == 0 {
		return
	}

	// Rewrite all $refs in definitions
	for _, schema := range doc.Definitions {
		rewriteSchemaRefs(schema, refRenames)
	}

	// Rewrite $refs in global parameters
	for _, param := range doc.Parameters {
		if param != nil && param.Schema != nil {
			rewriteSchemaRefs(param.Schema, refRenames)
		}
	}

	// Rewrite $refs in global responses
	for _, resp := range doc.Responses {
		if resp != nil && resp.Schema != nil {
			rewriteSchemaRefs(resp.Schema, refRenames)
		}
	}

	// Rewrite $refs in paths
	for _, pathItem := range doc.Paths {
		if pathItem == nil {
			continue
		}

		// Path-level parameters
		for _, param := range pathItem.Parameters {
			if param != nil && param.Schema != nil {
				rewriteSchemaRefs(param.Schema, refRenames)
			}
		}

		// Operations
		ops := parser.GetOperations(pathItem, parser.OASVersion20)
		for _, op := range ops {
			if op == nil {
				continue
			}

			// Operation parameters
			for _, param := range op.Parameters {
				if param != nil && param.Schema != nil {
					rewriteSchemaRefs(param.Schema, refRenames)
				}
			}

			// Responses
			if op.Responses != nil {
				if op.Responses.Default != nil && op.Responses.Default.Schema != nil {
					rewriteSchemaRefs(op.Responses.Default.Schema, refRenames)
				}
				for _, resp := range op.Responses.Codes {
					if resp != nil && resp.Schema != nil {
						rewriteSchemaRefs(resp.Schema, refRenames)
					}
				}
			}
		}
	}
}

// pruneUnusedSchemasOAS2 removes schemas from definitions that are not referenced
// anywhere in the document.
func (f *Fixer) pruneUnusedSchemasOAS2(doc *parser.OAS2Document, result *FixResult) {
	if len(doc.Definitions) == 0 {
		return
	}

	// Collect all refs in the document
	collector := newPassCollector(parser.OASVersion20)
	collector.CollectOAS2(doc)

	// Prune unreferenced schemas
	f.pruneSchemas(doc.Definitions, collector, doc, result)

	// Set definitions to nil if empty after pruning
	if len(doc.Definitions) == 0 {
		doc.Definitions = nil
	}
}
