// schema_traversal.go reaches the Schema Objects the rest of the validator does
// not.
//
// [Validator.validateSchema] was called from two places: the Request Body media
// type loop and `components.schemas`. Every schema in a response, a parameter or
// a header was therefore never validated at all — by any of the rules
// validateSchema runs, not only the OAS 3.2 ones that exposed it. Issue #423 has
// the four-position reproduction.
//
// Sections are walked in map order, since [ValidationResult] is sorted at the end.
// A walk that visits an object once goes through its maps in key order, so that an
// object found in two places is always reported at the same one.

package validator

import (
	"strconv"

	"github.com/erraggy/oastools/internal/httputil"
	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/parser"
)

// validateOAS3OperationSchemas validates the schemas an operation carries that
// [Validator.validateOAS3RequestBody] does not already reach.
func (v *Validator) validateOAS3OperationSchemas(op *parser.Operation, item *parser.PathItem, path string, result *ValidationResult) {
	// The visited set exists only for the callback traversal, and most operations
	// carry no callbacks. Allocating it unconditionally cost one map per operation
	// in the document; nil is never written, because validatePathItemSchemas is
	// reachable only through a callback.
	var visited map[*parser.PathItem]bool
	if op != nil && len(op.Callbacks) > 0 {
		visited = make(map[*parser.PathItem]bool)
	}
	v.validateOperationSchemasAtDepth(op, item, path, result, visited, 0)
}

// validateOperationSchemasAtDepth carries the callback traversal's cycle state,
// which only that traversal needs.
func (v *Validator) validateOperationSchemasAtDepth(op *parser.Operation, item *parser.PathItem, path string, result *ValidationResult, visited map[*parser.PathItem]bool, depth int) {
	if op == nil {
		return
	}
	scope := exprScope{item: item, op: op}
	v.validateCallbackMapSchemas(op.Callbacks, path, scope, result, visited, depth)
	v.validateCallbackRefExpressions(op.CallbackRefs, path, scope, result)
	v.validateParameterListSchemas(op.Parameters, path, result)
	v.validateSecurityRequirements(op.Security, path, result)
	v.validateResponsesNotEmpty(op.Responses, path, result)

	if op.Responses == nil {
		return
	}
	if op.Responses.Default != nil {
		v.validateResponseSchemas(op.Responses.Default, path+".responses.default", scope, result)
	}
	for code, resp := range op.Responses.Codes {
		v.validateResponseSchemas(resp, path+".responses."+code, scope, result)
	}
}

// pathItemOperations pairs each of a Path Item's operation fields with its method
// name.
//
// Listed rather than taken from [parser.GetOperations], which needs a version to
// decide which methods exist: a schema is a schema whatever version admits the
// operation holding it. A package-level slice rather than a map built per path
// item, so it allocates nothing and iterates in a stable order.
var pathItemOperations = []struct {
	method string
	get    func(*parser.PathItem) *parser.Operation
}{
	{httputil.MethodGet, func(p *parser.PathItem) *parser.Operation { return p.Get }},
	{httputil.MethodPut, func(p *parser.PathItem) *parser.Operation { return p.Put }},
	{httputil.MethodPost, func(p *parser.PathItem) *parser.Operation { return p.Post }},
	{httputil.MethodDelete, func(p *parser.PathItem) *parser.Operation { return p.Delete }},
	{httputil.MethodOptions, func(p *parser.PathItem) *parser.Operation { return p.Options }},
	{httputil.MethodHead, func(p *parser.PathItem) *parser.Operation { return p.Head }},
	{httputil.MethodPatch, func(p *parser.PathItem) *parser.Operation { return p.Patch }},
	{httputil.MethodTrace, func(p *parser.PathItem) *parser.Operation { return p.Trace }},
	{httputil.MethodQuery, func(p *parser.PathItem) *parser.Operation { return p.Query }},
}

// maxCallbackNestingDepth bounds the recursive Callback traversal. A callback
// holds path items whose operations hold callbacks, so the graph can close a
// loop. Same reasoning as [maxPathItemNestingDepth]: a parsed document cannot
// build one, but ValidateParsed takes the caller's.
const maxCallbackNestingDepth = 100

