// paths_equals.go holds equality comparison functions for path-related OpenAPI types.
//
// Includes: Paths, PathItem, Operation, Response, Callback, Link, MediaType,
// Example, and Encoding types.
//
// See also:
// - paths.go: Type definitions for these structures

package parser

import (
	"maps"
	"slices"

	"github.com/erraggy/oastools/internal/equalutil"
)

// =============================================================================
// Path type helpers
// =============================================================================

// equalPaths compares two Paths (map[string]*PathItem) for equality.
// Nil and empty maps are considered equal: both describe an API with no paths,
// though the writers keep an empty one where the document declared it.
func equalPaths(a, b Paths) bool {
	return maps.EqualFunc(a, b, equalPathItem)
}

// equalPathItem compares two *PathItem for equality.
func equalPathItem(a, b *PathItem) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}

	// String fields
	if a.Ref != b.Ref {
		return false
	}
	if a.Summary != b.Summary {
		return false
	}
	if a.Description != b.Description {
		return false
	}

	// Operations
	if !equalOperation(a.Get, b.Get) {
		return false
	}
	if !equalOperation(a.Put, b.Put) {
		return false
	}
	if !equalOperation(a.Post, b.Post) {
		return false
	}
	if !equalOperation(a.Delete, b.Delete) {
		return false
	}
	if !equalOperation(a.Options, b.Options) {
		return false
	}
	if !equalOperation(a.Head, b.Head) {
		return false
	}
	if !equalOperation(a.Patch, b.Patch) {
		return false
	}
	if !equalOperation(a.Trace, b.Trace) {
		return false
	}
	if !equalOperation(a.Query, b.Query) {
		return false
	}

	// Slices
	if !equalServerSlice(a.Servers, b.Servers) {
		return false
	}
	if !equalParameterSlice(a.Parameters, b.Parameters) {
		return false
	}

	// Maps
	if !equalOperationMap(a.AdditionalOperations, b.AdditionalOperations) {
		return false
	}

	// Extensions
	if !equalMapStringAny(a.Extra, b.Extra) {
		return false
	}

	return true
}

// equalPathItemMap compares two map[string]*PathItem maps for equality.
// Used for Webhooks and Components.PathItems.
// Nil and empty maps are considered equal.
func equalPathItemMap(a, b map[string]*PathItem) bool {
	return maps.EqualFunc(a, b, equalPathItem)
}

// =============================================================================
// Operation type helpers
// =============================================================================

// equalOperation compares two *Operation for equality.
func equalOperation(a, b *Operation) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}

	// Boolean fields (cheapest)
	if a.Deprecated != b.Deprecated {
		return false
	}

	// String fields
	if a.Summary != b.Summary {
		return false
	}
	if a.Description != b.Description {
		return false
	}
	if a.OperationID != b.OperationID {
		return false
	}

	// String slices
	if !equalStringSlice(a.Tags, b.Tags) {
		return false
	}
	// Security, Consumes and Produces compare nil and empty as different: on an
	// operation nil inherits the document's list and empty replaces it.
	if (a.Consumes == nil) != (b.Consumes == nil) || !equalStringSlice(a.Consumes, b.Consumes) {
		return false
	}
	if (a.Produces == nil) != (b.Produces == nil) || !equalStringSlice(a.Produces, b.Produces) {
		return false
	}
	if !equalStringSlice(a.Schemes, b.Schemes) {
		return false
	}

	// Struct pointers
	if !equalExternalDocs(a.ExternalDocs, b.ExternalDocs) {
		return false
	}
	if !equalRequestBody(a.RequestBody, b.RequestBody) {
		return false
	}
	if !equalResponses(a.Responses, b.Responses) {
		return false
	}

	// Slices
	if !equalParameterSlice(a.Parameters, b.Parameters) {
		return false
	}
	if (a.Security == nil) != (b.Security == nil) || !equalSecurityRequirementSlice(a.Security, b.Security) {
		return false
	}
	if !equalServerSlice(a.Servers, b.Servers) {
		return false
	}

	// Maps
	if !equalCallbackMap(a.Callbacks, b.Callbacks) {
		return false
	}
	if !equalReferenceMap(a.CallbackRefs, b.CallbackRefs) {
		return false
	}

	// Extensions
	if !equalMapStringAny(a.Extra, b.Extra) {
		return false
	}

	return true
}

