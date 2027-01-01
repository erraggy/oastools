// This file implements reference collection and analysis for the fixer package.
// It provides utilities to traverse OpenAPI documents and collect all $ref values,
// which is needed for both generic schema name fixing and schema/component pruning.

package fixer

import (
	"fmt"
	"strings"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/issuecap"
	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/parser"
)

// collectParamOrHeaderRefs collects refs from *parser.Parameter or *parser.Header,
// which share identical ref field structures (Ref, Schema, Content, Examples). The
// Items Object of OAS 2.0, which both hold too, has no reference in it.
func (c *RefCollector) collectParamOrHeaderRefs(source any, path docpath.Route, refType RefType) {
	var (
		ref      string
		schema   *parser.Schema
		content  map[string]*parser.MediaType
		examples map[string]*parser.Example
	)

	switch v := source.(type) {
	case *parser.Parameter:
		ref, schema, content, examples = v.Ref, v.Schema, v.Content, v.Examples
	case *parser.Header:
		ref, schema, content, examples = v.Ref, v.Schema, v.Content, v.Examples
	default:
		panic(fmt.Sprintf("collectParamOrHeaderRefs: unexpected type %T", source))
	}

	// Check $ref
	if ref != "" {
		c.addRefAt(ref, path, refType)
	}

	// Schema (OAS 3.x)
	if schema != nil {
		c.collectSchemaRefs(schema, path.Field("schema"))
	}

	// Content (OAS 3.x)
	for mediaType, mt := range content {
		c.collectMediaTypeRefs(mt, path.Child("content", mediaType))
	}

	// Examples (OAS 3.x)
	for name, example := range examples {
		if example != nil && example.Ref != "" {
			c.addRefAt(example.Ref, path.Child("examples", name), RefTypeExample)
		}
	}
}

// RefType categorizes reference targets by their component type.
type RefType int

const (
	// RefTypeSchema represents references to schema definitions
	RefTypeSchema RefType = iota
	// RefTypeParameter represents references to parameter definitions
	RefTypeParameter
	// RefTypeResponse represents references to response definitions
	RefTypeResponse
	// RefTypeRequestBody represents references to request body definitions (OAS 3.x only)
	RefTypeRequestBody
	// RefTypeHeader represents references to header definitions
	RefTypeHeader
	// RefTypeSecurityScheme represents references to security scheme definitions
	RefTypeSecurityScheme
	// RefTypeLink represents references to link definitions (OAS 3.x only)
	RefTypeLink
	// RefTypeCallback represents references to callback definitions (OAS 3.x only)
	RefTypeCallback
	// RefTypeExample represents references to example definitions (OAS 3.x only)
	RefTypeExample
	// RefTypePathItem represents references to path item definitions (OAS 3.1+ only)
	RefTypePathItem
)

const (
	refTypeNameSchema         = "schema"
	refTypeNameParameter      = "parameter"
	refTypeNameResponse       = "response"
	refTypeNameSecurityScheme = "securityScheme"
)

// String returns the string representation of a RefType.
func (rt RefType) String() string {
	switch rt {
	case RefTypeSchema:
		return refTypeNameSchema
	case RefTypeParameter:
		return refTypeNameParameter
	case RefTypeResponse:
		return refTypeNameResponse
	case RefTypeRequestBody:
		return "requestBody"
	case RefTypeHeader:
		return "header"
	case RefTypeSecurityScheme:
		return refTypeNameSecurityScheme
	case RefTypeLink:
		return "link"
	case RefTypeCallback:
		return "callback"
	case RefTypeExample:
		return "example"
	case RefTypePathItem:
		return "pathItem"
	default:
		return "unknown"
	}
}

// RefCollector traverses OpenAPI documents to collect all $ref values.
// It tracks where references appear in the document and categorizes them by type.
type RefCollector struct {
	// Refs maps reference paths to their locations in the document.
	// Key: normalized reference path (e.g., "#/components/schemas/Pet")
	// Value: list of JSON paths where the reference appears
	//
	// Each place is held as its whole text, so a document with many references
	// under one long name holds that name once for each of them.
	//
	// A place that leads through an object already on the way to it is left out,
	// which only a document built in Go has. Objects that all hold each other
	// have as many places as there are orders to go through them in, too many
	// to list from about a dozen on.
	Refs map[string][]string

	// RefsByType categorizes references by their target type.
	// Key: RefType (schema, parameter, etc.)
	// Value: set of reference paths of that type
	RefsByType map[RefType]map[string]bool

	// visited tracks the objects that can lead back to themselves (schemas,
	// those written as a map included, media types, headers and path items).
	// See enter.
	visited map[any]visitState

	// Warnings contains non-fatal issues encountered during collection,
	// such as depth limit truncation, sorted. It holds the first 100,000, and
	// OmittedWarnings counts the rest.
	Warnings []string

	// OmittedWarnings is how many warnings were left out of Warnings.
	OmittedWarnings int

	// warnings keeps Warnings within its limits.
	warnings issuecap.Keeper[string]

	// poolPrefix is what the location of everything below a reusable schema
	// starts with, in a collector made by newPassCollector, and empty in any
	// other. When it is set, Refs stays empty and outsidePool takes its place.
	poolPrefix string

	// inPool is set while the collection is below a reusable schema, as
	// poolPrefix says where those are.
	inPool bool

	// outsidePool holds the references written at least once outside the
	// reusable schemas.
	outsidePool map[string]bool
}

