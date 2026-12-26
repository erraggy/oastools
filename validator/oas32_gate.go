// oas32_gate.go reports OAS 3.2.0 fixed fields used by a document that predates
// them — the complement of oas32.go, which runs at 3.2 and above where the same
// fields are legal. Issue #411 has the inventory; each report below deep-links
// the object that owns the field.
//
// https://spec.openapis.org/oas/v3.2.0.html

package validator

import (
	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/parser"
)

// oas32FieldGateApplies reports whether a document predates the 3.2 fixed fields.
// An unrecognized version is out of scope, since calling a field too new needs a
// version to measure it against.
//
// Overlaps [oas3TraversalApplies] on 3.0 and 3.1 documents without reporting the
// same thing twice: this gate reports fields 3.2 introduced, and every traversal
// rule reading one of those fields carries a matching version of its own.
func oas32FieldGateApplies(version parser.OASVersion) bool {
	return version.IsValid() && version < parser.OASVersion320
}

// Each field's report links the object that defines it, so the error says where
// to read rather than restating the specification here.
const (
	refOpenAPI        = oas32SpecRef + "#openapi-object"
	refComponents     = oas32SpecRef + "#components-object"
	refPathItem       = oas32SpecRef + "#path-item-object"
	refTag            = oas32SpecRef + "#tag-object"
	refServer         = oas32SpecRef + "#server-object"
	refResponse       = oas32SpecRef + "#response-object"
	refMediaType      = oas32SpecRef + "#media-type-object"
	refEncoding       = oas32SpecRef + "#encoding-object"
	refExample        = oas32SpecRef + "#example-object"
	refSecurityScheme = oas32SpecRef + "#security-scheme-object"
	refOAuthFlows     = oas32SpecRef + "#oauth-flows-object"
	refOAuthFlow      = oas32SpecRef + "#oauth-flow-object"
)

// maxPathItemNestingDepth bounds the recursive Path Item traversal, as a
// fail-safe behind [oas32Gate.visited]. Same reasoning as
// [maxEncodingNestingDepth]: a parsed document cannot build a chain this long,
// but ValidateParsed takes the caller's.
const maxPathItemNestingDepth = 100

// oas32Gate carries the walk state, so it stays off every method signature.
type oas32Gate struct {
	v       *Validator
	version parser.OASVersion
	result  *ValidationResult
	// path accumulates the JSON path without building one. Building it eagerly
	// cost roughly 20% more validator allocations (see [oas3TraversalApplies]),
	// so it is written out only where a violation is reported, which on a real
	// pre-3.2 document is nowhere.
	path docpath.Path
	// visited records the path items already walked, and is what makes a cyclic
	// graph terminate: the depth bound alone does not contain one, because a path
	// item whose operations lead back to it branches, so the walk goes
	// exponential in depth long before the bound is reached. Same reasoning as
	// [Validator.validatePathItemSchemas].
	//
	// Every path item is recorded, not only the ones a callback leads to.
	// Recording lazily would leave the entry point of a cycle unrecorded until
	// the cycle returned to it, so how often it reported would depend on which
	// path the map order reached first. Measured at 2 allocations on the small
	// benchmark fixture and 9 on the large one.
	visited map[*parser.PathItem]bool
	// depth counts nested path items, not path segments.
	depth int
}

// validateOAS32FieldsNotYetIntroduced reports every 3.2 fixed field found in a
// pre-3.2 document. Conversion already reports these when downgrading a target
// (`detectOAS32Features`), so validation staying silent on the result was the
// inconsistency #411 set out to close.
func (v *Validator) validateOAS32FieldsNotYetIntroduced(doc *parser.OAS3Document, result *ValidationResult) {
	if doc == nil || !oas32FieldGateApplies(doc.OASVersion) {
		return
	}
	g := &oas32Gate{
		v:       v,
		version: doc.OASVersion,
		result:  result,
	}
	// Sized past the deepest path the walk builds, so the segment stack does not
	// reallocate. Its growth was the walk's only measured allocation.
	g.path.Grow(16)

	// The maps that lead to a path item or an encoding are walked in key order,
	// because each of those is visited once: one that stands in two places is
	// always reported at the same one.
	g.document(doc)
}

// report names the field, the version lacking it, and the object defining it.
func (g *oas32Gate) report(field, ref string) {
	g.v.addError(g.result, g.path.String(),
		field+" was introduced in OpenAPI 3.2.0, but this document declares "+g.version.String(),
		withSpecRef(ref),
		withField(field),
	)
}