// validateCallbackMapSchemas validates the schemas held by a named callback map.
func (v *Validator) validateCallbackMapSchemas(callbacks map[string]*parser.Callback, path string, scope exprScope, result *ValidationResult, visited map[*parser.PathItem]bool, depth int) {
	// Sorted, so that a path item two callbacks share is always reported at the
	// same one.
	for _, name := range maputil.SortedKeys(callbacks) {
		cb := callbacks[name]
		if cb == nil {
			continue
		}
		for _, expr := range maputil.SortedKeys(*cb) {
			item := (*cb)[expr]
			if httputil.IsExtensionKey(expr) {
				continue
			}
			v.checkRuntimeExpression(expr, path+".callbacks."+name+"."+expr, scope, result)
			v.validatePathItemSchemas(item, path+".callbacks."+name+"."+expr, result, visited, depth)
		}
	}
}

// validatePathItemSchemas validates the schemas a Path Item and its operations
// carry. Used for the path items inside callbacks; the ones under `paths`,
// `webhooks` and `components.pathItems` are reached by the walks that already
// visit them.
func (v *Validator) validatePathItemSchemas(item *parser.PathItem, path string, result *ValidationResult, visited map[*parser.PathItem]bool, depth int) {
	if item == nil || depth > maxCallbackNestingDepth {
		return
	}
	// The depth bound alone does not contain a cycle: a path item whose operations
	// each lead back to it branches, so the walk is exponential in depth long
	// before the bound is reached — two such operations ran for minutes without
	// returning. Visiting each path item once, and once more if the first visit was
	// in an ignored place and this one is not, is what makes it terminate; the
	// bound stays as a fail-safe. The rules that speak in an ignored place report
	// what they find at both visits, where validateSchemaWithVisited keeps them out
	// of the second. Only a document built in Go can hold one path item twice.
	if counted, seen := visited[item]; counted || (seen && v.ignored) {
		return
	}
	visited[item] = !v.ignored

	v.validateParameterListSchemas(item.Parameters, path, result)

	beforeOAS32 := oas32FieldGateApplies(v.oasVersion)
	for _, entry := range pathItemOperations {
		outer := v.enterIgnored(beforeOAS32 && entry.method == httputil.MethodQuery)
		v.validateCallbackOperationSchemas(entry.get(item), item, entry.method, path+"."+entry.method, result, visited, depth+1)
		v.leaveIgnored(outer)
	}
	if len(item.AdditionalOperations) == 0 {
		return
	}
	defer v.leaveIgnored(v.enterIgnored(beforeOAS32))
	for _, method := range maputil.SortedKeys(item.AdditionalOperations) {
		v.validateCallbackOperationSchemas(item.AdditionalOperations[method], item, method, path+".additionalOperations."+method, result, visited, depth+1)
	}
}

// validateCallbackOperationSchemas validates every schema an operation inside a
// callback carries, the request body's included. What is ignored in that body is
// read by no rule for a schema or a header, where in the body of an operation under
// `paths` the older rules read it.
func (v *Validator) validateCallbackOperationSchemas(op *parser.Operation, item *parser.PathItem, method, path string, result *ValidationResult, visited map[*parser.PathItem]bool, depth int) {
	if op == nil {
		return
	}
	if body := op.RequestBody; body != nil && !v.isReference(body.Ref, path+".requestBody") {
		outer := v.enterIgnored(v.ignoresRequestBody(method))
		v.withIgnoredSkipped(func() { v.validateContentSchemas(body.Content, path+".requestBody", true, result) })
		v.leaveIgnored(outer)
	}
	v.validateOperationSchemasAtDepth(op, item, path, result, visited, depth)
}

// validateResponseSchemas validates a Response Object's content and header
// schemas, and the rules about the response itself.
func (v *Validator) validateResponseSchemas(resp *parser.Response, path string, scope exprScope, result *ValidationResult) {
	if resp == nil {
		return
	}
	isRef := v.isReference(resp.Ref, path)
	defer v.leaveIgnored(v.enterIgnored(isRef))
	v.validateResponseStructure(resp, path, result)
	if isRef {
		v.validateResponseRefExpressions(resp, path, scope, result)
	} else {
		v.validateLinkExpressions(resp.Links, path, scope, result)
	}
	v.validateContentSchemas(resp.Content, path, false, result)
	v.validateHeaderMapNames(resp.Headers, path, v.specRef("#response-object"), result)
	v.validateHeaderMapSchemas(resp.Headers, path, result)
}