// NewRefCollector creates a new RefCollector instance.
func NewRefCollector() *RefCollector {
	return &RefCollector{
		Refs:       make(map[string][]string),
		RefsByType: make(map[RefType]map[string]bool),
		visited:    make(map[any]visitState),
		warnings: issuecap.Keeper[string]{
			// Each one is short, so a limit on their number is one on their size.
			Max: issuecap.DefaultMax,
			// The collection ranges over maps.
			Compare: strings.Compare,
		},
	}
}

// newPassCollector returns a collector for the fixer's own passes. They ask
// which references there are and whether one is written outside the reusable
// schemas, never where. A list of every location is the number of references
// times the length of a path, both chosen by the document's author, so this
// collector leaves Refs empty and keeps only the answer. It follows a schema
// written as a map however deep it goes, and so never has a warning.
func newPassCollector(version parser.OASVersion) *RefCollector {
	c := NewRefCollector()
	c.poolPrefix = schemaPathPrefix(version) + "."
	c.outsidePool = make(map[string]bool)
	return c
}

// visitState says where a collector has come across an object.
type visitState uint8

const (
	// visitedInPool is set for an object met below a reusable schema, as
	// RefCollector.inPool says.
	visitedInPool visitState = 1 << iota
	// visitedOutside is set for one met anywhere else.
	visitedOutside
)

// enter reports whether to collect from object, a pointer, and leave is called
// when that is done.
//
// A collector that lists every place a reference is written has to go into an
// object again at each place that holds it, so it turns back only at one it is
// inside of. One made by newPassCollector goes into an object once below the
// reusable schemas and once outside them, since which of the two a reference is
// written in is all it keeps of a place.
func (c *RefCollector) enter(object any) bool {
	here := visitedOutside
	if c.inPool {
		here = visitedInPool
	}
	before := c.visited[object]
	if before&here != 0 {
		return false
	}
	c.visited[object] = before | here
	return true
}

func (c *RefCollector) leave(object any) {
	if c.poolPrefix == "" {
		delete(c.visited, object)
	}
}

// collectReusableSchemas collects references from the reusable schemas, which
// the document holds at root.
func (c *RefCollector) collectReusableSchemas(schemas map[string]*parser.Schema, root string) {
	c.inPool = c.poolPrefix == root+"."
	for name, schema := range schemas {
		c.collectSchemaRefs(schema, docpath.Route{}.Child(root, name))
	}
	c.inPool = false
}

// addRefAt records a reference at the given location, whose text is written only
// for a collector that keeps it.
func (c *RefCollector) addRefAt(ref string, location docpath.Route, refType RefType) {
	if ref == "" {
		return
	}

	// Record the location where this ref appears
	if c.poolPrefix == "" {
		c.Refs[ref] = append(c.Refs[ref], location.String())
	} else if !c.inPool {
		c.outsidePool[ref] = true
	}

	// Record by type
	if c.RefsByType[refType] == nil {
		c.RefsByType[refType] = make(map[string]bool)
	}
	c.RefsByType[refType][ref] = true
}

// finishWarnings sorts the warnings and leaves the first ones.
func (c *RefCollector) finishWarnings() {
	c.OmittedWarnings = c.warnings.Finish(&c.Warnings)
}

// CollectOAS2 collects all references from an OAS 2.0 document.
func (c *RefCollector) CollectOAS2(doc *parser.OAS2Document) {
	if doc == nil {
		return
	}
	defer c.finishWarnings()

	// Collect from paths
	for pathKey, pathItem := range doc.Paths {
		c.collectPathItemRefs(pathItem, docpath.Route{}.Child("paths", pathKey), parser.OASVersion20)
	}

	// Collect from definitions (schemas)
	c.collectReusableSchemas(doc.Definitions, "definitions")

	// Collect from global parameters
	for name, param := range doc.Parameters {
		c.collectParameterRefs(param, docpath.Route{}.Child("parameters", name))
	}

	// Collect from global responses
	for name, resp := range doc.Responses {
		c.collectResponseRefs(resp, docpath.Route{}.Child("responses", name))
	}

	// Collect from security definitions
	for name, scheme := range doc.SecurityDefinitions {
		if scheme != nil && scheme.Ref != "" {
			c.addRefAt(scheme.Ref, docpath.Route{}.Child("securityDefinitions", name), RefTypeSecurityScheme)
		}
	}
}

