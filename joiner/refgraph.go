package joiner

import (
	"cmp"
	"fmt"

	"github.com/erraggy/oastools/internal/carrier"
	"github.com/erraggy/oastools/internal/httputil"
	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/internal/schemarefs"
	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/parser"
)

// newRefGraph creates a new empty RefGraph.
func newRefGraph(keys map[string]struct{}) *RefGraph {
	return &RefGraph{
		keys:          keys,
		schemaRefs:    make(map[string][]SchemaRef),
		operationRefs: make(map[string][]OperationRef),
		resolved:      make(map[string][]OperationRef),
	}
}

// buildRefGraphOAS3 builds a reference graph from an OAS 3.x document.
func buildRefGraphOAS3(doc *parser.OAS3Document, version parser.OASVersion) *RefGraph {
	g := newRefGraph(schemarefs.ComponentSchemaNames(doc))
	if doc == nil {
		return g
	}

	// Traverse paths for operation references
	for path, pathItem := range doc.Paths {
		if pathItem == nil {
			continue
		}
		g.recordPathItemOAS3(path, pathItem, version)
	}

	// Traverse webhooks (OAS 3.1+)
	for name, pathItem := range doc.Webhooks {
		if pathItem == nil {
			continue
		}
		// Use webhook name as the path for traceability
		g.recordPathItemOAS3(fmt.Sprintf("webhook:%s", name), pathItem, version)
	}

	// Traverse component schemas for schema-to-schema references
	if doc.Components != nil {
		for schemaName, schema := range doc.Components.Schemas {
			if schema != nil {
				g.recordSchemaRefs(schemaName, schema)
			}
		}
	}

	return g
}

// recordPathItemOAS3 records all schema references from a PathItem's operations.
func (g *RefGraph) recordPathItemOAS3(path string, pathItem *parser.PathItem, version parser.OASVersion) {
	ops := parser.GetOperations(pathItem, version)

	for method, op := range ops {
		if op == nil {
			continue
		}

		baseRef := OperationRef{
			Path:        path,
			Method:      method,
			OperationID: op.OperationID,
			Tags:        op.Tags,
		}

		// Record request body schema references
		if op.RequestBody != nil && op.RequestBody.Content != nil {
			for mediaType, content := range op.RequestBody.Content {
				g.recordMediaTypeSchemaRefs(content, baseRef, UsageTypeRequest, "", "", mediaType)
			}
		}

		// Record response schema references
		if op.Responses != nil {
			// Default response
			if op.Responses.Default != nil {
				g.recordResponseSchemaRefs(op.Responses.Default, baseRef, defaultKey)
			}
			// Status code responses
			for statusCode, response := range op.Responses.Codes {
				if response != nil {
					g.recordResponseSchemaRefs(response, baseRef, statusCode)
				}
			}
		}

		// Record parameter schema references
		for _, param := range op.Parameters {
			g.recordParameterSchemaRefs(param, baseRef)
		}

		g.recordCallbackSchemaRefs(op, path, baseRef, version, nil)
	}

	// Path-level parameters don't have a specific operation
	for _, param := range pathItem.Parameters {
		g.recordParameterSchemaRefs(param, OperationRef{Path: path})
	}
}

// recordCallbackSchemaRefs records the schema references of an operation's
// callbacks, and of theirs. from is the path that led to op, and seen holds the
// path items already recorded on the way.
func (g *RefGraph) recordCallbackSchemaRefs(op *parser.Operation, from string, opRef OperationRef, version parser.OASVersion, seen map[*parser.PathItem]bool) {
	for callbackName, callback := range op.Callbacks {
		if callback == nil {
			continue
		}
		for expression, item := range *callback {
			if item == nil || seen[item] {
				continue
			}
			if seen == nil {
				seen = make(map[*parser.PathItem]bool)
			}
			seen[item] = true

			callbackRef := OperationRef{
				Path:        fmt.Sprintf("%s->%s:%s", from, callbackName, expression),
				Method:      opRef.Method,
				OperationID: opRef.OperationID,
				Tags:        opRef.Tags,
				UsageType:   UsageTypeCallback,
			}
			g.recordPathItemCallbackOAS3(item, callbackRef, version, seen)
			delete(seen, item)
		}
	}
}

