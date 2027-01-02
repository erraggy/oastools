// oas32_features.go reports the OAS 3.2.0 fixed fields a document uses when the
// conversion target predates 3.2.
// https://spec.openapis.org/oas/v3.2.0.html

package converter

import (
	"fmt"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/httputil"
	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/parser"
)

// detectOAS32Features reports every OAS 3.2 fixed field the document uses, for a
// conversion whose target version predates 3.2.
//
// Reporting rather than stripping is this package's convention: detectOAS3SchemaFeatures
// leaves `nullable`, `if`, and `contains` in place and records an issue, and
// convertOAS3ToOAS3 removes nothing at all. A field is cleared only where the target
// cannot serialize it, as discriminatorToStringForm does for `mapping`.
//
// Severity is Warning because these are additive annotations, unlike `query` and
// `additionalOperations`, which describe an operation the target cannot express and
// are Critical where the OAS 2.0 path finds them.
//
// The walk carries where it stands as a [docpath.Path] from the document root,
// and writes it out only for an issue, since most of what it visits reports
// nothing.
func (c *Converter) detectOAS32Features(doc *parser.OAS3Document, result *ConversionResult) {
	target := result.TargetVersion

	// The oas32Reporter used here and passed into the downstream detectors.
	toOAS2 := result.TargetOASVersion == parser.OASVersion20
	report := func(at *docpath.Path, field string, inOAS2 bool) {
		context := "The field is left out of the output; keep the target at 3.2 if you need it"
		if inOAS2 || !toOAS2 {
			context = fmt.Sprintf("The field is preserved in the output, which is no longer a valid OAS %s document; remove it or keep the target at 3.2", target)
		}
		c.addIssueWithContext(result, at.RouteUnder(docpath.Route{}),
			fmt.Sprintf("'%s' is OAS 3.2+ only and has no equivalent in OAS %s", field, target), context)
	}

	at := &docpath.Path{}
	at.Grow(oas32PathDepth)

	if doc.Self != "" {
		at.Field("$self")
		report(at, "$self", false)
		at.Pop()
	}

	detectOAS32ServerFeatures(doc.Servers, at, result.TargetOASVersion, report)

	for i, tag := range doc.Tags {
		if tag == nil {
			continue
		}
		at.At("tags", i)
		if tag.Summary != "" {
			report(at, "summary", true)
		}
		if tag.Parent != "" {
			report(at, "parent", true)
		}
		if tag.Kind != "" {
			report(at, "kind", true)
		}
		at.Pop()
	}

	visited := make(map[*parser.PathItem]bool)
	for _, name := range maputil.SortedKeys(doc.Paths) {
		item := doc.Paths[name]
		at.Child("paths", name)
		c.detectOAS32PathItemFeatures(item, at, result.TargetOASVersion, report, visited, 0)
		at.Pop()
	}
	for _, name := range maputil.SortedKeys(doc.Webhooks) {
		item := doc.Webhooks[name]
		at.Child("webhooks", name)
		c.detectOAS32PathItemFeatures(item, at, result.TargetOASVersion, notInOAS2(report), visited, 0)
		at.Pop()
	}

	if doc.Components == nil {
		return
	}
	comp := doc.Components
	at.Field("components")

	if len(comp.MediaTypes) > 0 {
		at.Field("mediaTypes")
		report(at, "mediaTypes", false)
		at.Pop()
	}
	for name, mt := range comp.MediaTypes {
		// The section is 3.2-only, but so is anything 3.2 added inside it, and
		// reporting only the container would understate what the target loses.
		at.Child("mediaTypes", name)
		c.detectOAS32MediaTypeFeatures(mt, at, result.TargetOASVersion, notInOAS2(report))
		at.Pop()
	}
	for _, name := range maputil.SortedKeys(comp.PathItems) {
		item := comp.PathItems[name]
		at.Child("pathItems", name)
		c.detectOAS32PathItemFeatures(item, at, result.TargetOASVersion, report, visited, 0)
		at.Pop()
	}
	for name, schema := range comp.Schemas {
		at.Child("schemas", name)
		c.detectOAS32SchemaFeatures(schema, at, report, make(map[*parser.Schema]bool))
		at.Pop()
	}
	c.detectOAS32CallbackFeatures(comp.Callbacks, at, result.TargetOASVersion, report, visited, 0)
	detectOAS32ExamplesFeatures(comp.Examples, at, report)
	for name, param := range comp.Parameters {
		at.Child("parameters", name)
		c.detectOAS32ParameterFeatures(param, at, result.TargetOASVersion, report)
		at.Pop()
	}
	for name, header := range comp.Headers {
		at.Child("headers", name)
		c.detectOAS32HeaderFeatures(header, at, result.TargetOASVersion, report)
		at.Pop()
	}
	for name, rb := range comp.RequestBodies {
		if rb != nil {
			at.Child("requestBodies", name)
			c.detectOAS32ContentFeatures(rb.Content, at, result.TargetOASVersion, report)
			at.Pop()
		}
	}
	for name, resp := range comp.Responses {
		at.Child("responses", name)
		c.detectOAS32ResponseFeatures(resp, at, result.TargetOASVersion, report)
		at.Pop()
	}
	for name, scheme := range comp.SecuritySchemes {
		at.Child("securitySchemes", name)
		detectOAS32SecuritySchemeFeatures(scheme, at, report)
		at.Pop()
	}
	for name, link := range comp.Links {
		at.Child("links", name)
		detectOAS32LinkFeatures(link, at, report)
		at.Pop()
	}
}