// CollectOAS3 collects all references from an OAS 3.x document.
func (c *RefCollector) CollectOAS3(doc *parser.OAS3Document) {
	if doc == nil {
		return
	}
	defer c.finishWarnings()

	// Collect from paths
	for pathKey, pathItem := range doc.Paths {
		c.collectPathItemRefs(pathItem, docpath.Route{}.Child("paths", pathKey), doc.OASVersion)
	}

	// Collect from webhooks (OAS 3.1+)
	for name, pathItem := range doc.Webhooks {
		c.collectPathItemRefs(pathItem, docpath.Route{}.Child("webhooks", name), doc.OASVersion)
	}

	// Collect from components
	if doc.Components != nil {
		c.collectComponentsRefs(doc.Components, doc.OASVersion)
	}
}

// collectComponentsRefs collects references from the components object.
func (c *RefCollector) collectComponentsRefs(comp *parser.Components, version parser.OASVersion) {
	if comp == nil {
		return
	}

	// Schemas
	c.collectReusableSchemas(comp.Schemas, "components.schemas")

	// Parameters
	for name, param := range comp.Parameters {
		c.collectParameterRefs(param, docpath.Route{}.Child("components.parameters", name))
	}

	// Responses
	for name, resp := range comp.Responses {
		c.collectResponseRefs(resp, docpath.Route{}.Child("components.responses", name))
	}

	// Request bodies
	for name, reqBody := range comp.RequestBodies {
		c.collectRequestBodyRefs(reqBody, docpath.Route{}.Child("components.requestBodies", name))
	}

	// Headers
	for name, header := range comp.Headers {
		c.collectHeaderRefs(header, docpath.Route{}.Child("components.headers", name))
	}

	// Security schemes
	for name, scheme := range comp.SecuritySchemes {
		if scheme != nil && scheme.Ref != "" {
			c.addRefAt(scheme.Ref, docpath.Route{}.Child("components.securitySchemes", name), RefTypeSecurityScheme)
		}
	}

	// Links
	for name, link := range comp.Links {
		c.collectLinkRefs(link, docpath.Route{}.Child("components.links", name))
	}

	// Callbacks, in both the forms an entry may take: the Callback Object holds
	// path items whose refs are collected below, the Reference Object form is
	// itself a reference. See parser.Callback.
	for name, callback := range comp.Callbacks {
		c.collectCallbackRefs(callback, docpath.Route{}.Child("components.callbacks", name), version)
	}
	for name, ref := range comp.CallbackRefs {
		if ref != nil && ref.Ref != "" {
			c.addRefAt(ref.Ref, docpath.Route{}.Child("components.callbacks", name), RefTypeCallback)
		}
	}

	// Examples
	for name, example := range comp.Examples {
		if example != nil && example.Ref != "" {
			c.addRefAt(example.Ref, docpath.Route{}.Child("components.examples", name), RefTypeExample)
		}
	}

	// Media types (OAS 3.2+)
	for name, mt := range comp.MediaTypes {
		c.collectMediaTypeRefs(mt, docpath.Route{}.Child("components.mediaTypes", name))
	}

	// Path items (OAS 3.1+)
	for name, pathItem := range comp.PathItems {
		c.collectPathItemRefs(pathItem, docpath.Route{}.Child("components.pathItems", name), version)
	}
}

// collectPathItemRefs collects references from a path item and its operations.
func (c *RefCollector) collectPathItemRefs(pathItem *parser.PathItem, path docpath.Route, version parser.OASVersion) {
	if pathItem == nil || !c.enter(pathItem) {
		return
	}
	defer c.leave(pathItem)

	// PathItem can have its own $ref
	if pathItem.Ref != "" {
		c.addRefAt(pathItem.Ref, path, RefTypePathItem)
	}

	// Collect from path-level parameters
	for i, param := range pathItem.Parameters {
		c.collectParameterRefs(param, path.At("parameters", i))
	}

	// Collect from all operations
	ops := parser.GetOperations(pathItem, version)
	for method, op := range ops {
		if op != nil {
			c.collectOperationRefs(op, path.Key(method), version)
		}
	}
}

// collectOperationRefs collects references from an operation.
func (c *RefCollector) collectOperationRefs(op *parser.Operation, path docpath.Route, version parser.OASVersion) {
	if op == nil {
		return
	}

	// Collect from parameters
	for i, param := range op.Parameters {
		c.collectParameterRefs(param, path.At("parameters", i))
	}

	// Collect from request body (OAS 3.x)
	if op.RequestBody != nil {
		c.collectRequestBodyRefs(op.RequestBody, path.Field("requestBody"))
	}

	// Collect from responses
	if op.Responses != nil {
		c.collectResponsesRefs(op.Responses, path.Field("responses"))
	}

	// Collect from callbacks (OAS 3.x), in both the forms an entry may take
	for name, callback := range op.Callbacks {
		c.collectCallbackRefs(callback, path.Child("callbacks", name), version)
	}
	for name, ref := range op.CallbackRefs {
		if ref != nil && ref.Ref != "" {
			c.addRefAt(ref.Ref, path.Child("callbacks", name), RefTypeCallback)
		}
	}
}

