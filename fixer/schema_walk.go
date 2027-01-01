package fixer

import (
	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/parser"
)

// schema_walk.go is a walk over the schemas of an OAS 3.x document, for a fix
// that applies to a schema wherever it stands.

// schemaWalk visits every schema of an OAS 3.x document in an order that is the
// same on every run, and each one once. Only a document built in Go holds one at
// two places, or one that leads back to itself. Each is then visited at the
// first place the walk comes to.
//
// It visits what stands where the specification says to ignore it as well, such
// as beside a $ref in a parameter, which the validator says nothing about: what
// a fix writes there is ignored as what it replaced was.
//
// It hands on no path, since most schemas need no fix: a visit that reports
// something asks [schemaWalk.at] where it stands.
type schemaWalk struct {
	visit func(*parser.Schema)
	// base and trail are where the walk stands.
	base  docpath.Route
	trail docpath.Path
	// visited holds the schemas and encodings the walk has been to. Every loop
	// below a path item goes through one of them.
	visited map[any]struct{}
}

// walkSchemas calls visit for every schema of doc. While visit runs, the walk it
// is given says where the schema is.
func walkSchemas(doc *parser.OAS3Document, visit func(*schemaWalk, *parser.Schema)) {
	w := &schemaWalk{visited: make(map[any]struct{})}
	w.visit = func(s *parser.Schema) { visit(w, s) }

	if comp := doc.Components; comp != nil {
		walkHeld(w, "components.schemas", comp.Schemas, w.schema)
		walkHeld(w, "components.parameters", comp.Parameters, w.parameter)
		walkHeld(w, "components.headers", comp.Headers, w.header)
		walkHeld(w, "components.requestBodies", comp.RequestBodies, w.requestBody)
		walkHeld(w, "components.responses", comp.Responses, w.response)
		walkHeld(w, "components.mediaTypes", comp.MediaTypes, w.mediaType)
	}
	pathItemsOAS3(doc).each(func(place pathItemPlace) bool {
		w.base = place.under
		w.trail.Key(place.name)
		w.pathItem(place.item, doc.OASVersion)
		w.trail.Pop()
		return true
	})
}

// at is the place of the schema being visited.
func (w *schemaWalk) at() docpath.Route { return w.trail.RouteUnder(w.base) }

// first reports whether the walk comes to object, a pointer, for the first time.
func (w *schemaWalk) first(object any) bool {
	if _, seen := w.visited[object]; seen {
		return false
	}
	w.visited[object] = struct{}{}
	return true
}

// walkHeld walks each value of a map that the object at hand holds under field.
func walkHeld[T any](w *schemaWalk, field string, held map[string]*T, walk func(*T)) {
	if len(held) == 0 {
		return
	}
	for _, name := range maputil.SortedKeys(held) {
		w.trail.Child(field, name)
		walk(held[name])
		w.trail.Pop()
	}
}

// walkListed walks each value of a list that the object at hand holds under field.
func walkListed[T any](w *schemaWalk, field string, held []*T, walk func(*T)) {
	for i, value := range held {
		w.trail.At(field, i)
		walk(value)
		w.trail.Pop()
	}
}

// walkField walks the value that the object at hand holds under field.
func walkField[T any](w *schemaWalk, field string, value *T, walk func(*T)) {
	if value == nil {
		return
	}
	w.trail.Field(field)
	walk(value)
	w.trail.Pop()
}

// pathItem walks the parameters of a path item and its operations. It leaves out
// the callbacks, whose path items [pathItemWalk.each] visits itself.
func (w *schemaWalk) pathItem(item *parser.PathItem, version parser.OASVersion) {
	walkListed(w, "parameters", item.Parameters, w.parameter)

	operations := parser.GetOperations(item, version)
	for _, method := range maputil.SortedKeys(operations) {
		op := operations[method]
		if op == nil {
			continue
		}
		// What docpath.OperationAt writes.
		if item.AdditionalOperations[method] == op {
			w.trail.Child("additionalOperations", method)
		} else {
			w.trail.Key(method)
		}
		walkListed(w, "parameters", op.Parameters, w.parameter)
		walkField(w, "requestBody", op.RequestBody, w.requestBody)
		if op.Responses != nil {
			walkField(w, "responses.default", op.Responses.Default, w.response)
			walkHeld(w, "responses", op.Responses.Codes, w.response)
		}
		w.trail.Pop()
	}
}

