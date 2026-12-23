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

// lacksRequiredResponses reports whether a conversion can turn a valid
// operation into one the target refuses: `responses` is required in OAS 2.0 and
// 3.0 and optional from 3.1. A source of a version that requires it is invalid
// as written, so its operations are left as they are.
// https://spec.openapis.org/oas/v3.0.4.html#operation-responses
func lacksRequiredResponses(source, target parser.OASVersion) bool {
	return source >= parser.OASVersion310 && target < parser.OASVersion310
}

// addMissingResponse writes a default response into op, an operation of the
// output, when it documents no response, and reports it at path. An operation
// with no Responses Object and one whose object holds no response are both
// refused by the target.
func (c *Converter) addMissingResponse(op *parser.Operation, result *ConversionResult, path string) {
	problem := "Operation has no responses object"
	switch {
	case op.Responses == nil:
		op.Responses = &parser.Responses{}
	case op.Responses.IsEmpty():
		problem = "Operation has a responses object with no response in it"
	default:
		return
	}
	op.Responses.Default = &parser.Response{Description: undocumentedResponse}
	c.addIssueWithContext(result, path,
		fmt.Sprintf("%s, and OAS %s requires at least one response; a default response is added", problem, result.TargetVersion),
		fmt.Sprintf("The added response is described as %q. Document the operation's responses in the source to replace it", undocumentedResponse))
}

// addMissingResponses calls addMissingResponse for every operation of doc, the
// output of a conversion between OAS 3.x versions, wherever it is written.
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
		c.addMissingResponse(op, result, at.String())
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