// validateContentSchemas validates the schema of each media type in a content map,
// which is a request body's or another object's.
func (v *Validator) validateContentSchemas(content map[string]*parser.MediaType, path string, inRequestBody bool, result *ValidationResult) {
	if len(content) == 0 {
		return
	}
	for mediaType, mt := range content {
		v.validateMediaTypeSchemas(mt, path+".content."+mediaType, v.encodingUseIn(mt, mediaType, inRequestBody), result)
	}
}

// validateMediaTypeSchemas validates a Media Type Object's schema and, at 3.2, the
// itemSchema beside it. use is how much of its encoding applies.
func (v *Validator) validateMediaTypeSchemas(mt *parser.MediaType, path string, use encodingUse, result *ValidationResult) {
	if mt == nil {
		return
	}
	defer v.leaveIgnored(v.enterIgnored(v.mediaTypeIsRef(mt)))
	if mt.Schema != nil {
		v.validateSchema(mt.Schema, path+".schema", result)
	}
	if mt.ItemSchema != nil {
		outer := v.enterIgnored(oas32FieldGateApplies(v.oasVersion))
		v.validateSchema(mt.ItemSchema, path+".itemSchema", result)
		v.leaveIgnored(outer)
	}

	for name, enc := range mt.Encoding {
		v.validateEncodingSchemas(enc, path+".encoding."+name, use, result, nil, 0)
	}
	byPosition := v.positionalUse(use)
	v.validateEncodingSchemas(mt.ItemEncoding, path+".itemEncoding", byPosition, result, nil, 0)
	for i, enc := range mt.PrefixEncoding {
		v.validateEncodingSchemas(enc, path+".prefixEncoding["+strconv.Itoa(i)+"]", byPosition, result, nil, 0)
	}
}

// encodingVisit is what the walk has held an encoding to so far: whether its own
// headers counted at some visit, and the most that applied of what it nests.
type encodingVisit struct {
	headers bool
	nested  encodingUse
}

// validateEncodingSchemas validates the schemas an Encoding Object's headers
// carry, and recurses through the encoding nesting 3.2 added. depth mirrors the
// guard on [Validator.visitEncodingExamples], and visited holds what each
// encoding the walk has been to was held to: one is visited again only where its
// headers count for the first time, or where more applies of what it nests, and
// its headers are not read again once they have counted. The rules that speak in
// an ignored place report what they find at each visit where the headers do not
// count. Only a document built in Go can hold one encoding twice.
func (v *Validator) validateEncodingSchemas(enc *parser.Encoding, path string, use encodingUse, result *ValidationResult, visited map[*parser.Encoding]encodingVisit, depth int) {
	if enc == nil || depth > maxEncodingNestingDepth {
		return
	}
	now := encodingVisit{headers: use >= encodingInFormData}
	if encodingNests(enc) {
		now.nested = v.nestedEncodingUse(enc, path, use)
	}
	before, seen := visited[enc]
	if seen && (before.headers || !now.headers) && now.nested <= before.nested {
		return
	}
	if !before.headers {
		outer := v.enterIgnored(!now.headers)
		if !v.skipsIgnored() {
			v.validateHeaderMapNames(enc.Headers, path, v.specRef("#encoding-object"), result)
			v.validateHeaderMapSchemas(enc.Headers, path, result)
		}
		v.leaveIgnored(outer)
	}

	if !encodingNests(enc) {
		return
	}
	if visited == nil {
		visited = make(map[*parser.Encoding]encodingVisit)
	}
	visited[enc] = encodingVisit{headers: before.headers || now.headers, nested: max(before.nested, now.nested)}

	if seen && now.nested <= before.nested {
		return // here for the headers alone: what it nests has been read
	}
	nested := now.nested
	byPosition := v.positionalUse(nested)

	for _, name := range maputil.SortedKeys(enc.Encoding) {
		v.validateEncodingSchemas(enc.Encoding[name], path+".encoding."+name, nested, result, visited, depth+1)
	}
	v.validateEncodingSchemas(enc.ItemEncoding, path+".itemEncoding", byPosition, result, visited, depth+1)
	for i, held := range enc.PrefixEncoding {
		v.validateEncodingSchemas(held, path+".prefixEncoding["+strconv.Itoa(i)+"]", byPosition, result, visited, depth+1)
	}
}