// reportIn reports a field sitting directly under the object the walk is on.
func (g *oas32Gate) reportIn(segment, field, ref string) {
	g.path.Field(segment)
	g.report(field, ref)
	g.path.Pop()
}

func (g *oas32Gate) document(doc *parser.OAS3Document) {
	if doc.Self != "" {
		g.reportIn("$self", "$self", refOpenAPI)
	}

	g.servers(doc.Servers)

	for i, tag := range doc.Tags {
		if tag == nil {
			continue
		}
		g.path.At("tags", i)
		if tag.Summary != "" {
			g.reportIn("summary", "summary", refTag)
		}
		if tag.Parent != "" {
			g.reportIn("parent", "parent", refTag)
		}
		if tag.Kind != "" {
			g.reportIn("kind", "kind", refTag)
		}
		g.path.Pop()
	}

	g.path.Field("paths")
	for _, name := range maputil.SortedKeys(doc.Paths) {
		item := doc.Paths[name]
		g.path.Key(name)
		g.pathItem(item)
		g.path.Pop()
	}
	g.path.Pop()

	g.path.Field("webhooks")
	for _, name := range maputil.SortedKeys(doc.Webhooks) {
		item := doc.Webhooks[name]
		g.path.Key(name)
		g.pathItem(item)
		g.path.Pop()
	}
	g.path.Pop()

	g.components(doc.Components)
}

func (g *oas32Gate) components(c *parser.Components) {
	if c == nil {
		return
	}
	g.path.Field("components")
	defer g.path.Pop()

	if len(c.MediaTypes) > 0 {
		g.reportIn("mediaTypes", "mediaTypes", refComponents)
	}

	walkNamedIn(g, "pathItems", c.PathItems, g.pathItem)
	walkNamedIn(g, "mediaTypes", c.MediaTypes, g.mediaType)
	walkNamedIn(g, "examples", c.Examples, g.example)
	walkNamedIn(g, "responses", c.Responses, g.response)
	walkNamedIn(g, "parameters", c.Parameters, g.parameter)
	walkNamedIn(g, "headers", c.Headers, g.header)
	walkNamedIn(g, "securitySchemes", c.SecuritySchemes, g.securityScheme)
	walkNamedIn(g, "links", c.Links, g.link)
	walkNamedIn(g, "callbacks", c.Callbacks, g.callback)

	g.path.Field("requestBodies")
	for name, rb := range c.RequestBodies {
		if rb == nil {
			continue
		}
		g.path.Key(name)
		g.content(rb.Content)
		g.path.Pop()
	}
	g.path.Pop()
}

// walkNamedIn visits a named map under one segment. Generic so the component
// sections do not each repeat the push/pop.
func walkNamedIn[T any](g *oas32Gate, section string, items map[string]*T, visit func(*T)) {
	if len(items) == 0 {
		return
	}
	g.path.Field(section)
	for _, name := range maputil.SortedKeys(items) {
		item := items[name]
		if item == nil {
			continue
		}
		g.path.Key(name)
		visit(item)
		g.path.Pop()
	}
	g.path.Pop()
}

func (g *oas32Gate) pathItem(item *parser.PathItem) {
	if item == nil || g.depth > maxPathItemNestingDepth || g.visited[item] {
		return
	}
	if g.visited == nil {
		g.visited = make(map[*parser.PathItem]bool)
	}
	g.visited[item] = true
	g.depth++
	defer func() { g.depth-- }()

	if item.Query != nil {
		g.reportIn("query", "query", refPathItem)
	}
	if len(item.AdditionalOperations) > 0 {
		g.reportIn("additionalOperations", "additionalOperations", refPathItem)
	}

	g.servers(item.Servers)
	g.parameters(item.Parameters)

	// Listed rather than taken from [parser.GetOperations], which below 3.2 omits
	// query and additionalOperations — the two this pass exists to find. The
	// 3.2-only operations are walked, not just reported, or a field nested inside
	// one would go unseen.
	g.operationIn("get", item.Get)
	g.operationIn("put", item.Put)
	g.operationIn("post", item.Post)
	g.operationIn("delete", item.Delete)
	g.operationIn("options", item.Options)
	g.operationIn("head", item.Head)
	g.operationIn("patch", item.Patch)
	g.operationIn("trace", item.Trace)
	g.operationIn("query", item.Query)

	if len(item.AdditionalOperations) > 0 {
		g.path.Field("additionalOperations")
		for _, method := range maputil.SortedKeys(item.AdditionalOperations) {
			op := item.AdditionalOperations[method]
			if op == nil {
				continue
			}
			g.path.Key(method)
			g.operation(op)
			g.path.Pop()
		}
		g.path.Pop()
	}
}