// collectResponsesRefs collects references from a responses container.
func (c *RefCollector) collectResponsesRefs(responses *parser.Responses, path docpath.Route) {
	if responses == nil {
		return
	}

	// Default response
	if responses.Default != nil {
		c.collectResponseRefs(responses.Default, path.Field("default"))
	}

	// Status code responses
	for code, resp := range responses.Codes {
		c.collectResponseRefs(resp, path.Key(code))
	}
}

// collectResponseRefs collects references from a response.
func (c *RefCollector) collectResponseRefs(resp *parser.Response, path docpath.Route) {
	if resp == nil {
		return
	}

	// Response can have $ref
	if resp.Ref != "" {
		c.addRefAt(resp.Ref, path, RefTypeResponse)
	}

	// Headers
	for name, header := range resp.Headers {
		c.collectHeaderRefs(header, path.Child("headers", name))
	}

	// Content (OAS 3.x)
	for mediaType, mt := range resp.Content {
		c.collectMediaTypeRefs(mt, path.Child("content", mediaType))
	}

	// Links (OAS 3.x)
	for name, link := range resp.Links {
		c.collectLinkRefs(link, path.Child("links", name))
	}

	// Schema (OAS 2.0)
	if resp.Schema != nil {
		c.collectSchemaRefs(resp.Schema, path.Field("schema"))
	}
}

// collectParameterRefs collects references from a parameter.
func (c *RefCollector) collectParameterRefs(param *parser.Parameter, path docpath.Route) {
	if param == nil {
		return
	}
	c.collectParamOrHeaderRefs(param, path, RefTypeParameter)
}

// collectRequestBodyRefs collects references from a request body.
func (c *RefCollector) collectRequestBodyRefs(reqBody *parser.RequestBody, path docpath.Route) {
	if reqBody == nil {
		return
	}

	// RequestBody can have $ref
	if reqBody.Ref != "" {
		c.addRefAt(reqBody.Ref, path, RefTypeRequestBody)
	}

	// Content
	for mediaType, mt := range reqBody.Content {
		c.collectMediaTypeRefs(mt, path.Child("content", mediaType))
	}
}

// collectHeaderRefs collects references from a header.
func (c *RefCollector) collectHeaderRefs(header *parser.Header, path docpath.Route) {
	if header == nil || !c.enter(header) {
		return
	}
	defer c.leave(header)
	c.collectParamOrHeaderRefs(header, path, RefTypeHeader)
}

// routeSteps is how [schemautil.EncodingHeadersAt] takes the steps of a Route.
type routeSteps struct{}

func (routeSteps) Field(p docpath.Route, name string) docpath.Route { return p.Field(name) }

func (routeSteps) Key(p docpath.Route, field, key string) docpath.Route { return p.Child(field, key) }

func (routeSteps) Index(p docpath.Route, field string, i int) docpath.Route { return p.At(field, i) }

// collectMediaTypeRefs collects references from a media type.
func (c *RefCollector) collectMediaTypeRefs(mt *parser.MediaType, path docpath.Route) {
	if mt == nil || !c.enter(mt) {
		return
	}
	defer c.leave(mt)

	// Schema
	if mt.Schema != nil {
		c.collectSchemaRefs(mt.Schema, path.Field("schema"))
	}

	// Examples
	for name, example := range mt.Examples {
		if example != nil && example.Ref != "" {
			c.addRefAt(example.Ref, path.Child("examples", name), RefTypeExample)
		}
	}

	// ItemSchema (OAS 3.2+)
	if mt.ItemSchema != nil {
		c.collectSchemaRefs(mt.ItemSchema, path.Field("itemSchema"))
	}

	// Encoding headers
	for headersPath, headers := range schemautil.EncodingHeadersAt(mt, path, routeSteps{}) {
		for name, header := range headers {
			c.collectHeaderRefs(header, headersPath.Key(name))
		}
	}
}

// collectLinkRefs collects references from a link.
func (c *RefCollector) collectLinkRefs(link *parser.Link, path docpath.Route) {
	if link == nil {
		return
	}

	// Link can have $ref
	if link.Ref != "" {
		c.addRefAt(link.Ref, path, RefTypeLink)
	}

	// OperationRef is a runtime expression, not a JSON reference
	// but we should track operationRef for completeness
}

// collectCallbackRefs collects references from a callback.
func (c *RefCollector) collectCallbackRefs(callback *parser.Callback, path docpath.Route, version parser.OASVersion) {
	if callback == nil {
		return
	}

	// Callback is a map of expressions to path items
	for expr, pathItem := range *callback {
		c.collectPathItemRefs(pathItem, path.Key(expr), version)
	}
}