// oas32PathDepth is the room detectOAS32Features makes in its path up front,
// enough for a media type's schema a few levels deep under an operation. A
// deeper walk grows it.
const oas32PathDepth = 16

// oas32Reporter records one 3.2-only field at the location at describes. at
// holds that location only while the call runs. inOAS2 says whether an OAS 2.0
// output holds the field; an output of any later version holds each of them.
type oas32Reporter func(at *docpath.Path, field string, inOAS2 bool)

// notInOAS2 returns report for an object an OAS 2.0 output does not hold, and so
// none of its fields either.
func notInOAS2(report oas32Reporter) oas32Reporter {
	return func(at *docpath.Path, field string, _ bool) { report(at, field, false) }
}

// maxOAS32PathItemNestingDepth bounds the callback graph walk, matching the
// validator's guard. The visited set also prevents repeated work on shared
// path items and cycles in caller-built documents.
const maxOAS32PathItemNestingDepth = 100

// detectOAS32ServerFeatures reports the `name` of each server in the servers list
// of the object at locates.
//
// An OAS 2.0 document holds its source's servers under x-servers alone, where a
// name is as valid as any other extension value.
func detectOAS32ServerFeatures(servers []*parser.Server, at *docpath.Path, target parser.OASVersion, report oas32Reporter) {
	if target == parser.OASVersion20 {
		return
	}
	for i, server := range servers {
		if server != nil && server.Name != "" {
			at.At("servers", i)
			report(at, "name", false)
			at.Pop()
		}
	}
}

// detectOAS32PathItemFeatures walks the Path Item at locates. The caller visits
// path item maps in key order so a shared item reports at a deterministic site.
func (c *Converter) detectOAS32PathItemFeatures(
	item *parser.PathItem,
	at *docpath.Path,
	target parser.OASVersion,
	report oas32Reporter,
	visited map[*parser.PathItem]bool,
	depth int,
) {
	if item == nil || depth > maxOAS32PathItemNestingDepth {
		return
	}
	// Only callback traversal needs deduplication. A shared top-level path item
	// may appear at multiple locations, each of which must be reported.
	if depth > 0 {
		if visited[item] {
			return
		}
		visited[item] = true
	}

	detectOAS32ServerFeatures(item.Servers, at, target, report)
	for i, param := range item.Parameters {
		at.At("parameters", i)
		c.detectOAS32ParameterFeatures(param, at, target, report)
		at.Pop()
	}

	// The 3.2 methods have to be reported here, not left to the loop below: that
	// loop walks their contents, so a `query` operation carrying no 3.2-only field
	// would convert to 3.0 with no warning at all. The OAS 2.0 path reports both as
	// Critical of its own accord, since a lost operation is not a lost annotation.
	if item.Query != nil {
		report(at, "query", false)
	}
	if len(item.AdditionalOperations) > 0 {
		report(at, "additionalOperations", false)
	}

	// Listed rather than taken from [parser.GetOperations], which is version-aware
	// and omits query and additionalOperations below 3.2. This pass runs only when
	// the target is below 3.2, and on a 3.x to 3.x conversion the document already
	// carries the target version — convertOAS3ToOAS3 sets it before this runs — so
	// the accessor would drop exactly the two operations whose contents need
	// walking, and a `summary` inside a `query` would be lost with no warning. So
	// target does not choose the operations. Mirrors validator/oas32_gate.go.
	for _, entry := range oas32PathItemOperations {
		if op := entry.get(item); op != nil {
			reportHere := report
			if entry.method == httputil.MethodTrace || entry.method == httputil.MethodQuery {
				reportHere = notInOAS2(report)
			}
			at.Field(entry.method)
			c.detectOAS32OperationFeatures(op, at, target, reportHere, visited, depth)
			at.Pop()
		}
	}
	for _, method := range maputil.SortedKeys(item.AdditionalOperations) {
		op := item.AdditionalOperations[method]
		at.Child("additionalOperations", method)
		c.detectOAS32OperationFeatures(op, at, target, notInOAS2(report), visited, depth)
		at.Pop()
	}
}

