package converter

import (
	"fmt"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/paramutil"
	"github.com/erraggy/oastools/parser"
)

// detectOAS321Constraints reports the parameters a conversion to 3.2.1 or later
// leaves invalid. 3.2.1 made `explode: false` invalid on a cookie parameter
// (both `style: form` and `style: cookie`), because the Cookie header forbids the
// unencoded commas a non-exploded array or object produces. Every earlier version
// accepts the combination, so a document that was valid at its own version is
// invalid at the target.
//
// Reporting rather than rewriting is this package's convention, and the only
// rewrite available here would change what the parameter serializes to.
// https://spec.openapis.org/oas/v3.2.1.html#fixed-fields-for-use-with-schema
func (c *Converter) detectOAS321Constraints(doc *parser.OAS3Document, result *ConversionResult) {
	report := func(at *docpath.Path) {
		c.addIssueWithContext(result, at.RouteUnder(docpath.Route{}),
			"cookie parameter has 'explode: false', which is invalid from OAS 3.2.1",
			fmt.Sprintf("The parameter is preserved in the output, which is no longer a valid OAS %s document; "+
				"remove 'explode: false' (the default for a cookie parameter is true) or keep the target below 3.2.1", result.TargetVersion))
	}

	at := &docpath.Path{}
	at.Grow(schemaPositionDepth)
	for pattern, item := range doc.Paths {
		at.Child("paths", pattern)
		detectOAS321PathItem(item, at, report)
		at.Pop()
	}
	for name, item := range doc.Webhooks {
		at.Child("webhooks", name)
		detectOAS321PathItem(item, at, report)
		at.Pop()
	}
	if doc.Components == nil {
		return
	}
	at.Field("components")
	for name, param := range doc.Components.Parameters {
		at.Child("parameters", name)
		detectOAS321Parameter(param, at, report)
		at.Pop()
	}
	for name, item := range doc.Components.PathItems {
		at.Child("pathItems", name)
		detectOAS321PathItem(item, at, report)
		at.Pop()
	}
	for name, callback := range doc.Components.Callbacks {
		at.Child("callbacks", name)
		detectOAS321Callback(callback, at, report)
		at.Pop()
	}
}

// detectOAS321PathItem walks the path item at locates.
func detectOAS321PathItem(item *parser.PathItem, at *docpath.Path, report func(*docpath.Path)) {
	if item == nil {
		return
	}
	for i, param := range item.Parameters {
		at.At("parameters", i)
		detectOAS321Parameter(param, at, report)
		at.Pop()
	}
	for _, entry := range oas32PathItemOperations {
		if op := entry.get(item); op != nil {
			at.Field(entry.method)
			detectOAS321Operation(op, at, report)
			at.Pop()
		}
	}
	for method, op := range item.AdditionalOperations {
		at.Child("additionalOperations", method)
		detectOAS321Operation(op, at, report)
		at.Pop()
	}
}

func detectOAS321Operation(op *parser.Operation, at *docpath.Path, report func(*docpath.Path)) {
	if op == nil {
		return
	}
	for i, param := range op.Parameters {
		at.At("parameters", i)
		detectOAS321Parameter(param, at, report)
		at.Pop()
	}
	for name, callback := range op.Callbacks {
		at.Child("callbacks", name)
		detectOAS321Callback(callback, at, report)
		at.Pop()
	}
}

func detectOAS321Callback(callback *parser.Callback, at *docpath.Path, report func(*docpath.Path)) {
	if callback == nil {
		return
	}
	for expression, item := range *callback {
		at.Key(expression)
		detectOAS321PathItem(item, at, report)
		at.Pop()
	}
}

// detectOAS321Parameter applies the cookie rule to one parameter. A parameter
// described with `content` has no style to explode, and an unset `explode` is the
// default of true, so only an explicit false is reported. The same conditions as
// validator.validateCookieExplode.
func detectOAS321Parameter(param *parser.Parameter, at *docpath.Path, report func(*docpath.Path)) {
	if param == nil || param.Ref != "" || param.In != parser.ParamInCookie {
		return
	}
	if param.Explode == nil || *param.Explode || len(param.Content) > 0 {
		return
	}
	if param.Style != "" && param.Style != paramutil.StyleForm && param.Style != paramutil.StyleCookie {
		return
	}
	report(at)
}