// collectSchemaOrBoolRefsAt collects references from a schema-or-bool field, plus the
// raw map form that [schemautil.SchemaOrBoolSchemas] does not cover.
// A step is taken only for a field that is there, since most are not.
func (c *RefCollector) collectSchemaOrBoolRefsAt(field any, parent docpath.Route, member string) {
	if field == nil {
		return
	}
	for i, s := range schemautil.SchemaOrBoolSchemas(field) {
		c.collectSchemaRefs(s, parent.At(member, i))
	}
	if m, ok := field.(map[string]any); ok {
		c.collectRefsFromMapWithDepth(m, parent.Field(member), 0)
	}
}

// collectSchemaRefs recursively collects references from a schema.
func (c *RefCollector) collectSchemaRefs(schema *parser.Schema, path docpath.Route) {
	if schema == nil {
		return
	}

	// Circular reference protection
	if !c.enter(schema) {
		return
	}
	defer c.leave(schema)

	// Schema can have $ref
	if schema.Ref != "" {
		c.addRefAt(schema.Ref, path, RefTypeSchema)
	}

	// Properties
	for propName, propSchema := range schema.Properties {
		c.collectSchemaRefs(propSchema, path.Child("properties", propName))
	}

	// Schema-or-bool fields
	c.collectSchemaOrBoolRefsAt(schema.AdditionalProperties, path, "additionalProperties")
	c.collectSchemaOrBoolRefsAt(schema.Items, path, "items")
	c.collectSchemaOrBoolRefsAt(schema.AdditionalItems, path, "additionalItems")
	c.collectSchemaOrBoolRefsAt(schema.UnevaluatedProperties, path, "unevaluatedProperties")
	c.collectSchemaOrBoolRefsAt(schema.UnevaluatedItems, path, "unevaluatedItems")

	// ContentSchema (JSON Schema Draft 2020-12)
	if schema.ContentSchema != nil {
		c.collectSchemaRefs(schema.ContentSchema, path.Field("contentSchema"))
	}

	// Schema composition
	for i, s := range schema.AllOf {
		c.collectSchemaRefs(s, path.At("allOf", i))
	}
	for i, s := range schema.AnyOf {
		c.collectSchemaRefs(s, path.At("anyOf", i))
	}
	for i, s := range schema.OneOf {
		c.collectSchemaRefs(s, path.At("oneOf", i))
	}
	if schema.Not != nil {
		c.collectSchemaRefs(schema.Not, path.Field("not"))
	}

	// OAS 3.1+ / JSON Schema Draft 2020-12 fields
	for i, s := range schema.PrefixItems {
		c.collectSchemaRefs(s, path.At("prefixItems", i))
	}
	if schema.Contains != nil {
		c.collectSchemaRefs(schema.Contains, path.Field("contains"))
	}
	if schema.PropertyNames != nil {
		c.collectSchemaRefs(schema.PropertyNames, path.Field("propertyNames"))
	}
	for name, depSchema := range schema.DependentSchemas {
		c.collectSchemaRefs(depSchema, path.Child("dependentSchemas", name))
	}

	// Conditional schemas (OAS 3.1+)
	if schema.If != nil {
		c.collectSchemaRefs(schema.If, path.Field("if"))
	}
	if schema.Then != nil {
		c.collectSchemaRefs(schema.Then, path.Field("then"))
	}
	if schema.Else != nil {
		c.collectSchemaRefs(schema.Else, path.Field("else"))
	}

	// $defs (OAS 3.1+)
	for name, defSchema := range schema.Defs {
		c.collectSchemaRefs(defSchema, path.Child("$defs", name))
	}

	// Pattern properties
	for pattern, propSchema := range schema.PatternProperties {
		c.collectSchemaRefs(propSchema, path.Child("patternProperties", pattern))
	}

	// Discriminator mapping values are references
	if schema.Discriminator != nil {
		for key, ref := range schema.Discriminator.Mapping {
			c.addRefAt(ref, path.Child("discriminator.mapping", key), RefTypeSchema)
		}
		// defaultMapping (OAS 3.2+) is reference-bearing on the same terms.
		if schema.Discriminator.DefaultMapping != "" {
			c.addRefAt(schema.Discriminator.DefaultMapping,
				path.Field("discriminator.defaultMapping"), RefTypeSchema)
		}
	}
}

// maxRefCollectionDepth is the maximum recursion depth for collectRefsFromMapWithDepth.
// A location is written for each level, so this bounds what a deep map costs a
// collector that keeps locations. One made by newPassCollector has no such limit.
const maxRefCollectionDepth = 100

