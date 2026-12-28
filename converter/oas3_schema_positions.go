// oas3_schema_positions.go visits every position an OAS 3.x document can hold a
// Schema Object. Schemas are rewritten in place, so the walk only has to reach
// each one.

package converter

import (
	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/parser"
)

// schemaVisitor receives each Schema Object with the path that locates it.
type schemaVisitor func(schema *parser.Schema, path docpath.Route)

// forEachOAS3Schema visits the outermost Schema Object at every position in an
// OAS 3.x document. Subschemas are left to the passes, which walk them
// themselves.
//
// The walk carries where it stands as a [docpath.Path] from the document root
// and writes it out only for a schema it visits, so an operation, response or
// media type holding no schema costs no path.
func forEachOAS3Schema(doc *parser.OAS3Document, visit schemaVisitor) {
	if doc == nil {
		return
	}

	at := &docpath.Path{}
	at.Grow(schemaPositionDepth)

	forEachComponentsSchema(doc.Components, at, visit)

	for pattern, item := range doc.Paths {
		at.Child("paths", pattern)
		forEachPathItemSchema(item, at, visit)
		at.Pop()
	}
	for name, item := range doc.Webhooks {
		at.Child("webhooks", name)
		forEachPathItemSchema(item, at, visit)
		at.Pop()
	}
}

// schemaPositionDepth is the room forEachOAS3Schema and addMissingResponses make
// in their paths up front, enough for a schema under a callback's operation. A
// deeper walk grows it.
const schemaPositionDepth = 16

func forEachComponentsSchema(comp *parser.Components, at *docpath.Path, visit schemaVisitor) {
	if comp == nil {
		return
	}
	at.Field("components")
	defer at.Pop()

	for name, schema := range comp.Schemas {
		if schema != nil {
			at.Child("schemas", name)
			visit(schema, at.RouteUnder(docpath.Route{}))
			at.Pop()
		}
	}
	for name, param := range comp.Parameters {
		at.Child("parameters", name)
		forEachParameterSchema(param, at, visit)
		at.Pop()
	}
	for name, header := range comp.Headers {
		at.Child("headers", name)
		forEachHeaderSchema(header, at, visit)
		at.Pop()
	}
	for name, body := range comp.RequestBodies {
		if body != nil {
			at.Child("requestBodies", name)
			forEachContentSchema(body.Content, at, visit)
			at.Pop()
		}
	}
	for name, resp := range comp.Responses {
		at.Child("responses", name)
		forEachResponseSchema(resp, at, visit)
		at.Pop()
	}
	for name, item := range comp.PathItems {
		at.Child("pathItems", name)
		forEachPathItemSchema(item, at, visit)
		at.Pop()
	}
	for name, media := range comp.MediaTypes {
		at.Child("mediaTypes", name)
		forEachMediaTypeSchema(media, at, visit)
		at.Pop()
	}
	for name, callback := range comp.Callbacks {
		at.Child("callbacks", name)
		forEachCallbackSchema(callback, at, visit)
		at.Pop()
	}
}

func forEachPathItemSchema(item *parser.PathItem, at *docpath.Path, visit schemaVisitor) {
	if item == nil {
		return
	}

	for i, param := range item.Parameters {
		at.At("parameters", i)
		forEachParameterSchema(param, at, visit)
		at.Pop()
	}
	for _, op := range oas32PathItemOperations {
		if operation := op.get(item); operation != nil {
			at.Field(op.method)
			forEachOperationSchema(operation, at, visit)
			at.Pop()
		}
	}
	for method, op := range item.AdditionalOperations {
		at.Child("additionalOperations", method)
		forEachOperationSchema(op, at, visit)
		at.Pop()
	}
}

func forEachOperationSchema(op *parser.Operation, at *docpath.Path, visit schemaVisitor) {
	if op == nil {
		return
	}

	for i, param := range op.Parameters {
		at.At("parameters", i)
		forEachParameterSchema(param, at, visit)
		at.Pop()
	}
	if op.RequestBody != nil {
		at.Field("requestBody")
		forEachContentSchema(op.RequestBody.Content, at, visit)
		at.Pop()
	}
	if op.Responses != nil {
		if op.Responses.Default != nil {
			at.Child("responses", "default")
			forEachResponseSchema(op.Responses.Default, at, visit)
			at.Pop()
		}
		for code, resp := range op.Responses.Codes {
			at.Child("responses", code)
			forEachResponseSchema(resp, at, visit)
			at.Pop()
		}
	}
	for name, callback := range op.Callbacks {
		at.Child("callbacks", name)
		forEachCallbackSchema(callback, at, visit)
		at.Pop()
	}
}

