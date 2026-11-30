package validator

import (
	"fmt"

	"github.com/erraggy/oastools/internal/httputil"
	"github.com/erraggy/oastools/internal/runtimeexpr"
	"github.com/erraggy/oastools/parser"
)

// exprScope is the operation whose request `$request` refers to in a runtime
// expression: the one holding the callback, or the one whose response holds the
// link. The zero value means no operation, which is the case for a link or a
// callback under `components`: nothing says which request it reads, so nothing
// can be called undeclared.
type exprScope struct {
	item *parser.PathItem
	op   *parser.Operation
}

// validateLinkExpressions checks the runtime expressions of a named Link map: the
// values of each link's `parameters` and its `requestBody`. A value is held to
// the grammar only when it claims to be an expression, so a constant passes.
func (v *Validator) validateLinkExpressions(links map[string]*parser.Link, path string, scope exprScope, result *ValidationResult) {
	for name, link := range links {
		v.validateLinkObjectExpressions(link, path+".links."+name, scope, result)
	}
}

// validateLinkObjectExpressions checks one Link Object. components.links reaches
// it without the `.links.` segment validateLinkExpressions adds, so the caller
// gives the whole path.
//
// A Link holding `$ref` is a Reference Object, whose other properties SHALL be
// ignored, so what sits beside the reference is not read. A reference the parser
// resolved has no `$ref` left and is read like any other link.
func (v *Validator) validateLinkObjectExpressions(link *parser.Link, path string, scope exprScope, result *ValidationResult) {
	if link == nil || link.Ref != "" {
		return
	}
	for param, value := range link.Parameters {
		v.checkRuntimeExpression(value, path+".parameters."+param, scope, result)
	}
	v.checkRuntimeExpression(link.RequestBody, path+".requestBody", scope, result)
}

// checkRuntimeExpression reports a string value that claims to be a runtime
// expression and is malformed, or that names a request parameter its operation
// does not declare. Only a string can be an expression: any other value is a
// literal.
func (v *Validator) checkRuntimeExpression(value any, path string, scope exprScope, result *ValidationResult) {
	s, ok := value.(string)
	if !ok {
		return
	}
	found, err := runtimeexpr.Scan(s)
	if err != nil {
		v.addError(result, path,
			fmt.Sprintf("Invalid runtime expression: %v", err),
			withSpecRef(v.specRef("#runtime-expressions")),
			withValue(s),
		)
		return
	}
	for _, expr := range found {
		if !expr.Request || scope.op == nil || !v.undeclaredRequestParam(expr, scope) {
			continue
		}
		v.addError(result, path,
			fmt.Sprintf("Runtime expression names the %s parameter %q, which the operation does not declare (request parameters MUST be declared in the parameters of the parent operation)", expr.Source, expr.Name),
			withSpecRef(v.specRef("#runtime-expressions")),
			withValue(s),
		)
	}
}

// undeclaredRequestParam reports whether a `$request.header|query|path.<name>`
// expression names a parameter that neither the operation nor its path item
// declares. It answers false whenever the answer is not known: a parameter whose
// `$ref` cannot be followed might declare the name.
//
// A header token is compared as HTTP compares it, and a query or path name
// exactly. Accept, Content-Type and Authorization cannot be declared, since the
// specification says such a header parameter SHALL be ignored, and its own
// example reads `$request.header.accept`, so they are never reported. An OAS 3.2
// `in: querystring` parameter carries the whole query string, so it can supply
// any query name.
func (v *Validator) undeclaredRequestParam(expr runtimeexpr.Expression, scope exprScope) bool {
	var location string
	switch expr.Source {
	case runtimeexpr.SourceHeader:
		if httputil.IsIgnoredHeaderParam(expr.Name) {
			return false
		}
		location = parser.ParamInHeader
	case runtimeexpr.SourceQuery:
		location = parser.ParamInQuery
	case runtimeexpr.SourcePath:
		location = parser.ParamInPath
	default:
		return false
	}

	complete := true
	lists := [2][]*parser.Parameter{scope.op.Parameters, nil}
	if scope.item != nil {
		lists[1] = scope.item.Parameters
	}
	for _, list := range lists {
		for _, param := range list {
			if param == nil {
				continue
			}
			resolved, ok := v.paramResolver.Resolve(param)
			if !ok {
				complete = false
				continue
			}
			switch {
			case resolved.In == location && sameParamName(location, resolved.Name, expr.Name):
				return false
			case location == parser.ParamInQuery && resolved.In == parser.ParamInQueryString:
				return false
			}
		}
	}
	return complete
}

// sameParamName compares a declared name with the one an expression gives.
func sameParamName(location, declared, named string) bool {
	if location == parser.ParamInHeader {
		return httputil.EqualHeaderName(declared, named)
	}
	return declared == named
}