func (w *schemaWalk) parameter(param *parser.Parameter) {
	if param != nil {
		walkField(w, "schema", param.Schema, w.schema)
		walkHeld(w, "content", param.Content, w.mediaType)
	}
}

func (w *schemaWalk) header(header *parser.Header) {
	if header != nil {
		walkField(w, "schema", header.Schema, w.schema)
		walkHeld(w, "content", header.Content, w.mediaType)
	}
}

func (w *schemaWalk) requestBody(body *parser.RequestBody) {
	if body != nil {
		walkHeld(w, "content", body.Content, w.mediaType)
	}
}

func (w *schemaWalk) response(resp *parser.Response) {
	if resp != nil {
		walkHeld(w, "headers", resp.Headers, w.header)
		walkHeld(w, "content", resp.Content, w.mediaType)
	}
}

func (w *schemaWalk) mediaType(mt *parser.MediaType) {
	if mt == nil {
		return
	}
	walkField(w, "schema", mt.Schema, w.schema)
	walkField(w, "itemSchema", mt.ItemSchema, w.schema)
	walkHeld(w, "encoding", mt.Encoding, w.encoding)
	walkField(w, "itemEncoding", mt.ItemEncoding, w.encoding)
	walkListed(w, "prefixEncoding", mt.PrefixEncoding, w.encoding)
}

func (w *schemaWalk) encoding(enc *parser.Encoding) {
	if enc == nil || !w.first(enc) {
		return
	}
	walkHeld(w, "headers", enc.Headers, w.header)
	walkHeld(w, "encoding", enc.Encoding, w.encoding)
	walkField(w, "itemEncoding", enc.ItemEncoding, w.encoding)
	walkListed(w, "prefixEncoding", enc.PrefixEncoding, w.encoding)
}

// schema visits s and every schema nested in it.
func (w *schemaWalk) schema(s *parser.Schema) {
	if s == nil || !w.first(s) {
		return
	}
	w.visit(s)

	walkHeld(w, "properties", s.Properties, w.schema)
	walkHeld(w, "patternProperties", s.PatternProperties, w.schema)
	w.schemaOrBool("additionalProperties", s.AdditionalProperties)
	w.schemaOrBool("unevaluatedProperties", s.UnevaluatedProperties)
	walkField(w, "propertyNames", s.PropertyNames, w.schema)
	walkHeld(w, "dependentSchemas", s.DependentSchemas, w.schema)

	w.schemaOrBool("items", s.Items)
	walkListed(w, "prefixItems", s.PrefixItems, w.schema)
	w.schemaOrBool("additionalItems", s.AdditionalItems)
	w.schemaOrBool("unevaluatedItems", s.UnevaluatedItems)
	walkField(w, "contains", s.Contains, w.schema)

	walkListed(w, "allOf", s.AllOf, w.schema)
	walkListed(w, "anyOf", s.AnyOf, w.schema)
	walkListed(w, "oneOf", s.OneOf, w.schema)
	walkField(w, "not", s.Not, w.schema)
	walkField(w, "if", s.If, w.schema)
	walkField(w, "then", s.Then, w.schema)
	walkField(w, "else", s.Else, w.schema)

	walkField(w, "contentSchema", s.ContentSchema, w.schema)
	walkHeld(w, "$defs", s.Defs, w.schema)
}

// schemaOrBool walks each schema a schema-or-bool field holds.
func (w *schemaWalk) schemaOrBool(field string, value any) {
	for i, s := range schemautil.SchemaOrBoolSchemas(value) {
		w.trail.At(field, i)
		w.schema(s)
		w.trail.Pop()
	}
}