// collectRefsFromMapWithDepth extracts schema references from a raw map[string]any.
// This handles polymorphic schema fields (Items, AdditionalProperties, etc.) that may
// remain as untyped maps after YAML/JSON unmarshaling. These fields are declared as
// `any` in parser.Schema to support both *Schema and bool values per the OAS spec.
// depth is how many maps hold m.
func (c *RefCollector) collectRefsFromMapWithDepth(m map[string]any, path docpath.Route, depth int) {
	if c.poolPrefix == "" && depth > maxRefCollectionDepth {
		c.warnings.Offer(&c.Warnings, fmt.Sprintf("ref collection truncated at depth %d (path: %s): possible circular structure", depth, path.Quoted()))
		return
	}
	object := mapAsObject(m)
	if !c.enter(object) {
		return
	}
	defer c.leave(object)

	// Check for direct $ref
	if refStr, ok := m["$ref"].(string); ok && refStr != "" {
		c.addRefAt(refStr, path, RefTypeSchema)
	}

	// Check nested properties
	if props, ok := m["properties"].(map[string]any); ok {
		for propName, propVal := range props {
			if propMap, ok := propVal.(map[string]any); ok {
				c.collectRefsFromMapWithDepth(propMap, path.Child("properties", propName), depth+1)
			}
		}
	}

	// Check items
	if items, ok := m["items"].(map[string]any); ok {
		c.collectRefsFromMapWithDepth(items, path.Field("items"), depth+1)
	}

	// Check additionalProperties
	if addProps, ok := m["additionalProperties"].(map[string]any); ok {
		c.collectRefsFromMapWithDepth(addProps, path.Field("additionalProperties"), depth+1)
	}

	// Check additionalItems
	if addItems, ok := m["additionalItems"].(map[string]any); ok {
		c.collectRefsFromMapWithDepth(addItems, path.Field("additionalItems"), depth+1)
	}

	// Check unevaluatedProperties (JSON Schema Draft 2020-12)
	if unevalProps, ok := m["unevaluatedProperties"].(map[string]any); ok {
		c.collectRefsFromMapWithDepth(unevalProps, path.Field("unevaluatedProperties"), depth+1)
	}

	// Check unevaluatedItems (JSON Schema Draft 2020-12)
	if unevalItems, ok := m["unevaluatedItems"].(map[string]any); ok {
		c.collectRefsFromMapWithDepth(unevalItems, path.Field("unevaluatedItems"), depth+1)
	}

	// Check contentSchema (JSON Schema Draft 2020-12)
	if contentSchema, ok := m["contentSchema"].(map[string]any); ok {
		c.collectRefsFromMapWithDepth(contentSchema, path.Field("contentSchema"), depth+1)
	}

	// Check allOf, anyOf, oneOf
	for _, key := range []string{"allOf", "anyOf", "oneOf"} {
		if arr, ok := m[key].([]any); ok {
			for i, item := range arr {
				if itemMap, ok := item.(map[string]any); ok {
					c.collectRefsFromMapWithDepth(itemMap, path.At(key, i), depth+1)
				}
			}
		}
	}

	// Check not
	if notSchema, ok := m["not"].(map[string]any); ok {
		c.collectRefsFromMapWithDepth(notSchema, path.Field("not"), depth+1)
	}

	// Check conditional schemas (OAS 3.1+)
	for _, key := range []string{"if", "then", "else"} {
		if condSchema, ok := m[key].(map[string]any); ok {
			c.collectRefsFromMapWithDepth(condSchema, path.Field(key), depth+1)
		}
	}

	// Check prefixItems (OAS 3.1+)
	if prefixItems, ok := m["prefixItems"].([]any); ok {
		for i, item := range prefixItems {
			if itemMap, ok := item.(map[string]any); ok {
				c.collectRefsFromMapWithDepth(itemMap, path.At("prefixItems", i), depth+1)
			}
		}
	}

	// Check contains (OAS 3.1+)
	if contains, ok := m["contains"].(map[string]any); ok {
		c.collectRefsFromMapWithDepth(contains, path.Field("contains"), depth+1)
	}

	// Check propertyNames (OAS 3.1+)
	if propNames, ok := m["propertyNames"].(map[string]any); ok {
		c.collectRefsFromMapWithDepth(propNames, path.Field("propertyNames"), depth+1)
	}

	// Check dependentSchemas (OAS 3.1+)
	if depSchemas, ok := m["dependentSchemas"].(map[string]any); ok {
		for name, schemaVal := range depSchemas {
			if schemaMap, ok := schemaVal.(map[string]any); ok {
				c.collectRefsFromMapWithDepth(schemaMap, path.Child("dependentSchemas", name), depth+1)
			}
		}
	}

	// Check patternProperties
	if patternProps, ok := m["patternProperties"].(map[string]any); ok {
		for pattern, propVal := range patternProps {
			if propMap, ok := propVal.(map[string]any); ok {
				c.collectRefsFromMapWithDepth(propMap, path.Child("patternProperties", pattern), depth+1)
			}
		}
	}

	// Check $defs (OAS 3.1+)
	if defs, ok := m["$defs"].(map[string]any); ok {
		for name, defVal := range defs {
			if defMap, ok := defVal.(map[string]any); ok {
				c.collectRefsFromMapWithDepth(defMap, path.Child("$defs", name), depth+1)
			}
		}
	}

	// Check discriminator.mapping
	if disc, ok := m["discriminator"].(map[string]any); ok {
		if mapping, ok := disc["mapping"].(map[string]any); ok {
			for key, ref := range mapping {
				if refStr, ok := ref.(string); ok && refStr != "" {
					c.addRefAt(refStr, path.Child("discriminator.mapping", key), RefTypeSchema)
				}
			}
		}
	}
}

