// missing_responses.go gives an operation the response OAS 2.0 and 3.0 require
// it to document, where a source of OAS 3.1 or later documents none.

package converter

import (
	"fmt"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/httputil"
	"github.com/erraggy/oastools/parser"
)

// undocumentedResponse is the description of the default response written for an
// operation that documents none.
const undocumentedResponse = "No response is documented"

// lacksRequiredResponses reports whether a conversion goes from a version where
// an operation need not document a response to one where it must: `responses` is
// required in OAS 2.0 and 3.0 and optional from 3.1. Between two versions that
// both require it, an operation without a response breaks the same rule in the
// output as in the source, so it gains none.
// https://spec.openapis.org/oas/v3.0.4.html#operation-responses
func lacksRequiredResponses(source, target parser.OASVersion) bool {
	return source >= parser.OASVersion310 && target < parser.OASVersion310
}

// missingResponse returns the start of the warning for op, an operation of the
// output with no response, or "" if op has one. A Responses Object with no
// response in it is invalid in every version, but like a missing one it
// documents nothing, so both count. A document built in Go may hold a response
// in Extra, where no parse puts one; every key of Extra is written, so a key
// there that is no extension is a response the operation has.
func missingResponse(op *parser.Operation) string {
	switch {
	case op.Responses == nil:
		return "Operation has no responses object"
	case op.Responses.IsEmpty():
		for key := range op.Responses.Extra {
			if !httputil.IsExtensionKey(key) {
				return ""
			}
		}
		return "Operation has a responses object with no response in it"
	}
	return ""
}

// addMissingResponse writes a default response into op, an operation of the
// output that documents none, and reports it at path. problem is what
// missingResponse returned for op.
func (c *Converter) addMissingResponse(op *parser.Operation, problem string, result *ConversionResult, path docpath.Route) {
	if op.Responses == nil {
		op.Responses = &parser.Responses{}
	}
	op.Responses.Default = &parser.Response{Description: undocumentedResponse}

	context := fmt.Sprintf("The added response is described as %q. A default response covers every status code, where the source documents none.", undocumentedResponse)
	if result.TargetOASVersion == parser.OASVersion20 {
		context += " It has no schema, which in OAS 2.0 says that no content is returned, where the source does not say."
	}
	c.addIssueWithContext(result, path,
		fmt.Sprintf("%s, and OAS %s requires at least one response; a default response is added", problem, result.TargetVersion),
		context+" Document the operation's responses in the source to replace it")
}

// addMissingResponses gives a response to every operation of doc that documents
// none, wherever it is written. doc is the output of a conversion between OAS
// 3.x versions. A path is written out only for an issue, since most operations
// document a response.
func (c *Converter) addMissingResponses(doc *parser.OAS3Document, result *ConversionResult) {
	at := &docpath.Path{}
	at.Grow(schemaPositionDepth)

	c.addMissingPathItemResponses("paths", doc.Paths, at, result)
	c.addMissingPathItemResponses("webhooks", doc.Webhooks, at, result)
	if doc.Components != nil {
		at.Field("components")
		c.addMissingPathItemResponses("pathItems", doc.Components.PathItems, at, result)
		c.addMissingCallbackResponses(doc.Components.Callbacks, at, result)
		at.Pop()
	}
}

// addMissingPathItemResponses visits the path items under field of the object
// at locates.
func (c *Converter) addMissingPathItemResponses(field string, items map[string]*parser.PathItem, at *docpath.Path, result *ConversionResult) {
	for name, item := range items {
		at.Child(field, name)
		c.addMissingResponsesIn(item, at, result)
		at.Pop()
	}
}

// addMissingCallbackResponses visits the path items of the callbacks held by the
// object at locates. A key of a Callback Object that begins with x- is an
// extension, whose content is no operation.
func (c *Converter) addMissingCallbackResponses(callbacks map[string]*parser.Callback, at *docpath.Path, result *ConversionResult) {
	for name, callback := range callbacks {
		if callback == nil {
			continue
		}
		at.Child("callbacks", name)
		for expression, item := range *callback {
			if httputil.IsExtensionKey(expression) {
				continue
			}
			at.Key(expression)
			c.addMissingResponsesIn(item, at, result)
			at.Pop()
		}
		at.Pop()
	}
}

// addMissingResponsesIn visits the operations of the path item at locates, and
// those of their callbacks.
func (c *Converter) addMissingResponsesIn(item *parser.PathItem, at *docpath.Path, result *ConversionResult) {
	if item == nil {
		return
	}
	visit := func(op *parser.Operation) {
		if problem := missingResponse(op); problem != "" {
			c.addMissingResponse(op, problem, result, at.RouteUnder(docpath.Route{}))
		}
		c.addMissingCallbackResponses(op.Callbacks, at, result)
	}
	for _, entry := range oas32PathItemOperations {
		if op := entry.get(item); op != nil {
			at.Field(entry.method)
			visit(op)
			at.Pop()
		}
	}
	for method, op := range item.AdditionalOperations {
		if op != nil {
			at.Child("additionalOperations", method)
			visit(op)
			at.Pop()
		}
	}
}