// operationIn walks the operation a Path Item holds under a fixed field.
func (g *oas32Gate) operationIn(method string, op *parser.Operation) {
	if op == nil {
		return
	}
	g.path.Field(method)
	g.operation(op)
	g.path.Pop()
}

func (g *oas32Gate) operation(op *parser.Operation) {
	g.servers(op.Servers)
	g.parameters(op.Parameters)

	if op.RequestBody != nil {
		g.path.Field("requestBody")
		g.content(op.RequestBody.Content)
		g.path.Pop()
	}
	if op.Responses != nil {
		g.path.Field("responses")
		if op.Responses.Default != nil {
			g.path.Field("default")
			g.response(op.Responses.Default)
			g.path.Pop()
		}
		for code, resp := range op.Responses.Codes {
			g.path.Key(code)
			g.response(resp)
			g.path.Pop()
		}
		g.path.Pop()
	}

	walkNamedIn(g, "callbacks", op.Callbacks, g.callback)
}

// callback walks the path items a [Callback Object] holds.
//
// [Callback Object]: https://spec.openapis.org/oas/v3.2.0.html#callback-object
func (g *oas32Gate) callback(cb *parser.Callback) {
	if cb == nil {
		return
	}
	for _, expr := range maputil.SortedKeys(*cb) {
		item := (*cb)[expr]
		g.path.Key(expr)
		g.pathItem(item)
		g.path.Pop()
	}
}

func (g *oas32Gate) response(resp *parser.Response) {
	if resp == nil {
		return
	}
	// A response written as a Reference Object carries its `summary` as the
	// reference's own field, which 3.1 introduced, and not as the Response Object
	// field that 3.2 added.
	if resp.Ref == "" && resp.Summary != "" {
		g.reportIn("summary", "summary", refResponse)
	}
	g.content(resp.Content)
	g.walkHeaders(resp.Headers)
	walkNamedIn(g, "links", resp.Links, g.link)
}

// link reaches the one [Server Object] that is not part of a servers list.
//
// [Server Object]: https://spec.openapis.org/oas/v3.2.0.html#server-object
func (g *oas32Gate) link(l *parser.Link) {
	if l == nil || l.Server == nil || l.Server.Name == "" {
		return
	}
	g.path.Field("server")
	g.reportIn("name", "name", refServer)
	g.path.Pop()
}

func (g *oas32Gate) content(content map[string]*parser.MediaType) {
	if len(content) == 0 {
		return
	}
	g.path.Field("content")
	for name, mt := range content {
		if mt == nil {
			continue
		}
		g.path.Key(name)
		g.mediaType(mt)
		g.path.Pop()
	}
	g.path.Pop()
}

func (g *oas32Gate) mediaType(mt *parser.MediaType) {
	if mt == nil {
		return
	}
	if mt.ItemSchema != nil {
		g.reportIn("itemSchema", "itemSchema", refMediaType)
	}
	if mt.ItemEncoding != nil {
		g.reportIn("itemEncoding", "itemEncoding", refMediaType)
	}
	if len(mt.PrefixEncoding) > 0 {
		g.reportIn("prefixEncoding", "prefixEncoding", refMediaType)
	}

	g.examples(mt.Examples)
	g.encodings(mt.Encoding, nil, 0)

	if mt.ItemEncoding != nil {
		g.path.Field("itemEncoding")
		g.encoding(mt.ItemEncoding, nil, 0)
		g.path.Pop()
	}
	for i, nested := range mt.PrefixEncoding {
		g.path.At("prefixEncoding", i)
		g.encoding(nested, nil, 0)
		g.path.Pop()
	}
}

// encodings walks a named encoding map, which Media Type and Encoding both hold.
func (g *oas32Gate) encodings(encodings map[string]*parser.Encoding, visited map[*parser.Encoding]bool, depth int) {
	if len(encodings) == 0 {
		return
	}
	g.path.Field("encoding")
	for _, name := range maputil.SortedKeys(encodings) {
		enc := encodings[name]
		g.path.Key(name)
		g.encoding(enc, visited, depth)
		g.path.Pop()
	}
	g.path.Pop()
}