// validateParameterListSchemas validates a parameter list: the schemas of its
// parameters, and that no two of them are the same parameter.
func (v *Validator) validateParameterListSchemas(params []*parser.Parameter, path string, result *ValidationResult) {
	v.validateDuplicateParameters(params, path, result)
	for i, param := range params {
		v.validateParameterSchemas(param, path+".parameters["+strconv.Itoa(i)+"]", result)
	}
}

// validateParameterSchemas validates a Parameter Object's schema and content
// schemas, and the rules about the parameter itself.
func (v *Validator) validateParameterSchemas(param *parser.Parameter, path string, result *ValidationResult) {
	if param == nil {
		return
	}
	defer v.leaveIgnored(v.enterIgnored(v.isReference(param.Ref, path) || isIgnoredHeaderParam(param)))
	// Hooked here rather than at each call site so these rules inherit the
	// structural reachability this traversal exists to provide: a parameter is
	// a parameter wherever it occurs.
	v.validateParameterStructure(param, path, result)
	v.validateParameterAllowReserved(param, path, result)
	v.validateCookieExplode(param, path, result)
	if param.In == parser.ParamInHeader {
		v.validateHeaderName(param.Name, path, "name", result)
		v.reportIgnoredHeaderParam(param.Name, path, result)
	}
	// A Reference Object's sibling fields are ignored, and the referenced
	// parameter is checked where it is declared.
	if param.In == parser.ParamInPath && param.Ref == "" {
		v.validatePathParamName(param.Name, path, result)
	}
	if param.Schema != nil {
		v.validateSchema(param.Schema, path+".schema", result)
	}
	v.validateContentSchemas(param.Content, path, false, result)
}

// validateHeaderMapSchemas validates the schemas of a named header map.
func (v *Validator) validateHeaderMapSchemas(headers map[string]*parser.Header, path string, result *ValidationResult) {
	if len(headers) == 0 {
		return
	}
	for name, header := range headers {
		headerPath := path + ".headers." + name
		v.validateHeaderName(name, headerPath, "headers", result)
		outer := v.enterIgnored(httputil.IsIgnoredHeaderField(name))
		v.validateHeaderSchemas(header, headerPath, result)
		v.leaveIgnored(outer)
	}
}

// validateHeaderSchemas validates a Header Object's schema and content schemas,
// and the rules about the header itself.
func (v *Validator) validateHeaderSchemas(header *parser.Header, path string, result *ValidationResult) {
	if header == nil {
		return
	}
	defer v.leaveIgnored(v.enterIgnored(v.isReference(header.Ref, path)))
	if v.skipsIgnored() {
		return
	}
	v.validateHeaderStructure(header, path, result)
	v.validateHeaderAllowReserved(header, path, result)
	if header.Schema != nil {
		v.validateSchema(header.Schema, path+".schema", result)
	}
	v.validateContentSchemas(header.Content, path, false, result)
}

// validateOAS3ComponentSchemas validates the schemas held by the Components
// sections that nothing else reaches.
//
// `schemas` and `requestBodies` are not among them: validateOAS3Components walks
// the first directly and the second through validateOAS3RequestBody, which
// validates its content schemas. Walking either here reports every error in it
// twice.
func (v *Validator) validateOAS3ComponentSchemas(c *parser.Components, result *ValidationResult) {
	if c == nil {
		return
	}
	for name, resp := range c.Responses {
		v.validateResponseSchemas(resp, "components.responses."+name, exprScope{}, result)
	}
	for name, link := range c.Links {
		v.validateLinkObjectExpressions(link, "components.links."+name, exprScope{}, result)
	}
	for name, param := range c.Parameters {
		v.validateParameterSchemas(param, "components.parameters."+name, result)
	}
	for name, header := range c.Headers {
		headerPath := "components.headers." + name
		v.validateHeaderName(name, headerPath, "headers", result)
		v.validateHeaderSchemas(header, headerPath, result)
	}
	outer := v.enterIgnored(oas32FieldGateApplies(v.oasVersion))
	for name, mt := range c.MediaTypes {
		// Nothing here says which media type it is, or where it is used.
		v.validateMediaTypeSchemas(mt, "components.mediaTypes."+name, encodingApplies, result)
	}
	v.leaveIgnored(outer)
	if len(c.Callbacks) > 0 {
		v.validateCallbackMapSchemas(c.Callbacks, "components", exprScope{}, result, make(map[*parser.PathItem]bool), 0)
	}
}