// equalOperationMap compares two map[string]*Operation maps for equality.
// Used for PathItem.AdditionalOperations.
// Nil and empty maps are considered equal.
func equalOperationMap(a, b map[string]*Operation) bool {
	return maps.EqualFunc(a, b, equalOperation)
}

// =============================================================================
// Response type helpers
// =============================================================================

// equalResponses compares two *Responses for equality.
func equalResponses(a, b *Responses) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	if !equalResponse(a.Default, b.Default) {
		return false
	}
	if !equalResponseMap(a.Codes, b.Codes) {
		return false
	}

	// Extensions
	if !equalMapStringAny(a.Extra, b.Extra) {
		return false
	}

	return true
}

// equalResponse compares two *Response for equality.
func equalResponse(a, b *Response) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}

	// String fields
	if a.Ref != b.Ref {
		return false
	}
	if a.Description != b.Description || a.HasDescription() != b.HasDescription() {
		return false
	}

	// Struct pointers (OAS 2.0)
	if !a.Schema.Equals(b.Schema) {
		return false
	}

	// Maps
	if !equalHeaderMap(a.Headers, b.Headers) {
		return false
	}
	if !equalMediaTypeMap(a.Content, b.Content) {
		return false
	}
	if !equalLinkMap(a.Links, b.Links) {
		return false
	}
	if !equalMapStringAny(a.Examples, b.Examples) {
		return false
	}

	// OAS 3.2+
	if a.Summary != b.Summary {
		return false
	}

	// Extensions
	if !equalMapStringAny(a.Extra, b.Extra) {
		return false
	}

	return true
}

// equalResponseMap compares two map[string]*Response maps for equality.
// Nil and empty maps are considered equal.
func equalResponseMap(a, b map[string]*Response) bool {
	return maps.EqualFunc(a, b, equalResponse)
}

// =============================================================================
// Callback type helpers
// =============================================================================

// equalCallback compares two *Callback for equality.
// Callback is a named type for map[string]*PathItem.
func equalCallback(a, b *Callback) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return equalPathItemMap(map[string]*PathItem(*a), map[string]*PathItem(*b))
}

// equalCallbackMap compares two map[string]*Callback maps for equality.
// Nil and empty maps are considered equal.
func equalCallbackMap(a, b map[string]*Callback) bool {
	return maps.EqualFunc(a, b, equalCallback)
}

// equalReference compares two *Reference for equality.
func equalReference(a, b *Reference) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Ref == b.Ref &&
		a.Summary == b.Summary &&
		a.Description == b.Description &&
		equalMapStringAny(a.Extra, b.Extra)
}

// equalReferenceMap compares two map[string]*Reference maps for equality.
// Nil and empty maps are considered equal.
func equalReferenceMap(a, b map[string]*Reference) bool {
	return maps.EqualFunc(a, b, equalReference)
}

// =============================================================================
// Link type helpers
// =============================================================================

// equalLink compares two *Link for equality.
func equalLink(a, b *Link) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}

	// String fields
	if a.Ref != b.Ref {
		return false
	}
	if a.OperationRef != b.OperationRef {
		return false
	}
	if a.OperationID != b.OperationID {
		return false
	}
	if a.Description != b.Description {
		return false
	}

	// Any field
	if !equalJSONValue(a.RequestBody, b.RequestBody) {
		return false
	}

	// Struct pointer
	if !equalServer(a.Server, b.Server) {
		return false
	}

	// Maps
	if !equalMapStringAny(a.Parameters, b.Parameters) {
		return false
	}

	// Extensions
	if !equalMapStringAny(a.Extra, b.Extra) {
		return false
	}

	return true
}

// equalLinkMap compares two map[string]*Link maps for equality.
// Nil and empty maps are considered equal.
func equalLinkMap(a, b map[string]*Link) bool {
	return maps.EqualFunc(a, b, equalLink)
}

// =============================================================================
// MediaType type helpers
// =============================================================================