// oas32PathItemOperations pairs each of a Path Item's operation fields with its
// method name, including the 3.2-only `query`.
var oas32PathItemOperations = []struct {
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

// detectOAS32OperationFeatures walks one operation's servers, parameters, request
// body and responses and nested callback path items.
func (c *Converter) detectOAS32OperationFeatures(op *parser.Operation, at *docpath.Path, target parser.OASVersion, report oas32Reporter, visited map[*parser.PathItem]bool, depth int) {
	if op == nil {
		return
	}
	detectOAS32ServerFeatures(op.Servers, at, target, report)
	for i, param := range op.Parameters {
		at.At("parameters", i)
		c.detectOAS32ParameterFeatures(param, at, target, report)
		at.Pop()
	}
	if op.RequestBody != nil {
		at.Field("requestBody")
		c.detectOAS32ContentFeatures(op.RequestBody.Content, at, target, report)
		at.Pop()
	}
	c.detectOAS32CallbackFeatures(op.Callbacks, at, target, report, visited, depth)
	if op.Responses == nil {
		return
	}
	for code, resp := range op.Responses.Codes {
		at.Child("responses", code)
		c.detectOAS32ResponseFeatures(resp, at, target, report)
		at.Pop()
	}
}

// detectOAS32CallbackFeatures walks inline Callback Objects. Named references
// are not followed here: their definitions are visited under components.
// The OAS 2.0 conversion drops callbacks, so their fields are not preserved.
func (c *Converter) detectOAS32CallbackFeatures(callbacks map[string]*parser.Callback, at *docpath.Path, target parser.OASVersion, report oas32Reporter, visited map[*parser.PathItem]bool, depth int) {
	if target == parser.OASVersion20 {
		return
	}
	for _, name := range maputil.SortedKeys(callbacks) {
		cb := callbacks[name]
		if cb == nil {
			continue
		}
		at.Child("callbacks", name)
		for _, expr := range maputil.SortedKeys(*cb) {
			at.Key(expr)
			c.detectOAS32PathItemFeatures((*cb)[expr], at, target, report, visited, depth+1)
			at.Pop()
		}
		at.Pop()
	}
}

// detectOAS32ParameterFeatures reports `in: "querystring"`, new in 3.2.
// https://spec.openapis.org/oas/v3.2.0.html#parameter-in
//
// An OAS 2.0 output holds no examples map of a parameter: examplesToExtension
// writes one as x-example or reports it dropped, and a parameter it is not
// called for is not in the output. Nor does one hold a parameter's schema. So a
// field of an example or of the schema is reported only for a later target.
func (c *Converter) detectOAS32ParameterFeatures(param *parser.Parameter, at *docpath.Path, target parser.OASVersion, report oas32Reporter) {
	if param == nil || param.Ref != "" {
		return
	}
	if param.In == parser.ParamInQueryString {
		report(at, `in: "querystring"`, true)
	}
	if target != parser.OASVersion20 {
		detectOAS32ExamplesFeatures(param.Examples, at, report)
		c.detectOAS32SchemaField(param.Schema, "schema", at, report)
	}
	if len(param.Content) > 0 {
		c.detectOAS32ContentFeatures(param.Content, at, target, notInOAS2(report))
	}
}

// detectOAS32HeaderFeatures reports the fields of a header's examples and schema,
// for the targets detectOAS32ParameterFeatures does, and of its content.
func (c *Converter) detectOAS32HeaderFeatures(header *parser.Header, at *docpath.Path, target parser.OASVersion, report oas32Reporter) {
	if header == nil || header.Ref != "" {
		return
	}
	if target != parser.OASVersion20 {
		detectOAS32ExamplesFeatures(header.Examples, at, report)
		c.detectOAS32SchemaField(header.Schema, "schema", at, report)
	}
	if len(header.Content) > 0 {
		c.detectOAS32ContentFeatures(header.Content, at, target, notInOAS2(report))
	}
}

// detectOAS32ExamplesFeatures reports the 3.2 fields of each example in an
// examples map.
func detectOAS32ExamplesFeatures(examples map[string]*parser.Example, at *docpath.Path, report oas32Reporter) {
	for name, ex := range examples {
		at.Child("examples", name)
		detectOAS32ExampleFeatures(ex, at, report)
		at.Pop()
	}
}

// detectOAS32ResponseFeatures reports the Response Object's `summary`.
// https://spec.openapis.org/oas/v3.2.0.html#response-object
func (c *Converter) detectOAS32ResponseFeatures(resp *parser.Response, at *docpath.Path, target parser.OASVersion, report oas32Reporter) {
	if resp == nil || resp.Ref != "" {
		return
	}
	if resp.Summary != "" {
		report(at, "summary", false)
	}
	c.detectOAS32ContentFeatures(resp.Content, at, target, report)
	for name, header := range resp.Headers {
		at.Child("headers", name)
		c.detectOAS32HeaderFeatures(header, at, target, report)
		at.Pop()
	}
	for name, link := range resp.Links {
		at.Child("links", name)
		detectOAS32LinkFeatures(link, at, report)
		at.Pop()
	}
}

// detectOAS32LinkFeatures reports the `name` of the one Server Object that is not
// part of a servers list.
// https://spec.openapis.org/oas/v3.2.0.html#link-object
func detectOAS32LinkFeatures(link *parser.Link, at *docpath.Path, report oas32Reporter) {
	if link == nil || link.Ref != "" {
		return
	}
	if link.Server != nil && link.Server.Name != "" {
		at.Field("server")
		report(at, "name", false)
		at.Pop()
	}
}

// detectOAS32ContentFeatures walks the content map of the object at locates. An
// OAS 2.0 output holds the schema of one media type.
func (c *Converter) detectOAS32ContentFeatures(content map[string]*parser.MediaType, at *docpath.Path, target parser.OASVersion, report oas32Reporter) {
	selected := ""
	if target == parser.OASVersion20 && len(content) > 1 {
		selected, _ = selectContentSchema(content)
	}
	for mediaType, mt := range content {
		reportHere := report
		if selected != "" && mediaType != selected {
			reportHere = notInOAS2(report)
		}
		at.Child("content", mediaType)
		c.detectOAS32MediaTypeFeatures(mt, at, target, reportHere)
		at.Pop()
	}
}

// detectOAS32MediaTypeFeatures reports the sequential-media-type fields.
// https://spec.openapis.org/oas/v3.2.0.html#media-type-object
func (c *Converter) detectOAS32MediaTypeFeatures(mt *parser.MediaType, at *docpath.Path, target parser.OASVersion, report oas32Reporter) {
	if mt == nil {
		return
	}
	// A request body converted to OAS 2.0 has these reported as dropped already.
	if holdsReportedOnceField(mt) && !c.wasReported(mt, at) {
		if mt.ItemSchema != nil {
			report(at, "itemSchema", false)
		}
		if mt.ItemEncoding != nil {
			report(at, "itemEncoding", false)
		}
		if len(mt.PrefixEncoding) > 0 {
			report(at, "prefixEncoding", false)
		}
		detectOAS32ExamplesFeatures(mt.Examples, at, report)
	}
	// The ordinary schema as well as the 3.2 itemSchema beside it: only itemSchema
	// was walked, so a 3.2 field in the schema every 3.0 document already has went
	// unreported. Issue #423.
	c.detectOAS32SchemaField(mt.Schema, "schema", at, report)
	if mt.ItemSchema != nil {
		c.detectOAS32SchemaField(mt.ItemSchema, "itemSchema", at, notInOAS2(report))
	}
	for name, enc := range mt.Encoding {
		at.Child("encoding", name)
		c.detectOAS32EncodingFeatures(enc, at, target, report, nil, 0)
		at.Pop()
	}
	if mt.ItemEncoding != nil {
		at.Field("itemEncoding")
		c.detectOAS32EncodingFeatures(mt.ItemEncoding, at, target, report, nil, 0)
		at.Pop()
	}
	for i, enc := range mt.PrefixEncoding {
		at.At("prefixEncoding", i)
		c.detectOAS32EncodingFeatures(enc, at, target, report, nil, 0)
		at.Pop()
	}
}

// holdsReportedOnceField reports whether mt holds an OAS 3.2 field that the
// conversion of a request body to OAS 2.0 reports as dropped: a sequential
// media type field, or one of an example, dropped with its map.
func holdsReportedOnceField(mt *parser.MediaType) bool {
	if mt.ItemSchema != nil || mt.ItemEncoding != nil || len(mt.PrefixEncoding) > 0 {
		return true
	}
	for _, ex := range mt.Examples {
		if ex != nil && (ex.DataValue != nil || ex.SerializedValue != "") {
			return true
		}
	}
	return false
}

// maxEncodingNestingDepth bounds the recursive Encoding walk 3.2 introduced, as a
// fail-safe behind the visited set.
// https://spec.openapis.org/oas/v3.2.0.html#encoding-object
//
// A parsed document can build neither a cyclic Encoding graph nor a chain this
// long, but Convert takes the caller's document.
const maxEncodingNestingDepth = 100

// detectOAS32EncodingFeatures reports the nesting fields 3.2 added to Encoding,
// and the fields of the headers an encoding holds.
// https://spec.openapis.org/oas/v3.2.0.html#encoding-object
//
// visited holds the encodings already walked, so a nested encoding is reported
// once, at the first position the walk reaches it in, which is the same on
// every run because nested encodings are walked in key order. Reporting each
// position instead would cost a walk per position, and the number of positions
// an encoding shared at every level is reached at grows exponentially with
// depth. visited stays nil until an encoding actually nests, so a document
// without nesting allocates nothing.
func (c *Converter) detectOAS32EncodingFeatures(enc *parser.Encoding, at *docpath.Path, target parser.OASVersion, report oas32Reporter, visited map[*parser.Encoding]bool, depth int) {
	if enc == nil || depth > maxEncodingNestingDepth || visited[enc] {
		return
	}
	if len(enc.Encoding) > 0 {
		report(at, "encoding", false)
	}
	if enc.ItemEncoding != nil {
		report(at, "itemEncoding", false)
	}
	if len(enc.PrefixEncoding) > 0 {
		report(at, "prefixEncoding", false)
	}

	// An OAS 2.0 output has no Encoding Object to hold a header.
	if target != parser.OASVersion20 {
		for name, header := range enc.Headers {
			at.Child("headers", name)
			c.detectOAS32HeaderFeatures(header, at, target, report)
			at.Pop()
		}
	}

	// Nothing below to reach, so nothing can repeat: an encoding that does not
	// nest allocates no visited set. The validator's three Encoding walks make
	// the same test before allocating theirs.
	if len(enc.Encoding) == 0 && enc.ItemEncoding == nil && len(enc.PrefixEncoding) == 0 {
		return
	}
	if visited == nil {
		visited = make(map[*parser.Encoding]bool)
	}
	visited[enc] = true

	for _, name := range maputil.SortedKeys(enc.Encoding) {
		at.Child("encoding", name)
		c.detectOAS32EncodingFeatures(enc.Encoding[name], at, target, report, visited, depth+1)
		at.Pop()
	}
	if enc.ItemEncoding != nil {
		at.Field("itemEncoding")
		c.detectOAS32EncodingFeatures(enc.ItemEncoding, at, target, report, visited, depth+1)
		at.Pop()
	}
	for i, nested := range enc.PrefixEncoding {
		at.At("prefixEncoding", i)
		c.detectOAS32EncodingFeatures(nested, at, target, report, visited, depth+1)
		at.Pop()
	}
}

// detectOAS32ExampleFeatures reports `dataValue` and `serializedValue`.
// https://spec.openapis.org/oas/v3.2.0.html#fixed-fields-15
func detectOAS32ExampleFeatures(ex *parser.Example, at *docpath.Path, report oas32Reporter) {
	if ex == nil || ex.Ref != "" {
		return
	}
	if ex.DataValue != nil {
		report(at, "dataValue", false)
	}
	if ex.SerializedValue != "" {
		report(at, "serializedValue", false)
	}
}

// detectOAS32SecuritySchemeFeatures reports the scheme and OAuth flow additions.
// https://spec.openapis.org/oas/v3.2.0.html#security-scheme-object
func detectOAS32SecuritySchemeFeatures(scheme *parser.SecurityScheme, at *docpath.Path, report oas32Reporter) {
	if scheme == nil || scheme.Ref != "" {
		return
	}
	if scheme.Deprecated {
		report(at, "deprecated", false)
	}
	if scheme.OAuth2MetadataURL != "" {
		report(at, "oauth2MetadataUrl", false)
	}
	if scheme.Flows == nil {
		return
	}
	at.Field("flows")
	defer at.Pop()
	if scheme.Flows.DeviceAuthorization != nil {
		report(at, oas3FlowDeviceAuthorization, false)
	}
	// Ordered for the same reason as the tag fields above.
	for _, f := range [...]struct {
		name string
		flow *parser.OAuthFlow
	}{
		{oauthFlowImplicit, scheme.Flows.Implicit},
		{oauthFlowPassword, scheme.Flows.Password},
		{oas3FlowClientCredentials, scheme.Flows.ClientCredentials},
		{oas3FlowAuthorizationCode, scheme.Flows.AuthorizationCode},
		{oas3FlowDeviceAuthorization, scheme.Flows.DeviceAuthorization},
	} {
		if f.flow != nil && f.flow.DeviceAuthorizationURL != "" {
			at.Field(f.name)
			report(at, "deviceAuthorizationUrl", false)
			at.Pop()
		}
	}
}

// detectOAS32SchemaField walks schema, held in field of the object at locates,
// when there is one.
func (c *Converter) detectOAS32SchemaField(schema *parser.Schema, field string, at *docpath.Path, report oas32Reporter) {
	if schema == nil {
		return
	}
	at.Field(field)
	c.detectOAS32SchemaFeatures(schema, at, report, make(map[*parser.Schema]bool))
	at.Pop()
}

// detectOAS32SchemaFeatures reports `discriminator.defaultMapping` and
// `xml.nodeType` on the Schema Object at locates and on its nested schemas.
//
// A schema with a `$ref` is skipped for the same reason walkSchemaFeatures skips
// one: the definition it names is walked at the top level. As there, a schema
// reached at several positions is reported at each, and inside holds the
// schemas being walked so that a cycle ends.
func (c *Converter) detectOAS32SchemaFeatures(
	schema *parser.Schema,
	at *docpath.Path,
	report oas32Reporter,
	inside map[*parser.Schema]bool,
) {
	if schema == nil || inside[schema] || schema.Ref != "" {
		return
	}
	inside[schema] = true
	defer delete(inside, schema)

	if schema.Discriminator != nil && schema.Discriminator.DefaultMapping != "" {
		at.Field("discriminator")
		report(at, "defaultMapping", false)
		at.Pop()
	}
	if schema.XML != nil && schema.XML.NodeType != "" {
		at.Field("xml")
		report(at, "nodeType", true)
		at.Pop()
	}

	named := func(keyword string, schemas map[string]*parser.Schema) {
		for name, sub := range schemas {
			at.Child(keyword, name)
			c.detectOAS32SchemaFeatures(sub, at, report, inside)
			at.Pop()
		}
	}
	listed := func(keyword string, schemas []*parser.Schema) {
		for i, sub := range schemas {
			at.At(keyword, i)
			c.detectOAS32SchemaFeatures(sub, at, report, inside)
			at.Pop()
		}
	}
	// A schema-or-bool field holds a schema, a list of them, or a boolean, and
	// only the first two have anything to walk.
	schemaOrBool := func(keyword string, value any) {
		for i, sub := range schemautil.SchemaOrBoolSchemas(value) {
			at.At(keyword, i)
			c.detectOAS32SchemaFeatures(sub, at, report, inside)
			at.Pop()
		}
	}
	single := func(keyword string, sub *parser.Schema) {
		if sub != nil {
			at.Field(keyword)
			c.detectOAS32SchemaFeatures(sub, at, report, inside)
			at.Pop()
		}
	}

	named("properties", schema.Properties)
	named("patternProperties", schema.PatternProperties)
	named("$defs", schema.Defs)
	named("dependentSchemas", schema.DependentSchemas)
	listed("allOf", schema.AllOf)
	listed("anyOf", schema.AnyOf)
	listed("oneOf", schema.OneOf)
	listed(fieldPrefixItems, schema.PrefixItems)

	schemaOrBool(fieldAdditionalProperties, schema.AdditionalProperties)
	schemaOrBool(fieldItems, schema.Items)
	schemaOrBool(fieldAdditionalItems, schema.AdditionalItems)
	schemaOrBool(fieldUnevaluatedProperties, schema.UnevaluatedProperties)
	schemaOrBool(fieldUnevaluatedItems, schema.UnevaluatedItems)

	single("not", schema.Not)
	single("contains", schema.Contains)
	single("propertyNames", schema.PropertyNames)
	single("if", schema.If)
	single("then", schema.Then)
	single("else", schema.Else)
	single("contentSchema", schema.ContentSchema)
}