// recordPathItemCallbackOAS3 records schema references from a callback PathItem.
func (g *RefGraph) recordPathItemCallbackOAS3(pathItem *parser.PathItem, baseRef OperationRef, version parser.OASVersion, seen map[*parser.PathItem]bool) {
	for _, param := range pathItem.Parameters {
		g.recordParameterSchemaRefs(param, baseRef)
	}

	ops := parser.GetOperations(pathItem, version)

	for method, op := range ops {
		if op == nil {
			continue
		}

		callbackRef := baseRef
		callbackRef.Method = method
		if op.OperationID != "" {
			callbackRef.OperationID = op.OperationID
		}
		if len(op.Tags) > 0 {
			callbackRef.Tags = op.Tags
		}

		for _, param := range op.Parameters {
			g.recordParameterSchemaRefs(param, callbackRef)
		}

		g.recordCallbackSchemaRefs(op, baseRef.Path, callbackRef, version, seen)

		// Record request body
		if op.RequestBody != nil && op.RequestBody.Content != nil {
			for mediaType, content := range op.RequestBody.Content {
				g.recordMediaTypeSchemaRefs(content, callbackRef, UsageTypeCallback, "", "", mediaType)
			}
		}

		// Record responses
		if op.Responses != nil {
			if op.Responses.Default != nil {
				g.recordResponseSchemaRefs(op.Responses.Default, callbackRef, defaultKey)
			}
			for statusCode, response := range op.Responses.Codes {
				if response != nil {
					g.recordResponseSchemaRefs(response, callbackRef, statusCode)
				}
			}
		}
	}
}

// recordResponseSchemaRefs records schema references from a response.
func (g *RefGraph) recordResponseSchemaRefs(response *parser.Response, baseRef OperationRef, statusCode string) {
	// Record content schema references
	for mediaType, content := range response.Content {
		g.recordMediaTypeSchemaRefs(content, baseRef, UsageTypeResponse, statusCode, "", mediaType)
	}

	// Record header schema references
	for headerName, header := range response.Headers {
		g.recordHeaderSchemaRefs(header, baseRef, UsageTypeHeader, statusCode, headerName, "")
	}
}

// recordParameterSchemaRefs records the schema references of one parameter,
// through its schema or its content.
func (g *RefGraph) recordParameterSchemaRefs(param *parser.Parameter, baseRef OperationRef) {
	if param == nil {
		return
	}
	if param.Schema != nil {
		g.recordOperationSchemaRef(param.Schema, baseRef, UsageTypeParameter, "", param.Name, "")
	}
	for _, mediaType := range maputil.SortedKeys(param.Content) {
		g.recordMediaTypeSchemaRefs(param.Content[mediaType], baseRef, UsageTypeParameter, "", param.Name, mediaType)
	}
}

// recordHeaderSchemaRefs records the schema references of one header, through
// its schema or its content.
func (g *RefGraph) recordHeaderSchemaRefs(header *parser.Header, baseRef OperationRef, usage UsageType, statusCode, headerName, mediaType string) {
	if header == nil {
		return
	}
	if header.Schema != nil {
		g.recordOperationSchemaRef(header.Schema, baseRef, usage, statusCode, headerName, mediaType)
	}
	for _, contentType := range maputil.SortedKeys(header.Content) {
		g.recordMediaTypeSchemaRefs(header.Content[contentType], baseRef, usage, statusCode, headerName, contentType)
	}
}

// recordMediaTypeSchemaRefs records the schema references of one media type: its
// schema, its itemSchema and those of its encoding headers. A schema it names in
// both schema and itemSchema is recorded once.
func (g *RefGraph) recordMediaTypeSchemaRefs(mt *parser.MediaType, baseRef OperationRef, usage UsageType, statusCode, paramName, mediaType string) {
	if mt == nil {
		return
	}
	if mt.Schema != nil {
		g.recordOperationSchemaRef(mt.Schema, baseRef, usage, statusCode, paramName, mediaType)
	}
	if mt.ItemSchema != nil && (mt.Schema == nil || mt.Schema.Ref != mt.ItemSchema.Ref) {
		g.recordOperationSchemaRef(mt.ItemSchema, baseRef, usage, statusCode, paramName, mediaType)
	}
	for _, headers := range schemautil.EncodingHeaders(mt, "", schemautil.DottedMember) {
		for _, name := range maputil.SortedKeys(headers) {
			g.recordHeaderSchemaRefs(headers[name], baseRef, usage, statusCode, paramName, mediaType)
		}
	}
	// The same fields where a version below 3.2 carries them.
	if carrier.Carries(mt) {
		carrier.Refs(mt, "", func(r carrier.Ref) string {
			if r.Whole && r.Value != r.Beside {
				g.recordOperationSchemaRef(&parser.Schema{Ref: r.Value}, baseRef, usage, statusCode, paramName, cmp.Or(r.MediaType, mediaType))
			}
			return r.Value
		})
	}
}