// encoding recurses through the [Encoding Object] graph 3.2 introduced. visited
// and depth mirror the guards on [Validator.visitEncodingExamples].
//
// [Encoding Object]: https://spec.openapis.org/oas/v3.2.0.html#encoding-object
func (g *oas32Gate) encoding(enc *parser.Encoding, visited map[*parser.Encoding]bool, depth int) {
	if enc == nil || depth > maxEncodingNestingDepth || visited[enc] {
		return
	}
	if len(enc.Encoding) > 0 {
		g.reportIn("encoding", "encoding", refEncoding)
	}
	if enc.ItemEncoding != nil {
		g.reportIn("itemEncoding", "itemEncoding", refEncoding)
	}
	if len(enc.PrefixEncoding) > 0 {
		g.reportIn("prefixEncoding", "prefixEncoding", refEncoding)
	}

	g.walkHeaders(enc.Headers)

	if !encodingNests(enc) {
		return
	}
	if visited == nil {
		visited = make(map[*parser.Encoding]bool)
	}
	visited[enc] = true

	g.encodings(enc.Encoding, visited, depth+1)

	if enc.ItemEncoding != nil {
		g.path.Field("itemEncoding")
		g.encoding(enc.ItemEncoding, visited, depth+1)
		g.path.Pop()
	}
	for i, nested := range enc.PrefixEncoding {
		g.path.At("prefixEncoding", i)
		g.encoding(nested, visited, depth+1)
		g.path.Pop()
	}
}

// example tests the zero value because the parser has nothing else to test: a
// present-but-null dataValue is indistinguishable from an absent one, the same
// limit [Validator.validateExampleValueExclusivity] has. Issue #421 tracks it.
func (g *oas32Gate) example(ex *parser.Example) {
	if ex == nil {
		return
	}
	if ex.DataValue != nil {
		g.reportIn("dataValue", "dataValue", refExample)
	}
	if ex.SerializedValue != "" {
		g.reportIn("serializedValue", "serializedValue", refExample)
	}
}

func (g *oas32Gate) examples(examples map[string]*parser.Example) {
	walkNamedIn(g, "examples", examples, g.example)
}

func (g *oas32Gate) parameter(param *parser.Parameter) {
	if param == nil {
		return
	}
	g.examples(param.Examples)
	g.content(param.Content)
}

func (g *oas32Gate) parameters(params []*parser.Parameter) {
	for i, param := range params {
		if param == nil {
			continue
		}
		g.path.At("parameters", i)
		g.parameter(param)
		g.path.Pop()
	}
}

func (g *oas32Gate) header(header *parser.Header) {
	if header == nil {
		return
	}
	g.examples(header.Examples)
	g.content(header.Content)
}

func (g *oas32Gate) walkHeaders(headers map[string]*parser.Header) {
	walkNamedIn(g, "headers", headers, g.header)
}

func (g *oas32Gate) servers(servers []*parser.Server) {
	for i, server := range servers {
		if server == nil || server.Name == "" {
			continue
		}
		g.path.At("servers", i)
		g.reportIn("name", "name", refServer)
		g.path.Pop()
	}
}

func (g *oas32Gate) securityScheme(scheme *parser.SecurityScheme) {
	if scheme == nil {
		return
	}
	if scheme.Deprecated {
		g.reportIn("deprecated", "deprecated", refSecurityScheme)
	}
	if scheme.OAuth2MetadataURL != "" {
		g.reportIn("oauth2MetadataUrl", "oauth2MetadataUrl", refSecurityScheme)
	}
	if scheme.Flows == nil {
		return
	}

	g.path.Field("flows")
	if scheme.Flows.DeviceAuthorization != nil {
		g.reportIn("deviceAuthorization", "deviceAuthorization", refOAuthFlows)
	}
	g.oauthFlowIn("implicit", scheme.Flows.Implicit)
	g.oauthFlowIn("password", scheme.Flows.Password)
	g.oauthFlowIn("clientCredentials", scheme.Flows.ClientCredentials)
	g.oauthFlowIn("authorizationCode", scheme.Flows.AuthorizationCode)
	g.oauthFlowIn("deviceAuthorization", scheme.Flows.DeviceAuthorization)
	g.path.Pop()
}

func (g *oas32Gate) oauthFlowIn(name string, flow *parser.OAuthFlow) {
	if flow == nil || flow.DeviceAuthorizationURL == "" {
		return
	}
	g.path.Field(name)
	g.reportIn("deviceAuthorizationUrl", "deviceAuthorizationUrl", refOAuthFlow)
	g.path.Pop()
}
