package converter

import (
	"fmt"
	"slices"
	"strings"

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
	report := func(path string) {
		c.addIssueWithContext(result, path,
			"cookie parameter has 'explode: false', which is invalid from OAS 3.2.1",
			fmt.Sprintf("The parameter is preserved in the output, which is no longer a valid OAS %s document; "+
				"remove 'explode: false' (the default for a cookie parameter is true) or keep the target below 3.2.1", result.TargetVersion))
	}

	// The walks below range over maps, so the same document would report these
	// issues in a different order on each run. Sort what this pass appended, as
	// the OAS 3.2 detector does.
	first := len(result.Issues)
	defer func() {
		slices.SortStableFunc(result.Issues[first:], func(a, b ConversionIssue) int {
			if n := strings.Compare(a.Path, b.Path); n != 0 {
				return n
			}
			return strings.Compare(a.Message, b.Message)
		})
	}()

	for pattern, item := range doc.Paths {
		detectOAS321PathItem(item, "paths."+pattern, report)
	}
	for name, item := range doc.Webhooks {
		detectOAS321PathItem(item, "webhooks."+name, report)
	}
	if doc.Components == nil {
		return
	}
	for name, param := range doc.Components.Parameters {
		detectOAS321Parameter(param, "components.parameters."+name, report)
	}
	for name, item := range doc.Components.PathItems {
		detectOAS321PathItem(item, "components.pathItems."+name, report)
	}
	for name, callback := range doc.Components.Callbacks {
		detectOAS321Callback(callback, "components.callbacks."+name, report)
	}
}

func detectOAS321PathItem(item *parser.PathItem, path string, report func(string)) {
	if item == nil {
		return
	}
	for i, param := range item.Parameters {
		detectOAS321Parameter(param, fmt.Sprintf("%s.parameters[%d]", path, i), report)
	}
	for _, entry := range oas32PathItemOperations {
		detectOAS321Operation(entry.get(item), path+"."+entry.method, report)
	}
	for method, op := range item.AdditionalOperations {
		detectOAS321Operation(op, path+".additionalOperations."+method, report)
	}
}

func detectOAS321Operation(op *parser.Operation, path string, report func(string)) {
	if op == nil {
		return
	}
	for i, param := range op.Parameters {
		detectOAS321Parameter(param, fmt.Sprintf("%s.parameters[%d]", path, i), report)
	}
	for name, callback := range op.Callbacks {
		detectOAS321Callback(callback, path+".callbacks."+name, report)
	}
}

func detectOAS321Callback(callback *parser.Callback, path string, report func(string)) {
	if callback == nil {
		return
	}
	for expression, item := range *callback {
		detectOAS321PathItem(item, path+"."+expression, report)
	}
}

// detectOAS321Parameter applies the cookie rule to one parameter. A parameter
// described with `content` has no style to explode, and an unset `explode` is the
// default of true, so only an explicit false is reported. The same conditions as
// validator.validateCookieExplode.
func detectOAS321Parameter(param *parser.Parameter, path string, report func(string)) {
	if param == nil || param.Ref != "" || param.In != parser.ParamInCookie {
		return
	}
	if param.Explode == nil || *param.Explode || len(param.Content) > 0 {
		return
	}
	if param.Style != "" && param.Style != paramutil.StyleForm && param.Style != paramutil.StyleCookie {
		return
	}
	report(path)
}