// equalMediaType compares two *MediaType for equality.
func equalMediaType(a, b *MediaType) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}

	// Struct pointer
	if !a.Schema.Equals(b.Schema) {
		return false
	}

	// Any field
	if !equalJSONValue(a.Example, b.Example) {
		return false
	}

	// Maps
	if !equalExampleMap(a.Examples, b.Examples) {
		return false
	}
	if !equalEncodingMap(a.Encoding, b.Encoding) {
		return false
	}

	// OAS 3.2+ sequential media type fields
	if !a.ItemSchema.Equals(b.ItemSchema) {
		return false
	}
	if !equalEncoding(a.ItemEncoding, b.ItemEncoding) {
		return false
	}
	if !equalEncodingSlice(a.PrefixEncoding, b.PrefixEncoding) {
		return false
	}

	// Extensions
	if !equalMapStringAny(a.Extra, b.Extra) {
		return false
	}

	return true
}

// equalMediaTypeMap compares two map[string]*MediaType maps for equality.
// Nil and empty maps are considered equal.
func equalMediaTypeMap(a, b map[string]*MediaType) bool {
	return maps.EqualFunc(a, b, equalMediaType)
}

// =============================================================================
// Example type helpers
// =============================================================================

// equalExample compares two *Example for equality.
func equalExample(a, b *Example) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}

	// String fields
	if a.Ref != b.Ref {
		return false
	}
	if a.Summary != b.Summary {
		return false
	}
	if a.Description != b.Description {
		return false
	}
	if a.ExternalValue != b.ExternalValue {
		return false
	}

	// Any field
	if !equalJSONValue(a.Value, b.Value) {
		return false
	}

	// OAS 3.2+
	if a.SerializedValue != b.SerializedValue {
		return false
	}
	if !equalJSONValue(a.DataValue, b.DataValue) {
		return false
	}

	// Extensions
	if !equalMapStringAny(a.Extra, b.Extra) {
		return false
	}

	return true
}

// equalExampleMap compares two map[string]*Example maps for equality.
// Nil and empty maps are considered equal.
func equalExampleMap(a, b map[string]*Example) bool {
	return maps.EqualFunc(a, b, equalExample)
}

// =============================================================================
// Encoding type helpers
// =============================================================================

// equalEncoding compares two *Encoding for equality.
func equalEncoding(a, b *Encoding) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}

	// Boolean fields (cheapest)
	if a.AllowReserved != b.AllowReserved || a.HasAllowReserved() != b.HasAllowReserved() {
		return false
	}

	// String fields
	if a.ContentType != b.ContentType {
		return false
	}
	if a.Style != b.Style {
		return false
	}

	// Pointer fields
	if !equalutil.EqualPtr(a.Explode, b.Explode) {
		return false
	}

	// Maps
	if !equalHeaderMap(a.Headers, b.Headers) {
		return false
	}

	// OAS 3.2+ nested encodings. Recursive, and deliberately without the
	// visited-pair guard [Schema.equalsWithVisited] carries: a Schema graph can
	// cycle for a real document, because $ref resolution makes schemas share
	// pointers, while an Encoding is only ever reached by decoding a fresh value
	// per level. A cyclic Encoding is therefore unreachable by parsing and can only
	// be hand-assembled; guarding it would cost an allocation on every media type
	// comparison to defend against input the parser cannot produce.
	if !equalEncodingMap(a.Encoding, b.Encoding) {
		return false
	}
	if !equalEncoding(a.ItemEncoding, b.ItemEncoding) {
		return false
	}
	if !equalEncodingSlice(a.PrefixEncoding, b.PrefixEncoding) {
		return false
	}

	// Extensions
	if !equalMapStringAny(a.Extra, b.Extra) {
		return false
	}

	return true
}

// equalEncodingMap compares two map[string]*Encoding maps for equality.
// Nil and empty maps are considered equal.
func equalEncodingMap(a, b map[string]*Encoding) bool {
	return maps.EqualFunc(a, b, equalEncoding)
}

// equalEncodingSlice compares two []*Encoding slices for equality.
// Order-sensitive, because prefixEncoding is positional. Nil and empty slices
// are considered equal.
func equalEncodingSlice(a, b []*Encoding) bool {
	return slices.EqualFunc(a, b, equalEncoding)
}