// forEachCallbackSchema visits a Callback, which maps a runtime expression to a
// Path Item.
func forEachCallbackSchema(callback *parser.Callback, at *docpath.Path, visit schemaVisitor) {
	if callback == nil {
		return
	}
	for expression, item := range *callback {
		at.Key(expression)
		forEachPathItemSchema(item, at, visit)
		at.Pop()
	}
}

func forEachResponseSchema(resp *parser.Response, at *docpath.Path, visit schemaVisitor) {
	if resp == nil {
		return
	}
	for name, header := range resp.Headers {
		at.Child("headers", name)
		forEachHeaderSchema(header, at, visit)
		at.Pop()
	}
	forEachContentSchema(resp.Content, at, visit)
}

func forEachParameterSchema(param *parser.Parameter, at *docpath.Path, visit schemaVisitor) {
	if param == nil {
		return
	}
	visitSchema(param.Schema, "schema", at, visit)
	forEachContentSchema(param.Content, at, visit)
}

func forEachHeaderSchema(header *parser.Header, at *docpath.Path, visit schemaVisitor) {
	if header == nil {
		return
	}
	visitSchema(header.Schema, "schema", at, visit)
	forEachContentSchema(header.Content, at, visit)
}

func forEachContentSchema(content map[string]*parser.MediaType, at *docpath.Path, visit schemaVisitor) {
	for mediaType, media := range content {
		at.Child("content", mediaType)
		forEachMediaTypeSchema(media, at, visit)
		at.Pop()
	}
}

func forEachMediaTypeSchema(media *parser.MediaType, at *docpath.Path, visit schemaVisitor) {
	if media == nil {
		return
	}
	visitSchema(media.Schema, "schema", at, visit)
	visitSchema(media.ItemSchema, "itemSchema", at, visit)
	for name, enc := range media.Encoding {
		at.Child("encoding", name)
		forEachEncodingSchema(enc, at, visit, nil, 0)
		at.Pop()
	}
	if media.ItemEncoding != nil {
		at.Field("itemEncoding")
		forEachEncodingSchema(media.ItemEncoding, at, visit, nil, 0)
		at.Pop()
	}
	for i, enc := range media.PrefixEncoding {
		at.At("prefixEncoding", i)
		forEachEncodingSchema(enc, at, visit, nil, 0)
		at.Pop()
	}
}

// forEachEncodingSchema reaches the Header Objects an Encoding carries. The
// visited set and depth bound match detectOAS32EncodingFeatures, because Convert
// takes the caller's document rather than a parsed one. It walks only the
// document convertOAS3ToOAS3 built with DeepCopy, which shares no Encoding
// between positions, so the order enc.Encoding is ranged in decides nothing.
func forEachEncodingSchema(enc *parser.Encoding, at *docpath.Path, visit schemaVisitor, visited map[*parser.Encoding]bool, depth int) {
	if enc == nil || depth > maxEncodingNestingDepth || visited[enc] {
		return
	}

	for name, header := range enc.Headers {
		at.Child("headers", name)
		forEachHeaderSchema(header, at, visit)
		at.Pop()
	}

	// An encoding that does not nest cannot repeat, so it allocates no visited set.
	if len(enc.Encoding) == 0 && enc.ItemEncoding == nil && len(enc.PrefixEncoding) == 0 {
		return
	}
	if visited == nil {
		visited = make(map[*parser.Encoding]bool)
	}
	visited[enc] = true

	for name, nested := range enc.Encoding {
		at.Child("encoding", name)
		forEachEncodingSchema(nested, at, visit, visited, depth+1)
		at.Pop()
	}
	if enc.ItemEncoding != nil {
		at.Field("itemEncoding")
		forEachEncodingSchema(enc.ItemEncoding, at, visit, visited, depth+1)
		at.Pop()
	}
	for i, nested := range enc.PrefixEncoding {
		at.At("prefixEncoding", i)
		forEachEncodingSchema(nested, at, visit, visited, depth+1)
		at.Pop()
	}
}

// visitSchema visits schema, held in field of the object at locates, when
// there is one.
func visitSchema(schema *parser.Schema, field string, at *docpath.Path, visit schemaVisitor) {
	if schema == nil {
		return
	}
	at.Field(field)
	visit(schema, at.RouteUnder(docpath.Route{}))
	at.Pop()
}