// IsSchemaReferenced returns true if a schema with the given name is referenced.
func (c *RefCollector) IsSchemaReferenced(name string, version parser.OASVersion) bool {
	ref := schemaRefPath(name, version)
	return c.isRefReferenced(ref, RefTypeSchema)
}

// IsParameterReferenced returns true if a parameter with the given name is referenced.
//
// Deprecated: IsParameterReferenced is not used by fixer and will be removed in a future release.
func (c *RefCollector) IsParameterReferenced(name string, version parser.OASVersion) bool {
	ref := parameterRefPath(name, version)
	return c.isRefReferenced(ref, RefTypeParameter)
}

// IsResponseReferenced returns true if a response with the given name is referenced.
//
// Deprecated: IsResponseReferenced is not used by fixer and will be removed in a future release.
func (c *RefCollector) IsResponseReferenced(name string, version parser.OASVersion) bool {
	ref := responseRefPath(name, version)
	return c.isRefReferenced(ref, RefTypeResponse)
}

// IsRequestBodyReferenced returns true if a request body with the given name is referenced.
// This is only applicable for OAS 3.x documents.
//
// Deprecated: IsRequestBodyReferenced is not used by fixer and will be removed in a future release.
func (c *RefCollector) IsRequestBodyReferenced(name string) bool {
	ref := pathutil.RequestBodyRef(name)
	return c.isRefReferenced(ref, RefTypeRequestBody)
}

// IsSecuritySchemeReferenced returns true if a security scheme with the given name is referenced.
// Note: Security schemes are typically referenced by name in the security array, not via $ref.
// This method checks for explicit $ref usage which is rare but valid.
//
// Deprecated: IsSecuritySchemeReferenced is not used by fixer and will be removed in a future release.
func (c *RefCollector) IsSecuritySchemeReferenced(name string, version parser.OASVersion) bool {
	ref := securitySchemeRefPath(name, version)
	return c.isRefReferenced(ref, RefTypeSecurityScheme)
}

// IsHeaderReferenced returns true if a header with the given name is referenced.
//
// Deprecated: IsHeaderReferenced is not used by fixer and will be removed in a future release.
func (c *RefCollector) IsHeaderReferenced(name string, version parser.OASVersion) bool {
	var ref string
	if version == parser.OASVersion20 {
		// OAS 2.0 doesn't have a global headers definition
		return false
	}
	ref = pathutil.HeaderRef(name)
	return c.isRefReferenced(ref, RefTypeHeader)
}

// IsLinkReferenced returns true if a link with the given name is referenced.
//
// Deprecated: IsLinkReferenced is not used by fixer and will be removed in a future release.
func (c *RefCollector) IsLinkReferenced(name string) bool {
	ref := pathutil.LinkRef(name)
	return c.isRefReferenced(ref, RefTypeLink)
}

// IsCallbackReferenced returns true if a callback with the given name is referenced.
//
// Deprecated: IsCallbackReferenced is not used by fixer and will be removed in a future release.
func (c *RefCollector) IsCallbackReferenced(name string) bool {
	ref := pathutil.CallbackRef(name)
	return c.isRefReferenced(ref, RefTypeCallback)
}

// IsExampleReferenced returns true if an example with the given name is referenced.
//
// Deprecated: IsExampleReferenced is not used by fixer and will be removed in a future release.
func (c *RefCollector) IsExampleReferenced(name string) bool {
	ref := pathutil.ExampleRef(name)
	return c.isRefReferenced(ref, RefTypeExample)
}

// IsPathItemReferenced returns true if a path item with the given name is referenced.
//
// Deprecated: IsPathItemReferenced is not used by fixer and will be removed in a future release.
func (c *RefCollector) IsPathItemReferenced(name string) bool {
	ref := pathutil.PathItemRef(name)
	return c.isRefReferenced(ref, RefTypePathItem)
}

// GetSchemaRefs returns all schema reference paths that were collected.
//
// Deprecated: GetSchemaRefs is not used by fixer and will be removed in a future release.
func (c *RefCollector) GetSchemaRefs() []string {
	return c.getRefsByType(RefTypeSchema)
}

