package validator

import (
	"fmt"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/httputil"
	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/internal/runtimeexpr"
	"github.com/erraggy/oastools/internal/stringutil"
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
func (v *Validator) validateLinkExpressions(links map[string]*parser.Link, path docpath.Route, scope exprScope, result *ValidationResult) {
	for name, link := range links {
		v.validateLinkObjectExpressions(link, path.Child("links", name), scope, result)
	}
}

// validateLinkObjectExpressions checks one Link Object. components.links reaches
// it without the `.links.` segment validateLinkExpressions adds, so the caller
// gives the whole path.
//
// A Link holding `$ref` is a Reference Object, whose other properties SHALL be
// ignored, so what sits beside the reference is not read. The link it names is
// read where it is declared, and again here for the one thing that depends on
// who uses it: the request parameters its expressions name.
func (v *Validator) validateLinkObjectExpressions(link *parser.Link, path docpath.Route, scope exprScope, result *ValidationResult) {
	if link == nil {
		return
	}
	if link.Ref != "" {
		if target := v.linkTarget(link); target != nil {
			v.checkLinkDeclarations(target, path.Field("$ref"), scope, result)
		}
		return
	}
	for param, value := range link.Parameters {
		v.checkRuntimeExpression(value, path.Child("parameters", param), scope, result)
	}
	v.checkRuntimeExpression(link.RequestBody, path.Field("requestBody"), scope, result)
}

// checkLinkDeclarations checks only the request parameters a link's expressions
// name, for a link reached through a reference. Its grammar was checked where it
// is declared.
func (v *Validator) checkLinkDeclarations(link *parser.Link, path docpath.Route, scope exprScope, result *ValidationResult) {
	if scope.op == nil {
		return
	}
	for _, value := range link.Parameters {
		v.checkDeclarations(value, path, scope, result)
	}
	v.checkDeclarations(link.RequestBody, path, scope, result)
}

// validateCallbackRefExpressions checks the keys of each callback an operation
// reaches by `$ref`, for the request parameters they name.
func (v *Validator) validateCallbackRefExpressions(refs map[string]*parser.Reference, path docpath.Route, scope exprScope, result *ValidationResult) {
	for name, ref := range refs {
		callback := v.callbackTarget(ref)
		if callback == nil {
			continue
		}
		for key := range *callback {
			if httputil.IsExtensionKey(key) {
				continue
			}
			v.checkDeclarations(key, path.Child("callbacks", name).Field("$ref"), scope, result)
		}
	}
}

// validateResponseRefExpressions checks the links of a response an operation
// reaches by `$ref`, for the request parameters they name.
func (v *Validator) validateResponseRefExpressions(resp *parser.Response, path docpath.Route, scope exprScope, result *ValidationResult) {
	if scope.op == nil {
		return
	}
	target := v.responseTarget(resp)
	if target == nil {
		return
	}
	for _, link := range target.Links {
		if linked := v.linkTarget(link); linked != nil {
			v.checkLinkDeclarations(linked, path.Field("$ref"), scope, result)
		}
	}
}

// checkRuntimeExpression reports a string value that claims to be a runtime
// expression and is malformed, or that names a request parameter its operation
// does not declare. Only a string can be an expression: any other value is a
// literal.
func (v *Validator) checkRuntimeExpression(value any, path docpath.Route, scope exprScope, result *ValidationResult) {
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
	v.reportUndeclared(found, s, path, scope, result)
}

// checkDeclarations is checkRuntimeExpression without the grammar: a value that
// does not parse yields nothing here, because whoever declared it reports that.
func (v *Validator) checkDeclarations(value any, path docpath.Route, scope exprScope, result *ValidationResult) {
	s, ok := value.(string)
	if !ok {
		return
	}
	if found, err := runtimeexpr.Scan(s); err == nil {
		v.reportUndeclared(found, s, path, scope, result)
	}
}

// reportUndeclared reports each request expression in found that names a
// parameter the scope's operation does not declare. A scope with no operation
// reports nothing.
func (v *Validator) reportUndeclared(found []runtimeexpr.Expression, value string, path docpath.Route, scope exprScope, result *ValidationResult) {
	if scope.op == nil {
		return
	}
	for _, expr := range found {
		if !expr.Request || !v.undeclaredRequestParam(expr, scope) {
			continue
		}
		v.addError(result, path,
			fmt.Sprintf("Runtime expression names the %s parameter %q, which the operation does not declare (request parameters MUST be declared in the parameters of the parent operation)", expr.Source, stringutil.Quoted(expr.Name)),
			withSpecRef(v.specRef("#runtime-expressions")),
			withValue(value),
		)
	}
}

// maxComponentRefHops bounds how many references are followed to reach a
// component, so a chain of that many resolves and a longer one, or a cycle, does
// not.
const maxComponentRefHops = 8

// linkTarget follows a Link's `$ref` chain to the link it names under
// components. It is nil for a reference that leads anywhere else or nowhere.
func (v *Validator) linkTarget(link *parser.Link) *parser.Link {
	if v.components == nil {
		return nil
	}
	for range maxComponentRefHops {
		if link == nil || link.Ref == "" {
			return link
		}
		link = lookupComponent(v.components.Links, link.Ref, pathutil.RefPrefixLinks)
	}
	if link != nil && link.Ref == "" {
		return link
	}
	return nil
}

// responseTarget follows a Response's `$ref` chain, as linkTarget does.
func (v *Validator) responseTarget(resp *parser.Response) *parser.Response {
	if resp == nil || v.components == nil {
		return nil
	}
	for range maxComponentRefHops {
		resp = lookupComponent(v.components.Responses, resp.Ref, pathutil.RefPrefixResponses3)
		if resp == nil || resp.Ref == "" {
			return resp
		}
	}
	return nil
}

// callbackTarget finds the callback a Reference Object names under components,
// following a components entry that is itself a reference to another.
func (v *Validator) callbackTarget(ref *parser.Reference) *parser.Callback {
	if ref == nil || v.components == nil {
		return nil
	}
	for range maxComponentRefHops {
		if callback := lookupComponent(v.components.Callbacks, ref.Ref, pathutil.RefPrefixCallbacks); callback != nil {
			return callback
		}
		ref = lookupComponent(v.components.CallbackRefs, ref.Ref, pathutil.RefPrefixCallbacks)
		if ref == nil {
			return nil
		}
	}
	return nil
}

// lookupComponent finds the component a local reference names: the name as
// written first, percent-decoded second, as every reader of a reference does.
func lookupComponent[T any](section map[string]*T, ref, prefix string) *T {
	name, ok := pathutil.CutRefPrefix(ref, prefix)
	if !ok {
		return nil
	}
	if target, found := section[name]; found {
		return target
	}
	return section[pathutil.DecodeRefToken(name)]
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
			resolved, ok := v.resolveParameter(param)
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