// recordOperationSchemaRef records a schema reference from an operation.
func (g *RefGraph) recordOperationSchemaRef(schema *parser.Schema, baseRef OperationRef, usage UsageType, statusCode, paramName, mediaType string) {
	schemaName := g.resolve(extractSchemaNameFromRef(schema.Ref))
	if schemaName == "" {
		// Not a $ref, but might contain nested $refs - we track the immediate ref only
		return
	}

	opRef := OperationRef{
		Path:        baseRef.Path,
		Method:      baseRef.Method,
		OperationID: baseRef.OperationID,
		Tags:        baseRef.Tags,
		UsageType:   usage,
		StatusCode:  statusCode,
		ParamName:   paramName,
		MediaType:   mediaType,
	}

	g.operationRefs[schemaName] = append(g.operationRefs[schemaName], opRef)
}

// buildRefGraphOAS2 builds a reference graph from an OAS 2.0 document.
func buildRefGraphOAS2(doc *parser.OAS2Document) *RefGraph {
	g := newRefGraph(schemarefs.ComponentSchemaNames(doc))
	if doc == nil {
		return g
	}

	// Traverse paths for operation references
	for path, pathItem := range doc.Paths {
		if pathItem == nil {
			continue
		}
		g.recordPathItemOAS2(path, pathItem)
	}

	// Traverse definitions for schema-to-schema references
	for schemaName, schema := range doc.Definitions {
		if schema != nil {
			g.recordSchemaRefs(schemaName, schema)
		}
	}

	return g
}

// recordPathItemOAS2 records all schema references from a PathItem's operations (OAS 2.0).
func (g *RefGraph) recordPathItemOAS2(path string, pathItem *parser.PathItem) {
	// OAS 2.0 operations
	operations := map[string]*parser.Operation{
		"get":               pathItem.Get,
		"put":               pathItem.Put,
		httputil.MethodPost: pathItem.Post,
		"delete":            pathItem.Delete,
		"options":           pathItem.Options,
		"head":              pathItem.Head,
		"patch":             pathItem.Patch,
	}

	for method, op := range operations {
		if op == nil {
			continue
		}

		baseRef := OperationRef{
			Path:        path,
			Method:      method,
			OperationID: op.OperationID,
			Tags:        op.Tags,
		}

		// Record parameter schema references (including body parameters)
		for _, param := range op.Parameters {
			if param == nil {
				continue
			}
			if param.In == "body" && param.Schema != nil {
				// Body parameter - this is the request body in OAS 2.0
				g.recordOperationSchemaRef(param.Schema, baseRef, UsageTypeRequest, "", param.Name, "")
			} else if param.Schema != nil {
				// Other parameters with schema
				g.recordOperationSchemaRef(param.Schema, baseRef, UsageTypeParameter, "", param.Name, "")
			}
		}

		// Record response schema references
		if op.Responses != nil {
			// Default response
			if op.Responses.Default != nil && op.Responses.Default.Schema != nil {
				g.recordOperationSchemaRef(op.Responses.Default.Schema, baseRef, UsageTypeResponse, defaultKey, "", "")
			}
			// Status code responses
			for statusCode, response := range op.Responses.Codes {
				if response != nil && response.Schema != nil {
					g.recordOperationSchemaRef(response.Schema, baseRef, UsageTypeResponse, statusCode, "", "")
				}
			}
		}
	}

	// Also check path-level parameters
	for _, param := range pathItem.Parameters {
		if param == nil {
			continue
		}
		baseRef := OperationRef{
			Path: path,
		}
		if param.In == "body" && param.Schema != nil {
			g.recordOperationSchemaRef(param.Schema, baseRef, UsageTypeRequest, "", param.Name, "")
		} else if param.Schema != nil {
			g.recordOperationSchemaRef(param.Schema, baseRef, UsageTypeParameter, "", param.Name, "")
		}
	}
}

// extractSchemaNameFromRef extracts the schema name from a $ref string.
func extractSchemaNameFromRef(ref string) string {
	return schemarefs.SchemaName(ref)
}

// resolve maps a reference token to the schema name the document declares, so
// the graph is keyed by the names its callers look up. A name legal in OAS 2.0
// can need escaping to be written in a reference: `pkg/Pet` is a legal
// definition name and a reference to it reads `#/definitions/pkg~1Pet`. Keyed
// by the token, the graph answers nothing for the name being renamed, and an
// operation-context template renders its fields empty.
func (g *RefGraph) resolve(token string) string {
	if token == "" {
		return ""
	}
	return schemarefs.ResolveName(token, g.keys)
}

// recordSchemaRefs records every reference schema makes to a component schema,
// attributing each to schemaName.
func (g *RefGraph) recordSchemaRefs(schemaName string, schema *parser.Schema) {
	schemarefs.EachRef(schema, "", func(token, at string) {
		name := g.resolve(token)
		g.schemaRefs[name] = append(g.schemaRefs[name], SchemaRef{
			FromSchema:  schemaName,
			RefLocation: at,
		})
	})
}