// GetUnreferencedSchemas returns the names of schemas that are defined but not referenced.
// For OAS 2.0, it checks definitions. For OAS 3.x, it checks components/schemas.
//
// Deprecated: GetUnreferencedSchemas is not used by fixer and will be removed in a future release.
func (c *RefCollector) GetUnreferencedSchemas(doc any) []string {
	var schemaNames []string
	var version parser.OASVersion

	switch d := doc.(type) {
	case *parser.OAS2Document:
		version = parser.OASVersion20
		for name := range d.Definitions {
			schemaNames = append(schemaNames, name)
		}
	case *parser.OAS3Document:
		version = d.OASVersion
		if d.Components != nil {
			for name := range d.Components.Schemas {
				schemaNames = append(schemaNames, name)
			}
		}
	default:
		return nil
	}

	var unreferenced []string
	for _, name := range schemaNames {
		if !c.IsSchemaReferenced(name, version) {
			unreferenced = append(unreferenced, name)
		}
	}
	return unreferenced
}

// isRefReferenced checks if a reference path is in the collected refs.
func (c *RefCollector) isRefReferenced(ref string, refType RefType) bool {
	if refs, ok := c.RefsByType[refType]; ok {
		return refs[ref]
	}
	return false
}

// getRefsByType returns all reference paths of a given type.
func (c *RefCollector) getRefsByType(refType RefType) []string {
	refs, ok := c.RefsByType[refType]
	if !ok {
		return nil
	}
	result := make([]string, 0, len(refs))
	for ref := range refs {
		result = append(result, ref)
	}
	return result
}

// schemaRefPath returns the reference path for a schema name.
func schemaRefPath(name string, version parser.OASVersion) string {
	if version == parser.OASVersion20 {
		return pathutil.DefinitionRef(name)
	}
	return pathutil.SchemaRef(name)
}

// parameterRefPath returns the reference path for a parameter name.
func parameterRefPath(name string, version parser.OASVersion) string {
	return pathutil.ParameterRef(name, version == parser.OASVersion20)
}

// responseRefPath returns the reference path for a response name.
func responseRefPath(name string, version parser.OASVersion) string {
	return pathutil.ResponseRef(name, version == parser.OASVersion20)
}

// securitySchemeRefPath returns the reference path for a security scheme name.
func securitySchemeRefPath(name string, version parser.OASVersion) string {
	return pathutil.SecuritySchemeRef(name, version == parser.OASVersion20)
}

// ExtractSchemaNameFromRef extracts the schema name from a reference path.
// Returns empty string if the reference is not a schema reference.
func ExtractSchemaNameFromRef(ref string, version parser.OASVersion) string {
	var prefix string
	if version == parser.OASVersion20 {
		prefix = pathutil.RefPrefixDefinitions
	} else {
		prefix = pathutil.RefPrefixSchemas
	}

	if name, found := strings.CutPrefix(ref, prefix); found {
		return pathutil.UnescapeRefToken(name)
	}
	return ""
}

// ExtractComponentNameFromRef extracts the component name from a reference path.
// Returns the component type and name, or empty strings if not a valid component reference.
//
// Deprecated: ExtractComponentNameFromRef is not used by fixer and will be removed in a future release.
func ExtractComponentNameFromRef(ref string) (componentType, name string) {
	// OAS 2.0 patterns
	oas2Prefixes := map[string]string{
		pathutil.RefPrefixDefinitions:         refTypeNameSchema,
		pathutil.RefPrefixParameters:          refTypeNameParameter,
		pathutil.RefPrefixResponses:           refTypeNameResponse,
		pathutil.RefPrefixSecurityDefinitions: refTypeNameSecurityScheme,
	}

	// OAS 3.x patterns
	oas3Prefixes := map[string]string{
		pathutil.RefPrefixSchemas:         refTypeNameSchema,
		pathutil.RefPrefixParameters3:     refTypeNameParameter,
		pathutil.RefPrefixResponses3:      refTypeNameResponse,
		pathutil.RefPrefixRequestBodies:   "requestBody",
		pathutil.RefPrefixHeaders:         "header",
		pathutil.RefPrefixSecuritySchemes: refTypeNameSecurityScheme,
		pathutil.RefPrefixLinks:           "link",
		pathutil.RefPrefixCallbacks:       "callback",
		pathutil.RefPrefixExamples:        "example",
		pathutil.RefPrefixPathItems:       "pathItem",
	}

	// Try OAS 3.x patterns first (more specific)
	for prefix, compType := range oas3Prefixes {
		if n, found := strings.CutPrefix(ref, prefix); found {
			return compType, pathutil.UnescapeRefToken(n)
		}
	}

	// Try OAS 2.0 patterns
	for prefix, compType := range oas2Prefixes {
		if n, found := strings.CutPrefix(ref, prefix); found {
			return compType, pathutil.UnescapeRefToken(n)
		}
	}

	return "", ""
}
